# 0002. Admit requests against unresolved reservations

## Status

Accepted. Recorded 2026-11-28.

## Context

An upstream request may finish without complete billable usage, for example when a streaming client disconnects. The outstanding reservation represents possible consumption. Blocking every later request for the client makes a healthy pool unusable, even when the journal can account for the reservation and capacity remains.

## Options considered

- Block the client on every pending attempt. This is conservative and simple. A single incomplete upstream response can stop unrelated requests indefinitely.
- Release the reserve when usage is missing or the window rolls over. This restores capacity quickly. The provider may still have charged for the attempt.
- Count the outstanding reserve and admit requests against the remaining capacity. This permits work while retaining the liability. It requires consistent classification and durable journal state.

## Decision

Keep the reservation for a dispatched attempt whose usage is incomplete and whose journal record is consistent. For a new request, sum settled usage in the applicable window, unresolved reservations and the proposed reservation. Check the resulting amount against the applicable client, pool and verified upstream limits. Make the check and reserve the new attempt under the same journal lock.

Carry unresolved reservations across window boundaries. Release attempts that never left the gateway and settle dispatched attempts when verified usage is available. Reuse the original attempt and event identity so replay or duplicate settlement cannot post the charge twice. Accounting integrity failures and failed journal writes still block affected admission.

## Consequences

A client can continue making requests while enough verified capacity remains. Missing usage can tie up capacity across resets until the attempt is resolved. The journal must retain enough evidence to distinguish incomplete usage from corrupt or conflicting accounting.

## Implementation evidence

- [Admission, attempt state and settlement](../../sdk/quotameter/journal.go)
- [Capacity, rollover, integrity and settlement regression tests](../../sdk/quotameter/pending_admission_test.go)
- [HTTP disconnect regression test](../../internal/api/pending_quota_regression_test.go)
