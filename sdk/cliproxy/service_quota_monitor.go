package cliproxy

import (
	"context"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

func (s *Service) startCodexQuotaMonitor(ctx context.Context) {
	s.codexQuotaMonitorMu.Lock()
	defer s.codexQuotaMonitorMu.Unlock()
	if s.codexQuotaMonitorCancel != nil || s.coreManager == nil {
		return
	}
	monitorCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	s.codexQuotaMonitorCancel, s.codexQuotaMonitorDone = cancel, done
	go func() {
		defer close(done)
		helps.RunCodexQuotaMonitor(monitorCtx, func() (*config.Config, []*coreauth.Auth) {
			s.cfgMu.RLock()
			cfg := s.cfg.CloneForRuntime()
			s.cfgMu.RUnlock()
			return cfg, s.coreManager.List()
		})
	}()
}

func (s *Service) stopCodexQuotaMonitor() {
	s.codexQuotaMonitorMu.Lock()
	cancel, done := s.codexQuotaMonitorCancel, s.codexQuotaMonitorDone
	s.codexQuotaMonitorCancel, s.codexQuotaMonitorDone = nil, nil
	s.codexQuotaMonitorMu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}
