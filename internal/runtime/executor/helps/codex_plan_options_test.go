package helps

import (
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v7/sdk/translator"
)

func TestPlanKnownOptionsOnBothRoutes(t *testing.T) {
	for _, route := range []struct {
		name     string
		upstream PlanUpstream
	}{
		{"official", PlanUpstreamOfficialPlanSession},
		{"monitored_oauth", PlanUpstreamMonitoredOAuth},
	} {
		for _, tc := range []struct {
			name, fields, path string
			chatFields         string
		}{
			{"moderation_type", `"moderation":true`, "moderation", `"moderation":true`},
			{"moderation_empty", `"moderation":{}`, "moderation", `"moderation":{}`},
			{"moderation_block", `"moderation":{"policy":{"input":{"mode":"block"}}}`, "moderation.policy.input.mode", `"moderation":{"policy":{"input":{"mode":"block"}}}`},
			{"moderation_score", `"moderation":{"policy":{"output":{"mode":"score"}}}`, "moderation.policy.output.mode", `"moderation":{"policy":{"output":{"mode":"score"}}}`},
			{"conversation_string", `"conversation":"conv_fixture"`, "conversation", ""},
			{"conversation_object", `"conversation":{"id":"conv_fixture"}`, "conversation.id", ""},
			{"conversation_bad_id", `"conversation":{"id":7}`, "conversation.id", ""},
			{"compression_type", `"image":[]`, "image", ""},
			{"compression_value", `"image":{"context_compression":"disabled"}`, "image.context_compression", ""},
			{"obfuscation_value", `"stream_options":{"include_obfuscation":false}`, "stream_options.include_obfuscation", ""},
			{"obfuscation_type", `"stream_options":{"include_obfuscation":"false"}`, "stream_options.include_obfuscation", `"stream_options":{"include_obfuscation":"false"}`},
			{"context_type", `"context_management":{}`, "context_management", ""},
			{"context_value", `"context_management":[{"type":"compaction","compact_threshold":5000}]`, "context_management[0].compact_threshold", ""},
			{"context_entry_type", `"context_management":[{"type":"other"}]`, "context_management[0].type", ""},
			{"cache_type", `"prompt_cache_options":[]`, "prompt_cache_options", `"prompt_cache_options":[]`},
			{"cache_value", `"prompt_cache_options":{"mode":"explicit"}`, "prompt_cache_options", `"prompt_cache_options":{"mode":"explicit"}`},
			{"audio", `"audio":{"voice":"alloy"}`, "audio.voice", `"audio":{"voice":"alloy"}`},
			{"modalities", `"modalities":["text","audio"]`, "modalities[1]", `"modalities":["text","audio"]`},
			{"hosted_tool", `"tools":[{"type":"file_search"}]`, "tools[0].type", `"tools":[{"type":"file_search"}]`},
			{"hosted_choice", `"tool_choice":{"type":"tool_search"}`, "tool_choice.type", `"tool_choice":{"type":"tool_search"}`},
			{"hosted_allowed_choice", `"tool_choice":{"type":"allowed_tools","mode":"required","tools":[{"type":"tool_search"}]}`, "tool_choice.tools[0].type", ""},
		} {
			t.Run(route.name+"/"+tc.name, func(t *testing.T) {
				target := PlanRequestContext{Upstream: route.upstream, Model: "fixture-model", Source: sdktranslator.FormatOpenAIResponse}
				raw := []byte(`{"model":"fixture-model","store":false,"stream":true,"input":[],` + tc.fields + `}`)
				_, err := PreparePlanRequest(raw, target)
				requirePlanOptionError(t, err, tc.path)
				requirePlanOptionError(t, ValidatePlanPayloadRules(raw, target), tc.path)
				if tc.chatFields != "" {
					target.Source = sdktranslator.FormatOpenAI
					_, err = PreparePlanRequest([]byte(`{"messages":[],`+tc.chatFields+`}`), target)
					requirePlanOptionError(t, err, tc.path)
				}
			})
		}
	}
}

func TestPlanKnownOptionsReplayAndChatCompatibility(t *testing.T) {
	for _, upstream := range []PlanUpstream{PlanUpstreamOfficialPlanSession, PlanUpstreamMonitoredOAuth} {
		target := PlanRequestContext{Upstream: upstream, Model: "fixture-model", Source: sdktranslator.FormatOpenAIResponse}
		const native = `{"model":"public-model","store":false,"stream":true,"input":[],"moderation":null,"conversation":null,"previous_response_id":"resp_fixture","context_management":null,"prompt_cache_options":{},"image":{"future_image_option":[[{}]]},"stream_options":null,"future_option":[{"arr":[[true]]}]}`
		nativeBody, err := PreparePlanRequest([]byte(native), target)
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"moderation", "conversation", "previous_response_id", "context_management", "prompt_cache_options", "image", "stream_options", "future_option"} {
			if ojson.GetBytes(nativeBody, path).Exists() {
				t.Errorf("normalized native payload contains %s", path)
			}
		}
		if err := ValidatePlanPayloadRules(nativeBody, target); err != nil {
			t.Fatal(err)
		}

		target.Source = sdktranslator.FormatOpenAI
		const chat = `{"messages":[{"role":"assistant","content":"text","audio":null,"extension":[[{}]]}],"moderation":null,"audio":null,"modalities":["text"],"stream":true,"stream_options":{"include_usage":true,"include_obfuscation":false,"extension":[[{}]]},"future_option":[[{}]]}`
		chatBody, err := PreparePlanRequest([]byte(chat), target)
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"moderation", "audio", "modalities", "stream_options", "future_option", "input.0.audio", "input.0.extension"} {
			if ojson.GetBytes(chatBody, path).Exists() {
				t.Errorf("adapted Chat payload contains %s", path)
			}
		}
		if err := ValidatePlanPayloadRules(chatBody, target); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPlanKnownOptionsOutputLimitsByRoute(t *testing.T) {
	const chat = `{"messages":[],"max_completion_tokens":32,"max_tokens":64,"logprobs":true,"top_logprobs":3}`
	const chatLimit = `{"messages":[],"max_completion_tokens":32,"max_tokens":64}`
	const chatFallback = `{"messages":[],"max_completion_tokens":null,"max_tokens":64}`
	const chatTop = `{"messages":[],"logprobs":true,"top_logprobs":0}`
	const native = `{"model":"fixture-model","store":false,"stream":true,"input":[],"max_output_tokens":32}`
	const nativeTop = `{"model":"fixture-model","store":false,"stream":true,"input":[],"top_logprobs":0}`
	const nullable = `{"model":"fixture-model","store":false,"stream":true,"input":[],"max_output_tokens":null,"top_logprobs":null}`

	target := PlanRequestContext{Upstream: PlanUpstreamOfficialPlanSession, Model: "fixture-model", Source: sdktranslator.FormatOpenAI}
	for _, tc := range []struct{ raw, path string }{
		{chatLimit, "max_completion_tokens"}, {chatFallback, "max_tokens"}, {chatTop, "top_logprobs"},
	} {
		_, err := PreparePlanRequest([]byte(tc.raw), target)
		requirePlanOptionError(t, err, tc.path)
	}
	for _, source := range []sdktranslator.Format{sdktranslator.FormatOpenAI, sdktranslator.FormatOpenAIResponse} {
		target.Source = source
		requirePlanOptionError(t, ValidatePlanPayloadRules([]byte(native), target), "max_output_tokens")
		requirePlanOptionError(t, ValidatePlanPayloadRules([]byte(nativeTop), target), "top_logprobs")
	}
	_, err := PreparePlanRequest([]byte(native), target)
	requirePlanOptionError(t, err, "max_output_tokens")
	_, err = PreparePlanRequest([]byte(nativeTop), target)
	requirePlanOptionError(t, err, "top_logprobs")
	body, err := PreparePlanRequest([]byte(nullable), target)
	if err != nil || ojson.GetBytes(body, "max_output_tokens").Exists() || ojson.GetBytes(body, "top_logprobs").Exists() {
		t.Fatalf("nullable limits should be omitted, got %s, %v", body, err)
	}

	target.Upstream = PlanUpstreamMonitoredOAuth
	body, err = PreparePlanRequest([]byte(native), target)
	if err != nil || ojson.GetBytes(body, "max_output_tokens").Int() != 32 {
		t.Fatalf("monitored OAuth native limit changed, got %s, %v", body, err)
	}
	body, err = PreparePlanRequest([]byte(nativeTop), target)
	if err != nil || ojson.GetBytes(body, "top_logprobs").Exists() {
		t.Fatalf("monitored OAuth native logprob option filtering changed, got %s, %v", body, err)
	}
	requirePlanOptionError(t, ValidatePlanPayloadRules([]byte(nativeTop), target), "top_logprobs")
	target.Source = sdktranslator.FormatOpenAI
	body, err = PreparePlanRequest([]byte(chat), target)
	if err != nil || ojson.GetBytes(body, "max_output_tokens").Int() != 32 || ojson.GetBytes(body, "top_logprobs").Int() != 3 ||
		ojson.GetBytes(body, "include.0").Str != "message.output_text.logprobs" {
		t.Fatalf("monitored OAuth Chat mapping changed, got %s, %v", body, err)
	}
	if err := ValidatePlanPayloadRules(body, target); err != nil {
		t.Fatal(err)
	}
}

func TestPlanKnownOptionsChatFieldPaths(t *testing.T) {
	target := PlanRequestContext{Upstream: PlanUpstreamMonitoredOAuth, Model: "fixture-model", Source: sdktranslator.FormatOpenAI}
	for _, tc := range []struct{ raw, path string }{
		{`{"messages":[{"role":"user","content":"text","name":"other"}]}`, "messages[0].name"},
		{`{"messages":[{"role":"assistant","audio":{"id":"audio_fixture"}}]}`, "messages[0].audio.id"},
		{`{"messages":[],"prediction":{"type":"content","content":"text"}}`, "prediction.content"},
		{`{"messages":[],"web_search_options":{"search_context_size":"medium"}}`, "web_search_options"},
		{`{"messages":[],"prompt_cache_options":{}}`, "prompt_cache_options"},
		{`{"messages":[],"stream":true,"tools":[{"type":"custom","custom":{"name":"write","format":{"type":"grammar","grammar":{"syntax":"regex","definition":"[a-z]+"}}}}]}`, "tools[0].custom.format.grammar"},
	} {
		_, err := PreparePlanRequest([]byte(tc.raw), target)
		requirePlanOptionError(t, err, tc.path)
	}
}

func TestPlanKnownOptionsRejectHostedSearchReplay(t *testing.T) {
	for _, itemType := range []string{"tool_search_call", "tool_search_output"} {
		for _, upstream := range []PlanUpstream{PlanUpstreamOfficialPlanSession, PlanUpstreamMonitoredOAuth} {
			target := PlanRequestContext{Upstream: upstream, Model: "fixture-model", Source: sdktranslator.FormatOpenAIResponse}
			body := []byte(`{"model":"fixture-model","store":false,"stream":true,"input":[{"type":"` + itemType + `"}]}`)
			_, err := PreparePlanRequest(body, target)
			requirePlanOptionError(t, err, "input[0].type")
			requirePlanOptionError(t, ValidatePlanPayloadRules(body, target), "input[0].type")
		}
	}
}

func requirePlanOptionError(t *testing.T, err error, path string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("want an error naming %s, got %v", path, err)
	}
}
