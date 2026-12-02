package cliproxy

import (
	"path/filepath"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmrates"
	log "github.com/sirupsen/logrus"
)

// initializeGLMRates runs before credentials, executors and background refresh
// receive the startup configuration.
func (s *Service) initializeGLMRates() {
	if s == nil || s.cfg == nil {
		return
	}
	if s.glmRateStore == nil {
		path := ""
		if strings.TrimSpace(s.configPath) != "" {
			path = filepath.Join(filepath.Dir(s.configPath), "data", "glm-rate-catalog.json")
		}
		store, err := glmrates.Open(path)
		if err != nil {
			log.WithError(err).Warn("GLM rates: could not restore catalog; retaining verified bootstrap rates")
		}
		s.glmRateStore = store
	}
	if s.glmRateStore != nil {
		cfg := s.cfg.CloneForRuntime()
		cfg.GLMRateSource = s.glmRateStore.RatesAt
		s.cfgMu.Lock()
		s.cfg = cfg
		s.cfgMu.Unlock()
		if s.coreManager != nil {
			s.coreManager.SetConfig(cfg)
		}
	}
}
