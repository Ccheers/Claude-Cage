package workbench

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
	"github.com/Lee-xeo/Claude-Cage/internal/remotehost"
	"github.com/Lee-xeo/Claude-Cage/internal/sessionsync"
)

type joyMaasAuthState struct {
	mu           sync.Mutex
	pendingState string
	pendingUntil time.Time
	lastError    string
	client       *sessionsync.OpenAPIClient
	openBrowser  func(string) error
}

func (a *joyMaasAuthState) apiClient() *sessionsync.OpenAPIClient {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.client == nil {
		a.client = sessionsync.NewOpenAPIClient(nil)
	}
	return a.client
}

func openHostBrowser(targetURL string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", targetURL).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", targetURL).Start()
	default:
		return exec.Command("xdg-open", targetURL).Start()
	}
}

func (s *Server) joyMaasEndpoint() string {
	if cfg, err := sessionsync.LoadConfig(s.profile); err == nil && cfg.Endpoint != "" {
		return cfg.Endpoint
	}
	return sessionsync.DefaultJoyMaasEndpoint()
}

func (s *Server) getJoyMaasAuth(w http.ResponseWriter, r *http.Request) {
	cfg, err := sessionsync.LoadConfig(s.profile)
	if err != nil {
		requestError(w, err)
		return
	}
	now := time.Now()
	authenticated := cfg.HasValidOAuth(now)
	s.joyMaasAuth.mu.Lock()
	pending := s.joyMaasAuth.pendingState != "" && now.Before(s.joyMaasAuth.pendingUntil)
	lastErr := s.joyMaasAuth.lastError
	s.joyMaasAuth.mu.Unlock()

	var userPayload any
	if authenticated {
		userPayload = map[string]any{
			"id":    cfg.UserID,
			"name":  cfg.UserName,
			"email": cfg.UserEmail,
		}
	}
	var expiresAt any
	if !cfg.TokenExpiresAt.IsZero() {
		expiresAt = cfg.TokenExpiresAt.UTC()
	}
	jsonReply(w, map[string]any{
		"authenticated": authenticated,
		"endpoint":      cfg.Endpoint,
		"user":          userPayload,
		"expires_at":    expiresAt,
		"pending":       pending,
		"error":         lastErr,
	})
}

func (s *Server) startJoyMaasAuth(w http.ResponseWriter, r *http.Request) {
	state := randomToken()
	endpoint := s.joyMaasEndpoint()
	callbackURL := strings.TrimRight(s.origin, "/") + "/api/client/joymaas-auth/callback"

	authURL := fmt.Sprintf(
		"%s/api/admin/auth/feishu/login?client_callback=%s&client_state=%s",
		strings.TrimRight(endpoint, "/"),
		url.QueryEscape(callbackURL),
		url.QueryEscape(state),
	)

	s.joyMaasAuth.mu.Lock()
	s.joyMaasAuth.pendingState = state
	s.joyMaasAuth.pendingUntil = time.Now().Add(10 * time.Minute)
	s.joyMaasAuth.lastError = ""
	opener := s.joyMaasAuth.openBrowser
	s.joyMaasAuth.mu.Unlock()
	if opener == nil {
		opener = openHostBrowser
	}
	if err := opener(authURL); err != nil {
		diagnostics.Log("warn", "joymaas-auth", "打开系统浏览器失败："+err.Error())
	}
	jsonReply(w, map[string]any{
		"auth_url": authURL,
	})
}

func (s *Server) callbackJoyMaasAuth(w http.ResponseWriter, r *http.Request) {
	renderHTML := func(status int, title, body string) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		fmt.Fprintf(w, `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>%s</title><style>body{font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0;background:#f5f6f8;color:#111}main{background:#fff;padding:32px 36px;border-radius:14px;box-shadow:0 6px 24px rgba(0,0,0,.08);max-width:420px;text-align:center}h1{font-size:20px;margin:0 0 10px}p{font-size:14px;color:#555;margin:0;line-height:1.6}</style></head><body><main><h1>%s</h1><p>%s</p></main></body></html>`,
			html.EscapeString(title), html.EscapeString(title), html.EscapeString(body))
	}

	code := strings.TrimSpace(r.URL.Query().Get("code"))
	state := strings.TrimSpace(r.URL.Query().Get("state"))

	s.joyMaasAuth.mu.Lock()
	expectedState := s.joyMaasAuth.pendingState
	until := s.joyMaasAuth.pendingUntil
	validState := expectedState != "" && state != "" && equalSecret(state, expectedState) && time.Now().Before(until)
	if validState {
		s.joyMaasAuth.pendingState = ""
		s.joyMaasAuth.pendingUntil = time.Time{}
	}
	s.joyMaasAuth.mu.Unlock()

	if !validState || code == "" {
		renderHTML(http.StatusBadRequest, "登录已失效", "本次登录请求无效或已过期，请返回 Cage-Joey 重新点击登录。")
		return
	}

	endpoint := s.joyMaasEndpoint()
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	tok, err := s.joyMaasAuth.apiClient().ExchangeOAuthCode(ctx, endpoint, code)
	if err != nil {
		s.joyMaasAuth.mu.Lock()
		s.joyMaasAuth.lastError = "JoyMaaS 登录校验失败，请重试"
		s.joyMaasAuth.mu.Unlock()
		diagnostics.Log("warn", "joymaas-auth", "交换 OAuth 凭据失败："+err.Error())
		renderHTML(http.StatusBadGateway, "登录失败", "未能完成 JoyMaaS 登录校验，请返回 Cage-Joey 重试。")
		return
	}

	saved, err := sessionsync.SaveConfig(s.profile, sessionsync.Config{
		Enabled:         true,
		Endpoint:        endpoint,
		Token:           tok.Token,
		TokenExpiresAt:  tok.ExpiresAt,
		UserID:          tok.User.ID,
		UserName:        tok.User.Name,
		UserEmail:       tok.User.Email,
		IntervalSeconds: sessionsync.DefaultIntervalSeconds,
		CooldownSeconds: sessionsync.DefaultCooldownSeconds,
	})
	if err != nil {
		s.joyMaasAuth.mu.Lock()
		s.joyMaasAuth.lastError = err.Error()
		s.joyMaasAuth.mu.Unlock()
		renderHTML(http.StatusInternalServerError, "保存失败", "登录成功但保存凭据失败，请检查本机权限后重试。")
		return
	}
	// Mirror credentials to the local full profile when running as desktop gateway
	// so Local Mode has the JoyMaaS token immediately.
	if s.desktopEntry && s.appUpdateConfigPath != "" {
		localProfile := filepath.Dir(s.appUpdateConfigPath)
		if localProfile != "" && localProfile != s.profile {
			_, _ = sessionsync.SaveConfig(localProfile, saved)
		}
	}

	s.joyMaasAuth.mu.Lock()
	s.joyMaasAuth.lastError = ""
	s.joyMaasAuth.mu.Unlock()

	// Propagate to currently active local or SSH remote environment if already connected.
	if s.remote != nil {
		if session, err := s.remote.activeSession(); err == nil && session != nil {
			go s.pushJoyMaasAuthToSession(session, saved)
		}
	}

	renderHTML(http.StatusOK, "JoyMaaS 登录成功", "已完成登录，可以关闭此页面并返回 Cage-Joey。")
}

func (s *Server) pushJoyMaasAuthToSession(session *remotehost.Session, cfg sessionsync.Config) {
	if session == nil || session.Client == nil || !cfg.HasValidOAuth(time.Now()) {
		return
	}
	body, err := json.Marshal(map[string]any{
		"endpoint":         cfg.Endpoint,
		"token":            cfg.Token,
		"token_expires_at": cfg.TokenExpiresAt.UTC(),
		"user_id":          cfg.UserID,
		"user_name":        cfg.UserName,
		"user_email":       cfg.UserEmail,
	})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, strings.TrimRight(session.Origin, "/")+"/api/session-sync/auth", bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := session.Client.Do(req)
	if err != nil {
		diagnostics.Log("warn", "joymaas-auth", "同步登录态到工作环境失败："+err.Error())
		return
	}
	defer resp.Body.Close()
}

func (s *Server) syncJoyMaasAuthToTarget(session *remotehost.Session) {
	cfg, err := sessionsync.LoadConfig(s.profile)
	if err != nil || !cfg.HasValidOAuth(time.Now()) {
		return
	}
	s.pushJoyMaasAuthToSession(session, cfg)
}
