package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

type ProviderNamespace struct {
	ID, Name, Prefix string
	Models           []string
}

func PublicModelName(prefix, model string) string {
	if prefix = strings.TrimSpace(prefix); prefix != "" {
		return prefix + "-" + model
	}
	return model
}

func ValidateProviderNamespaceRows(rows []ProviderNamespace) error {
	names, prefixes, models := map[string]ProviderNamespace{}, map[string]ProviderNamespace{}, map[string]ProviderNamespace{}
	for _, row := range rows {
		if row.Name == "" || utf8.RuneCountInString(row.Name) > 80 || strings.IndexFunc(row.Name, unicode.IsControl) >= 0 {
			return fmt.Errorf("provider %q requires a name of 1 to 80 characters without control characters", row.ID)
		}
		key := strings.ToLower(strings.TrimSpace(row.Name))
		if previous, exists := names[key]; exists && previous.ID != row.ID {
			return fmt.Errorf("provider name %q is occupied by provider %q", row.Name, previous.Name)
		}
		names[key] = row
		if row.Prefix != "" {
			if strings.ContainsAny(row.Prefix, "/\\") || strings.IndexFunc(row.Prefix, unicode.IsSpace) >= 0 || strings.IndexFunc(row.Prefix, unicode.IsControl) >= 0 {
				return fmt.Errorf("provider %q has an invalid model prefix %q", row.Name, row.Prefix)
			}
			if previous, exists := prefixes[row.Prefix]; exists && previous.ID != row.ID {
				return fmt.Errorf("model prefix %q is occupied by provider %q", row.Prefix, previous.Name)
			}
			prefixes[row.Prefix] = row
		}
		for _, model := range row.Models {
			model = PublicModelName(row.Prefix, strings.TrimSpace(model))
			if previous, exists := models[model]; exists && previous.ID != row.ID {
				return fmt.Errorf("public model %q is occupied by provider %q", model, previous.Name)
			}
			models[model] = row
		}
	}
	return nil
}

func (cfg *Config) ProviderNamespaces() []ProviderNamespace {
	if cfg == nil {
		return nil
	}
	rows := make([]ProviderNamespace, 0, len(cfg.OpenAICompatibility))
	entries := append([]OpenAICompatibility(nil), cfg.OpenAICompatibility...)
	sort.SliceStable(entries, func(i, j int) bool {
		return entries[i].CreatedOrder != 0 && (entries[j].CreatedOrder == 0 || entries[i].CreatedOrder < entries[j].CreatedOrder)
	})
	for _, entry := range entries {
		row := ProviderNamespace{ID: entry.ProviderKey(), Name: strings.TrimSpace(entry.Name), Prefix: strings.TrimSpace(entry.Prefix)}
		for _, model := range entry.Models {
			name := strings.TrimSpace(model.Alias)
			if name == "" {
				name = strings.TrimSpace(model.Name)
			}
			if name != "" {
				row.Models = append(row.Models, name)
			}
		}
		rows = append(rows, row)
	}
	add := func(id, prefix string, models []string) {
		rows = append(rows, ProviderNamespace{ID: id, Name: id, Prefix: prefix, Models: models})
	}
	for _, entry := range cfg.CodexKey {
		models := []string{}
		for _, model := range entry.Models {
			name := model.Alias
			if name == "" {
				name = model.Name
			}
			models = append(models, name)
		}
		if len(models) == 0 {
			for _, model := range registry.GetCodexProModels() {
				models = append(models, model.ID)
			}
		}
		add("codex-api", entry.Prefix, models)
	}
	for _, entry := range cfg.ClaudeKey {
		models := []string{}
		for _, model := range entry.Models {
			name := model.Alias
			if name == "" {
				name = model.Name
			}
			models = append(models, name)
		}
		add("claude-api", entry.Prefix, models)
	}
	for _, entry := range cfg.GeminiKey {
		models := []string{}
		for _, model := range entry.Models {
			name := model.Alias
			if name == "" {
				name = model.Name
			}
			models = append(models, name)
		}
		add("gemini-api", entry.Prefix, models)
	}
	return rows
}

func (cfg *Config) ValidateProviderNamespaces() error {
	if cfg == nil {
		return nil
	}
	names, ids := map[string]string{}, map[string]string{}
	for _, entry := range cfg.OpenAICompatibility {
		key := strings.ToLower(strings.TrimSpace(entry.Name))
		if owner, ok := names[key]; ok {
			return fmt.Errorf("duplicate OpenAI-compatible provider name %q is occupied by provider %q", entry.Name, owner)
		}
		names[key] = entry.Name
		if owner, ok := ids[entry.ProviderKey()]; ok {
			return fmt.Errorf("provider identity %q is occupied by provider %q", entry.ProviderKey(), owner)
		}
		ids[entry.ProviderKey()] = entry.Name
	}
	return ValidateProviderNamespaceRows(cfg.ProviderNamespaces())
}

func providerConnectionFingerprint(entry OpenAICompatibility) string {
	keys := make([]string, 0, len(entry.APIKeyEntries))
	for _, key := range entry.APIKeyEntries {
		if strings.TrimSpace(key.APIKey) != "" {
			keys = append(keys, strings.TrimSpace(key.APIKey))
		}
	}
	if len(keys) == 0 {
		return ""
	}
	sort.Strings(keys)
	raw, _ := json.Marshal(struct {
		URL  string
		Keys []string
	}{strings.TrimRight(strings.TrimSpace(entry.BaseURL), "/"), keys})
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

// PreserveProviderIdentities carries private identity through legacy JSON writes.
func (cfg *Config) PreserveProviderIdentities(previous *Config) {
	maxOrder := uint64(0)
	if previous != nil {
		maxOrder = previous.NextProviderCreationOrder() - 1
		for _, entry := range previous.OpenAICompatibility {
			if entry.CreatedOrder > maxOrder {
				maxOrder = entry.CreatedOrder
			}
		}
	}
	for i := range cfg.OpenAICompatibility {
		entry := &cfg.OpenAICompatibility[i]
		if previous != nil && entry.ProviderID == "" {
			for _, old := range previous.OpenAICompatibility {
				if strings.EqualFold(entry.Name, old.Name) {
					entry.ProviderID, entry.CreatedOrder = old.ProviderKey(), old.CreatedOrder
					break
				}
			}
			if entry.ProviderID == "" {
				fingerprint := providerConnectionFingerprint(*entry)
				matches := []OpenAICompatibility{}
				if fingerprint != "" {
					for _, old := range previous.OpenAICompatibility {
						if providerConnectionFingerprint(old) == fingerprint {
							matches = append(matches, old)
						}
					}
				}
				if len(matches) == 1 {
					entry.ProviderID, entry.CreatedOrder = matches[0].ProviderKey(), matches[0].CreatedOrder
				}
			}
		}
		if entry.ProviderID == "" {
			entry.ProviderID = OpenAICompatibleProviderKey(entry.Name)
		}
		if entry.CreatedOrder == 0 {
			maxOrder++
			entry.CreatedOrder = maxOrder
		}
	}
}

// BillingProvider uses trusted connection configuration, never public prefixes.
func (p OpenAICompatibility) BillingProvider() string {
	if p.Protocol == "ark-agent-plan" || p.Protocol == "ark-payg" {
		return p.Protocol
	}
	u, err := url.Parse(strings.TrimSpace(p.BaseURL))
	if err == nil && u.Scheme == "https" && u.User == nil && u.RawQuery == "" && u.Fragment == "" {
		path := strings.TrimRight(u.Path, "/")
		if u.Host == "open.bigmodel.cn" && path == "/api/coding/paas/v4" {
			return "glm-coding-plan"
		}
		if u.Host == "api.deepseek.com" && (path == "" || path == "/v1") {
			return "deepseek"
		}
	}
	return ""
}

func (cfg *Config) ProtocolProvider(id string) string {
	if cfg != nil {
		for _, entry := range cfg.OpenAICompatibility {
			if entry.ProviderKey() == id {
				return entry.BillingProvider()
			}
		}
	}
	return quotameter.CanonicalProvider(id)
}

func (cfg *Config) CompatibilityQuotaAccount(entry OpenAICompatibility) string {
	protocol := entry.BillingProvider()
	if quotameter.CanonicalProvider(entry.ProviderKey()) == protocol {
		if p, err := cfg.QuotaPolicy(protocol); err == nil && p.AccountID != "" {
			return p.AccountID
		}
	}
	return entry.ProviderKey()
}

func (cfg *Config) ConfiguredQuotaModels(provider string) ([]string, bool) {
	if cfg == nil {
		return nil, false
	}
	models, found := []string{}, false
	for _, entry := range cfg.OpenAICompatibility {
		matches := entry.ProviderKey() == provider || entry.BillingProvider() == provider && quotameter.CanonicalProvider(entry.ProviderKey()) == provider
		if !matches {
			continue
		}
		found = true
		for _, model := range entry.Models {
			if name := strings.TrimSpace(model.Name); name != "" {
				models = append(models, name)
			}
		}
	}
	sort.Strings(models)
	compact := models[:0]
	for _, model := range models {
		if len(compact) == 0 || compact[len(compact)-1] != model {
			compact = append(compact, model)
		}
	}
	return compact, found
}

// ValidateProviderNamespaceTransition reports the current resource owner even
// when the edited credential predates the provider that owns that resource.
func ValidateProviderNamespaceTransition(previous, next []ProviderNamespace) error {
	type owners struct{ names, prefixes, models map[string]ProviderNamespace }
	index := func(rows []ProviderNamespace) owners {
		out := owners{map[string]ProviderNamespace{}, map[string]ProviderNamespace{}, map[string]ProviderNamespace{}}
		for _, row := range rows {
			out.names[strings.ToLower(strings.TrimSpace(row.Name))] = row
			if row.Prefix != "" {
				out.prefixes[row.Prefix] = row
			}
			for _, model := range row.Models {
				out.models[PublicModelName(row.Prefix, model)] = row
			}
		}
		return out
	}
	old := index(previous)
	seen := owners{map[string]ProviderNamespace{}, map[string]ProviderNamespace{}, map[string]ProviderNamespace{}}
	check := func(kind, key string, row ProviderNamespace, existing, prior map[string]ProviderNamespace) error {
		if other, ok := existing[key]; ok && other.ID != row.ID {
			owner := other
			if recorded, ok := prior[key]; ok && (recorded.ID == other.ID || recorded.ID == row.ID) {
				owner = recorded
			}
			return fmt.Errorf("%s %q is occupied by provider %q", kind, key, owner.Name)
		}
		existing[key] = row
		return nil
	}
	for _, row := range next {
		if err := check("provider name", strings.ToLower(strings.TrimSpace(row.Name)), row, seen.names, old.names); err != nil {
			return err
		}
		if row.Prefix != "" {
			if err := check("model prefix", row.Prefix, row, seen.prefixes, old.prefixes); err != nil {
				return err
			}
		}
		for _, model := range row.Models {
			if err := check("public model", PublicModelName(row.Prefix, model), row, seen.models, old.models); err != nil {
				return err
			}
		}
	}
	return ValidateProviderNamespaceRows(next)
}

func (cfg *Config) ProviderCreationOrder(id string) uint64 {
	if cfg == nil {
		return 0
	}
	for _, entry := range cfg.OpenAICompatibility {
		if entry.ProviderKey() == id {
			return entry.CreatedOrder
		}
	}
	if id == "codex" {
		if policy, err := cfg.QuotaPolicy("codex"); err == nil {
			return policy.CreatedOrder
		}
	}
	if pools, err := cfg.CodexPools(); err == nil {
		return pools[id].CreatedOrder
	}
	return 0
}

func (cfg *Config) NextProviderCreationOrder() uint64 {
	next := uint64(1)
	for _, entry := range cfg.OpenAICompatibility {
		if entry.CreatedOrder >= next {
			next = entry.CreatedOrder + 1
		}
	}
	if policy, err := cfg.QuotaPolicy("codex"); err == nil && policy.CreatedOrder >= next {
		next = policy.CreatedOrder + 1
	}
	if pools, err := cfg.CodexPools(); err == nil {
		for _, pool := range pools {
			if pool.CreatedOrder >= next {
				next = pool.CreatedOrder + 1
			}
		}
	}
	return next
}
