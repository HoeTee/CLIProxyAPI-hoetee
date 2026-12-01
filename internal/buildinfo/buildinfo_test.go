package buildinfo

import "testing"

func TestResolveVersion(t *testing.T) {
	for _, tt := range []struct {
		name, version, image, want string
	}{
		{"override", "manual", "registry:5000/team/proxy:v0.1.5", "manual"},
		{"tag", "", "proxy:v0.1.5", "v0.1.5"},
		{"registry port", "", "registry:5000/team/proxy:v0.1.5", "v0.1.5"},
		{"untagged", "", "registry:5000/team/proxy", "dev"},
		{"digest", "", "proxy@sha256:abcdef", "dev"},
		{"tag and digest", "", "proxy:v0.1.5@sha256:abcdef", "v0.1.5"},
		{"latest", "", "proxy:latest", "dev"},
		{"local build", "", "", "dev"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := ResolveVersion(tt.version, tt.image); got != tt.want {
				t.Fatalf("ResolveVersion(%q, %q) = %q, want %q", tt.version, tt.image, got, tt.want)
			}
		})
	}
}
