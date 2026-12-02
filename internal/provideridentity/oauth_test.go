package provideridentity

import "testing"

func TestOAuthIdentitySeparatesProtocolAndCredential(t *testing.T) {
	first := New("Claude", "credential-a")
	if first == "" || !Valid(first) || Protocol(first) != "claude" || first != New(" claude ", "credential-a") || first == New("claude", "credential-b") || first == New("gemini-cli", "credential-a") {
		t.Fatal("OAuth instance identity is unstable or ambiguous")
	}
	for _, id := range []string{"", "oauth-claude-invalid", "oauth-claude-1234567890123456-extra", "oauth-claude-1234567890ABCDEF"} {
		if Valid(id) || Protocol(id) != "" {
			t.Fatalf("invalid ID accepted: %q", id)
		}
	}
	if New("", "credential") != "" || New("claude", "") != "" {
		t.Fatal("empty identity material accepted")
	}
	if New("gemini", "credential") != New("gemini-cli", "credential") || New("anthropic", "credential") != New("claude", "credential") {
		t.Fatal("canonical protocol aliases changed credential identity")
	}
}
