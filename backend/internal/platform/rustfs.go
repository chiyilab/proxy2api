// Package platform — S3 兼容对象存储：双桶架构，兼容自建 RustFS 与 RainS3 等 S3 服务。
//
//	vivid2api-public  → 公开桶（logo/公开资源）：桶策略匿名只读，浏览器经公开直链访问
//	vivid2api-private → 私有桶：一切访问走预签名 URL（PUT 写 / GET 读，方法绑定互不通用）
//
// 寻址风格：固定 path-style（https://<endpoint>/<bucket>/<key>），自建 RustFS 与
// RainS3 均实测兼容；腾讯 COS 自动切 virtual-hosted。
// 凭据：S3_ACCESS_KEY/S3_SECRET_KEY 一对账号级全局 key，双桶通用。
// 端点：S3_ENDPOINT 唯一地址，数据面 / 预签名 / 公开直链共用，须浏览器可达。
package platform

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	"github.com/aws/smithy-go/middleware"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	"github.com/cyi-cc/vivid2api/backend/internal/config"
)

type RustFS struct {
	Cfg           *config.Config    `fun:"auto"`
	Client        *s3.Client        // 数据面客户端（共享 S3_ACCESS_KEY/S3_SECRET_KEY）
	Presign       *s3.PresignClient // 预签名客户端（同一对凭据，指向同一 endpoint）
	PublicBucket  string
	PrivateBucket string
}

// pathStyle 寻址风格自动判定：腾讯 COS 禁止 path-style，必须使用
// <bucket>.cos.<region>.myqcloud.com；自建 RustFS 与 RainS3 使用 path-style。
// 不暴露环境开关，避免部署时配错导致签名/域名不一致。
func (r *RustFS) pathStyle() bool {
	return !strings.Contains(strings.ToLower(r.Cfg.S3Endpoint), ".myqcloud.com")
}

// clientFor 兼容保留：统一凭据后两桶共用 Client；保留方法避免调用点大面积改动。
func (r *RustFS) clientFor(bucket string) *s3.Client {
	return r.Client
}

func (r *RustFS) New() {
	if r.Cfg.S3Endpoint == "" {
		log.Println("rustfs: S3_ENDPOINT not set, skipped")
		return
	}

	newS3 := func(ak, sk string) *s3.Client {
		cfg := aws.Config{
			Region: r.Cfg.S3Region,
			Credentials: aws.NewCredentialsCache(
				credentials.NewStaticCredentialsProvider(ak, sk, ""),
			),
		}
		return s3.NewFromConfig(cfg, func(o *s3.Options) {
			o.BaseEndpoint = aws.String(r.Cfg.S3Endpoint)
			o.UsePathStyle = r.pathStyle()
			if !r.pathStyle() { // 腾讯 COS：桶级 PUT 需要 Content-MD5
				o.APIOptions = append(o.APIOptions, cosContentMD5)
			}
		})
	}
	r.Client = newS3(r.Cfg.S3AccessKey, r.Cfg.S3SecretKey)

	newPresign := func(ak, sk string) *s3.PresignClient {
		cfg := aws.Config{
			Region: r.Cfg.S3Region,
			Credentials: aws.NewCredentialsCache(
				credentials.NewStaticCredentialsProvider(ak, sk, ""),
			),
		}
		cli := s3.NewFromConfig(cfg, func(o *s3.Options) {
			o.BaseEndpoint = aws.String(r.Cfg.S3Endpoint)
			o.UsePathStyle = r.pathStyle()
		})
		return s3.NewPresignClient(cli)
	}
	r.Presign = newPresign(r.Cfg.S3AccessKey, r.Cfg.S3SecretKey)

	r.PublicBucket = r.Cfg.S3PublicBucket
	r.PrivateBucket = r.Cfg.S3PrivateBucket
	style := "path"
	if !r.pathStyle() {
		style = "virtual-hosted"
	}
	log.Printf("rustfs: configured %s-style, public=%q private=%q endpoint=%q", style, r.PublicBucket, r.PrivateBucket, r.Cfg.S3Endpoint)

	// HeadBucket 跨线路抖动可卡几十秒；桶检查/创建和生命周期声明后台跑，
	// server 先监听，不阻塞启动。
	go func() {
		r.ensureBucket(r.PublicBucket)
		r.ensureBucket(r.PrivateBucket)
		r.ensurePrivateLifecycle()
		log.Printf("rustfs: bucket initialization completed")
	}()
}

// cosContentMD5 腾讯 COS 对 PutBucketLifecycle / PutBucketCors 强制要求
// Content-MD5；AWS SDK 默认不发该头，于是在 Build 阶段（早于 Finalize 的
// SigV4 签名）补上：读回已序列化的 XML 体、算 MD5、重放 body 并同步
// Content-Length——签名覆盖该头，顺序反过来会 SignatureDoesNotMatch。
// 只对这两个桶级 PUT 生效，上传对象（可能流式、体积大）完全不碰。
func cosContentMD5(stack *middleware.Stack) error {
	mw := middleware.FinalizeMiddlewareFunc("COSContentMD5",
		func(ctx context.Context, in middleware.FinalizeInput, next middleware.FinalizeHandler) (middleware.FinalizeOutput, middleware.Metadata, error) {
			req, ok := in.Request.(*smithyhttp.Request)
			if !ok || req.Method != http.MethodPut {
				return next.HandleFinalize(ctx, in)
			}
			q := req.URL.RawQuery
			if !strings.Contains(q, "lifecycle") && !strings.Contains(q, "cors") {
				return next.HandleFinalize(ctx, in)
			}
			// body 走 smithy 的流通道（此时 http.Request.Body 还是 nil）：读全量
			// 算 MD5，再用 RewindStream 复位。不能用 SetStream——它返回克隆，改了
			// 原请求的流长度不会变，发出去就是 ContentLength=N + Body length 0。
			stream := req.GetStream()
			if stream == nil || !req.IsStreamSeekable() {
				return next.HandleFinalize(ctx, in)
			}
			data, err := io.ReadAll(stream)
			if err != nil {
				return middleware.FinalizeOutput{}, middleware.Metadata{}, err
			}
			if err := req.RewindStream(); err != nil {
				return middleware.FinalizeOutput{}, middleware.Metadata{}, err
			}
			sum := md5.Sum(data)
			req.Header.Set("Content-MD5", base64.StdEncoding.EncodeToString(sum[:]))
			return next.HandleFinalize(ctx, in)
		})
	// 必须排在 SigV4 签名之前：签名覆盖 Content-MD5，顺序反了会 SignatureDoesNotMatch。
	if err := stack.Finalize.Insert(mw, "Signing", middleware.Before); err != nil {
		return stack.Finalize.Add(mw, middleware.Before)
	}
	return nil
}

// ensurePrivateLifecycle 私有桶对象 TTL：RETENTION_DAYS>0 时给桶配置生命周期
// 过期规则，对象创建即受管、到期由对象存储自动删除（磁盘回收不依赖应用存活）。
// 公开桶不设。幂等：每次启动重申同规则。
func (r *RustFS) ensurePrivateLifecycle() {
	days := r.Cfg.RetentionDays
	if days <= 0 {
		return
	}
	_, err := r.clientFor(r.PrivateBucket).PutBucketLifecycleConfiguration(context.Background(), &s3.PutBucketLifecycleConfigurationInput{
		Bucket: aws.String(r.PrivateBucket),
		LifecycleConfiguration: &types.BucketLifecycleConfiguration{
			Rules: []types.LifecycleRule{{
				ID:         aws.String("vivid2api-retention"),
				Status:     types.ExpirationStatusEnabled,
				Filter:     &types.LifecycleRuleFilter{Prefix: aws.String("")},
				Expiration: &types.LifecycleExpiration{Days: aws.Int32(int32(days))},
			}},
		},
	})
	if err != nil {
		// 不致命：TTL 配不上时磁盘回收退化为"不清"，日志可见
		log.Printf("rustfs: private bucket lifecycle set failed (retention=%dd): %v", days, err)
		return
	}
	log.Printf("rustfs: private bucket TTL %dd enabled", days)
}

// ensureBucket 桶不存在则创建（托管桶通常已存在，HeadBucket 直接过）。
// 网络抖动只重试不致命：探测失败降级为日志。
func (r *RustFS) ensureBucket(bucket string) {
	ctx := context.Background()
	cli := r.clientFor(bucket)
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		_, err = cli.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(bucket)})
		if err == nil {
			return
		}
		var apiErr smithy.APIError
		if errors.As(err, &apiErr) && (apiErr.ErrorCode() == "NotFound" || apiErr.ErrorCode() == "NoSuchBucket") {
			if _, cerr := cli.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(bucket)}); cerr != nil {
				log.Fatalf("rustfs: create bucket failed: %v", cerr)
			}
			log.Printf("rustfs: bucket %q created", bucket)
			return
		}
		time.Sleep(time.Duration(attempt+1) * time.Second)
	}
	log.Printf("rustfs: bucket %s check failed after retries: %v", bucket, err)
}

// Available 是否已初始化（S3Endpoint 为空时全部操作报错）
func (r *RustFS) Available() bool {
	return r != nil && r.Client != nil
}

// CheckBuckets 就绪探针：逐桶 HeadBucket。
func (r *RustFS) CheckBuckets(ctx context.Context) error {
	for _, b := range []string{r.PublicBucket, r.PrivateBucket} {
		if _, err := r.clientFor(b).HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(b)}); err != nil {
			return fmt.Errorf("bucket %s: %w", b, err)
		}
	}
	return nil
}

// UploadObject 上传对象到指定桶（key 由调用方拼好），返回原样 key
func (r *RustFS) UploadObject(bucket, key string, data []byte, contentType string) (string, error) {
	if _, err := r.clientFor(bucket).PutObject(context.Background(), &s3.PutObjectInput{
		Bucket:      aws.String(bucket),
		Key:         aws.String(key),
		Body:        bytes.NewReader(data),
		ContentType: aws.String(contentType),
	}); err != nil {
		return "", fmt.Errorf("rustfs: put %s failed: %w", key, err)
	}
	return key, nil
}

// UploadObjectStream 流式上传：Reader 直通 S3，不在内存整包缓冲。
// 上传器按 PartSize 自动 multipart（未知 Content-Length 也可），失败自动 Abort
// 分片；对象小于一个分片时退化为单次 PutObject。
func (r *RustFS) UploadObjectStream(ctx context.Context, bucket, key string, body io.Reader, contentType string) (string, error) {
	up := manager.NewUploader(r.clientFor(bucket), func(u *manager.Uploader) {
		u.PartSize = 8 << 20
		u.Concurrency = 3
		u.LeavePartsOnError = false
	})
	if _, err := up.Upload(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(bucket),
		Key:         aws.String(key),
		Body:        body,
		ContentType: aws.String(contentType),
	}); err != nil {
		return "", fmt.Errorf("rustfs: stream put %s failed: %w", key, err)
	}
	return key, nil
}

// ErrRangeNotSatisfiable 区间起点越界（S3 原生 416）
var ErrRangeNotSatisfiable = errors.New("rustfs: range not satisfiable")

// ErrObjectNotFound 对象不存在（404/NoSuchKey）
var ErrObjectNotFound = errors.New("rustfs: object not found")

// Object GetObject 的结果：Body 由调用方负责关闭
type Object struct {
	Body          io.ReadCloser
	ContentType   string
	ContentLength int64 // 本次返回的字节数（区间请求 = 区间长度）；<0 = 未知（走 chunked）
	ContentRange  string
	ETag          string
	LastModified  time.Time
}

// ObjectInfo HeadObject 的元数据
type ObjectInfo struct {
	ContentType   string
	ContentLength int64
	LastModified  time.Time
	ETag          string
}

// ObjectEntry ListPrefix 的条目
type ObjectEntry struct {
	Key          string
	Size         int64
	LastModified time.Time
}

func isNotFound(err error) bool {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) && (apiErr.ErrorCode() == "NoSuchKey" || apiErr.ErrorCode() == "NotFound") {
		return true
	}
	var respErr *awshttp.ResponseError
	return errors.As(err, &respErr) && respErr.Response != nil && respErr.Response.StatusCode == 404
}

// GetObject 读取对象；rangeSpec 为 S3 区间语法（如 "bytes=0-99"，空串 = 全量）
func (r *RustFS) GetObject(bucket, key, rangeSpec string) (*Object, error) {
	in := &s3.GetObjectInput{
		Bucket: aws.String(bucket),
		Key:    aws.String(key),
	}
	if rangeSpec != "" {
		in.Range = aws.String(rangeSpec)
	}
	out, err := r.clientFor(bucket).GetObject(context.Background(), in)
	if err != nil {
		var respErr *awshttp.ResponseError
		if errors.As(err, &respErr) && respErr.Response != nil &&
			respErr.Response.StatusCode == 416 {
			return nil, ErrRangeNotSatisfiable
		}
		if isNotFound(err) {
			return nil, ErrObjectNotFound
		}
		return nil, err
	}
	obj := &Object{
		Body:         out.Body,
		ContentType:  aws.ToString(out.ContentType),
		ContentRange: aws.ToString(out.ContentRange),
		ETag:         aws.ToString(out.ETag),
	}
	if out.ContentLength != nil {
		obj.ContentLength = *out.ContentLength
	} else {
		obj.ContentLength = -1
	}
	if out.LastModified != nil {
		obj.LastModified = *out.LastModified
	}
	return obj, nil
}

// ReadObject 全量读取并关闭，返回字节与元数据
func (r *RustFS) ReadObject(bucket, key string) ([]byte, *ObjectInfo, error) {
	obj, err := r.GetObject(bucket, key, "")
	if err != nil {
		return nil, nil, err
	}
	defer obj.Body.Close()
	data, err := io.ReadAll(obj.Body)
	if err != nil {
		return nil, nil, fmt.Errorf("rustfs: read %s failed: %w", key, err)
	}
	return data, &ObjectInfo{
		ContentType:   obj.ContentType,
		ContentLength: obj.ContentLength,
		LastModified:  obj.LastModified,
		ETag:          obj.ETag,
	}, nil
}

// HeadObject 只取元数据；不存在返回 ErrObjectNotFound
func (r *RustFS) HeadObject(bucket, key string) (*ObjectInfo, error) {
	out, err := r.clientFor(bucket).HeadObject(context.Background(), &s3.HeadObjectInput{
		Bucket: aws.String(bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		if isNotFound(err) {
			return nil, ErrObjectNotFound
		}
		return nil, err
	}
	info := &ObjectInfo{ContentType: aws.ToString(out.ContentType), ETag: aws.ToString(out.ETag)}
	if out.ContentLength != nil {
		info.ContentLength = *out.ContentLength
	}
	if out.LastModified != nil {
		info.LastModified = *out.LastModified
	}
	return info, nil
}

// ListPrefix 按前缀枚举对象（分页拉全）
func (r *RustFS) ListPrefix(bucket, prefix string) ([]ObjectEntry, error) {
	ctx := context.Background()
	paginator := s3.NewListObjectsV2Paginator(r.clientFor(bucket), &s3.ListObjectsV2Input{
		Bucket: aws.String(bucket), Prefix: aws.String(prefix),
	})
	var entries []ObjectEntry
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("rustfs: list %s%s failed: %w", bucket, prefix, err)
		}
		for _, item := range page.Contents {
			entry := ObjectEntry{Key: aws.ToString(item.Key)}
			if item.Size != nil {
				entry.Size = *item.Size
			}
			if item.LastModified != nil {
				entry.LastModified = *item.LastModified
			}
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

// StorageStats 统计双桶对象数量与总字节数（管理端容量视图）
func (r *RustFS) StorageStats() (int64, int64, error) {
	if !r.Available() {
		return 0, 0, errors.New("rustfs: storage unavailable")
	}
	var objects, bytes int64
	for _, bucket := range []string{r.PublicBucket, r.PrivateBucket} {
		entries, err := r.ListPrefix(bucket, "")
		if err != nil {
			return 0, 0, err
		}
		objects += int64(len(entries))
		for _, e := range entries {
			bytes += e.Size
		}
	}
	return objects, bytes, nil
}

// DeleteObject 删除对象；不存在视为成功（幂等）
func (r *RustFS) DeleteObject(bucket, key string) error {
	if key == "" {
		return nil
	}
	_, err := r.clientFor(bucket).DeleteObject(context.Background(), &s3.DeleteObjectInput{
		Bucket: aws.String(bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		if isNotFound(err) {
			return nil
		}
		return fmt.Errorf("rustfs: delete %s failed: %w", key, err)
	}
	return nil
}

// PresignPut 签发上传 URL（方法绑定 PUT，TTL 由调用方给）；contentType 会被
// 签进请求头，浏览器 PUT 必须带完全一致的 Content-Type
func (r *RustFS) PresignPut(bucket, key, contentType string, ttl time.Duration) (string, error) {
	req, err := r.Presign.PresignPutObject(context.Background(), &s3.PutObjectInput{
		Bucket:      aws.String(bucket),
		Key:         aws.String(key),
		ContentType: aws.String(contentType),
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", fmt.Errorf("rustfs: presign put %s failed: %w", key, err)
	}
	return req.URL, nil
}

// PresignGet 签发下载 URL（方法绑定 GET，TTL 由调用方给）
func (r *RustFS) PresignGet(bucket, key string, ttl time.Duration) (string, error) {
	return r.presignGet(bucket, key, "", ttl)
}

// PresignGetDownload 签发"强制下载"URL：S3 响应回 Content-Disposition=attachment，
// 跨域也按下载处理（浏览器忽略 a[download] 的问题由响应头解决），前端不必先
// fetch 整个 Blob——点击即开始流式落盘。
func (r *RustFS) PresignGetDownload(bucket, key, filename string, ttl time.Duration) (string, error) {
	return r.presignGet(bucket, key, filename, ttl)
}

func (r *RustFS) presignGet(bucket, key, filename string, ttl time.Duration) (string, error) {
	in := &s3.GetObjectInput{
		Bucket: aws.String(bucket),
		Key:    aws.String(key),
	}
	if filename != "" {
		// 只保留 ASCII 文件名安全字符；S3 response-content-disposition 只接受
		// 无引号 filename，前端产物名本来就是 ASCII。
		safe := strings.Map(func(c rune) rune {
			switch {
			case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
				c == '-', c == '_', c == '.':
				return c
			}
			return -1
		}, filename)
		if safe != "" {
			in.ResponseContentDisposition = aws.String("attachment; filename=\"" + safe + "\"")
		}
	}
	req, err := r.Presign.PresignGetObject(context.Background(), in, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", fmt.Errorf("rustfs: presign get %s failed: %w", key, err)
	}
	return req.URL, nil
}

// PublicBase 公开桶匿名直链基底（不含 key）：配了 S3_PUBLIC_URL（Cloudflare R2
// 的 pub-*.r2.dev / 自定义域，域名本身已绑定桶）直接用它；否则 path-style 用
// <endpoint>/<bucket>、virtual-hosted 用 <bucket>.<host>。
// 未配置存储时返回空串——前端拿到空基底就只认绝对地址。
func (r *RustFS) PublicBase() string {
	if base := strings.TrimSuffix(strings.TrimSpace(r.Cfg.S3PublicURL), "/"); base != "" {
		return base
	}
	base := strings.TrimSuffix(r.Cfg.S3Endpoint, "/")
	if base == "" {
		return ""
	}
	if r.pathStyle() {
		return base + "/" + r.PublicBucket
	}
	if i := strings.Index(base, "://"); i >= 0 {
		return base[:i+3] + r.PublicBucket + "." + base[i+3:]
	}
	return r.PublicBucket + "." + base
}

// PublicURL 公开桶对象的匿名直链 = PublicBase + "/" + key（逐段转义）。
func (r *RustFS) PublicURL(key string) string {
	segments := strings.Split(strings.TrimPrefix(key, "/"), "/")
	for i, seg := range segments {
		segments[i] = url.PathEscape(seg)
	}
	return r.PublicBase() + "/" + strings.Join(segments, "/")
}
