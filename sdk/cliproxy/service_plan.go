package cliproxy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	log "github.com/sirupsen/logrus"
)

// configurePlanConnections attaches the separate, verified local Plan store.
// Credential files remain in that store; the core manager gets runtime sessions
// without bearer metadata or duplicate legacy credential persistence.
func (s *Service) configurePlanConnections(ctx context.Context) {
	if s == nil || s.server == nil || s.coreManager == nil {
		return
	}
	s.cfgMu.RLock()
	cfg := s.cfg
	s.cfgMu.RUnlock()
	if cfg == nil || cfg.Home.Enabled {
		return
	}
	s.server.SetPlanConnectionHook(s.publishPlanConnection)
	if strings.TrimSpace(cfg.AuthDir) == "" {
		return
	}
	if _, err := os.Stat(filepath.Join(cfg.AuthDir, "codex-plan-v1")); os.IsNotExist(err) {
		return
	}
	service, err := s.server.PlanService()
	if err != nil {
		log.Warn("official Plan store is unavailable")
		return
	}
	statuses, err := service.Statuses(ctx)
	if err != nil {
		log.Warn("official Plan connection restore requires verification")
		return
	}
	for _, status := range statuses {
		if status.State != "ready" {
			continue
		}
		if err := s.publishPlanConnection(ctx, service, status.RegistrationID); err != nil {
			if !errors.Is(err, codex.ErrPlanCatalogStale) {
				log.Warn("official Plan connection remains unavailable after restore")
			}
		}
	}
}

func (s *Service) publishPlanConnection(ctx context.Context, service *codex.PlanService, id string) error {
	if s == nil || s.coreManager == nil || service == nil {
		return errors.New("official Plan runtime is unavailable")
	}
	s.planConnectionMu.Lock()
	defer s.planConnectionMu.Unlock()
	authID := "plan:" + id
	status, err := service.Status(ctx, id)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.removePlanRuntime(ctx, authID)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return errors.New("official Plan identity verification is required")
	}
	if status.State != "ready" {
		s.removePlanRuntime(ctx, authID)
		return nil
	}
	session, err := service.Session(ctx, id)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.removePlanRuntime(ctx, authID)
		return err
	}
	cfg := s.catalogConfig()
	if cfg == nil || cfg.Home.Enabled {
		s.removePlanRuntime(ctx, authID)
		return errors.New("official local Plan connections are unavailable in Home mode")
	}
	label := status.ProviderName
	if label == "" {
		label = "Unnamed Codex Plan"
	}
	credential := &coreauth.Auth{ID: authID, Provider: "codex", Prefix: status.ModelPrefix, Status: coreauth.StatusActive, Label: label, CreatedAt: time.Now().UTC(), Runtime: session,
		Attributes: map[string]string{"connection_type": codex.PlanConnectionType, "quota_account_id": status.Subject, "base_url": codex.PlanResource, "plan_store_dir": filepath.Clean(filepath.Join(cfg.AuthDir, "codex-plan-v1")), coreauth.AttributeAuthKind: coreauth.AuthKindOAuth},
		Metadata:   map[string]any{"type": codex.PlanConnectionType, "provider_name": status.ProviderName, "provider_id": coreauth.NewOAuthProviderID("codex", authID)}}
	coreauth.SetOAuthModelAliasesAttribute(credential, status.ModelAliases)
	if status.PlanType != "" {
		credential.Attributes["plan_type"] = status.PlanType
	}
	s.planCatalogMu.RLock()
	previousModels := s.planCatalogs[authID]
	s.planCatalogMu.RUnlock()
	previousAuth, _ := s.coreManager.GetByID(authID)
	sameAccount := previousAuth != nil && previousAuth.Attributes["quota_account_id"] == status.Subject && previousAuth.Attributes["plan_store_dir"] == credential.Attributes["plan_store_dir"]
	if sameAccount {
		credential.CreatedAt = previousAuth.CreatedAt
		credential.ModelStates = previousAuth.ModelStates
	}
	if !sameAccount {
		previousModels = nil
	}
	path := catalogStatePath(cfg, authID, status.Subject)
	var catalog []codex.CatalogModel
	var refreshErr error
	registered := previousModels
	if !sameAccount || previousAuth.Prefix == credential.Prefix && previousAuth.Label == credential.Label && previousAuth.Attributes["model_aliases"] == credential.Attributes["model_aliases"] || len(previousModels) == 0 {
		client := helps.WithoutRedirects(helps.NewProxyAwareHTTPClient(ctx, cfg, credential, 0))
		var source []codex.PlanModel
		source, refreshErr = session.Models(ctx, client)
		if refreshErr == nil {
			models := make([]codex.CatalogModel, 0, len(source))
			for _, model := range source {
				models = append(models, codex.CatalogModel{Slug: model.Slug, DisplayName: model.DisplayName, Visibility: model.Visibility})
			}
			catalog, refreshErr = codex.ListedCatalogModels(models)
		}
		if refreshErr == nil {
			registered = codexCatalogModelInfo(catalog)
		} else if len(registered) == 0 && path != "" {
			registered = codexCatalogModelInfo(readCodexCatalog(path, false).Models)
		}
	}
	if len(registered) == 0 {
		return errors.New("official Plan account model catalog is unavailable")
	}
	published := codexPublicModels(cfg, credential, registered)
	if len(published) == 0 {
		return errors.New("duplicate Plan public model")
	}
	s.registerResolvedModelsForAuth(credential, "codex", published)
	if err = registry.GetGlobalRegistry().ClientRegistrationError(authID); err != nil {
		return err
	}
	s.ensureExecutorsForAuthWithContext(ctx, credential, false)
	if _, err = s.coreManager.Register(coreauth.WithSkipPersist(ctx), credential); err != nil {
		if sameAccount && len(previousModels) > 0 {
			s.registerResolvedModelsForAuth(previousAuth, "codex", codexPublicModels(cfg, previousAuth, previousModels))
		} else {
			GlobalModelRegistry().UnregisterClient(authID)
		}
		return err
	}
	s.planCatalogMu.Lock()
	if s.planCatalogs == nil {
		s.planCatalogs = map[string][]*ModelInfo{}
	}
	s.planCatalogs[authID] = registered
	s.planCatalogMu.Unlock()
	s.coreManager.ReconcileRegistryModelStates(ctx, authID)
	s.coreManager.RefreshSchedulerEntry(authID)
	if len(catalog) > 0 && path != "" {
		if errSave := saveCodexCatalog(path, codexCatalogSnapshot{Models: catalog, FetchedAt: time.Now().UTC()}); errSave != nil {
			log.Warn("Official Plan models were refreshed but could not be saved for restart")
		}
	}
	if refreshErr != nil {
		return codex.ErrPlanCatalogStale
	}
	return nil
}

func (s *Service) removePlanRuntime(ctx context.Context, authID string) {
	GlobalModelRegistry().UnregisterClient(authID)
	s.coreManager.Remove(coreauth.WithSkipPersist(ctx), authID)
	s.planCatalogMu.Lock()
	delete(s.planCatalogs, authID)
	s.planCatalogMu.Unlock()
}

// retainVerifiedPlanModels prevents a generic Codex catalog refresh from
// advertising models outside the selected account's verified picker catalog.
func (s *Service) retainVerifiedPlanModels(a *coreauth.Auth) bool {
	if _, ok := a.Runtime.(*codex.PlanSession); !ok {
		return false
	}
	s.planConnectionMu.Lock()
	defer s.planConnectionMu.Unlock()
	if s.coreManager != nil {
		current, ok := s.coreManager.GetByID(a.ID)
		if !ok || current.Disabled {
			GlobalModelRegistry().UnregisterClient(a.ID)
			return true
		}
		a = current
	}
	s.cfgMu.RLock()
	cfg := s.cfg
	s.cfgMu.RUnlock()
	if cfg == nil || cfg.Home.Enabled || a.Attributes["plan_store_dir"] != filepath.Clean(filepath.Join(cfg.AuthDir, "codex-plan-v1")) {
		GlobalModelRegistry().UnregisterClient(a.ID)
		return true
	}
	s.planCatalogMu.RLock()
	models := s.planCatalogs[a.ID]
	s.planCatalogMu.RUnlock()
	if len(models) == 0 {
		GlobalModelRegistry().UnregisterClient(a.ID)
	} else {
		s.registerResolvedModelsForAuth(a, "codex", codexPublicModels(cfg, a, models))
	}
	return true
}

func (s *Service) reconcilePlanRuntime(ctx context.Context) {
	if s == nil || s.coreManager == nil {
		return
	}
	s.planConnectionMu.Lock()
	defer s.planConnectionMu.Unlock()
	s.cfgMu.RLock()
	cfg := s.cfg
	s.cfgMu.RUnlock()
	for _, auth := range s.coreManager.List() {
		if _, ok := auth.Runtime.(*codex.PlanSession); !ok {
			continue
		}
		if cfg != nil && !cfg.Home.Enabled && auth.Attributes["plan_store_dir"] == filepath.Clean(filepath.Join(cfg.AuthDir, "codex-plan-v1")) {
			continue
		}
		s.removePlanRuntime(ctx, auth.ID)
	}
}
