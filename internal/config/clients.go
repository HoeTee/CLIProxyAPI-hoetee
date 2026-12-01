package config

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/provideridentity"
)

// ValidateClients rejects ambiguous identities and invalid quota values.
func (c *SDKConfig) ValidateClients() error {
	return c.validateClients(nil)
}

func (c *SDKConfig) validateClients(compatibility []OpenAICompatibility, additionalProviders ...string) error {
	if c == nil {
		return nil
	}
	if err := c.ValidateTenants(); err != nil {
		return err
	}
	ids := make(map[string]struct{}, len(c.Clients))
	keys := make(map[string]struct{}, len(c.Clients))
	providers := map[string]struct{}{"codex": {}, "deepseek": {}, "glm-coding-plan": {}}
	for _, id := range additionalProviders {
		providers[id] = struct{}{}
	}
	for _, entry := range compatibility {
		if strings.TrimSpace(entry.BaseURL) == "" {
			continue
		}
		provider := entry.ProviderKey()
		switch provider {
		case "openai-compatible-deepseek", "openai-compatible-glm-coding-plan":
			if entry.BillingProvider() != "" {
				continue
			}
		}
		if !strings.Contains(provider, ",") {
			providers[provider] = struct{}{}
		}
	}
	for i := range c.Clients {
		client := &c.Clients[i]
		client.ID = strings.TrimSpace(client.ID)
		client.APIKey = strings.TrimSpace(client.APIKey)
		client.APIKeySHA256 = strings.ToLower(strings.TrimSpace(client.APIKeySHA256))
		if err := c.ValidateClientIdentity(*client); err != nil {
			return fmt.Errorf("clients[%d]: %w", i, err)
		}
		if client.ID == "" || (client.APIKey == "") == (client.APIKeySHA256 == "") {
			return fmt.Errorf("clients[%d] requires id and exactly one of api-key or api-key-sha256", i)
		}
		keyDigest := client.APIKeySHA256
		if keyDigest != "" {
			if decoded, err := hex.DecodeString(keyDigest); err != nil || len(decoded) != sha256.Size {
				return fmt.Errorf("clients[%d] has an invalid api-key-sha256", i)
			}
		} else {
			keyDigest = ClientKeyDigest(client.APIKey)
		}
		if _, exists := ids[client.ID]; exists {
			return fmt.Errorf("duplicate client id %q", client.ID)
		}
		if _, exists := keys[keyDigest]; exists {
			return fmt.Errorf("duplicate client api-key at clients[%d]", i)
		}
		ids[client.ID] = struct{}{}
		keys[keyDigest] = struct{}{}
		for j, provider := range client.AllowedProviders {
			provider = strings.ToLower(strings.TrimSpace(provider))
			if _, exists := providers[provider]; !exists && !provideridentity.Valid(provider) {
				return fmt.Errorf("client %q has an unsupported allowed provider", client.ID)
			}
			client.AllowedProviders[j] = provider
		}
		slices.Sort(client.AllowedProviders)
		client.AllowedProviders = slices.Compact(client.AllowedProviders)
		if client.Quotas.Codex != nil && (client.Quotas.Codex.WeeklyCredits < 0 || (client.Quotas.Codex.WeeklyCredits == 0 && client.Quotas.Codex.WeeklyUSD != 0 && !positiveFinite(client.Quotas.Codex.WeeklyUSD))) {
			return fmt.Errorf("client %q codex.weekly-usd must be positive", client.ID)
		}
		if client.Quotas.DeepSeek != nil && (client.Quotas.DeepSeek.LimitCNY < 0 || math.IsNaN(client.Quotas.DeepSeek.LimitCNY) || math.IsInf(client.Quotas.DeepSeek.LimitCNY, 0)) {
			return fmt.Errorf("client %q deepseek.limit-cny must be positive", client.ID)
		}
		if client.Quotas.GLM != nil && !client.Quotas.GLM.Valid() {
			return fmt.Errorf("client %q GLM token limits must be positive integers or null", client.ID)
		}
	}
	return nil
}

// ClientKeyDigest stores generated credentials without keeping the bearer token.
func ClientKeyDigest(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func positiveFinite(value float64) bool {
	return value > 0 && !math.IsNaN(value) && !math.IsInf(value, 0)
}
