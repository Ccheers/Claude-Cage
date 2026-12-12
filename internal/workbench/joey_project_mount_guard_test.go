//go:build !windows

package workbench

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func TestJoeyProjectMountGuardCaller(t *testing.T) {
	path := "/a/项目's $(false)"
	cmd := exec.Command("sh", "-c", `
timeout() { [ "$1 $2" = "--kill-after=1s 5s" ] || exit 90; shift 2; "$@"; }
sudo() { [ "$1 $2 $3 $4" = "-n /usr/bin/python3 -I -c" ] && [ "$6" = "$expected" ]; }
id() { case "$1" in -u) echo 1234;; -g) echo 5678;; *) exit 91;; esac; }
expected=$1
`+joeyGuardProjectMountCommand(path), "sh", path)
	if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "1234\n5678" {
		t.Fatalf("普通调用者 ID：%q，%v", out, err)
	}
}

func TestJoeyProjectMountGuardLinux(t *testing.T) {
	if runtime.GOOS != "linux" || os.Getuid() != 0 || os.Getenv("JOEY_MOUNT_GUARD_FIXTURE") != "1" {
		t.Skip("仅在显式启用的一次性 Linux root 测试容器内运行")
	}
	t.Setenv("SUDO_UID", "65534")
	run := func(path, prefix string) error {
		cmd := exec.Command("python3", "-I", "-c", prefix+joeyProjectMountGuard, path)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("%w: %s", err, out)
		}
		return nil
	}
	path := filepath.Join(t.TempDir(), "ancestor", "项目's folder")
	if err := run(path, ""); err != nil {
		t.Fatal("不能安全创建底层目录", err)
	}
	if err := os.Chown(path, 65534, 65534); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0770); err != nil {
		t.Fatal(err)
	}
	ordinaryWrite := func() error {
		return exec.Command("python3", "-I", "-c", `
import os, sys
os.chdir(sys.argv[1])
os.setgroups([])
os.setgid(65534)
os.setuid(65534)
os.mkdir("ordinary")
`, path).Run()
	}
	if err := ordinaryWrite(); err != nil {
		t.Fatal("保护前同一普通用户应可写", err)
	}
	if err := os.Remove(filepath.Join(path, "ordinary")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := run(path, ""); err != nil {
			t.Fatal(err)
		}
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	st := fi.Sys().(*syscall.Stat_t)
	if st.Uid != 0 || st.Gid != 0 || fi.Mode().Perm() != 0755 || ordinaryWrite() == nil {
		t.Fatalf("保护未生效：%+v", fi)
	}

	t.Run("不接管其他用户的空目录", func(t *testing.T) {
		target := t.TempDir()
		if err := os.Chown(target, 65533, 65534); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(target, 0700); err != nil {
			t.Fatal(err)
		}
		guardErr := run(target, "")
		fi, err := os.Stat(target)
		if err != nil {
			t.Fatal(err)
		}
		st := fi.Sys().(*syscall.Stat_t)
		if guardErr == nil || st.Uid != 65533 || st.Gid != 65534 || fi.Mode().Perm() != 0700 {
			t.Fatalf("应拒绝并保留目录：uid=%d gid=%d mode=%o err=%v", st.Uid, st.Gid, fi.Mode().Perm(), guardErr)
		}
	})

	t.Run("保留原有或并发写入并恢复权限", func(t *testing.T) {
		for _, concurrent := range []bool{false, true} {
			target := t.TempDir()
			if err := os.Chown(target, 65534, 65534); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(target, 0770); err != nil {
				t.Fatal(err)
			}
			prefix := ""
			sentinel := filepath.Join(target, "local")
			if concurrent {
				// 在真实 fchown 系统调用入口确定性插入写入，不依赖轮询命中竞态。
				prefix = `import sys, subprocess
def insert(event, args):
    if event == "os.chown" and args[1] == 0:
        subprocess.run([sys.executable, "-I", "-c", "open('local', 'x').write('keep')"],
                       cwd=sys.argv[1], user=65534, group=65534, extra_groups=[], check=True)
sys.addaudithook(insert)
`
			} else if err := os.WriteFile(sentinel, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			if run(target, prefix) == nil {
				t.Fatal("有本地数据时错误放行")
			}
			fi, err := os.Stat(target)
			if err != nil {
				t.Fatal(err)
			}
			st := fi.Sys().(*syscall.Stat_t)
			if data, err := os.ReadFile(sentinel); err != nil || string(data) != "keep" ||
				st.Uid != 65534 || st.Gid != 65534 || fi.Mode().Perm() != 0770 {
				t.Fatalf("目录或哨兵改变：%+v，%q，%v", fi, data, err)
			}
		}
	})

	t.Run("不穿越链接挂载或可替换的祖先", func(t *testing.T) {
		base := t.TempDir()
		link := filepath.Join(base, "link")
		if err := os.Symlink(base, link); err != nil {
			t.Fatal(err)
		}
		foreign, err := os.MkdirTemp("/dev/shm", "joey-guard-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Remove(foreign) })
		for _, p := range []string{link, filepath.Join(link, "child"), foreign, filepath.Join(foreign, "child")} {
			if run(p, "") == nil {
				t.Fatalf("未拒绝 %s", p)
			}
		}
		if err := os.Chmod(base, 0777); err != nil {
			t.Fatal(err)
		}
		if run(filepath.Join(base, "child"), "") == nil {
			t.Fatal("未拒绝可写父目录")
		}
		for _, p := range []string{base, foreign} {
			if _, err := os.Stat(filepath.Join(p, "child")); !os.IsNotExist(err) {
				t.Fatalf("在不安全的位置创建了目录：%s", p)
			}
		}
		if fi, err := os.Stat(foreign); err != nil || fi.Mode().Perm() != 0700 {
			t.Fatalf("跨挂载访问改变了权限：%v，%v", fi, err)
		}
	})
}
