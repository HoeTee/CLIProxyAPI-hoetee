package api

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmrates"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/providerrates"
	"gopkg.in/yaml.v3"
)

type rateCheckTransport func(*http.Request) (*http.Response, error)

func (f rateCheckTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestOfficialRateChecksFetchAllSourcesOnStartup(t *testing.T) {
	t.Setenv("DEEPSEEK_EXTRACTOR_API_KEY", "")
	officialStore, err := providerrates.Open("")
	if err != nil {
		t.Fatal(err)
	}
	glmStore, err := glmrates.Open("")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{officialRateStore: officialStore, glmRateStore: glmStore}
	requested := make(chan string, 8)
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), "cliproxy.roundtripper", rateCheckTransport(func(req *http.Request) (*http.Response, error) {
		requested <- req.URL.Host
		return &http.Response{Request: req, StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(strings.NewReader(""))}, nil
	})))
	defer cancel()

	s.StartOfficialRateChecks(ctx, func() *config.Config { return &config.Config{} })
	want := map[string]bool{
		"learn.chatgpt.com": true, "help.openai.com": true, "api-docs.deepseek.com": true, "docs.bigmodel.cn": true,
	}
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	for range len(want) {
		select {
		case host := <-requested:
			if !want[host] {
				t.Errorf("duplicate or unexpected rate source %q", host)
			}
			delete(want, host)
		case <-timeout.C:
			t.Fatalf("startup checks did not fetch sources: %v", want)
		}
	}
}

func TestOfficialRateCheckRunsOnStartupAndTickAndStopsOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ticks := make(chan time.Time, 2)
	ticks <- time.Time{}
	ticks <- time.Time{}
	calls := 0
	runOfficialRateCheck(ctx, ticks, func(context.Context) {
		calls++
		if calls == 2 {
			cancel()
		}
		if calls > 2 {
			t.Fatal("canceled rate check ran again")
		}
	})
	if calls != 2 || len(ticks) > 1 {
		t.Fatalf("expected startup and first tick, got %d checks and %d pending ticks", calls, len(ticks))
	}
}

func TestStartupCalendarCheckCoversLegacyAndNamedDeepSeekPolicies(t *testing.T) {
	cfg := &config.Config{}
	if err := yaml.Unmarshal([]byte(`
plugins:
  enabled: true
  configs:
    deepseek-key-quota:
      enabled: true
      calendar-version: verified-2026
      calendar-source: https://official.example/notices/2026
      calendar-valid-from: 2025-12-31T16:00:00Z
      calendar-valid-until: 2026-12-31T16:00:00Z
      provider-pools:
        named-deepseek:
          enabled: true
        disabled-deepseek:
          enabled: false
`), cfg); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	checked := map[string]bool{}
	checkDeepSeekCalendarsAt(cfg, now, func(provider string, policy config.ProviderQuotaPolicy, covered bool) {
		checked[provider] = covered
		if covered && policy.CalendarCovers(policy.CalendarValidUntil) {
			t.Errorf("exclusive coverage end was accepted for %s", provider)
		}
	})
	namedCovered, namedChecked := checked["named-deepseek"]
	if len(checked) != 2 || !checked["deepseek"] || !namedChecked || namedCovered {
		t.Fatalf("unexpected startup calendar results: %#v", checked)
	}
}
