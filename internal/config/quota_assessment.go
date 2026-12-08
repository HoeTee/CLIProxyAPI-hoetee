package config

import (
	"fmt"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

// QuotaUpstreamEvidence is a trusted, read-only snapshot. Remaining balances
// cannot substitute for the full-window capacities used in an assessment.
type QuotaUpstreamEvidence struct {
	Provider, AccountID, PoolID string
	ObservedAt, WeeklyReset     time.Time
	Verified                    bool
	CodexNoWeeklyWindow         bool
	FiveHourCapacity            *quotameter.Amount
	WeeklyCapacity              *quotameter.Amount
}

type QuotaAssessment struct {
	Dimensions       []QuotaDimensionAssessment `json:"dimensions"`
	UpstreamVerified bool                       `json:"upstream_verified"`
	Warnings         []QuotaWarning             `json:"warnings"`
}

type QuotaDimensionAssessment struct {
	Dimension        string             `json:"dimension"`
	Allocated        quotameter.Amount  `json:"allocated"`
	LocalLimit       *quotameter.Amount `json:"local_limit,omitempty"`
	UpstreamCapacity *quotameter.Amount `json:"upstream_capacity,omitempty"`
	EffectiveLimit   *quotameter.Amount `json:"effective_limit,omitempty"`
}

type QuotaWarning struct {
	Code       string             `json:"code"`
	Provider   string             `json:"provider"`
	Dimension  string             `json:"dimension"`
	Allocated  *quotameter.Amount `json:"allocated,omitempty"`
	Configured *quotameter.Amount `json:"configured,omitempty"`
	Limit      quotameter.Amount  `json:"limit"`
	Excess     quotameter.Amount  `json:"excess"`
}

type quotaAllocationTotals struct {
	weekly, fiveHour, cumulative quotameter.Amount
}

func (c *Config) quotaAllocationTotals(provider string, policyConfigured bool) (quotaAllocationTotals, error) {
	var totals quotaAllocationTotals
	for _, client := range c.Clients {
		var err error
		switch provider {
		case "glm-coding-plan":
			q := client.Quotas.GLM
			if q == nil {
				continue
			}
			if policyConfigured && (q.FiveHourTokens != nil || q.WeeklyTokens != nil) {
				return totals, fmt.Errorf("client %q requires explicit migration from GLM token limits", client.ID)
			}
			if q.WeeklyPoints != nil {
				totals.weekly, err = quotameter.Add(totals.weekly, *q.WeeklyPoints)
				if err != nil {
					return totals, err
				}
			}
			if q.FiveHourPoints != nil {
				totals.fiveHour, err = quotameter.Add(totals.fiveHour, *q.FiveHourPoints)
			}
		case "codex":
			q := client.Quotas.Codex
			if q == nil {
				continue
			}
			if policyConfigured && q.WeeklyUSD != 0 {
				return totals, fmt.Errorf("client %q requires explicit migration from Codex weekly-usd", client.ID)
			}
			totals.weekly, err = quotameter.Add(totals.weekly, q.WeeklyCredits)
		case "deepseek":
			q := client.Quotas.DeepSeek
			if q == nil {
				continue
			}
			amount, errAmount := q.Amount()
			if errAmount != nil {
				return totals, errAmount
			}
			if amount < 0 {
				return totals, fmt.Errorf("client %q deepseek.limit-cny must be nonnegative", client.ID)
			}
			totals.cumulative, err = quotameter.Add(totals.cumulative, amount)
		}
		if err != nil {
			return totals, err
		}
	}
	return totals, nil
}

// AssessQuota reports advisory overcommit from the complete candidate without
// mutating it. Disabled users retain their allocations and count toward totals.
func (c *Config) AssessQuota(provider string, upstream QuotaUpstreamEvidence, now time.Time) (QuotaAssessment, error) {
	provider = quotameter.CanonicalProvider(provider)
	result := QuotaAssessment{Dimensions: []QuotaDimensionAssessment{}, Warnings: []QuotaWarning{}}
	if c == nil {
		return result, nil
	}
	policy, errPolicy := c.QuotaPolicy(provider)
	totals, err := c.quotaAllocationTotals(provider, errPolicy == nil)
	if err != nil {
		return result, err
	}
	ttlSeconds := policy.AccountProtection.StateTTLSeconds
	if ttlSeconds <= 0 {
		ttlSeconds = 60
	}
	result.UpstreamVerified = errPolicy == nil && upstream.Verified && upstream.Provider == provider &&
		policy.AccountID != "" && policy.PoolID != "" && upstream.AccountID == policy.AccountID && upstream.PoolID == policy.PoolID &&
		!upstream.ObservedAt.IsZero() && !upstream.ObservedAt.After(now.Add(time.Minute)) &&
		now.Sub(upstream.ObservedAt) <= time.Duration(ttlSeconds)*time.Second &&
		(provider == "deepseek" || upstream.WeeklyReset.After(now) || (provider == "codex" && upstream.CodexNoWeeklyWindow))

	add := func(dimension string, allocated, local quotameter.Amount, capacity *quotameter.Amount) {
		row := QuotaDimensionAssessment{Dimension: dimension, Allocated: allocated}
		warn := func(code string, actual, limit quotameter.Amount) {
			if actual <= limit {
				return
			}
			warning := QuotaWarning{Code: code, Provider: provider, Dimension: dimension, Limit: limit, Excess: actual - limit}
			if code == "quota.local_exceeds_upstream" {
				warning.Configured = &actual
			} else {
				warning.Allocated = &actual
			}
			result.Warnings = append(result.Warnings, warning)
		}
		if local > 0 {
			row.LocalLimit = &local
			warn("quota.allocations_exceed_local", allocated, local)
		}
		if result.UpstreamVerified && capacity != nil && *capacity > 0 {
			verifiedCapacity := *capacity
			row.UpstreamCapacity = &verifiedCapacity
			warn("quota.local_exceeds_upstream", local, verifiedCapacity)
			warn("quota.allocations_exceed_upstream", allocated, verifiedCapacity)
		}
		if row.LocalLimit != nil && row.UpstreamCapacity != nil {
			effective := min(local, *row.UpstreamCapacity)
			row.EffectiveLimit = &effective
		}
		result.Dimensions = append(result.Dimensions, row)
	}
	switch provider {
	case "glm-coding-plan":
		add("five-hour-points", totals.fiveHour, policy.FiveHourPoints, upstream.FiveHourCapacity)
		add("weekly-points", totals.weekly, policy.WeeklyPoints, upstream.WeeklyCapacity)
	case "codex":
		add("weekly-credits", totals.weekly, policy.WeeklyCredits, nil)
	case "deepseek":
		add("limit-cny", totals.cumulative, policy.LimitCNY, nil)
	}
	return result, nil
}
