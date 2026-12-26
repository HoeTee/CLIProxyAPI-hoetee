package api

import (
	"os/exec"
	"testing"
)

func TestDashboardHistoryProviderRanking(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is unavailable for embedded JavaScript interaction checks")
	}
	const script = `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const ui = vm.createContext({
  consoleRegisterRows() {}, useConsoleLocale() {}, consoleText: key => key,
  y: {Fragment: Symbol(), createElement: (type, props, ...children) => ({type, props, children})}
});
for (const file of ["client_quota_panel.js", "provider_catalog.js", "usage_history_panel.js"]) {
  vm.runInContext(fs.readFileSync(file, "utf8"), ui, {filename: file});
}
function rankings(props) {
  const children = ui.HistoryProviderCharts(props).children.flat();
  assert.ok(!children.some(child => child?.props?.className === "console-empty"));
  return children.filter(child => child?.type === ui.HistoryUserRanking).map(child => child.props);
}
for (const [protocol, base] of [
  ["deepseek", "https://api.deepseek.com/v1"],
  ["glm-coding-plan", "https://open.bigmodel.cn/api/coding/paas/v4"]
]) {
  const runtime = [{id: "openai-compatible-team", name: "Team", protocol, credentials: [{}]}];
  const catalog = ui.buildProviderCatalog([{name: "Team", "base-url": base}], [], [], runtime);
  assert.equal(catalog[0].historyId, "openai-compatible-team");
  const client = {provider: "team", client_id: "alice", calls: 5, succeeded: 4, failed: 1};
  const data = {clients: [client], tenant_clients: [{...client, tenant_id: "ops", attribution: "captured"}]};
  const [traffic] = ui.dashboardHistoryProviders(data, runtime, []);
  assert.equal(traffic.id, "team");
  assert.equal(traffic.total, 5);
  const charts = rankings({state: {data}, catalog, dashboard: true});
  assert.equal(charts.length, 1);
  assert.equal(charts[0].provider.name, "Team");
  assert.equal(charts[0].provider.historyId, traffic.id);
  assert.equal(charts[0].rows.reduce((sum, row) => sum + ui.historyRankValue(row, "calls"), 0), traffic.total);
  assert.equal(catalog[0].historyId, "openai-compatible-team");
}

const pools = ["personal", "business"].map(name => ({id: "codex-pool-" + name, historyId: "codex-pool-" + name, name}));
const clients = pools.map(pool => ({provider: pool.id, client_id: "alice", calls: 1}));
const charts = rankings({state: {data: {clients}}, catalog: pools, dashboard: true});
assert.deepEqual(charts.map(chart => Array.from(chart.rows, row => row.provider)), pools.map(pool => [pool.id]));

// A pool-scoped summary can contain rows recorded under the protocol name.
const scoped = [{provider: "codex", client_id: "alice", calls: 3}];
const [chart] = rankings({state: {data: {tenant_clients: scoped}}, provider: pools[1]});
assert.equal(chart.provider, pools[1]);
assert.equal(chart.rows, scoped);
`
	if output, errRun := exec.Command(node, "-e", script).CombinedOutput(); errRun != nil {
		t.Fatalf("dashboard provider history: %v\n%s", errRun, output)
	}
}
