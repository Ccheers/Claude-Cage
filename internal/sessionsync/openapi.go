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

func (c *OpenAPIClient) Presign(ctx context.Context, cfg Config, files []PresignFile) ([]PresignItem, error) {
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
