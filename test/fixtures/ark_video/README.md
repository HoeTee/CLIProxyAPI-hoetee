# Replay Ark video acceptance

Start on the `ark/video` branch. The integration patch registers shared config, routing, schema, management, and billing hooks. On the combined branch, wire those hooks once with the other Ark adapters. Leave existing xAI video routes in place.

```powershell
git apply --check test/fixtures/ark_video/integration.patch
git apply test/fixtures/ark_video/integration.patch
go test ./internal/api -run '^(TestArkVideoGateway|TestArkSeedreamGateway)$' -count=1 -v -timeout 2m
go test ./internal/providerrates ./internal/usagehistory ./internal/config -run 'Test(Ark|CompatibilityOperations)' -count=1
go test ./sdk/api/handlers/openai ./internal/runtime/executor ./sdk/cliproxy/auth -run 'Test(.*XAIVideo|.*Videos|CompatibilityOperations)' -count=1 -timeout 2m
New-Item -ItemType Directory -Force .tmp-ark-video | Out-Null
go build -o .tmp-ark-video/test-output.exe ./cmd/server
```

The fixture opens an isolated loopback gateway and upstream. It uses separate SQLite, auth, and rate directories and controlled inference, rate, and signed quota responses. It closes the gateway and reopens the same database during the run. The fixture's upstream barriers force overlapping create and terminal reads. Its report checks the public API, management history, and usage board. It does not use port 8317 or a production credential.

To run the optional browser test, configure a Chromium executable and use a disposable profile via the fixture.

```powershell
$env:ARK_VIDEO_BROWSER_VERIFY='1'
$env:CHROME_BIN='C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe'
$env:ARK_EVIDENCE_DIR=(Resolve-Path .tmp-ark-video).Path
go test ./internal/api -run '^TestArkVideoGateway$' -count=1 -v -timeout 3m
Remove-Item Env:ARK_VIDEO_BROWSER_VERIFY
```

For an authorized live run, bind the dedicated Personal Plan inference key and the same account's read-only quota credential references to an isolated gateway. Verify its supported models and rate rows, refresh quota, and start with an explicitly allocated client. Submit a short video, read its terminal completion tokens and resolution, and compare the charge with the account's AFP usage. Exercise DELETE only on tasks created for the test.
