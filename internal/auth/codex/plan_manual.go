package codex

import (
	"context"
	"errors"
	"net/url"
)

// StartManual retains PKCE state on the server while the browser returns to its
// own loopback address. The administrator submits that URL through management.
func (s *PlanService) StartManual(ctx context.Context, registrationID string, profile ...PlanProfile) (PlanSignIn, error) {
	const redirect = "http://127.0.0.1:1455/auth/callback"
	authURL, state, err := s.Begin(ctx, redirect, registrationID, profile...)
	if err != nil {
		return PlanSignIn{}, err
	}
	s.mu.Lock()
	s.flows[state] = PlanFlowStatus{State: state, Status: "waiting", ManualCallback: true}
	s.mu.Unlock()
	return PlanSignIn{AuthorizationURL: authURL, State: state, RedirectURI: redirect}, nil
}

// CompleteManual accepts only the callback issued for the selected pending flow.
// It never makes an HTTP request to the supplied URL.
func (s *PlanService) CompleteManual(ctx context.Context, state, redirect string) (PlanStatus, error) {
	u, err := url.Parse(redirect)
	if err != nil || u.User != nil || u.Fragment != "" {
		return PlanStatus{}, errors.New("invalid callback URL")
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(q["state"]) != 1 || q.Get("state") != state ||
		(q.Get("code") == "" && q.Get("error") == "") {
		return PlanStatus{}, errors.New("callback must contain the current state and authorization result")
	}
	s.mu.Lock()
	pending, exists := s.pending[state]
	flow := s.flows[state]
	if !exists || !pending.ExpiresAt.After(s.now()) || !flow.ManualCallback || flow.Status != "waiting" {
		s.mu.Unlock()
		return PlanStatus{}, errors.New("authorization attempt is missing, expired or already submitted")
	}
	u.RawQuery = ""
	u.ForceQuery = false
	if u.String() != pending.RedirectURI {
		s.mu.Unlock()
		return PlanStatus{}, errors.New("callback address does not match this authorization attempt")
	}
	flow.Status = "verifying"
	s.flows[state] = flow
	s.mu.Unlock()

	status, completeErr := s.Complete(ctx, q)
	flow.Status = "complete"
	flow.Connection = &status
	if completeErr != nil {
		flow.Status = "failed"
		flow.Error = completeErr.Error()
		if status.RegistrationID == "" {
			flow.Connection = nil
		}
	}
	s.mu.Lock()
	s.flows[state] = flow
	s.mu.Unlock()
	return status, completeErr
}
