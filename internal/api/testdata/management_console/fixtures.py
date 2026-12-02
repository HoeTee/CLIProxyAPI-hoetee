import json
import struct
import sys
import zlib
from pathlib import Path

preview = Path(sys.argv[1])
runtime = preview / "runtime"
runtime.mkdir(parents=True, exist_ok=True)
if (runtime / "config.yaml").exists():
    sys.exit(f"Choose a new fixture directory. {runtime / 'config.yaml'} already exists.")
(runtime / "auths").mkdir()
(runtime / "static").mkdir()
(runtime / "static" / "management.html").write_bytes(Path("static/management.html").read_bytes())
config = """host: "0.0.0.0"
port: 8317
remote-management:
  allow-remote: true
  secret-key: "console-fixture-admin"
  disable-auto-update-panel: true
auth-dir: /preview/auths
usage-statistics-enabled: true
tenants:
  - id: team
    name: Fixture Team
  - id: other
    name: Other Team
clients:
"""
for i in range(24):
    client = f"fixture-{i:02d}"
    tenant = "team" if i < 20 else "other"
    config += f"  - id: {client}\n    display-name: Fixture User {i:02d}\n    tenant-id: {tenant}\n    api-key: {client}-key\n"
config += """openai-compatibility:
  - name: Prefixed Fixture
    prefix: fixture
    base-url: http://127.0.0.1:19999
    api-key-entries:
      - api-key: dummy
    models:
      - name: upstream-alpha
        alias: alpha
  - name: Bare Fixture
    base-url: http://127.0.0.1:19999
    api-key-entries:
      - api-key: dummy
    models:
      - name: upstream-beta
        alias: beta
  - name: DeepSeek
    base-url: https://api.deepseek.com
    api-key-entries:
      - api-key: dummy
    models:
      - name: deepseek-chat
        alias: deepseek-chat
"""
(runtime / "config.yaml").write_text(config, encoding="utf-8")
(runtime / "auths" / "fixture-claude.json").write_text(json.dumps({
    "type": "claude",
    "email": "fixture@example.invalid",
    "access_token": "dummy",
    "provider_name": "Fixture OAuth",
    "prefix": "oauthfixture",
    "expired": "2099-01-01T00:00:00Z",
}), encoding="utf-8")


def chunk(kind, data):
    return (struct.pack(">I", len(data)) + kind + data
            + struct.pack(">I", zlib.crc32(kind + data)))


def logo(name, pixels):
    (preview / name).write_bytes(b"\x89PNG\r\n\x1a\n"
                                + chunk(b"IHDR", struct.pack(">IIBBBBB", 24, 24, 8, 2, 0, 0, 0))
                                + chunk(b"IDAT", zlib.compress((b"\0" + pixels * 24) * 24))
                                + chunk(b"IEND", b""))


logo("sidebar.png", bytes([89, 60, 170]))
logo("login.png", bytes([248, 193, 214]))
(preview / "compose.yaml").write_bytes(Path(__file__).with_name("compose.yaml").read_bytes())
