package arkplan

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

const (
	SpeechModel      = "doubao-seed-tts-2.0"
	ASRModel         = "doubao-seed-asr-2.0"
	DefaultSpeaker   = "zh_female_vv_uranus_bigtts"
	MaxASRDurationMS = 60_000
	ASRSampleRate    = 16_000
	ASRBytesPerMS    = ASRSampleRate * 2 / 1000
	MaxASRWAVBytes   = MaxASRDurationMS*ASRBytesPerMS + 64<<10
	ASRFrameBytes    = 200 * ASRBytesPerMS
)

func SupportsAudioModel(model, operation string) bool {
	switch operation {
	case "speech":
		return model == SpeechModel
	case "transcription", "realtime-audio":
		return model == ASRModel
	}
	return false
}

// AudioRate uses the quantity and divisor defined in the official AFP table.
type AudioRate struct {
	Coefficient quotameter.Amount `json:"coefficient"`
	Version     string            `json:"version"`
	Source      string            `json:"source"`
	ValidFrom   time.Time         `json:"valid_from"`
	ValidUntil  time.Time         `json:"valid_until"`
}

func AudioMeasure(model string) (unit string, divisor int64) {
	switch model {
	case SpeechModel:
		return "text_words", 10_000
	case ASRModel:
		return "audio_duration_ms", 3_600_000
	}
	return "", 0
}

func (r AudioRate) Charge(model string, quantity int64) (quotameter.Amount, bool) {
	_, divisor := AudioMeasure(model)
	if divisor == 0 || quantity < 0 || r.Coefficient <= 0 {
		return 0, false
	}
	amount := new(big.Int).Mul(big.NewInt(int64(r.Coefficient)), big.NewInt(quantity))
	// Round up only at the fixed-point AFP ledger's precision (one nano-AFP).
	amount.Add(amount, big.NewInt(divisor-1))
	amount.Quo(amount, big.NewInt(divisor))
	return quotameter.Amount(amount.Int64()), amount.IsInt64()
}

// AudioFailure says whether the provider may have received billable audio or text.
type AudioFailure struct {
	Code    string
	Status  int
	Pending bool
}

func (e *AudioFailure) Error() string {
	switch e.Code {
	case "authentication_error":
		return "Ark rejected the Agent Plan voice credential"
	case "quota_error":
		return "Ark rejected the voice request due to quota or rate limits"
	case "invalid_response":
		return "Ark did not return a complete voice result with billing usage"
	case "network_error":
		return "The Ark voice connection ended before completion"
	case "invalid_audio":
		return "The realtime session received invalid or excessive PCM data"
	default:
		return "Ark rejected the voice request"
	}
}

func audioHTTPFailure(status int, pending bool) *AudioFailure {
	code := "upstream_error"
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		code = "authentication_error"
	case http.StatusTooManyRequests:
		code = "quota_error"
	}
	return &AudioFailure{Code: code, Status: status, Pending: pending}
}

func audioURL(base, path string, websocket bool) string {
	u := url.URL{Scheme: "https", Host: "openspeech.bytedance.com", Path: "/api/v3/plan/" + path}
	// The config's loopback exception also hosts the transport fixtures.
	if baseURL, err := url.Parse(base); err == nil && baseURL.Scheme == "http" && net.ParseIP(baseURL.Hostname()).IsLoopback() {
		u.Scheme, u.Host = "http", baseURL.Host
	}
	if websocket {
		u.Scheme = "ws" + u.Scheme[4:]
	}
	return u.String()
}

// WAVDurationMS validates the upload and provides a preflight reservation bound.
// Settlement uses the upstream duration, independently of the number of bytes.
func WAVDurationMS(wav []byte) (int64, error) {
	pcm, err := wavPCM(wav)
	return int64((len(pcm) + ASRBytesPerMS - 1) / ASRBytesPerMS), err
}

func wavPCM(wav []byte) ([]byte, error) {
	invalid := errors.New("file must be a PCM16, 16 kHz mono WAV of at most 60 seconds")
	if len(wav) < 44 || len(wav) > MaxASRWAVBytes || string(wav[:4]) != "RIFF" ||
		string(wav[8:12]) != "WAVE" || int64(binary.LittleEndian.Uint32(wav[4:]))+8 != int64(len(wav)) {
		return nil, invalid
	}
	var format bool
	var pcm []byte
	for chunks := wav[12:]; len(chunks) > 0; {
		if len(chunks) < 8 {
			return nil, invalid
		}
		size := uint64(binary.LittleEndian.Uint32(chunks[4:]))
		padded := size + size%2
		if padded > uint64(len(chunks)-8) {
			return nil, invalid
		}
		body := chunks[8 : 8+size]
		switch string(chunks[:4]) {
		case "fmt ":
			if format || size < 16 || !bytes.Equal(body[:16], wavHeader(0, ASRSampleRate)[20:36]) {
				return nil, invalid
			}
			format = true
		case "data":
			if !format || pcm != nil || size == 0 || size%2 != 0 {
				return nil, invalid
			}
			pcm = body
		}
		chunks = chunks[8+padded:]
	}
	if len(pcm) == 0 || len(pcm) > MaxASRDurationMS*ASRBytesPerMS {
		return nil, invalid
	}
	return pcm, nil
}

func wavHeader(size, sampleRate int) []byte {
	header := append(make([]byte, 0, 44), "RIFF"...)
	header = binary.LittleEndian.AppendUint32(header, uint32(size+36))
	header = append(header, "WAVEfmt "...)
	header = binary.LittleEndian.AppendUint32(header, 16)
	header = binary.LittleEndian.AppendUint16(header, 1)
	header = binary.LittleEndian.AppendUint16(header, 1)
	header = binary.LittleEndian.AppendUint32(header, uint32(sampleRate))
	header = binary.LittleEndian.AppendUint32(header, uint32(sampleRate*2))
	header = binary.LittleEndian.AppendUint16(header, 2)
	header = binary.LittleEndian.AppendUint16(header, 16)
	header = append(header, "data"...)
	return binary.LittleEndian.AppendUint32(header, uint32(size))
}

type audioInputKey struct{}

// AudioInput keeps sound bytes and websocket callbacks out of the JSON executor payload.
type AudioInput struct {
	WAV           []byte
	MaxDurationMS int64
	Start         func(context.Context) (next ASRNext, partial func(string) error, err error)
}

func WithAudioInput(ctx context.Context, input AudioInput) context.Context {
	return context.WithValue(ctx, audioInputKey{}, input)
}

func AudioInputFromContext(ctx context.Context) AudioInput {
	input, _ := ctx.Value(audioInputKey{}).(AudioInput)
	return input
}
