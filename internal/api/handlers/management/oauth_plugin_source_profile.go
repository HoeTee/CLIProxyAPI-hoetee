package management

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/watcher/synthesizer"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

var oauthSourceProfileFields = []string{"provider_id", "provider_name", "provider_created_order", "provider_setup_pending", "oauth_provider", "prefix", "excluded_models", "selected_models", "model_aliases", "model-aliases"}

func (h *Handler) patchOAuthPluginSourceProfile(c *gin.Context, name string, target *coreauth.Auth, fields map[string]json.RawMessage, retrySet bool) {
	sourcePath := strings.TrimSpace(authAttribute(target, coreauth.AttributeVirtualSource))
	if sourcePath == "" || name != filepath.Base(sourcePath) || retrySet {
		c.JSON(http.StatusConflict, gin.H{"error": errPluginVirtualAuth.Error()})
		return
	}
	if len(fields) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "no fields to update"})
		return
	}
	for key := range fields {
		if key != "provider_name" && key != "prefix" && key != "excluded_models" && key != "model_aliases" {
			c.JSON(http.StatusConflict, gin.H{"error": "plugin source editing supports provider_name, prefix, excluded_models and model_aliases only"})
			return
		}
	}
	data, err := os.ReadFile(sourcePath)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "unable to read OAuth source file"})
		return
	}
	metadata := map[string]any{}
	if err := json.Unmarshal(data, &metadata); err != nil || metadata == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid OAuth source file"})
		return
	}
	source := target.Clone()
	source.ID, source.FileName, source.Metadata, source.Storage = name, name, metadata, nil
	previous := source.Clone()
	for key, raw := range fields {
		value, err := decodeAuthFileFieldValue(raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid " + key})
			return
		}
		switch key {
		case "provider_name":
			text, ok := value.(string)
			if !ok || strings.TrimSpace(text) == "" {
				c.JSON(http.StatusBadRequest, gin.H{"error": "provider_name must be a nonempty string"})
				return
			}
			value = strings.TrimSpace(text)
		case "prefix":
			if value == nil {
				value = ""
			}
			text, ok := value.(string)
			if !ok {
				c.JSON(http.StatusBadRequest, gin.H{"error": "prefix must be a string"})
				return
			}
			value = strings.TrimSpace(text)
			source.Prefix = value.(string)
		case "model_aliases":
			if err := patchModelAliases(source, raw); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			continue
		case "excluded_models":
			if value != nil {
				var values []string
				if err := json.Unmarshal(raw, &values); err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": "excluded_models must be a list of model names"})
					return
				}
			}
		}
		source.Metadata[key] = value
	}
	coreauth.SetOAuthModelAliasesAttribute(source, coreauth.ExtractModelAliases(source.Metadata))
	synthesizer.ApplyAuthExcludedModelsMeta(source, h.cfg, authFileModelExclusions(source.Metadata), "oauth")
	ctx := c.Request.Context()
	if source.OAuthProviderName() != "" {
		draft := &oauthProviderDraft{Name: source.OAuthProviderName(), AuthID: source.ID, Prefix: source.Prefix, PrefixSet: true, ProfileEdit: true}
		ctx = context.WithValue(ctx, oauthOnboardingDraftKey{}, draft)
		if err := h.prepareOAuthProviderRecord(ctx, source); err != nil {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
	}
	h.mu.Lock()
	errNamespace := h.validateProviderNamespaces(h.cfg, source)
	h.mu.Unlock()
	if errNamespace != nil {
		c.JSON(http.StatusConflict, gin.H{"error": errNamespace.Error()})
		return
	}
	delete(source.Metadata, "provider_setup_pending")
	previousChildren := []*coreauth.Auth{}
	nextChildren := []*coreauth.Auth{}
	for _, child := range h.authManager.List() {
		if !coreauth.IsPluginVirtualAuth(child) || !sameAuthFilePath(authAttribute(child, coreauth.AttributeVirtualSource), sourcePath) {
			continue
		}
		previousChildren = append(previousChildren, child.Clone())
		nextChildren = append(nextChildren, h.pluginChildWithSourceProfile(child, source.Metadata))
	}
	if err := writeOAuthSourceProfile(sourcePath, source.Metadata); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "unable to save OAuth source profile"})
		return
	}
	err = h.publishOAuthPluginChildren(ctx, nextChildren)
	if err != nil {
		restore := previous.OAuthProviderID() != "" && !previous.OAuthProviderSetupPending()
		restoreMetadata := previous.Metadata
		restoreChildren := previousChildren
		if !restore {
			source.Metadata["provider_setup_pending"] = true
			restoreMetadata = source.Metadata
			restoreChildren = make([]*coreauth.Auth, 0, len(previousChildren))
			for _, child := range previousChildren {
				restoreChildren = append(restoreChildren, h.pluginChildWithSourceProfile(child, restoreMetadata))
			}
		}
		if errRestore := writeOAuthSourceProfile(sourcePath, restoreMetadata); errRestore != nil {
			err = errors.Join(err, errRestore)
		}
		if errRestore := h.publishOAuthPluginChildren(context.WithoutCancel(ctx), restoreChildren); errRestore != nil {
			err = errors.Join(err, errRestore)
		}
		c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "provider_setup_required": !restore, "auth_id": name})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok", "auth_id": name, "provider_id": source.OAuthProviderID(), "provider_name": source.OAuthProviderName()})
}

func (h *Handler) pluginChildWithSourceProfile(child *coreauth.Auth, metadata map[string]any) *coreauth.Auth {
	next := child.Clone()
	if next.Metadata == nil {
		next.Metadata = map[string]any{}
	}
	for _, key := range oauthSourceProfileFields {
		delete(next.Metadata, key)
		if value, exists := metadata[key]; exists {
			next.Metadata[key] = value
		}
	}
	coreauth.SetOAuthModelAliasesAttribute(next, coreauth.ExtractModelAliases(metadata))
	next.Prefix, _ = metadata["prefix"].(string)
	if next.Attributes == nil {
		next.Attributes = map[string]string{}
	}
	synthesizer.ApplyAuthExcludedModelsMeta(next, h.cfg, authFileModelExclusions(metadata), "oauth")
	return next
}

func (h *Handler) publishOAuthPluginChildren(ctx context.Context, children []*coreauth.Auth) error {
	if h.authManager == nil {
		return errors.New("OAuth credential manager unavailable")
	}
	updatedChildren := make([]*coreauth.Auth, 0, len(children))
	for _, child := range children {
		if child == nil || child.ID == "" {
			return errors.New("OAuth source contains an invalid child credential")
		}
		var updated *coreauth.Auth
		var err error
		if _, exists := h.authManager.GetByID(child.ID); exists {
			updated, err = h.authManager.Update(coreauth.WithSkipPersist(ctx), child)
		} else {
			updated, err = h.authManager.Register(coreauth.WithSkipPersist(ctx), child)
		}
		if err != nil {
			return fmt.Errorf("update OAuth source child: %w", err)
		}
		if updated == nil {
			return errors.New("OAuth source child was not registered")
		}
		updatedChildren = append(updatedChildren, updated)
	}
	// Replace the source as a group so its old children cannot conflict with its new owner.
	for _, child := range updatedChildren {
		registry.GetGlobalRegistry().UnregisterClient(child.ID)
	}
	return h.invokePostAuthPersistHooks(ctx, updatedChildren)
}

func writeOAuthSourceProfile(path string, profile map[string]any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	metadata := map[string]any{}
	if err := json.Unmarshal(raw, &metadata); err != nil {
		return err
	}
	if metadata == nil {
		return errors.New("invalid OAuth source metadata")
	}
	for _, key := range oauthSourceProfileFields {
		delete(metadata, key)
		if value, exists := profile[key]; exists {
			metadata[key] = value
		}
	}
	raw, err = json.Marshal(metadata)
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

// oauthNamespaceAuths collapses virtual project children into their OAuth source identity.
func (h *Handler) oauthNamespaceAuths(replacement *coreauth.Auth) ([]*coreauth.Auth, map[string][]string) {
	auths := []*coreauth.Auth{}
	sourceModels := map[string][]string{}
	sources := map[string]int{}
	replaced := false
	for _, auth := range h.authManager.List() {
		if auth == nil {
			continue
		}
		if !coreauth.IsPluginVirtualAuth(auth) {
			if replacement != nil && auth.ID == replacement.ID {
				auth = replacement
				replaced = true
			}
			auths = append(auths, auth)
			continue
		}
		sourcePath := authAttribute(auth, coreauth.AttributeVirtualSource)
		sourceID := filepath.Base(sourcePath)
		if _, exists := sources[sourcePath]; !exists {
			representative := auth.Clone()
			representative.ID = sourceID
			representative.FileName = sourceID
			if replacement != nil && sameAuthFilePath(authAttribute(replacement, coreauth.AttributeVirtualSource), sourcePath) {
				representative = replacement.Clone()
				representative.ID = sourceID
				representative.FileName = sourceID
				replaced = true
			}
			sources[sourcePath] = len(auths)
			auths = append(auths, representative)
			sourceModels[sourceID] = []string{}
		}
		sourceModels[sourceID] = append(sourceModels[sourceID], registryUpstreamIDs(auth.ID, auth.Prefix)...)
	}
	if replacement != nil && !replaced {
		auths = append(auths, replacement)
	}
	return auths, sourceModels
}
