package quotameter

import (
	"encoding/json"
	"testing"
)

func TestManagedRegistrationAcceptsEnabledNamedPoolsWithoutRootBinding(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{"config_yaml": []byte("enabled: true\nprovider-pools:\n  work:\n    enabled: true\n    account-id: work\n    pool-id: work\n    ledger-path: work.ndjson\n    reservation: '1'\n")})
	registration, managed, err := ManagedRegistration(raw, "glm-key-quota")
	if err != nil || !managed || registration == nil {
		t.Fatalf("named core quota contract was not negotiated: %v", err)
	}
	raw, _ = json.Marshal(map[string]any{"config_yaml": []byte("enabled: true\nprovider-pools:\n  work:\n    enabled: true\n    account-id: work\n")})
	if _, _, err := ManagedRegistration(raw, "glm-key-quota"); err == nil {
		t.Fatal("invalid named pool was accepted")
	}
}
