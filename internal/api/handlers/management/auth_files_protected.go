package management

import (
	"encoding/json"
	"os"

	baseauth "github.com/router-for-me/CLIProxyAPI/v7/internal/auth"
)

func protectedPlanAuthFile(path string, data []byte) bool {
	if baseauth.IsProtectedPlanPath(path) {
		return true
	}
	if data == nil {
		data, _ = os.ReadFile(path)
	}
	var metadata map[string]any
	return json.Unmarshal(data, &metadata) == nil && baseauth.IsProtectedPlanMetadata(metadata)
}
