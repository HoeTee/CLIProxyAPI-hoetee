package auth

import (
	"path/filepath"
	"strings"
)

const ProtectedPlanStoreName = "codex-plan-v1"
const OfficialPlanConnectionType = "chatgpt-plan-v1"

// IsProtectedPlanPath excludes the separate Plan credential namespace from all
// legacy token file operations, including aliases through existing symlinks.
func IsProtectedPlanPath(path string) bool {
	reserved := func(p string) bool {
		for _, part := range strings.Split(strings.ReplaceAll(filepath.Clean(p), "\\", "/"), "/") {
			if strings.EqualFold(part, ProtectedPlanStoreName) {
				return true
			}
		}
		return false
	}
	if reserved(path) {
		return true
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil && reserved(resolved) {
		return true
	}
	if resolved, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil && reserved(resolved) {
		return true
	}
	return false
}

// IsProtectedPlanMetadata rejects copying a protected registration to an
// ordinary legacy filename as a way to expose or import its bearer tokens.
func IsProtectedPlanMetadata(metadata map[string]any) bool {
	for _, key := range []string{"type", "connection_type"} {
		value, _ := metadata[key].(string)
		if strings.EqualFold(strings.TrimSpace(value), OfficialPlanConnectionType) {
			return true
		}
	}
	_, hostRecord := metadata["ext_agent_host_id"]
	return hostRecord
}
