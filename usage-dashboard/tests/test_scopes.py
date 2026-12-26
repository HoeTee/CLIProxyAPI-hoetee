"""Verify the dashboard's HTTP contract against the gateway monitoring policy."""

import json
import sys
import threading
import unittest
from collections import Counter
from concurrent.futures import Future, ThreadPoolExecutor
from datetime import datetime
from http.server import ThreadingHTTPServer
from pathlib import Path
from tempfile import TemporaryDirectory
from urllib.error import HTTPError
from urllib.request import urlopen
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "app"))
import server


class ScopedUsageTests(unittest.TestCase):
    def test_catalog_and_usage_keep_committed_scopes_separate(self):
        fixtures = {
            ("union_staff", "glm-coding-plan"): ("alice", 11, "points", "1.25"),
            ("union_staff", "codex"): ("alice", 23, "credits", "0.20"),
            ("ops", "codex"): ("bob", 37, "credits", "0.75"),
            ("ops", "deepseek"): ("bob", 42, "CNY", "0.0123"),
            ("union_staff", "codex-pool-business"): ("alice", 19, "credits", "0.000"),
            ("union_staff", "no-charge"): ("alice", 29, None, None),
        }
        units = {"glm-coding-plan": "points", "codex": "credits", "deepseek": "CNY",
                 "codex-pool-business": "credits", "no-charge": ""}
        catalog = {"glm-coding-plan": "GLM", "codex": "Codex", "deepseek": "DeepSeek",
                   "codex-pool-business": "Business", "no-charge": "No charge",
                   "new-provider": "New Provider"}
        enabled = set(catalog)
        client_revision = "before-removal"
        roster = [{"id": "alice", "tenant_id": "union_staff"}, {"id": "bob", "tenant_id": "ops"}]
        report_reads = []
        client_reads = []
        options_unavailable = threading.Event()
        cutoff = datetime.fromisoformat("2026-11-22T16:00:00+08:00")

        def upstream(path, params, key):
            self.assertIn(key, {"test-board", "different-test-board"})
            if path == "/v0/management/usage-board/providers":
                if options_unavailable.is_set():
                    raise OSError("Fixture gateway unavailable")
                return {"client_revision": client_revision, "providers": [
                    {"id": provider, "name": name, "enabled": provider in enabled, "status": "active",
                     **({"unit": units[provider]} if provider in units else {})}
                    for provider, name in catalog.items()
                ]}
            if path == "/v0/management/tenants":
                return {"tenants": [{"id": "union_staff", "name": "Staff"},
                                    {"id": "ops", "name": "Operations"}, {"id": "private", "name": "Private"}]}
            if path == "/v0/management/clients":
                client_reads.append(key)
                return {"clients": roster}
            self.assertEqual(path, server.USAGE_SUMMARY_PATH)
            self.assertEqual(params["view"], "report_series")
            tenant, provider = params["tenant"], params["provider"]
            self.assertIn(provider, enabled)
            report_reads.append((provider, tenant, params["bucket"]))
            client, tokens, unit, amount = fixtures.get((tenant, provider), ("", 0, "points", "0"))
            charged = {unit: amount} if unit else {}
            if unit != "points":
                charged["points"] = "99"
            if not client and provider == "new-provider" and tenant == "ops":
                # Imported history has tokens but must not activate the picker.
                return {"view": "report_series", "series": [{
                    "at": "2026-11-22T00:00:00+08:00", "tenant_id": tenant, "client_id": "bob",
                    **dict.fromkeys(server.CALL_METRICS, 0), "imported": 1,
                    "input_tokens": 3, "output_tokens": 0,
                    "token_coverage": {"observations": 1, "input_reported": 1, "output_reported": 1,
                                       "cached_reported": 0, "requests_without_observation": 0},
                }]}
            return {"view": "report_series", "series": [{
                "at": "2026-11-22T00:00:00+08:00", "tenant_id": tenant, "client_id": client,
                **dict.fromkeys(server.CALL_METRICS, 0), "calls": 1, "succeeded": 1,
                "input_tokens": tokens, "output_tokens": 0,
                "token_coverage": {"observations": 1, "input_reported": 1, "output_reported": 1,
                                   "cached_reported": 0, "requests_without_observation": 0},
                "charged_by_unit": charged, "charged_calls_by_unit": dict.fromkeys(charged, 1),
            }] if client else []}

        with (
            patch.dict("os.environ", {"CLIPROXY_MANAGEMENT_KEY": "test-board", "USAGE_TENANTS": "union_staff,ops"}),
            patch.object(server, "_get", side_effect=upstream),
            patch.object(server, "_options_cache", {}),
            patch.object(server, "_tenant_cache", {}),
            patch.object(server, "_now", return_value=cutoff),
            TemporaryDirectory() as temp,
            ThreadingHTTPServer(("127.0.0.1", 0), server.Handler) as httpd,
        ):
            path = Path(temp) / "latest.json"
            httpd.snapshots = server.SnapshotPublisher(path, server._build_snapshot, server._now)
            thread = threading.Thread(target=httpd.serve_forever, daemon=True)
            thread.start()
            base = f"http://127.0.0.1:{httpd.server_address[1]}"

            def get(route):
                with urlopen(base + route, timeout=5) as response:
                    return json.load(response)

            def rejected(route, status, code):
                with self.assertRaises(HTTPError) as error:
                    get(route)
                with error.exception as response:
                    self.assertEqual(response.code, status)
                    self.assertEqual(json.load(response)["error"], code)

            try:
                pending = (503, "snapshot_pending")
                rejected("/api/usage?period=today&provider=codex&tenant=union_staff", *pending)
                rejected("/api/options?provider=codex", *pending)
                self.assertEqual(report_reads, [])
                self.assertTrue(httpd.snapshots.refresh())

                self.assertEqual(get("/api/options")["defaults"]["tenant"], "union_staff")
                self.assertEqual(set(row["id"] for row in get("/api/options")["tenants"]), {"union_staff", "ops"})
                providers = {row["id"]: row for row in get("/api/options")["providers"]}
                self.assertEqual(set(providers), set(catalog))
                self.assertEqual(providers["codex-pool-business"]["unit"], "credits")
                self.assertEqual({row["id"] for row in get("/api/options?provider=codex")["tenants"]},
                                 {"union_staff", "ops"})
                self.assertEqual([row["id"] for row in get("/api/options?provider=glm-coding-plan")["tenants"]],
                                 ["union_staff"])
                self.assertEqual(get("/api/options?provider=deepseek")["defaults"]["tenant"], "ops")
                self.assertEqual(get("/api/options?provider=new-provider")["tenants"], [])

                for period in server.periods.PERIODS:
                    imported = get(f"/api/usage?period={period}&provider=new-provider&tenant=ops")
                    self.assertEqual([(u["id"], u["calls"], u["tokens"]) for u in imported["users"]],
                                     [("bob", 0, 3)])
                    empty = get(f"/api/usage?period={period}&provider=deepseek&tenant=union_staff")
                    self.assertEqual(empty["users"], [])
                    for (tenant, provider), (user, tokens, unit, amount) in fixtures.items():
                        url = f"/api/usage?period={period}&provider={provider}&tenant={tenant}"
                        payload = get(url)
                        self.assertEqual((payload["provider"], payload["tenant"]), (provider, tenant))
                        self.assertEqual([row["id"] for row in payload["users"]], [user])
                        self.assertEqual(payload["totals"]["tokens"], tokens)
                        self.assertEqual(payload["billing_unit"], unit)
                        self.assertEqual(payload["totals"]["billed_amount"], amount)
                        self.assertEqual(payload["totals"]["points"], amount if unit == "points" else None)
                        if period == "today":
                            self.assertEqual(payload["users"][0]["hours"][0]["billed_amount"], amount)
                        self.assertEqual(payload["snapshot_generated_at"], cutoff.isoformat())
                        self.assertFalse(payload["snapshot_stale"])
                        self.assertTrue(payload["served_from_cache"])
                self.assertEqual(Counter(report_reads), Counter({
                    (provider, tenant, kind): 1 for tenant in ("union_staff", "ops")
                    for provider in catalog for kind in ("hour", "day")
                }))
                self.assertEqual(client_reads, ["test-board"])
                self.assertNotIn("test-board", path.read_text(encoding="utf-8"))

                httpd.snapshots = server.SnapshotPublisher(path, server._build_snapshot, server._now)
                self.assertEqual(get("/api/today")["totals"]["tokens"], 82)
                before_failure = list(report_reads)
                with (patch.object(httpd.snapshots, "_build", side_effect=OSError("Fixture query failed")),
                      self.assertLogs("usage-dashboard.snapshots", level="WARNING")):
                    self.assertFalse(httpd.snapshots.refresh())
                stale = get("/api/today")
                self.assertTrue(stale["snapshot_stale"])
                self.assertEqual(stale["totals"]["tokens"], 82)
                self.assertEqual(report_reads, before_failure)

                with patch.dict("os.environ", {"USAGE_TENANTS": "ops"}):
                    rejected("/api/usage?period=today&provider=codex&tenant=union_staff", 403, "tenant_not_allowed")
                    rejected("/api/options?provider=codex", *pending)
                    self.assertTrue(httpd.snapshots.refresh())
                    limited = get("/api/options?provider=codex")
                    self.assertEqual([row["id"] for row in limited["tenants"]], ["ops"])
                    self.assertEqual(limited["defaults"]["tenant"], "ops")
                with patch.dict("os.environ", {"USAGE_TENANTS": ", ,"}):
                    self.assertEqual(get("/api/options?provider=codex")["tenants"], [])
                with patch.dict("os.environ", {"USAGE_TENANTS": ""}):
                    self.assertEqual({row["id"] for row in get("/api/options")["tenants"]}, {"union_staff", "ops", "private"})
                    rejected("/api/usage?period=today&provider=deepseek&tenant=ops", *pending)
                rejected("/api/usage?period=today&provider=codex&tenant=private", 403, "tenant_not_allowed")
                rejected("/api/usage?period=today&provider=unknown&tenant=union_staff", 400, "invalid_provider")
                with patch.dict("os.environ", {"CLIPROXY_MANAGEMENT_KEY": "different-test-board"}):
                    rejected("/api/today", *pending)

                units["codex-pool-business"] = "CNY"
                units["deepseek"] = ""
                fixtures[("union_staff", "codex-pool-business")] = ("alice", 31, "CNY", "0.05")
                changed = "/api/usage?period=week&provider=codex-pool-business&tenant=union_staff"
                rejected(changed, *pending)
                self.assertTrue(httpd.snapshots.refresh())
                updated = get(changed)
                self.assertEqual(updated["billing_unit"], "CNY")
                self.assertEqual(updated["totals"]["billed_amount"], "0.05")
                self.assertEqual(updated["totals"]["tokens"], 31)
                no_billing = get("/api/usage?period=today&provider=deepseek&tenant=ops")
                self.assertIsNone(no_billing["billing_unit"])
                self.assertIsNone(no_billing["totals"]["billed_amount"])
                self.assertEqual(no_billing["totals"]["tokens"], 42)

                aggregate_paths = ("/api/today", "/api/usage?period=today", "/api/usage?period=week",
                                   "/api/usage?period=month")
                for route in aggregate_paths:
                    totals = get(route)["totals"]
                    self.assertEqual(totals["tokens"], 94)
                    self.assertEqual(totals["points"], "1.25")
                explicit_aggregate = get("/api/usage?period=today&tenant=union_staff")
                self.assertEqual(explicit_aggregate["totals"]["billed_amount"], "1.25")

                enabled.remove("codex-pool-business")
                self.assertNotIn("codex-pool-business", {item["id"] for item in get("/api/options")["providers"]})
                rejected(changed, 400, "invalid_provider")
                for route in aggregate_paths:
                    rejected(route, *pending)
                self.assertTrue(httpd.snapshots.refresh())
                for route in aggregate_paths:
                    payload = get(route)
                    self.assertEqual(payload["totals"]["tokens"], 63)
                    self.assertEqual(payload["totals"]["calls"], 3)

                client_revision = "after-removal"
                roster = [item for item in roster if item["id"] != "alice"]
                for pair in list(fixtures):
                    if pair[0] == "union_staff":
                        del fixtures[pair]
                rejected("/api/today", *pending)
                self.assertTrue(httpd.snapshots.refresh())
                for route in aggregate_paths:
                    self.assertEqual(get(route)["totals"]["calls"], 0)
                    self.assertNotIn("alice", {item["id"] for item in get(route)["users"]})

                options_unavailable.set()
                rejected("/api/options", 502, "upstream_failed")
                rejected("/api/today", 502, "upstream_failed")
                options_unavailable.clear()
                enabled.clear()
                self.assertEqual(get("/api/options")["providers"], [])
                rejected("/api/today", *pending)
                report_reads.clear()
                self.assertTrue(httpd.snapshots.refresh())
                self.assertEqual(get("/api/today")["totals"]["calls"], 0)
                self.assertEqual(report_reads, [])
                with urlopen(base + "/", timeout=5) as response:
                    html = response.read()
                self.assertIn(b'id="snapshot">{}</script>', html)
                self.assertNotIn("何雨玲".encode(), html)
            finally:
                httpd.shutdown()
                thread.join(timeout=5)

    def test_concurrent_options_calls_share_a_parallel_refresh(self):
        paths = ("providers", "tenants")
        requests = Counter()
        lock = threading.Lock()
        together = threading.Barrier(len(paths))
        followers = threading.Barrier(4)

        class RefreshFuture(Future):
            def result(self, timeout=None):
                followers.wait(timeout=5)
                return super().result(timeout)

        def upstream(path, params, key):
            with lock:
                requests[path.rsplit("/", 1)[-1]] += 1
            together.wait(timeout=5)
            if path.endswith("/providers"):
                followers.wait(timeout=5)
                return {"providers": []}
            return {"tenants": []}

        with (patch.object(server, "_get", side_effect=upstream),
              patch.object(server, "Future", RefreshFuture),
              patch.object(server, "_options_cache", {}),
              patch.object(server, "_tenant_cache", {}),
              ThreadPoolExecutor(max_workers=4) as pool):
            results = [pool.submit(server._get_options, "fixture") for _ in range(4)]
            self.assertEqual([result.result(timeout=6)["providers"] for result in results], [[], [], [], []])
            self.assertEqual(requests, {path: 1 for path in paths})

    def test_current_day_appears_in_hour_and_day_reports_with_one_cutoff(self):
        earlier = datetime.fromisoformat("2026-12-01T10:00:00+08:00")
        later = earlier.replace(second=11)
        reads = []
        options = {"providers": [{"id": "codex", "status": "active", "unit": "credits"}],
                   "tenants": [{"id": "staff"}], "client_revision": "r1", "gateway_revision": "r1"}

        def row(at, calls, input_tokens, charged, charged_calls, output_tokens=None):
            return {
                "at": at, "provider": "codex", "tenant_id": "staff",
                "client_id": "alice", "user_name": "Alice",
                "calls": calls, "succeeded": calls - 1, "failed": 1, "rejected": 0, "canceled": 0, "imported": 0,
                "input_tokens": input_tokens, "output_tokens": output_tokens,
                "token_coverage": {"observations": calls - 1, "input_reported": calls - 1,
                                   "output_reported": (calls - 1) if output_tokens is not None else 0,
                                   "cached_reported": 0, "requests_without_observation": 1},
                "charged_by_unit": {"credits": charged, "points": "3.99"},
                "charged_calls_by_unit": {"credits": charged_calls, "points": calls},
            }

        def upstream(path, params, key):
            if path.endswith("/clients"):
                return {"clients": [{"id": "alice", "tenant_id": "staff"}, {"id": "idle", "tenant_id": "staff"}]}
            self.assertEqual(path, server.USAGE_SUMMARY_PATH)
            self.assertEqual((params["view"], params["tenant"], params["provider"]), ("report_series", "staff", "codex"))
            reads.append((params["bucket"], params["from"], params["to"]))
            data = []
            if params["bucket"] == "day":
                data.append(row("2026-11-30T00:00:00+08:00", 2, 50, "0.2345678", 1, output_tokens=6))
            if datetime.fromisoformat(params["to"]) > earlier:
                at = "2026-12-01T10:00:00+08:00" if params["bucket"] == "hour" else "2026-12-01T00:00:00+08:00"
                data.append(row(at, 3, 100, "0.0000000", 2))
            return {"view": "report_series", "series": data, "coverage_start": "2026-11-30T00:00:00+08:00",
                    "unknown_usage_buckets": ["2026-11-30T00:00:00+08:00"] if params["bucket"] == "day" else []}

        with (patch.dict("os.environ", {"CLIPROXY_MANAGEMENT_KEY": "test-board"}),
              patch.object(server, "_get_options", return_value=options),
              patch.object(server, "_now", return_value=earlier) as now,
              patch.object(server, "_get", side_effect=upstream)):
            old = server._build_snapshot()
            old_month = old.reports["staff"]["providers"]["codex"]["month"]
            self.assertEqual(old_month["totals"]["calls"], 0)
            self.assertEqual(old_month["users"], [])
            self.assertEqual(old.reports["staff"]["providers"]["codex"]["today"]["users"], [])
            now.return_value = later
            latest = server._build_snapshot()
            reports = latest.reports["staff"]["providers"]["codex"]
            today, week, month = (reports[period] for period in server.periods.PERIODS)

        self.assertEqual([period["to"] for period in (today, week, month)], [later.isoformat()] * 3)
        self.assertEqual(reads, [
            ("hour", "2026-12-01T00:00:00+08:00", earlier.isoformat()),
            ("day", "2026-11-30T00:00:00+08:00", earlier.isoformat()),
            ("hour", "2026-12-01T00:00:00+08:00", later.isoformat()),
            ("day", "2026-11-30T00:00:00+08:00", later.isoformat()),
        ])
        self.assertEqual([period["totals"]["calls"] for period in (today, week, month)], [3, 5, 3])
        self.assertEqual([period["totals"]["tokens"] for period in (today, week, month)], [100, 156, 100])
        self.assertEqual([period["totals"]["billed_amount"] for period in (today, week, month)],
                         ["0.0000000", "0.2345678", "0.0000000"])
        self.assertEqual([period["unknown_usage"] for period in (today, week, month)], [False, True, False])
        self.assertTrue(today["consistency"]["hours_sum_equals_calls"])
        self.assertTrue(week["consistency"]["days_sum_equals_calls"])
        self.assertTrue(month["consistency"]["days_sum_equals_calls"])
        self.assertEqual([day["date"] for day in week["days"]], ["2026-11-30", "2026-12-01"])
        self.assertEqual([day["date"] for day in month["days"]], ["2026-12-01"])
        for period, kind in ((today, "hours"), (week, "days"), (month, "days")):
            users = {user["id"]: user for user in period["users"]}
            current = users["alice"][kind][-1]
            self.assertEqual(current["calls"], 3)
            self.assertEqual(current["input_tokens"], 100)
            self.assertIsNone(current["output_tokens"])
            self.assertEqual(current["billed_amount"], "0.0000000")
            self.assertTrue(current["tokens_partial"])
            self.assertTrue(current["points_partial"])
            self.assertEqual(set(users), {"alice"})
            self.assertEqual(users["alice"]["name"], "Alice")

    def test_gateway_revision_change_invalidates_cached_tenants(self):
        providers = {"revision": "old", "providers": []}
        tenants = {"revision": "old", "tenants": [{"id": "staff"}, {"id": "removed"}]}

        def upstream(path, params, key):
            if path.endswith("/providers"):
                return dict(providers)
            self.assertEqual(path, "/v0/management/tenants")
            return dict(tenants)

        with (patch.dict("os.environ", {"USAGE_TENANTS": ""}),
              patch.object(server, "_tenant_cache", {}),
              patch.object(server, "_get", side_effect=upstream)):
            self.assertEqual([row["id"] for row in server._build_options("key")["tenants"]], ["staff", "removed"])
            providers["revision"] = "new"
            with self.assertRaisesRegex(ValueError, "scope changed while reading the tenant directory"):
                server._build_options("key")
            tenants.update(revision="new", tenants=[{"id": "staff"}])
            self.assertEqual([row["id"] for row in server._build_options("key")["tenants"]], ["staff"])

    def test_refuses_a_generation_built_during_a_scope_change(self):
        options = {"providers": [], "tenants": [], "client_revision": "r1", "gateway_revision": "r1"}
        changed = {**options, "gateway_revision": "r2"}
        with (patch.dict("os.environ", {"CLIPROXY_MANAGEMENT_KEY": "test-board"}),
              patch.object(server, "_get_options", side_effect=[options, changed])):
            with self.assertRaisesRegex(ValueError, "scope changed during generation"):
                server._build_snapshot()

    def test_duplicate_token_observations_do_not_hide_a_partially_reported_call(self):
        cutoff = datetime.fromisoformat("2026-12-01T10:00:00+08:00")

        def upstream(path, params, key):
            if path.endswith("/clients"):
                return {"clients": [{"id": "alice", "tenant_id": "staff"}]}
            self.assertEqual(path, server.USAGE_SUMMARY_PATH)
            return {"view": "report_series", "series": [{
                "at": "2026-12-01T00:00:00+08:00", "client_id": "alice", "tenant_id": "staff",
                "calls": 2, "succeeded": 2, "failed": 0, "rejected": 0, "canceled": 0, "imported": 0,
                "input_tokens": 130, "output_tokens": 10,
                "input_token_requests": 2, "output_token_requests": 1,
                "token_coverage": {"observations": 3, "input_reported": 3, "output_reported": 2,
                                   "cached_reported": 0, "requests_without_observation": 0},
            }]}

        with patch.object(server, "_get", side_effect=upstream):
            start = cutoff.replace(hour=0)
            today = server._assemble_period("today", cutoff, "staff", "credits", [("alice", "Alice")],
                                            server._fetch_series(start, cutoff, "hour", "key", "staff", "codex", "credits"))
            week = server._assemble_period("week", cutoff, "staff", "credits", [("alice", "Alice")],
                                           server._fetch_series(start, cutoff, "day", "key", "staff", "codex", "credits"))
        for report, bucket in ((today, "hours"), (week, "days")):
            user = report["users"][0]
            self.assertEqual(report["totals"]["token_coverage"]["observations"], 3)
            self.assertEqual(report["totals"]["tokens"], 140)
            self.assertTrue(user["tokens_partial"])
            active = next(item for item in user[bucket] if item["calls"])
            self.assertTrue(active["tokens_partial"])
            self.assertEqual(active["total_tokens"], 140)
