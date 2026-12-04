package helps

import (
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"net/url"
	"strings"
	"unicode"

	"github.com/MoeForge/moego/ojson"
)

const planInlinePDFLimit = 50_000_000

type planMediaValidation struct {
	target   PlanRequestContext
	pdfBytes int64
}

func (media *planMediaValidation) validatePDF(file ojson.Result, path codexJSONPath, position PlanPosition) error {
	if err := rejectPlanMediaFields(file, path, "file_id", "file_url", "detail"); err != nil {
		return err
	}
	name := file.Get("filename")
	if name.Type != ojson.String || strings.TrimSpace(name.Str) != name.Str ||
		len(name.Str) <= len(".pdf") || !strings.HasSuffix(strings.ToLower(name.Str), ".pdf") ||
		strings.ContainsAny(name.Str, "/\\:") || strings.ContainsFunc(name.Str, unicode.IsControl) {
		return fmt.Errorf("%s.filename must be a PDF filename without a path", path.label)
	}
	data := file.Get("file_data")
	dataPath := path.field("file_data").label
	if data.Type != ojson.String || data.Str == "" {
		return fmt.Errorf("%s must be nonempty base64 PDF data", dataPath)
	}
	if !media.target.Supports(PlanCapabilityInlineFile, position) {
		return fmt.Errorf("%s: inline PDF has not been verified for the selected Plan target and position", dataPath)
	}
	payload := data.Str
	if scheme, rest, ok := strings.Cut(payload, ":"); ok && strings.EqualFold(scheme, "data") {
		header, encoded, _ := strings.Cut(rest, ",")
		if !strings.EqualFold(header, "application/pdf;base64") {
			return fmt.Errorf("%s must use the application/pdf base64 data URL format", dataPath)
		}
		payload = encoded
	}
	if len(payload) > base64.StdEncoding.EncodedLen(planInlinePDFLimit) {
		return fmt.Errorf("%s exceeds the Plan inline PDF size limit of %d decoded bytes", dataPath, planInlinePDFLimit)
	}
	if strings.ContainsAny(payload, "\r\n") {
		return fmt.Errorf("%s must be valid base64 PDF data", dataPath)
	}
	decoded := base64.NewDecoder(base64.StdEncoding.Strict(), strings.NewReader(payload))
	var signature [5]byte
	if _, err := io.ReadFull(decoded, signature[:]); err != nil || string(signature[:]) != "%PDF-" {
		return fmt.Errorf("%s must be valid base64 PDF data beginning with a PDF header", dataPath)
	}
	n, err := io.Copy(io.Discard, decoded)
	if err != nil {
		return fmt.Errorf("%s must be valid base64 PDF data", dataPath)
	}
	size := n + int64(len(signature))
	if size >= planInlinePDFLimit || media.pdfBytes+size > planInlinePDFLimit {
		return fmt.Errorf("%s exceeds the Plan inline PDF size limit of %d decoded bytes", dataPath, planInlinePDFLimit)
	}
	media.pdfBytes += size
	return nil
}

func (media *planMediaValidation) validateBreakpoint(part ojson.Result, path codexJSONPath, position PlanPosition) error {
	value := part.Get("prompt_cache_breakpoint")
	if value.Type == ojson.Null {
		return nil
	}
	path = path.field("prompt_cache_breakpoint")
	if err := validateCodexObject(value, path.label); err != nil {
		return err
	}
	if mode := value.Get("mode"); mode.Exists() && (mode.Type != ojson.String || mode.Str != "explicit") {
		return fmt.Errorf("%s.mode must be explicit", path.label)
	}
	if ttl := value.Get("ttl"); ttl.Exists() && (ttl.Type != ojson.String || (ttl.Str != "30m" && ttl.Str != "12h")) {
		return fmt.Errorf("%s.ttl must be 30m or 12h", path.label)
	}
	if position == PlanPositionInstructions {
		return fmt.Errorf("%s is unsupported in system content converted to instructions", path.label)
	}
	if !media.target.Supports(PlanCapabilityPromptCacheBreakpoint, position) {
		return fmt.Errorf("%s is unsupported for the selected Plan target and position", path.label)
	}
	return nil
}

func rejectPlanMediaFields(part ojson.Result, path codexJSONPath, fields ...string) error {
	for _, field := range fields {
		if part.Get(field).Type != ojson.Null {
			return fmt.Errorf("%s is unsupported for managed Codex media", path.field(field).label)
		}
	}
	return nil
}

func validatePlanImageURL(value ojson.Result, path string) error {
	if value.Type != ojson.String || value.Str == "" || strings.ContainsAny(value.Str, " \t\r\n") {
		return fmt.Errorf("%s must be an HTTP(S) image URL or a base64 image data URL", path)
	}
	scheme, rest, _ := strings.Cut(value.Str, ":")
	if strings.EqualFold(scheme, "data") {
		header, payload, _ := strings.Cut(rest, ",")
		media, marker, _ := strings.Cut(header, ";")
		mediaType, _, err := mime.ParseMediaType(media)
		if err == nil && strings.HasPrefix(mediaType, "image/") && strings.EqualFold(marker, "base64") {
			decoded := base64.NewDecoder(base64.StdEncoding, strings.NewReader(payload))
			if n, err := io.Copy(io.Discard, decoded); err == nil && n > 0 {
				return nil
			}
		}
	} else if u, err := url.Parse(value.Str); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" {
		return nil
	}
	return fmt.Errorf("%s must be an HTTP(S) image URL or a base64 image data URL", path)
}

func validatePlanImageDetail(value ojson.Result, path string) error {
	if value.Type == ojson.Null {
		return nil
	}
	if value.Type == ojson.String {
		switch value.Str {
		case "auto", "low", "high", "original":
			return nil
		}
	}
	return fmt.Errorf("%s must be auto, low, high, or original", path)
}
