package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	sdkaccess "github.com/router-for-me/CLIProxyAPI/v7/sdk/access"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

func TestArkWorkbenchPreservesConnectionSettings(t *testing.T) {
	t.Setenv("MANAGEMENT_PASSWORD", "")
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(`
remote-management: {secret-key: workbench-admin}
clients:
  - {id: studio, api-key: workbench-studio}
  - {id: designer, api-key: workbench-designer}
usage-board:
  providers: {openai-compatible-existing: true}
openai-compatibility:
  - name: existing
    protocol: ark-agent-plan
    base-url: http://127.0.0.1:1/api/plan/v3
    api-key-entries:
      - {api-key: workbench-primary, weight: 3, proxy-url: direct}
      - {api-key: workbench-extra, weight: 0, proxy-url: direct}
      - {api-key: workbench-last, weight: 1}
    ark-plan:
      account-id: established-account
      access-key-env: WORKBENCH_TEST_AK
      secret-key-env: WORKBENCH_TEST_SK
      unknown-quota: allow
      snapshot-ttl-seconds: 777
      monthly-allocations: {studio: "60"}
`), 0600); err != nil {
		t.Fatal(err)
	}
	load := func() *config.Config {
		t.Helper()
		cfg, err := config.LoadConfig(path)
		if err != nil {
			t.Fatal(err)
		}
		cfg.AuthDir = dir
		return cfg
	}
	cfg := load()
	previous := cfg.OpenAICompatibility[0]
	var server *Server
	server = NewServer(cfg, coreauth.NewManager(nil, nil, nil), sdkaccess.NewManager(), path,
		WithLocalManagementPassword("workbench-admin"),
		WithConfigReloadHook(func(_ context.Context, cfg *config.Config) { server.UpdateClients(cfg) }))
	t.Cleanup(func() { _ = server.Stop(context.Background()) })
	write := func(method, route string, status int, body any) {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal("marshal test request")
		}
		r := httptest.NewRequest(method, "/v0/management"+route, bytes.NewReader(data))
		r.RemoteAddr = "127.0.0.1:12345"
		r.Header.Set("Authorization", "Bearer workbench-admin")
		r.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		server.Handler().ServeHTTP(out, r)
		if out.Code != status {
			t.Fatalf("%s returned %d, want %d", method, out.Code, status)
		}
	}
	patch := func(id string, value map[string]any) {
		t.Helper()
		write(http.MethodPatch, "/openai-compatibility", http.StatusOK, map[string]any{"provider_id": id, "value": value})
	}
	patch(previous.ProviderKey(), map[string]any{"name": "renamed"})
	models := []config.OpenAICompatibilityModel{{Name: arkplan.Model, Alias: "workbench-image",
		Operations: []config.ModelOperation{config.OperationImageGeneration}}}
	write(http.MethodPatch, "/openai-compatibility", http.StatusOK, map[string]any{
		"provider_id": previous.ProviderKey(), "expected_models": []config.OpenAICompatibilityModel{},
		"value": map[string]any{"models": models},
	})
	current := load().OpenAICompatibility[0]
	if !reflect.DeepEqual(current.APIKeyEntries, previous.APIKeyEntries) ||
		!reflect.DeepEqual(current.ArkPlan, previous.ArkPlan) || !reflect.DeepEqual(current.Models, models) {
		t.Fatal("name or model save changed credentials, Ark settings, or model fields")
	}
	disabled := slices.Clone(models)
	disabled[0].Disabled = true
	updateModels := func(expected, next []config.OpenAICompatibilityModel, status int) {
		t.Helper()
		write(http.MethodPatch, "/openai-compatibility", status, map[string]any{
			"provider_id": previous.ProviderKey(), "expected_models": expected, "value": map[string]any{"models": next},
		})
	}
	updateModels(models, disabled, http.StatusOK)
	updateModels(models, nil, http.StatusConflict)
	if saved := load().OpenAICompatibility[0]; saved.Disabled || !reflect.DeepEqual(saved.Models, disabled) {
		t.Fatal("disabling one model did not preserve the provider and model configuration")
	}
	updateModels(disabled, models, http.StatusOK)
	if saved := load().OpenAICompatibility[0]; !reflect.DeepEqual(saved.Models, models) {
		t.Fatal("re-enabling the model did not persist")
	}

	patch(previous.ProviderKey(), map[string]any{"primary-api-key": "workbench-replacement"})
	restarted := load()
	current = restarted.OpenAICompatibility[0]
	wantKeys := slices.Clone(previous.APIKeyEntries)
	wantKeys[0].APIKey = "workbench-replacement"
	if current.ProviderKey() != previous.ProviderKey() || !reflect.DeepEqual(current.APIKeyEntries, wantKeys) ||
		!reflect.DeepEqual(current.ArkPlan, previous.ArkPlan) || !restarted.UsageBoard.Providers[previous.ProviderKey()] {
		t.Fatal("key replacement changed provider identity, credential metadata, quota, or monitoring")
	}

	id := previous.ProviderKey()
	read := func(route string) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/v0/management"+route, nil)
		r.RemoteAddr = "127.0.0.1:12345"
		r.Header.Set("Authorization", "Bearer workbench-admin")
		out := httptest.NewRecorder()
		server.Handler().ServeHTTP(out, r)
		if out.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d: %s", route, out.Code, out.Body)
		}
		return out.Body.String()
	}
	// Direct IAM AK/SK are write-only. A patch keeps the account, allocations, env references, and inference keys.
	write(http.MethodPatch, "/openai-compatibility", http.StatusBadRequest, map[string]any{"provider_id": id,
		"value": map[string]any{"ark-plan": map[string]any{"access-key": "AKIA0000000000001234"}}})
	if saved := load().OpenAICompatibility[0]; !reflect.DeepEqual(saved.ArkPlan, previous.ArkPlan) {
		t.Fatal("a half IAM credential pair changed the saved settings")
	}
	write(http.MethodPatch, "/openai-compatibility", http.StatusOK, map[string]any{"provider_id": id,
		"value": map[string]any{"ark-plan": map[string]any{"access-key": "AKIA0000000000001234", "secret-key": "workbench-iam-secret", "unknown-quota": "deny"}}})
	wantPlan := *previous.ArkPlan
	wantPlan.AccessKey, wantPlan.SecretKey, wantPlan.UnknownQuota = "AKIA0000000000001234", "workbench-iam-secret", "deny"
	if saved := load().OpenAICompatibility[0]; !reflect.DeepEqual(saved.ArkPlan, &wantPlan) ||
		!reflect.DeepEqual(saved.APIKeyEntries, wantKeys) || saved.ProviderKey() != id {
		t.Fatalf("saving IAM keys changed the account binding, allocations, env references, or inference keys: %+v", saved.ArkPlan)
	}
	listed := read("/openai-compatibility")
	for _, want := range []string{`"ark-management-key-saved":true`, `"ark-access-key-preview":"****1234"`, `"studio":"60"`, `"snapshot-ttl-seconds":777`} {
		if !strings.Contains(listed, want) {
			t.Fatalf("management GET lacks %s: %s", want, listed)
		}
	}
	status := read("/ark-upstreams/" + id)
	for _, want := range []string{`"management_credentials_configured":true`, `"unknown_quota":"deny"`, `"studio":"60"`} {
		if !strings.Contains(status, want) {
			t.Fatalf("Ark status lacks %s: %s", want, status)
		}
	}
	for _, secret := range []string{"workbench-iam-secret", "AKIA0000000000001234", `"secret-key":`, `"access-key":`} {
		if strings.Contains(listed, secret) || strings.Contains(status, secret) {
			t.Fatalf("a management GET disclosed %q", secret)
		}
	}
	// Duplicate public alias and operation rows are rejected before anything is saved.
	duplicate := []config.OpenAICompatibilityModel{
		{Name: "doubao-seed-2.1-pro", Alias: "workbench-image", Operations: []config.ModelOperation{config.OperationChat}},
		{Name: "glm-5.4", Alias: "workbench-image", Operations: []config.ModelOperation{config.OperationChat}},
	}
	write(http.MethodPatch, "/openai-compatibility", http.StatusBadRequest, map[string]any{
		"provider_id": id, "expected_models": models, "value": map[string]any{"models": duplicate},
	})
	if saved := load().OpenAICompatibility[0]; !reflect.DeepEqual(saved.Models, models) {
		t.Fatal("a duplicate alias and operation row replaced the saved models")
	}
	shared := append(slices.Clone(models), config.OpenAICompatibilityModel{Name: "doubao-seed-2.1-pro", Alias: "workbench-image",
		Operations: []config.ModelOperation{config.OperationChat}})
	write(http.MethodPatch, "/openai-compatibility", http.StatusOK, map[string]any{
		"provider_id": id, "expected_models": models, "value": map[string]any{"models": shared},
	})
	// A routine model save keeps the saved IAM pair, and an explicit clear removes only that pair.
	if saved := load().OpenAICompatibility[0]; !reflect.DeepEqual(saved.ArkPlan, &wantPlan) || !reflect.DeepEqual(saved.Models, shared) {
		t.Fatalf("a model save changed the IAM settings or models: %+v %v", saved.ArkPlan, saved.Models)
	}
	write(http.MethodPatch, "/openai-compatibility", http.StatusOK, map[string]any{"provider_id": id,
		"value": map[string]any{"ark-plan": map[string]any{"clear-management-keys": true}}})
	wantPlan.AccessKey, wantPlan.SecretKey = "", ""
	if saved := load().OpenAICompatibility[0]; !reflect.DeepEqual(saved.ArkPlan, &wantPlan) || !reflect.DeepEqual(saved.APIKeyEntries, wantKeys) {
		t.Fatalf("clearing IAM keys changed other settings: %+v", saved.ArkPlan)
	}
	// The cleared pair falls back to the saved environment references, so the preview names the variable instead of a masked key.
	if cleared := read("/openai-compatibility"); !strings.Contains(cleared, `"ark-access-key-preview":"env:WORKBENCH_TEST_AK"`) ||
		strings.Contains(cleared, "****1234") {
		t.Fatalf("clearing the direct IAM pair did not fall back to the environment references: %s", cleared)
	}

	create := config.OpenAICompatibility{Name: "vector", Protocol: arkplan.EmbeddingProtocol,
		BaseURL: "http://127.0.0.1:1/api/v3", APIKeyEntries: []config.OpenAICompatibilityAPIKey{{APIKey: "workbench-vector"}}}
	write(http.MethodPost, "/openai-compatibility", http.StatusOK, create)
	payg := load().OpenAICompatibility[1]
	if payg.ArkPAYG == nil || payg.ArkPAYG.AccountID == "" || payg.ArkPlan != nil {
		t.Fatal("new PAYG connection lacks a stable billing binding")
	}
	create.Name = "duplicate-vector"
	write(http.MethodPost, "/openai-compatibility", http.StatusConflict, create)
	create.Name, create.Protocol, create.BaseURL = "cross-plan", arkplan.Protocol, "http://127.0.0.1:1/api/plan/v3"
	write(http.MethodPost, "/openai-compatibility", http.StatusBadRequest, create)
	patch(payg.ProviderKey(), map[string]any{"primary-api-key": "workbench-vector-replacement"})
	if after := load().OpenAICompatibility[1]; after.ArkPAYG.AccountID != payg.ArkPAYG.AccountID {
		t.Fatal("PAYG key replacement changed the account binding")
	}
	allocationRoute := "/ark-upstreams/" + payg.ProviderKey() + "/allocations/studio"
	write(http.MethodPatch, allocationRoute, http.StatusOK, map[string]any{"expected_allocation": nil, "allocation": "2"})
	var saves sync.WaitGroup
	saves.Go(func() {
		write(http.MethodPatch, allocationRoute, http.StatusOK, map[string]any{"expected_allocation": "2", "allocation": "3"})
	})
	saves.Go(func() {
		patch(payg.ProviderKey(), map[string]any{"name": "vector-renamed"})
	})
	saves.Wait()
	after := load().OpenAICompatibility[1]
	if after.Name != "vector-renamed" || after.ProviderKey() != payg.ProviderKey() ||
		after.ArkPAYG.AccountID != payg.ArkPAYG.AccountID || after.ArkPAYG.Allocations["studio"].String() != "3" {
		t.Fatal("concurrent saves lost the rename, changed the binding, or lost the new PAYG allocation")
	}
	// A new Agent Plan connection can carry its IAM pair and its first chat model in the same create payload.
	write(http.MethodPost, "/openai-compatibility", http.StatusOK, map[string]any{
		"name": "chat", "protocol": arkplan.Protocol, "base-url": "http://127.0.0.1:1/api/plan/v3",
		"api-key-entries": []config.OpenAICompatibilityAPIKey{{APIKey: "workbench-chat"}},
		"models":          []config.OpenAICompatibilityModel{{Name: "doubao-seed-2.1-pro", Alias: "seed", Operations: []config.ModelOperation{config.OperationChat}}},
		"ark-plan":        map[string]any{"access-key": "AKIA0000000000005678", "secret-key": "workbench-chat-secret", "unknown-quota": "allow"},
	})
	created := load().OpenAICompatibility[2]
	if created.ArkPlan == nil || created.ArkPlan.AccountID == "" || created.ArkPlan.AccessKey != "AKIA0000000000005678" ||
		created.ArkPlan.SecretKey != "workbench-chat-secret" || created.ArkPlan.UnknownQuota != "allow" || len(created.Models) != 1 {
		t.Fatalf("a new Agent Plan connection lost its IAM credentials, binding, or model: %+v", created.ArkPlan)
	}
	if strings.Contains(read("/openai-compatibility"), "workbench-chat-secret") {
		t.Fatal("a management GET disclosed the created IAM secret")
	}
	// Policy endpoint updates unknown-quota cleanly without disturbing credentials, models, or allocations.
	write(http.MethodPatch, "/ark-upstreams/"+created.ProviderKey()+"/policy", http.StatusBadRequest, map[string]any{"unknown_quota": "invalid"})
	write(http.MethodPatch, "/ark-upstreams/"+created.ProviderKey()+"/policy", http.StatusOK, map[string]any{"unknown_quota": "deny"})
	if updated := load().OpenAICompatibility[2]; updated.ArkPlan.UnknownQuota != "deny" || updated.ArkPlan.AccessKey != "AKIA0000000000005678" || len(updated.Models) != 1 {
		t.Fatalf("policy patch altered unrelated Ark fields: %+v", updated.ArkPlan)
	}
	// Bulk allocation endpoint atomically updates multiple clients and rejects stale expected values.
	write(http.MethodPatch, "/ark-upstreams/"+created.ProviderKey()+"/allocations", http.StatusOK, map[string]any{
		"changes": []map[string]any{
			{"client": "designer", "expected_allocation": nil, "allocation": "120"},
			{"client": "studio", "expected_allocation": nil, "allocation": "80.5"},
		},
	})
	if updated := load().OpenAICompatibility[2].ArkPlan.Allocations; updated["designer"].String() != "120" || updated["studio"].String() != "80.5" {
		t.Fatalf("bulk Ark allocations were not saved: %+v", updated)
	}
	write(http.MethodPatch, "/ark-upstreams/"+created.ProviderKey()+"/allocations", http.StatusConflict, map[string]any{
		"changes": []map[string]any{
			{"client": "designer", "expected_allocation": "999", "allocation": "50"},
		},
	})
}

// TestArkWorkbenchPanelScripts drives the embedded workbench scripts against the record shape
// the management adapter hands to the browser.
func TestArkWorkbenchPanelScripts(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is unavailable for embedded JavaScript interaction checks")
	}
	fixture := `
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const hooks = []; let index = 0;
const blank = new Proxy({}, {get: () => ''});
const context = {Intl, URLSearchParams, BigInt, console, Date, Set, Map, window: {location: {hash: ''}},
  statusData: {}, writes: [], replies: {},
  Om: fn => fn({connectionStatus: 'connected', managementKey: 'admin', apiBase: ''}),
  ng(){}, Yi: 'link', E9: blank, eN: blank, PN: blank, tN: blank, jw: blank,
  Sw: new Proxy({}, {get: (_, k) => 'Sw-' + String(k)}),
  cw: 'table', lw: 'thead', uw: 'tbody', dw: 'tr', fw: 'th', pw: 'td',
  ks: 'plus', Vs: 'eye', As: 'edit', Es: 'trash', js: 'off', Ms: 'on', hw: 'switch',
  op: {post: async (path, body) => {context.writes.push({method: 'post', path, body}); return context.replies[path.split('/').pop()] ?? {};},
    patch: async (path, body) => {context.writes.push({method: 'patch', path, body}); return {status: 'ok'};}},
  onSubmit: async (value, expected, reused) => context.writes.push({value, expected, reused: reused?.id}),
  y: {Fragment: 'fragment', createElement: (type, props, ...children) => ({type, props: {...props, children}}),
    useState(initial) {const key = index++; if (!(key in hooks)) hooks[key] = typeof initial === 'function' ? initial() : initial;
      return [hooks[key], value => {hooks[key] = typeof value === 'function' ? value(hooks[key]) : value;}];},
    useRef(value) {const key = index++; return hooks[key] ?? (hooks[key] = {current: value});},
    useEffect() {}, useCallback: fn => fn},
};
vm.createContext(context);
const rows = {};
context.consoleRegisterRows = entries => Object.assign(rows, entries);
context.consoleText = (key, params = {}) => (rows[key]?.[1] ?? key).replace(/{{(\w+)}}/g, (_, name) => params[name] ?? '');
context.consoleLocale = context.useConsoleLocale = () => 'zh-CN';
context.consoleNumber = value => new Intl.NumberFormat('zh-CN').format(value);
context.consoleDate = () => '2026/12/09 00:00:00';
context.notifications = [];
context.consoleNotify = (key, params, tone) => context.notifications.push({key, params, tone});
context.useConsoleReadNotice = () => {};
for (const file of ['quota_locale.js', 'quota_bulk_panel.js', 'provider_catalog.js', 'client_quota_panel.js',
  'ark_embeddings_panel.js', 'ark_video_panel.js', 'ark_audio_panel.js', 'ark_upstream_panel.js'])
  vm.runInContext(fs.readFileSync(file, 'utf8'), context);
vm.runInContext('usePanelRead = function(path, enabled) { return {pending: false, error: false, refresh: async () => {}, data: enabled ? statusData[path] : null}; };', context);
const {statusData, writes, replies} = context;
const local = value => JSON.parse(JSON.stringify(value));

// The adapter patch hands the workbench masked management credential state and labelled probe slots.
const patch = fs.readFileSync('client_quota_panel.go', 'utf8').match(/"l=\{name:String\(n\),baseUrl:String\(r\),apiKeyEntries:i,(.*)\}"\},/);
assert.ok(patch, 'resource normalization patch is missing');
context.sample = {name: 'plan', 'base-url': 'http://127.0.0.1:1/api/plan/v3', protocol: 'ark-agent-plan', 'provider-id': 'openai-compatible-plan',
  'api-key-entries': [{'api-key': 'plan-key-1234'}, {'api-key': 'plan-backup-5678'}, {'api-key': 'plan-disabled-9999', weight: 0}, {'api-key': '   '}],
  'ark-management-key-saved': true, 'ark-access-key-preview': '****1234', models: []};
const normalized = vm.runInContext('(e => ({name: String(e.name), baseUrl: String(e["base-url"]), apiKeyEntries: e["api-key-entries"], ' + patch[1] + '}))(sample)', context);
assert.equal(normalized.arkManagementKeySaved, true);
assert.equal(normalized.arkAccessKeyPreview, '****1234');
assert.deepEqual(local(normalized.arkProbeKeySlots), [{index: 0, label: 'API Key #1 · ****1234'}, {index: 1, label: 'API Key #2 · ****5678'}],
  'probe slots must skip unusable keys and label the rest by slot and masked suffix');
assert.deepEqual(local(normalized.arkModels), []);
context.sample.protocol = 'openai-compatibility';
delete context.sample['ark-management-key-saved']; delete context.sample['ark-access-key-preview'];
const ordinary = vm.runInContext('(e => ({' + patch[1] + '}))(sample)', context);
assert.equal(ordinary.arkManagementKeySaved, false); assert.equal(ordinary.arkAccessKeyPreview, undefined);
assert.equal(ordinary.arkProbeKeySlots, undefined); assert.equal(ordinary.arkModels, undefined);

const slots = keys => local(vm.runInContext('arkProbeKeySlots(' + JSON.stringify(keys) + ')', context));
const plan = {id: 'openai-compatible-plan', raw: {providerID: 'openai-compatible-plan', name: 'plan', protocol: 'ark-agent-plan',
  baseUrl: 'http://127.0.0.1:1/api/plan/v3', prefix: '', apiKeyEntries: [{'api-key': 'plan-key-1234'}, {'api-key': 'plan-backup-5678'}],
  arkPrimaryKeySaved: true, arkManagementKeySaved: false, arkAccessKeyPreview: '', arkPlan: {'account-id': 'acct'},
  arkProbeKeySlots: slots([{'api-key': 'plan-key-1234'}, {'api-key': 'plan-backup-5678'}]),
  arkModels: [
    {name: 'doubao-seedream-5.0-flash', alias: 'seed', operations: ['image-generation']},
    {name: 'doubao-seedream-5.0-pro', operations: ['image-generation']},
    {name: 'glm-5.4', alias: 'glm', operations: ['chat']},
    {name: 'doubao-embedding-vision', alias: 'plan-text', operations: ['embeddings']},
  ]}};
const payg = {id: 'openai-compatible-vector', raw: {providerID: 'openai-compatible-vector', name: 'vector', protocol: 'ark-payg',
  baseUrl: 'http://127.0.0.1:1/api/v3', prefix: 'vector', apiKeyEntries: [{'api-key': 'vector-key'}], arkPrimaryKeySaved: true,
  arkManagementKeySaved: false, arkAccessKeyPreview: '', arkProbeKeySlots: slots([{'api-key': 'vector-key'}]),
  arkModels: [{name: 'doubao-embedding-vision-251215', alias: 'text', operations: ['embeddings']},
    {name: 'doubao-embedding-vision-251215', operations: ['multimodal-embeddings']}]}};
context.resources = [plan, payg];
context.provider = {id: plan.id, name: 'plan', kind: 'ark-agent-plan', billingUnit: 'AFP',
  entries: [{disabled: false, configuredModels: [
    {name: 'doubao-seed-2.1-pro', operations: ['chat']},
    {name: 'doubao-seedream-5.0-flash', alias: 'seed', operations: ['image-generation']},
    {name: 'doubao-embedding-vision-251215', alias: 'plan-text', operations: ['embeddings']},
    {name: 'doubao-seed-tts-2.0', operations: ['speech']},
    {name: 'doubao-seedance-2.0', operations: ['video-generation']},
  ]}]};

function walk(node) { if (!node || typeof node !== 'object') return []; return [node, ...(node.props?.children ?? []).flat(Infinity).flatMap(walk)]; }
const pure = new Set(['PanelSection', 'PanelNote', 'ArkQuotaWindows', 'QuotaCards', 'QuotaDetailCard', 'ArkCategoryPicker',
  'QuotaSummaryBar', 'ArkOfficialRatesCard', 'RateCheckStatus', 'QuotaEditorSheet', 'ManagedClientTable']);
function expand(node) {
  if (!node || typeof node !== 'object') return [];
  if (typeof node.type === 'function' && pure.has(node.type.name)) return expand(node.type(node.props));
  return [node, ...(node.props?.children ?? []).flat(Infinity).flatMap(expand)];
}
const mount = render => { hooks.length = 0; return () => { index = 0; return render(); }; };
const byLabel = (tree, label) => walk(tree).find(n => n.type === 'label' && n.props.children[0] === label).props.children[1];
const change = (node, value) => node.props.onChange({target: {value}});
const first = node => node.props?.children?.[0];
const options = node => walk(node).filter(n => n.type === 'option');
const submit = tree => walk(tree).find(n => n.type === 'form').props.onSubmit({preventDefault(){}});
const button = (tree, label) => walk(tree).find(n => n.type === 'button' && n.props.children[0] === label);
const status = (tree, prefix) => walk(tree).find(n => n.props?.role === 'status' && typeof first(n) === 'string' && first(n).startsWith(prefix)).props.children[0];
const renderListRoot = (family, filter = '') =>
  mount(() => vm.runInContext('ArkResourceList({resources, family: ' + JSON.stringify(family) + ', filter: ' + JSON.stringify(filter) + '})', context))();
const renderList = (family, filter = '') => {
  const list = renderListRoot(family, filter);
  return walk(list).filter(n => typeof n.type === 'function' && (n.type.name === 'ArkConnectionResources' || n.type.name === 'ArkConnectionCard'))
    .map(node => ({id: node.props.resource.id, tree: mount(() => node.type(node.props))()}));
};
const shown = entries => entries.map(entry => entry.id);

(async () => {
// Toolbar exposes a dedicated Connections tab alongside model categories, matches OpenAI Compatible toolbar weight, and switches the action button.
const toolbar = family => expand(mount(() => vm.runInContext('ArkResourceToolbar({family: ' + JSON.stringify(family) + ', onFamilyChange(){}, onAdd(){}})', context))());
const allModelsTab = toolbar('').find(n => n.type === 'button' && n.props['data-ark-category'] === '');
assert.equal(allModelsTab?.props.className, 'ark-category-btn', 'category tabs must use lightweight toolbar styling instead of heavy .btn');
assert.ok(toolbar('').some(n => n.type === 'button' && n.props['data-ark-category'] === 'connections' && first(n) === '连接配置'),
  'the toolbar must include a dedicated Connections tab');
assert.ok(toolbar('').some(n => n.type === 'button' && n.props.children?.[1] === '添加模型'));
assert.ok(toolbar('connections').some(n => n.type === 'button' && n.props.children?.[1] === '添加连接'));
// Both Connections and model category tabs render unified OpenAI-Compatible-style tables without bold <strong> names or repeated headers.
assert.ok(walk(renderListRoot('connections')).some(n => n.type === 'table' && n.props.className === 'ark-resource-table'));
assert.ok(walk(renderListRoot('')).some(n => n.type === 'table' && n.props.className === 'ark-resource-table'));
const connectionCards = renderList('connections');
assert.deepEqual(shown(connectionCards), [plan.id, payg.id]);
assert.ok(connectionCards.every(({tree}) => tree.type === 'tr' && walk(tree).some(n => n.type === 'span' && n.props.className === 'Sw-primaryName')),
  'the Connections tab must render stock table rows with Sw.primaryName');
assert.deepEqual(shown(renderList('')), [plan.id, payg.id]);
assert.ok(renderList('').every(({tree}) => !walk(tree).some(n => n.type === 'strong' || n.props?.className === 'ark-connection-header')),
  'model category tabs must use Sw.primaryName without bold <strong> or repeated connection headers');
assert.deepEqual(shown(renderList('chat')), [plan.id]);
assert.deepEqual(shown(renderList('embedding')), [plan.id, payg.id], 'both billing protocols serve embeddings');
assert.deepEqual(shown(renderList('video')), [], 'an empty category must not render an empty connection header card');
assert.ok(walk(renderListRoot('video')).some(n => n.type === 'div' && first(n) === '尚未配置此类模型，点击右上角「添加模型」即可默认使用已配置的连接添加。'),
  'an empty category with a configured connection must explain that Add model reuses the saved connection');
assert.deepEqual(shown(renderList('video', 'no-such-model')), [], 'a search that matches nothing still hides models');
// The upstream ID is shown once: only when it differs from the public alias.
const identities = walk(renderList('image')[0].tree).filter(n => String(n.props?.className || '').includes('ark-model-identity'));
assert.equal(identities.length, 2);
assert.equal(identities[0].props.children[0].props.className, 'Sw-primaryName');
assert.equal(first(identities[0].props.children[1]), 'doubao-seedream-5.0-flash');
assert.equal(identities[1].props.children[1], false, 'an identical upstream ID was rendered twice');
// Rate readiness follows the operation: chat and plan embeddings read the per-model AFP tariff.
statusData['/ark-upstreams/' + plan.id] = {state: 'unknown', observation: {}, allocations: {}, unknown_quota: 'allow',
  rate: {afp_per_output: '60', valid_until: '2026-12-09T00:00:00Z'},
  image_rates: {'doubao-seedream-5.0-pro': {afp_per_output: '150', valid_until: '2026-12-09T00:00:00Z'}},
  chat_rates: {'glm-5.4': {input_afp_per_10k: '3.6', output_afp_per_10k: '3.6', valid_until: '2026-12-09T00:00:00Z'},
    'doubao-embedding-vision': {input_afp_per_10k: '0.5', output_afp_per_10k: '0.5', valid_until: '2026-12-09T00:00:00Z'}}};
const readiness = entry => expand(entry.tree).filter(n => n.props?.['data-ark-model-rate']).map(first);
assert.deepEqual(readiness(renderList('chat')[0]), ['输入 3.6 / 输出 3.6 AFP / 万 Token · 核验有效期至 2026/12/09 00:00:00']);
assert.deepEqual(readiness(renderList('embedding')[0]), ['输入 0.5 / 输出 0.5 AFP / 万 Token · 核验有效期至 2026/12/09 00:00:00'],
  'a plan embedding model must show its AFP tariff');
assert.deepEqual(readiness(renderList('image')[0]), ['60 AFP / 张 · 核验有效期至 2026/12/09 00:00:00', '150 AFP / 张 · 核验有效期至 2026/12/09 00:00:00'],
  'each Seedream model must show its own verified rate');
statusData['/ark-upstreams/' + payg.id] = {unit: 'CNY', allocations: {}, rate: {cny_per_million_text_tokens: '0.7', cny_per_million_image_tokens: '1.8'}};
assert.deepEqual(readiness(renderList('embedding')[1]), ['文本 0.7 · 图片 1.8 CNY / 百万 Token', '文本 0.7 · 图片 1.8 CNY / 百万 Token']);

// The Test sheet leads with inference, hides the credential selector for a single key, and keeps the catalog secondary.
const probeView = (resource, modelIndex) => mount(() => {
  const details = vm.runInContext('ArkModelDetails({resource: resources[' + resource + '], modelIndex: ' + modelIndex + '})', context);
  return details.type(details.props);
});
const component = (tree, name) => walk(tree).find(n => typeof n.type === 'function' && n.type.name === name);
const embeddingProbe = tree => component(tree, 'ArkTextEmbeddingProbe') ?? component(tree, 'ArkMultimodalEmbeddingProbe');
let imageProbe = probeView(0, 0);
let tree = imageProbe();
const flat = walk(tree);
const inferenceAt = flat.findIndex(n => n.props?.role === 'status' && first(n)?.startsWith('推理'));
const catalogAt = flat.findIndex(n => n.props?.['data-ark-catalog']);
assert.ok(inferenceAt >= 0 && catalogAt > inferenceAt, 'the catalog check must follow the inference test');
assert.equal(flat[catalogAt].props.children[0].type, 'summary', 'the catalog must sit in a collapsible secondary area');
assert.ok(first(flat[catalogAt].props.children[1])?.includes('目录 401 不代表模型不可用'), 'the plan catalog note is missing');
assert.deepEqual(local(options(walk(tree).find(n => n.type === 'select' && n.props['data-ark-probe-key'])).map(first)),
  ['API Key #1 · ****1234', 'API Key #2 · ****5678']);
replies.catalog = {state: 'authentication_error', status: 401};
await walk(tree).find(n => n.type === 'button' && n.props.children[0] === '查询目录').props.onClick();
tree = imageProbe();
assert.equal(status(tree, '目录'), '目录 · 鉴权失败 · HTTP 401');
assert.equal(status(tree, '鉴权'), '鉴权 · 未核验', 'a plan catalog 401 must not report failed authentication');
replies['image-generation'] = {state: 'authentication_error', status: 401};
await component(tree, 'ArkImageProbe').props.run({prompt: 'x'});
tree = imageProbe();
assert.equal(status(tree, '鉴权'), '鉴权 · 鉴权失败', 'a failed inference probe must report failed authentication');
assert.ok(writes.some(w => w.path === '/ark-upstreams/' + plan.id + '/image-generation' && w.body.key_index === 0 &&
  w.body.model === 'doubao-seedream-5.0-flash' && w.body.model_alias === 'seed' && w.body.prompt === 'x'));
tree = probeView(1, 0)();
assert.ok(!walk(tree).some(n => n.type === 'select' && n.props['data-ark-probe-key']), 'a single saved key must not show a credential selector');
assert.ok(!walk(tree).some(n => n.type === 'label' && n.props.children[0] === '测试凭据'));
assert.equal(walk(tree).find(n => n.props?.['data-ark-catalog']).props.children[1], false, 'the plan catalog note leaked onto a PAYG connection');
const paygEmbedding = embeddingProbe(tree).type(embeddingProbe(tree).props);
const paygProbe = mount(() => paygEmbedding.type(paygEmbedding.props))();
assert.ok(button(paygProbe, '测试向量（按 CNY 计费）'));
tree = probeView(0, 3)();
const planEmbedding = embeddingProbe(tree).type(embeddingProbe(tree).props);
assert.equal(planEmbedding.props.protocol, 'ark-agent-plan');
const planProbe = mount(() => planEmbedding.type(planEmbedding.props))();
assert.ok(button(planProbe, '测试向量（消耗 AFP）'), 'a plan embedding probe must announce AFP billing');
replies.chat = {state: 'available', status: 200, reply: '你好', usage: {prompt_tokens: 12, completion_tokens: 5, total_tokens: 17}};
let chatModel = probeView(0, 2);
tree = chatModel();
assert.equal(component(tree, 'ArkChatProbe').props.protocol, 'ark-agent-plan');
await component(tree, 'ArkChatProbe').props.run({prompt: '你好'});
tree = chatModel();
assert.ok(writes.some(w => w.path === '/ark-upstreams/' + plan.id + '/chat' && w.body.prompt === '你好' && w.body.model === 'glm-5.4' && w.body.model_alias === 'glm'));
assert.deepEqual(local(component(tree, 'ArkChatProbe').props.result), replies.chat);
// The chat probe component gates the billed call on a prompt and shows the reply and token usage.
const chatRuns = [];
let chatResult;
const chatProbe = mount(() => vm.runInContext('ArkChatProbe', context)({disabled: false, protocol: 'ark-agent-plan', result: chatResult,
  run: async body => {chatRuns.push(body); chatResult = replies.chat; return replies.chat;}}));
tree = chatProbe();
assert.equal(button(tree, '测试对话（消耗 AFP）').props.disabled, true, 'an empty prompt must not run a billed chat probe');
change(walk(tree).find(n => n.type === 'input'), '你好');
tree = chatProbe();
await button(tree, '测试对话（消耗 AFP）').props.onClick();
tree = chatProbe();
assert.deepEqual(local(chatRuns), [{prompt: '你好'}]);
assert.equal(status(tree, '回复'), '回复 · 你好');
assert.equal(status(tree, '输入'), '输入 12 · 输出 5 Token');

// The model form suggests official IDs, stays free of probes, and refuses duplicate alias and operation rows.
writes.length = 0;
const editor = props => mount(() => vm.runInContext('ArkUpstreamEditor(Object.assign(' + JSON.stringify(props) + ', {formId: "form", onSubmit}))', context));
const upstream = () => walk(tree).find(n => n.props?.['data-ark-upstream-id']);
const billing = () => walk(tree).find(n => n.props?.['data-ark-billing']);
const quota = () => walk(tree).find(n => n.props?.['data-ark-unknown-quota']);
const management = () => walk(tree).find(n => n.props?.['data-ark-management']);
const picker = label => walk(tree).find(n => n.props?.['aria-label'] === label);
const alert = () => first(walk(tree).find(n => n.props?.role === 'alert') ?? {}) ?? null;
let addChat = editor({resources: [plan, payg], family: 'chat', modelIndex: -1});
tree = addChat();
assert.ok(upstream(), 'the chat category is missing');
assert.equal(upstream().props.value, '');
assert.equal(upstream().props.placeholder, 'doubao-seed-2.1-pro');
assert.equal(upstream().props.required, true);
await submit(tree); tree = addChat();
assert.equal(writes.length, 0);
assert.equal(alert(), '请选择模型或填写模型 ID。');
change(upstream(), 'doubao-seed-2.1-pro'); tree = addChat();
assert.equal(upstream().props.list, 'ark-upstream-model-suggestions');
assert.equal(options(walk(tree).find(n => n.type === 'datalist')).length, 14);
assert.equal(billing(), undefined, 'chat must not ask for a billing mode');
assert.ok(!walk(tree).some(n => n.props?.['data-ark-model-probe']), 'the model form must not embed a test probe');
assert.equal(picker('连接 · 套餐（AFP）').props.value, plan.id);
await submit(tree);
assert.equal(writes.at(-1).value.models.length, 5, 'adding a model must keep the saved rows');
assert.deepEqual(local(writes.at(-1).value.models.at(-1)), {name: 'doubao-seed-2.1-pro', alias: '', operations: ['chat']});
assert.equal(writes.at(-1).reused, plan.id);
change(byLabel(tree, '公开别名'), 'glm'); tree = addChat();
await submit(tree); tree = addChat();
assert.equal(writes.length, 1, 'a duplicate alias and operation row was saved');
assert.equal(alert(), '此连接已为相同操作发布相同的公开别名。');
change(byLabel(tree, '公开别名'), 'seed'); tree = addChat();
await submit(tree);
assert.equal(writes.length, 2, 'an alias shared across different operations was rejected');
assert.equal(writes.at(-1).value.models.at(-1).alias, 'seed');
const editChat = editor({resource: plan, modelIndex: 2});
tree = editChat();
await submit(tree);
assert.equal(writes.at(-1).value.models.length, 4, 'editing a row must treat its own alias as unique');

// Embeddings exist for both billing protocols; the billing selector picks the descriptors and the default model.
const addEmbedding = editor({resources: [plan, payg], family: 'embedding', modelIndex: -1});
tree = addEmbedding();
assert.equal(billing().props.value, 'ark-agent-plan', 'embeddings default to an existing plan connection');
assert.equal(options(walk(tree).find(n => n.props?.['data-ark-operation'])).length, 2);
assert.equal(upstream().props.value, '');
assert.equal(upstream().props.placeholder, 'doubao-embedding-vision');
walk(tree).find(n => n.props?.['data-ark-model-option'] === 'doubao-embedding-vision').props.onChange({target:{checked:true}});
tree = addEmbedding();
assert.equal(upstream().props.required, false);
assert.equal(options(walk(tree).find(n => n.type === 'datalist')).length, 2);
change(billing(), 'ark-payg'); tree = addEmbedding();
assert.equal(upstream().props.value, '');
assert.equal(upstream().props.required, true, 'AFP selection leaked into PAYG embeddings');
assert.equal(upstream().props.placeholder, 'doubao-embedding-vision-251215');
change(upstream(), upstream().props.placeholder); tree = addEmbedding();
assert.equal(picker('连接 · 按量（CNY）').props.value, payg.id);
await submit(tree);
assert.equal(writes.at(-1).value.models.length, 3);
assert.deepEqual(local(writes.at(-1).value.models.at(-1)), {name: 'doubao-embedding-vision-251215', alias: '', operations: ['embeddings']});
assert.equal(writes.at(-1).reused, payg.id, 'a PAYG embedding must join the PAYG connection');
const paygOnly = editor({resources: [payg], family: 'embedding', modelIndex: -1});
tree = paygOnly();
assert.equal(billing().props.value, 'ark-payg', 'embeddings default to the only usable billing protocol');

// Upstream quota settings are optional. A new plan connection defaults to allow and writes IAM keys with the displayed policy.
const create = editor({resources: [], family: 'chat', modelIndex: -1});
const beforeCreate = writes.length;
tree = create();
assert.ok(management(), 'a new plan connection must offer upstream quota settings');
assert.ok(walk(management()).some(n => n.type === 'a' && n.props?.href === 'https://console.volcengine.com/iam/keymanage'),
  'IAM guidance must link directly to Volcengine Console API Access Keys');
assert.equal(quota().props.value, 'allow', 'without IAM keys the default policy is allow');
assert.ok(options(quota()).find(n=>n.props.value==='deny').props.disabled);
change(upstream(), upstream().props.placeholder);
change(byLabel(tree, '名称'), 'fresh'); change(byLabel(tree, 'API Key'), 'inference-key');
change(walk(tree).find(n => n.props?.['data-ark-access-key']), 'AKIA0000000000001234'); tree = create();
await submit(tree); tree = create();
assert.equal(writes.length, beforeCreate, 'a half IAM credential pair was submitted');
assert.equal(alert(), '请同时填写 IAM Access Key 和 Secret Key，或两者均留空。');
change(walk(tree).find(n => n.props?.['data-ark-secret-key']), 'super-secret-sk'); tree = create();
await submit(tree);
assert.deepEqual(local(writes.at(-1).value['ark-plan']), {'access-key': 'AKIA0000000000001234', 'secret-key': 'super-secret-sk', 'unknown-quota': 'allow'});
assert.equal(writes.at(-1).value.protocol, 'ark-agent-plan');
assert.equal(writes.at(-1).value['api-key-entries'][0]['api-key'], 'inference-key');
const paygCreate = editor({resources: [], family: 'embedding', modelIndex: -1});
tree = paygCreate();
change(billing(), 'ark-payg'); tree = paygCreate();
assert.equal(management(), undefined, 'a PAYG connection must not offer Agent Plan quota settings');

// Connection settings save only the edited management fields and never re-submit an untouched pair.
writes.length = 0;
const editConnection = editor({resource: plan});
tree = editConnection();
assert.equal(upstream(), undefined, 'connection settings must not show model fields');
assert.ok(management());
change(walk(tree).find(n => n.props?.['data-ark-access-key']), 'AKIA0000000000001234');
change(walk(tree).find(n => n.props?.['data-ark-secret-key']), 'super-secret-sk'); tree = editConnection();
await submit(tree);
assert.deepEqual(local(writes.at(-1).value), {'ark-plan': {'access-key': 'AKIA0000000000001234', 'secret-key': 'super-secret-sk', 'unknown-quota': 'allow'}});
Object.assign(plan.raw, {arkManagementKeySaved: true, arkAccessKeyPreview: '****1234'}); plan.raw.arkPlan['unknown-quota'] = 'allow';
const saved = editor({resource: plan});
tree = saved();
assert.equal(byLabel(tree, 'Access Key (AK)').props.value, '****1234', 'a saved IAM key must be shown masked');
assert.ok(!walk(tree).some(n => n.props?.['data-ark-access-key']), 'a saved IAM key must not be an editable field');
assert.equal(quota().props.value, 'allow');
await submit(tree);
assert.deepEqual(local(writes.at(-1).value), {}, 'an unchanged connection must not write management settings');
await button(tree, '替换 IAM 密钥').props.onClick(); tree = saved();
assert.ok(walk(tree).some(n => n.props?.['data-ark-access-key']), 'replacing must reveal the IAM inputs');
await button(tree, '保留已保存的 IAM 密钥').props.onClick(); tree = saved();
assert.ok(!walk(tree).some(n => n.props?.['data-ark-access-key']));
await button(tree, '替换 IAM 密钥').props.onClick(); tree = saved();
change(walk(tree).find(n => n.props?.['data-ark-access-key']), 'AKIA0000000000009999');
change(walk(tree).find(n => n.props?.['data-ark-secret-key']), 'rotated-secret'); tree = saved();
await submit(tree);
assert.deepEqual(local(writes.at(-1).value), {'ark-plan': {'access-key': 'AKIA0000000000009999', 'secret-key': 'rotated-secret'}});
await button(tree, '清除 IAM 密钥').props.onClick(); tree = saved();
assert.equal(quota().props.value, 'allow', 'an explicit policy survives clearing the keys');
await submit(tree);
assert.deepEqual(local(writes.at(-1).value), {'ark-plan': {'clear-management-keys': true}});
plan.raw.arkPlan['unknown-quota'] = '';
const implicit = editor({resource: plan});
tree = implicit();
assert.equal(quota().props.value, 'deny', 'saved keys without an explicit policy default to deny');
await button(tree, '清除 IAM 密钥').props.onClick(); tree = implicit();
assert.equal(quota().props.value, 'allow', 'clearing the keys previews the allow fallback');
await submit(tree);
assert.deepEqual(local(writes.at(-1).value), {'ark-plan': {'clear-management-keys': true, 'unknown-quota': 'allow'}});
plan.raw.arkPlan = {'account-id': 'acct', 'access-key-env': 'ARK_AK', 'secret-key-env': 'ARK_SK', 'unknown-quota': 'deny'};
Object.assign(plan.raw, {arkAccessKeyPreview: 'env:ARK_AK'});
const clearEnv = editor({resource: plan});
tree = clearEnv();
assert.equal(byLabel(tree, 'Access Key (AK)').props.value, 'env:ARK_AK');
assert.ok(!walk(tree).some(n => n.type === 'label' && String(n.props?.children?.[0] || '').includes('环境变量')),
  'redundant env-var inputs must stay hidden from the connection editor UI');
await button(tree, '清除 IAM 密钥').props.onClick(); tree = clearEnv();
await submit(tree);
assert.equal(quota().props.value, 'allow');
assert.ok(options(quota()).find(n=>n.props.value==='deny').props.disabled);
assert.deepEqual(local(writes.at(-1).value), {'ark-plan': {'clear-management-keys': true, 'access-key-env': '', 'secret-key-env': '', 'unknown-quota':'allow'}});
const noIAM = editor({resource: {...plan,raw:{...plan.raw,arkManagementKeySaved:false,arkPlan:{'unknown-quota':'deny'}}}});
tree=noIAM();
assert.equal(quota().props.value,'allow');
await submit(tree);
assert.deepEqual(local(writes.at(-1).value),{'ark-plan':{'unknown-quota':'allow'}});

// Quotas and Allocations matches other providers (two sub-tabs, unified summary bar, OpenAI-style user rows, bulk & Sheet editors)
// and omits upstream quota cards/errors without IAM keys.
statusData['/clients'] = {clients: [
  {id: 'alice', display_name: 'Alice', tenant_id: 'default', tenant_name: '默认租户'},
  {id: 'bob', display_name: 'Bob'},
]};
statusData['/ark-upstreams/' + plan.id] = {state: 'unknown', observation: {}, allocations: {alice: '200'}, unknown_quota: 'allow',
  provider_name: 'plan', management_credentials_configured: false,
  monthly_usage: {month_start: '2026-12-01T00:00:00+08:00', month_reset: '2027-01-01T00:00:00+08:00',
    total: {used: '12.5', pending: '2'}, clients: {alice: {used: '12.5', pending: '2'}}},
  latest_refresh: {state: 'failed', checked_at: '2026-12-07T10:08:05Z', error: 'Ark management AK/SK are unavailable'}};
let arkSelection = {view: 'overall', tenant: '', client: ''};
const quotaPage = mount(() => vm.runInContext('ArkQuotaPage({provider, connected: true, selection: arkSelection, select: next => Object.assign(arkSelection, next)})', Object.assign(context, {arkSelection})));
const refreshQuota = nodes => nodes.find(n => n.type === 'button' && n.props.children[0] === '刷新额度');
const explains = nodes => nodes.some(n => n.type === 'p' && JSON.stringify(n.props?.children ?? []).includes('此连接未配置火山引擎 AK/SK'));
let page = expand(quotaPage());
assert.ok(!page.some(n => n.type === 'a' && String(n.props?.href || '').includes('/usage-history')),
  'ArkQuotaPage must not render an extra Usage History button in its toolbar');
assert.ok(page.some(n => n.type === 'a' && n.props?.href === 'https://console.volcengine.com/iam/keymanage'),
  'ArkQuotaPage must link directly to Volcengine Console API Access Keys when AK/SK are absent');
assert.equal(refreshQuota(page).props.disabled, true, 'without IAM keys the upstream refresh must stay disabled');
assert.ok(explains(page), 'the quota page must explain local-allocation-only mode');
assert.ok(!page.some(n => JSON.stringify(n.props?.children ?? []).includes('Ark management AK/SK are unavailable')),
  'without IAM keys the quota page must not show a failed refresh banner');
assert.ok(!page.some(n => n.props?.className === 'console-quota-cards'),
  'without IAM keys the quota page must not show empty upstream quota cards');
assert.ok(JSON.stringify(page).includes('12.5 AFP'), 'local monthly usage total must appear in local-only mode');
{
  const data=statusData['/ark-upstreams/'+plan.id];
  const savedUsage=data.monthly_usage;
  const overview=()=>expand(context.ArkQuotaOverviewEntry({provider:context.provider}));
  for (const unavailable of [true,false]) {
    data.monthly_usage_unavailable=unavailable;
    if(!unavailable)delete data.monthly_usage;
    for (const nodes of [expand(quotaPage()),overview()]) {
      assert.ok(JSON.stringify(nodes).includes('用量暂不可用'));
      assert.ok(!nodes.some(n=>n.type==='strong' && first(n)==='0 AFP'));
    }
  }
  data.monthly_usage={total:{used:'0',pending:'0'},clients:{}};
  assert.ok(overview().some(n=>n.type==='strong' && first(n)==='0 AFP'));
  data.monthly_usage=savedUsage;
  data.unknown_quota='deny';
  const blocked=expand(quotaPage());
  const banner=blocked.find(n=>n.props.role==='alert'&&n.props['data-tone']==='error');
  assert.ok(banner);
  assert.ok(!explains(blocked));
  assert.ok(!JSON.stringify(blocked).includes('模型调用不受影响'));
  button(banner,'配置 IAM 凭证').props.onClick({currentTarget:{}});
  const repair=expand(quotaPage()).find(n=>n.type?.name==='ArkUpstreamEditor');
  assert.ok(repair.props.iamOnly);
  const savedHooks=hooks.slice();
  const iam=mount(()=>repair.type(repair.props));
  let form=iam();
  assert.ok(button(form,'保存 IAM 凭证').props.disabled);
  change(walk(form).find(n=>n.props['data-ark-access-key']),'test-ak');
  change(walk(form).find(n=>n.props['data-ark-secret-key']),'test-sk');
  form=iam();
  await submit(form);
  assert.deepEqual(local(writes.at(-1)),{method:'patch',path:'/openai-compatibility',
    body:{provider_id:plan.id,value:{'ark-plan':{'access-key':'test-ak','secret-key':'test-sk'}}}});
  hooks.splice(0,hooks.length,...savedHooks);
  button(banner,'改为按本地分配放行').props.onClick({currentTarget:{}});
  const policyEditor=expand(quotaPage()).find(n=>n.type?.name==='ArkPolicyEditor');
  const policyHooks=hooks.slice();
  const policy=mount(()=>policyEditor.type(policyEditor.props));
  const select=walk(policy()).find(n=>n.type==='select');
  assert.equal(select.props.value,'allow');
  assert.ok(options(select).find(n=>n.props.value==='deny').props.disabled);
  await submit(policy());
  assert.deepEqual(local(writes.at(-1).body),{unknown_quota:'allow'});
  hooks.splice(0,hooks.length,...policyHooks);
  data.unknown_quota='allow';
}
// Opening the Plan & Policy Sheet lets the operator save unknown_quota via PATCH /policy
// and renders the unified 2-section QuotaEditorSheet layout matching Codex/GLM/DeepSeek.
const editPolicyBtn = page.find(n => n.type === 'button' && n.props.children[0] === '编辑上限与策略');
assert.ok(editPolicyBtn, 'Ark Plan & Limits summary bar must expose the policy Sheet trigger');
editPolicyBtn.props.onClick({currentTarget: {}});
page = expand(quotaPage());
const policyFormNode = page.find(n => n.type?.name === 'ArkPolicyEditor');
assert.ok(policyFormNode, 'policy Sheet must mount ArkPolicyEditor');
{
  const savedHooks = hooks.slice();
  const arkPolicyTree = mount(() => policyFormNode.type(policyFormNode.props))();
  assert.equal(arkPolicyTree.type, 'form');
  assert.equal(arkPolicyTree.props.className, 'console-editor-form');
  const arkSections = walk(arkPolicyTree).filter(n => n.type === 'section' && n.props?.className === 'console-editor-section');
  assert.deepEqual(arkSections.map(s => s.props['data-editor-section']), ['connection', 'limits'],
    'ArkPolicyEditor must render connection and limits sections matching ManagedPolicyEditor');
  assert.ok(walk(arkSections[0]).some(n => n.props?.className === 'console-chip' && first(n) === '仅本地分配'),
    'ArkPolicyEditor without IAM keys must show local-only chip in connection header');
  assert.ok(walk(arkSections[0]).some(n => n.type === 'link' && n.props?.to === '/ai-providers'),
    'ArkPolicyEditor connection section must link to /ai-providers');
  assert.ok(walk(arkSections[1]).some(n => n.props?.className === 'console-form-grid'),
    'ArkPolicyEditor limits section must wrap policy selector in console-form-grid');
  assert.ok(walk(arkSections[1]).some(n => n.props?.className === 'console-editor-hints'),
    'ArkPolicyEditor limits section must include compact helper hints');
  assert.ok(walk(arkPolicyTree).some(n => n.props?.className === 'console-editor-actions'),
    'ArkPolicyEditor must render console-editor-actions footer');
  // Verify IAM-configured state chip and PATCH /policy submission.
  const iamPolicyProps = {...policyFormNode.props, data: {...policyFormNode.props.data, management_credentials_configured: true}};
  const iamEditor = mount(() => policyFormNode.type(iamPolicyProps));
  let iamTree = iamEditor();
  const iamConn = walk(iamTree).find(n => n.props?.['data-editor-section'] === 'connection');
  assert.ok(walk(iamConn).some(n => n.props?.className === 'console-chip' && first(n) === '已配置 IAM AK/SK'),
    'ArkPolicyEditor with IAM keys must show IAM configured chip in connection header');
  writes.length = 0;
  change(walk(iamTree).find(n => n.type === 'select'), 'deny');
  iamTree = iamEditor();
  await submit(iamTree);
  assert.deepEqual(local(writes.at(-1)), {method: 'patch', path: '/ark-upstreams/' + plan.id + '/policy', body: {unknown_quota: 'deny'}});
  hooks.splice(0, hooks.length, ...savedHooks);
}
// With IAM keys, upstream quota cards render cleanly in strict five_hour -> daily -> weekly -> monthly order.
statusData['/ark-upstreams/' + plan.id].management_credentials_configured = true;
statusData['/ark-upstreams/' + plan.id].modality_rates = {
  chat: [
    {model: 'doubao-seed-2.1-pro', input: '2.5', output: '2.5', valid_until: '2026-12-09T00:00:00Z'},
    {model: 'doubao-seed-2.1-lite', input: '0.5', output: '0.5', valid_until: '2026-12-09T00:00:00Z'}
  ],
  embedding: [{model: 'doubao-embedding-vision', input: '0.5', output: '0.5', valid_until: '2026-12-09T00:00:00Z'}],
  image: [{model: 'doubao-seedream-5.0-flash', per_output: '60', valid_until: '2026-12-09T00:00:00Z'}],
  audio: [
    {model: 'doubao-seed-tts-2.0', coefficient: '1350', basis: 'per_10k_chars', valid_until: '2026-12-09T00:00:00Z'},
    {model: 'doubao-seed-asr-2.0', coefficient: '500', basis: 'per_hour', valid_until: '2026-12-09T00:00:00Z'}
  ],
  video: [{model: 'doubao-seedance-2.0', resolution: '720p', with_video: 140, without_video: 230}]
};
page = expand(quotaPage());
assert.equal(refreshQuota(page).props.disabled, false);
assert.ok(!explains(page));
const cardsContainer = page.find(n => n.props?.className === 'console-quota-cards');
assert.ok(cardsContainer, 'with IAM keys the quota page must render the upstream quota cards');
assert.equal(cardsContainer.props['data-count'], 4, 'Ark quota cards must expose data-count=4 for 2x2 grid layout');
const cardTitles = page.filter(n => n.props?.className === 'console-quota-card')
  .map(card => expand(card).find(n => n.type === 'h3')?.props?.children?.[0]);
assert.deepEqual(cardTitles, ['上游五小时额度', '上游日额度', '上游周额度', '上游月额度'],
  'Ark quota windows must be strictly ordered five_hour -> daily -> weekly -> monthly');
const rawPage = walk(quotaPage());
const ratesNode = rawPage.find(n => n.type?.name === 'ArkOfficialRatesCard');
assert.ok(ratesNode && !('latest_refresh' in ratesNode.props) && !('data' in ratesNode.props),
  'ArkOfficialRatesCard must keep scoped props without latest_refresh.error');
assert.equal(typeof ratesNode.props.onSourceSaved, 'function',
  'ArkOfficialRatesCard must receive onSourceSaved callback');
assert.equal(ratesNode.props.configuredModels.length, 5, 'ArkOfficialRatesCard must receive the 5 configured models');
const catalogSummary = page.find(n => n.props?.['data-ark-rate-catalog-summary']);
assert.ok(catalogSummary && JSON.stringify(catalogSummary).includes('当前已配置 5 个模型'),
  'ArkOfficialRatesCard must display the configured model count in its summary banner');
assert.ok(walk(catalogSummary).some(n => n.type === 'link' && n.props?.to === '/ai-providers'),
  'ArkOfficialRatesCard summary banner must link to /ai-providers');
const configuredRows = page.filter(n => n.type === 'tr' && n.props?.['data-ark-rate-configured'] === 'true');
assert.equal(configuredRows.length, 5, 'exact and normalized dated embedding rows must be tagged as configured (excluding lite and asr)');
assert.equal(page.filter(n => n.props?.['data-ark-model-configured']).length, 5, 'every configured row must render a configured badge');
const configuredOnlyBtn = page.find(n => n.type === 'button' && n.props?.['data-ark-rate-scope'] === 'configured');
assert.ok(configuredOnlyBtn, 'ArkOfficialRatesCard must provide a configured-only filter button');
configuredOnlyBtn.props.onClick();
page = expand(quotaPage());
const filteredRatesJSON = JSON.stringify(page.filter(n => n.props?.['data-ark-rate-modality']));
assert.ok(filteredRatesJSON.includes('doubao-seed-2.1-pro') && filteredRatesJSON.includes('doubao-embedding-vision') &&
  !filteredRatesJSON.includes('doubao-seed-2.1-lite') && !filteredRatesJSON.includes('doubao-seed-asr-2.0'),
  'configured-only filter must keep configured rows and hide unconfigured rows');
page.find(n => n.type === 'button' && n.props?.['data-ark-rate-scope'] === 'all').props.onClick();
page = expand(quotaPage());
const modalityGroups = page.filter(n => n.props?.['data-ark-rate-modality']);
assert.deepEqual(modalityGroups.map(n => n.props['data-ark-rate-modality']), ['chat', 'embedding', 'image', 'audio', 'video'],
  'ArkOfficialRatesCard must render all 5 modalities in order');
const ratesJSON = JSON.stringify(modalityGroups);
for (const expected of ['doubao-seed-2.1-pro', 'doubao-embedding-vision', 'doubao-seedream-5.0-flash', '60 AFP / 张',
  'doubao-seed-tts-2.0', '1,350 AFP / 万字符', 'doubao-seed-asr-2.0', '500 AFP / 小时', 'doubao-seedance-2.0 · 720p', '140', '230']) {
  assert.ok(ratesJSON.includes(expected), 'ArkOfficialRatesCard missing modality rate detail: ' + expected);
}
// Clicking a modality tab filters ArkOfficialRatesCard to that modality.
const videoTab = page.find(n => n.type === 'button' && n.props?.['data-ark-rate-tab'] === 'video');
assert.ok(videoTab, 'ArkOfficialRatesCard must render modality filter tabs');
videoTab.props.onClick();
page = expand(quotaPage());
assert.deepEqual(page.filter(n => n.props?.['data-ark-rate-modality']).map(n => n.props['data-ark-rate-modality']), ['video']);
// Ark PAYG renders CNY embedding modality table without upstream policy buttons, and both Agent Plan and PAYG expose the rate-source editor without leaking latest_refresh.error.
const planEditSourceBtn = page.find(n => n.type === 'button' && n.props?.['data-rate-source-edit']);
assert.ok(planEditSourceBtn, 'Ark Agent Plan OfficialRatesCard must render data-rate-source-edit button');
assert.equal(planEditSourceBtn.props.disabled, false);
planEditSourceBtn.props.onClick({currentTarget: {}});
page = expand(quotaPage());
const planSourceSheet = page.find(n => n.type?.name === 'OfficialRateSourceEditorSheet');
assert.ok(planSourceSheet && planSourceSheet.props.open === true, 'clicking edit source on Ark Agent Plan must open OfficialRateSourceEditorSheet');
assert.deepEqual(local(planSourceSheet.props.profiles.map(p => p.key)), ['ark-agent-plan'],
  'Ark Agent Plan must configure the ark-agent-plan rate source');
assert.ok(!JSON.stringify(planSourceSheet.props).includes('Ark management AK/SK are unavailable'),
  'Ark rate-source sheet must never leak latest_refresh.error');
planSourceSheet.props.onClose();

{
  const savedHooks = hooks.slice();
  const paygCard = mount(() => vm.runInContext('ArkOfficialRatesCard', context)({
    payg: true,
    disabled: false,
    modalityRates: {embedding: [{model: 'doubao-embedding-vision-251215', text_per_million: '0.7', image_per_million: '1.8', unit: 'CNY'}]},
    onSync() {},
    onSourceSaved() {}
  }));
  const paygRatesCard = expand(paygCard());
  const paygRatesJSON = JSON.stringify(paygRatesCard);
  assert.ok(paygRatesJSON.includes('doubao-embedding-vision-251215') && paygRatesJSON.includes('0.7') && paygRatesJSON.includes('1.8') && paygRatesJSON.includes('CNY'),
    'Ark PAYG OfficialRatesCard must render CNY embedding rules');
  const paygEditSourceBtn = paygRatesCard.find(n => n.type === 'button' && n.props?.['data-rate-source-edit']);
  assert.ok(paygEditSourceBtn, 'Ark PAYG OfficialRatesCard must render data-rate-source-edit button');
  paygEditSourceBtn.props.onClick({currentTarget: {}});
  const paygAfterOpen = expand(paygCard());
  const paygSourceSheet = paygAfterOpen.find(n => n.type?.name === 'OfficialRateSourceEditorSheet');
  assert.ok(paygSourceSheet && paygSourceSheet.props.open === true, 'clicking edit source on Ark PAYG must open OfficialRateSourceEditorSheet');
  assert.deepEqual(local(paygSourceSheet.props.profiles.map(p => p.key)), ['ark-payg'],
    'Ark PAYG must configure the ark-payg rate source');
  hooks.splice(0, hooks.length, ...savedHooks);
}
// Switching to the User Allocations sub-tab renders OpenAI-style resource rows with monthly local usage and bulk controls.
arkSelection.view = 'users';
arkSelection.tenant = 'default';
page = expand(quotaPage());
assert.ok(page.some(n => n.props?.['data-quota-user-resources'] === plan.id),
  'Ark User Allocations must use the unified OpenAI-style resource table');
assert.ok(JSON.stringify(page).includes('12.5 AFP'), 'Ark User Allocations must show each user monthly local usage');
const arkBulk = () => expand(quotaPage()).find(n => n.type === 'button' && first(n) === '批量额度分配');
assert.ok(!arkBulk(), 'Ark bulk action appeared without a selection');
button(quotaPage(), '选择全部').props.onClick();
assert.deepEqual([...walk(quotaPage()).find(n => n.type?.name === 'ManagedClientTable').props.checked], ['alice','bob'],
  'unallocated Ark users must stay selectable');
arkBulk().props.onClick();
const arkBatch = walk(quotaPage()).find(n => n.type?.name === 'BulkQuotaEditor');
assert.equal(arkBatch.props.selected.size, 2);
arkBatch.props.onClose();
button(quotaPage(), '取消全选').props.onClick();
assert.ok(!arkBulk());
{
  const row = walk(quotaPage()).find(n => n.type?.name === 'ManagedClientTable');
  row.props.onEdit(row.props.clients[0], {});
  const editor = expand(quotaPage()).find(n => n.type?.name === 'ArkAllocationEditor');
  assert.equal(editor.props.current, '200');
  const arkData=statusData['/ark-upstreams/'+plan.id];
  arkData.monthly_usage_unavailable=true;
  const unavailable=expand(quotaPage());
  assert.ok(JSON.stringify(unavailable).includes('用量暂不可用'));
  const unavailableEditor=unavailable.find(n=>n.type?.name==='ArkAllocationEditor');
  const pageHooks=hooks.slice();
  assert.ok(JSON.stringify(mount(()=>unavailableEditor.type(unavailableEditor.props))()).includes('用量暂不可用'));
  hooks.splice(0,hooks.length,...pageHooks);
  delete arkData.monthly_usage_unavailable;
  assert.ok(page.some(n=>n.type==='span' && first(n)===context.consoleText('quota.usedShort')+' 0 AFP'),
    'a successful ledger read with no charge should display zero');
  Object.assign(arkSelection, {view: 'users', client: ''});
  assert.ok(!expand(quotaPage()).some(n => n.type?.name === 'ArkAllocationEditor'),
    'Back to the list must close the Ark editor');
  const props = {...editor.props, current: null, onClose() {}};
  const render = mount(() => editor.type(props));
  const input = () => walk(render()).find(n => n.type === 'input' && n.props.inputMode === 'decimal');
  change(input(), '0.000000005');
  props.current = '0';
  assert.equal(input().props.value, '0.000000005', 'a poll cleared the Ark allocation draft');
  const conflict = walk(render()).find(n => n.type?.name === 'QuotaDraftConflict');
  assert.ok(conflict, 'unset and zero must have distinct allocation versions');
  const previousWrites = writes.length;
  await submit(render());
  assert.equal(writes.length, previousWrites, 'concurrent changes require review');
  conflict.props.draft.keep();
  await submit(render());
  assert.deepEqual(local(writes.at(-1).body), {expected_allocation:'0', allocation:'0.000000005'});
}
assert.deepEqual(local(vm.runInContext('arkFamilies.map(([family]) => family)', context)), ['chat', 'image', 'embedding', 'video', 'audio']);

// Multi-select model discovery inside ArkUpstreamEditor supports cross-category batch addition,
// remote /catalog fetching (both live /models and 401 official_models fallback), and select-all unconfigured.
{
  const multiPlan = {
    id: 'openai-compatible-multi',
    raw: {
      providerID: 'openai-compatible-multi',
      name: 'multi-plan',
      protocol: 'ark-agent-plan',
      baseUrl: 'http://127.0.0.1:1/api/plan/v3',
      prefix: '',
      apiKeyEntries: [{'api-key': 'multi-key-1234'}],
      arkPrimaryKeySaved: true,
      arkManagementKeySaved: false,
      arkAccessKeyPreview: '',
      arkPlan: {'account-id': 'acct-multi'},
      arkProbeKeySlots: slots([{'api-key': 'multi-key-1234'}]),
      arkModels: [
        {name: 'doubao-seed-2.1-pro', operations: ['chat']},
        {name: 'doubao-seedream-5.0-pro', operations: ['image-generation']},
      ],
    },
  };
  const checkOption = (tree, id, checked) => {
    const box = walk(tree).find(n => n.type === 'input' && n.props?.['data-ark-model-option'] === id);
    assert.ok(box, 'model option checkbox missing: ' + id);
    box.props.onChange({target: {checked}});
  };
  const optionBox = (tree, id) => walk(tree).find(n => n.type === 'input' && n.props?.['data-ark-model-option'] === id);
  const categoryBtn = (tree, cat) => expand(tree).find(n => n.type === 'button' && n.props?.['data-ark-category'] === cat);

  const scoped = editor({resources:[multiPlan, plan],family:'chat',modelIndex:-1});
  tree=scoped();
  checkOption(tree,'doubao-seed-2.1-lite',true); tree=scoped();
  change(picker('连接 · 套餐（AFP）'), ''); tree=scoped();
  assert.equal(optionBox(tree,'doubao-seed-2.1-lite').props.checked,false);
  change(walk(tree).find(n=>n.props?.['data-ark-access-key']),'partial'); tree=scoped();
  change(picker('连接 · 套餐（AFP）'),plan.id); tree=scoped();
  assert.equal(optionBox(tree,'doubao-seed-2.1-lite').props.checked,false);
  checkOption(tree,'kimi-k3',true); tree=scoped();
  writes.length=0;
  await submit(tree);
  assert.equal(writes.length,1,'hidden IAM draft blocked a batch save');
  assert.equal(writes[0].reused,plan.id);
  assert.deepEqual(local(writes[0].value.models.slice(plan.raw.arkModels.length).map(m=>m.name)),['kimi-k3']);
  checkOption(tree,'kimi-k3',false); tree=scoped();
  change(upstream(),'manual'); tree=scoped(); await submit(tree);
  assert.equal(writes.at(-1).value.models.at(-1).name,'manual','hidden IAM draft blocked a manual save');
  change(picker('连接 · 套餐（AFP）'),multiPlan.id); tree=scoped();
  assert.equal(optionBox(tree,'doubao-seed-2.1-lite').props.checked,true);
  assert.equal(upstream().props.value,'');

  // Editing an existing single model must not show the multi-select discovery section.
  const editSingle = editor({resource: multiPlan, modelIndex: 0});
  assert.ok(!walk(editSingle()).some(n => n.props?.['data-ark-model-discovery']),
    'editing an existing model must not render batch discovery UI');

  // Adding models to an existing connection shows multi-select discovery, marks configured models disabled,
  // and saves multiple Chat + multiple Image models in ONE atomic onSubmit call.
  writes.length = 0;
  const multiEditor = editor({resources: [multiPlan, payg], family: 'chat', modelIndex: -1});
  tree = multiEditor();
  assert.ok(walk(tree).some(n => n.props?.['data-ark-model-discovery'] === 'true'),
    'adding models must render data-ark-model-discovery');
  const configuredChat = optionBox(tree, 'doubao-seed-2.1-pro');
  assert.equal(configuredChat.props.checked, true, 'already configured model must appear checked');
  assert.equal(configuredChat.props.disabled, true, 'already configured model must be disabled');
  assert.equal(optionBox(tree, 'doubao-seed-2.1-lite').props.disabled, false);
  assert.equal(upstream().props.required, true, 'manual input stays required when no batch checkbox is selected');

  // Check two unconfigured Chat models.
  checkOption(tree, 'doubao-seed-2.1-lite', true);
  checkOption(tree, 'glm-5.4', true);
  tree = multiEditor();
  assert.equal(upstream().props.required, false, 'manual input must drop required once batch models are selected');
  assert.equal(walk(tree).find(n => n.props?.['data-ark-selected-count'])?.props['data-ark-selected-count'], 2);

  // Switch to Image category, verify configured Seedream 5.0 Pro is disabled, and check two unconfigured Image models.
  categoryBtn(tree, 'image').props.onClick();
  tree = multiEditor();
  assert.equal(optionBox(tree, 'doubao-seedream-5.0-pro').props.disabled, true);
  assert.equal(optionBox(tree, 'doubao-seedream-5.0-pro').props.checked, true);
  checkOption(tree, 'doubao-seedream-5.0-flash', true);
  checkOption(tree, 'doubao-seedream-5.5', true);
  tree = multiEditor();
  assert.equal(walk(tree).find(n => n.props?.['data-ark-selected-count'])?.props['data-ark-selected-count'], 4,
    'selected count badge must sum selections across all operations');

  // Submit once and confirm all 4 selected models are appended atomically.
  await submit(tree);
  assert.equal(writes.length, 1, 'cross-category multi-select must submit in one atomic onSubmit call');
  assert.equal(writes[0].reused, multiPlan.id);
  assert.equal(writes[0].value.models.length, 6, '2 existing + 4 newly selected models must be saved');
  assert.deepEqual(local(writes[0].value.models.slice(2)), [
    {name: 'doubao-seed-2.1-lite', alias: '', operations: ['chat']},
    {name: 'glm-5.4', alias: '', operations: ['chat']},
    {name: 'doubao-seedream-5.0-flash', alias: '', operations: ['image-generation']},
    {name: 'doubao-seedream-5.5', alias: '', operations: ['image-generation']},
  ]);

  // Clear selection clears only the current operation (Image), keeping Chat selections intact.
  const clearBtn = walk(tree).find(n => n.props?.['data-ark-clear-selection']);
  assert.equal(clearBtn.props.disabled, false);
  clearBtn.props.onClick();
  tree = multiEditor();
  assert.equal(walk(tree).find(n => n.props?.['data-ark-clear-selection']).props.disabled, true,
    'clear button must disable when 0 models are selected in the current operation');
  assert.equal(walk(tree).find(n => n.props?.['data-ark-selected-count'])?.props['data-ark-selected-count'], 2,
    'clearing Image must preserve Chat selections');

  // Select-all unconfigured in Image selects only unconfigured Image models (2 of 3) without duplicating configured ones.
  const selectAllBtn = walk(tree).find(n => n.props?.['data-ark-select-all']);
  selectAllBtn.props.onClick();
  tree = multiEditor();
  assert.equal(optionBox(tree, 'doubao-seedream-5.0-flash').props.checked, true);
  assert.equal(optionBox(tree, 'doubao-seedream-5.5').props.checked, true);
  assert.equal(walk(tree).find(n => n.props?.['data-ark-selected-count'])?.props['data-ark-selected-count'], 4);
  writes.length = 0;
  await submit(tree);
  assert.equal(writes.length, 1);
  assert.equal(writes[0].value.models.filter(m => m.name === 'doubao-seedream-5.0-pro').length, 1,
    'select-all must never duplicate an already configured model');

  // Explicitly edited manual model + alias is appended alongside batch-selected models on submit.
  change(upstream(), 'doubao-seedream-5.0-flash'); tree = multiEditor();
  change(byLabel(tree, '公开别名'), 'custom-flash');
  tree = multiEditor();
  writes.length = 0;
  await submit(tree);
  assert.equal(writes.length, 1);
  assert.equal(writes[0].value.models.length, 7, 'touched manual input must be included alongside batch models');
  assert.deepEqual(local(writes[0].value.models.at(-1)),
    {name: 'doubao-seedream-5.0-flash', alias: 'custom-flash', operations: ['image-generation']});

  // Fetch models (live upstream /models available) calls POST /ark-upstreams/:id/catalog and merges classified upstream models.
  writes.length = 0;
  replies.catalog = {
    state: 'available',
    status: 200,
    models: ['doubao-custom-chat-next', 'doubao-seedream-6.0-beta', 'doubao-seedance-3.0-preview'],
    official_models: [
      {id: 'doubao-seed-2.1-pro', operations: ['chat']},
      {id: 'doubao-seedream-5.0-flash', operations: ['image-generation']},
    ],
  };
  const fetchEditor = editor({resources: [multiPlan, payg], family: 'chat', modelIndex: -1});
  tree = fetchEditor();
  await walk(tree).find(n => n.props?.['data-ark-fetch-models']).props.onClick();
  tree = fetchEditor();
  assert.deepEqual(local(writes.at(-1)), {
    method: 'post',
    path: '/ark-upstreams/' + multiPlan.id + '/catalog',
    body: {key_index: 0},
  });
  assert.ok(first(walk(tree).find(n => n.props?.['data-ark-catalog-status']))?.includes('已从远端 /models 拉取 3 个模型'),
    'available catalog fetch must report live /models count');
  assert.ok(optionBox(tree, 'doubao-custom-chat-next'), 'live upstream chat model must appear in Chat checklist');
  assert.ok(!optionBox(tree, 'doubao-seedream-6.0-beta'), 'seedream model must not be classified under Chat');
  assert.ok(walk(tree).some(n => n.props?.['data-ark-option-tag'] === 'upstream'), 'live upstream model must carry Upstream chip');
  categoryBtn(tree, 'image').props.onClick();
  tree = fetchEditor();
  assert.ok(optionBox(tree, 'doubao-seedream-6.0-beta'), 'seedream heuristic must classify upstream model under Image');
  categoryBtn(tree, 'video').props.onClick();
  tree = fetchEditor();
  assert.ok(optionBox(tree, 'doubao-seedance-3.0-preview'), 'seedance heuristic must classify upstream model under Video');

  // Fetch models fallback when upstream /models returns 401 authentication_error loads official_models cleanly.
  replies.catalog = {
    state: 'authentication_error',
    status: 401,
    models: [],
    official_models: [
      {id: 'doubao-seed-3.0-verified', operations: ['chat']},
      {id: 'doubao-seedream-5.9-verified', operations: ['image-generation']},
    ],
  };
  const fallbackEditor = editor({resources: [multiPlan, payg], family: 'chat', modelIndex: -1});
  tree = fallbackEditor();
  await walk(tree).find(n => n.props?.['data-ark-fetch-models']).props.onClick();
  tree = fallbackEditor();
  assert.ok(first(walk(tree).find(n => n.props?.['data-ark-catalog-status']))?.includes('已拉取 2 个官方已核验 Ark 模型'),
    '401 fallback must inform operator that verified official_models were loaded');
  assert.ok(optionBox(tree, 'doubao-seed-3.0-verified'), 'verified official chat model must be selectable after 401 fallback');
  checkOption(tree, 'doubao-seed-3.0-verified', true);
  tree = fallbackEditor();
  writes.length = 0;
  await submit(tree);
  assert.equal(writes.length, 1);
  assert.deepEqual(local(writes[0].value.models.at(-1)), {name: 'doubao-seed-3.0-verified', alias: '', operations: ['chat']});

  for (const [state,status,reason] of [['network_error',null,'网络错误'], ['quota_error',429,'限流'],
      ['auth_error',403,'鉴权失败'], ['catalog_restricted',401,'目录访问受限'], ['invalid_response',200,'格式无效'],
      ['upstream_error',503,'请求失败']]) {
    replies.catalog={...replies.catalog,state,status};
    await walk(tree).find(n=>n.props?.['data-ark-fetch-models']).props.onClick(); tree=fallbackEditor();
    const message=first(walk(tree).find(n=>n.props?.['data-ark-catalog-status']));
    assert.ok(message.includes(reason) && message.includes('已拉取 2 个官方已核验 Ark 模型'),message);
    if(status)assert.ok(message.includes('HTTP '+status));
    if(state!=='catalog_restricted')assert.ok(!message.includes('目录访问受限'));
  }
  // Search filter narrows checklist items so Select All only picks matching unconfigured models.
  const searchEditor = editor({resources: [multiPlan, payg], family: 'chat', modelIndex: -1});
  tree = searchEditor();
  change(walk(tree).find(n => n.props?.['data-ark-model-search']), 'kimi');
  tree = searchEditor();
  const visibleBoxes = walk(tree).filter(n => n.type === 'input' && n.props?.['data-ark-model-option']);
  assert.equal(visibleBoxes.length, 3, 'filtering by kimi must show the 3 kimi models');
  walk(tree).find(n => n.props?.['data-ark-select-all']).props.onClick();
  tree = searchEditor();
  assert.equal(walk(tree).find(n => n.props?.['data-ark-selected-count'])?.props['data-ark-selected-count'], 3,
    'select-all while filtered must only select visible matching models');

  // Creating a brand-new connection with multiple batch-selected models submits all selected models together.
  const createMulti = editor({resources: [], family: 'chat', modelIndex: -1});
  tree = createMulti();
  assert.ok(!walk(tree).some(n => n.props?.['data-ark-fetch-models']),
    'fetch button must be hidden when creating a brand-new connection');
  checkOption(tree, 'doubao-seed-2.1-pro', true);
  checkOption(tree, 'glm-5.4', true);
  change(byLabel(tree, '名称'), 'fresh-multi');
  change(byLabel(tree, 'API Key'), 'fresh-key');
  tree = createMulti();
  writes.length = 0;
  await submit(tree);
  assert.equal(writes.length, 1);
  assert.deepEqual(local(writes[0].value.models), [
    {name: 'doubao-seed-2.1-pro', alias: '', operations: ['chat']},
    {name: 'glm-5.4', alias: '', operations: ['chat']},
  ]);
  // Ark discovery buttons carry dedicated console button polish classes.
  const styledEditor = editor({resources: [multiPlan, payg], family: 'chat', modelIndex: -1});
  tree = styledEditor();
  const fetchBtn = walk(tree).find(n => n.props?.['data-ark-fetch-models']);
  assert.ok(String(fetchBtn?.props?.className || '').includes('console-button') &&
    String(fetchBtn?.props?.className || '').includes('ark-fetch-button'),
    'fetch models button must carry console-button and ark-fetch-button');
  for (const attr of ['data-ark-select-all', 'data-ark-clear-selection']) {
    const pickerBtn = walk(tree).find(n => n.props?.[attr]);
    assert.ok(String(pickerBtn?.props?.className || '').includes('console-button') &&
      String(pickerBtn?.props?.className || '').includes('ark-picker-action'),
      attr + ' button must carry console-button and ark-picker-action');
  }

  // BulkQuotaEditor inside a Sheet wraps controls in console-editor-section, uses console-editor-toggle,
  // provides a "0" placeholder, and promotes Preview to console-primary before previewing.
  const bulkProps = {
    provider: {id: plan.id, kind: 'ark-agent-plan', fields: [['monthly-afp', 'monthly-afp', '月度限额（AFP）']]},
    clients: [{id: 'alice', display_name: 'Alice', policy: {'monthly-afp': '10'}}],
    selected: new Set(['alice']),
    state: {allocations: {alice: '10'}},
    refresh: async () => {},
    clearSelection() {},
    disabled: false,
    onClose() {},
    inSheet: true,
  };
  const renderBulk = mount(() => vm.runInContext('BulkQuotaEditor', context)(bulkProps));
  let bulkTree = renderBulk();
  const bulkNodes = walk(bulkTree);
  assert.ok(bulkNodes.some(n => n.type === 'form' && n.props?.className === 'console-editor-form'),
    'BulkQuotaEditor must render console-editor-form');
  assert.ok(bulkNodes.some(n => n.type === 'section' && n.props?.className === 'console-editor-section'),
    'BulkQuotaEditor must wrap mode and dimension controls in console-editor-section');
  assert.ok(bulkNodes.some(n => n.type === 'label' && n.props?.className === 'console-editor-toggle'),
    'BulkQuotaEditor dimension checkbox label must use console-editor-toggle');
  const bulkDecimal = bulkNodes.find(n => n.type === 'input' && n.props?.inputMode === 'decimal');
  assert.equal(bulkDecimal?.props?.placeholder, '0', 'BulkQuotaEditor decimal input must use placeholder 0');
  const previewBtnBefore = bulkNodes.find(n => n.type === 'button' && n.props?.type === 'submit');
  assert.equal(previewBtnBefore?.props?.className, 'console-primary',
    'BulkQuotaEditor preview submit button must use console-primary before previewing');
  bulkDecimal.props.onChange({target: {value: '25'}});
  bulkTree = renderBulk();
  walk(bulkTree).find(n => n.type === 'form').props.onSubmit({preventDefault(){}});
  bulkTree = renderBulk();
  const previewBtnAfter = walk(bulkTree).find(n => n.type === 'button' && n.props?.type === 'submit');
  assert.equal(previewBtnAfter?.props?.className, 'console-button',
    'BulkQuotaEditor preview submit button must demote to console-button once preview is shown');
}
})().catch(error => {console.error(error); process.exitCode = 1;});
`
	dir := t.TempDir()
	path := filepath.Join(dir, "ark-workbench.cjs")
	if err := os.WriteFile(path, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(node, path).CombinedOutput(); err != nil {
		t.Fatalf("Ark workbench interaction failed: %v\n%s", err, output)
	}
}

func TestSheetUIPolishStylesAndMarkup(t *testing.T) {
	cssBytes, err := os.ReadFile("console_panel.css")
	if err != nil {
		t.Fatalf("read console_panel.css: %v", err)
	}
	css := string(cssBytes)
	for _, snippet := range []string{
		":is(.console-page, .console-editor-sheet, .console-provider-editor) fieldset",
		".console-editor-form fieldset { border: 0; padding: 0; margin: 0; min-width: 0; display: grid; gap: 14px; }",
		":is(.console-page, .console-editor-sheet, .console-provider-editor) :is(.console-button, .console-primary)",
		":is(.console-page, .console-editor-sheet, .console-provider-editor) .ark-model-discovery .ark-fetch-button",
		":is(.console-page, .console-editor-sheet, .console-provider-editor) .ark-model-discovery .ark-picker-action",
		":is(.console-page, .console-editor-sheet, .console-provider-editor) .ark-model-picker-toolbar input[type=\"search\"]",
		".console-editor-sheet .console-bulk-dimensions",
		".console-bulk-dimensions > div { display: grid; gap: 6px; }",
	} {
		if !strings.Contains(css, snippet) {
			t.Fatalf("console_panel.css missing expected sheet UI polish rule %q", snippet)
		}
	}

	arkJSBytes, err := os.ReadFile("ark_upstream_panel.js")
	if err != nil {
		t.Fatalf("read ark_upstream_panel.js: %v", err)
	}
	arkJS := string(arkJSBytes)
	for _, token := range []string{"ark-fetch-button", "ark-picker-action"} {
		if !strings.Contains(arkJS, token) {
			t.Fatalf("ark_upstream_panel.js missing expected button class %q", token)
		}
	}

	bulkJSBytes, err := os.ReadFile("quota_bulk_panel.js")
	if err != nil {
		t.Fatalf("read quota_bulk_panel.js: %v", err)
	}
	bulkJS := string(bulkJSBytes)
	for _, token := range []string{"console-editor-section", "console-editor-toggle", "console-editor-actions"} {
		if !strings.Contains(bulkJS, token) {
			t.Fatalf("quota_bulk_panel.js missing expected layout class %q", token)
		}
	}
}
