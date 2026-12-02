"""Asia/Shanghai calendar windows and coverage helpers. No I/O, no secrets."""

from __future__ import annotations

from datetime import datetime, timedelta, timezone

TZ = timezone(timedelta(hours=8))
PERIODS = ("today", "week", "month")
PERIOD_SET = frozenset(PERIODS)


def now_shanghai(now: datetime | None = None) -> datetime:
    if now is None:
        return datetime.now(TZ).replace(microsecond=0)
    if now.tzinfo is None:
        raise ValueError("naive datetime is not allowed")
    return now.astimezone(TZ).replace(microsecond=0)


def period_window(period: str, now: datetime) -> tuple[datetime, datetime]:
    if period not in PERIOD_SET:
        raise ValueError("unsupported period")
    current = now_shanghai(now)
    start = current.replace(hour=0, minute=0, second=0, microsecond=0)
    if period == "week":
        start = start - timedelta(days=start.weekday())
    elif period == "month":
        start = start.replace(day=1)
    return start, current


def parse_ts(value: str | None) -> datetime | None:
    if not value:
        return None
    text = value.strip()
    if text.endswith("Z"):
        text = text[:-1] + "+00:00"
    dt = datetime.fromisoformat(text)
    if dt.tzinfo is None:
        dt = dt.replace(tzinfo=TZ)
    return dt.astimezone(TZ)


def coverage_info(period_from: datetime, period_to: datetime, coverage_start: str | datetime | None) -> dict:
    cov = coverage_start if isinstance(coverage_start, datetime) else parse_ts(coverage_start)
    complete = cov is None or cov <= period_from
    recorded_from = period_from if cov is None or cov <= period_from else cov
    recorded_to = period_to
    return {
        "coverage_start": cov.isoformat() if cov else None,
        "coverage_complete": complete,
        "recorded_from": recorded_from.isoformat(),
        "recorded_to": recorded_to.isoformat(),
        "unknown_before_coverage": not complete,
    }


def iter_days(start: datetime, end: datetime) -> list[datetime]:
    start = start.astimezone(TZ).replace(hour=0, minute=0, second=0, microsecond=0)
    last = end.astimezone(TZ)
    days = []
    cursor = start
    while cursor <= last:
        days.append(cursor)
        cursor += timedelta(days=1)
    return days


def day_status(day: datetime, period_to: datetime, coverage_start: str | datetime | None) -> str:
    """outside_coverage | partial | in_progress | complete"""
    cov = coverage_start if isinstance(coverage_start, datetime) else parse_ts(coverage_start)
    day = day.astimezone(TZ).replace(hour=0, minute=0, second=0, microsecond=0)
    day_end = day + timedelta(days=1)
    now_day = period_to.astimezone(TZ).replace(hour=0, minute=0, second=0, microsecond=0)
    if cov is not None and day_end <= cov:
        return "outside_coverage"
    if cov is not None and day < cov < day_end:
        return "partial"
    if day == now_day:
        return "in_progress"
    return "complete"


def parse_period_param(value: str | None) -> str | None:
    if value is None:
        return None
    text = str(value).strip().lower()
    if text in PERIOD_SET:
        return text
    return None
