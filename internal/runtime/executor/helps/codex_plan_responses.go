package helps

import (
	"fmt"
	"slices"

	"github.com/MoeForge/moego/ojson"
)

type codexJSONPath struct {
	key   string
	label string
}

func (p codexJSONPath) field(field string) codexJSONPath {
	if p.key == "" {
		return codexJSONPath{ojson.Escape(field), field}
	}
	return codexJSONPath{p.key + "." + ojson.Escape(field), p.label + "." + field}
}

func (p codexJSONPath) index(index int) codexJSONPath {
	return codexJSONPath{fmt.Sprintf("%s.%d", p.key, index), fmt.Sprintf("%s[%d]", p.label, index)}
}

func validateCodexObject(value ojson.Result, path string) error {
	if !value.IsObject() {
		return fmt.Errorf("%s must be an object", path)
	}
	seen := make(map[string]bool)
	var err error
	value.ForEach(func(key, _ ojson.Result) bool {
		if seen[key.Str] {
			err = fmt.Errorf("%s contains duplicate field %q", path, key.Str)
			return false
		}
		seen[key.Str] = true
		return true
	})
	return err
}

func preparePlanResponsesItems(doc *ojson.Doc, root ojson.Result, target PlanRequestContext) error {
	media := planMediaValidation{target: target}
	for i, item := range root.Get("input").Array() {
		path := (codexJSONPath{}).field("input").index(i)
		if err := validateCodexObject(item, path.label); err != nil {
			return err
		}
		itemType := item.Get("type")
		if itemType.Exists() && itemType.Type != ojson.String {
			return fmt.Errorf("%s.type must be a string", path.label)
		}
		switch itemType.Str {
		case "", "message":
			role := item.Get("role").Str
			switch role {
			case "user", "developer", "assistant":
			case "system":
				return fmt.Errorf("%s.role: official Plan requires instructions or developer messages instead of system input items", path.label)
			default:
				return fmt.Errorf("%s.role must be user, developer, or assistant", path.label)
			}
			if err := rejectPlanMediaFields(item, path, "audio"); err != nil {
				return err
			}
			if err := preparePlanResponsesContent(doc, item.Get("content"), path.field("content"), role, PlanPositionMessageContent, &media); err != nil {
				return err
			}
		case "function_call_output", "custom_tool_call_output":
			callID := item.Get("call_id")
			if (itemType.Str == "custom_tool_call_output" || callID.Type != ojson.Null) &&
				(callID.Type != ojson.String || callID.Str == "") {
				return fmt.Errorf("%s.call_id must be a nonempty string", path.label)
			}
			if err := preparePlanResponsesContent(doc, item.Get("output"), path.field("output"), "", PlanPositionToolOutput, &media); err != nil {
				return err
			}
		case "function_call", "custom_tool_call", "reasoning":
		case "additional_tools":
			if err := preparePlanTools(doc, item.Get("tools"), path.field("tools"), false); err != nil {
				return err
			}
		case "web_search_call":
			if err := preparePlanSearchCall(doc, item, path); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s.type: unsupported Plan input item %q", path.label, itemType.Str)
		}
	}
	if tools := root.Get("tools"); tools.Exists() {
		return preparePlanTools(doc, tools, (codexJSONPath{}).field("tools"), false)
	}
	return nil
}

func preparePlanResponsesContent(doc *ojson.Doc, content ojson.Result, path codexJSONPath, role string, position PlanPosition, media *planMediaValidation) error {
	if content.Type == ojson.String {
		return nil
	}
	if !content.IsArray() {
		return fmt.Errorf("%s must be a string or an array of content items", path.label)
	}
	for i, part := range content.Array() {
		partPath := path.index(i)
		if err := validateCodexObject(part, partPath.label); err != nil {
			return err
		}
		partType := part.Get("type")
		if partType.Type != ojson.String {
			return fmt.Errorf("%s.type must be a string", partPath.label)
		}
		if err := media.validateBreakpoint(part, partPath, position); err != nil {
			return err
		}
		switch partType.Str {
		case "input_text", "output_text", "refusal":
			field := "text"
			if partType.Str != "input_text" && role != "assistant" {
				return fmt.Errorf("%s.type: %s requires an assistant message", partPath.label, partType.Str)
			}
			if partType.Str == "refusal" {
				field = "refusal"
			}
			if part.Get(field).Type != ojson.String {
				return fmt.Errorf("%s must be a string", partPath.field(field).label)
			}
		case "input_image", "input_file":
			if role != "user" && position != PlanPositionToolOutput {
				return fmt.Errorf("%s.type: %s requires a user message or tool result", partPath.label, partType.Str)
			}
			if partType.Str == "input_image" {
				if err := rejectPlanMediaFields(part, partPath, "file_id", "file_url"); err != nil {
					return err
				}
				if err := validatePlanImageURL(part.Get("image_url"), partPath.field("image_url").label); err != nil {
					return err
				}
				if err := validatePlanImageDetail(part.Get("detail"), partPath.field("detail").label); err != nil {
					return err
				}
				if err := preparePlanMediaFields(doc, part, partPath, "image_url", "detail"); err != nil {
					return err
				}
			} else {
				if err := media.validatePDF(part, partPath, position); err != nil {
					return err
				}
				if err := preparePlanMediaFields(doc, part, partPath, "filename", "file_data"); err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("%s.type: unsupported Plan content type %q", partPath.label, partType.Str)
		}
	}
	return nil
}

func preparePlanMediaFields(doc *ojson.Doc, part ojson.Result, path codexJSONPath, fields ...string) error {
	var err error
	part.ForEach(func(key, value ojson.Result) bool {
		if key.Str == "type" || key.Str == "prompt_cache_breakpoint" && value.Type != ojson.Null || slices.Contains(fields, key.Str) {
			return true
		}
		switch key.Str {
		case "file_id", "file_url", "detail", "prompt_cache_breakpoint":
			if doc == nil && value.Type == ojson.Null {
				return true
			}
		}
		fieldPath := path.field(key.Str)
		if doc == nil {
			err = fmt.Errorf("%s is an unsupported field", fieldPath.label)
		} else {
			err = doc.Delete(fieldPath.key)
		}
		return err == nil
	})
	return err
}

func preparePlanTools(doc *ojson.Doc, tools ojson.Result, path codexJSONPath, inNamespace bool) error {
	if !tools.IsArray() {
		return fmt.Errorf("%s must be an array", path.label)
	}
	for i, tool := range tools.Array() {
		toolPath := path.index(i)
		if err := validateCodexObject(tool, toolPath.label); err != nil {
			return err
		}
		toolType := tool.Get("type").Str
		if inNamespace && toolType != "function" && toolType != "custom" {
			return fmt.Errorf("%s.type: unsupported Plan namespace tool %q", toolPath.label, toolType)
		}
		switch toolType {
		case "function", "custom", "namespace":
			if name := tool.Get("name"); name.Type != ojson.String || name.Str == "" {
				return fmt.Errorf("%s.name must be a nonempty string", toolPath.label)
			}
		case "web_search":
			if err := cleanSearchLocation(doc, tool, toolPath, true); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s.type: unsupported Plan tool %q", toolPath.label, toolType)
		}
		for _, field := range []string{"parameters", "format"} {
			if value := tool.Get(field); value.Type != ojson.Null && !value.IsObject() {
				return fmt.Errorf("%s.%s must be an object or null", toolPath.label, field)
			}
		}
		if toolType == "namespace" {
			if err := preparePlanTools(doc, tool.Get("tools"), toolPath.field("tools"), true); err != nil {
				return err
			}
		}
	}
	return nil
}

func preparePlanSearchCall(doc *ojson.Doc, item ojson.Result, path codexJSONPath) error {
	if id := item.Get("id"); id.Type != ojson.String || id.Str == "" {
		return fmt.Errorf("%s.id must be a nonempty string", path.label)
	}
	switch item.Get("status").Str {
	case "in_progress", "searching", "completed", "failed", "incomplete":
	default:
		return fmt.Errorf("%s.status is invalid for a web_search_call", path.label)
	}
	if err := cleanSearchLocation(doc, item, path, false); err != nil {
		return err
	}
	if action := item.Get("action"); action.Type != ojson.Null {
		if err := validateCodexObject(action, path.label+".action"); err != nil {
			return err
		}
		switch action.Get("type").Str {
		case "search", "open_page", "find_in_page":
		default:
			return fmt.Errorf("%s.action.type is invalid for a web_search_call", path.label)
		}
		return cleanSearchLocation(doc, action, path.field("action"), false)
	}
	return nil
}

func cleanSearchLocation(doc *ojson.Doc, search ojson.Result, path codexJSONPath, typeOnly bool) error {
	location := search.Get("user_location")
	country := search.Get("request_country")
	if doc == nil {
		if country.Exists() {
			return fmt.Errorf("%s cannot be sent upstream", path.field("request_country").label)
		}
		if !location.Exists() {
			if typeOnly {
				return fmt.Errorf("%s must contain type approximate for upstream web search", path.field("user_location").label)
			}
			return nil
		}
		if typeOnly && location.IsObject() && len(location.Map()) == 1 && location.Get("type").Str == "approximate" &&
			validateCodexObject(location, path.field("user_location").label) == nil {
			return nil
		}
		return fmt.Errorf("%s contains unsupported upstream location", path.field("user_location").label)
	}
	if location.Type != ojson.Null && !location.IsObject() {
		return fmt.Errorf("%s must be an object or null", path.field("user_location").label)
	}
	if country.Exists() {
		_ = doc.Delete(path.field("request_country").key)
	}
	locationPath := path.field("user_location").key
	if typeOnly {
		return doc.SetRaw(locationPath, `{"type":"approximate"}`)
	}
	if location.Exists() {
		return doc.Delete(locationPath)
	}
	return nil
}
