import gzip
import hashlib
import io
import os
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile
import unittest


@unittest.skipUnless(sys.platform.startswith("linux"), "需要 Linux shell 工具")
class CloudUpgradeTest(unittest.TestCase):
    def test_running_environment_is_recorded_before_maintenance_stop(self):
        events = self.upgrade(online=True)
        self.assertEqual(events, [
            "capture-network",
            "stop-service",
            "stop-container",
            "start-service",
            "handoff-present",
        ])

    def test_offline_environment_does_not_get_a_recovery_record(self):
        events = self.upgrade(online=False)
        self.assertEqual(events, ["capture-network", "stop-service", "stop-container", "start-service"])

    def test_rollback_discards_the_recovery_record_before_starting_the_old_service(self):
        events = self.upgrade(online=True, fail_start=True, expected_code=79)
        self.assertEqual(events, [
            "capture-network", "stop-service", "stop-container",
            "start-service", "handoff-present", "start-service",
        ])

    def test_stop_failure_keeps_the_old_binary_and_starts_without_a_recovery_record(self):
        events = self.upgrade(online=True, fail_stop=True, expected_code=81)
        self.assertEqual(events, ["capture-network", "stop-service", "stop-container", "start-service"])

    def upgrade(self, *, online, fail_start=False, fail_stop=False, expected_code=0):
        with tempfile.TemporaryDirectory(prefix="cage-cloud-upgrade-") as directory:
            profile = Path(directory)
            root = profile / "cloud-host"
            commands = profile / "commands"
            config = profile / "config.json"
            events = profile / "events"
            commands.mkdir()
            (root / "bin").mkdir(parents=True)
            (root / "owner").write_text(str(config), encoding="utf-8")
            (root / "ready").touch()
            config.write_text("{}", encoding="utf-8")

            def stub(path, body):
                path.write_text("#!/bin/sh\n" + body + "\n", encoding="utf-8")
                path.chmod(0o700)

            stub(commands / "uname", 'case "$1" in -s) echo Linux;; -m) echo x86_64;; esac')
            stub(commands / "loginctl", "exit 0")
            stub(commands / "od", "echo 7f454c4602010100000000000000000002003e00")
            stub(commands / "systemctl", """
case "$2" in
  stop) echo stop-service >> "$TEST_EVENTS";;
  start)
    echo start-service >> "$TEST_EVENTS"
    if test -s "$TEST_ROOT/upgrade-network.json"; then
      test "$(cat "$TEST_ROOT/upgrade-network.json")" = '{"target_version":"test-upgrade","pause_version":0}' || exit 1
      echo handoff-present >> "$TEST_EVENTS"
      test "$TEST_FAIL_START" = 0 || exit 1
    fi
    ;;
esac
""")
            stub(root / "bin" / "cage", """
case "$*" in
  stop) echo normal-stop >> "$TEST_EVENTS";;
  "container-runtime stop")
    echo stop-container >> "$TEST_EVENTS"
    test "$TEST_FAIL_STOP" = 0
    ;;
esac
""")
            old_binary = (root / "bin" / "cage").read_bytes()
            payload = io.BytesIO()
            with tarfile.open(fileobj=payload, mode="w") as archive:
                cage = b"""#!/bin/sh
test "$1" = cloud-upgrade-network || exit 1
echo capture-network >> "$TEST_EVENTS"
if test "$TEST_ONLINE" = 1; then
  printf '{"target_version":"test-upgrade","pause_version":0}'
fi
"""
                for name, content in (("cage.gz", cage), ("mihomo.gz", b"fixture")):
                    packed = gzip.compress(content)
                    entry = tarfile.TarInfo(name)
                    entry.size = len(packed)
                    archive.addfile(entry, io.BytesIO(packed))

            data = payload.getvalue()
            script = Path(__file__).with_name("lifecycle.sh")
            result = subprocess.run(
                ["bash", str(script), "upgrade", "cage", str(config), hashlib.sha256(data).hexdigest()],
                env={**os.environ, "PATH": os.pathsep.join((str(commands), os.defpath)),
                     "TEST_EVENTS": str(events), "TEST_ROOT": str(root),
                     "TEST_ONLINE": str(int(online)), "TEST_FAIL_START": str(int(fail_start)),
                     "TEST_FAIL_STOP": str(int(fail_stop))},
                input=data, capture_output=True, timeout=10, check=False,
            )
            self.assertEqual(result.returncode, expected_code, result.stderr.decode())
            installed_binary = (root / "bin" / "cage").read_bytes()
            self.assertEqual(installed_binary, cage if expected_code == 0 else old_binary)
            return events.read_text(encoding="utf-8").splitlines()


if __name__ == "__main__":
    unittest.main()
