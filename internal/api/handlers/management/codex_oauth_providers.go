package management

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	codexauth "github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

type codexOAuthProvider struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	ConnectionID string `json:"connection_id"`
	Kind         string `json:"kind"`
}

func ordinaryCodexOAuth(auth *coreauth.Auth) bool {
	if auth == nil || auth.Provider != "codex" || auth.Attributes["connection_type"] == codexauth.PlanConnectionType {
		return false
	}
	if _, protected := auth.Runtime.(*codexauth.PlanSession); protected {
		return false
	}
	kind, _ := auth.AccountInfo()
	return kind == "oauth"
}

func namedCodexProvider(id string) bool { return strings.HasPrefix(id, "codex-pool-") }
func quotaProtocolProvider(id string) string {
	if namedCodexProvider(id) {
		return "codex"
	}
	return id
}
func quotaScopedConfig(cfg *config.Config, id string) (*config.Config, error) {
	if namedCodexProvider(id) {
		return cfg.ProjectCodexPool(id)
	}
	if cfg.IsCompatibilityPool(id) {
		return cfg.ProjectCompatibilityPool(id)
	}
	return cfg, nil
}

func codexOAuthProviderRows(cfg *config.Config) ([]codexOAuthProvider, error) {
	rows := []codexOAuthProvider{}
	root, _ := cfg.QuotaPolicy("codex")
	if root.AccountID != "" {
		name := root.ProviderName
		if name == "" {
			name = "Codex"
		}
		rows = append(rows, codexOAuthProvider{ID: "codex", Name: name, ConnectionID: root.AccountID, Kind: "codex"})
	}
	pools, err := cfg.CodexPools()
	if err != nil {
		return nil, err
	}
	for id, pool := range pools {
		rows = append(rows, codexOAuthProvider{ID: id, Name: pool.Name, ConnectionID: pool.AccountID, Kind: "codex"})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Name != rows[j].Name {
			return rows[i].Name < rows[j].Name
		}
		return rows[i].ID < rows[j].ID
	})
	return rows, nil
}

// GetCodexOAuthProviders lists named quota scopes without exposing OAuth material.
func (h *Handler) GetCodexOAuthProviders(c *gin.Context) {
	h.mu.Lock()
	if h.cfg == nil {
		h.mu.Unlock()
		quotaFailure(c, 503, "quota.runtime_unavailable", "configuration unavailable")
		return
	}
	cfg := h.cfg.CloneForRuntime()
	manager := h.authManager
	h.mu.Unlock()
	rows, err := codexOAuthProviderRows(cfg)
	if err != nil {
		quotaFailure(c, 503, "quota.invalid_policy", err.Error())
		return
	}
	c.Header("Cache-Control", "no-store")
	connections := []quotaSetupConnection{}
	if manager != nil {
		for _, row := range quotaSetupConnections(cfg, manager, "codex") {
			auth, exists := manager.GetByID(row.ID)
			if exists && ordinaryCodexOAuth(auth) {
				connections = append(connections, row)
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"providers": rows, "connections": connections, "revision": quotaConfigRevision(cfg)})
}

func validCodexProviderName(cfg *config.Config, id, name string) error {
	if name == "" || utf8.RuneCountInString(name) > 80 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return errors.New("provider name must contain 1 to 80 characters without control characters")
	}
	rows, err := codexOAuthProviderRows(cfg)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.ID != id && strings.EqualFold(row.Name, name) {
			return errors.New("provider name is occupied by provider " + row.Name)
		}
	}
	for _, entry := range cfg.OpenAICompatibility {
		if strings.TrimSpace(entry.BaseURL) != "" && strings.EqualFold(strings.TrimSpace(entry.Name), name) {
			return errors.New("provider name is occupied by provider " + entry.Name)
		}
	}
	return nil
}

type codexOAuthProviderChange struct {
	ExpectedRevision string `json:"expected_revision"`
	ConnectionID     string `json:"connection_id,omitempty"`
	Name             string `json:"name"`
}

func decodeCodexOAuthProviderChange(c *gin.Context) (codexOAuthProviderChange, bool) {
	var body codexOAuthProviderChange
	d := json.NewDecoder(c.Request.Body)
	d.DisallowUnknownFields()
	if d.Decode(&body) != nil || d.Decode(&struct{}{}) != io.EOF || strings.TrimSpace(body.ExpectedRevision) == "" {
		quotaFailure(c, 400, "quota.invalid_request", "provide expected_revision and a provider name")
		return body, false
	}
	body.Name = strings.TrimSpace(body.Name)
	return body, true
}

// PostCodexOAuthProvider gives one saved OAuth credential a stable quota scope.
func (h *Handler) PostCodexOAuthProvider(c *gin.Context) { h.changeCodexOAuthProvider(c, false) }

// PatchCodexOAuthProvider renames a quota scope without changing its financial identity.
func (h *Handler) PatchCodexOAuthProvider(c *gin.Context) { h.changeCodexOAuthProvider(c, true) }

func (h *Handler) changeCodexOAuthProvider(c *gin.Context, rename bool) {
	body, ok := decodeCodexOAuthProviderChange(c)
	if !ok {
		return
	}
	if !rename && strings.TrimSpace(body.ConnectionID) == "" {
		quotaFailure(c, 400, "quota.invalid_request", "select a saved Codex OAuth connection")
		return
	}
	if rename && body.ConnectionID != "" {
		quotaFailure(c, 400, "quota.invalid_request", "renaming cannot change the upstream connection")
		return
	}
	h.clientChangeMu.Lock()
	defer h.clientChangeMu.Unlock()
	h.mu.Lock()
	previous := h.cfg
	if previous == nil || h.authManager == nil {
		h.mu.Unlock()
		quotaFailure(c, 503, "quota.connection_unavailable", "upstream connections unavailable")
		return
	}
	if previous.Home.Enabled {
		h.mu.Unlock()
		quotaFailure(c, 409, "quota.home_managed", "configuration is managed by Home")
		return
	}
	if quotaConfigRevision(previous) != body.ExpectedRevision {
		h.mu.Unlock()
		quotaFailure(c, 409, "quota.revision_conflict", "configuration revision changed; refresh before saving")
		return
	}
	if h.configReloadHook == nil || (h.configReloadReady != nil && !h.configReloadReady()) {
		h.mu.Unlock()
		quotaFailure(c, 503, "quota.runtime_unavailable", "configuration reload is not ready")
		return
	}
	next := previous.CloneForRuntime()
	pools, err := next.CodexPools()
	if err != nil {
		h.mu.Unlock()
		quotaFailure(c, 400, "quota.invalid_policy", err.Error())
		return
	}
	id := c.Param("id")
	root, _ := next.QuotaPolicy("codex")
	var auth *coreauth.Auth
	if rename {
		if id == "codex" {
			if root.AccountID == "" {
				h.mu.Unlock()
				quotaFailure(c, 404, "quota.unknown_provider", "provider not found")
				return
			}
		} else if _, exists := pools[id]; !exists {
			h.mu.Unlock()
			quotaFailure(c, 404, "quota.unknown_provider", "provider not found")
			return
		}
	} else {
		auth, err = quotaSetupCredential(h.authManager, "codex", body.ConnectionID)
		if err == nil && !ordinaryCodexOAuth(auth) {
			err = errors.New("select an ordinary Codex OAuth authentication file")
		}
		if err != nil {
			h.mu.Unlock()
			quotaFailure(c, 409, "quota.connection_unavailable", err.Error())
			return
		}
		account := quotaSetupAccount(auth)
		identity, errIdentity := savedCodexOAuthIdentity(auth)
		if errIdentity != nil {
			h.mu.Unlock()
			quotaFailure(c, 409, "quota.connection_unavailable", errIdentity.Error())
			return
		}
		rows, _ := codexOAuthProviderRows(next)
		for _, row := range rows {
			for _, existing := range h.authManager.List() {
				if quotaSetupAccount(existing) != row.ConnectionID || existing.ID == auth.ID {
					continue
				}
				existingIdentity, errExisting := savedCodexOAuthIdentity(existing)
				if errExisting == nil && existingIdentity == identity {
					h.mu.Unlock()
					quotaFailure(c, 409, "quota.binding_conflict", "this OAuth workspace and member are already bound to provider "+row.Name)
					return
				}
			}
		}
		if root.AccountID == account {
			id = "codex"
		} else {
			for _, pool := range pools {
				if pool.AccountID == account {
					h.mu.Unlock()
					quotaFailure(c, 409, "quota.binding_conflict", "this connection already has a named provider; rename its existing entry")
					return
				}
			}
			sum := sha256.Sum256([]byte(account))
			id = "codex-pool-" + hex.EncodeToString(sum[:8])
			if _, exists := pools[id]; exists {
				h.mu.Unlock()
				quotaFailure(c, 409, "quota.binding_conflict", "provider identity already exists")
				return
			}
		}
	}
	if err = validCodexProviderName(next, id, body.Name); err != nil {
		h.mu.Unlock()
		quotaFailure(c, 409, "quota.invalid_provider_name", err.Error())
		return
	}
	if id == "codex" {
		root.ProviderName = body.Name
		err = quotaSetupSetPolicy(next, "codex-key-quota", root)
	} else if rename {
		pool := pools[id]
		pool.Name = body.Name
		pools[id] = pool
		err = next.SetCodexPools(pools)
	} else {
		if next.AuthDir == "" {
			h.mu.Unlock()
			quotaFailure(c, 400, "quota.invalid_policy", "persistent authentication directory is unavailable")
			return
		}
		p := config.ProviderQuotaPolicy{CreatedOrder: next.NextProviderCreationOrder(), AccountID: quotaSetupAccount(auth), PoolID: id, BindingNamespace: id, LedgerPath: filepath.Join(next.AuthDir, "managed-quota", id+".ndjson"), Reservation: quotameter.Amount(quotameter.Scale)}
		p.AccountProtection.StopUsedPercent = 90
		p.AccountProtection.StateTTLSeconds = 60
		pools[id] = config.CodexQuotaPool{Name: body.Name, ProviderQuotaPolicy: p}
		err = next.SetCodexPools(pools)
	}
	if err == nil {
		err = next.ValidateClients()
	}
	if err != nil {
		h.mu.Unlock()
		quotaFailure(c, 400, "quota.invalid_policy", err.Error())
		return
	}
	h.cfg = next
	snapshot, saved := h.saveConfigAndSnapshotLocked(c)
	if !saved {
		h.cfg = previous
	}
	h.mu.Unlock()
	if !saved {
		return
	}
	h.reloadConfigAfterManagementSave(context.WithoutCancel(c.Request.Context()), snapshot)
	rows, err := codexOAuthProviderRows(snapshot.cfg)
	if err != nil {
		quotaFailure(c, 503, "quota.runtime_unavailable", "provider saved; refresh its current state")
		return
	}
	var selected codexOAuthProvider
	for _, row := range rows {
		if row.ID == id {
			selected = row
			break
		}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"provider": selected, "providers": rows, "revision": quotaConfigRevision(snapshot.cfg), "saved": true})
}
