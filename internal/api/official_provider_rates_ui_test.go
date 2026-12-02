package api

import (
	"os/exec"
	"testing"
)

func TestOfficialProviderRateCardUsesSetupAndShowsRetainedVersion(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is unavailable for embedded JavaScript checks")
	}
	const script = `
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
let state = [], next = 0;
const requests = [];
const context = vm.createContext({
  consoleRegisterRows(){}, consoleText:key=>key, historyStamp:value=>value, requests,
  PanelSection:'section',
  y:{createElement:(type,props,...children)=>({type,props:props??{},children}),
     useState(initial){const index=next++; return [state[index]??initial,value=>state[index]=value];}},
  op:{async post(path,body){requests.push({path,body}); return {synced:false};}}
});
vm.runInContext(fs.readFileSync('client_quota_panel.js','utf8'),context);
let refreshCount=0;
context.fixture = {
  provider:{id:'codex-pool-business'}, disabled:false,
  rates:{profile:'codex-business',can_sync:true,missing_rates:['gpt-missing-rate-fixture'],
         snapshot:{version:'verified-rate-fixture',updated_at:'2026-11-27T12:00:00Z',source:'https://help.openai.com/'}},
  refresh(){refreshCount++;}
};
function render(){next=0; return vm.runInContext('OfficialProviderRatesCard(fixture)',context);}
function walk(node){return node && typeof node === 'object' ? [node,...(node.children??[]).flat(Infinity).flatMap(walk)] : [];}
(async()=>{
  await render().props.action.props.onClick();
  assert.equal(requests.length,1);
  assert.equal(requests[0].path,'/provider-quota-policies/codex-pool-business/setup');
  assert.equal(JSON.stringify(requests[0].body),'{"operation":"sync-official-rates"}');
  assert.equal(refreshCount,1);
  const nodes=walk(render());
  for(const text of ['rates.syncFailed','verified-rate-fixture','rates.pending','gpt-missing-rate-fixture']) {
    assert.ok(nodes.some(node=>node.children.includes(text)),text);
  }
})().catch(error=>{console.error(error);process.exitCode=1;});`

	if out, err := exec.Command(node, "-e", script).CombinedOutput(); err != nil {
		t.Fatalf("official rate card behavior: %v\n%s", err, out)
	}
}
