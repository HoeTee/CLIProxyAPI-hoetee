package api

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestTenantPanelControls(t *testing.T) {
	if !strings.Contains(string(managementControlsJS), "CPAMCAstryx") || !strings.Contains(string(managementControlsJS), "0.7.16") {
		t.Fatal("real version-pinned management controls were not built")
	}
	if !strings.Contains(string(managementControlsCSS), "@scope (.ax-management-controls)") {
		t.Fatal("management controls lost the CSS boundary")
	}
	if !strings.Contains(string(managementControlsCSS), ".tenant-rank-tooltip") {
		t.Fatal("ranking tooltip styles were not included")
	}
}

func TestTenantPanelBehavior(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is unavailable for embedded management interaction checks")
	}
	fixture := `
const assert = require('node:assert/strict'), vm = require('node:vm'), fs = require('node:fs');
const state = []; let index = 0, saved, result = false, deferred = null;
const blank = new Proxy({}, {get: () => ''});
const context = {Intl, URLSearchParams, AbortController, BigInt, console, Date, Map, Set, Object,
 window:{location:{hash:'#/usage-history'},history:{replaceState(a,b,url){context.window.location.hash=url;}}, addEventListener(){}, removeEventListener(){}},
 document:{}, yT:'sheet', Om:fn=>fn({connectionStatus:'connected'}),ng(){},Yi:'link',E9:blank,eN:blank,PN:blank,tN:blank,
 FormData:class{constructor(form){this.form=form;}get(key){return this.form[key] ?? null;}getAll(key){return this.form[key] ?? []; }},
 y:{Fragment:'fragment',createElement:(type,props,...children)=>({type,props:{...props,children}}),
 useState(initial){const key=index++;if(!(key in state))state[key]=typeof initial==='function'?initial():initial;return[state[key],v=>{state[key]=typeof v==='function'?v(state[key]):v;}];},
 useRef(initial){const key=index++;if(!(key in state))state[key]={current:initial};return state[key];},
 useId(){return 'test-id';},useMemo(fn){return fn();},useCallback(fn){return fn;},useEffect(){},useLayoutEffect(){}},
 op:{async get(path){if(deferred)return deferred(path);if(result==='error')throw Error('offline');return{selected_in_scope:result};}}
};
vm.createContext(context);
const localeRows = {};
context.consoleRegisterRows = rows => Object.assign(localeRows, rows);
context.consoleText = (key, params={}) => (localeRows[key]?.[1] ?? key).replace(/{{(\w+)}}/g,(_,name)=>params[name] ?? '');
context.consoleLocale = context.useConsoleLocale = () => 'zh-CN';
context.consoleNumber = (value, options) => new Intl.NumberFormat('zh-CN', options).format(value);
context.consoleDate = (value, options) => new Intl.DateTimeFormat('zh-CN', options).format(value);
context.consoleNotify = context.useConsoleReadNotice = () => {};
const localeSource = fs.readFileSync('console_i18n.js','utf8');
vm.runInContext(localeSource.slice(localeSource.indexOf('consoleRegisterRows({')), context);
for (const file of ['quota_locale.js', 'quota_bulk_panel.js']) vm.runInContext(fs.readFileSync(file,'utf8'),context);
for(const file of process.argv.slice(2))vm.runInContext(fs.readFileSync(file,'utf8'),context);
context.historyReads = [];
context.overviewReads = 0;
context.summaryPending = false;
context.compatibilityFixture = [{name:"Example Provider","base-url":"https://fixture.invalid/v1"}];
context.oauthPoolFixture = [{id:"codex-pool-deleted",name:"Removed provider",kind:"codex",connection_id:"deleted.json"}];
context.providerOverviewFixture = {providers:[
 {id:'codex',name:'Codex',protocol:'codex',unit:'credits',credentials:[{kind:'oauth',name:'fixture-codex.json',models:[]}]},
 {id:'glm-coding-plan',name:'GLM',protocol:'glm-coding-plan',unit:'points',credentials:[{kind:'api_key',models:[]}]},
 {id:'openai-compatible-example provider',name:'Example Provider',credentials:[]}
]};
context.summaryFixture={totals:{calls:7},tenant_clients:[],timeline:[{at:"2026-11-17T04:00:00Z",calls:7,input_tokens:1000,output_tokens:200,cached_tokens:500}],billing:[]};
vm.runInContext('const activePanelRead=usePanelRead;usePanelRead=function(path,enabled){if(!enabled)return {pending:false,error:false,refresh(){},data:null};if(path.startsWith("/usage-history/"))historyReads.push(path);if(path.includes("summary")&&summaryPending)return {pending:true,error:false,refresh(){},data:null};return {pending:false,error:false,refresh(){},data:path==="/openai-compatibility"?{"openai-compatibility":compatibilityFixture}:path==="/codex-oauth-providers"?{providers:oauthPoolFixture}:path==="/tenants"?{tenants:[{id:"engineering",name:"研发"},{id:"operations",name:"运营"}]}:path.startsWith("/usage-history/clients")?{rows:[],total:0,selected_in_scope:true,selected:{client_id:"alice",user_name:"Alice"},tenant_options:[]}:path.includes("summary")?summaryFixture: {rows:[],total:120}};};',context);
vm.runInContext('const tenantOriginalRead=usePanelRead;usePanelRead=function(path,enabled,...args){if(path==="/provider-overview"&&enabled){overviewReads++;return {pending:false,error:false,refresh(){},data:providerOverviewFixture};}return tenantOriginalRead(path,enabled,...args);};',context);
function walk(n){if(!n||typeof n!=='object')return[];return[n,...[...(n.props?.children||[]),n.props?.action,n.props?.actions].flat(Infinity).flatMap(walk)];}
function reset(){state.length=0;index=0;context.historySearch='?provider=glm&client=alice&preset=7d';}
function render(){index=0;return vm.runInContext('PanelHistory({search:historySearch})',context);}
function controls(tree){return walk(tree).find(n=>n.type?.name==='PanelTenantFilters').props;}
function chooseProvider(tree,name){return walk(tree).find(n=>n.type==='button'&&n.props.children[0]===name);}
async function main(){
 const range=vm.runInContext('historyRange({preset:"today"},new Date("2026-11-17T04:00:00Z"))',context);
 assert.equal(range.from,'2026-11-16T16:00:00.000Z');assert.equal(range.to,'2026-11-17T04:00:00.000Z');
 const rolling=vm.runInContext('historyRange({preset:"24h"},new Date("2026-11-17T04:00:00Z"))',context);
 assert.equal(rolling.from,'2026-11-16T04:00:00.000Z');
 assert.equal(vm.runInContext('historyRankValue({input_tokens:10,output_tokens:2,cached_tokens:8},"tokens")',context),12);
 assert.equal(vm.runInContext('historyRankValue({input_tokens:null,output_tokens:null},"tokens")',context),null);
 assert.equal(vm.runInContext('historyRankValue({input_tokens:0,output_tokens:0},"tokens")',context),0);
 assert.equal(vm.runInContext('historyRankValue({calls:0,imported:3},"calls")',context),null);
 assert.equal(vm.runInContext('historyRankValue({calls:0,imported:0},"calls")',context),0);
 context.businessSummary={totals:{calls:737},tenant_clients:[
   {provider:'codex',client_id:'alice',user_name:'Alice',tenant_id:'engineering',attribution:'captured',calls:700,input_tokens:7000,output_tokens:700},
   {provider:'codex',client_id:'bob',user_name:'Bob',tenant_id:'engineering',attribution:'captured',calls:37,input_tokens:370,output_tokens:37},
 ]};
 function rankBars(metric){
   state.length=0;index=0;context.rankMetric=metric;
   const charts=vm.runInContext('HistoryProviderCharts({state:{data:businessSummary},provider:{id:"codex-pool-demo",historyId:"codex-pool-demo",name:"Business"},metric:rankMetric})',context);
   context.rankProps=walk(charts).find(n=>n.type?.name==='HistoryUserRanking').props;
   return walk(vm.runInContext('HistoryUserRanking(rankProps)',context)).filter(n=>n.props['data-rank-fill']).map(n=>n.props.style.transform);
 }
 assert.deepEqual(rankBars('calls'),['scaleX(1)','scaleX('+37/700+')'],'the selected pool returned 737 calls but lost its user bars');
 context.businessSummary.tenant_clients.push(
   {provider:'codex-pool-demo',client_id:'bob',user_name:'Bob',tenant_id:'engineering',attribution:'captured',calls:0,input_tokens:330,output_tokens:33},
   {provider:'codex-pool-demo',client_id:'bob',user_name:'Bob',tenant_id:'operations',attribution:'captured',calls:0,input_tokens:200,output_tokens:20});
 assert.deepEqual(rankBars('tokens'),['scaleX(1)','scaleX(0.1)','scaleX('+220/7700+')'],'provider labels split one user group or combined different historical tenants');
 assert.equal(vm.runInContext('panelQuotaFieldReadOnly({id:"codex-key-quota"},{name:"weekly-credits"})',context),true);
 assert.equal(vm.runInContext('panelQuotaFieldReadOnly({id:"custom"},{name:"weekly-credits"})',context),false);
 assert.deepEqual(JSON.parse(vm.runInContext('JSON.stringify(panelPluginConfigPatch("codex-key-quota",{"weekly-credits":"9",enabled:true,custom:1}))',context)),{enabled:true,custom:1});
 reset();context.save=body=>{saved=body;};
 let editor=vm.runInContext('PanelClientEditor({open:true,quotaProviders:[],providers:[],client:{id:"alice",quotas:{codex:{"weekly-credits":"100"}}},tenants:[{id:"engineering",name:"研发"}],save})',context);
 walk(editor).find(n=>n.type==='form').props.onSubmit({preventDefault(){},currentTarget:{display_name:' New Alice ',tenant_id:'engineering',note:' note '}});
 assert.equal(saved.display_name,'New Alice');assert.equal(saved.tenant_id,'engineering');assert.equal(saved.note,'note');assert.ok(!Object.hasOwn(saved,'quotas'),'identity editing changed quotas');
 assert.ok(!walk(editor).some(n=>n.type==='input'&&String(n.props.name).includes(':')),'identity editor still exposes quota input');
 reset();editor=vm.runInContext('PanelClientEditor({open:true,quotaProviders:[],tenants:[],client:{id:"alice",allowed_providers:["codex-pool-deleted","codex"]},providers:[{id:"codex",name:"Codex"}],save})',context);
 walk(editor).find(n=>n.type==='form').props.onSubmit({preventDefault(){},currentTarget:{display_name:'Alice',tenant_id:'engineering',provider:['codex']}});
 assert.deepEqual(Array.from(saved.allowed_providers),['codex-pool-deleted','codex'],'identity editing discarded a temporarily unregistered grant');
 reset();context.historySearch='';context.historyReads.length=0;context.overviewReads=0;
 let chooser=render();
 assert.equal(context.historyReads.length,0,'opening history fetched usage before choosing a provider');
 assert.equal(context.overviewReads,1,'opening history requested the provider overview twice');
 assert.ok(!walk(chooser).some(n=>n.type?.name==='PanelTenantFilters'),'filters appeared before choosing a provider');
 assert.ok(walk(chooser).some(n=>n.type?.name==='HistoryUsageBoardSettings'),'monitoring settings are missing from usage history');
 reset();context.historySearch='?provider=codex-pool-deleted';context.historyReads.length=0;
 let deleted=render();
 assert.equal(context.historyReads.length,0,'a deleted provider in an old link still queried its history');
 assert.ok(!chooseProvider(deleted,'Removed provider'),'orphaned quota settings repopulated the provider picker');
 assert.ok(chooseProvider(deleted,'Codex'),'an unrelated registered provider disappeared');
 context.boardSettings={revision:'board-1',providers:[{id:'codex-pool-business',name:'Codex Business',enabled:true},{id:'deepseek',name:'DeepSeek',enabled:false}]};
 const notices=[];
 context.consoleNotify=(key)=>notices.push(key);
 vm.runInContext('const boardOriginalRead=usePanelRead; usePanelRead=function(path,enabled){if(path==="/usage-board/providers"&&enabled)return {data:boardSettings,refresh(){}};return boardOriginalRead(path,enabled);};',context);
 context.op.patch=async(path,body)=>{
   assert.equal(path,'/usage-board/providers');
   assert.equal(JSON.stringify(body),JSON.stringify({expected_revision:'board-1',provider:'codex-pool-business',enabled:false}));
   context.boardSettings={revision:'board-2',providers:context.boardSettings.providers.map(entry=>entry.id===body.provider?{...entry,enabled:body.enabled}:entry)};
 };
 function boardToggles(){index=0;return walk(vm.runInContext('HistoryUsageBoardSettings({connected:true})',context)).filter(n=>n.props.role==='switch');}
 assert.deepEqual(boardToggles().map(n=>n.props['aria-checked']),[true,false]);
 await boardToggles()[0].props.onClick();
 assert.deepEqual(boardToggles().map(n=>n.props['aria-checked']),[false,false]);
 assert.equal(notices.pop(),'history.boardSaved');
 reset();context.historySearch='?preset=7d';chooser=render();
 const customProvider=chooseProvider(chooser,'Example Provider');
 assert.equal(customProvider.props['aria-pressed'],false);
 await customProvider.props.onClick();
 context.summaryPending=true;
 chooser=render();
 assert.equal(chooseProvider(chooser,'Example Provider').props['aria-pressed'],true);
 assert.deepEqual(context.historyReads.map(path=>path.split('?')[0]),['/usage-history/summary'],'provider selection fetched other history data while the summary was pending');
 context.summaryPending=false;context.historyReads.length=0;chooser=render();
 assert.deepEqual(context.historyReads.map(path=>path.split('?')[0]),['/usage-history/summary','/usage-history/clients']);
 assert.ok(!chooseProvider(chooser,'导出当前页 JSON'),'export appeared before request details were opened');
 chooseProvider(chooser,'查看调用明细').props.onClick();
 context.historyReads.length=0;chooser=render();
 assert.ok(context.historyReads.some(path=>path.startsWith('/usage-history/requests?')),'opening details did not request the first page');
 assert.equal(chooseProvider(chooser,'导出当前页 JSON').props.disabled,false);
 chooseProvider(chooser,'下一页').props.onClick();
 context.historyReads.length=0;render();
 assert.ok(context.historyReads.some(path=>path.startsWith('/usage-history/requests?')&&new URLSearchParams(path.split('?')[1]).get('offset')==='50'),'next page did not request the correct offset');
 assert.ok(context.historyReads.every(path=>new URLSearchParams(path.split('?')[1]).get('provider')==='example provider'),'provider selection issued a read with the wrong provider');
 context.compatibilityFixture.push({name:"Codex","base-url":"https://fixture.invalid/v1"});
 context.providerOverviewFixture.providers.push({id:"openai-compatible-codex",name:"Codex",credentials:[]});
 reset();context.historySearch='?provider=openai-compatible-codex';context.historyReads.length=0;
 let shared=render();
 assert.equal(chooseProvider(shared,'Codex · 共用历史').props['aria-pressed'],true);
 assert.ok(walk(shared).some(n=>n.type?.name==='PanelNote'&&n.props.children.some(text=>typeof text==='string'&&text.includes('Codex (openai-compatible-codex)')&&text.includes('合并后的记录'))));
 assert.equal(context.historyReads.length,2);
 context.compatibilityFixture.pop();
 context.providerOverviewFixture.providers.pop();
 reset();context.historySearch='?provider=codex&request_id=fixture-request';context.historyReads.length=0;render();
 assert.ok(context.historyReads.some(path=>path.startsWith('/usage-history/requests?')&&new URLSearchParams(path.split('?')[1]).get('request_id')==='fixture-request'),'request-ID deep link did not open details');
 const originalGet=context.op.get, pendingReads=[];
 context.op.get=(path,{signal})=>new Promise((resolve,reject)=>{
   pendingReads.push({path,signal,resolve,reject});
   signal.addEventListener('abort',()=>reject(Error('canceled')));
 });
 function renderRead(path){index=0;context.readPath=path;return vm.runInContext('activePanelRead(readPath,true)',context);}
 reset();const obsolete=renderRead('/usage-history/summary?provider=codex').refresh();
 const latest=renderRead('/usage-history/summary?provider=glm').refresh();
 assert.equal(pendingReads[0].signal.aborted,true,'a changed query left the obsolete request active');
 assert.equal(pendingReads[1].signal.aborted,false);
 await obsolete;
 pendingReads[1].resolve({totals:{calls:4}});await latest;
 assert.equal(renderRead('/usage-history/summary?provider=glm').data.totals.calls,4);
 const failed=renderRead('/usage-history/summary?provider=glm').refresh();
 pendingReads[2].reject(Object.assign(Error('upstream response'),{status:504}));await failed;
 const readState=renderRead('/usage-history/summary?provider=glm');
 assert.equal(readState.data.totals.calls,4,'a failed refresh discarded the prior result');
 assert.equal(readState.error,true);
 assert.equal(readState.status,504);
 context.op.get=originalGet;
 reset();let tree=render();let before=controls(tree);const scopeBefore=new URLSearchParams(before.scopeKey);
 assert.equal(scopeBefore.has('client'),false);assert.equal(scopeBefore.has('selected_client'),false);
 result=false;await before.onChange({tenant:'operations'});let after=controls(render());
 assert.equal(after.filters.tenant,'operations');assert.equal(after.filters.client,'');
 assert.equal(new URLSearchParams(after.scopeKey).get('from'),scopeBefore.get('from'),'scope change moved query window');
 reset();result=true;await controls(render()).onChange({tenant:'engineering'});assert.equal(controls(render()).filters.client,'alice');
 reset();result='error';await controls(render()).onChange({tenant:'operations'});assert.equal(controls(render()).filters.tenant,'');assert.equal(controls(render()).filters.client,'alice');
 reset();result=false;let resolveFirst;deferred=path=>path.includes('tenant=engineering')?new Promise(resolve=>resolveFirst=resolve):Promise.resolve({selected_in_scope:false});
 const first=controls(render()).onChange({tenant:'engineering'});const second=controls(render()).onChange({tenant:'operations'});await second;
 resolveFirst({selected_in_scope:true});await first;assert.equal(controls(render()).filters.tenant,'operations','stale scope overwrote new query');
 deferred=null;
 reset();walk(render()).find(n=>n.type==='button'&&n.props.children[0]==='按时间').props.onClick();
 let timeBars=walk(render()).find(n=>n.type?.name==='PanelUsageBars').props;
 assert.equal(timeBars.rows[0].total,7,'calls time chart displayed Token total instead of request count');
 assert.equal(timeBars.rows[0].values.calls,7);assert.equal(timeBars.metric,'calls');
 function renderBars(props){const old=state.slice();state.length=0;index=0;context.timeProps=props;const tree=vm.runInContext('PanelUsageBars(timeProps)',context);state.length=0;state.push(...old);index=0;return tree;}
 let fills=walk(renderBars(timeBars)).filter(n=>n.type==='span'&&n.props.style?.flexGrow!=null);
 assert.equal(fills.length,1,'calls chart did not use a single request-count series');assert.equal(fills[0].props.style.flexGrow,7);
 walk(render()).find(n=>n.type==='button'&&n.props.children[0]==='Token 数').props.onClick();
 timeBars=walk(render()).find(n=>n.type?.name==='PanelUsageBars').props;
 assert.equal(timeBars.rows[0].total,1200,'Token time chart double-counted cached input');assert.equal(timeBars.metric,'tokens');
 fills=walk(renderBars(timeBars)).filter(n=>n.type==='span'&&n.props.style?.flexGrow!=null);
 assert.deepEqual(fills.map(n=>n.props.style.flexGrow),[500,500,200]);
 const legacy={...timeBars};delete legacy.metric;
 assert.equal(walk(renderBars(legacy)).filter(n=>n.type==='span'&&n.props.style?.flexGrow!=null).length,3,'legacy time-bar callers lost the default Token series');
 const regularSummary=context.summaryFixture, codexRegistration=context.providerOverviewFixture.providers[0];
 codexRegistration.unit='test-unit';
 context.summaryFixture={totals:{calls:2},tenant_clients:[
   {provider:'codex',client_id:'alice',calls:1,charged_by_unit:{'test-unit':'0.100000011',CNY:'99'}},
   {provider:'codex',client_id:'bob',calls:1,charged_by_unit:{'test-unit':'0.05'}}
 ],timeline:[
   {at:'2026-11-17T04:00:00Z',calls:2,charged_by_unit:{'test-unit':'0.150000011',CNY:'99'}}
 ],billing:[{provider:'codex',client_id:'alice',unit:'test-unit',charged:'0.100000011'}]};
 reset();context.historySearch='?provider=codex';
 chooseProvider(render(),'已记账费用').props.onClick();
 const feeTree=render();
 assert.ok(!walk(feeTree).some(n=>n.props.className==='history-billing'),'obsolete billing cards survived');
 context.chartProps=walk(feeTree).find(n=>n.type?.name==='HistoryProviderCharts').props;
 assert.equal(context.chartProps.metric,'charged');
 index=0;
 const feeRanking=walk(vm.runInContext('HistoryProviderCharts(chartProps)',context)).find(n=>n.type?.name==='HistoryUserRanking').props;
 assert.equal(feeRanking.unit,'test-unit');
 const feePageState=state.slice();state.length=0;context.feeRanking=feeRanking;index=0;
 const feeLabels=walk(vm.runInContext('HistoryUserRanking(feeRanking)',context)).flatMap(n=>n.props.children.filter(child=>typeof child==='string'));
 state.length=0;state.push(...feePageState);
 assert.ok(feeLabels.some(label=>label.includes('0.100000011'))&&!feeLabels.some(label=>label.includes('99')),'billing values were rounded or mixed across units');
 chooseProvider(render(),'按时间').props.onClick();
 timeBars=walk(render()).find(n=>n.type?.name==='PanelUsageBars').props;
 assert.equal(timeBars.unit,'test-unit');
 assert.equal(timeBars.rows[0].charge,150000011n);
 assert.match(context.window.location.hash,/metric=charged/);
 context.summaryFixture=regularSummary;codexRegistration.unit='credits';
 reset();context.historySearch='?provider=glm&preset=custom&startDate=2026-11-01&endDate=2026-11-02';
 let custom=render();
 walk(custom).find(n=>n.type==='input'&&n.props.name==='startDate').props.onChange({target:{value:'2026-11-03'}});
 custom=render();walk(custom).find(n=>n.type==='input'&&n.props.name==='endDate').props.onChange({target:{value:'2026-11-04'}});
 custom=render();walk(custom).find(n=>n.type==='form').props.onSubmit({preventDefault(){}});
 let updated=new URLSearchParams(controls(render()).scopeKey);
 assert.equal(updated.get('from'),'2026-11-02T16:00:00.000Z','changing custom dates retained the previous query start');
 assert.equal(updated.get('to'),'2026-11-04T16:00:00.000Z','changing custom dates retained the previous query end');
 let address=new URLSearchParams(context.window.location.hash.split('?')[1]);
 assert.equal(address.get('startDate'),'2026-11-03');assert.equal(address.get('endDate'),'2026-11-04');
 assert.equal(address.get('from'),updated.get('from'));assert.equal(address.get('to'),updated.get('to'));
 reset();context.historySearch='?provider=glm&preset=custom&startDate=2026-11-03&endDate=2026-11-04&from=2026-11-02T18%3A00%3A00.000Z&to=2026-11-04T14%3A00%3A00.000Z';
 custom=render();const frozen=new URLSearchParams(controls(custom).scopeKey);
 walk(custom).find(n=>n.type==='input'&&n.props.name==='model').props.onChange({target:{value:'glm'}});
 custom=render();walk(custom).find(n=>n.type==='form').props.onSubmit({preventDefault(){}});
 let kept=new URLSearchParams(controls(render()).scopeKey);
 assert.equal(kept.get('from'),frozen.get('from'),'same custom dates moved a frozen start');
 assert.equal(kept.get('to'),frozen.get('to'),'same custom dates moved a frozen end');
 await chooseProvider(render(),'Codex').props.onClick();kept=new URLSearchParams(controls(render()).scopeKey);
 assert.equal(kept.get('provider'),'codex');assert.equal(kept.get('from'),frozen.get('from'));assert.equal(kept.get('to'),frozen.get('to'));
 walk(render()).find(n=>n.type==='button'&&n.props.children[0]==='Token 数').props.onClick();
 address=new URLSearchParams(context.window.location.hash.split('?')[1]);
 assert.equal(address.get('metric'),'tokens');assert.equal(address.get('from'),frozen.get('from'));assert.equal(address.get('to'),frozen.get('to'));
 reset();context.tenantState={revision:'r1',tenants:[{id:'engineering',name:'研发团队'},{id:'operations',name:'运营团队'}]};
 function renderManager(){index=0;return vm.runInContext('PanelTenantManager({state:tenantState,refresh(){},disabled:false})',context);}
 function editTenant(name){const table=walk(renderManager()).find(n=>n.type==='table'&&n.props['aria-label']==='租户列表');assert.ok(table,'tenant table is missing');const row=walk(table).find(n=>n.type==='tr'&&walk(n).some(cell=>cell.type==='strong'&&cell.props.children.includes(name)));assert.ok(row,'tenant row is missing: '+name);const edit=walk(row).find(n=>n.type==='button'&&n.props.children[0]==='修改名称');assert.ok(edit,'tenant edit action is missing: '+name);edit.props.onClick();return renderManager();}
 let manager=editTenant('研发团队'),tenantForm=walk(manager).find(n=>n.type==='form');
 assert.equal(tenantForm.props.key,'edit:engineering','tenant edit form is not keyed to its selected identity');
 assert.equal(walk(tenantForm).find(n=>n.type==='input'&&n.props.name==='name').props.defaultValue,'研发团队');
 assert.equal(walk(renderManager()).find(n=>n.type==='form').props.key,tenantForm.props.key,'same tenant rerender remounted its draft');
 manager=editTenant('运营团队');tenantForm=walk(manager).find(n=>n.type==='form');
 assert.equal(tenantForm.props.key,'edit:operations','switching tenants reused the previous uncontrolled form');
 assert.equal(walk(tenantForm).find(n=>n.type==='input'&&n.props.name==='name').props.defaultValue,'运营团队');
 walk(manager).find(n=>n.type==='button'&&n.props.children[0]==='新增租户').props.onClick();tenantForm=walk(renderManager()).find(n=>n.type==='form');
 assert.equal(tenantForm.props.key,'create','create mode reused an editing tenant form');
 assert.equal(walk(tenantForm).find(n=>n.type==='input'&&n.props.name==='name').props.defaultValue,'');
 assert.ok(walk(tenantForm).some(n=>n.type==='input'&&n.props.name==='id'));
 console.log('PASS tenant UI: one provider overview, summary first, details on demand, superseded requests canceled, filters and pagination preserved');
}
main().catch(err=>{console.error(err);process.exitCode=1;});
`
	dir := t.TempDir()
	path := filepath.Join(dir, "tenant-panel.cjs")
	if err := os.WriteFile(path, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{path}
	for _, file := range []string{"client_quota_panel.js", "provider_catalog.js", "tenant_management_panel.js", "client_management_panel.js", "usage_history_panel.js", "extensions_panel.js"} {
		absolute, err := filepath.Abs(file)
		if err != nil {
			t.Fatal(err)
		}
		args = append(args, absolute)
	}
	if output, err := exec.Command(node, args...).CombinedOutput(); err != nil {
		t.Fatalf("tenant panel interaction failed: %v\n%s", err, output)
	}
}
