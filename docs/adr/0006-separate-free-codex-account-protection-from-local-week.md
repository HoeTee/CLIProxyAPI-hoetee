# 0006. Separate Free Codex account protection from the local accounting week

## Status

Accepted. Recorded 2026-11-30.

## Context

The Codex directory can publish models for a Free OAuth credential before the quota monitor sees an upstream seven-day window. Admission previously required that window even when the upstream account usage endpoint verified account permission without reporting a weekly reset.

## Decision

For a Free OAuth credential with no upstream seven-day window, require a fresh, valid account usage response for the same workspace. Honor explicit upstream restrictions (`allowed: false`) and frontend-configured local budgets without enforcing an unexposed local `stop-used-percent` cutoff (accept legacy `stop-used-percent` values in existing configs for backward compatibility, do not populate a 90% default on new setup, and ignore it during admission and status evaluation). Reject unknown permission, invalid evidence, and expired observations. A successful model catalog fetch cannot establish permission.

Use a separate recurring week for local Credits and user allocations. Keep the persisted phase if there is one, otherwise use the configured anchor or Monday at 00:00 Asia/Shanghai. A quota observation cannot change that phase. When the account reports a valid seven-day window, use the upstream cycle and retain existing usage on first attachment. Once a pool has adopted an upstream cycle, a response that omits the window cannot switch it back to local accounting. When an adopted seven-day cycle expires and OpenAI reports a floating unactivated `0%`-used window (`weekly_reset ≈ observed_at + 7d`, i.e., `Resets in 7d 0h`) until the first Codex request activates it, confirm a `provisional` new cycle immediately to unblock admission without waiting for two identical `±5s` polls, keep the ledger quiet while idle, and anchor `Start`/`End` in place while preserving `Cycle.ID` once two consistent polls confirm OpenAI's fixed reset timestamp so early requests in the new cycle retain their charges.

Keep the OAuth plan label as reported by the credential. The quota path uses actual window evidence. Pricing continues to distinguish personal and Business rate profiles.
