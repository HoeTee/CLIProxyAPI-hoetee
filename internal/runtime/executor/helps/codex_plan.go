package helps

import (
	"encoding/json"
	"fmt"

	"github.com/tidwall/gjson"
)

// PreparePlanRequest adapts Chat and Responses requests for Codex Plan.
// Only recognized top-level fields are sent upstream.
func PreparePlanRequest(raw []byte, model, source string) ([]byte, error) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, fmt.Errorf("invalid Plan JSON: %w", err)
	}
	if root == nil {
		return nil, fmt.Errorf("Plan request must be an object")
	}
	if source == "openai-response" {
		if tier := gjson.GetBytes(raw, "service_tier"); tier.Exists() && (tier.Type != gjson.String || tier.String() != "default") {
			return nil, fmt.Errorf("official Plan adapter currently supports standard speed only; service_tier must be omitted or default")
		}
		allowed := map[string]bool{"model": true, "input": true, "instructions": true, "store": true, "stream": true, "tools": true, "tool_choice": true, "parallel_tool_calls": true, "reasoning": true, "text": true, "include": true, "max_output_tokens": true, "service_tier": true, "prompt_cache_key": true}
		for key := range root {
			if !allowed[key] {
				delete(root, key)
			}
		}
		parsed := gjson.ParseBytes(raw)
		if parsed.Get("store").Type != gjson.False || parsed.Get("stream").Type != gjson.True || !parsed.Get("input").IsArray() {
			return nil, fmt.Errorf("official Plan Responses requires store=false, stream=true and array input")
		}
		for _, item := range parsed.Get("input").Array() {
			if err := validatePlanInputItem(item); err != nil {
				return nil, err
			}
			if item.Get("role").String() == "system" {
				return nil, fmt.Errorf("official Plan requires instructions or developer messages instead of system input items")
			}
		}
		if err := validatePlanTools(parsed.Get("tools")); err != nil {
			return nil, err
		}
		root["model"], _ = json.Marshal(model)
		return json.Marshal(root)
	}
	if source != "openai" {
		return nil, fmt.Errorf("official Plan supports Responses and the documented Chat adaptation only")
	}
	return preparePlanChatRequest(gjson.ParseBytes(raw), model)
}

func validatePlanInputItem(item gjson.Result) error {
	typeName := item.Get("type").String()
	switch typeName {
	case "", "message":
		content := item.Get("content")
		if content.Type == gjson.String {
			return nil
		}
		if !content.IsArray() {
			return fmt.Errorf("Plan message content must be text or a text array")
		}
		for _, part := range content.Array() {
			switch part.Get("type").String() {
			case "input_text", "output_text":
			default:
				return fmt.Errorf("Plan media input type %q is unavailable until its billing contract is verified", part.Get("type").String())
			}
		}
	case "function_call", "function_call_output", "custom_tool_call", "custom_tool_call_output", "reasoning":
	case "additional_tools":
		for _, tool := range item.Get("tools").Array() {
			if t := tool.Get("type").String(); t != "function" && t != "custom" {
				return fmt.Errorf("unsupported additional Plan tool %q", t)
			}
		}
	default:
		return fmt.Errorf("unsupported Plan input item %q", typeName)
	}
	return nil
}

func validatePlanTools(tools gjson.Result) error {
	if !tools.Exists() {
		return nil
	}
	if !tools.IsArray() {
		return fmt.Errorf("Plan tools must be an array")
	}
	for _, tool := range tools.Array() {
		switch tool.Get("type").String() {
		case "namespace":
			for _, child := range tool.Get("tools").Array() {
				if t := child.Get("type").String(); t != "function" && t != "custom" {
					return fmt.Errorf("unsupported Plan namespace tool %q", t)
				}
			}
		case "web_search":
		default:
			return fmt.Errorf("unsupported Plan tool %q; client functions must be grouped in a namespace", tool.Get("type").String())
		}
	}
	return nil
}
