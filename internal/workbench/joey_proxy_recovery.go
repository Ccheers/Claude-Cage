package workbench

import (
	"context"
	"os/exec"
	"os/user"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
	"github.com/Lee-xeo/Claude-Cage/internal/containerenv"
	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
	"github.com/Lee-xeo/Claude-Cage/internal/managedproxy"
)

const (
	joeyProxyRecoveryInterval = 15 * time.Second
	joeyProxyRecoveryBackoff  = 30 * time.Second
	joeyManualProxyStopReason = "内置代理已停止，外网保持关闭"
	joeyInitialGateReason     = "等待关键检查"
)

type joeyProxyRecoveryState struct {
	mu               sync.Mutex
	proxyRetryAt     time.Time
	gateCheckKey     string
	gateCheckRetryAt time.Time
}

var (
	joeyGOOS = func() string { return runtime.GOOS }
	joeyLingerCommand = func(ctx context.Context, args ...string) (string, error) {
		out, err := exec.CommandContext(ctx, "loginctl", args...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	joeyCurrentUsername = func() string {
		if current, err := user.Current(); err == nil && strings.TrimSpace(current.Username) != "" {
			return strings.TrimSpace(current.Username)
		}
		return ""
	}
	joeyContainerConfigured = containerenv.Configured
)

func (s *Server) runJoeyProxyRecoveryLoop(done <-chan struct{}) {
	ctx, cancel := context.WithCancel(s.lifetimeContext())
	go func() {
		select {
		case <-done:
			cancel()
		case <-ctx.Done():
		}
	}()
	defer cancel()

	s.ensureJoeyLinuxLinger(ctx)
	s.reconcileJoeyProxyRecovery(ctx)

	ticker := time.NewTicker(joeyProxyRecoveryInterval)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.reconcileJoeyProxyRecovery(ctx)
		}
	}
}

// ensureJoeyLinuxLinger tries once to enable systemd user lingering on Linux
// container hosts so cage-server and its managed proxy keep running after the
// last SSH session logs out. If polkit refuses, it records an actionable warning.
func (s *Server) ensureJoeyLinuxLinger(ctx context.Context) {
	if joeyGOOS() != "linux" || !joeyContainerConfigured(s.profile) {
		return
	}
	username := joeyCurrentUsername()
	if username == "" {
		return
	}
	check := func() (string, error) {
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return joeyLingerCommand(cctx, "show-user", username, "-p", "Linger", "--value")
	}
	val, err := check()
	if err == nil && strings.EqualFold(val, "yes") {
		return
	}
	enableCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	_, enableErr := joeyLingerCommand(enableCtx, "enable-linger", username)
	cancel()
	if enableErr == nil {
		if after, err := check(); err == nil && strings.EqualFold(after, "yes") {
			diagnostics.Log("info", "cloud-linger", "已自动为当前 Linux 用户启用 systemd linger")
			return
		}
	}
	diagnostics.Log("warn", "cloud-linger",
		"当前 Linux 用户未启用 systemd linger，最后一个 SSH 会话退出时 Cage 服务与内置代理可能会被停止；请管理员执行 sudo loginctl enable-linger "+username)
}

func (s *Server) joeyProxyManuallyStoppedLocked() bool {
	if s.safety.Gate != nil && s.safety.Gate.Reason == joeyManualProxyStopReason {
		return true
	}
	return s.safety.monitorError == joeyManualProxyStopReason
}

func (s *Server) reconcileJoeyProxyRecovery(ctx context.Context) {
	now := time.Now()
	s.mu.Lock()
	closing := s.closing
	paused := s.networkPaused
	proxyLost := s.proxyNetworkLost
	manualStop := s.joeyProxyManuallyStoppedLocked()
	s.mu.Unlock()
	if closing || paused || proxyLost || manualStop || s.busy() {
		return
	}
	if _, err := proxyCorePath(); err != nil {
		return
	}
	cfg, err := loadConfig(s.configPath)
	if err != nil {
		return
	}
	p, err := managedproxy.Applied(s.profile, cfg.ProxyURL, cfg.ProxyRevision)
	if err != nil {
		return
	}

	checkCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	running := proxyCoreRunning(checkCtx, s.profile, p)
	cancel()

	if !running {
		s.joeyProxyRecovery.mu.Lock()
		waitUntil := s.joeyProxyRecovery.proxyRetryAt
		if now.Before(waitUntil) {
			s.joeyProxyRecovery.mu.Unlock()
			return
		}
		s.joeyProxyRecovery.proxyRetryAt = now.Add(joeyProxyRecoveryBackoff)
		s.joeyProxyRecovery.mu.Unlock()

		diagnostics.Log("warn", "proxy", "检测到已应用的内置代理未运行，正在自动拉起并恢复网络")
		_, _ = s.submitJob("proxy-network", s.recoverJoeyManagedProxy)
		return
	}

	s.joeyProxyRecovery.mu.Lock()
	s.joeyProxyRecovery.proxyRetryAt = time.Time{}
	s.joeyProxyRecovery.mu.Unlock()

	if !joeyContainerConfigured(s.profile) || !s.vmRunning() {
		return
	}
	client, err := s.gateClient()
	if err != nil {
		return
	}
	gateCtx, gateCancel := context.WithTimeout(ctx, 2*time.Second)
	state, err := client.Status(gateCtx)
	gateCancel()
	if err != nil {
		return
	}
	if state.Mode != cage.GateClosed || state.Report != nil || state.Reason != joeyInitialGateReason {
		return
	}
	key := state.RunID + ":" + state.Configuration
	s.joeyProxyRecovery.mu.Lock()
	if s.joeyProxyRecovery.gateCheckKey == key && now.Before(s.joeyProxyRecovery.gateCheckRetryAt) {
		s.joeyProxyRecovery.mu.Unlock()
		return
	}
	s.joeyProxyRecovery.gateCheckKey = key
	s.joeyProxyRecovery.gateCheckRetryAt = now.Add(joeyProxyRecoveryBackoff)
	s.joeyProxyRecovery.mu.Unlock()

	diagnostics.Log("info", "network", "检测到容器已启动且内置代理已就绪，正在自动执行联网安全检查")
	_, _ = s.submitJob("network-recovery", s.runSafetyCheck)
}

func (s *Server) recoverJoeyManagedProxy() error {
	s.mu.Lock()
	if s.closing || s.networkPaused || s.joeyProxyManuallyStoppedLocked() {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	cfg, err := loadConfig(s.configPath)
	if err != nil {
		return err
	}
	p, err := managedproxy.Applied(s.profile, cfg.ProxyURL, cfg.ProxyRevision)
	if err != nil {
		return err
	}
	s.setMessage("检测到内置代理未运行，正在自动恢复…")
	if err := s.applyProxy(p, cfg, nil, false); err != nil {
		return err
	}
	s.mu.Lock()
	s.safety.monitorError = ""
	s.mu.Unlock()
	s.joeyProxyRecovery.mu.Lock()
	s.joeyProxyRecovery.proxyRetryAt = time.Time{}
	s.joeyProxyRecovery.mu.Unlock()
	return nil
}
