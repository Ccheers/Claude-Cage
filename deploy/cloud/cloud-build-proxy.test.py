"""在不启动 Docker 或 systemd 的情况下验证云端构建的代理范围。"""

import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


class BuildProxyTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="cage-build-proxy-test-")
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        deploy = self.root / "deploy" / "cloud"
        deploy.mkdir(parents=True)
        cgroup = self.root / "cgroup"
        cgroup.mkdir()
        for name, contents in (("cpu.max", "200000 100000\n"),
                               ("memory.max", "4294967296\n"), ("pids.max", "512\n")):
            (cgroup / name).write_text(contents, encoding="ascii")

        build = Path(__file__).with_name("build-guest.sh")
        self.build = deploy / build.name
        source = build.read_text(encoding="utf-8").replace("/sys/fs/cgroup", str(cgroup))
        self.build.write_text(source, encoding="utf-8")
        for name in ("Dockerfile.guest", "restore-apt-sources.sh", "joey-build-guest.sh"):
            shutil.copyfile(build.with_name(name), deploy / name)
        cage = self.root / "internal" / "cage"
        cage.mkdir(parents=True)
        (cage / "apt-bootstrap.sh").touch()

        self.commands = self.root / "commands"
        self.commands.mkdir()
        self.stub("uname", 'if [ "$1" = -s ]; then echo Linux; else echo x86_64; fi')
        self.stub("systemd-run", "exit 0")
        self.stub("systemctl", 'if [ "$2" = show ]; then echo /; fi')
        self.stub("cage", "echo ':'")
        self.stub("docker", r"""
shift 4
printf '%s|%s|%s|%s\n' "$*" "${HTTPS_PROXY:-}" "${https_proxy:-}" "${http_proxy:-}" >> "$TEST_DOCKER_LOG"
case "$1" in
  info) if [ "$3" = '{{json .SecurityOptions}}' ]; then echo '["name=rootless"]'; else echo 'systemd 2'; fi ;;
  network) if [ "$2" = create ]; then echo network-id; fi ;;
  create) echo container-id ;;
  exec) case "$*" in *'bash -l'|*'zsh -l'|*'sh -s') cat >/dev/null ;; esac ;;
  commit) printf 'sha256:%064d\n' 0 ;;
esac
""")
        self.docker_log = self.root / "docker.log"
        self.xdg = self.root / "xdg"
        self.proxy_file = self.xdg / "cage" / "build-https-proxy"
        self.proxy_file.parent.mkdir(parents=True)

    def stub(self, name, body):
        executable = self.commands / name
        executable.write_text("#!/bin/sh\n" + body + "\n", encoding="utf-8")
        executable.chmod(0o700)

    def build_guest(self, **extra_env):
        return subprocess.run(
            ["bash", str(self.build)],
            env={
                "HOME": str(self.root), "PATH": str(self.commands) + os.pathsep + os.environ["PATH"],
                "XDG_CONFIG_HOME": str(self.xdg), "CAGE_SERVER_BINARY": str(self.commands / "cage"),
                "CAGE_CONTAINER_ENGINE": str(self.commands / "docker"),
                "CAGE_DEBIAN_MIRROR": "http://deb.debian.org",
                "CAGE_IMAGE_ID_OUTPUT": str(self.root / "image-id"), "TEST_DOCKER_LOG": str(self.docker_log),
                **extra_env,
            },
            capture_output=True, text=True, timeout=10, check=False,
        )

    def assert_proxy_scope(self, proxy):
        calls = [line.split("|") for line in self.docker_log.read_text(encoding="utf-8").splitlines()]
        tools, = [call for call in calls if call[0].endswith("bash -l")]
        self.assertEqual(tools[1:], [proxy, proxy, ""])
        self.assertEqual("--env HTTPS_PROXY --env https_proxy" in tools[0], bool(proxy))
        for call in calls:
            if call != tools:
                self.assertEqual(call[1:], ["", "", ""], call[0])
            if proxy:
                self.assertNotIn(proxy, call[0])

    def test_unconfigured_build_keeps_direct_access(self):
        result = self.build_guest()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assert_proxy_scope("")

    def test_server_file_scopes_proxy_to_guest_tool_installation(self):
        proxy = "http://proxy.example.test:3128"
        self.proxy_file.write_text(proxy + "\n", encoding="ascii")
        result = self.build_guest()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assert_proxy_scope(proxy)

    def test_manual_build_can_override_server_file(self):
        self.proxy_file.write_text("http://other.example.test:3128\n", encoding="ascii")
        proxy = "http://proxy.example.test:8889"
        result = self.build_guest(CAGE_BUILD_HTTPS_PROXY=proxy)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assert_proxy_scope(proxy)

    def test_invalid_proxy_stops_before_using_docker_without_echoing_value(self):
        for proxy in ("http://user:secret@proxy.example.test:3128", "http://proxy.example.test:65536",
                      "http://proxy.example.test:0"):
            with self.subTest(proxy=proxy):
                result = self.build_guest(CAGE_BUILD_HTTPS_PROXY=proxy)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("build HTTPS proxy", result.stderr)
                self.assertNotIn(proxy, result.stderr)
                self.assertFalse(self.docker_log.exists())

    def test_progress_fd_emits_build_checkpoints_in_order(self):
        read_fd, write_fd = os.pipe()
        try:
            result = subprocess.run(
                ["bash", str(self.build)],
                env={
                    "HOME": str(self.root), "PATH": str(self.commands) + os.pathsep + os.environ["PATH"],
                    "XDG_CONFIG_HOME": str(self.xdg), "CAGE_SERVER_BINARY": str(self.commands / "cage"),
                    "CAGE_CONTAINER_ENGINE": str(self.commands / "docker"),
                    "CAGE_DEBIAN_MIRROR": "http://deb.debian.org",
                    "CAGE_IMAGE_ID_OUTPUT": str(self.root / "image-id"), "TEST_DOCKER_LOG": str(self.docker_log),
                    "CAGE_PROGRESS_FD": str(write_fd),
                },
                pass_fds=(write_fd,),
                capture_output=True, text=True, timeout=10, check=False,
            )
            os.close(write_fd)
            write_fd = -1
            with os.fdopen(read_fd, "r", encoding="utf-8") as stream:
                read_fd = -1
                markers = stream.read().splitlines()
        finally:
            if write_fd >= 0:
                os.close(write_fd)
            if read_fd >= 0:
                os.close(read_fd)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(
            markers,
            ["CAGE_STAGE:cloud_build_base", "CAGE_STAGE:cloud_build_tools", "CAGE_STAGE:cloud_build_commit"],
        )
        self.assertNotIn("CAGE_STAGE:", result.stdout)
        self.assertNotIn("CAGE_STAGE:", result.stderr)


if __name__ == "__main__":
    unittest.main()
