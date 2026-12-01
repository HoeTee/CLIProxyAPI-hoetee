package codex

import (
	"context"
	"crypto/hmac"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type PlanFlowStatus struct {
	State          string      `json:"state"`
	Status         string      `json:"status"`
	Connection     *PlanStatus `json:"connection,omitempty"`
	Error          string      `json:"error,omitempty"`
	ManualCallback bool        `json:"manual_callback,omitempty"`
}

type PlanSignIn struct {
	AuthorizationURL string `json:"authorization_url"`
	State            string `json:"state"`
	RedirectURI      string `json:"redirect_uri"`
}

// StartLoopback owns its callback listener and lifetime independently of the
// short-lived management HTTP request that starts sign-in.
func (s *PlanService) StartLoopback(ctx context.Context, registrationID string, profile ...PlanProfile) (PlanSignIn, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:1455")
	if err != nil {
		listener, err = net.Listen("tcp4", "127.0.0.1:0")
	}
	if err != nil {
		return PlanSignIn{}, fmt.Errorf("start Plan callback listener: %w", err)
	}
	redirect := "http://" + listener.Addr().String() + "/auth/callback"
	authURL, state, err := s.Begin(ctx, redirect, registrationID, profile...)
	if err != nil {
		_ = listener.Close()
		return PlanSignIn{}, err
	}
	s.mu.Lock()
	s.flows[state] = PlanFlowStatus{State: state, Status: "waiting"}
	s.mu.Unlock()
	var server *http.Server
	done := make(chan struct{})
	var once sync.Once
	stop := func() { once.Do(func() { close(done); _ = listener.Close() }) }
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/callback", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		query, parseErr := url.ParseQuery(r.URL.RawQuery)
		if parseErr != nil || !hmac.Equal([]byte(query.Get("state")), []byte(state)) {
			http.Error(w, "Invalid authorization callback.", http.StatusBadRequest)
			return
		}
		status, completeErr := s.Complete(r.Context(), query)
		s.mu.Lock()
		flow := PlanFlowStatus{State: state, Status: "complete", Connection: &status}
		if completeErr != nil {
			flow.Status = "failed"
			if status.RegistrationID == "" {
				flow.Connection = nil
			}
			flow.Error = completeErr.Error()
		}
		s.flows[state] = flow
		s.mu.Unlock()
		if completeErr != nil {
			http.Error(w, "Sign-in could not be verified. Return to CLIProxyAPI and start again.", http.StatusBadRequest)
		} else {
			_, _ = w.Write([]byte("Sign-in verified. Return to CLIProxyAPI to review Plan permission and deployment status."))
		}
		stop()
	})
	server = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = server.Serve(listener) }()
	go func() {
		timer := time.NewTimer(10 * time.Minute)
		defer timer.Stop()
		select {
		case <-done:
		case <-timer.C:
			s.mu.Lock()
			delete(s.pending, state)
			s.flows[state] = PlanFlowStatus{State: state, Status: "expired", Error: "Authorization attempt expired"}
			s.mu.Unlock()
			stop()
		}
	}()
	return PlanSignIn{AuthorizationURL: authURL, State: state, RedirectURI: redirect}, nil
}

func (s *PlanService) Flow(state string) (PlanFlowStatus, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	flow, ok := s.flows[state]
	if ok && flow.ManualCallback && flow.Status == "waiting" {
		if pending, exists := s.pending[state]; !exists || !pending.ExpiresAt.After(s.now()) {
			delete(s.pending, state)
			flow.Status = "expired"
			s.flows[state] = flow
		}
	}
	return flow, ok
}

func (s *PlanService) Statuses(ctx context.Context) ([]PlanStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureHost(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	statuses := make([]PlanStatus, 0)
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" || entry.Name() == "host.json" {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		if strings.HasPrefix(id, "pending-") {
			if registration, errRegistration := s.incompleteRegistration(id); errRegistration == nil {
				statuses = append(statuses, incompletePlanStatus(id, registration))
			}
			continue
		}
		if disabled, ok := s.disabledStoredStatus(id); ok {
			statuses = append(statuses, disabled)
			continue
		}
		c, errLoad := s.loadVerified(ctx, id)
		if errLoad != nil {
			if stored, err := s.readStoredStatus(id); err == nil {
				statuses = append(statuses, stored)
			} else {
				statuses = append(statuses, PlanStatus{ConnectionType: PlanConnectionType, RegistrationID: id, State: "verification_required", Reason: "Stored identity requires fresh sign-in"})
			}
			continue
		}
		if !c.Revoked && c.RefreshToken != "" && (!c.ExpiresAt.After(s.now().Add(time.Minute)) || !c.IdentityExpiresAt.After(s.now().Add(time.Minute))) {
			if _, errRefresh := s.refreshLocked(ctx, id); errRefresh != nil {
				status := s.status(id, s.validated[id])
				if status.State != "revoked" {
					status.State, status.Reason = "refresh_required", "Plan credentials could not be renewed"
				}
				statuses = append(statuses, status)
				continue
			}
			c = s.validated[id]
		}
		statuses = append(statuses, s.status(id, c))
	}
	return statuses, nil
}
