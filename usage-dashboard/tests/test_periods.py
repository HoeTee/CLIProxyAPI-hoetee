#!/usr/bin/env python3
"""Windows, coverage, param allow-list, and bucket consistency tests."""

import json
import sys
import unittest
from datetime import datetime
from pathlib import Path

ROOT = Path(__file__).resolve().parent
APP = ROOT.parent / "app"
sys.path.insert(0, str(APP))
import periods  # noqa: E402
import server  # noqa: E402

TZ = periods.TZ


class WindowTests(unittest.TestCase):
    def test_friday_nov20(self):
        now = datetime(2026, 11, 20, 13, 13, 24, tzinfo=TZ)
        s, e = periods.period_window("today", now)
        self.assertEqual(s.isoformat(), "2026-11-20T00:00:00+08:00")
        self.assertEqual(e.isoformat(), "2026-11-20T13:13:24+08:00")
        s, e = periods.period_window("week", now)
        self.assertEqual(s.isoformat(), "2026-11-16T00:00:00+08:00")
        s, e = periods.period_window("month", now)
        self.assertEqual(s.isoformat(), "2026-11-01T00:00:00+08:00")

    def test_monday_start(self):
        now = datetime(2026, 11, 16, 0, 0, 0, tzinfo=TZ)
        s, e = periods.period_window("week", now)
        self.assertEqual(s.isoformat(), "2026-11-16T00:00:00+08:00")
        self.assertEqual(e, now)

    def test_month_start(self):
        now = datetime(2026, 11, 1, 0, 0, 0, tzinfo=TZ)
        s, e = periods.period_window("month", now)
        self.assertEqual(s.isoformat(), "2026-11-01T00:00:00+08:00")

    def test_new_year_week_crosses_year(self):
        now = datetime(2026, 1, 1, 12, 0, 0, tzinfo=TZ)
        s, e = periods.period_window("week", now)
        self.assertEqual(s.isoformat(), "2025-12-29T00:00:00+08:00")
        self.assertEqual(e.isoformat(), "2026-01-01T12:00:00+08:00")
        s, e = periods.period_window("month", now)
        self.assertEqual(s.isoformat(), "2026-01-01T00:00:00+08:00")

    def test_unsupported_period(self):
        now = datetime(2026, 11, 20, 12, 0, 0, tzinfo=TZ)
        with self.assertRaises(ValueError):
            periods.period_window("yesterday", now)
        self.assertIsNone(periods.parse_period_param("http://evil.test/x"))
        self.assertIsNone(periods.parse_period_param("today/../month"))
        self.assertEqual(periods.parse_period_param("Today"), "today")


class CoverageTests(unittest.TestCase):
    def test_month_incomplete_week_complete(self):
        now = datetime(2026, 11, 20, 13, 13, 24, tzinfo=TZ)
        cov = "2026-11-11T06:48:56.289Z"
        month = periods.coverage_info(*periods.period_window("month", now), cov)
        week = periods.coverage_info(*periods.period_window("week", now), cov)
        today = periods.coverage_info(*periods.period_window("today", now), cov)
        self.assertFalse(month["coverage_complete"])
        self.assertTrue(month["unknown_before_coverage"])
        self.assertTrue(month["recorded_from"].startswith("2026-11-11T14:48:56"))
        self.assertTrue(week["coverage_complete"])
        self.assertTrue(today["coverage_complete"])

    def test_day_status(self):
        now = datetime(2026, 11, 20, 13, 0, 0, tzinfo=TZ)
        cov = "2026-11-11T06:48:56.289Z"
        self.assertEqual(periods.day_status(datetime(2026, 11, 1, tzinfo=TZ), now, cov), "outside_coverage")
        self.assertEqual(periods.day_status(datetime(2026, 11, 11, tzinfo=TZ), now, cov), "partial")
        self.assertEqual(periods.day_status(datetime(2026, 11, 16, tzinfo=TZ), now, cov), "complete")
        self.assertEqual(periods.day_status(datetime(2026, 11, 20, tzinfo=TZ), now, cov), "in_progress")


class QueryAllowlistTests(unittest.TestCase):
    def test_usage_query_allows_only_period(self):
        self.assertEqual(server.allowed_usage_query({"period": "week"}), "week")
        self.assertIsNone(server.allowed_usage_query({"period": "week", "from": "2020-01-01"}))
        self.assertIsNone(server.allowed_usage_query({"period": "http://127.0.0.1"}))
        self.assertIsNone(server.allowed_usage_query({"url": "https://example.com"}))
        self.assertIsNone(server.allowed_usage_query({}))
        self.assertEqual(server.allowed_usage_query({"period": "month", "_": "1"}), "month")


class BucketConsistencyTests(unittest.TestCase):
    def test_week_daily_sum_matches_fixture_totals(self):
        path = ROOT / "fixtures" / "periods-sanitized.json"
        data = json.loads(path.read_text())
        week_total = data["periods"]["week"]["totals"]["calls"]
        day_sum = sum((d["totals"]["calls"] or 0) for d in data["daily"] if "2026-01-12" <= d["day"] <= "2026-01-16")
        self.assertEqual(day_sum, week_total)
        self.assertEqual(week_total, data["periods"]["month"]["totals"]["calls"])
        # month equals week in this snapshot, but month is still incomplete due to coverage
        now = datetime(2026, 11, 20, 13, 13, 24, tzinfo=TZ)
        month = periods.coverage_info(*periods.period_window("month", now), "2026-11-11T06:48:56.289Z")
        self.assertFalse(month["coverage_complete"])


if __name__ == "__main__":
    unittest.main(verbosity=2)
