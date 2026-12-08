package arkplan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/clienterror"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

type captureLedger struct {
	reservation Reservation
}

func (l *captureLedger) ReserveArk(_ context.Context, r Reservation) error {
	l.reservation = r
	return nil
}

func (l *captureLedger) FinishArk(context.Context, quotameter.AttemptSnapshot) error { return nil }

func amount(t *testing.T, raw string) quotameter.Amount {
	t.Helper()
	value, err := quotameter.ParseAmount(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	return value
}

func gatewayCode(t *testing.T, err error) string {
	t.Helper()
	var gateway *clienterror.GatewayError
	if !errors.As(err, &gateway) {
		t.Fatalf("expected a gateway error, got %v", err)
	}
	return gateway.Code
}

func TestIsPersonalPlanTier(t *testing.T) {
	for tier, expected := range map[string]bool{
		"Small": true, "Medium": true, "Large": true, "Max": true,
		"": false, "Enterprise": false, "Unknown": false, "large": false,
	} {
		if got := IsPersonalPlanTier(tier); got != expected {
			t.Errorf("IsPersonalPlanTier(%q) = %t, want %t", tier, got, expected)
		}
	}
}

func TestSettingsEffectiveUnknownQuota(t *testing.T) {
	for _, tc := range []struct {
		name     string
		settings Settings
		expected string
	}{
		{"no credentials defaults to allow", Settings{}, "allow"},
		{"environment credentials default to deny", Settings{AccessKeyEnv: "ARK_AK", SecretKeyEnv: "ARK_SK"}, "deny"},
		{"direct credentials default to deny", Settings{AccessKey: "ak", SecretKey: "sk"}, "deny"},
		{"explicit deny without credentials", Settings{UnknownQuota: "deny"}, "deny"},
		{"explicit allow with credentials", Settings{AccessKey: "ak", SecretKey: "sk", UnknownQuota: "allow"}, "allow"},
		{"half environment reference cannot observe quota", Settings{AccessKeyEnv: "ARK_AK"}, "allow"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.settings.EffectiveUnknownQuota(); got != tc.expected {
				t.Fatalf("EffectiveUnknownQuota() = %q, want %q", got, tc.expected)
			}
		})
	}
}

func TestSettingsValidateDirectManagementCredentials(t *testing.T) {
	for name, settings := range map[string]Settings{
		"both direct keys":          {AccountID: "fixture-account", AccessKey: "ak", SecretKey: "sk"},
		"environment references":    {AccountID: "fixture-account", AccessKeyEnv: "ARK_AK", SecretKeyEnv: "ARK_SK"},
		"direct and environment":    {AccountID: "fixture-account", AccessKey: "ak", SecretKey: "sk", AccessKeyEnv: "ARK_AK", SecretKeyEnv: "ARK_SK"},
		"no management credentials": {AccountID: "fixture-account"},
	} {
		if err := settings.Validate(); err != nil {
			t.Errorf("%s: unexpected error %v", name, err)
		}
	}
	for name, settings := range map[string]Settings{
		"only access key":   {AccountID: "fixture-account", AccessKey: "ak"},
		"only secret key":   {AccountID: "fixture-account", SecretKey: "sk"},
		"blank secret key":  {AccountID: "fixture-account", AccessKey: "ak", SecretKey: "   "},
		"blank access key":  {AccountID: "fixture-account", AccessKey: " ", SecretKey: "sk"},
		"only one env name": {AccountID: "fixture-account", AccessKeyEnv: "ARK_AK"},
	} {
		if err := settings.Validate(); err == nil {
			t.Errorf("%s: incomplete management credentials were accepted", name)
		}
	}
}

func TestCredentialsPreferDirectKeys(t *testing.T) {
	t.Setenv("ARK_TEST_DIRECT_AK", "env-ak")
	t.Setenv("ARK_TEST_DIRECT_SK", "env-sk")
	direct := Settings{AccountID: "fixture-account", AccessKey: " direct-ak ", SecretKey: " direct-sk ", AccessKeyEnv: "ARK_TEST_DIRECT_AK", SecretKeyEnv: "ARK_TEST_DIRECT_SK"}
	if !direct.HasManagementCredentials() {
		t.Fatal("direct credentials were not detected")
	}
	ak, sk, _ := credentials(direct)
	if ak != "direct-ak" || sk != "direct-sk" {
		t.Fatalf("direct credentials must take precedence, got %q and %q", ak, sk)
	}
	inherited := Settings{AccountID: "fixture-account", AccessKeyEnv: "ARK_TEST_DIRECT_AK", SecretKeyEnv: "ARK_TEST_DIRECT_SK"}
	if ak, sk, _ = credentials(inherited); ak != "env-ak" || sk != "env-sk" {
		t.Fatalf("environment credentials were not read, got %q and %q", ak, sk)
	}
	if (Settings{AccountID: "fixture-account"}).HasManagementCredentials() {
		t.Fatal("missing credentials were reported as configured")
	}
}

func TestChatRateCharge(t *testing.T) {
	for _, tc := range []struct {
		name       string
		inputRate  string
		outputRate string
		input      int64
		output     int64
		expected   string
	}{
		{"10000 input at 2.5", "2.5", "2.5", 10000, 0, "2.5"},
		{"1 input at 0.25", "0.25", "0.25", 1, 0, "0.000025"},
		{"input and output", "2.5", "2.5", 10000, 10000, "5"},
		{"output only", "2.5", "2.5", 0, 4000, "1"},
		{"zero usage", "2.5", "2.5", 0, 0, "0"},
		{"ceiling at one nano-AFP", "0.0000001", "0.0000001", 1, 0, "0.000000001"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rate := ChatRate{Input: amount(t, tc.inputRate), Output: amount(t, tc.outputRate)}
			got, ok := rate.Charge(tc.input, tc.output)
			if !ok || got.String() != tc.expected {
				t.Fatalf("Charge(%d, %d) = %s, %t; want %s", tc.input, tc.output, got, ok, tc.expected)
			}
		})
	}
	for name, rate := range map[string]ChatRate{
		"zero input rate":  {Input: 0, Output: amount(t, "2.5")},
		"negative rate":    {Input: amount(t, "-2.5"), Output: amount(t, "2.5")},
		"zero output rate": {Input: amount(t, "2.5"), Output: 0},
	} {
		if _, ok := rate.Charge(1, 1); ok {
			t.Errorf("%s: non-positive rates were charged", name)
		}
	}
	rate := ChatRate{Input: amount(t, "2.5"), Output: amount(t, "2.5")}
	for _, tokens := range [][2]int64{{-1, 0}, {0, -1}, {math.MaxInt64, math.MaxInt64}} {
		if got, ok := rate.Charge(tokens[0], tokens[1]); ok {
			t.Errorf("Charge(%d, %d) accepted invalid usage with %s", tokens[0], tokens[1], got)
		}
	}
	embedding := ChatRate{Input: amount(t, "0.5"), Output: amount(t, "0.5")}
	charge, ok := PlanEmbeddingCharge(embedding, EmbeddingTokens{Text: 15000, Image: 5000})
	if !ok || charge.String() != "1" {
		t.Fatalf("20000 plan embedding tokens charged %s, %t; want 1", charge, ok)
	}
	if charge, ok = PlanEmbeddingCharge(embedding, EmbeddingTokens{Text: 1}); !ok || charge.String() != "0.00005" {
		t.Fatalf("one plan embedding token charged %s, %t; want 0.00005", charge, ok)
	}
}

func TestAgentPlanModelWhitelists(t *testing.T) {
	models := ChatModels()
	if len(models) != 14 || models[0] != "doubao-seed-2.1-pro" {
		t.Fatalf("unexpected chat whitelist %v", models)
	}
	for _, model := range models {
		if !SupportsChatModel(model) {
			t.Errorf("%s is missing from the chat whitelist", model)
		}
	}
	models[0] = "mutated"
	if !SupportsChatModel("doubao-seed-2.1-pro") {
		t.Fatal("ChatModels exposed the shared whitelist")
	}
	for _, model := range []string{"doubao-seedream-5.0-flash", "doubao-seedream-5.0-pro", "doubao-seedream-5.5"} {
		if !SupportsImageModel(model) {
			t.Errorf("%s is missing from the image whitelist", model)
		}
		if _, err := PrepareImage([]byte(`{"prompt":"a cat"}`), model); err != nil {
			t.Errorf("PrepareImage rejected %s: %v", model, err)
		}
	}
	for _, model := range []string{"", "doubao-seedream-4.0", "doubao-seed-2.1-pro", "Doubao-Seedream-5.5"} {
		if SupportsImageModel(model) {
			t.Errorf("%q was accepted as an image model", model)
		}
		if _, err := PrepareImage([]byte(`{"prompt":"a cat"}`), model); err == nil {
			t.Errorf("PrepareImage accepted %q", model)
		}
	}
	for _, model := range []string{"", "gpt-5", "doubao-seedream-5.0-flash", "kimi-k3.1"} {
		if SupportsChatModel(model) {
			t.Errorf("%q was accepted as a chat model", model)
		}
	}
	for protocol := range map[string]struct{}{EmbeddingProtocol: {}, Protocol: {}} {
		for _, model := range []string{EmbeddingModel, PlanEmbeddingModel} {
			if !SupportsEmbeddingModel(protocol, model) {
				t.Errorf("%s rejected %s", protocol, model)
			}
		}
		for _, model := range []string{"", "doubao-embedding-large", "doubao-embedding-vision-999999", "text-embedding-v4"} {
			if SupportsEmbeddingModel(protocol, model) {
				t.Errorf("%s accepted %q", protocol, model)
			}
		}
	}
	if SupportsEmbeddingModel("openai-compatibility", EmbeddingModel) || SupportsEmbeddingModel("", PlanEmbeddingModel) {
		t.Fatal("an unknown protocol accepted an embedding model")
	}
}

func TestPrepareImageSequentialImageGeneration(t *testing.T) {
	for _, model := range []string{"doubao-seedream-5.0-flash", "doubao-seedream-5.0-pro", "doubao-seedream-5.5"} {
		for _, tc := range []struct {
			name string
			raw  string
		}{
			{"omitted", `{"prompt":"a cat"}`},
			{"explicit disabled", `{"prompt":"a cat","sequential_image_generation":"disabled"}`},
		} {
			t.Run(model+"/"+tc.name, func(t *testing.T) {
				out, err := PrepareImage([]byte(tc.raw), model)
				if err != nil {
					t.Fatalf("PrepareImage failed: %v", err)
				}
				var got map[string]any
				if err := json.Unmarshal(out, &got); err != nil {
					t.Fatalf("unmarshal prepared payload: %v", err)
				}
				if _, exists := got["sequential_image_generation"]; exists {
					t.Fatalf("prepared payload must omit sequential_image_generation, got %s", out)
				}
				if got["model"] != model {
					t.Fatalf("model = %v, want %q", got["model"], model)
				}
				if got["response_format"] != "url" {
					t.Fatalf("response_format = %v, want %q", got["response_format"], "url")
				}
			})
		}
		for _, raw := range []string{
			`{"prompt":"a cat","sequential_image_generation":"auto"}`,
			`{"prompt":"a cat","sequential_image_generation":"enabled"}`,
			`{"prompt":"a cat","sequential_image_generation":true}`,
		} {
			if _, err := PrepareImage([]byte(raw), model); err == nil {
				t.Errorf("PrepareImage(%s, %q) unexpectedly succeeded", raw, model)
			}
		}
	}
}

func embeddingResponse(model string, tokens int64) []byte {
	return []byte(fmt.Sprintf(`{"id":"fixture","object":"list","created":1,"model":%q,"data":{"object":"embedding","embedding":[%s]},"usage":{"prompt_tokens":%d,"total_tokens":%d,"prompt_tokens_details":{"text_tokens":%d,"image_tokens":0}}}`,
		model, strings.Repeat("0,", 2047)+"0", tokens, tokens, tokens))
}

func TestEmbeddingRequestObserveAcceptsPlanModels(t *testing.T) {
	request, err := ParseEmbeddingRequest([]byte(`{"model":"public","input":"alpha"}`), EmbeddingText)
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range []string{PlanEmbeddingModel, EmbeddingModel, PlanEmbeddingModel + "-251215", PlanEmbeddingModel + "-260101"} {
		_, tokens, err := request.Observe(embeddingResponse(model, 7), 0)
		if err != nil || tokens == nil || tokens.Total() != 7 {
			t.Errorf("model %q was rejected: tokens=%+v err=%v", model, tokens, err)
		}
	}
	for _, model := range []string{"doubao-embedding-visionx", "doubao-embedding-large", "text-embedding-v4", ""} {
		if _, _, err := request.Observe(embeddingResponse(model, 7), 0); err == nil {
			t.Errorf("model %q was accepted", model)
		}
	}
	upstream, err := request.UpstreamForModel(PlanEmbeddingModel, 0)
	if err != nil || !strings.Contains(string(upstream), `"model":"doubao-embedding-vision"`) {
		t.Fatalf("plan model was not sent upstream: %s %v", upstream, err)
	}
	if upstream, err = request.Upstream(0); err != nil || !strings.Contains(string(upstream), `"model":"`+EmbeddingModel+`"`) {
		t.Fatalf("PAYG model was not sent upstream: %s %v", upstream, err)
	}
}

func TestAdmitImageUsesPerModelRates(t *testing.T) {
	settings := Settings{AccountID: "fixture-account", Allocations: map[string]quotameter.Amount{"designer": 600}}
	billing := quotameter.AttemptSnapshot{ExecutionID: "fixture", ClientID: "designer", DispatchAt: time.Now()}
	legacy := &Runtime{Ledger: &captureLedger{}, RateAt: func(time.Time) (Rate, bool) {
		return Rate{Version: "legacy", Source: "official", PerOutput: amount(t, "60")}, true
	}}
	reservation, err := legacy.Admit(context.Background(), settings, billing)
	if err != nil || reservation.Billing.Reserved != amount(t, "60") || reservation.Billing.Policy.Rates.Version != "legacy" {
		t.Fatalf("legacy Admit failed: %+v %v", reservation.Billing, err)
	}
	if _, err = legacy.AdmitImage(context.Background(), settings, "doubao-seedream-5.0-pro", billing); gatewayCode(t, err) != "ark_rate_unavailable" {
		t.Fatalf("a runtime without per-model rates admitted Seedream Pro: %v", err)
	}
	perModel := &Runtime{Ledger: &captureLedger{}, ImageRateAt: func(model string, at time.Time) (Rate, bool) {
		prices := map[string]string{Model: "60", "doubao-seedream-5.0-pro": "150", "doubao-seedream-5.5": "65"}
		price, ok := prices[model]
		if !ok {
			return Rate{}, false
		}
		return Rate{Version: "per-model", Source: "official", PerOutput: amount(t, price)}, true
	}, RateAt: func(time.Time) (Rate, bool) {
		return Rate{Version: "legacy", PerOutput: amount(t, "1")}, true
	}}
	for model, expected := range map[string]string{Model: "60", "doubao-seedream-5.0-pro": "150", "doubao-seedream-5.5": "65"} {
		reservation, err = perModel.AdmitImage(context.Background(), settings, model, billing)
		if err != nil || reservation.Billing.Reserved != amount(t, expected) ||
			reservation.Billing.Policy.Rates.ToolRates["output_image"] != expected || reservation.Billing.Policy.Rates.Version != "per-model" {
			t.Fatalf("%s reserved %+v (%v), want %s AFP at the per-model rate", model, reservation.Billing, err, expected)
		}
	}
	if _, err = perModel.AdmitImage(context.Background(), settings, "doubao-seedream-4.0", billing); gatewayCode(t, err) != "ark_rate_unavailable" {
		t.Fatalf("an unpriced model was admitted: %v", err)
	}
	strict := &Runtime{Ledger: &captureLedger{}, ImageRateAt: func(string, time.Time) (Rate, bool) { return Rate{}, false }}
	if _, err = strict.Admit(context.Background(), settings, billing); gatewayCode(t, err) != "ark_rate_unavailable" {
		t.Fatalf("a missing per-model rate fell back to another rate: %v", err)
	}
}

func TestAdmissionWithoutManagementCredentialsSettlesLocally(t *testing.T) {
	settings := Settings{AccountID: "fixture-account", Allocations: map[string]quotameter.Amount{"designer": 600}}
	billing := quotameter.AttemptSnapshot{ExecutionID: "fixture", ClientID: "designer", DispatchAt: time.Now()}
	quote := func() (quotameter.Amount, quotameter.Rates, error) { return amount(t, "0.01"), quotameter.Rates{}, nil }
	runtime := &Runtime{Ledger: &captureLedger{}}
	reservation, err := runtime.AdmitQuoted(context.Background(), settings, billing, quote)
	if err != nil || reservation.Billing.Reason != "ark_output_unobserved" || len(reservation.Limits) != 0 {
		t.Fatalf("credential-less admission %+v (%v) should rely on the local allocation only", reservation.Billing, err)
	}
	observed := settings
	observed.AccessKeyEnv, observed.SecretKeyEnv = "ARK_AK", "ARK_SK"
	if _, err = runtime.AdmitQuoted(context.Background(), observed, billing, quote); gatewayCode(t, err) != "ark_quota_unknown" {
		t.Fatalf("an unobserved plan was admitted under the default deny policy: %v", err)
	}
	observed.UnknownQuota = "allow"
	if reservation, err = runtime.AdmitQuoted(context.Background(), observed, billing, quote); err != nil ||
		reservation.Billing.Reason != "ark_plan_unverified" {
		t.Fatalf("an unverified plan with credentials must stay pending: %+v %v", reservation.Billing, err)
	}
}

func TestQuotaStatusAcceptsEveryPersonalTier(t *testing.T) {
	now := time.Now()
	quota, used := amount(t, "10000"), amount(t, "0")
	for tier, expected := range map[string]string{"Small": "fresh", "Medium": "fresh", "Large": "fresh", "Max": "fresh", "Enterprise": "inactive"} {
		settings := Settings{AccountID: "fixture-account"}
		_, _, key := credentials(settings)
		window := &Window{Quota: &quota, Used: &used, SubscribeTime: now.Add(-time.Hour).UnixMilli(), ResetTime: now.Add(time.Hour).UnixMilli()}
		runtime := &Runtime{observations: map[[32]byte]*quotaObservation{key: {checkedAt: now, observation: Observation{
			Tier: tier, PlanStatus: "Running", PlanEndsAt: now.Add(time.Hour), CollectedAt: now, Daily: window, Monthly: window,
		}}}}
		_, state, latest := runtime.QuotaStatus(settings, now)
		if state != expected || latest.State != "succeeded" {
			t.Errorf("tier %s reported %q (%s), want %q", tier, state, latest.State, expected)
		}
		renewal := runtime.observations[key].nextRefresh(settings.ttl()).Sub(now)
		if expected == "fresh" && renewal != 5*time.Minute-30*time.Second || expected != "fresh" && renewal != refreshBackoff {
			t.Errorf("tier %s scheduled renewal after %s", tier, renewal)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReadObservationMatchesCaseInsensitiveAFPPlanType(t *testing.T) {
	now := time.Now().UTC()
	endTime := now.Add(24 * time.Hour).Format(time.RFC3339)
	subMs, resetMs := now.Add(-time.Hour).UnixMilli(), now.Add(time.Hour).UnixMilli()
	makeClient := func(afpPlanType string) *http.Client {
		return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			action := r.URL.Query().Get("Action")
			var body string
			switch action {
			case "GetPersonalPlan":
				body = fmt.Sprintf(`{"Result":{"PlanType":"Large","Status":"Running","EndTime":%q}}`, endTime)
			case "GetAFPUsage":
				body = fmt.Sprintf(`{"Result":{"PlanType":%q,"AFPDaily":{"Quota":125000,"Used":0,"SubscribeTime":%d,"ResetTime":%d},"AFPMonthly":{"Quota":250000,"Used":815.4083,"SubscribeTime":%d,"ResetTime":%d}}}`,
					afpPlanType, subMs, resetMs, subMs, resetMs)
			default:
				t.Fatalf("unexpected management action %q", action)
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
	}

	obs, err := readObservation(context.Background(), makeClient("large"), "test-ak", "test-sk")
	if err != nil {
		t.Fatalf("lowercase GetAFPUsage PlanType failed: %v", err)
	}
	if obs.Tier != "Large" || obs.Daily == nil || obs.Monthly == nil || obs.Monthly.Used.String() != "815.4083" {
		t.Fatalf("unexpected observation: %+v", obs)
	}

	for _, bad := range []string{"medium", ""} {
		if _, err := readObservation(context.Background(), makeClient(bad), "test-ak", "test-sk"); err == nil {
			t.Fatalf("mismatched GetAFPUsage PlanType %q was accepted", bad)
		}
	}
}
