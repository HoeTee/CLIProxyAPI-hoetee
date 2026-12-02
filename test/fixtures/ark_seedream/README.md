# Ark Seedream acceptance fixture

From the repository root, run the gateway, SQLite, rate, and operation checks.

```powershell
go test ./internal/api -run '^TestArkSeedreamGateway$' -count=1 -v
go test ./internal/providerrates ./internal/usagehistory ./sdk/cliproxy/auth -run 'Test(Ark|CompatibilityOperations)' -count=1 -v
```

For the browser acceptance, set `CHROME_BIN` to a Chromium-based browser executable if it is outside PATH. The fixture uses Node's built-in WebSocket and HTTP APIs and runs the repository's Python Usage Dashboard. Set `PYTHON_BIN` if Python is outside PATH.

```powershell
$env:ARK_BROWSER_VERIFY='1'
$env:CHROME_BIN=(Get-Command chrome).Source
go test ./internal/api -run '^TestArkSeedreamGateway$' -count=1 -v
Remove-Item Env:ARK_BROWSER_VERIFY
```

All servers bind to independent loopback ports. The fixture uses a temporary config and SQLite database, creates a browser profile and dashboard snapshot in the same temporary directory, and controls all Ark and rate responses. The browser verifies manual model save and readback, the independent catalog and generation states, and the single 60 AFP charge on the dashboard. The signed management requests use a fixture transport. Real Ark management authentication and image generation require live credentials and separate verification.
