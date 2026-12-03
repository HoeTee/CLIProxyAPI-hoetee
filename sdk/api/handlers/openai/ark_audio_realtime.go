package openai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
)

type arkRealtimeFrame struct {
	samples []byte
	final   bool
	err     error
}

var arkRealtimeUpgrade = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		if origin == "" {
			return true
		}
		u, err := url.Parse(origin)
		return err == nil && strings.EqualFold(u.Host, r.Host) && (u.Scheme == "https" || u.Scheme == "http")
	},
}

func (h *OpenAIAPIHandler) ArkRealtimeAudio(c *gin.Context) {
	if !h.arkAudioAvailable(c) {
		return
	}
	model := strings.TrimSpace(c.Query("model"))
	maxDuration, err := strconv.ParseInt(c.Query("max_duration_ms"), 10, 64)
	if !websocket.IsWebSocketUpgrade(c.Request) || model == "" || err != nil || maxDuration < 1 || maxDuration > arkplan.MaxASRDurationMS {
		h.arkAudioError(c, http.StatusBadRequest, "ark_audio_request_invalid", "Use a WebSocket upgrade with model and max_duration_ms between 1 and 60000")
		return
	}
	if !arkRealtimeUpgrade.CheckOrigin(c.Request) {
		h.arkAudioError(c, http.StatusForbidden, "ark_audio_origin_forbidden", "Cross-origin Ark realtime WebSocket is forbidden")
		return
	}

	ctx, finish := h.GetContextWithCancel(h, c, c.Request.Context())
	defer finish()
	ctx, disconnect := context.WithCancel(ctx)
	defer disconnect()
	var socket *websocket.Conn
	var readDone chan struct{}
	var stopClose func() bool
	defer func() {
		if socket != nil {
			if stopClose != nil {
				stopClose()
			}
			_ = socket.Close()
			if readDone != nil {
				<-readDone
			}
		}
	}()

	input := arkplan.AudioInput{MaxDurationMS: maxDuration, Start: func(upstreamCtx context.Context) (arkplan.ASRNext, func(string) error, error) {
		var errUpgrade error
		socket, errUpgrade = arkRealtimeUpgrade.Upgrade(c.Writer, c.Request, nil)
		if errUpgrade != nil {
			return nil, nil, errUpgrade
		}
		stopClose = context.AfterFunc(ctx, func() { _ = socket.Close() })
		socket.SetReadLimit(arkplan.ASRFrameBytes)
		if err := socket.WriteJSON(gin.H{"type": "session.ready", "sample_rate": arkplan.ASRSampleRate}); err != nil {
			return nil, nil, err
		}
		frames := make(chan arkRealtimeFrame, 1)
		readDone = make(chan struct{})
		go readArkRealtimeInput(upstreamCtx, socket, frames, readDone, disconnect, maxDuration*arkplan.ASRBytesPerMS)
		next := func(ctx context.Context) ([]byte, bool, error) {
			select {
			case frame := <-frames:
				return frame.samples, frame.final, frame.err
			case <-ctx.Done():
				return nil, false, ctx.Err()
			}
		}
		return next, func(text string) error {
			return socket.WriteJSON(gin.H{"type": "transcript.partial", "text": text})
		}, nil
	}}
	ctx = arkplan.WithAudioInput(ctx, input)
	payload, _ := json.Marshal(map[string]string{"model": model})
	data, _, errMsg := h.ExecuteWithAuthManager(ctx, string(config.OperationRealtimeAudio), model, payload, "")
	if socket == nil {
		if errMsg != nil && !c.Writer.Written() {
			h.WriteErrorResponse(c, errMsg)
		}
		return
	}
	if ctx.Err() != nil {
		return
	}
	closeCode := websocket.CloseNormalClosure
	var result arkplan.ASRResult
	if errMsg != nil || json.Unmarshal(data, &result) != nil {
		closeCode = websocket.CloseInternalServerErr
		message := "Ark realtime transcription did not complete"
		if errMsg != nil && errMsg.Error != nil {
			message = errMsg.Error.Error()
		}
		_ = socket.WriteJSON(gin.H{"type": "error", "error": gin.H{"message": message}})
	} else {
		_ = socket.WriteJSON(gin.H{"type": "transcript.done", "text": result.Text, "duration_ms": result.DurationMS})
	}
	_ = socket.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(closeCode, ""), time.Time{})
}

func readArkRealtimeInput(ctx context.Context, socket *websocket.Conn, frames chan<- arkRealtimeFrame, done chan<- struct{}, disconnect context.CancelFunc, byteLimit int64) {
	defer close(done)
	var received int64
	var finished bool
	var pending []byte
	for {
		kind, data, err := socket.ReadMessage()
		if err != nil {
			disconnect()
			return
		}
		if finished {
			continue
		}
		var command struct {
			Type string `json:"type"`
		}
		frame := arkRealtimeFrame{}
		switch {
		case kind == websocket.BinaryMessage && len(data) != 0 && len(data)%2 == 0 && int64(len(data)) <= byteLimit-received:
			received += int64(len(data))
			// Keep one frame so the end flag travels with the last non-empty audio packet.
			frame.samples, pending = pending, data
			if frame.samples == nil {
				continue
			}
		case kind == websocket.TextMessage && len(data) <= 64 && json.Unmarshal(data, &command) == nil && command.Type == "finish" && received > 0:
			finished, frame.final = true, true
			frame.samples = pending
		default:
			frame.err = &arkplan.AudioFailure{Code: "invalid_audio", Status: http.StatusBadRequest}
			finished = true
		}
		select {
		case frames <- frame:
		case <-ctx.Done():
			return
		}
	}
}
