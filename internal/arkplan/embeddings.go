package arkplan

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
)

const (
	EmbeddingProtocol   = "ark-payg"
	EmbeddingUnit       = "CNY"
	EmbeddingModel      = "doubao-embedding-vision-251215"
	PlanEmbeddingModel  = "doubao-embedding-vision"
	EmbeddingText       = "embeddings"
	EmbeddingMultimodal = "multimodal-embeddings"
	EmbeddingPath       = "/embeddings/multimodal"
	EmbeddingBaseURL    = "https://ark.cn-beijing.volces.com/api/v3"
	MaxEmbeddingBody    = 16 << 20
	MaxEmbeddingResult  = 256 << 10
	maxEmbeddingBatch   = 64
	maxEmbeddingTokens  = 128 * 1024
)

// SupportsEmbeddingModel reports whether an embedding model ID belongs to the billing protocol's endpoint.
func SupportsEmbeddingModel(protocol, model string) bool {
	switch protocol {
	case EmbeddingProtocol:
		return model == EmbeddingModel || model == PlanEmbeddingModel
	case Protocol:
		return model == PlanEmbeddingModel || model == EmbeddingModel
	}
	return false
}

func IsEmbeddingOperation(operation string) bool {
	return operation == EmbeddingText || operation == EmbeddingMultimodal
}

func ValidEmbeddingBaseURL(base string) bool {
	if strings.TrimRight(base, "/") == EmbeddingBaseURL {
		return true
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" ||
		u.ForceQuery || u.Fragment != "" || strings.TrimRight(u.EscapedPath(), "/") != "/api/v3" {
		return false
	}
	return net.ParseIP(u.Hostname()).IsLoopback()
}

type embeddingPart struct {
	Type     string          `json:"type"`
	Text     *string         `json:"text,omitempty"`
	ImageURL *embeddingImage `json:"image_url,omitempty"`
}

type embeddingImage struct {
	URL string `json:"url"`
}

type EmbeddingRequest struct {
	Model       string
	dimensions  int
	encoding    string
	instruction string
	joint       bool
	inputs      [][]embeddingPart
}

func ParseEmbeddingRequest(raw []byte, operation string) (EmbeddingRequest, error) {
	var input struct {
		Model        string          `json:"model"`
		Input        json.RawMessage `json:"input"`
		Dimensions   json.RawMessage `json:"dimensions"`
		Encoding     json.RawMessage `json:"encoding_format"`
		Instructions json.RawMessage `json:"instructions"`
		Stream       json.RawMessage `json:"stream"`
		Sparse       json.RawMessage `json:"sparse_embedding"`
		Multi        json.RawMessage `json:"multi_embedding"`
	}
	if !IsEmbeddingOperation(operation) || len(raw) > MaxEmbeddingBody || json.Unmarshal(raw, &input) != nil {
		return EmbeddingRequest{}, errors.New("provide a valid JSON embedding request")
	}
	out := EmbeddingRequest{Model: strings.TrimSpace(input.Model), dimensions: 2048, encoding: "float", joint: operation == EmbeddingMultimodal}
	if out.Model == "" || out.Model == "auto" {
		return out, errors.New("provide an explicit public model ID")
	}
	if len(input.Dimensions) > 0 && (json.Unmarshal(input.Dimensions, &out.dimensions) != nil ||
		string(input.Dimensions) == "null" || (out.dimensions != 1024 && out.dimensions != 2048)) {
		return out, errors.New("dimensions must be 1024 or 2048")
	}
	if len(input.Encoding) > 0 && (json.Unmarshal(input.Encoding, &out.encoding) != nil ||
		string(input.Encoding) == "null" || (out.encoding != "float" && out.encoding != "base64")) {
		return out, errors.New("encoding_format must be float or base64")
	}
	if (len(input.Stream) > 0 && string(input.Stream) != "false") || len(input.Sparse) > 0 || len(input.Multi) > 0 {
		return out, errors.New("only synchronous dense embeddings are supported")
	}
	if len(input.Instructions) > 0 && (!out.joint || json.Unmarshal(input.Instructions, &out.instruction) != nil || string(input.Instructions) == "null") {
		return out, errors.New("instructions must be a string on the multimodal route")
	}
	if out.joint {
		var parts []embeddingPart
		if len(input.Input) == 0 || json.Unmarshal(input.Input, &parts) != nil || len(parts) == 0 || len(parts) > maxEmbeddingBatch {
			return out, errors.New("input must be a non-empty array of typed text or image_url items, up to 64")
		}
		for i, part := range parts {
			if !part.valid() {
				return out, fmt.Errorf("input[%d] requires text or image_url.url matching its type", i)
			}
		}
		out.inputs = [][]embeddingPart{parts}
		return out, nil
	}
	var texts []string
	var text string
	if len(input.Input) > 0 && input.Input[0] == '"' && json.Unmarshal(input.Input, &text) == nil {
		texts = []string{text}
	} else if json.Unmarshal(input.Input, &texts) != nil {
		return out, errors.New("input must be a string or an array of strings")
	}
	if len(texts) == 0 || len(texts) > maxEmbeddingBatch {
		return out, errors.New("input must contain between 1 and 64 strings")
	}
	for i, text := range texts {
		if strings.TrimSpace(text) == "" {
			return out, fmt.Errorf("input[%d] must be a non-empty string", i)
		}
		out.inputs = append(out.inputs, []embeddingPart{{Type: "text", Text: &text}})
	}
	return out, nil
}

func (p embeddingPart) valid() bool {
	switch p.Type {
	case "text":
		return p.ImageURL == nil && p.Text != nil && strings.TrimSpace(*p.Text) != ""
	case "image_url":
		return p.Text == nil && p.ImageURL != nil && validEmbeddingImage(p.ImageURL.URL)
	default:
		return false
	}
}

func validEmbeddingImage(raw string) bool {
	if strings.HasPrefix(raw, "data:image/") {
		format, encoded, ok := strings.Cut(strings.TrimPrefix(raw, "data:image/"), ";base64,")
		if !ok || format == "" || encoded == "" || base64.StdEncoding.DecodedLen(len(encoded)) > 10_000_002 {
			return false
		}
		data, err := base64.StdEncoding.DecodeString(encoded)
		return err == nil && len(data) > 0 && len(data) < 10_000_000
	}
	u, err := url.Parse(raw)
	return err == nil && u.User == nil && u.Hostname() != "" && (u.Scheme == "http" || u.Scheme == "https")
}

func (r EmbeddingRequest) Count() int     { return len(r.inputs) }
func (r EmbeddingRequest) Dimension() int { return r.dimensions }

func (r EmbeddingRequest) Upstream(index int) ([]byte, error) {
	return r.UpstreamForModel(EmbeddingModel, index)
}

// UpstreamForModel encodes one input with the model ID of the selected billing endpoint.
func (r EmbeddingRequest) UpstreamForModel(upstreamModel string, index int) ([]byte, error) {
	return json.Marshal(struct {
		Model        string          `json:"model"`
		Input        []embeddingPart `json:"input"`
		Dimensions   int             `json:"dimensions"`
		Encoding     string          `json:"encoding_format"`
		Instructions string          `json:"instructions,omitempty"`
	}{upstreamModel, r.inputs[index], r.dimensions, "float", r.instruction})
}

func CallEmbedding(ctx context.Context, client *http.Client, base, key string, request EmbeddingRequest, index int) (EmbeddingResult, *EmbeddingTokens, int, error) {
	return CallEmbeddingModel(ctx, client, base, key, EmbeddingModel, request, index)
}

// CallEmbeddingModel sends one input to the multimodal embedding route with an explicit upstream model ID.
func CallEmbeddingModel(ctx context.Context, client *http.Client, base, key, upstreamModel string, request EmbeddingRequest, index int) (EmbeddingResult, *EmbeddingTokens, int, error) {
	payload, err := request.UpstreamForModel(upstreamModel, index)
	if err != nil {
		return EmbeddingResult{}, nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+EmbeddingPath, bytes.NewReader(payload))
	if err != nil {
		return EmbeddingResult{}, nil, 0, errors.New("could not construct the Ark embedding request")
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.GetBody = nil
	noRedirect := *client
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := noRedirect.Do(req)
	if err != nil {
		return EmbeddingResult{}, nil, 0, errors.New("Ark embedding delivery is unknown")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return EmbeddingResult{}, nil, resp.StatusCode, errors.New("Ark rejected the embedding request")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxEmbeddingResult+1))
	if err != nil || len(raw) > MaxEmbeddingResult {
		return EmbeddingResult{}, nil, resp.StatusCode, errors.New("Ark returned an incomplete or oversized embedding response")
	}
	result, tokens, err := request.Observe(raw, index)
	if err == nil && tokens == nil {
		err = errors.New("Ark returned incomplete or inconsistent embedding token usage")
	}
	return result, tokens, resp.StatusCode, err
}

type EmbeddingTokens struct {
	Text  int64 `json:"text_tokens"`
	Image int64 `json:"image_tokens"`
}

func (u EmbeddingTokens) Total() int64 { return u.Text + u.Image }

type embeddingVector struct {
	Object    string `json:"object"`
	Embedding any    `json:"embedding"`
	Index     *int   `json:"index,omitempty"`
}

type EmbeddingResult struct {
	ID      string
	Created int64
	Vector  embeddingVector
}

// Observe separates billable token evidence from the validity of the returned vector.
func (r EmbeddingRequest) Observe(raw []byte, index int) (EmbeddingResult, *EmbeddingTokens, error) {
	var upstream struct {
		Error   json.RawMessage `json:"error"`
		Model   string          `json:"model"`
		ID      string          `json:"id"`
		Created int64           `json:"created"`
		Data    json.RawMessage `json:"data"`
		Usage   struct {
			Prompt  *int64 `json:"prompt_tokens"`
			Total   *int64 `json:"total_tokens"`
			Details struct {
				Text  *int64 `json:"text_tokens"`
				Image *int64 `json:"image_tokens"`
			} `json:"prompt_tokens_details"`
		} `json:"usage"`
	}
	// Decode vector data separately so malformed vectors cannot discard valid usage.
	invalid := errors.New("Ark returned an invalid embedding response")
	if json.Unmarshal(raw, &upstream) != nil || hasError(upstream.Error) ||
		upstream.Model != EmbeddingModel && upstream.Model != PlanEmbeddingModel && !strings.HasPrefix(upstream.Model, PlanEmbeddingModel+"-") {
		return EmbeddingResult{}, nil, invalid
	}
	var hasText, hasImage bool
	for _, part := range r.inputs[index] {
		hasText = hasText || part.Type == "text"
		hasImage = hasImage || part.Type == "image_url"
	}
	u := upstream.Usage
	text, image := u.Details.Text, u.Details.Image
	zero := int64(0)
	if !hasText && text == nil {
		text = &zero
	}
	if !hasImage && image == nil {
		image = &zero
	}
	// Text-only usage is unambiguous even if Ark omits the subdivision.
	if !r.joint && text == nil {
		text = u.Prompt
	}
	var tokens *EmbeddingTokens
	if text != nil && image != nil && u.Prompt != nil && u.Total != nil &&
		*text >= 0 && *text <= maxEmbeddingTokens && *image >= 0 && *image <= maxEmbeddingTokens &&
		(hasText || *text == 0) && (hasImage || *image == 0) &&
		*text+*image <= maxEmbeddingTokens && *text+*image == *u.Prompt && *u.Prompt == *u.Total {
		tokens = &EmbeddingTokens{Text: *text, Image: *image}
	}
	var data struct {
		Object    string          `json:"object"`
		Embedding json.RawMessage `json:"embedding"`
	}
	var values []*float32
	if json.Unmarshal(upstream.Data, &data) != nil || data.Object != "embedding" ||
		json.Unmarshal(data.Embedding, &values) != nil || len(values) != r.dimensions {
		return EmbeddingResult{}, tokens, invalid
	}
	var vector any = data.Embedding
	for _, value := range values {
		if value == nil {
			return EmbeddingResult{}, tokens, invalid
		}
	}
	if r.encoding == "base64" {
		encoded := make([]byte, 4*len(values))
		for i, value := range values {
			binary.LittleEndian.PutUint32(encoded[4*i:], math.Float32bits(*value))
		}
		vector = base64.StdEncoding.EncodeToString(encoded)
	}
	result := EmbeddingResult{ID: upstream.ID, Created: upstream.Created, Vector: embeddingVector{Object: "embedding", Embedding: vector}}
	if !r.joint {
		result.Vector.Index = &index
	}
	return result, tokens, nil
}

func (r EmbeddingRequest) Response(model string, results []EmbeddingResult, tokens EmbeddingTokens) ([]byte, error) {
	var data any
	if r.joint {
		data = results[0].Vector
	} else {
		vectors := make([]embeddingVector, len(results))
		for i, result := range results {
			vectors[i] = result.Vector
		}
		data = vectors
	}
	response := map[string]any{
		"object": "list", "model": model, "data": data,
		"usage": map[string]any{"prompt_tokens": tokens.Total(), "total_tokens": tokens.Total(), "prompt_tokens_details": tokens},
	}
	if r.joint {
		response["id"], response["created"] = results[0].ID, results[0].Created
	}
	return json.Marshal(response)
}
