package static

import _ "embed"

// ManagementHTML contains the management control panel bundled with the server.
//
// The bundle is pinned to a release compatible with the server's management API.
// It is used as the offline fallback when the default panel cannot be fetched.
//
//go:embed management.html
var ManagementHTML []byte
