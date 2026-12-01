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
        observed = []
        report_reads = []
        activity_reads = []
        options_unavailable = threading.Event()

        def upstream(path, params, key):
            self.assertEqual(key, "test-board")
            if path == "/v0/management/usage-board/providers":
                if options_unavailable.is_set():
                    raise OSError("Fixture gateway unavailable")
                return {"client_revision": client_revision, "providers": [
                    {"id": provider, "name": name, "enabled": provider in enabled, "status": "active",
                     **({"unit": units[provider]} if provider in units else {})}
                    for provider, name in catalog.items()
                ]}
            if path == "/v0/management/tenants":
                return {"tenants": [{"id": "union_staff", "name": "俱乐部工作人员"},
                                    {"id": "ops", "name": "运维"}, {"id": "private", "name": "内部"}]}
            if path == "/v0/management/clients":
                return {"clients": roster}
            if path.endswith("/summary") and params.get("view") == "tenant_activity":
                provider = params["provider"]
                self.assertIn(provider, enabled)
                activity_reads.append((provider, params.get("tenant")))
                return {"tenant_ids": [
                    tenant for tenant, scoped_provider in fixtures
                    if scoped_provider == provider and params.get("tenant", tenant) == tenant
                ]}
            tenant, provider = params["tenant"], params.get("provider")
            self.assertIn(provider, enabled)
            observed.append((path, tenant, provider))
            client, tokens, unit, amount = fixtures.get((tenant, provider), ("", 0, "points", "0"))
            self.assertEqual(path, server.USAGE_SUMMARY_PATH)
            self.assertEqual(params["view"], "report_series")
            report_reads.append((provider, tenant, params["bucket"]))
            charged = {unit: amount} if unit else {}
            if unit != "points":
                charged["points"] = "99"
            return {"view": "report_series", "series": [{
                "at": "2026-11-22T00:00:00+08:00", "tenant_id": tenant, "client_id": client,
                **dict.fromkeys(server.CALL_METRICS, 0), "calls": 1, "succeeded": 1,
                "input_tokens": tokens, "output_tokens": 0,
                "token_coverage": {"observations": 1, "input_reported": 1, "output_reported": 1,
                                   "cached_reported": 0, "requests_without_observation": 0},
                "charged_by_unit": charged, "charged_calls_by_unit": dict.fromkeys(charged, 1),
            }] if client else []}

        with (
            patch.dict("os.environ", {
                "CLIPROXY_MANAGEMENT_KEY": "test-board", "USAGE_TENANT": "union_staff", "USAGE_TENANTS": "union_staff,ops",
            }),
            patch.object(server, "_get", side_effect=upstream),
            patch.object(server, "_options_cache", {}),
            patch.object(server, "_tenant_cache", {}),
            patch.object(server, "_roster_cache", {}),
            patch.object(server, "_daily_cache", server.ShortCache()),
            patch.object(server, "_cutoff_cache", server.ShortCache()),
            patch.object(server, "_report_cache", server.ShortCache()),
            patch.object(server, "_activity_cache", server.ShortCache()),
            patch.object(server.periods, "now_shanghai", return_value=datetime.fromisoformat("2026-11-22T16:00:00+08:00")),
            ThreadingHTTPServer(("127.0.0.1", 0), server.Handler) as httpd,
        ):
            thread = threading.Thread(target=httpd.serve_forever, daemon=True)
            thread.start()
            base = f"http://127.0.0.1:{httpd.server_address[1]}"

            def get(path):
                with urlopen(base + path, timeout=5) as response:
                    return json.load(response)

            try:
                options = get("/api/options")
                self.assertEqual(options["defaults"]["tenant"], "union_staff")
                self.assertEqual({row["id"] for row in options["tenants"]}, {"union_staff", "ops"})
                providers = {row["id"]: row for row in options["providers"]}
                self.assertEqual(set(providers), set(catalog))
                self.assertEqual(providers["codex-pool-business"]["unit"], "credits")
                self.assertNotIn("opaque", json.dumps(options))
                codex_options = get("/api/options?provider=codex")
                self.assertEqual({row["id"] for row in codex_options["tenants"]}, {"union_staff", "ops"})
                glm_options = get("/api/options?provider=glm-coding-plan")
                self.assertEqual([row["id"] for row in glm_options["tenants"]], ["union_staff"])
                self.assertEqual(get("/api/options?provider=deepseek")["defaults"]["tenant"], "ops")
                self.assertEqual(get("/api/options?provider=new-provider")["tenants"], [])
                self.assertEqual(activity_reads, [
                    ("codex", None), ("glm-coding-plan", None), ("deepseek", None), ("new-provider", None),
                ])
                self.assertEqual({row["id"] for row in get("/api/options?provider=codex")["tenants"]}, {"union_staff", "ops"})
                self.assertEqual(activity_reads.count(("codex", None)), 1)
                self.assertFalse(observed)
                with patch.dict("os.environ", {"USAGE_TENANTS": ""}):
                    self.assertEqual({row["id"] for row in get("/api/options")["tenants"]}, {"union_staff", "ops", "private"})
                    scoped = get("/api/options?provider=codex")
                    self.assertEqual({row["id"] for row in scoped["tenants"]}, {"union_staff", "ops"})
                observed.clear()
                for period in ("today", "week", "month"):
                    for (tenant, provider), (user, tokens, unit, amount) in fixtures.items():
                        url = f"/api/usage?period={period}&provider={provider}&tenant={tenant}"
                        first = get(url)
                        self.assertEqual((first["provider"], first["tenant"]), (provider, tenant))
                        self.assertEqual([row["id"] for row in first["users"]], [user])
                        self.assertEqual(first["totals"]["tokens"], tokens)
                        self.assertEqual(first["billing_unit"], unit)
                        self.assertEqual(first["totals"]["billed_amount"], amount)
                        self.assertEqual(first["totals"]["points"], amount if unit == "points" else None)
                        if period == "today":
                            self.assertEqual(first["users"][0]["hours"][0]["billed_amount"], amount)
                        self.assertTrue(get(url)["served_from_cache"])
                self.assertTrue({(tenant, provider) for _, tenant, provider in observed}.issubset(fixtures))
                self.assertEqual(Counter(report_reads), Counter({
                    (provider, tenant, kind): 1 for tenant, provider in fixtures for kind in ("hour", "day")
                }))
                with patch.dict("os.environ", {"USAGE_TENANTS": "ops"}):
                    limited = get("/api/options?provider=codex")
                    self.assertEqual([row["id"] for row in limited["tenants"]], ["ops"])
                    self.assertEqual(limited["defaults"]["tenant"], "ops")
                    with self.assertRaises(HTTPError) as error:
                        get("/api/usage?period=today&provider=codex&tenant=union_staff")
                    with error.exception as response:
                        self.assertEqual(response.code, 403)
                        self.assertEqual(json.load(response)["error"], "tenant_not_allowed")
                with patch.dict("os.environ", {"USAGE_TENANTS": ", ,"}):
                    self.assertEqual(get("/api/options?provider=codex")["tenants"], [])
                with patch.dict("os.environ", {"USAGE_TENANTS": ""}):
                    self.assertEqual(get("/api/usage?period=today&provider=deepseek&tenant=ops")["totals"]["tokens"], 42)
                for query, status in [("provider=codex&tenant=private", 403), ("provider=unknown&tenant=union_staff", 400)]:
                    with self.assertRaises(HTTPError) as error:
                        get(f"/api/usage?period=today&{query}")
                    with error.exception as response:
                        self.assertEqual(response.code, status)

                empty = get("/api/usage?period=today&provider=new-provider&tenant=ops")
                self.assertEqual(empty["totals"]["calls"], 0)
                self.assertIsNone(empty["billing_unit"])
                units["codex-pool-business"] = "CNY"
                units["deepseek"] = ""
                fixtures[("union_staff", "codex-pool-business")] = ("alice", 31, "CNY", "0.05")
                for period in ("today", "week", "month"):
                    updated = get(f"/api/usage?period={period}&provider=codex-pool-business&tenant=union_staff")
                    self.assertEqual(updated["billing_unit"], "CNY")
                    self.assertEqual(updated["totals"]["billed_amount"], "0.05")
                    self.assertEqual(updated["totals"]["tokens"], 31)
                no_billing = get("/api/usage?period=today&provider=deepseek&tenant=ops")
                self.assertIsNone(no_billing["billing_unit"])
                self.assertIsNone(no_billing["totals"]["billed_amount"])
                self.assertEqual(no_billing["totals"]["tokens"], 42)

                aggregate_paths = ("/api/today", "/api/usage?period=today", "/api/usage?period=week",
                                   "/api/usage?period=month")
                for path in aggregate_paths:
                    totals = get(path)["totals"]
                    self.assertEqual(totals["tokens"], 94)
                    self.assertEqual(totals["points"], "1.25")

                enabled.remove("codex-pool-business")
                observed.clear()
                self.assertNotIn("codex-pool-business", {item["id"] for item in get("/api/options")["providers"]})
                removed = get("/api/options?provider=codex-pool-business")
                self.assertNotEqual(removed["defaults"]["provider"], "codex-pool-business")
                observed.clear()
                for period in ("today", "week", "month"):
                    with self.assertRaises(HTTPError) as error:
                        get(f"/api/usage?period={period}&provider=codex-pool-business&tenant=union_staff")
                    with error.exception as response:
                        self.assertEqual(response.code, 400)
                        self.assertEqual(json.load(response)["error"], "invalid_provider")
                self.assertFalse(observed)
                for path in aggregate_paths:
                    payload = get(path)
                    self.assertEqual(payload["totals"]["tokens"], 63)
                    self.assertEqual(payload["totals"]["calls"], 3)
                    self.assertEqual(payload["users"][0]["calls"], 3)
                self.assertFalse(any(provider == "codex-pool-business" for _, _, provider in observed))

                enabled.add("codex-pool-business")
                self.assertIn("codex-pool-business", {item["id"] for item in get("/api/options")["providers"]})
                self.assertEqual(get("/api/today")["totals"]["tokens"], 94)
                client_revision = "after-removal"
                roster = [item for item in roster if item["id"] != "alice"]
                for key in list(fixtures):
                    if key[0] == "union_staff":
                        del fixtures[key]
                for path in aggregate_paths:
                    payload = get(path)
                    self.assertEqual(payload["totals"]["calls"], 0)
                    self.assertNotIn("alice", {item["id"] for item in payload["users"]})
                options_unavailable.set()
                with self.assertRaises(HTTPError) as error:
                    get("/api/usage?period=today&provider=codex-pool-business&tenant=union_staff")
                with error.exception as response:
                    self.assertEqual(response.code, 502)
                for path in aggregate_paths:
                    with self.assertRaises(HTTPError) as error:
                        get(path)
                    with error.exception as response:
                        self.assertEqual(response.code, 502)
                options_unavailable.clear()
                enabled.clear()
                observed.clear()
                self.assertEqual(get("/api/options")["providers"], [])
                for path in aggregate_paths:
                    self.assertEqual(get(path)["totals"]["calls"], 0)
                self.assertFalse(observed)
                with urlopen(base + "/", timeout=5) as response:
                    html = response.read()
                self.assertIn(b'id="snapshot">{}</script>', html)
                self.assertNotIn("示例用户 1".encode(), html)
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
        scope = server.ReportScope("staff", "codex", "credits", client_revision="r1")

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

        with (patch.object(server, "_daily_cache", server.ShortCache()),
              patch.object(server, "_cutoff_cache", server.ShortCache()),
              patch.object(server, "_report_cache", server.ShortCache()),
              patch.object(server, "_roster_cache", {}),
              patch.object(server, "_now", return_value=earlier) as now,
              patch.object(server.time, "monotonic", return_value=0) as time,
              patch.object(server, "_get", side_effect=upstream)):
            old_month = server.get_cached_payload("test-board", "month", scope=scope)
            self.assertEqual(old_month["totals"]["calls"], 0)
            time.return_value = 11
            now.return_value = later
            today, week, month = (server.get_cached_payload("test-board", period, scope=scope)
                                  for period in ("today", "week", "month"))

        self.assertEqual([period["to"] for period in (today, week, month)], [later.isoformat()] * 3)
        self.assertEqual(reads, [
            ("day", "2026-11-30T00:00:00+08:00", earlier.isoformat()),
            ("hour", "2026-12-01T00:00:00+08:00", later.isoformat()),
            ("day", "2026-11-30T00:00:00+08:00", later.isoformat()),
        ])
        self.assertEqual([period["totals"]["calls"] for period in (today, week, month)], [3, 5, 3])
        self.assertEqual([period["totals"]["tokens"] for period in (today, week, month)], [100, 156, 100])
        self.assertEqual([period["totals"]["points"] for period in (today, week, month)],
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
            self.assertEqual(current["charged_points"], "0.0000000")
            self.assertTrue(current["tokens_partial"])
            self.assertTrue(current["points_partial"])
            self.assertIsNone(users["idle"]["points"])

    def test_duplicate_token_observations_do_not_hide_a_partially_reported_call(self):
        scope = server.ReportScope("staff", "codex", "credits")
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

        with (patch.object(server, "_daily_cache", server.ShortCache()),
              patch.object(server, "_roster_cache", {}),
              patch.object(server, "_get", side_effect=upstream)):
            today = server.fetch_period("test-board", "today", cutoff, scope=scope)
            week = server.fetch_period("test-board", "week", cutoff, scope=scope)
        for report, bucket in ((today, "hours"), (week, "days")):
            user = report["users"][0]
            self.assertEqual(report["totals"]["token_coverage"]["observations"], 3)
            self.assertEqual(report["totals"]["tokens"], 140)
            self.assertTrue(user["tokens_partial"])
            active = next(item for item in user[bucket] if item["calls"])
            self.assertTrue(active["tokens_partial"])
            self.assertEqual(active["total_tokens"], 140)
