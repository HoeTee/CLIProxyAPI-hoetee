package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/usagehistory"
	sdkaccess "github.com/router-for-me/CLIProxyAPI/v7/sdk/access"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/usage"
)

func TestUsageBoardScopeAppliesAndPersistsProviderToggle(t *testing.T) {
	t.Setenv("USAGE_BOARD_KEY", "board-test-key")
	t.Setenv("USAGE_BOARD_TENANTS", "union_staff")
	t.Setenv("MANAGEMENT_PASSWORD", "admin-test-key")
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("port: 8317\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{AuthDir: dir, SDKConfig: config.SDKConfig{Tenants: []config.TenantConfig{
		{ID: "union_staff", Name: "Staff"}, {ID: "private", Name: "Private"},
	}}}
	manager := coreauth.NewManager(nil, nil, nil)
	for _, provider := range []string{"gemini", "claude"} {
		if _, err := manager.Register(t.Context(), &coreauth.Auth{ID: provider, Provider: provider, Status: coreauth.StatusActive}); err != nil {
			t.Fatal(err)
		}
	}
	var s *Server
	s = NewServer(cfg, manager, sdkaccess.NewManager(), path, WithUsageHistory(filepath.Join(dir, "usage.sqlite")), WithConfigReloadHook(func(_ context.Context, next *config.Config) {
		s.UpdateClients(next)
	}))
	t.Cleanup(func() { _ = s.Stop(context.Background()) })
	at := time.Now().Add(-time.Minute)
	for _, event := range []struct{ id, provider, tenant string }{
		{"visible-gemini", "gemini", "union_staff"},
		{"visible-claude", "claude", "union_staff"},
		{"private-claude", "claude", "private"},
	} {
		res := usage.HistoryResult{ID: event.id, At: at, ClientID: "member", Provider: event.provider, Outcome: "succeeded", StatusCode: 200}
		s.usageHistory.RecordRequestStart(usage.HistoryStart{Result: res, Identity: &usage.RequestIdentity{TenantID: event.tenant, TenantName: event.tenant, UserName: "Member"}})
		s.usageHistory.RecordRequest(res)
	}
	call := func(method, url, key, body string, status int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		if strings.HasPrefix(url, "/v0/management/") && key == "board-test-key" {
			req.Header.Set("X-Management-Key", key)
		} else {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%s %s = %d, want %d: %s", method, url, rec.Code, status, rec.Body)
		}
		return rec.Body.Bytes()
	}
	const (
		legacy = "/v0/management"
		admin  = "/v0/management/usage-board/providers"
		board  = "/v0/usage-board"
	)
	call("GET", board+"/options", "admin-test-key", "", 401)
	call("GET", admin, "board-test-key", "", 403)
	call("PATCH", admin, "board-test-key", "{}", 403)
	call("GET", board+"/usage-history/summary?tenant=private", "board-test-key", "", 403)
	call("GET", board+"/clients", "board-test-key", "", 403)
	var options struct {
		Revision string
	}
	if err := json.Unmarshal(call("GET", board+"/options", "board-test-key", "", 200), &options); err != nil || options.Revision == "" {
		t.Fatalf("options revision missing: %v", err)
	}
	var settings struct {
		Revision  string
		Providers []struct {
			ID      string
			Enabled bool
		}
	}
	if err := json.Unmarshal(call("GET", admin, "admin-test-key", "", 200), &settings); err != nil || len(settings.Providers) != 2 {
		t.Fatalf("migration missed provider rows: %+v, %v", settings, err)
	}
	for _, row := range settings.Providers {
		if !row.Enabled {
			t.Fatalf("installed provider was not preserved: %+v", row)
		}
	}
	body := call("GET", legacy+"/provider-overview", "board-test-key", "", 200)
	if !strings.Contains(string(body), "gemini") || !strings.Contains(string(body), "claude") {
		t.Fatalf("legacy provider overview missing monitored providers: %s", body)
	}
	if _, err := manager.Register(t.Context(), &coreauth.Auth{ID: "xai", Provider: "xai", Status: coreauth.StatusActive}); err != nil {
		t.Fatal(err)
	}
	call("GET", board+"/usage-history/summary?tenant=union_staff&provider=xai", "board-test-key", "", 403)
	update, err := json.Marshal(map[string]any{"expected_revision": settings.Revision, "provider": "gemini", "enabled": false})
	if err != nil {
		t.Fatal(err)
	}
	call("PATCH", admin, "admin-test-key", string(update), 200)
	call("PATCH", admin, "admin-test-key", string(update), 409)
	call("GET", board+"/usage-history/summary?tenant=union_staff&provider=gemini", "board-test-key", "", 403)
	call("GET", board+"/usage-history/summary?tenant=union_staff&revision="+options.Revision, "board-test-key", "", 409)

	assertActivity := func(path, key string, want []string) {
		t.Helper()
		body := call("GET", path+"?view=tenant_activity&provider=claude", key, "", 200)
		var activity struct {
			TenantIDs []string `json:"tenant_ids"`
		}
		if err := json.Unmarshal(body, &activity); err != nil || !slices.Equal(activity.TenantIDs, want) {
			t.Fatalf("tenant activity = %s, want %v: %v", body, want, err)
		}
	}
	assertActivity(legacy+"/usage-history/summary", "admin-test-key", []string{"private", "union_staff"})
	assertActivity(legacy+"/usage-history/summary", "board-test-key", []string{"union_staff"})
	assertActivity(board+"/usage-history/summary", "board-test-key", []string{"union_staff"})
	call("GET", board+"/usage-history/summary?view=tenant_activity&tenant=private", "board-test-key", "", 403)
	call("GET", board+"/usage-history/summary?view=tenant_activity&provider=gemini", "board-test-key", "", 403)
	call("GET", board+"/usage-history/summary", "board-test-key", "", 403)
	call("GET", board+"/usage-history/requests?view=tenant_activity", "board-test-key", "", 403)
	const report = "/usage-history/summary?view=report_series"
	call("GET", board+report, "board-test-key", "", 403)
	call("GET", board+report+"&tenant=private", "board-test-key", "", 403)
	call("GET", board+report+"&tenant=union_staff&provider=gemini", "board-test-key", "", 403)
	call("GET", board+report+"&tenant=union_staff&revision="+options.Revision, "board-test-key", "", 409)
	call("GET", board+report+"&tenant=union_staff&bucket=month", "board-test-key", "", 400)
	for _, prefix := range []string{board, legacy} {
		body := call("GET", prefix+report+"&tenant=union_staff&bucket=hour", "board-test-key", "", 200)
		var series usagehistory.ReportSeries
		if err := json.Unmarshal(body, &series); err != nil || series.View != "report_series" || len(series.Series) != 1 ||
			series.Series[0].Provider != "claude" || series.Series[0].Calls != 1 || series.Series[0].UserName != "Member" ||
			series.Series[0].TenantID == nil || *series.Series[0].TenantID != "union_staff" {
			t.Fatalf("scoped report included excluded history: %s (%v)", body, err)
		}
	}
	var reportSeries usagehistory.ReportSeries
	adminReport := call("GET", legacy+report+"&bucket=day", "admin-test-key", "", 200)
	if err := json.Unmarshal(adminReport, &reportSeries); err != nil || len(reportSeries.Series) != 3 {
		t.Fatalf("admin report excluded history: %s (%v)", adminReport, err)
	}

	var rows usagehistory.Requests
	body = call("GET", legacy+"/usage-history/requests?tenant=union_staff", "board-test-key", "", 200)
	if err := json.Unmarshal(body, &rows); err != nil || rows.Total != 1 || rows.Rows[0].RequestID != "visible-claude" {
		t.Fatalf("board details included excluded history: %s (%v)", body, err)
	}
	var summary usagehistory.Summary
	body = call("GET", legacy+"/usage-history/summary?tenant=union_staff", "board-test-key", "", 200)
	if err := json.Unmarshal(body, &summary); err != nil || summary.Totals.Calls != 1 {
		t.Fatalf("board totals included excluded history: %s (%v)", body, err)
	}
	body = call("GET", "/v0/management/usage-history/summary?tenant=union_staff", "admin-test-key", "", 200)
	if err := json.Unmarshal(body, &summary); err != nil || summary.Totals.Calls != 2 {
		t.Fatalf("admin history changed: %s (%v)", body, err)
	}
	body = call("GET", legacy+"/provider-overview", "board-test-key", "", 200)
	if strings.Contains(string(body), "gemini") || !strings.Contains(string(body), "claude") {
		t.Fatalf("legacy provider overview leaked disabled provider: %s", body)
	}
	call("GET", legacy+"/usage-history/requests?tenant=union_staff&provider=gemini", "board-test-key", "", 403)
	call("GET", legacy+"/usage-history/summary?tenant=private", "board-test-key", "", 403)
	body = call("GET", board+"/options", "board-test-key", "", 200)
	if strings.Contains(string(body), "gemini") || strings.Contains(string(body), "xai") || strings.Contains(string(body), "private") {
		t.Fatalf("board options leaked disabled providers or tenants: %s", body)
	}
	saved, err := config.LoadConfig(path)
	if err != nil || saved.UsageBoard == nil || saved.UsageBoard.Providers["gemini"] || !saved.UsageBoard.Providers["claude"] {
		t.Fatalf("monitoring setting was not persisted: %v", err)
	}
}

func TestUsageBoardMigrationFailureDeniesReads(t *testing.T) {
	t.Setenv("USAGE_BOARD_KEY", "board-test-key")
	dir := t.TempDir()
	s := NewServer(&config.Config{AuthDir: dir}, coreauth.NewManager(nil, nil, nil), sdkaccess.NewManager(), filepath.Join(dir, "missing", "config.yaml"))
	t.Cleanup(func() { _ = s.Stop(context.Background()) })
	req := httptest.NewRequest("GET", "/v0/usage-board/options", nil)
	req.Header.Set("Authorization", "Bearer board-test-key")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != 503 {
		t.Fatalf("failed migration returned %d, want 503: %s", rec.Code, rec.Body)
	}
}

func TestUsageBoardReusesExistingCredentialAfterGatewayRestart(t *testing.T) {
	const existingBoardKey = "existing-board-key"
	const administratorKey = "separate-admin-key"
	dir := t.TempDir()
	for _, phase := range []struct {
		name, administrator, board string
		includeExcluded            bool
	}{
		{"before cutover", existingBoardKey, "", true},
		{"after gateway restart", administratorKey, existingBoardKey, false},
	} {
		t.Run(phase.name, func(t *testing.T) {
			t.Setenv("MANAGEMENT_PASSWORD", phase.administrator)
			t.Setenv("USAGE_BOARD_KEY", phase.board)
			cfg := &config.Config{
				AuthDir: dir,
				UsageBoard: &config.UsageBoardConfig{Providers: map[string]bool{
					"openai-compatible-available": true, "openai-compatible-excluded": false,
				}},
				OpenAICompatibility: []config.OpenAICompatibility{
					{Name: "available", BaseURL: "https://available.example"},
					{Name: "excluded", BaseURL: "https://excluded.example"},
				},
			}
			s := NewServer(cfg, coreauth.NewManager(nil, nil, nil), sdkaccess.NewManager(), filepath.Join(dir, "config.yaml"))
			t.Cleanup(func() { _ = s.Stop(context.Background()) })
			for _, caller := range []struct {
				header, value   string
				includeExcluded bool
			}{
				{"X-Management-Key", existingBoardKey, phase.includeExcluded},
				{"Authorization", "Bearer " + existingBoardKey, phase.includeExcluded},
				{"Authorization", "Bearer " + phase.administrator, true},
			} {
				req := httptest.NewRequest("GET", "/v0/management/openai-compatibility", nil)
				req.Header.Set(caller.header, caller.value)
				rec := httptest.NewRecorder()
				s.Handler().ServeHTTP(rec, req)
				if body := rec.Body.String(); rec.Code != 200 || !strings.Contains(body, `"name":"available"`) || strings.Contains(body, `"name":"excluded"`) != caller.includeExcluded {
					t.Errorf("%s returned %d with unexpected provider scope: %s", caller.header, rec.Code, body)
				}
			}
		})
	}
}

func TestUsageBoardLegacyDirectoryPublishesOnlyAllowedMetadata(t *testing.T) {
	t.Setenv("USAGE_BOARD_KEY", "board-test-key")
	t.Setenv("USAGE_BOARD_TENANTS", "union_staff")
	t.Setenv("MANAGEMENT_PASSWORD", "admin-test-key")
	dir := t.TempDir()
	cfg := &config.Config{
		AuthDir: dir,
		SDKConfig: config.SDKConfig{
			Tenants: []config.TenantConfig{{ID: "union_staff", Name: "Staff"}, {ID: "private", Name: "Private"}},
			Clients: []config.ClientConfig{
				{ID: "staff-user", DisplayName: "Staff User", TenantID: "union_staff", APIKey: "staff-client-secret"},
				{ID: "private-user", DisplayName: "Private User", TenantID: "private", APIKey: "private-client-secret"},
			},
		},
		UsageBoard: &config.UsageBoardConfig{Providers: map[string]bool{
			"openai-compatible-visible": true, "openai-compatible-hidden": false,
		}},
		OpenAICompatibility: []config.OpenAICompatibility{
			{
				Name: "visible", BaseURL: "https://user:upstream-secret@visible.example/api-secret?query=secret",
				APIKeyEntries: []config.OpenAICompatibilityAPIKey{{APIKey: "upstream-api-secret"}},
				Headers:       map[string]string{"X-Custom-Secret": "upstream-header-secret"},
			},
			{Name: "hidden", BaseURL: "https://hidden.example"},
		},
	}
	s := NewServer(cfg, coreauth.NewManager(nil, nil, nil), sdkaccess.NewManager(), filepath.Join(dir, "config.yaml"))
	t.Cleanup(func() { _ = s.Stop(context.Background()) })
	for _, tc := range []struct {
		path, key string
		want      []string
		exclude   []string
	}{
		{"openai-compatibility", "board-test-key", []string{`"name":"visible"`, `"base-url":"https://visible.example"`}, []string{"hidden", "secret", "api-key-entries", "headers"}},
		{"openai-compatibility", "admin-test-key", []string{"hidden", "visible", "api-key-entries"}, nil},
		{"tenants", "board-test-key", []string{`"id":"union_staff"`}, []string{"private"}},
		{"clients", "board-test-key", []string{`"id":"staff-user"`, `"display_name":"Staff User"`, `"tenant_id":"union_staff"`}, []string{"private", "secret"}},
	} {
		t.Run(tc.path+"/"+tc.key, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/v0/management/"+tc.path, nil)
			req.Header.Set("X-Management-Key", tc.key)
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, req)
			if rec.Code != 200 {
				t.Fatalf("GET %s returned %d: %s", tc.path, rec.Code, rec.Body)
			}
			if tc.key == "board-test-key" && rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("scoped directory response can be cached")
			}
			for _, part := range tc.want {
				if !strings.Contains(rec.Body.String(), part) {
					t.Errorf("missing %q in %s", part, rec.Body)
				}
			}
			for _, part := range tc.exclude {
				if strings.Contains(rec.Body.String(), part) {
					t.Errorf("unexpected %q in %s", part, rec.Body)
				}
			}
		})
	}
}
