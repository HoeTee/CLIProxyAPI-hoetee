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
 CustomEvent,window:{addEventListener(){},removeEventListener(){},dispatchEvent(){},confirm:()=>true},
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
 const links=walk(tree).filter(node=>node.type==='link'&&node.props.to==='/oauth?reauthorize=plan%3Afixture');
 assert.equal(links.length,1);
 assert.ok(walk(tree.props.children[0]).includes(links[0]),'Plan reauthorization must be visible outside details');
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
 assert.equal(walk(tree).filter(node=>node.type==='input').length,0);
 assert.ok(walk(tree).some(node=>node.type==='strong'&&node.props.children[0]==='Official Plan'));
 assert.ok(walk(tree).some(node=>node.type==='code'&&node.props.children[0]==='plan'));
 assert.ok(walk(tree).some(node=>node.props.to==='/auth-files?credential=plan%3Afixture'));
 context.op.post=async(path,body)=>{calls.push({path,body});return {state:'plan-state',authorization_url:'https://example.test',connection:{registration_id:'fixture',state:'deployment_pending'}}};
 (async()=>{
  const submit=tree=>walk(tree).find(node=>node.type==='form').props.onSubmit({preventDefault(){}});
  await submit(tree);
  assert.equal(calls.at(-1).path,'/codex-plan/auth/start');
  assert.equal(calls.at(-1).body.registration_id,'fixture');
  assert.equal(calls.at(-1).body.manual_callback,true);
  assert.ok(!('provider_name' in calls.at(-1).body || 'model_prefix' in calls.at(-1).body));
  tree=render('PlanOAuthLogin({directory,file:planFile})');
  const cancel=()=>walk(tree).find(node=>node.type==='button'&&node.props.children[0]==='providers.cancel').props.onClick();
  const post=context.op.post;
  context.op.post=async()=>{throw new Error('network')};
  await cancel();
  tree=render('PlanOAuthLogin({directory,file:planFile})');
  assert.ok(walk(tree).some(node=>node.type==='input'&&node.props.type==='url'));
  context.op.post=post;
  await cancel();
  assert.equal(calls.at(-1).path,'/codex-plan/auth/cancel');
  assert.deepEqual({...calls.at(-1).body},{state:'plan-state'});
  await submit(render('PlanOAuthLogin({directory,file:planFile})'));
  tree=render('PlanOAuthLogin({directory,file:planFile})');
  const redirect='http://localhost/callback?code=sample&state=plan-state';
  walk(tree).find(node=>node.type==='input'&&node.props.type==='url').props.onChange({target:{value:redirect}});
  await submit(render('PlanOAuthLogin({directory,file:planFile})'));
  assert.equal(calls.at(-1).path,'/codex-plan/auth/callback');
  assert.deepEqual({...calls.at(-1).body},{state:'plan-state',redirect_url:redirect});
  tree=render('PlanOAuthLogin({directory,file:planFile})');
  const next=walk(tree).find(node=>node.type==='link');
  assert.equal(next.props.to,'/auth-files?deploy=plan%3Afixture');
  hooks=[];effects=[];
  context.dr=()=>({search:next.props.to.split('?')[1]});
  context.planFile.status='deployment_pending';
  const card=()=>render('OAuthSavedProviderCard({file:planFile,directory})');
  card();tree=card();
  assert.equal(walk(tree).find(node=>node.type==='details').props.open,true);
  assert.equal(walk(tree).find(node=>node.type?.name==='PlanDeploymentConfirmation').props.targeted,true);
  hooks=[];effects=[];context.planFile.id='plan:other';
  card();assert.equal(walk(card()).find(node=>node.type==='details').props.open,false);
 })().catch(error=>{console.error(error);process.exitCode=1});
 `)
}

func TestCodexOAuthProfileUsesManualModelSelectorInsteadOfExclusions(t *testing.T) {
	runOAuthOnboardingUIFixture(t, oauthOnboardingUIFixture+`
context.file={id:'codex-staff.json',name:'codex-staff.json',protocol:'codex',provider:'codex',provider_name:'codex-staff',provider_id:'codex-pool-staff',prefix:'staff',selected_models:[]};
context.onSaved=()=>saved++;context.onCancel=()=>{};
context.op.post=async(path,body)=>{calls.push({method:'POST',path,body});return {models:[
 {id:'gpt-6.1-sol',display_name:'GPT-6.1-Sol'},
 {id:'gpt-6.2-sol',display_name:'GPT-6.2-Sol'},
 {id:'gpt-6-luna',display_name:'GPT-6-Luna'}
],release_version:'0.114.0',fetched_at:'2026-12-12T07:55:00Z',source:'upstream'};};
read=async(path)=>({prefix:'staff',selected_models:[]});
function form(){return render('OAuthProviderProfileForm({file,directory,open:true,close:onSaved})')}
const settle=()=>new Promise(setImmediate);
(async()=>{
 let tree=form();await settle();tree=form();
 assert.ok(!walk(tree).some(node=>node.type==='excluded-model-picker'),'Codex OAuth must not render excluded_models picker');
 const selector=walk(tree).find(node=>node.type?.name==='CodexOAuthModelSelector');
 assert.ok(selector,'Codex OAuth must render CodexOAuthModelSelector');

 // Renaming a legacy Codex credential without touching models must omit selected_models from PATCH.
 input(tree,'provider-name').props.onChange({target:{value:'codex-staff-renamed'}});tree=form();
 await walk(tree).find(node=>node.type==='form').props.onSubmit({preventDefault(){}});
 const renamePatch=calls.find(call=>call.method==='PATCH');
 assert.equal(renamePatch.path,'/auth-files/fields');
 assert.equal('selected_models' in renamePatch.body,false,'unchanged legacy Codex credential must not write selected_models');

 // Render CodexOAuthModelSelector directly to exercise live fetch -> search -> select all -> add -> reopen refresh -> manual add -> remove -> save.
 hooks=[];effects=[];calls=[];
 let selected=[];
 context.onSelect=next=>{selected=next};
 const renderSelector=()=>{context.curSelected=selected;return render('(()=>{const [checked,setChecked]=y.useState([]);return CodexOAuthModelSelector({file,checked,setChecked,selectedModels:curSelected,disabled:false,onChange:onSelect})})()')};
 let st=renderSelector();await settle();st=renderSelector();
 assert.equal(calls.filter(c=>c.method==='GET').length,0,'opening CodexOAuthModelSelector must not pre-fetch cached/static models before user clicks Fetch');
 const fetchBtn=walk(st).find(node=>node.type==='button'&&node.props['data-codex-models-fetch']);
 assert.ok(walk(fetchBtn).some(node=>node.type==='span'&&(node.props?.children??[]).includes('oauth.codexFetchFromEndpoint')),'top button must stay labeled Fetch from endpoint');
 await fetchBtn.props.onClick();await settle();st=renderSelector();
 assert.equal(calls.filter(c=>c.method==='POST'&&c.path==='/auth-files/models/refresh').length,1);
 assert.ok(walk(st).some(node=>node.props?.['data-codex-release']==='0.114.0'),'release version chip missing');
 assert.ok(walk(st).some(node=>node.props?.['data-codex-fetched-at']==='2026-12-12T07:55:00Z'),'live fetched_at chip missing');
 assert.ok(walk(st).some(node=>node.type==='button'&&node.props['data-codex-models-reload']),'reload button missing inside discovery panel');
 assert.ok(walk(st).some(node=>node.type==='button'&&node.props['data-codex-discovery-close']),'close button missing in discovery footer');
 const fetchBtnAfter=walk(st).find(node=>node.type==='button'&&node.props['data-codex-models-fetch']);
 assert.ok(walk(fetchBtnAfter).some(node=>node.type==='span'&&(node.props?.children??[]).includes('oauth.codexFetchFromEndpoint')),'top button must keep Fetch from endpoint label after loading');

 // Filter by "sol", select all visible (2 models), add selected; added items render clean tag without checkbox.
 input(st,'codex-model-search').props.onChange({target:{value:'sol'}});st=renderSelector();
 assert.equal(walk(st).filter(node=>node.props?.['data-codex-discovered-model']).length,2);
 input(st,'codex-select-all').props.onChange();st=renderSelector();
 walk(st).find(node=>node.type==='button'&&node.props['data-codex-add-selected']).props.onClick();st=renderSelector();
 assert.deepEqual([...selected],['gpt-6.1-sol','gpt-6.2-sol']);
 const addedRow=walk(st).find(node=>node.props?.['data-codex-discovered-model']==='gpt-6.1-sol');
 assert.ok(!walk(addedRow).some(node=>node.type==='input'&&node.props.type==='checkbox'),'already-added item should show clean Added tag without checkbox');
 walk(st).find(node=>node.type==='button'&&node.props['data-codex-discovery-close']).props.onClick();st=renderSelector();
 assert.ok(!walk(st).some(node=>node.props?.['data-codex-discovery-panel']),'close button should collapse discovery panel');

 // Re-opening via Fetch from endpoint must trigger a fresh live POST /auth-files/models/refresh.
 await walk(st).find(node=>node.type==='button'&&node.props['data-codex-models-fetch']).props.onClick();await settle();st=renderSelector();
 assert.equal(calls.filter(c=>c.method==='POST'&&c.path==='/auth-files/models/refresh').length,2,'re-opening via Fetch from endpoint must perform a fresh live POST refresh');
 walk(st).find(node=>node.type==='button'&&node.props['data-codex-discovery-close']).props.onClick();st=renderSelector();

 // Add a custom model manually, reject invalid comma/space ID, then remove gpt-6.1-sol.
 input(st,'codex-custom-model').props.onChange({target:{value:'bad,model'}});st=renderSelector();
 walk(st).find(node=>node.type==='button'&&node.props['data-codex-manual-add']).props.onClick();st=renderSelector();
 assert.deepEqual([...selected],['gpt-6.1-sol','gpt-6.2-sol'],'comma-separated manual model should be rejected');
 input(st,'codex-custom-model').props.onChange({target:{value:'custom-codex-x'}});st=renderSelector();
 walk(st).find(node=>node.type==='button'&&node.props['data-codex-manual-add']).props.onClick();st=renderSelector();
 assert.deepEqual([...selected],['gpt-6.1-sol','gpt-6.2-sol','custom-codex-x']);
 walk(st).find(node=>node.type==='button'&&node.props['data-codex-remove-model']==='gpt-6.1-sol').props.onClick();st=renderSelector();
 assert.deepEqual([...selected],['gpt-6.2-sol','custom-codex-x']);

 // Async race: an aborted/stale POST refresh from a previous open must not overwrite the latest state.
 hooks=[];effects=[];calls=[];selected=[];
 let resolveStalePost;
 const origPost=context.op.post;
 context.op.post=()=>new Promise(resolve=>{resolveStalePost=resolve;});
 st=renderSelector();
 walk(st).find(node=>node.type==='button'&&node.props['data-codex-models-fetch']).props.onClick();st=renderSelector();
 context.file={...context.file,id:'codex-other.json'};
 st=renderSelector();
 resolveStalePost({models:[{id:'stale-model'}],release_version:'0.0.1',source:'upstream'});await settle();st=renderSelector();
 assert.ok(!walk(st).some(node=>node.props?.['data-codex-discovered-model']==='stale-model'),'stale POST overwrote new credential selector state');
 context.file={...context.file,id:'codex-staff.json'};
 context.op.post=origPost;

 // Saving through OAuthProviderProfileForm sends selected_models and not excluded_models.
 hooks=[];effects=[];calls=[];
 tree=form();await settle();tree=form();
 walk(tree).find(node=>node.type?.name==='CodexOAuthModelSelector').props.onChange(['gpt-6.2-sol','custom-codex-x']);tree=form();
 await walk(tree).find(node=>node.type==='form').props.onSubmit({preventDefault(){}});
 const savePatch=calls.find(call=>call.method==='PATCH');
 assert.deepEqual([...savePatch.body.selected_models],['gpt-6.2-sol','custom-codex-x']);
 assert.equal('excluded_models' in savePatch.body,false,'Codex OAuth save must not emit excluded_models');
})().catch(error=>{console.error(error);process.exitCode=1});
`)
}

func TestCodexOAuthSaveIncludesCheckedModelsAndPrunesRemovedAliases(t *testing.T) {
	runOAuthOnboardingUIFixture(t, oauthOnboardingUIFixture+`
context.file={id:"id",name:"staff.json",protocol:"codex",provider_name:"Staff",selected_models:["keep","drop"],
  model_aliases:[{name:"keep",alias:"writer"},{name:"drop",alias:"obsolete"}]};
const invalidated=[];
context.window=new EventTarget();
context.invalidate=names=>invalidated.push([...names]);
render("useOAuthFileInvalidation(invalidate)");
hooks=[];
let models=[{id:"add"},{id:"gone"},{id:"keep"}];
context.op.post=async()=>({models});
context.close=()=>saved++;
context.selectorProps=tree=>walk(tree).find(n=>n.type?.name==="CodexOAuthModelSelector").props;
const renderSheet=()=>render('(()=>{const sheet=OAuthProviderProfileForm({file,directory,open:true,close});const props=selectorProps(sheet);return {sheet,props,selector:CodexOAuthModelSelector(props)}})()');
const click=(key,value=true)=>walk(renderSheet().selector).find(n=>n.props?.[key]===value).props.onClick();
(async()=>{
 renderSheet();
 renderSheet().props.aliasFields.onAlias("DROP","invalid alias");
 click("data-codex-remove-model","drop");
 click("data-codex-models-fetch");
 await new Promise(setImmediate);
 input(renderSheet().selector,"codex-select-all").props.onChange();
 models=[{id:"keep"},{id:"add"},{id:"other"}];
 await click("data-codex-models-reload");
 const {sheet,props}=renderSheet();
 assert.deepEqual([...props.checked],["add"]);
 await walk(sheet).find(n=>n.type==="form").props.onSubmit({preventDefault(){}});
 assert.equal(saved,1);
 const patch=calls.at(-1).body;
 assert.deepEqual([...patch.selected_models],["keep","add"]);
 assert.deepEqual(Array.from(patch.model_aliases,a=>a.name),["keep"]);
 assert.deepEqual(invalidated,[["staff.json"]]);
})().catch(error=>{console.error(error);process.exitCode=1});
`)
}

func TestOAuthProfileEditorOptionBSharedFieldsAndSheetSize(t *testing.T) {
	runOAuthOnboardingUIFixture(t, oauthOnboardingUIFixture+`
for(const key of ['oauth.priority','oauth.priorityInvalid','oauth.disableEntry','oauth.disableEntryHelp','oauth.disableCooling','oauth.disableCoolingHelp']){
 assert.ok(Array.isArray(registeredRows[key])&&registeredRows[key].length===4,'missing 4-locale registration for '+key);
 assert.ok(registeredRows[key].every(value=>typeof value==='string'&&value.trim().length>0),'empty locale entry for '+key);
}
context.onSaved=()=>saved++;
const settle=()=>new Promise(setImmediate);
(async()=>{
 // Protected Plan keeps compact md Sheet without priority/disabled/disable-cooling controls.
 context.file={id:'plan:fixture',name:'plan:fixture',registration_id:'fixture',protocol:'codex',protected:true,provider_name:'Official Plan',prefix:'plan'};
 let tree=render('OAuthProviderProfileForm({file,directory,open:true,close:onSaved})');
 assert.equal(tree.props.size,'md');
 assert.equal(input(tree,'priority'),undefined);
 assert.equal(input(tree,'disabled'),undefined);
 assert.equal(input(tree,'disable-cooling'),undefined);

 // Plugin virtual source credentials omit priority/disabled/disable-cooling because backend source profile only allows name/prefix/excluded_models.
 hooks=[];effects=[];
 context.file={id:'source.json',name:'source.json',protocol:'gemini',is_plugin_source:true,provider_name:'Workspace',excluded_models:[]};
 tree=render('OAuthProviderProfileForm({file,directory,open:true,close:onSaved})');
 assert.equal(tree.props.size,'lg');
 assert.equal(input(tree,'priority'),undefined);
 assert.equal(input(tree,'disabled'),undefined);
 assert.equal(input(tree,'disable-cooling'),undefined);

 // File-based OAuth uses lg Sheet matching OpenAI Compatible, links labels via htmlFor/id, and hydrates priority/disabled/disable_cooling.
 hooks=[];effects=[];calls=[];
 context.file={id:'codex-staff.json',name:'codex-staff.json',protocol:'codex',provider:'codex',provider_name:'codex-staff',prefix:'staff'};
 read=async()=>({prefix:'staff',priority:7,disabled:true,'disable-cooling':true,selected_models:['gpt-6.2-sol']});
 const form=()=>render('OAuthProviderProfileForm({file,directory,open:true,close:onSaved})');
 tree=form();await settle();tree=form();
 assert.equal(tree.props.size,'lg');
 assert.equal(walk(tree).find(n=>n.type==='form').props.noValidate,true);
 for(const [fieldName,suffix] of [['provider-name','-name'],['prefix','-prefix'],['priority','-priority']]){
  const el=input(tree,fieldName);
  assert.equal(el.props.id,'form-id'+suffix,'input '+fieldName+' missing id');
  assert.ok(walk(tree).some(n=>n.type==='label'&&n.props.htmlFor==='form-id'+suffix),'label missing htmlFor for '+fieldName);
 }
 assert.equal(input(tree,'priority').props.value,'7');
 assert.equal(input(tree,'disabled').props.checked,true);
 assert.equal(input(tree,'disable-cooling').props.checked,true);
 // Hydrated persistedDisabled flows to status chip and CodexOAuthModelSelector.
 assert.ok(walk(tree).some(n=>n.props?.className==='console-chip'&&(n.props.children??[]).includes('users.disabled')));
 assert.equal(walk(tree).find(n=>n.type?.name==='CodexOAuthModelSelector').props.credentialDisabled,true);

 // Submitting without touching priority/disabled/disable-cooling omits them from PATCH.
 await walk(tree).find(node=>node.type==='form').props.onSubmit({preventDefault(){}});
 let patch=calls.find(c=>c.method==='PATCH');
 assert.deepEqual(JSON.parse(JSON.stringify(patch.body)),{name:'codex-staff.json',provider_name:'codex-staff'});

 // Non-integer priority blocks submission with oauth.priorityInvalid.
 calls=[];
 input(tree,'priority').props.onChange({target:{value:'1.5'}});tree=form();
 await walk(tree).find(node=>node.type==='form').props.onSubmit({preventDefault(){}});tree=form();
 assert.equal(calls.filter(c=>c.method==='PATCH').length,0,'invalid priority should not issue PATCH');
 assert.ok(walk(tree).some(node=>(node.props?.children??[]).includes('oauth.priorityInvalid')));

 // Updating priority, disabled, and disable-cooling emits exact typed fields.
 input(tree,'priority').props.onChange({target:{value:'12'}});
 input(tree,'disabled').props.onChange({target:{checked:false}});
 input(tree,'disable-cooling').props.onChange({target:{checked:false}});
 tree=form();
 await walk(tree).find(node=>node.type==='form').props.onSubmit({preventDefault(){}});
 patch=calls.find(c=>c.method==='PATCH');
 assert.deepEqual(JSON.parse(JSON.stringify(patch.body)),{
  name:'codex-staff.json',provider_name:'codex-staff',priority:12,disabled:false,disable_cooling:false
 });

 // Clearing priority emits priority: null.
 calls=[];
 input(tree,'priority').props.onChange({target:{value:''}});tree=form();
 await walk(tree).find(node=>node.type==='form').props.onSubmit({preventDefault(){}});
 patch=calls.find(c=>c.method==='PATCH');
 assert.equal(patch.body.priority,null,'clearing priority must send null');

 // CodexOAuthModelSelector details preserves user collapse across parent re-renders.
 hooks=[];effects=[];
 context.curSelected=[];context.onSelect=()=>{};
 const renderSel=()=>render('(()=>{const [checked,setChecked]=y.useState([]);return CodexOAuthModelSelector({file,checked,setChecked,selectedModels:curSelected,disabled:false,credentialDisabled:false,onChange:onSelect})})()');
 let st=renderSel();await settle();st=renderSel();
 assert.equal(st.props.open,true);
 st.props.onToggle({currentTarget:{open:false}});
 st=renderSel();
 assert.equal(st.props.open,false,'collapsed custom models details snapped back open on re-render');

 // Verify CSS specificity guards and duplicate details::before suppression exist in console_panel.css.
 const css=fs.readFileSync('console_panel.css','utf8');
 assert.ok(css.includes('.console-codex-models > .console-codex-models-summary::before'),'missing ::before suppression for Codex models details');
 assert.ok(css.includes('.console-editor-sheet .console-shared-form input.console-codex-search-input:not([type="checkbox"]):not([type="radio"])'),'missing high-specificity search input override');
 assert.ok(css.includes('background: var(--primary-color, var(--console-action));'),'apply button must use high-contrast primary token');
})().catch(error=>{console.error(error);process.exitCode=1});
`)
}

func TestOAuthCredentialAction(t *testing.T) {
	runOAuthOnboardingUIFixture(t, oauthOnboardingUIFixture+`
const navigations=[],events=[],notices=[],quota=[],models=[];
Object.assign(context,{mr:()=>url=>navigations.push(url),Cs:'refresh',oO:'busy',consoleNotify:key=>notices.push(key)});
const host=new EventTarget();
context.window=host;
host.addEventListener('console-auth-files-reload',e=>events.push(e.type));
context.wm={getState:()=>({clearQuotaCache:names=>quota.push([...names])})};
context.rj=(invalidate,names)=>{invalidate(names);context.wm.getState().clearQuotaCache(names)};
context.invalidate=names=>models.push([...names]);
render('useOAuthFileInvalidation(invalidate)');
const detach=hooks[0].cleanup;
hooks=[];
context.file={id:'exact +.json',name:'saved.json',auth_index:'idx',oauth_provider:'codex',reauthorize_supported:true,refresh_supported:true};
const action=()=>render('OAuthCredentialAction({file})');
(async()=>{
 let release;
 context.op.post=(path,body)=>{calls.push({path,body});return new Promise(resolve=>{release=resolve})};
 const click=action().props.onClick;
 const pending=click();await click();assert.equal(action().props.disabled,true);
 assert.equal(calls.length,1);assert.equal(calls[0].path,'/auth-files/refresh');assert.equal(calls[0].body.auth_index,'idx');
 release({ok:true,rotated:true});await pending;
 assert.ok(events.includes('console-auth-files-reload'));assert.ok(notices.includes('oauth.refreshed'));assert.equal(navigations.length,0);
 assert.deepEqual(quota,[['saved.json']]);assert.deepEqual(models,quota);
 context.op.post=async()=>({ok:true,rotated:false});
 await action().props.onClick();
 assert.equal(quota.length,1);assert.equal(models.length,1);
 detach();
 context.directory.files.push(context.file);
 vm.runInContext('oauthOnboardingSucceeded("codex",{auth_id:file.id,provider_id:"pool"},()=>{},()=>{},directory)',context);
 assert.deepEqual(quota,[['saved.json'],['saved.json']]);
 vm.runInContext('oauthOnboardingSucceeded("codex",{auth_id:file.id,provider_id:"pool",rotated:false},()=>{},()=>{},directory)',context);
 assert.equal(quota.length,2);
 context.op.post=async()=>{throw {data:{error:'network timeout'}}};
 await action().props.onClick();assert.equal(navigations.length,0);assert.equal(notices.at(-1),'oauth.refreshFailed');
 for(const data of [{requires_relogin:true},{error:'refresh_token_invalidated'},{error:'refresh_token_reused'},{error:'invalid_grant'}]){
  context.op.post=async()=>{throw {data}};
  const count=navigations.length;
  await action().props.onClick();assert.equal(navigations.length,count+1);assert.equal(navigations.at(-1),'/oauth?reauthorize=exact%20%2B.json');
 }
 for(const provider of ['devin','kimi-ai']){
  context.file={...context.file,oauth_provider:provider,refresh_supported:false};
  context.op.post=async()=>{throw Error('unexpected refresh')};
  const count=navigations.length;
  await action().props.onClick();assert.equal(navigations.length,count+1);
 }
 context.directory.files=[context.file];context.drafts={};context.dr=()=>({search:navigations.at(-1).split('?')[1]});
 context.update=(p,draft)=>{context.drafts={...context.drafts,[p]:draft}};
 context.start=p=>{context.provider=p;return vm.runInContext('startOAuthProviderAuth(provider,null,drafts[provider])',context)};
 hooks=[];calls=[];
 let invalidated=0;
 context.attempts={get:()=>({invalidate:()=>invalidated++})};
 for(let i=0;i<3;i++)render('useOAuthReauthorization(update,directory,drafts,start,attempts)');
 assert.equal(invalidated,1);
 assert.equal(context.drafts['kimi-ai'].providerResult,undefined);
 assert.equal(calls.length,1);assert.equal(calls[0].path,'/kimi-ai-auth-url');
 assert.deepEqual({...calls[0].options.params},{auth_id:context.file.id});
 assert.ok(!input(render('OAuthNewProviderFields({provider:{id:provider},draft:drafts[provider]})'),'oauth-provider-name'));
})().catch(error=>{console.error(error);process.exitCode=1});
`)
}

func TestOAuthModelAliasEditor(t *testing.T) {
	runOAuthOnboardingUIFixture(t, oauthOnboardingUIFixture+`
context.usePanelRead=()=>({data:{models:[{id:"team-original",upstream_id:"raw"}]}});
context.close=()=>{};
(async()=>{
 for (const protocol of ["codex","plan","claude"]) {
 hooks=[];effects=[];calls=[];
 context.file={id:protocol,registration_id:"verified",protocol,protected:protocol==="plan",provider_name:"Test",prefix:"team",excluded_models:[],selected_models:["raw"]};
 const form=()=>render("OAuthProviderProfileForm({file,directory,open:true,close})");
 function editor(tree) {
   const node=walk(tree).find(n=>["OAuthModelAliases","CodexOAuthModelSelector"].includes(n.type?.name));
   context.fields=node.props.aliasFields||node.props;
   return vm.runInContext("OAuthModelAliases(fields)",context);
 }
 let tree=form();
 if(protocol==="claude"){
   const picker=walk(tree).find(n=>n.type==="excluded-model-picker").props;
   const option=picker.modelToOption({id:"team-writer",upstream_id:"raw",display_name:"Friendly"});
   assert.equal(option.id,"raw");assert.equal(option.display_name,"team-writer");
   assert.equal(picker.modelToOption({id:"plain"}).id,"plain");
   picker.onChange(option.id+"\ncustom-*");
 }
 input(editor(tree),"model-alias-raw").props.onChange({target:{value:"writer"}});
 tree=form();
 assert.ok(JSON.stringify(editor(tree)).includes("team-writer"));
 await walk(tree).find(n=>n.type==="form").props.onSubmit({preventDefault(){}});
 const write=calls.at(-1);
 assert.equal(write.path,protocol==="plan"?"/codex-plan/verified":"/auth-files/fields");
 if(protocol==="claude")assert.deepEqual([...write.body.excluded_models],["raw","custom-*"]);
 assert.deepEqual(JSON.parse(JSON.stringify(write.body.model_aliases)),[{name:"raw",alias:"writer",fork:false,"force-mapping":true,"display-name":"writer"}]);
 input(editor(form()),"model-alias-raw").props.onChange({target:{value:""}});
 assert.equal(editor(form()).props.children.flat(Infinity).length>0,true);
 assert.equal(context.fields.aliases.length,0);
 }
})().catch(error=>{console.error(error);process.exitCode=1});
`)
}

func TestAuthFileQuotaActionsRetryAndRefresh(t *testing.T) {
	runOAuthOnboardingUIFixture(t, oauthOnboardingUIFixture+`
let refreshes = 0;
context.Cs = props => ({type: 'icon-refresh', props});
context.onRefresh = () => { refreshes++; };
context.t = key => key;
context.styles = {quotaCardActions: 'actions', quotaResetCreditButton: 'btn'};
context.file = {id: 'codex-a.json', name: 'codex-a.json', reauthorize_supported: true};

assert.equal(render('AuthFileQuotaActions({file, status: "idle", enabled: true, onRefresh, t, styles})'), null);

const errTree = render('AuthFileQuotaActions({file, status: "error", errorStatus: 503, enabled: true, onRefresh, t, styles})');
const errButtons = walk(errTree).filter(n => n.type === context.U);
assert.equal(errButtons.length, 1);
assert.equal(errButtons[0].props.disabled, false);
assert.ok(JSON.stringify(errButtons[0]).includes('oauth.retryQuota'));
assert.equal(walk(errTree).filter(n => n.type === context.Yi).length, 0);
errButtons[0].props.onClick();
assert.equal(refreshes, 1);

const unauthTree = render('AuthFileQuotaActions({file, status: "error", errorStatus: 401, enabled: true, onRefresh, t, styles})');
const reloginLinks = walk(unauthTree).filter(n => n.type === context.Yi);
assert.equal(reloginLinks.length, 1);
assert.equal(reloginLinks[0].props.to, '/oauth?reauthorize=codex-a.json');

context.resetButton = {type: 'reset-stub', props: {}};
const okTree = render('AuthFileQuotaActions({file, status: "success", enabled: true, resetButton, onRefresh, t, styles})');
const okButtons = walk(okTree).filter(n => n.type === context.U);
assert.equal(okButtons.length, 1);
assert.ok(JSON.stringify(okButtons[0]).includes('auth_files.quota_refresh_single'));
assert.ok(walk(okTree).some(n => n.type === 'reset-stub'));
okButtons[0].props.onClick();
assert.equal(refreshes, 2);

const loadTree = render('AuthFileQuotaActions({file, status: "loading", enabled: true, onRefresh, t, styles})');
assert.equal(walk(loadTree).find(n => n.type === context.U).props.disabled, true);
assert.equal(walk(loadTree).find(n => n.type === context.U).props.loading, true);

const disabledTree = render('AuthFileQuotaActions({file, status: "error", enabled: false, onRefresh, t, styles})');
assert.equal(walk(disabledTree).find(n => n.type === context.U).props.disabled, true);
`)
}
