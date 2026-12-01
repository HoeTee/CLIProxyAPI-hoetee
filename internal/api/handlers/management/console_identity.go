package management

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/buildinfo"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
)

const maxConsoleLogoBytes = 256 << 10

func (h *Handler) GetBuildInfo(c *gin.Context) {
	imageRef := strings.TrimSpace(os.Getenv("CLI_PROXY_IMAGE"))
	if imageRef == "" {
		imageRef = buildinfo.BuildImage
	}
	c.JSON(http.StatusOK, gin.H{
		"version":     buildinfo.Version,
		"commit":      buildinfo.Commit,
		"build_date":  buildinfo.BuildDate,
		"image":       imageRef,
		"build_image": buildinfo.BuildImage,
	})
}

func (h *Handler) GetConsoleBranding(c *gin.Context) {
	h.mu.Lock()
	var branding config.ConsoleBranding
	if h.cfg != nil {
		branding = h.cfg.RemoteManagement.ConsoleBranding
	}
	h.mu.Unlock()
	c.JSON(http.StatusOK, branding)
}

func (h *Handler) PutConsoleBranding(c *gin.Context) {
	var input struct {
		Title *string `json:"title"`
		Logo  *string `json:"logo"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2*maxConsoleLogoBytes)
	if errBind := c.ShouldBindJSON(&input); errBind != nil || input.Title == nil || input.Logo == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "provide a title and logo"})
		return
	}
	branding := config.ConsoleBranding{Title: strings.TrimSpace(*input.Title), Logo: strings.TrimSpace(*input.Logo)}
	if errValidate := validateConsoleBranding(branding); errValidate != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": errValidate.Error()})
		return
	}

	h.mu.Lock()
	if h.cfg == nil {
		h.mu.Unlock()
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "configuration unavailable"})
		return
	}
	h.cfg.RemoteManagement.ConsoleBranding = branding
	snapshot, saved := h.saveConfigAndSnapshotLocked(c)
	h.mu.Unlock()
	if saved {
		h.reloadConfigAfterManagementSaveAsync(c.Request.Context(), snapshot)
		c.JSON(http.StatusOK, branding)
	}
}

func validateConsoleBranding(branding config.ConsoleBranding) error {
	if utf8.RuneCountInString(branding.Title) > 60 || strings.ContainsFunc(branding.Title, unicode.IsControl) {
		return errors.New("title must contain at most 60 characters and no control characters")
	}
	if branding.Logo == "" {
		return nil
	}
	mediaType, content, _ := strings.Cut(branding.Logo, ";base64,")
	if mediaType != "data:image/png" && mediaType != "data:image/jpeg" {
		return errors.New("logo must be a PNG or JPEG image")
	}
	data, errDecode := base64.StdEncoding.DecodeString(content)
	if errDecode != nil || len(data) > maxConsoleLogoBytes {
		return errors.New("logo must be a base64 image of at most 256 KiB")
	}
	size, format, errImage := image.DecodeConfig(bytes.NewReader(data))
	if errImage != nil || mediaType != "data:image/"+format || size.Width < 1 || size.Height < 1 || size.Width > 2048 || size.Height > 2048 {
		return errors.New("logo must be a valid PNG or JPEG up to 2048 by 2048 pixels")
	}
	return nil
}
