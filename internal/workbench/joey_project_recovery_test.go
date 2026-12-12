package workbench

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestJoeyProjectRecoveryConvergesWithoutOpeningAnotherTerminal(t *testing.T) {
	s := testServer(t)
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.rememberSharedProject(path); err != nil {
		t.Fatal(err)
	}
	s.ready = true
	done := make(chan struct{})
	close(done)
	s.projectShares = map[string]*projectShare{path: {done: done}}
	r := newJoeyProjectReconciler(s, time.Second)
	status := joeyMountMissing
	r.probe = func(context.Context, string) (joeyProjectMountStatus, error) { return status, nil }
	attempts := 0
	r.mount = func(p string) error {
		if p != path {
			t.Fatalf("恢复了错误的项目：%q", p)
		}
		attempts++
		if attempts < 3 {
			return errors.New("临时断线")
		}
		status = joeyMountHealthy
		s.projectShares[p] = &projectShare{done: make(chan struct{})}
		return nil
	}
	now := time.Now()
	for i := range 20 {
		r.reconcile(t.Context(), now.Add(time.Duration(i)*time.Second))
	}
	if attempts != 3 || status != joeyMountHealthy {
		t.Fatalf("恢复尝试 %d 次，最终状态 %v", attempts, status)
	}
	close(s.projectShares[path].done)
	status = joeyMountMissing
	r.reconcile(t.Context(), now.Add(20*time.Second))
	if attempts != 4 || status != joeyMountHealthy {
		t.Fatalf("第二次断线没有恢复：尝试 %d 次，状态 %v", attempts, status)
	}
}

func joeyRecoveryFixture(t *testing.T) (*Server, *joeyProjectReconciler, string) {
	t.Helper()
	s := testServer(t)
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.rememberSharedProject(path); err != nil {
		t.Fatal(err)
	}
	s.ready = true
	r := newJoeyProjectReconciler(s, time.Second)
	r.mount = func(string) error { t.Fatal("不应创建挂载"); return nil }
	r.unmount = func(context.Context, string) error { t.Fatal("不应卸载"); return nil }
	return s, r, path
}

func TestJoeyProjectRecoveryKeepsLiveMountIfProbeIsInconclusive(t *testing.T) {
	s, r, path := joeyRecoveryFixture(t)
	share := &projectShare{}
	s.projectShares = map[string]*projectShare{path: share}
	now := time.Now()
	for i, status := range []joeyProjectMountStatus{"", joeyMountBlocked, joeyMountHealthy} {
		r.probe = func(context.Context, string) (joeyProjectMountStatus, error) {
			if status == "" {
				return "", context.DeadlineExceeded
			}
			return status, nil
		}
		r.reconcile(t.Context(), now.Add(time.Duration(i)*time.Minute))
		if s.projectShares[path] != share {
			t.Fatalf("探测状态 %q 导致原连接被替换", status)
		}
	}
}

func TestJoeyProjectRecoveryOfflineGuestDoesNotBlockForeground(t *testing.T) {
	s, r, _ := joeyRecoveryFixture(t)
	r.probe = func(context.Context, string) (joeyProjectMountStatus, error) {
		if !s.op.TryLock() {
			t.Fatal("等待离线客机时占用了前台操作锁")
		}
		s.op.Unlock()
		return "", context.DeadlineExceeded
	}
	r.reconcile(t.Context(), time.Now())
}

func TestJoeyProjectRecoveryRechecksStateAfterObservation(t *testing.T) {
	for _, change := range []string{"revoke", "stop", "shutdown", "replacement", "invalid grants"} {
		t.Run(change, func(t *testing.T) {
			s, r, path := joeyRecoveryFixture(t)
			s.projectShares = map[string]*projectShare{path: {}}
			r.probe = func(context.Context, string) (joeyProjectMountStatus, error) {
				switch change {
				case "revoke":
					if err := writePrivate(filepath.Join(s.profile, "projects.json"), sharedProjects{}); err != nil {
						t.Fatal(err)
					}
				case "stop":
					s.ready = false
				case "shutdown":
					s.beginClose()
				case "replacement":
					s.projectShares[path] = &projectShare{}
				case "invalid grants":
					if err := os.WriteFile(filepath.Join(s.profile, "projects.json"), []byte("{"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				return joeyMountStale, nil
			}
			r.reconcile(t.Context(), time.Now())
		})
	}
}

func TestJoeyProjectRecoveryDoesNotHideFilesUnderAStaleMount(t *testing.T) {
	_, r, _ := joeyRecoveryFixture(t)
	status := joeyMountStale
	r.probe = func(context.Context, string) (joeyProjectMountStatus, error) { return status, nil }
	r.unmount = func(context.Context, string) error { status = joeyMountBlocked; return nil }
	r.reconcile(t.Context(), time.Now())
	if status != joeyMountBlocked {
		t.Fatal("没有检查已断开的原挂载")
	}
}

func TestJoeyProjectRecoveryBacksOffAndNeverExhaustsRetries(t *testing.T) {
	s, r, path := joeyRecoveryFixture(t)
	var times []int
	var tick int
	r.probe = func(context.Context, string) (joeyProjectMountStatus, error) { return joeyMountMissing, nil }
	r.mount = func(string) error {
		times = append(times, tick)
		return errors.New("客机不可用")
	}
	now := time.Now()
	for tick = 0; tick <= 185; tick++ {
		r.reconcile(t.Context(), now.Add(time.Duration(tick)*time.Second))
	}
	if want := []int{0, 1, 3, 7, 15, 31, 63, 123, 183}; !slices.Equal(times, want) {
		t.Fatalf("重试时刻 %v，期望 %v", times, want)
	}
	if s.workspace() == path {
		t.Fatal("后台恢复不应切换待使用的当前项目")
	}
}

func TestJoeyProjectRecoveryExcludesNonProjectMountsAndRedirectedGrants(t *testing.T) {
	s, r, original := joeyRecoveryFixture(t)
	redirect := filepath.Join(t.TempDir(), "redirect")
	if err := os.Symlink(original, redirect); err != nil {
		t.Skipf("不能建立测试用符号链接：%v", err)
	}
	if err := writePrivate(filepath.Join(s.profile, "projects.json"), sharedProjects{Paths: []string{
		redirect, s.environmentDir(), "/run/client-projects/0123456789abcdef0123456789abcdef",
	}}); err != nil {
		t.Fatal(err)
	}
	s.hostCLIUses = map[*hostCLIUse]bool{{extra: []string{original}}: true}
	r.probe = func(context.Context, string) (joeyProjectMountStatus, error) {
		t.Fatal("不应探测临时共享、传输目录或重定向的授权")
		return "", nil
	}
	r.reconcile(t.Context(), time.Now())
}

func TestJoeyProjectRecoveryRejectsAHostRootReplacedDuringProbe(t *testing.T) {
	_, r, path := joeyRecoveryFixture(t)
	moved := filepath.Join(t.TempDir(), "original")
	replacement := t.TempDir()
	r.probe = func(context.Context, string) (joeyProjectMountStatus, error) {
		if err := os.Rename(path, moved); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(replacement, path); err != nil {
			t.Skipf("不能建立测试用符号链接：%v", err)
		}
		return joeyMountMissing, nil
	}
	r.reconcile(t.Context(), time.Now())
}
