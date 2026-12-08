package workbench

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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

const joyMaasAuthPendingTTL = 10 * time.Minute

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
	expired := s.joyMaasAuth.pendingState != "" && !pending
	if expired {
		// A login request left unanswered past its deadline can no longer
		// complete: drop it so the gate stops waiting and offers a retry.
		s.joyMaasAuth.pendingState = ""
		s.joyMaasAuth.pendingUntil = time.Time{}
		s.joyMaasAuth.lastError = "登录请求已超时，请重新登录"
	}
	var pendingUntil any
	if pending {
		pendingUntil = s.joyMaasAuth.pendingUntil.UTC()
	}
	lastErr := s.joyMaasAuth.lastError
	s.joyMaasAuth.mu.Unlock()
	if authenticated {
		lastErr = ""
	}

	var userPayload, account any
	if authenticated {
		userPayload = map[string]any{
			"id":    cfg.UserID,
			"name":  cfg.UserName,
			"email": cfg.UserEmail,
		}
	}
	// The desktop window signs in to the Cage account (local or cloud) with the
	// JoyMaaS identity instead of a typed password. Only the desktop entry's own
	// window receives it: cloud hosts also hold JoyMaaS credentials, and their
	// browser or paired-phone sessions must not unlock the account this way.
	if authenticated && s.desktopEntry && s.hasTrustedView(r) {
		account = map[string]any{
			"username": sessionsync.CageAccountName(cfg.UserName, cfg.UserEmail, cfg.UserID),
			"password": sessionsync.CageAccountPassword(cfg.UserID),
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
		"account":       account,
		"expires_at":    expiresAt,
		"pending":       pending,
		"pending_until": pendingUntil,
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

	until := time.Now().Add(joyMaasAuthPendingTTL)
	s.joyMaasAuth.mu.Lock()
	s.joyMaasAuth.pendingState = state
	s.joyMaasAuth.pendingUntil = until
	s.joyMaasAuth.lastError = ""
	opener := s.joyMaasAuth.openBrowser
	s.joyMaasAuth.mu.Unlock()
	if opener == nil {
		opener = openHostBrowser
	}
	browserOpened := true
	if err := opener(authURL); err != nil {
		browserOpened = false
		diagnostics.Log("warn", "joymaas-auth", "打开系统浏览器失败："+err.Error())
	}
	jsonReply(w, map[string]any{
		"auth_url":       authURL,
		"browser_opened": browserOpened,
		"pending_until":  until.UTC(),
	})
}

// cancelJoyMaasAuth abandons the in-flight login so a late browser callback
// for it is refused and the gate returns to its idle state.
func (s *Server) cancelJoyMaasAuth(w http.ResponseWriter, r *http.Request) {
	s.joyMaasAuth.mu.Lock()
	s.joyMaasAuth.pendingState = ""
	s.joyMaasAuth.pendingUntil = time.Time{}
	s.joyMaasAuth.lastError = ""
	s.joyMaasAuth.mu.Unlock()
	jsonReply(w, map[string]any{"ok": true})
}

func (s *Server) callbackJoyMaasAuth(w http.ResponseWriter, r *http.Request) {
	renderHTML := func(status int, page joyMaasCallbackPage) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.WriteHeader(status)
		page.OK = status == http.StatusOK
		if err := joyMaasCallbackTemplate.Execute(w, page); err != nil {
			diagnostics.Log("warn", "joymaas-auth", "渲染登录回调页面失败："+err.Error())
		}
	}

	code := strings.TrimSpace(r.URL.Query().Get("code"))
	state := strings.TrimSpace(r.URL.Query().Get("state"))
	idpError := strings.TrimSpace(r.URL.Query().Get("error"))

	s.joyMaasAuth.mu.Lock()
	expectedState := s.joyMaasAuth.pendingState
	until := s.joyMaasAuth.pendingUntil
	validState := expectedState != "" && state != "" && equalSecret(state, expectedState) && time.Now().Before(until)
	if validState {
		s.joyMaasAuth.pendingState = ""
		s.joyMaasAuth.pendingUntil = time.Time{}
		if idpError != "" {
			s.joyMaasAuth.lastError = "已在浏览器中取消 JoyMaaS 登录"
		}
	}
	s.joyMaasAuth.mu.Unlock()

	if validState && idpError != "" {
		diagnostics.Log("info", "joymaas-auth", "JoyMaaS 登录被拒绝或取消："+idpError)
		renderHTML(http.StatusBadRequest, joyMaasCallbackPage{
			Title: "登录已取消",
			Body:  "本次 JoyMaaS 登录未完成。请返回 Cage-Joey 重新点击登录。",
		})
		return
	}
	if !validState || code == "" {
		renderHTML(http.StatusBadRequest, joyMaasCallbackPage{
			Title: "登录链接已失效",
			Body:  "本次登录请求无效或已过期（可能已在应用中重新发起登录）。请返回 Cage-Joey 重新点击登录。",
		})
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
		renderHTML(http.StatusBadGateway, joyMaasCallbackPage{
			Title: "登录失败",
			Body:  "未能完成 JoyMaaS 登录校验，请返回 Cage-Joey 重试。",
		})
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
		renderHTML(http.StatusInternalServerError, joyMaasCallbackPage{
			Title: "保存失败",
			Body:  "登录成功但保存凭据失败，请检查本机权限后返回 Cage-Joey 重试。",
		})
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
	s.triggerJoyMaasMembershipSyncAsync()

	renderHTML(http.StatusOK, joyMaasCallbackPage{
		Title: "登录成功",
		Body:  "Cage-Joey 已完成 JoyMaaS 登录，现在可以关闭此页面并返回应用。",
		User:  joyMaasDisplayName(saved),
		Email: saved.UserEmail,
	})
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
