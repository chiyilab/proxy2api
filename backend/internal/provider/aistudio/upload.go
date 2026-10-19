package aistudio

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"sync"
	"time"
)

const driveAPIBase = "https://www.googleapis.com/drive/v3/files"
const driveUploadURL = "https://www.googleapis.com/upload/drive/v3/files?uploadType=multipart&fields=id"
const driveResumableUploadURL = "https://www.googleapis.com/upload/drive/v3/files?uploadType=resumable&fields=id"
const driveUploadChunkSize = 8 << 20
const driveCleanupTimeout = 5 * time.Second

// UploadRequest 表示一次 Drive 文件上传
type UploadRequest struct {
	AccountID      string
	Name           string
	MIME           string
	Purpose        string
	Size           int64
	MaxSize        int64
	Reader         io.Reader
	ResolvePurpose func(context.Context) (string, error)
}

type uploadTooLargeError struct {
	limit int64
}

type uploadCountingReader struct {
	reader io.Reader
	count  int64
}

type boundedUploadReader struct {
	reader    io.Reader
	remaining int64
	limit     int64
}

// FileMetadata 表示已上传文件的持久元数据
type FileMetadata struct {
	ID        string
	Name      string
	MIME      string
	Purpose   string
	Size      int64
	CreatedAt time.Time
}

// MediaStream 表示需要调用方关闭的媒体响应流
type MediaStream struct {
	Body io.ReadCloser
	MIME string
	Name string
	Size int64
}

type releaseReadCloser struct {
	body    io.ReadCloser
	release func() error
	once    sync.Once
	err     error
}

type temporaryDriveCopy struct {
	id    string
	token string
	bound bool
}

type fileReferenceNotFoundError struct {
	fileID string
}

// FileService 定义公开文件 API 依赖的能力
type FileService interface {
	UploadFile(context.Context, UploadRequest) (FileRef, error)
	FileMetadata(context.Context, string) (FileMetadata, error)
	ListFiles(context.Context) ([]FileMetadata, error)
	DownloadFile(context.Context, string) (MediaStream, error)
	DeleteFile(context.Context, string) error
}

// DriveTransport 负责使用账户固定出口访问 Google Drive
type DriveTransport interface {
	UploadDrive(context.Context, string, string, UploadRequest) (FileRef, error)
	DownloadDrive(context.Context, string, string, string) (MediaStream, error)
	DeleteDrive(context.Context, string, string, string) error
}

func parseAccessToken(source io.Reader) (string, error) {
	raw, err := io.ReadAll(newSparseJSONReader(source))
	if err != nil {
		return "", fmt.Errorf("读取 GenerateAccessToken: %w", err)
	}
	root, err := rawArray(raw, "$", raw)
	if err != nil {
		return "", withMethod(err, "GenerateAccessToken")
	}
	if len(root) == 0 || isJSONNull(root[0]) {
		return "", &ProtocolEvidenceError{Method: "GenerateAccessToken", Path: "$[0]", Detail: "缺少 bearer token", Raw: raw}
	}
	token, err := rawString(root[0], "$[0]", raw)
	if err != nil {
		return "", withMethod(err, "GenerateAccessToken")
	}
	if strings.TrimSpace(token) == "" {
		return "", &ProtocolEvidenceError{Method: "GenerateAccessToken", Path: "$[0]", Detail: "bearer token 为空", Raw: raw}
	}
	return token, nil
}

func driveFileNotFound(err error, method string) bool {
	var rpcError *RPCError
	return errors.As(err, &rpcError) && rpcError.Method == method && rpcError.StatusCode == http.StatusNotFound
}

// driveAuthorizationMissing 判断账户仅缺少 Google Drive 授权
func driveAuthorizationMissing(err error) bool {
	var rpcError *RPCError
	return errors.As(err, &rpcError) && rpcError.Method == "GenerateAccessToken" &&
		rpcError.StatusCode == http.StatusUnauthorized && rpcError.Code == 16 &&
		strings.Contains(strings.ToLower(rpcError.Message), "unauthorized_client")
}

func cloneContentsForFileCopies(contents []Content) []Content {
	cloned := make([]Content, len(contents))
	for index, content := range contents {
		cloned[index] = content
		cloned[index].Parts = append([]Part(nil), content.Parts...)
	}
	return cloned
}

func uploadDriveMultipart(ctx context.Context, client *http.Client, token string, request UploadRequest) (FileRef, error) {
	prefix := new(bytes.Buffer)
	writer := multipart.NewWriter(prefix)
	metadataHeader := make(textproto.MIMEHeader)
	metadataHeader.Set("Content-Type", "application/json; charset=UTF-8")
	metadata, err := writer.CreatePart(metadataHeader)
	if err != nil {
		return FileRef{}, err
	}
	if err := json.NewEncoder(metadata).Encode(map[string]string{"mimeType": request.MIME, "name": request.Name}); err != nil {
		return FileRef{}, err
	}
	dataHeader := make(textproto.MIMEHeader)
	dataHeader.Set("Content-Type", request.MIME)
	if _, err := writer.CreatePart(dataHeader); err != nil {
		return FileRef{}, err
	}
	footer := []byte("\r\n--" + writer.Boundary() + "--\r\n")
	body := io.MultiReader(bytes.NewReader(prefix.Bytes()), request.Reader, bytes.NewReader(footer))
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, driveUploadURL, body)
	if err != nil {
		return FileRef{}, err
	}
	httpRequest.ContentLength = int64(prefix.Len()) + request.Size + int64(len(footer))
	httpRequest.Header.Set("Authorization", "Bearer "+token)
	httpRequest.Header.Set("Content-Type", "multipart/related; boundary="+writer.Boundary())
	response, err := client.Do(httpRequest)
	if err != nil {
		return FileRef{}, fmt.Errorf("上传 Drive 文件: %w", err)
	}
	return parseDriveUploadResponse(response, request)
}

func uploadDriveResumable(ctx context.Context, client *http.Client, token string, request UploadRequest) (FileRef, error) {
	metadata, err := json.Marshal(map[string]string{"mimeType": request.MIME, "name": request.Name})
	if err != nil {
		return FileRef{}, err
	}
	initRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, driveResumableUploadURL, bytes.NewReader(metadata))
	if err != nil {
		return FileRef{}, err
	}
	initRequest.Header.Set("Authorization", "Bearer "+token)
	initRequest.Header.Set("Content-Type", "application/json; charset=UTF-8")
	initRequest.Header.Set("X-Upload-Content-Type", request.MIME)
	initResponse, err := client.Do(initRequest)
	if err != nil {
		return FileRef{}, fmt.Errorf("创建 Drive 上传会话: %w", err)
	}
	initBody, readErr := io.ReadAll(initResponse.Body)
	closeErr := initResponse.Body.Close()
	if readErr != nil || closeErr != nil {
		return FileRef{}, errors.Join(readErr, closeErr)
	}
	if initResponse.StatusCode < 200 || initResponse.StatusCode >= 300 {
		return FileRef{}, driveUploadRPCError("DriveUploadInit", initResponse.StatusCode, initBody)
	}
	sessionURL := strings.TrimSpace(initResponse.Header.Get("Location"))
	if sessionURL == "" {
		return FileRef{}, fmt.Errorf("Drive 上传会话缺少 Location")
	}
	source := request.Reader
	if request.MaxSize > 0 {
		source = &boundedUploadReader{reader: source, remaining: request.MaxSize, limit: request.MaxSize}
	}
	buffer := make([]byte, driveUploadChunkSize+1)
	buffered := 0
	offset := int64(0)
	for {
		count, readErr := io.ReadFull(source, buffer[buffered:])
		buffered += count
		switch {
		case readErr == nil:
			if err := putDriveUploadChunk(ctx, client, token, sessionURL, request.MIME, buffer[:driveUploadChunkSize], offset, -1); err != nil {
				return FileRef{}, err
			}
			offset += driveUploadChunkSize
			buffer[0] = buffer[driveUploadChunkSize]
			buffered = 1
		case errors.Is(readErr, io.EOF), errors.Is(readErr, io.ErrUnexpectedEOF):
			if buffered == 0 {
				return FileRef{}, fmt.Errorf("上传文件不能为空")
			}
			total := offset + int64(buffered)
			response, err := sendDriveUploadChunk(ctx, client, token, sessionURL, request.MIME, buffer[:buffered], offset, total)
			if err != nil {
				return FileRef{}, err
			}
			return parseDriveUploadResponse(response, request)
		default:
			return FileRef{}, readErr
		}
	}
}

func putDriveUploadChunk(
	ctx context.Context,
	client *http.Client,
	token string,
	sessionURL string,
	mimeType string,
	data []byte,
	offset int64,
	total int64,
) error {
	response, err := sendDriveUploadChunk(ctx, client, token, sessionURL, mimeType, data, offset, total)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	responseBody, err := io.ReadAll(response.Body)
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusPermanentRedirect {
		return driveUploadRPCError("DriveUploadChunk", response.StatusCode, responseBody)
	}
	return nil
}

func sendDriveUploadChunk(
	ctx context.Context,
	client *http.Client,
	token string,
	sessionURL string,
	mimeType string,
	data []byte,
	offset int64,
	total int64,
) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, sessionURL, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	request.ContentLength = int64(len(data))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", mimeType)
	end := offset + int64(len(data)) - 1
	totalValue := "*"
	if total >= 0 {
		totalValue = fmt.Sprintf("%d", total)
	}
	request.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%s", offset, end, totalValue))
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("上传 Drive 文件块: %w", err)
	}
	return response, nil
}

func parseDriveUploadResponse(response *http.Response, request UploadRequest) (FileRef, error) {
	defer response.Body.Close()
	responseBody, err := io.ReadAll(response.Body)
	if err != nil {
		return FileRef{}, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return FileRef{}, driveUploadRPCError("DriveUpload", response.StatusCode, responseBody)
	}
	var result struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(responseBody, &result); err != nil {
		return FileRef{}, fmt.Errorf("解析 Drive 上传响应: %w", err)
	}
	if strings.TrimSpace(result.ID) == "" {
		return FileRef{}, fmt.Errorf("Drive 上传响应缺少文件 ID")
	}
	return FileRef{ID: result.ID, Name: request.Name, MIME: request.MIME}, nil
}

func driveUploadRPCError(method string, status int, body []byte) error {
	message := strings.TrimSpace(string(body))
	if message == "" {
		message = http.StatusText(status)
	}
	return &RPCError{Method: method, StatusCode: status, Message: message}
}

func driveFilename(disposition string) string {
	_, parameters, err := mime.ParseMediaType(disposition)
	if err != nil {
		return ""
	}
	return parameters["filename"]
}

func encodeFilePart(file *FileRef) ([]any, error) {
	if file == nil || file.ID == "" {
		return nil, fmt.Errorf("文件引用缺少 ID")
	}
	wire := make([]any, 6)
	wire[5] = []any{file.ID}
	return wire, nil
}

func (reader *boundedUploadReader) Read(target []byte) (int, error) {
	if reader.remaining > 0 {
		if int64(len(target)) > reader.remaining {
			target = target[:int(reader.remaining)]
		}
		count, err := reader.reader.Read(target)
		reader.remaining -= int64(count)
		return count, err
	}
	var probe [1]byte
	count, err := reader.reader.Read(probe[:])
	if count > 0 {
		return 0, &uploadTooLargeError{limit: reader.limit}
	}
	return 0, err
}

func (err *uploadTooLargeError) Error() string {
	return fmt.Sprintf("file exceeds %d bytes", err.limit)
}
