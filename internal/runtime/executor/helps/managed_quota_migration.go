package helps

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

// ensureManagedLedgerBinding never migrates an existing production ledger.
// Legacy liabilities must be inspected and explicitly reconciled before a v2
// ledger can become the enforcing source of truth.
func ensureManagedLedgerBinding(cfg *config.Config, provider string, p config.ProviderQuotaPolicy) error {
	if cfg.AuthDir == "" {
		return errors.New("an auth directory is required for persistent quota ledger bindings")
	}
	financialPath, errAbs := filepath.Abs(p.LedgerPath)
	if errAbs != nil {
		return errAbs
	}
	bindingPath, errAbs := filepath.Abs(filepath.Join(cfg.AuthDir, "managed-quota", "bindings.ndjson"))
	if errAbs != nil {
		return errAbs
	}
	if strings.EqualFold(financialPath, bindingPath) {
		return errors.New("financial and binding journals must be separate")
	}
	id := provider + "-key-quota"
	if provider == "glm-coding-plan" {
		id = "glm-key-quota"
	}
	var old struct {
		Storage struct {
			Path string `yaml:"path"`
		} `yaml:"storage"`
	}
	instance := cfg.Plugins.Configs[id]
	if instance.Raw.Kind != 0 {
		if err := instance.Raw.Decode(&old); err != nil {
			return err
		}
	}
	legacyPath := old.Storage.Path
	if legacyPath == "" {
		folder := id
		if provider == "glm-coding-plan" {
			folder = "glm-coding-plan"
		}
		legacyPath = filepath.Join("logs", folder, "usage.ndjson")
	}
	if info, err := os.Stat(legacyPath); err == nil && info.Size() > 0 {
		return fmt.Errorf("legacy %s ledger requires explicit migration review before managed admission", provider)
	} else if err != nil && !os.IsNotExist(err) {
		return errors.New("legacy quota responsibility cannot be inspected")
	}
	bindings, err := managedJournal(filepath.Join(cfg.AuthDir, "managed-quota", "bindings.ndjson"))
	if err != nil {
		return err
	}
	if errBind := bindings.BindLedger(provider, p.AccountID, p.PoolID, p.LedgerPath); errBind != nil {
		managedMeters.Lock()
		active := managedMeters.journals[filepath.Clean(financialPath)]
		managedMeters.Unlock()
		if active == nil || active.journal == nil {
			return errBind
		}
		// The first in-flight commit can publish its watermark while the file
		// is still empty. Wait for the writer, then repeat the same binding check.
		active.journal.Sequence()
		if errRetry := bindings.BindLedger(provider, p.AccountID, p.PoolID, p.LedgerPath); errRetry != nil {
			return errRetry
		}
	}
	j, err := managedJournal(p.LedgerPath)
	if err != nil {
		return err
	}
	// Read the watermark first. Sequence then waits for any journal commit
	// that published that watermark while holding the financial journal lock.
	required := bindings.RequiredLedgerSequence(provider)
	if j.Sequence() < required {
		return errors.New("quota journal is behind its durable binding; reconcile the interrupted commit before admission")
	}
	j.SetBeforeCommit(func(a quotameter.AttemptSnapshot) error { return bindings.RecordLedgerSequence(provider, a.Sequence) })
	return nil
}

func resolveManagedCycle(cfg *config.Config, provider string, p config.ProviderQuotaPolicy, up ManagedUpstreamState) (time.Time, error) {
	if provider == "deepseek" {
		return time.Time{}, nil
	}
	bindings, err := managedJournal(filepath.Join(cfg.AuthDir, "managed-quota", "bindings.ndjson"))
	if err != nil {
		return time.Time{}, err
	}
	return bindings.ResolveCycleAnchor(provider, p.AccountID, p.PoolID, p.WeeklyAnchor, up.WeeklyReset)
}
