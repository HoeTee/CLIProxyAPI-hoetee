# Minimal stdlib-only runtime. Do not pass management keys as ARG or ENV.
FROM python:3.12-slim-bookworm

WORKDIR /app

RUN useradd --system --uid 10001 --home /app --shell /usr/sbin/nologin appuser \
    && mkdir -p /app/static \
    && chown -R appuser:appuser /app \
    && install -d -m 0700 -o appuser -g appuser /var/lib/usage-dashboard /var/lib/usage-dashboard/snapshots

# Explicit allowlist — never COPY . .
COPY app/server.py app/periods.py app/snapshots.py /app/
COPY app/static/index.html /app/static/index.html
COPY app/static/brand-cow.png /app/static/brand-cow.png

USER 10001
EXPOSE 8080

ENV USAGE_BIND_HOST=0.0.0.0 \
    USAGE_PORT=8080 \
    USAGE_SNAPSHOT_DIR=/var/lib/usage-dashboard/snapshots \
    PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1

# Health check is local-only and does not call upstream.
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD python -c "import urllib.request; urllib.request.urlopen('http://127.0.0.1:8080/health', timeout=2).read()"

CMD ["python", "-u", "/app/server.py"]
