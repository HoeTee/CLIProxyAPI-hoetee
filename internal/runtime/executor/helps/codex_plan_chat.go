package helps

import (
	"fmt"
	"strings"

	"github.com/MoeForge/moego/json"
	gjson "github.com/MoeForge/moego/ojson"
)

func preparePlanChatRequest(root gjson.Result, target PlanRequestContext) ([]byte, error) {
	messages := root.Get("messages")
	if !messages.IsArray() {
		return nil, fmt.Errorf("Plan Chat messages must be an array")
	}
	if err := validatePlanChatOptions(root, target); err != nil {
		return nil, err
	}
	out := map[string]any{"model": target.Model, "store": false, "stream": true}
	for _, field := range []string{"max_completion_tokens", "max_tokens"} {
		if value := root.Get(field); value.Type != gjson.Null {
			if target.Upstream == PlanUpstreamOfficialPlanSession {
				return nil, fmt.Errorf("%s maps to max_output_tokens, which is unsupported for official PlanSession", field)
			}
			var limit int
			if err := json.Unmarshal([]byte(value.Raw), &limit); err != nil || limit <= 0 {
				return nil, fmt.Errorf("%s must be a positive integer", field)
			}
			out["max_output_tokens"] = limit
			break
		}
	}
	if effort := root.Get("reasoning_effort"); effort.Type != gjson.Null {
		if effort.Type != gjson.String || effort.String() == "" {
			return nil, fmt.Errorf("invalid reasoning_effort")
		}
		out["reasoning"] = map[string]string{"effort": effort.String()}
	}
	for _, field := range []string{"parallel_tool_calls", "prompt_cache_key"} {
		if value := root.Get(field); value.Type != gjson.Null {
			out[field] = json.RawMessage(value.Raw)
		}
	}
	if cache := root.Get("prompt_cache_options"); cache.IsObject() && len(cache.Map()) > 0 {
		out["prompt_cache_options"] = json.RawMessage(cache.Raw)
	}
	if root.Get("service_tier").String() == "default" {
		out["service_tier"] = "default"
	}
	if root.Get("logprobs").Type == gjson.True {
		out["include"] = []string{"message.output_text.logprobs"}
		if top := root.Get("top_logprobs"); top.Type != gjson.Null {
			out["top_logprobs"] = json.RawMessage(top.Raw)
		}
	}
	text, err := planChatText(root)
	if err != nil {
		return nil, err
	}
	if len(text) > 0 {
		out["text"] = text
	}
	input, instructions, err := planChatMessages(messages.Array())
	if err != nil {
		return nil, err
	}
	out["input"] = input
	if instructions != "" {
		out["instructions"] = instructions
	}

	stream := root.Get("stream").Type == gjson.True
	tools, err := planChatTools(root.Get("tools"), stream)
	if err != nil {
		return nil, err
	}
	if len(tools) > 0 {
		out["tools"] = tools
	}
	if choice := root.Get("tool_choice"); choice.Type != gjson.Null {
		converted, errChoice := planChatToolChoice(choice, stream)
		if errChoice != nil {
			return nil, errChoice
		}
		out["tool_choice"] = converted
	}
	return json.Marshal(out)
}

func validatePlanChatOptions(root gjson.Result, target PlanRequestContext) error {
	if err := validatePlanModeration(root.Get("moderation")); err != nil {
		return err
	}
	if err := validatePlanAudioOptions(root); err != nil {
		return err
	}
	if err := validatePlanSharedOptionTypes(root); err != nil {
		return err
	}
	if err := validatePlanPromptCacheOptions(root.Get("prompt_cache_options"), target, false); err != nil {
		return err
	}
	if tier := root.Get("service_tier"); tier.Type != gjson.Null && tier.String() != "auto" && tier.String() != "default" {
		return fmt.Errorf("Plan Chat supports standard speed only; service_tier must be auto or default")
	}
	if stream := root.Get("stream"); stream.Type != gjson.Null && stream.Type != gjson.True && stream.Type != gjson.False {
		return fmt.Errorf("stream must be a boolean")
	}
	if options := root.Get("stream_options"); options.Type != gjson.Null {
		if err := validateCodexObject(options, "stream_options"); err != nil {
			return err
		}
		for _, field := range []string{"include_usage", "include_obfuscation"} {
			if value := options.Get(field); value.Exists() && value.Type != gjson.True && value.Type != gjson.False {
				return fmt.Errorf("stream_options.%s must be a boolean", field)
			}
		}
	}
	if logprobs := root.Get("logprobs"); logprobs.Type != gjson.Null && logprobs.Type != gjson.True && logprobs.Type != gjson.False {
		return fmt.Errorf("logprobs must be a boolean")
	}
	if top := root.Get("top_logprobs"); top.Type != gjson.Null {
		if target.Upstream == PlanUpstreamOfficialPlanSession {
			return fmt.Errorf("top_logprobs is unsupported for official PlanSession")
		}
		if err := validatePlanTopLogprobs(top); err != nil {
			return err
		}
		if root.Get("logprobs").Type != gjson.True {
			return fmt.Errorf("top_logprobs requires logprobs=true")
		}
	}
	for _, option := range []struct {
		field        string
		defaultValue float64
	}{
		{"temperature", 1}, {"top_p", 1}, {"n", 1}, {"presence_penalty", 0}, {"frequency_penalty", 0},
	} {
		if value := root.Get(option.field); value.Type != gjson.Null && (value.Type != gjson.Number || value.Num != option.defaultValue) {
			return fmt.Errorf("Plan Chat does not support non-default %s", option.field)
		}
	}
	if prediction := root.Get("prediction"); prediction.Type != gjson.Null {
		return fmt.Errorf("%s is unsupported for managed Codex Chat", planOptionMemberPath(prediction, "prediction", "content"))
	}
	for _, field := range []string{"functions", "function_call", "seed", "prompt_cache_retention", "safety_identifier", "web_search_options"} {
		if root.Get(field).Type != gjson.Null {
			return fmt.Errorf("Plan Chat does not support %s", field)
		}
	}
	for _, field := range []string{"metadata", "logit_bias"} {
		if value := root.Get(field); value.Type != gjson.Null && (!value.IsObject() || len(value.Map()) > 0) {
			return fmt.Errorf("Plan Chat does not support %s", field)
		}
	}
	if stop := root.Get("stop"); stop.Type != gjson.Null && (!stop.IsArray() || len(stop.Array()) > 0) {
		return fmt.Errorf("Plan Chat does not support stop")
	}
	if store := root.Get("store"); store.Type != gjson.Null && store.Type != gjson.False {
		return fmt.Errorf("Plan Chat only supports store=false")
	}
	return nil
}

func planChatText(root gjson.Result) (map[string]any, error) {
	text := map[string]any{}
	if verbosity := root.Get("verbosity"); verbosity.Type != gjson.Null {
		switch verbosity.String() {
		case "low", "medium", "high":
			text["verbosity"] = verbosity.String()
		default:
			return nil, fmt.Errorf("verbosity must be low, medium or high")
		}
	}
	format := root.Get("response_format")
	if format.Type == gjson.Null {
		return text, nil
	}
	formatType := format.Get("type").String()
	converted := map[string]any{"type": formatType}
	switch formatType {
	case "text", "json_object":
	case "json_schema":
		schema := format.Get("json_schema")
		if schema.Get("name").Type != gjson.String || schema.Get("name").String() == "" || !schema.Get("schema").IsObject() {
			return nil, fmt.Errorf("response_format.json_schema requires a name and a schema object")
		}
		for _, field := range []string{"name", "description", "schema", "strict"} {
			if value := schema.Get(field); value.Type != gjson.Null {
				converted[field] = json.RawMessage(value.Raw)
			}
		}
	default:
		return nil, fmt.Errorf("unsupported response_format.type %q", formatType)
	}
	text["format"] = converted
	return text, nil
}

func planChatMessages(messages []gjson.Result) ([]any, string, error) {
	input := make([]any, 0, len(messages))
	var instructions []string
	callOutputs := map[string]string{}
	for index, message := range messages {
		if !message.IsObject() {
			return nil, "", fmt.Errorf("messages[%d] must be an object", index)
		}
		role := message.Get("role").String()
		for field, value := range message.Map() {
			switch field {
			case "name":
				return nil, "", fmt.Errorf("messages[%d].name is unsupported for managed Codex Chat", index)
			case "annotations":
				if role != "assistant" {
					return nil, "", fmt.Errorf("message.annotations requires an assistant message")
				}
			case "audio":
				path := fmt.Sprintf("messages[%d].audio", index)
				if role != "assistant" {
					return nil, "", fmt.Errorf("%s requires an assistant message", path)
				}
				if value.Type != gjson.Null {
					return nil, "", fmt.Errorf("%s is unsupported for managed Codex Chat", planOptionMemberPath(value, path, "id"))
				}
			case "function_call":
				if role != "assistant" || value.Type != gjson.Null {
					return nil, "", fmt.Errorf("messages[%d].function_call is unsupported for managed Codex Chat", index)
				}
			}
		}
		content := message.Get("content")
		if role == "system" && index == len(instructions) {
			instruction, err := planChatInstruction(content)
			if err != nil {
				return nil, "", err
			}
			instructions = append(instructions, instruction)
			continue
		}
		if role == "tool" {
			callID := message.Get("tool_call_id").String()
			if callID == "" || content.Type == gjson.Null {
				return nil, "", fmt.Errorf("tool results require tool_call_id and text content")
			}
			output, err := planChatMessageContent(content, "tool", gjson.Result{})
			if err != nil {
				return nil, "", err
			}
			outputType := callOutputs[callID]
			if outputType == "" {
				outputType = "function_call_output"
			}
			input = append(input, map[string]any{"type": outputType, "call_id": callID, "output": output})
			delete(callOutputs, callID)
			continue
		}
		switch role {
		case "system":
			// Plan uses developer for instructions that occur within the conversation.
			role = "developer"
		case "user", "assistant", "developer":
		default:
			return nil, "", fmt.Errorf("unsupported Plan Chat role %q", role)
		}
		converted, err := planChatMessageContent(content, role, message.Get("refusal"))
		if err != nil {
			return nil, "", err
		}
		if converted != nil {
			input = append(input, map[string]any{"role": role, "content": converted})
		}
		if calls := message.Get("tool_calls"); calls.Type != gjson.Null {
			if role != "assistant" || !calls.IsArray() {
				return nil, "", fmt.Errorf("tool_calls require an assistant array")
			}
			for _, call := range calls.Array() {
				translated, outputType, errCall := planChatHistoryCall(call)
				if errCall != nil {
					return nil, "", errCall
				}
				callOutputs[translated["call_id"]] = outputType
				input = append(input, translated)
			}
		}
	}
	return input, strings.Join(instructions, "\n\n"), nil
}

func planChatInstruction(content gjson.Result) (string, error) {
	if content.Type == gjson.String {
		return content.String(), nil
	}
	if !content.IsArray() {
		return "", fmt.Errorf("system content must be a string or text array")
	}
	var instruction strings.Builder
	for _, part := range content.Array() {
		if part.Get("type").String() != "text" || part.Get("text").Type != gjson.String {
			return "", fmt.Errorf("system content must contain text")
		}
		if part.Get("prompt_cache_breakpoint").Type != gjson.Null {
			return "", fmt.Errorf("Plan Chat does not support prompt_cache_breakpoint")
		}
		instruction.WriteString(part.Get("text").String())
	}
	return instruction.String(), nil
}

func planChatMessageContent(content gjson.Result, role string, refusal gjson.Result) (any, error) {
	if refusal.Type != gjson.Null && (role != "assistant" || refusal.Type != gjson.String) {
		return nil, fmt.Errorf("message.refusal must be an assistant string")
	}
	if refusal.Type == gjson.Null && content.Type == gjson.String {
		return content.String(), nil
	}
	if refusal.Type == gjson.Null && content.Type == gjson.Null && role == "assistant" {
		return nil, nil
	}
	textType := "input_text"
	if role == "assistant" {
		textType = "output_text"
	}
	var parts []map[string]string
	hasRefusal := false
	switch {
	case content.Type == gjson.String && role == "assistant":
		parts = append(parts, map[string]string{"type": textType, "text": content.String()})
	case content.IsArray():
		parts = make([]map[string]string, 0, len(content.Array()))
		for _, part := range content.Array() {
			switch part.Get("type").String() {
			case "text":
				if part.Get("text").Type != gjson.String {
					return nil, fmt.Errorf("message text content requires a string")
				}
				if part.Get("prompt_cache_breakpoint").Type != gjson.Null {
					return nil, fmt.Errorf("Plan Chat does not support prompt_cache_breakpoint")
				}
				parts = append(parts, map[string]string{"type": textType, "text": part.Get("text").String()})
			case "image_url":
				if role != "user" {
					return nil, fmt.Errorf("image_url content requires a user message")
				}
				image, err := planChatImageContent(part)
				if err != nil {
					return nil, err
				}
				parts = append(parts, image)
			case "refusal":
				if role != "assistant" || part.Get("refusal").Type != gjson.String {
					return nil, fmt.Errorf("refusal content requires an assistant string")
				}
				parts = append(parts, map[string]string{"type": "refusal", "refusal": part.Get("refusal").String()})
				hasRefusal = true
			default:
				return nil, fmt.Errorf("unsupported Plan Chat content type %q", part.Get("type").String())
			}
		}
	case content.Type == gjson.Null && role == "assistant":
	default:
		return nil, fmt.Errorf("unsupported Plan Chat content")
	}
	if refusal.Type == gjson.String && !hasRefusal {
		parts = append(parts, map[string]string{"type": "refusal", "refusal": refusal.String()})
	}
	return parts, nil
}

func planChatImageContent(part gjson.Result) (map[string]string, error) {
	const path = "message.content.image_url"
	if part.Get("prompt_cache_breakpoint").Type != gjson.Null {
		return nil, fmt.Errorf("Plan Chat does not support prompt_cache_breakpoint")
	}
	image := part.Get("image_url")
	if err := validateCodexObject(image, path); err != nil {
		return nil, err
	}
	if image.Get("file_id").Type != gjson.Null || part.Get("file_id").Type != gjson.Null {
		return nil, fmt.Errorf("%s: Plan does not support image file_id", path)
	}
	imageURL, detail := image.Get("url"), image.Get("detail")
	if err := validatePlanImageURL(imageURL, path+".url"); err != nil {
		return nil, err
	}
	if err := validatePlanImageDetail(detail, path+".detail"); err != nil {
		return nil, err
	}
	converted := map[string]string{"type": "input_image", "image_url": imageURL.Str}
	if detail.Exists() {
		converted["detail"] = detail.Str
	}
	return converted, nil
}

func planChatHistoryCall(call gjson.Result) (map[string]string, string, error) {
	callID := call.Get("id").String()
	toolType := call.Get("type").String()
	valueField, itemType := "arguments", "function_call"
	switch toolType {
	case "function":
	case "custom":
		valueField, itemType = "input", "custom_tool_call"
	default:
		return nil, "", fmt.Errorf("unsupported message.tool_calls type %q", toolType)
	}
	name := call.Get(toolType + ".name")
	if call.Get("id").Type != gjson.String || callID == "" || name.Type != gjson.String || name.String() == "" {
		return nil, "", fmt.Errorf("message.tool_calls require an id and a name")
	}
	value := call.Get(toolType + "." + valueField)
	if value.Type != gjson.String {
		return nil, "", fmt.Errorf("message.tool_calls.%s.%s must be a string", toolType, valueField)
	}
	return map[string]string{"type": itemType, "call_id": callID, "name": name.String(), valueField: value.String()}, itemType + "_output", nil
}

func planChatTools(tools gjson.Result, stream bool) ([]map[string]any, error) {
	if tools.Type == gjson.Null {
		return nil, nil
	}
	if !tools.IsArray() {
		return nil, fmt.Errorf("tools must be an array")
	}
	var out []map[string]any
	seen := map[string]bool{}
	for i, tool := range tools.Array() {
		toolType := tool.Get("type").String()
		var fields []string
		switch toolType {
		case "function":
			fields = []string{"description", "parameters", "strict"}
		case "custom":
			if stream {
				path := fmt.Sprintf("tools[%d].custom", i)
				if tool.Get("custom.format.type").Str == "grammar" {
					path += ".format.grammar"
				}
				return nil, fmt.Errorf("%s is unsupported with stream=true", path)
			}
			fields = []string{"description", "format"}
		default:
			return nil, fmt.Errorf("tools[%d].type is unsupported for managed Codex Chat", i)
		}
		declaration := tool.Get(toolType)
		name := declaration.Get("name")
		if name.Type != gjson.String || name.String() == "" || seen[name.String()] {
			return nil, fmt.Errorf("tool names must be nonempty and unique")
		}
		seen[name.String()] = true
		definition := map[string]any{"type": toolType, "name": name.String()}
		if toolType == "function" {
			// Responses may normalize an omitted strict schema. Chat defaults to best effort.
			definition["strict"] = false
			definition["parameters"] = nil
		}
		for _, field := range fields {
			if value := declaration.Get(field); value.Type != gjson.Null {
				definition[field] = json.RawMessage(value.Raw)
			}
		}
		out = append(out, definition)
	}
	return out, nil
}

func planChatToolChoice(choice gjson.Result, stream bool) (any, error) {
	if choice.Type == gjson.String {
		switch choice.String() {
		case "none", "auto", "required":
			return choice.String(), nil
		}
	}
	if choice.Get("type").String() != "allowed_tools" {
		return planChatNamedToolChoice(choice, stream)
	}
	allowed := choice.Get("allowed_tools")
	mode := allowed.Get("mode").String()
	tools := allowed.Get("tools")
	if (mode != "auto" && mode != "required") || !tools.IsArray() {
		return nil, fmt.Errorf("tool_choice.allowed_tools requires a mode of auto or required and a list of tools")
	}
	converted := make([]map[string]string, 0, len(tools.Array()))
	for _, tool := range tools.Array() {
		named, err := planChatNamedToolChoice(tool, stream)
		if err != nil {
			return nil, err
		}
		converted = append(converted, named)
	}
	return map[string]any{"type": "allowed_tools", "mode": mode, "tools": converted}, nil
}

func planChatNamedToolChoice(choice gjson.Result, stream bool) (map[string]string, error) {
	toolType := choice.Get("type").String()
	name := choice.Get(toolType + ".name")
	if (toolType != "function" && toolType != "custom") || name.Type != gjson.String || name.String() == "" {
		return nil, fmt.Errorf("tool_choice.type or tool name is unsupported for managed Codex Chat")
	}
	if toolType == "custom" && stream {
		return nil, fmt.Errorf("Plan Chat does not support custom tool_choice with stream=true")
	}
	return map[string]string{"type": toolType, "name": name.String()}, nil
}
