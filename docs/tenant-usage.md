# Tenants and usage monitoring

A tenant groups named downstream clients. Each client belongs to one tenant and
keeps its stable client ID, existing API key, provider permissions and quota
allocation. Tenants do not introduce login accounts, tenant quota pools, routing
rules or a tenant permission boundary.

## Manage identities and allocations

Use **租户与用户** to create or rename a tenant, edit a client's display name,
tenant, note or provider permissions, enable or disable a client, and rotate its
key. A tenant ID is stable after creation. The built-in `default` tenant can be
renamed but cannot be created again or deleted. Clients without `tenant-id` use
this tenant for new requests; clients without a display name use their ID.

Use **额度与分配** to edit provider pool capacities and client allocations.
Identity forms only show quota summaries and links. A new client has no managed
allocation and cannot call the corresponding managed service until allocated.
Disabled clients retain their allocations and remain included in GLM and Codex
shared-capacity checks. Changing a name or tenant does not rotate a key, move
charges, reset usage or change a quota key.

Provider quota configuration remains in `plugins.configs` and client allocations
remain in `clients[].quotas`. Existing management API quota writes and advanced
YAML editing remain compatible. The daily plugin UI shows the three managed
quota plugins' policy fields as read-only and links to the allocation page;
other plugin configuration remains editable. An asynchronous advanced plugin
configuration response does not prove that a quota policy has applied.

## Requests need no tenant fields

Call the model API with the same API key and request body as before. The server
uses the authenticated, stable `client_id` to resolve a credential-free runtime
identity snapshot. A tenant value in a request header, body or query cannot
override this attribution.

Each logical request captures its tenant and user name when it starts. Updating
a client's membership applies to subsequent requests; an existing stream keeps
its original identity. A new logical Responses request on the same WebSocket
connection reads the latest identity snapshot. This only refreshes historical
attribution; it does not change the preexisting WebSocket authorization model or
promise per-message reauthentication of provider permissions.

Legacy anonymous `api-keys` entries have no named client identity. They keep
their existing behavior; migrate them to named clients if per-user reporting is
needed. No username is derived from a raw key.

## Query usage

In **用量历史**, select a provider, tenant and time range, then search users by
name or stable ID. User search covers the selected historical scope, including
clients no longer present in the current directory. Initial suggestions are
limited; searching can find users outside that first page. A compatible current
selection is retained when the scope changes, while an incompatible one is
cleared. A failed scope query does not silently clear the selection.

Current quota lists filter by current membership. Historical charts filter by
membership captured at request start. A client that moved between two tenants
can therefore have two historical groups in one range. Unique users and
tenant/user groups are different counts. Names are display labels, never
aggregation keys.

One provider chart uses a common scale across its tenant/user groups. Requests
are the default metric; Token totals use input plus output, with cached input
included once. Top groups and the remaining aggregate come from the full query,
not the currently displayed request page. “Other” is an aggregate, not a user.
Hovering, focusing or tapping an individual bar shows its full user name, tenant,
client ID and metric. The detail link preserves the chart's provider, tenant or
unknown-attribution filter, range and metric.

**当日** starts at midnight in Beijing time. Existing `24h` links still represent
a rolling 24-hour interval. Seven-day and 30-day presets remain rolling ranges;
longer and custom ranges remain available. Query intervals are start-inclusive,
end-exclusive, with a maximum range of 400 days. One applied query uses the same
fixed endpoints for suggestions, summaries, details and export.

Calls count logical request rows, including pending requests. Retries and Token
observations do not add calls. Imported Token-only history has unknown original
call counts. An observation under another provider can have Tokens and zero
calls (`usage_only`). Unknown Token fields remain null, explicitly reported zero
remains zero, and partial totals are labeled as known subtotals. Coverage reports
count observations and requests separately.

The export operation exports the **current page JSON** with its filters,
summary and identity information. It is not a full-history export.

## Historical identity, coverage and recovery

The usage SQLite database contains an independent `history_identity` table.
Starting a request writes identity without creating an extra counted request.
Completion, retries, billing projection replay and later membership edits cannot
replace the first snapshot. Conflicting identities are marked unknown/incomplete
rather than assigned to an arbitrary tenant.

Pre-feature history, imported usage, a missing identity snapshot, and requests
rebuilt only from the financial journal have **unknown historical attribution**.
Unknown attribution is separate from the default tenant and is never inferred
from current membership. If identity recording fails, the proxy request
continues, and coverage indicates the recording gap.

Back up the entire usage SQLite database, including identity data. On supported
systems it uses WAL with one writer connection and a separate read-only query
connection. A long management query therefore keeps its consistent snapshot
without making a new request wait for that query to finish. Each reader connection
enforces `query_only=1`; neither pool uses `immutable=1`. The SQLite driver is
pinned to v0.35.3, which includes the upstream Windows WAL concurrency fix.
Unsupported file-locking or shared-memory configurations retain DELETE mode and
log that management reads can delay recording.

For a cold backup, stop every server or other process using this database and
wait for database close to finish before copying the main `.sqlite` file. The
store closes the reader before the writer so the last connection can checkpoint
the WAL. Do not copy only the main file while the server is running: committed
identity or usage data can still be in its `-wal` sidecar. For an online backup,
use SQLite's consistent backup API or `VACUUM INTO` through a compatible SQLite
tool. Copying individual live database and sidecar files at different times does
not produce a consistent backup. Restore the complete backup to a closed database
path and reopen the server; keep a copy of the original backup until validation
finishes.

The quota journal remains authoritative for financial admission and charges, but it has no
tenant snapshot and cannot restore identity alone. Replaying it after losing the
usage database produces unknown attribution. Identity data follows the same
13-month retention cutoff as request history. Merely lacking a completed request
row does not expire an active request's identity.

Usage management APIs require the management credential and never return API
keys or their digests. Display names and historical labels are administrative
data and should be protected with the usage database backup.

## Runtime and UI boundaries

The management adapter preserves the bundled panel's pinned SHA and unique
markers. Real Astryx controls are built into local assets; serving the Go
application does not require Node or a CDN. Controls use an isolated React root
and scoped styles. Changes to the panel or Astryx version require checking
themes, popovers, keyboard behavior and cleanup again.

This implementation targets standalone/local mode. Home mode does not enable
the local usage database or local client-management model. Central tenant
configuration, request deduplication and usage aggregation require a separate
review of the CLIProxyAPIHome repository before claiming Home support.
