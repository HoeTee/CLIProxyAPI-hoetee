package api

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/managementasset"
)

//go:embed client_quota_panel.js
var clientQuotaPanelJS []byte

//go:embed ark_embeddings_panel.js
var arkEmbeddingsPanelJS []byte

//go:embed volcengine.svg
var volcengineSVG []byte

//go:embed ark_upstream_panel.js
var arkUpstreamPanelJS []byte

//go:embed ark_video_panel.js
var arkVideoPanelJS []byte

//go:embed ark_audio_panel.js
var arkAudioPanelJS []byte

//go:embed provider_catalog.js
var providerCatalogJS []byte

//go:embed console_panel.css
var consolePanelCSS []byte

//go:embed usage_history_panel.js
var usageHistoryPanelJS []byte

//go:embed client_management_panel.js
var clientManagementPanelJS []byte

//go:embed client_import_panel.js
var clientImportPanelJS []byte

//go:embed management_controls/dist/controls.js
var managementControlsJS []byte

//go:embed management_controls/dist/controls.css
var managementControlsCSS []byte

//go:embed tenant_management_panel.js
var tenantManagementPanelJS []byte

//go:embed extensions_panel.js
var extensionsPanelJS []byte

//go:embed console_i18n.js
var consoleI18nJS []byte

//go:embed console_feedback.js
var consoleFeedbackJS []byte

//go:embed quota_locale.js
var quotaLocaleJS []byte

//go:embed quota_bulk_panel.js
var quotaBulkPanelJS []byte

//go:embed quick_start_panel.js
var quickStartPanelJS []byte

//go:embed quick_start_panel.css
var quickStartCSS []byte

//go:embed api_reference_panel.js
var apiReferencePanelJS []byte

//go:embed api_reference_data.js
var apiReferenceDataJS []byte

//go:embed api_reference_panel.css
var apiReferenceCSS []byte

func serveClientQuotaPanel(c *gin.Context, path string, routes gin.RoutesInfo, branding config.ConsoleBranding) bool {
	panel, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	// shortcut: The quota adapter targets the pinned CPAMC v1.24.2 bundle; update the adapter before upgrading the panel.
	if fmt.Sprintf("%x", sha256.Sum256(panel)) != managementasset.PinnedManagementSHA256 {
		return false
	}
	catalog := make([][2]string, 0, len(routes))
	for _, route := range routes {
		catalog = append(catalog, [2]string{route.Method, route.Path})
	}
	routeJSON, err := json.Marshal(catalog)
	if err != nil {
		return false
	}
	apiReferenceScript := "const apiReferenceRoutes=" + string(routeJSON) + ";\n" +
		string(apiReferenceDataJS) + "\n" + string(apiReferencePanelJS)
	arkIcon := "const arkProviderIcon = 'data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(volcengineSVG) + "';\n"
	patches := []struct{ marker, replacement string }{
		{"e.forEach(e=>{let t=e.id?.trim();t&&n.set(t.toLowerCase(),{...e,id:t})}),OT(o.current)", "e.forEach(e=>{let t=(e.upstream_id||e.id)?.trim();t&&n.set(t.toLowerCase(),{...e,id:t})}),OT(o.current)"},
		{"function tee({render:e,getRouteOrder:t,getTransitionVariant:n,scrollContainerRef:r}){let i=dr()", "function tee({render:e,getRouteOrder:t,getTransitionVariant:n,scrollContainerRef:r}){let activeLocation=dr(),i=activeLocation"},
		{"children:e(t.location)})},t.key)", "children:e(t.status===`current`&&t.location.pathname===activeLocation.pathname?activeLocation:t.location)})},t.key)"},
		{"let{patch:t,errors:n}=WN(_,h.configFields,e);", "let{patch:t,errors:n}=WN(_,h.configFields,e);t=panelPluginConfigPatch(h.id,t);"},
		{"h.configFields.map(e=>re(e))", "h.configFields.map(e=>panelQuotaFieldReadOnly(h,e)?(0,H.jsx)(PanelReadOnlyQuotaField,{plugin:h,field:e,value:_.values[e.name]},e.name):re(e))"},
		{"{path:`/plugin-store`,element:(0,H.jsx)(AP,{})}", "{path:`/plugin-store`,element:(0,H.jsx)(ti,{to:`/plugins?view=directory`,replace:!0})}"},
		{"{path:`/plugins`,element:(0,H.jsx)(tP,{})}", "{path:`/plugins`,element:(0,H.jsx)(PanelExtensionsPage,{})}"},
		{"{id:`observe`,labelKey:`nav_groups.observe`,items:[{path:`/quota`,labelKey:`nav.quota_management`,metaKey:`nav_meta.quota_management`,icon:K9.quota},{path:`/logs`,labelKey:`nav.logs`,metaKey:`nav_meta.logs`,icon:K9.logs}]},{id:`control`,labelKey:`nav_groups.control`,items:[{path:`/config`,labelKey:`nav.config_management`,metaKey:`nav_meta.config_management`,icon:K9.config},...o?[{path:`/plugins`,labelKey:`nav.plugins`,metaKey:`nav_meta.plugins`,icon:K9.plugins},{path:`/plugin-store`,labelKey:`nav.plugin_store`,metaKey:`nav_meta.plugin_store`,icon:K9.pluginStore}]:[],{path:`/system`,labelKey:`nav.system_info`,metaKey:`nav_meta.system_info`,icon:K9.system}]}", "{id:`observe`,labelKey:`console:nav.usageGroup`,items:[{path:`/usage-history`,labelKey:`console:nav.usageHistory`,icon:K9.quota},{path:`/quota`,labelKey:`console:nav.quota`,metaKey:`nav_meta.quota_management`,icon:K9.quota}]},{id:`identity`,labelKey:`console:nav.identityGroup`,items:[{path:`/clients`,labelKey:`console:nav.users`,icon:K9.authFiles}]},{id:`control`,labelKey:`console:nav.settingsGroup`,items:[{path:`/config`,labelKey:`nav.config_management`,metaKey:`nav_meta.config_management`,icon:K9.config},{path:`/logs`,labelKey:`nav.logs`,metaKey:`nav_meta.logs`,icon:K9.logs},...o?[{path:`/plugins`,labelKey:`console:nav.extensions`,metaKey:`nav_meta.plugins`,icon:K9.plugins}]:[],{path:`/system`,labelKey:`nav.system_info`,metaKey:`nav_meta.system_info`,icon:K9.system}]}"},
		{"</head>", "<style data-tenant-management>" + string(managementControlsCSS) + "</style></head>"},
		{"{id:s,type:c,message:l,duration:u=Gc,isExiting:d}=e,f=Im[c];", "{id:s,type:c,message:hostMessage,duration:u=Gc,isExiting:d}=e,l=e.consoleMessage?consoleText(e.consoleMessage.key,e.consoleMessage.params):hostMessage,f=Im[c];"},
		{"function Dee(){", string(managementControlsJS) + "\n" + string(consoleI18nJS) + "\n" + string(codexOAuthPanelJS) + "\n" + string(consoleFeedbackJS) + "\n" + string(quotaLocaleJS) + "\n" + string(quotaBulkPanelJS) + "\n" + string(quickStartPanelJS) + "\n" + string(clientQuotaPanelJS) + "\n" + string(arkEmbeddingsPanelJS) + "\n" + string(arkVideoPanelJS) + "\n" + string(arkAudioPanelJS) + "\n" + arkIcon + string(arkUpstreamPanelJS) + "\n" + string(providerCatalogJS) + "\n" + string(tenantManagementPanelJS) + "\n" + string(usageHistoryPanelJS) + "\n" + string(clientManagementPanelJS) + "\n" + string(clientImportPanelJS) + "\n" + string(oauthOnboardingPanelJS) + "\n" + string(extensionsPanelJS) + "\n" + apiReferenceScript + "\nfunction Dee(){"},
		{"className:JA.tabIconWrap,style:KD(e)?", "className:JA.tabIconWrap,\"aria-hidden\":!0,style:KD(e)?"},
		{"WM(t,x,S,!!s,b)&&de(z))}},[b,s,S,a,de,z,x])", "WM(t,x,S,!!s,b)&&de(F.filter(entry=>!entry.file.disabled)))}},[b,s,S,a,de,F,x])"},
		{"s(`quota_management.refresh_all_credentials`)]})", "consoleText(`quota.refreshAll`)]})"},
		{"l(`auth_files.quota_refresh_single`)]})", "(t.type===`codex`?consoleText(`quota.refreshOne`):l(`auth_files.quota_refresh_single`))]})"},
		{"z=(0,y.useCallback)(()=>{f({open:!0,brand:w,mode:`create`,resource:null})},[w])", "z=(0,y.useCallback)(brand=>{f({open:!0,brand:brand===`glm-coding-plan`?`openaiCompatibility`:typeof brand===`string`?brand:w,mode:`create`,resource:null,preset:brand===`glm-coding-plan`})},[w])"},
		{"eyebrow:e.mode===`detail`?l(`providersPage.detail.title`):e.mode===`create`?l(`providersPage.form.createEyebrow`):l(`providersPage.form.editEyebrow`),title:w,description:l(`providersPage.table.description`,{route:e.brand===`openaiCompatibility`?`/ai-providers/openai`:e.brand===`apikeyFun`?`/quick-start`:e.brand===`fennoAI`?`/ai-providers/fennoai`:e.brand===`qiniuCloud`?`/ai-providers/qiniu`:e.brand===`kimi`?`/ai-providers/kimi`:`/ai-providers/${e.brand}`}),", "title:e.brand===arkProtocol?arkSheetTitle(e):e.preset?l(`providersPage.form.createEyebrow`)+` GLM Coding Plan`:w,"},
		{"l={name:String(n),baseUrl:String(r),apiKeyEntries:i}", "l={name:String(n),baseUrl:String(r),apiKeyEntries:i,protocol:e.protocol,providerID:e[`provider-id`],arkPlan:e[`ark-plan`],arkPAYG:e[`ark-payg`],arkModels:isArkProtocol(e.protocol)?e.models:void 0,arkPrimaryKeySaved:isArkProtocol(e.protocol)&&!!String(e[`api-key-entries`]?.[0]?.[`api-key`]||``).trim(),arkManagementKeySaved:isArkProtocol(e.protocol)&&!!e[`ark-management-key-saved`],arkAccessKeyPreview:e[`ark-access-key-preview`],arkProbeKeySlots:isArkProtocol(e.protocol)?arkProbeKeySlots(e[`api-key-entries`]):void 0}"},
		{"async t=>{if(!o){p(!0);try{await r.createProvider(e.brand,t),i()", "async(t,expectedModels,resource)=>{if(!o){p(!0);try{e.brand===arkProtocol?await saveArkWorkbench(t,expectedModels,resource):await r.createProvider(e.brand,t),await i(e.brand===arkProtocol?t.models?.at(-1)?.operations?.[0]:void 0)"},
		{"h=yS[e.id],g=p(", "h=upstreamProviderLogo(e.id),g=p("},
		{"s=yS[e.id],c=[bS.item", "s=upstreamProviderLogo(e.id),c=[bS.item"},
		{"s?(0,H.jsx)(`div`,{className:jw.headerToolbarRow,children:(0,H.jsx)(Aw,", "e.id===arkProtocol?(0,H.jsx)(`div`,{className:jw.headerToolbarRow,children:(0,H.jsx)(ArkResourceToolbar,{family:arkFamily,onFamilyChange:setArkFamily,disabled:a,onAdd:trigger=>onArkAdd(null,arkFamily,trigger)})}):s?(0,H.jsx)(`div`,{className:jw.headerToolbarRow,children:(0,H.jsx)(Aw,"},
		{"await r.updateProvider(e.resource,t),a()", "e.brand===arkProtocol?await saveArkWorkbench(t,expectedModels,e.resource):await r.updateProvider(e.resource,t),await a(e.brand===arkProtocol&&e.modelIndex>=0)"},
		{"a!==void 0&&(s.image=a)", "a!==void 0&&(s.image=a),Array.isArray(e.operations)&&(s.operations=e.operations)"},
		{"image:e.image===!0,thinkingJson:lE(e.thinking)", "image:e.image===!0,operations:e.operations,thinkingJson:lE(e.thinking)"},
		{"return t&&(n.image=e.image===!0),n", "return t&&(n.image=e.image===!0,n.operations=e.operations),n"},
		{"t&&e.image&&(n.image=!0)", "t&&e.image&&(n.image=!0),t&&e.operations?.length&&(n.operations=e.operations)"},
		{"t&&!d&&e.image===!0?(0,H.jsx)(`span`,{className:q.entryBadge,children:c(`providersPage.form.modelBadgeImage`)}):null", "t&&!d?(typeof CompatibilityOperationLabel===`function`?(0,H.jsx)(CompatibilityOperationLabel,{model:e}):e.image===!0?(0,H.jsx)(`span`,{className:q.entryBadge,children:c(`providersPage.form.modelBadgeImage`)}):null):null"},
		{"className:q.modelEntryDetails,children:[t?(0,H.jsxs)(`label`", "className:q.modelEntryDetails,children:[t&&typeof CompatibilityOperationSelect===`function`?(0,H.jsx)(CompatibilityOperationSelect,{model:e,disabled:r,onChange:operations=>a(o,{operations})}):t?(0,H.jsxs)(`label`"},
		{"if(e.mode===`detail`)return e.resource?(0,H.jsx)(mE,{resource:e.resource,usageByProvider:s}):null", "if(e.mode===`detail`)return e.brand===arkProtocol?(0,H.jsx)(ArkModelDetails,{resource:e.resource,modelIndex:e.modelIndex},e.resource.id+`:`+e.modelIndex):e.resource?(0,H.jsx)(mE,{resource:e.resource,usageByProvider:s}):null"},
		{"async fetchModelsViaApiCall(e,t,n={},r){let i=Gp(e);if(!i)throw Error(`Invalid base url`);let a=r?.trim()||void 0,o={...n};t&&!Xp(o,`authorization`)?o.Authorization=`Bearer ${t}`:a&&!Xp(o,`authorization`)&&(o.Authorization=`Bearer $TOKEN$`);let s=await Rp.request({authIndex:a,method:`GET`,url:i,header:Object.keys(o).length?o:void 0});if(s.statusCode<200||s.statusCode>=300)throw Error(Lp(s));return Pp(s.body??s.bodyText,{dedupe:!0})", "async fetchModelsViaApiCall(e,t,n={},r){let i=Gp(e);if(!i)throw Error(`Invalid base url`);let a=r?.trim()||void 0,o={...n};t&&!Xp(o,`authorization`)?o.Authorization=`Bearer ${t}`:a&&!Xp(o,`authorization`)&&(o.Authorization=`Bearer $TOKEN$`);let s=await Rp.request({authIndex:a,method:`GET`,url:i,header:Object.keys(o).length?o:void 0});if(panelGLMCodingPlan(e)&&[404,405].includes(s.statusCode))return panelGLMModelSuggestions();if(s.statusCode<200||s.statusCode>=300)throw Error(Lp(s));return Pp(s.body??s.bodyText,{dedupe:!0})"},
		{"let m=JT(i,a);if(!m)return D(e,{state:`error`,message:t.modelRequired}),!1;let h={\"Content-Type\":`application/json`,...sp(o)};cp(h,`authorization`)||(f?h.Authorization=`Bearer ${f}`:p&&(h.Authorization=`Bearer $TOKEN$`)),D(e,{state:`loading`,message:``}),S(e=>e+1);try{let t=await Rp.request({authIndex:p,method:`POST`,url:l,header:h,data:JSON.stringify({model:m,messages:[{role:`user`,content:`Hi`}],stream:!1,max_tokens:5})},{timeout:WT});", "let m=JT(i,a);let h={\"Content-Type\":`application/json`,...sp(o)};cp(h,`authorization`)||(f?h.Authorization=`Bearer ${f}`:p&&(h.Authorization=`Bearer $TOKEN$`)),D(e,{state:`loading`,message:``}),S(e=>e+1);try{if(!m)m=(await Qp.fetchModelsViaApiCall(c,f,h,p))[0]?.name;if(!m)throw Error(t.modelRequired);let t=await Rp.request({authIndex:p,method:`POST`,url:l,header:h,data:JSON.stringify({model:m,messages:[{role:`user`,content:`Hi`}],stream:!1,max_tokens:5})},{timeout:WT});"},
		{"(0,H.jsx)(fE,{brand:e.brand,resource:e.resource,mode:e.mode,mutating:b,formId:d", "(0,H.jsx)(fE,{brand:e.brand,resource:e.resource,mode:e.mode,mutating:b,formId:d,preset:e.preset,modelIndex:e.modelIndex,family:e.family,resources:e.resources"},
		{"return(0,H.jsxs)(`form`,{id:i,className:q.form,onSubmit:ee,noValidate:!0", "return(0,H.jsxs)(`form`,{id:i,className:q.form+` console-provider-editor`,onSubmit:ee,noValidate:!0"},
		{"function fE({brand:e,resource:t,mode:n,mutating:r,formId:i,onSubmit:a,onDirtyChange:o})", "function fE(props){return y.createElement(props.brand===arkProtocol?ArkUpstreamEditor:stockUpstreamEditor,props)}function stockUpstreamEditor({brand:e,resource:t,mode:n,mutating:r,formId:i,onSubmit:a,onDirtyChange:o,preset})"},
		{"[u,d]=(0,y.useState)(()=>dE(e,t,n)),[f]=(0,y.useState)(()=>JSON.stringify(dE(e,t,n)))", "[u,d]=(0,y.useState)(()=>panelProviderDraft(dE(e,t,n),preset)),[f]=(0,y.useState)(()=>JSON.stringify(panelProviderDraft(dE(e,t,n),preset)))"},
		{"let n=t.replace(/\\/+$/g,``);return/\\/models$/i.test(n)?n:`${n}/models`", "let n=t.replace(/\\/+$/g,``).replace(/\\/chat\\/completions$/i,``);return/\\/models$/i.test(n)?n:`${n}/models`"},
		{"D=(0,y.useMemo)(()=>{let e=new Set,t=[];u.models.forEach(n=>", "autoDiscovery=e===`openaiCompatibility`,D=(0,y.useMemo)(()=>{let e=new Set,t=[];[...u.models,...C.models].forEach(n=>"},
		{"s(`providersPage.form.testModelAutoEmpty`)}];t.forEach", "autoDiscovery?consoleText(`providers.autoDiscover`):s(`providersPage.form.testModelAutoEmpty`)}];t.forEach"},
		{"r},[u.models,u.testModel,s]),O=()=>{T(!0)", "r},[C.models,autoDiscovery,u.models,u.testModel,s]),O=()=>{T(!0)"},
		{"C.available&&w?(0,H.jsx)(Uw,{loading:C.loading,error:C.error,models:C.models", "C.available&&w&&C.models.some(model=>model.suggested)&&(0,H.jsx)(PanelNote,{children:consoleText(`providers.glmSuggestions`)}),C.available&&w?(0,H.jsx)(Uw,{loading:C.loading,error:C.error,models:C.models"},
		{"function vD({fixedBrand:e}={}){", "function vD({fixedBrand:e}={}){let [chooseNewProvider,setChooseNewProvider]=y.useState(false),[arkFamily,setArkFamily]=y.useState(''),newProviderTrigger=y.useRef(null);"},
		{"iD=e=>typeof e==`string`&&tD.has(e)", "iD=e=>typeof e==`string`&&(tD.has(e)||e===arkProtocol)"},
		{"return xT.forEach(e=>{let t=n[e]", "return [...xT,arkProtocol].forEach(e=>{let t=n[e]"},
		{"{title:ne,totalActive:F,totalResources:P,providerFamilies:I,updatedAtLabel:R", "{title:e?ne:consoleText(`nav.apiUpstreams`),totalActive:F,totalResources:P,providerFamilies:I,updatedAtLabel:R"},
		{"S=p(v?`providersPage.sponsor.emptyRegisterHint`:`providersPage.table.empty`),C=[jw.logo", "S=e.id===`codex`&&!_?consoleText(`providers.codexEmpty`):p(v?`providersPage.sponsor.emptyRegisterHint`:`providersPage.table.empty`),C=[jw.logo"},
		{"le=(0,y.useCallback)(()=>{i(t(`providersPage.toast.created`),`success`),oe()},[oe,i,t])", "le=(0,y.useCallback)(async operation=>{if(operation){await g();A({filter:``});setArkFamily(arkOperations.find(item=>item.id===operation)?.family||``)}i(t(`providersPage.toast.created`),`success`),oe();if(!operation)void g()},[oe,i,t,g,A])"},
		{"B=(0,y.useCallback)(()=>{i(t(`providersPage.toast.updated`),`success`),oe()},[oe,i,t])", "B=(0,y.useCallback)(async arkModel=>{if(arkModel)await g();i(t(`providersPage.toast.updated`),`success`),oe();if(!arkModel)void g()},[oe,i,t,g])"},
		{"groups:JE(t)", "groups:upstreamWorkbenchGroups(JE(t))"},
		{"children:r(`providersPage.providerNames.${e.id}`)", "children:providerFamilyName(e.id,r)"},
		{"g=p(`providersPage.providerNames.${e.id}`)", "g=providerFamilyName(e.id,p)"},
		{"onToggleDisabled:d,onCreate:f}){let{t:p,i18n:m}=V()", "onToggleDisabled:d,onCreate:f,onArkModel,onArkAdd,onArkRefresh,arkFamily,setArkFamily}){let{t:p,i18n:m}=V()"},
		{"r.length===0?(0,H.jsxs)(`div`,{className:jw.empty", "e.id===arkProtocol?(0,H.jsx)(ArkResourceList,{resources:e.resources,filter:t,family:arkFamily,disabled:a,onEdit:l,onModel:onArkModel,onDelete:u,onToggle:d,onAdd:onArkAdd,onRefresh:onArkRefresh}):r.length===0?(0,H.jsxs)(`div`,{className:jw.empty"},
		{"onToggleDisabled:ce,onCreate:z", "onToggleDisabled:ce,onCreate:z,arkFamily,setArkFamily,onArkRefresh:async()=>{jp.getState().updateConfigValue('openai-compatibility',await ly.getOpenAIProviders());c.refreshSnapshot()},onArkAdd:(resource,family,focusTrigger)=>f({open:!0,brand:arkProtocol,resource,family:family===arkConnectionsTab?'':family,resources:k.resources,modelIndex:family===arkConnectionsTab?void 0:-1,mode:'create',focusTrigger}),onArkModel:(resource,modelIndex,mode,focusTrigger)=>f({open:!0,brand:arkProtocol,resource,modelIndex,mode,focusTrigger})"},
		{"f({open:!0,brand:e.brand,mode:`edit`,resource:e})", "f({open:!0,brand:isArkProtocol(e.raw?.protocol)?arkProtocol:e.brand,mode:`edit`,resource:e})"},
		{"await c.deleteProvider(e),i(t(`providersPage.toast.deleted`)", "isArkProtocol(e.raw?.protocol)?(await op.delete(`/openai-compatibility`,{params:{provider_id:e.raw.providerID}}),await g()):await c.deleteProvider(e),i(t(`providersPage.toast.deleted`)"},
		{"[a,i,t,c]),ce=", "[a,i,t,c,g]),ce="},
		{"await c.toggleDisabled(e,n),i(t(n?", "isArkProtocol(e.raw?.protocol)?(await op.patch(`/openai-compatibility`,{provider_id:e.raw.providerID,value:{disabled:n}}),await g()):await c.toggleDisabled(e,n),i(t(n?"},
		{"[i,t,c]),le=", "[i,t,c,g]),le="},
		{"_=bT[e.brand],v=e.mode", "_=bT[e.brand===arkProtocol?`openaiCompatibility`:e.brand],v=e.mode"},
		{"x=b||e.mode===`edit`&&!m", "x=b||e.mode===`edit`&&e.modelIndex!==-1&&!m"},
		{"E=(0,y.useCallback)(async t=>{if(!(!e.resource||o||!m))", "E=(0,y.useCallback)(async(t,expectedModels)=>{if(e.resource&&!o&&(m||e.modelIndex===-1))"},
		{"[m,o,a,e.resource,r]),D=", "[m,o,a,e.resource,e.brand,e.modelIndex,r]),D="},
		{"${e.brand}:${e.resource?.id??`new`}:${e.mode}", "${e.brand}:${e.resource?.id??`new`}:${e.mode}:${e.modelIndex??`connection`}"},
		{"footer:O,closeDisabled:f,confirmClose:S,children:D()", "footer:O,closeDisabled:f,confirmClose:S,returnFocus:()=>e.focusTrigger,fallbackFocus:()=>e.brand===arkProtocol?arkWorkbenchFocus(e):document.querySelector(`.console-provider-picker select`)||document.querySelector(`.${bS.item}[aria-current=page]`),children:e.open?D():null"},
		{"onNew:z}),re,(0,H.jsxs)(`div`,{className:`${pD.layout}", "onNew:e?z:event=>{newProviderTrigger.current=event.currentTarget;setChooseNewProvider(value=>!value)}}),re,chooseNewProvider&&!e&&(0,H.jsx)(ProviderCreatePicker,{groups:S,onChoose:brand=>{setChooseNewProvider(false);if(brand===arkProtocol){b(brand);f({open:!0,brand,mode:'create',resources:S.find(group=>group.id===brand)?.resources,focusTrigger:newProviderTrigger.current})}else z(brand)},text:t}),(0,H.jsxs)(`div`,{className:`${pD.layout}"},
		{"title:e(`nav.ai_providers`),description:e(`dashboard.cta_providers_desc`)", "title:consoleText(`nav.apiUpstreams`),description:e(`dashboard.cta_providers_desc`)"},
		{"(0,H.jsxs)(`section`,{className:K.section,ref:_,children:[(0,H.jsxs)(`header`,{className:K.sectionHead,\"data-reveal\":!0,children:[(0,H.jsx)(`span`,{className:K.eyebrow,children:e(`dashboard.cta_eyebrow`)}),(0,H.jsx)(`h2`,{className:K.sectionTitle,children:e(`dashboard.cta_title`)})]}),(0,H.jsx)(`div`,{className:K.ctaGrid,children:M.map(e=>(0,H.jsxs)(Yi,{to:e.to,className:K.ctaCard,\"data-reveal\":!0,children:[(0,H.jsx)(`span`,{className:K.ctaIcon,children:e.icon}),(0,H.jsx)(`span`,{className:K.ctaTitle,children:e.title}),(0,H.jsx)(`span`,{className:K.ctaDescription,children:e.description}),(0,H.jsx)(`span`,{className:K.ctaArrow,\"aria-hidden\":`true`,children:`→`})]},e.to))})]})", "null"},
		{"c&&await Promise.allSettled([r(!0),m(),h(),d()])},[c,r,m,h,d])", "c&&await Promise.allSettled([r(!0),m(),h(),d(),providerCatalog.refresh(),historyState.refresh()])},[c,r,m,h,d,providerCatalog.refresh,historyState.refresh])"},
		{"traffic:v,providers:b,credentials:x,refresh:g", "traffic:historyState.data?dashboardHistoryTraffic(historyState.data):v,providers:historyState.data?dashboardHistoryProviders(historyState.data,providerOverview.data?.providers,b):b,credentials:x,refresh:g"},
		{"children:e(`dashboard.hero_window_meta`,{window:b})", "children:historyState.data?consoleText(`dashboard.hourlyHistory`):e(`dashboard.hero_window_meta`,{window:b})"},
		{"function Lb(){let e=Om(e=>e.connectionStatus)", "function Lb(){let dashboardConnected=Om(e=>e.connectionStatus)===`connected`,providerCatalog=useProviderCatalog(dashboardConnected),providerOverview=providerCatalog.runtime,historyState=usePanelRead(`/usage-history/summary?bucket=hour`,dashboardConnected,30000);let e=Om(e=>e.connectionStatus)"},
		{"h=(0,y.useCallback)(async()=>{if(!(!c||!t))try{let e=await l();await s(t,e[0])}catch{}},[c,t,l,s])", "h=providerOverview.refresh"},
		{"managementKeys:n?n.apiKeys?.length??0:null,providerKeys:_?Object.values(_).reduce((e,t)=>e+t,0):null,credentials:f?f.length:null,models:a||o?null:i.length}),[n,_,f,i.length,a,o])", "managementKeys:providerOverview.data?providerOverview.data.clients.length+providerOverview.data.legacy_api_key_count:null,providerKeys:_?Object.values(_).reduce((e,t)=>e+t,0):null,credentials:f?f.length:null,models:providerOverview.data?.model_count??null}),[_,f,providerOverview.data])"},
		{"label:e(`dashboard.runtime_management_keys`),value:s.managementKeys", "label:consoleText(`dashboard.clientKeys`),value:s.managementKeys"},
		{"return{connectionStatus:e,connected:c,config:n,counts:", "return{providerOverview,providerCatalog,historyState,connectionStatus:e,connected:c,config:n,counts:"},
		{"credentials:u,refresh:d}=Lb()", "credentials:u,refresh:d,providerOverview,providerCatalog,historyState}=Lb()"},
		{"(0,H.jsxs)(`section`,{className:K.section,ref:m,children:", "(0,H.jsx)(ProviderInventory,{overview:providerOverview}),(0,H.jsx)(ProviderQuotaOverview,{catalog:providerCatalog}),(0,H.jsx)(ProviderUsageOverview,{state:historyState,catalog:providerCatalog}),(0,H.jsxs)(`section`,{className:K.section,ref:m,children:"},
		{"{path:`/quota`,element:(0,H.jsx)(Dee,{})}", "{path:`/quota`,element:(0,H.jsx)(PanelManagedQuotaPage,{})},{path:`/usage-history`,element:(0,H.jsx)(PanelHistoryPage,{})},{path:`/clients`,element:(0,H.jsx)(PanelClientsPage,{})}"},
		{"{path:`/quick-start`,element:(0,H.jsx)(vD,{fixedBrand:`apikeyFun`})}", "{path:`/quick-start`,element:(0,H.jsx)(PanelQuickStart,{})}"},
		{"...fe?[]:[pe]]},{id:`gateway`", "...fe?[]:[pe],{path:`/api-reference`,labelKey:`console:nav.apiReference`,icon:K9.logs}]},{id:`gateway`"},
		{"{path:`/quick-start/*`,element:", "{path:`/api-reference`,element:(0,H.jsx)(PanelAPIReference,{})},{path:`/quick-start/*`,element:"},
		{"{path:`/auth-files`,element:(0,H.jsx)(Bj,{})}", "{path:`/auth-files`,element:(0,H.jsx)(PanelAuthPage,{})}"},
		{"{path:`/oauth`,element:(0,H.jsx)(RM,{})}", "{path:`/oauth`,element:(0,H.jsx)(PanelOAuthPage,{})}"},
		{"{path:`/system`,element:(0,H.jsx)(Yte,{})}", "{path:`/system`,element:(0,H.jsx)(PanelVersionPage,{})}"},
		{"{path:`/ai-providers`,labelKey:`nav.ai_providers`", "{path:`/ai-providers`,labelKey:`console:nav.apiUpstreams`"},
		{"{path:`/system`,labelKey:`nav.system_info`", "{path:`/system`,labelKey:`console:nav.version`"},
		{"function jm(){let{t:e}=V()", "function jm(){let branding=useConsoleBranding(),loginTitle=branding.login_title||branding.title;let{t:e}=V()"},
		{"(0,H.jsx)(`span`,{className:km.brandWord,children:`CLI`}),(0,H.jsx)(`span`,{className:km.brandWord,children:`PROXY`}),(0,H.jsx)(`span`,{className:km.brandWord,children:`API`})", "...consoleLoginArtwork(branding.login_artwork,loginTitle)"},
		{"src:x,alt:`CPAMC`,className:km.splashLogo", "src:branding.login_logo||branding.logo||x,alt:``,className:km.splashLogo"},
		{"src:x,alt:`Logo`,className:km.logo", "src:branding.login_logo||branding.logo||x,alt:``,className:km.logo"},
		{"className:km.splashTitle,children:e(`splash.title`)", "className:km.splashTitle,children:loginTitle||e(`splash.title`)"},
		{"className:km.title,children:e(`title.login`)", "className:km.title,children:loginTitle||e(`title.login`)"},
		{"document.title=`CLI Proxy API Management Center`,document.documentElement", "document.documentElement"},
		{"var $9=document.querySelector(`link[rel=\"icon\"]`);if($9)$9.href=x,$9.type=`image/jpeg`;else{let e=document.createElement(`link`);e.rel=`icon`,e.type=`image/jpeg`,e.href=x,document.head.appendChild(e)}", ""},
		{"ariaLabel:l,confirmClose:u,children:d}){let{t:f}=V(),p=", "ariaLabel:l,confirmClose:u,children:d,fallbackFocus,returnFocus}){let{t:f}=V(),p="},
		{"b.current=null,e&&t()},_T))", "b.current=null,e&&t()},window.matchMedia(`(prefers-reduced-motion: reduce)`).matches?0:_T))"},
		{"e||h||(T.current?.focus(),T.current=null)},[h,e])", "if(e||h||!T.current)return;let trigger=returnFocus?.()||T.current;(trigger.isConnected&&!trigger.disabled?trigger:fallbackFocus?.())?.focus({preventScroll:!0});T.current=null},[h,e,fallbackFocus,returnFocus])"},
		{"(0,H.jsxs)(`div`,{className:`sidebar-brand`,title:`CLI Proxy API Management Center`,children:[(0,H.jsx)(`img`,{src:x,alt:`CPAMC logo`,className:`sidebar-brand-logo`}),re&&(0,H.jsxs)(`span`,{className:`sidebar-brand-text`,children:[(0,H.jsx)(`span`,{className:`sidebar-brand-title`,children:L}),(0,H.jsx)(`span`,{className:`sidebar-brand-subtitle`,children:e(`sidebar.subtitle`)})]})]})", "(0,H.jsx)(ConsoleSidebarBrand,{logo:x,title:L,subtitle:e(`sidebar.subtitle`),expanded:re})"},
		{"return e===`source`?`source`:`visual`}function dB", "return e===`visual`?`visual`:`source`}function dB"},
		{"(0,H.jsxs)(`div`,{className:E9.toolbar,\"data-reveal\":!0,children:[x===`visual`", "(0,H.jsxs)(PanelAdvancedSettings,{field:r,children:[(0,H.jsxs)(`div`,{className:E9.toolbar,\"data-reveal\":!0,children:[x===`visual`"},
		{"theme:c,editable:!A&&!O.loading}),(0,H.jsx)(c1,", "theme:c,editable:!A&&!O.loading})]}),(0,H.jsx)(c1,"},
	}
	patches = append(patches, codexOAuthPanelPatches...)
	for _, patch := range patches {
		marker := []byte(patch.marker)
		if bytes.Count(panel, marker) != 1 {
			return false
		}
		panel = bytes.Replace(panel, marker, []byte(patch.replacement), 1)
	}
	if bytes.Count(panel, []byte("</head>")) != 1 {
		return false
	}
	style := append([]byte("<style id=\"console-workflow-styles\">"), consolePanelCSS...)
	style = append(style, quickStartCSS...)
	style = append(style, apiReferenceCSS...)
	style = append(style, []byte("</style></head>")...)
	panel = bytes.Replace(panel, []byte("</head>"), style, 1)
	panel, ok := renderConsoleBrandingHead(panel, branding)
	if !ok {
		return false
	}
	c.Header("Cache-Control", "private, no-cache")
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Header("ETag", fmt.Sprintf("\"%x\"", sha256.Sum256(panel)))
	http.ServeContent(c.Writer, c.Request, "management.html", time.Time{}, bytes.NewReader(panel))
	return true
}

const defaultConsoleTitle = "CLI Proxy API Management Center"
const defaultConsoleIconType = "image/svg+xml"

func renderConsoleBrandingHead(panel []byte, branding config.ConsoleBranding) ([]byte, bool) {
	const iconPrefix = `<link rel="icon" type="` + defaultConsoleIconType + `" href="`
	beforeIcon, afterIconPrefix, found := bytes.Cut(panel, []byte(iconPrefix))
	if !found {
		return nil, false
	}
	defaultIcon, afterIcon, found := bytes.Cut(afterIconPrefix, []byte(`" />`))
	if !found {
		return nil, false
	}
	beforeTitle, afterTitle, found := bytes.Cut(afterIcon, []byte("<title>"+defaultConsoleTitle+"</title>"))
	if !found {
		return nil, false
	}
	data, err := json.Marshal(branding)
	if err != nil {
		return nil, false
	}
	title := branding.Title
	if title == "" {
		title = branding.LoginTitle
	}
	if title == "" {
		title = defaultConsoleTitle
	}
	icon := branding.Logo
	if icon == "" {
		icon = branding.LoginLogo
	}
	iconType := defaultConsoleIconType
	if icon == "" {
		icon = string(defaultIcon)
	} else {
		iconType, _, _ = strings.Cut(strings.TrimPrefix(icon, "data:"), ";")
	}
	iconElement := fmt.Sprintf(`<link id="console-favicon" rel="icon" type="%s" href="%s" data-default-href="%s" />`,
		html.EscapeString(iconType), html.EscapeString(icon), html.EscapeString(string(defaultIcon)))
	titleElement := "<title>" + html.EscapeString(title) + "</title>"
	return bytes.Join([][]byte{beforeIcon, []byte(iconElement), beforeTitle, []byte(titleElement),
		[]byte(`<script id="console-branding" type="application/json">`), data, []byte("</script>"), afterTitle}, nil), true
}
