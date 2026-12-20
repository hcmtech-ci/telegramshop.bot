"""Isolated worker tests. All service operations are mocked."""
import importlib.util
import os
from pathlib import Path
import sys
import tempfile
import types
import unittest
from unittest.mock import patch

if sys.platform == "win32":
    sys.modules.setdefault("fcntl", types.ModuleType("fcntl"))
spec = importlib.util.spec_from_file_location("worker", Path(__file__).resolve().parents[1] / "update-worker.py")
worker = importlib.util.module_from_spec(spec)
spec.loader.exec_module(worker)

if sys.platform == "win32":
    class WindowsTestOS:
        O_NOFOLLOW = 0
        O_NONBLOCK = 0
        def __getattr__(self, name):
            return getattr(os, name)
    worker.os = WindowsTestOS()


class WorkerTests(unittest.TestCase):
    def test_version_and_hosts(self):
        self.assertGreater(worker.version_tuple("v1.10.0_hcm"), worker.version_tuple("v1.9.9_hcm"))
        for v in ("v01.0.0_hcm", "../v1.0.0_hcm", "v1.0.0"):
            with self.assertRaises(ValueError):
                worker.version_tuple(v)
        self.assertTrue(worker.allowed("https://github.com/example"))
        self.assertFalse(worker.allowed("http://github.com/example"))
        self.assertFalse(worker.allowed("https://github.com.evil.test/example"))

    def scenario(self, healthy, pending=False, action="update", bad_version=False):
        import json
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            queue = root / "request.json"
            queue.write_text(json.dumps({"version": "v1.0.1_hcm" if action=="update" else "v1.0.0_hcm", "action": action}))
            status = root / "status.json"
            status.write_text(json.dumps({"previous":"v1.0.0_hcm"}))
            events, states = [], []
            def run(*args):
                events.append(args)
                if args[1:2] == ("status",):
                    return "v1.0.0_hcm" if action=="update" else "v1.0.1_hcm"
                if args[0] == "runuser" and args[-1] == "--version":
                    if bad_version: return "v9.9.9_hcm"
                    return "v1.0.1_hcm" if action == "update" else "v1.0.0_hcm"
                if args[0] == "runuser":
                    return "1,29"
                return ""
            def record(*args, **kwargs):
                states.append((args, kwargs))
            temp_module=types.SimpleNamespace(mkstemp=tempfile.mkstemp, TemporaryDirectory=lambda **kw: tempfile.TemporaryDirectory(prefix="hcm-test-", dir=root))
            with patch.object(worker, "tempfile", temp_module), \
                 patch.multiple(worker, ROOT=root, QUEUE=queue, STATUS=status, BACKUPS=root), \
                 patch.object(worker, "run", side_effect=run), \
                 patch.object(worker, "status", side_effect=record), \
                 patch.object(worker, "verify_package", return_value="a"*64), \
                 patch.object(worker, "db_versions", return_value="1,29"), \
                 patch.object(worker, "pending_operations", return_value=pending), \
                 patch.object(worker, "healthy", side_effect=healthy), \
                 patch.dict(os.environ, {"DB_PATH":str(root / "shop.sqlite3")}):
                try:
                    worker.main()
                except ValueError:
                    if not pending and healthy == [True]:
                        raise
            return events, states

    def test_success(self):
        events, states = self.scenario([True])
        self.assertTrue(any("release-backup" in e for e in events))
        self.assertTrue(any(e[:3] == ("systemctl","start","hcm-go.service") for e in events))
        self.assertEqual(states[-1][0][0], "completed")

    def test_failed_health_reverts(self):
        events, states = self.scenario([False, True])
        self.assertEqual(states[-1][0][0], "rolled_back")
        activations=[e for e in events if "activate" in e]
        self.assertEqual(activations[-1][-1], "v1.0.0_hcm")

    def test_failed_rollback_retains_previous_target(self):
        events, states = self.scenario([False, True], action="rollback")
        self.assertEqual(states[-1][0][:3], ("rolled_back", "v1.0.1_hcm", "v1.0.0_hcm"))

    def test_mismatched_embedded_version_rejected(self):
        with self.assertRaisesRegex(ValueError, "Embedded release version mismatch"):
            self.scenario([True], bad_version=True)
    def test_pending_prevents_activation(self):
        events, _ = self.scenario([True], pending=True)
        self.assertFalse(any("activate" in e for e in events))


    def test_interrupted_recovery_never_retries_job(self):
        import json
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            status = root / "status.json"
            events = []
            def run(*args):
                events.append(args)
                if args[-1] == "--version": return "v1.0.0_hcm"
                if args[-1] == "--schema-versions": return "1,29"
                return ""
            with patch.multiple(worker, STATUS=status, ROOT=root), \
                 patch.object(worker, "run", side_effect=run), \
                 patch.object(worker, "db_versions", return_value="1,29"), \
                 patch.object(worker, "healthy", return_value=True):
                worker.write_recovery("v1.0.1_hcm", "v1.0.0_hcm", "1,29")
                self.assertTrue(worker.recover_interrupted())
                self.assertFalse(any(p.exists() for p in worker.recovery_paths()))
                self.assertEqual(json.loads(status.read_text())["state"], "rolled_back")
                self.assertTrue(any("activate" in e and e[-1] == "v1.0.0_hcm" for e in events))

    def test_schema_mismatch_blocks_recovery_and_new_jobs(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            with patch.multiple(worker, STATUS=root/"status.json", ROOT=root), \
                 patch.object(worker, "db_versions", return_value="1,30"), \
                 patch.object(worker, "run") as run:
                worker.write_recovery("v1.0.1_hcm", "v1.0.0_hcm", "1,29")
                self.assertTrue(worker.recover_interrupted())
                self.assertTrue(worker.recovery_paths()[1].exists())
                with self.assertRaisesRegex(ValueError, "Recovery review required"):
                    worker.main()
                run.assert_not_called()

if __name__ == "__main__":
    unittest.main()
