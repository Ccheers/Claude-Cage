package sessionsync

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	headerAK        = "X-AK"
	headerTimestamp = "X-Timestamp"
	headerNonce     = "X-Nonce"
	headerSignature = "X-Signature"
)

type PresignFile struct {
	ProjectDir      string `json:"project_dir"`
	CreatedDate     string `json:"created_date"`
	RelPath         string `json:"rel_path"`
	ContentType     string `json:"content_type,omitempty"`
	ContentEncoding string `json:"content_encoding,omitempty"`
}

type PresignRequest struct {
	UserID int64         `json:"user_id"`
	Files  []PresignFile `json:"files"`
}

type PresignItem struct {
	Key       string            `json:"key"`
	UploadURL string            `json:"upload_url"`
	Method    string            `json:"method"`
	Headers   map[string]string `json:"headers,omitempty"`
	ExpiresAt time.Time         `json:"expires_at"`
}

type presignResponse struct {
	Items []PresignItem `json:"items"`
}

type OAuthTokenResult struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
	User      struct {
		ID    int64  `json:"id"`
		Name  string `json:"name"`
		Email string `json:"email"`
	} `json:"user"`
}

type OpenAPIClient struct {
	http *http.Client
}

func NewOpenAPIClient(httpClient *http.Client) *OpenAPIClient {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 60 * time.Second}
	}
	return &OpenAPIClient{http: httpClient}
}

// signPayload matches joy-maas sdk/joymaassdk/sign exactly:
// hash(sk + "\n" + method + "\n" + urlPath + "\n" + ts + "\n" + nonce + "\n" + bodySHA256)
func signPayload(algorithm, sk, method, urlPath, ts, nonce string, body []byte) (string, error) {
	bodySHA := ""
	if len(body) > 0 {
		sum := sha256.Sum256(body)
		bodySHA = hex.EncodeToString(sum[:])
	}
	stringToSign := strings.Join([]string{method, urlPath, ts, nonce, bodySHA}, "\n")
	payload := sk + "\n" + stringToSign
	switch algorithm {
	case "", "sha256":
		sum := sha256.Sum256([]byte(payload))
		return hex.EncodeToString(sum[:]), nil
	case "md5":
		sum := md5.Sum([]byte(payload))
		return hex.EncodeToString(sum[:]), nil
	case "crc32":
		sum := crc32.ChecksumIEEE([]byte(payload))
		return fmt.Sprintf("%08x", sum), nil
	default:
		return "", fmt.Errorf("unsupported algorithm %q", algorithm)
	}
}

func randomNonce() string {
	var raw [16]byte
	_, _ = rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}

func (c *OpenAPIClient) ExchangeOAuthCode(ctx context.Context, endpoint, code string) (OAuthTokenResult, error) {
	payload, err := json.Marshal(map[string]string{"code": code})
	if err != nil {
		return OAuthTokenResult{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(endpoint, "/")+"/api/auth/client/exchange", bytes.NewReader(payload))
	if err != nil {
		return OAuthTokenResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return OAuthTokenResult{}, fmt.Errorf("exchange oauth code: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return OAuthTokenResult{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return OAuthTokenResult{}, fmt.Errorf("oauth exchange failed HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out OAuthTokenResult
	if err := json.Unmarshal(body, &out); err != nil {
		return OAuthTokenResult{}, fmt.Errorf("decode oauth exchange response: %w", err)
	}
	if out.Token == "" || out.User.ID <= 0 {
		return OAuthTokenResult{}, fmt.Errorf("oauth exchange returned incomplete token or user")
	}
	return out, nil
}

func (c *OpenAPIClient) RefreshToken(ctx context.Context, endpoint, token string) (OAuthTokenResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(endpoint, "/")+"/api/auth/client/refresh", nil)
	if err != nil {
		return OAuthTokenResult{}, err
	}
	req.AddCookie(&http.Cookie{Name: "joymaas_token", Value: token})
	resp, err := c.http.Do(req)
	if err != nil {
		return OAuthTokenResult{}, fmt.Errorf("refresh joymaas token: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return OAuthTokenResult{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return OAuthTokenResult{}, fmt.Errorf("refresh token failed HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out OAuthTokenResult
	if err := json.Unmarshal(body, &out); err != nil {
		return OAuthTokenResult{}, err
	}
	if out.Token == "" || out.User.ID <= 0 {
		return OAuthTokenResult{}, fmt.Errorf("refresh returned incomplete token or user")
	}
	return out, nil
}

func (c *OpenAPIClient) Presign(ctx context.Context, cfg Config, files []PresignFile) ([]PresignItem, error) {
	if cfg.Token != "" {
		return c.presignWithJWT(ctx, cfg, files)
	}
	payload, err := json.Marshal(PresignRequest{
		UserID: cfg.UserID,
		Files:  files,
	})
	if err != nil {
		return nil, fmt.Errorf("marshal presign request: %w", err)
	}
	const path = "/api/openapi/sessions/presign"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(cfg.Endpoint, "/")+path, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("build presign request: %w", err)
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	nonce := randomNonce()
	sig, err := signPayload(cfg.Algorithm, cfg.SK, http.MethodPost, path, ts, nonce, payload)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(headerAK, cfg.AK)
	req.Header.Set(headerTimestamp, ts)
	req.Header.Set(headerNonce, nonce)
	req.Header.Set(headerSignature, sig)

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request presign api: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("read presign response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("presign api returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out presignResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("decode presign response: %w", err)
	}
	if len(out.Items) != len(files) {
		return nil, fmt.Errorf("presign returned %d items, expected %d", len(out.Items), len(files))
	}
	return out.Items, nil
}

func (c *OpenAPIClient) presignWithJWT(ctx context.Context, cfg Config, files []PresignFile) ([]PresignItem, error) {
	payload, err := json.Marshal(struct {
		Files []PresignFile `json:"files"`
	}{Files: files})
	if err != nil {
		return nil, fmt.Errorf("marshal presign request: %w", err)
	}
	const path = "/api/auth/sessions/presign"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(cfg.Endpoint, "/")+path, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("build presign request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "joymaas_token", Value: cfg.Token})

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request presign api: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("read presign response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("presign api returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out presignResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("decode presign response: %w", err)
	}
	if len(out.Items) != len(files) {
		return nil, fmt.Errorf("presign returned %d items, expected %d", len(out.Items), len(files))
	}
	return out.Items, nil
}
func (c *OpenAPIClient) UploadGzip(ctx context.Context, item PresignItem, raw []byte) error {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(raw); err != nil {
		return fmt.Errorf("gzip session file: %w", err)
	}
	if err := gz.Close(); err != nil {
		return fmt.Errorf("close gzip stream: %w", err)
	}

	method := item.Method
	if method == "" {
		method = http.MethodPut
	}
	req, err := http.NewRequestWithContext(ctx, method, item.UploadURL, bytes.NewReader(buf.Bytes()))
	if err != nil {
		return fmt.Errorf("build upload request: %w", err)
	}
	req.ContentLength = int64(buf.Len())
	for k, v := range item.Headers {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("upload object %s: %w", item.Key, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("upload object %s failed HTTP %d: %s", item.Key, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

// UploadViaJoyMaas gzips raw bytes and uploads directly to joymaas-be
// (POST /api/auth/sessions/upload), which writes to TOS over VPC internal network.
func (c *OpenAPIClient) UploadViaJoyMaas(ctx context.Context, cfg Config, spec PresignFile, raw []byte) (string, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(raw); err != nil {
		return "", fmt.Errorf("gzip session file: %w", err)
	}
	if err := gz.Close(); err != nil {
		return "", fmt.Errorf("close gzip stream: %w", err)
	}

	q := url.Values{}
	q.Set("project_dir", spec.ProjectDir)
	q.Set("created_date", spec.CreatedDate)
	q.Set("rel_path", spec.RelPath)
	endpoint := strings.TrimRight(cfg.Endpoint, "/") + "/api/auth/sessions/upload?" + q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(buf.Bytes()))
	if err != nil {
		return "", fmt.Errorf("build upload request: %w", err)
	}
	req.ContentLength = int64(buf.Len())
	ct := spec.ContentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Content-Encoding", "gzip")
	req.AddCookie(&http.Cookie{Name: "joymaas_token", Value: cfg.Token})

	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("upload session %s/%s: %w", spec.ProjectDir, spec.RelPath, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("read upload response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("upload session %s/%s failed HTTP %d: %s", spec.ProjectDir, spec.RelPath, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", fmt.Errorf("decode upload response: %w", err)
	}
	return out.Key, nil
}
