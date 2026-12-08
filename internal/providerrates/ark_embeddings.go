package providerrates

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmrates"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

var embeddingPriceSection = regexp.MustCompile(`(?ms)^# 向量模型[ \t]*\r?\n(.*?)^# `)
var embeddingPriceHeader = regexp.MustCompile(`(?m)^\s*\|模型\s*\|文本输入\s*\|图片输入\s*\|\s*\\?\s*\n\s*\|\s*\|元/M token\s*\|元/M token\s*\|`)
var embeddingPriceRow = regexp.MustCompile(`(?m)^\s*\|\s*doubao-embedding-vision\s*\|\s*([0-9.]+)\s*\|\s*([0-9.]+)\s*\|[ \t\r]*$`)

func buildArkEmbeddingCatalog(source, digest string, body []byte, previous catalog, at time.Time) (catalog, error) {
	sections := embeddingPriceSection.FindAllStringSubmatch(strings.ReplaceAll(string(body), "\r\n", "\n"), -1)
	if len(sections) != 1 || !embeddingPriceHeader.MatchString(sections[0][1]) ||
		!strings.Contains(sections[0][1], "文本输入 tokens × 文本输入单价 + 图片输入 tokens × 图片输入单价") {
		return catalog{}, errors.New("official Ark online embedding pricing terms are missing or changed")
	}
	rows := embeddingPriceRow.FindAllStringSubmatch(sections[0][1], -1)
	if len(rows) != 1 || strings.Count(sections[0][1], "doubao-embedding-vision") != 1 {
		return catalog{}, errors.New("official Ark online embedding price row is missing or ambiguous")
	}
	text, textErr := quotameter.ParseAmount(rows[0][1])
	image, imageErr := quotameter.ParseAmount(rows[0][2])
	if textErr != nil || imageErr != nil || text <= 0 || image <= 0 {
		return catalog{}, errors.New("official Ark online embedding prices are invalid")
	}
	rate := arkplan.EmbeddingRate{Source: source, Model: arkplan.EmbeddingModel, Text: text, Image: image,
		ValidFrom: at, ValidUntil: at.Add(arkVerificationTTL)}
	rate.Version = arkEmbeddingRateVersion(digest, rate)
	if old := previous.ArkEmbedding; old != nil && old.Version == rate.Version && at.Before(old.ValidUntil) {
		rate.ValidFrom = old.ValidFrom
	}
	return catalog{
		Snapshot:       Snapshot{Profile: arkplan.EmbeddingProtocol, Source: rate.Source, Version: rate.Version, UpdatedAt: rate.ValidFrom},
		DocumentSHA256: digest, ArkEmbedding: &rate,
	}, nil
}

func arkEmbeddingRateVersion(digest string, rate arkplan.EmbeddingRate) string {
	return fmt.Sprintf("official-%x", sha256.Sum256([]byte(strings.Join([]string{
		rate.Source, digest, rate.Model, "CNY/million-text-image-tokens", rate.Text.String(), rate.Image.String(),
	}, "\n"))))
}

func validateArkEmbeddingCatalog(record catalog) error {
	r := record.ArkEmbedding
	if r == nil || record.Profile != arkplan.EmbeddingProtocol || r.Model != arkplan.EmbeddingModel ||
		r.Source == "" || glmrates.ValidateSourceURL(r.Source) != nil || record.Source != r.Source ||
		!sha256Hex.MatchString(record.DocumentSHA256) || r.Version != arkEmbeddingRateVersion(record.DocumentSHA256, *r) ||
		record.Version != r.Version || r.Text <= 0 || r.Image <= 0 || r.ValidFrom.IsZero() ||
		!record.UpdatedAt.Equal(r.ValidFrom) || !r.ValidUntil.After(r.ValidFrom) {
		return errors.New("stored official Ark embedding rate provenance is invalid")
	}
	return nil
}

// ArkEmbeddingRateAt serves the synced PAYG embedding tariff or, without one, the built-in rates.
func (s *Store) ArkEmbeddingRateAt(at time.Time) (arkplan.EmbeddingRate, bool) {
	s.mu.RLock()
	r := s.rates[arkplan.EmbeddingProtocol].ArkEmbedding
	s.mu.RUnlock()
	if r != nil {
		if !rateWindowValid(r.ValidFrom, r.ValidUntil, at) {
			return arkplan.EmbeddingRate{}, false
		}
		return *r, true
	}
	return bootstrapArkEmbeddingRate(at)
}
