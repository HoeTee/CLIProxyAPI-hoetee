package handlers

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/interfaces"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
)

// NativeChatResponseHeader is an internal marker, never forwarded to clients.
const NativeChatResponseHeader = "X-Cpa-Internal-Native-Chat"

// NativeChatModel reports an explicitly registered managed native Chat model.
func NativeChatModel(model string) bool {
	for _, provider := range registry.GetGlobalRegistry().GetModelProviders(model) {
		provider = strings.TrimPrefix(provider, "openai-compatible-")
		if provider == "glm-coding-plan" || provider == "deepseek" {
			return true
		}
	}
	return false
}

func validateNativeChatRoute(providers []string, original, normalized, entry, response string) *interfaces.ErrorMessage {
	native := false
	for _, p := range providers {
		p = strings.TrimPrefix(p, "openai-compatible-")
		native = native || p == "glm-coding-plan" || p == "deepseek"
	}
	if !native {
		return nil
	}
	if len(providers) != 1 || original != normalized || entry != "openai" || response != "openai" || strings.Contains(original, "/") {
		return &interfaces.ErrorMessage{StatusCode: http.StatusBadRequest, Error: fmt.Errorf("managed native Chat requires one explicit provider and a canonical upstream model ID")}
	}
	return nil
}
