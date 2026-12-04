package workbench

import (
	"encoding/json"
	"errors"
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
	// Without the desktop window's trusted-view proof, no account identity.
	if !strings.Contains(rr2.Body.String(), `"account":null`) {
		t.Fatalf("untrusted view received account identity: %s", rr2.Body.String())
	}
	// The desktop window derives the Cage account from JoyMaaS: md5("88").
	s.desktopEntry, s.token = true, "controller-token"
	trusted := httptest.NewRequest(http.MethodGet, "/api/client/joymaas-auth", nil)
	trusted.AddCookie(&http.Cookie{Name: s.cookieName() + "-desktop", Value: trustedViewProof(s.token)})
	rr2b := httptest.NewRecorder()
	s.getJoyMaasAuth(rr2b, trusted)
	if !strings.Contains(rr2b.Body.String(), `"account":{"password":"2a38a4a9316c49e5a833517c45d31070","username":"Eric"}`) {
		t.Fatalf("trusted view account identity missing: %s", rr2b.Body.String())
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

func TestJoyMaasOAuthPendingLifecycle(t *testing.T) {
	t.Setenv("CAGE_JOYMAAS_ENDPOINT", "https://joymaas.example")
	s := &Server{profile: t.TempDir(), origin: "http://localhost:18999"}
	var openedURL string
	s.joyMaasAuth.openBrowser = func(u string) error {
		openedURL = u
		return errors.New("no browser")
	}
	authStatus := func() map[string]any {
		t.Helper()
		rr := httptest.NewRecorder()
		s.getJoyMaasAuth(rr, httptest.NewRequest(http.MethodGet, "/api/client/joymaas-auth", nil))
		var out map[string]any
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Fatalf("status body: %v", err)
		}
		return out
	}
	start := func() map[string]any {
		t.Helper()
		rr := httptest.NewRecorder()
		s.startJoyMaasAuth(rr, httptest.NewRequest(http.MethodPost, "/api/client/joymaas-auth/start", nil))
		var out map[string]any
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Fatalf("start body: %v", err)
		}
		return out
	}

	// A browser that cannot be opened is reported so the gate can show the link.
	started := start()
	if started["browser_opened"] != false || started["auth_url"] != openedURL || started["pending_until"] == nil {
		t.Fatalf("start reply = %+v", started)
	}
	if st := authStatus(); st["pending"] != true || st["pending_until"] == nil {
		t.Fatalf("pending status = %+v", st)
	}

	// Cancel abandons the request: a late callback for it is refused.
	state := mustQuery(t, openedURL, "client_state")
	s.cancelJoyMaasAuth(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/client/joymaas-auth/cancel", nil))
	if st := authStatus(); st["pending"] != false || st["error"] != "" {
		t.Fatalf("after cancel = %+v", st)
	}
	rr := httptest.NewRecorder()
	s.callbackJoyMaasAuth(rr, httptest.NewRequest(http.MethodGet, "/api/client/joymaas-auth/callback?code=x&state="+url.QueryEscape(state), nil))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("callback after cancel = %d", rr.Code)
	}

	// An expired request stops pending and tells the gate why, once.
	start()
	s.joyMaasAuth.mu.Lock()
	s.joyMaasAuth.pendingUntil = time.Now().Add(-time.Second)
	s.joyMaasAuth.mu.Unlock()
	if st := authStatus(); st["pending"] != false || st["error"] != "登录请求已超时，请重新登录" {
		t.Fatalf("expired status = %+v", st)
	}

	// The identity provider reporting a denial ends the request with a reason.
	start()
	state = mustQuery(t, openedURL, "client_state")
	rr = httptest.NewRecorder()
	s.callbackJoyMaasAuth(rr, httptest.NewRequest(http.MethodGet, "/api/client/joymaas-auth/callback?error=access_denied&state="+url.QueryEscape(state), nil))
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "登录已取消") {
		t.Fatalf("denied callback = %d %s", rr.Code, rr.Body.String())
	}
	if st := authStatus(); st["pending"] != false || st["error"] != "已在浏览器中取消 JoyMaaS 登录" {
		t.Fatalf("denied status = %+v", st)
	}
}

func TestJoyMaasCallbackPageEscapesUser(t *testing.T) {
	var b strings.Builder
	page := joyMaasCallbackPage{OK: true, Title: "登录成功", Body: "ok", User: `<script>x</script>`, Email: "a@b.c"}
	if err := joyMaasCallbackTemplate.Execute(&b, page); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if strings.Contains(out, "<script>x") || !strings.Contains(out, "&lt;script&gt;") || !strings.Contains(out, `class="ok"`) {
		t.Fatalf("unexpected page: %s", out)
	}
	if got := (joyMaasCallbackPage{User: "eric"}).Initial(); got != "E" {
		t.Fatalf("Initial = %q", got)
	}
}

func mustQuery(t *testing.T, raw, key string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get(key)
}
