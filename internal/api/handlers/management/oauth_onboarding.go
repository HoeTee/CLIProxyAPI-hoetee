package management

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	codexauth "github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/misc"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/watcher/synthesizer"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

type oauthProviderDraft struct {
	Name, Prefix, AuthID, Reservation    string
	PrefixSet, PreserveName, ProfileEdit bool
	ExpiresAt                            time.Time
}

type oauthProviderResult struct {
	AuthID       string `json:"auth_id"`
	ProviderID   string `json:"provider_id,omitempty"`
	ProviderName string `json:"provider_name,omitempty"`
}

type oauthOnboardingInputError struct{ error }

type oauthOnboardingDraftKey struct{}
type oauthOnboardingStateKey struct{}

var oauthProviderReservations = struct {
	sync.Mutex
	drafts map[string]oauthProviderDraft
}{drafts: map[string]oauthProviderDraft{}}

// OAuthProviderOnboarding adds optional provider setup to existing login handlers.
func (h *Handler) OAuthProviderOnboarding(next gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, release, err := h.oauthOnboardingRequest(c)
		if err != nil {
			status := http.StatusConflict
			var inputError *oauthOnboardingInputError
			if errors.As(err, &inputError) {
				status = http.StatusBadRequest
			}
			c.JSON(status, gin.H{"error": err.Error()})
			return
		}
		defer release()
		c.Request = c.Request.WithContext(ctx)
		next(c)
	}
}

func (h *Handler) oauthOnboardingRequest(c *gin.Context) (context.Context, func(), error) {
	ctx := c.Request.Context()
	if _, exists := ctx.Value(oauthOnboardingDraftKey{}).(*oauthProviderDraft); exists {
		return ctx, func() {}, nil
	}
	name, present := c.GetQuery("provider_name")
	if !present && strings.TrimSpace(c.Query("auth_id")) == "" {
		return ctx, func() {}, nil
	}
	draft := &oauthProviderDraft{Name: strings.TrimSpace(name), AuthID: strings.TrimSpace(c.Query("auth_id")), ExpiresAt: time.Now().Add(oauthSessionTTL)}
	draft.Prefix, draft.PrefixSet = c.GetQuery("prefix")
	draft.Prefix = strings.TrimSpace(draft.Prefix)
	if draft.AuthID != "" {
		target := h.oauthTarget(draft.AuthID)
		if target == nil {
			return ctx, func() {}, errOAuthTargetMismatch
		}
		if route, ok := pluginAuthProviderFromPath(c.Request.URL.Path); ok {
			if supported, _ := h.oauthCapabilities(target); supported != route {
				return ctx, func() {}, errOAuthTargetMismatch
			}
		}
		if draft.Name == "" {
			draft.Name = h.targetProviderName(target)
			draft.PreserveName = true
		}
	}
	if err := config.ValidateProviderNamespaceRows([]config.ProviderNamespace{{ID: "draft", Name: draft.Name, Prefix: draft.Prefix}}); err != nil {
		return ctx, func() {}, &oauthOnboardingInputError{err}
	}
	if err := h.validateOAuthProviderDraft(*draft, nil); err != nil {
		return ctx, func() {}, err
	}
	reservation, err := misc.GenerateRandomState()
	if err != nil {
		return ctx, func() {}, errors.New("provider setup is unavailable")
	}
	draft.Reservation = reservation
	oauthProviderReservations.Lock()
	supersededStates, err := reserveOAuthProviderDraftLocked(*draft)
	oauthProviderReservations.Unlock()
	if err != nil {
		return ctx, func() {}, err
	}
	for _, oldState := range supersededStates {
		oauthSessions.Cancel(oldState)
	}
	ctx = context.WithValue(ctx, oauthOnboardingDraftKey{}, draft)
	return ctx, func() {
		oauthProviderReservations.Lock()
		defer oauthProviderReservations.Unlock()
		if _, attached := oauthProviderReservations.drafts[reservation]; attached {
			delete(oauthProviderReservations.drafts, reservation)
		}
	}, nil
}

func sameTargetedOAuthDraft(a, b oauthProviderDraft) bool {
	return a.AuthID != "" && b.AuthID != "" && strings.EqualFold(a.AuthID, b.AuthID)
}

func reserveOAuthProviderDraftLocked(draft oauthProviderDraft) ([]string, error) {
	now := time.Now()
	var superseded []string
	for id, existing := range oauthProviderReservations.drafts {
		if now.After(existing.ExpiresAt) {
			delete(oauthProviderReservations.drafts, id)
			continue
		}
		if id == draft.Reservation {
			continue
		}
		if sameTargetedOAuthDraft(existing, draft) {
			superseded = append(superseded, id)
			continue
		}
		if strings.EqualFold(existing.Name, draft.Name) {
			return nil, fmt.Errorf("provider name %q is reserved by another authorization", draft.Name)
		}
		if draft.Prefix != "" && existing.Prefix == draft.Prefix {
			return nil, fmt.Errorf("model prefix %q is reserved by provider %q", draft.Prefix, existing.Name)
		}
	}
	for _, id := range superseded {
		delete(oauthProviderReservations.drafts, id)
	}
	oauthProviderReservations.drafts[draft.Reservation] = draft
	return superseded, nil
}

func checkOAuthProviderReservations(draft oauthProviderDraft) error {
	now := time.Now()
	for id, existing := range oauthProviderReservations.drafts {
		if now.After(existing.ExpiresAt) {
			delete(oauthProviderReservations.drafts, id)
			continue
		}
		if id == draft.Reservation || sameTargetedOAuthDraft(existing, draft) {
			continue
		}
		if strings.EqualFold(existing.Name, draft.Name) {
			return fmt.Errorf("provider name %q is reserved by another authorization", draft.Name)
		}
		if draft.Prefix != "" && existing.Prefix == draft.Prefix {
			return fmt.Errorf("model prefix %q is reserved by provider %q", draft.Prefix, existing.Name)
		}
	}
	return nil
}

func (h *Handler) validateOAuthProviderDraft(draft oauthProviderDraft, replacement *coreauth.Auth) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cfg == nil {
		return errors.New("configuration unavailable")
	}
	if draft.AuthID != "" && replacement == nil {
		replacement = h.oauthTarget(draft.AuthID)
		if replacement == nil {
			return errOAuthTargetMismatch
		}
		candidate := replacement.Clone()
		if draft.PrefixSet {
			candidate.Prefix = draft.Prefix
		}
		if err := h.validateProviderNamespaces(h.cfg, candidate); err != nil {
			return err
		}
	}
	ownerID := ""
	if replacement != nil {
		ownerID = replacement.OAuthProviderID()
		if replacement.Provider == "codex" {
			if id, _, err := h.cfg.CodexPolicyForAccount(quotaSetupAccount(replacement)); err == nil {
				ownerID = id
			}
		}
	}
	for _, row := range h.providerNamespaceRows(h.cfg, nil) {
		if ownerID != "" && row.ID == ownerID || replacement != nil && row.ID == "oauth:"+replacement.ID {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(row.Name), draft.Name) {
			return fmt.Errorf("provider name %q is occupied by provider %q", draft.Name, row.Name)
		}
		if draft.Prefix != "" && row.Prefix == draft.Prefix {
			return fmt.Errorf("model prefix %q is occupied by provider %q", draft.Prefix, row.Name)
		}
	}
	return nil
}

func (h *Handler) registerOAuthSession(ctx context.Context, state, provider string) context.Context {
	RegisterOAuthSession(state, provider)
	return attachOAuthOnboardingSession(ctx, state)
}

func attachOAuthOnboardingSession(ctx context.Context, state string) context.Context {
	if draft, _ := ctx.Value(oauthOnboardingDraftKey{}).(*oauthProviderDraft); draft != nil {
		oauthProviderReservations.Lock()
		_, stillReserved := oauthProviderReservations.drafts[draft.Reservation]
		if stillReserved {
			delete(oauthProviderReservations.drafts, draft.Reservation)
			reserved := *draft
			reserved.Reservation = state
			oauthProviderReservations.drafts[state] = reserved
		}
		oauthProviderReservations.Unlock()
		if !stillReserved {
			oauthSessions.Cancel(state)
			return context.WithValue(ctx, oauthOnboardingStateKey{}, state)
		}
		oauthSessions.mu.Lock()
		session, exists := oauthSessions.sessions[state]
		if exists {
			copyDraft := *draft
			session.Onboarding = &copyDraft
			oauthSessions.sessions[state] = session
		}
		oauthSessions.mu.Unlock()
	}
	return context.WithValue(ctx, oauthOnboardingStateKey{}, state)
}

func oauthSessionContext(ctx context.Context, state string) context.Context {
	ctx = context.WithValue(ctx, oauthOnboardingStateKey{}, state)
	if session, ok := oauthSessions.Get(state); ok && session.Onboarding != nil {
		ctx = context.WithValue(ctx, oauthOnboardingDraftKey{}, session.Onboarding)
	}
	return ctx
}

func releaseOAuthProviderReservation(state string) {
	oauthProviderReservations.Lock()
	delete(oauthProviderReservations.drafts, state)
	oauthProviderReservations.Unlock()
}

func recordOAuthProviderResult(ctx context.Context, auth *coreauth.Auth) {
	state, _ := ctx.Value(oauthOnboardingStateKey{}).(string)
	if state == "" || auth == nil {
		return
	}
	result := oauthProviderResult{AuthID: auth.ID, ProviderID: auth.OAuthProviderID(), ProviderName: auth.OAuthProviderName()}
	oauthSessions.mu.Lock()
	defer oauthSessions.mu.Unlock()
	session, exists := oauthSessions.sessions[state]
	if !exists {
		return
	}
	for i, previous := range session.Results {
		if previous.AuthID == result.AuthID {
			session.Results[i] = result
			oauthSessions.sessions[state] = session
			return
		}
	}
	session.Results = append(session.Results, result)
	oauthSessions.sessions[state] = session
}

func oauthOnboardingStatusResponse(state, status, message string) gin.H {
	out := gin.H{"status": status}
	if message != "" {
		out["error"] = message
	}
	if session, exists := oauthSessions.Get(state); exists && len(session.Results) > 0 {
		first := session.Results[0]
		out["auth_id"], out["provider_id"], out["provider_name"] = first.AuthID, first.ProviderID, first.ProviderName
		if len(session.Results) > 1 {
			ids := make([]string, 0, len(session.Results))
			for _, result := range session.Results {
				ids = append(ids, result.AuthID)
			}
			out["auth_ids"] = ids
		}
		if status == "error" {
			out["provider_setup_required"] = true
		}
	}
	return out
}

var errOAuthTargetMismatch = errors.New("OAuth target missing or authorized account, workspace or member does not match the selected credential")

func (h *Handler) oauthTarget(id string) *coreauth.Auth {
	if h.authManager == nil {
		return nil
	}
	target, ok := h.authManager.GetByID(id)
	if !ok {
		sources, _ := h.oauthNamespaceAuths(nil)
		for _, source := range sources {
			if source.ID == id {
				target = source
				break
			}
		}
	}
	if target == nil || coreauth.IsProtectedPlanAuth(target) || target.AuthKind() == coreauth.AuthKindAPIKey || target.AuthSourceKind() == coreauth.AuthSourceConfig || isRuntimeOnlyAuth(target) {
		return nil
	}
	return target
}

func (h *Handler) targetProviderName(target *coreauth.Auth) string {
	h.preserveLegacyOAuthProviderIdentity(target)
	if name := target.OAuthProviderName(); name != "" {
		return name
	}
	return strings.TrimSuffix(filepath.Base(target.ID), ".json")
}

// Only read tokens obtained directly from the Kimi device exchange or the
// stored credential. Decoding the payload alone does not authenticate a token.
func kimiDeviceClaims(token string) map[string]any {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[2] == "" {
		return nil
	}
	header, err := base64.RawURLEncoding.DecodeString(parts[0])
	var info struct{ Alg string }
	if err != nil || json.Unmarshal(header, &info) != nil || info.Alg == "" || strings.EqualFold(info.Alg, "none") {
		return nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	var payload map[string]any
	if err != nil || json.Unmarshal(raw, &payload) != nil {
		return nil
	}
	return payload
}

func kimiAccountClaims(metadata map[string]any) map[string]string {
	token, _ := metadata["access_token"].(string)
	payload := kimiDeviceClaims(token)
	claims := make(map[string]string)
	identified := false
	for _, key := range []string{"account_id", "account_uuid", "user_id", "uid", "sub", "email", "member_id", "workspace_id", "organization_uuid", "iss"} {
		for _, source := range []map[string]any{metadata, payload} {
			if source[key] == nil {
				continue
			}
			value, ok := source[key].(string)
			if !ok {
				return nil
			}
			if strings.TrimSpace(value) == "" {
				continue
			}
			if existing := claims[key]; existing != "" && existing != value {
				return nil
			}
			claims[key] = value
			if key != "workspace_id" && key != "organization_uuid" && key != "iss" {
				identified = true
			}
		}
	}
	if !identified {
		return nil
	}
	return claims
}

func matchesOAuthTarget(target, record *coreauth.Auth) bool {
	protocol := oauthProtocol(target)
	if protocol == "" || protocol != oauthProtocol(record) {
		return false
	}
	if protocol == "codex" {
		before, errBefore := savedCodexOAuthIdentity(target)
		after, errAfter := savedCodexOAuthIdentity(record)
		return errBefore == nil && errAfter == nil && before == after
	}
	if protocol == "kimi" || protocol == "kimi-ai" {
		before, after := kimiAccountClaims(target.Metadata), kimiAccountClaims(record.Metadata)
		for key, value := range before {
			if after[key] != value {
				return false
			}
		}
		return len(before) > 0
	}
	// Check provider identities before any old metadata can fill in missing claims.
	matched := false
	for _, key := range []string{"account_id", "workspace_id", "member_id", "user_id", "account_uuid", "organization_uuid", "sub", "email"} {
		old, _ := target.Metadata[key].(string)
		if old == "" {
			continue
		}
		fresh, _ := record.Metadata[key].(string)
		if old != fresh && !(key == "email" && strings.EqualFold(old, fresh)) {
			return false
		}
		matched = true
	}
	return matched || record.ID == target.ID || record.FileName != "" && record.FileName == target.FileName
}

func oauthTargetMismatch(record *coreauth.Auth) error {
	if protocol := oauthProtocol(record); protocol == "kimi" || protocol == "kimi-ai" {
		return fmt.Errorf("%w. Kimi account identity could not be verified. Connect as a new credential instead", errOAuthTargetMismatch)
	}
	return errOAuthTargetMismatch
}

func (h *Handler) bindOAuthTarget(draft *oauthProviderDraft, record *coreauth.Auth) error {
	target := h.oauthTarget(draft.AuthID)
	if target == nil || !matchesOAuthTarget(target, record) {
		return oauthTargetMismatch(record)
	}
	path := authAttribute(target, coreauth.AttributePath)
	if coreauth.IsPluginVirtualAuth(target) {
		path = authAttribute(target, coreauth.AttributeVirtualSource)
		if path == "" || target.ID != filepath.Base(path) {
			return errOAuthTargetMismatch
		}
	}
	if path != "" {
		// A watcher may still hold a removed or replaced file. Use the source
		// profile rather than copying runtime-only plugin child metadata.
		data, err := os.ReadFile(path)
		var metadata map[string]any
		if err != nil || json.Unmarshal(data, &metadata) != nil || metadata == nil {
			return errOAuthTargetMismatch
		}
		target.Metadata = metadata
		if !matchesOAuthTarget(target, record) {
			return oauthTargetMismatch(record)
		}
		if prefix, ok := metadata["prefix"].(string); ok {
			target.Prefix = prefix
		}
		if disabled, ok := metadata["disabled"].(bool); ok {
			target.Disabled = disabled
		}
	}
	record.ID, record.FileName = target.ID, target.FileName
	delete(record.Attributes, coreauth.AttributePath)
	if path != "" {
		if record.Attributes == nil {
			record.Attributes = map[string]string{}
		}
		record.Attributes[coreauth.AttributePath] = path
	}
	if draft.PreserveName || draft.Name == "" {
		draft.Name = h.targetProviderName(target)
	}
	coreauth.MergeExistingAuthMetadata(record, target.Metadata)
	coreauth.RestoreOAuthSourceProfile(record, target.Metadata)
	record.Prefix, record.Disabled = target.Prefix, target.Disabled
	for _, key := range []string{"prefix", "priority", "disabled", "disable_cooling"} {
		if value, ok := target.Metadata[key]; ok {
			record.Metadata[key] = value
		}
	}
	if target.Prefix != "" {
		record.Metadata["prefix"] = target.Prefix
	}
	return nil
}

func (h *Handler) prepareOAuthProviderRecord(ctx context.Context, record *coreauth.Auth) error {
	draft, _ := ctx.Value(oauthOnboardingDraftKey{}).(*oauthProviderDraft)
	if draft == nil {
		return nil
	}
	if storage, ok := record.Storage.(*codexauth.CodexTokenStorage); ok && storage != nil {
		if record.Metadata == nil {
			record.Metadata = map[string]any{}
		}
		record.Metadata["id_token"], record.Metadata["account_id"] = storage.IDToken, storage.AccountID
	}
	if record.AuthSourceKind() == coreauth.AuthSourceConfig || record.AuthKind() == coreauth.AuthKindAPIKey || coreauth.IsProtectedPlanAuth(record) {
		if draft.AuthID != "" {
			return errOAuthTargetMismatch
		}
		return errors.New("provider setup requires an OAuth credential")
	}
	if draft.AuthID != "" && !draft.ProfileEdit {
		copyDraft := *draft
		draft = &copyDraft
		if err := h.bindOAuthTarget(draft, record); err != nil {
			return err
		}
	}
	if err := config.ValidateProviderNamespaceRows([]config.ProviderNamespace{{ID: "draft", Name: draft.Name, Prefix: draft.Prefix}}); err != nil {
		return &oauthOnboardingInputError{err}
	}
	reservedDraft := *draft
	if state, _ := ctx.Value(oauthOnboardingStateKey{}).(string); state != "" {
		reservedDraft.Reservation = state
	}
	oauthProviderReservations.Lock()
	errReservation := checkOAuthProviderReservations(reservedDraft)
	oauthProviderReservations.Unlock()
	if errReservation != nil {
		return errReservation
	}
	if record.Provider == "codex" && draft.AuthID == "" {
		if identity, err := savedCodexOAuthIdentity(record); err == nil && h.authManager != nil {
			for _, existing := range h.authManager.List() {
				if !ordinaryCodexOAuth(existing) {
					continue
				}
				if previous, errPrevious := savedCodexOAuthIdentity(existing); errPrevious == nil && previous == identity {
					record.ID, record.FileName = existing.ID, existing.FileName
					coreauth.MergeExistingAuthMetadata(record, existing.Metadata)
					coreauth.SetOAuthModelAliasesAttribute(record, coreauth.ExtractModelAliases(record.Metadata))
					break
				}
			}
		}
	}
	if err := h.validateOAuthProviderDraft(*draft, record); err != nil {
		return err
	}
	if record.Metadata == nil {
		record.Metadata = map[string]any{}
	}
	id := record.OAuthProviderID()
	if record.Provider == "codex" {
		h.mu.Lock()
		if existing, _, err := h.cfg.CodexPolicyForAccount(quotaSetupAccount(record)); err == nil {
			id = existing
		}
		h.mu.Unlock()
		if id == "" {
			sum := sha256.Sum256([]byte(quotaSetupAccount(record)))
			id = "codex-pool-" + hex.EncodeToString(sum[:8])
		}
	} else if id == "" {
		id = coreauth.NewOAuthProviderID(record.Provider, record.ID)
	}
	record.Metadata["provider_id"], record.Metadata["provider_name"] = id, draft.Name
	if oauthProviderCreatedOrder(record.Metadata["provider_created_order"]) == 0 {
		h.mu.Lock()
		order := h.cfg.NextProviderCreationOrder()
		if h.authManager != nil {
			for _, existing := range h.authManager.List() {
				if n := oauthProviderCreatedOrder(existing.Metadata["provider_created_order"]); n >= order {
					order = n + 1
				}
			}
		}
		if record.Provider == "codex" {
			if pool, _, err := h.cfg.CodexPolicyForAccount(quotaSetupAccount(record)); err == nil {
				if n := h.cfg.ProviderCreationOrder(pool); n > 0 {
					order = n
				}
			}
		}
		h.mu.Unlock()
		record.Metadata["provider_created_order"] = order
	}
	if draft.PrefixSet {
		record.Prefix = draft.Prefix
		record.Metadata["prefix"] = draft.Prefix
	}
	if setter, ok := record.Storage.(interface{ SetMetadata(map[string]any) }); ok {
		setter.SetMetadata(record.Metadata)
	}
	return nil
}

func (h *Handler) ensureOAuthProvider(ctx context.Context, auth *coreauth.Auth) error {
	h.clientChangeMu.Lock()
	defer h.clientChangeMu.Unlock()
	return h.ensureOAuthProviderUnderClientLock(ctx, auth)
}

func (h *Handler) ensureOAuthProviderUnderClientLock(ctx context.Context, auth *coreauth.Auth) error {
	if auth == nil || auth.OAuthProviderName() == "" {
		return nil
	}
	h.mu.Lock()
	if auth.Provider != "codex" {
		err := h.validateProviderNamespaces(h.cfg, auth)
		h.mu.Unlock()
		return err
	}
	previous := h.cfg
	if previous == nil || previous.Home.Enabled {
		h.mu.Unlock()
		return errors.New("local OAuth provider configuration unavailable")
	}
	next := previous.CloneForRuntime()
	account, name, id := quotaSetupAccount(auth), auth.OAuthProviderName(), auth.OAuthProviderID()
	root, _ := next.QuotaPolicy("codex")
	pools, err := next.CodexPools()
	if err != nil {
		h.mu.Unlock()
		return err
	}
	if root.AccountID == account {
		id = "codex"
		root.ProviderName = name
		err = quotaSetupSetPolicy(next, "codex-key-quota", root)
	} else {
		for existingID, pool := range pools {
			if pool.AccountID == account {
				id = existingID
				break
			}
		}
		pool, exists := pools[id]
		if !exists {
			if !namedCodexProvider(id) || next.AuthDir == "" {
				h.mu.Unlock()
				return errors.New("persistent OAuth provider identity unavailable")
			}
			pool.ProviderQuotaPolicy = config.ProviderQuotaPolicy{CreatedOrder: oauthProviderCreatedOrder(auth.Metadata["provider_created_order"]), AccountID: account, PoolID: id, BindingNamespace: id, LedgerPath: filepath.Join(next.AuthDir, "managed-quota", id+".ndjson"), Reservation: quotameter.Amount(quotameter.Scale)}
			pool.AccountProtection.StateTTLSeconds = 60
		}
		pool.Name = name
		pools[id] = pool
		err = next.SetCodexPools(pools)
	}
	if err == nil {
		err = next.ValidateClients()
	}
	if err == nil {
		err = h.validateProviderNamespaces(next, auth)
	}
	if err == nil {
		err = config.ValidateQuotaPolicyTransition(h.runtimeConfig, next)
	}
	if err == nil {
		err = config.SaveConfigPreserveComments(h.configFilePath, next)
	}
	if err != nil {
		h.mu.Unlock()
		return err
	}
	h.cfg = next
	snapshot := h.reloadSnapshotConfigLocked()
	h.mu.Unlock()
	h.reloadConfigAfterManagementSave(context.WithoutCancel(ctx), snapshot)
	return nil
}

func oauthProviderSaveError(ctx context.Context, err error) string {
	if errors.Is(err, errOAuthTargetMismatch) {
		return err.Error()
	}
	state, _ := ctx.Value(oauthOnboardingStateKey{}).(string)
	if session, ok := oauthSessions.Get(state); ok && len(session.Results) > 0 {
		return "Credentials saved; provider setup requires attention: " + err.Error()
	}
	return "Failed to save authentication tokens"
}

// recoverOAuthProviderProfile retains new tokens while restoring an active profile.
func (h *Handler) recoverOAuthProviderProfile(ctx context.Context, store coreauth.Store, record, previous *coreauth.Auth) error {
	if record == nil || store == nil {
		return errors.New("credential recovery requires a persistent token store")
	}
	if record.Metadata == nil {
		record.Metadata = map[string]any{}
	}
	restore := previous != nil && !previous.OAuthProviderSetupPending()
	if restore {
		for _, key := range []string{"provider_id", "provider_name", "provider_created_order", "prefix", "provider_setup_pending", "model_aliases", "model-aliases", "selected_models", "selected-models", "excluded_models", "excluded-models"} {
			delete(record.Metadata, key)
			if value, exists := previous.Metadata[key]; exists {
				record.Metadata[key] = value
			}
		}
		record.Prefix, record.Disabled = previous.Prefix, previous.Disabled
		coreauth.SetOAuthModelAliasesAttribute(record, coreauth.ExtractModelAliases(record.Metadata))
		syncAuthFileSelectedModelsAttribute(record)
		synthesizer.ApplyAuthExcludedModelsMeta(record, h.cfg, authFileModelExclusions(record.Metadata), "oauth")
	} else {
		record.Metadata["provider_setup_pending"] = true
	}
	if _, err := store.Save(ctx, record); err != nil {
		return fmt.Errorf("retain authenticated credential: %w", err)
	}
	if restore {
		if err := h.ensureOAuthProviderUnderClientLock(ctx, record); err != nil {
			return fmt.Errorf("restore existing provider configuration: %w", err)
		}
	}
	if h.authManager != nil {
		if _, err := h.authManager.Update(coreauth.WithSkipPersist(ctx), record); err != nil {
			return fmt.Errorf("restore credential runtime: %w", err)
		}
	}
	if h.postAuthPersistHook != nil {
		if err := h.postAuthPersistHook(ctx, record); err != nil {
			return fmt.Errorf("restore provider runtime: %w", err)
		}
	}
	recordOAuthProviderResult(ctx, record)
	return nil
}

func (h *Handler) preserveLegacyOAuthProviderIdentity(auth *coreauth.Auth) {
	if auth == nil || auth.Provider != "codex" || auth.OAuthProviderID() != "" || auth.OAuthProviderSetupPending() {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	id, policy, err := h.cfg.CodexPolicyForAccount(quotaSetupAccount(auth))
	if err != nil {
		return
	}
	name := policy.ProviderName
	if id != "codex" {
		pools, _ := h.cfg.CodexPools()
		name = pools[id].Name
	}
	if name == "" {
		name = "Codex"
	}
	if auth.Metadata == nil {
		auth.Metadata = map[string]any{}
	}
	auth.Metadata["provider_id"], auth.Metadata["provider_name"] = id, name
}

func (h *Handler) publishOAuthOnboardingSource(ctx context.Context, path string, source *coreauth.Auth, children []*coreauth.Auth) error {
	var previous *coreauth.Auth
	for _, auth := range h.authManager.List() {
		if coreauth.IsPluginVirtualAuth(auth) && sameAuthFilePath(authAttribute(auth, coreauth.AttributeVirtualSource), path) {
			previous = auth
			break
		}
	}
	if source.Attributes == nil {
		source.Attributes = map[string]string{}
	}
	source.Attributes[coreauth.AttributeVirtualSource] = path
	if source.OAuthProviderName() != "" && source.OAuthProviderSetupPending() {
		delete(source.Metadata, "provider_setup_pending")
		if err := writeOAuthSourceProfile(path, source.Metadata); err != nil {
			return fmt.Errorf("activate OAuth source profile: %w", err)
		}
	}
	for i, child := range children {
		if !coreauth.IsPluginVirtualAuth(child) {
			return errors.New("saved OAuth source has ambiguous credential identities; configure it in OAuth settings")
		}
		children[i] = h.pluginChildWithSourceProfile(child, source.Metadata)
	}
	err := h.ensureOAuthProviderUnderClientLock(ctx, source)
	if err == nil {
		err = h.publishOAuthPluginChildren(ctx, children)
	}
	if err == nil {
		return nil
	}
	profile := cloneOAuthSessionMetadata(source.Metadata)
	if previous != nil && !previous.OAuthProviderSetupPending() {
		profile = previous.Metadata
	} else {
		profile["provider_setup_pending"] = true
	}
	for _, key := range oauthSourceProfileFields {
		delete(source.Metadata, key)
		if value, exists := profile[key]; exists {
			source.Metadata[key] = value
		}
	}
	if errRestore := writeOAuthSourceProfile(path, source.Metadata); errRestore != nil {
		err = errors.Join(err, errRestore)
	}
	for i, child := range children {
		children[i] = h.pluginChildWithSourceProfile(child, source.Metadata)
	}
	if errRestore := h.publishOAuthPluginChildren(context.WithoutCancel(ctx), children); errRestore != nil {
		err = errors.Join(err, errRestore)
	}
	recordOAuthProviderResult(ctx, source)
	return fmt.Errorf("credentials saved; provider setup required: %w", err)
}

func oauthProviderCreatedOrder(value any) uint64 {
	switch n := value.(type) {
	case uint64:
		return n
	case int:
		if n > 0 {
			return uint64(n)
		}
	case float64:
		if n > 0 && n == float64(uint64(n)) {
			return uint64(n)
		}
	}
	return 0
}
