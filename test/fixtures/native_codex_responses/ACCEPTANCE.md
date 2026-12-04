# Managed Codex acceptance baseline

The acceptance branch starts at `a6f8853261b9f82bfc07ad1433722be8000a2743`. It includes the existing Chat image repair and ADR 0022. The tests use Windows amd64 and Go 1.27.2. The isolated Compose configuration uses Docker Engine 29.10.1 and Compose 5.8.1.

## Controlled results

```powershell
Remove-Item Env:CPA_CODEX_RESPONSES_PROBE_AUTH -ErrorAction SilentlyContinue
go test ./internal/api ./internal/runtime/executor -run '^(TestManagedCodexCompatibility|TestManagedCodex(Chat|Responses)HTTPContract$|TestOfficialPlanVerifiedFlowSettlesCreditsAndDeniesNextAttempt$)' -count=1 -v
```

The command exits 1 on the common baseline. The existing Chat and Responses HTTP contracts and verified Plan settlement test pass. Both new route suites pass Chat JSON, Chat image SSE after a tool turn, native function and custom tool replay, and the pending-billing control. The successful fixture attempts record 1,000 input tokens, 400 cached input tokens, 100 output tokens, and one settlement of 0.056 Credits. The fixture emits two terminal frames to catch duplicate settlement or framing.

| Baseline failure | Candidate assertion |
| --- | --- |
| Explicit moderation, conversation, image compression, Responses SSE obfuscation, compaction, and nonempty cache options returned 200 on both routes. | Return HTTP 400 with `invalid_request_error` and the affected field. Make zero generation POSTs and add zero attempt records. |
| Chat inline PDF returned 400 without the content position on both routes. Native tool-output PDF was forwarded. | Identify the unverified media position for both requests and leave the generation count and journal unchanged. |
| Native tool-output image ID, malformed image URL, and rule-injected malformed image URL reached both upstreams. | Identify the media field under `input[i].output[j]` before generation or admission. |
| Explicit Plan output limits and log probabilities returned 200 for Chat and native Responses. | Reject those explicit options on Plan. Keep the accepted OAuth Chat mapping when OAuth is selected. |
| After a synthetic OAuth transport failure, the valid control switched to Plan and completed. The limit case also switched and returned 200 with two reservations. | Keep the first OAuth reservation. Reject the limit when Plan is selected, before another generation POST or another reservation. |

Rule-injected moderation and location already return field errors on both routes. The native file-search and message PDF controls also pass on the baseline. The accepted fixtures check that normalized rules run before egress and that client origin headers and copied origin values are absent. The existing native HTTP contract also checks structured search location and replay.

`go build -o <temporary binary> ./cmd/server` completed with exit 0. The candidate runner's `-PrepareOnly` mode exported the common baseline, seeded a fresh runtime, and passed `docker compose config --quiet`. Strict PDF parsing read one page and extracted the expected phrase.

## Client and upstream evidence

`opencode --version` returned PowerShell `CommandNotFoundException`. OpenCode image, PDF, and tool turns have no runtime evidence on this machine. The controlled HTTP tests validate the relevant request shapes. The existing Codex CLI fixture covers that client separately.

The production capability table remains outside the scope of this test branch. The synthetic PDF establishes the expected validation and gives a known phrase for separately authorized probes. There was no real PlanSession or monitored OAuth probe. Repeat the tests and build from the same merged SHA using the isolated candidate runner. [Candidate runner instructions](README.md#rerun-managed-codex-acceptance-from-a-candidate)
