package providerrates

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

const personalSpeedTable = `
## Speed multipliers

Fast

| Model | Included usage | Credits / PAYG |
| --- | --- | --- |
| GPT-6.1 Sol<br />GPT-6.2 Sol | 2.5x | 2x |
| GPT-6 Luna | 3x | 2x |

Ultrafast

| Model | Included usage | Credits / PAYG |
| --- | --- | --- |
| GPT-6.1 Sol<br />GPT-6.2 Sol<br />GPT-6 Luna | 6x | 6x |

## Token rates
`

const ordinaryTable = `<table>
<tr><th>Credits per 1M tokens</th><th>Input Tokens</th><th>Cached input tokens</th><th>Output Tokens</th></tr>
<tr><td>GPT-6.1 Sol</td><td>50 Credits</td><td>2.5 Credits</td><td>250 Credits</td></tr>
<tr><td>GPT-6.2 Sol</td><td>50 Credits</td><td>2.5 Credits</td><td>250 Credits</td></tr>
<tr><td>GPT-6 Luna</td><td>2.5 Credits</td><td>0.25 Credits</td><td>12.5 Credits</td></tr>
<tr>
  <td colspan="4">USD usage-based billing has a separate price table.</td>
</tr>
</table>`

const reorderedTable = `<table>
<tr><th>Model</th><th>Cached input tokens (credits per 1M)</th><th>Input Tokens</th><th>Output Tokens</th></tr>
<tr><td>GPT-6.1 Sol</td><td>4 Credits</td><td>60 Credits</td><td>260 Credits</td></tr>
<tr><td>GPT-6.2 Sol</td><td>4 Credits</td><td>60 Credits</td><td>260 Credits</td></tr>
<tr><td>GPT-6 Luna</td><td>0.25 Credits</td><td>2.5 Credits</td><td>12.5 Credits</td></tr>
</table>`

type testTransport func(*http.Request) (*http.Response, error)

func (f testTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func testResponse(req *http.Request, status int, text string) *http.Response {
	return &http.Response{Request: req, StatusCode: status, Body: io.NopCloser(strings.NewReader(text)), Header: make(http.Header)}
}

func TestCorrectRateRowsSurviveFailedFallbackAndRestart(t *testing.T) {
	t.Setenv("DEEPSEEK_EXTRACTOR_API_KEY", "environment-test-key")
	t.Setenv("DEEPSEEK_EXTRACTOR_MODEL", "fixture-model")
	wantKey := "environment-test-key"
	dir := t.TempDir()
	path := filepath.Join(dir, "provider-rates.json")
	config := `{"enabled":true,"api_key":"fixture-unused-credential"}`
	if err := os.WriteFile(filepath.Join(dir, "glm-rate-extractor.json"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	page := personalSpeedTable + ordinaryTable
	proposal := ""
	var modelCalls int
	client := &http.Client{Transport: testTransport(func(req *http.Request) (*http.Response, error) {
		switch req.URL.String() {
		case officialURLs[CodexPersonal]:
			if req.Header.Get("Authorization") != "" {
				t.Fatal("public fetch inherited the extraction credential")
			}
			return testResponse(req, 200, page), nil
		case extractionURL:
			modelCalls++
			if got := req.Header.Get("Authorization"); got != "Bearer "+wantKey {
				t.Fatal("fallback used the wrong test credential")
			}
			var request struct{ Model string }
			if err := json.NewDecoder(req.Body).Decode(&request); err != nil || request.Model != "fixture-model" {
				t.Fatal("fallback did not use the environment model", err)
			}
			payload := map[string]any{"choices": []map[string]any{
				{"finish_reason": "stop", "message": map[string]string{"content": proposal}},
			}}
			body, err := json.Marshal(payload)
			if err != nil {
				return nil, err
			}
			return testResponse(req, 200, string(body)), nil
		default:
			return nil, fmt.Errorf("unexpected test URL: %s", req.URL)
		}
	})}
	old, err := store.Sync(t.Context(), CodexPersonal, client)
	if err != nil || modelCalls != 0 || old.Version == "" {
		t.Fatalf("structured sync: %v, calls=%d, %+v", err, modelCalls, old)
	}
	if old.LastCheckedAt.IsZero() || old.LastSuccessAt.Before(old.LastCheckedAt) {
		t.Fatalf("missing check status: %+v", old)
	}
	base := quotameter.Rates{Provider: "codex", DispatchAt: time.Now()}
	first, ok := store.RatesAt(CodexPersonal, base)
	if !ok {
		t.Fatal("first verified rate missing")
	}
	fast, err := first.Price("gpt-6.2-sol", "fast")
	if err != nil || fast.Input != "50" || fast.Multiplier != "2" {
		t.Fatalf("got %+v, %v", fast, err)
	}

	page = personalSpeedTable + reorderedTable
	proposal = `{"table":0,"model":0,"input":1,"cached":2,"output":3}`
	status, err := store.Sync(t.Context(), CodexPersonal, client)
	if err == nil || status.Version != old.Version || status.LastError == "" || modelCalls != 1 {
		t.Fatalf("incorrect proposal accepted or replaced the prior revision: %+v %v", status, err)
	}
	if !status.LastSuccessAt.Equal(old.LastSuccessAt) || status.LastCheckedAt.Before(old.LastCheckedAt) {
		t.Fatalf("failed check changed last success or did not update last check: %+v", status)
	}
	restarted, err := Open(path)
	if err != nil || restarted.Snapshot(CodexPersonal).Version != old.Version {
		t.Fatalf("prior revision did not survive restart: %v", err)
	}
	t.Setenv("DEEPSEEK_EXTRACTOR_API_KEY", "")
	status, err = restarted.Sync(t.Context(), CodexPersonal, client)
	if err == nil || status.Version != old.Version || modelCalls != 1 {
		t.Fatalf("legacy file affected extraction with no environment key: %+v, %v, calls=%d", status, err, modelCalls)
	}
	wantKey = "rotated-environment-key"
	t.Setenv("DEEPSEEK_EXTRACTOR_API_KEY", wantKey)
	proposal = `{"table":0,"model":0,"input":2,"cached":1,"output":3}`
	status, err = restarted.Sync(t.Context(), CodexPersonal, client)
	if err != nil || status.Version == old.Version || modelCalls != 2 {
		t.Fatalf("source-backed proposal did not update rates: %+v, %v, calls=%d", status, err, modelCalls)
	}
	state, _ := restarted.RatesAt(CodexPersonal, base)
	price, err := state.Price("gpt-6.2-sol", "standard")
	if err != nil || price.Input != "60" || price.Cached != "4" || price.Output != "260" {
		t.Fatalf("got %+v, %v", price, err)
	}
	frozen, _ := first.Price("gpt-6.2-sol", "standard")
	if frozen.Input != "50" {
		t.Fatalf("old request snapshot mutated to %+v", frozen)
	}
	if _, err = state.Price("gpt-6.9-unknown", "standard"); err == nil {
		t.Fatal("unknown model price used a default")
	}
}

func TestSyncRejectsRedirect(t *testing.T) {
	store, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: testTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != officialURLs[CodexBusiness] {
			t.Fatalf("followed unexpected redirect to %s", req.URL)
		}
		res := testResponse(req, 302, "")
		res.Header.Set("Location", "https://test.invalid")
		return res, nil
	})}
	status, err := store.Sync(context.Background(), CodexBusiness, client)
	if err == nil || status.Version != "" || status.LastError == "" {
		t.Fatalf("redirect was accepted: %+v, %v", status, err)
	}
}

func TestBusinessRatesIgnoreOtherProductTables(t *testing.T) {
	page := `<h1>Chat models</h1>` + strings.ReplaceAll(ordinaryTable, "50 Credits", "1 Credits") +
		`<h1>ChatGPT Work and Codex</h1>` + ordinaryTable +
		`<h2>Notes</h2><p>Fast mode: When using credits, Fast mode is charged at 2× the Standard rate for the same model. Supported models include GPT-6.1 Sol, GPT-6.2 Sol, and GPT-6 Luna, where available.</p><h1>Legacy rates</h1>` +
		strings.ReplaceAll(ordinaryTable, "50 Credits", "5 Credits")
	doc, err := readDocument(CodexBusiness, []byte(page))
	if err != nil {
		t.Fatal(err)
	}
	rates, err := parseCodex(CodexBusiness, doc)
	if err != nil || rates["gpt-6.2-sol:fast"].Input != "50" || rates["gpt-6.2-sol:fast"].Multiplier != "2" {
		t.Fatalf("selected wrong business rate table: %+v, %v", rates["gpt-6.2-sol:fast"], err)
	}
}

func TestBusinessRatesUsuallyFastModeWording(t *testing.T) {
	page := `<h1>ChatGPT Work and Codex</h1>` + ordinaryTable +
		`<h2>Notes</h2><p>Fast mode: When using credits, Fast mode is usually charged at 2× the Standard rate for the same model. Supported models include GPT-6.2 Astra, GPT-6.2 Sol, GPT-6.1 Terra, GPT-6.1 Sol, GPT-6 Astra, GPT-6 Sol, and GPT-6 Luna, where available.</p>`
	doc, err := readDocument(CodexBusiness, []byte(page))
	if err != nil {
		t.Fatal(err)
	}
	rates, err := parseCodex(CodexBusiness, doc)
	if err != nil {
		t.Fatalf("parseCodex failed on updated business Fast mode wording: %v", err)
	}
	for _, model := range []string{"gpt-6.1-sol", "gpt-6.2-sol", "gpt-6-luna"} {
		price, ok := rates[model+":fast"]
		if !ok || price.Multiplier != "2" {
			t.Fatalf("missing or wrong fast price for %s: ok=%v price=%+v", model, ok, price)
		}
	}
}

func TestCodexFallbackDoesNotDuplicateIdenticalError(t *testing.T) {
	t.Setenv("DEEPSEEK_EXTRACTOR_API_KEY", "environment-test-key")
	t.Setenv("DEEPSEEK_EXTRACTOR_MODEL", "fixture-model")

	page := `<h1>ChatGPT Work and Codex</h1>` + ordinaryTable
	store, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: testTransport(func(req *http.Request) (*http.Response, error) {
		switch req.URL.String() {
		case officialURLs[CodexBusiness]:
			return testResponse(req, http.StatusOK, page), nil
		case extractionURL:
			payload := `{"choices":[{"finish_reason":"stop","message":{"content":"{\"table\":0,\"model\":0,\"input\":1,\"cached\":2,\"output\":3}"}}]}`
			return testResponse(req, http.StatusOK, payload), nil
		default:
			return nil, fmt.Errorf("unexpected test URL: %s", req.URL)
		}
	})}

	snapshot, errSync := store.Sync(t.Context(), CodexBusiness, client)
	if errSync == nil {
		t.Fatal("expected sync to fail when Fast mode multipliers are missing")
	}
	const want = "official Codex Fast credit multipliers could not be verified"
	if errSync.Error() != want || snapshot.LastError != want {
		t.Fatalf("error = %q (snapshot.LastError = %q), want %q", errSync.Error(), snapshot.LastError, want)
	}
}

func TestDeepSeekSnapshotKeepsPeakScheduleAndCalendar(t *testing.T) {
	page := `<p>北京时间周一至周五（不含中国法定节假日）9:00 - 12:00、14:00 - 18:00 为高峰时段。</p><table>
<tr><th>模型</th><th>deepseek-flash<sup>(1)</sup></th><th>deepseek-v4-pro</th></tr>
<tr><th rowspan="6">价格</th><td rowspan="2">百万tokens输入 (缓存命中)</td><td>空闲时段</td><td>0.02元</td><td>0.15元</td></tr>
<tr><td>高峰时段</td><td>0.04元</td><td>0.30元</td></tr>
<tr><td rowspan="2">百万tokens输入 (缓存未命中)</td><td>空闲时段</td><td>1元</td><td>4.5元</td></tr>
<tr><td>高峰时段</td><td>2元</td><td>9元</td></tr>
<tr><td rowspan="2">百万tokens输出</td><td>空闲时段</td><td>4元</td><td>13.5元</td></tr>
<tr><td>高峰时段</td><td>8元</td><td>27元</td></tr>
</table>`
	store, _ := Open("")
	client := &http.Client{Transport: testTransport(func(req *http.Request) (*http.Response, error) {
		return testResponse(req, 200, page), nil
	})}
	if _, err := store.Sync(t.Context(), DeepSeek, client); err != nil {
		t.Fatal(err)
	}
	base := quotameter.Rates{
		Provider: DeepSeek, Version: quotameter.CurrentRateVersion, CalendarVersion: "verified", CalendarSource: "fixture",
		CalendarValidFrom:  time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		CalendarValidUntil: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
		DispatchAt:         time.Date(2026, 11, 27, 3, 0, 0, 0, time.UTC), // Friday 11:00 in Shanghai.
	}
	for _, test := range []struct {
		holiday []string
		input   string
	}{
		{nil, "2"},
		{[]string{"2026-11-27"}, "1"},
	} {
		base.Holidays = test.holiday
		rates, ok := store.RatesAt(DeepSeek, base)
		price, err := rates.Price("deepseek-flash", "standard")
		if !ok || err != nil || price.Input != test.input || rates.ToolRates["tool_search"] != "0.005" {
			t.Fatalf("unexpected price for holiday %v: %+v, %v", test.holiday, price, err)
		}
	}
}

func TestCodexFallbackAuthErrorPreservesParseErrorAndMentionsEnvKey(t *testing.T) {
	const secretKey = "fixture-secret-codex-extractor-key"
	t.Setenv("DEEPSEEK_EXTRACTOR_API_KEY", secretKey)
	t.Setenv("DEEPSEEK_EXTRACTOR_MODEL", "fixture-model")

	page := personalSpeedTable + reorderedTable
	doc, err := readDocument(CodexPersonal, []byte(page))
	if err != nil {
		t.Fatal(err)
	}
	_, expectedParseErr := parseCodex(CodexPersonal, doc)
	if expectedParseErr == nil {
		t.Fatal("expected built-in Codex parser to fail on reordered table")
	}

	for _, statusCode := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(fmt.Sprintf("HTTP_%d", statusCode), func(t *testing.T) {
			store, errOpen := Open("")
			if errOpen != nil {
				t.Fatal(errOpen)
			}
			client := &http.Client{Transport: testTransport(func(req *http.Request) (*http.Response, error) {
				switch req.URL.String() {
				case officialURLs[CodexPersonal]:
					return testResponse(req, http.StatusOK, page), nil
				case extractionURL:
					return testResponse(req, statusCode, "unauthorized: "+secretKey), nil
				default:
					return nil, fmt.Errorf("unexpected test URL: %s", req.URL)
				}
			})}
			snapshot, errSync := store.Sync(t.Context(), CodexPersonal, client)
			if errSync == nil {
				t.Fatal("expected sync to fail when fallback extractor returns auth error")
			}
			msg := errSync.Error()
			if snapshot.LastError != msg {
				t.Fatalf("snapshot.LastError = %q, want %q", snapshot.LastError, msg)
			}
			if !strings.HasPrefix(msg, expectedParseErr.Error()) {
				t.Fatalf("error %q must start with Codex parse failure %q", msg, expectedParseErr.Error())
			}
			wantHTTP := fmt.Sprintf("HTTP %d", statusCode)
			if !strings.Contains(msg, "DEEPSEEK_EXTRACTOR_API_KEY") || !strings.Contains(msg, wantHTTP) {
				t.Fatalf("error %q must mention DEEPSEEK_EXTRACTOR_API_KEY and %s", msg, wantHTTP)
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
