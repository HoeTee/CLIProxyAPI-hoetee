# Ark PAYG embeddings acceptance

The adapter commit is based on `30e903d3a38570e1611026f63f71b5249e4fac5c`. The adapter commit owns the embedding files. Apply the shared integration patch to run the complete gateway. On the combined branch, wire the same routes, operation validation, rate catalog, console, and quota changes once. The combined ADR index should include 0019.

```powershell
git apply --check test/fixtures/ark_embeddings/integration.patch
git apply test/fixtures/ark_embeddings/integration.patch
New-Item -ItemType Directory -Force .tmp-ark-embeddings | Out-Null
go build -o .tmp-ark-embeddings/test-output.exe ./cmd/server
go test ./internal/api -run '^TestArkEmbeddingsGateway$' -count=1 -v
go test ./internal/providerrates -run '^TestArkEmbeddingRatePublication$' -count=1 -v
```

Run these commands in the worktree root. If the branch already includes the shared integration, start at the build. Use this test entry point to run the browser and export the controlled evidence.

```powershell
New-Item -ItemType Directory -Force .tmp-ark-embeddings | Out-Null
$env:ARK_EMBEDDINGS_EVIDENCE_DIR=(Resolve-Path '.tmp-ark-embeddings').Path
$env:ARK_EMBEDDINGS_BROWSER='1'
$env:CHROME_BIN='C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe'
go test ./internal/api -run '^TestArkEmbeddingsGateway$' -count=1 -v
Remove-Item Env:ARK_EMBEDDINGS_BROWSER, Env:ARK_EMBEDDINGS_EVIDENCE_DIR, Env:CHROME_BIN
```

The fixture starts loopback listeners, disposable credential records, a small SQLite history database, a browser profile, and a usage dashboard. It simulates the official pricing document and uses a controlled Ark HTTP endpoint. It exercises connection and model saves, separate standard and plan credentials, alias visibility, provider permissions, quota admission, retry, and settled and pending CNY history.

To test the exact public document against the rate parser, fetch the official Markdown into the worktree's evidence directory and set `ARK_EMBEDDINGS_OFFICIAL_PRICE_FILE` to that file when running `TestArkEmbeddingRatePublication`. The test asserts the rates recorded for the integration. Actual upstream inference and billing reconciliation require a separately authorized standard Ark PAYG account.
