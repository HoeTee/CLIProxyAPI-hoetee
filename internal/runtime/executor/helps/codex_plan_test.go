package helps

import (
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func TestPlanChatAdaptationPreservesToolHistoryAndRejectsUnsupportedFields(t *testing.T) {
	raw := []byte(`{"model":"gpt-6.1-sol","messages":[{"role":"system","content":"Follow these instructions"},{"role":"user","content":"Check weather"},{"role":"assistant","content":null,"tool_calls":[{"id":"call1","type":"function","function":{"name":"weather","arguments":"{\"city\":\"北京\"}"}}]},{"role":"tool","tool_call_id":"call1","content":"sunny"}],"tools":[{"type":"function","function":{"name":"weather","description":"weather lookup","parameters":{"type":"object"},"strict":true}}],"parallel_tool_calls":false,"reasoning_effort":"high","stream":false}`)
	out, err := PreparePlanRequest(raw, "gpt-6.1-sol", "openai")
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"model": "gpt-6.1-sol", "instructions": "Follow these instructions", "input.1.type": "function_call", "input.1.call_id": "call1", "input.1.name": "weather", "input.2.type": "function_call_output", "input.2.output": "sunny", "tools.0.type": "namespace", "tools.0.tools.0.name": "weather", "reasoning.effort": "high"} {
		if got := gjson.GetBytes(out, key).String(); got != want {
			t.Fatalf("%s = %q, want %q", key, got, want)
		}
	}
	if gjson.GetBytes(out, "store").Bool() || !gjson.GetBytes(out, "stream").Bool() || gjson.GetBytes(out, "parallel_tool_calls").Bool() {
		t.Fatal("store, stream or explicit parallel setting changed")
	}
	for _, field := range []string{"temperature", "top_p", "max_tokens", "max_completion_tokens", "metadata", "unknown_vendor_field"} {
		request := []byte(`{"model":"gpt-6.1-sol","messages":[],"` + field + `":1}`)
		if _, err := PreparePlanRequest(request, "gpt-6.1-sol", "openai"); err == nil || !strings.Contains(err.Error(), field) {
			t.Fatalf("unsupported %s was silently dropped", field)
		}
	}
}

func TestPlanResponsesPreviewRequirements(t *testing.T) {
	for _, raw := range []string{`{"model":"m","input":[],"stream":false,"store":false}`, `{"model":"m","input":[],"stream":true,"store":true}`, `{"model":"m","input":"text","stream":true,"store":false}`, `{"model":"m","input":[],"stream":true,"store":false,"previous_response_id":"old"}`, `{"model":"m","input":[{"role":"system","content":"x"}],"stream":true,"store":false}`, `{"model":"m","input":[],"stream":true,"store":false,"tools":[{"type":"tool_search"}]}`} {
		if _, err := PreparePlanRequest([]byte(raw), "m", "openai-response"); err == nil {
			t.Fatalf("unsupported request accepted: %s", raw)
		}
	}
	if _, err := PreparePlanRequest([]byte(`{"model":"m","input":[],"stream":true,"store":false}`), "m", "openai-response"); err != nil {
		t.Fatal(err)
	}
}
