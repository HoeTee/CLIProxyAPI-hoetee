package api

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestProviderUnificationUI(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node unavailable")
	}
	fixture := `
const assert=require('node:assert/strict'),vm=require('node:vm'),fs=require('node:fs');
const hooks=[];let index=0;const calls=[];let failPrefix=true,failName=true;
const blank=new Proxy({}, {get:()=>''});
const context={console,Intl,Date,URLSearchParams,BigInt,Set,E9:blank,eN:blank,PN:blank,tN:blank,Yi:'link',Bj:'credentials',PlanConnectionsSection:'plans',
 consoleRegister(){},consoleRegisterRows(){},consoleText:x=>x,consoleNotify:(...a)=>context.notices.push(a),notices:[],useConsoleLocale(){},
 Om:fn=>fn({connectionStatus:'connected'}),dr:()=>({search:''}),
 y:{Fragment:'fragment',createElement:(type,props,...children)=>({type,props:{...props,children}}),
 useCallback:fn=>fn,
 useState(initial){const k=index++;if(!(k in hooks))hooks[k]=typeof initial==='function'?initial():initial;return[hooks[k],v=>{hooks[k]=typeof v==='function'?v(hooks[k]):v}];},
 useRef(v){const k=index++;return hooks[k]??(hooks[k]={current:v});},useEffect(){}},
 op:{post:async(path,body)=>{calls.push({method:'POST',path,body});if(failName)throw Error('name occupied by Business');return {provider:{id:'codex-pool-personal'},revision:'r2'};},patch:async(path,body)=>{calls.push({method:'PATCH',path,body});if(path==='/auth-files/fields'&&failPrefix)throw Error('prefix occupied by Business');return {provider:{id:'codex-pool-personal'},revision:'r3'};}}};
vm.createContext(context);
for(const file of ['client_quota_panel.js','provider_catalog.js','client_management_panel.js','oauth_onboarding_panel.js','quick_start_panel.js'])vm.runInContext(fs.readFileSync(file,'utf8'),context);
vm.runInContext('usePanelRead=()=>({data:{connections:[]},pending:false,error:false})',context);
function walk(n){if(!n||typeof n!=='object')return [];return[n,...(n.props?.children??[]).flat(Infinity).flatMap(walk)];}
const inventory=vm.runInContext('ProviderInventory({overview:{data:{providers:[]}},catalog:{providers:[]}})',context);
assert.ok(!walk(inventory).some(n=>n.type?.name==='OAuthSavedProviders'),'dashboard duplicates OAuth connection management');
const modelLists=vm.runInContext('OAuthProviderModelLists({rawModels:["gpt-upstream"],publicModels:["business-custom-alias"]})',context);
assert.ok(walk(modelLists).some(n=>n.type==='li'&&n.props.children[0]==='gpt-upstream'));assert.ok(walk(modelLists).some(n=>n.type==='li'&&n.props.children[0]==='business-custom-alias'));
const known=vm.runInContext('CodexOAuthPlanDetails({file:{id_token:{plan_type:"team"}}})',context);
assert.equal(known.props['data-oauth-plan'],'team');assert.ok(known.props.children.join('').includes('providers.seatUnknown'));
assert.equal(vm.runInContext('CodexOAuthPlanDetails({}).props["data-oauth-plan"]',context),'unknown');
const projected=vm.runInContext('buildProviderCatalog([{name:"Renamed account","base-url":"https://api.deepseek.com/v1",prefix:"business",models:[{name:"deepseek-chat"},{name:"raw",alias:"writer"}]}],[],[],[{id:"openai-compatible-original",name:"Renamed account"}]).find(p=>p.name==="Renamed account")',context);
assert.deepEqual([...projected.entries[0].models],["business-deepseek-chat","business-writer"]);
assert.equal(projected.id,'openai-compatible-original');assert.equal(projected.kind,'deepseek');assert.equal(projected.fields.length,1);assert.equal(projected.historyId,'openai-compatible-original','named API history used shared billing type');
assert.equal(vm.runInContext('quickStartDefaultModel("codex-pool-business",["business-auto-review","business-gpt-6.2-sol"])',context),'business-gpt-6.2-sol');
assert.equal(vm.runInContext('quickStartDefaultModel("codex",["auto-review","gpt-6.2-sol"])',context),'gpt-6.2-sol');
const untrusted=vm.runInContext('buildProviderCatalog([{name:"DeepSeek proxy","base-url":"https://proxy.example.test"}],[],[],[{id:"openai-compatible-deepseek proxy",credentials:[]}])[0]',context);assert.equal(untrusted.fields.length,0);

`
	if output, err := exec.Command(node, "-e", fixture).CombinedOutput(); err != nil {
		t.Fatalf("provider unification interaction failed: %v\n%s", err, output)
	}
}

func TestConfigurationSourceIsVisibleAndBrandingCanBeSaved(t *testing.T) {
	runOAuthOnboardingUIFixture(t, oauthOnboardingUIFixture+`
let tree=render('PanelAdvancedSettings({children:"YAML editor"})');
assert.ok(walk(tree).some(node=>node.type==='section'&&node.props.className==='console-config-source'));
assert.ok(!walk(tree).some(node=>node.type==='details'),'configuration source is still gated by a disclosure');
const deployed={version:'v0.2.0',image:'test/gateway:v0.2.0',build_image:'ci/gateway:v0.2.0',commit:'abcdef',build_date:'2026-11-30T00:00:00Z'};
context.deployed=deployed;
context.puts=[];
context.URL=URL;
context.window.location=new URL('http://gateway.test/management.html');
context.document={getElementById:()=>({dataset:{defaultHref:'stock'},type:'image/svg+xml',getAttribute:()=> 'stock'})};
context.op.put=async(path,body)=>{context.puts.push([path,body]);return body};
vm.runInContext('usePanelRead=(path)=>({data:path==="/build-info"?deployed:{title:"",logo:"",login_title:"",login_logo:"",login_artwork:["","",""]},refresh:async()=>{},pending:false,error:false})',context);
hooks=[];effects=[];
const version=()=>render('PanelVersionPage()');
(async()=>{
 let tree=version();
 for(const value of Object.values(deployed))assert.ok(walk(tree).some(node=>node.type==='code'&&node.props.children[0]===value));
 input(tree,'console-title').props.onChange({target:{value:'AI Union Gateway'}});
 input(tree,'login-title').props.onChange({target:{value:'Welcome to the gateway'}});
 tree=version();await walk(tree).find(node=>node.type==='form').props.onSubmit({preventDefault(){}});
 assert.deepEqual(JSON.parse(JSON.stringify(context.puts)),[['http://gateway.test/v1/management/console-branding',{title:'AI Union Gateway',logo:'',login_title:'Welcome to the gateway',login_logo:'',login_artwork:['','','']}]]);
 assert.equal(context.document.title,'AI Union Gateway');
})().catch(error=>{console.error(error);process.exitCode=1});
`)
}

func TestOAuthProviderCompactEditing(t *testing.T) {
	runOAuthOnboardingUIFixture(t, oauthOnboardingUIFixture+`
 context.file={id:'personal.json',provider_id:'codex',provider_name:'My OAuth',protocol:'codex',label:'member@example.test'};
 context.onCancel=()=>{context.cancelled=true};
 let tree=render('OAuthProviderProfileForm({file,directory,open:true,close:onCancel})');
 assert.equal(tree.type,'sheet');
 assert.equal(tree.props.size,'lg');
 assert.ok(!walk(tree).some(node=>node.type?.name==='OAuthProviderModelLists'));
 assert.ok(walk(tree).some(node=>node.type?.name==='CodexOAuthModelSelector'));
 assert.ok(!walk(tree).some(node=>node.type==='excluded-model-picker'));
 assert.ok(!walk(tree).some(node=>node.type==='button'&&node.props.children[0]==='providers.clearPrefix'));
 walk(tree).find(node=>node.type==='button'&&node.props.children[0]==='providers.cancel').props.onClick();assert.equal(context.cancelled,true);assert.ok(!calls.some(call=>call.method==='PATCH'));
 hooks=[];effects=[];
 context.file={id:'claude.json',provider_id:'oauth-claude-fixture',provider_name:'Company Claude',protocol:'claude',label:'member@example.test'};
 tree=render('OAuthProviderProfileForm({file,directory,open:true,close:onCancel})');
 assert.equal(tree.props.size,'lg');
 assert.equal(walk(tree).find(node=>node.type==='excluded-model-picker').props.fileName,'claude.json');
 `)
}

func TestOAuthProviderFormRetriesFailedMetadataRead(t *testing.T) {
	runOAuthOnboardingUIFixture(t, oauthOnboardingUIFixture+`
 context.file={id:'imported.json',provider_name:'',protocol:'gemini'};context.onCancel=()=>{};read=async()=>{throw Error('unavailable')};
 const form=()=>render('OAuthProviderProfileForm({file,directory,open:true,close:onCancel})');
 (async()=>{
  let tree=form();await new Promise(setImmediate);tree=form();assert.equal(walk(tree).find(node=>node.type==='button'&&node.props.type==='submit').props.disabled,true);
  input(tree,'provider-name').props.onChange({target:{value:'Imported Gemini'}});tree=form();read=async()=>({prefix:'existing',excluded_models:['excluded']});
  await walk(tree).find(node=>node.type==='button'&&node.props.children[0]==='users.refresh').props.onClick();tree=form();
  assert.equal(input(tree,'provider-name').props.value,'Imported Gemini');assert.equal(input(tree,'prefix').props.value,'existing');
  await walk(tree).find(node=>node.type==='form').props.onSubmit({preventDefault(){}});
  assert.deepEqual(JSON.parse(JSON.stringify(calls.find(call=>call.method==='PATCH').body)),{name:'imported.json',provider_name:'Imported Gemini'});
 })().catch(error=>{console.error(error);process.exitCode=1});
 `)
}

func TestProviderInventoryUsesOnlyTrustworthyModelNames(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node unavailable")
	}
	fixture := `
const assert=require('node:assert/strict'),vm=require('node:vm'),fs=require('node:fs');
const context={console,Intl,Date,URLSearchParams,BigInt,Set,consoleRegisterRows(){},consoleText:key=>key,useConsoleLocale(){},OAuthProviderInventory:'oauth',Om:fn=>fn({connectionStatus:'connected'}),
 y:{Fragment:'fragment',createElement:(type,props,...children)=>({type,props:{...props,children}})}};
vm.createContext(context);for(const file of ['client_quota_panel.js','provider_catalog.js'])vm.runInContext(fs.readFileSync(file,'utf8'),context);
function walk(node){if(!node||typeof node!=='object')return[];if(['PanelSection','PanelNote','ProviderModelTable'].includes(node.type?.name))return walk(node.type(node.props));return[node,...(node.props?.children??[]).flat(Infinity).flatMap(walk)]}
context.overview={data:{providers:[{id:'codex-pool-business',name:'Business',protocol:'codex',monitored:false,credentials:[{kind:'oauth',disabled:false,models:['business-special-alias']}]}]}};
let tree=vm.runInContext('ProviderInventory({overview})',context),nodes=walk(tree);
assert.ok(nodes.some(node=>node.type==='table'),'published-only inventory does not use the common model table');
assert.deepEqual(nodes.filter(node=>node.type==='th').map(node=>node.props.children[0]),['providers.model']);
assert.ok(nodes.some(node=>(node.props?.children??[]).includes('business-special-alias')),'public model ID is missing');
assert.ok(!nodes.some(node=>(node.props?.children??[]).includes('providers.rawUnknown')),'unavailable raw names repeat on every model row');
assert.ok(!nodes.some(node=>(node.props?.children??[]).flat(Infinity).includes('providers.capabilityUnknown')),'known named OAuth Codex was declared unconfirmed when monitored is false');
context.overview.data.providers[0].credentials[0].model_routes=[{upstream:'gpt-6.2-sol',public:'business-special-alias'}];
tree=vm.runInContext('ProviderInventory({overview})',context);nodes=walk(tree);
assert.ok(!nodes.some(node=>node.type==='td'&&node.props.children[0]==='gpt-6.2-sol'),'inventory leaked the upstream ID into the model column');
assert.ok(nodes.some(node=>node.type==='td'&&node.props.children[0]==='business-special-alias'),'Codex public name was rewritten');
context.catalog={providers:[{id:'openai-compatible-lab',name:'Lab',fields:[],entries:[{prefix:'lab',configuredModels:[{name:'original-upstream',alias:'display-alias'}]}]}]};
context.overview={data:{providers:[{id:'openai-compatible-lab',name:'Lab',monitored:false,credentials:[{kind:'api_key',disabled:false,models:['lab-display-alias']}]}]}};
tree=vm.runInContext('ProviderInventory({overview,catalog})',context);nodes=walk(tree);
assert.ok(nodes.some(node=>node.type==='table'),'configured name and alias mapping disappeared');
assert.ok(!nodes.some(node=>node.type==='td'&&node.props.children[0]==='original-upstream'),'inventory exposed the configured upstream ID');
assert.ok(nodes.some(node=>node.type==='td'&&node.props.children[0]==='lab-display-alias'),'configured public alias is incorrect');
assert.ok(nodes.some(node=>(node.props?.children??[]).flat(Infinity).includes('providers.capabilityUnknown')),'unverified API proxy gained an inferred quota capability');
context.overview.data.providers.push({id:'glm-coding-plan',name:'GLM',protocol:'glm-coding-plan',monitored:true,credentials:[
 {kind:'api_key',disabled:false,models:['glm-5.4'],model_routes:[{upstream:'glm-5.4',public:'glm-5.4'}]}
]});
context.catalog.providers.push({id:'glm-coding-plan',name:'GLM',fields:[],entries:[]});
tree=vm.runInContext('ProviderInventory({overview,catalog})',context);nodes=walk(tree);
assert.equal(nodes.filter(node=>node.type==='table').length,2,'all registered providers must use the common table');
assert.ok(!nodes.some(node=>node.type?.name?.startsWith('GLMProviderModel')||node.props?.children?.includes('rates.sync')),
 'provider inventory contains a provider-specific fee operation');
`
	if output, err := exec.Command(node, "-e", fixture).CombinedOutput(); err != nil {
		t.Fatalf("provider model presentation failed: %v\n%s", err, output)
	}
}

func TestProviderInventoryShowsOperationChipsAndManageLink(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node unavailable")
	}
	fixture := `
const assert=require('node:assert/strict'),vm=require('node:vm'),fs=require('node:fs');
const registered={'quota.maxForUser':['For this user within the shared budget: {{amount}} {{unit}}','共享预算内，此用户可分配至 {{amount}} {{unit}}']};
const context={console,Intl,Date,URLSearchParams,BigInt,Set,Map,Yi:'link',
 consoleRegisterRows:rows=>Object.assign(registered,rows),
 consoleText:(key,params={})=>(registered[key]?.[1]??key).replace(/{{(\w+)}}/g,(_,n)=>params[n]??''),
 useConsoleLocale(){},Om:fn=>fn({connectionStatus:'connected'}),
 y:{Fragment:'fragment',createElement:(type,props,...children)=>({type,props:{...props,children}})}};
vm.createContext(context);
for(const file of ['client_quota_panel.js','provider_catalog.js'])vm.runInContext(fs.readFileSync(file,'utf8'),context);
function walk(node){if(!node||typeof node!=='object')return[];if(['PanelSection','PanelNote','ProviderModelTable'].includes(node.type?.name))return walk(node.type(node.props));return[node,...(node.props?.children??[]).flat(Infinity).flatMap(walk)];}
context.overview={data:{providers:[
 {id:'openai-compatible-ark',name:'Ark',protocol:'ark-agent-plan',monitored:true,credentials:[{kind:'api_key',disabled:false,
  models:['doubao-seed-2.1-pro','doubao-seedream-5.0-flash','doubao-seedance-2.0','doubao-embedding-vision','doubao-seed-tts-2.0'],
  model_routes:[
   {upstream:'doubao-seed-2.1-pro',public:'doubao-seed-2.1-pro',operations:['chat']},
   {upstream:'doubao-seedream-5.0-flash',public:'doubao-seedream-5.0-flash',operations:['image-generation']},
   {upstream:'doubao-seedance-2.0',public:'doubao-seedance-2.0',operations:['video-generation']},
   {upstream:'doubao-embedding-vision',public:'doubao-embedding-vision',operations:['embeddings']},
   {upstream:'doubao-seed-tts-2.0',public:'doubao-seed-tts-2.0',operations:['speech']}
  ]}]},
 {id:'codex-pool-biz',name:'Codex Biz',protocol:'codex',monitored:true,credentials:[{kind:'oauth',disabled:false,models:['gpt-5']}]}
]}};
const nodes=walk(vm.runInContext('ProviderInventory({overview})',context));
const summaries=nodes.filter(n=>n.type==='summary').map(n=>JSON.stringify(n.props.children));
assert.ok(summaries.some(s=>s.includes('已配置 5 个模型')),'inventory summary must use clearer configured wording: '+summaries);
const opChips=nodes.filter(n=>n.props?.['data-model-op']);
assert.deepEqual(opChips.map(n=>[n.props['data-model-op'],n.props.children[0]]).sort((a,b)=>a[0].localeCompare(b[0])),[
 ['chat','对话'],['embeddings','向量'],['image-generation','图片'],['speech','语音合成'],['video-generation','视频']
]);
const links=nodes.filter(n=>n.type==='link');
assert.ok(links.some(n=>n.props.to==='/ai-providers'&&n.props.children[0]==='管理模型'),'API-key provider must link to /ai-providers');
assert.ok(links.some(n=>n.props.to==='/auth-files'&&n.props.children[0]==='管理模型'),'OAuth provider must link to /auth-files');
`
	if output, err := exec.Command(node, "-e", fixture).CombinedOutput(); err != nil {
		t.Fatalf("provider inventory chips and link check failed: %v\n%s", err, output)
	}
}

func TestQuotaDeepSeekLocalCeilingUI(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node unavailable")
	}
	fixture := `
const assert=require('node:assert/strict'),vm=require('node:vm'),fs=require('node:fs');
const registered={'quota.maxForUser':['For this user within the shared budget: {{amount}} {{unit}}','共享预算内，此用户可分配至 {{amount}} {{unit}}']};
let hooks=[],index=0,effects=[];
const posts=[];
const blank=new Proxy({},{get:()=>''});
const context={console,Intl,Date,URLSearchParams,BigInt,Set,Map,Yi:'link',E9:blank,eN:blank,PN:blank,tN:blank,
 consoleRegisterRows:rows=>Object.assign(registered,rows),
 consoleText:(key,params={})=>(registered[key]?.[1]??key).replace(/{{(\w+)}}/g,(_,n)=>params[n]??''),
 consoleNumber:v=>String(v),consoleLocale:()=>'zh-CN',useConsoleLocale(){},useConsoleReadNotice(){},
 consoleNotify(){},historyStamp:v=>v||'',ng(){},
 Om:fn=>fn({connectionStatus:'connected'}),
 dr:()=>({search:'?provider=deepseek&view=overall'}),mr:()=>()=>{},
 op:{post:async(path,body)=>{posts.push({path,body});
  if(path.endsWith('/preview'))return{connection_id:body.connection_id,verified:true,allowed:true,capacity:{'balance-cny':'120.5'},observed_at:new Date().toISOString()};
  return{revision:'r2',active:true,policy:body.limits??{}};
 }},
 y:{Fragment:'fragment',createElement:(type,props,...children)=>({type,props:{...props,children}}),
  useState(initial){const k=index++;if(!(k in hooks))hooks[k]=typeof initial==='function'?initial():initial;return[hooks[k],v=>{hooks[k]=typeof v==='function'?v(hooks[k]):v}];},
  useRef(v){const k=index++;return hooks[k]??(hooks[k]={current:v});},
  useCallback:fn=>fn,useEffect:fn=>{effects.push(fn);}}};
vm.createContext(context);
for(const file of ['quota_locale.js','quota_bulk_panel.js','client_quota_panel.js'])vm.runInContext(fs.readFileSync(file,'utf8'),context);
vm.runInContext('usePanelRead=()=>({data:{selected_connection_id:"ds-1",connections:[{id:"ds-1",label:"DeepSeek",models:["deepseek-chat"],disabled:false}]},pending:false,error:false,refresh:async()=>{}})',context);
function walk(n){if(!n||typeof n!=='object')return[];return[n,...(n.props?.children??[]).flat(Infinity).flatMap(walk)];}
function expand(n){if(!n||typeof n!=='object')return[];if(typeof n.type==='function'&&['QuotaSummaryBar','PanelSection','PanelNote','QuotaCards','QuotaDetailCard'].includes(n.type.name))return expand(n.type(n.props));return[n,...(n.props?.children??[]).flat(Infinity).flatMap(expand)];}
const dsProvider=vm.runInContext('localizedQuotaProvider(quotaProviders.find(p=>p.id==="deepseek"))',context);
context.editorProps={provider:dsProvider,state:{revision:'r1',policy:{'limit-cny':'80'}},refresh:async()=>{context.editorProps.state={...context.editorProps.state,revision:'r2'};},disabled:false,inSheet:true,onClose(){}};
function renderEditor(){index=0;effects=[];const out=vm.runInContext('ManagedPolicyEditor(editorProps)',context);const run=effects;effects=[];for(const f of run)f();return out;}
(async()=>{
 renderEditor();
 renderEditor();
 await new Promise(setImmediate);
 let tree=renderEditor();
 const checkbox=walk(tree).find(n=>n.type==='input'&&n.props.type==='checkbox');
 assert.ok(checkbox,'DeepSeek ManagedPolicyEditor must render custom local ceiling checkbox');
 assert.equal(checkbox.props.checked,true,'existing DeepSeek limit-cny must pre-check custom local ceiling');
 const limitInput=walk(tree).find(n=>n.type==='input'&&n.props.inputMode==='decimal');
 assert.equal(limitInput.props.value,'80','existing DeepSeek limit-cny must populate input');
 // Updating limit-cny submits {limits: {'limit-cny': '95'}}.
 limitInput.props.onChange({target:{value:'95'}});
 tree=renderEditor();
 await walk(tree).find(n=>n.type==='form').props.onSubmit({preventDefault(){}});
 const setCall=posts.filter(p=>p.path.endsWith('/setup')).at(-1);
 assert.deepEqual(JSON.parse(JSON.stringify(setCall.body.limits)),{'limit-cny':'95'});
 // Start from the post-save render so the toggle captures the applied revision.
 tree=renderEditor();
 // Unchecking custom local ceiling omits limits to clear limit-cny.
 walk(tree).find(n=>n.type==='input'&&n.props.type==='checkbox').props.onChange({target:{checked:false}});
 tree=renderEditor();
 await walk(tree).find(n=>n.type==='form').props.onSubmit({preventDefault(){}});
 const setupCalls=posts.filter(p=>p.path.endsWith('/setup'));
 assert.equal(setupCalls.length,2,'expected two setup submissions');
 const clearCall=setupCalls.at(-1);
 assert.equal(clearCall.body.expected_revision,'r2');
 assert.equal(clearCall.body.limits,undefined,'unchecking local ceiling must omit limits to clear limit-cny');

 // A concurrent removal must not silently turn a retained amount into another removal.
 tree=renderEditor();
 walk(tree).find(n=>n.props.inputMode==='decimal').props.onChange({target:{value:'101'}});
 context.editorProps.state={revision:'r3',policy:{}};
 tree=renderEditor();
 const conflict=walk(tree).find(n=>n.type?.name==='QuotaDraftConflict');
 assert.ok(conflict.props.latest.includes('未设置共享上限'));
 assert.equal(conflict.props.draft.revision,'r2');
 assert.ok(walk(tree).find(n=>n.props.type==='submit').props.disabled);
 conflict.props.draft.keep();
 tree=renderEditor();
 assert.equal(walk(tree).find(n=>n.props.inputMode==='decimal').props.value,'101');
 await walk(tree).find(n=>n.type==='form').props.onSubmit({preventDefault(){}});
 assert.equal(posts.at(-1).body.expected_revision,'r3');
 assert.equal(posts.at(-1).body.limits['limit-cny'],'101');

 // ManagedClientPolicyEditor computes remaining budget from DeepSeek limit-cny when set.
 hooks=[];index=0;effects=[];
 context.clientProps={provider:dsProvider,client:{id:'alice',display_name:'Alice',policy:{'limit-cny':'30'}},
  state:{revision:'r1',policy:{'limit-cny':'100'},clients:[{id:'alice',policy:{'limit-cny':'30'}},{id:'bob',policy:{'limit-cny':'25'}}]},
  refresh:async()=>{},disabled:false,inSheet:true,onClose(){}};
 const clientTree=vm.runInContext('ManagedClientPolicyEditor(clientProps)',context);
 assert.ok(JSON.stringify(clientTree).includes('75 CNY'),'DeepSeek client editor must show remaining budget (100 - 25 = 75 CNY)');
 hooks=[];index=0;effects=[];
 context.clientProps.state={revision:'r1',policy:{},clients:[{id:'alice',policy:{'limit-cny':'30'}},{id:'bob',policy:{'limit-cny':'25'}}]};
 const unboundedClientTree=vm.runInContext('ManagedClientPolicyEditor(clientProps)',context);
 assert.ok(!JSON.stringify(unboundedClientTree).includes('共享预算内'),'DeepSeek client editor must omit local budget hint when limit-cny is unset');

 // QuotaSummaryBar and quotaLocalCards show active DeepSeek local ceiling alongside upstream balance.
 hooks=[];index=0;effects=[];
 context.useProviderCatalog=()=>({providers:[{...dsProvider,kind:'deepseek'}],runtime:{},pending:false,error:false,refresh(){}});
 vm.runInContext('usePanelRead=()=>({data:{provider:"deepseek",revision:"r1",active:true,policy:{"account-id":"ds-1","limit-cny":"80"},upstream:{remaining:"120.5"},clients:[{id:"alice",policy:{"limit-cny":"30"}}],summary:{"limit-cny":{used:"10",pending:"0"}},assessment:{upstream_verified:true}},pending:false,error:false,refresh:async()=>{}})',context);
 const pageTree=vm.runInContext('PanelManagedQuotaPage()',context);
 const summaryBar=walk(pageTree).find(n=>n.type?.name==='QuotaSummaryBar');
 assert.ok(summaryBar.props.policySummary.includes('本地上限: 80 CNY'),'QuotaSummaryBar must display DeepSeek local ceiling: '+summaryBar.props.policySummary);
 assert.ok(summaryBar.props.policySummary.includes('120.5 CNY'),'QuotaSummaryBar must keep upstream balance alongside local ceiling: '+summaryBar.props.policySummary);
 const cards=vm.runInContext('quotaLocalCards(editorProps.provider,{active:true,policy:{"limit-cny":"80"},clients:[{policy:{"limit-cny":"30"}}],summary:{"limit-cny":{used:"10",pending:"0"}},upstream:{remaining:"120.5"}})',context);
 for(const ceiling of [undefined,'0','-1']){
   const [card]=context.quotaLocalCards(dsProvider,{policy:{'limit-cny':ceiling},clients:[{policy:{'limit-cny':'30'}}]});
   assert.equal(card.rows.find(r=>r.id==='limit').value,'未设置共享上限');
   assert.equal(card.rows.find(r=>r.id==='allocated').value,'30 CNY');
 }
 assert.equal(cards[0].rows.find(r=>r.id==='limit').value,'80 CNY','DeepSeek local card must show configured limit-cny rather than client sum');
})().catch(e=>{console.error(e);process.exitCode=1;});
`
	if output, err := exec.Command(node, "-e", fixture).CombinedOutput(); err != nil {
		t.Fatalf("DeepSeek local ceiling UI check failed: %v\n%s", err, output)
	}
}

func TestQuotaEditorSheetUniformLayoutAndCSS(t *testing.T) {
	cssBytes, err := os.ReadFile("console_panel.css")
	if err != nil {
		t.Fatalf("read console_panel.css: %v", err)
	}
	css := string(cssBytes)
	for _, snippet := range []string{
		".console-editor-form .console-form-grid { grid-template-columns: minmax(0, 1fr);",
		".console-editor-section {",
		".console-editor-section-head {",
		".console-editor-connection-row {",
		".console-editor-hints {",
		".console-editor-toggle {",
		"flex-direction: row !important;",
		".console-editor-section .console-quota-card {",
		".console-editor-sheet .console-editor-form[hidden] { display: none; }",
		".console-toolbar .console-select-all {",
		".console-toolbar.console-list-filters > label.console-include-disabled",
		".console-page .console-bulk-toolbar .console-allocate",
		".console-import-users li label",
	} {
		if !strings.Contains(css, snippet) {
			t.Fatalf("console_panel.css missing required unified Sheet style %q", snippet)
		}
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node unavailable")
	}
	fixture := `
const assert = require('node:assert/strict'), vm = require('node:vm'), fs = require('node:fs');
const registered = {};
let hooks = [], index = 0, effects = [];
const blank = new Proxy({}, {get: () => ''});
let currentConnections = {};
const context = {
  console, Intl, Date, URLSearchParams, BigInt, Set, Map, Yi: 'link', E9: blank, eN: blank, PN: blank, tN: blank,
  consoleRegisterRows: rows => Object.assign(registered, rows),
  consoleText: (key, params = {}) => (registered[key]?.[1] ?? key).replace(/{{(\w+)}}/g, (_, n) => params[n] ?? ''),
  consoleNumber: v => String(v), consoleLocale: () => 'zh-CN', useConsoleLocale() {}, useConsoleReadNotice() {},
  consoleNotify() {}, historyStamp: v => v || '', ng() {},
  Om: fn => fn({connectionStatus: 'connected'}),
  dr: () => ({search: ''}), mr: () => () => {},
  op: {
    post: async (path, body) => {
      if (path.includes('glm-coding-plan')) {
        return {connection_id: body.connection_id, verified: true, allowed: true, capacity: {'five-hour-points': '100', 'weekly-points': '500'}, observed_at: new Date().toISOString()};
      }
      if (path.includes('deepseek')) {
        return {connection_id: body.connection_id, verified: true, allowed: true, capacity: {'balance-cny': '120'}, observed_at: new Date().toISOString()};
      }
      return {connection_id: body.connection_id, verified: true, allowed: true, weekly_used_percent: '25', observed_at: new Date().toISOString(), weekly_reset: new Date(Date.now() + 86400000).toISOString()};
    }
  },
  y: {
    Fragment: 'fragment',
    createElement: (type, props, ...children) => ({type, props: {...props, children}}),
    useState(initial) { const k = index++; if (!(k in hooks)) hooks[k] = typeof initial === 'function' ? initial() : initial; return [hooks[k], v => { hooks[k] = typeof v === 'function' ? v(hooks[k]) : v; }]; },
    useRef(v) { const k = index++; return hooks[k] ?? (hooks[k] = {current: v}); },
    useCallback: fn => fn,
    useEffect: fn => { effects.push(fn); }
  }
};
vm.createContext(context);
for (const file of ['quota_locale.js', 'quota_bulk_panel.js', 'client_quota_panel.js']) {
  vm.runInContext(fs.readFileSync(file, 'utf8'), context);
}
vm.runInContext('usePanelRead = () => ({data: currentConnections, pending: false, error: false, refresh: async () => {}})', context);
context.currentConnections = currentConnections;

// Verify all new i18n keys provide all 4 locales (en, zh-CN, zh-TW, ru).
for (const key of ['quota.editorSectionConnection', 'quota.editorSectionLimits', 'quota.followUpstreamDefault', 'quota.verifyPackageForLimits',
  'quota.incomplete','quota.glmBothRequired','quota.noSharedCeiling','quota.clearSelection','quota.usageUnavailable',
  'quota.arkBlocked','quota.arkBlockedHelp','quota.allowLocal','quota.configureIAM','quota.saveIAM','quota.arkModelRequired',
  'quota.catalogNetwork','quota.catalogQuota','quota.catalogAuth','quota.catalogRestricted','quota.catalogInvalid',
  'quota.catalogEmpty','quota.catalogFailed','quota.catalogOfficial','quota.catalogBuiltin']) {
  assert.equal(registered[key]?.length, 4, key + ' must provide 4 locale entries');
  assert.ok(registered[key].every(entry => typeof entry === 'string' && entry.trim().length > 0), key + ' has empty translation');
}

function walk(n) { if (!n || typeof n !== 'object') return []; return [n, ...(n.props?.children ?? []).flat(Infinity).flatMap(walk)]; }
function renderEditor() {
  index = 0; effects = [];
  const out = vm.runInContext('ManagedPolicyEditor(editorProps)', context);
  const pending = effects; effects = [];
  for (const fn of pending) fn();
  return out;
}

for (const provider of ['codex','glm-coding-plan','deepseek','ark-test']) {
  hooks = []; effects = [];
  const rows = [{id:'a'}, {id:'b'}, {id:'c',disabled:true}, {id:'d',allowed_providers:['different']}];
  const selection = {provider,view:'users'};
  const renderSelection = () => {
    index = 0;
    return context.useQuotaBulkSelection(provider,selection,['a','c','d','missing'],rows);
  };
  renderSelection();
  effects.shift()();
  const carried = renderSelection();
  assert.ok(carried.showBulk);
  assert.deepEqual([...carried.selected],['a']);
  assert.deepEqual(Array.from(carried.excluded,row=>row.id),['c','d','missing']);
  carried.closeBulk();
  const closed = renderSelection();
  assert.ok(!closed.showBulk);
  assert.ok(walk(closed.toolbar).some(n=>n.type?.name==='QuotaSelectionNotice'));
  assert.deepEqual(walk(closed.toolbar).filter(n=>n.type==='button').map(n=>n.props.children[0]),['批量额度分配']);
  const toggle = () => walk(renderSelection().selectionControls).find(n=>n.type==='button').props;
  assert.equal(toggle().children[0],'选择全部');
  toggle().onClick();
  assert.deepEqual([...renderSelection().selected],['a','b']);
  assert.equal(toggle().children[0],'取消全选');
  toggle().onClick();
  assert.ok(!renderSelection().toolbar);

  hooks=[]; effects=[];
  const skipped=()=>{index=0;return context.useQuotaBulkSelection(provider,selection,['c','d','missing'],rows);};
  skipped();effects.shift()();
  const none=skipped();
  assert.equal(none.showBulk,false);
  assert.deepEqual(Array.from(none.excluded,x=>x.reason),['quota.bulkDisabled','quota.bulkNoPermission','quota.bulkMissing']);
  assert.ok(walk(none.toolbar).some(n=>n.type?.name==='QuotaSelectionNotice'));
  const buttons=walk(none.toolbar).filter(n=>n.type==='button');
  assert.deepEqual(buttons.map(n=>n.props.children[0]),['清除带入名单']);
  buttons[0].props.onClick();
  assert.ok(!skipped().toolbar);
}

(async () => {
  const specs = [
    {id: 'codex', connId: 'codex-1', connLabel: 'Codex Account', chip: '本地分配', policy: {'weekly-credits': '200'}},
    {id: 'glm-coding-plan', connId: 'glm-1', connLabel: 'GLM Account', chip: '共享套餐', policy: {}},
    {id: 'deepseek', connId: 'ds-1', connLabel: 'DeepSeek Account', chip: '账户余额', policy: {}}
  ];
  for (const spec of specs) {
    hooks = []; index = 0; effects = [];
    context.currentConnections = {selected_connection_id: spec.connId, connections: [{id: spec.connId, label: spec.connLabel, models: ['m1'], disabled: false}]};
    const provider = vm.runInContext('localizedQuotaProvider(quotaProviders.find(p => p.id === ' + JSON.stringify(spec.id) + '))', context);
    context.editorProps = {provider, state: {revision: 'r1', policy: spec.policy}, refresh: async () => {}, disabled: false, inSheet: true, onClose() {}};
    renderEditor();
    renderEditor();
    await new Promise(setImmediate);
    let tree = renderEditor();

    assert.equal(tree.type, 'form', spec.id + ' inSheet must return form directly');
    assert.equal(tree.props.className, 'console-editor-form', spec.id + ' form must use console-editor-form');
    const sections = walk(tree).filter(n => n.type === 'section' && n.props?.className === 'console-editor-section');
    assert.deepEqual(sections.map(s => s.props['data-editor-section']), ['connection', 'limits'],
      spec.id + ' must render exactly connection and limits sections in order');

    const [connSection, limitsSection] = sections;
    assert.ok(walk(connSection).some(n => n.props?.className === 'console-chip' && n.props.children[0] === spec.chip),
      spec.id + ' connection header missing mode chip ' + spec.chip);
    assert.ok(walk(connSection).some(n => n.props?.className === 'console-editor-connection-row'),
      spec.id + ' connection section must align select + button with console-editor-connection-row');
    assert.ok(walk(connSection).some(n => n.type?.name === 'QuotaCards'),
      spec.id + ' verified connection section must display upstream QuotaCards');

    if (spec.id === 'codex') {
      assert.ok(walk(limitsSection).some(n => n.props?.className === 'console-form-grid'),
        'Codex limits section must wrap weekly-credits input in console-form-grid');
      assert.ok(walk(limitsSection).some(n => n.type === 'input' && n.props?.name === 'weekly-credits'),
        'Codex limits section must keep input[name="weekly-credits"]');
      assert.ok(walk(limitsSection).some(n => n.props?.className === 'console-editor-hints'),
        'Codex limits section must group helper lines and doc link inside console-editor-hints');
    } else {
      const toggle = walk(limitsSection).find(n => n.type === 'label' && n.props?.className === 'console-editor-toggle');
      assert.ok(toggle, spec.id + ' limits section must render inline console-editor-toggle checkbox');
      assert.ok(walk(limitsSection).some(n => n.props?.className === 'console-editor-hints'),
        spec.id + ' unchecked limits section must display concise helper inside console-editor-hints');
      toggle.props.children[0].props.onChange({target: {checked: true}});
      tree = renderEditor();
      const updatedLimits = walk(tree).find(n => n.props?.['data-editor-section'] === 'limits');
      assert.ok(walk(updatedLimits).some(n => n.props?.className === 'console-form-grid'),
        spec.id + ' checked limits section must render inputs inside console-form-grid');
    }

    assert.ok(walk(tree).some(n => n.props?.className === 'console-editor-actions'),
      spec.id + ' must render console-editor-actions footer');
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
`
	if output, err := exec.Command(node, "-e", fixture).CombinedOutput(); err != nil {
		t.Fatalf("quota editor sheet uniform layout check failed: %v\n%s", err, output)
	}
}

func TestOfficialRateErrorClarityAndProviderInventoryUnavailableModels(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node unavailable")
	}
	fixture := `
const assert = require('node:assert/strict'), vm = require('node:vm'), fs = require('node:fs');
const registered = {};
let localeIndex = 1; // 0 = en, 1 = zh-CN, 2 = zh-TW, 3 = ru
let hooks = [], index = 0, effects = [], cleanups = [];
const listeners = new Map();
const getCalls = [];
const postCalls = [];
const context = {
  console, Intl, Date, URLSearchParams, BigInt, Set, Map, AbortController, Yi: 'link',
  window: {
    setInterval: () => 1,
    clearInterval() {},
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, new Set());
      listeners.get(type).add(fn);
    },
    removeEventListener(type, fn) {
      listeners.get(type)?.delete(fn);
    },
    dispatchEvent(evt) {
      for (const fn of [...(listeners.get(evt.type) || [])]) fn(evt);
    }
  },
  document: {
    visibilityState: 'visible',
    addEventListener() {},
    removeEventListener() {}
  },
  CustomEvent: class CustomEvent { constructor(type) { this.type = type; } },
  consoleRegisterRows: rows => Object.assign(registered, rows),
  consoleText: (key, params = {}) => (registered[key]?.[localeIndex] ?? key).replace(/{{(\w+)}}/g, (_, n) => params[n] ?? ''),
  consoleLocale: () => ['en', 'zh-CN', 'zh-TW', 'ru'][localeIndex],
  useConsoleLocale() {},
  historyStamp: v => v || '',
  Om: fn => fn({connectionStatus: 'connected', managementKey: 'k', apiBase: ''}),
  op: {
    get: async (path) => { getCalls.push(path); return {providers: []}; },
    post: async (path, body) => {
      postCalls.push({path, body});
      return {
        synced: false,
        snapshot: {
          last_error: 'official Codex token rate table could not be parsed (optional AI rate-parser helper (DEEPSEEK_EXTRACTOR_API_KEY) authentication failed (HTTP 401); update or clear DEEPSEEK_EXTRACTOR_API_KEY in .env)'
        }
      };
    }
  },
  y: {
    Fragment: 'fragment',
    createElement: (type, props, ...children) => ({type, props: {...props, children}}),
    useState(initial) {
      const k = index++;
      if (!(k in hooks)) hooks[k] = typeof initial === 'function' ? initial() : initial;
      return [hooks[k], v => { hooks[k] = typeof v === 'function' ? v(hooks[k]) : v; }];
    },
    useRef(v) { const k = index++; return hooks[k] ?? (hooks[k] = {current: v}); },
    useCallback: fn => fn,
    useEffect: fn => { effects.push(fn); }
  }
};
vm.createContext(context);
for (const file of ['client_quota_panel.js', 'provider_catalog.js']) {
  vm.runInContext(fs.readFileSync(file, 'utf8'), context);
}

// 1. Verify all new i18n keys provide all 4 locales.
for (const key of [
  'rates.extractorAuthFailed',
  'providers.runtimeModelsMissingRate',
  'providers.runtimeModelsUnavailable',
  'providers.modelsMissingRateOnly',
  'providers.modelsUnavailableOnly',
  'providers.unavailableTitle',
  'providers.unavailableMissingRate',
  'providers.unavailableNotRegistered',
  'providers.checkOfficialRates'
]) {
  assert.equal(registered[key]?.length, 4, key + ' must provide 4 locale entries');
  assert.ok(registered[key].every(entry => typeof entry === 'string' && entry.trim().length > 0), key + ' has empty translation');
}

// 2. formatOfficialRateError in zh-CN & en for new + legacy 401/403 messages and pass-through.
const newErr401 = 'official Codex table missing (optional AI rate-parser helper (DEEPSEEK_EXTRACTOR_API_KEY) authentication failed (HTTP 401); update or clear DEEPSEEK_EXTRACTOR_API_KEY in .env)';
const legacyErr401 = 'DeepSeek official rate extraction returned HTTP 401';
const legacyGLMErr403 = 'DeepSeek rate extraction returned HTTP 403';
const otherErr = 'official rate source returned HTTP 503';

localeIndex = 1; // zh-CN
const zhNew = vm.runInContext('formatOfficialRateError(' + JSON.stringify(newErr401) + ')', context);
assert.ok(zhNew.includes('DEEPSEEK_EXTRACTOR_API_KEY') && zhNew.includes('HTTP 401') && zhNew.includes('与当前供应商账号无关'), 'zh-CN message unclear: ' + zhNew);
assert.ok(!zhNew.includes('DeepSeek official rate'), 'zh-CN must not repeat legacy DeepSeek string: ' + zhNew);
const zhLegacy = vm.runInContext('formatOfficialRateError(' + JSON.stringify(legacyErr401) + ')', context);
assert.equal(zhLegacy, zhNew, 'legacy 401 error should map to the same clear zh-CN explanation');

localeIndex = 0; // en
const enNew = vm.runInContext('formatOfficialRateError(' + JSON.stringify(newErr401) + ')', context);
assert.ok(enNew.includes('DEEPSEEK_EXTRACTOR_API_KEY') && enNew.includes('HTTP 401') && enNew.includes('unrelated to the current provider'), 'en message unclear: ' + enNew);
assert.ok(!enNew.includes('DeepSeek official rate'), 'en must not repeat legacy DeepSeek string: ' + enNew);
const en403 = vm.runInContext('formatOfficialRateError(' + JSON.stringify(legacyGLMErr403) + ')', context);
assert.ok(en403.includes('HTTP 403') && en403.includes('DEEPSEEK_EXTRACTOR_API_KEY'), 'en 403 message unclear: ' + en403);
assert.equal(vm.runInContext('formatOfficialRateError(' + JSON.stringify(otherErr) + ')', context), otherErr, 'unrelated errors must pass through unchanged');

// 3. OfficialProviderRatesCard applies formatOfficialRateError to snapshot.last_error and sync rateResult.detail.
function walk(node) {
  if (!node || typeof node !== 'object') return [];
  if (typeof node.type === 'function' && ['PanelSection', 'PanelNote', 'ProviderModelTable'].includes(node.type.name)) {
    return walk(node.type(node.props));
  }
  return [node, ...(node.props?.children ?? []).flat(Infinity).flatMap(walk)];
}

localeIndex = 1; // zh-CN
hooks = []; index = 0;
context.rateCardProps = {
  provider: {id: 'codex', name: 'Codex', unit: 'Credits'},
  disabled: false,
  rates: {
    profile: 'codex-personal',
    can_sync: true,
    snapshot: {version: 'v1', last_error: legacyErr401}
  },
  refresh: async () => {}
};
let cardTree = vm.runInContext('OfficialProviderRatesCard(rateCardProps)', context);
let statusText = walk(cardTree).filter(n => n.props?.className === 'console-status').map(n => JSON.stringify(n.props.children)).join(' ');
assert.ok(statusText.includes('与当前供应商账号无关') && statusText.includes('HTTP 401'), 'snapshot.last_error must be formatted via formatOfficialRateError: ' + statusText);
assert.ok(!statusText.includes('DeepSeek official rate extraction'), 'raw misleading DeepSeek string leaked into card: ' + statusText);

// Trigger sync and verify rateResult.detail is also formatted.
(async () => {
  const syncBtn = walk(cardTree).find(n => n.type === 'button');
  await syncBtn.props.onClick();
  index = 0;
  context.rateCardProps.rates.snapshot = {version: 'v1', last_error: ''};
  cardTree = vm.runInContext('OfficialProviderRatesCard(rateCardProps)', context);
  statusText = walk(cardTree).filter(n => n.props?.className === 'console-status').map(n => JSON.stringify(n.props.children)).join(' ');
  assert.ok(statusText.includes('与当前供应商账号无关') && statusText.includes('HTTP 401'), 'rateResult.detail must be formatted via formatOfficialRateError: ' + statusText);

  // 4. ProviderInventory renders unavailable_models cleanly (both partial and zero active models).
  context.overview = {
    data: {
      providers: [
        {
          id: 'glm-coding-plan',
          name: 'GLM',
          protocol: 'glm-coding-plan',
          monitored: true,
          credentials: [{kind: 'api_key', disabled: false, models: ['glm-5.4', 'glm-5.3']}],
          unavailable_models: [
            {public: 'glm-6-preview', upstream: 'glm-6-preview', reason: 'missing_verified_rate'},
            {public: 'my-glm-beta', upstream: 'glm-beta-upstream', reason: 'missing_verified_rate'}
          ]
        },
        {
          id: 'openai-compatible-custom',
          name: 'Custom GLM',
          protocol: 'glm-coding-plan',
          monitored: true,
          credentials: [{kind: 'api_key', disabled: false, models: []}],
          unavailable_models: [
            {public: 'custom-glm-new', upstream: 'glm-new', reason: 'missing_verified_rate'},
            {public: 'custom-unreg', upstream: 'custom-unreg', reason: 'not_registered'}
          ]
        }
      ]
    }
  };
  const invNodes = walk(vm.runInContext('ProviderInventory({overview})', context));
  const details = invNodes.filter(n => n.type === 'details');
  assert.equal(details.length, 2, 'both partial and zero-active-with-unavailable providers must render expandable details');

  const summaries = invNodes.filter(n => n.type === 'summary').map(n => JSON.stringify(n.props.children));
  assert.ok(summaries.some(s => s.includes('已配置 2 个可用 · 2 个缺少费率')), 'partial provider summary missing expected counts: ' + summaries);
  assert.ok(summaries.some(s => s.includes('0 个可用 · 2 个暂不可用')), 'zero-active mixed-reason provider summary missing expected counts: ' + summaries);

  const glmNote = invNodes.find(n => n.props?.['data-unavailable-models'] === 'glm-coding-plan');
  assert.ok(glmNote, 'GLM unavailable_models note missing');
  const glmNoteNodes = walk(glmNote);
  assert.ok(glmNoteNodes.some(n => n.type === 'code' && n.props.children[0] === 'glm-6-preview'), 'missing_verified_rate model name missing');
  assert.ok(glmNoteNodes.some(n => n.props?.['data-unavailable-reason'] === 'missing_verified_rate'), 'missing_verified_rate reason tag missing');
  assert.ok(glmNoteNodes.some(n => n.type === 'link' && n.props.to === '/quota?provider=glm-coding-plan' && n.props.children[0] === '查看官方费率'), 'GLM note missing /quota link');

  const customNote = invNodes.find(n => n.props?.['data-unavailable-models'] === 'openai-compatible-custom');
  assert.ok(customNote, 'zero-active provider unavailable_models note missing');
  const customNoteNodes = walk(customNote);
  assert.ok(customNoteNodes.some(n => n.props?.['data-unavailable-reason'] === 'not_registered'), 'not_registered reason tag missing');
  assert.ok(customNoteNodes.some(n => n.type === 'link' && n.props.to === '/quota?provider=openai-compatible-custom'), 'custom provider note missing /quota link');

  // 5. usePanelRead subscribes to console:providers-updated for /provider-overview and refreshes.
  hooks = []; index = 0; effects = []; cleanups = []; getCalls.length = 0;
  vm.runInContext('usePanelRead("/provider-overview", true)', context);
  for (const fn of effects) { const c = fn(); if (typeof c === 'function') cleanups.push(c); }
  await new Promise(setImmediate);
  assert.equal(getCalls.length, 1, 'initial usePanelRead should fetch once');
  context.window.dispatchEvent(new context.CustomEvent('console:providers-updated'));
  await new Promise(setImmediate);
  assert.equal(getCalls.length, 2, 'console:providers-updated must trigger refresh for /provider-overview');
  for (const c of cleanups) c();
  context.window.dispatchEvent(new context.CustomEvent('console:providers-updated'));
  await new Promise(setImmediate);
  assert.equal(getCalls.length, 2, 'cleanup must unsubscribe console:providers-updated');
})().catch(e => { console.error(e); process.exitCode = 1; });
`
	if output, err := exec.Command(node, "-e", fixture).CombinedOutput(); err != nil {
		t.Fatalf("official rate error clarity / unavailable models check failed: %v\n%s", err, output)
	}
}

func TestOfficialRateSourceEditorSheetUI(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node unavailable")
	}
	fixture := `
const assert = require('node:assert/strict'), vm = require('node:vm'), fs = require('node:fs');
const registered = {};
const notices = [];
const getCalls = [];
const putCalls = [];
let hooks = [], index = 0, effects = [];
let serverState = {
  sources: {
    'codex-personal': 'https://mirror.example.com/codex-personal.md',
    'codex-business': '',
    'deepseek': '',
    'glm-coding-plan': 'https://mirror.example.com/glm.md',
    'ark-agent-plan': '',
    'ark-payg': '',
    'extractor-url': ''
  },
  defaults: {
    'codex-personal': 'https://learn.chatgpt.com/docs/pricing.md',
    'codex-business': 'https://help.openai.com/en/articles/11481834-chatgpt-rate-card-business-enterpriseedu-credit-based-pricing',
    'deepseek': 'https://api-docs.deepseek.com/zh-cn/quick_start/pricing/',
    'glm-coding-plan': 'https://docs.bigmodel.cn/cn/coding-plan/overview.md',
    'ark-agent-plan': 'https://ark.volcengine.com/region:cn-beijing/docs/agent-plan-personal-afp-credits-billing-rules.md',
    'ark-payg': 'https://ark.volcengine.com/region:cn-beijing/docs/model-pricing.md',
    'extractor-url': 'https://api.deepseek.com/chat/completions'
  }
};
const context = {
  console, Intl, Date, URLSearchParams, BigInt, Set, Map, Yi: 'link',
  yT: 'sheet',
  consoleRegisterRows: rows => Object.assign(registered, rows),
  consoleText: (key, params = {}) => (registered[key]?.[1] ?? key).replace(/{{(\w+)}}/g, (_, n) => params[n] ?? ''),
  consoleLocale: () => 'zh-CN',
  useConsoleLocale() {},
  consoleNotify: (key, params, tone) => notices.push({key, params, tone}),
  historyStamp: v => v || '',
  op: {
    get: async path => { getCalls.push(path); return JSON.parse(JSON.stringify(serverState)); },
    put: async (path, body) => { putCalls.push({path, body: JSON.parse(JSON.stringify(body))}); return serverState; },
    post: async () => ({synced: true})
  },
  y: {
    Fragment: 'fragment',
    createElement: (type, props, ...children) => ({type, props: {...props, children}}),
    useState(initial) {
      const k = index++;
      if (!(k in hooks)) hooks[k] = typeof initial === 'function' ? initial() : initial;
      return [hooks[k], v => { hooks[k] = typeof v === 'function' ? v(hooks[k]) : v; }];
    },
    useRef(v) { const k = index++; return hooks[k] ?? (hooks[k] = {current: v}); },
    useCallback: fn => fn,
    useEffect: (fn, deps) => {
      const k = index++;
      const prev = hooks[k];
      const changed = !prev || !deps || deps.some((d, i) => d !== prev[i]);
      if (changed) { hooks[k] = deps; effects.push(fn); }
    }
  }
};
vm.createContext(context);
vm.runInContext(fs.readFileSync('client_quota_panel.js', 'utf8'), context);

// 1. All new rate-source i18n keys provide complete 4-locale translations (en, zh-CN, zh-TW, ru).
const requiredKeys = [
  'rates.editSource', 'rates.sourceSheetTitle', 'rates.sourceSheetDesc', 'rates.sourceSectionTitle',
  'rates.sourceCodexPersonal', 'rates.sourceCodexBusiness', 'rates.sourceGLM', 'rates.sourceDeepSeek',
  'rates.sourceArkAgentPlan', 'rates.sourceArkPAYG', 'rates.extractorAdvanced', 'rates.extractorUrlLabel',
  'rates.sourceDefault', 'rates.sourceReset', 'rates.sourceInvalidUrl', 'rates.sourceLoading',
  'rates.sourceLoadFailed', 'rates.sourceSave', 'rates.sourceSaved', 'rates.sourceSaveFailed'
];
for (const key of requiredKeys) {
  assert.equal(registered[key]?.length, 4, key + ' must provide 4 locale entries');
  assert.ok(registered[key].every(entry => typeof entry === 'string' && entry.trim().length > 0), key + ' has empty translation');
}

const local = value => JSON.parse(JSON.stringify(value));
const pure = new Set(['PanelSection', 'PanelNote', 'RateCheckStatus', 'QuotaEditorSheet', 'OfficialRateSourceEditorSheet']);
function walk(node) {
  if (!node || typeof node !== 'object') return [];
  return [node, ...(node.props?.children ?? []).flat(Infinity).flatMap(walk)];
}
function expand(node) {
  if (!node || typeof node !== 'object') return [];
  if (typeof node.type === 'function' && pure.has(node.type.name)) return expand(node.type(node.props));
  return [node, ...(node.props?.children ?? []).flat(Infinity).flatMap(expand)];
}
function renderComponent(expr) {
  index = 0; effects = [];
  const tree = vm.runInContext(expr, context);
  const pending = effects; effects = [];
  for (const fn of pending) fn();
  return tree;
}

(async () => {
  // 2. OfficialProviderRatesCard renders data-rate-source-edit button and opens OfficialRateSourceEditorSheet for Codex.
  let savedCount = 0;
  hooks = []; index = 0; effects = [];
  context.cardProps = {
    provider: {id: 'codex', kind: 'codex', name: 'Codex', unit: 'Credits'},
    rates: {profile: 'codex-personal', can_sync: true, snapshot: {version: 'v1', source: 'https://learn.chatgpt.com/docs/pricing.md'}},
    disabled: false,
    refresh: async () => {},
    onSourceSaved: async () => { savedCount++; }
  };
  let cardTree = expand(renderComponent('OfficialProviderRatesCard(cardProps)'));
  const editBtn = cardTree.find(n => n.type === 'button' && n.props?.['data-rate-source-edit']);
  assert.ok(editBtn, 'OfficialProviderRatesCard must render data-rate-source-edit button');
  assert.equal(editBtn.props.disabled, false);
  assert.ok(!cardTree.some(n => n.type === 'sheet'), 'sheet must remain closed before clicking edit source');

  editBtn.props.onClick({currentTarget: {}});
  cardTree = expand(renderComponent('OfficialProviderRatesCard(cardProps)'));
  const sheetNode = cardTree.find(n => n.type === 'sheet');
  assert.ok(sheetNode, 'clicking edit source must open yT Sheet');
  assert.equal(sheetNode.props.className, 'console-editor-sheet');
  const formComp = cardTree.find(n => n.type?.name === 'OfficialRateSourceEditorForm');
  assert.ok(formComp, 'sheet must mount OfficialRateSourceEditorForm');
  assert.deepEqual(local(formComp.props.profiles.map(p => p.key)), ['codex-personal', 'codex-business'],
    'Codex card must expose both codex-personal and codex-business profiles');

  // 3. OfficialRateSourceEditorForm loads GET /official-rate-sources, validates URLs, resets to default, and PUTs exact keys.
  const savedCardHooks = hooks.slice();
  hooks = []; index = 0; effects = [];
  let closed = false;
  context.formProps = {
    profiles: formComp.props.profiles,
    onSaved: formComp.props.onSaved,
    onClose: () => { closed = true; }
  };
  const renderForm = () => renderComponent('OfficialRateSourceEditorForm(formProps)');
  renderForm();
  await new Promise(setImmediate);
  let formTree = renderForm();
  assert.deepEqual(getCalls, ['/official-rate-sources'], 'opening sheet must fetch GET /official-rate-sources');

  const formNodes = walk(formTree);
  assert.equal(formTree.type, 'form');
  assert.equal(formTree.props.className, 'console-editor-form');
  assert.ok(formNodes.some(n => n.type === 'section' && n.props?.className === 'console-editor-section' && n.props?.['data-editor-section'] === 'rate-sources'));
  const extractorDetails = formNodes.find(n => n.type === 'details' && n.props?.className === 'console-diagnostics');
  assert.ok(extractorDetails, 'extractor-url must live inside a collapsed details.console-diagnostics disclosure');
  assert.ok(!extractorDetails.props.open, 'extractor-url details must default to collapsed');

  const findInput = (tree, name) => walk(tree).find(n => n.type === 'input' && n.props?.name === name);
  const findReset = (tree, name) => walk(tree).find(n => n.type === 'button' && n.props?.['data-rate-source-reset'] === name);
  assert.equal(findInput(formTree, 'codex-personal').props.value, 'https://mirror.example.com/codex-personal.md');
  assert.equal(findInput(formTree, 'codex-personal').props.placeholder, serverState.defaults['codex-personal']);
  assert.equal(findInput(formTree, 'codex-business').props.value, '');
  assert.ok(findReset(formTree, 'codex-personal'), 'non-empty field must display reset button');
  assert.equal(findReset(formTree, 'codex-business'), undefined, 'empty field must hide reset button');
  assert.equal(findReset(formTree, 'extractor-url'), undefined, 'empty extractor-url must hide reset button');

  // Invalid URL is blocked client-side with inline error.
  findInput(formTree, 'codex-business').props.onChange({target: {value: 'ftp://invalid.example.com'}});
  formTree = renderForm();
  await formTree.props.onSubmit({preventDefault() {}});
  formTree = renderForm();
  assert.equal(putCalls.length, 0, 'invalid URL must not invoke PUT');
  assert.ok(walk(formTree).some(n => n.props?.className === 'console-inline-error'), 'invalid URL must show inline error');

  // Reset codex-personal to default (""), set valid codex-business & extractor-url, and submit.
  findReset(formTree, 'codex-personal').props.onClick();
  formTree = renderForm();
  assert.equal(findInput(formTree, 'codex-personal').props.value, '', 'reset button must clear value to empty string');
  findInput(formTree, 'codex-business').props.onChange({target: {value: '  https://custom.example.com/codex-biz  '}});
  findInput(formTree, 'extractor-url').props.onChange({target: {value: 'https://proxy.example.com/v1/chat/completions'}});
  formTree = renderForm();
  assert.ok(findReset(formTree, 'extractor-url'), 'non-empty extractor-url must show reset button');
  await formTree.props.onSubmit({preventDefault() {}});
  assert.equal(putCalls.length, 1, 'valid submit must call PUT /official-rate-sources');
  assert.equal(putCalls[0].path, '/official-rate-sources');
  assert.deepEqual(putCalls[0].body, {
    'codex-personal': '',
    'codex-business': 'https://custom.example.com/codex-biz',
    'extractor-url': 'https://proxy.example.com/v1/chat/completions'
  });
  assert.equal(savedCount, 1, 'onSourceSaved callback must fire after successful PUT');
  assert.equal(closed, true, 'sheet must close after successful PUT');
  assert.ok(notices.some(n => n.key === 'rates.sourceSaved' && n.tone === 'success'), 'must notify rates.sourceSaved');

  // 4. Verify GLM and DeepSeek cards map to their exact single provider profile keys and submit only those keys + extractor-url.
  for (const spec of [
    {id: 'glm-coding-plan', kind: 'glm-coding-plan', profile: 'glm-coding-plan', expectKey: 'glm-coding-plan'},
    {id: 'deepseek', kind: 'deepseek', profile: 'deepseek', expectKey: 'deepseek'}
  ]) {
    hooks = []; index = 0; effects = [];
    context.cardProps = {
      provider: {id: spec.id, kind: spec.kind, name: spec.id},
      rates: {profile: spec.profile, can_sync: true, snapshot: {}},
      disabled: false,
      refresh: async () => {},
      onSourceSaved: async () => {}
    };
    let t = expand(renderComponent('OfficialProviderRatesCard(cardProps)'));
    const btn = t.find(n => n.type === 'button' && n.props?.['data-rate-source-edit']);
    assert.ok(btn, spec.id + ' must render data-rate-source-edit');
    btn.props.onClick({currentTarget: {}});
    t = expand(renderComponent('OfficialProviderRatesCard(cardProps)'));
    const fc = t.find(n => n.type?.name === 'OfficialRateSourceEditorForm');
    assert.deepEqual(local(fc.props.profiles.map(p => p.key)), [spec.expectKey], spec.id + ' profile mismatch');

    hooks = []; index = 0; effects = [];
    context.formProps = {profiles: fc.props.profiles, onSaved: async () => {}, onClose() {}};
    renderForm();
    await new Promise(setImmediate);
    let ft = renderForm();
    findInput(ft, spec.expectKey).props.onChange({target: {value: 'https://custom.example.com/' + spec.expectKey}});
    ft = renderForm();
    const before = putCalls.length;
    await ft.props.onSubmit({preventDefault() {}});
    assert.equal(putCalls.length, before + 1);
    assert.deepEqual(putCalls.at(-1).body, {
      [spec.expectKey]: 'https://custom.example.com/' + spec.expectKey,
      'extractor-url': ''
    });
  }
  hooks.splice(0, hooks.length, ...savedCardHooks);
})().catch(e => { console.error(e); process.exitCode = 1; });
`
	if output, err := exec.Command(node, "-e", fixture).CombinedOutput(); err != nil {
		t.Fatalf("official rate source editor sheet check failed: %v\n%s", err, output)
	}
}
