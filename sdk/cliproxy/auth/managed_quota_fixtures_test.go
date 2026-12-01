package auth

import cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"

// These trusted unit fixtures model a compatible executor for scheduler, retry,
// alias and error tests. Real billing admission is verified with the native
// executor, negotiated plugin contract and durable quota journal elsewhere.
func (*mockCustomErrorExecutor) ManagedQuotaContractVersion() int             { return 2 }
func (*forceMappingExecutor) ManagedQuotaContractVersion() int                { return 2 }
func (*forceMappingCreditsFallbackExecutor) ManagedQuotaContractVersion() int { return 2 }
func (*quotaAttemptIsolationExecutor) ManagedQuotaContractVersion() int       { return 2 }
func (*authFallbackExecutor) ManagedQuotaContractVersion() int                { return 2 }
func (*transportThenSuccessExecutor) ManagedQuotaContractVersion() int        { return 2 }
func (*unauthorizedRefreshExecutor) ManagedQuotaContractVersion() int         { return 2 }
func (*mockStreamErrorExecutor) ManagedQuotaContractVersion() int             { return 2 }

func managedQuotaFixtureOptions(opts cliproxyexecutor.Options) cliproxyexecutor.Options {
	metadata := make(map[string]any, len(opts.Metadata)+1)
	for k, v := range opts.Metadata {
		metadata[k] = v
	}
	metadata[cliproxyexecutor.ClientIDMetadataKey] = "trusted-scheduler-fixture"
	opts.Metadata = metadata
	return opts
}
