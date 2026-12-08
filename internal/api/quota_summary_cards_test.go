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
const arkPlanProvider={id:'openai-compatible-ark-plan',kind:'ark-agent-plan',name:'Ark Plan',billingUnit:'AFP',fields:[]};
const arkPaygProvider={id:'openai-compatible-ark-payg',kind:'ark-payg',name:'Ark PAYG',billingUnit:'CNY',fields:[]};
context.useProviderCatalog=()=>({providers:[...specs.map(spec=>({...spec,name:spec.id,fields:[[spec.field,spec.field,'Period']]})),arkPlanProvider,arkPaygProvider,{id:'unmanaged',fields:[]}]});
context.ArkQuotaWindows=({data,unit})=>context.y.createElement('div',{className:'console-quota-cards','data-count':4},
  ['five_hour','daily','weekly','monthly'].map(k=>context.y.createElement('article',{key:k,className:'console-quota-card','data-ark-window':k},k+' '+unit)));
context.usePanelRead=(path,enabled,interval)=>{
  reads.push({path,enabled,interval});
  if (path==='/ark-upstreams/openai-compatible-ark-plan') {
    return {data:{state:'fresh',management_credentials_configured:true,observation:{},allocations:{alice:'100'}}};
  }
  if (path==='/ark-upstreams/openai-compatible-ark-payg') {
    return {data:{unit:'CNY',allocations:{alice:'200'},monthly_usage:{total:{used:'15',pending:'1'},month_reset:'2027-01-01T00:00:00+08:00'}}};
  }
  return {data:{active:false,policy:{},clients:[],summary:{},upstream:{}}};
};
const overview=expand(vm.runInContext('ProviderQuotaOverview',context)({catalog:context.useProviderCatalog()}));
assert.equal(nodes(overview,node=>node.props?.className==='console-quota-card').length,7,'overview must include Codex, GLM, DeepSeek, and Ark Agent Plan cards');
assert.deepEqual(reads.map(row=>row.path),[
  ...specs.map(spec=>'/provider-quota-policies/'+spec.id),
  '/ark-upstreams/openai-compatible-ark-plan',
  '/ark-upstreams/openai-compatible-ark-payg'
]);
assert.ok(reads.every(row=>row.enabled&&row.interval===10000));
const paygSection=nodes(overview,node=>node.props?.['data-ark-quota-overview']==='openai-compatible-ark-payg')[0];
assert.ok(paygSection,'Ark PAYG provider must appear in dashboard overview');
assert.ok(text(paygSection).includes('200 CNY')&&text(paygSection).includes('15 CNY'),'Ark PAYG overview must display local monthly metrics');

// OfficialProviderRatesCard renders scraped billing rules when rates.rules is provided.
context.y.Fragment='fragment';
context.y.useState=initial=>[initial,()=>{}];
const rateCard=expand(vm.runInContext('OfficialProviderRatesCard',context)({
  provider:{id:'deepseek',unit:'CNY'},
  rates:{profile:'deepseek',can_sync:true,snapshot:{version:'v1',source:'https://api-docs.deepseek.com/'},
    rules:[
      {model:'deepseek-chat',unit:'CNY',basis:'per_million_tokens',input:'2',cached_input:'0.5',output:'8',peak_input:'4',peak_output:'16',note:'discount window'},
      {model:'glm-5',unit:'points',basis:'multiplier',input:'2',cached_input:'0.5',output:'2'}
    ]},
  refresh:async()=>{},disabled:false
}));
const rateTable=nodes(rateCard,node=>node.props?.['data-official-rate-rules'])[0];
assert.ok(rateTable,'OfficialProviderRatesCard must render rules table');
const rateText=text(rateTable);
assert.ok(rateText.includes('deepseek-chat')&&rateText.includes('0.5')&&rateText.includes('discount window'),'DeepSeek rule fields missing: '+rateText);
assert.ok(rateText.includes('glm-5')&&rateText.includes('2×'),'multiplier rule formatting missing: '+rateText);

// notifyQuotaChanged dispatches console:quota-updated and usePanelRead subscribes to live updates and focus/visibility changes.
const listeners = new Map(), docListeners = new Map();
const dispatched = [];
let readCount = 0, cleanup = null;
const hookState = [];
let hookIdx = 0;
const liveContext = vm.createContext({
  Intl, URLSearchParams, BigInt, Date, Set, Map,
  CustomEvent: class CustomEvent { constructor(type) { this.type = type; } },
  AbortController: class AbortController { constructor() { this.signal = {}; } abort() {} },
  window: {
    setInterval: () => 1,
    clearInterval: () => {},
    addEventListener: (type, fn) => { listeners.set(type, [...(listeners.get(type) || []), fn]); },
    removeEventListener: (type, fn) => { listeners.set(type, (listeners.get(type) || []).filter(item => item !== fn)); },
    dispatchEvent: event => { dispatched.push(event.type); for (const fn of (listeners.get(event.type) || [])) fn(event); }
  },
  document: {
    visibilityState: 'visible',
    addEventListener: (type, fn) => { docListeners.set(type, [...(docListeners.get(type) || []), fn]); },
    removeEventListener: (type, fn) => { docListeners.set(type, (docListeners.get(type) || []).filter(item => item !== fn)); }
  },
  Om: callback => callback({connectionStatus: 'connected', managementKey: 'admin', apiBase: ''}),
  op: { get: async () => { readCount++; return {ok: true}; } },
  consoleRegisterRows(){}, consoleText: key => key, consoleNumber: value => String(value),
  consoleLocale: () => 'en-US', useConsoleLocale(){}, useConsoleReadNotice(){}, historyStamp: value => value || 'unavailable',
  Yi: 'link', E9: {page: ''}, ng(){}, dr: () => ({search: '?provider=codex&view=overall'}), mr: () => () => {},
  y: {
    Fragment: 'fragment',
    createElement: (type, props, ...children) => ({type, props: {...props, children}}),
    useState: initial => { const i = hookIdx++; if (!(i in hookState)) hookState[i] = typeof initial === 'function' ? initial() : initial; return [hookState[i], v => { hookState[i] = typeof v === 'function' ? v(hookState[i]) : v; }]; },
    useRef: initial => { const i = hookIdx++; return hookState[i] ?? (hookState[i] = {current: initial}); },
    useCallback: fn => fn,
    useEffect: fn => { cleanup = fn(); }
  }
});
vm.runInContext(fs.readFileSync('client_quota_panel.js', 'utf8'), liveContext);
(async () => {
  vm.runInContext('usePanelRead("/ark-upstreams/openai-compatible-ark-plan", true, 10000)', liveContext);
  await new Promise(setImmediate);
  assert.equal(readCount, 1, 'initial usePanelRead fetch missing');
  vm.runInContext('notifyQuotaChanged()', liveContext);
  await new Promise(setImmediate);
  assert.deepEqual(dispatched, ['console:quota-updated']);
  assert.equal(readCount, 2, 'console:quota-updated must trigger immediate refresh for Ark/quota paths');
  for (const fn of (listeners.get('focus') || [])) fn();
  await new Promise(setImmediate);
  assert.equal(readCount, 3, 'window focus must refresh quota reader');
  liveContext.document.visibilityState = 'hidden';
  for (const fn of (docListeners.get('visibilitychange') || [])) fn();
  await new Promise(setImmediate);
  assert.equal(readCount, 3, 'hidden visibilitychange must not refresh');
  liveContext.document.visibilityState = 'visible';
  for (const fn of (docListeners.get('visibilitychange') || [])) fn();
  await new Promise(setImmediate);
  assert.equal(readCount, 4, 'visible visibilitychange must refresh');
  cleanup();
  assert.equal((listeners.get('console:quota-updated') || []).length, 0, 'unmount must remove quota listener');
  assert.equal((listeners.get('focus') || []).length, 0, 'unmount must remove focus listener');
  assert.equal((docListeners.get('visibilitychange') || []).length, 0, 'unmount must remove visibility listener');

  // PanelManagedQuotaPage omits refresh from ConsolePageHeader and places Refresh + Edit limits & policy inside QuotaSummaryBar.
  hookState.length = 0; hookIdx = 0;
  liveContext.useProviderCatalog = () => ({providers: [{id: 'codex', kind: 'codex', name: 'Codex', unit: 'Credits', fields: [['weekly-credits', 'weekly-credits', 'quota.weekly_limit_credits']]}], runtime: {}, refresh(){}});
  vm.runInContext('usePanelRead = () => ({pending: false, error: false, refresh: async () => {}, data: {provider: "codex", active: true, policy: {"weekly-credits": "200"}, clients: [], summary: {}, upstream: {}}})', liveContext);
  const pageTree = vm.runInContext('PanelManagedQuotaPage()', liveContext);
  const headerNode = nodes(pageTree, node => node.type?.name === 'ConsolePageHeader')[0];
  assert.ok(headerNode && !headerNode.props.action, 'ConsolePageHeader on /quota must not render a duplicate refresh button');
  const summaryNode = nodes(pageTree, node => node.type?.name === 'QuotaSummaryBar')[0];
  assert.ok(summaryNode, 'QuotaSummaryBar missing on managed quota page');
  const summaryButtons = nodes(expand(summaryNode), node => node.type === 'button').map(btn => text(btn));
  assert.deepEqual(summaryButtons, ['quota.refresh_quota', 'quota.editPlanLimits'], 'QuotaSummaryBar actions must match uniform order');
})().catch(error => { console.error(error); process.exitCode = 1; });
`
	if output, err := exec.Command(node, "-e", fixture).CombinedOutput(); err != nil {
		t.Fatalf("quota card presentation failed: %v\n%s", err, output)
	}
}
