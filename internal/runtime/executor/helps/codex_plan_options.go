package helps

import (
	"fmt"

	"github.com/MoeForge/moego/json"
	"github.com/MoeForge/moego/ojson"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v7/sdk/translator"
)

func validatePlanResponsesOptions(root ojson.Result, target PlanRequestContext) error {
	if err := validatePlanModeration(root.Get("moderation")); err != nil {
		return err
	}
	if err := validatePlanAudioOptions(root); err != nil {
		return err
	}
	if conversation := root.Get("conversation"); conversation.Type != ojson.Null {
		if conversation.IsObject() {
			if id := conversation.Get("id"); id.Type != ojson.String || id.Str == "" {
				return fmt.Errorf("conversation.id must be a nonempty string")
			}
			return fmt.Errorf("conversation.id is unsupported for managed Codex; submit the complete history in input")
		}
		if conversation.Type != ojson.String || conversation.Str == "" {
			return fmt.Errorf("conversation must be a nonempty string or an object with an id")
		}
		return fmt.Errorf("conversation is unsupported for managed Codex; submit the complete history in input")
	}
	if previous := root.Get("previous_response_id"); previous.Type != ojson.Null && previous.Type != ojson.String {
		return fmt.Errorf("previous_response_id must be a string or null; submit the complete history in input")
	}
	if target.Upstream == PlanUpstreamOfficialPlanSession {
		for _, field := range []string{
			"max_output_tokens", "top_logprobs", "background", "max_tool_calls", "metadata",
			"multi_agent", "prompt", "prompt_cache_retention", "safety_identifier",
			"temperature", "top_p", "truncation", "user",
		} {
			if root.Get(field).Type != ojson.Null {
				return fmt.Errorf("%s is unsupported for official PlanSession", field)
			}
		}
	}
	if value := root.Get("max_output_tokens"); value.Type != ojson.Null && !planOptionInteger(value, 1) {
		return fmt.Errorf("max_output_tokens must be a positive integer")
	}
	if top := root.Get("top_logprobs"); target.Source == sdktranslator.FormatOpenAI && top.Type != ojson.Null {
		if err := validatePlanTopLogprobs(top); err != nil {
			return err
		}
	}
	if err := validatePlanSharedOptionTypes(root); err != nil {
		return err
	}
	if err := validatePlanResponsesSettings(root, target); err != nil {
		return err
	}
	return validatePlanResponsesToolChoice(root.Get("tool_choice"), (codexJSONPath{}).field("tool_choice"))
}

func validatePlanModeration(moderation ojson.Result) error {
	if moderation.Type == ojson.Null {
		return nil
	}
	if !moderation.IsObject() {
		return fmt.Errorf("moderation must be an object or null")
	}
	policy := moderation.Get("policy")
	if policy.Type != ojson.Null && !policy.IsObject() {
		return fmt.Errorf("moderation.policy must be an object or null")
	}
	for _, side := range []string{"input", "output"} {
		value := policy.Get(side)
		path := "moderation.policy." + side
		if value.Type == ojson.Null {
			continue
		}
		if !value.IsObject() {
			return fmt.Errorf("%s must be an object or null", path)
		}
		mode := value.Get("mode")
		if mode.Type != ojson.String || (mode.Str != "score" && mode.Str != "block") {
			return fmt.Errorf("%s.mode must be score or block", path)
		}
		return fmt.Errorf("%s.mode is unsupported for managed Codex", path)
	}
	return fmt.Errorf("moderation is unsupported for managed Codex")
}

func validatePlanAudioOptions(root ojson.Result) error {
	if audio := root.Get("audio"); audio.Type != ojson.Null {
		if !audio.IsObject() {
			return fmt.Errorf("audio must be an object or null")
		}
		return fmt.Errorf("%s is unsupported for managed Codex", planOptionMemberPath(audio, "audio", "voice", "format"))
	}
	if modalities := root.Get("modalities"); modalities.Type != ojson.Null {
		if !modalities.IsArray() {
			return fmt.Errorf("modalities must be an array or null")
		}
		values := modalities.Array()
		for i, value := range values {
			if value.Type != ojson.String || value.Str != "text" {
				return fmt.Errorf("modalities[%d] must be text; managed Codex does not support audio output", i)
			}
		}
		if len(values) != 1 {
			return fmt.Errorf("modalities must contain exactly one text modality")
		}
	}
	return nil
}

func planOptionMemberPath(value ojson.Result, path string, fields ...string) string {
	for _, field := range fields {
		if value.Get(field).Exists() {
			return path + "." + field
		}
	}
	return path
}

func planOptionInteger(value ojson.Result, minimum int) bool {
	var n int
	return value.Type == ojson.Number && json.Unmarshal([]byte(value.Raw), &n) == nil && n >= minimum
}

func validatePlanTopLogprobs(value ojson.Result) error {
	var count int
	if value.Type != ojson.Number || json.Unmarshal([]byte(value.Raw), &count) != nil || count < 0 || count > 20 {
		return fmt.Errorf("top_logprobs must be an integer from 0 to 20")
	}
	return nil
}

func validatePlanSharedOptionTypes(root ojson.Result) error {
	if value := root.Get("parallel_tool_calls"); value.Type != ojson.Null && value.Type != ojson.True && value.Type != ojson.False {
		return fmt.Errorf("parallel_tool_calls must be a boolean")
	}
	if value := root.Get("prompt_cache_key"); value.Type != ojson.Null && value.Type != ojson.String {
		return fmt.Errorf("prompt_cache_key must be a string or null")
	}
	return nil
}

func validatePlanResponsesSettings(root ojson.Result, target PlanRequestContext) error {
	for _, setting := range []struct {
		object, field string
		capability    PlanCapability
	}{
		{"image", "context_compression", PlanCapabilityImageContextCompression},
		{"stream_options", "include_obfuscation", PlanCapabilityStreamObfuscation},
	} {
		object := root.Get(setting.object)
		if object.Type == ojson.Null {
			continue
		}
		if err := validateCodexObject(object, setting.object); err != nil {
			return err
		}
		value := object.Get(setting.field)
		if !value.Exists() {
			continue
		}
		path := setting.object + "." + setting.field
		switch setting.capability {
		case PlanCapabilityImageContextCompression:
			if value.Type != ojson.String || (value.Str != "auto" && value.Str != "enabled" && value.Str != "disabled") {
				return fmt.Errorf("%s must be auto, enabled, or disabled", path)
			}
		case PlanCapabilityStreamObfuscation:
			if value.Type != ojson.True && value.Type != ojson.False {
				return fmt.Errorf("%s must be a boolean", path)
			}
		}
		if !target.Supports(setting.capability, PlanPositionRequest) {
			return fmt.Errorf("%s is unsupported for the selected managed Codex route and model", path)
		}
	}
	if entries := root.Get("context_management"); entries.Type != ojson.Null {
		if !entries.IsArray() || len(entries.Array()) == 0 {
			return fmt.Errorf("context_management must be a nonempty array or null")
		}
		for i, entry := range entries.Array() {
			path := (codexJSONPath{}).field("context_management").index(i)
			if err := validateCodexObject(entry, path.label); err != nil {
				return err
			}
			if kind := entry.Get("type"); kind.Type != ojson.String || kind.Str != "compaction" {
				return fmt.Errorf("%s.type must be compaction", path.label)
			}
			threshold := entry.Get("compact_threshold")
			if threshold.Type != ojson.Null && !planOptionInteger(threshold, 1000) {
				return fmt.Errorf("%s.compact_threshold must be an integer of at least 1000 or null", path.label)
			}
			if !target.Supports(PlanCapabilityContextManagement, PlanPositionRequest) {
				return fmt.Errorf("%s is unsupported for the selected managed Codex route and model",
					planOptionMemberPath(entry, path.label, "compact_threshold", "type"))
			}
		}
	}
	return validatePlanPromptCacheOptions(root.Get("prompt_cache_options"), target, true)
}

func validatePlanPromptCacheOptions(value ojson.Result, target PlanRequestContext, allowEmpty bool) error {
	if value.Type == ojson.Null {
		return nil
	}
	if err := validateCodexObject(value, "prompt_cache_options"); err != nil {
		return err
	}
	if allowEmpty && len(value.Map()) == 0 {
		return nil
	}
	if !target.Supports(PlanCapabilityPromptCacheOptions, PlanPositionRequest) {
		return fmt.Errorf("prompt_cache_options is unsupported for the selected managed Codex route and model")
	}
	return nil
}

func validatePlanResponsesToolChoice(choice ojson.Result, path codexJSONPath) error {
	if !choice.IsObject() {
		return nil
	}
	if err := validateCodexObject(choice, path.label); err != nil {
		return err
	}
	if choice.Get("type").Str == "allowed_tools" {
		mode := choice.Get("mode")
		if mode.Type != ojson.String || (mode.Str != "auto" && mode.Str != "required") {
			return fmt.Errorf("%s.mode must be auto or required", path.label)
		}
		tools := choice.Get("tools")
		if !tools.IsArray() {
			return fmt.Errorf("%s.tools must be an array", path.label)
		}
		for i, tool := range tools.Array() {
			toolPath := path.field("tools").index(i)
			if err := validateCodexObject(tool, toolPath.label); err != nil {
				return err
			}
			if err := validatePlanSelectedTool(tool, toolPath); err != nil {
				return err
			}
		}
		return nil
	}
	return validatePlanSelectedTool(choice, path)
}

func validatePlanSelectedTool(tool ojson.Result, path codexJSONPath) error {
	switch tool.Get("type").Str {
	case "function", "custom":
		if name := tool.Get("name"); name.Type != ojson.String || name.Str == "" {
			return fmt.Errorf("%s.name must be a nonempty string", path.label)
		}
	case "web_search", "web_search_preview", "web_search_preview_2025_03_11":
	default:
		return fmt.Errorf("%s.type is unsupported for managed Codex", path.label)
	}
	return nil
}
