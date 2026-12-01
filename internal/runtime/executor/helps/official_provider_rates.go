package helps

import (
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/providerrates"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

// CodexOfficialRateProfile chooses the rate card for the credential selected by the scheduler.
func CodexOfficialRateProfile(auth *coreauth.Auth) string {
	if auth == nil {
		return providerrates.CodexPersonal
	}
	plan := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(auth.Attributes["plan_type"])), "-", "_")
	if plan == "team" || plan == "business" || strings.HasPrefix(plan, "self_serve_business_") ||
		strings.HasPrefix(plan, "business_") || strings.HasPrefix(plan, "team_") {
		return providerrates.CodexBusiness
	}
	return providerrates.CodexPersonal
}

// OfficialProviderRates supplies the effective card while preserving the built-in fallback.
func OfficialProviderRates(cfg *config.Config, auth *coreauth.Auth, base quotameter.Rates) quotameter.Rates {
	profile := providerrates.DeepSeek
	switch base.Provider {
	case "codex":
		profile = CodexOfficialRateProfile(auth)
		base.Source = "https://learn.chatgpt.com/docs/pricing#token-rates"
		if profile == providerrates.CodexBusiness {
			base.Source = "https://help.openai.com/en/articles/11481834-chatgpt-rate-card-business-enterpriseedu-credit-based-pricing#chatgpt-work-and-codex"
		}
	case "deepseek":
		base.Source = "https://api-docs.deepseek.com/zh-cn/quick_start/pricing/"
	default:
		return base
	}
	if cfg != nil && cfg.OfficialRateSource != nil {
		if rates, ok := cfg.OfficialRateSource(profile, base); ok {
			return rates
		}
	}
	return base
}
