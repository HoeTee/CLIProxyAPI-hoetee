package helps

import (
	"strings"
	"testing"

	gjson "github.com/MoeForge/moego/ojson"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v7/sdk/translator"
)

func planTestTarget(model string, source sdktranslator.Format) PlanRequestContext {
	return PlanRequestContext{Upstream: PlanUpstreamMonitoredOAuth, Model: model, Source: source}
}

func TestPlanFinalPayloadUsesSelectedTarget(t *testing.T) {
	const final = `{ "model":"upstream-model", "store":false, "stream":true, "input":[], "top_logprobs":3 }`
	body := []byte(final)
	chat := planTestTarget("upstream-model", sdktranslator.FormatOpenAI)
	if err := ValidatePlanPayloadRules(body, chat); err != nil {
		t.Fatal(err)
	}
	responses := planTestTarget(chat.Model, sdktranslator.FormatOpenAIResponse)
	if err := ValidatePlanPayloadRules(body, responses); err == nil || !strings.Contains(err.Error(), "top_logprobs") {
		t.Fatalf("expected native Responses to reject top_logprobs, got %v", err)
	}
	next := planTestTarget("other-upstream-model", chat.Source)
	if err := ValidatePlanPayloadRules(body, next); err == nil || !strings.Contains(err.Error(), "selected Plan model") {
		t.Fatalf("expected the next model to reject the previous payload, got %v", err)
	}
	if string(body) != final {
		t.Fatal("final payload validation changed the request bytes")
	}
}

func TestPlanUnverifiedCapabilitiesStayDisabled(t *testing.T) {
	for _, upstream := range []PlanUpstream{PlanUpstreamOfficialPlanSession, PlanUpstreamMonitoredOAuth} {
		for _, source := range []sdktranslator.Format{sdktranslator.FormatOpenAI, sdktranslator.FormatOpenAIResponse} {
			target := PlanRequestContext{Upstream: upstream, Model: "unverified-fixture-model", Source: source}
			if target.Supports(PlanCapabilityInlineFile, PlanPositionMessageContent) ||
				target.Supports(PlanCapabilityInlineFile, PlanPositionToolOutput) ||
				target.Supports(PlanCapabilityContextManagement, PlanPositionRequest) {
				t.Errorf("unverified target %+v has an opt-in capability", target)
			}
		}
	}
}

func TestPlanChatAdaptationPreservesToolHistory(t *testing.T) {
	raw := []byte(`{"model":"gpt-6.1-sol","messages":[{"role":"system","content":"Follow these instructions"},{"role":"user","content":"Check weather"},{"role":"assistant","content":null,"tool_calls":[{"id":"call1","type":"function","function":{"name":"weather","arguments":"{\"city\":\"北京\"}"}}]},{"role":"tool","tool_call_id":"call1","content":"sunny"}],"tools":[{"type":"function","function":{"name":"weather","description":"weather lookup","parameters":{"type":"object"},"strict":true}}],"parallel_tool_calls":false,"reasoning_effort":"high","stream":false}`)
	out, err := PreparePlanRequest(raw, planTestTarget("gpt-6.1-sol", "openai"))
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"model": "gpt-6.1-sol", "input.0.role": "developer", "input.0.content": "Follow these instructions", "input.1.role": "user", "input.2.type": "function_call", "input.2.call_id": "call1", "input.2.name": "weather", "input.3.type": "function_call_output", "input.3.output": "sunny", "tools.0.type": "function", "tools.0.name": "weather", "reasoning.effort": "high"} {
		if got := gjson.GetBytes(out, key).String(); got != want {
			t.Fatalf("%s = %q, want %q", key, got, want)
		}
	}
	if gjson.GetBytes(out, "instructions").Exists() {
		t.Fatalf("leading system message should map to developer input item rather than instructions: %s", out)
	}
	if gjson.GetBytes(out, "store").Bool() || !gjson.GetBytes(out, "stream").Bool() || gjson.GetBytes(out, "parallel_tool_calls").Bool() {
		t.Fatal("store, stream or explicit parallel setting changed")
	}
}

func TestPlanResponsesPreviewRequirements(t *testing.T) {
	for _, raw := range []string{`{"model":"m","input":[],"stream":false,"store":false}`, `{"model":"m","input":[],"stream":true,"store":true}`, `{"model":"m","input":"text","stream":true,"store":false}`, `{"model":"m","input":[{"role":"system","content":"x"}],"stream":true,"store":false}`, `{"model":"m","input":[],"stream":true,"store":false,"tools":[{"type":"tool_search"}]}`} {
		if _, err := PreparePlanRequest([]byte(raw), planTestTarget("m", "openai-response")); err == nil {
			t.Fatalf("unsupported request accepted: %s", raw)
		}
	}
	if _, err := PreparePlanRequest([]byte(`{"model":"m","input":[],"stream":true,"store":false}`), planTestTarget("m", "openai-response")); err != nil {
		t.Fatal(err)
	}
}

func TestPlanResponsesSearchSendsApproximateTypeOnly(t *testing.T) {
	raw := []byte(`{"model":"m","store":false,"stream":true,"request_country":"CN","tools":[{"type":"web_search"},{"type":"web_search","user_location":{"type":"approximate","city":"Shanghai","region":"Shanghai","country":"CN","timezone":"Asia/Shanghai","extension":"sensitive"}}],"input":[{"type":"additional_tools","role":"developer","tools":[{"type":"web_search","user_location":null}]}]}`)
	out, err := PreparePlanRequest(raw, planTestTarget("m", "openai-response"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"tools.0.user_location", "tools.1.user_location", "input.0.tools.0.user_location"} {
		if got := gjson.GetBytes(out, path).Raw; got != `{"type":"approximate"}` {
			t.Errorf("%s = %s", path, got)
		}
	}
	if gjson.GetBytes(out, "request_country").Exists() {
		t.Error("request_country reached public Responses")
	}
}

func TestPlanDropsUnknownTopLevelFields(t *testing.T) {
	for _, tc := range []struct {
		source sdktranslator.Format
		raw    string
		drop   []string
	}{
		{
			source: "openai",
			raw:    `{"model":"public-sol","messages":[{"role":"user","content":"Hello"}],"max_tokens":64,"temperature":1,"top_p":1,"max_completion_tokens":32,"metadata":{},"unknown_vendor_field":{"value":true}}`,
			drop:   []string{"temperature", "top_p", "max_completion_tokens", "metadata", "unknown_vendor_field"},
		},
		{
			source: "openai-response",
			raw:    `{"model":"public-sol","input":[{"role":"user","content":"Hello"}],"stream":true,"store":false,"max_output_tokens":32,"previous_response_id":"old","unknown_vendor_field":{"value":true}}`,
			drop:   []string{"previous_response_id", "unknown_vendor_field"},
		},
	} {
		t.Run(tc.source.String(), func(t *testing.T) {
			out, err := PreparePlanRequest([]byte(tc.raw), planTestTarget("gpt-6.2-sol", tc.source))
			if err != nil {
				t.Fatal(err)
			}
			for _, field := range tc.drop {
				if gjson.GetBytes(out, field).Exists() {
					t.Errorf("forwarded unrecognized field %q: %s", field, out)
				}
			}
			if gjson.GetBytes(out, "model").String() != "gpt-6.2-sol" ||
				gjson.GetBytes(out, "input.0.content").String() != "Hello" ||
				gjson.GetBytes(out, "max_output_tokens").Int() != 32 {
				t.Fatalf("known fields changed: %s", out)
			}
		})
	}
}

func TestPlanChatImageValidation(t *testing.T) {
	for _, tc := range []struct{ name, role, part, want string }{
		{"non-user image", "assistant", `{"type":"image_url","image_url":{"url":"https://example.org/diagram.png"}}`, "user message"},
		{"missing URL", "user", `{"type":"image_url","image_url":{"extension":[]}}`, "image_url.url"},
		{"invalid URL type", "user", `{"type":"image_url","image_url":{"url":123}}`, "image_url.url"},
		{"external file reference", "user", `{"type":"image_url","image_url":{"file_id":"file-image"}}`, "file_id"},
		{"unrecognized detail", "user", `{"type":"image_url","image_url":{"url":"https://example.org/diagram.png","detail":"medium"}}`, "image_url.detail"},
		{"known unsupported caching", "user", `{"type":"image_url","image_url":{"url":"https://example.org/diagram.png"},"prompt_cache_breakpoint":{"mode":"explicit"}}`, "prompt_cache_breakpoint"},
		{"unknown content type", "user", `{"type":"client_attachment","attachment":[]}`, "client_attachment"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"messages":[{"role":"` + tc.role + `","content":[` + tc.part + `]}]}`)
			if _, err := PreparePlanRequest(body, planTestTarget("m", "openai")); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected an error naming %q, got %v", tc.want, err)
			}
		})
	}
}

func TestPlanResponsesImagePreparation(t *testing.T) {
	const prefix = `{"model":"m","store":false,"stream":true,"input":[{"role":"user","content":[{"type":"input_text","text":"read diagram"},`
	const suffix = `,{"type":"input_text","text":"summarize"}]}]}`
	const inlineImage = `{"type":"input_image","image_url":"data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jR+kAAAAASUVORK5CYII=","detail":"original"}`
	withUnknown := strings.TrimSuffix(inlineImage, `}`) + `,"file_id":null,"vendor.extension":{"nested":[1]}}`
	request := []byte(prefix + withUnknown + suffix)
	payload, err := PreparePlanRequest(request, planTestTarget("m", "openai-response"))
	if err != nil {
		t.Fatal(err)
	}
	content := gjson.GetBytes(payload, "input.0.content")
	if content.Get("0.text").Str != "read diagram" || content.Get("1").Raw != inlineImage || content.Get("2.text").Str != "summarize" {
		t.Fatalf("normalization changed content or sent an unknown image field: %s", content.Raw)
	}
	if err := ValidatePlanPayloadRules(payload, planTestTarget("m", sdktranslator.FormatOpenAIResponse)); err != nil {
		t.Fatalf("final validation rejected the normalized image: %v", err)
	}
	if err := ValidatePlanPayloadRules(request, planTestTarget("m", sdktranslator.FormatOpenAIResponse)); err == nil || !strings.Contains(err.Error(), "vendor.extension") {
		t.Fatalf("final validation accepted an unknown image field: %v", err)
	}
	for _, tc := range []struct{ name, part, want string }{
		{"invalid base64", `{"type":"input_image","image_url":"data:image/png;base64,***"}`, "image_url"},
		{"invalid media type", `{"type":"input_image","image_url":"data:text/plain;base64,AA=="}`, "image_url"},
		{"local URL", `{"type":"input_image","image_url":"file:///tmp/image.png"}`, "image_url"},
		{"file reference with URL", `{"type":"input_image","image_url":"https://example.org/diagram.png","file_id":"file-image"}`, "file_id"},
		{"invalid detail type", `{"type":"input_image","image_url":"https://example.org/diagram.png","detail":123}`, "detail"},
		{"invalid cache breakpoint", `{"type":"input_image","image_url":"https://example.org/diagram.png","prompt_cache_breakpoint":{}}`, "prompt_cache_breakpoint"},
		{"unsupported media type", `{"type":"input_audio","audio_url":"https://example.org/clip.mp3"}`, "input_audio"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(prefix + tc.part + suffix)
			if _, err := PreparePlanRequest(body, planTestTarget("m", "openai-response")); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("initial validation expected an error naming %q, got %v", tc.want, err)
			}
			if err := ValidatePlanPayloadRules(body, planTestTarget("m", sdktranslator.FormatOpenAIResponse)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("final validation expected an error naming %q, got %v", tc.want, err)
			}
		})
	}
}

func TestPlanChatFunctionToolsUseResponsesFunctionChoiceContract(t *testing.T) {
	out, err := PreparePlanRequest([]byte(`{"model":"personal-gpt-6.1-sol","messages":[{"role":"user","content":"Use the lookup tool"}],"tools":[{"type":"function","function":{"name":"lookup","description":"Look up one fact","parameters":{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}}}],"tool_choice":{"type":"function","function":{"name":"lookup"}},"reasoning_effort":"low"}`), planTestTarget("gpt-6.1-sol", "openai"))
	if err != nil {
		t.Fatal(err)
	}
	if gjson.GetBytes(out, "tools.0.description").String() == "" {
		t.Fatal("upstream function declaration lost its description")
	}
	if gjson.GetBytes(out, "tools.0.description").String() != "Look up one fact" || gjson.GetBytes(out, "tool_choice.namespace").Exists() || gjson.GetBytes(out, "tool_choice.name").String() != "lookup" || gjson.GetBytes(out, "reasoning.effort").String() != "low" {
		t.Fatal("tool schema, selection or canonical reasoning was lost")
	}
}
func TestPlanChatMapsMaxTokens(t *testing.T) {
	out, err := PreparePlanRequest([]byte(`{"messages":[],"max_tokens":32}`), planTestTarget("gpt-6.2-sol", "openai"))
	if err != nil {
		t.Fatal(err)
	}
	if gjson.GetBytes(out, "max_output_tokens").Int() != 32 || gjson.GetBytes(out, "max_tokens").Exists() {
		t.Fatalf("unexpected token limit mapping: %s", out)
	}
	for _, limit := range []string{`0`, `-1`, `1.5`, `"32"`} {
		if _, err := PreparePlanRequest([]byte(`{"messages":[],"max_tokens":`+limit+`}`), planTestTarget("gpt-6.2-sol", "openai")); err == nil {
			t.Errorf("accepted invalid max_tokens %s", limit)
		}
	}
}

func TestPlanChatOfficialRequestFields(t *testing.T) {
	raw := []byte(`{
	  "messages":[
	    {"role":"system","content":[{"type":"text","text":"leading "},{"type":"text","text":"instruction"}]},
	    {"role":"developer","content":"developer rule"},
	    {"role":"user","content":"question"},
	    {"role":"system","content":"later rule"},
	    {"role":"assistant","content":null,"refusal":"declined","tool_calls":null}
	  ],
	  "max_tokens":120,"max_completion_tokens":32,"verbosity":"low",
	  "response_format":{"type":"json_schema","json_schema":{"name":"example","description":"shape","schema":{"type":"object"},"strict":true}},
	  "logprobs":true,"top_logprobs":3,"stream":true,"stream_options":{"include_usage":true,"include_obfuscation":false},
	  "temperature":1,"top_p":1,"n":1,"modalities":["text"],"service_tier":"auto","store":false
	}`)
	out, err := PreparePlanRequest(raw, planTestTarget("gpt-6.2-sol", "openai"))
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"max_output_tokens": "32", "text.verbosity": "low",
		"text.format.type": "json_schema", "text.format.name": "example", "text.format.description": "shape",
		"text.format.schema.type": "object", "text.format.strict": "true",
		"input.0.role": "developer", "input.0.content.0.type": "input_text", "input.0.content.0.text": "leading ",
		"input.0.content.1.type": "input_text", "input.0.content.1.text": "instruction",
		"input.1.role": "developer", "input.1.content": "developer rule", "input.2.role": "user",
		"input.3.role": "developer", "input.3.content": "later rule", "input.4.role": "assistant",
		"input.4.content.0.type": "refusal", "input.4.content.0.refusal": "declined",
		"include.0": "message.output_text.logprobs", "top_logprobs": "3",
	} {
		if got := gjson.GetBytes(out, path).String(); got != want {
			t.Errorf("%s = %q, want %q; payload: %s", path, got, want, out)
		}
	}
	for _, path := range []string{"instructions", "max_completion_tokens", "max_tokens", "response_format", "stream_options", "temperature", "top_p", "service_tier", "n", "modalities"} {
		if gjson.GetBytes(out, path).Exists() {
			t.Errorf("%s leaked to Responses: %s", path, out)
		}
	}
}

func TestPlanChatPreservesOfficialCustomToolsAndAllowedChoice(t *testing.T) {
	raw := []byte(`{
	  "messages":[{"role":"user","content":"tool history"},
	    {"role":"assistant","tool_calls":[{"type":"custom","id":"call_custom","custom":{"name":"write","input":"raw"}}]},
	    {"role":"tool","tool_call_id":"call_custom","content":[{"type":"text","text":"a"},{"type":"text","text":"b"}]}
	  ],
	  "tools":[{"type":"function","function":{"name":"lookup"}},
	    {"type":"custom","custom":{"name":"write","format":{"type":"grammar","grammar":{"syntax":"regex","definition":"[a-z]+"}}}}],
	  "tool_choice":{"type":"allowed_tools","allowed_tools":{"mode":"required","tools":[{"type":"function","function":{"name":"lookup"}},{"type":"custom","custom":{"name":"write"}}]}}
	}`)
	out, err := PreparePlanRequest(raw, planTestTarget("gpt-6.2-sol", "openai"))
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"input.1.type": "custom_tool_call", "input.1.call_id": "call_custom", "input.1.input": "raw",
		"input.2.type": "custom_tool_call_output", "input.2.call_id": "call_custom", "input.2.output.1.text": "b",
		"tools.0.strict": "false", "tools.1.type": "custom", "tools.1.format.grammar.definition": "[a-z]+",
		"tool_choice.type": "allowed_tools", "tool_choice.mode": "required",
		"tool_choice.tools.0.name": "lookup", "tool_choice.tools.1.name": "write",
	} {
		if got := gjson.GetBytes(out, path).String(); got != want {
			t.Errorf("%s = %q, want %q; payload: %s", path, got, want, out)
		}
	}
	if parameters := gjson.GetBytes(out, "tools.0.parameters"); !parameters.Exists() || parameters.Type != gjson.Null {
		t.Errorf("parameterless Chat function should declare null Responses parameters: %s", out)
	}
}

func TestPlanChatNamesUnsupportedOfficialOptions(t *testing.T) {
	for _, tc := range []struct{ fields, want string }{
		{`"n":2`, "n"},
		{`"temperature":0.1`, "temperature"},
		{`"top_p":0.5`, "top_p"},
		{`"stop":["stop"]`, "stop"},
		{`"store":true`, "store"},
		{`"modalities":["text","audio"]`, "modalities"},
		{`"logprobs":false,"top_logprobs":1`, "top_logprobs"},
		{`"logprobs":true,"top_logprobs":21`, "top_logprobs"},
		{`"response_format":{"type":"json_schema","json_schema":{"name":"no_schema"}}`, "response_format.json_schema"},
		{`"stream":true,"tools":[{"type":"custom","custom":{"name":"write"}}]`, "custom"},
		{`"stream":true,"tool_choice":{"type":"custom","custom":{"name":"write"}}`, "tool_choice"},
	} {
		if _, err := PreparePlanRequest([]byte(`{"messages":[],`+tc.fields+`}`), planTestTarget("gpt-6.2-sol", "openai")); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("expected an error naming %q for %s, got %v", tc.want, tc.fields, err)
		}
	}
}

func TestPlanChatMapsJSONModeAndNullableSettings(t *testing.T) {
	out, err := PreparePlanRequest([]byte(`{"messages":[],"max_completion_tokens":null,"max_tokens":32,"reasoning_effort":null,"stream_options":null,"service_tier":null,"response_format":{"type":"json_object"}}`), planTestTarget("m", "openai"))
	if err != nil {
		t.Fatal(err)
	}
	if gjson.GetBytes(out, "text.format.type").String() != "json_object" || gjson.GetBytes(out, "max_output_tokens").Int() != 32 {
		t.Fatalf("JSON mode or fallback token limit was lost: %s", out)
	}
}
