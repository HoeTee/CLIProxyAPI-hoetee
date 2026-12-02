package management

import (
	"bytes"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/MoeForge/moego/base64"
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

func (h *Handler) consoleBranding() config.ConsoleBranding {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cfg != nil {
		return h.cfg.RemoteManagement.ConsoleBranding
	}
	return config.ConsoleBranding{}
}

func (h *Handler) ConsoleBrandingForDocument() config.ConsoleBranding {
	branding := h.consoleBranding()
	if validateConsoleLogo(branding.Logo) != nil {
		branding.Logo = ""
	}
	if validateConsoleLogo(branding.LoginLogo) != nil {
		branding.LoginLogo = ""
	}
	return branding
}

func (h *Handler) GetConsoleBranding(c *gin.Context) {
	branding := h.consoleBranding()
	c.JSON(http.StatusOK, gin.H{"title": branding.Title, "logo": branding.Logo})
}

func (h *Handler) GetConsoleBrandingSettings(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, h.consoleBranding())
}

func (h *Handler) GetPublicConsoleBranding(c *gin.Context) {
	branding := h.consoleBranding()
	logo := branding.LoginLogo
	if logo == "" {
		logo = branding.Logo
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"login_title": branding.LoginTitle, "login_logo": logo, "login_artwork": branding.LoginArtwork})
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
	title, logo := strings.TrimSpace(*input.Title), strings.TrimSpace(*input.Logo)
	if errValidate := validateConsoleBranding(config.ConsoleBranding{Title: title, Logo: logo}); errValidate != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": errValidate.Error()})
		return
	}
	h.saveConsoleBranding(c, func(branding *config.ConsoleBranding) {
		branding.Title, branding.Logo = title, logo
	}, gin.H{"title": title, "logo": logo})
}

func (h *Handler) PutConsoleBrandingSettings(c *gin.Context) {
	var input struct {
		config.ConsoleBranding
		Artwork []string `json:"login_artwork"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 3*maxConsoleLogoBytes)
	if errBind := c.ShouldBindJSON(&input); errBind != nil || len(input.Artwork) != len(input.LoginArtwork) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "provide three login artwork lines"})
		return
	}
	branding := input.ConsoleBranding
	branding.Title = strings.TrimSpace(branding.Title)
	branding.Logo = strings.TrimSpace(branding.Logo)
	branding.LoginTitle = strings.TrimSpace(branding.LoginTitle)
	branding.LoginLogo = strings.TrimSpace(branding.LoginLogo)
	for index, line := range input.Artwork {
		branding.LoginArtwork[index] = strings.TrimSpace(line)
	}
	if errValidate := validateConsoleBranding(branding); errValidate != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": errValidate.Error()})
		return
	}
	h.saveConsoleBranding(c, func(current *config.ConsoleBranding) { *current = branding }, branding)
}

func (h *Handler) saveConsoleBranding(c *gin.Context, apply func(*config.ConsoleBranding), response any) {
	h.mu.Lock()
	if h.cfg == nil {
		h.mu.Unlock()
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "configuration unavailable"})
		return
	}
	apply(&h.cfg.RemoteManagement.ConsoleBranding)
	snapshot, saved := h.saveConfigAndSnapshotLocked(c)
	h.mu.Unlock()
	if saved {
		h.reloadConfigAfterManagementSaveAsync(c.Request.Context(), snapshot)
		c.JSON(http.StatusOK, response)
	}
}

func validateConsoleBranding(branding config.ConsoleBranding) error {
	if !validBrandingText(branding.Title, 60) || !validBrandingText(branding.LoginTitle, 60) {
		return errors.New("title must contain at most 60 characters and no control characters")
	}
	for _, line := range branding.LoginArtwork {
		if !validBrandingText(line, 24) {
			return errors.New("artwork lines must contain at most 24 characters and no control characters")
		}
	}
	if errLogo := validateConsoleLogo(branding.Logo); errLogo != nil {
		return errLogo
	}
	return validateConsoleLogo(branding.LoginLogo)
}

func validBrandingText(value string, maximum int) bool {
	return utf8.RuneCountInString(value) <= maximum && !strings.ContainsFunc(value, unicode.IsControl)
}

func validateConsoleLogo(logo string) error {
	if logo == "" {
		return nil
	}
	mediaType, content, _ := strings.Cut(logo, ";base64,")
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
