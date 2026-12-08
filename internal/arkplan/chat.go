package arkplan

import (
	"math/big"
	"slices"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

const ChatOperation = "chat"

// ChatRate is the Agent Plan text tariff in AFP per 10,000 input and output tokens.
type ChatRate struct {
	Model      string            `json:"model"`
	Input      quotameter.Amount `json:"input_afp_per_10k"`
	Output     quotameter.Amount `json:"output_afp_per_10k"`
	Version    string            `json:"version"`
	Source     string            `json:"source"`
	ValidFrom  time.Time         `json:"valid_from"`
	ValidUntil time.Time         `json:"valid_until"`
}

var chatTokenDivisor = big.NewInt(10_000)

// Charge rounds one attempt up to a single nano-AFP and rejects unknown usage or rates.
func (r ChatRate) Charge(inputTokens, outputTokens int64) (quotameter.Amount, bool) {
	if inputTokens < 0 || outputTokens < 0 || r.Input <= 0 || r.Output <= 0 {
		return 0, false
	}
	total := new(big.Int).Mul(big.NewInt(inputTokens), big.NewInt(int64(r.Input)))
	total.Add(total, new(big.Int).Mul(big.NewInt(outputTokens), big.NewInt(int64(r.Output))))
	total.Add(total, big.NewInt(chatTokenDivisor.Int64()-1))
	total.Quo(total, chatTokenDivisor)
	if !total.IsInt64() {
		return 0, false
	}
	return quotameter.Amount(total.Int64()), true
}

var chatModels = []string{
	"doubao-seed-2.1-pro", "doubao-seed-evolving", "doubao-seed-2.1-lite", "doubao-seed-2.0-mini",
	"deepseek-v4.1-flash", "deepseek-v4.1-flash-economy", "deepseek-v4-flash", "deepseek-v4-pro",
	"glm-5.3", "glm-5.3-flash", "glm-5.4", "kimi-k3.1-pro", "kimi-k2.8-preview", "kimi-k3",
}

// SupportsChatModel reports whether a text model is covered by the personal Agent Plan.
func SupportsChatModel(model string) bool { return slices.Contains(chatModels, model) }

// ChatModels lists the official Agent Plan personal text models.
func ChatModels() []string { return slices.Clone(chatModels) }
