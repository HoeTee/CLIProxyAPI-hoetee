package quotameter

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

const maxUnsanitizedRawUsageBytes = 4096

// SanitizeRawUsage strips unrecognized keys (such as large attribution payloads)
// from raw upstream usage JSON while preserving every billing evidence field
// checked by invalidUsageEvidence and keeping null/malformed non-object values
// intact for integrity and legacy replay handling.
func SanitizeRawUsage(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil || obj == nil {
		if bytes.Equal(trimmed, []byte("null")) {
			return json.RawMessage("null")
		}
		if len(trimmed) > maxUnsanitizedRawUsageBytes {
			return json.RawMessage("[]")
		}
		out := make(json.RawMessage, len(trimmed))
		copy(out, trimmed)
		return out
	}
	cleaned := make(map[string]json.RawMessage, 9)
	copyBounded := func(v json.RawMessage) json.RawMessage {
		tv := bytes.TrimSpace(v)
		if len(tv) > maxUnsanitizedRawUsageBytes {
			return json.RawMessage("[]")
		}
		out := make(json.RawMessage, len(tv))
		copy(out, tv)
		return out
	}
	for _, key := range []string{
		"prompt_tokens",
		"completion_tokens",
		"input_tokens",
		"output_tokens",
		"prompt_cache_hit_tokens",
		"prompt_cache_miss_tokens",
	} {
		if v, ok := obj[key]; ok {
			cleaned[key] = copyBounded(v)
		}
	}
	for _, detailKey := range []string{"prompt_tokens_details", "input_tokens_details"} {
		v, ok := obj[detailKey]
		if !ok {
			continue
		}
		var detailObj map[string]json.RawMessage
		if err := json.Unmarshal(v, &detailObj); err != nil || detailObj == nil {
			cleaned[detailKey] = copyBounded(v)
			continue
		}
		filteredDetail := make(map[string]json.RawMessage, 1)
		if cached, hasCached := detailObj["cached_tokens"]; hasCached {
			filteredDetail["cached_tokens"] = copyBounded(cached)
		}
		b, err := json.Marshal(filteredDetail)
		if err != nil {
			cleaned[detailKey] = json.RawMessage("[]")
			continue
		}
		cleaned[detailKey] = b
	}
	if v, ok := obj["server_tool_use"]; ok {
		var toolObj map[string]json.RawMessage
		if err := json.Unmarshal(v, &toolObj); err != nil || toolObj == nil {
			cleaned["server_tool_use"] = copyBounded(v)
		} else if len(toolObj) > 64 {
			cleaned["server_tool_use"] = json.RawMessage("[]")
		} else {
			filteredTools := make(map[string]json.RawMessage, len(toolObj))
			for name, countRaw := range toolObj {
				filteredTools[name] = copyBounded(countRaw)
			}
			b, err := json.Marshal(filteredTools)
			if err != nil {
				cleaned["server_tool_use"] = json.RawMessage("[]")
			} else {
				cleaned["server_tool_use"] = b
			}
		}
	}
	out, err := json.Marshal(cleaned)
	if err != nil {
		return json.RawMessage("[]")
	}
	return out
}

const ContractVersion = 2
const CurrentRateVersion = "official-2026-11-16"

// CanonicalProvider maps only the two registered compatibility IDs, never a
// caller-supplied model prefix or arbitrary substring.
func CanonicalProvider(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "openai-compatible-glm-coding-plan", "glm-coding-plan":
		return "glm-coding-plan"
	case "openai-compatible-deepseek", "deepseek":
		return "deepseek"
	case "codex":
		return "codex"
	default:
		return strings.ToLower(strings.TrimSpace(provider))
	}
}

// BillingUnit returns the unit recorded by the managed provider's quota policy.
func BillingUnit(provider string) string {
	switch CanonicalProvider(provider) {
	case "glm-coding-plan":
		return "points"
	case "codex":
		return "credits"
	case "deepseek", "ark-payg":
		return "CNY"
	case "ark-agent-plan":
		return "AFP"
	default:
		return ""
	}
}

// Usage is a cumulative attempt snapshot. Nil means unknown, never zero.
type Usage struct {
	Covers        []string         `json:"covers,omitempty"`
	Input         *int64           `json:"input_tokens"`
	Cached        *int64           `json:"cached_tokens"`
	Output        *int64           `json:"output_tokens"`
	Tools         map[string]int64 `json:"tools,omitempty"`
	ToolsComplete bool             `json:"tools_complete"`
	Complete      bool             `json:"complete"`
	Model         string           `json:"model"`
	Speed         string           `json:"speed,omitempty"`
	Revision      uint64           `json:"revision"`
	EventID       string           `json:"usage_event_id"`
	Mode          string           `json:"mode"`
	Raw           json.RawMessage  `json:"raw_usage,omitempty"`
}

// Rates is frozen at dispatch, along with its calendar and official source.
type Rates struct {
	Catalog            map[string]Price  `json:"catalog,omitempty"`
	ToolRates          map[string]string `json:"tool_rates,omitempty"`
	CalendarValidFrom  time.Time         `json:"calendar_valid_from"`
	CalendarValidUntil time.Time         `json:"calendar_valid_until"`
	CalendarSource     string            `json:"calendar_source"`
	Version            string            `json:"version"`
	CalendarVersion    string            `json:"calendar_version"`
	Source             string            `json:"source"`
	Provider           string            `json:"provider"`
	DispatchAt         time.Time         `json:"dispatch_at"`
	Holidays           []string          `json:"holidays,omitempty"`
}

type Price struct {
	Input      string `json:"input"`
	Cached     string `json:"cached"`
	Output     string `json:"output"`
	Divisor    int64  `json:"divisor"`
	Multiplier string `json:"multiplier"`
}

func (r Rates) Price(model, speed string) (Price, error) {
	if len(r.Catalog) > 0 {
		if speed == "" {
			speed = "standard"
		}
		if p, ok := r.Catalog[model+":"+speed]; ok {
			return p, nil
		}
		return Price{}, errors.New("model or speed is absent from the frozen rate catalog")
	}
	if r.Version != CurrentRateVersion {
		return Price{}, errors.New("unknown rate version")
	}
	bj := r.DispatchAt.In(time.FixedZone("Asia/Shanghai", 8*3600))
	weekday := bj.Weekday() != time.Saturday && bj.Weekday() != time.Sunday
	for _, h := range r.Holidays {
		if r.Provider != "deepseek" {
			break
		}
		if h == bj.Format("2006-01-02") {
			weekday = false
		}
	}
	switch r.Provider {
	case "glm-coding-plan":
		p := Price{Divisor: 10_000, Multiplier: "0.5"}
		if weekday && bj.Hour() >= 14 && bj.Hour() < 18 {
			p.Multiplier = "1"
		}
		switch model {
		case "glm-5.3":
			p.Input, p.Cached, p.Output = "6.9", "1.7", "24"
		case "glm-5.3-flash":
			p.Input, p.Cached, p.Output = "2.3", "0.56", "8"
		default:
			return Price{}, errors.New("unverified GLM model rate")
		}
		return p, nil
	case "codex":
		p := Price{Divisor: 1_000_000, Multiplier: "1"}
		switch speed {
		case "", "standard":
		case "fast":
			p.Multiplier = "2"
		default:
			return Price{}, errors.New("unverified Codex speed")
		}
		switch model {
		case "gpt-6.1-sol", "gpt-6.2-sol":
			p.Input, p.Cached, p.Output = "50", "2.5", "250"
		case "gpt-6-luna":
			p.Input, p.Cached, p.Output = "2.5", "0.25", "12.5"
		default:
			return Price{}, errors.New("unverified Codex model rate")
		}
		return p, nil
	case "deepseek":
		if r.CalendarVersion == "" || r.CalendarSource == "" || r.CalendarValidFrom.IsZero() || r.DispatchAt.Before(r.CalendarValidFrom) || !r.DispatchAt.Before(r.CalendarValidUntil) {
			return Price{}, errors.New("holiday calendar is unverified")
		}
		peak := weekday && ((bj.Hour() >= 9 && bj.Hour() < 12) || (bj.Hour() >= 14 && bj.Hour() < 18))
		p := Price{Divisor: 1_000_000, Multiplier: "1"}
		switch model {
		case "deepseek-flash":
			p.Input, p.Cached, p.Output = "1", "0.02", "4"
			if peak {
				p.Input, p.Cached, p.Output = "2", "0.04", "8"
			}
		case "deepseek-v4-pro":
			p.Input, p.Cached, p.Output = "4.5", "0.15", "13.5"
			if peak {
				p.Input, p.Cached, p.Output = "9", "0.30", "27"
			}
		default:
			return Price{}, errors.New("unverified DeepSeek model rate")
		}
		return p, nil
	}
	return Price{}, errors.New("unsupported quota provider")
}

// Freeze stores the exact coefficients used for all verified served variants.
// Later corrections therefore do not depend on a newer binary's price table.
func (r *Rates) Freeze() error {
	if len(r.Catalog) > 0 {
		return nil
	}
	models := []string{}
	switch r.Provider {
	case "glm-coding-plan":
		models = []string{"glm-5.3", "glm-5.3-flash"}
		r.ToolRates = map[string]string{"mcp_search": "1.2", "mcp_read": "1.2", "mcp_repo": "1.2"}
	case "codex":
		models = []string{"gpt-6.1-sol", "gpt-6.2-sol", "gpt-6-luna"}
		r.ToolRates = map[string]string{}
	case "deepseek":
		models = []string{"deepseek-flash", "deepseek-v4-pro"}
		r.ToolRates = map[string]string{"tool_search": "0.005", "tool_fetch": "0.005", "tool_image_search": "0.005"}
	default:
		return errors.New("unsupported provider rate catalog")
	}
	catalog := map[string]Price{}
	for _, model := range models {
		p, err := r.Price(model, "standard")
		if err != nil {
			return err
		}
		catalog[model+":standard"] = p
		if r.Provider == "codex" {
			p, err = r.Price(model, "fast")
			if err != nil {
				return err
			}
			catalog[model+":fast"] = p
		}
	}
	r.Catalog = catalog
	return nil
}

// Charge sums exact model and official tool costs and rounds the attempt only once.
func (r Rates) Charge(u Usage) (Amount, error) {
	sum, err := r.chargeExact(u)
	if err != nil {
		return 0, err
	}
	return Round(sum)
}
func (r Rates) chargeExact(u Usage) (*big.Rat, error) {
	if !u.Complete || u.Input == nil || u.Cached == nil || u.Output == nil || !u.ToolsComplete {
		return nil, errors.New("usage is incomplete")
	}
	if *u.Input < 0 || *u.Cached < 0 || *u.Output < 0 || *u.Cached > *u.Input {
		return nil, errors.New("invalid token buckets")
	}
	p, err := r.Price(u.Model, u.Speed)
	if err != nil {
		return nil, err
	}
	if p.Divisor <= 0 {
		return nil, errors.New("invalid price divisor")
	}
	sum := new(big.Rat)
	for _, b := range []struct {
		n    int64
		rate string
	}{{*u.Input - *u.Cached, p.Input}, {*u.Cached, p.Cached}, {*u.Output, p.Output}} {
		rate, ok := new(big.Rat).SetString(b.rate)
		if !ok || rate.Sign() < 0 {
			return nil, errors.New("invalid rate")
		}
		sum.Add(sum, new(big.Rat).Mul(new(big.Rat).SetInt64(b.n), rate))
	}
	sum.Quo(sum, new(big.Rat).SetInt64(p.Divisor))
	mult, ok := new(big.Rat).SetString(p.Multiplier)
	if !ok || mult.Sign() <= 0 {
		return nil, errors.New("invalid price multiplier")
	}
	sum.Mul(sum, mult)
	for name, n := range u.Tools {
		if n < 0 {
			return nil, errors.New("negative tool count")
		}
		rate := ""
		if r.ToolRates != nil {
			rate = r.ToolRates[name]
		} else {
			switch r.Provider {
			case "glm-coding-plan":
				switch name {
				case "mcp_search", "mcp_read", "mcp_repo":
					rate = "1.2"
				}
			case "deepseek":
				switch name {
				case "tool_search", "tool_fetch", "tool_image_search":
					rate = "0.005"
				}
			}
		}
		if rate == "" {
			return nil, fmt.Errorf("unverified tool %q", name)
		}
		v, ok := new(big.Rat).SetString(rate)
		if !ok || v.Sign() < 0 {
			return nil, errors.New("invalid tool rate")
		}
		sum.Add(sum, new(big.Rat).Mul(v, new(big.Rat).SetInt64(n)))
	}
	return sum, nil
}
