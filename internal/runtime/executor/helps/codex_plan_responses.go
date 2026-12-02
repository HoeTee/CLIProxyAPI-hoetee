package helps

import (
	"fmt"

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

func preparePlanResponsesItems(doc *ojson.Doc, root ojson.Result) error {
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
			if item.Get("role").Str == "system" {
				return fmt.Errorf("%s.role: official Plan requires instructions or developer messages instead of system input items", path.label)
			}
			if err := validatePlanMessageContent(item.Get("content"), path.label+".content"); err != nil {
				return err
			}
		case "function_call", "function_call_output", "custom_tool_call", "custom_tool_call_output", "reasoning":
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

func validatePlanMessageContent(content ojson.Result, path string) error {
	if content.Type == ojson.String {
		return nil
	}
	if !content.IsArray() {
		return fmt.Errorf("%s must be text or a text array", path)
	}
	for i, part := range content.Array() {
		switch part.Get("type").Str {
		case "input_text", "output_text", "refusal":
		default:
			return fmt.Errorf("%s[%d].type: Plan media input type %q is unavailable until its billing contract is verified", path, i, part.Get("type").Str)
		}
	}
	return nil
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
