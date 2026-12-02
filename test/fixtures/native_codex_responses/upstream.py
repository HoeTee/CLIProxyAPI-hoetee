import json
import socket
import ssl
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from threading import Lock
from urllib.parse import urlsplit

ROOT = Path("/mock")
LOCK = Lock()
COUNTS = {}
MODEL = "gpt-6.2-sol"
APP_MODEL = {"slug": MODEL, "display_name": "Fixture Sol", "visibility": "list", "context_window": 272000}

class Server(BaseHTTPRequestHandler):
    def send_json(self, status, data):
        data = json.dumps(data).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        path = urlsplit(self.path).path
        if path == "/repos/openai/codex/releases/latest":
            self.send_json(200, {"tag_name": "rust-v0.172.0", "draft": False, "prerelease": False})
        elif path == "/backend-api/codex/models":
            self.send_json(200, {"models": [APP_MODEL]})
        elif path == "/backend-api/wham/usage":
            self.send_json(200, {"plan_type": "business", "rate_limit": {"allowed": True, "limit_reached": False,
                "primary_window": {"limit_window_seconds": 604800, "used_percent": 4, "reset_at": int(time.time()) + 518400}}})
        else:
            self.send_json(404, {"path": path})

    def event(self, kind, **values):
        payload = json.dumps({"type": kind, **values})
        self.wfile.write(f"event: {kind}\ndata: {payload}\n\n".encode())
        self.wfile.flush()

    def do_POST(self):
        path = urlsplit(self.path).path
        body = json.loads(self.rfile.read(int(self.headers.get("Content-Length", 0))))
        with LOCK:
            i = COUNTS[path] = COUNTS.get(path, 0) + 1
            header = {k: v for k, v in self.headers.items() if k.lower() not in {"authorization", "cookie"}}
            with (ROOT / "capture.ndjson").open("a", encoding="utf-8") as capture:
                capture.write(json.dumps({"path": path, "headers": header, "body": body}) + "\n")
        if path.endswith("/alpha/search"):
            self.send_json(200, {"results": []})
            return
        if path != "/backend-api/codex/responses":
            self.send_json(404, {"path": path})
            return
        items = body.get("input", [])
        kinds = {item.get("type") for item in items}
        users = [item for item in items if item.get("role") == "user"]
        prompt = json.dumps(users[-1] if users else {})
        item_id = f"msg_fixture_{i}"
        response = {"id": f"resp_fixture_{i}", "model": MODEL, "object": "response", "created_at": int(time.time()), "output": []}
        if "fixture-continue" in prompt:
            if "web_search_call" not in kinds:
                self.send_json(400, {"error": {"message": "search record was not replayed"}})
                return
            with LOCK:
                retry_key = ("retry", body.get("prompt_cache_key"), prompt)
                attempts = COUNTS[retry_key] = COUNTS.get(retry_key, 0) + 1
            if attempts == 1:
                self.close_connection = True
                self.connection.shutdown(socket.SHUT_RDWR)
                return
        if "fixture-function" in prompt and "function_call_output" not in kinds:
            tools = list(body.get("tools") or [])
            tools.extend(tool for item in items if item.get("type") == "additional_tools" for tool in item["tools"])
            names = {tool.get("name") for tool in tools if tool.get("type") == "function"}
            namespace = next((tool["name"] for tool in tools if tool["type"] == "namespace" and
                              any(child.get("name") == "lookup" for child in tool["tools"])), None)
            if "fixture_lookup" in names:
                name, namespace = "fixture_lookup", None
            elif "mcp__fixture__lookup" in names:
                name, namespace = "mcp__fixture__lookup", None
            elif namespace:
                name = "lookup"
            else:
                self.send_json(400, {"error": {"message": f"expected a direct tool, found {sorted(names)}"}})
                return
            item = {"type": "function_call", "id": f"fc_fixture_{i}", "status": "completed", "call_id": "call_fixture",
                    "name": name, "arguments": "{}"}
            if namespace:
                item["namespace"] = namespace
            tokens = (1000, 100, 20)
        elif ("fixture-function" in prompt or "fixture-search" in prompt) and "web_search_call" not in kinds:
            if "function_call_output" not in kinds:
                self.send_json(400, {"error": {"message": "function result was not replayed"}})
                return
            item = {"type": "web_search_call", "id": f"ws_fixture_{i}", "status": "completed",
                    "action": {"type": "search", "query": "Example in Paris", "sources": []}}
            tokens = (1200, 200, 30)
        else:
            item = {"type": "message", "id": item_id, "status": "completed", "role": "assistant",
                    "content": [{"type": "output_text", "text": "fixture answer", "annotations": []}]}
            tokens = (1500, 500, 40)
        input_tokens, cached_tokens, output_tokens = tokens
        usage = {"input_tokens": input_tokens, "input_tokens_details": {"cached_tokens": cached_tokens},
                 "output_tokens": output_tokens, "total_tokens": input_tokens + output_tokens}
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        self.event("response.created", response={**response, "status": "in_progress"})
        self.event("response.output_item.added", output_index=0, item={**item, "status": "in_progress"})
        if item["type"] == "message":
            self.event("response.output_text.delta", item_id=item_id, output_index=0, content_index=0, delta="fixture answer")
        self.event("response.output_item.done", output_index=0, item=item)
        self.event("response.completed", response={**response, "status": "completed", "output": [item], "usage": usage})

server = ThreadingHTTPServer(("0.0.0.0", 443), Server)
context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
context.load_cert_chain(ROOT / "server.pem", ROOT / "server.key")
server.socket = context.wrap_socket(server.socket, server_side=True)
server.serve_forever()
