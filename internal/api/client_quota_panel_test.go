package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/static"
)

func TestPinnedManagementQuotaAdapter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "management.html")
	if err := os.WriteFile(path, static.ManagementHTML, 0600); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	routes := gin.RoutesInfo{{Method: http.MethodGet, Path: "/v1/usage"}}
	router.GET("/management.html", func(c *gin.Context) {
		if !serveClientQuotaPanel(c, path, routes, config.ConsoleBranding{}) {
			c.AbortWithStatus(http.StatusInternalServerError)
		}
	})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/management.html", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("pinned management adapter failed: %d", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Content-Type"), "charset=utf-8") {
		t.Fatal("missing UTF-8 content type")
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("missing management panel validator")
	}
	cached := httptest.NewRecorder()
	revalidate := httptest.NewRequest(http.MethodGet, "/management.html", nil)
	revalidate.Header.Set("If-None-Match", etag)
	router.ServeHTTP(cached, revalidate)
	if cached.Code != http.StatusNotModified || cached.Body.Len() != 0 {
		t.Fatalf("unchanged panel returned HTTP %d and %d bytes, want 304 without a body", cached.Code, cached.Body.Len())
	}
	routes = append(routes, gin.RouteInfo{Method: http.MethodGet, Path: "/v1/models"})
	changed := httptest.NewRecorder()
	router.ServeHTTP(changed, revalidate)
	if changed.Code != http.StatusOK || changed.Header().Get("ETag") == etag {
		t.Fatalf("changed panel returned HTTP %d with validator %q", changed.Code, changed.Header().Get("ETag"))
	}
	for _, marker := range []string{"PanelManagedQuotaPage", "PanelQuickStart", "PanelAuthPage", "/provider-quota-policies/", "weekly-credits", "five-hour-points", "nav.apiReference", "PanelAPIReference", `apiReferenceRoutes=[["GET","/v1/usage"]]`} {
		if !strings.Contains(rec.Body.String(), marker) {
			t.Fatalf("missing production UI integration %q", marker)
		}
	}
	for _, marker := range []string{
		"用量看板服务使用现有 Management Key 读取此接口。",
		"看板的 /api/usage 指定已关闭的提供商时返回 400。",
		"providers[].enabled",
		"providers[].unit",
	} {
		if !strings.Contains(rec.Body.String(), marker) {
			t.Fatalf("missing usage board API documentation %q", marker)
		}
	}
	if node, err := exec.LookPath("node"); err == nil {
		start := strings.Index(rec.Body.String(), "<script type=\"module\"")
		if start < 0 {
			t.Fatal("pinned module script missing")
		}
		start += strings.Index(rec.Body.String()[start:], ">") + 1
		end := strings.Index(rec.Body.String()[start:], "</script>")
		if end < 0 {
			t.Fatal("pinned module script terminator missing")
		}
		module := filepath.Join(t.TempDir(), "panel.mjs")
		if err := os.WriteFile(module, rec.Body.Bytes()[start:start+end], 0600); err != nil {
			t.Fatal(err)
		}
		if output, err := exec.Command(node, "--check", module).CombinedOutput(); err != nil {
			t.Fatalf("patched management JavaScript is invalid: %v\n%s", err, output)
		}
	}
}

func TestBatchProviderAccessUsesSequentialRevisions(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is unavailable for embedded JavaScript interaction checks")
	}
	fixture := `
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const context = vm.createContext({});
vm.runInContext(fs.readFileSync('client_management_panel.js', 'utf8'), context);
const save = vm.runInContext('saveProviderAccessBatch', context);
const plan = vm.runInContext('planProviderAccess', context);
const rows = [{id:'alice'}, {id:'bob'}, {id:'charlie'}];
const providers = ['openai-compatible-lab'];
const catalog = ['glm', 'codex', 'deepseek'].map(id => ({id}));
const permissionRows = [
  {id:'all', allowed_providers:[]},
  {id:'alice', allowed_providers:['glm','codex']},
  {id:'bob', allowed_providers:['codex','deepseek']},
  {id:'charlie', allowed_providers:['glm']},
];
const local = value => JSON.parse(JSON.stringify(value));
const calls = [];
(async () => {
  const grant = plan(permissionRows, catalog, 'grant', ['glm']);
  assert.deepEqual(local(grant.changes), [{id:'bob',allowed:['codex','deepseek','glm']}]);
  const revoke = plan(permissionRows, catalog, 'revoke', ['glm']);
  assert.deepEqual(local(revoke.changes), [{id:'all',allowed:['codex','deepseek']},{id:'alice',allowed:['codex']}]);
  assert.equal(revoke.restricted, 1);
  assert.equal(revoke.blocked[0].id, 'charlie');
  assert.equal(plan([permissionRows[0]], [{id:'glm'},{id:'other',canAssign:false}], 'revoke', ['glm']).blocked.length, 1);
  const oauth = [{id:'claude'},{id:'oauth-claude-test',kind:'claude'}];
  assert.equal(plan([{id:'broad',allowed_providers:['claude']}], oauth, 'revoke', ['oauth-claude-test']).blocked.length, 1);
  const result = await save(rows.map(row => ({...row, allowed: providers})), 'r0', async (path, body) => {
    calls.push([path,body.expected_revision,[...body.allowed_providers]]);
    if (path === '/clients/bob') throw Error('revision conflict');
    return {saved_revision:'r1'};
  });
  assert.equal(result.saved, 1);
  assert.equal(result.stopped, 'bob');
  assert.deepEqual(calls, [['/clients/alice','r0',providers],['/clients/bob','r1',providers]]);
  const all = await save(rows.map(row => ({...row, allowed: []})), 'r0', async (_path, body) => {
    assert.equal(body.allowed_providers.length, 0);
    return {saved_revision:body.expected_revision+'1'};
  });
  assert.equal(all.saved, rows.length);
  assert.equal(all.stopped, null);
  const remove = vm.runInContext('patchIdentityBatch', context);
  const attempts = [];
  const removed = await remove('/tenants', rows, 'r7', {remove:true}, async (path, body) => {
    assert.equal(body.remove, true);
    attempts.push([path,body.expected_revision]);
    if (path === '/tenants/bob') throw {data:{error:'the tenant still has users'}};
    return {saved_revision:'r8'};
  });
  assert.equal(removed.saved, 1);
  assert.equal(removed.stopped, 'bob');
  assert.equal(removed.detail, 'the tenant still has users');
  assert.deepEqual(attempts, [['/tenants/alice','r7'],['/tenants/bob','r8']]);
})().catch(error => {console.error(error);process.exitCode=1;});
`
	if output, err := exec.Command(node, "-e", fixture).CombinedOutput(); err != nil {
		t.Fatalf("batch provider access interaction failed: %v\n%s", err, output)
	}
}

func TestClientRemovalWhileImportResultsAreOpen(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is unavailable for embedded JavaScript interaction checks")
	}
	fixture := `
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const rows = [{id:'2',display_name:'Imported Two'},{id:'3',display_name:'Imported Three'},{id:'4',display_name:'Imported Four'}];
const state = [];
let index = 0, revision = 'r0';
const calls = [];
const context = {
  console, URLSearchParams, E9:{page:''}, Yi:'link', ng(){}, Om:fn=>fn({connectionStatus:'connected'}),
  consoleRegisterRows(){}, consoleText:key=>key, consoleNumber:n=>n, consoleNotify(){}, useConsoleLocale(){}, useConsoleReadNotice(){},
  ConsolePageHeader:'header', PanelSection:'section', PanelNote:'note', ConsolePagination:'pagination',
  window:{confirm:()=>true},
  useProviderCatalog:()=>({providers:[],refresh(){}}),
  usePanelRead:path=>({data:path==='/clients'?{clients:rows,revision}:{tenants:[]}, refresh:async()=>{}}),
  op:{patch:async(path,body)=>{
    assert.equal(body.remove,true);
    assert.equal(body.expected_revision,revision);
    calls.push(path);
    rows.splice(rows.findIndex(row=>path.endsWith('/'+row.id)),1);
    revision += 'a';
    return {removed:true,saved_revision:revision,applied_revision:revision};
  }},
  y:{Fragment:'fragment',createElement:(type,props,...children)=>({type,props:{...props,children}}),
    useState(initial){const key=index++;if(!(key in state))state[key]=typeof initial==='function'?initial():initial;
      return [state[key],value=>{state[key]=typeof value==='function'?value(state[key]):value;}];},
    useRef(value){const key=index++;return state[key]??(state[key]={current:value});},useEffect(){},useCallback:fn=>fn}
};
vm.createContext(context);
for (const file of ['client_management_panel.js','client_import_panel.js'])
  vm.runInContext(fs.readFileSync(file,'utf8'),context);
function walk(node){return !node||typeof node!=='object'?[]:[node,...node.props.children.flat(Infinity).flatMap(walk)];}
function render(){index=0;return walk(vm.runInContext('PanelClientsPage()',context));}
function button(tree,label){const found=tree.find(node=>node.type==='button'&&node.props.children[0]===label);assert.ok(found,label);return found;}
function importPanel(tree){return tree.find(node=>node.type?.name==='PanelClientImport');}
(async()=>{
  button(render(),'users.import').props.onClick();
  let tree = render();
  let panel = importPanel(tree);
  assert.ok(panel);
  assert.equal(button(tree,'users.remove').props.disabled,false,'opening Excel import blocked removal');
  panel.props.onResult({createdCount:3,issued:rows.map(({id,display_name})=>({id,displayName:display_name,key:'fixture-'+id}))});
  panel.props.onBusy(true);
  assert.equal(button(render(),'users.remove').props.disabled,true,'active import writes must block removal');
  panel.props.onBusy(false);
  await button(render(),'users.remove').props.onClick();
  tree = render();
  panel = importPanel(tree);
  assert.deepEqual(Array.from(panel.props.result.issued,w=>w.id),['3','4']);
  assert.equal(panel.props.result.createdCount,3);
  button(tree,'users.bulkSelectFiltered').props.onClick();
  const removal = button(render(),'users.bulkRemove');
  assert.equal(removal.props.disabled,false,'the open import report blocked bulk removal');
  await removal.props.onClick();
  assert.deepEqual(calls,['/clients/2','/clients/3','/clients/4']);
  assert.equal(importPanel(render()).props.result.issued.length,0,'revoked imported keys remained visible');
})().catch(error=>{console.error(error);process.exitCode=1});
`
	if output, err := exec.Command(node, "-e", fixture).CombinedOutput(); err != nil {
		t.Fatalf("client removal interaction failed: %v\n%s", err, output)
	}
}

func TestManagedQuotaNavigationAndExactEditing(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is unavailable for embedded JavaScript interaction checks")
	}
	fixture := `
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const state = []; let index = 0;
const blank = new Proxy({}, {get: () => ''});
const context = {Intl,URLSearchParams,BigInt,console,
  window:{location:{hash:'#/quota'}},
  dr:()=>({search:context.window.location.hash.split('?')[1] ?? ''}),
  mr:()=>path=>{context.window.location.hash='#'+path;},
  Om:fn=>fn({connectionStatus:'connected'}),ng(){},Yi:'link',E9:blank,eN:blank,PN:blank,tN:blank,
  y:{Fragment:'fragment',createElement:(type,props,...children)=>({type,props:{...props,children}}),
    useState(initial){const key=index++;if(!(key in state))state[key]=typeof initial==='function'?initial():initial;return[state[key],value=>{state[key]=typeof value==='function'?value(state[key]):value;}];},useRef:value=>({current:value}),useEffect(){},useCallback:fn=>fn}
};
vm.createContext(context);
const rows = {};
context.consoleRegisterRows = entries => Object.assign(rows, entries);
context.consoleText = (key, params={}) => (rows[key]?.[1] ?? key).replace(/{{(\w+)}}/g,(_,name)=>params[name] ?? '');
context.consoleLocale = context.useConsoleLocale = ()=>'zh-CN';
context.consoleNumber = value=>new Intl.NumberFormat('zh-CN').format(value);
context.notifications=[];
context.consoleNotify=(key,params,tone)=>context.notifications.push({key,params,tone});
context.useConsoleReadNotice=()=>{};
for(const file of ['quota_locale.js','quota_bulk_panel.js','provider_catalog.js']) vm.runInContext(fs.readFileSync(file,'utf8'),context);
vm.runInContext(fs.readFileSync(process.argv[2],'utf8'),context);
assert.equal(vm.runInContext('buildProviderCatalog([]).length',context),0);
assert.equal(vm.runInContext('buildProviderCatalog([],[{registration_id:"pending-plan",state:"deployment_pending"}]).length',context),0);
assert.equal(vm.runInContext('buildProviderCatalog([],[{registration_id:"ready-plan",state:"ready"}],[],[{id:"codex",credentials:[{kind:"oauth"}]}]).length',context),1);
assert.equal(vm.runInContext('buildProviderCatalog([{name:"Example Service","base-url":"https://example.test"}],[],[],[{id:"openai-compatible-example service",credentials:[]}])[0].name',context),'Example Service');
vm.runInContext('useProviderCatalog=function(){return {providers:[...quotaProviders.map(provider=>({...provider,entries:[{}]})),{id:"openai-compatible-example",name:"Example Service",fields:[],entries:[{}]}],runtime:{},refresh(){}};};',context);
vm.runInContext(
 'usePanelRead = function(path,enabled){if(enabled && path.endsWith("openai-compatible-example")) throw Error("unsupported quota request"); const provider=path.split("/").pop();return {pending:false,error:false,refresh(){},data:{provider,revision:"r1",saved_revision:"r1",applied_revision:"r1",active:true,policy:{"weekly-credits":"10","weekly-points":"10","five-hour-points":"10"},clients:[{id:"alice",policy:{"weekly-credits":"4","weekly-points":"4","five-hour-points":"4"}},{id:"disabled",disabled:true,policy:{"weekly-credits":"6","weekly-points":"6","five-hour-points":"6"}},{id:"zero",policy:null}]}};};',context);
function render(){index=0;return vm.runInContext('PanelManagedQuotaPage()',context);}
function walk(node){if(!node||typeof node!=='object')return [];return [node,...(node.props?.children??[]).flat(Infinity).flatMap(walk)];}
function button(tree,label){const found=walk(tree).find(n=>n.type==='button'&&n.props.children[0]===label);assert.ok(found,'missing button '+label);return found;}
context.window.location.hash='#/quota?view=users';
walk(render()).find(n=>n.type?.name==='ManagedClientTable').props.onEdit({id:'alice'});
assert.match(context.window.location.hash,/provider=codex.*client=alice|client=alice.*provider=codex/);
assert.equal(walk(render()).find(n=>n.type?.name==='ManagedClientPolicyEditor').props.client.id,'alice');
context.window.location.hash='#/quota?provider=codex&view=overall';
assert.ok(walk(render()).some(n=>n.type?.name==='ManagedQuotaSummary'));
context.window.location.hash='#/quota?provider=codex&view=users';
assert.ok(walk(render()).some(n=>n.type?.name==='ManagedClientTable'));
button(render(),'Example Service').props.onClick();
let exampleTree=render();
assert.equal(exampleTree.props['data-managed-quota'],'openai-compatible-example');
assert.ok(walk(exampleTree).some(node=>node.type==='link'&&node.props.to==='/usage-history?provider=openai-compatible-example'));
assert.ok(!walk(exampleTree).some(node=>typeof node.type==='function'&&node.type.name==='ManagedPolicyEditor'));
for(const [label,id] of [['Codex','codex'],['DeepSeek','deepseek'],['GLM','glm-coding-plan']]){
 let tree=render();button(tree,label).props.onClick();tree=render();assert.equal(tree.props['data-managed-quota'],id);
 button(tree,'用户分配').props.onClick();tree=render();
 const table=walk(tree).find(n=>typeof n.type==='function'&&n.type.name==='ManagedClientTable');
 assert.equal(table.props.clients.length,3,'zero/disabled clients disappeared');
 table.props.onEdit(table.props.clients[0]);tree=render();
 const editor=walk(tree).find(n=>typeof n.type==='function'&&n.type.name==='ManagedClientPolicyEditor');
 assert.equal(editor.props.client.id,'alice');assert.ok(context.window.location.hash.includes('view=detail'));
}

assert.equal(vm.runInContext('quotaDecimal(quotaNano("9007199.123456789"))',context),'9007199.123456789');
assert.equal(vm.runInContext('quotaNano("0.0000000001")',context),null);
assert.equal(vm.runInContext('quotaNano("-1")',context),null);
assert.equal(vm.runInContext('quotaNano("9223372036.854775808")',context),null);
assert.equal(vm.runInContext('quotaPretty("9007199.123456789")',context),'9,007,199.123456789');
vm.runInContext('const originalRead=usePanelRead;usePanelRead=function(path){const result=originalRead(path);result.data.clients=Array.from({length:45},(_,i)=>({id:"user-"+i,tenant_id:i%2?"b":"a",policy:{}}));return result;};',context);
let tree=render();button(tree,'用户分配').props.onClick();tree=render();
let table=walk(tree).find(n=>typeof n.type==='function'&&n.type.name==='ManagedClientTable');
assert.equal(table.props.clients.length,20,'large user list is not bounded');
walk(tree).find(n=>typeof n.type==='function'&&n.type.name==='ConsolePagination').props.onChange(1);tree=render();
table=walk(tree).find(n=>typeof n.type==='function'&&n.type.name==='ManagedClientTable');
assert.equal(table.props.clients[0].id,'user-20');
button(tree,'选择本页').props.onClick();tree=render();
assert.equal(walk(tree).find(n=>n.type?.name==='ManagedClientTable').props.checked.size,20);
button(tree,'选择全部匹配用户（45）').props.onClick();tree=render();
assert.equal(walk(tree).find(n=>n.type?.name==='ManagedClientTable').props.checked.size,45);
walk(tree).find(n=>n.type==='input'&&n.props.placeholder==='用户名或客户端 ID').props.onChange({target:{value:'user-44'}});tree=render();
table=walk(tree).find(n=>typeof n.type==='function'&&n.type.name==='ManagedClientTable');
assert.equal(table.props.clients.length,1);assert.equal(table.props.clients[0].id,'user-44','search failed to reset pagination');
assert.equal(table.props.checked.size,0,'search retained hidden checked users');
assert.equal(vm.runInContext('quotaSaveError({status:409,apiCode:"quota.revision_conflict"})[0]',context),'quota.conflict');
assert.equal(vm.runInContext('quotaSaveError({status:409,data:{code:"quota.binding_conflict",error:"deepseek ... previous ledger is nonempty"}})[0]',context),'quota.review_the_previous_ledger_and_confirm_migration_to_resume_requests');
assert.equal(vm.runInContext('quotaSaveError({status:409,data:{error:"previous ledger is nonempty; verified migration is required"}})[0]',context),'quota.review_the_previous_ledger_and_confirm_migration_to_resume_requests');
assert.equal(vm.runInContext('quotaSaveError({status:409,data:{error:"configuration revision changed"}})[0]',context),'quota.conflict');
assert.equal(vm.runInContext('quotaSaveError({status:400,data:{code:"quota.invalid_allocation"}})[0]',context),'quota.saveFailed');
assert.equal(vm.runInContext('quotaSaveError({status:503})[0]',context),'quota.unknownSave');
assert.equal(vm.runInContext("JSON.stringify(quotaSelectedRows([{id:'b',policy:{weekly:'2'}},{id:'a',policy:{weekly:'3'}},{id:'c',policy:{}}], new Set(['a','b','c']), {five:5n}, true, [['five'],['weekly']]).map(({id,policy})=>[id,policy]))",context),
 '[["a",{"weekly":"3","five":"0.000000002"}],["b",{"weekly":"2","five":"0.000000002"}],["c",{"five":"0.000000001"}]]',
 'equal division must conserve every nano-unit and retain unedited values');
assert.equal(walk(tree).some(n=>typeof n.type==='function'&&n.type.name==='ManagedQuotaHistory'),false,'history ranking leaked into quota settings');
const priorCatalog=context.useProviderCatalog;
state.length=0;
vm.runInContext('useProviderCatalog=()=>({providers:buildProviderCatalog([],[{registration_id:"pending-plan",email:"plan@example.test",state:"deployment_pending"}],[],[{id:"codex",credentials:[{kind:"oauth"}]}]),runtime:{},refresh(){}});',context);
context.window.location.hash='#/quota';
tree=render();
assert.equal(tree.props['data-managed-quota'],'codex','registered Plan connection disappeared');
assert.ok(button(tree,'Codex'));
const planCard=walk(tree).find(n=>n.type?.name==='CodexPlanQuotaStatus');
assert.equal(planCard.props.connections[0].state,'deployment_pending');
context.planCardProps=planCard.props;
const connectionCard=vm.runInContext('CodexPlanQuotaStatus(planCardProps)',context);
assert.ok(walk(connectionCard.props.action).some(n=>n.type==='link'&&n.props.to==='/auth-files?setup=codex'),'missing connection settings path');
assert.ok(walk(connectionCard).some(n=>n.type?.name==='PanelNote'),'pending connection has no setup explanation');
vm.runInContext('useProviderCatalog=()=>({providers:[],runtime:{},refresh(){}});',context);
context.window.location.hash='#/quota?provider=codex-pool-deleted';
tree=render();
assert.equal(tree.props['data-managed-quota'],'','quota deep link resurrected a deleted provider');
assert.ok(!walk(tree).some(n=>n.type?.name==='ManagedQuotaSummary'));
context.useProviderCatalog=priorCatalog;
async function testAmbiguousBatchSave() {
 state.length=0;
 let writes=0, reads=0, cleared=0, outgoing;
 context.y.useRef=value=>{const key=index++;return state[key]??(state[key]={current:value});};
 context.op={patch:async(_path,body)=>{writes++;outgoing=body;throw new Error('connection lost');}};
 context.bulkProps={provider:{id:'glm-coding-plan',fields:[['five-hour-points','','Five hours'],['weekly-points','','Week']]},
   clients:[{id:'alice',policy:{'weekly-points':'3'}}],selected:new Set(['alice']),state:{revision:'r1',policy:{}},
   refresh:async()=>{reads++;return {revision:'r2',saved_revision:'r2',applied_revision:'r2',clients:outgoing.clients};},
   clearSelection:()=>{cleared++;},disabled:false};
 const bulk=()=>{index=0;return vm.runInContext('BulkQuotaEditor(bulkProps)',context);};
 walk(bulk()).find(n=>n.type==='input'&&n.props.type==='checkbox').props.onChange({target:{checked:true}});
 walk(bulk()).find(n=>n.type==='input'&&n.props.inputMode==='decimal').props.onChange({target:{value:'5'}});
 walk(bulk()).find(n=>n.type==='form').props.onSubmit({preventDefault(){}});
 const save=button(bulk(),'保存批量分配').props.onClick;
 await Promise.all([save(),save()]);
 assert.equal(writes,1,'ambiguous save was retried');
 assert.equal(reads,1,'ambiguous save was not reconciled');
 assert.equal(cleared,1,'observed saved batch did not clear selection');
 assert.equal(outgoing.expected_revision,'r1');
 assert.equal(outgoing.clients[0].policy['weekly-points'],'3');
 assert.equal(context.notifications.at(-1).key,'quota.saved','observed write was misreported');
}
testAmbiguousBatchSave().catch(error=>{console.error(error);process.exitCode=1;});

`
	dir := t.TempDir()
	path := filepath.Join(dir, "quota-interactions.cjs")
	if err := os.WriteFile(path, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("client_quota_panel.js")
	if err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(node, path, script).CombinedOutput(); err != nil {
		t.Fatalf("quota interaction failed: %v\n%s", err, output)
	}
}

func TestManagedQuotaConnectionSetupInteraction(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is unavailable for embedded JavaScript interaction checks")
	}
	fixture := `
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const hooks = []; let index = 0; let providerIndex = 2;
const calls = []; let resolvePreview; let deferPreview = false; let verified = true;
let resolveSetup, rejectSetup; let deferSetup = false;
const config = {revision:'r1',policy:{'five-hour-points':'5','weekly-points':'10','allowed-models':['glm-5.3']}};
const connections = {selected_connection_id:'a',connections:[
 {id:'a',label:'GLM 主连接',models:['glm-5.3','glm-5.3-flash'],disabled:false},
 {id:'b',label:'GLM 备用连接',models:['glm-5.3-flash'],disabled:false}
]};
const context = {Intl,URLSearchParams,BigInt,console,Date,counter:{unmounted:false,lateWrites:0,refreshes:0},
 usePanelRead:()=>({data:connections,pending:false,error:false}),
 op:{post:async(path,body)=>{
   calls.push({path,body});
   if(path.endsWith('/preview')){
     if(deferPreview)return new Promise(resolve=>{resolvePreview=resolve;});
     return {connection_id:body.connection_id,verified,allowed:true,manual_budget_required:path.includes('/codex/'),capacity:path.includes('/codex/')?{}:{'five-hour-points':'10','weekly-points':'30'},observed_at:new Date().toISOString(),weekly_reset:verified?new Date(Date.now()+86400000).toISOString():null};
   }
   if(deferSetup)return new Promise((resolve,reject)=>{resolveSetup=()=>{config.revision='saved-late';config.policy={...config.policy,...body.limits};resolve({revision:'saved-late',saved_revision:'saved-late',applied_revision:'saved-late',active:false});};rejectSetup=reject;});
   config.revision='r2';return {revision:'r2',saved_revision:'r2',applied_revision:'r2',active:false,
     assessment:{warnings:Object.values(body.limits ?? {}).includes('10.000000001') ? [{code:'quota.local_exceeds_upstream'}] : []}};
 }},
 y:{Fragment:'fragment',createElement:(type,props,...children)=>({type,props:{...props,children}}),
   useState(initial){const key=index++;if(!(key in hooks))hooks[key]=typeof initial==='function'?initial():initial;return[hooks[key],value=>{if(context.counter.unmounted)context.counter.lateWrites++;hooks[key]=typeof value==='function'?value(hooks[key]):value;}];},
   useRef(value){const key=index++;return hooks[key]??(hooks[key]={current:value});},useEffect(effect,deps){if(deps?.length===0)context.cleanup=effect();}},
 historyStamp:value=>value||'—',Yi:'link'
};
vm.createContext(context);
const rows = {};
context.consoleRegisterRows = entries => Object.assign(rows, entries);
context.consoleText = (key, params={}) => (rows[key]?.[1] ?? key).replace(/{{(\w+)}}/g,(_,name)=>params[name] ?? '');
context.consoleLocale = context.useConsoleLocale = ()=>'zh-CN';
context.consoleNumber = value=>new Intl.NumberFormat('zh-CN').format(value);
context.notifications=[];
context.consoleNotify=(key,params,tone)=>context.notifications.push({key,params,tone});
context.useConsoleReadNotice=()=>{};
for(const file of ['quota_locale.js','quota_bulk_panel.js']) vm.runInContext(fs.readFileSync(file,'utf8'),context);
vm.runInContext(fs.readFileSync(process.argv[2],'utf8'),context);
vm.runInContext('usePanelRead = () => ({data:fixtureConnections,pending:false,error:false})',Object.assign(context,{fixtureConnections:connections}));
function render(){index=0;context.fixtureConfig=config;context.fixtureProviderIndex=providerIndex;return vm.runInContext('ManagedPolicyEditor({provider:quotaProviders[fixtureProviderIndex],state:fixtureConfig,refresh:async()=>{counter.refreshes++;},disabled:false})',context);}
function walk(node){if(!node||typeof node!=='object')return [];if(['QuotaCards','QuotaDetailCard'].includes(node.type?.name))return walk(node.type(node.props));return[node,...(node.props?.children??[]).flat(Infinity).flatMap(walk)];}
function button(tree,label){const found=walk(tree).find(n=>n.type==='button'&&n.props.children[0]===label);assert.ok(found,'missing button '+label);return found;}
function choose(tree,id){walk(tree).find(n=>n.type==='select').props.onChange({target:{value:id}});}
function submit(tree){return walk(tree).find(n=>n.type==='form').props.onSubmit({preventDefault(){}});}
(async()=>{
 let tree=render();assert.equal(button(tree,'保存套餐设置').props.disabled,true);
 choose(tree,'a');tree=render();await button(tree,'读取套餐').props.onClick();tree=render();
 assert.equal(button(tree,'保存套餐设置').props.disabled,false);
 assert.equal(walk(tree).filter(n=>n.type==='input'&&n.props.inputMode==='decimal').length,2,'existing lower limits must be preserved');
 assert.equal(walk(tree).some(n=>n.props?.name==='account-id'||n.props?.name==='ledger-path'||n.props?.name==='reservation'),false);
 let drafts=walk(tree).filter(n=>n.type==='input'&&n.props.inputMode==='decimal');
 drafts[0].props.onChange({target:{value:'4.123456789'}});tree=render();
 drafts=walk(tree).filter(n=>n.type==='input'&&n.props.inputMode==='decimal');
 drafts[1].props.onChange({target:{value:'9.987654321'}});tree=render();
 await button(tree,'读取套餐').props.onClick();tree=render();
 drafts=walk(tree).filter(n=>n.type==='input'&&n.props.inputMode==='decimal');
 assert.equal(drafts.length,2,'refresh cleared the lower-limit checkbox');
 assert.equal(drafts[0].props.value,'4.123456789','refresh replaced the five-hour draft');
 assert.equal(drafts[1].props.value,'9.987654321','refresh replaced the weekly draft');
 let input=walk(tree).find(n=>n.type==='input'&&n.props.inputMode==='decimal');
 input.props.onChange({target:{value:'10.000000001'}});tree=render();await submit(tree);tree=render();
 assert.equal(calls.filter(call=>call.path.endsWith('/setup')).length,1,'valid over-cap value was blocked');
 assert.equal(context.notifications.at(-1).key,'quota.savedWarnings');
 assert.equal(context.notifications.at(-1).tone,'warning');
 input=walk(tree).find(n=>n.type==='input'&&n.props.inputMode==='decimal');
 input.props.onChange({target:{value:'4.123456789'}});tree=render();await submit(tree);tree=render();
 let saved=calls.filter(call=>call.path.endsWith('/setup')).at(-1);
 assert.equal(saved.body.limits['five-hour-points'],'4.123456789','decimal precision changed');
 assert.equal(saved.body.connection_id,'a');
 assert.equal('allowed_models' in saved.body,false,'quota setup must inherit model intent rather than rewrite it');
 assert.equal(walk(tree).some(n=>n.type==='fieldset'&&n.props.className==='console-models'),false,'duplicate editable model selection remains in quota setup');
 assert.equal(walk(tree).some(n=>n.props?.children?.includes('套餐设置已保存；服务仍需满足上游状态和用户分配条件。')),true,'saved is incorrectly reported as active');
 deferPreview=true;
 const pending=button(tree,'读取套餐').props.onClick();tree=render();assert.equal(walk(tree).find(n=>n.type==='select').props.disabled,true,'bound quota pool can be switched to another account');choose(tree,'b');tree=render();assert.equal(walk(tree).find(n=>n.type==='select').props.value,'a','bound account changed');connections.selected_connection_id='';tree=render();choose(tree,'b');tree=render();
 resolvePreview({connection_id:'a',verified:true,capacity:{'five-hour-points':'100','weekly-points':'100'},observed_at:new Date().toISOString()});
 await pending;tree=render();assert.equal(button(tree,'保存套餐设置').props.disabled,true,'stale connection response enabled save');
 deferPreview=false;verified=false;
 await button(tree,'读取套餐').props.onClick();tree=render();
 assert.equal(button(tree,'保存套餐设置').props.disabled,true,'unverified upstream enabled setup');
 assert.equal(walk(tree).some(n=>n.props?.children?.includes('暂时无法核验此连接的套餐，尚不能启用额度控制。')),true);
 verified=true;await button(tree,'读取套餐').props.onClick();tree=render();
 const customLabel=walk(tree).find(n=>n.type==='label'&&n.props.children.includes('设置本地上限'));
 customLabel.props.children[0].props.onChange({target:{checked:true}});tree=render();
 let customInput=walk(tree).find(n=>n.type==='input'&&n.props.inputMode==='decimal');
 customInput.props.onChange({target:{value:'3.141592653'}});tree=render();
 await button(tree,'读取套餐').props.onClick();tree=render();
 assert.equal(walk(tree).find(n=>n.type==='input'&&n.props.inputMode==='decimal').props.value,'3.141592653','refresh cleared a new connection draft');
 assert.ok(walk(tree).some(n=>n.props?.['data-inherited-models']),'missing inherited model summary');
 hooks.length=0;index=0;providerIndex=0;calls.length=0;
 config.revision='codex-r1';config.policy={};connections.selected_connection_id='c';
 connections.connections=[{id:'c',label:'Codex 连接',models:['codex-model'],disabled:false}];
 verified=false;tree=render();choose(tree,'c');tree=render();
 assert.equal(walk(tree).some(n=>n.type==='label'&&n.props.children.includes('设置本地上限')),false,'Codex exposes automatic total controls');
 assert.equal(walk(tree).find(n=>n.type==='input'&&n.props.name==='weekly-credits').props.value,'','Codex budget was inferred');
 assert.equal(button(tree,'保存周预算').props.disabled,false,'unverified status blocked local budget entry');
 await submit(tree);assert.equal(calls.length,0,'empty Codex budget reached setup');
 for(const invalid of ['0','-1','1.0000000001']){
   walk(tree).find(n=>n.type==='input'&&n.props.name==='weekly-credits').props.onChange({target:{value:invalid}});tree=render();
   await submit(tree);tree=render();assert.equal(calls.length,0,'invalid Codex weekly budget reached setup');
 }
 walk(tree).find(n=>n.type==='input'&&n.props.name==='weekly-credits').props.onChange({target:{value:'123.123456789'}});tree=render();
 await submit(tree);tree=render();
 let codexSaved=calls.find(call=>call.path.endsWith('/setup'));
 assert.equal(codexSaved.body.limits['weekly-credits'],'123.123456789','manual Codex weekly budget lost precision');
 assert.equal(codexSaved.body.connection_id,'c');
 assert.equal(calls.some(call=>call.path.endsWith('/preview')),false,'Codex save required an upstream capacity probe');
 assert.equal(walk(tree).some(n=>n.props?.children?.includes('本地周预算已保存；上游状态未就绪时，调用仍保持暂停。')),true,'manual save claimed active status');
 await button(tree,'刷新上游状态').props.onClick();tree=render();
 assert.equal(button(tree,'保存周预算').props.disabled,false,'unknown Codex status disabled local budget save');
 assert.equal(walk(tree).find(n=>n.type==='input'&&n.props.name==='weekly-credits').props.value,'123.123456789','status refresh replaced manual weekly budget');
 verified=true;await button(tree,'刷新上游状态').props.onClick();tree=render();
 assert.equal(walk(tree).find(n=>n.type==='input'&&n.props.name==='weekly-credits').props.value,'123.123456789','verified status inferred a different budget');
 const resetRow=walk(tree).find(n=>n.props?.['data-quota-row']==='reset');
 assert.equal(walk(resetRow).filter(n=>n.type==='time'&&Date.parse(n.props.dateTime)>Date.now()).length,1,'Codex reset is not a semantic time value');
 for(const outcome of ['saved','rejected']){
   hooks.length=0;index=0;config.revision='before-late-'+outcome;config.policy={'weekly-credits':'10'};
   context.counter.unmounted=false;context.counter.lateWrites=0;context.counter.refreshes=0;
   tree=render();choose(tree,'c');tree=render();
   walk(tree).find(n=>n.type==='input'&&n.props.name==='weekly-credits').props.onChange({target:{value:'17.123456789'}});tree=render();
   deferSetup=true;const pendingSave=submit(tree);
   assert.equal(typeof context.cleanup,'function');context.counter.unmounted=true;context.cleanup();
   if(outcome==='saved')resolveSetup();else rejectSetup(Error('late network failure'));
   await pendingSave;
   assert.equal(context.counter.refreshes,0,'old provider refreshed after editor unmount');
   assert.equal(context.counter.lateWrites,0,'late setup response/catch/finally changed unmounted editor state');
   deferSetup=false;context.counter.unmounted=false;hooks.length=0;index=0;
   tree=render();choose(tree,'c');tree=render();
   assert.equal(walk(tree).find(n=>n.type==='input'&&n.props.name==='weekly-credits').props.value,outcome==='saved'?'17.123456789':'10','returning to provider hid the actual persisted budget');
 }
})().catch(error=>{console.error(error);process.exitCode=1;});
`
	dir := t.TempDir()
	path := filepath.Join(dir, "quota-setup.cjs")
	if err := os.WriteFile(path, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("client_quota_panel.js")
	if err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(node, path, script).CombinedOutput(); err != nil {
		t.Fatalf("connection setup interaction failed: %v\n%s", err, output)
	}
}

func TestGLMModelAccessHasSingleEditableIntentAndRateFallback(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node unavailable")
	}
	fixture := `const assert=require('node:assert/strict'),vm=require('node:vm'),fs=require('node:fs');
 const hooks=[];let index=0,writes=[],reads=[];
 const data={revision:'r1',policy_configured:true,enabled_models:['glm-5.3'],models:[
  {name:'glm-5.3',enabled:true,priced:true},{name:'glm-5.4',enabled:false,priced:false}],
  available_models:['glm-5.3'],snapshot:{catalog:{source:'https://docs.bigmodel.cn/cn/coding-plan/overview.md',updated_at:'2026-11-24T00:00:00Z'},bootstrap:true}};
 const context={console,Intl,Date,URLSearchParams,BigInt,Set,Yi:'link',historyStamp:x=>x,
  consoleRegisterRows(){},consoleText:x=>x,consoleNotify:(...x)=>context.notifications.push(x),notifications:[],
  y:{createElement:(type,props,...children)=>({type,props:{...props,children}}),
   useState(initial){const k=index++;if(!(k in hooks))hooks[k]=typeof initial==='function'?initial():initial;return[hooks[k],v=>{hooks[k]=typeof v==='function'?v(hooks[k]):v}];},
   useRef(value){const k=index++;return hooks[k]??(hooks[k]={current:value})},useEffect(){}},
  Gp:base=>base+'/models',Xp:()=>false,Lp:result=>String(result.statusCode),Pp:body=>body,
  Rp:{request:async()=>({statusCode:context.probeCode,body:[{name:'live-model'}]})},
  op:{patch:async(path,body)=>writes.push({path,body}),post:async(path)=>writes.push(path),
    get:async path=>{reads.push(path);return data}}};
 vm.createContext(context);vm.runInContext(fs.readFileSync(process.argv[2],'utf8'),context);
 const patchSource=fs.readFileSync('client_quota_panel.go','utf8');
 const matching=[...patchSource.matchAll(/async fetchModelsViaApiCall\([^\n]*?return Pp\(s\.body\?\?s\.bodyText,\{dedupe:!0\}\)/g)];
 assert.equal(matching.length,2,'expected original and patched probe functions');
 vm.runInContext('const probe=({'+matching[1][0]+'}}).fetchModelsViaApiCall',context);
 context.models=data.models;
 function render(){index=0;return vm.runInContext('GLMProviderModelReadiness({models})',context)}
 function walk(n){if(!n||typeof n!=='object')return [];return[n,...(n.props?.children??[]).flat(Infinity).flatMap(walk)]}
 (async()=>{
  let tree=render();assert.equal(walk(tree).filter(n=>n.type==='input').length,0,'quota policy duplicates connection model editing');
  assert.ok(walk(tree).some(n=>n.type==='link'&&n.props.to==='/ai-providers'),'missing authoritative connection model editor');
  assert.equal(writes.length,0,'viewing rate status changed model policy');
  const probeGLM=()=>vm.runInContext('probe(panelGLMCodingBase,"")',context);
  context.probeCode=200;
  assert.equal((await probeGLM())[0].name,'live-model');
  assert.equal(reads.length,0,'live model discovery unnecessarily loaded the rate catalog');
  context.probeCode=404;
  const models=await probeGLM();assert.equal(models.length,1);assert.equal(models[0].name,'glm-5.3');
  assert.deepEqual(reads,['/provider-quota-policies/glm-coding-plan/rates']);
  context.probeCode=401;
  await assert.rejects(probeGLM(),/401/);
  assert.equal(reads.length,1,'credential rejection was hidden by a rate fallback');
  assert.equal(writes.length,0,'model discovery performed a rate mutation');
  assert.ok(context.notifications.some(n=>n[0]==='rates.documentModels'),'document source not disclosed');
 })().catch(e=>{console.error(e);process.exitCode=1});`
	path := filepath.Join(t.TempDir(), "glm-model-access.cjs")
	if err := os.WriteFile(path, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("client_quota_panel.js")
	if err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(node, path, script).CombinedOutput(); err != nil {
		t.Fatalf("GLM model access failed: %v\n%s", err, output)
	}
}

func TestManagedQuotaUXBindingAndUpstreamRefresh(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is unavailable for embedded JavaScript interaction checks")
	}
	fixture := `
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const hooks = []; let index = 0;
let effects = [];
const blank = new Proxy({}, {get: () => ''});
const posts = [];
let postImpl = async () => ({refreshed: true});
let policyRefreshCount = 0, catalogRefreshCount = 0;
let currentData = {};
const providers = [
  {id: 'deepseek', kind: 'deepseek', tab: 'DeepSeek', name: 'DeepSeek', icon: 'D', unit: 'CNY',
    fields: [['limit-cny', 'limit-cny', 'quota.lifetime_limit_cny']], entries: [{disabled: false, connections: [true]}]},
  {id: 'codex-pool-business', kind: 'codex', tab: 'codex', name: 'Codex Business', icon: 'C', unit: 'Credits',
    connectionId: 'codex-biz.json', fields: [['weekly-credits', 'weekly-credits', 'quota.weekly_limit_credits']], entries: []}
];
const context = {
  Intl, URLSearchParams, BigInt, Date, Set, Map, console,
  window: {location: {hash: '#/quota?provider=deepseek&view=overall'}, dispatchEvent(){}},
  CustomEvent: class CustomEvent { constructor(type) { this.type = type; } },
  dr: () => ({search: context.window.location.hash.split('?')[1] ?? ''}),
  mr: () => path => { context.window.location.hash = '#' + path; },
  Om: fn => fn({connectionStatus: 'connected'}),
  ng(){}, Yi: 'link', E9: blank, eN: blank, PN: blank, tN: blank,
  historyStamp: value => value || '—',
  op: {
    post: async (path, body) => {
      posts.push({path, body});
      return postImpl(path, body);
    }
  },
  y: {
    Fragment: 'fragment',
    createElement: (type, props, ...children) => ({type, props: {...props, children}}),
    useState(initial) {
      const key = index++;
      if (!(key in hooks)) hooks[key] = typeof initial === 'function' ? initial() : initial;
      return [hooks[key], value => { hooks[key] = typeof value === 'function' ? value(hooks[key]) : value; }];
    },
    useRef(value) { const key = index++; return hooks[key] ?? (hooks[key] = {current: value}); },
    useEffect(fn, deps) {
      const key = index++;
      const prev = hooks[key];
      const changed = !prev || !deps || deps.length !== prev.length || deps.some((d, i) => !Object.is(d, prev[i]));
      hooks[key] = deps;
      if (changed) effects.push(fn);
    },
    useCallback: fn => fn
  }
};
vm.createContext(context);
const rows = {};
context.consoleRegisterRows = entries => Object.assign(rows, entries);
context.consoleText = (key, params={}) => (rows[key]?.[1] ?? key).replace(/{{(\w+)}}/g, (_, name) => params[name] ?? '');
context.consoleLocale = context.useConsoleLocale = () => 'zh-CN';
context.consoleNumber = value => new Intl.NumberFormat('zh-CN').format(value);
context.consoleNotify = () => {};
context.useConsoleReadNotice = () => {};
for (const file of ['quota_locale.js', 'quota_bulk_panel.js', 'provider_catalog.js']) {
  vm.runInContext(fs.readFileSync(file, 'utf8'), context);
}
vm.runInContext(fs.readFileSync(process.argv[2], 'utf8'), context);
vm.runInContext('useProviderCatalog = () => ({providers: fixtureProviders, runtime: {}, pending: false, error: false, refresh: () => { fixtureCatalogRefresh(); }});',
  Object.assign(context, {fixtureProviders: providers, fixtureCatalogRefresh: () => { catalogRefreshCount++; }}));
vm.runInContext('usePanelRead = (path) => ({pending: false, error: false, refresh: async () => { fixturePolicyRefresh(); return fixtureData(); }, data: fixtureData()});',
  Object.assign(context, {fixtureData: () => currentData, fixturePolicyRefresh: () => { policyRefreshCount++; }}));

function expand(value) {
  if (Array.isArray(value)) return value.flatMap(expand);
  if (!value || typeof value !== 'object') return value;
  if (typeof value.type === 'function' && ['QuotaSummaryBar', 'PanelRefresh', 'ManagedQuotaSummary', 'QuotaCards', 'QuotaDetailCard', 'PanelSection', 'PanelNote'].includes(value.type.name)) {
    return expand(value.type(value.props));
  }
  return {...value, props: {...value.props, children: expand(value.props?.children)}};
}
function walk(node) {
  if (Array.isArray(node)) return node.flatMap(walk);
  if (!node || typeof node !== 'object') return [];
  return [node, ...walk(node.props?.children)];
}
function text(node) {
  if (Array.isArray(node)) return node.map(text).join('');
  return node && typeof node === 'object' ? text(node.props?.children) : node == null ? '' : String(node);
}
function renderPage() {
  index = 0; effects = [];
  const tree = vm.runInContext('PanelManagedQuotaPage()', context);
  const pending = effects; effects = [];
  for (const fn of pending) fn();
  return tree;
}

(async () => {
  // 1. Unbound DeepSeek with configured_connections must show connection label + unbound suffix (NOT 未提供) and 绑定并启用额度 CTA.
  currentData = {
    provider: 'deepseek',
    revision: 'r1',
    active: false,
    policy: {},
    configured_connections: [
      {id: 'openai-compatible:deepseek:0', label: 'DeepSeek 主账号', models: ['deepseek-chat'], disabled: false, selected: false}
    ],
    clients: [],
    summary: {},
    upstream: {}
  };
  let tree = renderPage();
  let summaryNode = walk(tree).find(n => n.type?.name === 'QuotaSummaryBar');
  assert.ok(summaryNode, 'QuotaSummaryBar must render for DeepSeek');
  assert.equal(summaryNode.props.connectionLabel, 'DeepSeek 主账号 · 已配置凭证 · 待绑定额度');
  assert.ok(!summaryNode.props.connectionLabel.includes('未提供'), 'configured DeepSeek must never display 未提供');
  const expandedSummary = expand(summaryNode);
  const summaryButtons = walk(expandedSummary).filter(n => n.type === 'button');
  assert.deepEqual(summaryButtons.map(b => text(b)), ['刷新额度', '绑定并启用额度']);
  assert.ok(text(expandedSummary).includes('已检测到已配置的上游连接，点击「绑定并启用额度」读取套餐/余额并启用额度控制。'));
  const expandedPage = expand(tree);
  const connRow = walk(expandedPage).find(n => n.props?.['data-quota-row'] === 'connection');
  assert.ok(text(connRow).includes('DeepSeek 主账号 · 已配置凭证 · 待绑定额度'));

  // Clicking 刷新额度 when unbound reloads policy/catalog without calling refresh-upstream.
  await summaryButtons[0].props.onClick();
  assert.equal(posts.length, 0, 'unbound provider refresh must not post refresh-upstream');
  assert.equal(policyRefreshCount, 1);
  assert.equal(catalogRefreshCount, 1);

  // Fallback to catalog connection when configured_connections is empty.
  currentData = {...currentData, configured_connections: []};
  tree = renderPage();
  summaryNode = walk(tree).find(n => n.type?.name === 'QuotaSummaryBar');
  assert.equal(summaryNode.props.connectionLabel, 'DeepSeek · 已配置凭证 · 待绑定额度');

  // 2. Bound Codex with unset weekly budget shows codexBudgetRequired guidance and runs live refresh-upstream.
  context.window.location.hash = '#/quota?provider=codex-pool-business&view=overall';
  currentData = {
    provider: 'codex-pool-business',
    revision: 'r2',
    active: false,
    policy: {'account-id': 'codex-biz.json'},
    configured_connections: [
      {id: 'codex-biz.json', label: 'business@example.com', models: ['gpt-5'], disabled: false, selected: true}
    ],
    clients: [],
    summary: {},
    upstream: {}
  };
  tree = renderPage();
  summaryNode = walk(tree).find(n => n.type?.name === 'QuotaSummaryBar');
  assert.equal(summaryNode.props.connectionLabel, 'business@example.com');
  let expandedCodex = expand(summaryNode);
  let codexButtons = walk(expandedCodex).filter(n => n.type === 'button');
  assert.deepEqual(codexButtons.map(b => text(b)), ['刷新额度', '编辑上限与策略']);
  assert.ok(text(expandedCodex).includes('OAuth 连接已就绪，请点击「编辑上限与策略」设置每周预算（Credits）以启用额度控制。'));

  // Clicking 刷新额度 on a bound provider posts {operation: "refresh-upstream"} and surfaces refresh_error inline.
  postImpl = async () => ({refreshed: false, refresh_error: 'upstream 401 invalid token'});
  await codexButtons[0].props.onClick();
  assert.equal(posts.length, 1);
  assert.equal(posts[0].path, '/provider-quota-policies/codex-pool-business/setup');
  assert.deepEqual(JSON.parse(JSON.stringify(posts[0].body)), {operation: 'refresh-upstream'});
  tree = renderPage();
  assert.ok(text(expand(walk(tree).find(n => n.type?.name === 'QuotaSummaryBar'))).includes('upstream 401 invalid token'));

  // Successful refresh clears the upstream notice.
  postImpl = async () => ({refreshed: true});
  codexButtons = walk(expand(walk(tree).find(n => n.type?.name === 'QuotaSummaryBar'))).filter(n => n.type === 'button');
  await codexButtons[0].props.onClick();
  tree = renderPage();
  assert.ok(!text(expand(walk(tree).find(n => n.type?.name === 'QuotaSummaryBar'))).includes('upstream 401 invalid token'));

  // Request throw surfaces error inline, and switching providers clears upstreamNotice.
  postImpl = async () => { throw {data: {error: 'upstream gateway 502'}}; };
  codexButtons = walk(expand(walk(tree).find(n => n.type?.name === 'QuotaSummaryBar'))).filter(n => n.type === 'button');
  await codexButtons[0].props.onClick();
  tree = renderPage();
  assert.ok(text(expand(walk(tree).find(n => n.type?.name === 'QuotaSummaryBar'))).includes('upstream gateway 502'));
  context.window.location.hash = '#/quota?provider=deepseek&view=overall';
  currentData = {provider: 'deepseek', revision: 'r1', active: false, policy: {}, configured_connections: [], clients: [], summary: {}, upstream: {}};
  renderPage(); // runs providerID change effect to reset upstreamNotice
  tree = renderPage();
  assert.ok(!text(expand(walk(tree).find(n => n.type?.name === 'QuotaSummaryBar'))).includes('upstream gateway 502'));

  // 3. ManagedPolicyEditor auto-previews once when opened inSheet for DeepSeek (non-Codex).
  hooks.length = 0; index = 0; posts.length = 0;
  postImpl = async (path, body) => ({
    connection_id: body.connection_id,
    verified: true,
    allowed: true,
    capacity: {'balance-cny': '88.5', 'limit-cny': '88.5'},
    observed_at: new Date().toISOString()
  });
  currentData = {
    selected_connection_id: '',
    connections: [{id: 'ds-conn-1', label: 'DeepSeek 主账号', models: ['deepseek-chat'], disabled: false}]
  };
  context.editorProps = {
    provider: providers[0],
    state: {revision: 'r1', policy: {}},
    refresh: async () => {},
    disabled: false,
    inSheet: true,
    onClose: () => {}
  };
  function renderEditor() {
    index = 0; effects = [];
    const out = vm.runInContext('ManagedPolicyEditor(editorProps)', context);
    const pending = effects; effects = [];
    for (const fn of pending) fn();
    return out;
  }
  renderEditor(); // initial render selects ds-conn-1 via useEffect
  renderEditor(); // next render has connectionID='ds-conn-1' and auto-triggers preview
  await new Promise(setImmediate);
  const editorTree = renderEditor();
  const previewCalls = posts.filter(p => p.path === '/provider-quota-policies/deepseek/preview');
  assert.equal(previewCalls.length, 1, 'opening sheet for DeepSeek must auto-preview once');
  assert.equal(previewCalls[0].body.connection_id, 'ds-conn-1');
  const saveButton = walk(editorTree).find(n => n.type === 'button' && n.props.type === 'submit');
  assert.equal(saveButton.props.disabled, false, 'auto-preview must make Save immediately clickable in one click');

  // 4. ManagedPolicyEditor renders notice.detail inline alongside translated error text when setup fails with HTTP 409.
  const bindingDetail = 'deepseek quota account, pool and journal binding cannot change while the previous ledger is nonempty; verified migration is required';
  postImpl = async () => { throw {status: 409, data: {code: 'quota.binding_conflict', error: bindingDetail}}; };
  const editorForm = walk(editorTree).find(n => n.type === 'form');
  await editorForm.props.onSubmit({preventDefault(){}});
  const failedTree = renderEditor();
  const errorNote = walk(failedTree).find(n => n.type?.name === 'PanelNote' && n.props.error);
  assert.ok(errorNote, 'error PanelNote must render when setup save fails');
  const noteText = text(errorNote);
  assert.ok(noteText.includes(context.consoleText('quota.review_the_previous_ledger_and_confirm_migration_to_resume_requests')), 'missing binding conflict message in PanelNote: ' + noteText);
  assert.ok(noteText.includes(bindingDetail), 'PanelNote must surface exact rejection detail inline: ' + noteText);

  // 5. quotaMessage surfaces DeepSeek holiday calendar and stale upstream reasons instead of masking them behind generic quota.not_ready.
  const genericNotReady = context.consoleText('quota.finish_package_setup_to_enable_quota_enforcement');
  const calendarMsg = vm.runInContext('quotaMessage("DeepSeek holiday calendar does not cover the current dispatch time", "quota.not_ready")', context);
  assert.equal(calendarMsg, context.consoleText('quota.deepseekCalendarMissing'));
  assert.notEqual(calendarMsg, genericNotReady);
  const upstreamNotReadyMsg = vm.runInContext('quotaMessage("upstream status is unverified, expired or restricted", "quota.not_ready")', context);
  assert.equal(upstreamNotReadyMsg, context.consoleText('quota.upstream_status_is_unverified_refresh_the_status_or_check_the_connection'));
  assert.notEqual(upstreamNotReadyMsg, genericNotReady);
  const disabledNotReadyMsg = vm.runInContext('quotaMessage("managed quota plugin is disabled", "quota.not_ready")', context);
  assert.equal(disabledNotReadyMsg, genericNotReady);
})().catch(error => { console.error(error); process.exitCode = 1; });
`
	dir := t.TempDir()
	path := filepath.Join(dir, "quota-ux-binding-refresh.cjs")
	if err := os.WriteFile(path, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("client_quota_panel.js")
	if err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(node, path, script).CombinedOutput(); err != nil {
		t.Fatalf("quota UX binding & refresh interaction failed: %v\n%s", err, output)
	}
}
