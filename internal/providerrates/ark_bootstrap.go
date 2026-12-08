package providerrates

import (
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

// arkBootstrapVersion identifies the built-in coefficients that were verified
// against the official Volcengine Ark documentation on 2026-12-02. They serve
// fresh and offline startups until a successful sync publishes live rates.
const arkBootstrapVersion = "bootstrap-2026-12-02"

var bootstrapArkChatTable = map[string][2]string{
	"doubao-seed-2.1-pro":         {"2.5", "2.5"},
	"doubao-seed-evolving":        {"2.5", "2.5"},
	"doubao-seed-2.1-lite":        {"0.5", "0.5"},
	"doubao-seed-2.0-mini":        {"0.25", "0.25"},
	"deepseek-v4.1-flash":         {"0.75", "0.75"},
	"deepseek-v4.1-flash-economy": {"1", "1"},
	"deepseek-v4-flash":           {"0.5", "0.5"},
	"deepseek-v4-pro":             {"5.5", "5.5"},
	"glm-5.3":                     {"4.5", "4.5"},
	"glm-5.3-flash":               {"0.5", "0.5"},
	"glm-5.4":                     {"3.6", "3.6"},
	"kimi-k3.1-pro":               {"3.5", "3.5"},
	"kimi-k2.8-preview":           {"4.8", "4.8"},
	"kimi-k3":                     {"10", "10"},
	arkplan.PlanEmbeddingModel:    {"0.5", "0.5"},
	arkplan.EmbeddingModel:        {"0.5", "0.5"},
}

var bootstrapArkImageTable = map[string]string{
	arkplan.Model:             "60",
	"doubao-seedream-5.0-pro": "150",
	"doubao-seedream-5.5":     "65",
}

var bootstrapArkVideoTable = map[string]arkplan.VideoPrice{
	"doubao-seedance-2.5:480p":       {WithVideo: 210, WithoutVideo: 350},
	"doubao-seedance-2.5:720p":       {WithVideo: 210, WithoutVideo: 350},
	"doubao-seedance-2.5:1080p":      {WithVideo: 230, WithoutVideo: 385},
	"doubao-seedance-2.5-flash:480p": {WithVideo: 140, WithoutVideo: 230},
	"doubao-seedance-2.5-flash:720p": {WithVideo: 140, WithoutVideo: 230},
	"doubao-seedance-2.0:480p":       {WithVideo: 140, WithoutVideo: 230},
	"doubao-seedance-2.0:720p":       {WithVideo: 140, WithoutVideo: 230},
	"doubao-seedance-2.0:1080p":      {WithVideo: 155, WithoutVideo: 255},
	"doubao-seedance-2.0:4k":         {WithVideo: 80, WithoutVideo: 130},
	"doubao-seedance-2.0-fast:480p":  {WithVideo: 110, WithoutVideo: 185},
	"doubao-seedance-2.0-fast:720p":  {WithVideo: 110, WithoutVideo: 185},
	"doubao-seedance-2.0-mini:480p":  {WithVideo: 70, WithoutVideo: 115},
	"doubao-seedance-2.0-mini:720p":  {WithVideo: 70, WithoutVideo: 115},
}

var bootstrapArkAudioTable = map[string]string{
	arkplan.SpeechModel: "1350",
	arkplan.ASRModel:    "450",
}

const (
	bootstrapArkEmbeddingText  = "0.7"
	bootstrapArkEmbeddingImage = "1.8"
)

// bootstrapWindow keeps built-in rates usable on fresh and offline startups.
func bootstrapWindow(at time.Time) (time.Time, time.Time) {
	return at.Add(-time.Hour), at.Add(arkVerificationTTL)
}

func bootstrapArkChatRate(model string, at time.Time) (arkplan.ChatRate, bool) {
	row, ok := bootstrapArkChatTable[model]
	if !ok {
		return arkplan.ChatRate{}, false
	}
	input, inputErr := quotameter.ParseAmount(row[0])
	output, outputErr := quotameter.ParseAmount(row[1])
	if inputErr != nil || outputErr != nil {
		return arkplan.ChatRate{}, false
	}
	validFrom, validUntil := bootstrapWindow(at)
	return arkplan.ChatRate{Model: model, Input: input, Output: output, Version: arkBootstrapVersion,
		Source: officialURLs[arkplan.Protocol], ValidFrom: validFrom, ValidUntil: validUntil}, true
}

func bootstrapArkImageRate(model string, at time.Time) (arkplan.Rate, bool) {
	raw, ok := bootstrapArkImageTable[model]
	if !ok {
		return arkplan.Rate{}, false
	}
	perOutput, err := quotameter.ParseAmount(raw)
	if err != nil {
		return arkplan.Rate{}, false
	}
	validFrom, validUntil := bootstrapWindow(at)
	return arkplan.Rate{Version: arkBootstrapVersion, Source: officialURLs[arkplan.Protocol], PerOutput: perOutput,
		ValidFrom: validFrom, ValidUntil: validUntil}, true
}

func bootstrapArkVideoRates() arkplan.VideoRates {
	prices := make(map[string]arkplan.VideoPrice, len(bootstrapArkVideoTable))
	for key, price := range bootstrapArkVideoTable {
		prices[key] = price
	}
	return arkplan.VideoRates{Version: arkBootstrapVersion, Source: officialURLs[arkplan.Protocol], Prices: prices}
}

func bootstrapArkAudioRate(model string, at time.Time) (arkplan.AudioRate, bool) {
	raw, ok := bootstrapArkAudioTable[model]
	if !ok {
		return arkplan.AudioRate{}, false
	}
	coefficient, err := quotameter.ParseAmount(raw)
	if err != nil {
		return arkplan.AudioRate{}, false
	}
	validFrom, validUntil := bootstrapWindow(at)
	return arkplan.AudioRate{Coefficient: coefficient, Version: arkBootstrapVersion, Source: officialURLs[arkplan.Protocol],
		ValidFrom: validFrom, ValidUntil: validUntil}, true
}

func bootstrapArkEmbeddingRate(at time.Time) (arkplan.EmbeddingRate, bool) {
	text, textErr := quotameter.ParseAmount(bootstrapArkEmbeddingText)
	image, imageErr := quotameter.ParseAmount(bootstrapArkEmbeddingImage)
	if textErr != nil || imageErr != nil {
		return arkplan.EmbeddingRate{}, false
	}
	validFrom, validUntil := bootstrapWindow(at)
	return arkplan.EmbeddingRate{Source: officialURLs[arkplan.EmbeddingProtocol], Model: arkplan.EmbeddingModel,
		Text: text, Image: image, Version: arkBootstrapVersion, ValidFrom: validFrom, ValidUntil: validUntil}, true
}
