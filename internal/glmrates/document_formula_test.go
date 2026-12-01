package glmrates

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOfficialFormulaRejectsUnknownTerms(t *testing.T) {
	original := string(officialDocument(t))
	for _, suffix := range []string{" × 2", " + 1", " / 2", " extra", "0.5", " × tier_multiplier"} {
		t.Run(suffix, func(t *testing.T) {
			raw := strings.Replace(original, "/ 10000", "/ 10000"+suffix, 1)
			if _, err := ParseDocument([]byte(raw), time.Now()); err == nil {
				t.Fatalf("accepted an extra term outside the known formula: %q", suffix)
			}
		})
	}
	for _, prefix := range []string{"2 × ", "tax + ", "unexpected "} {
		raw := strings.Replace(original, "模型消耗积分数=", prefix+"模型消耗积分数=", 1)
		if _, err := ParseDocument([]byte(raw), time.Now()); err == nil {
			t.Fatalf("accepted an unknown formula prefix: %q", prefix)
		}
	}
	duplicate := original + "\n模型消耗积分数=unknown new formula\n"
	if _, err := ParseDocument([]byte(duplicate), time.Now()); err == nil {
		t.Fatal("accepted a second ambiguous formula")
	}
}

func TestOfficialRuleRejectsUnknownSuffix(t *testing.T) {
	original := string(officialDocument(t))
	for _, test := range []struct{ name, old, replacement string }{
		{"tool", "MCP 消耗积分数=调用次数 × Output 抵扣系数", "MCP 消耗积分数=调用次数 × Output 抵扣系数 × 2"},
		{"discount", "50% 抵扣。", "50% 抵扣，再乘以2。"},
		{"peak", "（UTC+8）。", "（UTC+8），另包含周六全天。"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if !strings.Contains(original, test.old) {
				t.Fatal("rule fixture no longer matches")
			}
			raw := strings.Replace(original, test.old, test.replacement, 1)
			if _, err := ParseDocument([]byte(raw), time.Now()); err == nil {
				t.Fatal("accepted extra semantics outside the known rule")
			}
		})
	}
}

func TestUnknownFormulaTermKeepsPersistedCatalog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	original := officialDocument(t)
	if _, err = store.Sync(context.Background(), serveDocument(original)); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	invalid := []byte(strings.Replace(string(original), "/ 10000", "/ 10000 × 2", 1))
	if _, err = store.Sync(context.Background(), serveDocument(invalid)); err == nil {
		t.Fatal("published an unknown pricing formula")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("invalid formula replaced persisted rates: %v", err)
	}
	if store.Snapshot().Catalog.Models["glm-5.4"].Input != "4.6" {
		t.Fatal("invalid formula changed live model rates")
	}
}
