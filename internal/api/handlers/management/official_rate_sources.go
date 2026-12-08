package management

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmquota"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmrates"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/providerrates"
	log "github.com/sirupsen/logrus"
)

const maxOfficialRateSourcesBodyBytes = 64 << 10

type officialRateSourcesUpdate struct {
	CodexPersonal *string `json:"codex-personal"`
	CodexBusiness *string `json:"codex-business"`
	DeepSeek      *string `json:"deepseek"`
	GLMCodingPlan *string `json:"glm-coding-plan"`
	ArkAgentPlan  *string `json:"ark-agent-plan"`
	ArkPAYG       *string `json:"ark-payg"`
	ExtractorURL  *string `json:"extractor-url"`
}

func officialRateSourcesPayload(cfg *config.Config) gin.H {
	var sources config.OfficialRateSourcesConfig
	if cfg != nil {
		sources = cfg.OfficialRateSources.Normalize()
	}

	defaults := map[string]string{
		providerrates.CodexPersonal: providerrates.DefaultSourceURL(providerrates.CodexPersonal),
		providerrates.CodexBusiness: providerrates.DefaultSourceURL(providerrates.CodexBusiness),
		providerrates.DeepSeek:      providerrates.DefaultSourceURL(providerrates.DeepSeek),
		glmquota.ProviderName:       glmrates.DocumentURL,
		arkplan.Protocol:            providerrates.DefaultSourceURL(arkplan.Protocol),
		arkplan.EmbeddingProtocol:   providerrates.DefaultSourceURL(arkplan.EmbeddingProtocol),
		"extractor-url":             glmrates.DefaultExtractorURL,
	}

	effectiveOrDefault := func(override, fallback string) string {
		if override != "" {
			return override
		}
		return fallback
	}

	effectiveExtractor := sources.ExtractorURL
	if effectiveExtractor == "" {
		if envURL, err := glmrates.LoadDeepSeekExtractionURL(); err == nil && envURL != "" {
			effectiveExtractor = envURL
		} else {
			effectiveExtractor = defaults["extractor-url"]
		}
	}

	effective := map[string]string{
		providerrates.CodexPersonal: effectiveOrDefault(sources.CodexPersonal, defaults[providerrates.CodexPersonal]),
		providerrates.CodexBusiness: effectiveOrDefault(sources.CodexBusiness, defaults[providerrates.CodexBusiness]),
		providerrates.DeepSeek:      effectiveOrDefault(sources.DeepSeek, defaults[providerrates.DeepSeek]),
		glmquota.ProviderName:       effectiveOrDefault(sources.GLMCodingPlan, defaults[glmquota.ProviderName]),
		arkplan.Protocol:            effectiveOrDefault(sources.ArkAgentPlan, defaults[arkplan.Protocol]),
		arkplan.EmbeddingProtocol:   effectiveOrDefault(sources.ArkPAYG, defaults[arkplan.EmbeddingProtocol]),
		"extractor-url":             effectiveExtractor,
	}

	return gin.H{
		"sources":   sources,
		"defaults":  defaults,
		"effective": effective,
	}
}

func decodeOfficialRateSourcesUpdate(r *http.Request) (officialRateSourcesUpdate, error) {
	var patch officialRateSourcesUpdate
	if r == nil || r.Body == nil {
		return patch, errors.New("request body is required")
	}
	raw, errRead := io.ReadAll(io.LimitReader(r.Body, maxOfficialRateSourcesBodyBytes+1))
	if errRead != nil {
		return patch, errors.New("failed to read request body")
	}
	if len(raw) > maxOfficialRateSourcesBodyBytes {
		return patch, errors.New("request body is too large")
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return patch, errors.New("request body must be a JSON object")
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	if errDecode := decoder.Decode(&patch); errDecode != nil {
		return patch, errDecode
	}
	var trailing any
	if errTrailing := decoder.Decode(&trailing); errTrailing != io.EOF {
		return patch, errors.New("request body must contain a single JSON object")
	}
	return patch, nil
}

// GetOfficialRateSources returns configured, built-in default, and effective official rate source URLs.
func (h *Handler) GetOfficialRateSources(c *gin.Context) {
	h.mu.Lock()
	cfg := h.cfg.CloneForRuntime()
	h.mu.Unlock()
	if cfg == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "configuration unavailable"})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, officialRateSourcesPayload(cfg))
}

// PutOfficialRateSources merges and persists official rate source URL overrides and updates live rate stores.
func (h *Handler) PutOfficialRateSources(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	h.mu.Lock()
	cfgCheck := h.cfg
	homeManaged := cfgCheck != nil && cfgCheck.Home.Enabled
	h.mu.Unlock()
	if cfgCheck == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "configuration unavailable"})
		return
	}
	if homeManaged {
		c.JSON(http.StatusConflict, gin.H{"error": "configuration is managed by Home"})
		return
	}

	patch, errDecode := decodeOfficialRateSourcesUpdate(c.Request)
	if errDecode != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": errDecode.Error()})
		return
	}

	h.mu.Lock()
	previous := h.cfg
	if previous == nil {
		h.mu.Unlock()
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "configuration unavailable"})
		return
	}
	if previous.Home.Enabled {
		h.mu.Unlock()
		c.JSON(http.StatusConflict, gin.H{"error": "configuration is managed by Home"})
		return
	}

	next := previous.CloneForRuntime()
	if patch.CodexPersonal != nil {
		next.OfficialRateSources.CodexPersonal = *patch.CodexPersonal
	}
	if patch.CodexBusiness != nil {
		next.OfficialRateSources.CodexBusiness = *patch.CodexBusiness
	}
	if patch.DeepSeek != nil {
		next.OfficialRateSources.DeepSeek = *patch.DeepSeek
	}
	if patch.GLMCodingPlan != nil {
		next.OfficialRateSources.GLMCodingPlan = *patch.GLMCodingPlan
	}
	if patch.ArkAgentPlan != nil {
		next.OfficialRateSources.ArkAgentPlan = *patch.ArkAgentPlan
	}
	if patch.ArkPAYG != nil {
		next.OfficialRateSources.ArkPAYG = *patch.ArkPAYG
	}
	if patch.ExtractorURL != nil {
		next.OfficialRateSources.ExtractorURL = *patch.ExtractorURL
	}
	next.OfficialRateSources = next.OfficialRateSources.Normalize()

	if errValidate := next.OfficialRateSources.Validate(); errValidate != nil {
		h.mu.Unlock()
		c.JSON(http.StatusBadRequest, gin.H{"error": errValidate.Error()})
		return
	}

	h.cfg = next
	snapshot, saved := h.saveConfigAndSnapshotLocked(c)
	if !saved {
		h.cfg = previous
		h.mu.Unlock()
		return
	}

	sources := next.OfficialRateSources
	if h.glmRateStore != nil {
		if errSet := h.glmRateStore.SetSourceURL(sources.GLMCodingPlan); errSet != nil {
			log.WithError(errSet).Warn("invalid GLM official rate source URL")
		}
		if errSet := h.glmRateStore.SetExtractorURL(sources.ExtractorURL); errSet != nil {
			log.WithError(errSet).Warn("invalid GLM rate extractor URL")
		}
	}
	if h.officialRateStore != nil {
		if errSet := h.officialRateStore.SetSources(sources.ProviderOverrides(), sources.ExtractorURL); errSet != nil {
			log.WithError(errSet).Warn("invalid official rate source URLs")
		}
	}
	savedCfg := next.CloneForRuntime()
	hasReloadHook := h.configReloadHook != nil
	h.mu.Unlock()

	if hasReloadHook {
		ctx := context.Background()
		if c.Request != nil {
			ctx = context.WithoutCancel(c.Request.Context())
		}
		h.reloadConfigAfterManagementSave(ctx, snapshot)
	}

	c.JSON(http.StatusOK, officialRateSourcesPayload(savedCfg))
}
