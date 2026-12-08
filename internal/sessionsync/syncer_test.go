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
	var gotUploadCookie string
	var uploadedKey, uploadedBody string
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
		case r.URL.Path == "/api/auth/sessions/upload":
			c, err := r.Cookie("joymaas_token")
			if err != nil {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			gotUploadCookie = c.Value
			if r.Header.Get("Content-Encoding") != "gzip" {
				http.Error(w, "missing gzip", http.StatusBadRequest)
				return
			}
			gz, err := gzip.NewReader(r.Body)
			if err != nil {
				http.Error(w, "bad gzip", http.StatusBadRequest)
				return
			}
			raw, _ := io.ReadAll(gz)
			_ = gz.Close()
			uploadedBody = string(raw)
			q := r.URL.Query()
			uploadedKey = fmt.Sprintf("cage-sessions/77/%s/%s/%s", q.Get("created_date"), q.Get("project_dir"), q.Get("rel_path"))
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"key": uploadedKey})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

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
	if res.Uploaded != 1 || !refreshed || gotUploadCookie != "jwt-fresh" || uploadedBody != sessionBody {
		t.Fatalf("res=%+v refreshed=%v cookie=%q body=%q", res, refreshed, gotUploadCookie, uploadedBody)
	}
	if uploadedKey != "cage-sessions/77/2026-12-04/-Users-eric-demo/sess-1.jsonl" {
		t.Fatalf("unexpected uploadedKey=%q", uploadedKey)
	}
	stored, _ := LoadConfig(profileDir)
	if stored.Token != "jwt-fresh" || !stored.Enabled || stored.IntervalSeconds != 300 {
		t.Fatalf("stored config mismatch: %+v", stored)
	}
}

// buildTestGeminiDB creates a real Antigravity-format SQLite .db file (optionally in WAL mode)
// using Python's built-in sqlite3 so tests have zero CGO/sqlite driver dependencies.
func buildTestGeminiDB(t *testing.T, dbPath string, convID string, createdSec int64, includeThirdStep bool, walMode bool) {
	t.Helper()
	script := `
import sqlite3, struct, sys

db_path = sys.argv[1]
conv_id = sys.argv[2]
created_sec = int(sys.argv[3])
include_third = sys.argv[4] == "1"
wal_mode = sys.argv[5] == "1"

def varint(v):
    out = bytearray()
    while True:
        b = v & 0x7F
        v >>= 7
        if v:
            out.append(b | 0x80)
        else:
            out.append(b)
            return bytes(out)

def f_varint(num, v):
    return varint((num << 3) | 0) + varint(v)

def f_bytes(num, data):
    if isinstance(data, str):
        data = data.encode("utf-8")
    return varint((num << 3) | 2) + varint(len(data)) + data

def ts_msg(sec, nanos=0):
    return f_varint(1, sec) + f_varint(2, nanos)

conn = sqlite3.connect(db_path)
if wal_mode:
    conn.execute("PRAGMA journal_mode=WAL")
    conn.execute("PRAGMA wal_autocheckpoint=0")

conn.executescript("""
CREATE TABLE IF NOT EXISTS trajectory_meta (
    trajectory_id text PRIMARY KEY,
    cascade_id text,
    trajectory_type integer,
    source integer
);
CREATE TABLE IF NOT EXISTS steps (
    idx integer PRIMARY KEY,
    step_type integer NOT NULL DEFAULT 0,
    status integer NOT NULL DEFAULT 0,
    has_subtrajectory numeric NOT NULL DEFAULT false,
    metadata blob,
    error_details blob,
    permissions blob,
    task_details blob,
    render_info blob,
    step_payload blob,
    step_format integer NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS trajectory_metadata_blob (
    id text DEFAULT "main" PRIMARY KEY,
    data blob
);
""")

traj_id = "019c68d0-a242-4c2e-88de-bf2ed579130d"
conn.execute("INSERT OR REPLACE INTO trajectory_meta VALUES (?, ?, 4, 1)", (traj_id, conv_id))

repo_msg = f_bytes(1, "aiforge/joey") + f_bytes(2, "git@example.com:aiforge/joey.git")
ws_msg = f_bytes(1, "file:///Users/eric/GoProject/joy-workshop") + f_bytes(3, repo_msg) + f_bytes(4, "dev")
traj_blob = f_bytes(1, ws_msg) + f_bytes(2, ts_msg(created_sec, 141089000)) + f_bytes(6, conv_id)
conn.execute("INSERT OR REPLACE INTO trajectory_metadata_blob VALUES ('main', ?)", (traj_blob,))

# Step 0: user_input (type 14)
meta0 = f_bytes(1, ts_msg(created_sec + 1, 273000000)) + f_varint(3, 4) + f_bytes(12, "inv-1") + f_bytes(35, "step-0")
ui_body = f_bytes(2, "hello gemini") + f_bytes(19, "msg-user-0")
payload0 = f_varint(1, 14) + f_varint(4, 3) + f_bytes(5, meta0) + f_bytes(19, ui_body)
conn.execute("INSERT OR REPLACE INTO steps(idx, step_type, status, metadata, step_payload, step_format) VALUES (0, 14, 3, ?, ?, 0)", (meta0, payload0))

# Step 1: planner_response (type 15) with usage + tool_call
usage1 = (
    f_varint(1, 1532)
    + f_varint(2, 16029)
    + f_varint(3, 26)
    + f_varint(5, 1000)
    + f_bytes(7, "resp-1")
    + f_varint(9, 16)
    + f_varint(10, 10)
)
meta1 = (
    f_bytes(1, ts_msg(created_sec + 2, 0))
    + f_varint(3, 2)
    + f_bytes(6, ts_msg(created_sec + 3, 0))
    + f_bytes(8, ts_msg(created_sec + 4, 0))
    + f_bytes(9, usage1)
    + f_varint(11, 1532)
    + f_bytes(12, "inv-1")
    + f_bytes(35, "resp-1")
)
tc1 = f_bytes(1, "call_1") + f_bytes(2, "run_command") + f_bytes(3, '{"CommandLine":"ls"}')
pr_body = (
    f_bytes(1, "Hello! How can I help you today?")
    + f_bytes(3, "User greeted me.")
    + f_bytes(6, "resp-1")
    + f_bytes(7, tc1)
    + f_bytes(11, ts_msg(1, 250000000))
    + f_bytes(15, "resp-1")
)
payload1 = f_varint(1, 15) + f_varint(4, 3) + f_bytes(5, meta1) + f_bytes(20, pr_body)
conn.execute("INSERT OR REPLACE INTO steps(idx, step_type, status, metadata, step_payload, step_format) VALUES (1, 15, 3, ?, ?, 0)", (meta1, payload1))

if include_third:
    # Step 2: tool_result (type 132) added in a later hour (+4 hours)
    later = created_sec + 4 * 3600
    meta2 = (
        f_bytes(1, ts_msg(later, 0))
        + f_varint(3, 2)
        + f_bytes(4, tc1)
        + f_bytes(8, ts_msg(later + 1, 0))
        + f_bytes(12, "inv-1")
        + f_bytes(35, "step-2")
    )
    res2 = f_bytes(1, "file1.go\nfile2.go") + f_bytes(6, f_bytes(1, "type.googleapis.com/exa.cortex.core.tools.RunCommand"))
    tool_body = f_bytes(2, res2)
    payload2 = f_varint(1, 132) + f_varint(4, 3) + f_bytes(5, meta2) + f_bytes(140, tool_body)
    conn.execute("INSERT OR REPLACE INTO steps(idx, step_type, status, metadata, step_payload, step_format) VALUES (2, 132, 3, ?, ?, 0)", (meta2, payload2))

conn.commit()
conn.close()
`
	flagThird := "0"
	if includeThirdStep {
		flagThird = "1"
	}
	flagWAL := "0"
	if walMode {
		flagWAL = "1"
	}
	cmd := exec.Command("python3", "-I", "-c", script, dbPath, convID, fmt.Sprintf("%d", createdSec), flagThird, flagWAL)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("buildTestGeminiDB failed: %v\n%s", err, string(out))
	}
}

func TestGeminiGuestScanAndSyncDateHourJSON(t *testing.T) {
	fakeHome := t.TempDir()
	profileDir := t.TempDir()

	// Create both a Claude session and a Gemini Antigravity .db session.
	claudeDir := filepath.Join(fakeHome, ".claude", "projects", "-Users-eric-demo")
	geminiDir := filepath.Join(fakeHome, ".gemini", "antigravity", "conversations")
	for _, d := range []string{claudeDir, geminiDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	claudePath := filepath.Join(claudeDir, "claude-1.jsonl")
	claudeBody := `{"type":"user","timestamp":"2026-12-07T02:00:00Z","message":{"content":"hi"}}` + "\n"
	if err := os.WriteFile(claudePath, []byte(claudeBody), 0o600); err != nil {
		t.Fatal(err)
	}

	convID := "ac281f34-e46d-44bc-83d2-0d52fb933b9c"
	geminiDBPath := filepath.Join(geminiDir, convID+".db")
	// 2026-12-07T11:54:51Z -> 2026-12-07 19:54:51 Asia/Shanghai (date=2026-12-07, hour=19)
	createdAt := time.Date(2026, 12, 7, 11, 54, 51, 0, time.UTC)
	buildTestGeminiDB(t, geminiDBPath, convID, createdAt.Unix(), false, true)

	// Symlink and non-db files in geminiDir should be ignored.
	_ = os.Symlink("/etc/hosts", filepath.Join(geminiDir, "evil.db"))
	_ = os.WriteFile(filepath.Join(geminiDir, "ignore.tmp"), []byte("x"), 0o600)

	old := time.Date(2026, 12, 7, 1, 0, 0, 0, time.UTC)
	for _, p := range []string{claudePath, geminiDBPath, geminiDBPath + "-wal", geminiDBPath + "-shm"} {
		_ = os.Chtimes(p, old, old)
	}

	var mu sync.Mutex
	uploaded := map[string]string{}
	contentTypes := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/auth/sessions/upload" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Content-Encoding") != "gzip" {
			http.Error(w, "missing gzip", http.StatusBadRequest)
			return
		}
		gz, err := gzip.NewReader(r.Body)
		if err != nil {
			http.Error(w, "bad gzip", http.StatusBadRequest)
			return
		}
		raw, _ := io.ReadAll(gz)
		_ = gz.Close()
		q := r.URL.Query()
		key := fmt.Sprintf("cage-sessions/77/%s/%s/%s", q.Get("created_date"), q.Get("project_dir"), q.Get("rel_path"))
		mu.Lock()
		uploaded[key] = string(raw)
		contentTypes[key] = r.Header.Get("Content-Type")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"key": key})
	}))
	defer srv.Close()

	cfg, err := SaveConfig(profileDir, Config{
		Endpoint:        srv.URL,
		Token:           "jwt-valid",
		TokenExpiresAt:  time.Now().Add(20 * 24 * time.Hour),
		UserID:          77,
		CooldownSeconds: 30,
	})
	if err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	syncer := NewSyncer(profileDir, NewGuestSource(localHomeGuestRunner{home: fakeHome}), NewOpenAPIClient(srv.Client()))
	res, err := syncer.SyncOnce(context.Background(), cfg, false)
	if err != nil {
		t.Fatalf("first SyncOnce: %v", err)
	}
	if res.Scanned != 2 || res.Uploaded != 2 || res.Skipped != 0 {
		t.Fatalf("first result = %+v, want scanned=2 uploaded=2 skipped=0", res)
	}

	wantGeminiKey := "cage-sessions/77/2026-12-07/gemini/19/" + convID + ".json"
	wantClaudeKey := "cage-sessions/77/2026-12-07/-Users-eric-demo/claude-1.jsonl"

	mu.Lock()
	geminiRaw, ok := uploaded[wantGeminiKey]
	geminiCT := contentTypes[wantGeminiKey]
	claudeGot := uploaded[wantClaudeKey]
	mu.Unlock()

	if !ok {
		t.Fatalf("missing uploaded gemini key %q; got keys: %v", wantGeminiKey, uploaded)
	}
	if geminiCT != "application/json" {
		t.Fatalf("gemini Content-Type = %q, want application/json", geminiCT)
	}
	if claudeGot != claudeBody {
		t.Fatalf("claude body mismatch")
	}

	var steps []map[string]any
	if err := json.Unmarshal([]byte(geminiRaw), &steps); err != nil {
		t.Fatalf("uploaded gemini payload is not a JSON array: %v\nraw=%s", err, geminiRaw)
	}
	if len(steps) != 2 {
		t.Fatalf("parsed step count = %d, want 2", len(steps))
	}
	if steps[0]["step_type"] != "user_input" || steps[0]["role"] != "user" || steps[0]["content"] != "hello gemini" {
		t.Fatalf("unexpected step 0: %+v", steps[0])
	}
	if steps[0]["workspace"] != "file:///Users/eric/GoProject/joy-workshop" || steps[0]["git_branch"] != "dev" {
		t.Fatalf("unexpected workspace metadata in step 0: %+v", steps[0])
	}
	if steps[1]["step_type"] != "planner_response" || steps[1]["content"] != "Hello! How can I help you today?" || steps[1]["thinking"] != "User greeted me." {
		t.Fatalf("unexpected step 1: %+v", steps[1])
	}
	usage, _ := steps[1]["usage"].(map[string]any)
	if usage["input_tokens"] != float64(16029) || usage["output_tokens"] != float64(26) || usage["cache_read_tokens"] != float64(1000) {
		t.Fatalf("unexpected usage in step 1: %+v", usage)
	}

	// Second run with no changes should skip both files without re-uploading.
	res2, err := syncer.SyncOnce(context.Background(), cfg, false)
	if err != nil {
		t.Fatalf("second SyncOnce: %v", err)
	}
	if res2.Uploaded != 0 || res2.Skipped != 2 {
		t.Fatalf("second result = %+v, want uploaded=0 skipped=2", res2)
	}

	// Append a 3rd step in a later hour (+4h): should stay in original 19/ hour bucket and overwrite.
	buildTestGeminiDB(t, geminiDBPath, convID, createdAt.Unix(), true, true)
	res3, err := syncer.SyncOnce(context.Background(), cfg, false)
	if err != nil {
		t.Fatalf("third SyncOnce (cooldown): %v", err)
	}
	if res3.Uploaded != 0 {
		t.Fatalf("expected cooldown to defer recent gemini write, got %+v", res3)
	}
	res4, err := syncer.SyncOnce(context.Background(), cfg, true)
	if err != nil {
		t.Fatalf("fourth SyncOnce (force): %v", err)
	}
	if res4.Uploaded != 1 {
		t.Fatalf("expected forced upload of 1 updated gemini session, got %+v", res4)
	}
	mu.Lock()
	if len(uploaded) != 2 {
		t.Fatalf("expected update to overwrite same hour bucket (total keys=2), got %d keys", len(uploaded))
	}
	updatedRaw := uploaded[wantGeminiKey]
	mu.Unlock()
	var updatedSteps []map[string]any
	if err := json.Unmarshal([]byte(updatedRaw), &updatedSteps); err != nil {
		t.Fatalf("unmarshal updated gemini json: %v", err)
	}
	if len(updatedSteps) != 3 || updatedSteps[2]["step_type"] != "tool_result" || updatedSteps[2]["tool_name"] != "run_command" || updatedSteps[2]["tool_output"] != "file1.go\nfile2.go" {
		t.Fatalf("unexpected updated steps: %+v", updatedSteps)
	}
}

func TestLocalGeminiSource(t *testing.T) {
	geminiDir := t.TempDir()
	convID := "local-conv-1"
	dbPath := filepath.Join(geminiDir, convID+".db")
	createdAt := time.Date(2026, 12, 7, 16, 15, 0, 0, time.UTC) // 2026-12-08 00:15 CST!
	buildTestGeminiDB(t, dbPath, convID, createdAt.Unix(), false, false)

	src := NewLocalGeminiSource(geminiDir)
	entries, err := src.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(entries) != 1 || !entries[0].isGemini() || entries[0].ProjectDir != "gemini" || entries[0].RelPath != convID+".json" {
		t.Fatalf("unexpected entries: %+v", entries)
	}
	raw, err := src.Read(context.Background(), entries[0])
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	date, rel := resolveUploadBucket(entries[0], raw)
	// 2026-12-07T16:15:00Z == 2026-12-08 00:15:00 CST (+08:00)
	if date != "2026-12-08" || rel != "00/"+convID+".json" {
		t.Fatalf("resolveUploadBucket = (%q, %q), want (2026-12-08, 00/%s.json)", date, rel, convID)
	}
}
