// Package quotamigration inspects explicitly selected legacy ledgers without
// modifying credentials, configuration or quota responsibility.
package quotamigration

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

type Options struct {
	Provider, AccountID, PoolID       string
	AsOf, LastPossibleBill, CutoverAt time.Time
	Drained                           bool
}

type Client struct {
	ClientID        string            `json:"client_id"`
	SourceEvents    int               `json:"source_events"`
	LegacyCNY       quotameter.Amount `json:"legacy_cny"`
	RecentGLMEvents int               `json:"recent_glm_events"`
}

type Issue struct {
	Line   int    `json:"line,omitempty"`
	Reason string `json:"reason"`
}

type Report struct {
	Version                int        `json:"version"`
	Provider               string     `json:"provider"`
	AccountID              string     `json:"account_id"`
	PoolID                 string     `json:"pool_id"`
	SourceSHA256           string     `json:"source_sha256"`
	SourceEvents           int        `json:"source_events"`
	AsOf                   time.Time  `json:"as_of"`
	CutoverAt              time.Time  `json:"cutover_at"`
	EarliestSafeGLMCutover *time.Time `json:"earliest_safe_glm_cutover,omitempty"`
	Clients                []Client   `json:"clients"`
	Unverifiable           []Issue    `json:"unverifiable"`
	RequiresOperatorReview bool       `json:"requires_operator_review"`
	CanAutoApply           bool       `json:"can_auto_apply"`
}

// Preview never infers a new unit from legacy token limits or USD. Its hash
// identifies the exact input, including invalid rows, for an operator's review.
func Preview(reader io.Reader, opts Options) (Report, error) {
	r := Report{Version: quotameter.ContractVersion, Provider: opts.Provider, AccountID: opts.AccountID, PoolID: opts.PoolID, AsOf: opts.AsOf, CutoverAt: opts.CutoverAt, RequiresOperatorReview: true, Clients: []Client{}, Unverifiable: []Issue{}}
	if opts.AsOf.IsZero() || opts.AccountID == "" || opts.PoolID == "" {
		return r, errors.New("explicit as-of time, account and pool are required")
	}
	if opts.Provider != "codex" && opts.Provider != "deepseek" && opts.Provider != "glm-coding-plan" {
		return r, errors.New("unsupported legacy provider")
	}
	hash := sha256.New()
	scanner := bufio.NewScanner(io.TeeReader(reader, hash))
	scanner.Buffer(make([]byte, 64<<10), 16<<20)
	clients := map[string]Client{}
	seen := map[string]bool{}
	line := 0
	for scanner.Scan() {
		line++
		raw := scanner.Bytes()
		if len(strings.TrimSpace(string(raw))) == 0 {
			continue
		}
		r.SourceEvents++
		var e struct {
			ClientID        string          `json:"client_id"`
			Client          string          `json:"client"`
			RequestID       string          `json:"request_id"`
			At              time.Time       `json:"at"`
			Time            time.Time       `json:"time"`
			CostCNY         json.RawMessage `json:"cost_cny"`
			EstimatedPoints json.RawMessage `json:"estimated_points"`
			Usage           json.RawMessage `json:"usage"`
		}
		if err := json.Unmarshal(raw, &e); err != nil {
			r.Unverifiable = append(r.Unverifiable, Issue{line, "invalid JSON ledger entry"})
			continue
		}
		id := e.ClientID
		if id == "" {
			id = e.Client
		}
		at := e.Time
		if at.IsZero() {
			at = e.At
		}
		if id == "" || at.IsZero() || at.After(opts.AsOf) {
			r.Unverifiable = append(r.Unverifiable, Issue{line, "missing client/time or event after the inspection time"})
			continue
		}
		if e.RequestID != "" {
			if seen[e.RequestID] {
				r.Unverifiable = append(r.Unverifiable, Issue{line, "duplicate legacy request identifier; review possible retries or duplication"})
			}
			seen[e.RequestID] = true
		}
		c := clients[id]
		c.ClientID = id
		c.SourceEvents++
		switch opts.Provider {
		case "deepseek":
			var amount quotameter.Amount
			if len(e.CostCNY) == 0 || json.Unmarshal(e.CostCNY, &amount) != nil || amount < 0 {
				r.Unverifiable = append(r.Unverifiable, Issue{line, "missing, negative or inexact legacy CNY charge"})
			} else {
				var err error
				c.LegacyCNY, err = quotameter.Add(c.LegacyCNY, amount)
				if err != nil {
					return r, fmt.Errorf("legacy CNY aggregate: %w", err)
				}
			}
		case "glm-coding-plan":
			if at.After(opts.AsOf.Add(-5 * time.Hour)) {
				c.RecentGLMEvents++
				r.Unverifiable = append(r.Unverifiable, Issue{line, "live five-hour liability: legacy estimated_points is not verified official points"})
			}
		case "codex":
			// Old USD records remain in their original ledger. The preview does
			// not provide a fabricated USD-to-Credits conversion.
		}
		clients[id] = c
	}
	if err := scanner.Err(); err != nil {
		return r, fmt.Errorf("read selected legacy ledger: %w", err)
	}
	r.SourceSHA256 = hex.EncodeToString(hash.Sum(nil))
	if opts.Provider == "glm-coding-plan" {
		if !opts.Drained || opts.LastPossibleBill.IsZero() {
			r.Unverifiable = append(r.Unverifiable, Issue{Reason: "drain old attempts and identify the last possible billable send before cutover"})
		} else {
			earliest := opts.LastPossibleBill.Add(5 * time.Hour)
			r.EarliestSafeGLMCutover = &earliest
			if opts.CutoverAt.IsZero() || opts.CutoverAt.Before(earliest) {
				r.Unverifiable = append(r.Unverifiable, Issue{Reason: "GLM cutover must preserve verified live charges or wait five hours after the last possible legacy charge"})
			}
		}
	}
	if opts.Provider == "codex" && opts.CutoverAt.IsZero() {
		r.Unverifiable = append(r.Unverifiable, Issue{Reason: "a confirmed upstream weekly cutover boundary is required; old USD cannot be converted to Credits"})
	}
	for _, c := range clients {
		r.Clients = append(r.Clients, c)
	}
	slices.SortFunc(r.Clients, func(a, b Client) int { return strings.Compare(a.ClientID, b.ClientID) })
	r.Unverifiable = append(r.Unverifiable, Issue{Reason: "verify all unresolved legacy attempts and identity/account/pool mapping; this preview is not an activation manifest"})
	return r, nil
}
