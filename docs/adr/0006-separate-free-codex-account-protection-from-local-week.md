# 0006. Separate Free Codex account protection from the local accounting week

## Status

Accepted. Recorded 2026-11-30.

## Context

The Codex directory can publish models for a Free OAuth credential before the quota monitor sees an upstream seven-day window. Admission previously required that window even when the upstream account usage endpoint verified account permission without reporting a weekly reset.

## Decision

For a Free OAuth credential with no upstream seven-day window, require a fresh, valid account usage response for the same workspace. Honor explicit restrictions and apply the configured stop threshold to usage percentages when reported. Reject unknown permission, invalid evidence, and expired observations. A successful model catalog fetch cannot establish permission.

Use a separate recurring week for local Credits and user allocations. Keep the persisted phase if there is one, otherwise use the configured anchor or Monday at 00:00 Asia/Shanghai. A quota observation cannot change that phase. When the account reports a valid seven-day window, use the upstream cycle and retain existing usage on first attachment. Once a pool has adopted an upstream cycle, a response that omits the window cannot switch it back to local accounting.

Keep the OAuth plan label as reported by the credential. The quota path uses actual window evidence. Pricing continues to distinguish personal and Business rate profiles.
