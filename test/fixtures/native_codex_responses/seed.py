import hashlib
import json
import shutil
import sys
from datetime import datetime, timedelta, timezone
from pathlib import Path

from cryptography import x509
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import rsa
from cryptography.x509.oid import NameOID

root = Path(sys.argv[1])
runtime = root / "gateway"
auths = runtime / "auths"
mock = root / "mock"
for directory in (auths, mock):
    directory.mkdir(parents=True, exist_ok=True)
shutil.copyfile(Path(__file__).with_name("compose.yaml"), root / "compose.yaml")
shutil.copyfile(Path(__file__).with_name("upstream.py"), mock / "upstream.py")

if not (runtime / "fixture-ca.pem").exists():
    now = datetime.now(timezone.utc)
    ca_key = rsa.generate_private_key(public_exponent=65537, key_size=2048)
    ca_name = x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, "Isolated CLIProxyAPI preview CA")])
    ca = x509.CertificateBuilder().subject_name(ca_name).issuer_name(ca_name).public_key(ca_key.public_key()).serial_number(
        x509.random_serial_number()).not_valid_before(now - timedelta(minutes=5)).not_valid_after(now + timedelta(days=7)).add_extension(
        x509.BasicConstraints(ca=True, path_length=0), critical=True).sign(ca_key, hashes.SHA256())
    server_key = rsa.generate_private_key(public_exponent=65537, key_size=2048)
    server_name = x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, "chatgpt.com")])
    server = x509.CertificateBuilder().subject_name(server_name).issuer_name(ca_name).public_key(server_key.public_key()).serial_number(
        x509.random_serial_number()).not_valid_before(now - timedelta(minutes=5)).not_valid_after(now + timedelta(days=7)).add_extension(
        x509.SubjectAlternativeName([x509.DNSName("chatgpt.com"), x509.DNSName("api.github.com")]), critical=False).sign(ca_key, hashes.SHA256())
    (mock / "server.pem").write_bytes(server.public_bytes(serialization.Encoding.PEM))
    (mock / "server.key").write_bytes(server_key.private_bytes(serialization.Encoding.PEM, serialization.PrivateFormat.PKCS8, serialization.NoEncryption()))
    (runtime / "fixture-ca.pem").write_bytes(ca.public_bytes(serialization.Encoding.PEM))

(auths / "preview-codex.json").write_text(json.dumps({
    "type": "codex", "email": "preview@example.invalid", "plan_type": "business",
    "account_id": "fixture-account", "access_token": "fixture-access",
    "prefix": "business", "provider_id": "codex", "provider_name": "Fixture Business"
}), encoding="utf-8")
config = """host: ""
port: 8317
auth-dir: /preview/auths
remote-management:
  allow-remote: true
  secret-key: fixture-admin
  disable-auto-update-panel: true
api-keys:
  - fixture-legacy
usage-statistics-enabled: true
request-retry: 1
disable-cooling: true
tenants:
  - id: engineering
    name: Engineering
  - id: operations
    name: Operations
usage-board:
  providers: {codex: true}
plugins:
  enabled: true
  dir: /preview/plugins
  configs:
    codex-key-quota:
      enabled: true
      account-id: preview-codex.json
      pool-id: fixture-pool
      weekly-credits: '1000'
      ledger-path: /preview/credits.ndjson
      reservation: '0.001'
      account-protection: {stop-used-percent: 95, state-ttl-seconds: 3600}
clients:
"""
for n in (17, 18, 48):
    user = f"fixture-{n:02}"
    tenant = "operations" if n % 3 == 0 else "engineering"
    config += f"  - id: {user}\n    display-name: Preview User {n:02}\n    tenant-id: {tenant}\n    api-key: {user}-key\n"
    if n != 48:
        config += "    quotas: {codex: {weekly-credits: '10'}}\n"
config_path = runtime / "config.yaml"
if not config_path.exists():
    config_path.write_text(config, encoding="utf-8")
catalog_key = hashlib.sha256(b"preview-codex.json\x00fixture-account").hexdigest()[:32]
catalog_dir = auths / "managed-quota"
catalog_dir.mkdir(exist_ok=True)
(catalog_dir / f"codex-catalog-{catalog_key}.json").write_text(json.dumps({
    "release": {"version": "0.172.0", "source": "https://api.github.com/repos/openai/codex/releases/latest"},
    "models": [{"slug": "gpt-6.2-sol", "display_name": "Fixture Sol", "visibility": "list", "context_window": 272000}],
    "fetched_at": datetime.now(timezone.utc).isoformat()
}), encoding="utf-8")
