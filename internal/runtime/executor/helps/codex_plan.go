package helps

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"
)

// PreparePlanRequest is a deliberately small, explicit Chat adaptation contract.
// Unknown fields are rejected before any paid upstream request is sent.
func PreparePlanRequest(raw []byte, model, source string) ([]byte, error) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, fmt.Errorf("invalid Plan JSON: %w", err)
	}
	if root == nil {
		return nil, fmt.Errorf("Plan request must be an object")
	}
	if tier := gjson.GetBytes(raw, "service_tier"); tier.Exists() && (tier.Type != gjson.String || tier.String() != "default") {
		return nil, fmt.Errorf("official Plan adapter currently supports standard speed only; service_tier must be omitted or default")
	}
	if source == "openai-response" {
		allowed := map[string]bool{"model": true, "input": true, "instructions": true, "store": true, "stream": true, "tools": true, "tool_choice": true, "parallel_tool_calls": true, "reasoning": true, "text": true, "include": true, "service_tier": true, "prompt_cache_key": true}
		for key := range root {
			if !allowed[key] {
				return nil, fmt.Errorf("official Plan Responses does not support field %q", key)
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
	allowed := map[string]bool{"model": true, "messages": true, "stream": true, "stream_options": true, "tools": true, "tool_choice": true, "parallel_tool_calls": true, "reasoning_effort": true, "prompt_cache_key": true, "service_tier": true}
	for key := range root {
		if !allowed[key] {
			return nil, fmt.Errorf("official Plan Chat adapter does not support field %q", key)
		}
	}
	parsed := gjson.ParseBytes(raw)
	if !parsed.Get("messages").IsArray() {
		return nil, fmt.Errorf("Plan Chat messages must be an array")
	}
	if options := parsed.Get("stream_options"); options.Exists() {
		if !options.IsObject() {
			return nil, fmt.Errorf("invalid stream_options")
		}
		for key := range options.Map() {
			if key != "include_usage" {
				return nil, fmt.Errorf("Plan Chat adapter does not support stream_options.%s", key)
			}
		}
	}
	out := map[string]any{"model": model, "store": false, "stream": true}
	var input []any
	var instructions []string
	for _, message := range parsed.Get("messages").Array() {
		for key := range message.Map() {
			switch key {
			case "role", "content", "tool_calls", "tool_call_id":
			default:
				return nil, fmt.Errorf("Plan Chat adapter does not support message.%s", key)
			}
		}
		role := message.Get("role").String()
		content := message.Get("content")
		if role == "system" {
			if content.Type != gjson.String {
				return nil, fmt.Errorf("system content must be a string")
			}
			instructions = append(instructions, content.String())
			continue
		}
		if role == "tool" {
			if message.Get("tool_call_id").String() == "" || content.Type != gjson.String {
				return nil, fmt.Errorf("tool results require tool_call_id and string content")
			}
			input = append(input, map[string]any{"type": "function_call_output", "call_id": message.Get("tool_call_id").String(), "output": content.String()})
			continue
		}
		if role != "user" && role != "assistant" && role != "developer" {
			return nil, fmt.Errorf("unsupported Plan Chat role %q", role)
		}
		if content.Type == gjson.String {
			input = append(input, map[string]any{"role": role, "content": content.String()})
		} else if content.IsArray() {
			parts := make([]any, 0, len(content.Array()))
			for _, part := range content.Array() {
				switch part.Get("type").String() {
				case "text":
					parts = append(parts, map[string]any{"type": "input_text", "text": part.Get("text").String()})
				case "image_url":
					return nil, fmt.Errorf("Plan image input is unavailable until its billing contract is verified")
				default:
					return nil, fmt.Errorf("unsupported Plan Chat content type %q", part.Get("type").String())
				}
			}
			input = append(input, map[string]any{"role": role, "content": parts})
		} else if content.Type != gjson.Null {
			return nil, fmt.Errorf("unsupported Plan Chat content")
		}
		if calls := message.Get("tool_calls"); calls.Exists() {
			if role != "assistant" || !calls.IsArray() {
				return nil, fmt.Errorf("tool_calls require an assistant array")
			}
			for _, call := range calls.Array() {
				if call.Get("type").String() != "function" || call.Get("id").String() == "" || call.Get("function.name").String() == "" || call.Get("function.arguments").Type != gjson.String {
					return nil, fmt.Errorf("unsupported Plan Chat tool call")
				}
				input = append(input, map[string]any{"type": "function_call", "call_id": call.Get("id").String(), "name": call.Get("function.name").String(), "namespace": "functions", "arguments": call.Get("function.arguments").String()})
			}
		}
	}
	if input == nil {
		input = []any{}
	}
	out["input"] = input
	if len(instructions) > 0 {
		out["instructions"] = strings.Join(instructions, "\n\n")
	}
	if effort := parsed.Get("reasoning_effort"); effort.Exists() {
		if effort.Type != gjson.String || effort.String() == "" {
			return nil, fmt.Errorf("invalid reasoning_effort")
		}
		out["reasoning"] = map[string]any{"effort": effort.String()}
	}
	for _, key := range []string{"parallel_tool_calls", "prompt_cache_key", "service_tier"} {
		if v, ok := root[key]; ok {
			out[key] = v
		}
	}
	if tools := parsed.Get("tools"); tools.Exists() {
		if !tools.IsArray() {
			return nil, fmt.Errorf("tools must be an array")
		}
		var functions []any
		seen := map[string]bool{}
		for _, tool := range tools.Array() {
			if tool.Get("type").String() != "function" {
				return nil, fmt.Errorf("Plan Chat adapter supports client-side function tools only")
			}
			function := tool.Get("function")
			name := function.Get("name").String()
			if name == "" || seen[name] {
				return nil, fmt.Errorf("tool names must be nonempty and unique")
			}
			seen[name] = true
			definition := map[string]any{"type": "function", "name": name}
			for key, value := range function.Map() {
				switch key {
				case "name":
				case "description", "parameters", "strict":
					definition[key] = value.Value()
				default:
					return nil, fmt.Errorf("unsupported Plan function field %q", key)
				}
			}
			functions = append(functions, definition)
		}
		if len(functions) > 0 {
			out["tools"] = []any{map[string]any{"type": "namespace", "name": "functions", "tools": functions}}
		}
	}
	if choice := parsed.Get("tool_choice"); choice.Exists() {
		if choice.Type == gjson.String {
			out["tool_choice"] = choice.String()
		} else if choice.Get("type").String() == "function" && choice.Get("function.name").String() != "" {
			out["tool_choice"] = map[string]any{"type": "function", "name": choice.Get("function.name").String(), "namespace": "functions"}
		} else {
			return nil, fmt.Errorf("unsupported Plan tool_choice")
		}
	}
	return json.Marshal(out)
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
