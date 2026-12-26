package management

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/auth/kimi"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/credentialweight"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	log "github.com/sirupsen/logrus"
	"github.com/tidwall/gjson"
)

var lastRefreshKeys = []string{"last_refresh", "lastRefresh", "last_refreshed_at", "lastRefreshedAt"}

const defaultAuthFilesPageSize = 50

type authFilesPagination struct {
	enabled  bool
	page     int
	pageSize int
}

type diskAuthFileCandidate struct {
	entry os.DirEntry
	info  os.FileInfo
	plan  gin.H
}

func (candidate diskAuthFileCandidate) name() string {
	if candidate.plan != nil {
		return candidate.plan["name"].(string)
	}
	return candidate.entry.Name()
}

var (
	callbackForwardersMu  sync.Mutex
	callbackForwarders    = make(map[int]*callbackForwarder)
	authFileEntryMu       sync.Mutex
	errAuthFileMustBeJSON = errors.New("auth file must be .json")
	errAuthFileNotFound   = errors.New("auth file not found")
	errPluginVirtualAuth  = errors.New("plugin virtual auth cannot be modified directly; edit or delete the source auth file")
	newCodexOAuthService  = func(cfg *config.Config) codexOAuthService { return codex.NewCodexAuth(cfg) }
)

func extractLastRefreshTimestamp(meta map[string]any) (time.Time, bool) {
	if len(meta) == 0 {
		return time.Time{}, false
	}
	for _, key := range lastRefreshKeys {
		if val, ok := meta[key]; ok {
			if ts, ok1 := parseLastRefreshValue(val); ok1 {
				return ts, true
			}
		}
	}
	return time.Time{}, false
}

func parseLastRefreshValue(v any) (time.Time, bool) {
	switch val := v.(type) {
	case string:
		s := strings.TrimSpace(val)
		if s == "" {
			return time.Time{}, false
		}
		layouts := []string{time.RFC3339, time.RFC3339Nano, "2006-01-02 15:04:05", "2006-01-02T15:04:05Z07:00"}
		for _, layout := range layouts {
			if ts, err := time.Parse(layout, s); err == nil {
				return ts.UTC(), true
			}
		}
		if unix, err := strconv.ParseInt(s, 10, 64); err == nil && unix > 0 {
			return time.Unix(unix, 0).UTC(), true
		}
	case float64:
		if val <= 0 {
			return time.Time{}, false
		}
		return time.Unix(int64(val), 0).UTC(), true
	case int64:
		if val <= 0 {
			return time.Time{}, false
		}
		return time.Unix(val, 0).UTC(), true
	case int:
		if val <= 0 {
			return time.Time{}, false
		}
		return time.Unix(int64(val), 0).UTC(), true
	case json.Number:
		if i, err := val.Int64(); err == nil && i > 0 {
			return time.Unix(i, 0).UTC(), true
		}
	}
	return time.Time{}, false
}

func (h *Handler) ListAuthFiles(c *gin.Context) {
	if h == nil {
		c.JSON(500, gin.H{"error": "handler not initialized"})
		return
	}
	pagination, errPagination := parseAuthFilesPagination(c)
	if errPagination != nil {
		c.JSON(400, gin.H{"error": errPagination.Error()})
		return
	}
	if h.authManager == nil {
		h.listAuthFilesFromDisk(c, pagination)
		return
	}
	nameFilter := strings.TrimSpace(c.Query("name"))
	authIndexFilter := strings.TrimSpace(c.Query("auth_index"))
	h.mu.Lock()
	host := h.pluginHost
	h.mu.Unlock()
	var quotaSupportedProviders map[string]struct{}
	if host != nil {
		quotaSupportedProviders = host.QuotaSupportedProvidersSet(c.Request.Context())
	}
	auths := h.authManager.List()
	planEntries := h.planAuthFileEntries(nameFilter, authIndexFilter)
	observedAt := time.Now().UTC()
	cooldownsKnown := !h.authManager.HomeEnabled()
	if pagination.enabled {
		matching := make([]*coreauth.Auth, 0, len(auths))
		for _, auth := range auths {
			if h.isNonCredentialAuth(auth) || !matchesAuthFileLookup(auth, nameFilter, authIndexFilter) || !isAuthFileListable(auth) {
				continue
			}
			matching = append(matching, auth)
		}
		protected := make(map[*coreauth.Auth]gin.H, len(planEntries))
		for _, entry := range planEntries {
			placeholder := &coreauth.Auth{ID: entry["id"].(string)}
			matching = append(matching, placeholder)
			protected[placeholder] = entry
		}
		sort.Slice(matching, func(i, j int) bool {
			return compareAuthFileListOrder(matching[i], matching[j]) < 0
		})
		total := len(matching)
		start, end := pagination.bounds(total)
		files := make([]gin.H, 0, end-start)
		for _, auth := range matching[start:end] {
			if entry := protected[auth]; entry != nil {
				files = append(files, entry)
				continue
			}
			if entry := h.buildAuthFileEntry(auth, quotaSupportedProviders); entry != nil {
				entry["cooldowns"] = nil
				if cooldownsKnown {
					entry["cooldowns"] = coreauth.CooldownSnapshotForAuth(auth, observedAt)
				}
				files = append(files, entry)
			}
		}
		c.JSON(200, authFilesListResponse(observedAt, files, pagination, total, end))
		return
	}
	files := make([]gin.H, 0, len(auths))
	for _, auth := range auths {
		if h.isNonCredentialAuth(auth) || !matchesAuthFileLookup(auth, nameFilter, authIndexFilter) {
			continue
		}
		if entry := h.buildAuthFileEntry(auth, quotaSupportedProviders); entry != nil {
			entry["cooldowns"] = nil
			if cooldownsKnown {
				entry["cooldowns"] = coreauth.CooldownSnapshotForAuth(auth, observedAt)
			}
			files = append(files, entry)
		}
	}
	files = append(files, planEntries...)
	sort.Slice(files, func(i, j int) bool {
		nameI, _ := files[i]["name"].(string)
		nameJ, _ := files[j]["name"].(string)
		return strings.ToLower(nameI) < strings.ToLower(nameJ)
	})
	c.JSON(200, gin.H{"observed_at": observedAt, "files": files})
}

func parseAuthFilesPagination(c *gin.Context) (authFilesPagination, error) {
	pageRaw, hasPage := c.GetQuery("page")
	pageSizeRaw, hasPageSize := c.GetQuery("page_size")
	if !hasPage && !hasPageSize {
		return authFilesPagination{}, nil
	}
	pagination := authFilesPagination{enabled: true, page: 1, pageSize: defaultAuthFilesPageSize}
	if hasPage {
		page, errParse := strconv.Atoi(strings.TrimSpace(pageRaw))
		if errParse != nil || page <= 0 {
			return authFilesPagination{}, errors.New("page must be a positive integer")
		}
		pagination.page = page
	}
	if hasPageSize {
		pageSize, errParse := strconv.Atoi(strings.TrimSpace(pageSizeRaw))
		if errParse != nil || pageSize <= 0 {
			return authFilesPagination{}, errors.New("page_size must be a positive integer")
		}
		pagination.pageSize = pageSize
	}
	return pagination, nil
}

func (p authFilesPagination) bounds(total int) (int, int) {
	if !p.enabled || total <= 0 {
		return 0, total
	}
	if p.page > 1 && p.page-1 > total/p.pageSize {
		return total, total
	}
	start := (p.page - 1) * p.pageSize
	if start >= total {
		return total, total
	}
	remaining := total - start
	if p.pageSize >= remaining {
		return start, total
	}
	return start, start + p.pageSize
}

func authFilesListResponse(observedAt time.Time, files []gin.H, pagination authFilesPagination, total, end int) gin.H {
	response := gin.H{"observed_at": observedAt, "files": files}
	if pagination.enabled {
		response["total"] = total
		response["page"] = pagination.page
		response["page_size"] = pagination.pageSize
		response["has_more"] = end < total
	}
	return response
}

func authFileListName(auth *coreauth.Auth) string {
	if auth == nil {
		return ""
	}
	if name := strings.TrimSpace(auth.FileName); name != "" {
		return name
	}
	return strings.TrimSpace(auth.ID)
}

func compareAuthFileListOrder(left, right *coreauth.Auth) int {
	leftName := authFileListName(left)
	rightName := authFileListName(right)
	if cmp := strings.Compare(strings.ToLower(leftName), strings.ToLower(rightName)); cmp != 0 {
		return cmp
	}
	if cmp := strings.Compare(leftName, rightName); cmp != 0 {
		return cmp
	}
	leftID, rightID := "", ""
	leftIndex, rightIndex := "", ""
	if left != nil {
		leftID = strings.TrimSpace(left.ID)
		leftIndex = strings.TrimSpace(left.Index)
	}
	if right != nil {
		rightID = strings.TrimSpace(right.ID)
		rightIndex = strings.TrimSpace(right.Index)
	}
	if cmp := strings.Compare(leftID, rightID); cmp != 0 {
		return cmp
	}
	return strings.Compare(leftIndex, rightIndex)
}

func isAuthFileListable(auth *coreauth.Auth) bool {
	if auth == nil || coreauth.IsProtectedPlanAuth(auth) {
		return false
	}
	runtimeOnly := isRuntimeOnlyAuth(auth)
	if runtimeOnly && (auth.Disabled || auth.Status == coreauth.StatusDisabled) {
		return false
	}
	path := strings.TrimSpace(authAttribute(auth, "path"))
	if path == "" {
		return runtimeOnly
	}
	return !authBackingFileMissing(auth)
}

func authBackingFileMissing(auth *coreauth.Auth) bool {
	if auth.AuthSourceKind() != coreauth.AuthSourceFile {
		return false
	}
	path := strings.TrimSpace(authAttribute(auth, coreauth.AttributePath))
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return os.IsNotExist(err)
}

func lockedAuthIndex(auth *coreauth.Auth) string {
	if auth == nil {
		return ""
	}
	authFileEntryMu.Lock()
	defer authFileEntryMu.Unlock()
	return strings.TrimSpace(auth.EnsureIndex())
}

func matchesAuthFileLookup(auth *coreauth.Auth, name string, authIndex string) bool {
	if auth == nil {
		return false
	}
	if name != "" && strings.TrimSpace(auth.ID) != name && strings.TrimSpace(auth.FileName) != name {
		return false
	}
	if authIndex != "" && lockedAuthIndex(auth) != authIndex {
		return false
	}
	return true
}

func (h *Handler) lookupAuthFile(name string, authIndex string) (*coreauth.Auth, bool) {
	name = strings.TrimSpace(name)
	authIndex = strings.TrimSpace(authIndex)
	if h == nil || h.authManager == nil || name == "" {
		return nil, false
	}
	if authIndex == "" {
		if auth, ok := h.authManager.GetByID(name); ok {
			if coreauth.IsProtectedPlanAuth(auth) || h.isNonCredentialAuth(auth) {
				return nil, false
			}
			return auth, true
		}
		auths := h.authManager.List()
		for _, auth := range auths {
			if auth != nil && !h.isNonCredentialAuth(auth) && !coreauth.IsProtectedPlanAuth(auth) && strings.TrimSpace(auth.FileName) == name {
				return auth, true
			}
		}
		return nil, false
	}
	auths := h.authManager.List()
	for _, auth := range auths {
		if !h.isNonCredentialAuth(auth) && !coreauth.IsProtectedPlanAuth(auth) && matchesAuthFileLookup(auth, name, authIndex) {
			return auth, true
		}
	}
	return nil, false
}

// GetAuthFileModels returns the models supported by a specific auth file
func (h *Handler) GetAuthFileModels(c *gin.Context) {
	name := c.Query("name")
	if name == "" {
		c.JSON(400, gin.H{"error": "name is required"})
		return
	}

	if h.isInternalStateAuthName(name) {
		c.JSON(404, gin.H{"error": "auth file not found"})
		return
	}
	if strings.HasPrefix(name, "plan:") {
		service, err := h.PlanService()
		if err != nil {
			c.JSON(404, gin.H{"error": "auth file not found"})
			return
		}
		if _, err := service.StoredStatus(strings.TrimPrefix(name, "plan:")); err != nil {
			c.JSON(404, gin.H{"error": "auth file not found"})
			return
		}
	}

	// Try to find auth ID via authManager
	var authID string
	var sourceIDs []string
	if h.authManager != nil {
		auths := h.authManager.List()
		for _, auth := range auths {
			isSource := coreauth.IsPluginVirtualAuth(auth) && filepath.Base(authAttribute(auth, coreauth.AttributeVirtualSource)) == name
			if !isSource && auth.FileName != name && auth.ID != name {
				continue
			}
			if h.isNonCredentialAuth(auth) {
				c.JSON(404, gin.H{"error": "auth file not found"})
				return
			}
			if isSource {
				sourceIDs = append(sourceIDs, auth.ID)
			} else if authID == "" {
				authID = auth.ID
			}
		}
	}

	if authID == "" {
		if h != nil && h.cfg != nil && !isUnsafeAuthFileName(name) {
			full := filepath.Join(h.cfg.AuthDir, name)
			if _, errStat := os.Stat(full); errStat == nil {
				if _, errCredential := h.buildAuthFromFileData(full, nil); errCredential != nil {
					c.JSON(404, gin.H{"error": "auth file not found"})
					return
				}
			}
		}
		authID = name // fallback to filename as ID
	}

	if strings.EqualFold(strings.TrimSpace(c.Query("source")), "upstream") {
		h.serveCodexUpstreamModels(c, authID)
		return
	}

	// Get models from registry
	reg := registry.GetGlobalRegistry()
	models := reg.GetModelsForClient(authID)
	if len(sourceIDs) > 0 {
		models = nil
		seen := make(map[string]bool)
		for _, id := range sourceIDs {
			for _, model := range reg.GetModelsForClient(id) {
				if !seen[model.ID] {
					seen[model.ID] = true
					models = append(models, model)
				}
			}
		}
		sort.Slice(models, func(i, j int) bool { return models[i].ID < models[j].ID })
	}

	result := make([]gin.H, 0, len(models))
	for _, m := range models {
		entry := gin.H{
			"id": m.ID,
		}
		if upstreamID := m.MetadataModelID; upstreamID != "" && upstreamID != m.ID {
			entry["upstream_id"] = upstreamID
		}
		if m.DisplayName != "" {
			entry["display_name"] = m.DisplayName
		}
		if m.Type != "" {
			entry["type"] = m.Type
		}
		if m.OwnedBy != "" {
			entry["owned_by"] = m.OwnedBy
		}
		result = append(result, entry)
	}

	c.JSON(200, gin.H{"models": result})
}

func (h *Handler) findCodexOAuthByName(name string) (*coreauth.Auth, int, string) {
	if h == nil || h.authManager == nil {
		return nil, 503, "core auth manager unavailable"
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, 400, "name is required"
	}
	if h.isInternalStateAuthName(name) || strings.HasPrefix(name, "plan:") {
		return nil, 404, "auth file not found"
	}
	var target *coreauth.Auth
	if auth, ok := h.authManager.GetByID(name); ok && auth != nil {
		target = auth
	} else {
		for _, auth := range h.authManager.List() {
			if auth != nil && (auth.FileName == name || auth.ID == name) {
				target = auth
				break
			}
		}
	}
	if target == nil || coreauth.IsProtectedPlanAuth(target) || h.isNonCredentialAuth(target) {
		return nil, 404, "auth file not found"
	}
	if !strings.EqualFold(strings.TrimSpace(target.Provider), "codex") || target.AuthKind() == coreauth.AuthKindAPIKey {
		return nil, 400, "upstream model refresh is only supported for Codex OAuth credentials"
	}
	return target, 0, ""
}

func codexCatalogModelEntries(models []codex.CatalogModel) []gin.H {
	result := make([]gin.H, 0, len(models))
	for _, m := range models {
		entry := gin.H{
			"id":       m.Slug,
			"type":     "codex",
			"owned_by": "openai",
		}
		if m.DisplayName != "" {
			entry["display_name"] = m.DisplayName
		}
		if m.Description != "" {
			entry["description"] = m.Description
		}
		if m.ContextWindow > 0 {
			entry["context_length"] = m.ContextWindow
		}
		result = append(result, entry)
	}
	return result
}

func codexStaticFallbackModelEntries(auth *coreauth.Auth) []gin.H {
	if auth == nil {
		return []gin.H{}
	}
	plan := strings.ToLower(strings.TrimSpace(auth.Attributes["plan_type"]))
	if plan == "" && auth.Metadata != nil {
		if pt, ok := auth.Metadata["plan_type"].(string); ok {
			plan = strings.ToLower(strings.TrimSpace(pt))
		}
		if plan == "" {
			if idToken, ok := auth.Metadata["id_token"].(string); ok && strings.TrimSpace(idToken) != "" {
				if claims, err := codex.ParseJWTToken(idToken); err == nil && claims != nil {
					plan = strings.ToLower(strings.TrimSpace(claims.CodexAuthInfo.ChatgptPlanType))
				}
			}
		}
	}
	var staticModels []*registry.ModelInfo
	switch plan {
	case "pro", "prolite":
		staticModels = registry.GetCodexProModels()
	case "plus":
		staticModels = registry.GetCodexPlusModels()
	case "team", "business", "enterprise", "edu", "go":
		staticModels = registry.GetCodexTeamModels()
	case "free":
		staticModels = registry.GetCodexFreeModels()
	}
	result := make([]gin.H, 0, len(staticModels))
	for _, m := range staticModels {
		if m == nil || strings.TrimSpace(m.ID) == "" {
			continue
		}
		entry := gin.H{"id": m.ID, "type": "codex", "owned_by": "openai"}
		if m.DisplayName != "" {
			entry["display_name"] = m.DisplayName
		}
		if m.Description != "" {
			entry["description"] = m.Description
		}
		if m.ContextLength > 0 {
			entry["context_length"] = m.ContextLength
		}
		result = append(result, entry)
	}
	return result
}

func (h *Handler) serveCodexUpstreamModels(c *gin.Context, authID string) {
	target, status, msg := h.findCodexOAuthByName(authID)
	if status != 0 {
		c.JSON(status, gin.H{"error": msg})
		return
	}
	h.mu.Lock()
	lookup := h.codexCatalogLookupHook
	h.mu.Unlock()
	if lookup != nil {
		if models, release, fetchedAt, ok := lookup(target.ID); ok && len(models) > 0 {
			resp := gin.H{
				"models": codexCatalogModelEntries(models),
				"source": "upstream",
			}
			if release != "" {
				resp["release_version"] = release
			}
			if !fetchedAt.IsZero() {
				resp["fetched_at"] = fetchedAt.UTC().Format(time.RFC3339)
			}
			c.Header("Cache-Control", "no-store")
			c.JSON(200, resp)
			return
		}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(200, gin.H{
		"models": codexStaticFallbackModelEntries(target),
		"source": "static",
	})
}

// RefreshAuthFileModels live-fetches upstream models for a single Codex OAuth credential
// and returns the complete upstream candidate list regardless of local selection filters.
func (h *Handler) RefreshAuthFileModels(c *gin.Context) {
	var body struct {
		Name string `json:"name"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(400, gin.H{"error": "invalid request body"})
		return
	}
	target, status, msg := h.findCodexOAuthByName(body.Name)
	if status != 0 {
		c.JSON(status, gin.H{"error": msg})
		return
	}
	if target.Disabled {
		c.JSON(409, gin.H{"error": "Codex connection is disabled"})
		return
	}
	h.mu.Lock()
	refresh := h.codexCatalogRefreshHook
	lookup := h.codexCatalogLookupHook
	h.mu.Unlock()
	if refresh == nil {
		c.JSON(503, gin.H{"error": "Codex model catalog refresh is unavailable"})
		return
	}
	if err := refresh(c.Request.Context(), target.ID); err != nil {
		c.JSON(502, gin.H{"error": fmt.Sprintf("Codex model refresh failed: %v", err)})
		return
	}
	resp := gin.H{
		"models": []gin.H{},
		"source": "upstream",
	}
	if lookup != nil {
		if models, release, fetchedAt, ok := lookup(target.ID); ok {
			resp["models"] = codexCatalogModelEntries(models)
			if release != "" {
				resp["release_version"] = release
			}
			if !fetchedAt.IsZero() {
				resp["fetched_at"] = fetchedAt.UTC().Format(time.RFC3339)
			}
		}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(200, resp)
}

// List auth files from disk when the auth manager is unavailable.
func (h *Handler) listAuthFilesFromDisk(c *gin.Context, pagination authFilesPagination) {
	observedAt := time.Now().UTC()
	nameFilter := strings.TrimSpace(c.Query("name"))
	authIndexFilter := strings.TrimSpace(c.Query("auth_index"))
	entries, err := os.ReadDir(h.cfg.AuthDir)
	if err != nil {
		c.JSON(500, gin.H{"error": fmt.Sprintf("failed to read auth dir: %v", err)})
		return
	}
	if authIndexFilter != "" {
		c.JSON(200, authFilesListResponse(observedAt, []gin.H{}, pagination, 0, 0))
		return
	}
	matching := make([]diskAuthFileCandidate, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if nameFilter != "" && name != nameFilter {
			continue
		}
		if !strings.HasSuffix(strings.ToLower(name), ".json") {
			continue
		}
		full := filepath.Join(h.cfg.AuthDir, name)
		if _, errCredential := h.buildAuthFromFileData(full, nil); errCredential != nil {
			continue
		}
		if protectedPlanAuthFile(full, nil) {
			continue
		}
		if info, errInfo := e.Info(); errInfo == nil {
			matching = append(matching, diskAuthFileCandidate{entry: e, info: info})
		}
	}
	for _, entry := range h.planAuthFileEntries(nameFilter, authIndexFilter) {
		matching = append(matching, diskAuthFileCandidate{plan: entry})
	}
	sort.SliceStable(matching, func(i, j int) bool { return matching[i].name() < matching[j].name() })
	total := len(matching)
	start, end := 0, total
	if pagination.enabled {
		start, end = pagination.bounds(total)
	}
	files := make([]gin.H, 0, end-start)
	for _, candidate := range matching[start:end] {
		if candidate.plan != nil {
			files = append(files, candidate.plan)
			continue
		}
		name := candidate.entry.Name()
		fileData := gin.H{"name": name, "size": candidate.info.Size(), "modtime": candidate.info.ModTime(), "cooldowns": nil}

		// Read file to get type field
		full := filepath.Join(h.cfg.AuthDir, name)
		if data, errRead := os.ReadFile(full); errRead == nil {
			typeValue := gjson.GetBytes(data, "type").String()
			emailValue := gjson.GetBytes(data, "email").String()
			fileData["type"] = typeValue
			fileData["email"] = emailValue
			if projectID := strings.TrimSpace(gjson.GetBytes(data, "project_id").String()); projectID != "" {
				fileData["project_id"] = projectID
			}
			if pv := gjson.GetBytes(data, "priority"); pv.Exists() {
				switch pv.Type {
				case gjson.Number:
					fileData["priority"] = int(pv.Int())
				case gjson.String:
					if parsed, errAtoi := strconv.Atoi(strings.TrimSpace(pv.String())); errAtoi == nil {
						fileData["priority"] = parsed
					}
				}
			}
			if wv := gjson.GetBytes(data, coreauth.AttributeWeight); wv.Exists() {
				var rawWeight string
				switch wv.Type {
				case gjson.Number:
					rawWeight = wv.Raw
				case gjson.String:
					rawWeight = wv.String()
				}
				if rawWeight != "" {
					if weight, errWeight := credentialweight.ParseString(rawWeight); errWeight == nil {
						fileData[coreauth.AttributeWeight] = weight
					}
				}
			}
			if nv := gjson.GetBytes(data, "note"); nv.Exists() && nv.Type == gjson.String {
				if trimmed := strings.TrimSpace(nv.String()); trimmed != "" {
					fileData["note"] = trimmed
				}
			}
			if wv := gjson.GetBytes(data, "websockets"); wv.Exists() {
				switch wv.Type {
				case gjson.True:
					fileData["websockets"] = true
				case gjson.False:
					fileData["websockets"] = false
				case gjson.String:
					if parsed, errParse := strconv.ParseBool(strings.TrimSpace(wv.String())); errParse == nil {
						fileData["websockets"] = parsed
					}
				}
			}
			if requestRetry, okRetry := authFileRequestRetryFromJSON(data); okRetry {
				fileData["request_retry"] = requestRetry
			}
		}

		files = append(files, fileData)
	}
	c.JSON(200, authFilesListResponse(observedAt, files, pagination, total, end))
}

func (h *Handler) buildAuthFileEntry(auth *coreauth.Auth, quotaSupported ...map[string]struct{}) gin.H {
	if coreauth.IsProtectedPlanAuth(auth) || h.isNonCredentialAuth(auth) {
		return nil
	}
	authFileEntryMu.Lock()
	defer authFileEntryMu.Unlock()
	return h.buildAuthFileEntryLocked(auth, quotaSupported...)
}

func isPersistentAuthFailure(auth *coreauth.Auth, now time.Time) bool {
	if auth == nil {
		return false
	}
	// Terminal unauthorized failure with no refresh scheduled.
	if coreauth.HasUnauthorizedAuthFailure(auth) {
		return true
	}
	// An OAuth credential whose access token is expired cannot be used to serve requests.
	if exp, ok := auth.AccessTokenExpirationTime(); ok && !exp.IsZero() && !exp.After(now) {
		return true
	}
	// An explicit token expiration status.
	if strings.EqualFold(strings.TrimSpace(auth.StatusMessage), "token expired") {
		return true
	}
	return false
}

func isModelStateBlocked(state *coreauth.ModelState, now time.Time) bool {
	if state == nil {
		return false
	}
	if state.Status == coreauth.StatusDisabled {
		return true
	}
	if !state.Unavailable && !state.Quota.Exceeded {
		return false
	}
	hasRecoveryTime := !state.NextRetryAfter.IsZero() || (!state.Quota.NextRecoverAt.IsZero() && state.Quota.Exceeded)
	if !state.NextRetryAfter.IsZero() && state.NextRetryAfter.After(now) {
		return true
	}
	if state.Quota.Exceeded && !state.Quota.NextRecoverAt.IsZero() && state.Quota.NextRecoverAt.After(now) {
		return true
	}
	if hasRecoveryTime {
		return false
	}
	return true
}

func reconcileAuthFileCooldownState(auth *coreauth.Auth, now time.Time) (unavailable bool, status coreauth.Status, statusMessage string, nextRetry time.Time) {
	if auth == nil {
		return false, coreauth.StatusActive, "", time.Time{}
	}
	unavailable = auth.Unavailable
	status = auth.Status
	statusMessage = auth.StatusMessage
	if !auth.NextRetryAfter.IsZero() {
		nextRetry = auth.NextRetryAfter
	}

	if auth.Disabled || auth.Status == coreauth.StatusDisabled {
		return unavailable, coreauth.StatusDisabled, statusMessage, nextRetry
	}

	// Never reconcile an active authentication or token failure to active.
	if isPersistentAuthFailure(auth, now) {
		if !nextRetry.IsZero() && !nextRetry.After(now) {
			nextRetry = time.Time{}
		}
		return true, coreauth.StatusError, statusMessage, nextRetry
	}

	// Check if there is an active credential-level cooldown.
	// Matching selector.availabilityBlock: if neither Unavailable nor Quota.Exceeded is true,
	// an inactive timestamp does not block the credential.
	hasActiveCredCooldown := false
	if auth.Unavailable || auth.Quota.Exceeded {
		if !auth.NextRetryAfter.IsZero() && auth.NextRetryAfter.After(now) {
			hasActiveCredCooldown = true
		}
		if auth.Quota.Exceeded && auth.Quota.Reason == "credential_quota" && auth.Quota.NextRecoverAt.After(now) {
			hasActiveCredCooldown = true
			if nextRetry.IsZero() || auth.Quota.NextRecoverAt.After(nextRetry) {
				nextRetry = auth.Quota.NextRecoverAt
			}
		}
	}

	// Check per-model states.
	hasSchedulableModels := false
	allSchedulableBlocked := true
	hasActiveModelCooldown := false
	hadAnyModelCooldown := false
	for _, state := range auth.ModelStates {
		if state == nil {
			continue
		}
		if state.Status == coreauth.StatusDisabled {
			continue
		}
		hasSchedulableModels = true
		if !state.NextRetryAfter.IsZero() || (state.Quota.Exceeded && !state.Quota.NextRecoverAt.IsZero()) {
			hadAnyModelCooldown = true
		}
		if (!state.NextRetryAfter.IsZero() && state.NextRetryAfter.After(now)) ||
			(state.Quota.Exceeded && !state.Quota.NextRecoverAt.IsZero() && state.Quota.NextRecoverAt.After(now)) {
			hasActiveModelCooldown = true
		}
		if !isModelStateBlocked(state, now) {
			allSchedulableBlocked = false
		}
	}

	hadCooldown := !auth.NextRetryAfter.IsZero() ||
		(auth.Quota.Exceeded && !auth.Quota.NextRecoverAt.IsZero()) ||
		hadAnyModelCooldown

	// If there is an active credential cooldown, keep unavailable/error.
	// If all recorded models are blocked and the credential itself was marked unavailable, keep unavailable/error.
	if hasActiveCredCooldown || (hasSchedulableModels && allSchedulableBlocked && auth.Unavailable) {
		if !nextRetry.IsZero() && !nextRetry.After(now) {
			nextRetry = time.Time{}
		}
		return true, coreauth.StatusError, statusMessage, nextRetry
	}

	// If the credential was not marked unavailable and has no active credential cooldown, keep unavailable=false.
	if !auth.Unavailable && !hasActiveCredCooldown {
		if status == coreauth.StatusError && hasSchedulableModels && !allSchedulableBlocked {
			status = coreauth.StatusActive
			statusMessage = ""
		}
		return false, status, statusMessage, time.Time{}
	}

	// If a cooldown was recorded but has expired (and no active model cooldown blocks all models):
	if hadCooldown && !hasActiveCredCooldown && !hasActiveModelCooldown {
		return false, coreauth.StatusActive, "", time.Time{}
	}

	// If partial models are still cooling, the credential as a whole remains available for other models.
	if hadCooldown && hasSchedulableModels && !allSchedulableBlocked {
		if status == coreauth.StatusError && !hasActiveCredCooldown {
			status = coreauth.StatusActive
			statusMessage = ""
		}
		return false, status, statusMessage, time.Time{}
	}

	// If nextRetry is in the past, do not expose a past retry deadline.
	if !nextRetry.IsZero() && !nextRetry.After(now) {
		nextRetry = time.Time{}
	}

	return unavailable, status, statusMessage, nextRetry
}

func oauthProtocol(auth *coreauth.Auth) string {
	provider := strings.ToLower(strings.TrimSpace(auth.Provider))
	if route, err := NormalizeOAuthProvider(provider); err == nil {
		return route
	}
	switch provider {
	case "kimi", "kimi.com", "kimi.ai", "kimi-ai":
		if kimi.IsKimiAIAuth(auth) {
			return "kimi-ai"
		}
		return "kimi"
	case "gemini-cli":
		return "gemini"
	}
	return provider
}

func (h *Handler) oauthCapabilities(auth *coreauth.Auth) (string, bool) {
	if coreauth.IsProtectedPlanAuth(auth) || auth.AuthKind() == coreauth.AuthKindAPIKey || auth.AuthSourceKind() == coreauth.AuthSourceConfig || isRuntimeOnlyAuth(auth) {
		return "", false
	}
	route := oauthProtocol(auth)
	switch route {
	case "anthropic", "codex", "antigravity", "xai", "meta", "devin", "kimi", "kimi-ai":
	default:
		h.mu.Lock()
		host := h.pluginHost
		h.mu.Unlock()
		stored, _ := auth.Metadata["oauth_provider"].(string)
		route = ""
		for _, candidate := range []string{stored, auth.Provider, oauthProtocol(auth)} {
			if normalized, err := NormalizePluginOAuthCallbackProvider(candidate); err == nil && host != nil && host.HasAuthProvider(normalized) {
				route = normalized
				break
			}
		}
	}
	return route, route != "" && route != "devin" && !coreauth.IsPluginVirtualAuth(auth) && coreauth.HasRefreshCredential(auth)
}

func (h *Handler) buildAuthFileEntryLocked(auth *coreauth.Auth, quotaSupported ...map[string]struct{}) gin.H {
	if auth == nil {
		return nil
	}
	auth.EnsureIndex()
	runtimeOnly := isRuntimeOnlyAuth(auth)
	if runtimeOnly && (auth.Disabled || auth.Status == coreauth.StatusDisabled) {
		return nil
	}
	path := strings.TrimSpace(authAttribute(auth, "path"))
	if path == "" && !runtimeOnly {
		return nil
	}
	name := strings.TrimSpace(auth.FileName)
	if name == "" {
		name = auth.ID
	}
	unavailable, status, statusMessage, nextRetryAfter := reconcileAuthFileCooldownState(auth, time.Now().UTC())
	entry := gin.H{
		"id":             auth.ID,
		"auth_index":     auth.Index,
		"name":           name,
		"type":           strings.TrimSpace(auth.Provider),
		"provider":       strings.TrimSpace(auth.Provider),
		"label":          auth.Label,
		"status":         status,
		"status_message": statusMessage,
		"disabled":       auth.Disabled,
		"unavailable":    unavailable,
		"runtime_only":   runtimeOnly,
		"source":         "memory",
		"size":           int64(0),
	}
	entry["protocol"] = strings.TrimSpace(auth.Provider)
	entry["prefix"] = auth.Prefix
	if auth.AuthKind() == coreauth.AuthKindOAuth || coreauth.IsPluginVirtualAuth(auth) || auth.OAuthProviderID() != "" {
		entry["excluded_models"] = authFileModelExclusions(auth.Metadata)
		aliases := coreauth.ExtractModelAliases(auth.Metadata)
		if aliases == nil {
			aliases = []config.OAuthModelAlias{}
		}
		entry["model_aliases"] = aliases
		if strings.EqualFold(strings.TrimSpace(auth.Provider), "codex") && auth.AuthKind() == coreauth.AuthKindOAuth {
			selected := coreauth.ExtractSelectedModels(auth.Metadata)
			if selected == nil {
				selected = []string{}
			}
			entry["selected_models"] = selected
		}
	}
	if coreauth.IsPluginVirtualAuth(auth) {
		source := strings.TrimSpace(authAttribute(auth, coreauth.AttributeVirtualSource))
		if source == "" {
			source = strings.TrimSpace(authAttribute(auth, coreauth.AttributePath))
		}
		if source != "" {
			entry["source_name"] = filepath.Base(source)
			entry["source_auth_id"] = filepath.Base(source)
			entry["is_plugin_source"] = true
		}
	}
	route, refresh := h.oauthCapabilities(auth)
	entry["reauthorize_supported"], entry["refresh_supported"] = route != "", refresh
	if route != "" {
		entry["oauth_provider"] = route
	}
	if id, name := auth.OAuthProviderID(), auth.OAuthProviderName(); id != "" {
		entry["provider_id"], entry["provider_name"] = id, name
	}
	if auth.Provider == "codex" && auth.OAuthProviderID() == "" {
		h.mu.Lock()
		if h.cfg != nil {
			if id, policy, err := h.cfg.CodexPolicyForAccount(quotaSetupAccount(auth)); err == nil {
				name := policy.ProviderName
				if id != "codex" {
					pools, _ := h.cfg.CodexPools()
					name = pools[id].Name
				}
				if name == "" {
					name = "Codex"
				}
				entry["provider_id"], entry["provider_name"] = id, name
			}
		}
		h.mu.Unlock()
	}
	if auth.OAuthProviderSetupPending() {
		entry["provider_setup_required"] = true
	}
	entry["supports_provider_quota"] = false
	if id, ok := entry["provider_id"].(string); ok {
		h.mu.Lock()
		if h.cfg != nil {
			if _, _, supported := quotaProvider(id); supported {
				if scoped, err := quotaScopedConfig(h.cfg, id); err == nil {
					if policy, errPolicy := scoped.QuotaPolicy(quotaProtocolProvider(id)); errPolicy == nil && policy.AccountID == quotaSetupAccount(auth) {
						entry["supports_provider_quota"] = true
					}
				}
			}
		}
		h.mu.Unlock()
	}
	entry["success"] = auth.Success
	entry["failed"] = auth.Failed
	entry["recent_requests"] = auth.RecentRequestsSnapshot(time.Now())
	entry["quota"] = quotaObservationPayloadForProvider(auth.Provider, auth.Quota)
	if modelQuotas := modelQuotaObservationPayload(auth.Provider, auth.ModelStates); len(modelQuotas) > 0 {
		entry["model_quotas"] = modelQuotas
	}
	var quotaSupportedMap map[string]struct{}
	if len(quotaSupported) > 0 {
		quotaSupportedMap = quotaSupported[0]
	}
	if quotaSupportedMap != nil {
		if _, ok := quotaSupportedMap[strings.ToLower(strings.TrimSpace(auth.Provider))]; ok {
			entry["supports_quota"] = true
			entry["quota_provider"] = auth.Provider
		}
	} else {
		h.mu.Lock()
		host := h.pluginHost
		h.mu.Unlock()
		if host != nil && host.HasQuotaProvider(auth.Provider) {
			entry["supports_quota"] = true
			entry["quota_provider"] = auth.Provider
		}
	}
	if auth.Metadata != nil {
		if probe, okProbe := auth.Metadata["quota_probe"]; okProbe && probe != nil {
			entry["supports_quota"] = true
			entry["quota_probe"] = probe
		}
	}
	if email := authEmail(auth); email != "" {
		entry["email"] = email
	}
	if projectID := authProjectID(auth); projectID != "" {
		entry["project_id"] = projectID
	}
	if accountType, account := auth.AccountInfo(); accountType != "" || account != "" {
		if accountType != "" {
			entry["account_type"] = accountType
		}
		if account != "" {
			entry["account"] = account
		}
	}
	if !auth.CreatedAt.IsZero() {
		entry["created_at"] = auth.CreatedAt
	}
	if !auth.UpdatedAt.IsZero() {
		entry["modtime"] = auth.UpdatedAt
		entry["updated_at"] = auth.UpdatedAt
	}
	if !auth.LastRefreshedAt.IsZero() {
		entry["last_refresh"] = auth.LastRefreshedAt
	}
	if !nextRetryAfter.IsZero() {
		entry["next_retry_after"] = nextRetryAfter
	}
	if path != "" {
		entry["path"] = path
		entry["source"] = "file"
		if info, err := os.Stat(path); err == nil {
			entry["size"] = info.Size()
			entry["modtime"] = info.ModTime()
		} else if os.IsNotExist(err) {
			if auth.AuthSourceKind() == coreauth.AuthSourceFile {
				return nil
			}
			entry["source"] = "memory"
		} else {
			log.WithError(err).Warnf("failed to stat auth file %s", path)
		}
	}
	if claims := extractCodexIDTokenClaims(auth); claims != nil {
		entry["id_token"] = claims
	}
	// Expose priority from Attributes (set by synthesizer from JSON "priority" field).
	// Fall back to Metadata for auths registered via UploadAuthFile (no synthesizer).
	if p := strings.TrimSpace(authAttribute(auth, "priority")); p != "" {
		if parsed, err := strconv.Atoi(p); err == nil {
			entry["priority"] = parsed
		}
	} else if auth.Metadata != nil {
		if rawPriority, ok := auth.Metadata["priority"]; ok {
			switch v := rawPriority.(type) {
			case float64:
				entry["priority"] = int(v)
			case int:
				entry["priority"] = v
			case string:
				if parsed, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
					entry["priority"] = parsed
				}
			}
		}
	}
	// Expose note from Attributes (set by synthesizer from JSON "note" field).
	// Fall back to Metadata for auths registered via UploadAuthFile (no synthesizer).
	if note := strings.TrimSpace(authAttribute(auth, "note")); note != "" {
		entry["note"] = note
	} else if auth.Metadata != nil {
		if rawNote, ok := auth.Metadata["note"].(string); ok {
			if trimmed := strings.TrimSpace(rawNote); trimmed != "" {
				entry["note"] = trimmed
			}
		}
	}
	if weight, ok := authWeightValue(auth); ok {
		entry[coreauth.AttributeWeight] = weight
	}
	if websockets, ok := authWebsocketsValue(auth); ok {
		entry["websockets"] = websockets
	}
	if requestRetry, ok := auth.RequestRetryOverride(); ok {
		entry["request_retry"] = requestRetry
	}
	if disableCooling, ok := auth.DisableCoolingOverride(); ok {
		entry["disable_cooling"] = disableCooling
	}
	return entry
}

func authFileRequestRetryFromJSON(data []byte) (int, bool) {
	var metadata map[string]any
	if errUnmarshal := json.Unmarshal(data, &metadata); errUnmarshal != nil {
		return 0, false
	}
	return (&coreauth.Auth{Metadata: metadata}).RequestRetryOverride()
}

// quotaObservationPayload exposes only passive provider observations. Cooldown
// fields are intentionally excluded so this management response cannot be
// mistaken for scheduler state or influence scheduling behavior.
func quotaObservationPayloadForProvider(provider string, quota coreauth.QuotaState) gin.H {
	if !coreauth.ProviderSupportsQuotaObservation(provider) {
		return quotaObservationPayload(coreauth.QuotaState{})
	}
	return quotaObservationPayload(quota)
}

func quotaObservationPayload(quota coreauth.QuotaState) gin.H {
	observed := gin.H{}
	if !quota.ObservedAt.IsZero() {
		observed["observed_at"] = quota.ObservedAt
	}
	signals := make(map[string]string, len(quota.Signals))
	for key, value := range quota.Signals {
		signals[key] = value
	}
	observed["signals"] = signals
	return observed
}

func modelQuotaObservationPayload(provider string, states map[string]*coreauth.ModelState) gin.H {
	if !coreauth.ProviderSupportsQuotaObservation(provider) {
		return gin.H{}
	}
	observations := gin.H{}
	for model, state := range states {
		if state == nil {
			continue
		}
		if state.Quota.ObservedAt.IsZero() && len(state.Quota.Signals) == 0 {
			continue
		}
		observations[model] = quotaObservationPayloadForProvider(provider, state.Quota)
	}
	return observations
}

func authWeightValue(auth *coreauth.Auth) (int64, bool) {
	if auth == nil {
		return 0, false
	}
	if rawWeight := strings.TrimSpace(authAttribute(auth, coreauth.AttributeWeight)); rawWeight != "" {
		weight, errWeight := credentialweight.ParseString(rawWeight)
		return weight, errWeight == nil
	}
	if auth.Metadata == nil {
		return 0, false
	}
	rawWeight, ok := auth.Metadata[coreauth.AttributeWeight]
	if !ok || rawWeight == nil {
		return 0, false
	}
	weight, errWeight := credentialweight.ParseValue(rawWeight)
	return weight, errWeight == nil
}

func authWebsocketsValue(auth *coreauth.Auth) (bool, bool) {
	if auth == nil {
		return false, false
	}
	if auth.Attributes != nil {
		if raw := strings.TrimSpace(auth.Attributes["websockets"]); raw != "" {
			parsed, errParse := strconv.ParseBool(raw)
			if errParse == nil {
				return parsed, true
			}
		}
	}
	if auth.Metadata == nil {
		return false, false
	}
	raw, ok := auth.Metadata["websockets"]
	if !ok || raw == nil {
		return false, false
	}
	switch v := raw.(type) {
	case bool:
		return v, true
	case string:
		parsed, errParse := strconv.ParseBool(strings.TrimSpace(v))
		if errParse == nil {
			return parsed, true
		}
	}
	return false, false
}

func authProjectID(auth *coreauth.Auth) string {
	if auth == nil {
		return ""
	}
	if auth.Metadata != nil {
		if v, ok := auth.Metadata["project_id"].(string); ok {
			if projectID := strings.TrimSpace(v); projectID != "" {
				return projectID
			}
		}
	}
	if auth.Attributes != nil {
		if projectID := strings.TrimSpace(auth.Attributes["project_id"]); projectID != "" {
			return projectID
		}
	}
	return ""
}

func extractCodexIDTokenClaims(auth *coreauth.Auth) gin.H {
	if auth == nil || auth.Metadata == nil {
		return nil
	}
	if !strings.EqualFold(strings.TrimSpace(auth.Provider), "codex") {
		return nil
	}
	idTokenRaw, ok := auth.Metadata["id_token"].(string)
	if !ok {
		return nil
	}
	idToken := strings.TrimSpace(idTokenRaw)
	if idToken == "" {
		return nil
	}
	claims, err := codex.ParseJWTToken(idToken)
	if err != nil || claims == nil {
		return nil
	}

	result := gin.H{}
	if v := strings.TrimSpace(claims.CodexAuthInfo.ChatgptAccountID); v != "" {
		result["chatgpt_account_id"] = v
	}
	if v := strings.TrimSpace(claims.CodexAuthInfo.ChatgptPlanType); v != "" {
		result["plan_type"] = v
	}
	if v := claims.CodexAuthInfo.ChatgptSubscriptionActiveStart; v != nil {
		result["chatgpt_subscription_active_start"] = v
	}
	if v := claims.CodexAuthInfo.ChatgptSubscriptionActiveUntil; v != nil {
		result["chatgpt_subscription_active_until"] = v
	}

	if len(result) == 0 {
		return nil
	}
	return result
}

func authEmail(auth *coreauth.Auth) string {
	if auth == nil {
		return ""
	}
	if auth.Metadata != nil {
		if v, ok := auth.Metadata["email"].(string); ok {
			return strings.TrimSpace(v)
		}
	}
	if auth.Attributes != nil {
		if v := strings.TrimSpace(auth.Attributes["email"]); v != "" {
			return v
		}
		if v := strings.TrimSpace(auth.Attributes["account_email"]); v != "" {
			return v
		}
	}
	return ""
}

func authAttribute(auth *coreauth.Auth, key string) string {
	if auth == nil || len(auth.Attributes) == 0 {
		return ""
	}
	return auth.Attributes[key]
}

func isRuntimeOnlyAuth(auth *coreauth.Auth) bool {
	if auth == nil || len(auth.Attributes) == 0 {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(auth.Attributes["runtime_only"]), "true")
}

func isUnsafeAuthFileName(name string) bool {
	if strings.TrimSpace(name) == "" {
		return true
	}
	if strings.ContainsAny(name, "/\\") {
		return true
	}
	if filepath.VolumeName(name) != "" {
		return true
	}
	return false
}
