package helps

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v7/sdk/translator"
)

func TestPlanToolOutputMedia(t *testing.T) {
	target := planTestTarget("m", sdktranslator.FormatOpenAIResponse)
	const replay = `[
		{"type":"message","id":"msg_keep","role":"assistant","phase":"commentary","status":"completed","content":[{"type":"output_text","text":"checking","annotations":[]}]},
		{"type":"function_call","call_id":"call_one","name":"lookup","arguments":"{\"file_id\":true}"},
		{"type":"function_call_output","id":"fco_keep","call_id":"call_one","status":"completed","output":[{"type":"input_text","text":"before"},{"type":"input_image","image_url":"https://example.org/test.png","detail":"original"},{"type":"input_text","text":"after"}]},
		{"type":"custom_tool_call","call_id":"call_two","name":"custom","input":"raw"},
		{"type":"custom_tool_call_output","id":"ctco_keep","call_id":"call_two","status":"completed","output":[{"type":"input_image","image_url":"data:image/png;base64,AQ==","detail":"low"},{"type":"input_text","text":"done"}]},
		{"type":"function_call_output","id":null,"call_id":null,"status":null,"output":""},
		{"type":"custom_tool_call_output","call_id":"call_three","output":"{\"file_id\":1}"},
		{"type":"function_call_output","output":[]}
	]`
	raw := planMediaResponses(replay)
	final, err := PreparePlanRequest(raw, target)
	if err != nil {
		t.Fatal(err)
	}
	if input := ojson.GetBytes(final, "input"); input.Raw != replay {
		t.Fatalf("replay was modified: %s", input.Raw)
	}
	if err := ValidatePlanPayloadRules(final, target); err != nil {
		t.Fatal(err)
	}
}

func TestPlanToolOutputMediaRejectsInvalidContent(t *testing.T) {
	target := planTestTarget("m", sdktranslator.FormatOpenAIResponse)
	for _, itemType := range []string{"function_call_output", "custom_tool_call_output"} {
		for _, tc := range []struct{ output, path string }{
			{"", "input[0].output"},
			{",\"output\":null", "input[0].output"},
			{",\"output\":{}", "input[0].output"},
			{",\"output\":false", "input[0].output"},
			{`,"output":[3]`, "input[0].output[0]"},
			{`,"output":[{}]`, "input[0].output[0].type"},
			{`,"output":[{"type":"unknown"}]`, "input[0].output[0].type"},
			{`,"output":[{"type":"input_text","text":3}]`, "input[0].output[0].text"},
			{`,"output":[{"type":"output_text","text":"unexpected"}]`, "input[0].output[0].type"},
			{`,"output":[{"type":"input_text","text":"text","prompt_cache_breakpoint":{"ttl":"60m"}}]`, "input[0].output[0].prompt_cache_breakpoint.ttl"},
			{`,"output":[{"type":"input_text","text":"text","prompt_cache_breakpoint":{"mode":"explicit"}}]`, "input[0].output[0].prompt_cache_breakpoint"},
			{`,"output":[{"type":"input_image"}]`, "input[0].output[0].image_url"},
			{`,"output":[{"type":"input_image","image_url":"file:///tmp/x.png"}]`, "input[0].output[0].image_url"},
			{`,"output":[{"type":"input_image","image_url":"data:image/png;base64,***"}]`, "input[0].output[0].image_url"},
			{`,"output":[{"type":"input_image","image_url":"https://example.org/x.png","detail":4}]`, "input[0].output[0].detail"},
			{`,"output":[{"type":"input_image","file_id":"file-1","image_url":"https://example.org/x.png"}]`, "input[0].output[0].file_id"},
			{`,"output":[{"type":"input_file","file_id":"file-1"}]`, "input[0].output[0].file_id"},
			{`,"output":[{"type":"input_file","file_url":"https://example.org/x.pdf"}]`, "input[0].output[0].file_url"},
			{`,"output":[{"type":"input_audio","audio_url":"https://example.org/a.mp3"}]`, "input[0].output[0].type"},
		} {
			t.Run(itemType+"/"+tc.output, func(t *testing.T) {
				raw := planMediaResponses(`[{"type":"` + itemType + `","call_id":"call_1"` + tc.output + `}]`)
				_, err := PreparePlanRequest(raw, target)
				checkPlanMediaPath(t, err, tc.path)
				checkPlanMediaPath(t, ValidatePlanPayloadRules(raw, target), tc.path)
			})
		}
	}
}

func TestPlanMediaPayloadOverride(t *testing.T) {
	target := planTestTarget("m", sdktranslator.FormatOpenAIResponse)
	raw := planMediaResponses(`[{"role":"user","content":[{"type":"input_image","image_url":"https://example.org/a.png"}]},{"type":"function_call_output","call_id":"call_1","output":[{"type":"input_image","image_url":"https://example.org/b.png","vendor.extension":[{}]}]}]`)
	normalized, err := PreparePlanRequest(raw, target)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidatePlanPayloadRules(normalized, target); err != nil {
		t.Fatal(err)
	}
	checkPlanMediaPath(t, ValidatePlanPayloadRules(raw, target), "input[1].output[0].vendor.extension")
	for _, tc := range []struct{ key, path string }{
		{"input.0.content.0.file_id", "input[0].content[0].file_id"},
		{"input.1.output.0.file_id", "input[1].output[0].file_id"},
	} {
		cfg := &config.Config{
			Payload: config.PayloadConfig{
				Override: []config.PayloadRule{{
					Models: []config.PayloadModelRule{{Name: target.Model, Protocol: "codex"}},
					Params: map[string]any{tc.key: "file-override"},
				}},
			},
		}
		override := ApplyPayloadConfigWithRequest(cfg, target.Model, "codex", target.Source.String(), "", normalized, normalized, "", "/v1/responses", nil)
		if got := ojson.GetBytes(override, tc.key).Str; got != "file-override" {
			t.Fatal("configured payload rule did not change the media block")
		}
		checkPlanMediaPath(t, ValidatePlanPayloadRules(override, target), tc.path)
		if got := ojson.GetBytes(override, tc.key).Str; got != "file-override" {
			t.Fatal("final validation mutated the payload")
		}
	}
}

func TestPlanChatMediaPaths(t *testing.T) {
	target := planTestTarget("m", sdktranslator.FormatOpenAI)
	for _, tc := range []struct{ role, part, field string }{
		{"user", `{"type":17}`, "type"},
		{"user", `{"type":"file","file":[]}`, "file"},
		{"user", `{"type":"file","file":{"file_id":"file-1"}}`, "file.file_id"},
		{"user", `{"type":"file","file":{"file_url":"https://example.org/file.pdf"}}`, "file.file_url"},
		{"user", `{"type":"file","file":{"filename":"../sample.pdf","file_data":"AA=="}}`, "file.filename"},
		{"user", `{"type":"image_url","image_url":{"file_id":"file-1"}}`, "image_url.file_id"},
		{"user", `{"type":"input_audio","input_audio":{"data":"AQ==","format":"wav"}}`, "type"},
		{"tool", `{"type":"image_url","image_url":{"url":"https://example.org/image.png"}}`, "type"},
		{"system", `{"type":"text","text":"test","prompt_cache_breakpoint":{}}`, "prompt_cache_breakpoint"},
	} {
		t.Run(tc.role+"/"+tc.field, func(t *testing.T) {
			raw := []byte(`{"messages":[{"role":"` + tc.role + `","tool_call_id":"call_1","content":[{"type":"text","text":"first"},` + tc.part + `]}]}`)
			_, err := PreparePlanRequest(raw, target)
			checkPlanMediaPath(t, err, "messages[0].content[1]."+tc.field)
		})
	}
}

func TestPlanInlineFile(t *testing.T) {
	pdf := syntheticPlanPDF()
	base64PDF := base64.StdEncoding.EncodeToString([]byte(pdf))
	dataURL := "data:application/pdf;base64," + base64PDF
	chat := planTestTarget("m", sdktranslator.FormatOpenAI)
	responses := planTestTarget("m", sdktranslator.FormatOpenAIResponse)
	chatRaw := []byte(fmt.Sprintf(`{"messages":[{"role":"user","content":[{"type":"text","text":"before"},{"type":"file","file":{"filename":"fixture.pdf","file_data":%q,"ignored":[]}},{"type":"text","text":"after"}]}]}`, dataURL))
	pdfPart := fmt.Sprintf(`{"type":"input_file","filename":"fixture.pdf","file_data":%q}`, base64PDF)
	messageRaw := planMediaResponses(`[{"role":"user","content":[{"type":"input_text","text":"before"},` + pdfPart + `]}]`)
	toolRaw := planMediaResponses(`[{"type":"function_call_output","call_id":"call_1","output":[{"type":"input_text","text":"before"},` + pdfPart + `]}]`)
	_, err := PreparePlanRequest(chatRaw, chat)
	checkPlanMediaPath(t, err, "messages[0].content[1].file.file_data")
	_, err = PreparePlanRequest(messageRaw, responses)
	checkPlanMediaPath(t, err, "input[0].content[1].file_data")
	_, err = PreparePlanRequest(toolRaw, responses)
	checkPlanMediaPath(t, err, "input[0].output[1].file_data")

	allowPlanPDF(t, chat, PlanPositionMessageContent)
	allowPlanPDF(t, responses, PlanPositionMessageContent)
	for _, tc := range []struct {
		target     PlanRequestContext
		raw        []byte
		part, data string
	}{
		{chat, chatRaw, "input.0.content.1", dataURL},
		{responses, messageRaw, "input.0.content.1", base64PDF},
	} {
		final, err := PreparePlanRequest(tc.raw, tc.target)
		if err != nil {
			t.Fatal(err)
		}
		checkPlanPDFPayload(t, final, tc.part, tc.data, pdf)
		if err := ValidatePlanPayloadRules(final, tc.target); err != nil {
			t.Fatal(err)
		}
		otherTarget := tc.target
		otherTarget.Upstream = PlanUpstreamOfficialPlanSession
		checkPlanMediaPath(t, ValidatePlanPayloadRules(final, otherTarget), "input[0].content[1].file_data")
		mutated := ojson.NewDoc(final)
		if err := mutated.Set(tc.part+".file_data", "broken"); err != nil {
			t.Fatal(err)
		}
		checkPlanMediaPath(t, ValidatePlanPayloadRules(mutated.Bytes(), tc.target), "input[0].content[1].file_data")
	}
	_, err = PreparePlanRequest(toolRaw, responses)
	checkPlanMediaPath(t, err, "input[0].output[1].file_data")
	allowPlanPDF(t, responses, PlanPositionToolOutput)
	for _, raw := range [][]byte{toolRaw, []byte(strings.Replace(string(toolRaw), "function_call_output", "custom_tool_call_output", 1))} {
		final, err := PreparePlanRequest(raw, responses)
		if err != nil {
			t.Fatal(err)
		}
		checkPlanPDFPayload(t, final, "input.0.output.1", base64PDF, pdf)
		if err := ValidatePlanPayloadRules(final, responses); err != nil {
			t.Fatal(err)
		}
	}
	otherModel := responses
	otherModel.Model = "different"
	_, err = PreparePlanRequest(toolRaw, otherModel)
	checkPlanMediaPath(t, err, "input[0].output[1].file_data")
	checkPlanMediaPath(t, ValidatePlanPayloadRules(messageRaw, PlanRequestContext{
		Upstream: responses.Upstream, Model: responses.Model, Source: "fixture-unsupported-ingress",
	}), "input[0].content[1].file_data")
}

func TestPlanInlineFileValidatesNameEncodingAndLength(t *testing.T) {
	target := planTestTarget("m", sdktranslator.FormatOpenAIResponse)
	allowPlanPDF(t, target, PlanPositionMessageContent)
	validData := base64.StdEncoding.EncodeToString([]byte(syntheticPlanPDF()))
	for _, tc := range []struct{ name, data, field string }{
		{"", validData, "filename"},
		{"bad\\name.pdf", validData, "filename"},
		{"not-a-pdf.txt", validData, "filename"},
		{"valid.pdf", "", "file_data"},
		{"valid.pdf", "data:text/plain;base64," + validData, "file_data"},
		{"valid.pdf", "data:application/pdf;base64,AA==", "file_data"},
		{"valid.pdf", validData + "!", "file_data"},
		{"valid.pdf", "AAAA\n" + validData, "file_data"},
	} {
		raw := planMediaResponses(fmt.Sprintf(`[{"role":"user","content":[{"type":"input_file","filename":%q,"file_data":%q}]}]`, tc.name, tc.data))
		_, err := PreparePlanRequest(raw, target)
		checkPlanMediaPath(t, err, "input[0].content[0]."+tc.field)
	}
	path := (codexJSONPath{}).field("input").index(0).field("content").index(0)
	part := ojson.Parse(fmt.Sprintf(`{"filename":"valid.pdf","file_data":%q}`, validData))
	media := planMediaValidation{target: target, pdfBytes: planInlinePDFLimit - int64(len(syntheticPlanPDF()))}
	if err := media.validatePDF(part, path, PlanPositionMessageContent); err != nil {
		t.Fatal(err)
	}
	checkPlanMediaPath(t, media.validatePDF(part, path, PlanPositionMessageContent), "input[0].content[0].file_data")
}

func planMediaResponses(input string) []byte {
	return []byte(`{"model":"m","store":false,"stream":true,"input":` + input + `}`)
}

func checkPlanMediaPath(t *testing.T, err error, path string) {
	t.Helper()
	if err == nil || !strings.HasPrefix(err.Error(), path+" ") && !strings.HasPrefix(err.Error(), path+":") {
		t.Fatalf("expected error at %s, got %v", path, err)
	}
}

func allowPlanPDF(t *testing.T, target PlanRequestContext, position PlanPosition) {
	t.Helper()
	key := planCapabilityKey{target, PlanCapabilityInlineFile, position}
	verifiedPlanCapabilities[key] = struct{}{}
	t.Cleanup(func() { delete(verifiedPlanCapabilities, key) })
}

func checkPlanPDFPayload(t *testing.T, final []byte, path, data, pdf string) {
	t.Helper()
	part := ojson.GetBytes(final, path)
	if part.Get("type").Str != "input_file" || part.Get("filename").Str != "fixture.pdf" ||
		part.Get("file_data").Str != data || part.Get("ignored").Exists() {
		t.Fatal("PDF mapping changed the filename, data, or position")
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(part.Get("file_data").Str, "data:application/pdf;base64,"))
	if err != nil || string(decoded) != pdf {
		t.Fatal("decoded PDF bytes did not match the synthetic input")
	}
	t.Logf("verified outbound %s as input_file with %d decoded synthetic bytes", path, len(decoded))
}

func syntheticPlanPDF() string {
	const contents = "BT /F1 12 Tf 10 10 Td (Fixture violet sparrow) Tj ET"
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 100] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(contents), contents),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var pdf strings.Builder
	pdf.WriteString("%PDF-1.4\n")
	offsets := make([]int, 0, len(objects))
	for i, object := range objects {
		offsets = append(offsets, pdf.Len())
		fmt.Fprintf(&pdf, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := pdf.Len()
	fmt.Fprintf(&pdf, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&pdf, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&pdf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return pdf.String()
}
