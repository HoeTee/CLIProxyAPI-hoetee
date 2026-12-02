package provideridentity

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
)

var oauthPattern = regexp.MustCompile(`^oauth-([a-z0-9]+(?:-[a-z0-9]+)*)-([a-f0-9]{16})$`)

// New returns an instance identity without changing the protocol executor key.
func New(protocol, credentialID string) string {
	protocol = NormalizeProtocol(protocol)
	if protocol == "" || strings.TrimSpace(credentialID) == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(protocol + "\x00" + credentialID))
	return "oauth-" + protocol + "-" + hex.EncodeToString(sum[:8])
}

func NormalizeProtocol(protocol string) string {
	protocol = strings.ToLower(strings.TrimSpace(protocol))
	switch protocol {
	case "gemini":
		protocol = "gemini-cli"
	case "anthropic":
		protocol = "claude"
	case "kimi.com":
		protocol = "kimi"
	case "kimi.ai":
		protocol = "kimi-ai"
	}

	var out strings.Builder
	separator := false
	for _, ch := range protocol {
		if ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' {
			if separator && out.Len() > 0 {
				out.WriteByte('-')
			}
			out.WriteRune(ch)
			separator = false
		} else {
			separator = true
		}
	}
	return out.String()
}

func Valid(id string) bool { return oauthPattern.MatchString(id) }

func Protocol(id string) string {
	match := oauthPattern.FindStringSubmatch(id)
	if len(match) != 3 {
		return ""
	}
	return match[1]
}
