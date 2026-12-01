package api

import (
	"os/exec"
	"testing"
)

func TestQuotaCardsPreserveProviderUnitsAndSharedRows(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is unavailable for quota presentation checks")
	}
	fixture := `
const assert = require('node:assert/strict');
const fs = require('node:fs'), vm = require('node:vm');
const context = vm.createContext({Intl, URLSearchParams, BigInt, Date,
  consoleRegisterRows(){}, consoleText:(key,params)=>params?.amount ? key+" "+params.amount : key, consoleNumber:value=>String(value),
  consoleLocale:()=> 'en-US', useConsoleLocale(){}, historyStamp:value=>value||'unavailable',
  y:{createElement:(type,props,...children)=>({type,props:{...props,children}})}, Yi:'link'});
vm.runInContext(fs.readFileSync('client_quota_panel.js','utf8'), context);
const render = vm.runInContext('ManagedQuotaSummary', context);
function expand(value) {
  if (Array.isArray(value)) return value.flatMap(expand);
  if (!value || typeof value !== 'object') return value;
  if (typeof value.type === 'function') return expand(value.type(value.props));
  return {...value, props:{...value.props, children:expand(value.props.children)}};
}
function nodes(value, predicate) {
  if (Array.isArray(value)) return value.flatMap(item=>nodes(item,predicate));
  if (!value || typeof value !== 'object') return [];
  return [...(predicate(value)?[value]:[]), ...nodes(value.props?.children,predicate)];
}
function text(value) {
  if (Array.isArray(value)) return value.map(text).join('');
  return value && typeof value === 'object' ? text(value.props?.children) : value == null ? '' : String(value);
}
const order = ['provider','connection','status','upstream','limit','allocated','used','pending','period','reset','updated','source'];
const specs = [
  {id:'codex-personal',kind:'codex',unit:'Credits',field:'weekly-credits',limit:'200',upstream:{weekly_used_percent:'25',observed_at:'2026-11-24T06:00:00Z'},upstreamText:'75%',period:'quota.card.weekly'},
  {id:'glm-coding-plan',unit:'points',field:'five-hour-points',limit:'28000',upstream:{five_hour_capacity:'28000',observed_at:'2026-11-24T06:00:00Z'},upstreamText:'28,000 points',period:'quota.card.rolling5h'},
  {id:'deepseek',unit:'CNY',field:'limit-cny',limit:'100',upstream:{remaining:'42.5',observed_at:'2026-11-24T06:00:00Z'},upstreamText:'42.5 CNY',period:'quota.lifetime_usage'}
];
for (const spec of specs) {
  const provider = {...spec,fields:[[spec.field,spec.field,'Period']]};
  const state = {active:true,policy:{[spec.field]:spec.limit},upstream:spec.upstream,
    clients:[{policy:{[spec.field]:spec.limit}}],summary:{[spec.field]:{used:'0',pending:'2',reset_at:'2026-12-01T00:00:00Z'}}};
  const root = expand(render({provider,state}));
  const rows = nodes(root,node=>Boolean(node.props?.['data-quota-row']));
  assert.deepEqual(rows.map(row=>row.props['data-quota-row']),order,spec.id+' field order');
  const values = Object.fromEntries(rows.map(row=>[row.props['data-quota-row'],text(row)]));
  assert.ok(values.upstream.includes(spec.upstreamText), spec.id+': '+values.upstream);
  assert.ok(values.used.includes('0 '+spec.unit), 'zero usage must remain zero');
  assert.ok(values.pending.includes('2 '+spec.unit),'pending reservations are hidden');
  assert.ok(values.provider.includes(spec.id),'provider identity missing');
  assert.ok(values.period.includes(spec.period),spec.id+' cycle');
  if (spec.id==='deepseek') assert.ok(values.reset.includes('quota.card.noReset'),'lifetime has no weekly reset');
  const stale = expand(render({provider,state:{...state,active:false,assessment:{upstream_verified:false}}}));
  const staleRows = nodes(stale,node=>Boolean(node.props?.['data-quota-row']));
  const staleValues = Object.fromEntries(staleRows.map(row=>[row.props['data-quota-row'],text(row)]));
  assert.ok(staleValues.status.includes('quota.card.pending'),'stale upstream allowed does not imply active');
  assert.ok(staleValues.upstream.includes('quota.not_provided'),'stale upstream amount is not current capacity');
  const missing = expand(render({provider,state:{policy:{},clients:[],summary:{},upstream:{}}}));
  const missingRows = nodes(missing,node=>Boolean(node.props?.['data-quota-row']));
  const missingValues = Object.fromEntries(missingRows.map(row=>[row.props['data-quota-row'],text(row)]));
  assert.ok(missingValues.upstream.includes('quota.not_provided'),'unknown upstream is not zero');
  assert.ok(missingValues.status.includes('quota.card.pending'),'unknown status is not active');
}
const glm={id:'glm-coding-plan',unit:'points',fields:[['five-hour-points','five-hour-points','5h'],['weekly-points','weekly-points','week']]};
const glmRoot=expand(render({provider:glm,state:{active:false,policy:{},clients:[],summary:{},upstream:{}}}));
assert.equal(nodes(glmRoot,node=>node.props?.className==='console-quota-card').length,2);
const reads=[];
context.Om=callback=>callback({connectionStatus:'connected'});
context.useProviderCatalog=()=>({providers:[...specs.map(spec=>({...spec,name:spec.id,fields:[[spec.field,spec.field,'Period']]})),{id:'unmanaged',fields:[]}]});
context.usePanelRead=(path,enabled,interval)=>{reads.push({path,enabled,interval});return{data:{active:false,policy:{},clients:[],summary:{},upstream:{}}};};
const overview=expand(vm.runInContext('ProviderQuotaOverview',context)({catalog:context.useProviderCatalog()}));
assert.equal(nodes(overview,node=>node.props?.className==='console-quota-card').length,3);
assert.deepEqual(reads.map(row=>row.path),specs.map(spec=>'/provider-quota-policies/'+spec.id));
assert.ok(reads.every(row=>row.enabled&&row.interval===10000));
`
	if output, err := exec.Command(node, "-e", fixture).CombinedOutput(); err != nil {
		t.Fatalf("quota card presentation failed: %v\n%s", err, output)
	}
}
