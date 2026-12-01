package management

import (
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"testing"
)

func TestQuotaRevisionChangesWhenPrivateClientKeyRotates(t *testing.T) {
	cfg := &config.Config{SDKConfig: config.SDKConfig{Clients: []config.ClientConfig{{ID: "user", APIKeySHA256: config.ClientKeyDigest("first-key")}}}}
	before := quotaConfigRevision(cfg)
	cfg.Clients[0].APIKeySHA256 = config.ClientKeyDigest("second-key")
	after := quotaConfigRevision(cfg)
	if before == "" || after == "" || before == after {
		t.Fatal("a rotated private key did not invalidate stale revisions")
	}
}
