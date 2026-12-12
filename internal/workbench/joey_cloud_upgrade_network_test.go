package workbench

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
	"github.com/Lee-xeo/Claude-Cage/internal/containerenv"
)

func TestJoeyCloudUpgradeRechecksOnceWithTheGateClosed(t *testing.T) {
	s, gate := joeyCloudUpgradeFixture(t)
	path := captureJoeyCloudUpgradeHandoff(t, s)
	gate.Close("模拟云端升级停机")
	reloaded := reloadedIntentServer(t, s)
	if err := reloaded.restoreNetworkIntent(); err != nil {
		t.Fatal(err)
	}

	failedCheck := errors.New("联网检查未通过")
	calls := 0
	reloaded.deviceReset.startEnv = func(bool) error {
		calls++
		if gate.Status().Mode != cage.GateClosed {
			t.Error("重新检测前必须保持外网关闭")
		}
		return failedCheck
	}
	reloaded.startJoeyCloudUpgradeNetwork()
	reloaded.jobs.workers.Wait()
	job := reloaded.jobs.snapshot()
	if calls != 1 || !strings.Contains(job.Error, failedCheck.Error()) || gate.Status().Mode != cage.GateClosed {
		t.Fatalf("检查次数=%d，任务错误=%q，门控=%s", calls, job.Error, gate.Status().Mode)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("升级记录已使用，期望移除，结果=%v", err)
	}
	reloaded.startJoeyCloudUpgradeNetwork()
	reloaded.jobs.workers.Wait()
	if calls != 1 {
		t.Fatalf("同一份记录触发了 %d 次检查", calls)
	}
}

func TestJoeyCloudUpgradeHonorsPauseBeforeAndAfterQueueing(t *testing.T) {
	for _, step := range []string{"before-restart", "after-queueing"} {
		t.Run(step, func(t *testing.T) {
			s, gate := joeyCloudUpgradeFixture(t)
			captureJoeyCloudUpgradeHandoff(t, s)
			if step == "before-restart" {
				if err := s.pauseNetworkNow("用户暂停外网"); err != nil {
					t.Fatal(err)
				}
			}
			gate.Close("模拟云端升级停机")
			reloaded := reloadedIntentServer(t, s)
			if err := reloaded.restoreNetworkIntent(); err != nil {
				t.Fatal(err)
			}

			reloaded.op.Lock()
			reloaded.deviceReset.startEnv = func(bool) error {
				t.Error("已暂停的环境进入了自动恢复")
				return nil
			}
			reloaded.startJoeyCloudUpgradeNetwork()
			if step == "after-queueing" {
				if !reloaded.jobs.snapshot().Running {
					t.Error("已联网的环境未进入恢复队列")
				}
				if err := reloaded.pauseNetworkNow("用户暂停外网"); err != nil {
					t.Error(err)
				}
			}
			reloaded.op.Unlock()
			reloaded.jobs.workers.Wait()
			saved := reloadedIntentServer(t, reloaded)
			if err := saved.restoreNetworkIntent(); err != nil || !saved.networkPaused || gate.Status().Mode != cage.GateClosed {
				t.Fatalf("暂停未生效，错误=%v，暂停=%t，门控=%s", err, saved.networkPaused, gate.Status().Mode)
			}
		})
	}
}

func TestJoeyCloudUpgradeCapturesOnlyUnpausedOpenGate(t *testing.T) {
	for _, reason := range []string{"paused", "closed"} {
		t.Run(reason, func(t *testing.T) {
			s, gate := joeyCloudUpgradeFixture(t)
			if reason == "paused" {
				if err := s.saveNetworkIntentLocked(true); err != nil {
					t.Fatal(err)
				}
			} else {
				gate.Close("代理故障")
			}
			var data bytes.Buffer
			if err := JoeyCaptureCloudUpgradeNetwork(context.Background(), s.configPath, &data); err != nil || data.Len() != 0 {
				t.Fatalf("离线环境留下了自动恢复记录，错误=%v，长度=%d", err, data.Len())
			}
		})
	}
}

func joeyCloudUpgradeFixture(t *testing.T) (*Server, *cage.EgressGate) {
	t.Helper()
	s := testServer(t)
	s.account.lock()
	_, err := containerenv.Configure(s.profile, containerenv.Config{
		Engine: "docker", Executable: filepath.Join(s.profile, "docker"), Socket: "unix:///test/docker.sock",
		Image: "sha256:" + strings.Repeat("a", 64), CPUs: 1, MemoryBytes: 512 << 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.saveNetworkIntentLocked(false); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(s.configPath)
	if err != nil {
		t.Fatal(err)
	}
	gate, err := cage.NewEgressGate(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(s.instanceDir(), 0700); err != nil {
		t.Fatal(err)
	}
	stop, err := cage.StartGateControl(s.configPath, s.instanceDir(), gate)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	if err := gate.BeginCheck(); err != nil {
		t.Fatal(err)
	}
	grantTestGate(t, gate)
	return s, gate
}

func captureJoeyCloudUpgradeHandoff(t *testing.T, s *Server) string {
	t.Helper()
	var data bytes.Buffer
	if err := JoeyCaptureCloudUpgradeNetwork(context.Background(), s.configPath, &data); err != nil || data.Len() == 0 {
		t.Fatalf("应记录升级前已放行的环境，错误=%v，长度=%d", err, data.Len())
	}
	path := filepath.Join(s.profile, "cloud-host", "upgrade-network.json")
	if err := writePrivate(path, json.RawMessage(data.Bytes())); err != nil {
		t.Fatal(err)
	}
	return path
}
