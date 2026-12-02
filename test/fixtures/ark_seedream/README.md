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

All servers bind to independent loopback ports. The fixture uses a temporary config and SQLite database and controls all Ark and rate responses. The browser edits the Seedream alias, saves exact AFP allocations, and calls the public image route with the saved alias. It checks catalog rejection, successful generation, and manual refresh failure with a retained quota snapshot. The gateway and dashboard check a single 60 AFP charge. Set `ARK_EVIDENCE_DIR` to an existing absolute directory to keep browser screenshots.

The signed management requests use a fixture transport. Live Ark image inference and quota reads require separate credentials and verification.
