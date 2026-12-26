package cliproxy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmrates"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/config"
	log "github.com/sirupsen/logrus"
)

type codexCatalogSnapshot struct {
	Release   codex.CatalogVersion `json:"release"`
	FetchedAt time.Time            `json:"fetched_at"`
	Models    []codex.CatalogModel `json:"models"`
}

type codexCatalogEntry struct {
	snapshot  codexCatalogSnapshot
	scheduled bool
	done      chan struct{}
	err       error
}

type codexCatalogRuntime struct {
	ctx                context.Context
	mu                 sync.Mutex
	entries            map[string]*codexCatalogEntry
	discovering        bool
	discoveryRequested bool
}

func (s *Service) catalogConfig() *config.Config {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.cfg
}

func oauthCodexAccount(a *coreauth.Auth) (string, string) {
	if a == nil || !strings.EqualFold(a.Provider, "codex") || a.Disabled || a.AuthKind() == coreauth.AuthKindAPIKey {
		return "", ""
	}
	account, _ := a.Metadata["account_id"].(string)
	token, _ := a.Metadata["access_token"].(string)
	return strings.TrimSpace(account), strings.TrimSpace(token)
}

func catalogStatePath(cfg *config.Config, authID, account string) string {
	if cfg == nil || cfg.Home.Enabled || cfg.AuthDir == "" || authID == "" || account == "" {
		return ""
	}
	key := sha256.Sum256([]byte(authID + "\x00" + account))
	return filepath.Join(cfg.AuthDir, "managed-quota", fmt.Sprintf("codex-catalog-%x.json", key[:16]))
}

func readCodexCatalog(path string, requiresRelease bool) codexCatalogSnapshot {
	f, err := os.Open(path)
	if err != nil {
		return codexCatalogSnapshot{}
	}
	defer func() { _ = f.Close() }()
	var snapshot codexCatalogSnapshot
	decoder := json.NewDecoder(io.LimitReader(f, 4<<20))
	if decoder.Decode(&snapshot) != nil || snapshot.FetchedAt.IsZero() || (requiresRelease && !snapshot.Release.Valid()) || decoder.Decode(&struct{}{}) != io.EOF {
		return codexCatalogSnapshot{}
	}
	if listed, errList := codex.ListedCatalogModels(snapshot.Models); errList != nil || len(listed) != len(snapshot.Models) {
		return codexCatalogSnapshot{}
	}
	return snapshot
}

func saveCodexCatalog(path string, snapshot codexCatalogSnapshot) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".codex-catalog-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	err = json.NewEncoder(f).Encode(snapshot)
	if err == nil {
		err = f.Sync()
	}
	if errClose := f.Close(); err == nil {
		err = errClose
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (r *codexCatalogRuntime) entryLocked(path string) *codexCatalogEntry {
	if entry := r.entries[path]; entry != nil {
		return entry
	}
	entry := &codexCatalogEntry{snapshot: readCodexCatalog(path, true)}
	r.entries[path] = entry
	return entry
}

func (s *Service) registerLiveCodexCatalog(a *coreauth.Auth, excluded []string) bool {
	runtime := s.codexCatalog
	if runtime == nil {
		return false
	}
	cfg := s.catalogConfig()
	if cfg != nil && (cfg.Home.Enabled || cfg.LocalModelCatalog) {
		return false
	}
	account, token := oauthCodexAccount(a)
	path := catalogStatePath(cfg, a.ID, account)
	if path == "" {
		GlobalModelRegistry().UnregisterClient(a.ID)
		return true
	}
	runtime.mu.Lock()
	entry := runtime.entryLocked(path)
	catalogModels := codexCatalogModelInfo(entry.snapshot.Models)
	models, selected := applyCodexSelectedModels(catalogModels, coreauth.SelectedModelsFromAuth(a))
	if !selected {
		models = applyExcludedModels(catalogModels, excluded)
	}
	s.registerResolvedModelsForAuth(a, "codex", codexPublicModels(cfg, a, models))
	start := false
	if token != "" && !entry.scheduled && runtime.ctx.Err() == nil {
		runtime.discoveryRequested = true
		start = !runtime.discovering
		runtime.discovering = true
	}
	runtime.mu.Unlock()
	if start {
		go s.discoverNewCodexCatalogs(runtime)
	}
	return true
}

func (s *Service) discoverNewCodexCatalogs(runtime *codexCatalogRuntime) {
	for {
		runtime.mu.Lock()
		if !runtime.discoveryRequested || runtime.ctx.Err() != nil {
			runtime.discovering = false
			runtime.mu.Unlock()
			return
		}
		runtime.discoveryRequested = false
		runtime.mu.Unlock()

		cfg := s.catalogConfig()
		if cfg == nil || cfg.Home.Enabled || cfg.LocalModelCatalog {
			continue
		}
		if err := s.refreshCodexCatalogs(runtime.ctx, cfg, true); err != nil && runtime.ctx.Err() == nil {
			log.WithError(err).Warn("Codex catalog refresh failed; the last verified models remain active")
		}
	}
}

func codexCatalogModelInfo(models []codex.CatalogModel) []*ModelInfo {
	modelInfos := make([]*ModelInfo, 0, len(models))
	for _, model := range models {
		info := registry.LookupStaticModelInfoByChannel(model.Slug, "codex")
		if info == nil {
			info = &ModelInfo{ID: model.Slug, Object: "model", OwnedBy: "openai", Type: "codex"}
		}
		if model.DisplayName != "" {
			info.DisplayName = model.DisplayName
		}
		if model.Description != "" {
			info.Description = model.Description
		}
		if model.ContextWindow > 0 {
			info.ContextLength = model.ContextWindow
		}
		modelInfos = append(modelInfos, info)
	}
	return modelInfos
}

// applyCodexSelectedModels filters a Codex model catalog to an explicit per-account
// allowlist while supporting manually added custom model IDs. Returns (nil, false)
// when no explicit selection is configured so legacy credentials continue publishing all models.
func applyCodexSelectedModels(catalog []*ModelInfo, selected []string) ([]*ModelInfo, bool) {
	selected = coreauth.NormalizeModelSelection(selected)
	if len(selected) == 0 {
		return nil, false
	}
	byID := make(map[string]*ModelInfo, len(catalog))
	for _, model := range catalog {
		if model == nil || strings.TrimSpace(model.ID) == "" {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(model.ID))
		if _, exists := byID[key]; !exists {
			byID[key] = model
		}
	}
	out := make([]*ModelInfo, 0, len(selected))
	for _, id := range selected {
		if existing, ok := byID[strings.ToLower(id)]; ok {
			cloned := *existing
			out = append(out, &cloned)
			continue
		}
		info := registry.LookupStaticModelInfoByChannel(id, "codex")
		if info == nil {
			info = &ModelInfo{ID: id, Object: "model", OwnedBy: "openai", Type: "codex"}
		} else {
			cloned := *info
			cloned.ID = id
			info = &cloned
		}
		out = append(out, info)
	}
	return out, true
}

// CodexOAuthCatalogSnapshot returns the cached upstream model catalog for one Codex OAuth credential.
func (s *Service) CodexOAuthCatalogSnapshot(authID string) ([]codex.CatalogModel, string, time.Time, bool) {
	if s == nil || s.coreManager == nil || s.codexCatalog == nil || strings.TrimSpace(authID) == "" {
		return nil, "", time.Time{}, false
	}
	cfg := s.catalogConfig()
	if cfg == nil || cfg.Home.Enabled {
		return nil, "", time.Time{}, false
	}
	auth, ok := s.coreManager.GetByID(authID)
	if !ok || auth == nil {
		return nil, "", time.Time{}, false
	}
	account, _ := oauthCodexAccount(auth)
	path := catalogStatePath(cfg, auth.ID, account)
	if path == "" {
		return nil, "", time.Time{}, false
	}
	s.codexCatalog.mu.Lock()
	entry := s.codexCatalog.entryLocked(path)
	snap := entry.snapshot
	s.codexCatalog.mu.Unlock()
	if len(snap.Models) == 0 {
		return nil, snap.Release.Version, snap.FetchedAt, false
	}
	models := make([]codex.CatalogModel, len(snap.Models))
	copy(models, snap.Models)
	return models, snap.Release.Version, snap.FetchedAt, true
}

// RefreshCodexOAuthCatalog reloads one account's model catalog, or every active Codex account when authID is empty.
func (s *Service) RefreshCodexOAuthCatalog(ctx context.Context, authID string) error {
	if s == nil || s.coreManager == nil || s.codexCatalog == nil {
		return errors.New("Codex model catalog runtime is unavailable")
	}
	cfg := s.catalogConfig()
	if cfg == nil || cfg.Home.Enabled {
		return errors.New("local Codex model catalogs are unavailable")
	}
	if cfg.LocalModelCatalog {
		return errors.New("remote model refresh is disabled in local-model mode")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if authID != "" {
		auth, ok := s.coreManager.GetByID(authID)
		if !ok || auth == nil || auth.Disabled {
			return errors.New("Codex connection is unavailable")
		}
		return s.refreshCodexCatalogAccount(ctx, cfg, auth, func() (codex.CatalogVersion, error) {
			return s.resolveCodexCatalogVersion(ctx, cfg)
		})
	}
	return s.refreshCodexCatalogs(ctx, cfg, false)
}

func (s *Service) refreshCodexCatalogs(ctx context.Context, cfg *config.Config, onlyNew bool) error {
	auths := s.coreManager.List()
	sort.SliceStable(auths, func(i, j int) bool {
		left, right := s.codexCatalogCreationOrder(cfg, auths[i]), s.codexCatalogCreationOrder(cfg, auths[j])
		if left != right {
			return left < right
		}
		return auths[i] != nil && (auths[j] == nil || auths[i].ID < auths[j].ID)
	})
	resolve := sync.OnceValues(func() (codex.CatalogVersion, error) { return s.resolveCodexCatalogVersion(ctx, cfg) })
	var failures []error
	for _, auth := range auths {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if auth == nil || auth.Disabled || auth.Provider != "codex" || auth.AuthKind() == coreauth.AuthKindAPIKey {
			continue
		}
		if _, verified := auth.Runtime.(*codex.PlanSession); verified {
			if onlyNew {
				continue
			}
		} else {
			account := strings.TrimSpace(auth.Attributes["quota_account_id"])
			if account == "" {
				account = auth.ID
			}
			if _, _, err := cfg.CodexPolicyForAccount(account); err != nil || auth.OAuthProviderSetupPending() {
				continue
			}
			workspace, token := oauthCodexAccount(auth)
			path := catalogStatePath(cfg, auth.ID, workspace)
			if token == "" || path == "" {
				continue
			}
			if onlyNew {
				state := s.codexCatalog
				state.mu.Lock()
				attempted := state.entryLocked(path).scheduled
				state.mu.Unlock()
				if attempted {
					continue
				}
			}
		}
		if err := s.refreshCodexCatalogAccount(ctx, cfg, auth, resolve); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (s *Service) codexCatalogCreationOrder(cfg *config.Config, a *coreauth.Auth) uint64 {
	if a == nil {
		return ^uint64(0)
	}
	if order := cfg.ProviderCreationOrder(s.modelOwnerForAuth(a, "codex")); order > 0 {
		return order
	}
	if order := a.OAuthProviderCreationOrder(); order > 0 {
		return order
	}
	return ^uint64(0)
}

func (s *Service) resolveCodexCatalogVersion(ctx context.Context, cfg *config.Config) (codex.CatalogVersion, error) {
	client := helps.NewProxyAwareHTTPClient(ctx, cfg, nil, 0)
	var extract codex.CatalogReleaseExtractor
	if key, model, enabled, err := glmrates.LoadDeepSeekExtractionConfig(); err == nil && enabled {
		extract = codex.DeepSeekCatalogReleaseExtractor(client, key, model)
	}
	return codex.ResolveCatalogVersion(ctx, client, extract)
}

func (s *Service) refreshCodexCatalogAccount(ctx context.Context, cfg *config.Config, a *coreauth.Auth, resolve func() (codex.CatalogVersion, error)) error {
	if _, verified := a.Runtime.(*codex.PlanSession); verified {
		if s.server == nil {
			return errors.New("Official Plan catalog is unavailable")
		}
		service, err := s.server.PlanService()
		if err != nil {
			return err
		}
		return s.publishPlanConnection(ctx, service, strings.TrimPrefix(a.ID, "plan:"))
	}
	account, token := oauthCodexAccount(a)
	path := catalogStatePath(cfg, a.ID, account)
	if path == "" || token == "" {
		return errors.New("Codex connection has no workspace-scoped OAuth credential")
	}
	runtime := s.codexCatalog
	runtime.mu.Lock()
	entry := runtime.entryLocked(path)
	if done := entry.done; done != nil {
		runtime.mu.Unlock()
		select {
		case <-done:
			runtime.mu.Lock()
			defer runtime.mu.Unlock()
			return entry.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	entry.done = make(chan struct{})
	entry.scheduled = true
	previous := entry.snapshot
	runtime.mu.Unlock()
	err := s.fetchAndPublishCodexCatalog(ctx, cfg, a, account, token, path, previous, entry, resolve)
	runtime.mu.Lock()
	entry.err = err
	close(entry.done)
	entry.done = nil
	runtime.mu.Unlock()
	return err
}

func (s *Service) fetchAndPublishCodexCatalog(ctx context.Context, cfg *config.Config, a *coreauth.Auth, account, token, path string, previous codexCatalogSnapshot, entry *codexCatalogEntry, resolve func() (codex.CatalogVersion, error)) error {
	release, err := resolve()
	if err != nil {
		if !previous.Release.Valid() || ctx.Err() != nil {
			return err
		}
		release = previous.Release
	}
	client := helps.NewProxyAwareHTTPClient(ctx, cfg, a, 0)
	models, err := codex.FetchOAuthCatalog(ctx, client, token, account, release.Version)
	if err != nil {
		return err
	}
	latest, exists := s.latestAuthForModelRegistration(a.ID)
	currentAccount, _ := oauthCodexAccount(latest)
	if !exists || currentAccount != account || catalogStatePath(s.catalogConfig(), a.ID, account) != path || ctx.Err() != nil {
		return errors.New("Codex connection changed during model refresh")
	}
	next := codexCatalogSnapshot{Release: release, Models: models, FetchedAt: time.Now().UTC()}
	s.codexCatalog.mu.Lock()
	entry.snapshot = next
	s.codexCatalog.mu.Unlock()
	registered := s.refreshModelRegistrationForAuthWithContext(ctx, latest, nil)
	errRegistration := registry.GetGlobalRegistry().ClientRegistrationError(a.ID)
	if !registered && errRegistration == nil {
		errRegistration = errors.New("Codex connection changed before model publication")
	}
	if errRegistration != nil {
		s.codexCatalog.mu.Lock()
		entry.snapshot = previous
		s.codexCatalog.mu.Unlock()
		return errRegistration
	}
	if errPersist := saveCodexCatalog(path, next); errPersist != nil {
		return errors.New("Codex models were refreshed but could not be saved for restart")
	}
	return nil
}

func codexPublicModels(cfg *config.Config, a *coreauth.Auth, models []*ModelInfo) []*ModelInfo {
	return applyModelPrefixes(applyOAuthModelAliasForAuth(cfg, "codex", a.AuthKind(), a.Attributes, models), a.Prefix, false)
}
