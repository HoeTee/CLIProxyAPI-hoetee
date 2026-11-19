package cliproxy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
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
			log.Warn("official Plan connection remains unavailable after restore")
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
	s.planCatalogMu.Lock()
	delete(s.planCatalogs, authID)
	s.planCatalogMu.Unlock()
	// A failed refresh or withdrawn deployment acknowledgement must not leave a
	// previously registered connection discoverable by the scheduler.
	GlobalModelRegistry().UnregisterClient(authID)
	s.coreManager.Remove(coreauth.WithSkipPersist(ctx), authID)
	status, err := service.Status(ctx, id)
	if err != nil {
		return errors.New("official Plan identity verification is required")
	}
	if status.State != "ready" {
		return nil
	}
	session, err := service.Session(ctx, id)
	if err != nil {
		return err
	}
	s.cfgMu.RLock()
	cfg := s.cfg
	s.cfgMu.RUnlock()
	if cfg == nil || cfg.Home.Enabled {
		return errors.New("official local Plan connections are unavailable in Home mode")
	}
	credential := &coreauth.Auth{ID: authID, Provider: "codex", Status: coreauth.StatusActive, Label: "Official ChatGPT Plan", CreatedAt: time.Now().UTC(), Runtime: session,
		Attributes: map[string]string{"connection_type": codex.PlanConnectionType, "quota_account_id": status.Subject, "base_url": codex.PlanResource, "plan_store_dir": filepath.Clean(filepath.Join(cfg.AuthDir, "codex-plan-v1"))},
		Metadata:   map[string]any{"type": codex.PlanConnectionType}}
	client := helps.WithoutRedirects(helps.NewProxyAwareHTTPClient(ctx, cfg, credential, 0))
	models, err := session.Models(ctx, client)
	if err != nil {
		return errors.New("official Plan account model catalog is unavailable")
	}
	registered := make([]*ModelInfo, 0, len(models))
	seen := map[string]bool{}
	for _, model := range models {
		if model.Visibility != "list" || model.Slug == "" || model.Slug != strings.TrimSpace(model.Slug) || seen[model.Slug] {
			continue
		}
		seen[model.Slug] = true
		registered = append(registered, &ModelInfo{ID: model.Slug, Object: "model", OwnedBy: "openai", Type: "codex", DisplayName: model.DisplayName})
	}
	if len(registered) == 0 {
		return errors.New("official Plan model catalog is empty")
	}
	s.planCatalogMu.Lock()
	if s.planCatalogs == nil {
		s.planCatalogs = map[string][]*ModelInfo{}
	}
	s.planCatalogs[authID] = registered
	s.planCatalogMu.Unlock()
	s.ensureExecutorsForAuthWithContext(ctx, credential, false)
	if _, err = s.coreManager.Register(coreauth.WithSkipPersist(ctx), credential); err != nil {
		return err
	}
	GlobalModelRegistry().RegisterClient(authID, "codex", registered)
	s.coreManager.ReconcileRegistryModelStates(ctx, authID)
	s.coreManager.RefreshSchedulerEntry(authID)
	return nil
}

// retainVerifiedPlanModels prevents a generic Codex catalog refresh from
// advertising models outside the selected account's verified picker catalog.
func (s *Service) retainVerifiedPlanModels(a *coreauth.Auth) bool {
	if _, ok := a.Runtime.(*codex.PlanSession); !ok {
		return false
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
		GlobalModelRegistry().RegisterClient(a.ID, "codex", models)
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
		GlobalModelRegistry().UnregisterClient(auth.ID)
		s.coreManager.Remove(coreauth.WithSkipPersist(ctx), auth.ID)
		s.planCatalogMu.Lock()
		delete(s.planCatalogs, auth.ID)
		s.planCatalogMu.Unlock()
	}
}
