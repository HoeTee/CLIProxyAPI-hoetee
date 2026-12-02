package management

import (
	"bytes"
	"github.com/MoeForge/moego/base64"
	"github.com/MoeForge/moego/json"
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

func TestLoginBrandingSurvivesRestartAndLegacySave(t *testing.T) {
	configFile := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(configFile, []byte("port: 8317\n"), 0600); err != nil {
		t.Fatal(err)
	}
	restart := func() *gin.Engine {
		t.Helper()
		cfg, err := config.LoadConfig(configFile)
		if err != nil {
			t.Fatal(err)
		}
		h := NewHandler(cfg, configFile, nil)
		router := gin.New()
		router.PUT("/legacy", h.PutConsoleBranding)
		router.PUT("/branding", h.PutConsoleBrandingSettings)
		router.GET("/public", h.GetPublicConsoleBranding)
		return router
	}
	request := func(router *gin.Engine, method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		res := httptest.NewRecorder()
		router.ServeHTTP(res, httptest.NewRequest(method, path, strings.NewReader(body)))
		if res.Code != want {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, res.Code, want, res.Body)
		}
		return res
	}
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	logo := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngData.Bytes())
	request(restart(), http.MethodPut, "/branding", `{"title":"Private Sidebar","logo":"`+logo+`","login_title":"Welcome","login_logo":"`+logo+`","login_artwork":["HELLO","","WORLD"]}`, http.StatusOK)
	legacy := request(restart(), http.MethodPut, "/legacy", `{"title":"Changed Sidebar","logo":"`+logo+`"}`, http.StatusOK)
	if strings.Contains(legacy.Body.String(), "login_") {
		t.Fatalf("legacy response exposed new fields: %s", legacy.Body)
	}
	router := restart()
	request(router, http.MethodPut, "/branding", `{"login_logo":"data:image/svg+xml;base64,PHN2Zy8+","login_artwork":["A","B","C"]}`, http.StatusBadRequest)
	request(router, http.MethodPut, "/branding", `{"login_artwork":["A","B","C","D"]}`, http.StatusBadRequest)
	public := request(router, http.MethodGet, "/public", "", http.StatusOK)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(public.Body.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	if len(fields) != 3 || string(fields["login_title"]) != `"Welcome"` ||
		string(fields["login_logo"]) != `"`+logo+`"` || string(fields["login_artwork"]) != `["HELLO","","WORLD"]` {
		t.Fatalf("unexpected public projection: %s", public.Body)
	}
	if public.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("public branding must bypass caches, got %q", public.Header().Get("Cache-Control"))
	}
	request(router, http.MethodPut, "/branding", `{"title":"Inherited Sidebar","logo":"","login_title":"","login_logo":"","login_artwork":["","",""]}`, http.StatusOK)
	public = request(restart(), http.MethodGet, "/public", "", http.StatusOK)
	if err := json.Unmarshal(public.Body.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	if string(fields["login_title"]) != `""` || string(fields["login_logo"]) != `""` ||
		string(fields["login_artwork"]) != `["","",""]` {
		t.Fatalf("cleared login branding returned after restart: %s", public.Body)
	}
}
