package api

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"fmt"
	"os"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/managementasset"
)

//go:embed client_quota_panel.js
var clientQuotaPanelJS []byte

//go:embed console_panel.css
var consolePanelCSS []byte

//go:embed usage_history_panel.js
var usageHistoryPanelJS []byte

//go:embed client_management_panel.js
var clientManagementPanelJS []byte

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

func serveClientQuotaPanel(c *gin.Context, path string) bool {
	panel, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	// shortcut: The quota adapter targets the pinned CPAMC v1.24.2 bundle; update the adapter before upgrading the panel.
	if fmt.Sprintf("%x", sha256.Sum256(panel)) != managementasset.PinnedManagementSHA256 {
		return false
	}
	patches := []struct{ marker, replacement string }{
		{"let{patch:t,errors:n}=WN(_,h.configFields,e);", "let{patch:t,errors:n}=WN(_,h.configFields,e);t=panelPluginConfigPatch(h.id,t);"},
		{"h.configFields.map(e=>re(e))", "h.configFields.map(e=>panelQuotaFieldReadOnly(h,e)?(0,H.jsx)(PanelReadOnlyQuotaField,{plugin:h,field:e,value:_.values[e.name]},e.name):re(e))"},
		{"{path:`/plugin-store`,element:(0,H.jsx)(AP,{})}", "{path:`/plugin-store`,element:(0,H.jsx)(ti,{to:`/plugins?view=directory`,replace:!0})}"},
		{"{path:`/plugins`,element:(0,H.jsx)(tP,{})}", "{path:`/plugins`,element:(0,H.jsx)(PanelExtensionsPage,{})}"},
		{"{id:`observe`,labelKey:`nav_groups.observe`,items:[{path:`/quota`,labelKey:`nav.quota_management`,metaKey:`nav_meta.quota_management`,icon:K9.quota},{path:`/logs`,labelKey:`nav.logs`,metaKey:`nav_meta.logs`,icon:K9.logs}]},{id:`control`,labelKey:`nav_groups.control`,items:[{path:`/config`,labelKey:`nav.config_management`,metaKey:`nav_meta.config_management`,icon:K9.config},...o?[{path:`/plugins`,labelKey:`nav.plugins`,metaKey:`nav_meta.plugins`,icon:K9.plugins},{path:`/plugin-store`,labelKey:`nav.plugin_store`,metaKey:`nav_meta.plugin_store`,icon:K9.pluginStore}]:[],{path:`/system`,labelKey:`nav.system_info`,metaKey:`nav_meta.system_info`,icon:K9.system}]}", "{id:`observe`,labelKey:`console:nav.usageGroup`,items:[{path:`/usage-history`,labelKey:`console:nav.usageHistory`,icon:K9.quota},{path:`/quota`,labelKey:`console:nav.quota`,metaKey:`nav_meta.quota_management`,icon:K9.quota}]},{id:`identity`,labelKey:`console:nav.identityGroup`,items:[{path:`/clients`,labelKey:`console:nav.users`,icon:K9.authFiles}]},{id:`control`,labelKey:`console:nav.settingsGroup`,items:[{path:`/config`,labelKey:`nav.config_management`,metaKey:`nav_meta.config_management`,icon:K9.config},{path:`/logs`,labelKey:`nav.logs`,metaKey:`nav_meta.logs`,icon:K9.logs},...o?[{path:`/plugins`,labelKey:`console:nav.extensions`,metaKey:`nav_meta.plugins`,icon:K9.plugins}]:[],{path:`/system`,labelKey:`nav.system_info`,metaKey:`nav_meta.system_info`,icon:K9.system}]}"},
		{"</head>", "<style data-tenant-management>" + string(managementControlsCSS) + "</style></head>"},
		{"{id:s,type:c,message:l,duration:u=Gc,isExiting:d}=e,f=Im[c];", "{id:s,type:c,message:hostMessage,duration:u=Gc,isExiting:d}=e,l=e.consoleMessage?consoleText(e.consoleMessage.key,e.consoleMessage.params):hostMessage,f=Im[c];"},
		{"function Dee(){", string(managementControlsJS) + "\n" + string(consoleI18nJS) + "\n" + string(consoleFeedbackJS) + "\n" + string(quotaLocaleJS) + "\n" + string(quotaBulkPanelJS) + "\n" + string(quickStartPanelJS) + "\n" + string(clientQuotaPanelJS) + "\n" + string(tenantManagementPanelJS) + "\n" + string(usageHistoryPanelJS) + "\n" + string(clientManagementPanelJS) + "\n" + string(extensionsPanelJS) + "\nfunction Dee(){"},
		{"className:JA.tabIconWrap,style:KD(e)?", "className:JA.tabIconWrap,\"aria-hidden\":!0,style:KD(e)?"},
		{"WM(t,x,S,!!s,b)&&de(z))}},[b,s,S,a,de,z,x])", "WM(t,x,S,!!s,b)&&de(F.filter(entry=>!entry.file.disabled)))}},[b,s,S,a,de,F,x])"},
		{"s(`quota_management.refresh_all_credentials`)]})", "consoleText(`quota.refreshAll`)]})"},
		{"l(`auth_files.quota_refresh_single`)]})", "(t.type===`codex`?consoleText(`quota.refreshOne`):l(`auth_files.quota_refresh_single`))]})"},
		{"function vD({fixedBrand:e}={}){", "function vD({fixedBrand:e}={}){let providerOverview=usePanelRead(panelOverviewPath,Om(state=>state.connectionStatus)===`connected`),codexOAuth=e?[]:codexOAuthCredentials(providerOverview);"},
		{"function CS({groups:e,activeBrand:t,onSelect:n}){", "function CS({groups:e,activeBrand:t,onSelect:n,codexOAuth=[]}){"},
		{"let i=e.id===t,a=e.resources.length,o=e.resources.filter(e=>!e.disabled).length,s=yS[e.id]", "let i=e.id===t,a=e.resources.length+(e.id===`codex`?codexOAuth.length:0),o=e.resources.filter(e=>!e.disabled).length+(e.id===`codex`?codexOAuth.filter(item=>!item.disabled).length:0),s=yS[e.id]"},
		{"totalActive:F,totalResources:P,providerFamilies:I,updatedAtLabel:R", "totalActive:F+codexOAuth.filter(item=>!item.disabled).length,totalResources:P+codexOAuth.length,providerFamilies:I+Number(codexOAuth.length>0&&!S.some(group=>group.id===`codex`&&group.resources.length)),updatedAtLabel:R"},
		{"groups:S,activeBrand:k.id,onSelect:e=>", "groups:S,activeBrand:k.id,codexOAuth,onSelect:e=>"},
		{"function Mw({group:e,filter:t,onFilterChange:n,filteredResources:r,selectedId:i,disableMutations:a,usageByProvider:o,toolbarControls:s,onView:c,onEdit:l,onDelete:u,onToggleDisabled:d,onCreate:f})", "function Mw({group:e,filter:t,onFilterChange:n,filteredResources:r,selectedId:i,disableMutations:a,usageByProvider:o,toolbarControls:s,onView:c,onEdit:l,onDelete:u,onToggleDisabled:d,onCreate:f,codexOAuth=[]})"},
		{"S=p(v?`providersPage.sponsor.emptyRegisterHint`:`providersPage.table.empty`),C=[jw.logo", "S=e.id===`codex`&&!_?consoleText(`providers.codexEmpty`):p(v?`providersPage.sponsor.emptyRegisterHint`:`providersPage.table.empty`),C=[jw.logo"},
		{"className:jw.panel,children:[(0,H.jsxs)(`div`,{className:jw.header", "className:jw.panel,children:[e.id===`codex`&&(0,H.jsx)(CodexOAuthList,{credentials:codexOAuth}),(0,H.jsxs)(`div`,{className:jw.header"},
		{"(0,H.jsx)(Mw,{group:k,filter:E,onFilterChange:", "(0,H.jsx)(Mw,{group:k,codexOAuth,filter:E,onFilterChange:"},
		{"await Promise.allSettled([c.refetch(),h().catch(()=>void 0)])},[h,c])", "await Promise.allSettled([c.refetch(),h().catch(()=>void 0),providerOverview.refresh()])},[h,c,providerOverview.refresh])"},
		{"onNew:z}),re,(0,H.jsxs)(`div`,{className:`${pD.layout}", "onNew:z}),re,!e&&(0,H.jsx)(ProviderInventory,{overview:providerOverview}),!e&&(0,H.jsx)(`h3`,{children:consoleText(`providers.upstreamKey`)}),(0,H.jsxs)(`div`,{className:`${pD.layout}"},
		{"function Lb(){let e=Om(e=>e.connectionStatus)", "function Lb(){let providerOverview=usePanelRead(panelOverviewPath,Om(e=>e.connectionStatus)===`connected`);let e=Om(e=>e.connectionStatus)"},
		{"h=(0,y.useCallback)(async()=>{if(!(!c||!t))try{let e=await l();await s(t,e[0])}catch{}},[c,t,l,s])", "h=providerOverview.refresh"},
		{"managementKeys:n?n.apiKeys?.length??0:null,providerKeys:_?Object.values(_).reduce((e,t)=>e+t,0):null,credentials:f?f.length:null,models:a||o?null:i.length}),[n,_,f,i.length,a,o])", "managementKeys:providerOverview.data?providerOverview.data.clients.length+providerOverview.data.legacy_api_key_count:null,providerKeys:_?Object.values(_).reduce((e,t)=>e+t,0):null,credentials:f?f.length:null,models:providerOverview.data?.model_count??null}),[_,f,providerOverview.data])"},
		{"label:e(`dashboard.runtime_management_keys`),value:s.managementKeys", "label:consoleText(`dashboard.clientKeys`),value:s.managementKeys"},
		{"(0,H.jsxs)(`section`,{className:K.section,ref:m,children:", "(0,H.jsx)(ProviderUsageOverview,{}),(0,H.jsxs)(`section`,{className:K.section,ref:m,children:"},
		{"{path:`/quota`,element:(0,H.jsx)(Dee,{})}", "{path:`/quota`,element:(0,H.jsx)(PanelManagedQuotaPage,{})},{path:`/usage-history`,element:(0,H.jsx)(PanelHistoryPage,{})},{path:`/clients`,element:(0,H.jsx)(PanelClientsPage,{})}"},
		{"{path:`/quick-start`,element:(0,H.jsx)(vD,{fixedBrand:`apikeyFun`})}", "{path:`/quick-start`,element:(0,H.jsx)(PanelQuickStart,{})}"},
		{"{path:`/auth-files`,element:(0,H.jsx)(Bj,{})}", "{path:`/auth-files`,element:(0,H.jsx)(PanelAuthPage,{})}"},
		{"(0,H.jsxs)(`div`,{className:E9.toolbar,\"data-reveal\":!0,children:[x===`visual`", "(0,H.jsxs)(PanelAdvancedSettings,{field:r,children:[(0,H.jsxs)(`div`,{className:E9.toolbar,\"data-reveal\":!0,children:[x===`visual`"},
		{"theme:c,editable:!A&&!O.loading}),(0,H.jsx)(c1,", "theme:c,editable:!A&&!O.loading})]}),(0,H.jsx)(c1,"},
	}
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
	style = append(style, []byte("</style></head>")...)
	panel = bytes.Replace(panel, []byte("</head>"), style, 1)
	c.Header("Cache-Control", "no-store")
	c.Data(200, "text/html; charset=utf-8", panel)
	return true
}
