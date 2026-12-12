//go:build joey_sshfs_integration && !windows

package workbench

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"al.essio.dev/pkg/shellescape"
)

func TestJoeyProjectRecoveryRealSSHFS(t *testing.T) {
	fixture := os.Getenv("JOEY_RECOVERY_FIXTURE")
	if fixture == "" {
		t.Skip("使用 bash scripts/joey/test-project-recovery.sh 创建一次性 SSHFS 客机")
	}
	cfg, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	s := testServer(t)
	s.ready = true
	if err := os.MkdirAll(s.instanceDir(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.instanceDir(), "ssh.config"), cfg, 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.closeProjectShares)
	guest := func(script string) (string, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		out, stderr, err := s.link().output(ctx, script, "", true)
		if err != nil {
			return "", fmt.Errorf("%w: %s", err, stderr)
		}
		return strings.TrimSpace(string(out)), nil
	}
	project := func() string {
		t.Helper()
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, "验收 project's files")
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "marker"), []byte("original-marker"), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	quote := shellescape.Quote
	mountID := func(path, challenge string) (string, error) {
		p := quote(path)
		check := "test \"$(cat -- " + p + "/marker)\" = original-marker && "
		if challenge != "" {
			check += "test \"$(cat -- " + p + "/" + quote(challenge) + ")\" = " + quote(challenge) + " && "
		}
		return guest(check + "findmnt -rn -t fuse.sshfs --mountpoint " + p + " -o ID")
	}
	awaitMount := func(path, challenge string) string {
		t.Helper()
		var id string
		var err error
		for deadline := time.Now().Add(25 * time.Second); time.Now().Before(deadline); {
			id, err = mountID(path, challenge)
			if err == nil && id != "" {
				return id
			}
			time.Sleep(150 * time.Millisecond)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		t.Fatalf("等待挂载读回标记超时：path=%q id=%q err=%v projectErrors=%+v", path, id, err, s.projectErrors)
		return ""
	}
	// 只切断本用例通过 startProjectTransport 启动的那一个 SSH 子进程。
	cut := func(path string) string {
		t.Helper()
		s.mu.Lock()
		share := s.projectShares[path]
		s.mu.Unlock()
		if share == nil {
			t.Fatalf("找不到测试传输：%q", path)
		}
		if err := share.cmd.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-share.done:
		case <-time.After(3 * time.Second):
			t.Fatal("SSH 传输未退出")
		}
		challenge := randomToken()
		if err := os.WriteFile(filepath.Join(path, challenge), []byte(challenge), 0600); err != nil {
			t.Fatal(err)
		}
		return challenge
	}
	primary, witness := project(), project()
	if _, err := s.connectProject(primary, true); err != nil {
		t.Fatalf("建立原始 SSHFS 挂载：%v", err)
	}
	original := awaitMount(primary, "")
	originalShare := s.projectShares[primary]
	guarded := project()
	if _, err := s.connectProject(guarded, true); err != nil {
		t.Fatal(err)
	}
	guardChallenge := cut(guarded)
	sentinel := quote(filepath.Join(guarded, "guest-only-"+randomToken()))
	occupied := "! mountpoint -q -- " + quote(guarded) + " && test \"$(cat -- " + sentinel + ")\" = guest-only"
	// 只在本客机测试目录已露出后放置哨兵，不能把它误写进仍在线的宿主共享。
	if _, err := guest("if findmnt -rn --nocanonicalize -t fuse.sshfs --mountpoint " + quote(guarded) +
		" >/dev/null; then fusermount3 -uz -- " + quote(guarded) + "; fi && ! mountpoint -q -- " + quote(guarded) +
		" && set -C && printf guest-only > " + sentinel); err != nil {
		t.Fatalf("放置客机本地哨兵：%v", err)
	}
	guardBefore, err := os.Stat(guarded)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.connectProject(witness, true); err != nil {
		t.Fatal(err)
	}
	witnessChallenge := cut(witness)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.runJoeyProjectRecovery(ctx, 200*time.Millisecond)
	}()
	t.Cleanup(func() { cancel(); <-done })

	// 此时两个项目都已断线，先看到对照恢复，才能断言恢复循环没有覆盖本地文件。
	witnessID := awaitMount(witness, witnessChallenge)
	if _, err := guest(occupied); err != nil {
		t.Fatalf("对照项目已恢复，但本地哨兵被改写、移除或遮住：%v", err)
	}
	guardAfter, err := os.Stat(guarded)
	if err != nil || !guardAfter.ModTime().Equal(guardBefore.ModTime()) {
		t.Fatalf("哨兵存在时宿主目录发生改动：%v", err)
	}
	entries, err := os.ReadDir(guarded)
	if err != nil || len(entries) != 2 {
		t.Fatalf("宿主目录应只有原标记和断线挑战文件，得到 %v，err=%v", entries, err)
	}
	for file, want := range map[string]string{"marker": "original-marker", guardChallenge: guardChallenge} {
		if got, err := os.ReadFile(filepath.Join(guarded, file)); err != nil || string(got) != want {
			t.Fatalf("哨兵存在时宿主文件 %s 内容被改写：%q，err=%v", file, got, err)
		}
	}
	if _, err := guest(occupied + " && rm -- " + sentinel); err != nil {
		t.Fatalf("仅移除本用例创建的客机哨兵：%v", err)
	}
	awaitMount(guarded, guardChallenge)
	t.Log("对照项目已恢复；客机哨兵未被遮盖，宿主文件未变；仅移除哨兵后原路径自动恢复")
	s.mu.Lock()
	sameShare := s.projectShares[primary] == originalShare
	s.mu.Unlock()
	if id, err := mountID(primary, ""); err != nil || id != original || !sameShare {
		t.Fatalf("健康挂载被替换：原 ID=%s，当前 ID=%s，err=%v", original, id, err)
	}
	var challenge string
	func() {
		s.op.Lock()
		defer s.op.Unlock()
		challenge = cut(primary)
		state, err := guest("if cat " + quote(primary) + "/marker >/dev/null 2>&1; then echo readable; else echo interrupted; fi")
		if err != nil || state != "interrupted" {
			t.Fatalf("未观察到原路径中断：%q %v", state, err)
		}
	}()
	restored := awaitMount(primary, challenge)
	reply := filepath.Join(primary, "reply")
	if _, err := guest("printf 'written-back' > " + quote(reply)); err != nil {
		t.Fatal(err)
	}
	if value, err := os.ReadFile(reply); err != nil || string(value) != "written-back" {
		t.Fatalf("控制侧未收到新进程的写入：%q %v", value, err)
	}
	t.Logf("原路径经真实 SSHFS 恢复读写，挂载 ID %s → %s；健康对照 ID %s", original, restored, witnessID)

	writePath := filepath.Join(witness, "second-outage-"+randomToken())
	func() {
		s.op.Lock()
		defer s.op.Unlock()
		// 复用正式移除流程的持久化与断开边界，不依赖浏览器的编辑器空闲检查。
		if err := writePrivate(filepath.Join(s.profile, "projects.json"), sharedProjects{Paths: []string{guarded, witness}}); err != nil {
			t.Fatal(err)
		}
		s.detachProjectFolders([]string{primary})
		challenge = cut(witness)
		// 如果连接退出后留下 stale mount，先分离本测试挂载，不能把 ENOTCONN 当成底层目录拒写。
		target := quote(witness)
		probe := `import errno, os, stat, sys
assert os.geteuid() != 0
try:
    with open(sys.argv[1], "xb"):
        pass
except OSError as e:
    if e.errno != errno.EACCES:
        raise
else:
    sys.exit("普通客机用户成功在掉挂目录创建了文件")
directory = os.stat(os.path.dirname(sys.argv[1]))
actual = (directory.st_uid, directory.st_gid, stat.S_IMODE(directory.st_mode))
assert actual == (0, 0, 0o755), actual
`
		if _, err := guest("if findmnt -rn --nocanonicalize -t fuse.sshfs --mountpoint " + target +
			" >/dev/null; then sudo -n umount -l -- " + target + "; fi && ! findmnt -rn --nocanonicalize --mountpoint " +
			target + " >/dev/null && /usr/bin/python3 -I -c " + quote(probe) + " " + quote(writePath)); err != nil {
			t.Fatalf("二次断线后底层目录未能以实际权限拒写：%v", err)
		}
		if _, err := os.Lstat(writePath); !os.IsNotExist(err) {
			t.Fatalf("底层拒写期间宿主不应有该文件：%v", err)
		}
	}()
	awaitMount(witness, challenge)
	if _, err := guest("set -C; printf restored > " + quote(writePath) +
		" && test \"$(stat -c '%u:%g' -- " + quote(writePath) + ")\" = \"$(id -u):$(id -g)\""); err != nil {
		t.Fatalf("普通客机用户在恢复后的同路径写入失败或文件属主不符：%v", err)
	}
	if got, err := os.ReadFile(writePath); err != nil || string(got) != "restored" {
		t.Fatalf("二次恢复后的同路径写入未到达宿主：%q，err=%v", got, err)
	}
	t.Log("二次断线：普通用户在已露出底层目录创建文件返回 EACCES，宿主无该文件；恢复后同一路径写回成功")
	state, err := guest("if cat " + quote(primary) + "/marker >/dev/null 2>&1; then echo readable; else echo revoked; fi")
	if err != nil || state != "revoked" {
		t.Fatalf("对照项目再次恢复后，已撤销项目状态异常：%q %v", state, err)
	}
}
