package helps

import (
	"fmt"

	"github.com/MoeForge/moego/json"
	"github.com/MoeForge/moego/ojson"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v7/sdk/translator"
)

// PreparePlanRequest adapts Chat and Responses requests for Codex Plan.
// Only recognized top-level fields are sent upstream.
func PreparePlanRequest(raw []byte, target PlanRequestContext) ([]byte, error) {
	if !json.Valid(raw) {
		return nil, fmt.Errorf("invalid Plan JSON")
	}
	root := ojson.ParseBytes(raw)
	if err := validateCodexObject(root, "Plan request"); err != nil {
		return nil, err
	}
	switch target.Source {
	case sdktranslator.FormatOpenAIResponse:
		if err := validatePlanResponsesEnvelope(root); err != nil {
			return nil, err
		}
		if err := validatePlanResponsesOptions(root, target); err != nil {
			return nil, err
		}
		doc := ojson.NewDoc(raw)
		root.ForEach(func(key, value ojson.Result) bool {
			if !allowedPlanResponsesField(key.Str, value, target) {
				_ = doc.Delete(ojson.Escape(key.Str))
			}
			return true
		})
		if err := preparePlanResponsesItems(doc, root, target); err != nil {
			return nil, err
		}
		if err := doc.Set("model", target.Model); err != nil {
			return nil, err
		}
		return doc.Bytes(), nil
	case sdktranslator.FormatOpenAI:
		return preparePlanChatRequest(root, target)
	default:
		return nil, fmt.Errorf("official Plan supports Responses and the documented Chat adaptation only")
	}
}

func allowedPlanResponsesField(key string, value ojson.Result, target PlanRequestContext) bool {
	switch key {
	case "model", "input", "instructions", "store", "stream", "tools", "tool_choice",
		"parallel_tool_calls", "reasoning", "text", "include",
		"service_tier", "prompt_cache_key":
		return true
	case "max_output_tokens":
		return target.Upstream == PlanUpstreamMonitoredOAuth
	case "top_logprobs":
		return target.Upstream == PlanUpstreamMonitoredOAuth && target.Source == sdktranslator.FormatOpenAI
	case "image":
		return value.Get("context_compression").Exists() && target.Supports(PlanCapabilityImageContextCompression, PlanPositionRequest)
	case "stream_options":
		return value.Get("include_obfuscation").Exists() && target.Supports(PlanCapabilityStreamObfuscation, PlanPositionRequest)
	case "context_management":
		return value.IsArray() && target.Supports(PlanCapabilityContextManagement, PlanPositionRequest)
	case "prompt_cache_options":
		return value.IsObject() && len(value.Map()) > 0 && target.Supports(PlanCapabilityPromptCacheOptions, PlanPositionRequest)
	default:
		return false
	}
}

func validatePlanResponsesEnvelope(root ojson.Result) error {
	if tier := root.Get("service_tier"); tier.Exists() && (tier.Type != ojson.String || tier.Str != "default") {
		return fmt.Errorf("official Plan adapter currently supports standard speed only; service_tier must be omitted or default")
	}
	if choice := root.Get("tool_choice"); choice.Type != ojson.Null && !choice.IsObject() {
		switch choice.Str {
		case "auto", "none", "required":
		default:
			return fmt.Errorf("tool_choice must be an object or one of auto, none, or required")
		}
	}
	if root.Get("store").Type != ojson.False {
		return fmt.Errorf("Plan Responses requires store=false")
	}
	if root.Get("stream").Type != ojson.True {
		return fmt.Errorf("Plan Responses requires stream=true")
	}
	if !root.Get("input").IsArray() {
		return fmt.Errorf("Plan Responses requires array input")
	}
	return nil
}

// ValidatePlanPayloadRules checks the final payload without changing configured values.
func ValidatePlanPayloadRules(body []byte, target PlanRequestContext) error {
	if !json.Valid(body) {
		return fmt.Errorf("invalid Plan JSON")
	}
	root := ojson.ParseBytes(body)
	if err := validateCodexObject(root, "Plan request"); err != nil {
		return err
	}
	if err := validatePlanResponsesEnvelope(root); err != nil {
		return err
	}
	if root.Get("model").Str != target.Model {
		return fmt.Errorf("model must match the selected Plan model")
	}
	if err := validatePlanResponsesOptions(root, target); err != nil {
		return err
	}
	var err error
	root.ForEach(func(key, value ojson.Result) bool {
		if !allowedPlanResponsesField(key.Str, value, target) {
			err = fmt.Errorf("unsupported Plan field %q", key.Str)
			return false
		}
		return true
	})
	if err != nil {
		return err
	}
	return preparePlanResponsesItems(nil, root, target)
}
