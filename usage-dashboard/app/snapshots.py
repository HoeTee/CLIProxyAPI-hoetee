"""Publish and serve the latest complete usage snapshot."""

from __future__ import annotations

import json
import logging
import os
import tempfile
import threading
import time
from dataclasses import dataclass
from datetime import datetime
from pathlib import Path
from typing import Callable


INTERVAL_SECONDS = 300
RETRY_SECONDS = 30
FORMAT_VERSION = 1
LOG = logging.getLogger("usage-dashboard.snapshots")


@dataclass(frozen=True)
class Snapshot:
    scope: str
    cutoff: datetime
    generated_at: datetime
    active_tenants: dict[str, list[str]]
    reports: dict


def _read_snapshot(path: Path) -> Snapshot | None:
    try:
        with path.open(encoding="utf-8") as file:
            value = json.load(file)
        if value["version"] != FORMAT_VERSION:
            return None
        scope = value["scope"]
        cutoff = datetime.fromisoformat(value["cutoff"])
        generated_at = datetime.fromisoformat(value["generated_at"])
        activity, reports = value["active_tenants"], value["reports"]
        if not isinstance(scope, str) or not isinstance(activity, dict) or not isinstance(reports, dict):
            raise ValueError("invalid snapshot fields")
        if cutoff.tzinfo is None or generated_at.tzinfo is None or generated_at < cutoff:
            raise ValueError("invalid snapshot timestamps")
        return Snapshot(scope, cutoff, generated_at, activity, reports)
    except FileNotFoundError:
        return None
    except (OSError, ValueError, TypeError, KeyError) as error:
        LOG.warning("Could not read the previous usage snapshot (%s)", type(error).__name__)
        return None


def _write_snapshot(path: Path, snapshot: Snapshot) -> None:
    path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    pending = None
    try:
        with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", dir=path.parent,
                                         prefix=".usage-snapshot-", delete=False) as file:
            pending = Path(file.name)
            json.dump({"version": FORMAT_VERSION, "scope": snapshot.scope,
                       "cutoff": snapshot.cutoff.isoformat(),
                       "generated_at": snapshot.generated_at.isoformat(),
                       "active_tenants": snapshot.active_tenants, "reports": snapshot.reports},
                      file, ensure_ascii=False, separators=(",", ":"))
            file.flush()
            os.fsync(file.fileno())
        pending.replace(path)
    finally:
        if pending is not None:
            pending.unlink(missing_ok=True)


class SnapshotPublisher:
    def __init__(self, path: Path, build: Callable[[], Snapshot], now: Callable[[], datetime]):
        self._path = path
        self._build = build
        self._now = now
        self._latest = _read_snapshot(path)
        self._failed = False
        self._condition = threading.Condition()
        self._requested_scope = None
        self._stopped = False
        self._thread = threading.Thread(target=self._run, name="usage-snapshots", daemon=True)

    def start(self) -> None:
        self._thread.start()

    def close(self) -> None:
        with self._condition:
            self._stopped = True
            self._condition.notify()
        if self._thread.is_alive():
            self._thread.join(timeout=1)

    def select(self, scope: str) -> tuple[Snapshot | None, bool]:
        with self._condition:
            snapshot, failed = self._latest, self._failed
            if snapshot is None or snapshot.scope != scope:
                self._requested_scope = scope
                self._condition.notify()
                return None, False
        now = self._now()
        stale = (failed or now.date() != snapshot.cutoff.date()
                 or (now - snapshot.cutoff).total_seconds() >= INTERVAL_SECONDS)
        return snapshot, stale

    def refresh(self) -> bool:
        """Run one refresh on the publisher's worker."""
        try:
            snapshot = self._build()
            _write_snapshot(self._path, snapshot)
        except Exception as error:
            LOG.warning("Usage snapshot refresh failed (%s)", type(error).__name__)
            with self._condition:
                self._failed = True
            return False
        with self._condition:
            self._latest = snapshot
            self._failed = False
        LOG.info("Published usage snapshot with cutoff %s", snapshot.cutoff.isoformat())
        return True

    def _run(self) -> None:
        refresh_at = scope_retry_at = time.monotonic()
        while True:
            with self._condition:
                while not self._stopped:
                    now = time.monotonic()
                    changed = (self._requested_scope is not None
                               and (self._latest is None or self._requested_scope != self._latest.scope))
                    deadline = min(refresh_at, scope_retry_at) if changed else refresh_at
                    if deadline <= now:
                        break
                    self._condition.wait(deadline - now)
                if self._stopped:
                    return
                self._requested_scope = None
            started = time.monotonic()
            succeeded = self.refresh()
            scope_retry_at = time.monotonic() + RETRY_SECONDS
            refresh_at = max(started + INTERVAL_SECONDS, scope_retry_at) if succeeded else scope_retry_at
