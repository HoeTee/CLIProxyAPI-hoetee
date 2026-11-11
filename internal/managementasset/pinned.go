package managementasset

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v7/static"
	log "github.com/sirupsen/logrus"
)

// PinnedManagementSHA256 identifies the bundled panel release compatible with this server.
const PinnedManagementSHA256 = "51b24db8170a5414875602c2f4e35017185b1c1dd7e9a6b1c0de69905a81e997"

const defaultManagementRepositoryPath = "router-for-me/cli-proxy-api-management-center"

// IsPinnedManagementHTML reports whether the file is the bundled compatible panel.
func IsPinnedManagementHTML(path string) bool {
	hash, err := fileSHA256(path)
	return err == nil && strings.EqualFold(hash, PinnedManagementSHA256)
}

// EnsurePinnedManagementHTML restores the bundled compatible panel when needed.
func EnsurePinnedManagementHTML(staticDir string) bool {
	staticDir = strings.TrimSpace(staticDir)
	if staticDir == "" {
		log.Debug("management asset pinned restore skipped: empty static directory")
		return false
	}

	localPath := filepath.Join(staticDir, managementAssetName)
	if IsPinnedManagementHTML(localPath) {
		return true
	}

	digest := sha256.Sum256(static.ManagementHTML)
	actualHash := hex.EncodeToString(digest[:])
	if !strings.EqualFold(actualHash, PinnedManagementSHA256) {
		log.Errorf("bundled management asset hash mismatch: expected %s got %s", PinnedManagementSHA256, actualHash)
		return false
	}

	if err := os.MkdirAll(staticDir, 0o755); err != nil {
		log.WithError(err).Warn("failed to prepare static directory for bundled management asset")
		return false
	}
	if err := atomicWriteFile(localPath, static.ManagementHTML); err != nil {
		log.WithError(err).Warn("failed to restore bundled management asset")
		return false
	}
	if !IsPinnedManagementHTML(localPath) {
		log.Error("bundled management asset verification failed after restore")
		return false
	}

	log.Infof("management asset restored to compatible release (hash=%s)", PinnedManagementSHA256)
	return true
}

// ShouldUsePinnedManagementHTML reports whether the default panel must remain pinned.
// Explicit MANAGEMENT_STATIC_PATH values are treated as custom panels and are not replaced.
func ShouldUsePinnedManagementHTML(panelRepository string) bool {
	if strings.TrimSpace(os.Getenv("MANAGEMENT_STATIC_PATH")) != "" {
		return false
	}
	return IsDefaultManagementPanelRepository(panelRepository)
}

// IsDefaultManagementPanelRepository recognizes the official repository and its default endpoints.
func IsDefaultManagementPanelRepository(panelRepository string) bool {
	repository := strings.ToLower(strings.TrimSpace(panelRepository))
	for strings.HasSuffix(repository, "/") {
		repository = strings.TrimSuffix(repository, "/")
	}
	repository = strings.TrimSuffix(repository, ".git")

	switch repository {
	case "",
		defaultManagementRepositoryPath,
		"github.com/" + defaultManagementRepositoryPath,
		"www.github.com/" + defaultManagementRepositoryPath,
		"http://github.com/" + defaultManagementRepositoryPath,
		"https://github.com/" + defaultManagementRepositoryPath,
		"http://www.github.com/" + defaultManagementRepositoryPath,
		"https://www.github.com/" + defaultManagementRepositoryPath,
		"https://api.github.com/repos/" + defaultManagementRepositoryPath:
		return true
	}

	if strings.HasPrefix(repository, "https://api.github.com/repos/"+defaultManagementRepositoryPath+"/") {
		repository = strings.TrimSuffix(repository, "/releases/latest")
		repository = strings.TrimSuffix(repository, "/releases/tags/v1.24.2")
		return repository == "https://api.github.com/repos/"+defaultManagementRepositoryPath
	}

	return false
}
