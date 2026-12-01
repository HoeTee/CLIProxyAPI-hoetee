package api

import "testing"

func TestOAuthProviderIdentityDoesNotDependOnWorkspacePlan(t *testing.T) {
	runOAuthOnboardingUIFixture(t, oauthOnboardingUIFixture+`
 context.files=[{id:'business.json',provider:'codex',account_type:'oauth',id_token:{plan_type:'team'},provider_id:'oauth-one',provider_name:'User named Business'},
 {id:'personal.json',provider:'codex',account_type:'oauth',id_token:{plan_type:'prolite'},provider_id:'oauth-two',provider_name:'User named Personal'},
 {id:'unknown-team-name.json',provider:'codex',account_type:'oauth'}, {id:'future.json',provider:'codex',account_type:'oauth',id_token:{plan_type:'future-plan'}}];
 const files=vm.runInContext('oauthProviderFiles(files)',context);assert.equal(files.length,4);assert.equal(files[0].provider_name,'User named Business');assert.equal(files[1].provider_name,'User named Personal');
 assert.equal(files[2].provider_name,'');assert.equal(files[3].provider_name,'');
 assert.deepEqual(Array.from(files,file=>file.id),context.files.map(file=>file.id),'workspace labeling changed credential binding');
 for(const file of files){hooks=[];effects=[];context.file=file;const tree=render('OAuthSavedProviderCard({file,directory})');const names=walk(tree).filter(node=>node.type==='strong').flatMap(node=>node.props.children);assert.ok(names.includes(file.provider_name||'oauth.pendingName'));assert.ok(!names.some(name=>/Premium|Standard/.test(name)),'plan inferred seat identity')}
 `)
}
