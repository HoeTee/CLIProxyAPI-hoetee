# CLIProxyAPI migration bundle

This bundle starts the management UI before quotas are configured. Copy the entire `deploy` directory to a Linux/amd64 server with Docker and Docker Compose installed.

## First deployment and startup

Run from the parent of `deploy`. Skip `cd deploy` if already inside it.

```bash
cd deploy
sha256sum -c SHA256SUMS
docker load -i image.tar
docker compose -f docker-compose.yaml up -d
docker compose -f docker-compose.yaml ps
```

`docker load` imports the bundled image. `up -d` starts the service in the background. Compose already disables image pulls and has no build configuration, so extra `--no-build --pull never` flags are unnecessary. The service should appear as `Up`.

Both server Compose files are generated from the root `docker-compose.yml`. They default to the bundled image. To use a separately loaded image with a different tag, set `CLI_PROXY_IMAGE` in `.env` in the deployment directory.

## Using docker-compose

The command name alone does not identify the Compose version. If this client rejects `name` or `pull_policy`, use the included format-3.3 compatibility file:

```bash
docker load -i image.tar
docker-compose -p cliproxyapi -f docker-compose.legacy.yaml config -q
docker-compose -p cliproxyapi -f docker-compose.legacy.yaml up -d
docker-compose -p cliproxyapi -f docker-compose.legacy.yaml ps
```

Keep `-p cliproxyapi` to retain the existing project and `cliproxyapi_default` network used by Nginx. The image, container name, ports and data mounts match the main file. Keep the same project and file flags for logs, restart and stop commands.

If an earlier archive has already been uploaded without that file, generate it inside the server's `deploy` directory:

```bash
sed -e '/^name:/d' -e '/^[[:space:]]*pull_policy:/d' docker-compose.yaml > docker-compose.legacy.yaml
sed -i '1i version: "3.3"' docker-compose.legacy.yaml
```

This creates a separate file without changing the original or its runtime data.

## Browser address

The existing server uses a separate HTTPS management ingress. Its current management page was observed working in the browser on 2026-11-18:

**[Management page](https://tsen.ai-union.club/management.html)**

| Purpose | Address |
| --- | --- |
| Existing HTTPS management ingress | `https://tsen.ai-union.club/management.html` |
| Direct HTTP management address; public connectivity has not passed | `http://43.160.200.125:8317/management.html` |
| Management page on the server itself | `http://localhost:8317/management.html` |
| Client API base URL; direct HTTP public access unverified | `http://43.160.200.125:8317/v1` |

The main service uses HTTP on port 8317. Separate Nginx provides HTTPS; the main startup command does not configure its domain, certificates or container. Verify the actual entry point when moving servers. On your computer, `localhost` refers to your computer, not the remote server. Keep `/management.html`; the main service root is not the management page.

The existing `nginx/tsen.conf` proxies management only and does not proxy `/v1`. Do not use that HTTPS management domain as an inference API base URL without separately configuring and verifying such a route.

Sign in with the existing management key. Under Quota and allocation, choose a provider and an existing upstream connection, then click Read package. Verified capacity and the weekly reset appear automatically. Optionally set a custom local ceiling, select registered models and save. Under User allocation, filter by tenant, then edit one user or preview and save a batch. Overcommitted settings save with warnings. Admission continues to enforce individual, shared and verified upstream limits. The server manages internal IDs, pools, journal paths, reservations and cache settings. API clients use a user API key instead of the management key.

Codex uses an explicitly entered local weekly Credits budget. Credits totals are not read or inferred from upstream percentages; monthly subscription billing does not change the selected local weekly budget cycle. Upstream status and reset are verified separately. A budget may be saved while unavailable upstream status still pauses inference. Historical rankings, date filters and call/token charts belong to Usage History.

## API request examples

The management page generates curl, Python, TypeScript and Go examples under Quick Start. Check the displayed API Base URL and full endpoint before copying a request.

Run these Bash commands **on the Ubuntu server**. Obtain a user's API key under Tenants and users, and configure that user's model permissions and available quota. Use the downstream user key, not the management key or upstream provider key. Tenant information is resolved from the user key; no tenant field or header is required.

Set the address and enter the user key without echoing it:

```bash
export PROXY_BASE_URL='http://127.0.0.1:8317/v1'
read -rs -p 'Paste the user API key and press Enter: ' PROXY_API_KEY
echo
```

List models:

```bash
curl --noproxy '*' -sS "$PROXY_BASE_URL/models" \
  -H "Authorization: Bearer $PROXY_API_KEY"
```

The following example uses `glm-5.3` from the bundled GLM connection. If absent, use an actual model ID from the list and confirm the user's permissions. A successful model-list request does not establish upstream or quota readiness.

Send a chat request, which incurs actual usage:

```bash
curl --noproxy '*' -sS "$PROXY_BASE_URL/chat/completions" \
  -H "Authorization: Bearer $PROXY_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"model":"glm-5.3","messages":[{"role":"user","content":"Reply with OK only"}],"stream":false}'
```

Read the answer from `choices[0].message.content`. For streaming SSE events:

```bash
curl --noproxy '*' -N -sS "$PROXY_BASE_URL/chat/completions" \
  -H "Authorization: Bearer $PROXY_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"model":"glm-5.3","messages":[{"role":"user","content":"Hello"}],"stream":true}'
```

### Calling from your computer

The current HTTPS management ingress does not route inference, and public port 8317 remains unverified. To use an SSH tunnel, run this **on your computer** and keep the terminal open:

```bash
ssh -N -L 18317:127.0.0.1:8317 ubuntu@43.160.200.125
```

In another local terminal, reuse the requests above with:

```bash
export PROXY_BASE_URL='http://127.0.0.1:18317/v1'
```

For an OpenAI-compatible client, enter that base URL, the user API key and a configured, permitted model ID. The local address stops working when the tunnel closes. Clients running on the server itself use `http://127.0.0.1:8317/v1`. Switch to a verified external URL after configuring a separate HTTPS inference ingress.

Inspect the response error and service logs on failure. Current managed-admission denials, including exhausted or missing allocations and unready upstream status, return HTTP **503**; this does not necessarily mean the server process is stopped.

## Routine startup, logs and shutdown

Run all commands inside the server's `deploy` directory. Once the image is imported, start the service with:

```bash
docker compose -f docker-compose.yaml up -d
```

Check status:

```bash
docker compose -f docker-compose.yaml ps
```

Follow the last 100 log lines. Press `Ctrl+C` to leave the log view while keeping the service running:

```bash
docker compose -f docker-compose.yaml logs -f --tail 100 cli-proxy-api
```

Restart:

```bash
docker compose -f docker-compose.yaml restart cli-proxy-api
```

Stop while preserving data:

```bash
docker compose -f docker-compose.yaml stop cli-proxy-api
```

## If the page does not open

Run on the server:

```bash
docker compose -f docker-compose.yaml ps
docker compose -f docker-compose.yaml logs --tail 100 cli-proxy-api
curl --noproxy '*' --connect-timeout 5 --max-time 10 -sS -o /dev/null -w 'HTTP %{http_code}\n' http://127.0.0.1:8317/management.html
```

- If the service is not `Up`, check its startup logs.
- If the local connection fails or times out, check service startup, published ports and logs before attributing the failure to a public firewall.
- If the local request returns HTTP 404/503, check whether the management page is disabled or its assets failed to load, and inspect the logs.
- If the local request returns HTTP 200 but your computer cannot connect, check the server firewall and cloud security group for TCP `8317` from the intended sources. Compose maps `8317:8317`.
- If the page opens but login fails, use the management key rather than a user API key.

The bundled configuration enables remote management and listens on port `8317`. If editing it, retain an empty `host` or `0.0.0.0`, `port: 8317`, `remote-management.allow-remote: true` and a nonempty management key. Earlier isolated startup and management API checks passed. On 2026-11-18, a request from the documentation environment to the screenshot's public address timed out. The server-side cause is not established; public access has not passed validation.

The optional HTTPS ingress in `nginx/` is separate and is not started by the main service command above. If deploying a reverse proxy, verify its actual domain, certificates and routing rather than assuming the HTTP address is an available HTTPS entry point.

## Migration details

### v0.0.2 pending-reservation admission fix

Ordinary dispatched attempts without final usage retain their pending records
and original reserves. New requests can proceed when current-window settled
charges plus outstanding reserves leave sufficient quota. Reserves survive
window/week changes and restarts. Integrity errors, unknown reconciliation
reasons and journal failures still deny admission. Finalization releases a
reservation only when the attempt is durably undispatched. Verified settlement
reuses the original attempt/event identity; retries do not charge twice and
elapsed time never establishes zero usage.

Use `deploy-update-v0.0.3.tar.gz` and image `cli-proxy-api:v0.0.3`; retain server
configuration, plugins, authorizations, journals and history. The original
v0.0.1 archive remains available. See [update instructions](UPDATE_CN.md).
Admission still requires valid permissions, verified upstream status and enough
remaining capacity; an old inconsistent attempt may still need reconciliation.

`config.legacy.yaml` preserves the original configuration byte for byte. The active configuration preserves client IDs, keys, permissions and unrelated settings, but leaves managed policies/allocations unconfigured instead of inventing values or converting legacy units. Unconfigured managed admission is denied. Authentication, journal bytes and consistent SQLite history are retained. Three quota libraries match this image; their original files are in `legacy-plugins/`. No financial journals were reset or repriced.

Saving local allocations does not verify the upstream account or reconcile legacy financial responsibility. Managed calls stay paused until all required checks are satisfied. Do not delete journals to bypass migration checks. Preserve every runtime directory when deploying or updating. See [the detailed instructions](README_CN.md).
