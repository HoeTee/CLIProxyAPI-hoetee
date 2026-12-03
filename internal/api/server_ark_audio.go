package api

import (
	"context"
	"net/http"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/api/handlers/openai"
)

func registerArkAudioRoutes(v1 *gin.RouterGroup, handlers *openai.OpenAIAPIHandler, sessions *arkAudioSessions) {
	v1.POST("/audio/speech", handlers.ArkSpeech)
	v1.POST("/audio/transcriptions", handlers.ArkTranscriptions)
	v1.GET("/audio/realtime", sessions.wrap(handlers.ArkRealtimeAudio))
}

// A hijacked WebSocket outlives http.Server.Shutdown. Drain voice sessions before closing SQLite.
type arkAudioSessions struct {
	sync.Mutex
	active   int
	stopping bool
	ctx      context.Context
	cancel   context.CancelFunc
	done     chan struct{}
}

func newArkAudioSessions() *arkAudioSessions {
	ctx, cancel := context.WithCancel(context.Background())
	return &arkAudioSessions{ctx: ctx, cancel: cancel, done: make(chan struct{})}
}

func (s *arkAudioSessions) wrap(handler gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		s.Lock()
		if s.stopping {
			s.Unlock()
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{
				"type": "server_error", "code": "ark_audio_unavailable", "message": "Ark voice is shutting down",
			}})
			return
		}
		s.active++
		s.Unlock()
		defer func() {
			s.Lock()
			s.active--
			if s.stopping && s.active == 0 {
				close(s.done)
			}
			s.Unlock()
		}()
		ctx, cancel := context.WithCancel(c.Request.Context())
		defer cancel()
		stop := context.AfterFunc(s.ctx, cancel)
		defer stop()
		c.Request = c.Request.WithContext(ctx)
		handler(c)
	}
}

func (s *arkAudioSessions) close(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.Lock()
	if !s.stopping {
		s.stopping = true
		s.cancel()
		if s.active == 0 {
			close(s.done)
		}
	}
	s.Unlock()
	select {
	case <-s.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
