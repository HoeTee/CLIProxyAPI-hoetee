# 0021. Meter Ark voice at terminal results

## Status

Accepted. Recorded 2026-12-03.

## Context

Agent Plan Personal publishes one text-to-speech model and one streaming recognition model. The voice endpoints use the dedicated inference key in `X-Api-Key` on the voice service origin. TTS reports billable characters at completion. ASR reports the decoded audio duration in its recognition response. The image adapter's per-output rate is insufficient for both measures.

## Decision

Add one operation per model row in the Ark provider Workbench. Configure `doubao-seed-tts-2.0` with `speech`, and configure `doubao-seed-asr-2.0` with `transcription` or `realtime-audio`. Separate rows can publish separate ASR aliases. Apply the selected credential's model and operation checks, user provider grants, and plan allocation to all three public routes. Use the fixed voice origin for production and keep the configured Ark origin for vision and catalog calls. Loopback test connections can serve both protocols.

Buffer TTS chunks until the authenticated upstream reports completion and `usage.text_words`. Return the selected encoding, wrapping native PCM in one RIFF container for WAV. File transcription sends a validated 16 kHz mono PCM16 WAV through the single-stream recognition endpoint and returns the terminal transcript. The realtime route admits the session before upgrade, accepts PCM16 frames, and emits partial and terminal text. Send the last nonempty audio frame with the upstream end flag. Reconnecting starts a new execution with fresh authorization, an independent reservation, and a new upstream connection.

Read voice coefficients from the official personal AFP rules. Verify the model, divisor, unit, and source before publication. Capture the coefficient and version at dispatch. Allocate the reserve using the input character bound, validated WAV samples, or the client's maximum realtime duration. Settlement uses the reported `text_words` or `audio_info.duration` exclusively. Record the measured quantity in the billing snapshot independently of Tokens. Round up at the ledger's nine-decimal precision. Use the same verified account windows and atomic SQLite updates as Seedream. Release definite rejections and no-audio session disconnects. Retain unobserved outcomes as pending when the upstream may have received billable input. A terminal observation can settle only the reserved execution.

## Consequences

The provider's monthly user allocation and applicable upstream windows cover image and voice requests. Management probes call the configured operation using its saved inference credential and can consume upstream AFP directly. Public usage and the Usage Dashboard use the stable provider ID and captured user and tenant.

The first file contract accepts PCM16 mono WAV at 16 kHz up to 60 seconds, with JSON or text output. Realtime authentication uses the client's ordinary bearer key. Sessions terminate independently, including after client disconnect, and partial results carry no settled charge. This contract covers streaming transcription available to the Agent Plan voice model.

Gateway shutdown cancels and drains its realtime sessions before closing SQLite so each in-flight reservation gets its final known state.

## Evidence

- [Controlled gateway fixture](../../internal/api/ark_audio_e2e_test.go)
- [Personal voice model endpoints](https://console.volcengine.com/ark/region:cn-beijing/docs/agent-plan-personal-voice-model)
- [Personal AFP rate rules](https://console.volcengine.com/ark/region:cn-beijing/docs/agent-plan-personal-afp-credits-billing-rules)
- [HTTP synthesis responses](https://docs.volcengine.com/docs/doubao-voice/http-chunked-sse-unidirectional-streaming-v3)
- [WebSocket recognition framing](https://docs.volcengine.com/docs/doubao-voice/bidirectional-streaming-automatic-speech-recognition-websocket)
