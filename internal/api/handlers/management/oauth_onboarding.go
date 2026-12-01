package management

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	codexauth "github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/misc"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

type oauthProviderDraft struct {
	Name, Prefix, AuthID, Reservation string
	PrefixSet                         bool
	ExpiresAt                         time.Time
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
	if !present {
		return ctx, func() {}, nil
	}
	draft := &oauthProviderDraft{Name: strings.TrimSpace(name), AuthID: strings.TrimSpace(c.Query("auth_id")), ExpiresAt: time.Now().Add(oauthSessionTTL)}
	draft.Prefix, draft.PrefixSet = c.GetQuery("prefix")
	draft.Prefix = strings.TrimSpace(draft.Prefix)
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
	defer oauthProviderReservations.Unlock()
	if err := checkOAuthProviderReservations(*draft); err != nil {
		return ctx, func() {}, err
	}
	oauthProviderReservations.drafts[reservation] = *draft
	ctx = context.WithValue(ctx, oauthOnboardingDraftKey{}, draft)
	return ctx, func() {
		oauthProviderReservations.Lock()
		defer oauthProviderReservations.Unlock()
		if _, attached := oauthProviderReservations.drafts[reservation]; attached {
			delete(oauthProviderReservations.drafts, reservation)
		}
	}, nil
}

func checkOAuthProviderReservations(draft oauthProviderDraft) error {
	for id, existing := range oauthProviderReservations.drafts {
		if time.Now().After(existing.ExpiresAt) {
			delete(oauthProviderReservations.drafts, id)
			continue
		}
		if id == draft.Reservation {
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
		if h.authManager == nil {
			return errors.New("OAuth connection unavailable")
		}
		var exists bool
		replacement, exists = h.authManager.GetByID(draft.AuthID)
		if !exists {
			grouped, _ := h.oauthNamespaceAuths(nil)
			for _, source := range grouped {
				if source.ID == draft.AuthID {
					replacement, exists = source, true
					break
				}
			}
		}
		if !exists || coreauth.IsProtectedPlanAuth(replacement) || replacement.AuthKind() == coreauth.AuthKindAPIKey || replacement.AuthSourceKind() == coreauth.AuthSourceConfig {
			return errors.New("select an existing OAuth credential for reauthorization")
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
		oauthSessions.mu.Lock()
		session, exists := oauthSessions.sessions[state]
		if exists {
			copyDraft := *draft
			session.Onboarding = &copyDraft
			oauthSessions.sessions[state] = session
		}
		oauthSessions.mu.Unlock()
		oauthProviderReservations.Lock()
		delete(oauthProviderReservations.drafts, draft.Reservation)
		oauthProviderReservations.drafts[state] = oauthProviderDraft{Name: draft.Name, Prefix: draft.Prefix, AuthID: draft.AuthID, Reservation: state, PrefixSet: draft.PrefixSet, ExpiresAt: draft.ExpiresAt}
		oauthProviderReservations.Unlock()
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

func (h *Handler) prepareOAuthProviderRecord(ctx context.Context, record *coreauth.Auth) error {
	draft, _ := ctx.Value(oauthOnboardingDraftKey{}).(*oauthProviderDraft)
	if draft == nil {
		return nil
	}
	if record.AuthSourceKind() == coreauth.AuthSourceConfig || record.AuthKind() == coreauth.AuthKindAPIKey || coreauth.IsProtectedPlanAuth(record) {
		return errors.New("provider setup requires an OAuth credential")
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
	if record.Provider == "codex" {
		if storage, ok := record.Storage.(*codexauth.CodexTokenStorage); ok {
			if record.Metadata == nil {
				record.Metadata = map[string]any{}
			}
			record.Metadata["id_token"], record.Metadata["account_id"] = storage.IDToken, storage.AccountID
		}
		if identity, err := savedCodexOAuthIdentity(record); err == nil && h.authManager != nil {
			for _, existing := range h.authManager.List() {
				if !ordinaryCodexOAuth(existing) {
					continue
				}
				if previous, errPrevious := savedCodexOAuthIdentity(existing); errPrevious == nil && previous == identity {
					if draft.AuthID != "" && draft.AuthID != existing.ID {
						return errors.New("the authorized account does not match the selected credential")
					}
					record.ID, record.FileName = existing.ID, existing.FileName
					coreauth.MergeExistingAuthMetadata(record, existing.Metadata)
					break
				}
			}
		}
	}
	if draft.AuthID != "" && draft.AuthID != record.ID && draft.AuthID != record.FileName {
		return errors.New("the authorized account does not match the selected credential")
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
			pool.AccountProtection.StopUsedPercent, pool.AccountProtection.StateTTLSeconds = 90, 60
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
		for _, key := range []string{"provider_id", "provider_name", "provider_created_order", "prefix", "provider_setup_pending"} {
			delete(record.Metadata, key)
			if value, exists := previous.Metadata[key]; exists {
				record.Metadata[key] = value
			}
		}
		record.Prefix, record.Disabled = previous.Prefix, previous.Disabled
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
