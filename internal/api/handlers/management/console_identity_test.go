package management

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
)

func TestConsoleBrandingPersistsAndResets(t *testing.T) {
	configFile := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(configFile, []byte("# fixture\nport: 8317\n"), 0600); err != nil {
		t.Fatal(err)
	}
	reload := func() *Handler {
		cfg, err := config.LoadConfig(configFile)
		if err != nil {
			t.Fatal(err)
		}
		return NewHandler(cfg, configFile, nil)
	}
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	branding := config.ConsoleBranding{
		Title: "AI 联合",
		Logo:  "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngData.Bytes()),
	}
	request := func(h *Handler, method string, value config.ConsoleBranding, wantStatus int) config.ConsoleBranding {
		t.Helper()
		router := gin.New()
		router.GET("/console-branding", h.GetConsoleBranding)
		router.PUT("/console-branding", h.PutConsoleBranding)
		body, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, httptest.NewRequest(method, "/console-branding", bytes.NewReader(body)))
		if res.Code != wantStatus {
			t.Fatalf("%s returned %d, want %d: %s", method, res.Code, wantStatus, res.Body)
		}
		var got config.ConsoleBranding
		if err = json.Unmarshal(res.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	handler := reload()
	if got := request(handler, http.MethodPut, branding, http.StatusOK); got != branding {
		t.Fatal("updated branding was not returned")
	}
	handler = reload()
	if got := request(handler, http.MethodGet, config.ConsoleBranding{}, http.StatusOK); got != branding {
		t.Fatal("branding did not survive a config reload")
	}
	invalid := config.ConsoleBranding{Title: "Invalid", Logo: "data:image/svg+xml;base64,PHN2Zy8+"}
	request(handler, http.MethodPut, invalid, http.StatusBadRequest)
	if got := request(reload(), http.MethodGet, config.ConsoleBranding{}, http.StatusOK); got != branding {
		t.Fatal("invalid logo modified saved branding")
	}
	request(handler, http.MethodPut, config.ConsoleBranding{}, http.StatusOK)
	if got := request(reload(), http.MethodGet, config.ConsoleBranding{}, http.StatusOK); got != (config.ConsoleBranding{}) {
		t.Fatal("branding did not reset")
	}
	data, err := os.ReadFile(configFile)
	if err != nil || !strings.Contains(string(data), "# fixture") {
		t.Fatalf("configuration comments were lost: %v", err)
	}
}
