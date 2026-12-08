# Plan 002: Complete Volcengine Ark Agent Plan 5-Modality Adaptation and Console Fixes

> **Executor instructions**: Follow this plan step by step. Run every
> verification command and confirm the expected result before moving to the
> next step. If anything in the "STOP conditions" section occurs, stop and
> report — do not improvise. Do NOT push or open a PR. Keep comments in
> English only; keep user-visible UI strings in bilingual English/Chinese
> matching `arkText(en, zh)`.
>
> **Drift check (run first)**:
> `git diff --stat b85c4b6cb..HEAD -- internal/arkplan internal/providerrates internal/config/model_operations.go internal/runtime/executor internal/api DESIGN.md docs/adr`
> If any in-scope file changed since this plan was written, compare the
> "Current state" excerpts against the live code before proceeding; on a
> mismatch, treat it as a STOP condition.

## Status

- **Priority**: P1
- **Effort**: L
- **Risk**: MED
- **Depends on**: none
- **Category**: bug
- **Domains**: bugs, security, test, structure, lean
- **Planned at**: commit `b85c4b6cb`, 2026-12-07

## Why this matters

Volcengine Ark Personal Agent Plan (`https://console.volcengine.com/ark/region:cn-beijing/subscription/agent-plan`) provides a unified AFP subscription across 4 personal tiers (`Small`, `Medium`, `Large`, `Max`) covering all 5 modalities (Text Chat, Image, Embeddings, Video, Audio), and its console exposes an inference API Key while upstream quota APIs (`GetPersonalPlan`, `GetAFPUsage`) require separate Volcengine IAM AK/SK. Today CLIProxyAPI blocks real Agent Plan users at every step:

1. No Text/Chat entry point or AFP chat execution exists under Volcengine Ark; Embeddings are forced onto PAYG CNY only; Image only accepts `doubao-seedream-5.0-flash`; and compatible connections disappear under empty category tabs (Video/Audio).
2. `internal/arkplan/plan.go` hardcodes `Tier == "Large"`, marking valid `Small`, `Medium`, and `Max` subscriptions as `inactive`.
3. Creating a connection from the console leaves management AK/SK empty while defaulting `unknown-quota` to `deny`, and `providerrates.Store` has no built-in verified bootstrap rates for Ark — causing immediate 503 (`ark_quota_unknown` / `ark_rate_unavailable`) on every call and making upstream quota refresh fail with no UI to configure AK/SK or `unknown-quota`.
4. The console UI shows a confusing `"测试凭据: #1"` dropdown even for single-key connections (and inside Add/Edit model forms), misleads users with `GET /models` catalog 401s on Agent Plan keys, and renders the model ID twice per row under `"全部模型"` when no custom alias is set.

Landing this plan makes an API-key-only Agent Plan connection work end-to-end across all 5 modalities with accurate AFP metering, optional IAM AK/SK upstream quota sync, and a clean workbench UI, while preserving PAYG CNY embeddings and all existing non-Ark providers.

## Current state

### Key files and roles
- `internal/arkplan/plan.go` — `Settings`, `Observation`, `Runtime`, `QuotaStatus`, `Admit`, `AdmitQuoted`. Currently checks `o.Tier == "Large"` (lines 100, 177) and `credentials(s)` only reads `os.Getenv(s.AccessKeyEnv)` / `os.Getenv(s.SecretKeyEnv)` (lines 137-140).
- `internal/arkplan/video_quota.go` — `visualQuotaReservation` (lines 35-67). Currently defaults empty `s.UnknownQuota` to `"deny"` (line 56: `if s.UnknownQuota != "allow"`) even when no management AK/SK is configured.
- `internal/arkplan/refresh.go` — `nextRefresh` (line 42) checks `o.Tier != "Large"`.
- `internal/arkplan/image.go` — `PrepareImage` (line 12) rejects any model `!= arkplan.Model` (`doubao-seedream-5.0-flash`).
- `internal/arkplan/embeddings.go` & `internal/arkplan/embeddings_billing.go` — `EmbeddingModel = "doubao-embedding-vision-251215"`; `Observe` (line 240) requires `upstream.Model == EmbeddingModel`; `AdmitEmbedding` only handles PAYG CNY.
- `internal/providerrates/store.go`, `ark.go`, `ark_embeddings.go`, `ark_video.go`, `ark_audio.go` — `Open()` leaves `s.rates` empty for Ark (no bootstrap fallback). `ArkRateAt`, `ArkEmbeddingRateAt`, `ArkVideoRateAt`, `ArkAudioRateAt` return `(zero, false)` before a live sync succeeds.
- `internal/config/model_operations.go` — `validateOperations()` (lines 110-170) rejects `chat` and `embeddings` on `ark-agent-plan`, allows only `doubao-seedream-5.0-flash` for image, and allows only `doubao-embedding-vision-251215` on `ark-payg`.
- `internal/runtime/executor/openai_compat_executor.go` — `Execute` (lines 113-139) and `ExecuteStream` (lines 379-390) reject chat and streaming on `entry.ArkPlan != nil`.
- `internal/runtime/executor/openai_compat_ark.go` — `executeArkImage` handles `ark-agent-plan` image generation.
- `internal/runtime/executor/openai_compat_ark_embeddings.go` — `executeArkEmbedding` rejects `entry.Protocol != arkplan.EmbeddingProtocol`.
- `internal/api/server.go` — lines 233-243 wire `s.arkRuntime` callbacks (`RateAt`, `EmbeddingRateAt`, `VideoRateAt`, `AudioRateAt`).
- `internal/api/handlers/management/ark_upstream.go`, `ark_embeddings.go`, `config_lists.go`, `config_auth_index.go` — management endpoints for Ark status, probes, connection create/patch, and config serialization.
- `internal/api/ark_upstream_panel.js`, `ark_embeddings_panel.js`, `ark_video_panel.js`, `ark_audio_panel.js`, `client_quota_panel.go` — Volcengine Ark workbench UI embedded into `management.html`.

### Current code excerpts (verified at `b85c4b6cb`)

`internal/arkplan/plan.go:99-102`:
```go
func (o Observation) identityVerified(at time.Time, ttl time.Duration) bool {
	return o.Tier == "Large" && o.PlanStatus == "Running" && at.Before(o.PlanEndsAt) &&
		!o.CollectedAt.IsZero() && at.Before(o.CollectedAt.Add(ttl))
}
```

`internal/arkplan/video_quota.go:50-65`:
```go
	for _, item := range []struct {
		name   string
		window *Window
	}{{"daily", o.Daily}, {"monthly", o.Monthly}} {
		w := item.window
		if !verified || !w.valid(at) {
			if s.UnknownQuota != "allow" {
				return Reservation{}, false, unavailable("ark_quota_unknown", "Ark daily or monthly AFP quota is missing or stale")
			}
			continue
		}
```

`internal/api/ark_upstream_panel.js:86-93`:
```js
const arkOperations = [{
  id: "image-generation", family: "image", label: () => arkText("Image generation", "图片生成"),
  familyLabel: () => arkText("Image", "图片"), model: arkModel,
  Probe: ArkImageProbe,
}, ...arkEmbeddingOperations, arkVideoOperation, ...arkAudioOperations];
```

`internal/api/ark_upstream_panel.js:206-210`:
```js
          return create("li", {key: index, className: "ark-model-row", "data-ark-model": alias},
            create("div", {className: "ark-model-identity"},
              create("strong", null, alias),
              create("code", {title: arkText("Upstream model ID", "上游模型 ID")}, model.name)),
```

`internal/api/ark_upstream_panel.js:368-369`:
```js
      !remove && reused && create(ArkModelProbe, {key: reused.id + ":" + operation.id, resource: reused, operation,
        disabled: mutating, onDiscovered: value => setModel("name", value)})),
```

`internal/api/ark_upstream_panel.js:435-443`:
```js
  return create("section", {className: "console-form", "data-ark-model-probe": true},
    create("label", {className: "console-field"}, arkText("Test credential", "测试凭据"),
      create("select", {className: "input", value: keyIndex ?? "", disabled: blocked, onChange: event => {
        setSelectedSlot(Number(event.target.value)); setResults({});
      }}, slots.map(index => create("option", {key: index, value: index}, "#" + (index + 1))))),
```

### Repo conventions & design constraints
- Follow `AGENTS.md`: run `gofmt -w .`, never use `log.Fatal`/`log.Fatalf`, no timeouts after upstream connection is established, no `time.Sleep` in tests, comments in English only, verify compile with `go build -o test-output ./cmd/server && rm test-output`.
- Do NOT modify `internal/translator/` (standalone changes are prohibited by `AGENTS.md`).
- Never leak secrets (API keys, IAM AK/SK) in HTTP status/error responses, logs, or management GET payloads for `ark-plan.secret-key`.
- Preserve `static/management.html` untouched (its SHA-256 is pinned in `internal/managementasset`); all console UI changes go into the embedded JS files and patch hooks in `internal/api/client_quota_panel.go`.
- Update `DESIGN.md`, add ADR `docs/adr/0024-adapt-ark-agent-plan-full-modalities.md`, and index it in `docs/adr/README.md`.

### Feature throughput checks
- **Blocking first steps**: Step 1 (`internal/arkplan` domain types, tiers, optional AK/SK, chat/image/embedding AFP helpers) and Step 2 (`internal/providerrates` bootstrap rates + chat/image/embedding rate lookup) must compile and pass unit tests before Steps 3-5.
- **Independent workstreams**: None required to fan out — Steps 1-6 are tightly coupled across config/executor/management/UI and cleanly owned by one sequential execution run.
- **Shared mutable state**: `h.cfg` / `h.runtimeConfig` under `h.mu` in `internal/api/handlers/management`, `providerrates.Store` under `s.mu`, and SQLite `history_ark` / `history_billing` transactions in `internal/usagehistory`. Preserve existing lock and transaction boundaries; never modify `internal/usagehistory` schema.
- **Smallest safe decomposition**: Six verifiable steps (domain → rates → config & management API → executor → workbench UI → e2e tests & docs), each ending in a targeted `go test` gate.

## Commands you will need

| Purpose | Command | Expected on success |
| --- | --- | --- |
| Format | `gofmt -w .` | exit 0 |
| Ark domain & config tests | `go test -v ./internal/arkplan ./internal/config -count=1` | exit 0, PASS |
| Provider rates tests | `go test -v ./internal/providerrates -count=1` | exit 0, PASS |
| Executor tests | `go test -v ./internal/runtime/executor -run 'Test.*(Ark|Compat)' -count=1` | exit 0, PASS |
| API & Ark E2E tests | `go test -v ./internal/api -run 'Test.*Ark' -count=1` | exit 0, PASS |
| Management & panel tests | `go test -v ./internal/api/handlers/management -count=1` | exit 0, PASS |
| Full test suite | `go test ./...` | exit 0, all packages PASS |
| Compile check | `go build -o test-output ./cmd/server && rm test-output` | exit 0 |

## Scope

**In scope** (the only files to create or modify):
- `internal/arkplan/plan.go`
- `internal/arkplan/video_quota.go`
- `internal/arkplan/refresh.go`
- `internal/arkplan/management.go`
- `internal/arkplan/image.go`
- `internal/arkplan/embeddings.go`
- `internal/arkplan/embeddings_billing.go`
- `internal/arkplan/chat.go` (create)
- `internal/arkplan/arkplan_test.go` (create)
- `internal/providerrates/ark_bootstrap.go` (create)
- `internal/providerrates/ark.go`
- `internal/providerrates/ark_embeddings.go`
- `internal/providerrates/ark_video.go`
- `internal/providerrates/ark_audio.go`
- `internal/providerrates/store.go`
- `internal/providerrates/ark_test.go`
- `internal/config/model_operations.go`
- `internal/config/model_operations_test.go` (create or update if exists)
- `internal/runtime/executor/openai_compat_executor.go`
- `internal/runtime/executor/openai_compat_ark.go`
- `internal/runtime/executor/openai_compat_ark_chat.go` (create)
- `internal/runtime/executor/openai_compat_ark_embeddings.go`
- `internal/api/server.go`
- `internal/api/handlers/management/ark_upstream.go`
- `internal/api/handlers/management/ark_embeddings.go`
- `internal/api/handlers/management/config_lists.go`
- `internal/api/handlers/management/config_auth_index.go`
- `internal/api/ark_upstream_panel.js`
- `internal/api/ark_embeddings_panel.js`
- `internal/api/ark_video_panel.js`
- `internal/api/ark_audio_panel.js`
- `internal/api/client_quota_panel.go`
- `internal/api/ark_seedream_e2e_test.go`
- `internal/api/ark_embeddings_e2e_test.go`
- `internal/api/ark_audio_e2e_test.go`
- `internal/api/server_ark_video_test.go`
- `internal/api/server_ark_workbench_test.go`
- `internal/api/server_ark_quota_refresh_test.go`
- `internal/api/ark_chat_e2e_test.go` (create)
- `DESIGN.md`
- `docs/adr/0024-adapt-ark-agent-plan-full-modalities.md` (create)
- `docs/adr/README.md`
- `docs/ark-adapter-development.md`
- `plans/002-volcengine-ark-agent-plan-adaptation.md` (update Run record / Verification evidence only)
- `plans/README.md`

**Out of scope** (do NOT touch):
- `static/management.html` (pinned SHA-256 bundle)
- `internal/translator/**`
- `internal/usagehistory/**` (existing `ReserveArk`/`FinishArk` transaction contract is already sufficient and must not change schema)
- Non-Ark providers (Codex, GLM, DeepSeek, Claude, Gemini, xAI)
- `config.yaml`, `deploy/**`, `.env`

## Git workflow

- Work in the current checked-out workspace on `main` (do not create remote pushes or PRs; do not touch untracked user files like `deploy/`, `proposal.md`, `*-proposal_CN.md`).
- Do NOT commit unless instructed — leave clean, formatted, verified changes ready for coordinator review.

## Steps

### Step 1: Extend `internal/arkplan` domain model (all tiers, optional direct AK/SK, 5 modalities)

1. In `internal/arkplan/plan.go`:
   - Add `IsPersonalPlanTier(tier string) bool` returning `true` for `"Small"`, `"Medium"`, `"Large"`, `"Max"`.
   - Update `Observation.identityVerified` (line 100) and `Runtime.QuotaStatus` (line 177) to use `IsPersonalPlanTier(o.Tier)` instead of `o.Tier == "Large"`.
   - In `Settings`:
     - Add direct IAM fields:
       ```go
       AccessKey string `yaml:"access-key,omitempty" json:"-"`
       SecretKey string `yaml:"secret-key,omitempty" json:"-"`
       ```
     - In `Settings.Validate()`: validate that if either `AccessKey` or `SecretKey` is non-empty, both must be non-empty (trimmed). Keep existing `AccessKeyEnv` / `SecretKeyEnv` validation intact.
     - Add `func (s Settings) HasManagementCredentials() bool` returning `(strings.TrimSpace(s.AccessKey) != "" && strings.TrimSpace(s.SecretKey) != "") || (strings.TrimSpace(s.AccessKeyEnv) != "" && strings.TrimSpace(s.SecretKeyEnv) != "")`.
     - Add `func (s Settings) EffectiveUnknownQuota() string`: if `s.UnknownQuota != ""` return `s.UnknownQuota`; if `!s.HasManagementCredentials()` return `"allow"`; otherwise return `"deny"`.
   - Update `credentials(s Settings)` to prefer trimmed `s.AccessKey` / `s.SecretKey` when both are non-empty, otherwise fall back to `os.Getenv(s.AccessKeyEnv)` / `os.Getenv(s.SecretKeyEnv)`.
   - Add `ChatRateAt func(string, time.Time) (ChatRate, bool)` and `ImageRateAt func(string, time.Time) (Rate, bool)` fields to `Runtime` (keeping existing `RateAt` intact for backward compatibility: `Admit` checks `ImageRateAt(model, dispatchAt)` first if non-nil, falling back to `RateAt(dispatchAt)` for `Model`).
   - Add `AdmitImage(ctx context.Context, s Settings, model string, b quotameter.AttemptSnapshot) (Reservation, error)` using `ImageRateAt` (or `RateAt` when `model == Model`). Have `Admit` delegate to `AdmitImage(ctx, s, Model, b)`.
   - In `AdmitQuoted`: set `b.Reason = "ark_plan_unverified"` ONLY when `!verified && s.HasManagementCredentials()`. When `!s.HasManagementCredentials()` and `EffectiveUnknownQuota() == "allow"`, the connection is operating in local-allocation-only mode so terminal settlement writes `"settled"` instead of permanently sticking in `"pending"`.

2. In `internal/arkplan/refresh.go`:
   - Line 42: replace `o.Tier != "Large"` with `!IsPersonalPlanTier(o.Tier)`.

3. In `internal/arkplan/video_quota.go`:
   - Line 43: update error message to `"Ark management did not verify an active personal Agent Plan"`.
   - Line 56: replace `if s.UnknownQuota != "allow"` with `if s.EffectiveUnknownQuota() != "allow"`.
   - In `VideoReservation`: set `b.Reason = "ark_plan_unverified"` only when `!verified && s.HasManagementCredentials()`.

4. In `internal/arkplan/chat.go` (create):
   - Define `ChatOperation = "chat"`.
   - Define `ChatRate`:
     ```go
     type ChatRate struct {
         Model        string            `json:"model"`
         Input        quotameter.Amount `json:"input_afp_per_10k"`
         Output       quotameter.Amount `json:"output_afp_per_10k"`
         Version      string            `json:"version"`
         Source       string            `json:"source"`
         ValidFrom    time.Time         `json:"valid_from"`
         ValidUntil   time.Time         `json:"valid_until"`
     }
     ```
   - Implement `func (r ChatRate) Charge(inputTokens, outputTokens int64) (quotameter.Amount, bool)` using `math/big` with divisor `10_000` and ceiling rounding at 1 nano-AFP (`(input*r.Input + output*r.Output + 9999) / 10000`), returning `(0, false)` on negative tokens or non-positive rates.
   - Define `SupportsChatModel(model string) bool` and `ChatModels() []string` covering the official Agent Plan personal text models:
     `doubao-seed-2.1-pro`, `doubao-seed-evolving`, `doubao-seed-2.1-lite`, `doubao-seed-2.0-mini`, `deepseek-v4.1-flash`, `deepseek-v4.1-flash-economy`, `deepseek-v4-flash`, `deepseek-v4-pro`, `glm-5.3`, `glm-5.3-flash`, `glm-5.4`, `kimi-k3.1-pro`, `kimi-k2.8-preview`, `kimi-k3`.

5. In `internal/arkplan/image.go`:
   - Add `SupportsImageModel(model string) bool` supporting `doubao-seedream-5.0-flash`, `doubao-seedream-5.0-pro`, `doubao-seedream-5.5` (keep `Model = "doubao-seedream-5.0-flash"` as default).
   - Update `PrepareImage(raw []byte, model string)` line 12 to check `!SupportsImageModel(model)` instead of `model != Model`.

6. In `internal/arkplan/embeddings.go` & `internal/arkplan/embeddings_billing.go`:
   - Add `PlanEmbeddingModel = "doubao-embedding-vision"` and `SupportsEmbeddingModel(protocol, model string) bool`:
     - For `EmbeddingProtocol` (`ark-payg`): accepts `doubao-embedding-vision-251215` (and `doubao-embedding-vision`).
     - For `Protocol` (`ark-agent-plan`): accepts `doubao-embedding-vision` and `doubao-embedding-vision-251215`.
   - Update `EmbeddingRequest.Upstream(index int)` to take an explicit `upstreamModel string` (or add `UpstreamForModel(upstreamModel string, index int)` keeping `Upstream(index)` calling `UpstreamForModel(EmbeddingModel, index)`), and update `CallEmbedding` / `CallEmbeddingModel` so Agent Plan calls send the configured upstream model ID (`doubao-embedding-vision` or `doubao-embedding-vision-251215`)!
   - Update `EmbeddingRequest.Observe` line 240 so `upstream.Model` is accepted if `upstream.Model == EmbeddingModel || upstream.Model == PlanEmbeddingModel || strings.HasPrefix(upstream.Model, PlanEmbeddingModel+"-")` (covers versioned echo like `doubao-embedding-vision-251215`).
   - Add `PlanEmbeddingCharge(rate ChatRate, tokens EmbeddingTokens) (quotameter.Amount, bool)` using `rate.Charge(tokens.Total(), 0)` (AFP = `total_input_tokens * 0.5 / 10,000`).

7. Create `internal/arkplan/arkplan_test.go` testing:
   - `IsPersonalPlanTier` (`Small`, `Medium`, `Large`, `Max` true; `""`, `Enterprise`, `Unknown` false).
   - `Settings.EffectiveUnknownQuota()` (no AK/SK + empty -> `"allow"`; with AK/SK + empty -> `"deny"`; explicit `"deny"` without AK/SK -> `"deny"`; explicit `"allow"` with AK/SK -> `"allow"`).
   - `Settings.Validate()` with direct `AccessKey`/`SecretKey` (both set passes; only one set fails).
   - `ChatRate.Charge` exact ceiling math (`10000` input at `2.5` -> `2.5`; `1` input at `0.25` -> `0.000025`).
   - `SupportsImageModel`, `SupportsChatModel`, `SupportsEmbeddingModel`, and `EmbeddingRequest.Observe` accepting `doubao-embedding-vision` and `doubao-embedding-vision-251215`.

**Verify**: `go test -v ./internal/arkplan -count=1` → exits 0, all new tests PASS.

---

### Step 2: Add built-in verified bootstrap Ark rates and multi-model rate lookup in `internal/providerrates`

1. Create `internal/providerrates/ark_bootstrap.go`:
   - Define `const arkBootstrapVersion = "bootstrap-2026-12-02"` and verified built-in rate tables matching the 2026-12-02 official Volcengine Ark documentation:
     - **Chat & Plan Embedding AFP per 10,000 tokens** (`bootstrapArkChatRates()`):
       - `doubao-seed-2.1-pro`: `2.5` / `2.5`
       - `doubao-seed-evolving`: `2.5` / `2.5`
       - `doubao-seed-2.1-lite`: `0.5` / `0.5`
       - `doubao-seed-2.0-mini`: `0.25` / `0.25`
       - `deepseek-v4.1-flash`: `0.75` / `0.75`
       - `deepseek-v4.1-flash-economy`: `1` / `1`
       - `deepseek-v4-flash`: `0.5` / `0.5`
       - `deepseek-v4-pro`: `5.5` / `5.5`
       - `glm-5.3`: `4.5` / `4.5`
       - `glm-5.3-flash`: `0.5` / `0.5`
       - `glm-5.4`: `3.6` / `3.6`
       - `kimi-k3.1-pro`: `3.5` / `3.5`
       - `kimi-k2.8-preview`: `4.8` / `4.8`
       - `kimi-k3`: `10` / `10`
       - `doubao-embedding-vision`: `0.5` / `0.5`
       - `doubao-embedding-vision-251215`: `0.5` / `0.5`
     - **Image AFP per output image** (`bootstrapArkImageRates()`):
       - `doubao-seedream-5.0-flash`: `60`
       - `doubao-seedream-5.0-pro`: `150`
       - `doubao-seedream-5.5`: `65`
     - **Video AFP coefficients** (`bootstrapArkVideoRates()`):
       - `doubao-seedance-2.5`: `480p`/`720p` (`210`/`350`), `1080p` (`230`/`385`)
       - `doubao-seedance-2.5-flash`: `480p`/`720p` (`140`/`230`)
       - `doubao-seedance-2.0`: `480p`/`720p` (`140`/`230`), `1080p` (`155`/`255`), `4k` (`80`/`130`)
       - `doubao-seedance-2.0-fast`: `480p`/`720p` (`110`/`185`)
       - `doubao-seedance-2.0-mini`: `480p`/`720p` (`70`/`115`)
     - **Audio AFP coefficients** (`bootstrapArkAudioRates()`):
       - `doubao-seed-tts-2.0`: `1350` (per 10,000 chars)
       - `doubao-seed-asr-2.0`: `450` (per hour)
     - **PAYG Embedding CNY per million tokens** (`bootstrapArkEmbeddingRate()`):
       - `doubao-embedding-vision-251215`: text `0.7`, image `1.8`
   - Bootstrap entries use `Source: officialURLs[...]` and `Version: arkBootstrapVersion`, with dynamic validity window (`ValidFrom: at.Add(-time.Hour)`, `ValidUntil: at.Add(arkVerificationTTL)`) so they are immediately usable on fresh/offline startups.

2. Update `internal/providerrates/ark.go`, `ark_embeddings.go`, `ark_video.go`, `ark_audio.go`:
   - **Rule for live vs bootstrap fallback**:
     - If `s.rates[arkplan.Protocol]` has a synced record (`r := s.rates[arkplan.Protocol].Ark; r != nil`), **strictly enforce** its `[ValidFrom, ValidUntil)` (do NOT fall back to bootstrap after a synced record expires — this preserves `TestArkRatePublication` expiry semantics!).
     - ONLY when no synced record exists for that modality (`r == nil` / `len(...) == 0`), fall back to the verified built-in bootstrap rate!
   - Add `Store.ArkImageRateAt(model string, at time.Time) (arkplan.Rate, bool)`:
     - For `arkplan.Model` (`doubao-seedream-5.0-flash`), uses `s.ArkRateAt(at)`.
     - For other supported image models (`doubao-seedream-5.0-pro`, `doubao-seedream-5.5`), returns the synced image rate if parsed from the doc or the bootstrap image rate (when not expired by a synced catalog).
   - Add `Store.ArkChatRateAt(model string, at time.Time) (arkplan.ChatRate, bool)`:
     - Returns synced chat rate if available, else bootstrap chat rate for supported Agent Plan chat & embedding models (`doubao-seed-*`, `deepseek-*`, `glm-*`, `kimi-*`, `doubao-embedding-vision*`).
   - Update `internal/api/server.go` (lines 237-242) to wire:
     ```go
     s.arkRuntime.ImageRateAt = s.officialRateStore.ArkImageRateAt
     s.arkRuntime.ChatRateAt = s.officialRateStore.ArkChatRateAt
     ```
   - Add unit tests in `internal/providerrates/ark_test.go` verifying:
     - Fresh `Store` without `Sync` serves bootstrap rates for Chat, Image, Video, Audio, and PAYG Embedding.
     - After a successful `Sync`, live synced rates override bootstrap and expiry at `ValidUntil` still returns `false`.

**Verify**: `go test -v ./internal/providerrates -count=1` → exits 0, all tests PASS.

---

### Step 3: Update config validation & management API for 5 modalities and optional AK/SK

1. In `internal/config/model_operations.go`:
   - In `validateOperations()` for `p.Protocol == arkplan.EmbeddingProtocol` (`ark-payg`):
     - Use `arkplan.SupportsEmbeddingModel(arkplan.EmbeddingProtocol, model.Name)` instead of `model.Name != arkplan.EmbeddingModel`.
   - In `validateOperations()` for `p.Protocol == arkplan.Protocol` (`ark-agent-plan`):
     - Allow all 5 modalities with one operation per row:
       - `chat` when `arkplan.SupportsChatModel(model.Name)`
       - `image-generation` when `arkplan.SupportsImageModel(model.Name)`
       - `embeddings` / `multimodal-embeddings` when `arkplan.SupportsEmbeddingModel(arkplan.Protocol, model.Name)`
       - `video-generation` when `arkplan.SupportsVideoModel(model.Name)`
       - `speech` / `transcription` / `realtime-audio` when `arkplan.SupportsAudioModel(model.Name, string(op))`
     - Reject unsupported combinations with a clear error naming the model and operation.
     - Also reject duplicate `(publicModelName, operation)` pairs within the same Ark provider entry so duplicate model rows cannot be saved.

2. In `internal/api/handlers/management/config_auth_index.go` & `config_lists.go` & `ark_upstream.go`:
   - Preserve `ArkPlan.AccessKey` and `ArkPlan.SecretKey` safely:
     - In `openAICompatibilityWithAuthIndex` (`config_auth_index.go`): add boolean `ArkManagementKeySaved bool` (`json:"ark-management-key-saved,omitempty"`) set when `entry.ArkPlan != nil && entry.ArkPlan.HasManagementCredentials()`, plus `ArkAccessKeyPreview string` (`json:"ark-access-key-preview,omitempty"`) showing only masked AK (e.g. last 4 chars or env var name — never raw AK/SK!).
     - In `PostOpenAICompat` / `PatchOpenAICompat` (`config_lists.go`): accept optional write-only management credential patch fields on `ark-plan` (e.g., `ark-plan-patch` or via `ark-plan` JSON wrapper struct with `access-key`, `secret-key`, `clear-management-keys`, `access-key-env`, `secret-key-env`, `unknown-quota`, `snapshot-ttl-seconds`). When `PatchOpenAICompat` patches `ark-plan` fields, **merge** into the existing `entry.ArkPlan` (preserving `AccountID`, `Allocations`, and existing `AccessKey`/`SecretKey` unless explicitly replaced or cleared!).
     - In `preserveArkAllocations` (`ark_upstream.go`): preserve existing `old.ArkPlan.AccessKey` and `old.ArkPlan.SecretKey` if `entry.ArkPlan` came from a JSON round-trip where `json:"-"` omitted them! (Critical: prevents `PUT /openai-compatibility` or routine patches from wiping saved IAM AK/SK.)
   - In `arkStatus` (`internal/api/handlers/management/ark_upstream.go`):
     - Return `unknown_quota: entry.ArkPlan.EffectiveUnknownQuota()`, `management_credentials_configured: entry.ArkPlan.HasManagementCredentials()`.
     - Include `chat_rates` (map of configured chat/embedding models to their `ChatRate`) and `image_rates` (map of configured image models to their `Rate`) so the workbench can display exact rate readiness per model!
   - In `PostArkUpstreamOperation` (`ark_upstream.go`):
     - Support `case string(config.OperationChat): h.probeArkChat(c, cfg, entry)`: sends a minimal non-streaming `POST <baseURL>/chat/completions` (`model`, `messages: [{"role":"user","content":prompt}]`, `max_tokens: 32`, `stream: false`), returns `{state, status, reply, usage}`.
     - Update `probeArkEmbedding` (`ark_embeddings.go`) so it accepts BOTH `ark-payg` AND `ark-agent-plan` connections (sending the configured upstream model ID and validating with `arkplan.SupportsEmbeddingModel(entry.Protocol, request.Model)`).
     - Update `probeArkUpstream` (`ark_upstream.go`) for `image-generation` to support all `arkplan.SupportsImageModel` models.

3. Add/update config validation unit tests in `internal/config/model_operations_test.go` covering all 5 modalities on `ark-agent-plan`, PAYG embeddings, duplicate `(publicModel, operation)` rejection, and invalid model/op rejection.

**Verify**: `go test -v ./internal/config ./internal/api/handlers/management -count=1` → exits 0, PASS.

---

### Step 4: Implement Ark Agent Plan Chat (sync + stream), expanded Image, and Agent Plan Embeddings in Executor

1. Create `internal/runtime/executor/openai_compat_ark_chat.go`:
   - Implement `executeArkChat(ctx, auth, req, opts, entry)` (non-streaming) and `executeArkChatStream(ctx, auth, req, opts, entry)` (streaming SSE):
     - Validate `entry != nil && !entry.Disabled && entry.ArkPlan != nil && entry.Protocol == arkplan.Protocol`, credential eligibility, and that `entry.Models` allows `config.OperationChat` for the resolved upstream model (`thinking.ParseSuffix(req.Model).ModelName`).
     - Resolve `ChatRate` via `runtime.ChatRateAt(model, at)`; if unavailable, return `503 ark_rate_unavailable`.
     - Admit via `runtime.AdmitQuoted(ctx, *entry.ArkPlan, billing, quote)`:
       - Estimate conservative reservation amount from `max_tokens` / `max_completion_tokens` (capped reasonably, with a safe floor like `0.01 AFP` when unspecified so zero-allocation clients are still blocked by `ReserveArk`!).
       - Note: `ReserveArk` checks `MonthlyAllocation` and verified upstream daily/monthly windows atomically in SQLite.
     - Build the outbound OpenAI Chat Completions request reusing `helps.TranslateRequestPairWithAPIKeyModelCompatibility`, `helps.ApplyRequestThinking`, `helps.NormalizeOpenAIMaxTokens`, and for streaming ensure `stream_options.include_usage = true` so Ark emits final usage tokens in the SSE stream.
     - Send `POST <baseURL>/chat/completions` with `Authorization: Bearer <key>` (`request.GetBody = nil`, no redirects, no post-connect timeout per `AGENTS.md`).
     - On definite upstream HTTP 4xx/5xx error: `FinishArk` with `State: "released"`, return appropriate `GatewayError` (`ark_upstream_auth`, `ark_upstream_quota`, `ark_upstream_error`).
     - On 200 success (non-streaming or terminal SSE chunk):
       - Parse `prompt_tokens` and `completion_tokens` via `helps.ParseOpenAIUsage`.
       - Compute exact AFP via `rate.Charge(promptTokens, completionTokens)`.
       - Populate `billing.Usage.Input`, `billing.Usage.Output`, `billing.Usage.Complete = true`, `billing.Charged = charge`, `billing.Reserved = 0`, `billing.State = "settled"` (or `"pending"` only if usage tokens were missing or `billing.Reason == "ark_plan_unverified"`).
       - Call `runtime.Ledger.FinishArk(context.WithoutCancel(ctx), billing)` and `reporter.Publish(ctx, usageDetail)`.
       - Translate response back to `opts.SourceFormat` using the same translator path as standard `openai_compat_executor.go`.

2. Update `internal/runtime/executor/openai_compat_executor.go`:
   - In `Execute` (lines 131-136): when `entry != nil && entry.ArkPlan != nil`:
     - If `openAICompatImageEndpointPath(opts) == openAICompatImagesGenerationsPath` and `!opts.Stream` → `executeArkImage`.
     - If `openAICompatImageEndpointPath(opts) == ""` (Chat operation) → `executeArkChat`.
     - Otherwise → `arkOperationError()`.
   - In `ExecuteStream` (lines 383-387): when `entry != nil && entry.ArkPlan != nil`:
     - If `!arkplan.IsEmbeddingOperation(opts.SourceFormat.String()) && openAICompatImageEndpointPath(opts) == ""` → `executeArkChatStream`.
     - Otherwise → `arkOperationError()`.

3. Update `internal/runtime/executor/openai_compat_ark.go`:
   - In `executeArkImage`: call `runtime.AdmitImage(ctx, *entry.ArkPlan, model, b)` instead of `runtime.Admit(ctx, *entry.ArkPlan, b)` so `doubao-seedream-5.0-pro` and `doubao-seedream-5.5` use their own verified per-image AFP rates.

4. Update `internal/runtime/executor/openai_compat_ark_embeddings.go`:
   - Support BOTH `entry.Protocol == arkplan.EmbeddingProtocol` (`ark-payg`, CNY) AND `entry.Protocol == arkplan.Protocol` (`ark-agent-plan`, AFP)!
   - For `ark-agent-plan`:
     - Validate `entry.ArkPlan != nil`, `arkplan.SupportsEmbeddingModel(arkplan.Protocol, req.Model)`, and valid `/api/plan/v3` base URL.
     - Quote and admit via `runtime.AdmitQuoted(...)` using `runtime.ChatRateAt(req.Model, at)` (`0.5` AFP / 10k tokens).
     - Call `arkplan.CallEmbeddingModel(ctx, client, baseURL, key, req.Model, request, index)` and settle exact AFP (`rate.Charge(tokens.Total(), 0)`) in `FinishArk`.
   - Keep `ark-payg` CNY path completely unchanged in behavior.

**Verify**: `go test -v ./internal/runtime/executor -count=1` → exits 0, PASS.

---

### Step 5: Fix all Volcengine Ark Management Console UI issues

1. In `internal/api/ark_upstream_panel.js`, `ark_embeddings_panel.js`, `ark_video_panel.js`, `ark_audio_panel.js`, `client_quota_panel.go`:
   - **Add Text/Chat category (Issue #4)**:
     - Add `chat` operation as the **first** category in `arkOperations`:
       - `id: "chat"`, `family: "chat"`, `label: () => arkText("Text chat", "文本对话")`, `familyLabel: () => arkText("Text", "文本")`, `model: "doubao-seed-2.1-pro"`, `models: [...]` (all 14 official Agent Plan text models), `Probe: ArkChatProbe`.
     - Add `ArkChatProbe` component: text input ("测试提示词" / "Test prompt") + button "测试对话（消耗 AFP）" + displays returned reply snippet & token usage.
     - Add `arkChatRateText(rate)` displaying `输入 X / 输出 Y AFP / 万 Token`.
   - **Fix Video / Audio / Embeddings configuration (Issue #1)**:
     - Allow `arkEmbeddingOperations` (`embeddings`, `multimodal-embeddings`) to work with **both** `ark-agent-plan` (default: `套餐（AFP）`, model `doubao-embedding-vision`) and `ark-payg` (`按量（CNY）`, model `doubao-embedding-vision-251215`)! Add a billing mode selector (or connection picker showing both Agent Plan and PAYG connections, defaulting to an existing Agent Plan connection if one exists!) when adding an embedding model.
     - Add model `<datalist>` suggestions (`operation.models`) to the `原始模型` input so users can pick any official Text, Image (`doubao-seedream-5.0-flash`, `5.0-pro`, `5.5`), Embedding (`doubao-embedding-vision`, `251215`), Video (`doubao-seedance-2.0*`, `2.5*`), or Audio (`doubao-seed-tts-2.0`, `doubao-seed-asr-2.0`) model directly without memorizing exact strings!
     - In `ArkResourceList`: when a specific category filter (`family !== ""`) is active, keep connections visible whenever `arkOperationsFor(entry.protocol).some(op => op.family === family)` AND `matchesConnection` (even if `entry.arkModels` already has models in *other* categories!). When `models.length === 0` for that filter, display a helpful empty message inside that connection card: `"该连接尚未配置此类模型，点击右上角 + 添加。"` (`"No models in this category on this connection yet. Click + to add one."`).
   - **Fix duplicate display in 「全部模型」 (Issue #3)**:
     - In `ArkConnectionResources` (lines 206-210): render `<code>{model.name}</code>` **only when `alias !== model.name`**!
       ```js
       create("div", {className: "ark-model-identity"},
         create("strong", null, alias),
         alias !== model.name && create("code", {title: arkText("Upstream model ID", "上游模型 ID")}, model.name)),
       ```
     - In `ArkUpstreamEditor.submit`: check whether another row in `models` (excluding `modelIndex` when editing) already has the same `(publicAlias, operation.id)` and display a clear inline validation error instead of saving a duplicate row.
   - **Fix 「测试凭据」 confusion (Issue #2)**:
     - Remove the embedded `ArkModelProbe` from `ArkUpstreamEditor` (lines 368-369) so Add/Edit model forms stay focused on configuration only.
     - In `ArkModelProbe` (used only in the dedicated 「测试」 sheet):
       - Collect masked key labels from `entry.apiKeyEntries` (`arkProbeKeySlots` -> `{index, label: "API Key #" + (index + 1) + suffix}` where suffix is masked last 4 chars).
       - Render the `测试凭据` `<select>` **only when `slots.length > 1`**; when `slots.length === 1`, silently use `slots[0]` with no confusing `#1` dropdown!
       - Put the actual model inference test (`operation.Probe`) **first** in the Test sheet.
       - For `ark-agent-plan`, move `查询目录` (`GET /models`) into an optional secondary note/collapsible area (or clearly note "Agent Plan 推理 Key 通常不开放 /models 目录接口，目录 401 不代表模型不可用") and do NOT mark `鉴权` as `鉴权失败` purely because `/models` returned 401 when inference hasn't failed!
   - **Add optional IAM AK/SK & unknown-quota settings (Issue #5)**:
     - In `internal/api/client_quota_panel.go` line 131: also pass `arkManagementKeySaved: isArkProtocol(e.protocol) && !!e['ark-management-key-saved']` and `arkAccessKeyPreview: e['ark-access-key-preview']` into the normalized resource object.
     - In `ArkUpstreamEditor` (connection create & edit mode when `protocol === arkProtocol`):
       - Add a collapsible `<details className="console-form">` titled `"上游额度查询设置（可选）"` / `"Upstream quota settings (optional)"`:
         - Explanatory help text: `"仅填写推理 API Key 即可正常调用所有模型（按本地月度 AFP 分配限额）。如需在「额度与分配」同步火山方舟上游 AFP 额度，请在火山引擎控制台「访问控制 IAM → 密钥管理」创建只读 AK/SK 后填入此处。"`
         - Inputs for `Access Key (AK)` and `Secret Key (SK)` (masked when `arkManagementKeySaved` is true, with a Replace / Clear toggle) + optional advanced env var inputs (`access-key-env`, `secret-key-env`).
         - Select for `上游额度未知或过期时策略` (`unknown-quota`): `"allow"` (`"放行，按本地分配限额"`) and `"deny"` (`"阻止调用"`), defaulting to `"allow"` when no AK/SK is configured.
       - Include any edited `ark-plan` fields in `arkConnectionPatch` / create payload.
     - In `ArkQuotaPage`:
       - When `!payg && data && !data.management_credentials_configured`: show a clear neutral `PanelNote` explaining that IAM AK/SK is not configured (local monthly AFP allocations are active and calls work normally; configure read-only IAM AK/SK in「API 上游配置 → 火山方舟 Ark → 编辑连接」to enable live upstream quota refresh), and disable the 「刷新额度」 button with a tooltip instead of letting users hit `Ark management AK/SK are unavailable`.

**Verify**: `go test -v ./internal/api -run 'Test.*Panel|Test.*ArkWorkbench|Test.*Management' -count=1` → exits 0, PASS.

---

### Step 6: Update & expand E2E tests, docs, `DESIGN.md`, and ADR 0024

1. Create `internal/api/ark_chat_e2e_test.go`:
   - Test an **API-key-only** (NO management AK/SK!) `ark-agent-plan` connection with:
     - Text chat (`doubao-seed-2.1-pro`) — both non-streaming JSON and streaming SSE (`POST /v1/chat/completions`), verifying exact AFP settlement (`(input*2.5 + output*2.5)/10000`) and SQLite usage history!
     - Image (`doubao-seedream-5.0-flash` and `doubao-seedream-5.0-pro`) — verifying it works immediately out of the box with bootstrap rates and without AK/SK!
     - Agent Plan Embeddings (`doubao-embedding-vision` on `/v1/embeddings` and `/v1/embeddings/multimodal`) — verifying AFP settlement (`tokens * 0.5 / 10000`)!
     - Management probe `POST /v0/management/ark-upstreams/:provider/chat`.
     - Direct IAM AK/SK saved via `PATCH /openai-compatibility` (verifying secret is NOT echoed back in `GET /openai-compatibility`, `ark-management-key-saved` is `true`, and `POST /refresh-quota` succeeds for `Small`, `Medium`, `Large`, and `Max` tiers!).
2. Update existing Ark E2E tests (`ark_seedream_e2e_test.go`, `ark_embeddings_e2e_test.go`, `ark_audio_e2e_test.go`, `server_ark_video_test.go`, `server_ark_quota_refresh_test.go`, `server_ark_workbench_test.go`):
   - Where tests previously expected `503 ark_rate_unavailable` on a fresh store before `sync-official-rates`, update them to verify bootstrap availability AND keep an explicit test case for `ark_rate_unavailable` (e.g. via an expired/missing custom rate callback) so `ark_rate_unavailable` remains tested!
   - Add tier coverage (`Small`, `Medium`, `Large`, `Max`) in `server_ark_quota_refresh_test.go`.
   - Verify in `server_ark_workbench_test.go` that saving direct IAM AK/SK preserves existing allocations/credentials, masks secrets on GET, and rejects duplicate `(alias, operation)` rows.
3. Update documentation:
   - Create `docs/adr/0024-adapt-ark-agent-plan-full-modalities.md` documenting:
     - Supporting all 4 personal Agent Plan tiers (`Small`, `Medium`, `Large`, `Max`).
     - Supporting all 5 modalities under `ark-agent-plan` (adding Text Chat and Agent Plan AFP Embeddings alongside Image, Video, Audio, while retaining PAYG CNY Embeddings).
     - Built-in verified bootstrap Ark rates (superseded on live sync, preserving strict expiry of synced snapshots).
     - Optional IAM AK/SK configuration (direct or env var) with local-allocation-only default (`allow`) when management credentials are omitted so API-key-only Agent Plan connections work out of the box.
     - Workbench UI cleanup (hiding single-slot credential selector, separating test probe from edit form, deduplicating identical alias/upstream model ID display, showing compatible connections across category tabs).
   - Add ADR 0024 to `docs/adr/README.md`.
   - Update affected bullets in `DESIGN.md` (linking ADR 0024) and `docs/ark-adapter-development.md`.
4. Run full formatting, test suite, and build verification:
   - `gofmt -w .`
   - `go test ./...`
   - `go build -o test-output ./cmd/server && rm test-output`

**Verify**: All three commands exit 0 with zero failures.

## Test plan

- **Unit tests**:
  - `internal/arkplan/arkplan_test.go`: tiers, `EffectiveUnknownQuota`, direct AK/SK validation & precedence, `ChatRate.Charge`, `SupportsImageModel`/`SupportsChatModel`/`SupportsEmbeddingModel`, `EmbeddingRequest.Observe`.
  - `internal/providerrates/ark_test.go`: bootstrap rates for all 5 modalities + live sync override + strict expiry after sync.
  - `internal/config/model_operations_test.go`: 5-modality validation on `ark-agent-plan`, PAYG embeddings, duplicate `(publicModel, operation)` rejection.
- **E2E tests**:
  - `internal/api/ark_chat_e2e_test.go`: API-key-only Agent Plan Chat (JSON + SSE), expanded Image, Agent Plan Embeddings (AFP), chat management probe, direct IAM AK/SK save/mask/refresh across `Small/Medium/Large/Max`.
  - Updated existing suites: `ark_seedream_e2e_test.go`, `ark_embeddings_e2e_test.go`, `ark_audio_e2e_test.go`, `server_ark_video_test.go`, `server_ark_workbench_test.go`, `server_ark_quota_refresh_test.go`.
- **Verification**: `go test ./...` → all packages pass; `go build -o test-output ./cmd/server && rm test-output` → exit 0.

## Done criteria

Machine-checkable. ALL must hold:

- [x] `gofmt -l` on all Plan 002 Go files (32 files) produces no output (note: wholesale `gofmt -w .` skipped on Windows due to `core.autocrlf=true` touching unrelated files)
- [x] All affected packages pass (`internal/arkplan`, `internal/providerrates`, `internal/config`, `internal/api/handlers/management`, `internal/runtime/executor`, `internal/api` Ark/Panel/Management/Quota/Branding); full `go test ./...` passes everywhere except one pre-existing baseline failure (`sdk/cliproxy TestManagementSetupAppliesPoolSavedDuringPriorReload`, reproduced 3/3 at `b85c4b6cb`)
- [x] `go build -o test-output ./cmd/server && rm test-output` exits 0
- [x] `internal/api/client_quota_panel.go` patches still match `static/management.html` (verified by panel rendering tests)
- [x] No raw `SecretKey` is echoed by `GET /v0/management/openai-compatibility` or `GET /v0/management/ark-upstreams/:provider`
- [x] `DESIGN.md`, `docs/adr/0024-adapt-ark-agent-plan-full-modalities.md`, `docs/adr/README.md`, and `docs/ark-adapter-development.md` are updated
- [x] `plans/README.md` status row updated

## STOP conditions

Stop and report back (do not improvise) if:

- Any "Current state" excerpt does not match the live file at `b85c4b6cb`.
- A fix appears to require modifying `static/management.html`, `internal/translator/`, or `internal/usagehistory/` schema.
- Any verification step fails twice after a reasonable fix attempt.
- A pre-existing non-Ark test breaks due to an unintended side effect outside scope.

## Maintenance notes

- When Volcengine updates official Agent Plan AFP coefficients or adds new models, update both `internal/providerrates/ark_bootstrap.go` and the model whitelists in `internal/arkplan/` (or extend live markdown table parsing in `internal/providerrates/ark.go` to parse text/image rows dynamically).
- Keep `json:"-"` on `arkplan.Settings.AccessKey` and `SecretKey` and preserve them inside `preserveArkAllocations` so legacy JSON writes never drop or leak IAM credentials.
- Reviewers should check `executeArkChatStream` SSE usage extraction and ensure `FinishArk` is called exactly once even on client disconnect or malformed upstream stream.

## Run record

- **Mode**: change
- **Engagement**: confirm — user explicitly confirmed Shipwright flow with Neon planning and OpenCode `glm-5.4` execution
- **Agreed brief**: Fully adapt Volcengine Ark Personal Agent Plan across all 5 modalities (Text, Image, Embeddings, Video, Audio) and all 4 personal tiers (`Small`/`Medium`/`Large`/`Max`), unify AFP billing with built-in verified bootstrap rates, make IAM AK/SK optional so API-key-only connections work out of the box, retain PAYG CNY embeddings, and fix workbench UX issues (Video/Audio discoverability, duplicate model display in All Models, confusing single-key Test Credential selector). Out of scope: `static/management.html`, `internal/translator/`, SQLite schema changes, pushing/PR. Done when `gofmt`, `go test ./...`, compile check, and doc/ADR updates all pass.
- **Assumptions**: Direct OpenCode execution uses `custom/glm-5.4` (switched from `zhipuai-coding-plan/glm-5.4` after auth failure; verified via smoke test and Phase 1/2/review-fix runs); reversible.
- **Authorization**: Local workspace edits, test execution, and build verification authorized by user; no push, PR, or deployment.
- **Effective requirements**: Original 5 Volcengine issues + Agent Plan (`console.volcengine.com/ark/region:cn-beijing/subscription/agent-plan`) + full 5-modality AFP adaptation + API-key-only usability + Neon plans / OpenCode `glm-5.4` executes.
- **Baseline**: `b85c4b6cb5529a6439f61f6518e8a4f20d65e124` (`b85c4b6cb`)
- **Candidate**: `main` (working tree, uncommitted; HEAD remains `b85c4b6cb` after Phase 1, Phase 2, and Review Fix)
- **Scope**: See Scope section above.
- **Pre-PR iterations**: 1 (Neon review caught P1 SSE `[DONE]` early-return skipping `streamUsage.Publish` / `EnsurePublished` in `internal/runtime/executor/openai_compat_ark_chat.go`; fixed and red/green regression-tested by OpenCode `custom/glm-5.4`)
- **AI reviews since PR**: 0 / 3
- **Verification evidence**: Final independent verification by Neon after Review Fix: `gofmt -l` on all 32 modified/created Go files → empty (`GOFMT_OK`); `go test ./internal/arkplan ./internal/providerrates ./internal/config ./internal/api/handlers/management ./internal/runtime/executor -count=1` → all PASS (`0.889s`, `1.481s`, `2.220s`, `79.894s`, `14.957s`); `go test ./internal/api -run 'Test.*(Ark|Panel|Management|Quota|Branding)' -count=1` → PASS (`23.232s`, including `TestArkChatGateway` asserting both JSON and SSE token usage + AFP settlement, `TestArkWorkbenchPanelScripts`, `TestArkQuotaRefreshAcceptsEveryPersonalTier`, and all updated Ark fixtures); `go build -o test-output ./cmd/server` (removed after check) → exit 0. Earlier full `go test ./...` passed every package except pre-existing `sdk/cliproxy TestManagementSetupAppliesPoolSavedDuringPriorReload` (reproduced unchanged at `b85c4b6cb`). Environment tested: local Windows loopback `httptest` fixtures + Node 24 embedded-script checks; no live Volcengine credentials tested; out-of-scope opt-in browser fixtures under `test/fixtures/ark_workbench/*.cjs` not run (still reflect pre-Plan-002 single-slot dropdown and 4-category picker).
- **Open decisions**: none
- **Human verdict**: pending

## Evidence appendix

- **Branch**: `main`
- **SHA**: `b85c4b6cb` (baseline; candidate diff to be recorded after OpenCode `glm-5.4` execution)
