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
const context = {Intl, URLSearchParams, BigInt, console, Date, Map, Set, Object,
 window:{location:{hash:'#/usage-history'},history:{replaceState(a,b,url){context.window.location.hash=url;}}, addEventListener(){}, removeEventListener(){}},
 document:{}, Om:fn=>fn({connectionStatus:'connected'}),ng(){},Yi:'link',E9:blank,eN:blank,PN:blank,tN:blank,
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
vm.runInContext('usePanelRead=function(path){return {pending:false,error:false,refresh(){},data:path==="/tenants"?{tenants:[{id:"engineering",name:"研发"},{id:"operations",name:"运营"}]}:path.startsWith("/usage-history/clients")?{rows:[],total:0,selected_in_scope:true,selected:{client_id:"alice",user_name:"Alice"},tenant_options:[]}:path.includes("summary")?{totals:{calls:7},tenant_clients:[],timeline:[{at:"2026-11-17T04:00:00Z",calls:7,input_tokens:1000,output_tokens:200,cached_tokens:500}],billing:[]}: {rows:[],total:0}};};',context);
function walk(n){if(!n||typeof n!=='object')return[];return[n,...[...(n.props?.children||[]),n.props?.action,n.props?.actions].flat(Infinity).flatMap(walk)];}
function reset(){state.length=0;index=0;context.historySearch='?provider=glm&client=alice&preset=7d';}
function render(){index=0;return vm.runInContext('PanelHistory({search:historySearch})',context);}
function controls(tree){return walk(tree).find(n=>n.type?.name==='PanelTenantFilters').props;}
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
 assert.equal(vm.runInContext('panelQuotaFieldReadOnly({id:"codex-key-quota"},{name:"weekly-credits"})',context),true);
 assert.equal(vm.runInContext('panelQuotaFieldReadOnly({id:"custom"},{name:"weekly-credits"})',context),false);
 assert.deepEqual(JSON.parse(vm.runInContext('JSON.stringify(panelPluginConfigPatch("codex-key-quota",{"weekly-credits":"9",enabled:true,custom:1}))',context)),{enabled:true,custom:1});
 reset();context.save=body=>{saved=body;};
 let editor=vm.runInContext('PanelClientEditor({client:{id:"alice",quotas:{codex:{"weekly-credits":"100"}}},tenants:[{id:"engineering",name:"研发"}],save})',context);
 walk(editor).find(n=>n.type==='form').props.onSubmit({preventDefault(){},currentTarget:{display_name:' New Alice ',tenant_id:'engineering',note:' note '}});
 assert.equal(saved.display_name,'New Alice');assert.equal(saved.tenant_id,'engineering');assert.equal(saved.note,'note');assert.ok(!Object.hasOwn(saved,'quotas'),'identity editing changed quotas');
 assert.ok(!walk(editor).some(n=>n.type==='input'&&String(n.props.name).includes(':')),'identity editor still exposes quota input');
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
 reset();context.historySearch='?preset=custom&startDate=2026-11-01&endDate=2026-11-02';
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
 reset();context.historySearch='?preset=custom&startDate=2026-11-03&endDate=2026-11-04&from=2026-11-02T18%3A00%3A00.000Z&to=2026-11-04T14%3A00%3A00.000Z';
 custom=render();const frozen=new URLSearchParams(controls(custom).scopeKey);
 walk(custom).find(n=>n.type==='input'&&n.props.name==='model').props.onChange({target:{value:'glm'}});
 custom=render();walk(custom).find(n=>n.type==='form').props.onSubmit({preventDefault(){}});
 let kept=new URLSearchParams(controls(render()).scopeKey);
 assert.equal(kept.get('from'),frozen.get('from'),'same custom dates moved a frozen start');
 assert.equal(kept.get('to'),frozen.get('to'),'same custom dates moved a frozen end');
 await controls(render()).onChange({provider:'codex'});kept=new URLSearchParams(controls(render()).scopeKey);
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
 console.log('PASS tenant UI: custom date edits and frozen filters, token semantics, identity-only edits, plugin ownership, scope reset/retention/error/stale responses');
}
main().catch(err=>{console.error(err);process.exitCode=1;});
`
	dir := t.TempDir()
	path := filepath.Join(dir, "tenant-panel.cjs")
	if err := os.WriteFile(path, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{path}
	for _, file := range []string{"client_quota_panel.js", "tenant_management_panel.js", "client_management_panel.js", "usage_history_panel.js", "extensions_panel.js"} {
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
