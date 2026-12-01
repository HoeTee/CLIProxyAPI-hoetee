// Package quotameter implements exact local quota accounting independently of usage logs.
package quotameter

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Amount is a checked integer number of billionths of one provider-specific unit.
// JSON and YAML use decimal strings, including when a browser reads large values.
type Amount int64

const Scale int64 = 1_000_000_000

func ParseAmount(s string) (Amount, error) {
	if s == "" || s != strings.TrimSpace(s) || strings.ContainsAny(s, "eE+") {
		return 0, errors.New("amount must be a decimal with at most nine fractional digits")
	}
	neg := strings.HasPrefix(s, "-")
	digits := strings.TrimPrefix(s, "-")
	parts := strings.Split(digits, ".")
	if len(parts) > 2 || parts[0] == "" {
		return 0, errors.New("invalid decimal amount")
	}
	for _, p := range parts {
		if p == "" {
			return 0, errors.New("invalid decimal amount")
		}
		for _, c := range p {
			if c < '0' || c > '9' {
				return 0, errors.New("invalid decimal amount")
			}
		}
	}
	frac := ""
	if len(parts) == 2 {
		frac = parts[1]
	}
	if len(frac) > 9 {
		return 0, errors.New("amount exceeds nine fractional digits")
	}
	n, ok := new(big.Int).SetString(parts[0]+frac+strings.Repeat("0", 9-len(frac)), 10)
	if !ok {
		return 0, errors.New("invalid decimal amount")
	}
	if neg {
		n.Neg(n)
	}
	if !n.IsInt64() {
		return 0, errors.New("amount overflow")
	}
	return Amount(n.Int64()), nil
}

func (a Amount) String() string {
	n := big.NewInt(int64(a))
	neg := n.Sign() < 0
	n.Abs(n)
	q, r := new(big.Int), new(big.Int)
	q.QuoRem(n, big.NewInt(Scale), r)
	s := q.String()
	if r.Sign() != 0 {
		s += "." + strings.TrimRight(fmt.Sprintf("%09d", r.Int64()), "0")
	}
	if neg {
		s = "-" + s
	}
	return s
}
func (a Amount) MarshalJSON() ([]byte, error) { return json.Marshal(a.String()) }
func (a *Amount) UnmarshalJSON(b []byte) error {
	var s string
	if len(b) > 0 && b[0] == '"' {
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
	} else {
		s = string(b)
	}
	v, err := ParseAmount(s)
	if err == nil {
		*a = v
	}
	return err
}
func (a Amount) MarshalYAML() (any, error) { return a.String(), nil }
func (a *Amount) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.Tag == "!!null" {
		return errors.New("amount must not be null")
	}
	v, err := ParseAmount(n.Value)
	if err == nil {
		*a = v
	}
	return err
}
func Add(a, b Amount) (Amount, error) {
	if b > 0 && a > Amount(math.MaxInt64)-b || b < 0 && a < Amount(math.MinInt64)-b {
		return 0, errors.New("amount overflow")
	}
	return a + b, nil
}

// Round converts an exact nonnegative value to nano units with one half-up rounding.
func Round(r *big.Rat) (Amount, error) {
	if r == nil || r.Sign() < 0 {
		return 0, errors.New("negative or missing charge")
	}
	n := new(big.Int).Mul(r.Num(), big.NewInt(Scale))
	q, rem := new(big.Int), new(big.Int)
	q.QuoRem(n, r.Denom(), rem)
	if new(big.Int).Lsh(rem, 1).Cmp(r.Denom()) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return 0, errors.New("charge overflow")
	}
	return Amount(q.Int64()), nil
}

// DecodeAmount accepts YAML scalar values without routing them through float64.
func DecodeAmount(v any) (Amount, error) {
	switch x := v.(type) {
	case string:
		return ParseAmount(x)
	case json.Number:
		return ParseAmount(x.String())
	case int:
		return ParseAmount(strconv.Itoa(x))
	case int64:
		return ParseAmount(strconv.FormatInt(x, 10))
	case Amount:
		return x, nil
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return 0, err
		}
		if bytes.Equal(b, []byte("null")) {
			return 0, errors.New("missing amount")
		}
		var a Amount
		err = json.Unmarshal(b, &a)
		return a, err
	}
}
