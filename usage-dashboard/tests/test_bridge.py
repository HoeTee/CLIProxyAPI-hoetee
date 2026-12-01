#!/usr/bin/env python3
"""Offline tests for hour assembly, cache coalesce, and secret scan."""

import json
import os
import sys
import unittest
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime
from pathlib import Path
from threading import Event
from unittest.mock import patch

ROOT = Path(__file__).resolve().parent
APP = ROOT.parent / "app"
sys.path.insert(0, str(APP))
import server  # noqa: E402

FIXTURES = ROOT / "fixtures"
FIXTURE_SUMMARY = FIXTURES / "summary.json"
FIXTURE_ROWS = FIXTURES / "requests-sanitized.json"
FIXTURE_META = FIXTURES / "meta.json"


class AssembleTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.summary = json.loads(FIXTURE_SUMMARY.read_text())
        cls.rows = json.loads(FIXTURE_ROWS.read_text())
        cls.meta = json.loads(FIXTURE_META.read_text())
        cls.payload = server.assemble_hours(
            cls.summary, cls.rows, cls.meta["roster"], cls.meta["from"], cls.meta["to"], tenant="union_staff"
        )

    def test_nine_users(self):
        self.assertEqual(len(self.payload["users"]), 9)

    def test_totals_and_token_formula(self):
        t = self.payload["totals"]
        self.assertEqual(t["calls"], 7)
        self.assertEqual(t["tokens"], (t["input_tokens"] or 0) + (t["output_tokens"] or 0))
        self.assertEqual(t["tokens"], 130)
        self.assertEqual(t["points"], "5.00")

    def test_hours_match_calls(self):
        self.assertTrue(self.payload["consistency"]["hours_sum_equals_calls"])
        by = {u["id"]: u for u in self.payload["users"]}
        self.assertEqual(by["example_1"]["calls"], 3)
        self.assertEqual(by["example_2"]["calls"], 2)
        self.assertEqual(by["example_3"]["calls"], 2)
        self.assertEqual(by["example_1"]["hours_sum"], 3)
        self.assertTrue(all(u["hours_match_calls"] for u in self.payload["users"]))
        self.assertEqual(sum(u["calls"] for u in self.payload["users"]), 7)

    def test_current_hour_in_progress_no_future(self):
        self.assertEqual(self.payload["current_hour"], "12:00")
        self.assertEqual(self.payload["hours"][0], "00:00")
        self.assertEqual(self.payload["hours"][-1], "12:00")
        self.assertNotIn("13:00", self.payload["hours"])
        for u in self.payload["users"]:
            labels = [h["hour"] for h in u["hours"]]
            self.assertEqual(labels, self.payload["hours"])
            self.assertTrue(u["hours"][-1]["in_progress"])
            self.assertFalse(any(h["in_progress"] for h in u["hours"][:-1]))

    def test_no_call_users_unrecorded_not_zero(self):
        zeros = [u for u in self.payload["users"] if u["calls"] == 0]
        self.assertEqual(len(zeros), 6)
        for u in zeros:
            self.assertIsNone(u["points"])
            self.assertIsNone(u["tokens"])

    def test_secret_scan_clean(self):
        os.environ.setdefault("CLIPROXY_MANAGEMENT_KEY", "not-the-real-key-for-scan")
        hits = server._sanitize_scan(self.payload)
        self.assertEqual(hits, [])
        text = json.dumps(self.payload)
        self.assertNotIn("X-Management-Key", text)
        self.assertNotIn("CLIPROXY", text)


class CacheTests(unittest.TestCase):
    def test_concurrent_readers_share_report_until_new_cutoff(self):
        calls = []
        entered, release = Event(), Event()
        base = datetime.fromisoformat("2026-11-22T12:00:00+08:00")
        changed = base.replace(second=15)

        def fetch(key, period, cutoff, *, scope):
            calls.append(cutoff)
            entered.set()
            self.assertTrue(release.wait(5))
            return {"to": cutoff.isoformat()}

        with (patch.object(server, "_cutoff_cache", server.ShortCache()),
              patch.object(server, "_report_cache", server.ShortCache()),
              patch.object(server, "_now", return_value=base) as now,
              patch.object(server.time, "monotonic", return_value=0) as time,
              patch.object(server, "fetch_period", side_effect=fetch),
              ThreadPoolExecutor(max_workers=3) as pool):
            first = pool.submit(server.get_cached_payload, "k")
            self.assertTrue(entered.wait(5))
            followers = [pool.submit(server.get_cached_payload, "k") for _ in range(2)]
            release.set()
            self.assertEqual(first.result(5)["to"], base.isoformat())
            self.assertTrue(all(f.result(5)["served_from_cache"] for f in followers))
            self.assertEqual(calls, [base])
            now.return_value = changed
            time.return_value = 15
            fresh = server.get_cached_payload("k")
            self.assertEqual(calls, [base, changed])
            self.assertFalse(fresh["served_from_cache"])
            self.assertEqual(fresh["to"], changed.isoformat())


if __name__ == "__main__":
    unittest.main(verbosity=2)
