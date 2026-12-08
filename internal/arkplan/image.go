package arkplan

import (
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
)

var imageModels = []string{"doubao-seedream-5.0-flash", "doubao-seedream-5.0-pro", "doubao-seedream-5.5"}

// SupportsImageModel reports whether a Seedream model is covered by the Agent Plan image tariff.
func SupportsImageModel(model string) bool { return slices.Contains(imageModels, model) }

func PrepareImage(raw []byte, model string) ([]byte, error) {
	var payload map[string]json.RawMessage
	if !SupportsImageModel(model) || json.Unmarshal(raw, &payload) != nil || payload == nil {
		return nil, errors.New("Ark requires a Seedream JSON image generation request")
	}
	var prompt string
	if json.Unmarshal(payload["prompt"], &prompt) != nil || strings.TrimSpace(prompt) == "" {
		return nil, errors.New("Ark requires a non-empty text prompt")
	}
	for field, allowed := range map[string]string{
		"n": "1", "stream": "false", "response_format": `"url"`, "sequential_image_generation": `"disabled"`,
	} {
		if value, exists := payload[field]; exists && string(value) != allowed {
			return nil, errors.New("Ark supports a single non-streaming URL image")
		}
	}
	for _, field := range []string{"image", "images", "mask", "sequential_image_generation_options"} {
		if _, exists := payload[field]; exists {
			return nil, errors.New("Ark supports text-to-image generation")
		}
	}
	delete(payload, "n")
	delete(payload, "stream")
	// Seedream 5.0/5.5 reject sequential_image_generation with HTTP 400 InvalidParameter, so strip it instead of forwarding.
	delete(payload, "sequential_image_generation")
	payload["model"], _ = json.Marshal(model)
	payload["response_format"] = json.RawMessage(`"url"`)
	return json.Marshal(payload)
}

// CountOutputs counts valid URL results and requires explicit evidence for zero.
func CountOutputs(body []byte) (int64, error) {
	var response struct {
		Error json.RawMessage `json:"error"`
		Data  *[]struct {
			URL   string          `json:"url"`
			Error json.RawMessage `json:"error"`
		} `json:"data"`
		Usage struct {
			Images *int64 `json:"generated_images"`
		} `json:"usage"`
	}
	invalid := errors.New("Ark returned an invalid image generation response")
	if json.Unmarshal(body, &response) != nil || response.Data == nil || hasError(response.Error) {
		return 0, invalid
	}
	var count int64
	for _, image := range *response.Data {
		if hasError(image.Error) && image.URL == "" {
			continue
		}
		u, err := url.Parse(image.URL)
		if hasError(image.Error) || err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
			return 0, invalid
		}
		count++
	}
	if (count == 0 && response.Usage.Images == nil) || (response.Usage.Images != nil && *response.Usage.Images != count) {
		return 0, invalid
	}
	return count, nil
}

func hasError(value json.RawMessage) bool {
	return len(value) > 0 && string(value) != "null"
}
