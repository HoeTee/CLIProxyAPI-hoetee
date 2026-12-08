package arkplan

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const managementURL = "https://ark.cn-beijing.volcengineapi.com/"

func readObservation(ctx context.Context, client *http.Client, ak, sk string) (Observation, error) {
	if ak == "" || sk == "" {
		return Observation{}, errors.New("Ark management AK/SK are unavailable")
	}
	collected := time.Now().UTC()
	var plan struct {
		PlanType string
		Status   string
		EndTime  time.Time
	}
	if err := managementCall(ctx, client, ak, sk, "GetPersonalPlan", `{"Plan":"AgentPlan"}`, collected, &plan); err != nil {
		return Observation{}, err
	}
	if plan.PlanType == "" || plan.Status == "" || plan.EndTime.IsZero() {
		return Observation{}, errors.New("GetPersonalPlan returned incomplete plan identity")
	}
	o := Observation{Tier: plan.PlanType, PlanStatus: plan.Status, PlanEndsAt: plan.EndTime, CollectedAt: collected}
	if !o.identityVerified(collected, time.Minute) {
		return o, nil
	}
	var windows struct {
		PlanType    string
		AFPDaily    *Window
		AFPMonthly  *Window
		AFPWeekly   *Window
		AFPFiveHour *Window
	}
	if err := managementCall(ctx, client, ak, sk, "GetAFPUsage", `{}`, collected, &windows); err != nil {
		return Observation{}, err
	}
	if !strings.EqualFold(strings.TrimSpace(windows.PlanType), o.Tier) {
		return Observation{}, fmt.Errorf("GetPersonalPlan (%q) and GetAFPUsage (%q) returned different plan tiers", o.Tier, windows.PlanType)
	}
	o.Daily, o.Monthly, o.Weekly, o.FiveHour = windows.AFPDaily, windows.AFPMonthly, windows.AFPWeekly, windows.AFPFiveHour
	return o, nil
}

func managementCall(ctx context.Context, client *http.Client, ak, sk, action, body string, at time.Time, result any) error {
	url := managementURL + "?Action=" + action + "&Version=2024-01-01"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		return err
	}
	signManagementRequest(req, ak, sk, body, at)
	var trusted http.Client
	if client != nil {
		trusted = *client
	}
	trusted.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := trusted.Do(req)
	if err != nil {
		return fmt.Errorf("%s could not reach Ark management", action)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("%s authentication failed (HTTP %d)", action, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s returned HTTP %d", action, resp.StatusCode)
	}
	const maxResponseBytes = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	var envelope struct {
		ResponseMetadata struct {
			Error *struct{ Code string }
		}
		Result json.RawMessage
	}
	if err != nil || len(raw) > maxResponseBytes || json.Unmarshal(raw, &envelope) != nil {
		return fmt.Errorf("%s returned an invalid management response", action)
	}
	if apiError := envelope.ResponseMetadata.Error; apiError != nil {
		code := strings.ToLower(apiError.Code)
		for _, category := range []string{"accessdenied", "unauthorized", "invalidaccesskey", "signature", "authentication", "forbidden"} {
			if strings.Contains(code, category) {
				return fmt.Errorf("%s authentication failed", action)
			}
		}
		return fmt.Errorf("%s reported a management error", action)
	}
	if len(envelope.Result) == 0 || json.Unmarshal(envelope.Result, result) != nil {
		return fmt.Errorf("%s returned an invalid management response", action)
	}
	return nil
}

func signManagementRequest(req *http.Request, ak, sk, body string, at time.Time) {
	const headers = "content-type;host;x-content-sha256;x-date"
	const contentType = "application/json"
	date := at.UTC().Format("20060102T150405Z")
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
	canonical := strings.Join([]string{
		req.Method, req.URL.EscapedPath(), req.URL.Query().Encode(),
		"content-type:" + contentType, "host:" + req.URL.Host,
		"x-content-sha256:" + digest, "x-date:" + date, "", headers, digest,
	}, "\n")
	scope := date[:8] + "/cn-beijing/ark/request"
	message := fmt.Sprintf("HMAC-SHA256\n%s\n%s\n%x", date, scope, sha256.Sum256([]byte(canonical)))
	key := []byte(sk)
	for part := range strings.SplitSeq(scope, "/") {
		key = sign(key, part)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-Date", date)
	req.Header.Set("X-Content-Sha256", digest)
	req.Header.Set("Authorization", fmt.Sprintf("HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%x", ak, scope, headers, sign(key, message)))
}

func sign(key []byte, message string) []byte {
	hasher := hmac.New(sha256.New, key)
	_, _ = hasher.Write([]byte(message))
	return hasher.Sum(nil)
}
