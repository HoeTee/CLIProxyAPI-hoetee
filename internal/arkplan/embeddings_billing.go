package arkplan

import (
	"context"
	"crypto/rand"
	"errors"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/clienterror"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

type EmbeddingPAYGSettings struct {
	AccountID   string                       `yaml:"account-id" json:"account-id"`
	Allocations map[string]quotameter.Amount `yaml:"monthly-allocations,omitempty" json:"monthly-allocations,omitempty"`
}

func (s EmbeddingPAYGSettings) Validate() error {
	if !bindingName.MatchString(s.AccountID) {
		return errors.New("Ark PAYG requires a stable account-id")
	}
	for id, amount := range s.Allocations {
		if strings.TrimSpace(id) == "" || amount < 0 {
			return errors.New("Ark PAYG monthly allocations require a client ID and a non-negative CNY limit")
		}
	}
	return nil
}

type EmbeddingRate struct {
	Version    string            `json:"version"`
	Source     string            `json:"source"`
	Model      string            `json:"model"`
	Text       quotameter.Amount `json:"cny_per_million_text_tokens"`
	Image      quotameter.Amount `json:"cny_per_million_image_tokens"`
	ValidFrom  time.Time         `json:"valid_from"`
	ValidUntil time.Time         `json:"valid_until"`
}

func (r EmbeddingRate) Charge(tokens EmbeddingTokens) (quotameter.Amount, error) {
	text := new(big.Int).Mul(big.NewInt(int64(r.Text)), big.NewInt(tokens.Text))
	image := new(big.Int).Mul(big.NewInt(int64(r.Image)), big.NewInt(tokens.Image))
	amount := new(big.Rat).SetFrac(text.Add(text, image), big.NewInt(1_000_000*quotameter.Scale))
	return quotameter.Round(amount)
}

// PlanEmbeddingCharge prices Agent Plan embeddings from total input tokens only.
func PlanEmbeddingCharge(rate ChatRate, tokens EmbeddingTokens) (quotameter.Amount, bool) {
	return rate.Charge(tokens.Total(), 0)
}

// PlanEmbeddingReservation bounds the input tokens of one request under the plan's single input coefficient.
func (r EmbeddingRequest) PlanEmbeddingReservation() EmbeddingTokens {
	return EmbeddingTokens{Text: int64(len(r.inputs)) * maxEmbeddingTokens}
}

func (r EmbeddingRequest) reserveTokens(rate EmbeddingRate) EmbeddingTokens {
	var tokens EmbeddingTokens
	for _, input := range r.inputs {
		image := false
		for _, part := range input {
			image = image || part.Type == "image_url"
		}
		if image && rate.Image >= rate.Text {
			tokens.Image += maxEmbeddingTokens
		} else {
			tokens.Text += maxEmbeddingTokens
		}
	}
	return tokens
}

func AdmitEmbedding(ctx context.Context, ledger Ledger, settings EmbeddingPAYGSettings, rate EmbeddingRate, req EmbeddingRequest, b quotameter.AttemptSnapshot) (quotameter.AttemptSnapshot, error) {
	if ledger == nil || b.ExecutionID == "" || b.ClientID == "" {
		return b, unavailable("ark_history_unavailable", "Ark requires an identified client and available SQLite usage history")
	}
	allocation, allocated := settings.Allocations[b.ClientID]
	if !allocated {
		return b, &clienterror.GatewayError{Status: http.StatusForbidden, Code: "ark_allocation_missing", Message: "No monthly CNY allocation is configured for this client"}
	}
	if rate.Model != EmbeddingModel || rate.Source == "" || rate.Version == "" || rate.Text <= 0 || rate.Image <= 0 ||
		b.DispatchAt.Before(rate.ValidFrom) || !b.DispatchAt.Before(rate.ValidUntil) {
		return b, unavailable("ark_rate_unavailable", "No verified Ark embedding CNY rate is available")
	}
	held, err := rate.Charge(req.reserveTokens(rate))
	if err != nil {
		return b, unavailable("ark_rate_unavailable", "Ark embedding reservation exceeds the supported charge range")
	}
	local := b.DispatchAt.In(time.FixedZone("Asia/Shanghai", 8*60*60))
	month := time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, local.Location())
	b.ContractVersion, b.Unit, b.AccountID = quotameter.ContractVersion, EmbeddingUnit, EmbeddingProtocol+":"+settings.AccountID
	b.AttemptID = rand.Text()
	b.State, b.Reason, b.Reserved = "pending", "ark_embedding_usage_unobserved", held
	b.Policy.Rates = quotameter.Rates{Provider: EmbeddingProtocol, Version: rate.Version, Source: rate.Source, DispatchAt: b.DispatchAt,
		ToolRates: map[string]string{"text_tokens_cny_per_million": rate.Text.String(), "image_tokens_cny_per_million": rate.Image.String()}}
	return b, ledger.ReserveArk(ctx, Reservation{
		Billing: b, MonthlyAllocation: &allocation, MonthStart: month, MonthReset: month.AddDate(0, 1, 0),
	})
}
