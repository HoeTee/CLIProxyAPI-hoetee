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
		if oldErr != nil {
			continue
		}
		newPolicy, newErr := next.QuotaPolicy(provider)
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
		if oldPath == "" && newPath != "" {
			// A legacy ledger is evidence to reconcile, never a zero opening balance.
			id := provider + "-key-quota"
			if provider == "glm-coding-plan" {
				id = "glm-key-quota"
			}
			var legacy struct {
				Storage struct {
					Path string `yaml:"path"`
				} `yaml:"storage"`
			}
			entry := previous.Plugins.Configs[id]
			if entry.Raw.Kind != 0 {
				if err := entry.Raw.Decode(&legacy); err != nil {
					return fmt.Errorf("decode previous %s quota policy: %w", provider, err)
				}
			}
			if strings.TrimSpace(legacy.Storage.Path) != "" {
				if err := quotaTransitionJournalEmpty(provider, legacy.Storage.Path); err != nil {
					return err
				}
			}
		}
	}
	return nil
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
