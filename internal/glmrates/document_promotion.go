package glmrates

import (
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var promotionGuideReference = regexp.MustCompile(`^(\*\*限时活动\*\*[：:].*。)\[([^\]\r\n]{1,96})\]\((https://[^\s)]+)\)$`)
var promotionGuideLabel = regexp.MustCompile(`^查看[\p{Han}A-Za-z0-9 .-]+指南$`)

// An official navigation reference after the complete activity sentence is
// presentation metadata. Any other trailing condition remains part of the rule.
func completeRateRuleText(value string) string {
	value = normalizedRuleText(value)
	match := promotionGuideReference.FindStringSubmatch(value)
	if len(match) != 4 || !promotionGuideLabel.MatchString(match[2]) || !promotionPattern.MatchString(normalizedRuleText(match[1])) {
		return value
	}
	link, err := url.Parse(match[3])
	if err != nil || link.Scheme != "https" || link.Host != "docs.bigmodel.cn" || link.User != nil ||
		link.RawQuery != "" || link.Fragment != "" || !strings.HasPrefix(link.Path, "/cn/coding-plan/learning-resources/") || !strings.HasSuffix(link.Path, ".md") {
		return value
	}
	return normalizedRuleText(match[1])
}

func modelCoefficients(input, cached, output string) (ModelRate, ModelRate, bool, error) {
	current, original := ModelRate{}, ModelRate{}
	currentFields := []*string{&current.Input, &current.Cached, &current.Output}
	originalFields := []*string{&original.Input, &original.Cached, &original.Output}
	revised := 0
	for i, raw := range []string{input, cached, output} {
		value := strings.TrimSpace(raw)
		if validDecimal(value) {
			*currentFields[i], *originalFields[i] = value, value
			continue
		}
		match := replacedCoefficientPattern.FindStringSubmatch(value)
		if len(match) != 3 || !validDecimal(match[1]) || !validDecimal(match[2]) {
			return ModelRate{}, ModelRate{}, false, fmt.Errorf("%s coefficient is missing or ambiguous", []string{"input", "cached input", "output"}[i])
		}
		*currentFields[i], *originalFields[i] = match[2], match[1]
		revised++
	}
	if revised != 0 && revised != 3 {
		return ModelRate{}, ModelRate{}, false, errors.New("coefficient replacement is incomplete")
	}
	return current, original, revised != 0, nil
}

func applyDocumentPromotion(c *Catalog, replaced map[string]ModelRate, plain string, observedAt time.Time) error {
	declarations := strings.Count(plain, "限时活动")
	if declarations == 0 && len(replaced) == 0 {
		return nil
	}
	if declarations != 1 || len(replaced) != 1 {
		return errors.New("official GLM coefficient promotion is missing or ambiguous")
	}
	lines := strings.Split(plain, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "**限时活动**") {
			lines[i] = completeRateRuleText(line)
		}
	}
	matches := promotionPattern.FindAllStringSubmatch(strings.Join(lines, "\n"), -1)
	if len(matches) != 1 {
		return errors.New("official GLM coefficient promotion is missing or ambiguous")
	}
	match := matches[0]
	model := strings.ToLower(match[5])
	original, exists := replaced[model]
	if !exists {
		return errors.New("official GLM promotion does not match revised coefficients")
	}
	multiplier, okMultiplier := new(big.Rat).SetString(match[6])
	quotaMultiple, okMultiple := new(big.Rat).SetString(match[7])
	if !okMultiplier || !okMultiple || multiplier.Sign() <= 0 || multiplier.Cmp(big.NewRat(100, 1)) >= 0 {
		return errors.New("official GLM promotion percentage is invalid")
	}
	multiplier.Quo(multiplier, big.NewRat(100, 1))
	if new(big.Rat).Mul(multiplier, quotaMultiple).Cmp(big.NewRat(1, 1)) != 0 {
		return errors.New("official GLM promotion percentage and quota multiplier disagree")
	}
	current := c.Models[model]
	for i, value := range []string{current.Input, current.Cached, current.Output} {
		base, _ := new(big.Rat).SetString([]string{original.Input, original.Cached, original.Output}[i])
		actual, _ := new(big.Rat).SetString(value)
		if new(big.Rat).Mul(base, multiplier).Cmp(actual) != 0 {
			return errors.New("official GLM replacement coefficient disagrees with its promotion")
		}
	}
	monthStart, _ := strconv.Atoi(match[1])
	dayStart, _ := strconv.Atoi(match[2])
	monthEnd, _ := strconv.Atoi(match[3])
	dayEnd, _ := strconv.Atoi(match[4])
	start, end, err := promotionDates(monthStart, dayStart, monthEnd, dayEnd, observedAt, c.Peak.UTCOffsetMinutes)
	if err != nil {
		return err
	}
	current.Promotion = &ModelPromotion{StartsAt: start.UTC(), EndsAt: end.UTC(),
		OriginalInput: original.Input, OriginalCached: original.Cached, OriginalOutput: original.Output}
	c.Models[model] = current
	return nil
}

// The source omits the year. Anchor its month/day interval to the closest
// calendar occurrence to observation, in the source's declared timezone.
// The last named date is inclusive, so expiry is the following midnight.
func promotionDates(firstMonth, firstDay, lastMonth, lastDay int, at time.Time, offset int) (time.Time, time.Time, error) {
	zone := time.FixedZone("GLM promotion", offset*60)
	local := at.In(zone)
	var bestStart, bestEnd time.Time
	var bestDistance time.Duration
	for year := local.Year() - 1; year <= local.Year()+1; year++ {
		start := time.Date(year, time.Month(firstMonth), firstDay, 0, 0, 0, 0, zone)
		lastYear := year
		if lastMonth < firstMonth || lastMonth == firstMonth && lastDay < firstDay {
			lastYear++
		}
		last := time.Date(lastYear, time.Month(lastMonth), lastDay, 0, 0, 0, 0, zone)
		if int(start.Month()) != firstMonth || start.Day() != firstDay || int(last.Month()) != lastMonth || last.Day() != lastDay {
			continue
		}
		end := last.AddDate(0, 0, 1)
		distance := time.Duration(0)
		if local.Before(start) {
			distance = start.Sub(local)
		} else if local.After(end) {
			distance = local.Sub(end)
		}
		if bestStart.IsZero() || distance < bestDistance {
			bestStart, bestEnd, bestDistance = start, end, distance
		}
	}
	if bestStart.IsZero() {
		return time.Time{}, time.Time{}, errors.New("official GLM promotion calendar dates are invalid")
	}
	return bestStart, bestEnd, nil
}
