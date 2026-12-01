package config

import (
	"encoding/json"
	"strconv"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	"gopkg.in/yaml.v3"
)

func (q *DeepSeekClientQuota) UnmarshalJSON(b []byte) error {
	var v struct {
		Limit quotameter.Amount `json:"limit-cny"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	q.ExactLimitCNY = &v.Limit
	q.LimitCNY, _ = strconv.ParseFloat(v.Limit.String(), 64)
	return nil
}
func (q DeepSeekClientQuota) MarshalJSON() ([]byte, error) {
	a, err := q.Amount()
	if err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		Limit quotameter.Amount `json:"limit-cny"`
	}{a})
}
func (q *DeepSeekClientQuota) UnmarshalYAML(n *yaml.Node) error {
	var v struct {
		Limit quotameter.Amount `yaml:"limit-cny"`
	}
	if err := n.Decode(&v); err != nil {
		return err
	}
	q.ExactLimitCNY = &v.Limit
	q.LimitCNY, _ = strconv.ParseFloat(v.Limit.String(), 64)
	return nil
}
func (q DeepSeekClientQuota) MarshalYAML() (any, error) {
	a, err := q.Amount()
	if err != nil {
		return nil, err
	}
	return struct {
		Limit quotameter.Amount `yaml:"limit-cny"`
	}{a}, nil
}
func (q DeepSeekClientQuota) Amount() (quotameter.Amount, error) {
	if q.ExactLimitCNY != nil {
		return *q.ExactLimitCNY, nil
	}
	return quotameter.ParseAmount(strconv.FormatFloat(q.LimitCNY, 'f', -1, 64))
}
