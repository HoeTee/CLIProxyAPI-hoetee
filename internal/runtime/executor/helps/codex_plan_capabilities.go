package helps

import sdktranslator "github.com/router-for-me/CLIProxyAPI/v7/sdk/translator"

type PlanUpstream uint8

const (
	PlanUpstreamOfficialPlanSession PlanUpstream = iota + 1
	PlanUpstreamMonitoredOAuth
)

// PlanRequestContext describes the selected target for one dispatch attempt.
type PlanRequestContext struct {
	Upstream PlanUpstream
	Model    string
	Source   sdktranslator.Format
}

type PlanCapability string

const (
	PlanCapabilityImageInput              PlanCapability = "input_image"
	PlanCapabilityInlineFile              PlanCapability = "input_file"
	PlanCapabilityImageContextCompression PlanCapability = "image.context_compression"
	PlanCapabilityStreamObfuscation       PlanCapability = "stream_options.include_obfuscation"
	PlanCapabilityContextManagement       PlanCapability = "context_management"
	PlanCapabilityPromptCacheOptions      PlanCapability = "prompt_cache_options"
	PlanCapabilityPromptCacheBreakpoint   PlanCapability = "prompt_cache_breakpoint"
)

type PlanPosition uint8

const (
	PlanPositionRequest PlanPosition = iota + 1
	PlanPositionInstructions
	PlanPositionMessageContent
	PlanPositionToolOutput
)

type planCapabilityKey struct {
	PlanRequestContext
	Capability PlanCapability
	Position   PlanPosition
}

var verifiedPlanCapabilities = map[planCapabilityKey]struct{}{}

// Supports reports evidence for an opt-in capability at the exact target and position.
func (target PlanRequestContext) Supports(capability PlanCapability, position PlanPosition) bool {
	_, verified := verifiedPlanCapabilities[planCapabilityKey{target, capability, position}]
	return verified
}
