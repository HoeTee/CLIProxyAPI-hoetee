# Native Codex Responses fixture

Use a gateway image built from the checkout under test and a local usage-dashboard image. The fixture uses synthetic credentials, a dedicated TLS certificate, and a Docker network alias for `chatgpt.com`. The gateway follows its normal managed Codex HTTP path and loads its bundled quota plugin.

```powershell
docker build -t cliproxyapi:modify-codex-responses .
python test/fixtures/native_codex_responses/seed.py .tmp-codex-native
docker compose -p cpa-codex-native -f .tmp-codex-native/compose.yaml up -d
python test/fixtures/native_codex_responses/drive.py .tmp-codex-native
python test/fixtures/native_codex_responses/drive.py .tmp-codex-native --cli
docker compose -p cpa-codex-native -f .tmp-codex-native/compose.yaml down
```

`seed.py` requires Python and `cryptography`. Set `FIXTURE_IMAGE` and `FIXTURE_DASHBOARD_IMAGE` to select other local builds. Pair a new writable directory with a unique Compose project and set `FIXTURE_GATEWAY_PORT` and `FIXTURE_DASHBOARD_PORT` if their defaults of 18322 and 18324 are occupied. Pass the matching `--port` to the driver. Use a fresh directory for a repeated run so usage totals start at zero.

The HTTP driver uses `fixture-17` and also checks that the unallocated `fixture-48` cannot dispatch. The CLI driver uses `fixture-18` in a temporary Codex home and executes a read-only local MCP lookup. It then resumes the same Codex session. Both drivers use the public `business-gpt-6.2-sol` alias and inspect the captured requests to `POST /backend-api/codex/responses` on upstream model `gpt-6.2-sol`.

| Request | Input | Cached input | Output | Total | Credits |
| --- | ---: | ---: | ---: | ---: | ---: |
| Function call | 1000 | 100 | 20 | 1020 | 0.05025 |
| Search after function output | 1200 | 200 | 30 | 1230 | 0.058 |
| Search continuation | 1500 | 500 | 40 | 1540 | 0.06125 |
| Total | 3700 | 800 | 90 | 3790 | 0.16950 |

The fixture closes the first continuation connection without a response. The two captured continuation payloads must match, and the gateway must settle one charge for that request. An unresolved attempt may retain its reservation under the existing quota policy. The dashboard at `http://127.0.0.1:18324` reads usage from the same gateway. The driver checks the usage-history rows for the matching user and provider.

The Go gateway HTTP tests also verify Chat JSON and SSE, malformed input rejection, payload rule ordering, Alpha Search forwarding and headers, admission, and Credits settlement.

```powershell
go test ./internal/api -run '^TestManagedCodex(Chat|Responses)HTTPContract$|^TestCodexAlphaSearch' -count=1
go test ./internal/runtime/executor ./internal/runtime/executor/helps -run Plan -count=1
```

To run the separate Business capability probe, set `CPA_CODEX_RESPONSES_PROBE_AUTH` to a disposable local copy containing only `access_token` and `account_id`. Run the test with the existing authorized access token. It does not refresh tokens. It reports HTTP status, completed event types, and token totals.

```powershell
go test ./internal/api -run '^TestManagedCodexResponsesBusinessProbe$' -count=1 -v
```

## Rerun managed Codex acceptance from a candidate

Use the full commit ID that contains the feature changes and the acceptance tests. The runner exports that commit to a fresh directory. It runs both managed upstream paths through Go HTTP tests, builds the gateway from the export, then runs the existing native Responses HTTP driver against the container. Docker Compose, Python with `cryptography`, Go, and Git must be available.

```powershell
Remove-Item Env:CPA_CODEX_RESPONSES_PROBE_AUTH -ErrorAction SilentlyContinue
powershell -NoProfile -ExecutionPolicy Bypass -File test/fixtures/native_codex_responses/run_acceptance.ps1 -Candidate '<full candidate SHA>' -Port 19437
```

The runner prints the project name, runtime directory, loopback URL, and running image revision. It stages the relay from the runner checkout and builds the gateway and runs its tests from the candidate archive. The gateway and mock share an internal Docker network. Only the relay joins the ingress network and publishes the selected port on `127.0.0.1`. This allows a Windows Docker Desktop host to reach the fixture while the gateway stays on the internal network. The relay forwards bytes to the fixture gateway without parsing requests or logging payloads.

The runtime directory holds the synthetic configuration, upstream captures, and Credits ledger. The container log is next to the runtime directory. Use `-PrepareOnly` to check the archive, seed data, and Compose configuration before a build. Choose an unused loopback port for each run. Use `-KeepRunning` to leave a passing fixture available for a separate client run. The runner prints the command to stop that project.

The Go tests use a verified synthetic PlanSession and a synthetic monitored OAuth credential. Their transport blocks unexpected destinations. The tests check Chat JSON, Chat SSE, Responses SSE, credential reselection, tool replay, ADR 0012, and the append-only Credits journal. The Compose driver also checks function and web-search replay against a controlled OAuth upstream through the gateway binary and quota plugin.

`acceptance.pdf` contains one synthetic sentence whose value is `lilac orbit 739`. The HTTP tests expect field-specific rejection and zero reservations when the selected route, model, protocol, or media position has no evidence. For a separately authorized real probe, record the exact route, upstream model, request entry point, attachment position, returned phrase, and terminal billing outcome. A fixture rejection establishes the fail-closed behavior.

Record `opencode --version` before running OpenCode. Use a fresh OpenCode profile pointed at the loopback gateway and a synthetic-only project. Verify the actual request's image serialization, PDF serialization, and ordered tool replay in the fixture capture. Record the alias, endpoint, terminal outcome, and token totals. The Codex CLI driver measures the Codex CLI. It provides no OpenCode result. As of the branch run on 2026-12-04, `opencode --version` failed because the executable was unavailable on PATH.
