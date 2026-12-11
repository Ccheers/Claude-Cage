package workbench

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
	"github.com/Lee-xeo/Claude-Cage/internal/managedproxy"
)

func TestJoeyProxyRecoveryRestartsStoppedManagedProxy(t *testing.T) {
	origValidate := validateProxyCore
	origStart := startProxyCore
	origStop := stopProxyCore
	origCorePath := proxyCorePath
	origRunning := proxyCoreRunning
	origContainer := joeyContainerConfigured
	t.Cleanup(func() {
		validateProxyCore = origValidate
		startProxyCore = origStart
		stopProxyCore = origStop
		proxyCorePath = origCorePath
		proxyCoreRunning = origRunning
		joeyContainerConfigured = origContainer
	})

	var started atomic.Int32
	var isRunning atomic.Bool
	validateProxyCore = func(context.Context, string, managedproxy.Store) error { return nil }
	stopProxyCore = func(string) error { return nil }
	startProxyCore = func(context.Context, string, managedproxy.Store) error {
		started.Add(1)
		isRunning.Store(true)
		return nil
	}
	proxyCorePath = func() (string, error) { return "/fake/mihomo", nil }
	proxyCoreRunning = func(context.Context, string, managedproxy.Store) bool { return isRunning.Load() }
	joeyContainerConfigured = func(string) bool { return false }

	s := testServer(t)
	s.reconcileJoeyProxyRecovery(context.Background())

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if started.Load() == 1 && !s.busy() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if started.Load() != 1 {
		t.Fatalf("expected stopped managed proxy to be auto-started once, got %d", started.Load())
	}

	// Once running, a subsequent reconcile does not restart it.
	s.reconcileJoeyProxyRecovery(context.Background())
	time.Sleep(50 * time.Millisecond)
	if started.Load() != 1 {
		t.Fatalf("expected running managed proxy not to be restarted, got %d", started.Load())
	}
}

func TestJoeyProxyRecoveryRespectsPausedAndManualStop(t *testing.T) {
	origStart := startProxyCore
	origCorePath := proxyCorePath
	origRunning := proxyCoreRunning
	t.Cleanup(func() {
		startProxyCore = origStart
		proxyCorePath = origCorePath
		proxyCoreRunning = origRunning
	})

	var started atomic.Int32
	startProxyCore = func(context.Context, string, managedproxy.Store) error {
		started.Add(1)
		return nil
	}
	proxyCorePath = func() (string, error) { return "/fake/mihomo", nil }
	proxyCoreRunning = func(context.Context, string, managedproxy.Store) bool { return false }

	t.Run("paused network skips auto-recovery", func(t *testing.T) {
		s := testServer(t)
		s.mu.Lock()
		s.networkPaused = true
		s.mu.Unlock()
		s.reconcileJoeyProxyRecovery(context.Background())
		time.Sleep(50 * time.Millisecond)
		if started.Load() != 0 {
			t.Fatalf("paused network should not auto-start proxy, got %d", started.Load())
		}
	})

	t.Run("manual proxy stop skips auto-recovery", func(t *testing.T) {
		s := testServer(t)
		s.mu.Lock()
		s.safety.Gate = &cage.GateStatus{Mode: cage.GateClosed, Reason: joeyManualProxyStopReason}
		s.mu.Unlock()
		s.reconcileJoeyProxyRecovery(context.Background())
		time.Sleep(50 * time.Millisecond)
		if started.Load() != 0 {
			t.Fatalf("manual stop should not auto-start proxy, got %d", started.Load())
		}
	})
}

func TestEnsureJoeyLinuxLingerEnablesWhenAllowed(t *testing.T) {
	origGOOS := joeyGOOS
	origContainer := joeyContainerConfigured
	origUser := joeyCurrentUsername
	origCmd := joeyLingerCommand
	t.Cleanup(func() {
		joeyGOOS = origGOOS
		joeyContainerConfigured = origContainer
		joeyCurrentUsername = origUser
		joeyLingerCommand = origCmd
	})

	joeyGOOS = func() string { return "linux" }
	joeyContainerConfigured = func(string) bool { return true }
	joeyCurrentUsername = func() string { return "huanle" }

	t.Run("enables linger when initially no", func(t *testing.T) {
		enabled := false
		var calls []string
		joeyLingerCommand = func(_ context.Context, args ...string) (string, error) {
			calls = append(calls, strings.Join(args, " "))
			switch args[0] {
			case "show-user":
				if enabled {
					return "yes", nil
				}
				return "no", nil
			case "enable-linger":
				enabled = true
				return "", nil
			default:
				return "", errors.New("unexpected")
			}
		}
		s := testServer(t)
		s.ensureJoeyLinuxLinger(context.Background())
		if !enabled || len(calls) != 3 {
			t.Fatalf("expected show -> enable -> show, got enabled=%v calls=%v", enabled, calls)
		}
	})

	t.Run("does not error when polkit denies enable-linger", func(t *testing.T) {
		joeyLingerCommand = func(_ context.Context, args ...string) (string, error) {
			if args[0] == "show-user" {
				return "no", nil
			}
			return "Access denied", errors.New("exit status 1")
		}
		s := testServer(t)
		s.ensureJoeyLinuxLinger(context.Background())
	})
}
