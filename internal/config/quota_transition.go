package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ValidateQuotaPolicyTransition prevents a normal config edit from selecting an
// empty account/pool/journal while a previous journal still carries liability.
// It is also used by reload paths that do not originate in management handlers.
func ValidateQuotaPolicyTransition(previous, next *Config) error {
	if previous == nil {
		return nil
	}
	for _, provider := range []string{"glm-coding-plan", "codex", "deepseek"} {
		oldPolicy, oldErr := previous.QuotaPolicy(provider)
		newPolicy, newErr := next.QuotaPolicy(provider)
		if newErr == nil {
			if err := checkLegacyQuotaOpening(previous, provider, oldPolicy, newPolicy); err != nil {
				return err
			}
		}
		if oldErr != nil {
			continue
		}
		oldPath := strings.TrimSpace(oldPolicy.LedgerPath)
		newPath := strings.TrimSpace(newPolicy.LedgerPath)
		changed := newErr != nil || oldPolicy.AccountID != newPolicy.AccountID || oldPolicy.PoolID != newPolicy.PoolID
		if oldPath != "" {
			oldAbsolute, err := filepath.Abs(oldPath)
			if err != nil {
				return fmt.Errorf("resolve previous %s quota journal: %w", provider, err)
			}
			newAbsolute := ""
			if newPath != "" {
				newAbsolute, err = filepath.Abs(newPath)
				if err != nil {
					return fmt.Errorf("resolve next %s quota journal: %w", provider, err)
				}
			}
			changed = changed || filepath.Clean(oldAbsolute) != filepath.Clean(newAbsolute)
			if changed {
				if err := quotaTransitionJournalEmpty(provider, oldAbsolute); err != nil {
					return err
				}
			}
		}
	}
	for _, protocol := range []string{"glm-coding-plan", "deepseek"} {
		oldPools, errOld := previous.CompatibilityPools(protocol)
		newPools, errNew := next.CompatibilityPools(protocol)
		if errOld != nil || errNew != nil {
			return errors.New("cannot verify named quota pool transition")
		}
		for id, current := range newPools {
			if err := checkLegacyQuotaOpening(previous, protocol, oldPools[id].ProviderQuotaPolicy, current.ProviderQuotaPolicy); err != nil {
				return err
			}
		}
		for id, old := range oldPools {
			current, exists := newPools[id]
			if !exists || old.AccountID != current.AccountID || old.PoolID != current.PoolID || old.LedgerPath != current.LedgerPath {
				if old.LedgerPath != "" {
					if err := quotaTransitionJournalEmpty(id, old.LedgerPath); err != nil {
						return err
					}
				}
			}
		}
	}
	oldPools, errOld := previous.CodexPools()
	newPools, errNew := next.CodexPools()
	if errOld != nil || errNew != nil {
		return errors.New("cannot verify named Codex pool transition")
	}
	// A named Codex pool can be registered and budgeted before the monitor
	// verifies its opening cycle. Keep the legacy journal visible to the
	// runtime check, which has the upstream evidence needed to allow admission.
	if len(oldPools) > 0 || len(newPools) > 0 {
		if err := validateLegacyCodexJournalPath(previous, next); err != nil {
			return err
		}
	}
	for id, old := range oldPools {
		current, exists := newPools[id]
		if !exists || old.AccountID != current.AccountID || old.PoolID != current.PoolID || old.LedgerPath != current.LedgerPath {
			if old.LedgerPath != "" {
				if err := quotaTransitionJournalEmpty(id, old.LedgerPath); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func validateLegacyCodexJournalPath(previous, next *Config) error {
	paths := [2]string{}
	for i, cfg := range [2]*Config{previous, next} {
		path, err := cfg.LegacyQuotaLedgerPath("codex")
		if err != nil {
			return err
		}
		paths[i], err = filepath.Abs(path)
		if err != nil {
			return fmt.Errorf("resolve Codex legacy quota journal: %w", err)
		}
	}
	if paths[0] != paths[1] {
		return quotaTransitionJournalEmpty("codex", paths[0])
	}
	return nil
}

func checkLegacyQuotaOpening(previous *Config, provider string, old, next ProviderQuotaPolicy) error {
	if strings.TrimSpace(next.LedgerPath) == "" || (strings.TrimSpace(old.LedgerPath) != "" && (!next.Enabled || old.Enabled)) {
		return nil
	}
	path, err := previous.LegacyQuotaLedgerPath(provider)
	if err != nil {
		return err
	}
	return quotaTransitionJournalEmpty(provider, path)
}

// LegacyQuotaLedgerPath resolves the former plugin's journal path for both
// configuration transitions and runtime admission checks.
func (c *Config) LegacyQuotaLedgerPath(provider string) (string, error) {
	var legacy struct {
		Storage struct {
			Path string `yaml:"path"`
		} `yaml:"storage"`
	}
	entry := c.Plugins.Configs[quotaPluginID(provider)]
	if entry.Raw.Kind != 0 {
		if err := entry.Raw.Decode(&legacy); err != nil {
			return "", fmt.Errorf("decode %s legacy quota storage: %w", provider, err)
		}
	}
	if path := strings.TrimSpace(legacy.Storage.Path); path != "" {
		return path, nil
	}
	folder := quotaPluginID(provider)
	if provider == "glm-coding-plan" {
		folder = provider
	}
	return filepath.Join("logs", folder, "usage.ndjson"), nil
}

func quotaTransitionJournalEmpty(provider, path string) error {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("cannot verify previous %s quota journal; migration required: %w", provider, err)
	}
	if !info.Mode().IsRegular() || info.Size() > 0 {
		return fmt.Errorf("%s quota account, pool and journal binding cannot change while the previous ledger is nonempty; verified migration is required", provider)
	}
	return nil
}
