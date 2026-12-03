package management

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

func arkAudioRateStatus(runtime *arkplan.Runtime, at time.Time) map[string]arkplan.AudioRate {
	rates := make(map[string]arkplan.AudioRate, 2)
	if runtime.AudioRateAt != nil {
		for _, model := range []string{arkplan.SpeechModel, arkplan.ASRModel} {
			if rate, ok := runtime.AudioRateAt(model, at); ok {
				rates[model] = rate
			}
		}
	}
	return rates
}

func (h *Handler) probeArkAudio(c *gin.Context, cfg *config.Config, entry *config.OpenAICompatibility, operation config.ModelOperation) {
	var input struct {
		arkplan.SpeechInput
		WAV      []byte `json:"wav"`
		KeyIndex *int   `json:"key_index"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 3<<20)
	if c.ShouldBindJSON(&input) != nil || input.KeyIndex == nil || *input.KeyIndex < 0 || *input.KeyIndex >= len(entry.APIKeyEntries) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "provide voice input and select a saved Ark credential"})
		return
	}
	if !arkplan.SupportsAudioModel(input.Model, string(operation)) || !slices.ContainsFunc(entry.Models, func(row config.OpenAICompatibilityModel) bool {
		return row.Name == input.Model && row.SupportsOperation(operation)
	}) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "model operation is not configured"})
		return
	}
	credential := entry.APIKeyEntries[*input.KeyIndex]
	key := strings.TrimSpace(credential.APIKey)
	if key == "" || (credential.Weight != nil && *credential.Weight <= 0) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Ark credential is unavailable"})
		return
	}
	ctx := c.Request.Context()
	auth := &coreauth.Auth{ProxyURL: credential.ProxyURL}
	result := gin.H{"state": "available"}
	var probeErr error
	if operation == config.OperationSpeech {
		if err := input.SpeechInput.Validate(); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		client := helps.WithoutRedirects(helps.NewProxyAwareHTTPClient(ctx, cfg, auth, 0))
		var audio []byte
		var characters int64
		audio, characters, probeErr = arkplan.Synthesize(ctx, client, entry.BaseURL, key, input.SpeechInput)
		if probeErr == nil {
			result["audio"], result["content_type"], result["text_words"] = audio, arkplan.SpeechContentType(input.Format), characters
		}
	} else {
		voice := arkplan.AudioInput{WAV: input.WAV}
		var err error
		if operation == config.OperationRealtimeAudio {
			voice, err = arkplan.RealtimeProbeInput(input.WAV)
		} else {
			_, err = arkplan.WAVDurationMS(input.WAV)
		}
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		dialer, err := helps.ArkAudioDialer(ctx, cfg, auth)
		if err != nil {
			c.JSON(http.StatusOK, gin.H{"state": "network_error"})
			return
		}
		var transcript arkplan.ASRResult
		transcript, probeErr = arkplan.Transcribe(ctx, dialer, entry.BaseURL, key, voice)
		if probeErr == nil {
			result["text"], result["duration_ms"] = transcript.Text, transcript.DurationMS
		}
	}
	if probeErr != nil {
		result["state"] = "network_error"
		var failure *arkplan.AudioFailure
		if errors.As(probeErr, &failure) {
			result["state"] = failure.Code
			if failure.Status != 0 {
				result["status"] = failure.Status
			}
		}
	}
	c.JSON(http.StatusOK, result)
}
