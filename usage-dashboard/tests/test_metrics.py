#!/usr/bin/env python3
"""Day/week/month metric buckets, unknown tokens, and synthetic billing cases."""

from __future__ import annotations

import json
import sys
import unittest
from datetime import datetime
from decimal import Decimal
from pathlib import Path

ROOT = Path(__file__).resolve().parent
APP = ROOT.parent / "app"
sys.path.insert(0, str(APP))
import periods  # noqa: E402
import server  # noqa: E402

FIXTURES = ROOT / "fixtures"
TZ = periods.TZ



def period_as_summary(period: dict) -> dict:
    """Rebuild the management summary shape from a sanitized period fixture."""
    clients = []
    billing = []
    for u in period.get("users") or []:
        clients.append(
            {
                "tenant_id": "union_staff",
                "client_id": u["id"],
                "user_name": u.get("name") or u["id"],
                "calls": u.get("calls") or 0,
                "input_tokens": u.get("input") if u.get("input") is not None else u.get("input_tokens"),
                "output_tokens": u.get("output") if u.get("output") is not None else u.get("output_tokens"),
            }
        )
        if u.get("points") is not None:
            billing.append({"client_id": u["id"], "unit": "points", "charged": u["points"]})
    totals = dict(period.get("totals") or {})
    return {
        "coverage_start": period.get("coverage_start"),
        "identity_coverage": {"unknown_usage": period.get("unknown_usage")},
        "token_coverage": period.get("token_coverage"),
        "totals": totals,
        "tenant_clients": clients,
        "billing": billing,
    }


class RealFixtureHourMetrics(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        summary = json.loads((FIXTURES / "summary.json").read_text())
        rows = json.loads((FIXTURES / "requests-sanitized.json").read_text())
        meta = json.loads((FIXTURES / "meta.json").read_text())
        cls.payload = server.assemble_hours(summary, rows, meta["roster"], meta["from"], meta["to"], tenant="union_staff")
        cls.by = {u["id"]: u for u in cls.payload["users"]}

    def test_hours_include_tokens_and_do_not_invent_points(self):
        self.assertTrue(self.payload["consistency"]["hours_sum_equals_calls"])
        u = self.by["heyuling"]
        self.assertEqual(u["calls"], 295)
        self.assertTrue(any(h.get("tokens_recorded") for h in u["hours"]))
        self.assertEqual(sum(h["calls"] for h in u["hours"]), 295)
        # Request fixture has no billing; do not fill fake 0 points.
        for h in u["hours"]:
            self.assertIsNone(h["charged_points"])
            self.assertFalse(h["points_recorded"])
            if h["calls"] == 0:
                self.assertIsNone(h["total_tokens"])
                self.assertFalse(h["tokens_recorded"])

    def test_missing_token_observations_are_partial_not_zero_filled(self):
        u = self.by["zhuwanting"]
        hour = {h["hour"]: h for h in u["hours"]}["11:00"]
        self.assertGreater(hour["calls"], 0)
        self.assertTrue(hour["tokens_recorded"])
        self.assertTrue(hour["tokens_partial"])
        self.assertIsNotNone(hour["total_tokens"])
        self.assertGreater(hour["total_tokens"], 0)
        # Zero-call hours stay unrecorded, not 0 tokens.
        zero = next(h for h in u["hours"] if h["calls"] == 0 and h["hour"] != "12:00")
        self.assertIsNone(zero["total_tokens"])

class SyntheticBillingHours(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        raw = json.loads((FIXTURES / "synthetic-billing-rows.json").read_text())
        cls.raw = raw
        roster = [tuple(x) for x in raw["roster"]]
        cls.payload = server.assemble_hours(raw["summary"], raw["rows"], roster, raw["from"], raw["to"],
                                            tenant="union_staff")
        cls.by = {u["id"]: u for u in cls.payload["users"]}

    def test_comment_marks_synthetic(self):
        self.assertIn("SYNTHETIC", self.raw["comment"])
        html = (APP / "static" / "index.html").read_text(encoding="utf-8")
        self.assertNotIn("demo_a", html)
        self.assertNotIn("示例A", html)

    def test_hourly_points_and_partial_tokens(self):
        u = self.by["demo_a"]
        hours = {h["hour"]: h for h in u["hours"]}
        one = hours["01:00"]
        self.assertEqual(one["calls"], 2)
        self.assertEqual(one["total_tokens"], 175)
        self.assertEqual(one["input_tokens"] + one["output_tokens"], 175)
        self.assertEqual(Decimal(one["charged_points"]), Decimal("1.75"))
        self.assertTrue(one["points_recorded"])
        self.assertFalse(one["points_partial"])
        two = hours["02:00"]
        self.assertEqual(two["calls"], 1)
        self.assertIsNone(two["total_tokens"])
        self.assertFalse(two["tokens_recorded"])
        self.assertIsNone(two["charged_points"])
        self.assertFalse(two["points_recorded"])
        idle = hours["00:00"]
        self.assertEqual(idle["calls"], 0)
        self.assertIsNone(idle["total_tokens"])
        self.assertIsNone(idle["charged_points"])
        self.assertNotIn("demo_b", self.by)
        self.assertTrue(u["hours_match_calls"])


class RecordedUsageTests(unittest.TestCase):
    def test_usage_and_buckets_are_scoped_to_each_period(self):
        cutoff = datetime.fromisoformat("2026-12-03T10:00:00+08:00")
        today = cutoff.replace(hour=0)
        yesterday = today.replace(day=2)

        def row(cid, calls=0, tokens=None, charge=None):
            return {
                "tenant_id": "staff", "client_id": cid, **dict.fromkeys(server.CALL_METRICS, 0),
                "calls": calls, "succeeded": calls, "imported": int(bool(tokens) and not calls),
                "input_tokens": 0 if tokens else None, "output_tokens": tokens,
                "charged": charge, "charged_calls": calls,
                "token_coverage": {"requests_without_observation": 0, "input_reported": calls,
                                   "output_reported": calls},
            }

        current = [row("import", tokens=17), row("charge", charge="0.00000001"), row("zero", charge="0")]
        earlier = [row("previous", 2, 13, "0.20")]
        hourly = server.ReportSeries(None, {today: current}, frozenset())
        daily = server.ReportSeries(None, {yesterday: earlier, today: current}, frozenset())
        roster = [("idle", "Idle"), ("previous", "Previous"), ("import", "Imported")]
        reports = server._assemble_reports(cutoff, "staff", "codex", "credits", roster, hourly, daily, 1)
        for period, report in reports.items():
            with self.subTest(period=period):
                users = {u["id"]: u for u in report["users"]}
                is_today = period == "today"
                self.assertEqual(set(users), {"import", "charge"} if is_today else {"import", "charge", "previous"})
                self.assertEqual(users["import"]["name"], "Imported")
                self.assertEqual(users["charge"]["name"], "charge")
                self.assertEqual(report["to"], cutoff.isoformat())
                totals = report["totals"]
                self.assertEqual(totals["calls"], 0 if is_today else 2)
                self.assertEqual(totals["tokens"], 17 if is_today else 30)
                self.assertEqual(totals["billed_amount"], "0.00000001" if is_today else "0.20000001")
                self.assertIsNone(totals["points"])
                key = "hours" if is_today else "days"
                for metric in ("calls", "tokens", "points"):
                    self.assertTrue(report["consistency"][key + "_sum_equals_" + metric])
                for user in users.values():
                    buckets = user[key]
                    self.assertEqual(sum(b["calls"] or 0 for b in buckets), user["calls"])
                    self.assertEqual(sum(b["total_tokens"] or 0 for b in buckets), user["tokens"] or 0)
                    self.assertEqual(sum(Decimal(b["billed_amount"] or 0) for b in buckets),
                                     Decimal(user["billed_amount"] or 0))
                if not is_today:
                    self.assertEqual(users["previous"]["days"][-1]["calls"], 0)
                    self.assertEqual(sum(day["total_tokens"] or 0 for day in report["days"]), totals["tokens"])


class WeekMonthDayMetrics(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        data = json.loads((FIXTURES / "periods-sanitized.json").read_text())
        cls.data = data
        daily = {}
        for day in data["daily"]:
            daily[day["day"]] = day
        today_users = data["periods"]["today"]["users"]
        today_idx = {"_totals": data["periods"]["today"]["totals"]}
        for u in today_users:
            today_idx[u["id"]] = u
        now = datetime(2026, 11, 20, 13, 14, 40, tzinfo=TZ)
        week = data["periods"]["week"]
        month = data["periods"]["month"]
        roster = json.loads((FIXTURES / "meta.json").read_text(encoding="utf-8"))["roster"]
        cls.week = server.assemble_days(
            period_as_summary(week), roster, week["from"], week["to"], "week", daily, today_idx, tenant="union_staff"
        )
        cls.month = server.assemble_days(
            period_as_summary(month), roster, month["from"], month["to"], "month", daily, today_idx, tenant="union_staff"
        )

    def test_week_bucket_sums_match_period_totals_for_three_metrics(self):
        self.assertTrue(self.week["consistency"]["days_sum_equals_calls"])
        self.assertTrue(self.week["consistency"]["days_sum_equals_tokens"])
        self.assertTrue(self.week["consistency"]["days_sum_equals_points"])
        self.assertEqual(self.week["totals"]["calls"], self.data["periods"]["week"]["totals"]["calls"])
        self.assertEqual(self.week["totals"]["tokens"], self.data["periods"]["week"]["totals"]["tokens"])
        by = {u["id"]: u for u in self.week["users"]}
        src = {u["id"]: u for u in self.data["periods"]["week"]["users"]}
        self.assertEqual(set(by), set(src))
        self.assertEqual({u["id"] for u in self.month["users"]}, set(src))
        for cid, u in by.items():
            rec = src[cid]
            expected_calls = rec["calls"]
            expected_tokens = rec.get("tokens")
            expected_points = rec.get("points")
            self.assertEqual(u["calls"], expected_calls, cid)
            self.assertEqual(u["tokens"], expected_tokens, cid)
            if expected_points is None:
                self.assertIsNone(u["points"])
            else:
                self.assertEqual(Decimal(u["points"]), Decimal(str(expected_points)))
            self.assertTrue(u["days_match_calls"])
            self.assertTrue(u["days_match_tokens"])
            self.assertTrue(u["days_match_points"])
            # Zero-call days are unrecorded, not 0 points/tokens.
            for d in u["days"]:
                if d["status"] != "outside_coverage" and d["calls"] == 0:
                    self.assertIsNone(d["charged_points"])
                    self.assertIsNone(d["total_tokens"])

    def test_month_outside_coverage_is_not_zero(self):
        self.assertFalse(self.month["coverage_complete"])
        u = next(x for x in self.month["users"] if x["id"] == "heyuling")
        outside = [d for d in u["days"] if d["status"] == "outside_coverage"]
        self.assertGreaterEqual(len(outside), 10)
        for d in outside:
            self.assertIsNone(d["calls"])
            self.assertIsNone(d["charged_points"])
            self.assertIsNone(d["total_tokens"])
            self.assertFalse(d["tokens_recorded"])
        partial = next(d for d in u["days"] if d["date"] == "2026-11-11")
        self.assertEqual(partial["status"], "partial")
        # No recorded usage that day in the fixture — not a fabricated zero-token day with calls.
        self.assertEqual(partial["calls"], 0)
        self.assertIsNone(partial["total_tokens"])


if __name__ == "__main__":
    unittest.main(verbosity=2)
