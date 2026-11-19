package config

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const DefaultTenantID = "default"

var tenantIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// TenantConfig is the administrator-owned grouping of downstream clients.
type TenantConfig struct {
	ID   string `yaml:"id" json:"id"`
	Name string `yaml:"name" json:"name"`
}

func ValidTenantID(id string) bool {
	switch strings.ToLower(id) {
	case "all", "unknown", "__unknown__":
		return false
	}
	return tenantIDPattern.MatchString(id)
}

// ValidateIdentityText rejects controls before trimming, including hidden newlines.
func ValidateIdentityText(value string, maximum int, required bool) error {
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > maximum {
		return fmt.Errorf("text must contain at most %d valid characters", maximum)
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return fmt.Errorf("text must not contain control characters")
		}
	}
	if required && strings.TrimSpace(value) == "" {
		return fmt.Errorf("name is required")
	}
	return nil
}

func (c *SDKConfig) ValidateTenants() error {
	seen := map[string]bool{}
	for i, tenant := range c.Tenants {
		if !ValidTenantID(tenant.ID) || strings.TrimSpace(tenant.ID) != tenant.ID {
			return fmt.Errorf("tenants[%d] has an invalid ID", i)
		}
		if seen[tenant.ID] {
			return fmt.Errorf("duplicate tenant ID %q", tenant.ID)
		}
		seen[tenant.ID] = true
		if err := ValidateIdentityText(tenant.Name, 80, true); err != nil {
			return fmt.Errorf("tenant %q: %w", tenant.ID, err)
		}
	}
	return nil
}

func EffectiveTenantID(client ClientConfig) string {
	if id := strings.TrimSpace(client.TenantID); id != "" {
		return id
	}
	return DefaultTenantID
}

func EffectiveClientName(client ClientConfig) string {
	if name := strings.TrimSpace(client.DisplayName); name != "" {
		return name
	}
	return client.ID
}

func (c *SDKConfig) TenantName(id string) string {
	if c != nil {
		for _, tenant := range c.Tenants {
			if tenant.ID == id {
				return strings.TrimSpace(tenant.Name)
			}
		}
	}
	if id == DefaultTenantID {
		return "默认租户"
	}
	return ""
}

func (c *SDKConfig) ValidateClientIdentity(client ClientConfig) error {
	if err := ValidateIdentityText(client.DisplayName, 80, false); err != nil {
		return fmt.Errorf("display name: %w", err)
	}
	if err := ValidateIdentityText(client.Note, 500, false); err != nil {
		return fmt.Errorf("note: %w", err)
	}
	if client.TenantID != strings.TrimSpace(client.TenantID) {
		return fmt.Errorf("tenant ID must not contain surrounding whitespace")
	}
	if id := EffectiveTenantID(client); c.TenantName(id) == "" {
		return fmt.Errorf("tenant %q does not exist", id)
	}
	return nil
}
