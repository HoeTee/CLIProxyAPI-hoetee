package api

import (
	"context"
	"errors"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
)

func (s *Server) SetPlanConnectionHook(hook func(context.Context, *codex.PlanService, string) error) {
	if s != nil && s.mgmt != nil {
		s.mgmt.SetPlanConnectionHook(hook)
	}
}

func (s *Server) SetCodexCatalogRefreshHook(hook func(context.Context, string) error) {
	if s != nil && s.mgmt != nil {
		s.mgmt.SetCodexCatalogRefreshHook(hook)
	}
}

func (s *Server) PlanService() (*codex.PlanService, error) {
	if s == nil || s.mgmt == nil {
		return nil, errors.New("management runtime is unavailable")
	}
	return s.mgmt.PlanService()
}
