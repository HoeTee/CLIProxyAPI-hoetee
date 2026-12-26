package codex

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var ErrPlanCatalogStale = errors.New("official Plan account model catalog could not be refreshed; the last verified models remain active")

func incompletePlanStatus(id string, registration planIncompleteRegistration) PlanStatus {
	status := PlanStatus{
		ConnectionType: PlanConnectionType, RegistrationID: id, ClientID: registration.ClientID,
		PlanProfile: registration.PlanProfile, State: "registration_incomplete",
		Reason: "Issued registration retained; start a fresh sign-in",
	}
	if status.Disabled {
		status.State = "disabled"
		status.Reason = "Plan connection disabled by the administrator"
	}
	return status
}

func (s *PlanService) storedStatus(id string, c *planCredentials) PlanStatus {
	status := s.status(id, c)
	if s.validated[id] == nil {
		status.IdentityVerified = false
		status.PlanAuthorized = false
		if !status.Disabled && status.State != "revoked" {
			status.State = "verification_required"
			status.Reason = "Stored identity requires verification"
		}
	}
	return status
}

// StoredStatuses reads only the local directory. Opening the credential list
// must not contact the token service or rotate a refresh token.
func (s *PlanService) StoredStatuses() ([]PlanStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := s.ensureHost(); err != nil {
		return nil, err
	}
	var statuses []PlanStatus
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		status, err := s.readStoredStatus(id)
		if err == nil {
			statuses = append(statuses, status)
		}
	}
	return statuses, nil
}

func (s *PlanService) StoredStatus(id string) (PlanStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureHost(); err != nil {
		return PlanStatus{}, err
	}
	return s.readStoredStatus(id)
}

func (s *PlanService) readStoredStatus(id string) (PlanStatus, error) {
	if strings.HasPrefix(id, "pending-") {
		record, err := s.incompleteRegistration(id)
		if err != nil {
			return PlanStatus{}, err
		}
		return incompletePlanStatus(id, record), nil
	}
	record := s.validated[id]
	if record == nil {
		var err error
		record, err = s.readPlanCredentials(id)
		if err != nil {
			return PlanStatus{}, err
		}
	}
	return s.storedStatus(id, record), nil
}

func (s *PlanService) UpdateProfile(id string, profile PlanProfile) (PlanStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureHost(); err != nil {
		return PlanStatus{}, err
	}
	path := filepath.Join(s.dir, id+".json")
	if strings.HasPrefix(id, "pending-") {
		record, err := s.incompleteRegistration(id)
		if err != nil {
			return PlanStatus{}, err
		}
		if !record.PlanProfile.Equal(profile) {
			record.PlanProfile = profile
			if err := planWriteAtomic(path, record); err != nil {
				return PlanStatus{}, err
			}
		}
		return incompletePlanStatus(id, record), nil
	}
	record, err := s.readPlanCredentials(id)
	if err != nil {
		return PlanStatus{}, err
	}
	if !record.PlanProfile.Equal(profile) {
		record.PlanProfile = profile
		if err := planWriteAtomic(path, record); err != nil {
			return PlanStatus{}, err
		}
	}
	if verified := s.validated[id]; verified != nil {
		updated := *verified
		updated.PlanProfile = profile
		s.validated[id] = &updated
		record = &updated
	}
	return s.storedStatus(id, record), nil
}

func (s *PlanService) Remove(id string) error {
	if !validPlanRegistrationID(strings.TrimPrefix(id, "pending-")) {
		return os.ErrNotExist
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(filepath.Join(s.dir, id+".json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	delete(s.validated, id)
	for state, pending := range s.pending {
		if id == pending.RegistrationID {
			delete(s.pending, state)
			flow := s.flows[state]
			flow.Status, flow.Error = "failed", "Plan connection was removed"
			s.flows[state] = flow
		}
	}
	return nil
}

func (s *PlanService) disabledStoredStatus(id string) (PlanStatus, bool) {
	record := s.validated[id]
	if record == nil {
		record, _ = s.readPlanCredentials(id)
	}
	if record != nil && record.Disabled {
		return s.storedStatus(id, record), true
	}
	return PlanStatus{}, false
}

func (p PlanProfile) Equal(other PlanProfile) bool {
	return p.ProviderName == other.ProviderName && p.ModelPrefix == other.ModelPrefix && p.Disabled == other.Disabled && slices.Equal(p.ModelAliases, other.ModelAliases)
}
