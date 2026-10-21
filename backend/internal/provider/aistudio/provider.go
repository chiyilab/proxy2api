package aistudio

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	defaultTimezone = "America/Los_Angeles"
	defaultLocale   = "en-US"
	// catalogTTL 模型目录/默认值缓存时长
	catalogTTL = 30 * time.Minute
)

// ErrAuth 凭据失效(重定向到登录页或 401/403 鉴权层错误)
var ErrAuth = fmt.Errorf("aistudio 凭据失效")

// GenerateResult 一次生成收敛后的产物
type GenerateResult struct {
	Text  string
	Media []Media
	Usage Usage
}

// Client vivid2api 侧门面:每账户一个 VM 池,目录/权益按账户缓存
type Client struct {
	mu        sync.Mutex
	pools     map[int64]*Pool
	catalogs  map[int64]*catalogCache
	tiers     map[int64]BenefitTier
	cookiesCb func(accountID int64, storageJSON []byte)
}

type catalogCache struct {
	catalog modelCatalog
	at      time.Time
}

// NewClient cb 在账户 cookie 发生更新时被回调(写回库)
func NewClient(cb func(accountID int64, storageJSON []byte)) *Client {
	return &Client{
		pools:     make(map[int64]*Pool),
		catalogs:  make(map[int64]*catalogCache),
		tiers:     make(map[int64]BenefitTier),
		cookiesCb: cb,
	}
}

// accountRuntime 账户运行时输入
type AccountRuntime struct {
	ID          int64
	StorageJSON []byte
	Proxy       string
	WorkDir     string
	Model       string // bootstrap 页模型,默认 gemini-3.8-flash
}

func (c *Client) poolFor(acct AccountRuntime) *Pool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if p, ok := c.pools[acct.ID]; ok {
		return p
	}
	model := acct.Model
	if model == "" {
		model = "gemini-3.8-flash"
	}
	p := NewPool(fmt.Sprintf("%d", acct.ID), Options{
		StorageStateJSON: string(acct.StorageJSON),
		WorkDir:          acct.WorkDir,
		Proxy:            acct.Proxy,
		Model:            model,
		Locale:           defaultLocale,
		Timezone:         defaultTimezone,
	})
	c.pools[acct.ID] = p
	return p
}

// EvictAccount 账号删除/凭据更换时销毁池
func (c *Client) EvictAccount(id int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if p, ok := c.pools[id]; ok {
		p.Close()
		delete(c.pools, id)
		delete(c.catalogs, id)
		delete(c.tiers, id)
	}
}

// callRPC 非受保护 RPC:签名 + 动态公共头,响应 cookie 已由 runtime 合并
func (c *Client) callRPC(ctx context.Context, worker *Worker, method string, body []byte) (int, []byte, error) {
	cookies, err := worker.StorageCookies(ctx)
	if err != nil {
		return 0, nil, err
	}
	var state StorageState
	if err := json.Unmarshal([]byte(`{"cookies":`+string(cookies)+`}`), &state); err != nil {
		return 0, nil, fmt.Errorf("读取账户 cookie 状态: %w", err)
	}
	authz, err := NewSigner().Authorization(state)
	if err != nil {
		return 0, nil, err
	}
	public, err := worker.ProtocolHeaders(ctx)
	if err != nil {
		return 0, nil, err
	}
	h := public.Clone()
	h.Set("Authorization", authz)
	h.Set("Content-Type", JSONProtobufContentType)
	resp, err := worker.SendProtected(ctx, MakerSuiteRPCBase+method, h, body)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	return resp.StatusCode, raw, err
}

func (c *Client) catalog(ctx context.Context, worker *Worker, accountID int64) (modelCatalog, error) {
	c.mu.Lock()
	if cc, ok := c.catalogs[accountID]; ok && time.Since(cc.at) < catalogTTL {
		cat := cc.catalog
		c.mu.Unlock()
		return cat, nil
	}
	c.mu.Unlock()
	status, raw, err := c.callRPC(ctx, worker, "ListModels", []byte("[]"))
	if err != nil {
		return modelCatalog{}, err
	}
	if status != http.StatusOK {
		rpcErr := DecodeRPCError("ListModels", status, raw)
		if status == http.StatusUnauthorized || (status == http.StatusForbidden && rpcErr.Code == 16) {
			return modelCatalog{}, fmt.Errorf("%w: %v", ErrAuth, rpcErr)
		}
		return modelCatalog{}, rpcErr
	}
	catalog, err := parseModelCatalog(bytes.NewReader(raw))
	if err != nil {
		return modelCatalog{}, err
	}
	c.mu.Lock()
	c.catalogs[accountID] = &catalogCache{catalog: catalog, at: time.Now()}
	c.mu.Unlock()
	return catalog, nil
}

func (c *Client) tier(ctx context.Context, worker *Worker, accountID int64) BenefitTier {
	c.mu.Lock()
	if t, ok := c.tiers[accountID]; ok {
		c.mu.Unlock()
		return t
	}
	c.mu.Unlock()
	status, raw, err := c.callRPC(ctx, worker, "GetAiStudioBenefitTier", []byte("[]"))
	if err != nil || status != http.StatusOK {
		return BenefitTierFree
	}
	tier, err := decodeBenefitTier(raw)
	if err != nil {
		return BenefitTierFree
	}
	c.mu.Lock()
	c.tiers[accountID] = tier
	c.mu.Unlock()
	return tier
}

// maxRefImages 单次生成参考图上限(对齐官网 6 张)
const maxRefImages = 6

// Generate 跑一次受保护生成:text → Text,image → Media 列表。
// refs 为参考图内联数据(≤6 张);imgCfg 控制出图档位(1K/2K/4K)与比例。
func (c *Client) Generate(ctx context.Context, acct AccountRuntime, modelID, prompt string, image bool, refs []Blob, imgCfg *ImageConfig) (GenerateResult, error) {
	pool := c.poolFor(acct)
	wireModel := strings.TrimPrefix(modelID, "models/")
	worker, release, err := pool.Acquire(ctx, wireModel)
	if err != nil {
		return GenerateResult{}, err
	}
	defer release()
	defer c.persistCookies(acct.ID, worker)

	catalog, err := c.catalog(ctx, worker, acct.ID)
	if err != nil {
		return GenerateResult{}, err
	}
	entry, ok := catalog.lookup(modelID)
	if !ok {
		return GenerateResult{}, fmt.Errorf("模型 %s 不在账户目录", modelID)
	}
	if len(refs) > maxRefImages {
		refs = refs[:maxRefImages]
	}
	parts := make([]Part, 0, len(refs)+1)
	var bindingParts []string
	media := make([]Blob, 0, len(refs))
	for i := range refs {
		if len(refs[i].Data) > 0 && refs[i].MIME != "" {
			media = append(media, refs[i])
		}
	}
	if len(media) > 0 {
		// 官网附件路径:GenerateAccessToken → Drive 上传 → FileRef;
		// 账号缺 Drive 授权(unauthorized_client)时退回 inline_data。
		files, token, uploaded, err := c.uploadRefFiles(ctx, worker, acct.Proxy, media)
		defer c.cleanupRefFiles(acct.Proxy, token, uploaded)
		if err != nil {
			return GenerateResult{}, fmt.Errorf("参考图上传失败: %w", err)
		}
		for i, blob := range media {
			if i < len(files) && files[i].ID != "" {
				bindingParts = append(bindingParts, files[i].ID)
				file := files[i]
				parts = append(parts, Part{File: &file})
			} else {
				bindingParts = append(bindingParts, base64.StdEncoding.EncodeToString(blob.Data))
				b := blob
				parts = append(parts, Part{InlineData: &b})
			}
		}
	}
	bindingParts = append(bindingParts, prompt)
	binding := strings.Join(bindingParts, " ")
	parts = append(parts, Part{Text: prompt})
	req := GenerateRequest{
		Model:    "models/" + wireModel,
		Contents: []Content{{Role: RoleUser, Parts: parts}},
	}
	if image {
		req.Config.ResponseModalities = []ResponseModality{ResponseModalityImage}
		req.Config.ImageConfig = imgCfg
	}
	body, err := EncodeGenerateContentRequest(req, entry.defaults, RequestContext{Timezone: defaultTimezone})
	if err != nil {
		return GenerateResult{}, err
	}
	// wire[11] 绑官网会话 ID(visit id 同源格式)
	public, err := worker.ProtocolHeaders(ctx)
	if err != nil {
		return GenerateResult{}, err
	}
	var wire []any
	if err := json.Unmarshal(body, &wire); err != nil {
		return GenerateResult{}, err
	}
	for len(wire) < 12 {
		wire = append(wire, nil)
	}
	wire[11] = public.Get("X-Aistudio-Visit-Id")
	body, err = json.Marshal(wire)
	if err != nil {
		return GenerateResult{}, err
	}

	prepared, err := worker.Prepare(ctx, ProtectedRequest{
		URL: MakerSuiteRPCBase + "GenerateContent", Body: body,
		Prompt: binding, PagePrompt: prompt, ProofField: 5,
	})
	if err != nil {
		return GenerateResult{}, err
	}
	cookies, err := worker.StorageCookies(ctx)
	if err != nil {
		return GenerateResult{}, err
	}
	var state StorageState
	if err := json.Unmarshal([]byte(`{"cookies":`+string(cookies)+`}`), &state); err != nil {
		return GenerateResult{}, fmt.Errorf("读取账户 cookie 状态: %w", err)
	}
	authz, err := NewSigner().Authorization(state)
	if err != nil {
		return GenerateResult{}, fmt.Errorf("%w: %v", ErrAuth, err)
	}
	h := prepared.Headers.Clone()
	h.Set("Authorization", authz)
	h.Set("Content-Type", JSONProtobufContentType)
	if tier := c.tier(ctx, worker, acct.ID); tier.HeaderValue() != "" {
		h.Set("X-Aistudio-G1-Tier", tier.HeaderValue())
	}
	resp, err := worker.SendProtected(ctx, MakerSuiteRPCBase+"GenerateContent", h, prepared.Body)
	if err != nil {
		return GenerateResult{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		rpcErr := DecodeRPCError("GenerateContent", resp.StatusCode, raw)
		if resp.StatusCode == http.StatusUnauthorized || (resp.StatusCode == http.StatusForbidden && rpcErr.Code == 16) {
			return GenerateResult{}, fmt.Errorf("%w: %v", ErrAuth, rpcErr)
		}
		return GenerateResult{}, rpcErr
	}
	var out GenerateResult
	decoder := NewFrameDecoder()
	err = DecodeGenerateStream(resp.Body, decoder, func(ev Event) error {
		switch ev.Kind {
		case EventText:
			out.Text += ev.Text
		case EventMedia:
			if ev.Media != nil {
				out.Media = append(out.Media, *ev.Media)
			}
		default:
			if ev.Usage != nil {
				out.Usage = *ev.Usage
			}
			if ev.Err != nil {
				return ev.Err
			}
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	return out, nil
}

// uploadRefFiles 官网媒体附件路径(对齐上游 ensureRemoteMedia):
// GenerateAccessToken 拿 Drive 授权 → 逐张 multipart 上传 → FileRef 列表。
// 账号未授权 Drive 时返回 (nil,"",nil,nil),调用方退回 inline_data。
// uploaded 为已成功上传的文件 ID,供 cleanupRefFiles 事后清理。
func (c *Client) uploadRefFiles(ctx context.Context, worker *Worker, proxy string, media []Blob) (files []FileRef, token string, uploaded []string, err error) {
	status, raw, err := c.callRPC(ctx, worker, "GenerateAccessToken", []byte(`["users/me"]`))
	if err != nil {
		return nil, "", nil, err
	}
	if status != http.StatusOK {
		rpcErr := DecodeRPCError("GenerateAccessToken", status, raw)
		if driveAuthorizationMissing(rpcErr) {
			return nil, "", nil, nil
		}
		if status == http.StatusUnauthorized || (status == http.StatusForbidden && rpcErr.Code == 16) {
			return nil, "", nil, fmt.Errorf("%w: %v", ErrAuth, rpcErr)
		}
		return nil, "", nil, rpcErr
	}
	token, err = parseAccessToken(bytes.NewReader(raw))
	if err != nil {
		return nil, "", nil, err
	}
	client, err := NewProxyHTTPClient(proxy)
	if err != nil {
		return nil, "", nil, err
	}
	files = make([]FileRef, len(media))
	for i, blob := range media {
		file, uerr := uploadDriveMultipart(ctx, client, token, UploadRequest{
			Name: fmt.Sprintf("ref-%d", i+1), MIME: blob.MIME,
			Size: int64(len(blob.Data)), Reader: bytes.NewReader(blob.Data),
		})
		if uerr != nil {
			return nil, token, uploaded, uerr
		}
		files[i] = file
		uploaded = append(uploaded, file.ID)
	}
	return files, token, uploaded, nil
}

// cleanupRefFiles 生成结束后删除本次上传的临时 Drive 附件(对齐上游
// TemporaryFileCopies.Cleanup),失败静默——文件只是留在账户 Drive 里。
func (c *Client) cleanupRefFiles(proxy, token string, ids []string) {
	if token == "" || len(ids) == 0 {
		return
	}
	client, err := NewProxyHTTPClient(proxy)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), driveCleanupTimeout)
	defer cancel()
	for _, id := range ids {
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, driveAPIBase+"/"+url.PathEscape(id), nil)
		if err != nil {
			continue
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
			resp.Body.Close()
		}
	}
}

func (c *Client) persistCookies(accountID int64, worker *Worker) {
	if c.cookiesCb == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cookies, err := worker.StorageCookies(ctx)
	if err != nil {
		return
	}
	c.cookiesCb(accountID, cookies)
}
