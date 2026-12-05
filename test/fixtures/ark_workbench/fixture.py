import json
import secrets
import shutil
import sys
from pathlib import Path
from urllib import error, request

root = Path(sys.argv[1]).resolve()
runtime = root / "runtime"
spec = {
    "design-seedream": ("ark-agent-plan", "image-generation"),
    "vector-text": ("ark-payg", "embeddings"),
    "vector-joint": ("ark-payg", "multimodal-embeddings"),
    "studio-render": ("ark-agent-plan", "video-generation"),
    "lab-tts": ("ark-agent-plan", "speech"),
    "lab-asr": ("ark-agent-plan", "transcription"),
    "lab-live": ("ark-agent-plan", "realtime-audio"),
}


def init(sha, gateway_port, board_port):
    runtime.mkdir(parents=True)
    for dirname in ["auths", "static", "data"]:
        (runtime / dirname).mkdir()
    source = Path(__file__).resolve().parents[3]
    shutil.copyfile(source / "static" / "management.html", runtime / "static" / "management.html")
    keys = {name: secrets.token_hex(24) for name in
            ["admin", "client", "board", "plan", "plan-replacement", "payg", "chat", "extra", "quota-ak", "quota-sk"]}
    (root / "login.json").write_text(json.dumps(keys), encoding="utf-8")
    (runtime / "upstream.json").write_text(json.dumps({name: keys[name] for name in
        ["plan", "plan-replacement", "payg", "chat", "extra", "quota-ak"]}), encoding="utf-8")
    (root / "preview.env").write_text(
        f'ARK_SOURCE="{source.as_posix()}"\nARK_SHA={sha}\n'
        f"ARK_GATEWAY_PORT={gateway_port}\nARK_BOARD_PORT={board_port}\nARK_BOARD_KEY={keys['board']}\n"
        f"ARK_FIXTURE_ACCESS_KEY={keys['quota-ak']}\nARK_FIXTURE_SECRET_KEY={keys['quota-sk']}\n",
        encoding="utf-8",
    )
    (root / "ports.json").write_text(json.dumps({"gateway": gateway_port, "board": board_port}), encoding="utf-8")
    (runtime / "config.yaml").write_text(f"""host: 0.0.0.0
port: 8317
auth-dir: /preview/auths
remote-management:
  allow-remote: true
  secret-key: "{keys['admin']}"
  disable-auto-update-panel: true
usage-statistics-enabled: true
tenants: [{{id: ark-preview, name: Ark Preview}}]
clients:
  - {{id: ark-reviewer, api-key: "{keys['client']}", tenant-id: ark-preview}}
usage-board:
  providers: {{openai-compatible-preview-chat: true}}
openai-compatibility:
  - name: preview-chat
    base-url: http://127.0.0.1:19999/chat
    api-key-entries: [{{api-key: "{keys['chat']}"}}]
    models: [{{name: fixture-chat, alias: preview-chat}}]
""", encoding="utf-8")


def prepare(stage):
    keys = json.loads((root / "login.json").read_text(encoding="utf-8"))
    port = json.loads((root / "ports.json").read_text(encoding="utf-8"))["gateway"]
    base = f"http://127.0.0.1:{port}/v0/management"

    def api(method, path, data=None):
        headers = {"Authorization": "Bearer " + keys["admin"], "Content-Type": "application/json"}
        payload = None if data is None else json.dumps(data).encode()
        try:
            with request.urlopen(request.Request(base + path, payload, headers, method=method), timeout=20) as response:
                return json.load(response)
        except error.HTTPError as problem:
            sys.exit(f"{method} {path} returned HTTP {problem.code}")

    providers = api("GET", "/openai-compatibility")["openai-compatibility"]
    ark = [entry for entry in providers if entry.get("protocol") in ("ark-agent-plan", "ark-payg")]
    aliases = {model["alias"]: (entry["protocol"], model["operations"][0])
               for entry in ark for model in entry.get("models", [])}
    required = spec if stage == "all" else {"design-seedream": spec["design-seedream"]}
    for alias, pair in required.items():
        if aliases.get(alias) != pair:
            sys.exit(f"Save {alias} with the expected operation in the UI first")

    for entry in ark:
        provider = entry["provider-id"]
        is_plan = entry["protocol"] == "ark-agent-plan"
        status = api("GET", f"/ark-upstreams/{provider}")
        current = status["allocations"] or {}
        allocation = "10000" if is_plan else "10"
        if current.get("ark-reviewer") != allocation:
            api("PATCH", f"/ark-upstreams/{provider}/allocations/ark-reviewer",
                {"expected_allocation": current.get("ark-reviewer"), "allocation": allocation})
        if is_plan:
            settings = entry["ark-plan"] | {
                "unknown-quota": "allow", "snapshot-ttl-seconds": 777,
                "access-key-env": "ARK_FIXTURE_ACCESS_KEY", "secret-key-env": "ARK_FIXTURE_SECRET_KEY",
            }
            patch = {"ark-plan": settings}
            creds = entry["api-key-entries"]
            if len(creds) == 1:
                patch["api-key-entries"] = [
                    creds[0] | {"weight": 3},
                    {"api-key": keys["extra"], "weight": 1, "proxy-url": "direct"},
                ]
            api("PATCH", "/openai-compatibility", {"provider_id": provider, "value": patch})

    scope = api("GET", "/usage-board/providers")
    for entry in ark:
        provider = entry["provider-id"]
        row = next(item for item in scope["providers"] if item["id"] == provider)
        if not row["enabled"]:
            scope = api("PATCH", "/usage-board/providers", {
                "provider": provider, "expected_revision": scope["revision"], "enabled": True,
            })
    print("Prepared fixture allocations, monitoring, and AFP settings for " + ", ".join(required))


if sys.argv[2] == "init":
    init(sys.argv[3], int(sys.argv[4]), int(sys.argv[5]))
elif sys.argv[2] == "prepare":
    prepare(sys.argv[3] if len(sys.argv) > 3 else "all")
else:
    sys.exit("Use init or prepare")
