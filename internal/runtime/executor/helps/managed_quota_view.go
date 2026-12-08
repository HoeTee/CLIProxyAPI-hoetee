package helps

import (
	"errors"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

type ManagedQuotaView struct {
	Applied, Active bool
	Reason          string
	Summary         any
	Clients         map[string]any
	Upstream        any
}
type QuotaWindowView struct {
	State           string            `json:"state,omitempty"`
	Reason          string            `json:"reason,omitempty"`
	PendingAttempts int               `json:"pending_attempts"`
	Used            quotameter.Amount `json:"used"`
	Reserved        quotameter.Amount `json:"reserved"`
	Pending         quotameter.Amount `json:"pending"`
	Remaining       quotameter.Amount `json:"remaining"`
	Limit           quotameter.Amount `json:"limit"`
	ResetAt         *time.Time        `json:"reset_at,omitempty"`
}

// ReadManagedQuotaState reads the same durable journal used by admission. It never
// derives accounting from the request log or a display percentage.
func ReadManagedQuotaState(provider string, cfg *config.Config) (ManagedQuotaView, error) {
	provider = quotameter.CanonicalProvider(provider)
	v := ManagedQuotaView{Clients: map[string]any{}}
	if cfg == nil {
		return v, errors.New("configuration unavailable")
	}
	p, err := cfg.QuotaPolicy(provider)
	if err != nil {
		v.Reason = err.Error()
		return v, nil
	}
	if err = cfg.CloneForRuntime().ValidateClients(); err != nil {
		v.Reason = err.Error()
		return v, nil
	}
	if !cfg.Plugins.Enabled || !p.Enabled {
		v.Reason = "managed quota plugin is disabled"
		return v, nil
	}
	managedMeters.Lock()
	lookup := managedMeters.lookup
	up := managedMeters.states[provider+":"+p.AccountID+":"+p.PoolID]
	managedMeters.Unlock()
	v.Upstream = up
	id := provider + "-key-quota"
	if provider == "glm-coding-plan" {
		id = "glm-key-quota"
	}
	if lookup == nil {
		v.Reason = "quota plugin unavailable"
		return v, nil
	}
	cap, ok := lookup(id).(interface{ QuotaContractVersion() int })
	if !ok || cap.QuotaContractVersion() != quotameter.ContractVersion {
		v.Reason = "quota plugin accounting contract mismatch"
		return v, nil
	}
	if p.LedgerPath == "" || p.AccountID == "" || p.PoolID == "" || p.Reservation <= 0 {
		v.Reason = "account, pool, ledger and reservation require configuration"
		return v, nil
	}
	if errBinding := ensureManagedLedgerBinding(cfg, provider, p); errBinding != nil {
		v.Reason = errBinding.Error()
		return v, nil
	}
	j, err := managedJournal(p.LedgerPath)
	if err != nil {
		return v, err
	}
	v.Applied = true
	now := time.Now()
	ttl := p.AccountProtection.StateTTLSeconds
	if ttl <= 0 {
		ttl = 60
	}
	fresh := !up.ObservedAt.IsZero() && now.Sub(up.ObservedAt) <= time.Duration(ttl)*time.Second
	localWindow := provider == "codex" && p.LocalWeeklyWindow
	automaticCycle, automatic := j.CodexCycle(p.AccountID, p.PoolID)
	automatic = automatic && provider == "codex"
	if automatic {
		localWindow = false
	}
	freeLocalWindow := !automatic && up.verifiedCodexWithoutWeeklyWindow()
	v.Active = (fresh && up.Allowed) || (localWindow && !freeLocalWindow && !fresh)
	if provider == "codex" && fresh && up.UsedPercent >= p.AccountProtection.StopUsedPercent {
		v.Active = false
	}
	if !v.Active {
		v.Reason = "upstream status is unverified, expired or restricted"
	}
	if provider == "codex" && !localWindow && !automatic && !freeLocalWindow {
		v.Active = false
		v.Reason = "verified Codex upstream accounting cycle is not ready"
	}
	if provider == "codex" && automatic && up.CodexNoWeeklyWindow {
		v.Active = false
		v.Reason = "verified Codex upstream accounting cycle is not ready"
	}
	if provider == "deepseek" && !p.CalendarCovers(now) {
		v.Active = false
		v.Reason = "DeepSeek holiday calendar does not cover the current dispatch time"
	}
	weekStart, err := resolveManagedCycle(cfg, provider, p, up)
	if err != nil {
		v.Active = false
		v.Reason = err.Error()
		previous := up
		previous.WeeklyReset = time.Time{}
		weekStart, _ = resolveManagedCycle(cfg, provider, p, previous)
	}
	const week = 7 * 24 * time.Hour
	if !automatic && !weekStart.IsZero() {
		weekStart = quotameter.CycleStart(weekStart, now)
	}
	cycle := weekStart.UTC().Format(time.RFC3339)
	reset := weekStart.Add(week)
	if automatic {
		weekStart, reset, cycle = automaticCycle.Start, automaticCycle.End, automaticCycle.ID
		if !now.Before(reset) {
			v.Active = false
			v.Reason = "upstream accounting cycle awaits a fresh confirmed window"
		}
	}
	var resetAt *time.Time
	if !weekStart.IsZero() {
		resetAt = &reset
	}
	windows := map[string]QuotaWindowView{}
	switch provider {
	case "codex":
		windows["weekly-credits"] = QuotaWindowView{Limit: p.WeeklyCredits, ResetAt: resetAt}
	case "glm-coding-plan":
		windows["weekly-points"] = QuotaWindowView{Limit: p.WeeklyPoints, ResetAt: resetAt}
		windows["five-hour-points"] = QuotaWindowView{Limit: p.FiveHourPoints}
	case "deepseek":
		windows["limit-cny"] = QuotaWindowView{Limit: p.LimitCNY}
	}
	clientWindows := map[string]map[string]QuotaWindowView{}
	for _, client := range cfg.Clients {
		w := map[string]QuotaWindowView{}
		for key, global := range windows {
			limit := quotameter.Amount(0)
			switch key {
			case "weekly-credits":
				if client.Quotas.Codex != nil {
					limit = client.Quotas.Codex.WeeklyCredits
				}
			case "weekly-points":
				if client.Quotas.GLM != nil && client.Quotas.GLM.WeeklyPoints != nil {
					limit = *client.Quotas.GLM.WeeklyPoints
				}
			case "five-hour-points":
				if client.Quotas.GLM != nil && client.Quotas.GLM.FiveHourPoints != nil {
					limit = *client.Quotas.GLM.FiveHourPoints
				}
			case "limit-cny":
				if client.Quotas.DeepSeek != nil {
					limit, err = client.Quotas.DeepSeek.Amount()
					if err != nil {
						return v, err
					}
				}
			}
			w[key] = QuotaWindowView{Limit: limit, ResetAt: global.ResetAt}
		}
		clientWindows[client.ID] = w
	}
	for _, a := range j.QuotaViewEntries() {
		if a.Provider != provider || a.AccountID != p.AccountID || a.PoolID != p.PoolID {
			continue
		}
		for key, g := range windows {
			includeCharge := key == "limit-cny" || (key == "five-hour-points" && a.BillingAt.After(now.Add(-5*time.Hour))) || (key != "five-hour-points" && a.CycleID == cycle)
			if !includeCharge && a.Reserved == 0 {
				continue
			}
			update := func(w QuotaWindowView) (QuotaWindowView, error) {
				var e error
				if includeCharge {
					w.Used, e = quotameter.Add(w.Used, a.Charged)
					if e != nil {
						return w, e
					}
				}
				w.Reserved, e = quotameter.Add(w.Reserved, a.Reserved)
				if a.State == "pending" {
					w.State, w.Reason = "pending", a.Reason
					w.PendingAttempts++
					w.Pending, e = quotameter.Add(w.Pending, a.Reserved)
				}
				return w, e
			}
			g, err = update(g)
			if err != nil {
				return v, err
			}
			windows[key] = g
			if w, ok := clientWindows[a.ClientID]; ok {
				row, e := update(w[key])
				if e != nil {
					return v, e
				}
				w[key] = row
			}
		}
	}
	for clientID, w := range clientWindows {
		for key, row := range w {
			row.Remaining = remainingQuota(row.Limit, row.Used, row.Reserved)
			w[key] = row
		}
		v.Clients[clientID] = w
	}
	for key, w := range windows {
		if provider == "deepseek" && p.LimitCNY == 0 {
			w.Remaining = 0
			w.Limit = 0
			for _, client := range clientWindows {
				row := client[key]
				w.Remaining, err = quotameter.Add(w.Remaining, row.Remaining)
				if err != nil {
					return v, err
				}
				w.Limit, err = quotameter.Add(w.Limit, row.Limit)
				if err != nil {
					return v, err
				}
			}
		} else {
			w.Remaining = remainingQuota(w.Limit, w.Used, w.Reserved)
		}
		windows[key] = w
	}
	v.Summary = windows
	return v, nil
}

func remainingQuota(limit, used, reserved quotameter.Amount) quotameter.Amount {
	if used >= limit {
		return 0
	}
	remaining := limit - used
	if reserved >= remaining {
		return 0
	}
	return remaining - reserved
}
