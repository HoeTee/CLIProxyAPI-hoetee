package arkplan

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

// ASRNext yields one audio frame and a final-frame flag. It returns promptly on cancellation.
type ASRNext func(context.Context) (frame []byte, final bool, err error)

type ASRResult struct {
	Text       string `json:"text"`
	DurationMS int64  `json:"duration_ms"`
}

func RealtimeProbeInput(wav []byte) (AudioInput, error) {
	pcm, err := wavPCM(wav)
	if err != nil {
		return AudioInput{}, err
	}
	return AudioInput{Start: func(context.Context) (ASRNext, func(string) error, error) {
		return fileASRFrames(pcm), nil, nil
	}}, nil
}

func Transcribe(ctx context.Context, dialer *websocket.Dialer, base, key string, input AudioInput) (ASRResult, error) {
	protocol, format := "sauc/bigmodel_nostream", "wav"
	if input.Start != nil {
		protocol, format = "sauc/bigmodel_async", "pcm"
	}
	id := uuid.NewString()
	headers := http.Header{
		"X-Api-Key":         {key},
		"X-Api-Resource-Id": {"volc.seedasr.sauc.duration"},
		"X-Api-Request-Id":  {id},
		"X-Api-Connect-Id":  {id},
		"X-Api-Sequence":    {"-1"},
	}
	ws, response, err := dialer.DialContext(ctx, audioURL(base, protocol, true), headers)
	if err != nil {
		if response != nil {
			_ = response.Body.Close()
			return ASRResult{}, audioHTTPFailure(response.StatusCode, false)
		}
		return ASRResult{}, &AudioFailure{Code: "network_error"}
	}
	defer func() { _ = ws.Close() }()
	ws.SetReadLimit(2 << 20)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = ws.Close() })
	defer stop()

	config, err := json.Marshal(map[string]any{
		"user":    map[string]string{"uid": id},
		"audio":   map[string]any{"format": format, "codec": "raw", "rate": ASRSampleRate, "bits": 16, "channel": 1},
		"request": map[string]any{"model_name": "bigmodel", "enable_itn": true, "enable_punc": true},
	})
	if err != nil {
		return ASRResult{}, err
	}
	if err := writeASR(ws, 0x1, 1, false, config); err != nil {
		return ASRResult{}, &AudioFailure{Code: "network_error"}
	}
	ack, err := readASR(ws)
	if err != nil {
		return ASRResult{}, err
	}
	if ack.final {
		return ASRResult{}, &AudioFailure{Code: "invalid_response"}
	}

	var next ASRNext
	var partial func(string) error
	if input.Start != nil {
		next, partial, err = input.Start(ctx)
		if err != nil {
			return ASRResult{}, err
		}
	} else {
		next = fileASRFrames(input.WAV)
	}

	var attempted, sentFinal atomic.Bool
	sent := make(chan error, 1)
	go func() {
		errSend := sendASR(ctx, ws, next, &attempted, &sentFinal)
		sent <- errSend
		if errSend != nil {
			cancel()
		}
	}()
	for {
		packet, errRead := readASR(ws)
		if errRead != nil {
			cancel()
			errSend := <-sent
			var failure *AudioFailure
			if errors.As(errSend, &failure) && failure.Code == "invalid_audio" {
				return ASRResult{}, &AudioFailure{Code: failure.Code, Status: failure.Status, Pending: attempted.Load()}
			}
			if errors.As(errRead, &failure) {
				failure.Pending = attempted.Load()
				return ASRResult{}, failure
			}
			return ASRResult{}, &AudioFailure{Code: "network_error", Pending: attempted.Load()}
		}
		if packet.final {
			if !sentFinal.Load() {
				cancel()
				<-sent
				return ASRResult{}, &AudioFailure{Code: "invalid_response", Pending: attempted.Load()}
			}
			if errSend := <-sent; errSend != nil || packet.text == nil || packet.duration == nil || *packet.duration < 0 {
				return ASRResult{}, &AudioFailure{Code: "invalid_response", Pending: true}
			}
			_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Time{})
			return ASRResult{Text: *packet.text, DurationMS: *packet.duration}, nil
		}
		if partial != nil && packet.text != nil {
			if errEmit := partial(*packet.text); errEmit != nil {
				cancel()
				<-sent
				return ASRResult{}, &AudioFailure{Code: "network_error", Pending: attempted.Load()}
			}
		}
	}
}

func fileASRFrames(data []byte) ASRNext {
	first := true
	return func(ctx context.Context) ([]byte, bool, error) {
		if !first {
			timer := time.NewTimer(200 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-ctx.Done():
				return nil, false, ctx.Err()
			}
		}
		first = false
		size := min(len(data), ASRFrameBytes)
		frame := data[:size]
		data = data[size:]
		return frame, len(data) == 0, nil
	}
}

func sendASR(ctx context.Context, ws *websocket.Conn, next ASRNext, attempted, sentFinal *atomic.Bool) error {
	for seq := int32(2); ; seq++ {
		frame, final, err := next(ctx)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(frame) != 0 {
			attempted.Store(true)
		}
		sentFinal.Store(final)
		if err := writeASR(ws, 0x2, seq, final, frame); err != nil || final {
			return err
		}
	}
}

func writeASR(ws *websocket.Conn, kind byte, sequence int32, final bool, payload []byte) error {
	header := []byte{0x11, kind<<4 | 1, 0x01, 0}
	if kind == 0x1 {
		header[2] |= 0x10
	}
	if final {
		header[1] |= 2
		sequence = -sequence
	}
	var content bytes.Buffer
	zip := gzip.NewWriter(&content)
	if _, err := zip.Write(payload); err != nil {
		return err
	}
	if err := zip.Close(); err != nil {
		return err
	}
	packet := binary.BigEndian.AppendUint32(header, uint32(sequence))
	packet = binary.BigEndian.AppendUint32(packet, uint32(content.Len()))
	return ws.WriteMessage(websocket.BinaryMessage, append(packet, content.Bytes()...))
}

type asrPacket struct {
	final    bool
	text     *string
	duration *int64
}

func readASR(ws *websocket.Conn) (asrPacket, error) {
	kind, data, err := ws.ReadMessage()
	if err != nil {
		return asrPacket{}, &AudioFailure{Code: "network_error"}
	}
	if kind != websocket.BinaryMessage {
		return asrPacket{}, &AudioFailure{Code: "invalid_response"}
	}
	return parseASR(data)
}

func parseASR(message []byte) (asrPacket, error) {
	invalid := &AudioFailure{Code: "invalid_response"}
	if len(message) < 8 || message[0]>>4 != 1 || message[0]&0xf == 0 {
		return asrPacket{}, invalid
	}
	kind, flags, compression := message[1]>>4, message[1]&0xf, message[2]&0xf
	offset := int(message[0]&0xf) * 4
	if flags&1 != 0 {
		offset += 4
	}
	if flags&4 != 0 {
		offset += 4
	}
	if kind == 0xf {
		offset += 4
	}
	if flags&8 != 0 || offset+4 > len(message) || int64(binary.BigEndian.Uint32(message[offset:])) != int64(len(message)-offset-4) {
		return asrPacket{}, invalid
	}
	if kind == 0xf {
		return asrPacket{}, &AudioFailure{Code: "upstream_error"}
	}
	if kind != 0x9 || message[2]>>4 != 1 || compression > 1 {
		return asrPacket{}, invalid
	}
	payload := message[offset+4:]
	if compression == 1 {
		r, err := gzip.NewReader(bytes.NewReader(payload))
		if err != nil {
			return asrPacket{}, invalid
		}
		const maxASRResponse = 2 << 20
		payload, err = io.ReadAll(io.LimitReader(r, maxASRResponse+1))
		_ = r.Close()
		if err != nil || len(payload) > maxASRResponse {
			return asrPacket{}, invalid
		}
	}
	var body struct {
		Code      *int `json:"code"`
		AudioInfo struct {
			Duration *int64 `json:"duration"`
		} `json:"audio_info"`
		Result json.RawMessage `json:"result"`
	}
	if json.Unmarshal(payload, &body) != nil || !bytes.HasPrefix(bytes.TrimSpace(payload), []byte("{")) {
		return asrPacket{}, invalid
	}
	if body.Code != nil && *body.Code != 0 {
		return asrPacket{}, &AudioFailure{Code: "upstream_error"}
	}
	type result struct {
		Text *string `json:"text"`
	}
	var transcript result
	if len(body.Result) != 0 && json.Unmarshal(body.Result, &transcript) != nil {
		var results []result
		if json.Unmarshal(body.Result, &results) != nil || len(results) != 1 {
			return asrPacket{}, invalid
		}
		transcript = results[0]
	}
	return asrPacket{final: flags&2 != 0, text: transcript.Text, duration: body.AudioInfo.Duration}, nil
}
