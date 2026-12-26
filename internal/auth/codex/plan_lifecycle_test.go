package codex

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/clienterror"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
)

func TestPlanRefreshRateLimitDoesNotRevokeTheGrant(t *testing.T) {
	f := newPlanAuthFixture(t)
	ctx := context.Background()
	id := f.complete(t).RegistrationID
	if _, err := f.service.ConfirmDeploymentEvidence(ctx, id, true, "fixture evidence"); err != nil {
		t.Fatal(err)
	}
	f.refreshStatus.Store(http.StatusTooManyRequests)
	status, err := f.service.Refresh(ctx, id)
	var structured *clienterror.GatewayError
	if !errors.As(err, &structured) || structured.Code != "upstream_oauth_refresh_unavailable" ||
		!structured.Retryable || !structured.RetryAt.Equal(f.now.Add(30*time.Second)) || status.State != "ready" {
		t.Fatalf("temporary refresh failure was not retained as retryable: %+v, %v", status, err)
	}
	f.refreshStatus.Store(http.StatusUnauthorized)
	status, err = f.service.Refresh(ctx, id)
	if !errors.As(err, &structured) || structured.Code != "upstream_authentication_required" || structured.Retryable || status.State != "revoked" {
		t.Fatalf("terminal refresh failure did not require reauthorization: %+v, %v", status, err)
	}
}

func TestPlanLifecycleKeepsProviderSettingsAcrossRefreshReauthorizationAndRestart(t *testing.T) {
	f := newPlanAuthFixture(t)
	ctx := context.Background()
	profile := PlanProfile{ProviderName: "Fixture Plan", ModelPrefix: "fixture"}
	flow, err := f.service.StartManual(ctx, "", profile)
	if err != nil {
		t.Fatal(err)
	}
	authorize, _ := url.Parse(flow.AuthorizationURL)
	f.nonce = authorize.Query().Get("nonce")
	callback := url.Values{"state": {flow.State}, "code": {"fixture-code"}, "client_id": {"oaiapp_fixture"}}
	status, err := f.service.CompleteManual(ctx, flow.State, flow.RedirectURI+"?"+callback.Encode())
	if err != nil || !status.PlanProfile.Equal(profile) || status.State != "deployment_pending" {
		t.Fatalf("new record: %+v, %v", status, err)
	}
	id := status.RegistrationID
	if _, err := f.service.ConfirmDeploymentEvidence(ctx, id, true, "fixture evidence"); err != nil {
		t.Fatal(err)
	}
	session, err := f.service.Session(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	profile.ModelAliases = []config.OAuthModelAlias{{Name: "fixture", Alias: "writer", ForceMapping: true, DisplayName: "writer"}}
	profile.Disabled = true
	if status, err := f.service.UpdateProfile(id, profile); err != nil || status.State != "disabled" {
		t.Fatalf("disable: %+v, %v", status, err)
	}
	if _, err := session.AccessToken(ctx); err == nil {
		t.Fatal("disabled session returned a bearer token")
	}
	count := f.grantCount.Load()
	reopened := NewPlanService(f.service.dir)
	reopened.tokenURL, reopened.jwksURL, reopened.now = f.service.tokenURL, f.service.jwksURL, f.service.now
	statuses, err := reopened.Statuses(ctx)
	if err != nil || len(statuses) != 1 || statuses[0].RegistrationID != id || statuses[0].State != "disabled" || f.grantCount.Load() != count {
		t.Fatalf("disabled restart: %+v, %v", statuses, err)
	}
	flow, err = reopened.StartManual(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	authorize, _ = url.Parse(flow.AuthorizationURL)
	f.nonce = authorize.Query().Get("nonce")
	callback.Set("state", flow.State)
	status, err = reopened.CompleteManual(ctx, flow.State, flow.RedirectURI+"?"+callback.Encode())
	if err != nil || status.RegistrationID != id || !status.PlanProfile.Equal(profile) || !status.DeploymentConfirmed {
		t.Fatalf("same registration reauthorization: %+v, %v", status, err)
	}
	profile.Disabled = false
	if status, err := reopened.UpdateProfile(id, profile); err != nil || status.State != "ready" {
		t.Fatalf("resume: %+v, %v", status, err)
	}
	if status, err := reopened.Refresh(ctx, id); err != nil || !status.PlanProfile.Equal(profile) || status.State != "ready" {
		t.Fatalf("refresh: %+v, %v", status, err)
	}
	flow, err = reopened.StartManual(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.Remove(id); err != nil {
		t.Fatal(err)
	}
	if err := reopened.Remove(id); err != nil {
		t.Fatalf("repeat removal: %v", err)
	}
	callback.Set("state", flow.State)
	if _, err := reopened.CompleteManual(ctx, flow.State, flow.RedirectURI+"?"+callback.Encode()); err == nil {
		t.Fatal("a callback restored a removed connection")
	}
	if _, err := reopened.Status(ctx, id); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("removed record was still available: %v", err)
	}
	if statuses, err := reopened.StoredStatuses(); err != nil || len(statuses) != 0 {
		t.Fatalf("removed record remained in the credential list: %+v, %v", statuses, err)
	}
}
