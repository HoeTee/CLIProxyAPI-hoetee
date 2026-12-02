#!/usr/bin/env python3
"""Read-only usage bridge for today / week / month.

Uses CLIPROXY_MANAGEMENT_KEY from the process environment. Never prints the
key, never writes it to disk, and never includes it in HTTP responses.
Serves static/index.html next to this file. Bind host and upstream are
configurable; defaults keep local process on 127.0.0.1. Query period is a
fixed enum; no arbitrary proxying.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import logging
import os
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from collections import Counter, defaultdict
from concurrent.futures import Future, ThreadPoolExecutor
from copy import deepcopy
from datetime import datetime, timedelta
from decimal import Decimal
from html import escape
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import NamedTuple

import periods
from periods import TZ
from snapshots import Snapshot, SnapshotPublisher

DEFAULT_UPSTREAM = "https://tsen.ai-union.club"
POLL_TARGET_SEC = 10
UPSTREAM_TIMEOUT_SEC = 30
PAGE_CONCURRENCY = 3
TENANT_TTL_SEC = 10
DEFAULT_HOST = "127.0.0.1"
DEFAULT_PORT = 18765

APP_DIR = Path(__file__).resolve().parent
STATIC_HTML = APP_DIR / "static" / "index.html"
BRAND_PNG = STATIC_HTML.with_name("brand-cow.png")
HTML_PATHS = frozenset({"/", "/index.html"})
UPSTREAM_LOG = logging.getLogger("usage-dashboard.upstream")
PROVIDER_SETTINGS_PATH = "/v0/management/usage-board/providers"
SCOPED_OPTIONS_PATH = "/v0/usage-board/options"
USAGE_SUMMARY_PATH = "/v0/management/usage-history/summary"
CALL_METRICS = ("calls", "succeeded", "failed", "rejected", "canceled", "imported")
TOKEN_METRICS = ("input_tokens", "output_tokens", "cached_tokens")
TOKEN_COVERAGE_METRICS = ("observations", "input_reported", "output_reported", "cached_reported",
                          "requests_without_observation")


class ReportSeries(NamedTuple):
    coverage_start: str | None
    buckets: dict[datetime, list[dict]]
    unknown_usage_buckets: frozenset[datetime]


def _upstream() -> str:
    return (os.environ.get("USAGE_UPSTREAM") or DEFAULT_UPSTREAM).strip().rstrip("/")


def _display_version() -> str:
    version = os.environ.get("USAGE_DASHBOARD_VERSION", "").strip()
    if version:
        return version
    image_name, _, _ = os.environ.get("USAGE_DASHBOARD_IMAGE", "").strip().partition("@")
    return image_name.rsplit("/", 1)[-1].partition(":")[2]


def _bind_host() -> str:
    return (os.environ.get("USAGE_BIND_HOST") or DEFAULT_HOST).strip() or DEFAULT_HOST


def _bind_port() -> int:
    raw = (os.environ.get("USAGE_PORT") or str(DEFAULT_PORT)).strip()
    return int(raw)


def runtime_config() -> dict:
    return {
        "upstream": _upstream(),
        "bind_host": _bind_host(),
        "port": _bind_port(),
        "html_path": str(STATIC_HTML),
        "key_configured": bool(os.environ.get("CLIPROXY_MANAGEMENT_KEY")),
    }

_options_cache: dict[tuple[str, str], Future] = {}
_options_lock = threading.Lock()
_tenant_cache: dict[tuple[str, str], tuple[float, dict]] = {}


def _snapshot_path() -> Path:
    root = os.environ.get("USAGE_SNAPSHOT_DIR")
    return (Path(root) if root else APP_DIR.parent / "data" / "snapshots") / "latest.json"


def _now() -> datetime:
    return periods.now_shanghai()


def _parse_at(value: str) -> datetime:
    return periods.parse_ts(value)


def allowed_usage_query(params: dict) -> str | None:
    allowed = {"period", "provider", "tenant", "_"}
    keys = {str(k) for k in params}
    if keys - allowed:
        return None
    return periods.parse_period_param(params.get("period"))


def _get(path: str, params: dict, key: str) -> dict:
    query = urllib.parse.urlencode(params)
    url = _upstream() + path + (("?" + query) if query else "")
    headers = {"Accept": "application/json"}
    if path == SCOPED_OPTIONS_PATH:
        headers["Authorization"] = "Bearer " + key
    else:
        headers["X-Management-Key"] = key
    req = urllib.request.Request(url, headers=headers)
    started = time.perf_counter()
    status = None
    ok = False
    try:
        with urllib.request.urlopen(req, timeout=UPSTREAM_TIMEOUT_SEC) as resp:
            status = resp.status
            data = json.loads(resp.read().decode("utf-8"))
            if path == PROVIDER_SETTINGS_PATH:
                data["client_revision"] = resp.headers.get("X-Usage-Client-Revision", "")
        ok = True
        return data
    except urllib.error.HTTPError as err:
        status = err.code
        raise
    finally:
        elapsed = int((time.perf_counter() - started) * 1000)
        if not ok:
            UPSTREAM_LOG.warning("route=%s status=%s elapsed_ms=%d outcome=failed", path, status, elapsed)
        elif path.startswith("/v0/management/usage-history/"):
            UPSTREAM_LOG.info("route=%s status=%s elapsed_ms=%d", path, status, elapsed)


def _allowed_tenants() -> set[str] | None:
    raw = os.environ.get("USAGE_TENANTS", "").strip()
    if not raw:
        return None
    return {part.strip() for part in raw.split(",") if part.strip()}


def _default_tenant(tenants: list[dict]) -> str | None:
    return tenants[0]["id"] if tenants else None


def _provider_settings(key: str) -> dict:
    try:
        return _get(PROVIDER_SETTINGS_PATH, {}, key)
    except urllib.error.HTTPError as err:
        if err.code != 403:
            raise
        with err:
            error = json.load(err)
        if error.get("error") != "operation is not allowed with the usage board credential":
            raise
        return {**_get(SCOPED_OPTIONS_PATH, {}, key), "scoped_key": True}


def _build_options(key: str) -> dict:
    partition = (_upstream(), key)
    expires, tenant_doc = _tenant_cache.get(partition, (0, {}))
    fetched_tenants = expires <= time.monotonic()
    if not fetched_tenants:
        provider_doc = _provider_settings(key)
    else:
        with ThreadPoolExecutor(max_workers=2) as pool:
            providers_request = pool.submit(_provider_settings, key)
            tenant_doc = _get("/v0/management/tenants", {}, key)
            provider_doc = providers_request.result()
    gateway_revision = provider_doc.get("revision", "")
    if not provider_doc.get("scoped_key") and tenant_doc.get("revision", "") != gateway_revision:
        # A cached directory must not grant access after a gateway configuration change.
        tenant_doc = _get("/v0/management/tenants", {}, key)
        fetched_tenants = True
        if tenant_doc.get("revision", "") != gateway_revision:
            raise ValueError("gateway scope changed while reading the tenant directory")
    if fetched_tenants:
        _tenant_cache[partition] = (time.monotonic() + TENANT_TTL_SEC, tenant_doc)
    entries = []
    for item in provider_doc["providers"]:
        if item.get("enabled") is not True:
            continue
        provider = item["id"]
        if not provider or provider != provider.strip():
            raise ValueError("invalid provider ID")
        entries.append({
            "id": provider,
            "name": item.get("name") or provider,
            "status": item["status"],
            "unit": item.get("unit") or None,
        })
    entries.sort(key=lambda entry: (entry["name"].casefold(), entry["id"]))
    allowed = _allowed_tenants()
    tenant_source = provider_doc if provider_doc.get("scoped_key") else tenant_doc
    tenants = [{"id": item["id"], "name": item.get("name") or item["id"]}
               for item in tenant_source.get("tenants") or [] if item.get("id") and (allowed is None or item["id"] in allowed)]
    available = [item["id"] for item in entries if item["status"] != "disabled"]
    return {
        "client_revision": provider_doc.get("client_revision") or provider_doc.get("revision", ""),
        "gateway_revision": gateway_revision,
        "providers": entries,
        "tenants": tenants,
        "defaults": {
            "provider": next(iter(available), None),
            "tenant": _default_tenant(tenants),
        },
    }


def _get_options(key: str) -> dict:
    partition = (_upstream(), key)
    with _options_lock:
        pending = _options_cache.get(partition)
        if pending is None:
            _options_cache[partition] = refresh = Future()
    if pending is not None:
        return pending.result()

    try:
        options = _build_options(key)
    except Exception as err:
        refresh.set_exception(err)
        raise
    else:
        refresh.set_result(options)
        return options
    finally:
        with _options_lock:
            _options_cache.pop(partition)


def _scope_fingerprint(key: str, options: dict) -> str:
    allowed = _allowed_tenants()
    source = [_upstream(), key, sorted(allowed) if allowed is not None else None]
    provider_scope = sorted((item["id"], item["status"], item["unit"]) for item in options["providers"])
    tenant_scope = sorted(item["id"] for item in options["tenants"])
    binding = [source, options["gateway_revision"], options["client_revision"], provider_scope, tenant_scope]
    return hashlib.sha256(json.dumps(binding).encode()).hexdigest()


def _fetch_series(start: datetime, cutoff: datetime, bucket: str, key: str,
                  tenant: str, provider: str, unit: str | None) -> ReportSeries:
    bound = max(cutoff, start + timedelta(seconds=1))
    params = {"from": start.isoformat(), "to": bound.isoformat(), "tenant": tenant,
              "provider": provider, "view": "report_series", "bucket": bucket}
    result = _get(USAGE_SUMMARY_PATH, params, key)
    if result.get("view") != "report_series" or not isinstance(result.get("series"), list):
        raise ValueError("upstream usage series is unavailable")
    buckets = defaultdict(list)
    unknown = frozenset(at for value in result.get("unknown_usage_buckets") or []
                        if (at := _parse_at(value)) is not None and start <= at < cutoff)
    for row in result["series"]:
        at = _parse_at(row["at"])
        if at is None or not start <= at < bound or row["tenant_id"] != tenant:
            raise ValueError("upstream usage series row is outside the requested scope")
        if at >= cutoff:
            continue
        charged = (row.get("charged_by_unit") or {}).get(unit)
        charged_calls = (row.get("charged_calls_by_unit") or {}).get(unit)
        buckets[at].append({**row, "charged": charged, "charged_calls": charged_calls})
    return ReportSeries(result.get("coverage_start"), dict(buckets), unknown)


def _merge_legacy_series(parts: list[tuple[str | None, ReportSeries]]) -> ReportSeries:
    buckets = defaultdict(list)
    coverage_starts = []
    unknown = set()
    for unit, series in parts:
        if series.coverage_start:
            coverage_starts.append(series.coverage_start)
        unknown.update(series.unknown_usage_buckets)
        for at, rows in series.buckets.items():
            if unit == "points":
                buckets[at].extend(rows)
            else:
                buckets[at].extend({**row, "charged": None, "charged_calls": None} for row in rows)
    return ReportSeries(max(coverage_starts, key=_parse_at, default=None), dict(buckets), frozenset(unknown))


def _row_charged(raw: dict, unit: str | None = "points"):
    if raw is None or unit is None:
        return None
    if unit == "points" and raw.get("charged_points") is not None:
        return Decimal(str(raw["charged_points"]))
    billing = raw.get("billing")
    if not billing:
        return None
    if isinstance(billing, dict):
        items = [billing]
    elif isinstance(billing, list):
        items = billing
    else:
        return None
    total = None
    for item in items:
        if not isinstance(item, dict):
            continue
        if (item.get("unit") or "points") != unit:
            continue
        if item.get("charged") is None:
            continue
        val = Decimal(str(item["charged"]))
        total = val if total is None else total + val
    return total


def _empty_acc() -> dict:
    return {
        "calls": 0,
        "input_sum": None,
        "output_sum": None,
        "input_requests": 0,
        "output_requests": 0,
        "points_sum": Decimal("0"),
        "points_obs": 0,
        "points_missing": 0,
    }


def _accumulate_row(acc: dict, row: dict) -> None:
    acc["calls"] += 1
    inp, out = row.get("input_tokens"), row.get("output_tokens")
    if inp is not None:
        acc["input_requests"] += 1
        acc["input_sum"] = (acc["input_sum"] or 0) + int(inp)
    if out is not None:
        acc["output_requests"] += 1
        acc["output_sum"] = (acc["output_sum"] or 0) + int(out)
    pts = _row_charged(row)
    if pts is None:
        acc["points_missing"] += 1
    else:
        acc["points_obs"] += 1
        acc["points_sum"] += pts


def _token_request_counts(row: dict) -> tuple[int, int]:
    coverage = row["token_coverage"]
    observed_requests = max(0, row["calls"] - coverage["requests_without_observation"])
    return (
        row.get("input_token_requests", min(observed_requests, coverage["input_reported"])),
        row.get("output_token_requests", min(observed_requests, coverage["output_reported"])),
    )


def _hourly_accumulators(series: ReportSeries) -> dict:
    accs = defaultdict(_empty_acc)
    for at, rows in series.buckets.items():
        for row in rows:
            acc = accs[(row["client_id"], at.isoformat())]
            calls = row["calls"]
            acc["calls"] += calls
            inp, out = row.get("input_tokens"), row.get("output_tokens")
            input_requests, output_requests = _token_request_counts(row)
            if inp is not None:
                acc["input_sum"] = (acc["input_sum"] or 0) + inp
            if out is not None:
                acc["output_sum"] = (acc["output_sum"] or 0) + out
            acc["input_requests"] += input_requests
            acc["output_requests"] += output_requests
            if row["charged"] is not None:
                acc["points_sum"] += Decimal(str(row["charged"]))
                acc["points_obs"] += 1
            acc["points_missing"] += calls - (row["charged_calls"] or 0)
    return accs


def _series_summary(rows: list[dict], coverage_start: str | None, unknown_usage: bool, unit: str | None) -> dict:
    totals = dict.fromkeys(CALL_METRICS, 0) | dict.fromkeys(TOKEN_METRICS)
    coverage = Counter(dict.fromkeys(TOKEN_COVERAGE_METRICS, 0))
    billing = []
    for row in rows:
        for metric in CALL_METRICS:
            totals[metric] += row[metric]
        for metric in TOKEN_METRICS:
            amount = row.get(metric)
            if amount is not None:
                totals[metric] = (totals[metric] or 0) + amount
        coverage.update(row["token_coverage"])
        if row["charged"] is not None:
            billing.append({"client_id": row["client_id"], "unit": unit, "charged": row["charged"]})
    return {
        "totals": totals,
        "token_coverage": dict(coverage),
        "tenant_clients": rows,
        "billing": billing,
        "coverage_start": coverage_start,
        "identity_coverage": {"unknown_usage": unknown_usage},
    }


def _metrics_from_acc(acc: dict) -> dict:
    if acc["calls"] == 0:
        return {
            "charged_points": None,
            "total_tokens": None,
            "input_tokens": None,
            "output_tokens": None,
            "tokens_partial": False,
            "tokens_recorded": False,
            "points_partial": False,
            "points_recorded": False,
        }
    inp, out = acc["input_sum"], acc["output_sum"]
    tokens_recorded = inp is not None or out is not None
    if tokens_recorded:
        total_tokens = (inp or 0) + (out or 0)
        tokens_partial = acc["input_requests"] < acc["calls"] or acc["output_requests"] < acc["calls"]
    else:
        total_tokens = None
        inp = None
        out = None
        tokens_partial = False
    if acc["points_obs"] > 0:
        charged = format(acc["points_sum"], "f")
        points_recorded = True
        points_partial = acc["points_missing"] > 0
    else:
        charged = None
        points_recorded = False
        points_partial = False
    return {
        "charged_points": charged,
        "total_tokens": total_tokens,
        "input_tokens": inp,
        "output_tokens": out,
        "tokens_partial": tokens_partial,
        "tokens_recorded": tokens_recorded,
        "points_partial": points_partial,
        "points_recorded": points_recorded,
    }


def _daily_users_map(packed: dict | None) -> dict:
    if not packed:
        return {}
    users = packed.get("users") or {}
    if isinstance(users, dict):
        return users
    out = {}
    for item in users:
        cid = item.get("id")
        if cid:
            out[cid] = item
    return out



def _packed_field(packed: dict | None, key: str):
    if not packed:
        return None
    if packed.get(key) is not None:
        return packed[key]
    totals = packed.get("totals") or {}
    return totals.get(key)


def _day_user_metrics(rec: dict | None) -> dict:
    if not rec:
        return {
            "calls": 0,
            "charged_points": None,
            "total_tokens": None,
            "input_tokens": None,
            "output_tokens": None,
            "tokens_partial": False,
            "tokens_recorded": False,
            "points_partial": False,
            "points_recorded": False,
        }
    calls = int(rec.get("calls") or 0)
    pts = rec.get("charged_points")
    if pts is None:
        pts = rec.get("points")
    tok = rec.get("total_tokens")
    if tok is None:
        tok = rec.get("tokens")
    inp = rec.get("input_tokens")
    if inp is None:
        inp = rec.get("input")
    out = rec.get("output_tokens")
    if out is None:
        out = rec.get("output")
    if calls == 0:
        return {
            "calls": 0,
            "charged_points": None,
            "total_tokens": None,
            "input_tokens": None,
            "output_tokens": None,
            "tokens_partial": False,
            "tokens_recorded": False,
            "points_partial": False,
            "points_recorded": False,
        }
    return {
        "calls": calls,
        "charged_points": format(Decimal(str(pts)), "f") if pts is not None else None,
        "total_tokens": int(tok) if tok is not None else None,
        "input_tokens": int(inp) if inp is not None else None,
        "output_tokens": int(out) if out is not None else None,
        "tokens_partial": bool(rec.get("tokens_partial")),
        "tokens_recorded": tok is not None,
        "points_partial": bool(rec.get("points_partial")),
        "points_recorded": pts is not None,
    }




def _aggregate_clients(summary: dict, tenant: str | None = None) -> dict:
    agg = {}
    tenant = tenant or ""
    for item in summary.get("tenant_clients") or []:
        if item.get("tenant_id") != tenant:
            continue
        cid = item.get("client_id")
        if cid not in agg:
            agg[cid] = {
                "name": item.get("user_name") or cid,
                "calls": 0,
                "succeeded": 0,
                "failed": 0,
                "rejected": 0,
                "canceled": 0,
                "imported": 0,
                "input_tokens": None,
                "output_tokens": None,
                "incomplete_tokens": False,
                "charged_calls": 0,
            }
        rec = agg[cid]
        if item.get("user_name"):
            rec["name"] = item["user_name"]
        for key in CALL_METRICS:
            rec[key] += int(item.get(key) or 0)
        for key in ("input_tokens", "output_tokens"):
            value = item.get(key)
            if value is None:
                continue
            rec[key] = (0 if rec[key] is None else rec[key]) + int(value)
        if "charged_calls" in item:
            rec["charged_calls"] += item["charged_calls"] or 0
            input_requests, output_requests = _token_request_counts(item)
            if min(input_requests, output_requests) < item["calls"]:
                rec["incomplete_tokens"] = True
    return agg


def _billed_points(summary: dict, unit: str | None = "points") -> dict:
    billed = {}
    for item in summary.get("billing") or []:
        if unit is None or item.get("unit") != unit or item.get("charged") is None:
            continue
        cid = item.get("client_id")
        if not cid:
            continue
        charged = Decimal(str(item.get("charged")))
        billed[cid] = charged if cid not in billed else billed[cid] + charged
    return billed


def _with_historical_users(roster: list, aggregates: dict) -> list:
    known = {cid for cid, _ in roster}
    return roster + [(cid, row["name"]) for cid, row in aggregates.items() if cid not in known]


def _user_tokens(rec: dict | None):
    if not rec:
        return None, False, None, None
    inp, out = rec["input_tokens"], rec["output_tokens"]
    tokens = None
    partial = False
    if inp is not None or out is not None:
        tokens = (inp or 0) + (out or 0)
        partial = (inp is None) != (out is None) or rec["incomplete_tokens"]
    return tokens, partial, inp, out


def assemble_hours(summary: dict, rows: list, roster: list, frm: str, to: str,
                   tenant: str | None = None, unit: str | None = "points", *,
                   hourly: dict | None = None) -> dict:
    start = datetime.fromisoformat(frm)
    end = datetime.fromisoformat(to)
    cur_h = end.replace(minute=0, second=0, microsecond=0)
    hours = []
    cursor = start.replace(minute=0, second=0, microsecond=0)
    while cursor <= cur_h:
        hours.append(cursor)
        cursor += timedelta(hours=1)

    accs = hourly if hourly is not None else defaultdict(_empty_acc)
    for row in rows:
        dt = _parse_at(row["at"])
        if not row.get("usage_only") and dt is not None and start <= dt < end:
            bucket = dt.replace(minute=0, second=0, microsecond=0)
            _accumulate_row(accs[(row.get("client_id") or "?", bucket.isoformat())], row)
    request_calls = sum(acc["calls"] for acc in accs.values())

    agg = _aggregate_clients(summary, tenant)
    billed = _billed_points(summary, unit)
    users = []
    hours_ok = True
    tokens_ok = True
    points_ok = True
    for cid, name in _with_historical_users(roster, agg):
        rec = agg.get(cid)
        calls = rec["calls"] if rec else 0
        hour_list = []
        hour_sum = 0
        hour_token_sum = 0
        hour_token_complete = True
        hour_points_sum = Decimal("0")
        hour_points_complete = True
        hour_saw_points = False
        for bucket in hours:
            acc = accs[(cid, bucket.isoformat())]
            metrics = _metrics_from_acc(acc)
            n = acc["calls"]
            hour_sum += n
            entry = {
                "hour": bucket.strftime("%H:00"),
                "calls": n,
                "in_progress": bucket == cur_h,
                "status": "in_progress" if bucket == cur_h else "complete",
            }
            entry.update(metrics)
            hour_list.append(entry)
            if n > 0 and (not metrics["tokens_recorded"] or metrics["tokens_partial"]):
                hour_token_complete = False
            elif metrics["total_tokens"] is not None:
                hour_token_sum += metrics["total_tokens"]
            if n > 0 and (not metrics["points_recorded"] or metrics["points_partial"]):
                hour_points_complete = False
            elif metrics["charged_points"] is not None:
                hour_saw_points = True
                hour_points_sum += Decimal(metrics["charged_points"])
        if hour_sum != calls:
            hours_ok = False
        tokens, tokens_partial, inp, out = _user_tokens(rec)
        points = format(billed[cid], "f") if cid in billed else None
        match_tokens = hour_token_complete and ((tokens or 0) == hour_token_sum if (tokens is not None or hour_sum == 0) else False)
        if calls > 0 and not hour_token_complete:
            match_tokens = False
        if calls == 0:
            match_tokens = tokens is None
        match_points = False
        if calls == 0:
            match_points = points is None
        elif hour_points_complete and hour_saw_points and points is not None:
            match_points = Decimal(points) == hour_points_sum
        elif hour_points_complete and not hour_saw_points:
            match_points = points is None
        if not match_tokens:
            tokens_ok = False
        if calls > 0 and not match_points:
            points_ok = False
        users.append(
            {
                "id": cid,
                "name": rec["name"] if rec and rec.get("name") else name,
                "calls": calls,
                "succeeded": rec["succeeded"] if rec else 0,
                "failed": rec["failed"] if rec else 0,
                "canceled": rec["canceled"] if rec else 0,
                "rejected": rec["rejected"] if rec else 0,
                "points": points,
                "tokens": tokens,
                "tokens_partial": tokens_partial,
                "input_tokens": inp,
                "output_tokens": out,
                "hours": hour_list,
                "hours_sum": hour_sum,
                "hours_match_calls": hour_sum == calls,
                "hours_sum_tokens": hour_token_sum if any(h["tokens_recorded"] for h in hour_list) else None,
                "hours_match_tokens": match_tokens,
                "hours_sum_points": format(hour_points_sum, "f") if hour_saw_points else None,
                "hours_match_points": match_points,
                "days": [],
                "days_sum": None,
                "days_match_calls": None,
            }
        )

    totals = summary.get("totals") or {}
    tin, tout = totals.get("input_tokens"), totals.get("output_tokens")
    token_total = None if tin is None and tout is None else (tin or 0) + (tout or 0)
    pts_sum = sum(Decimal(u["points"]) for u in users if u["points"] is not None)
    consistent = hours_ok and request_calls == int(totals.get("calls") or 0)
    cov = periods.coverage_info(start, end, summary.get("coverage_start"))
    return {
        "ok": True,
        "live": True,
        "period": "today",
        "bucket": "hour",
        "timezone": "Asia/Shanghai",
        "from": frm,
        "to": to,
        "fetched_at": to,
        "tenant": tenant or "",
        "coverage_start": cov["coverage_start"] or summary.get("coverage_start"),
        "coverage_complete": cov["coverage_complete"],
        "recorded_from": cov["recorded_from"],
        "recorded_to": cov["recorded_to"],
        "unknown_before_coverage": cov["unknown_before_coverage"],
        "unknown_usage": (summary.get("identity_coverage") or {}).get("unknown_usage"),
        "users": users,
        "totals": {
            "calls": totals.get("calls"),
            "succeeded": totals.get("succeeded"),
            "failed": totals.get("failed"),
            "canceled": totals.get("canceled"),
            "rejected": totals.get("rejected"),
            "imported": totals.get("imported"),
            "points": format(pts_sum, "f") if pts_sum or any(u["points"] for u in users) else None,
            "tokens": token_total,
            "input_tokens": tin,
            "output_tokens": tout,
            "token_coverage": summary.get("token_coverage"),
        },
        "hours": [bucket.strftime("%H:00") for bucket in hours],
        "days": [],
        "current_hour": cur_h.strftime("%H:00"),
        "current_day": start.strftime("%Y-%m-%d"),
        "consistency": {
            "hours_sum_equals_calls": consistent,
            "days_sum_equals_calls": None,
            "hours_sum_equals_tokens": tokens_ok,
            "hours_sum_equals_points": points_ok,
            "request_rows": request_calls if hourly is not None else len(rows),
            "summary_calls": totals.get("calls"),
        },
    }


# Backward-compatible name used by existing assemble tests.
def assemble(summary: dict, rows: list, roster: list, frm: str, to: str) -> dict:
    return assemble_hours(summary, rows, roster, frm, to)


def _pack_daily(summary: dict, tenant: str, unit: str | None) -> dict:
    agg = _aggregate_clients(summary, tenant)
    billed = _billed_points(summary, unit)
    users = {}
    for cid, rec in agg.items():
        tokens, partial, inp, out = _user_tokens(rec)
        users[cid] = {
            "id": cid,
            "name": rec["name"],
            "calls": rec["calls"],
            "points": format(billed[cid], "f") if cid in billed else None,
            "points_partial": cid in billed and rec["charged_calls"] < rec["calls"],
            "tokens": tokens,
            "tokens_partial": partial,
            "input_tokens": inp,
            "output_tokens": out,
        }
    totals = summary.get("totals") or {}
    tin, tout = totals.get("input_tokens"), totals.get("output_tokens")
    token_total = None if tin is None and tout is None else (tin or 0) + (tout or 0)
    pts_sum = sum(Decimal(u["points"]) for u in users.values() if u["points"] is not None)
    return {
        "calls": totals.get("calls") or 0,
        "points": format(pts_sum, "f") if pts_sum or any(u["points"] for u in users.values()) else None,
        "tokens": token_total,
        "users": users,
    }




def _weekday_label(day: datetime) -> str:
    names = "一二三四五六日"
    return f"{day.strftime('%m/%d')} 周{names[day.weekday()]}"


def assemble_days(summary: dict, roster: list, frm: str, to: str, period: str,
                  daily: dict[str, dict], today_users: dict | None,
                  tenant: str | None = None, unit: str | None = "points") -> dict:
    start = datetime.fromisoformat(frm)
    end = datetime.fromisoformat(to)
    cov = periods.coverage_info(start, end, summary.get("coverage_start"))
    day_starts = periods.iter_days(start, end)
    day_meta = []
    for day in day_starts:
        status = periods.day_status(day, end, summary.get("coverage_start"))
        day_end = min(end, day + timedelta(days=1))
        day_meta.append((day, day_end, status))

    agg = _aggregate_clients(summary, tenant)
    billed = _billed_points(summary, unit)
    users = []
    days_ok = True
    bucket_sum_all = 0
    public_days = []
    for day, day_end, status in day_meta:
        iso = day.strftime("%Y-%m-%d")
        item = {
            "date": iso,
            "label": _weekday_label(day),
            "status": status,
            "in_progress": status == "in_progress",
            "calls": None,
            "charged_points": None,
            "total_tokens": None,
        }
        if status == "outside_coverage":
            public_days.append(item)
            continue
        if status == "in_progress" and today_users is not None:
            totals_today = today_users.get("_totals") or {}
            item["calls"] = int(totals_today.get("calls") or 0)
            pts = totals_today.get("points")
            tok = totals_today.get("tokens")
            item["charged_points"] = format(Decimal(str(pts)), "f") if pts is not None else None
            item["total_tokens"] = int(tok) if tok is not None else None
        else:
            packed = daily.get(iso)
            if packed:
                calls = _packed_field(packed, "calls")
                item["calls"] = int(calls or 0)
                pts = _packed_field(packed, "points")
                tok = _packed_field(packed, "tokens")
                if pts is not None:
                    item["charged_points"] = format(Decimal(str(pts)), "f")
                if tok is not None:
                    item["total_tokens"] = int(tok)
            else:
                item["calls"] = 0
        bucket_sum_all += int(item["calls"] or 0)
        public_days.append(item)

    for cid, name in _with_historical_users(roster, agg):
        rec = agg.get(cid)
        calls = rec["calls"] if rec else 0
        day_list = []
        day_sum = 0
        day_token_sum = 0
        day_token_complete = True
        day_points_sum = Decimal("0")
        day_points_complete = True
        day_saw_points = False
        for day, day_end, status in day_meta:
            iso = day.strftime("%Y-%m-%d")
            entry = {
                "date": iso,
                "label": _weekday_label(day),
                "status": status,
                "in_progress": status == "in_progress",
                "calls": None,
                "charged_points": None,
                "total_tokens": None,
                "input_tokens": None,
                "output_tokens": None,
                "tokens_partial": False,
                "tokens_recorded": False,
                "points_partial": False,
                "points_recorded": False,
            }
            if status == "outside_coverage":
                day_list.append(entry)
                continue
            if status == "in_progress" and today_users is not None and cid in today_users:
                src = today_users[cid]
            else:
                src = _daily_users_map(daily.get(iso)).get(cid)
            metrics = _day_user_metrics(src)
            entry.update(metrics)
            day_sum += metrics["calls"]
            if metrics["calls"] > 0 and (not metrics["tokens_recorded"] or metrics["tokens_partial"]):
                day_token_complete = False
            elif metrics["total_tokens"] is not None:
                day_token_sum += metrics["total_tokens"]
            if metrics["calls"] > 0 and (not metrics["points_recorded"] or metrics["points_partial"]):
                day_points_complete = False
            elif metrics["charged_points"] is not None:
                day_saw_points = True
                day_points_sum += Decimal(metrics["charged_points"])
            day_list.append(entry)
        if day_sum != calls:
            days_ok = False
        tokens, tokens_partial, inp, out = _user_tokens(rec)
        points = format(billed[cid], "f") if cid in billed else None
        match_tokens = day_token_complete and ((tokens or 0) == day_token_sum if (tokens is not None or day_sum == 0) else False)
        if calls > 0 and not day_token_complete:
            match_tokens = False
        if calls == 0:
            match_tokens = tokens is None
        match_points = False
        if calls == 0:
            match_points = points is None
        elif day_points_complete and day_saw_points and points is not None:
            match_points = Decimal(points) == day_points_sum
        elif day_points_complete and not day_saw_points:
            match_points = points is None
        users.append(
            {
                "id": cid,
                "name": rec["name"] if rec and rec.get("name") else name,
                "calls": calls,
                "succeeded": rec["succeeded"] if rec else 0,
                "failed": rec["failed"] if rec else 0,
                "canceled": rec["canceled"] if rec else 0,
                "rejected": rec["rejected"] if rec else 0,
                "points": points,
                "tokens": tokens,
                "tokens_partial": tokens_partial,
                "input_tokens": inp,
                "output_tokens": out,
                "hours": [],
                "hours_sum": None,
                "hours_match_calls": None,
                "days": day_list,
                "days_sum": day_sum,
                "days_match_calls": day_sum == calls,
                "days_sum_tokens": day_token_sum if any(d["tokens_recorded"] for d in day_list) else None,
                "days_match_tokens": match_tokens,
                "days_sum_points": format(day_points_sum, "f") if day_saw_points else None,
                "days_match_points": match_points,
            }
        )

    totals = summary.get("totals") or {}
    tin, tout = totals.get("input_tokens"), totals.get("output_tokens")
    token_total = None if tin is None and tout is None else (tin or 0) + (tout or 0)
    pts_sum = sum(Decimal(u["points"]) for u in users if u["points"] is not None)
    consistent = days_ok and bucket_sum_all == int(totals.get("calls") or 0)
    tokens_ok = all(u["days_match_tokens"] for u in users)
    points_ok = all(u["days_match_points"] for u in users)
    return {
        "ok": True,
        "live": True,
        "period": period,
        "bucket": "day",
        "timezone": "Asia/Shanghai",
        "from": frm,
        "to": to,
        "fetched_at": to,
        "tenant": tenant or "",
        "coverage_start": cov["coverage_start"] or summary.get("coverage_start"),
        "coverage_complete": cov["coverage_complete"],
        "recorded_from": cov["recorded_from"],
        "recorded_to": cov["recorded_to"],
        "unknown_before_coverage": cov["unknown_before_coverage"],
        "unknown_usage": (summary.get("identity_coverage") or {}).get("unknown_usage"),
        "users": users,
        "totals": {
            "calls": totals.get("calls"),
            "succeeded": totals.get("succeeded"),
            "failed": totals.get("failed"),
            "canceled": totals.get("canceled"),
            "rejected": totals.get("rejected"),
            "imported": totals.get("imported"),
            "points": format(pts_sum, "f") if pts_sum or any(u["points"] for u in users) else None,
            "tokens": token_total,
            "input_tokens": tin,
            "output_tokens": tout,
            "token_coverage": summary.get("token_coverage"),
        },
        "hours": [],
        "days": public_days,
        "current_hour": None,
        "current_day": end.strftime("%Y-%m-%d"),
        "consistency": {
            "hours_sum_equals_calls": None,
            "days_sum_equals_calls": consistent,
            "days_sum_equals_tokens": tokens_ok,
            "days_sum_equals_points": points_ok,
            "request_rows": None,
            "summary_calls": totals.get("calls"),
        },
    }




def _public_billing(value, unit):
    if isinstance(value, list):
        for item in value:
            _public_billing(item, unit)
    elif isinstance(value, dict):
        for item in value.values():
            _public_billing(item, unit)
        for field in ("points", "charged_points"):
            if field in value:
                value["billed_amount"] = value[field]
                if unit != "points":
                    value[field] = None


def _assemble_period(period: str, cutoff: datetime, tenant: str, unit: str | None, roster: list,
                     series: ReportSeries) -> dict:
    start, cutoff = periods.period_window(period, cutoff)
    frm, to = start.isoformat(), cutoff.isoformat()
    rows = [row for at in sorted(series.buckets) if at >= start for row in series.buckets[at]]
    summary = _series_summary(rows, series.coverage_start, any(at >= start for at in series.unknown_usage_buckets), unit)
    if period == "today":
        return assemble_hours(summary, [], roster, frm, to, tenant, unit, hourly=_hourly_accumulators(series))
    daily = {
        at.date().isoformat(): _pack_daily(_series_summary(bucket_rows, None, False, unit), tenant, unit)
        for at, bucket_rows in series.buckets.items() if at >= start
    }
    return assemble_days(summary, roster, frm, to, period, daily, None, tenant, unit)


def _assemble_reports(cutoff: datetime, tenant: str, provider: str | None, unit: str | None, roster: list,
                      hourly: ReportSeries, daily: ReportSeries, upstream_ms: int) -> dict:
    reports = {}
    for period in periods.PERIODS:
        report = _assemble_period(period, cutoff, tenant, unit, roster, hourly if period == "today" else daily)
        report.update(provider=provider, billing_unit=unit, tenant_name=tenant, upstream_ms=upstream_ms,
                      poll_target_ms=POLL_TARGET_SEC * 1000, page_concurrency=PAGE_CONCURRENCY)
        if provider is not None:
            _public_billing(report, unit)
        if _sanitize_scan(report):
            raise ValueError("snapshot report contains private fields")
        reports[period] = report
    return reports


def _build_snapshot() -> Snapshot:
    key = os.environ["CLIPROXY_MANAGEMENT_KEY"]
    options = _get_options(key)
    scope = _scope_fingerprint(key, options)
    cutoff = _now()
    today = periods.period_window("today", cutoff)[0]
    daily_start = min(periods.period_window(name, cutoff)[0] for name in ("week", "month"))
    providers = options["providers"]
    tenants = options["tenants"]
    rosters = defaultdict(list)
    if tenants and providers:
        directory = _get("/v0/management/clients", {}, key)
        for user in directory.get("clients") or []:
            if user.get("tenant_id") and user.get("id"):
                rosters[user["tenant_id"]].append((user["id"], user.get("display_name") or user["id"]))
    activity = {provider["id"]: [] for provider in providers}
    reports = {}
    for tenant in tenants:
        tenant_id = tenant["id"]
        tenant_started = time.perf_counter()
        provider_reports, hourly_parts, daily_parts = {}, [], []
        for provider in providers:
            provider_id, unit = provider["id"], provider["unit"]
            started = time.perf_counter()
            hourly = _fetch_series(today, cutoff, "hour", key, tenant_id, provider_id, unit)
            daily = _fetch_series(daily_start, cutoff, "day", key, tenant_id, provider_id, unit)
            upstream_ms = int((time.perf_counter() - started) * 1000)
            if any(row["calls"] > 0 for bucket in daily.buckets.values() for row in bucket):
                activity[provider_id].append(tenant_id)
            provider_reports[provider_id] = _assemble_reports(
                cutoff, tenant_id, provider_id, unit, rosters[tenant_id], hourly, daily, upstream_ms)
            hourly_parts.append((unit, hourly))
            daily_parts.append((unit, daily))
        aggregate = _assemble_reports(
            cutoff, tenant_id, None, "points", rosters[tenant_id],
            _merge_legacy_series(hourly_parts), _merge_legacy_series(daily_parts),
            int((time.perf_counter() - tenant_started) * 1000))
        reports[tenant_id] = {"providers": provider_reports, "aggregate": aggregate}
    current_key = os.environ["CLIPROXY_MANAGEMENT_KEY"]
    if _scope_fingerprint(current_key, _get_options(current_key)) != scope:
        raise ValueError("usage snapshot scope changed during generation")
    return Snapshot(scope, cutoff, _now(), activity, reports)


def _sanitize_scan(obj) -> list[str]:
    hits = []
    key = os.environ.get("CLIPROXY_MANAGEMENT_KEY") or ""

    def walk(value, path):
        if isinstance(value, dict):
            for k, v in value.items():
                lk = str(k).lower()
                if any(s in lk for s in ("secret", "management-key", "authorization", "api_key", "apikey")):
                    hits.append(path + "/" + str(k))
                walk(v, path + "/" + str(k))
        elif isinstance(value, list):
            for i, v in enumerate(value):
                walk(v, path + f"[{i}]")
        elif isinstance(value, str) and key and value == key:
            hits.append(path)

    walk(obj, "$")
    return hits


class Handler(BaseHTTPRequestHandler):
    server_version = "UsageLiveBridge/1.2"

    def log_message(self, fmt: str, *args) -> None:
        msg = fmt % args
        lowered = msg.lower()
        if "management-key" in lowered or "cliproxy" in lowered:
            msg = "redacted"
        try:
            self.stderr.write("%s - %s\n" % (self.address_string(), msg))
        except Exception:
            pass

    def _send(self, code: int, body: bytes, content_type: str, extra=None) -> None:
        self.send_response(code)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", "no-store")
        self.send_header("X-Content-Type-Options", "nosniff")
        if extra:
            for k, v in extra.items():
                self.send_header(k, v)
        self.end_headers()
        self.wfile.write(body)

    def _send_json(self, code: int, value: dict) -> None:
        if _sanitize_scan(value):
            code, value = 500, {"ok": False, "error": "response_blocked"}
        self._send(code, json.dumps(value, ensure_ascii=False, separators=(",", ":")).encode("utf-8"),
                   "application/json; charset=utf-8")

    def _select_snapshot(self, key: str, options: dict) -> tuple[Snapshot | None, bool]:
        publisher = getattr(self.server, "snapshots", None)
        return publisher.select(_scope_fingerprint(key, options)) if publisher else (None, False)

    def _send_snapshot_pending(self) -> None:
        self._send_json(503, {"ok": False, "error": "snapshot_pending"})

    def _send_payload(self, period: str, query=None) -> None:
        key = os.environ.get("CLIPROXY_MANAGEMENT_KEY")
        if not key:
            self._send_json(503, {"ok": False, "error": "server_not_configured"})
            return
        query = query or {}
        tenant = query.get("tenant")
        provider = query.get("provider")
        if provider == "" or tenant == "":
            self._send_json(400, {"ok": False, "error": "invalid_scope"})
            return
        try:
            options = _get_options(key)
        except Exception:
            self._send_json(502, {"ok": False, "error": "upstream_failed"})
            return
        if tenant is None:
            tenant = options["defaults"]["tenant"]
        tenant_name = next((item["name"] for item in options["tenants"] if item["id"] == tenant), None)
        if tenant_name is None:
            self._send_json(403, {"ok": False, "error": "tenant_not_allowed"})
            return
        if provider is not None and not any(item["id"] == provider for item in options["providers"]):
            self._send_json(400, {"ok": False, "error": "invalid_provider"})
            return
        snapshot, stale = self._select_snapshot(key, options)
        if snapshot is None:
            self._send_snapshot_pending()
            return
        try:
            reports = snapshot.reports[tenant]
            report = reports["aggregate"] if provider is None else reports["providers"][provider]
            payload = dict(report[period])
            if (payload["tenant"], payload["provider"], payload["period"]) != (tenant, provider, period):
                raise ValueError("snapshot report scope mismatch")
        except (KeyError, TypeError, ValueError):
            self._send_snapshot_pending()
            return
        if provider is None:
            if "tenant" in query:
                payload = deepcopy(payload)
                _public_billing(payload, payload["billing_unit"])
            else:
                payload.pop("provider", None)
                payload.pop("billing_unit", None)
        payload.update(tenant_name=tenant_name, served_from_cache=True,
                       cache_age_ms=int(max(0.0, (_now() - snapshot.generated_at).total_seconds()) * 1000),
                       snapshot_generated_at=snapshot.generated_at.isoformat(), snapshot_stale=stale)
        self._send_json(200, payload)

    def _send_options(self, provider: str | None = None) -> None:
        key = os.environ.get("CLIPROXY_MANAGEMENT_KEY")
        if not key:
            self._send_json(503, {"ok": False, "error": "server_not_configured"})
            return
        try:
            options = _get_options(key)
            tenants, defaults = options["tenants"], options["defaults"]
            if provider is not None:
                provider = provider if any(row["id"] == provider for row in options["providers"]) else defaults["provider"]
                if provider is not None and tenants:
                    snapshot, _ = self._select_snapshot(key, options)
                    if snapshot is None:
                        self._send_snapshot_pending()
                        return
                    active = snapshot.active_tenants.get(provider, [])
                    tenants = [row for row in tenants if row["id"] in active]
                else:
                    tenants = []
                defaults = {"provider": provider, "tenant": _default_tenant(tenants)}
        except Exception:
            self._send_json(502, {"ok": False, "error": "upstream_failed"})
            return
        self._send_json(200, {"providers": options["providers"], "tenants": tenants, "defaults": defaults})

    def do_GET(self) -> None:  # noqa: N802
        parsed = urllib.parse.urlparse(self.path)
        path = parsed.path
        if path in HTML_PATHS:
            html = _live_html_bytes()
            if html is None:
                self._send(404, b"html not found\n", "text/plain; charset=utf-8")
                return
            self._send(200, html, "text/html; charset=utf-8")
            return
        if path == "/brand-cow.png":
            if not BRAND_PNG.is_file() or not BRAND_PNG.resolve().is_relative_to(APP_DIR.resolve()):
                self._send(404, b"logo not found\n", "text/plain; charset=utf-8")
                return
            self._send(200, BRAND_PNG.read_bytes(), "image/png")
            return
        if path == "/health":
            configured = bool(os.environ.get("CLIPROXY_MANAGEMENT_KEY"))
            body = json.dumps(
                {"ok": True, "status": "up", "configured": configured, "live": False},
                separators=(",", ":"),
            ).encode("utf-8")
            self._send(200, body, "application/json; charset=utf-8")
            return
        if path == "/api/today":
            self._send_payload("today")
            return
        if path == "/api/options":
            query = urllib.parse.parse_qs(parsed.query, keep_blank_values=True)
            provider = query.get("provider", [None])[-1]
            self._send_options(provider)
            return
        if path == "/api/usage":
            q = urllib.parse.parse_qs(parsed.query, keep_blank_values=True)
            flat = {k: (v[-1] if v else "") for k, v in q.items()}
            period = allowed_usage_query(flat)
            if period is None or any(len(values) != 1 for values in q.values()):
                self._send_json(400, {"ok": False, "error": "invalid_period"})
                return
            self._send_payload(period, flat)
            return
        self._send(404, b"not found\n", "text/plain; charset=utf-8")

    def do_POST(self) -> None:  # noqa: N802
        self._send(405, b"method not allowed\n", "text/plain; charset=utf-8", {"Allow": "GET"})


def _html_bytes() -> bytes | None:
    if STATIC_HTML.is_file() and STATIC_HTML.resolve().is_relative_to(APP_DIR.resolve()):
        return STATIC_HTML.read_bytes()
    return None


def _live_html_bytes() -> bytes | None:
    html = _html_bytes()
    if html is None:
        return None
    # Replace the offline snapshot and its version marker on live pages.
    for start, end, replacement in (
        (b'<script type="application/json" id="snapshot">', b"</script>", b"{}"),
        (b"<noscript>", b"</noscript>", b"<p>JavaScript is required to load live usage.</p>"),
        (b'<span class="build-mark">', b"</span>", escape(_display_version()).encode("utf-8")),
    ):
        prefix, marker, rest = html.partition(start)
        _, closing, suffix = rest.partition(end)
        if not marker or not closing:
            return None
        html = prefix + marker + replacement + closing + suffix
    return html


def main() -> None:
    logging.basicConfig(level=logging.INFO)
    parser = argparse.ArgumentParser(description="Usage dashboard bridge")
    parser.add_argument("--host", default=None)
    parser.add_argument("--port", type=int, default=None)
    args = parser.parse_args()
    host = args.host or _bind_host()
    port = DEFAULT_PORT if args.port is None else args.port
    if args.port is None:
        port = _bind_port()
    if not STATIC_HTML.is_file():
        raise SystemExit(f"static page not found: {STATIC_HTML}")
    if not os.environ.get("CLIPROXY_MANAGEMENT_KEY"):
        print("CLIPROXY_MANAGEMENT_KEY is not set; /api/usage will return 503, /health stays up", flush=True)
    httpd = ThreadingHTTPServer((host, port), Handler)
    httpd.snapshots = SnapshotPublisher(_snapshot_path(), _build_snapshot, _now)
    if os.environ.get("CLIPROXY_MANAGEMENT_KEY"):
        httpd.snapshots.start()
    print(f"usage-dashboard on http://{host}:{port}/ (static + API; key is runtime-only)", flush=True)
    try:
        httpd.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        httpd.snapshots.close()
        httpd.server_close()


if __name__ == "__main__":
    main()
