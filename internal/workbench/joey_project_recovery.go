package workbench

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"al.essio.dev/pkg/shellescape"
	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
	"github.com/Lee-xeo/Claude-Cage/internal/paths"
)

const (
	joeyProjectRecoveryInterval = 5 * time.Second
	joeyProjectHealthInterval   = time.Minute
)

type joeyMountRetry struct {
	share   *projectShare
	live    bool
	next    time.Time
	backoff time.Duration
}

type joeyProjectReconciler struct {
	server   *Server
	interval time.Duration
	retries  map[string]joeyMountRetry
	probe    func(context.Context, string) (joeyProjectMountStatus, error)
	unmount  func(context.Context, string) error
	mount    func(string) error
}

func newJoeyProjectReconciler(s *Server, interval time.Duration) *joeyProjectReconciler {
	return &joeyProjectReconciler{
		server: s, interval: interval, retries: make(map[string]joeyMountRetry),
		probe: s.joeyProbeProjectMount, unmount: s.joeyUnmountStaleProject, mount: s.joeyMountMissingProject,
	}
}

func (s *Server) startJoeyProjectRecovery() {
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return
	}
	ctx := s.lifetimeContextLocked()
	s.monitors.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.monitors.Done()
		s.runJoeyProjectRecovery(ctx, joeyProjectRecoveryInterval)
	}()
}

func (s *Server) runJoeyProjectRecovery(ctx context.Context, interval time.Duration) {
	r := newJoeyProjectReconciler(s, interval)
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-timer.C:
			r.reconcile(ctx, now)
			timer.Reset(interval)
		}
	}
}

func (s *Server) joeyProjectRecoveryReady() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ready && !s.closing && s.storageRecoveryError == "" && s.projectOperationWaiters == 0 && !s.busy()
}

func (s *Server) joeyProjectTransport(path string) (*projectShare, bool) {
	s.mu.Lock()
	share := s.projectShares[path]
	s.mu.Unlock()
	if share == nil {
		return nil, false
	}
	select {
	case <-share.done:
		return share, false
	default:
		return share, true
	}
}

func (r *joeyProjectReconciler) reconcile(ctx context.Context, now time.Time) {
	s := r.server
	if ctx.Err() != nil || !s.joeyProjectRecoveryReady() {
		return
	}
	grants, err := s.projectPaths()
	if err != nil {
		return
	}
	for path := range r.retries {
		if !slices.Contains(grants, path) {
			delete(r.retries, path)
		}
	}
	environment := s.environmentDir()
	for _, path := range grants {
		if ctx.Err() != nil || !s.joeyProjectRecoveryReady() {
			return
		}
		if !filepath.IsAbs(path) || isClientMountPath(path) || paths.Equal(path, environment) {
			continue
		}
		share, live := s.joeyProjectTransport(path)
		last := r.retries[path]
		if last.share != share || last.live != live {
			last = joeyMountRetry{}
		}
		if now.Before(last.next) {
			continue
		}
		repaired, err := r.check(ctx, path, share, live)
		if ctx.Err() != nil || errors.Is(err, errJoeyProjectRecoveryDeferred) {
			continue
		}
		last.share, last.live = s.joeyProjectTransport(path)
		if err != nil {
			if last.backoff == 0 {
				diagnostics.Log("warn", "project-share", fmt.Sprintf("项目 %q 尚未恢复：%v", path, err))
			}
			last.backoff = min(max(r.interval, 2*last.backoff), joeyProjectHealthInterval)
			last.next = now.Add(last.backoff)
		} else {
			if repaired || last.backoff != 0 {
				diagnostics.Log("info", "project-share", fmt.Sprintf("项目 %q 共享已通过验证", path))
			}
			last.backoff = 0
			last.next = now.Add(joeyProjectHealthInterval)
		}
		r.retries[path] = last
	}
}

var (
	errJoeyProjectRecoveryDeferred = errors.New("等待下次核对项目授权和挂载")
	errJoeyProjectMountBlocked     = errors.New("挂载位置有其他内容，已保留现场")
	errJoeyProjectMountUnowned     = errors.New("已有可读挂载但不属于当前共享连接，未接管")
)

func (r *joeyProjectReconciler) check(ctx context.Context, path string, observed *projectShare, live bool) (bool, error) {
	s := r.server
	if !live {
		if err := s.validateJoeyProjectRoot(path); err != nil {
			return false, err
		}
	}
	status, err := r.probe(ctx, path)
	if err != nil {
		return false, err
	}
	switch status {
	case joeyMountHealthy:
		if !live {
			return false, errJoeyProjectMountUnowned
		}
		return false, nil
	case joeyMountStale, joeyMountMissing:
	default:
		return false, errJoeyProjectMountBlocked
	}

	// 慢探测不占用前台操作锁；决定修改时，必须重新核对授权、这一代连接和挂载本身。
	if !s.op.TryLock() {
		return false, errJoeyProjectRecoveryDeferred
	}
	defer s.op.Unlock()
	if ctx.Err() != nil || !s.joeyProjectRecoveryReady() {
		return false, errJoeyProjectRecoveryDeferred
	}
	if current, _ := s.joeyProjectTransport(path); current != observed {
		return false, errJoeyProjectRecoveryDeferred
	}
	return r.repairLocked(ctx, path, observed)
}

// 重新打开和环境接管也必须保护原挂载点；显式新增授权与临时 CLI 共享保持上游行为。
func (s *Server) ensureProjectShare(path string) error {
	if err := s.lifetimeContext().Err(); err != nil {
		return errJobsClosed
	}
	if isClientMountPath(path) {
		return errClientMountGone
	}
	grants, err := s.projectPaths()
	if err != nil {
		return err
	}
	if !paths.Equal(path, s.environmentDir()) && slices.Contains(grants, path) {
		share, live := s.joeyProjectTransport(path)
		if live {
			err = s.validateJoeyProjectRoot(path)
		} else {
			r := newJoeyProjectReconciler(s, joeyProjectRecoveryInterval)
			_, err = r.repairLocked(s.operationContext(), path, share)
		}
		s.setProjectError(path, err)
		return err
	}
	return s.ensureProjectShareWithMount(path, func(p string) string {
		return prepareProjectMountCommand(shellescape.Quote(guestPath(p)))
	}, "sshfs")
}

func (s *Server) validateJoeyProjectRoot(path string) error {
	canonical, err := validateWorkspace(path, s.profile)
	if err != nil {
		return err
	}
	if !paths.Equal(path, canonical) {
		return errors.New("宿主目录已指向其他位置，需要重新授权")
	}
	return nil
}

func (r *joeyProjectReconciler) repairLocked(ctx context.Context, path string, observed *projectShare) (bool, error) {
	s := r.server
	grants, err := s.projectPaths()
	if err != nil {
		return false, err
	}
	if !slices.Contains(grants, path) || isClientMountPath(path) || paths.Equal(path, s.environmentDir()) {
		return false, errJoeyProjectRecoveryDeferred
	}
	if err := s.validateJoeyProjectRoot(path); err != nil {
		return false, err
	}
	status, err := r.probe(ctx, path)
	if err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	switch status {
	case joeyMountHealthy:
		if _, live := s.joeyProjectTransport(path); !live {
			return false, errJoeyProjectMountUnowned
		}
		return false, nil
	case joeyMountMissing, joeyMountStale:
	default:
		return false, errJoeyProjectMountBlocked
	}
	if err := s.validateJoeyProjectRoot(path); err != nil {
		return false, err
	}
	if observed != nil {
		s.detachProjectFolders([]string{path})
	}
	if status == joeyMountStale {
		if err := r.unmount(ctx, path); err != nil {
			return false, err
		}
	}
	// 卸载后露出的目录可能已有客机本地文件，不能直接用新挂载将它们遮住。
	if observed != nil || status == joeyMountStale {
		status, err = r.probe(ctx, path)
		if err != nil {
			return false, err
		}
		if status != joeyMountMissing {
			return false, errors.New("原挂载位置尚不可安全复用")
		}
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	// ensureProjectShare 在客机读回宿主端随机挑战值后才发布新的连接。
	err = r.mount(path)
	return err == nil, err
}

func joeyMountStatusCommand(path, target string) string {
	return "timeout --kill-after=1s 5s /usr/bin/python3 -I -c " + shellescape.Quote(string(joeyProjectMountProbe)) +
		" " + target + " " + shellescape.Quote(":"+filepath.ToSlash(path))
}

func (s *Server) joeyMountMissingProject(path string) error {
	return s.ensureProjectShareWithMount(path, func(resolved string) string {
		if !paths.Equal(resolved, path) {
			return "exit 1"
		}
		return joeyGuardProjectMountCommand(path)
	}, "sudo -n /usr/bin/sshfs")
}

func (s *Server) joeyUnmountStaleProject(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	target := shellescape.Quote(guestPath(path))
	_, err := s.guest(ctx, "set -eu; state=$("+joeyMountStatusCommand(path, target)+"); "+
		"case \"$state\" in missing) ;; stale) sudo -n umount -l -- "+target+" ;; *) exit 1 ;; esac")
	return err
}
