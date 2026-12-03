package helps

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gorilla/websocket"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/proxyutil"
	"golang.org/x/net/proxy"
)

func ArkAudioDialer(ctx context.Context, cfg *config.Config, auth *cliproxyauth.Auth) (*websocket.Dialer, error) {
	dialer := &websocket.Dialer{Proxy: http.ProxyFromEnvironment, HandshakeTimeout: 15 * time.Second}
	networkDialer, mode, err := proxyutil.BuildDialer(effectiveProxyURL(ctx, cfg, auth))
	if err != nil {
		return nil, errors.New("invalid Ark audio proxy configuration")
	}
	if mode != proxyutil.ModeInherit {
		contextDialer, ok := networkDialer.(proxy.ContextDialer)
		if !ok {
			return nil, errors.New("Ark audio proxy does not support cancellation")
		}
		dialer.Proxy, dialer.NetDialContext = nil, contextDialer.DialContext
	}
	return dialer, nil
}
