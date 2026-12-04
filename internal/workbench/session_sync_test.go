package workbench

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/sessionsync"
)

func TestSessionSyncHTTPConfigRoundTrip(t *testing.T) {
	profile := t.TempDir()
	s := &Server{profile: profile}

	putReq := httptest.NewRequest(http.MethodPut, "/api/session-sync", strings.NewReader(`{
		"enabled": true,
		"endpoint": "https://maas.example.com/",
		"ak": "ak-cage",
		"sk": "sk-super-secret",
		"user_id": 1001,
		"interval_seconds": 180
	}`))
	putReq.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	s.putSessionSync(rr, putReq)
	if rr.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, want 200 (body=%s)", rr.Code, rr.Body.String())
	}
	if strings.Contains(rr.Body.String(), "sk-super-secret") {
		t.Fatalf("response leaked SK: %s", rr.Body.String())
	}

	// Update interval without resending SK; existing SK must be preserved.
	putReq2 := httptest.NewRequest(http.MethodPut, "/api/session-sync", strings.NewReader(`{
		"enabled": true,
		"endpoint": "https://maas.example.com",
		"ak": "ak-cage",
		"sk": "",
		"user_id": 1001,
		"interval_seconds": 300
	}`))
	putReq2.Header.Set("Content-Type", "application/json")
	rr2 := httptest.NewRecorder()
	s.putSessionSync(rr2, putReq2)
	if rr2.Code != http.StatusOK {
		t.Fatalf("second PUT status = %d, want 200 (body=%s)", rr2.Code, rr2.Body.String())
	}

	getReq := httptest.NewRequest(http.MethodGet, "/api/session-sync", nil)
	rr3 := httptest.NewRecorder()
	s.getSessionSync(rr3, getReq)
	if rr3.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200", rr3.Code)
	}
	var resp struct {
		Config sessionsync.PublicConfig `json:"config"`
	}
	if err := json.Unmarshal(rr3.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !resp.Config.Enabled || !resp.Config.HasSK || resp.Config.UserID != 1001 || resp.Config.IntervalSeconds != 300 {
		t.Fatalf("unexpected public config: %+v", resp.Config)
	}
	stored, err := sessionsync.LoadConfig(profile)
	if err != nil || stored.SK != "sk-super-secret" {
		t.Fatalf("stored SK = %q (err=%v), want sk-super-secret", stored.SK, err)
	}
}

func TestJoyMaasOAuthStartCallbackAndAuthPush(t *testing.T) {
	profile := t.TempDir()

	joymaas := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/auth/client/exchange" {
			http.NotFound(w, r)
			return
		}
		var req struct {
			Code string `json:"code"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Code != "one-time-code-123" {
			http.Error(w, "invalid code", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token":      "jwt-from-oauth",
			"expires_at": time.Now().Add(30 * 24 * time.Hour).UTC(),
			"user":       map[string]any{"id": 88, "name": "Eric", "email": "eric@123u.com"},
		})
	}))
	defer joymaas.Close()

	t.Setenv("CAGE_JOYMAAS_ENDPOINT", joymaas.URL)
	s := &Server{profile: profile, origin: "http://localhost:18999"}
	var openedURL string
	s.joyMaasAuth.openBrowser = func(u string) error {
		openedURL = u
		return nil
	}
	s.joyMaasAuth.client = sessionsync.NewOpenAPIClient(joymaas.Client())

	// Initially unauthenticated.
	rr0 := httptest.NewRecorder()
	s.getJoyMaasAuth(rr0, httptest.NewRequest(http.MethodGet, "/api/client/joymaas-auth", nil))
	if rr0.Code != http.StatusOK || !strings.Contains(rr0.Body.String(), `"authenticated":false`) {
		t.Fatalf("initial status = %d body=%s", rr0.Code, rr0.Body.String())
	}

	// Start OAuth.
	rr1 := httptest.NewRecorder()
	s.startJoyMaasAuth(rr1, httptest.NewRequest(http.MethodPost, "/api/client/joymaas-auth/start", nil))
	if rr1.Code != http.StatusOK || openedURL == "" {
		t.Fatalf("start status = %d openedURL=%q", rr1.Code, openedURL)
	}
	parsed, err := url.Parse(openedURL)
	if err != nil {
		t.Fatalf("parse openedURL: %v", err)
	}
	state := parsed.Query().Get("client_state")
	if state == "" || parsed.Query().Get("client_callback") != "http://localhost:18999/api/client/joymaas-auth/callback" {
		t.Fatalf("unexpected oauth query: %s", parsed.RawQuery)
	}

	// Callback with wrong state rejected.
	rrBad := httptest.NewRecorder()
	s.callbackJoyMaasAuth(rrBad, httptest.NewRequest(http.MethodGet, "/api/client/joymaas-auth/callback?code=one-time-code-123&state=wrong", nil))
	if rrBad.Code != http.StatusBadRequest {
		t.Fatalf("wrong state status = %d, want 400", rrBad.Code)
	}

	// Callback with valid state succeeds and persists token.
	rrOK := httptest.NewRecorder()
	s.callbackJoyMaasAuth(rrOK, httptest.NewRequest(http.MethodGet, "/api/client/joymaas-auth/callback?code=one-time-code-123&state="+url.QueryEscape(state), nil))
	if rrOK.Code != http.StatusOK {
		t.Fatalf("callback status = %d, want 200 body=%s", rrOK.Code, rrOK.Body.String())
	}

	// Now authenticated, and token must never appear in GET response.
	rr2 := httptest.NewRecorder()
	s.getJoyMaasAuth(rr2, httptest.NewRequest(http.MethodGet, "/api/client/joymaas-auth", nil))
	if rr2.Code != http.StatusOK || !strings.Contains(rr2.Body.String(), `"authenticated":true`) || strings.Contains(rr2.Body.String(), "jwt-from-oauth") {
		t.Fatalf("post-login status = %d body=%s", rr2.Code, rr2.Body.String())
	}

	// Push to remote/local target via PUT /api/session-sync/auth.
	remoteProfile := t.TempDir()
	remoteSrv := &Server{profile: remoteProfile}
	pushReq := httptest.NewRequest(http.MethodPut, "/api/session-sync/auth", strings.NewReader(`{
		"endpoint": "`+joymaas.URL+`",
		"token": "jwt-from-oauth",
		"token_expires_at": "`+time.Now().Add(30*24*time.Hour).UTC().Format(time.RFC3339)+`",
		"user_id": 88,
		"user_name": "Eric",
		"user_email": "eric@123u.com"
	}`))
	pushReq.Header.Set("Content-Type", "application/json")
	rrPush := httptest.NewRecorder()
	remoteSrv.putSessionSyncAuth(rrPush, pushReq)
	if rrPush.Code != http.StatusOK {
		t.Fatalf("push auth status = %d body=%s", rrPush.Code, rrPush.Body.String())
	}
	remoteCfg, err := sessionsync.LoadConfig(remoteProfile)
	if err != nil || remoteCfg.Token != "jwt-from-oauth" || remoteCfg.UserID != 88 || !remoteCfg.Enabled || remoteCfg.IntervalSeconds != 300 {
		t.Fatalf("remote saved config mismatch: %+v err=%v", remoteCfg, err)
	}
}
