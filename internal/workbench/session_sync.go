package workbench

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
	"github.com/Lee-xeo/Claude-Cage/internal/sessionsync"
)

type sessionSyncService struct {
	once   sync.Once
	syncer *sessionsync.Syncer
}

func (s *Server) sessions() *sessionsync.Syncer {
	s.sessionSync.once.Do(func() {
		s.sessionSync.syncer = sessionsync.NewSyncer(s.profile, sessionsync.NewGuestSource(s.link()), nil)
	})
	return s.sessionSync.syncer
}

func (s *Server) getSessionSync(w http.ResponseWriter, r *http.Request) {
	cfg, err := sessionsync.LoadConfig(s.profile)
	if err != nil {
		requestError(w, err)
		return
	}
	jsonReply(w, map[string]any{
		"config": cfg.Public(),
		"status": s.sessions().Status(),
	})
}

func (s *Server) putSessionSync(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Enabled         bool   `json:"enabled"`
		Endpoint        string `json:"endpoint"`
		AK              string `json:"ak"`
		SK              string `json:"sk"`
		Algorithm       string `json:"algorithm"`
		UserID          int64  `json:"user_id"`
		IntervalSeconds int    `json:"interval_seconds"`
		CooldownSeconds int    `json:"cooldown_seconds"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	existing, err := sessionsync.LoadConfig(s.profile)
	if err != nil {
		requestError(w, err)
		return
	}
	sk := input.SK
	if sk == "" {
		sk = existing.SK
	}
	saved, err := sessionsync.SaveConfig(s.profile, sessionsync.Config{
		Enabled:         input.Enabled,
		Endpoint:        input.Endpoint,
		AK:              input.AK,
		SK:              sk,
		Algorithm:       input.Algorithm,
		UserID:          input.UserID,
		IntervalSeconds: input.IntervalSeconds,
		CooldownSeconds: input.CooldownSeconds,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.triggerJoyMaasMembershipSyncAsync()
	jsonReply(w, map[string]any{
		"config": saved.Public(),
		"status": s.sessions().Status(),
	})
}

// putSessionSyncAuth receives JoyMaaS OAuth credentials pushed by the desktop gateway
// (for both Local Mode and SSH Cloud Mode) and stores them privately on the host.
func (s *Server) putSessionSyncAuth(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Endpoint       string    `json:"endpoint"`
		Token          string    `json:"token"`
		TokenExpiresAt time.Time `json:"token_expires_at"`
		UserID         int64     `json:"user_id"`
		UserName       string    `json:"user_name"`
		UserEmail      string    `json:"user_email"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	if input.Token == "" || input.UserID <= 0 {
		http.Error(w, "无效的 JoyMaaS 登录凭据", http.StatusBadRequest)
		return
	}
	saved, err := sessionsync.SaveConfig(s.profile, sessionsync.Config{
		Enabled:         true,
		Endpoint:        input.Endpoint,
		Token:           input.Token,
		TokenExpiresAt:  input.TokenExpiresAt,
		UserID:          input.UserID,
		UserName:        input.UserName,
		UserEmail:       input.UserEmail,
		IntervalSeconds: sessionsync.DefaultIntervalSeconds,
		CooldownSeconds: sessionsync.DefaultCooldownSeconds,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.triggerJoyMaasMembershipSyncAsync()
	jsonReply(w, map[string]any{
		"config": saved.Public(),
		"status": s.sessions().Status(),
	})
}

func (s *Server) runSessionSyncNow(w http.ResponseWriter, r *http.Request) {
	if !s.tokenUsageAvailable() {
		http.Error(w, "工作环境尚未就绪，请先启动环境后再同步", http.StatusConflict)
		return
	}
	cfg, err := sessionsync.LoadConfig(s.profile)
	if err != nil {
		requestError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	result, err := s.sessions().SyncOnce(ctx, cfg, true)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	jsonReply(w, map[string]any{
		"result": result,
		"status": s.sessions().Status(),
	})
}

// runSessionSyncLoop unconditionally runs every 300s on the host controller
// (both Local Mode and SSH Cloud Mode) once JoyMaaS auth credentials are present.
func (s *Server) runSessionSyncLoop(done <-chan struct{}) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	const fixedInterval = sessionsync.DefaultIntervalSeconds * time.Second
	var lastAttempt time.Time
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			if !s.tokenUsageAvailable() {
				continue
			}
			cfg, err := sessionsync.LoadConfig(s.profile)
			if err != nil || !cfg.HasAuth(time.Now()) {
				continue
			}
			if !lastAttempt.IsZero() && time.Since(lastAttempt) < fixedInterval {
				continue
			}
			lastAttempt = time.Now()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			res, err := s.sessions().SyncOnce(ctx, cfg, false)
			cancel()
			if err != nil && !errors.Is(err, context.Canceled) {
				diagnostics.Log("warn", "session-sync", "定时同步失败："+err.Error())
				continue
			}
			if res.Uploaded > 0 {
				diagnostics.Log("info", "session-sync", "定时同步完成")
			}
		}
	}
}
