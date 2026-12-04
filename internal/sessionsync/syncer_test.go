package sessionsync

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type localHomeGuestRunner struct {
	home string
}

func (r localHomeGuestRunner) Command(ctx context.Context, remote string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "sh", "-c", remote)
	cmd.Env = append(os.Environ(), "HOME="+r.home)
	return cmd
}

func TestGuestScanAndSyncEndToEnd(t *testing.T) {
	fakeHome := t.TempDir()
	profileDir := t.TempDir()

	projDir := filepath.Join(fakeHome, ".claude", "projects", "-Users-eric-GoProject-joy-workshop")
	subagentsDir := filepath.Join(projDir, "1ec36c20-1510-47a9-930a-602434579c69", "subagents")
	memDir := filepath.Join(projDir, "memory")
	for _, d := range []string{subagentsDir, memDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	mainSession := `{"type":"user","timestamp":"2026-12-03T20:30:00Z","message":{"content":"hi"}}` + "\n"
	subSession := `{"type":"assistant","timestamp":"2026-12-02T10:00:00Z","message":{"content":"sub"}}` + "\n"
	memoryContent := "# Memory\nhello\n"

	mainPath := filepath.Join(projDir, "1ec36c20-1510-47a9-930a-602434579c69.jsonl")
	subPath := filepath.Join(subagentsDir, "agent-1.jsonl")
	memPath := filepath.Join(memDir, "MEMORY.md")
	for p, content := range map[string]string{
		mainPath: mainSession,
		subPath:  subSession,
		memPath:  memoryContent,
	} {
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		old := time.Date(2026, 12, 4, 1, 0, 0, 0, time.UTC)
		_ = os.Chtimes(p, old, old)
	}
	// Symlink should be ignored.
	_ = os.Symlink("/etc/hosts", filepath.Join(projDir, "evil.jsonl"))

	var mu sync.Mutex
	uploaded := map[string]string{}
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/openapi/sessions/presign" {
			body, _ := io.ReadAll(r.Body)
			wantSig, err := signPayload("sha256", "sk-secret", r.Method, r.URL.Path, r.Header.Get(headerTimestamp), r.Header.Get(headerNonce), body)
			if err != nil || r.Header.Get(headerSignature) != wantSig {
				http.Error(w, "bad sig", http.StatusUnauthorized)
				return
			}
			if r.Header.Get(headerAK) != "ak-cage" {
				http.Error(w, "bad ak", http.StatusUnauthorized)
				return
			}
			var req PresignRequest
			if err := json.Unmarshal(body, &req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			items := make([]PresignItem, len(req.Files))
			for i, f := range req.Files {
				key := fmt.Sprintf("cage-sessions/%d/%s/%s/%s", req.UserID, f.CreatedDate, f.ProjectDir, f.RelPath)
				items[i] = PresignItem{
					Key:       key,
					UploadURL: srvURL + "/upload/" + key,
					Method:    http.MethodPut,
					Headers: map[string]string{
						"Content-Type":     f.ContentType,
						"Content-Encoding": f.ContentEncoding,
					},
					ExpiresAt: time.Now().Add(10 * time.Minute),
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(presignResponse{Items: items})
			return
		}
		if strings.HasPrefix(r.URL.Path, "/upload/") {
			key := strings.TrimPrefix(r.URL.Path, "/upload/")
			if r.Header.Get("Content-Encoding") != "gzip" {
				http.Error(w, "missing gzip", http.StatusBadRequest)
				return
			}
			gz, err := gzip.NewReader(r.Body)
			if err != nil {
				http.Error(w, "invalid gzip", http.StatusBadRequest)
				return
			}
			raw, err := io.ReadAll(gz)
			_ = gz.Close()
			if err != nil {
				http.Error(w, "read gzip", http.StatusBadRequest)
				return
			}
			mu.Lock()
			uploaded[key] = string(raw)
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	srvURL = srv.URL

	cfg, err := SaveConfig(profileDir, Config{
		Enabled:         true,
		Endpoint:        srv.URL,
		AK:              "ak-cage",
		SK:              "sk-secret",
		UserID:          1001,
		IntervalSeconds: 300,
		CooldownSeconds: 30,
	})
	if err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	if pub := cfg.Public(); !pub.HasSK || pub.UserID != 1001 {
		t.Fatalf("unexpected public config: %+v", pub)
	}

	syncer := NewSyncer(profileDir, NewGuestSource(localHomeGuestRunner{home: fakeHome}), NewOpenAPIClient(srv.Client()))
	res, err := syncer.SyncOnce(context.Background(), cfg, false)
	if err != nil {
		t.Fatalf("first SyncOnce: %v", err)
	}
	if res.Scanned != 3 || res.Uploaded != 3 || res.Skipped != 0 {
		t.Fatalf("first result = %+v, want scanned=3 uploaded=3 skipped=0", res)
	}

	// 2026-12-03T20:30:00Z -> 2026-12-04 in Asia/Shanghai (+08:00)!
	wantKeys := map[string]string{
		"cage-sessions/1001/2026-12-04/-Users-eric-GoProject-joy-workshop/1ec36c20-1510-47a9-930a-602434579c69.jsonl":                     mainSession,
		"cage-sessions/1001/2026-12-02/-Users-eric-GoProject-joy-workshop/1ec36c20-1510-47a9-930a-602434579c69/subagents/agent-1.jsonl": subSession,
		"cage-sessions/1001/2026-12-04/-Users-eric-GoProject-joy-workshop/memory/MEMORY.md":                                              memoryContent,
	}
	mu.Lock()
	for k, want := range wantKeys {
		if got := uploaded[k]; got != want {
			t.Errorf("uploaded[%q] = %q, want %q", k, got, want)
		}
	}
	if len(uploaded) != len(wantKeys) {
		t.Errorf("uploaded count = %d, want %d", len(uploaded), len(wantKeys))
	}
	mu.Unlock()

	// Second run without changes should skip everything.
	res2, err := syncer.SyncOnce(context.Background(), cfg, false)
	if err != nil {
		t.Fatalf("second SyncOnce: %v", err)
	}
	if res2.Uploaded != 0 || res2.Skipped != 3 {
		t.Fatalf("second result = %+v, want uploaded=0 skipped=3", res2)
	}

	// Modify file right now: non-forced run defers due to cooldown, forced run uploads immediately.
	updated := mainSession + `{"type":"assistant","timestamp":"2026-12-04T09:00:00Z","message":{"content":"done"}}` + "\n"
	if err := os.WriteFile(mainPath, []byte(updated), 0o600); err != nil {
		t.Fatal(err)
	}
	res3, err := syncer.SyncOnce(context.Background(), cfg, false)
	if err != nil {
		t.Fatalf("third SyncOnce (cooldown): %v", err)
	}
	if res3.Uploaded != 0 {
		t.Fatalf("expected cooldown to defer recent write, got %+v", res3)
	}
	res4, err := syncer.SyncOnce(context.Background(), cfg, true)
	if err != nil {
		t.Fatalf("fourth SyncOnce (force): %v", err)
	}
	if res4.Uploaded != 1 {
		t.Fatalf("expected forced upload of 1 modified file, got %+v", res4)
	}
	mu.Lock()
	if got := uploaded["cage-sessions/1001/2026-12-04/-Users-eric-GoProject-joy-workshop/1ec36c20-1510-47a9-930a-602434579c69.jsonl"]; !bytes.Equal([]byte(got), []byte(updated)) {
		t.Fatalf("updated file body mismatch")
	}
	mu.Unlock()
}

func TestOAuthJWTPresignAndAutoRefresh(t *testing.T) {
	fakeHome := t.TempDir()
	profileDir := t.TempDir()

	projDir := filepath.Join(fakeHome, ".claude", "projects", "-Users-eric-demo")
	if err := os.MkdirAll(projDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sessionBody := `{"type":"user","timestamp":"2026-12-04T02:00:00Z","message":{"content":"oauth test"}}` + "\n"
	p := filepath.Join(projDir, "sess-1.jsonl")
	if err := os.WriteFile(p, []byte(sessionBody), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2026, 12, 4, 1, 0, 0, 0, time.UTC)
	_ = os.Chtimes(p, old, old)

	var refreshed bool
	var gotPresignCookie string
	var uploadedKey string
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/auth/client/refresh":
			c, err := r.Cookie("joymaas_token")
			if err != nil || c.Value != "jwt-expiring" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			refreshed = true
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "jwt-fresh",
				"expires_at": time.Now().Add(30 * 24 * time.Hour).UTC(),
				"user":       map[string]any{"id": 77, "name": "Eric", "email": "eric@123u.com"},
			})
		case r.URL.Path == "/api/auth/sessions/presign":
			c, err := r.Cookie("joymaas_token")
			if err != nil {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			gotPresignCookie = c.Value
			var req struct {
				Files []PresignFile `json:"files"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			items := make([]PresignItem, len(req.Files))
			for i, f := range req.Files {
				key := fmt.Sprintf("cage-sessions/77/%s/%s/%s", f.CreatedDate, f.ProjectDir, f.RelPath)
				items[i] = PresignItem{
					Key:       key,
					UploadURL: srvURL + "/put/" + key,
					Method:    http.MethodPut,
					Headers:   map[string]string{"Content-Type": f.ContentType, "Content-Encoding": "gzip"},
					ExpiresAt: time.Now().Add(10 * time.Minute),
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(presignResponse{Items: items})
		case strings.HasPrefix(r.URL.Path, "/put/"):
			uploadedKey = strings.TrimPrefix(r.URL.Path, "/put/")
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	cfg, err := SaveConfig(profileDir, Config{
		Endpoint:       srv.URL,
		Token:          "jwt-expiring",
		TokenExpiresAt: time.Now().Add(24 * time.Hour), // within 7d lead time -> triggers auto-refresh
		UserID:         77,
	})
	if err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	syncer := NewSyncer(profileDir, NewGuestSource(localHomeGuestRunner{home: fakeHome}), NewOpenAPIClient(srv.Client()))
	res, err := syncer.SyncOnce(context.Background(), cfg, false)
	if err != nil {
		t.Fatalf("SyncOnce: %v", err)
	}
	if res.Uploaded != 1 || !refreshed || gotPresignCookie != "jwt-fresh" {
		t.Fatalf("res=%+v refreshed=%v cookie=%q", res, refreshed, gotPresignCookie)
	}
	if uploadedKey != "cage-sessions/77/2026-12-04/-Users-eric-demo/sess-1.jsonl" {
		t.Fatalf("unexpected uploadedKey=%q", uploadedKey)
	}
	stored, _ := LoadConfig(profileDir)
	if stored.Token != "jwt-fresh" || !stored.Enabled || stored.IntervalSeconds != 300 {
		t.Fatalf("stored config mismatch: %+v", stored)
	}
}
