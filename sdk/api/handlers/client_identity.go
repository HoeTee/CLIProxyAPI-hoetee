package handlers

import (
	"sync/atomic"

	internalconfig "github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	coreusage "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/usage"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/config"
)

type clientIdentityValues struct {
	Clients map[string]coreusage.RequestIdentity
	Tenants map[string]string
}

type clientIdentityIndex struct {
	current atomic.Pointer[clientIdentityValues]
}

func (index *clientIdentityIndex) publish(cfg *config.SDKConfig) {
	values := clientIdentityValues{Clients: map[string]coreusage.RequestIdentity{}, Tenants: map[string]string{internalconfig.DefaultTenantID: "默认租户"}}
	if cfg != nil {
		for _, tenant := range cfg.Tenants {
			values.Tenants[tenant.ID] = cfg.TenantName(tenant.ID)
		}
		for _, client := range cfg.Clients {
			tenant := internalconfig.EffectiveTenantID(client)
			if name := cfg.TenantName(tenant); name != "" {
				values.Clients[client.ID] = coreusage.RequestIdentity{TenantID: tenant, TenantName: name, UserName: internalconfig.EffectiveClientName(client)}
			}
		}
	}
	index.current.Store(&values)
}

func (h *BaseAPIHandler) historyIdentityForClient(id string) *coreusage.RequestIdentity {
	if h == nil {
		return nil
	}
	values := h.clientIdentities.current.Load()
	if values == nil {
		return nil
	}
	value, ok := values.Clients[id]
	if !ok {
		return nil
	}
	return &value
}

// ClientIdentityDirectory returns a detached, credential-free runtime snapshot.
func (h *BaseAPIHandler) ClientIdentityDirectory() map[string]coreusage.RequestIdentity {
	out := map[string]coreusage.RequestIdentity{}
	if h != nil {
		if values := h.clientIdentities.current.Load(); values != nil {
			for id, identity := range values.Clients {
				out[id] = identity
			}
		}
	}
	return out
}

func (h *BaseAPIHandler) TenantIdentityDirectory() map[string]string {
	out := map[string]string{}
	if h != nil {
		if values := h.clientIdentities.current.Load(); values != nil {
			for id, name := range values.Tenants {
				out[id] = name
			}
		}
	}
	return out
}
