package api

import (
	"os/exec"
	"testing"
)

func runOAuthOnboardingUIFixture(t *testing.T, fixture string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node unavailable")
	}
	if output, errRun := exec.Command(node, "-e", fixture).CombinedOutput(); errRun != nil {
		t.Fatalf("OAuth onboarding interaction failed: %v\n%s", errRun, output)
	}
}

const oauthOnboardingUIFixture = `
const assert=require('node:assert/strict'),vm=require('node:vm'),fs=require('node:fs');
let hooks=[],index=0,effects=[],calls=[],saved=0,refreshed=0,read,registeredRows={};
const context={console,URLSearchParams,Intl,Date,BigInt,Set,Yi:'link',RM:'oauth-login',Bj:'auth-files',ti:'redirect',Vj:'card',U:'host-button',hA:'excluded-model-picker',yT:'sheet',ys:'settings-icon',x:'default-logo',Event,Zf:value=>value,
 window:{addEventListener(){},removeEventListener(){},dispatchEvent(){},confirm:()=>true},
 consoleRegisterRows(rows){Object.assign(registeredRows,rows)},consoleText:(key,params={})=>key+(params.provider?' '+params.provider:''),consoleNotify(){},useConsoleLocale(){},
 Om:fn=>fn({connectionStatus:'connected',apiBase:'http://gateway.test'}),dr:()=>({search:''}),Uy:value=>value,Hy:new Set(['codex','anthropic']),codexOAuthSessionMessage:(provider,message)=>message,
 y:{Fragment:'fragment',createElement:(type,props,...children)=>({type,props:{...props,children}}),
 useCallback:fn=>fn,useId:()=> 'form-id',
 useState(initial){const key=index++;if(!(key in hooks))hooks[key]=typeof initial==='function'?initial():initial;return[hooks[key],value=>{hooks[key]=typeof value==='function'?value(hooks[key]):value}];},
 useRef(value){const key=index++;return hooks[key]??(hooks[key]={current:value})},
 useEffect(run,deps){const key=index++,old=hooks[key];if(!old||deps.some((value,i)=>!Object.is(value,old.deps[i])))effects.push(()=>{old?.cleanup?.();hooks[key]={deps,cleanup:run()}})}},
 op:{get:async(path,options)=>{calls.push({method:'GET',path,options});return read?read(path):{prefix:'saved',excluded_models:['old-model'],refresh_token:'MUST_NOT_RETAIN'}},
 patch:async(path,body)=>{calls.push({method:'PATCH',path,body});return {status:'ok'}}}};
vm.createContext(context);
for(const file of ['client_quota_panel.js','provider_catalog.js','client_management_panel.js','oauth_onboarding_panel.js'])vm.runInContext(fs.readFileSync(file,'utf8'),context);
function render(code){index=0;const tree=vm.runInContext(code,context),next=effects;effects=[];next.forEach(run=>run());return tree;}
function walk(node){return !node||typeof node!=='object'?[]:[node,...[...(node.props?.children??[]),node.props?.action,node.props?.footer].flat(Infinity).flatMap(walk)];}
function input(tree,name){return walk(tree).find(node=>node.type==='input'&&node.props.name===name);}
context.directory={connected:true,files:[{id:'personal.json',provider_id:'codex',provider_name:'Personal'},
 {id:'claude.json',provider_id:'oauth-claude-fixture',provider_name:'Company Claude'}],compatibility:[{name:'Lab API'}],refresh:async()=>{refreshed++}};
`

func TestOAuthOnboardingNamesEveryProtocolBeforeAuthorization(t *testing.T) {
	runOAuthOnboardingUIFixture(t, oauthOnboardingUIFixture+`
context.draft={providerName:'',providerPrefix:''};assert.ok(vm.runInContext('oauthProviderDraftIssue(draft,directory)',context));
for(const name of [' personal ','COMPANY CLAUDE','Lab API']){context.draft={providerName:name};assert.match(vm.runInContext('oauthProviderDraftIssue(draft,directory)',context),/oauth.providerNameConflict/)}
context.draft={providerName:'Personal'};assert.equal(vm.runInContext('oauthProviderDraftIssue(draft,directory,"personal.json")',context),'');
context.draft={providerName:'New',providerPrefix:'bad/prefix'};assert.match(vm.runInContext('oauthProviderDraftIssue(draft,directory)',context),/oauth.invalidPrefix/);
assert.equal(vm.runInContext('OAuthNewProviderFields({provider:{id:"plugin-fixture"},draft:{}})',context),null,'all login cards mount full forms before selection');
const fields=vm.runInContext('OAuthNewProviderFields({provider:{id:"plugin-fixture"},draft:{providerConfigOpen:true},change(){}})',context);
assert.equal(input(fields,'oauth-provider-name').props.required,true);assert.ok(input(fields,'oauth-provider-prefix'));
(async()=>{
 for(const provider of ['codex','anthropic','gemini','meta','kimi','kimi-ai','antigravity','xai','devin','plugin-fixture']){
  context.provider=provider;await vm.runInContext('startOAuthProviderAuth(provider,null,{providerName:" Independent ",providerPrefix:" rewardee "})',context);
  const call=calls.at(-1);assert.equal(call.path,'/'+provider+'-auth-url');assert.equal(call.options.params.provider_name,'Independent');assert.equal(call.options.params.prefix,'rewardee');
 }
 await vm.runInContext('startOAuthProviderAuth("anthropic",null,{providerName:"Company Claude",providerPrefix:"company",authID:"claude.json"})',context);
 assert.equal(calls.at(-1).options.params.auth_id,'claude.json','reauthorization lost its exact existing credential');
 let finished=0,updated=[];context.update=(id,value)=>updated.push(value);context.finish=()=>finished++;
 assert.equal(vm.runInContext('oauthOnboardingSucceeded("codex",{status:"ok"},update,finish,directory)',context),false);assert.equal(finished,0);assert.match(updated.at(-1).error,/oauth.providerIncomplete/);
 assert.equal(vm.runInContext('oauthOnboardingSucceeded("plugin-fixture",{auth_id:"plugin.json",provider_id:"oauth-plugin-id",provider_name:"Plugin"},update,finish,directory)',context),true);
 assert.equal(finished,1);assert.equal(updated.at(-1).providerResult.authID,'plugin.json');assert.equal(updated.at(-1).providerName,'');assert.equal(updated.at(-1).providerConfigOpen,false);
 assert.equal(calls.filter(call=>call.method==='PATCH').length,0,'successful login requires a second manual provider write');
})().catch(error=>{console.error(error);process.exitCode=1});
`)
}

func TestOAuthOnboardingDistinguishesSavedCredentialFromLoginFailure(t *testing.T) {
	runOAuthOnboardingUIFixture(t, oauthOnboardingUIFixture+`
let updated;context.update=(_,value)=>{updated=value};
const message=vm.runInContext('oauthOnboardingFailed("codex",{auth_id:"business.json",provider_setup_required:true,error:"Credentials saved; provider setup requires attention: credentials saved; provider setup required: Name is occupied"},update,directory,"Authentication failed")',context);
assert.equal(message,"oauth.needsProviderSetup · Name is occupied");
assert.equal(updated.providerResult.authID,"business.json");
assert.equal(refreshed,1);
const error=vm.runInContext('oauthOnboardingFailed("codex",{error:"Provider denied access"},update,directory,"Authentication failed")',context);
assert.equal(error,"Authentication failed Provider denied access");
assert.equal(updated.providerResult,undefined);
assert.equal(refreshed,1);
`)
}

func TestOAuthProfileEditorUsesExactCredentialAndPreservesDraft(t *testing.T) {
	runOAuthOnboardingUIFixture(t, oauthOnboardingUIFixture+`
context.file={id:'claude.json',name:'claude.json',provider_name:'Company Claude',provider_id:'oauth-claude-fixture'};
context.onSaved=()=>saved++;context.onCancel=()=>{};const pending=[];read=()=>new Promise(resolve=>pending.push(resolve));
function form(){return render('OAuthProviderProfileForm({file,directory,open:true,close:onSaved})')}
const settle=()=>new Promise(setImmediate);
(async()=>{
 let tree=form();input(tree,'provider-name').props.onChange({target:{value:'Renamed Claude'}});input(tree,'prefix').props.onChange({target:{value:'edited'}});tree=form();
 pending.shift()({prefix:'old',excluded_models:['old-model'],access_token:'MUST_NOT_RETAIN_ACCESS',refresh_token:'MUST_NOT_RETAIN'});await settle();tree=form();
 assert.equal(input(tree,'provider-name').props.value,'Renamed Claude');assert.equal(input(tree,'prefix').props.value,'edited','late auth metadata replaced the user prefix');
 assert.ok(!JSON.stringify(hooks).includes('MUST_NOT_RETAIN'),'token metadata leaked into provider editor state');
 await walk(tree).find(node=>node.type==='form').props.onSubmit({preventDefault(){}});
 const write=calls.find(call=>call.method==='PATCH');assert.equal(write.path,'/auth-files/fields');assert.deepEqual(JSON.parse(JSON.stringify(write.body)),{name:'claude.json',provider_name:'Renamed Claude',prefix:'edited'});assert.equal(saved,1);
 hooks=[];effects=[];calls=[];read=async()=>({prefix:'existing',excluded_models:['old-*']});tree=form();await settle();tree=form();
 const picker=walk(tree).find(node=>node.type==='excluded-model-picker');
 assert.equal(picker.props.fileName,'claude.json');assert.equal(picker.props.value,'old-*');assert.equal(picker.props.disabled,false);
 picker.props.onChange('old-*\nnew-upstream');input(tree,'prefix').props.onChange({target:{value:''}});tree=form();
 await walk(tree).find(node=>node.type==='form').props.onSubmit({preventDefault(){}});
 const update=calls.find(call=>call.method==='PATCH').body;
 assert.equal(update.prefix,'','clearing prefix was omitted');assert.deepEqual([...update.excluded_models],['old-*','new-upstream']);
 hooks=[];effects=[];calls=[];context.op.patch=async(path,body)=>{calls.push({method:'PATCH',path,body});throw {data:{error:'provider name is occupied by Other'}}};tree=form();await settle();tree=form();input(tree,'provider-name').props.onChange({target:{value:'Retry name'}});tree=form();
 await walk(tree).find(node=>node.type==='form').props.onSubmit({preventDefault(){}});tree=form();assert.equal(input(tree,'provider-name').props.value,'Retry name');assert.ok(walk(tree).some(node=>(node.props?.children??[]).some(value=>typeof value==='string'&&value.includes('occupied by Other'))));
})().catch(error=>{console.error(error);process.exitCode=1});
`)
}

func TestOAuthProviderConfigurationHasOnePage(t *testing.T) {
	runOAuthOnboardingUIFixture(t, oauthOnboardingUIFixture+`
const file={id:'business.json',name:'business.json',provider:'codex',account_type:'oauth',label:'Same account'};
context.rawFiles=[file,{id:'claude.json',provider:'claude',account_type:'oauth'}, {id:'gemini.json',provider:'gemini-cli',account_type:'oauth'},
 {id:'plugin.json',provider:'plugin',account_type:'oauth'}, {id:'api-key',account_type:'api_key'}, {id:'runtime',runtime_only:true,account_type:'oauth'},
 {id:'plan:fixture',name:'plan:fixture',registration_id:'fixture',type:'codex',protected:true,status:'deployment_pending'}];
const mapped=vm.runInContext('oauthProviderFiles(rawFiles,[{connection_id:"business.json",id:"codex-pool-business",name:"Existing Business"}])',context);
assert.equal(mapped.length,5);assert.equal(mapped[0].provider_name,'Existing Business');assert.equal(mapped[0].id,'business.json');assert.equal(mapped[1].provider_name,'','legacy imported names were invented');
context.rawFiles=mapped;
vm.runInContext('usePanelRead=(path)=>({data:path==="/auth-files"?{files:rawFiles}:path==="/codex-oauth-providers"?{providers:[]}:path==="/codex-plan/status"?{connections:[]}: {"openai-compatibility":[]},refresh:async()=>{},pending:false,error:false})',context);
let tree=render('PanelAuthPage()');
assert.equal(walk(tree).find(node=>node.type==='auth-files').props.oauthDirectory.files.length,5);
assert.ok(walk(tree).some(node=>node.type?.name==='OAuthGlobalRules'));
tree=render('PanelOAuthPage()');assert.ok(walk(tree).some(node=>node.type==='oauth-login'));assert.ok(!walk(tree).some(node=>node.type?.name==='OAuthSavedProviders'));
context.dr=()=>({search:'?credential=business.json'});tree=render('PanelOAuthPage()');assert.equal(tree.type,'redirect');assert.equal(tree.props.to,'/auth-files?credential=business.json');
hooks=[];tree=render('OAuthProtectedConnections({directory:{...directory,files:rawFiles}})');
const protectedCards=walk(tree).filter(node=>node.type?.name==='OAuthSavedProviderCard');
assert.equal(protectedCards.length,1,'ordinary auth files were duplicated in the protected connections section');
assert.equal(protectedCards[0].props.file.id,'plan:fixture');
tree=render('OAuthConnectLink()');assert.equal(tree.props.to,'/oauth');
`)
}

func TestProtectedPlanControlsUseRegistrationID(t *testing.T) {
	runOAuthOnboardingUIFixture(t, oauthOnboardingUIFixture+`
context.file={id:'plan:fixture',name:'plan:fixture',registration_id:'fixture',protocol:'codex',protected:true,status:'ready',prefix:'plan'};
context.op.delete=async path=>calls.push({method:'DELETE',path});
context.onCancel=()=>{};
const card=()=>render('OAuthSavedProviderCard({file,directory})');
const form=()=>render('OAuthProviderProfileForm({file,directory,open:true,close:onCancel})');
const button=(tree,key)=>walk(tree).find(node=>node.type==='button'&&node.props.children[0]===key);
(async()=>{
 let tree=card();
 assert.ok(!walk(tree).some(node=>node.type==='a'&&node.props.href?.includes('download')));
 assert.ok(walk(tree).some(node=>node.type==='link'&&node.props.to==='/oauth?reauthorize=plan%3Afixture'));
 await button(tree,'users.disable').props.onClick();assert.equal(calls.at(-1).path,'/codex-plan/fixture');assert.equal(calls.at(-1).body.disabled,true);
 context.file.disabled=true;tree=card();await button(tree,'users.enable').props.onClick();assert.equal(calls.at(-1).body.disabled,false);
 await button(card(),'oauth.remove').props.onClick();assert.equal(calls.at(-1).method,'DELETE');assert.equal(calls.at(-1).path,'/codex-plan/fixture');
 hooks=[];effects=[];tree=form();input(tree,'provider-name').props.onChange({target:{value:'Official business connection'}});
 input(tree,'prefix').props.onChange({target:{value:'jobs'}});tree=form();
 await walk(tree).find(node=>node.type==='form').props.onSubmit({preventDefault(){}});
 assert.deepEqual(JSON.parse(JSON.stringify(calls.at(-1))),{method:'PATCH',path:'/codex-plan/fixture',body:{provider_name:'Official business connection',model_prefix:'jobs'}});
 assert.ok(calls.every(call=>!call.path.includes('/auth-files/download')),'protected credential was read by profile editor');
})().catch(error=>{console.error(error);process.exitCode=1});
`)
}

func TestOAuthPendingProfilesStayRecoverableAndDistinct(t *testing.T) {
	runOAuthOnboardingUIFixture(t, oauthOnboardingUIFixture+`
 const entries=[{id:'personal.json',name:'personal.json',label:'same@example.test',protocol:'codex',id_token:{plan_type:'prolite'},provider_id:'personal',provider_name:'Personal',provider_setup_required:true},
 {id:'business.json',name:'business.json',label:'same@example.test',protocol:'codex',account_type:'oauth',id_token:{plan_type:'team'}}];
 for(const file of entries){hooks=[];effects=[];context.file=file;
  const gear=vm.runInContext('oauthGearAttributes(file,"Other settings")',context);
  assert.equal(gear['data-oauth-credential'],file.id);
  assert.equal(gear['aria-label'],'oauth.credentialSettings');
  const tree=render('OAuthProviderProfileForm({file,directory,open:true,close(){}})');
  assert.ok(!walk(tree).some(node=>node.type==='link'&&node.props.to.startsWith('/quota')),'unsupported profile gets a broken quota link');
 }
 hooks=[];effects=[];context.file={...entries[0],provider_setup_required:false,supports_provider_quota:true};
 const tree=render('OAuthProviderProfileForm({file,directory,open:true,close(){}})');
 assert.ok(walk(tree).some(node=>node.type==='link'&&node.props.to==='/quota?provider=personal'));
`)
}

func TestOAuthSharedRulesStayCollapsedAndUseHostComponents(t *testing.T) {
	runOAuthOnboardingUIFixture(t, oauthOnboardingUIFixture+`
 let tree=render('OAuthGlobalRules({directory})');assert.ok(!walk(tree).some(node=>node.type?.name==='OAuthGlobalRuleEditors'),'global rules mount before Advanced is opened');
 walk(tree).find(node=>node.type==='details').props.onToggle({currentTarget:{open:true}});tree=render('OAuthGlobalRules({directory})');assert.ok(walk(tree).some(node=>node.type?.name==='OAuthGlobalRuleEditors'));
 hooks=[];effects=[];const routes=[];let loads=0;context.mr=()=>((...args)=>routes.push(args));context.jA='shared-exclusions';context.KA='shared-aliases';context.lj=()=>({loadExcluded:async()=>{loads++},loadModelAlias:async()=>{loads++}});
 tree=render('OAuthGlobalRuleEditors({directory})');assert.equal(loads,2);
 walk(tree).find(node=>node.type==='shared-exclusions').props.onEdit('codex');assert.equal(routes[0][0],'/auth-files/oauth-excluded?provider=codex');assert.equal(routes[0][1].state.fromAuthFiles,true);
 walk(tree).find(node=>node.type==='shared-aliases').props.onAdd();assert.equal(routes[1][0],'/auth-files/oauth-model-alias');
 `)
}

func TestOAuthPluginProjectsShareOneAuthoritativeSourceProfile(t *testing.T) {
	runOAuthOnboardingUIFixture(t, oauthOnboardingUIFixture+`
 context.files=[{id:'source.json:project:a',name:'project-a',provider:'gemini',account_type:'oauth',is_plugin_source:true,source_name:'source.json',source_auth_id:'source.json',provider_name:'Workspace',provider_id:'oauth-workspace'},
 {id:'source.json:project:b',name:'project-b',provider:'gemini',account_type:'oauth',is_plugin_source:true,source_name:'source.json',source_auth_id:'source.json',provider_name:'Workspace',provider_id:'oauth-workspace'},
 {id:'independent.json',name:'independent.json',provider:'gemini',account_type:'oauth'}];
 const files=vm.runInContext('oauthProviderFiles(files)',context);assert.equal(files.length,2);assert.equal(files[0].id,'source.json');assert.equal(files[0].name,'source.json');
 context.file=files[0];context.onCancel=()=>{};const form=()=>render('OAuthProviderProfileForm({file,directory,open:true,close:onCancel})');
 (async()=>{let tree=form();await new Promise(setImmediate);tree=form();await walk(tree).find(node=>node.type==='form').props.onSubmit({preventDefault(){}});
  assert.equal(calls[0].path,'/auth-files/download?name=source.json');assert.equal(calls.find(call=>call.method==='PATCH').body.name,'source.json','virtual project id was sent to source profile save');
 })().catch(error=>{console.error(error);process.exitCode=1});
 `)
}

func TestPlanOAuthLoginCollapsedByDefaultAndDistinguishesStandardCodexOAuth(t *testing.T) {
	runOAuthOnboardingUIFixture(t, oauthOnboardingUIFixture+`
 for(const key of ['oauth.advancedPlanSummary','oauth.planDistinctionHelp']){
  assert.ok(Array.isArray(registeredRows[key])&&registeredRows[key].length===4,'missing 4-locale registration for '+key);
  assert.ok(registeredRows[key].every(value=>typeof value==='string'&&value.trim().length>0),'empty locale entry for '+key);
 }
 assert.ok(registeredRows['oauth.planDistinctionHelp'].every(value=>value.includes('Codex OAuth')),'helper note should reference standard Codex OAuth in every locale');

 let tree=render('PlanOAuthLogin({directory})');
 assert.equal(tree.type,'details');
 assert.equal(tree.props.className,'console-oauth-advanced-plan');
 assert.equal(tree.props['data-oauth-plan-login'],true);
 assert.equal(tree.props.open,false,'Codex Plan disclosure should be collapsed when not reauthorizing');
 const summary=walk(tree).find(node=>node.type==='summary');
 assert.ok(summary&&(summary.props.children??[]).includes('oauth.advancedPlanSummary'));
 assert.ok(walk(tree).some(node=>node.type==='p'&&(node.props.children??[]).includes('oauth.planDistinctionHelp')),'missing explanatory note distinguishing Codex Plan from Codex OAuth');
 assert.ok(!walk(tree).some(node=>node.type==='form'),'PlanOAuthLogin form should stay hidden until Connect is clicked');

 tree.props.onToggle({currentTarget:{open:true}});
 tree=render('PlanOAuthLogin({directory})');
 assert.equal(tree.props.open,true,'toggling disclosure should open details');
 const card=walk(tree).find(node=>node.type==='card');
 assert.ok(card&&card.props.extra,'Connect button should be rendered in card extra before opening form');
 card.props.extra.props.onClick();
 tree=render('PlanOAuthLogin({directory})');
 assert.ok(walk(tree).some(node=>node.type==='form'),'clicking Connect should open PlanOAuthLogin form');

 hooks=[];effects=[];
 context.planFile={id:'plan:fixture',registration_id:'fixture',provider_name:'Official Plan',prefix:'plan',protected:true};
 tree=render('PlanOAuthLogin({directory,file:planFile})');
 assert.equal(tree.type,'details');
 assert.equal(tree.props.className,'console-oauth-advanced-plan');
 assert.equal(tree.props['data-oauth-plan-login'],true);
 assert.equal(tree.props.open,true,'Codex Plan disclosure should auto-expand when reauthorizing a plan file');
 assert.ok(walk(tree).some(node=>node.type==='form'),'PlanOAuthLogin form should auto-open when reauthorizing a plan file');
 assert.ok(walk(tree).some(node=>node.type==='p'&&(node.props.children??[]).includes('oauth.planDistinctionHelp')));
 const inputs=walk(tree).filter(node=>node.type==='input');
 assert.equal(inputs[0].props.value,'Official Plan');
 assert.equal(inputs[1].props.value,'plan');
 `)
}
