import argparse
import json
import os
import subprocess
import sys
from decimal import Decimal
from pathlib import Path
from urllib.error import HTTPError
from urllib.request import Request, urlopen
from uuid import uuid4

MODEL = "business-gpt-6.2-sol"
EXPECTED = {
    1000: (100, 20, Decimal("0.05025")),
    1200: (200, 30, Decimal("0.058")),
    1500: (500, 40, Decimal("0.06125")),
}


def call(base, path, key, payload=None, extra_headers=None):
    headers = {"Authorization": "Bearer " + key, "Content-Type": "application/json"}
    headers.update(extra_headers or {})
    body = json.dumps(payload).encode() if payload is not None else None
    try:
        response = urlopen(Request(base + path, body, headers), timeout=45)
    except HTTPError as error:
        response = error
    with response:
        return response.status, response.read().decode()


def response_output(base, key, payload):
    status, text = call(base, "/v1/responses", key, payload, {
        "Forwarded": "for=192.0.2.40",
        "X-Forwarded-For": "192.0.2.40",
        "X-Codex-Turn-Metadata": '{"turn_id":"fixture","request_country":"XX","nested":{"city":"Private"}}',
    })
    assert status == 200, (status, text)
    events = [json.loads(line[6:]) for line in text.splitlines() if line.startswith("data: {")]
    return next(event["response"]["output"][0] for event in events if event["type"] == "response.completed")


def message(text):
    return {"role": "user", "content": [{"type": "input_text", "text": text}]}


def http_flow(base, key):
    payload = {
        "model": MODEL, "store": False, "stream": True, "prompt_cache_key": str(uuid4()),
        "request_country": "XX",
        "tools": [
            {"type": "function", "name": "fixture_lookup", "parameters": {"type": "object"}},
            {"type": "web_search", "user_location": {"type": "approximate", "city": "Private"}},
        ],
        "input": [message("fixture-function")],
    }
    assert call(base, "/v1/responses", "fixture-48-key", payload)[0] == 403
    function = response_output(base, key, payload)
    assert function["type"] == "function_call", function
    payload["input"].extend([function,
        {"type": "function_call_output", "call_id": function["call_id"], "output": "fixture-local-tool-executed"},
        message("fixture-search"),
    ])
    search = response_output(base, key, payload)
    assert search["type"] == "web_search_call", search
    payload["input"].extend([search, message("fixture-continue")])
    result = response_output(base, key, payload)
    assert result["content"][0]["text"] == "fixture answer", result


def codex_flow(base, key, root):
    home = root / "cli" / str(uuid4())
    home.mkdir(parents=True)
    env = dict(os.environ, CODEX_HOME=str(home), CPA_CODEX_FIXTURE_KEY=key)
    command = [
        "codex", "exec", "--ignore-user-config", "--ignore-rules", "--skip-git-repo-check", "--json",
        "-c", 'approval_policy="never"',
        "-c", 'model_provider="fixture"',
        "-c", 'model_providers.fixture.name="Fixture"',
        "-c", f'model_providers.fixture.base_url="{base}/v1"',
        "-c", 'model_providers.fixture.env_key="CPA_CODEX_FIXTURE_KEY"',
        "-c", 'model_providers.fixture.wire_api="responses"',
        "-c", 'model_providers.fixture.supports_websockets=false',
        "-c", f'mcp_servers.fixture.command={json.dumps(sys.executable)}',
        "-c", f'mcp_servers.fixture.args={json.dumps([str(Path(__file__).with_name("fixture_mcp.py").resolve())])}',
        "-c", 'mcp_servers.fixture.tools.lookup.approval_mode="approve"',
        "-m", MODEL,
    ]

    def turn(name, args):
        result = subprocess.run(command + args, cwd=home, env=env, capture_output=True, text=True,
                                encoding="utf-8", errors="replace", timeout=90)
        (home / (name + ".jsonl")).write_text(result.stdout, encoding="utf-8")
        (home / (name + ".stderr")).write_text(result.stderr, encoding="utf-8")
        assert result.returncode == 0, (name, home, result.returncode)
        return [json.loads(line) for line in result.stdout.splitlines() if line.startswith("{")]

    first = turn("first", ["-s", "workspace-write", "fixture-function: execute the local tool and search"])
    thread = next(event["thread_id"] for event in first if event.get("type") == "thread.started")
    assert any("fixture-local-tool-executed" in json.dumps(event) for event in first), home
    second = turn("resume", ["resume", thread, "fixture-continue: answer from the search result"])
    assert any("fixture answer" in json.dumps(event) for event in second), home
    print("Codex CLI evidence", home)


def inspect_capture(rows, cli):
    assert len(rows) == 4, rows
    assert all(row["path"] == "/backend-api/codex/responses" for row in rows)
    bodies = [row["body"] for row in rows]
    for row, body in zip(rows, bodies):
        names = {key.lower() for key in row["headers"]}
        assert not names.intersection({"forwarded", "x-forwarded-for", "x-real-ip", "cf-ipcountry"}), names
        assert "request_country" not in body, body
        assert body["model"] == "gpt-6.2-sol"
        for tool in body.get("tools", []):
            if tool["type"] == "web_search":
                assert tool.get("user_location") == {"type": "approximate"}, tool
    result = next(item for item in bodies[1]["input"] if item.get("type") == "function_call_output")
    assert "fixture-local-tool-executed" in json.dumps(result), result
    search = next(item for item in bodies[2]["input"] if item.get("type") == "web_search_call")
    assert search["id"].startswith("ws_fixture_") and search["action"]["query"] == "Example in Paris", search
    assert bodies[2] == bodies[3], "gateway retry changed the continuation request"
    if not cli:
        tool = bodies[0]["tools"][0]
        assert tool["type"] == "function" and tool["name"] == "fixture_lookup", tool


def inspect_history(base, client):
    route = "/v0/management/usage-history/requests?provider=codex&client=" + client
    status, text = call(base, route, "fixture-admin")
    assert status == 200, (status, text)
    rows = json.loads(text)["rows"]
    assert len(rows) == 3, rows
    expected = EXPECTED.copy()
    for row in rows:
        assert row["client_id"] == client and row["provider"] == "codex", row
        cached, output, charge = expected.pop(row["input_tokens"])
        assert row["cached_tokens"] == cached and row["output_tokens"] == output, row
        bills = row["billing"]
        settled = [bill for bill in bills if bill["state"] == "settled"]
        assert len(settled) == 1 and Decimal(settled[0]["charged"]) == charge, bills
        print(f"{row['input_tokens'] + output} tokens, {charge} Credits, {client}")
    assert not expected, expected


parser = argparse.ArgumentParser()
parser.add_argument("root", type=Path)
parser.add_argument("--port", type=int, default=18322)
parser.add_argument("--cli", action="store_true")
args = parser.parse_args()
root = args.root.resolve()
base = f"http://127.0.0.1:{args.port}"
capture = root / "mock" / "capture.ndjson"
start = len(capture.read_text(encoding="utf-8").splitlines()) if capture.exists() else 0
client = "fixture-18" if args.cli else "fixture-17"
if args.cli:
    codex_flow(base, client + "-key", root)
else:
    http_flow(base, client + "-key")
inspect_capture([json.loads(row) for row in capture.read_text(encoding="utf-8").splitlines()[start:]], args.cli)
inspect_history(base, client)
print("Three completed requests, one transport retry, 3790 tokens and 0.16950 Credits.")
