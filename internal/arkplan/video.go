package arkplan

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/usage"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

const VideoPath = "/contents/generations/tasks"
const VideoOperation = "video-generation"

var videoID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
var videoModelVersion = regexp.MustCompile(`^[0-9]{6}$`)

func ValidVideoID(id string) bool { return videoID.MatchString(id) }

var videoModels = map[string]int64{
	"doubao-seedance-2.0":       15,
	"doubao-seedance-2.0-fast":  15,
	"doubao-seedance-2.0-mini":  15,
	"doubao-seedance-2.5":       30,
	"doubao-seedance-2.5-flash": 30,
}

func SupportsVideoModel(model string) bool { return videoModels[model] != 0 }

func MatchesVideoModel(configured, reported string) bool {
	if configured == reported {
		return true
	}
	for _, name := range []string{configured, strings.ReplaceAll(configured, ".", "-")} {
		if version, ok := strings.CutPrefix(reported, name+"-"); ok && videoModelVersion.MatchString(version) {
			return true
		}
	}
	return false
}

type VideoRequest struct {
	Model      string                     `json:"model"`
	Content    []videoContent             `json:"content"`
	Resolution string                     `json:"resolution,omitempty"`
	Duration   int64                      `json:"duration,omitempty"`
	Options    map[string]json.RawMessage `json:"-"`
}

type videoContent struct {
	Type  string      `json:"type"`
	Text  string      `json:"text,omitempty"`
	Role  string      `json:"role,omitempty"`
	Image *videoMedia `json:"image_url,omitempty"`
	Video *videoMedia `json:"video_url,omitempty"`
	Audio *videoMedia `json:"audio_url,omitempty"`
}

type videoMedia struct {
	URL string `json:"url"`
}

func DecodeVideoRequest(raw []byte) (VideoRequest, string, error) {
	var input VideoRequest
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || json.Unmarshal(raw, &input) != nil ||
		input.Model == "" || strings.TrimSpace(input.Model) != input.Model || len(input.Content) == 0 {
		return input, "", errors.New("provide a model and non-empty video content")
	}
	for name := range fields {
		switch name {
		case "model", "content", "resolution", "duration", "ratio", "seed", "generate_audio", "watermark",
			"return_last_frame", "execution_expires_after", "output_format", "priority", "omni_reference_task_type":
		default:
			return input, "", errors.New("video request contains an unsupported field")
		}
	}
	content := json.NewDecoder(bytes.NewReader(fields["content"]))
	content.DisallowUnknownFields()
	if err := content.Decode(&input.Content); err != nil {
		return input, "", errors.New("video content contains an unsupported field")
	}
	for _, item := range input.Content {
		valid := false
		switch item.Type {
		case "text":
			valid = strings.TrimSpace(item.Text) != "" && item.Image == nil && item.Video == nil && item.Audio == nil
		case "image_url":
			valid = item.Image.valid() && item.Video == nil && item.Audio == nil
		case "video_url":
			valid = item.Video.valid() && item.Image == nil && item.Audio == nil
		case "audio_url":
			valid = item.Audio.valid() && item.Image == nil && item.Video == nil
		}
		if !valid {
			return input, "", errors.New("video content must contain text or a supported media URL")
		}
	}
	if input.Resolution == "" {
		input.Resolution = "720p"
	}
	input.Resolution = strings.ToLower(input.Resolution)
	input.Options = fields
	// Canonicalize object key order without losing precision in numeric parameters.
	var canonical any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&canonical); err != nil {
		return input, "", err
	}
	encoded, err := json.Marshal(canonical)
	if err != nil {
		return input, "", err
	}
	return input, VideoDigest(string(encoded)), nil
}

func (m *videoMedia) valid() bool {
	if m == nil {
		return false
	}
	u, err := url.Parse(m.URL)
	return err == nil && u.User == nil && ((u.Scheme == "https" || u.Scheme == "http") && u.Host != "" ||
		u.Scheme == "data" && strings.HasPrefix(m.URL, "data:"))
}

func (r VideoRequest) HasVideo() bool {
	for _, item := range r.Content {
		if item.Type == "video_url" {
			return true
		}
	}
	return false
}

func (r VideoRequest) Prepare(model, safetyID string) ([]byte, error) {
	maxDuration, ok := videoModels[model]
	if !ok || r.Duration < -1 || r.Duration > maxDuration || r.Duration > 0 && r.Duration < 4 {
		return nil, errors.New("video model or duration is unsupported")
	}
	r.Options["model"], _ = json.Marshal(model)
	r.Options["resolution"], _ = json.Marshal(r.Resolution)
	r.Options["safety_identifier"], _ = json.Marshal(safetyID)
	return json.Marshal(r.Options)
}

func VideoDigest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

type VideoRates struct {
	Version string                `json:"version"`
	Source  string                `json:"source"`
	Prices  map[string]VideoPrice `json:"prices"`
}

type VideoPrice struct {
	WithVideo    int64 `json:"with_video"`
	WithoutVideo int64 `json:"without_video"`
}

func (r VideoRates) Freeze(model string, inputVideo bool) quotameter.Rates {
	rates := quotameter.Rates{Version: r.Version, Source: r.Source, Provider: Protocol, ToolRates: map[string]string{}}
	for key, price := range r.Prices {
		resolution, ok := strings.CutPrefix(key, model+":")
		if !ok {
			continue
		}
		coefficient := price.WithoutVideo
		if inputVideo {
			coefficient = price.WithVideo
		}
		if amount, ok := videoAFP(1, coefficient); ok && amount > 0 {
			rates.ToolRates["video_token:"+resolution] = amount.String()
		}
	}
	return rates
}

func videoAFP(tokens, coefficient int64) (quotameter.Amount, bool) {
	if coefficient <= 0 || coefficient > math.MaxInt64/(quotameter.Scale/10000) {
		return 0, false
	}
	perToken := coefficient * (quotameter.Scale / 10000)
	if tokens < 0 || tokens > math.MaxInt64/perToken {
		return 0, false
	}
	return quotameter.Amount(tokens * perToken), true
}

func VideoCharge(rates quotameter.Rates, resolution string, tokens int64) (quotameter.Amount, bool) {
	price, err := quotameter.ParseAmount(rates.ToolRates["video_token:"+strings.ToLower(resolution)])
	if err != nil || price <= 0 || tokens < 0 || tokens > math.MaxInt64/int64(price) {
		return 0, false
	}
	return quotameter.Amount(tokens * int64(price)), true
}

func (r VideoRequest) Reserve(model string, rates quotameter.Rates) (quotameter.Amount, bool) {
	// Allow for all documented aspect ratios and use the model's maximum input
	// video duration when the upstream must inspect the supplied media.
	pixels := map[string]int64{"480p": 600_000, "720p": 1_300_000, "1080p": 2_800_000, "4k": 12_000_000}
	duration := r.Duration
	if duration <= 0 {
		duration = videoModels[model]
	}
	if r.HasVideo() {
		duration += videoModels[model]
	}
	return VideoCharge(rates, r.Resolution, (duration*pixels[r.Resolution]*30+1023)/1024)
}

type VideoTask struct {
	ID            string
	UpstreamID    string
	Provider      string
	Account       string
	Credential    string
	Origin        string
	Client        string
	Identity      usage.RequestIdentity
	KeyDigest     string
	RequestHash   string
	SafetyID      string
	Model         string
	UpstreamModel string
	InputVideo    bool
	State         string
	Settled       bool
	Rejection     int
	Result        VideoResult
	Billing       quotameter.AttemptSnapshot
}

type videoAdmissionKey struct{}

func WithVideoAdmission(ctx context.Context, task VideoTask) context.Context {
	return context.WithValue(ctx, videoAdmissionKey{}, task)
}

func VideoAdmission(ctx context.Context) (VideoTask, bool) {
	task, ok := ctx.Value(videoAdmissionKey{}).(VideoTask)
	return task, ok
}

type VideoResult struct {
	ID         string `json:"id,omitempty"`
	Model      string `json:"model,omitempty"`
	SafetyID   string `json:"safety_identifier,omitempty"`
	Status     string `json:"status"`
	Settlement string `json:"settlement_status,omitempty"`
	CreatedAt  int64  `json:"created_at,omitempty"`
	UpdatedAt  int64  `json:"updated_at,omitempty"`
	Resolution string `json:"resolution,omitempty"`
	Duration   int64  `json:"duration,omitempty"`
	Content    struct {
		VideoURL     string `json:"video_url,omitempty"`
		LastFrameURL string `json:"last_frame_url,omitempty"`
	} `json:"content,omitzero"`
	Usage *struct {
		Completion *int64 `json:"completion_tokens"`
		Total      *int64 `json:"total_tokens"`
	} `json:"usage,omitempty"`
}

func (r VideoResult) ValidStatus() bool {
	return r.Status == "queued" || r.Status == "running" || r.Terminal()
}

func (r VideoResult) Terminal() bool {
	switch r.Status {
	case "succeeded", "failed", "cancelled", "expired":
		return true
	}
	return false
}

func (r VideoResult) BillingTokens() (int64, bool) {
	if !r.Terminal() {
		return 0, false
	}
	if r.Status != "succeeded" {
		if r.Usage != nil && (r.Usage.Completion != nil && *r.Usage.Completion != 0 || r.Usage.Total != nil && *r.Usage.Total != 0) {
			return 0, false
		}
		return 0, true
	}
	if r.Usage == nil || r.Usage.Completion == nil || *r.Usage.Completion < 0 ||
		r.Usage.Total != nil && *r.Usage.Total != *r.Usage.Completion {
		return 0, false
	}
	return *r.Usage.Completion, true
}

func (t VideoTask) View() VideoResult {
	result := t.Result
	result.ID, result.Model, result.Status, result.SafetyID = t.ID, t.Model, t.State, ""
	result.CreatedAt = t.Billing.AdmittedAt.Unix()
	result.Settlement = t.Billing.State
	return result
}

var ErrVideoNotFound = errors.New("Ark video task not found")
var ErrVideoConflict = errors.New("Ark video task conflicts with an existing operation")

type VideoLedger interface {
	ReserveVideo(context.Context, VideoTask, Reservation) (bool, error)
	VideoByKey(context.Context, string, string, string) (VideoTask, error)
	VideoByID(context.Context, string) (VideoTask, error)
	ListVideos(context.Context, string, string, string, string, int) ([]VideoTask, error)
	BindVideo(context.Context, string, string) (VideoTask, error)
	RejectVideo(context.Context, string, int) error
	ObserveVideo(context.Context, string, VideoResult, time.Time, bool) (VideoTask, error)
	DeleteVideo(context.Context, string) (VideoTask, error)
	VideosToPoll(context.Context, time.Time, int) ([]VideoTask, error)
}

type VideoCallResult struct {
	Status int
	Body   []byte
}

func CallVideo(ctx context.Context, client *http.Client, baseURL, key, method, suffix string, body []byte) (VideoCallResult, error) {
	request, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(baseURL, "/")+VideoPath+suffix, bytes.NewReader(body))
	if err != nil {
		return VideoCallResult{}, err
	}
	request.GetBody = nil
	request.Header.Set("Authorization", "Bearer "+key)
	request.Header.Set("Content-Type", "application/json")
	copyClient := *client
	copyClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := copyClient.Do(request)
	if err != nil {
		return VideoCallResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	result := VideoCallResult{Status: resp.StatusCode}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return result, nil
	}
	const maxResponse = 1 << 20
	result.Body, err = io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if len(result.Body) > maxResponse {
		return result, errors.New("Ark video response is too large")
	}
	return result, err
}

func ParseVideoResult(body []byte, upstreamID string) (VideoResult, error) {
	var result VideoResult
	if json.Unmarshal(body, &result) != nil || result.ID != upstreamID || !result.ValidStatus() {
		return VideoResult{}, errors.New("Ark returned invalid video task data")
	}
	return result, nil
}
