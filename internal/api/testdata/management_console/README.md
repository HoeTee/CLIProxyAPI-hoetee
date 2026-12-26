# Management console acceptance

## Run the fixture

Run from the repository root on Windows with Docker, Python, Node, and Edge.

```powershell
$sha = git rev-parse HEAD
docker build --tag cliproxyapi:modify-management-console --build-arg COMMIT=$sha .
python internal/api/testdata/management_console/fixtures.py .tmp-management-console/acceptance
npm install --prefix .tmp-management-console/acceptance --no-audit --no-fund playwright@1.65.2
$env:NODE_PATH = (Resolve-Path .tmp-management-console/acceptance/node_modules).Path
docker compose -p cliproxyapi-modify-management-console -f .tmp-management-console/acceptance/compose.yaml up -d
node internal/api/testdata/management_console/accept.cjs .tmp-management-console/acceptance
```

The preview runs on `http://127.0.0.1:18321/management.html`. The script uses browser contexts with a 390 × 844 viewport and a 1440 × 900 viewport. It restarts the isolated Compose service to verify persistence. The fixture has dummy credentials and explicit model names. Its acceptance checks do not start live OAuth or send prompts to a provider.

Use a new fixture directory for each clean run. Stop the preview with the same Compose project and file and the `stop` command.

## Compare the board with Usage History

Run this separate check against a fresh local fixture populated by `TestTenantBrowserAcceptanceServer`. It uses synthetic users and an isolated SQLite history. The board and gateway listen on loopback. The script checks the selected tenant, the copied cutoff, the week boundary, request counts, token totals and keyboard navigation. It also checks that reporting actions leave board settings untouched.

Start the fixture from the repository root in one terminal.

```bash
CLI_PROXY_TENANT_BROWSER=1 TENANT_BROWSER_RUNTIME="$(mktemp -d)" \
  go test -count=1 -timeout=0 -run '^TestTenantBrowserAcceptanceServer$' -v ./internal/api
```

Start the board in a second terminal after the gateway is listening.

```bash
CLIPROXY_MANAGEMENT_KEY=tenant-browser-fixture USAGE_UPSTREAM=http://127.0.0.1:8937 \
  USAGE_BIND_HOST=127.0.0.1 USAGE_SNAPSHOT_DIR="$(mktemp -d)" python3 usage-dashboard/app/server.py
```

After the first snapshot is published, run the following in a third terminal with Playwright on the Node module path. Set `CHROMIUM_PATH` to use a local Chromium executable. The script reads `TENANT_BROWSER_PORT` and `USAGE_PORT` if running the fixtures on alternate ports.

```bash
node internal/api/testdata/management_console/report-scope.cjs
```

Stop both fixture processes when finished. An identity or monitoring change invalidates the previous snapshot, so run this check before editing the fixture.

## Provider support

The API Upstreams categories below were compared against the config template and management route source at fork commit `0dd7bedf408623f65e8843963549383b3b7fe0d3`. The category badge counts configured instances. A zero count is compatible with full route support.

| Console category | Fork config and route suffix | Form fields and operations |
| --- | --- | --- |
| Gemini | `gemini-api-key` | Key, endpoint, proxy, prefix, request headers, model names and aliases, exclusions, priority, and test model. |
| Interactions API | `interactions-api-key` | Gemini Interactions key, endpoint, proxy, prefix, headers, models, exclusions, priority, and test model. |
| Codex | `codex-api-key` | Key and endpoint, proxy, prefix, headers, models, exclusions, priority, test model, and WebSocket transport. Native `alpha-search` is available in the configuration source. |
| Muse (Meta) | `meta-api-key` | Key, endpoint, proxy, prefix, headers, models, exclusions, priority, and test model. |
| xAI | `xai-api-key` | Key, endpoint, proxy, prefix, headers, models, exclusions, priority, test model, and WebSocket transport. |
| Claude | `claude-api-key` | Key, endpoint, proxy, prefix, headers, models, exclusions, priority, test model, and cloak controls. |
| Vertex | `vertex-api-key` | Key, endpoint, proxy, prefix, headers, models, exclusions, and priority. Google Cloud service account JSON uses `POST /vertex/import` from Auth Files. |
| OpenAI Compatible | `openai-compatibility` | Provider name, endpoint, prefix, headers, models and aliases, priority, test model, and multiple key entries with a proxy per key. Explicit models and endpoint discovery use the same configuration family. |

The eight route families support reads and writes via GET, PUT, PATCH and DELETE. The console exposes create, edit, enable, disable and remove for configured resources. Verify provider-specific connection tests with valid upstream credentials. The config source also covers fields with no form control, such as per-credential retry rules and request error matching.

Kimi, FennoAI, and Qiniu Cloud are OpenAI Compatible quick-fill presets. Kimi OAuth and Kimi AI OAuth are separate credential flows. GLM Coding Plan in the create picker also fills an OpenAI Compatible provider and uses its existing quota contract. A DeepSeek Compatible entry uses the existing DeepSeek quota contract for the official API URL. APIKEY.FUN is a bundled preset whose former Quick Start route now opens the gateway's setup page.

File-based OAuth connections use Auth Files for per-credential settings, models, disable, removal, and supported refresh or reauthorization. Protected Codex Plan connections use their registration routes. OAuth Login starts the supported OAuth flows. Available OAuth channels depend on their built-in or installed plugin routes.

[Pinned config template](https://github.com/HoeTee/CLIProxyAPI-hoetee/blob/0dd7bedf408623f65e8843963549383b3b7fe0d3/config.example.yaml) · [Pinned management routes](https://github.com/HoeTee/CLIProxyAPI-hoetee/blob/0dd7bedf408623f65e8843963549383b3b7fe0d3/internal/api/server_management.go)
