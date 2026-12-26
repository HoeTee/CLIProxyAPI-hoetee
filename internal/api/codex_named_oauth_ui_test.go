package api

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexOAuthUsesStandardLoginAction(t *testing.T) {
	for _, patch := range codexOAuthPanelPatches {
		if strings.Contains(patch.replacement, "extra:n.id===`codex`") {
			t.Fatal("Codex OAuth login still redirects to Plan settings instead of the standard login action")
		}
	}
}

func TestCodexOAuthPatchesPlacePlanLoginAfterProviderSections(t *testing.T) {
	panel, err := os.ReadFile(filepath.Join("..", "..", "static", "management.html"))
	if err != nil {
		t.Fatalf("read management.html: %v", err)
	}
	original := panel
	for i, patch := range codexOAuthPanelPatches {
		marker := []byte(patch.marker)
		if count := bytes.Count(original, marker); count != 1 {
			t.Fatalf("codexOAuthPanelPatches[%d] matched original %d times (want 1)", i, count)
		}
		if count := bytes.Count(panel, marker); count != 1 {
			t.Fatalf("codexOAuthPanelPatches[%d] matched %d times (want 1)", i, count)
		}
		panel = bytes.Replace(panel, marker, []byte(patch.replacement), 1)
	}
	patched := string(panel)
	start := strings.Index(patched, "function mA(")
	end := strings.Index(patched, "function hA(")
	if start < 0 || end < start {
		t.Fatal("missing auth card")
	}
	card := patched[start:end]
	if strings.Count(card, "OAuthCredentialAction") != 1 || !strings.Contains(card, "n.reauthorize_supported?(0,H.jsx)(OAuthCredentialAction") || !strings.Contains(card, "):w&&(0,H.jsx)(U,") || strings.Contains(card, "oauth.reauthorize") {
		t.Fatal("expected one smart credential action instead of two adjacent buttons")
	}
	quotaStart := strings.Index(patched, "function iA(")
	quotaEnd := strings.Index(patched, "var aA=")
	if quotaStart < 0 || quotaEnd < quotaStart {
		t.Fatal("missing AuthFileQuota component")
	}
	quotaCard := patched[quotaStart:quotaEnd]
	if strings.Count(quotaCard, "AuthFileQuotaActions") != 1 || strings.Contains(quotaCard, "b||n===`devin`") {
		t.Fatal("expected AuthFileQuota to render AuthFileQuotaActions for all providers instead of devin-only")
	}
	rmStart := strings.Index(patched, "function RM(")
	if rmStart < 0 {
		t.Fatal("function RM not found in patched management.html")
	}
	rmEnd := strings.Index(patched[rmStart:], "var zM=")
	if rmEnd < 0 {
		t.Fatal("end of RM component not found in patched management.html")
	}
	rmBody := patched[rmStart : rmStart+rmEnd]
	for _, fragment := range []string{
		"o.state&&(o.polling||n.id===`devin`)", "onClick:()=>C(n.id)", "Wy.cancelSession(n,i.signal)",
		"cancelSession:(e,t)=>op.delete(`/oauth-session`,{params:{state:e}",
		"invalidateModels:P}=cj()", "useOAuthFileInvalidation(P)", "rj=(e,t)=>{e(t),wm.getState().clearQuotaCache(t)}",
		"e.upstream_id&&e.upstream_id!==e.id", "consoleText(`providers.upstreamModelID`),` `,e.upstream_id",
		"if(modelToOption)e=e.map(modelToOption)",
	} {
		if !strings.Contains(patched, fragment) {
			t.Fatalf("missing pinned host behavior %q", fragment)
		}
	}
	between := func(source, start, end string) string {
		t.Helper()
		_, after, found := strings.Cut(source, start)
		code, complete, ok := strings.Cut(after, end)
		if !found || !ok || complete == "" {
			t.Fatalf("missing pinned code between %q and %q", start, end)
		}
		return code
	}
	runOAuthOnboardingUIFixture(t, `
const assert=require("node:assert/strict");
function vM(`+between(patched, "function vM(", "function yM(")+`
const timers=new Map(),EM=5000,d={current:vM({
  setTimeout(fn,ms){timers.set(fn,ms);return fn},clearTimeout(fn){timers.delete(fn)}
})};
let a={},cancelled;
const o=fn=>{a=fn(a)},v=(id,patch)=>{a[id]={...a[id],...patch}},aj=()=>{},r=()=>{},consoleText=k=>k;
const Wy={cancelSession:async state=>{cancelled=state;return {cancelled:true}}};
const oauthDirectory={},oauthProviderDraftIssue=()=>"",startOAuthProviderAuth=async()=>({state:"next",url:"authorize"});
const b=e=>{d.current.get(e)?.invalidate()`+between(rmBody, ",b=e=>{d.current.get(e)?.invalidate()", ",T=async t=>")+`;
(async()=>{
 x("codex");v("codex",{providerResult:{authID:"first.json"}});
 const [[stale,delay]]=timers;
 assert.equal(delay,5000);
 await w("codex");
 assert.equal(timers.size,0);
 assert.equal(a.codex.providerResult,undefined);
 v("codex",{providerName:"Second"});
 stale();
 assert.equal(a.codex.providerName,"Second");
 v("codex",{providerResult:{authID:"old-setup.json"}});
 await w("codex");
 assert.equal(a.codex.providerResult,undefined);
 assert.equal(a.codex.polling,true);
 await C("codex");
 assert.equal(cancelled,"next");
 assert.equal(timers.size,0);
 assert.deepEqual(a.codex,{});
})().catch(error=>{console.error(error);process.exitCode=1});
`)
	featuredIdx := strings.Index(rmBody, "j.map(e=>A(e,!0))")
	standardIdx := strings.Index(rmBody, "M.map(e=>A(e))")
	planIdx := strings.Index(rmBody, "PlanOAuthLogin")
	if featuredIdx < 0 || standardIdx < 0 || planIdx < 0 {
		t.Fatalf("missing expected OAuth page sections (featured=%d standard=%d plan=%d)", featuredIdx, standardIdx, planIdx)
	}
	if !(featuredIdx < standardIdx && standardIdx < planIdx) {
		t.Fatalf("PlanOAuthLogin must appear after featured and standard OAuth provider sections (featured=%d standard=%d plan=%d)", featuredIdx, standardIdx, planIdx)
	}
}

func TestConsolePanelCSSThemesOAuthFeaturedCards(t *testing.T) {
	css := string(consolePanelCSS)
	if strings.Contains(strings.ToLower(css), "#1783ff") {
		t.Fatal("console_panel.css must not use hardcoded #1783ff blue")
	}
	requiredSnippets := []string{
		".console-oauth-advanced-plan",
		`.console-oauth-onboarding [class*="OAuthPage-module__featuredCard"]`,
		`.console-oauth-onboarding [class*="OAuthPage-module__featuredCard"] .btn-primary`,
		`.console-oauth-onboarding [class*="OAuthPage-module__featuredCard"] [class*="OAuthPage-module__cardTitleIcon"]`,
		`.console-oauth-onboarding [class*="OAuthPage-module__recommendedBadge"]`,
	}
	for _, snippet := range requiredSnippets {
		if !strings.Contains(css, snippet) {
			t.Fatalf("console_panel.css missing expected selector %q", snippet)
		}
	}
	featuredStart := strings.Index(css, `.console-oauth-onboarding [class*="OAuthPage-module__featuredCard"]`)
	featuredSection := css[featuredStart:]
	for _, token := range []string{"--console-accent", "--console-action", "--console-border"} {
		if !strings.Contains(featuredSection, token) {
			t.Fatalf("featured card CSS override missing console theme token %q", token)
		}
	}
}

func TestNamedCodexOAuthProviderCatalog(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is unavailable for embedded JavaScript interaction checks")
	}
	fixture := `
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const context = vm.createContext({consoleRegisterRows(){},consoleText:key=>key});
vm.runInContext(fs.readFileSync('client_quota_panel.js','utf8'),context);
vm.runInContext(fs.readFileSync('provider_catalog.js','utf8'),context);
const pools = [
 {id:'codex-pool-personal',kind:'codex',name:'个人工作区',connection_id:'personal.json'},
 {id:'codex-pool-business',kind:'codex',name:'Business 工作区',connection_id:'business.json'}
];
context.pools=pools;
context.registered=pools.map(pool=>({id:pool.id,name:pool.name,protocol:'codex',unit:'credits',credentials:[{kind:'oauth',disabled:pool.id===pools[0].id}]}));
const selected=vm.runInContext('buildProviderCatalog([],[],pools,registered)',context);
assert.equal(selected.length,2,'named OAuth pools were omitted from the configured provider tabs');
assert.deepEqual(Array.from(selected,p=>[p.id,p.name,p.kind,p.connectionId]),pools.map(p=>[p.id,p.name,p.kind,p.connection_id]));
assert.ok(selected.every(p=>p.fields[0][0]==='weekly-credits'),'named Codex pools lost their quota controls');
assert.equal(vm.runInContext('quotaProviderKind({id:"codex-pool-personal",kind:"codex"})',context),'codex');
assert.equal(vm.runInContext('quotaPolicyKey({id:"codex-pool-personal",kind:"codex",historyId:"codex",tab:"Personal"})',context),'codex');
assert.ok(selected.every(p=>p.historyId===p.id),'named pools lost their independent history scopes');
context.renamed=[{...pools[0],name:'Changed personal name'},pools[1]];
context.registered[0].name=context.renamed[0].name;
const renamed=vm.runInContext('buildProviderCatalog([],[],renamed,registered)',context);
assert.equal(renamed[0].id,'codex-pool-personal');
assert.equal(renamed[0].name,'Changed personal name');
context.root=[{id:'codex',kind:'codex',name:'Existing Business budget',connection_id:'business.json'}];
assert.equal(vm.runInContext('buildProviderCatalog([],[],root,[{id:"codex",credentials:[{}]}])[0].name',context),'Existing Business budget');
assert.equal(vm.runInContext('buildProviderCatalog([],[],null).length',context),0);
context.registered.shift();
const afterDelete=vm.runInContext('buildProviderCatalog([],[],renamed,registered)',context);
assert.deepEqual(Array.from(afterDelete,p=>[p.id,p.billingUnit]),[[pools[1].id,'credits']]);
`
	if output, err := exec.Command(node, "-e", fixture).CombinedOutput(); err != nil {
		t.Fatalf("named Codex OAuth catalog failed: %v\n%s", err, output)
	}
}

func TestNamedCodexOAuthLiveQuota(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is unavailable for embedded JavaScript interaction checks")
	}
	fixture := `
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
let hooks=[],index=0,effects=[],calls=[],refreshes=0,duplicate=false;
const rows={'quota.codexRemainingPct':['','剩余 {{percent}}%'],'quota.codexUsedPct':['','已用 {{percent}}%']};
const source={selected_connection_id:'business.json',connections:[{id:'business.json',label:'Business',models:[],disabled:false}]};
const state={revision:'r1',policy:{'account-id':'business.json','pool-id':'business-pool','weekly-credits':'10'},
 upstream:{account_id:'business.json',pool_id:'business-pool',source:'official-quota',observed_at:new Date().toISOString(),weekly_reset:'2026-11-30T05:14:09Z',weekly_used_percent:'6',allowed:true}};
const context={console,Intl,Date,URLSearchParams,BigInt,Yi:'link',counter:{previews:0},consoleRegisterRows:values=>Object.assign(rows,values),
 consoleText:(key,params={})=>(rows[key]?.[1]??key).replace(/{{(\w+)}}/g,(_,name)=>params[name]??''),
 consoleNumber:(n,o)=>new Intl.NumberFormat('zh-CN',o).format(n),consoleLocale:()=>'zh-CN',useConsoleLocale(){},useConsoleReadNotice(){},consoleNotify(){},historyStamp:v=>v||'—',
 y:{Fragment:'fragment',createElement:(type,props,...children)=>({type,props:{...props,children}}),
 useState(initial){const key=index++;if(!(key in hooks))hooks[key]=typeof initial==='function'?initial():initial;return[hooks[key],v=>{hooks[key]=typeof v==='function'?v(hooks[key]):v;}];},
 useRef(value){const key=index++;return hooks[key]??(hooks[key]={current:value});},
 useEffect(run,deps){const key=index++,old=hooks[key];if(!old||deps.some((v,i)=>!Object.is(v,old.deps[i])))effects.push(()=>{old?.cleanup?.();hooks[key]={deps,cleanup:run()};});}},
 op:{get:async()=>({prefix:"",excluded_models:[]}),post:async(path,body)=>{calls.push({path,body});if(path.endsWith('/preview')){context.counter.previews++;return {connection_id:body.connection_id,verified:true,allowed:true,weekly_used_percent:'35',observed_at:new Date().toISOString(),weekly_reset:'2026-11-30T05:14:09Z'};}if(duplicate)throw {data:{error:'provider name already exists'}};return {saved:true};},
 patch:async(path,body)=>{calls.push({path,body});return {saved:true};}}
};
vm.createContext(context);
for(const file of ['quota_locale.js','quota_bulk_panel.js','client_quota_panel.js','client_management_panel.js'])vm.runInContext(fs.readFileSync(file,'utf8'),context);
context.source=source;
vm.runInContext('usePanelRead=()=>({data:source,pending:false,error:false})',context);
function render(code){index=0;const tree=vm.runInContext(code,context);const pending=effects;effects=[];for(const effect of pending)effect();return tree;}
function walk(node){if(!node||typeof node!=='object')return[];if(['QuotaCards','QuotaDetailCard'].includes(node.type?.name))return walk(node.type(node.props));return[node,...[...(node.props?.children??[]),node.props?.action,node.props?.actions].flat(Infinity).flatMap(walk)];}
const text=tree=>walk(tree).flatMap(n=>(n.props?.children??[]).flat(Infinity)).filter(v=>typeof v==='string').join(' ');
const input=tree=>walk(tree).find(n=>n.type==='input'&&n.props.name==='provider-name');
const submit=tree=>walk(tree).find(n=>n.type==='form').props.onSubmit({preventDefault(){}});
(async()=>{
 let tree;
 context.quotaState=state;
 context.quotaProvider={id:'codex-pool-business',kind:'codex',name:'Business Codex',connectionId:'business.json',fields:[['weekly-credits','weekly-credits','Weekly Credits']]};
 const quota=()=>render('ManagedPolicyEditor({provider:quotaProvider,state:quotaState,refresh:async()=>{},disabled:false})');
 quota();tree=quota();
 assert.equal(context.counter.previews,0,'known monitored state caused a second official query');
 assert.ok(walk(tree).some(n=>n.type==='strong'&&n.props.children[0].includes('94')),'official quota required a manual click');
 const budget=()=>walk(quota()).find(n=>n.type==='input'&&n.props.name==='weekly-credits');
 budget().props.onChange({target:{value:'37.123456789'}});
 state.upstream={...state.upstream,weekly_used_percent:'20'};state.policy['weekly-credits']='11';
 tree=quota();assert.equal(budget().props.value,'37.123456789','polling overwrote the edited local budget');
 assert.ok(walk(tree).some(n=>n.type==='strong'&&n.props.children[0].includes('80')),'monitored percentage did not update');
 assert.ok(text(tree).includes('100–200 Credits'),'starter range was hidden before a manual refresh');
 state.upstream={...state.upstream,weekly_used_percent:'16',used_percent:100,allowed:false};
 tree=quota();
 assert.ok(walk(tree).some(n=>n.type==='strong'&&n.props.children[0].includes('84')),'blocked other window hid remaining weekly quota');
 assert.ok(text(tree).includes('其他官方限额窗口已用 100%'),'blocked nonweekly window was hidden behind the weekly remaining percentage');
 assert.ok(text(tree).includes('官方仍限制调用，本地 Credits 不会恢复上游额度'),'other-window restriction was not explained');
 assert.equal(budget().props.value,'37.123456789','upstream restriction changed the local budget draft');
 context.other='personal.json';
 assert.equal(vm.runInContext('codexQuotaSnapshot(quotaState,other,other)',context),null,'a changed selected connection reused the previous account snapshot');
 assert.equal(vm.runInContext('codexQuotaSnapshot(quotaState,"business.json","personal.json")',context),null,'another connection reused the Business quota');
 const wrong={...state,upstream:{...state.upstream,account_id:'personal.json'}};context.wrong=wrong;
 assert.equal(vm.runInContext('codexQuotaSnapshot(wrong,"business.json","business.json")',context),null,'wrong-account monitored state leaked into the display');
 context.empty={revision:'r1',policy:{}};
 assert.equal(vm.runInContext('codexQuotaSnapshot(empty,"business.json","business.json")',context),null,'missing quota was treated as zero');
 hooks=[];effects=[];calls=[];context.counter.previews=0;
 context.quotaState={...state,upstream:null};
 quota();tree=quota();
 await new Promise(setImmediate);tree=quota();
 assert.equal(context.counter.previews,1,'missing monitored state did not trigger one initial preview');
 assert.equal(calls[0].path,'/provider-quota-policies/codex-pool-business/preview','preview used the aggregate provider instead of this named pool');
 assert.ok(walk(tree).some(n=>n.type==='strong'&&n.props.children[0].includes('65')),'initial preview did not display official quota');
 quota();assert.equal(context.counter.previews,1,'rendering caused repeat upstream probes');

})().catch(error=>{console.error(error);process.exitCode=1;});
`
	if output, err := exec.Command(node, "-e", fixture).CombinedOutput(); err != nil {
		t.Fatalf("named Codex OAuth interaction failed: %v\n%s", err, output)
	}
}
