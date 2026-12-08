package providerrates

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

var arkAudioSection = regexp.MustCompile(`(?ms)^### 语音模型[ \t]*\r?\n(.*?)(?:^#{1,3} |\z)`)

func arkAudioRates(body []byte, source, digest string, previous catalog, at time.Time) (map[string]arkplan.AudioRate, error) {
	sections := arkAudioSection.FindAllStringSubmatch(string(body), -1)
	if len(sections) == 0 && len(previous.ArkAudio) == 0 {
		return nil, nil
	}
	invalid := errors.New("official Ark voice rates or billing measures are missing or ambiguous")
	if len(sections) != 1 {
		return nil, invalid
	}
	section := sections[0][1]
	if !strings.Contains(section, "doubao-seed-tts-2.0 AFP 计算公式 = `文本字符数 / 10,000 × 抵扣系数`") ||
		!strings.Contains(section, "doubao-seed-asr-2.0 AFP 计算公式 = `语音文件时长（小时）× 抵扣系数`") {
		return nil, invalid
	}
	rates := make(map[string]arkplan.AudioRate, 2)
	for line := range strings.SplitSeq(section, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		model := strings.TrimSpace(cells[0])
		_, divisor := arkplan.AudioMeasure(model)
		if divisor == 0 {
			continue
		}
		if len(cells) != 2 || rates[model].Version != "" {
			return nil, invalid
		}
		unit := " AFP/万字符"
		if model == arkplan.ASRModel {
			unit = " AFP/小时"
		}
		raw, found := strings.CutSuffix(strings.TrimSpace(cells[1]), unit)
		coefficient, err := quotameter.ParseAmount(raw)
		if !found || err != nil || coefficient <= 0 {
			return nil, invalid
		}
		version := audioRateVersion(source, digest, model, coefficient)
		from := at
		if old := previous.ArkAudio[model]; old.Version == version && at.Before(old.ValidUntil) {
			from = old.ValidFrom
		}
		rates[model] = arkplan.AudioRate{Coefficient: coefficient, Version: version, Source: source,
			ValidFrom: from, ValidUntil: at.Add(arkVerificationTTL)}
	}
	if len(rates) != 2 {
		return nil, invalid
	}
	return rates, nil
}

func audioRateVersion(source, digest, model string, coefficient quotameter.Amount) string {
	unit, divisor := arkplan.AudioMeasure(model)
	return fmt.Sprintf("official-%x", sha256.Sum256([]byte(fmt.Sprintf("%s\n%s\n%s\n%s:%d\n%s", source, digest, model, unit, divisor, coefficient))))
}

func validateArkAudioRates(record catalog) error {
	if len(record.ArkAudio) == 0 {
		return nil
	}
	if len(record.ArkAudio) != 2 {
		return errors.New("stored official Ark voice rate set is incomplete")
	}
	for _, model := range []string{arkplan.SpeechModel, arkplan.ASRModel} {
		r := record.ArkAudio[model]
		if r.Source != record.Source || r.Coefficient <= 0 || r.ValidFrom.IsZero() || !r.ValidUntil.After(r.ValidFrom) ||
			r.Version != audioRateVersion(r.Source, record.DocumentSHA256, model, r.Coefficient) {
			return errors.New("stored official Ark voice rate provenance is invalid")
		}
	}
	return nil
}

// ArkAudioRateAt serves the synced voice coefficient or, without one, the built-in rate.
func (s *Store) ArkAudioRateAt(model string, at time.Time) (arkplan.AudioRate, bool) {
	s.mu.RLock()
	r, synced := s.rates[arkplan.Protocol].ArkAudio[model]
	s.mu.RUnlock()
	if synced {
		return r, rateWindowValid(r.ValidFrom, r.ValidUntil, at)
	}
	return bootstrapArkAudioRate(model, at)
}
