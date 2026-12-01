package handlers

// These in-process fixtures intentionally implement the new accounting contract
// so protocol, routing and lifecycle unit tests retain their original purpose.
// Managed quota behavior itself is covered by real native executor fixtures.
func (*modelExecutionCaptureExecutor) ManagedQuotaContractVersion() int  { return 2 }
func (*failOnceStreamExecutor) ManagedQuotaContractVersion() int         { return 2 }
func (*blockingRetryStreamExecutor) ManagedQuotaContractVersion() int    { return 2 }
func (*payloadThenErrorStreamExecutor) ManagedQuotaContractVersion() int { return 2 }
func (*authAwareStreamExecutor) ManagedQuotaContractVersion() int        { return 2 }
func (*invalidJSONStreamExecutor) ManagedQuotaContractVersion() int      { return 2 }
func (*overloadStreamExecutor) ManagedQuotaContractVersion() int         { return 2 }
