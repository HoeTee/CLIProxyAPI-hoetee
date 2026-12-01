package pluginhost

import (
	"slices"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/clienterror"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

func managedQuotaPlugins(cfg *config.Config) [3]string {
	var ids [3]string
	if cfg == nil {
		return ids
	}
	for i, provider := range [...]string{"codex", "glm-coding-plan", "deepseek"} {
		id := quotameter.QuotaPluginID(provider)
		if settings, exists := cfg.Plugins.Configs[id]; exists && quotameter.RequestsManagedQuota(&settings.Raw) {
			ids[i] = id
		}
	}
	return ids
}

func (h *Host) managedQuotaRequestError(cfg *config.Config, provider string, ids [3]string, records []capabilityRecord) *clienterror.GatewayError {
	id := quotameter.QuotaPluginID(cfg.ProtocolProvider(provider))
	if id == "" || !slices.Contains(ids[:], id) {
		return nil
	}
	for _, record := range records {
		if record.id != id || h.isPluginFused(id) {
			continue
		}
		contract, ok := record.plugin.Capabilities.ClientQuota.(interface{ QuotaContractVersion() int })
		if !ok || contract.QuotaContractVersion() != quotameter.ContractVersion {
			return clienterror.QuotaPluginIncompatible(id)
		}
		return nil
	}
	return clienterror.QuotaPluginUnavailable(id)
}
