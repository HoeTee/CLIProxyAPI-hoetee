package glmrates

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func extractionFixture(t *testing.T) ([]byte, extractionProposal) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "official-overview-2026-11-24.md"))
	if err != nil {
		t.Fatal(err)
	}
	p := extractionProposal{Models: []extractionModel{
		{Name: "glm-5.4", Input: "4.6", Cached: "1.1", Output: "16", Evidence: "GLM-5.4 4.6 1.1 16"},
		{Name: "glm-5.3", Input: "6.9", Cached: "1.7", Output: "24", Evidence: "GLM-5.3 6.9 1.7 24"},
		{Name: "glm-5.3-flash", Input: "~~2.3~~ 1.15", Cached: "~~0.56~~ 0.28", Output: "~~8~~ 4", Evidence: "GLM-5.3-Flash（含视觉理解 MCP） ~~2.3~~ 1.15 ~~0.56~~ 0.28 ~~8~~ 4"},
	}, Tools: []extractionTool{
		{Name: "mcp_search", Output: "1.2", Evidence: "联网搜索 — — 1.2"},
		{Name: "mcp_read", Output: "1.2", Evidence: "网页读取 — — 1.2"},
		{Name: "mcp_repo", Output: "1.2", Evidence: "开源仓库 — — 1.2"},
	}}
	for _, line := range strings.Split(normalizedRuleText(string(raw)), "\n") {
		switch {
		case strings.HasPrefix(line, "模型消耗积分数"):
			p.Rules.ModelFormula = line
		case strings.HasPrefix(line, "MCP 消耗积分数"):
			p.Rules.ToolFormula = line
		case strings.HasPrefix(line, "非高峰时段内"):
			p.Rules.OffPeakRule = line
		case strings.HasPrefix(line, "高峰时段："):
			p.Rules.PeakRule = line
		case strings.HasPrefix(line, "**限时活动**"):
			p.Rules.PromotionRule = line
		}
	}
	return raw, p
}

func proposalBytes(t *testing.T, p extractionProposal) []byte {
	t.Helper()
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func extractionResponse(t *testing.T, content string, finish string) *http.Response {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"choices": []any{map[string]any{"finish_reason": finish,
		"message": map[string]any{"content": content}}}})
	if err != nil {
		t.Fatal(err)
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(raw))}
}

func TestDeepSeekExtractionGroundsCurrentDocumentAndRequest(t *testing.T) {
	raw, proposal := extractionFixture(t)
	at := time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)
	client := documentDoer(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != deepSeekExtractionURL || r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Fatalf("unexpected request destination or credential header")
		}
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if string(body["model"]) != `"deepseek-flash"` || string(body["response_format"]) != `{"type":"json_object"}` ||
			string(body["thinking"]) != `{"type":"disabled"}` || string(body["max_tokens"]) != "8192" {
			t.Fatal("request changed model, JSON output or bounded non-thinking behavior")
		}
		if bytes.Contains(body["messages"], []byte("fixture-key")) {
			t.Fatal("key leaked into model messages")
		}
		return extractionResponse(t, string(proposalBytes(t, proposal)), "stop"), nil
	})
	catalog, err := NewDeepSeekExtractor("fixture-key", "", client).Extract(context.Background(), raw, at)
	if err != nil {
		t.Fatal(err)
	}
	if catalog.Models["glm-5.4"].Input != "4.6" || catalog.Models["glm-5.3-flash"].Input != "1.15" || catalog.Models["glm-5.3-flash"].Promotion == nil {
		t.Fatalf("source rates or dated promotion were lost: %+v", catalog.Models)
	}
	if catalog.Source != DocumentURL || catalog.UpdatedAt != at || !strings.HasPrefix(catalog.Version, "glm-doc-") {
		t.Fatal("catalog provenance was not bound to source and observation time")
	}
	price, _ := catalogRates(catalog, at).Price("glm-5.3-flash", "standard")
	if price.Input != "1.15" || price.Multiplier != "1" {
		t.Fatal("promotion or peak rate was applied twice")
	}
}

func TestDeepSeekExtractionRejectsUngroundedOrAmbiguousFacts(t *testing.T) {
	raw, base := extractionFixture(t)
	at := time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)
	for name, mutate := range map[string]func(*extractionProposal){
		"swapped columns": func(p *extractionProposal) {
			p.Models[0].Input, p.Models[0].Output = p.Models[0].Output, p.Models[0].Input
		},
		"number substring": func(p *extractionProposal) { p.Models[0].Input = "4" },
		"invented model":   func(p *extractionProposal) { p.Models[0].Name = "glm-5.4-extra" },
		"model prefix":     func(p *extractionProposal) { p.Models[1].Evidence = "GLM-5.3-Flash" },
		"missing row":      func(p *extractionProposal) { p.Models = p.Models[:2] },
		"duplicate row":    func(p *extractionProposal) { p.Models[1] = p.Models[0] },
		"changed formula":  func(p *extractionProposal) { p.Rules.ModelFormula += " × 2" },
		"changed peak": func(p *extractionProposal) {
			p.Rules.PeakRule = strings.Replace(p.Rules.PeakRule, "周五", "周六", 1)
		},
		"missing promotion": func(p *extractionProposal) { p.Rules.PromotionRule = "" },
		"bad tool":          func(p *extractionProposal) { p.Tools[0].Output = "12" },
	} {
		t.Run(name, func(t *testing.T) {
			var proposal extractionProposal
			if err := json.Unmarshal(proposalBytes(t, base), &proposal); err != nil {
				t.Fatal(err)
			}
			mutate(&proposal)
			if _, err := verifyExtractionProposal(proposalBytes(t, proposal), raw, at); err == nil {
				t.Fatal("unverified proposal was accepted")
			}
		})
	}
	valid := proposalBytes(t, base)
	for _, invalid := range [][]byte{[]byte("null"), []byte("{}"), []byte("   "), append(valid, []byte(` {}`)...),
		bytes.Replace(valid, []byte(`"models":`), []byte(`"models":[],"models":`), 1),
		bytes.Replace(valid, []byte(`"models":`), []byte(`"api_key":"invented","models":`), 1)} {
		if _, err := verifyExtractionProposal(invalid, raw, at); err == nil {
			t.Fatalf("invalid JSON proposal was accepted: %q", invalid)
		}
	}
}

func TestDeepSeekExtractionHandlesBlankTruncatedAndRedactedErrors(t *testing.T) {
	raw, proposal := extractionFixture(t)
	for name, doer := range map[string]HTTPDoer{
		"blank": documentDoer(func(*http.Request) (*http.Response, error) { return extractionResponse(t, "   ", "stop"), nil }),
		"truncated": documentDoer(func(*http.Request) (*http.Response, error) {
			return extractionResponse(t, string(proposalBytes(t, proposal)), "length"), nil
		}),
		"api failure": documentDoer(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader("fixture-secret"))}, nil
		}),
		"network failure": documentDoer(func(*http.Request) (*http.Response, error) { return nil, errors.New("fixture-secret") }),
		"oversize": documentDoer(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(strings.Repeat(" ", maxExtractionResponseBytes+1)))}, nil
		}),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := NewDeepSeekExtractor("fixture-secret", "deepseek-flash", doer).Extract(context.Background(), raw, time.Now())
			if err == nil || strings.Contains(err.Error(), "fixture-secret") {
				t.Fatal("failure was accepted or leaked credentials", err)
			}
		})
	}
}

func TestDeepSeekExtractionRejectsTruncatedRuleEvidence(t *testing.T) {
	raw, proposal := extractionFixture(t)
	for name, rule := range map[string]string{
		"model formula":       proposal.Rules.ModelFormula,
		"tool formula":        proposal.Rules.ToolFormula,
		"peak schedule":       proposal.Rules.PeakRule,
		"off-peak multiplier": proposal.Rules.OffPeakRule,
		"promotion":           proposal.Rules.PromotionRule,
	} {
		t.Run(name, func(t *testing.T) {
			// The original document has more conditions than the model quoted.
			// Merely finding a valid prefix in it must not authorize new rates.
			changed := bytes.Replace(raw, []byte(rule), []byte(rule+" × 2"), 1)
			if bytes.Equal(changed, raw) {
				// Source lines can have outer Markdown wrappers.
				text := string(raw)
				lines := strings.Split(text, "\n")
				for i, line := range lines {
					if normalizedRuleText(line) == rule {
						lines[i] = strings.TrimSuffix(line, "\\") + " × 2"
						changed = []byte(strings.Join(lines, "\n"))
						break
					}
				}
			}
			if bytes.Equal(changed, raw) {
				t.Fatal("test did not mutate source rule")
			}
			if _, err := verifyExtractionProposal(proposalBytes(t, proposal), changed, time.Now()); err == nil {
				t.Fatal("truncated rule citation hid unsupported source semantics")
			}
		})
	}
}

func TestDeepSeekExtractionAcceptsOnlyTrailingOfficialPromotionGuide(t *testing.T) {
	raw, proposal := extractionFixture(t)
	guide := "[查看 Flash 模型搭配使用指南](https://docs.bigmodel.cn/cn/coding-plan/learning-resources/flash-and-glm-5-4.md)"
	base := proposal.Rules.PromotionRule
	withGuide := bytes.Replace(raw, []byte(base+"。"), []byte(base+"。"+guide+"。"), 1)
	if bytes.Equal(withGuide, raw) {
		t.Fatal("source reference fixture did not change")
	}
	at := time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)
	for _, citation := range []string{base, base + "。" + guide + "。"} {
		proposal.Rules.PromotionRule = citation
		catalog, err := verifyExtractionProposal(proposalBytes(t, proposal), withGuide, at)
		if err != nil || catalog.Models["glm-5.3-flash"].Input != "1.15" {
			t.Fatal("source navigation reference blocked the complete activity rule", err)
		}
	}
	proposal.Rules.PromotionRule = base
	for name, suffix := range map[string]string{
		"extra arithmetic":            guide + " × 2",
		"extra condition before link": "再额外按 25% 结算。" + guide,
		"other origin":                strings.Replace(guide, "docs.bigmodel.cn", "untrusted.invalid", 1),
		"query":                       strings.Replace(guide, ".md)", ".md?override=1)", 1),
		"semantic label":              strings.Replace(guide, "查看 Flash 模型搭配使用指南", "查看额外按50%结算指南", 1),
	} {
		t.Run(name, func(t *testing.T) {
			changed := bytes.Replace(raw, []byte(base+"。"), []byte(base+"。"+suffix+"。"), 1)
			if _, err := verifyExtractionProposal(proposalBytes(t, proposal), changed, at); err == nil {
				t.Fatal("unsupported activity suffix was hidden as a navigation reference")
			}
		})
	}
}

func TestDeepSeekExtractionAcceptsCapturedPublicProposal(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "official-overview-guide-reference.md"))
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := os.ReadFile(filepath.Join("testdata", "model-proposal-official-2026-11-24.json"))
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := verifyExtractionProposal(proposal, raw, time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal("captured official-model proposal did not pass end-to-end verification", err)
	}
	if catalog.Models["glm-5.4"].Input != "4.6" || catalog.Models["glm-5.3-flash"].Input != "1.15" || catalog.Models["glm-5.3-flash"].Promotion == nil {
		t.Fatal("captured proposal lost rate facts")
	}
}

func TestDeepSeekExtractionSupportsSourceHeaderReorderingAndAliases(t *testing.T) {
	raw, proposal := extractionFixture(t)
	tableStart, tableEnd := strings.Index(string(raw), "<table>"), strings.Index(string(raw), "</table>")+len("</table>")
	table := `| Product name | Output coefficient | Cached Input coefficient | Input coefficient |
| --- | --- | --- | --- |
| GLM-5.4 | 16 | 1.1 | 4.6 |
| GLM-5.3 | 24 | 1.7 | 6.9 |
| GLM-5.3-Flash（含视觉理解 MCP） | ~~8~~ 4 | ~~0.56~~ 0.28 | ~~2.3~~ 1.15 |
| 联网搜索 | 1.2 | — | — |
| 网页读取 | 1.2 | — | — |
| 开源仓库 | 1.2 | — | — |
`
	changed := []byte(string(raw[:tableStart]) + table + string(raw[tableEnd:]))
	proposal.Models[0].Evidence = "GLM-5.4 | 16 | 1.1 | 4.6"
	proposal.Models[1].Evidence = "GLM-5.3 | 24 | 1.7 | 6.9"
	proposal.Models[2].Evidence = "GLM-5.3-Flash（含视觉理解 MCP） | ~~8~~ 4 | ~~0.56~~ 0.28 | ~~2.3~~ 1.15"
	for i, label := range []string{"联网搜索", "网页读取", "开源仓库"} {
		proposal.Tools[i].Evidence = label + " | 1.2 | — | —"
	}
	if _, err := ParseDocument(changed, time.Now()); err == nil {
		t.Fatal("fixture unexpectedly remained in the legacy parser's accepted layout")
	}
	catalog, err := verifyExtractionProposal(proposalBytes(t, proposal), changed, time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC))
	if err != nil || catalog.Models["glm-5.4"].Input != "4.6" || catalog.Models["glm-5.4"].Output != "16" {
		t.Fatal("grounded reordered header extraction failed", err)
	}
	proposal.Models[0].Input, proposal.Models[0].Output = proposal.Models[0].Output, proposal.Models[0].Input
	if _, err = verifyExtractionProposal(proposalBytes(t, proposal), changed, time.Now()); err == nil {
		t.Fatal("reordered columns allowed role swapping")
	}
}

func TestDeepSeekExtractionBlocksRedirectBeforeSendingCredential(t *testing.T) {
	reached := false
	target := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer target.Close()
	client := target.Client()
	client.Transport = documentRoundTripper(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: http.Header{"Location": []string{target.URL}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})
	raw, _ := extractionFixture(t)
	if _, err := NewDeepSeekExtractor("fixture-key", "", client).Extract(context.Background(), raw, time.Now()); err == nil || reached {
		t.Fatal("credential-bearing redirect was followed")
	}
}

func TestDeepSeekExtractionAuthErrorClarity(t *testing.T) {
	raw, _ := extractionFixture(t)
	const secretKey = "fixture-secret-glm-extractor-key"
	for _, tc := range []struct {
		name       string
		statusCode int
		wantHTTP   string
	}{
		{name: "unauthorized", statusCode: http.StatusUnauthorized, wantHTTP: "HTTP 401"},
		{name: "forbidden", statusCode: http.StatusForbidden, wantHTTP: "HTTP 403"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doer := documentDoer(func(*http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: tc.statusCode,
					Body:       io.NopCloser(strings.NewReader("auth error: " + secretKey)),
				}, nil
			})
			_, err := NewDeepSeekExtractor(secretKey, "deepseek-flash", doer).Extract(context.Background(), raw, time.Now())
			if err == nil {
				t.Fatal("expected auth failure to return an error")
			}
			msg := err.Error()
			if !strings.Contains(msg, "DEEPSEEK_EXTRACTOR_API_KEY") || !strings.Contains(msg, tc.wantHTTP) {
				t.Fatalf("error %q must mention DEEPSEEK_EXTRACTOR_API_KEY and %s", msg, tc.wantHTTP)
			}
			if strings.Contains(msg, "DeepSeek official rate") || strings.Contains(msg, "DeepSeek rate extraction") {
				t.Fatalf("error %q must not contain misleading DeepSeek rate wording", msg)
			}
			if strings.Contains(msg, secretKey) {
				t.Fatalf("error %q leaked API key secret", msg)
			}
		})
	}
}

type documentRoundTripper func(*http.Request) (*http.Response, error)

func (f documentRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
