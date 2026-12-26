package helps

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	return ensureManagedLedgerBindingWithCutover(cfg, provider, p, time.Time{})
}

func ensureManagedLedgerBindingWithCutover(cfg *config.Config, provider string, p config.ProviderQuotaPolicy, verifiedWeekStart time.Time) error {
	if cfg.AuthDir == "" {
		return errors.New("an auth directory is required for persistent quota ledger bindings")
	}
	financialPath, errAbs := filepath.Abs(p.LedgerPath)
	if errAbs != nil {
		return errAbs
	}
	bindingPath, errAbs := filepath.Abs(managedBindingPath(cfg, p))
	if errAbs != nil {
		return errAbs
	}
	if strings.EqualFold(financialPath, bindingPath) {
		return errors.New("financial and binding journals must be separate")
	}
	legacyPath, err := cfg.LegacyQuotaLedgerPath(provider)
	if err != nil {
		return err
	}
	if info, err := os.Stat(legacyPath); err == nil && (!info.Mode().IsRegular() || info.Size() > 0) {
		if provider != "codex" || !info.Mode().IsRegular() || !expiredLegacyCodexLedger(legacyPath, p, verifiedWeekStart) {
			return fmt.Errorf("legacy %s ledger requires explicit migration review before managed admission", provider)
		}
	} else if err != nil && !os.IsNotExist(err) {
		return errors.New("legacy quota responsibility cannot be inspected")
	}
	bindings, err := managedJournal(managedBindingPath(cfg, p))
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

// expiredLegacyCodexLedger only recognizes finalized charges written by the
// old USD meter. Crossing the verified week boundary never converts those charges.
func expiredLegacyCodexLedger(path string, p config.ProviderQuotaPolicy, weekStart time.Time) bool {
	managedMeters.Lock()
	lookup := managedMeters.lookup
	managedMeters.Unlock()
	if lookup == nil {
		return false
	}
	contract, ok := lookup(quotameter.QuotaPluginID("codex")).(interface{ QuotaContractVersion() int })
	if !ok || contract.QuotaContractVersion() != quotameter.ContractVersion {
		return false
	}
	if info, err := os.Stat(p.LedgerPath); err == nil && info.Size() > 0 {
		journal, errOpen := managedJournal(p.LedgerPath)
		if errOpen != nil {
			return false
		}
		if cycle, exists := journal.CodexCycle(p.AccountID, p.PoolID); exists {
			weekStart = cycle.Start
		}
	} else if err != nil && !os.IsNotExist(err) {
		return false
	}
	if weekStart.IsZero() {
		return false
	}
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()
	seen := make(map[string]struct{})
	input := bufio.NewScanner(file)
	for input.Scan() {
		line := bytes.TrimSpace(input.Bytes())
		if len(line) == 0 {
			continue
		}
		var charge struct {
			Time       time.Time `json:"time"`
			RequestID  string    `json:"request_id"`
			ClientID   string    `json:"client_id"`
			Model      string    `json:"model"`
			Input      *uint64   `json:"input_tokens"`
			CacheRead  *uint64   `json:"cache_read_tokens"`
			CacheWrite *uint64   `json:"cache_write_tokens"`
			Output     *uint64   `json:"output_tokens"`
			CostUSD    float64   `json:"cost_usd"`
			Price      struct {
				Input       *float64 `json:"input"`
				CachedInput *float64 `json:"cached_input"`
				CacheWrite  *float64 `json:"cache_write"`
				Output      *float64 `json:"output"`
				Coefficient float64  `json:"coefficient"`
			} `json:"price"`
		}
		decoder := json.NewDecoder(bytes.NewReader(line))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&charge) != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
			return false
		}
		id := strings.TrimSpace(charge.RequestID)
		if charge.Time.IsZero() || !charge.Time.Before(weekStart) || id == "" || strings.TrimSpace(charge.ClientID) == "" || strings.TrimSpace(charge.Model) == "" ||
			charge.Input == nil || charge.CacheRead == nil || charge.CacheWrite == nil || charge.Output == nil || charge.CostUSD <= 0 ||
			charge.Price.Input == nil || charge.Price.CachedInput == nil || charge.Price.CacheWrite == nil || charge.Price.Output == nil || charge.Price.Coefficient <= 0 ||
			*charge.Price.Input < 0 || *charge.Price.CachedInput < 0 || *charge.Price.CacheWrite < 0 || *charge.Price.Output < 0 {
			return false
		}
		if _, duplicate := seen[id]; duplicate {
			return false
		}
		seen[id] = struct{}{}
	}
	return input.Err() == nil && len(seen) > 0
}

func resolveManagedCycle(cfg *config.Config, provider string, p config.ProviderQuotaPolicy, up ManagedUpstreamState) (time.Time, error) {
	if provider == "deepseek" {
		return time.Time{}, nil
	}
	if provider == "codex" {
		journal, err := managedJournal(p.LedgerPath)
		if err != nil {
			return time.Time{}, err
		}
		if cycle, ok := journal.CodexCycle(p.AccountID, p.PoolID); ok {
			return cycle.Start, nil
		}
	}
	bindings, err := managedJournal(managedBindingPath(cfg, p))
	if err != nil {
		return time.Time{}, err
	}
	if provider == "codex" && up.verifiedCodexWithoutWeeklyWindow() {
		anchor := p.WeeklyAnchor
		if anchor.IsZero() {
			// Monday 00:00 in Shanghai is the default local accounting phase.
			anchor = time.Date(2020, time.January, 5, 16, 0, 0, 0, time.UTC)
		}
		return bindings.BindLocalCycleAnchor(provider, p.AccountID, p.PoolID, anchor)
	}
	if provider == "codex" && p.LocalWeeklyWindow {
		// Bind the local phase without replacing a different persisted cycle.
		return bindings.ResolveCycleAnchor(provider, p.AccountID, p.PoolID, time.Time{}, p.WeeklyAnchor.Add(7*24*time.Hour))
	}
	if provider == "glm-coding-plan" {
		return bindings.ResolveUpstreamCycleAnchor(provider, p.AccountID, p.PoolID, p.WeeklyAnchor, up.WeeklyReset, up.ObservedAt)
	}
	return bindings.ResolveCycleAnchor(provider, p.AccountID, p.PoolID, p.WeeklyAnchor, up.WeeklyReset)
}

// ValidateManagedUpstreamCycle validates a verified upstream weekly reset against
// any persisted cycle binding without mutating the binding journal.
func ValidateManagedUpstreamCycle(cfg *config.Config, provider string, p config.ProviderQuotaPolicy, up ManagedUpstreamState) (time.Time, error) {
	if provider != "glm-coding-plan" {
		return p.WeeklyAnchor, nil
	}
	if cfg == nil || strings.TrimSpace(cfg.AuthDir) == "" {
		return time.Time{}, errors.New("auth-dir is required for managed quota cycle validation")
	}
	bindings, err := managedJournal(managedBindingPath(cfg, p))
	if err != nil {
		return time.Time{}, err
	}
	return bindings.ValidateUpstreamCycleAnchor(provider, p.AccountID, p.PoolID, p.WeeklyAnchor, up.WeeklyReset, up.ObservedAt)
}

func managedBindingPath(cfg *config.Config, p config.ProviderQuotaPolicy) string {
	name := "bindings.ndjson"
	if config.IsCodexPoolID(p.BindingNamespace) {
		name = p.BindingNamespace + "-bindings.ndjson"
	} else if cfg.IsCompatibilityPool(p.BindingNamespace) {
		digest := sha256.Sum256([]byte(p.BindingNamespace))
		name = "api-pool-" + hex.EncodeToString(digest[:12]) + "-bindings.ndjson"
	}
	return filepath.Join(cfg.AuthDir, "managed-quota", name)
}
