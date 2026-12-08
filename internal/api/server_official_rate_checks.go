package api

import (
	"context"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/providerrates"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	log "github.com/sirupsen/logrus"
)

const officialRateCheckInterval = 24 * time.Hour

// StartOfficialRateChecks checks the configured DeepSeek calendars once and
// refreshes each official rate source for the lifetime of the service.
func (s *Server) StartOfficialRateChecks(ctx context.Context, currentConfig func() *config.Config) {
	startup := currentConfig()
	if startup == nil || startup.Home.Enabled || ctx.Err() != nil {
		return
	}
	checkDeepSeekCalendarsAt(startup, time.Now(), logDeepSeekCalendar)

	start := func(profile string, check func(context.Context, *config.Config) error) {
		go func() {
			ticker := time.NewTicker(officialRateCheckInterval)
			defer ticker.Stop()
			runOfficialRateCheck(ctx, ticker.C, func(ctx context.Context) {
				cfg := currentConfig()
				if cfg == nil || cfg.Home.Enabled {
					return
				}
				if err := check(ctx, cfg); err != nil && ctx.Err() == nil {
					log.WithError(err).WithField("profile", profile).Warn("official rate check failed; retaining verified rates")
				}
			})
		}()
	}

	if s.officialRateStore != nil {
		for _, profile := range []string{providerrates.CodexPersonal, providerrates.CodexBusiness, providerrates.DeepSeek} {
			start(profile, func(ctx context.Context, cfg *config.Config) error {
				_, err := s.officialRateStore.Sync(ctx, profile, helps.NewProxyAwareHTTPClient(ctx, cfg, nil, 0))
				return err
			})
		}
	}
	if s.glmRateStore != nil {
		start("glm-coding-plan", func(ctx context.Context, cfg *config.Config) error {
			_, err := s.glmRateStore.Sync(ctx, helps.NewProxyAwareHTTPClient(ctx, cfg, nil, 0))
			return err
		})
	}
	if s.arkRuntime != nil {
		go s.refreshArkPlan(ctx, currentConfig)
	}
	if s.officialRateStore != nil {
		go s.checkArkRates(ctx, currentConfig, arkplan.Protocol)
		go s.checkArkRates(ctx, currentConfig, arkplan.EmbeddingProtocol)
	}
}

func (s *Server) refreshArkPlan(ctx context.Context, currentConfig func() *config.Config) {
	wake := s.arkRuntime.RefreshWake()
	for ctx.Err() == nil {
		cfg := currentConfig()
		next := time.Now().Add(time.Minute)
		if cfg != nil && !cfg.Home.Enabled {
			client := helps.NewProxyAwareHTTPClient(ctx, cfg, nil, 0)
			for _, entry := range cfg.OpenAICompatibility {
				if entry.Disabled || entry.ArkPlan == nil || !entry.ArkPlan.HasManagementCredentials() {
					continue
				}
				due := s.arkRuntime.RefreshIfDue(ctx, *entry.ArkPlan, client)
				if !due.IsZero() && due.Before(next) {
					next = due
				}
			}
		}
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
		case <-wake:
		case <-timer.C:
		}
		timer.Stop()
	}
}

func (s *Server) checkArkRates(ctx context.Context, currentConfig func() *config.Config, profile string) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	runOfficialRateCheck(ctx, ticker.C, func(ctx context.Context) {
		cfg := currentConfig()
		if cfg == nil || cfg.Home.Enabled || time.Since(s.officialRateStore.Snapshot(profile).LastCheckedAt) < officialRateCheckInterval {
			return
		}
		for _, entry := range cfg.OpenAICompatibility {
			if entry.Disabled || entry.BillingProvider() != profile {
				continue
			}
			client := helps.NewProxyAwareHTTPClient(ctx, cfg, nil, 0)
			if _, err := s.officialRateStore.Sync(ctx, profile, client); err != nil && ctx.Err() == nil {
				log.WithError(err).WithField("profile", profile).Warn("official rate check failed; retaining verified rates")
			}
			return
		}
	})
}

func runOfficialRateCheck(ctx context.Context, ticks <-chan time.Time, check func(context.Context)) {
	for ctx.Err() == nil {
		check(ctx)
		select {
		case <-ctx.Done():
			return
		case _, open := <-ticks:
			if !open {
				return
			}
		}
	}
}

func checkDeepSeekCalendarsAt(cfg *config.Config, at time.Time, report func(string, config.ProviderQuotaPolicy, bool)) {
	if !cfg.Plugins.Enabled {
		return
	}
	if p, err := cfg.QuotaPolicy(providerrates.DeepSeek); err == nil && p.Enabled {
		report(providerrates.DeepSeek, p, p.CalendarCovers(at))
	}
	pools, err := cfg.CompatibilityPools(providerrates.DeepSeek)
	if err != nil {
		log.WithError(err).Warn("DeepSeek quota calendar settings could not be read")
		return
	}
	for id, p := range pools {
		if p.Enabled {
			report(id, p.ProviderQuotaPolicy, p.CalendarCovers(at))
		}
	}
}

func logDeepSeekCalendar(provider string, p config.ProviderQuotaPolicy, covers bool) {
	entry := log.WithFields(log.Fields{"provider": provider, "coverage_until": p.CalendarValidUntil.Format(time.RFC3339)})
	if covers {
		entry.Info("verified DeepSeek holiday calendar covers current dispatch time")
		return
	}
	entry.Warn("DeepSeek holiday calendar does not cover the current dispatch time")
}
