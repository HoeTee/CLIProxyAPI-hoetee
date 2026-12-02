# DeepSeek cumulative CNY quota

DeepSeek uses a lifetime allowance per stable client ID. Configure `clients[].quotas.deepseek.limit-cny` as a decimal string with at most nine fractional digits. Missing or zero allowances deny access. There is no monthly or weekly reset and no shared weekly pool. The displayed local balance sums each client's nonnegative remaining allowance; upstream account balance remains independent.

The official 2026-11-16 rate catalog distinguishes Flash and V4 Pro, peak/off-peak prices, statutory holidays, cache-hit/cache-miss input, output, and billable `usage.server_tool_use` counts. Dispatch freezes the price and calendar version. Unknown models, contradictory buckets, missing required usage, or unverified tool coverage remain pending instead of becoming free.

The managed native Chat path preserves upstream JSON, extension fields, SSE events, and business errors. Only downstream authentication, upstream credentials, routing, and connection headers belong to the gateway. Unimplemented media and independent tool routes are not advertised as covered.

Accounting contract v2 persists each attempt's reservation before dispatch and atomically settles known cost with reservation release. Failed requests with known usage are charged; unresolved liability survives restart. Journal writes require one process. History is a rebuildable projection and deleting history does not erase cumulative liability.

Retain existing CNY costs and historical rates during migration; do not reprice them with the current catalog or initialize the new liability to zero. Build the nested Go module with `-buildmode=c-shared` for the target and use a compatible main binary. See [README_CN.md](README_CN.md) and `config.example.yaml` for configuration and build commands.