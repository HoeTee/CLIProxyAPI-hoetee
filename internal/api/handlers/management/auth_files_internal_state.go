package management

import (
	"errors"
	"path/filepath"
	"strings"

	baseauth "github.com/router-for-me/CLIProxyAPI/v7/internal/auth"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

var errInternalAuthStateFile = errors.New("internal state and non-credential files are unavailable through authentication APIs")

func (h *Handler) isInternalStateAuthName(name string) bool {
	return h != nil && h.cfg != nil && baseauth.IsInternalAuthStatePath(h.cfg.AuthDir, name)
}

func (h *Handler) isInternalStateFilePath(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	if absolute, err := filepath.Abs(path); err == nil {
		path = absolute
	}
	return h.isInternalStateAuthName(path)
}

func (h *Handler) isNonCredentialAuth(auth *coreauth.Auth) bool {
	if auth == nil {
		return false
	}
	for _, name := range []string{auth.ID, auth.FileName} {
		if h.isInternalStateAuthName(name) {
			return true
		}
	}
	hasSource := false
	for _, key := range []string{coreauth.AttributePath, coreauth.AttributeSource, coreauth.AttributeVirtualSource} {
		path := strings.TrimSpace(authAttribute(auth, key))
		if h.isInternalStateFilePath(path) {
			return true
		}
		hasSource = hasSource || path != ""
	}
	provider := strings.TrimSpace(auth.Provider)
	typeValue, _ := auth.Metadata["type"].(string)
	return hasSource && !coreauth.IsPluginVirtualAuth(auth) && (provider == "" || provider == "unknown") && strings.TrimSpace(typeValue) == ""
}
