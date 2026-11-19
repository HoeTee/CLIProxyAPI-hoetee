package auth

import (
	"net/http"

	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

// ManagedQuotaExecutor is required at the selected-executor boundary. Legacy
// plugin executors cannot replace a managed route and omit its accounting.
type ManagedQuotaExecutor interface{ ManagedQuotaContractVersion() int }

func validateManagedQuotaExecutor(provider string, executor ProviderExecutor, opts cliproxyexecutor.Options) error {
	switch quotameter.CanonicalProvider(provider) {
	case "codex", "deepseek", "glm-coding-plan":
	default:
		return nil
	}
	clientID, _ := opts.Metadata[cliproxyexecutor.ClientIDMetadataKey].(string)
	contract, ok := executor.(ManagedQuotaExecutor)
	if clientID == "" || !ok || contract.ManagedQuotaContractVersion() != quotameter.ContractVersion {
		return &cliproxyexecutor.RequestTerminatedError{HTTPStatus: http.StatusServiceUnavailable, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: []byte(`{"error":{"type":"managed_quota_unavailable","message":"managed provider requires an attributed client and compatible accounting executor"}}`)}
	}
	return nil
}
