package auth

import (
	"path/filepath"
	"runtime"
	"strings"
)

// IsInternalAuthStatePath accepts filesystem paths or AuthDir-relative IDs.
// Runtime state under the reserved directory is never a credential source.
func IsInternalAuthStatePath(authDir, candidate string) bool {
	if strings.TrimSpace(authDir) == "" || strings.TrimSpace(candidate) == "" {
		return false
	}
	native := func(value string) string {
		return filepath.FromSlash(strings.ReplaceAll(strings.TrimSpace(value), "\\", "/"))
	}
	root, err := filepath.Abs(native(authDir))
	if err != nil {
		return false
	}
	path := native(candidate)
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	reservedRoot := filepath.Join(root, "managed-quota")
	if authStatePathWithin(reservedRoot, path) {
		return true
	}
	return authStatePathWithin(resolveAuthStatePath(reservedRoot), resolveAuthStatePath(path))
}

func authStatePathWithin(root, candidate string) bool {
	if runtime.GOOS == "windows" {
		root, candidate = strings.ToLower(root), strings.ToLower(candidate)
	}
	relative, err := filepath.Rel(root, candidate)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func resolveAuthStatePath(path string) string {
	path = filepath.Clean(path)
	parent := path
	for {
		if resolved, err := filepath.EvalSymlinks(parent); err == nil {
			relative, errRel := filepath.Rel(parent, path)
			if errRel == nil {
				return filepath.Join(resolved, relative)
			}
			return path
		}
		next := filepath.Dir(parent)
		if next == parent {
			return path
		}
		parent = next
	}
}
