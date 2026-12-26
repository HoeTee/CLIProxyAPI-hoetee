package api

import _ "embed"

//go:embed codex_oauth_panel.js
var codexOAuthPanelJS []byte

//go:embed oauth_onboarding_panel.js
var oauthOnboardingPanelJS []byte

var codexOAuthPanelPatches = []struct{ marker, replacement string }{
	{
		"w&&(0,H.jsx)(U,{variant:`secondary`,size:`sm`,onClick:()=>h(n),className:pA.iconButton,title:t(`auth_files.manual_refresh_button`),disabled:o||n.disabled||c[n.name]===!0||T,children:T?(0,H.jsx)(oO,{size:14}):(0,H.jsx)(Cs,{size:15})})",
		"n.reauthorize_supported?(0,H.jsx)(OAuthCredentialAction,{file:n,disabled:o||c[n.name]===!0||T,className:pA.iconButton}):w&&(0,H.jsx)(U,{variant:`secondary`,size:`sm`,onClick:()=>h(n),className:pA.iconButton,title:t(`auth_files.manual_refresh_button`),disabled:o||n.disabled||c[n.name]===!0||T,children:T?(0,H.jsx)(oO,{size:14}):(0,H.jsx)(Cs,{size:15})})",
	},
	{
		"h!==`idle`&&(b||n===`devin`)&&(0,H.jsxs)(`div`,{className:tA.quotaCardActions,children:[b,n===`devin`&&(0,H.jsxs)(U,{type:`button`,variant:`secondary`,size:`sm`,className:tA.quotaResetCreditButton,onClick:()=>void p(),disabled:!g||h===`loading`,loading:h===`loading`,title:i(`auth_files.quota_refresh_hint`),children:[h!==`loading`&&(0,H.jsx)(Cs,{size:14}),i(`auth_files.quota_refresh_single`)]})]})",
		"h!==`idle`&&(0,H.jsx)(AuthFileQuotaActions,{file:t,status:h,errorStatus:d?.errorStatus,enabled:g,resetButton:b,onRefresh:()=>void p(),t:i,styles:tA})",
	},
	{
		",[l,u]=(0,y.useState)({fileName:``,location:``,loading:!1}),d=(0,y.useRef)(vM(",
		",d=(0,y.useRef)(vM(",
	},
	{
		",f=(0,y.useRef)(null),p=(0,y.useCallback)(()=>{d.current.invalidateAll()},[])",
		",p=(0,y.useCallback)(()=>{d.current.invalidateAll()},[])",
	},
	{
		",D=()=>{f.current?.click()},O=t=>{let n=t.target.files?.[0];if(n){if(!n.name.endsWith(`.json`)){r(e(`vertex_import.file_required`),`warning`),t.target.value=``;return}u(e=>({...e,file:n,fileName:n.name,error:void 0,result:void 0})),t.target.value=``}},k=async()=>{if(!l.file){let t=e(`vertex_import.file_required`);u(e=>({...e,error:t})),r(t,`warning`);return}let t=l.location.trim();u(e=>({...e,loading:!0,error:void 0,result:void 0}));try{let n=await yb.importCredential(l.file,t||void 0),i={projectId:n.project_id,email:n.email,location:n.location,authFile:n[`auth-file`]??n.auth_file};u(e=>({...e,loading:!1,result:i})),aj(),r(e(`vertex_import.success`),`success`)}catch(t){let n=Ec(t);u(t=>({...t,loading:!1,error:n||e(`notification.upload_failed`)}));let i=n?`${e(`notification.upload_failed`)}: ${n}`:e(`notification.upload_failed`);r(i,`error`)}}",
		"",
	},
	{
		",(0,H.jsxs)(`section`,{className:bM.providerSection,children:[(0,H.jsx)(`h2`,{className:bM.sectionTitle,children:e(`auth_login.other_login_methods`)}),(0,H.jsx)(Vj,{title:(0,H.jsxs)(`span`,{className:bM.cardTitle,children:[(0,H.jsx)(`img`,{src:dS,alt:``,className:bM.cardTitleIcon}),e(`vertex_import.title`)]}),extra:(0,H.jsx)(U,{onClick:k,loading:l.loading,children:e(`vertex_import.import_button`)}),children:(0,H.jsxs)(`div`,{className:bM.cardContent,children:[(0,H.jsx)(`div`,{className:bM.cardHint,children:e(`vertex_import.description`)}),(0,H.jsx)(us,{label:e(`vertex_import.location_label`),hint:e(`vertex_import.location_hint`),value:l.location,onChange:e=>u(t=>({...t,location:e.target.value})),placeholder:e(`vertex_import.location_placeholder`)}),(0,H.jsxs)(`div`,{className:bM.formItem,children:[(0,H.jsx)(`label`,{className:bM.formItemLabel,children:e(`vertex_import.file_label`)}),(0,H.jsxs)(`div`,{className:bM.filePicker,children:[(0,H.jsx)(U,{variant:`secondary`,size:`sm`,onClick:D,children:e(`vertex_import.choose_file`)}),(0,H.jsx)(`div`,{className:`${bM.fileName} ${l.fileName?``:bM.fileNamePlaceholder}`.trim(),children:l.fileName||e(`vertex_import.file_placeholder`)})]}),(0,H.jsx)(`div`,{className:bM.cardHintSecondary,children:e(`vertex_import.file_hint`)}),(0,H.jsx)(`input`,{ref:f,type:`file`,accept:`.json,application/json`,style:{display:`none`},onChange:O})]}),l.error&&(0,H.jsx)(`div`,{className:`status-badge error`,children:l.error}),l.result&&(0,H.jsxs)(`div`,{className:bM.connectionBox,children:[(0,H.jsx)(`div`,{className:bM.connectionLabel,children:e(`vertex_import.result_title`)}),(0,H.jsxs)(`div`,{className:bM.keyValueList,children:[l.result.projectId&&(0,H.jsxs)(`div`,{className:bM.keyValueItem,children:[(0,H.jsx)(`span`,{className:bM.keyValueKey,children:e(`vertex_import.result_project`)}),(0,H.jsx)(`span`,{className:bM.keyValueValue,children:l.result.projectId})]}),l.result.email&&(0,H.jsxs)(`div`,{className:bM.keyValueItem,children:[(0,H.jsx)(`span`,{className:bM.keyValueKey,children:e(`vertex_import.result_email`)}),(0,H.jsx)(`span`,{className:bM.keyValueValue,children:l.result.email})]}),l.result.location&&(0,H.jsxs)(`div`,{className:bM.keyValueItem,children:[(0,H.jsx)(`span`,{className:bM.keyValueKey,children:e(`vertex_import.result_location`)}),(0,H.jsx)(`span`,{className:bM.keyValueValue,children:l.result.location})]}),l.result.authFile&&(0,H.jsxs)(`div`,{className:bM.keyValueItem,children:[(0,H.jsx)(`span`,{className:bM.keyValueKey,children:e(`vertex_import.result_file`)}),(0,H.jsx)(`span`,{className:bM.keyValueValue,children:l.result.authFile})]})]})]})]})})]})]})]})}",
		",(0,H.jsx)(PlanOAuthLogin,{key:plan?.id||`new`,file:plan,directory:oauthDirectory})]})]})}",
	},
	{
		"(0,H.jsxs)(`div`,{className:Nj.configGrid,ref:It,children:[(0,H.jsx)(jA,{disableControls:Ke,excludedError:Ee,excluded:Te,onRetry:Ae,onAdd:()=>Mt(),onEdit:Mt,onDelete:Me}),(0,H.jsx)(KA,{disableControls:Ke,viewMode:S,onViewModeChange:C,onRetry:je,onAdd:()=>Nt(),onEditProvider:Nt,onDeleteProvider:Ne,modelAliasError:Oe,modelAlias:De,allProviderModels:ke,onUpdate:Pe,onDeleteLink:Fe,onToggleFork:Ie,onRenameAlias:Le,onDeleteAlias:Re})]})",
		"null",
	},
	{
		"onOpenPrefixProxyEditor:He,onDelete:fe",
		"onOpenPrefixProxyEditor:(file,event)=>{if(!oauthEditor.show(file,event))He(file)},onDelete:fe",
	},
	{
		"function Bj(){let{t:e}=V()",
		"function Bj({oauthDirectory}){let oauthEditor=useOAuthCredentialEditor(oauthDirectory),protectedRows=oauthDirectory.files.filter(file=>file.protected);let{t:e}=V()",
	},
	{
		"onFilesMutated:(0,y.useCallback)(e=>rj(P,e),[P])}),we=Cee(F)",
		"onFilesMutated:(0,y.useCallback)(e=>{rj(P,e);window.dispatchEvent(new Event(`console-auth-directory-changed`))},[P])}),sync=useConsoleAuthFilesReload(B),invalidateOAuthFiles=useOAuthFileInvalidation(P),we=Cee(F)",
	},
	{
		"o(e?.files||[]),f(``)}catch(e){if(r!==M.current)return;",
		"o((e?.files||[]).filter(file=>!file.protected)),f(``)}catch(e){if(r!==M.current)return;",
	},
	{
		"onUpload:ue,onRefresh:()=>void ot()}),(0,H.jsx)(`input`,{ref:le,type:`file`",
		"onUpload:ue,onRefresh:()=>void Promise.all([ot(),oauthDirectory.refresh()])}),(0,H.jsx)(OAuthConnectLink,{}),(0,H.jsx)(OAuthProtectedConnections,{directory:oauthDirectory,onSettings:oauthEditor.show}),oauthEditor.editor&&(0,H.jsx)(OAuthProviderProfileForm,{...oauthEditor.editor,directory:oauthDirectory,close:oauthEditor.close},oauthEditor.editor.file.id),(0,H.jsx)(`input`,{ref:le,type:`file`",
	},
	{
		"totalCount:F.length,activeCount:Tt,problemCount:Et,loading:R",
		"totalCount:F.length+protectedRows.length,activeCount:Tt+protectedRows.filter(file=>!file.disabled).length,problemCount:Et+protectedRows.filter(file=>!file.disabled&&file.status!==`ready`).length,loading:R||oauthDirectory.pending&&!oauthDirectory.files.length",
	},
	{
		"(0,H.jsx)(nj,{files:F,statusBarCache:we}),(0,H.jsxs)(`section`,{className:Nj.workbench",
		"(0,H.jsx)(nj,{files:F,statusBarCache:we}),(F.length>0||protectedRows.length===0||R||re)&&(0,H.jsxs)(`section`,{className:Nj.workbench",
	},
	{
		"L.secondary&&(0,H.jsx)(`p`,{className:pA.fileName,title:L.fullName,children:L.secondary}),!r&&I",
		"L.secondary&&(0,H.jsx)(`p`,{className:pA.fileName,title:L.fullName,children:L.secondary}),(0,H.jsx)(AuthFileProviderLabel,{file:n}),!r&&I",
	},
	{
		"onClick:()=>g(n),className:pA.iconButton,title:t(`auth_files.prefix_proxy_button`)",
		"onClick:event=>g(n,event),className:pA.iconButton+` console-auth-gear`,...oauthGearAttributes(n,t(`auth_files.prefix_proxy_button`))",
	},
	{
		"function hA({fileName:e,value:t,disabled:n,onChange:r})",
		"function hA({fileName:e,value:t,disabled:n,onChange:r,modelToOption})",
	},
	{
		"Vy.getModelsForAuthFile(e).then(e=>{if(t)return;let n=new Map;",
		"Vy.getModelsForAuthFile(e).then(e=>{if(t)return;if(modelToOption)e=e.map(modelToOption);let n=new Map;",
	},
	{
		"className:yA.modelId,children:e.id}),e.display_name&&e.display_name!==e.id&&",
		"className:yA.modelId,children:e.id}),e.upstream_id&&e.upstream_id!==e.id&&(0,H.jsxs)(`span`,{className:yA.modelDisplayName,children:[consoleText(`providers.upstreamModelID`),` `,e.upstream_id]}),e.display_name&&e.display_name!==e.id&&e.display_name!==e.upstream_id&&",
	},
	{
		"if(t!==`devin`||!n||a[t]?.cancelling)return;",
		"if(!n||a[t]?.cancelling)return;",
	},
	{
		"r(e(`auth_login.devin_oauth_cancelled`),`success`)",
		"r(consoleText(`oauth.cancelled`),`success`)",
	},
	{
		"r(`${e(`auth_login.devin_oauth_cancel_error`)} ${a}`,`error`)",
		"r(`${consoleText(`oauth.cancelFailed`)} ${a}`,`error`)",
	},
	{
		"children:[e(`auth_login.devin_oauth_cancel_error`),` `,o.cancelError]",
		"children:[consoleText(`oauth.cancelFailed`),` `,o.cancelError]",
	},
	{
		"n.id===`devin`&&o.state&&(0,H.jsx)(U,{variant:`secondary`,size:`sm`,onClick:()=>C(n.id),loading:o.cancelling,children:e(`auth_login.devin_oauth_cancel`)})",
		"o.state&&(o.polling||n.id===`devin`)&&(0,H.jsx)(U,{variant:`secondary`,size:`sm`,onClick:()=>C(n.id),loading:o.cancelling,children:consoleText(`providers.cancel`)})",
	},
	{
		"if(!n?.isCurrent()||t===`devin`&&(a[t]?.cancelling||a[t]?.status!==`waiting`))return;",
		"if(!n?.isCurrent()||a[t]?.cancelling||a[t]?.status!==`waiting`)return;",
	},
	{
		"disabled:n.id===`devin`&&(o.cancelling||o.status!==`waiting`),value:o.callbackUrl",
		"disabled:o.cancelling||o.status!==`waiting`,value:o.callbackUrl",
	},
	{
		"disabled:n.id===`devin`&&(o.cancelling||o.status!==`waiting`),children:e(`auth_login.oauth_callback_button`)",
		"disabled:o.cancelling||o.status!==`waiting`,children:e(`auth_login.oauth_callback_button`)",
	},
	{
		"function RM(){let{t:e}=V(),",
		"function RM({directory:oauthDirectory,plan}){let{t:e}=V(),",
	},
	{
		"},b=e=>{d.current.get(e)?.invalidate(),o(t=>({...t,[e]:{}}))}",
		"},oauthReauth=useOAuthReauthorization(v,oauthDirectory,a,protocol=>w(protocol),d.current),b=e=>{d.current.get(e)?.invalidate(),o(t=>({...t,[e]:{}}))}",
	},
	{
		"w=async t=>{if(t===`devin`&&a[t]?.state)return;let n=d.current.begin(t);",
		"w=async t=>{if(a[t]?.polling||t===`devin`&&a[t]?.state)return;d.current.get(t)?.invalidate();v(t,{providerResult:void 0});if(!a[t]?.providerConfigOpen){v(t,{providerConfigOpen:!0,status:`idle`,error:void 0});return}let issue=!a[t]?.authID&&oauthProviderDraftIssue(a[t],oauthDirectory);if(issue){v(t,{status:`error`,error:issue,polling:!1});return}let n=d.current.begin(t);",
	},
	{
		"let i=await Wy.startAuth(t,n.signal);",
		"let i=await startOAuthProviderAuth(t,n.signal,a[t]);",
	},
	{
		"(x(e),r(_(e,`oauth_status_success`),`success`))",
		"(oauthOnboardingSucceeded(e,t,v,x,oauthDirectory)&&r(_(e,`oauth_status_success`),`success`))",
	},
	{
		"className:bM.cardContent,children:[(0,H.jsx)(`div`,{className:r?bM.featuredHint:bM.cardHint,children:g(n,`oauth_hint`)})",
		"className:bM.cardContent,children:[(0,H.jsx)(OAuthNewProviderFields,{provider:n,draft:o,change:v,busy:o.polling}),(0,H.jsx)(`div`,{className:r?bM.featuredHint:bM.cardHint,children:g(n,`oauth_hint`)})",
	},
	{
		"onClick:()=>t(`/auth-files`),children:e(`auth_login.view_auth_files`)",
		"onClick:()=>t(o.providerResult?.authID?`/auth-files?credential=${encodeURIComponent(o.providerResult.authID)}`:`/auth-files`),children:consoleText(o.status===`error`?`oauth.completeSetup`:`oauth.savedProviders`)",
	},
	{
		"o.status===`error`?`${g(n,`oauth_status_error`)} ${o.error||``}`:g(n,`oauth_status_waiting`)}),o.status===`success`&&(0,H.jsx)(`div`,{className:bM.successActions",
		"o.status===`error`?(o.providerResult?.authID?o.error:`${g(n,`oauth_status_error`)} ${o.error||``}`):g(n,`oauth_status_waiting`)}),(o.status===`success`||o.status===`error`&&o.providerResult?.authID)&&(0,H.jsx)(`div`,{className:bM.successActions",
	},

	{
		"let i=(a[t]?.callbackUrl||``).trim();if(!i){",
		"let i=(a[t]?.callbackUrl||``).trim();if(t===`codex`){let problem=codexOAuthCallbackProblem(i,a[t]?.state);if(problem){v(t,{callbackStatus:`error`,callbackError:consoleText(problem)});return}}if(!i){",
	},
	{
		"hint:e(n.id===`xai`?`auth_login.xai_callback_hint`:n.id===`devin`?`auth_login.devin_callback_hint`:`auth_login.oauth_callback_hint`)",
		"hint:n.id===`codex`?consoleText(`oauth.codexCallbackHint`):e(n.id===`xai`?`auth_login.xai_callback_hint`:n.id===`devin`?`auth_login.devin_callback_hint`:`auth_login.oauth_callback_hint`)",
	},
	{
		"let a=xM(i),o=Ec(i),s=a===404?e(`auth_login.oauth_callback_upgrade_hint`",
		"let a=xM(i),o=Ec(i),sessionMessage=codexOAuthSessionMessage(t,o),s=sessionMessage!==o?sessionMessage:a===404?e(`auth_login.oauth_callback_upgrade_hint`",
	},
	{
		"v(e,{status:`error`,error:t.error,polling:!1}),r(`${_(e,`oauth_status_error`)} ${t.error||``}`,`error`)",
		"r(oauthOnboardingFailed(e,t,v,oauthDirectory,_(e,`oauth_status_error`)),`error`)",
	},
	{
		"{className:`status-badge error`,children:[e(`auth_login.oauth_callback_status_error`)",
		"{className:`status-badge error`,role:n.id===`codex`?`alert`:void 0,children:[e(`auth_login.oauth_callback_status_error`)",
	},
}
