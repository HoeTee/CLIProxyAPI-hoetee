// Package buildinfo exposes compile-time metadata shared across the server.
package buildinfo

import "strings"

// The following variables are overridden via ldflags during release builds.
// Defaults cover local development builds.
var (
	// Version is the semantic version or git describe output of the binary.
	Version = "dev"

	// Commit is the git commit SHA baked into the binary.
	Commit = "none"

	// BuildDate records when the binary was built in UTC.
	BuildDate = "unknown"

	// BuildImage is the image reference used to build the binary.
	BuildImage = ""
)

// ResolveVersion uses an explicit build version or the image tag.
func ResolveVersion(explicitVersion, image string) string {
	if version := strings.TrimSpace(explicitVersion); version != "" {
		return version
	}
	name, _, _ := strings.Cut(strings.TrimSpace(image), "@")
	name = name[strings.LastIndexByte(name, '/')+1:]
	if _, tag, ok := strings.Cut(name, ":"); ok && tag != "" && tag != "latest" {
		return tag
	}
	return "dev"
}
