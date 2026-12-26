#!/usr/bin/env python3
"""Offline tests for hour assembly, cache coalesce, and secret scan."""

import json
import os
import sys
import unittest
from pathlib import Path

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

    def test_only_active_users(self):
        self.assertCountEqual([u["id"] for u in self.payload["users"]], ["heyuling", "panjiawan", "zhuwanting"])

    def test_totals_and_token_formula(self):
        t = self.payload["totals"]
        self.assertEqual(t["calls"], 579)
        self.assertEqual(t["tokens"], (t["input_tokens"] or 0) + (t["output_tokens"] or 0))
        self.assertEqual(t["tokens"], 82412267)
        self.assertEqual(t["points"], "7920.898410")

    def test_hours_match_calls(self):
        self.assertTrue(self.payload["consistency"]["hours_sum_equals_calls"])
        by = {u["id"]: u for u in self.payload["users"]}
        self.assertEqual(by["heyuling"]["calls"], 295)
        self.assertEqual(by["panjiawan"]["calls"], 266)
        self.assertEqual(by["zhuwanting"]["calls"], 18)
        self.assertEqual(by["heyuling"]["hours_sum"], 295)
        self.assertTrue(all(u["hours_match_calls"] for u in self.payload["users"]))
        self.assertEqual(sum(u["calls"] for u in self.payload["users"]), 579)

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

    def test_directory_enriches_names_without_restricting_history(self):
        roster = [("heyuling", "Current name"), ("idle", "Idle")]
        report = server.assemble_hours(self.summary, self.rows, roster, self.meta["from"], self.meta["to"],
                                       tenant="union_staff")
        names = {u["id"]: u["name"] for u in report["users"]}
        self.assertEqual(names["heyuling"], "Current name")
        self.assertEqual(names["panjiawan"], "潘佳莞")
        self.assertNotIn("idle", names)
        self.assertEqual(report["totals"], self.payload["totals"])

    def test_secret_scan_clean(self):
        os.environ.setdefault("CLIPROXY_MANAGEMENT_KEY", "not-the-real-key-for-scan")
        hits = server._sanitize_scan(self.payload)
        self.assertEqual(hits, [])
        text = json.dumps(self.payload)
        self.assertNotIn("X-Management-Key", text)
        self.assertNotIn("CLIPROXY", text)


if __name__ == "__main__":
    unittest.main(verbosity=2)
