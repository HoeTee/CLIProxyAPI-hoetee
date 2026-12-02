package api

import (
	"os/exec"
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
const projected=vm.runInContext('buildProviderCatalog([{name:"Renamed account","base-url":"https://api.deepseek.com/v1",prefix:"business",models:[{name:"deepseek-chat"}]}],[],[],[{id:"openai-compatible-original",name:"Renamed account"}]).find(p=>p.name==="Renamed account")',context);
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
 const tree=render('OAuthProviderProfileForm({file,directory,open:true,close:onCancel})');
 assert.equal(tree.type,'sheet');
 assert.ok(!walk(tree).some(node=>node.type?.name==='OAuthProviderModelLists'));
 assert.equal(walk(tree).find(node=>node.type==='excluded-model-picker').props.fileName,'personal.json');
 assert.ok(!walk(tree).some(node=>node.type==='button'&&node.props.children[0]==='providers.clearPrefix'));
 walk(tree).find(node=>node.type==='button'&&node.props.children[0]==='providers.cancel').props.onClick();assert.equal(context.cancelled,true);assert.ok(!calls.some(call=>call.method==='PATCH'));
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
