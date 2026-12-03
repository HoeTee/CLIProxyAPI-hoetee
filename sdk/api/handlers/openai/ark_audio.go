package openai

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/clienterror"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/interfaces"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/api/handlers"
)

func (h *OpenAIAPIHandler) arkAudioError(c *gin.Context, status int, code, message string) {
	h.WriteErrorResponse(c, &interfaces.ErrorMessage{StatusCode: status, Error: &clienterror.GatewayError{
		Status: status, Code: code, Message: message,
	}})
}

func (h *OpenAIAPIHandler) arkAudioAvailable(c *gin.Context) bool {
	if h.AuthManager != nil && h.AuthManager.HomeEnabled() {
		h.arkAudioError(c, http.StatusServiceUnavailable, "ark_audio_unavailable", "Ark voice requires standalone gateway configuration")
		return false
	}
	return true
}

func (h *OpenAIAPIHandler) arkAudioBodyError(c *gin.Context, err error, message string) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		h.arkAudioError(c, http.StatusRequestEntityTooLarge, "ark_audio_request_too_large", "Ark voice request exceeds the upload limit")
		return
	}
	h.arkAudioError(c, http.StatusBadRequest, "ark_audio_request_invalid", message)
}

func (h *OpenAIAPIHandler) ArkSpeech(c *gin.Context) {
	if !h.arkAudioAvailable(c) {
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, arkplan.MaxSpeechRequestBytes))
	var input arkplan.SpeechInput
	if err != nil || json.Unmarshal(raw, &input) != nil {
		h.arkAudioBodyError(c, err, "Provide a JSON speech request")
		return
	}
	input.Model = strings.TrimSpace(input.Model)
	if err := input.Validate(); err != nil {
		h.arkAudioBodyError(c, err, err.Error())
		return
	}
	payload, _ := json.Marshal(input)
	ctx, finish := h.GetContextWithCancel(h, c, c.Request.Context())
	defer finish()
	data, headers, errMsg := h.ExecuteWithAuthManager(ctx, string(config.OperationSpeech), input.Model, payload, "")
	if errMsg != nil {
		h.WriteErrorResponse(c, errMsg)
		return
	}
	handlers.WriteUpstreamHeaders(c.Writer.Header(), headers)
	c.Writer.Header().Del("Content-Type")
	c.Data(http.StatusOK, arkplan.SpeechContentType(input.Format), data)
}

func (h *OpenAIAPIHandler) ArkTranscriptions(c *gin.Context) {
	if !h.arkAudioAvailable(c) {
		return
	}
	const limit = arkplan.MaxASRWAVBytes + 64<<10
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
	if err := c.Request.ParseMultipartForm(limit); err != nil {
		h.arkAudioBodyError(c, err, "Provide a multipart audio transcription request")
		return
	}
	form := c.Request.MultipartForm
	defer func() { _ = form.RemoveAll() }()
	model := strings.TrimSpace(c.Request.PostFormValue("model"))
	format := c.Request.PostFormValue("response_format")
	if model == "" || (format != "" && format != "json" && format != "text") || len(form.File["file"]) != 1 {
		h.arkAudioBodyError(c, nil, "Provide a model, one WAV file, and an optional response_format of json or text")
		return
	}
	for name := range form.Value {
		switch name {
		case "model", "response_format":
			if len(form.Value[name]) == 1 {
				continue
			}
		}
		h.arkAudioBodyError(c, nil, "Ark file transcription supports only model, file, and response_format")
		return
	}
	if len(form.File) != 1 {
		h.arkAudioBodyError(c, nil, "Provide exactly one WAV file")
		return
	}
	file, err := form.File["file"][0].Open()
	if err != nil {
		h.arkAudioBodyError(c, err, "The WAV upload cannot be read")
		return
	}
	defer func() { _ = file.Close() }()
	wav, err := io.ReadAll(io.LimitReader(file, arkplan.MaxASRWAVBytes+1))
	if err != nil {
		h.arkAudioBodyError(c, err, "The WAV upload cannot be read")
		return
	}
	if _, err := arkplan.WAVDurationMS(wav); err != nil {
		h.arkAudioBodyError(c, err, err.Error())
		return
	}
	ctx, finish := h.GetContextWithCancel(h, c, c.Request.Context())
	defer finish()
	ctx = arkplan.WithAudioInput(ctx, arkplan.AudioInput{WAV: wav})
	payload, _ := json.Marshal(map[string]string{"model": model})
	data, _, errMsg := h.ExecuteWithAuthManager(ctx, string(config.OperationTranscription), model, payload, "")
	if errMsg != nil {
		h.WriteErrorResponse(c, errMsg)
		return
	}
	var result arkplan.ASRResult
	if json.Unmarshal(data, &result) != nil {
		h.arkAudioError(c, http.StatusBadGateway, "ark_audio_invalid_response", "Invalid Ark transcription result")
		return
	}
	if format == "text" {
		c.String(http.StatusOK, "%s", result.Text)
		return
	}
	c.JSON(http.StatusOK, gin.H{"text": result.Text})
}
