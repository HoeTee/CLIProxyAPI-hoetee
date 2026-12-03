package arkplan

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
)

const MaxSpeechRequestBytes = 32 << 10

var speakerID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

type SpeechInput struct {
	Model        string   `json:"model"`
	Input        string   `json:"input"`
	Voice        string   `json:"voice"`
	Format       string   `json:"response_format"`
	Speed        *float64 `json:"speed"`
	StreamFormat string   `json:"stream_format"`
	Instructions string   `json:"instructions"`
}

func (s *SpeechInput) Validate() error {
	if s.Model == "" || strings.TrimSpace(s.Input) == "" || utf8.RuneCountInString(s.Input) > 1024 || !speakerID.MatchString(s.Voice) {
		return errors.New("provide a model, input of 1 to 1024 characters, and an Ark speaker ID as voice")
	}
	if s.Instructions != "" || (s.StreamFormat != "" && s.StreamFormat != "audio") {
		return errors.New("Ark speech supports binary audio without instructions")
	}
	if s.Format == "" {
		s.Format = "mp3"
	}
	if SpeechContentType(s.Format) == "" {
		return errors.New("Ark speech supports mp3, wav, pcm, and opus response formats")
	}
	if s.Speed != nil && (*s.Speed < 0.5 || *s.Speed > 2) {
		return errors.New("Ark speech speed must be between 0.5 and 2")
	}
	return nil
}

func SpeechContentType(format string) string {
	switch format {
	case "mp3":
		return "audio/mpeg"
	case "wav":
		return "audio/wav"
	case "pcm":
		return "application/octet-stream"
	case "opus":
		return "audio/ogg"
	}
	return ""
}

func (s SpeechInput) ReservationCharacters() int64 {
	// The upper bound allows double-width characters. Archive the provider's count only.
	return 2 * int64(utf8.RuneCountInString(s.Input))
}

func Synthesize(ctx context.Context, client *http.Client, base, key string, input SpeechInput) ([]byte, int64, error) {
	format, rate := input.Format, 24_000
	switch format {
	case "wav":
		format = "pcm"
	case "opus":
		format, rate = "ogg_opus", 48_000
	}
	audio := map[string]any{"format": format, "sample_rate": rate}
	if input.Speed != nil {
		audio["speech_rate"] = int(math.Round((*input.Speed - 1) * 100))
	}
	body, err := json.Marshal(map[string]any{"req_params": map[string]any{
		"text": input.Input, "speaker": input.Voice, "audio_params": audio,
	}})
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, audioURL(base, "tts/unidirectional", false), bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Api-Key", key)
	req.Header.Set("X-Api-Resource-Id", "seed-tts-2.0")
	req.Header.Set("X-Api-Request-Id", uuid.NewString())
	req.Header.Set("X-Control-Require-Usage-Tokens-Return", "text_words")
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, &AudioFailure{Code: "network_error", Pending: true}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, 0, audioHTTPFailure(resp.StatusCode, resp.StatusCode >= 500)
	}
	data, count, err := readSpeech(resp.Body, format)
	if err != nil {
		return nil, 0, err
	}
	if input.Format == "wav" {
		data = append(wavHeader(len(data), rate), data...)
	}
	return data, count, nil
}

func readSpeech(r io.Reader, format string) ([]byte, int64, error) {
	const maxAudioOutput = 16 << 20
	scanner := bufio.NewScanner(io.LimitReader(r, 2*maxAudioOutput))
	scanner.Buffer(make([]byte, 4096), 2<<20)
	invalid := &AudioFailure{Code: "invalid_response", Pending: true}
	var data []byte
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var packet struct {
			Code  *int   `json:"code"`
			Data  []byte `json:"data"`
			Usage struct {
				Characters *int64 `json:"text_words"`
			} `json:"usage"`
		}
		if json.Unmarshal(line, &packet) != nil || packet.Code == nil {
			return nil, 0, invalid
		}
		switch *packet.Code {
		case 0:
			if len(data)+len(packet.Data) > maxAudioOutput {
				return nil, 0, invalid
			}
			data = append(data, packet.Data...)
		case 20000000:
			if packet.Usage.Characters == nil || *packet.Usage.Characters < 0 || !validSpeechAudio(data, format) {
				return nil, 0, invalid
			}
			return data, *packet.Usage.Characters, nil
		default:
			return nil, 0, &AudioFailure{Code: "upstream_error", Pending: len(data) > 0}
		}
	}
	return nil, 0, invalid
}

func validSpeechAudio(data []byte, format string) bool {
	switch format {
	case "mp3":
		return bytes.HasPrefix(data, []byte("ID3")) || (len(data) >= 4 && data[0] == 0xff && data[1]&0xe0 == 0xe0)
	case "ogg_opus":
		return bytes.HasPrefix(data, []byte("OggS"))
	case "pcm":
		return len(data) > 0 && len(data)%2 == 0
	}
	return false
}
