package api

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestGLMModelReadinessLabelsAndToggleGuard(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node unavailable")
	}
	fixture := `const assert=require('node:assert/strict'),vm=require('node:vm'),fs=require('node:fs');
const hooks=[];let index=0,writes=[];const rows={};
const data={revision:'r1',policy_configured:true,enabled_models:['glm-5.4'],models:[
 {name:'glm-5.4',configured:true,enabled:true,priced:false,callable:false,unavailable_reason:'rate_unverified'}]};
const context={Intl,Date,URLSearchParams,BigInt,Set,Yi:'link',historyStamp:x=>x,
 consoleRegisterRows(entries){Object.assign(rows,entries)},consoleText:key=>rows[key]?.[1]??key,
 y:{createElement:(type,props,...children)=>({type,props:{...props,children}}),
 useState(initial){const k=index++;if(!(k in hooks))hooks[k]=typeof initial==='function'?initial():initial;return[hooks[k],v=>hooks[k]=typeof v==='function'?v(hooks[k]):v]},
 useRef(value){const k=index++;return hooks[k]??(hooks[k]={current:value})},useEffect(){}},
 op:{patch:async(path,body)=>{writes.push(body);data.enabled_models=body.policy['allowed-models'];data.models[0].enabled=data.enabled_models.includes('glm-5.4')}}};
vm.createContext(context);vm.runInContext(fs.readFileSync(process.argv[2],'utf8'),context);
context.models=data.models;
function render(){index=0;return vm.runInContext('GLMProviderModelReadiness({models})',context)}
function walk(n){return !n||typeof n!=='object'?[]:[n,...(n.props?.children??[]).flat(Infinity).flatMap(walk)]}
function text(n){return typeof n==='string'?n:!n||typeof n!=='object'?'':(n.props?.children??[]).flat(Infinity).map(text).join(' ')}
(async()=>{let tree=render(),box=walk(tree).find(n=>n.type==='input');
 assert.ok(text(tree).includes('已配置'),'configured model is indistinguishable from callable');
 assert.ok(text(tree).includes('暂不可调用'),'unavailable state missing');
 assert.ok(text(tree).includes('费率未就绪'),'unavailable reason missing');
 assert.equal(box,undefined,'rate display duplicates the authoritative connection model editor');
 assert.ok(walk(tree).some(n=>n.type==='link'&&n.props.to==='/ai-providers'),'missing model configuration entry');
 assert.equal(writes.length,0,'viewing readiness changed model configuration');
 Object.assign(data.models[0],{priced:true,enabled:true,callable:false,unavailable_reason:'provider_disabled'});tree=render();assert.ok(text(tree).includes('提供商已停用'));assert.equal(walk(tree).find(n=>n.props?.['data-model-readiness']).props['data-model-readiness'],'unavailable');
 Object.assign(data.models[0],{callable:true,unavailable_reason:''});tree=render();assert.ok(text(tree).includes('配置就绪'));assert.ok(text(tree).includes('用户权限'));
})().catch(error=>{console.error(error);process.exitCode=1});`
	path := filepath.Join(t.TempDir(), "readiness.cjs")
	if err := os.WriteFile(path, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("client_quota_panel.js")
	if err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(node, path, script).CombinedOutput(); err != nil {
		t.Fatalf("model readiness UI failed: %v\n%s", err, output)
	}
}
