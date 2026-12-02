"""Test snapshot publication, restart, scope isolation, and refresh failure."""

import sys
import threading
import unittest
from datetime import datetime, timedelta
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest.mock import Mock, patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "app"))
import snapshots


class SnapshotTests(unittest.TestCase):
    def setUp(self):
        directory = TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.path = Path(directory.name) / "snapshots" / "latest.json"
        self.cutoff = datetime.fromisoformat("2026-11-30T23:59:59+08:00")
        self.now = Mock(return_value=self.cutoff)
        self.snapshot = snapshots.Snapshot("scope-a", self.cutoff, self.cutoff, {"codex": ["staff"]}, {})

    def test_restart_uses_only_its_authorized_snapshot_and_marks_old_cutoff(self):
        publish = snapshots.SnapshotPublisher(self.path, lambda: self.snapshot, self.now)
        self.assertEqual(publish.select("scope-a"), (None, False))
        self.assertTrue(publish.refresh())
        restarted = snapshots.SnapshotPublisher(self.path, Mock(), self.now)
        self.assertEqual(restarted.select("scope-a"), (self.snapshot, False))
        self.assertEqual(restarted.select("different-credential-or-scope"), (None, False))
        self.now.return_value = self.cutoff + timedelta(seconds=1)
        self.assertEqual(restarted.select("scope-a"), (self.snapshot, True))

    def test_failed_build_or_write_keeps_previous_complete_file(self):
        build = Mock(return_value=self.snapshot)
        publish = snapshots.SnapshotPublisher(self.path, build, self.now)
        self.assertTrue(publish.refresh())
        previous = self.path.read_bytes()
        build.side_effect = OSError("upstream report unavailable")
        with self.assertLogs("usage-dashboard.snapshots", level="WARNING"):
            self.assertFalse(publish.refresh())
        self.assertEqual(publish.select("scope-a"), (self.snapshot, True))
        self.assertEqual(self.path.read_bytes(), previous)

        build.side_effect = None
        build.return_value = snapshots.Snapshot("scope-b", self.cutoff, self.cutoff, {}, {})
        with (patch.object(snapshots.os, "fsync", side_effect=OSError("disk unavailable")),
              self.assertLogs("usage-dashboard.snapshots", level="WARNING")):
            self.assertFalse(publish.refresh())
        self.assertEqual(list(self.path.parent.iterdir()), [self.path])
        self.assertEqual(self.path.read_bytes(), previous)
        self.assertEqual(publish.select("scope-b"), (None, False))

    def test_corrupt_previous_snapshot_is_ignored(self):
        self.path.parent.mkdir()
        self.path.write_text("{unfinished", encoding="utf-8")
        with self.assertLogs("usage-dashboard.snapshots", level="WARNING"):
            publish = snapshots.SnapshotPublisher(self.path, Mock(), self.now)
        self.assertEqual(publish.select("scope-a"), (None, False))

    def test_worker_refreshes_on_start_and_on_its_schedule(self):
        self.assertEqual(snapshots.INTERVAL_SECONDS, 300)
        started, release, second = threading.Event(), threading.Event(), threading.Event()
        entered = []

        def build():
            entered.append(threading.get_ident())
            if len(entered) == 1:
                started.set()
                if not release.wait(5):
                    raise TimeoutError("test did not release generation")
            else:
                second.set()
            return self.snapshot

        publisher = snapshots.SnapshotPublisher(self.path, build, self.now)
        with (patch.object(snapshots, "INTERVAL_SECONDS", 0.05),
              patch.object(snapshots, "RETRY_SECONDS", 0.01)):
            try:
                publisher.start()
                self.assertTrue(started.wait(5))
                self.assertEqual([publisher.select("scope-a") for _ in range(10)], [(None, False)] * 10)
                self.assertEqual(len(entered), 1)
                release.set()
                self.assertTrue(second.wait(5))
                self.assertEqual(len(set(entered)), 1)
                self.assertEqual(publisher.select("scope-a")[0], self.snapshot)
            finally:
                release.set()
                publisher.close()
