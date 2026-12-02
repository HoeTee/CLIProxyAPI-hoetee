package api

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/usagehistory"
	log "github.com/sirupsen/logrus"
)

func (s *Server) getUsageHistorySummary(c *gin.Context) {
	filter, err := usageHistoryFilter(c, time.Now())
	if err == nil && s.mgmt != nil {
		filter.PoolID = s.mgmt.QuotaHistoryScope(filter.Provider)
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if wantsTenantActivity(c) {
		s.writeUsageHistoryTenantActivity(c, filter, slices.Collect(maps.Keys(s.handlers.TenantIdentityDirectory())))
		return
	}
	s.writeUsageHistorySummary(c, filter)
}

func wantsTenantActivity(c *gin.Context) bool {
	return c.Query("view") == "tenant_activity"
}

func (s *Server) writeUsageHistoryTenantActivity(c *gin.Context, filter usagehistory.Filter, allowed []string) {
	if s.usageHistory == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "usage history is unavailable"})
		return
	}
	filter.ConfiguredClients = slices.Collect(maps.Keys(s.handlers.ClientIdentityDirectory()))
	tenants, err := s.usageHistory.ActiveTenants(c.Request.Context(), filter, allowed)
	if err != nil {
		usageHistoryQueryError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"tenant_ids": tenants})
}

func (s *Server) writeUsageHistorySummary(c *gin.Context, filter usagehistory.Filter) {
	if c.Query("view") == "report_series" {
		s.writeUsageHistoryReportSeries(c, filter)
		return
	}
	if s.usageHistory == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "usage history is unavailable"})
		return
	}
	clients, tenants := s.handlers.ClientIdentityDirectory(), s.handlers.TenantIdentityDirectory()
	filter.ConfiguredClients = slices.Collect(maps.Keys(clients))
	result, err := s.usageHistory.Summary(c.Request.Context(), filter)
	if err != nil {
		usageHistoryQueryError(c, err)
		return
	}
	for i := range result.TenantClients {
		row := &result.TenantClients[i]
		if identity, ok := clients[row.ClientID]; ok {
			row.UserName = identity.UserName
		}
		if row.TenantID != nil && tenants[*row.TenantID] != "" {
			row.TenantName = tenants[*row.TenantID]
		}
	}
	for i := range result.TenantTotals {
		row := &result.TenantTotals[i]
		if row.TenantID != nil && tenants[*row.TenantID] != "" {
			row.TenantName = tenants[*row.TenantID]
		}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, result)
}

func (s *Server) writeUsageHistoryReportSeries(c *gin.Context, filter usagehistory.Filter) {
	if filter.Bucket != "hour" && filter.Bucket != "day" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "report_series requires an hour or day bucket"})
		return
	}
	if s.usageHistory == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "usage history is unavailable"})
		return
	}
	clients, tenants := s.handlers.ClientIdentityDirectory(), s.handlers.TenantIdentityDirectory()
	filter.ConfiguredClients = slices.Collect(maps.Keys(clients))
	result, err := s.usageHistory.ReportSeries(c.Request.Context(), filter)
	if err != nil {
		usageHistoryQueryError(c, err)
		return
	}
	for i := range result.Series {
		row := &result.Series[i]
		if identity, ok := clients[row.ClientID]; ok {
			row.UserName = identity.UserName
		}
		if row.TenantID != nil && tenants[*row.TenantID] != "" {
			row.TenantName = tenants[*row.TenantID]
		}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, result)
}

func (s *Server) getUsageHistoryRequests(c *gin.Context) {
	filter, err := usageHistoryFilter(c, time.Now())
	if err == nil && s.mgmt != nil {
		filter.PoolID = s.mgmt.QuotaHistoryScope(filter.Provider)
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	s.writeUsageHistoryRequests(c, filter)
}

func (s *Server) writeUsageHistoryRequests(c *gin.Context, filter usagehistory.Filter) {
	if s.usageHistory == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "usage history is unavailable"})
		return
	}
	clients, tenants := s.handlers.ClientIdentityDirectory(), s.handlers.TenantIdentityDirectory()
	filter.ConfiguredClients = slices.Collect(maps.Keys(clients))
	result, err := s.usageHistory.Requests(c.Request.Context(), filter)
	if err != nil {
		usageHistoryQueryError(c, err)
		return
	}
	for i := range result.Rows {
		row := &result.Rows[i]
		if identity, ok := clients[row.ClientID]; ok {
			row.UserName = identity.UserName
		}
		if row.TenantID != nil && tenants[*row.TenantID] != "" {
			row.TenantName = tenants[*row.TenantID]
		}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, result)
}

func usageHistoryQueryError(c *gin.Context, err error) {
	log.WithError(err).WithField("route", c.FullPath()).Warn("usage history: query failed")
	c.JSON(http.StatusInternalServerError, gin.H{"error": "usage history query failed"})
}

func (s *Server) getUsageHistoryClients(c *gin.Context) {
	if s.usageHistory == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "usage history is unavailable"})
		return
	}
	filter, err := usageHistoryFilter(c, time.Now())
	if err == nil && s.mgmt != nil {
		filter.PoolID = s.mgmt.QuotaHistoryScope(filter.Provider)
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	query, selected := strings.TrimSpace(c.Query("q")), strings.TrimSpace(c.Query("selected_client"))
	if len(query) > 512 || len(selected) > 512 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "user scope filter is too long"})
		return
	}
	names := map[string]string{}
	for id, identity := range s.handlers.ClientIdentityDirectory() {
		names[id] = identity.UserName
		filter.ConfiguredClients = append(filter.ConfiguredClients, id)
	}
	result, err := s.usageHistory.ClientScope(c.Request.Context(), filter, usagehistory.ScopeQuery{
		Query: query, SelectedClient: selected, Limit: filter.Limit, Offset: filter.Offset, Names: names,
	})
	if err != nil {
		usageHistoryQueryError(c, err)
		return
	}
	tenants := s.handlers.TenantIdentityDirectory()
	seen := map[string]bool{}
	for i := range result.TenantOptions {
		row := &result.TenantOptions[i]
		if row.ID != nil {
			seen[*row.ID] = true
			if tenants[*row.ID] != "" {
				row.Name = tenants[*row.ID]
			}
		}
	}
	for id, name := range tenants {
		if !seen[id] {
			idCopy := id
			result.TenantOptions = append(result.TenantOptions, usagehistory.TenantOption{ID: &idCopy, Name: name, Attribution: "captured"})
		}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, result)
}

func usageHistoryFilter(c *gin.Context, now time.Time) (usagehistory.Filter, error) {
	f := usagehistory.Filter{
		Provider: strings.TrimSpace(c.Query("provider")), Client: strings.TrimSpace(c.Query("client")),
		Tenant: strings.TrimSpace(c.Query("tenant")), Attribution: strings.TrimSpace(c.Query("attribution")),
		Model: strings.TrimSpace(c.Query("model")), Outcome: strings.TrimSpace(c.Query("outcome")),
		RequestID: strings.TrimSpace(c.Query("request_id")), Bucket: strings.TrimSpace(c.Query("bucket")),
		BillingStatus: strings.TrimSpace(c.Query("billing_status")), Unit: strings.TrimSpace(c.Query("unit")),
		To: now, Limit: 50,
	}
	if len(f.Tenant) > 64 || (f.Attribution != "" && f.Attribution != "captured" && f.Attribution != "unknown") || (f.Tenant != "" && f.Attribution == "unknown") {
		return f, fmt.Errorf("invalid tenant or attribution filter")
	}
	for _, field := range []string{f.Provider, f.Client, f.Model, f.RequestID} {
		if len(field) > 512 {
			return f, fmt.Errorf("filter value is too long")
		}
	}
	if raw := c.Query("to"); raw != "" {
		value, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return f, fmt.Errorf("to must be an RFC3339 date and time")
		}
		f.To = value
	}
	f.From = f.To.Add(-24 * time.Hour)
	if raw := c.Query("from"); raw != "" {
		value, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return f, fmt.Errorf("from must be an RFC3339 date and time")
		}
		f.From = value
	}
	if !f.From.Before(f.To) || f.To.Sub(f.From) > 400*24*time.Hour {
		return f, fmt.Errorf("the date range must be positive and at most 400 days")
	}
	switch f.Outcome {
	case "", "succeeded", "failed", "rejected", "canceled", "imported", "pending":
	default:
		return f, fmt.Errorf("invalid outcome")
	}
	switch f.BillingStatus {
	case "", "reserved", "dispatched", "pending", "settled", "released":
	default:
		return f, fmt.Errorf("invalid billing_status")
	}
	switch f.Unit {
	case "", "points", "credits", "CNY", "AFP":
	default:
		return f, fmt.Errorf("invalid billing unit")
	}
	if f.Bucket == "" {
		switch {
		case f.To.Sub(f.From) <= 24*time.Hour:
			f.Bucket = "hour"
		case f.To.Sub(f.From) <= 31*24*time.Hour:
			f.Bucket = "day"
		default:
			f.Bucket = "month"
		}
	}
	switch f.Bucket {
	case "hour":
		if f.To.Sub(f.From) > 31*24*time.Hour {
			return f, fmt.Errorf("hourly data is limited to 31 days")
		}
	case "day", "month":
	default:
		return f, fmt.Errorf("invalid bucket")
	}
	if raw := c.Query("limit"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 100 {
			return f, fmt.Errorf("limit must be an integer between 1 and 100")
		}
		f.Limit = value
	}
	if raw := c.Query("offset"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 {
			return f, fmt.Errorf("offset must be a nonnegative integer")
		}
		f.Offset = value
	}
	return f, nil
}
