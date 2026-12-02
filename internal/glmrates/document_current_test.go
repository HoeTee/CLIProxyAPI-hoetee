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

func TestParseNovember24OfficialDocument(t *testing.T) {
	raw, err := os.ReadFile("testdata/official-overview-2026-11-24.md")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	c, err := ParseDocument(raw, at)
	if err != nil {
		t.Fatal(err)
	}
	p, err := catalogRates(c, at).Price("glm-5.3-flash", "standard")
	if err != nil || p.Input != "1.15" || p.Cached != "0.28" || p.Output != "4" {
		t.Fatalf("wrong current Flash coefficients: %+v, %v", p, err)
	}
	p, err = catalogRates(c, at).Price("glm-5.4", "standard")
	if err != nil || p.Input != "4.6" || p.Cached != "1.1" || p.Output != "16" {
		t.Fatalf("lost GLM-5.4: %+v, %v", p, err)
	}
}

func TestParsePromotionWithOfficialGuideReference(t *testing.T) {
	raw, err := os.ReadFile("testdata/official-overview-guide-reference.md")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 29, 3, 0, 0, 0, time.UTC)
	catalog, err := ParseDocument(raw, at)
	if err != nil {
		t.Fatal(err)
	}
	flash := catalog.Models["glm-5.3-flash"]
	if flash.Input != "1.15" || flash.Promotion == nil || flash.Promotion.OriginalInput != "2.3" {
		t.Fatalf("official guide changed billing evidence: %+v", flash)
	}
	foreignGuide := bytes.Replace(raw, []byte("https://docs.bigmodel.cn/cn/coding-plan/learning-resources/"), []byte("https://example.invalid/cn/coding-plan/learning-resources/"), 1)
	if _, err = ParseDocument(foreignGuide, at); err == nil {
		t.Fatal("untrusted guide suffix was accepted")
	}
}

func currentOfficialDocument(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/official-overview-2026-11-24.md")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestPromotionalRateBoundariesPersistAndDoNotCompound(t *testing.T) {
	at, _ := time.Parse(time.RFC3339, "2026-11-24T10:00:00+08:00")
	c, err := ParseDocument(currentOfficialDocument(t), at)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ at, input, multiplier string }{
		{"2026-11-23T23:59:59+08:00", "2.3", "0.50"},
		{"2026-11-24T00:00:00+08:00", "1.15", "0.50"},
		{"2026-11-24T14:00:00+08:00", "1.15", "1"},
		{"2026-12-24T23:59:59+08:00", "1.15", "0.50"},
		{"2026-12-25T00:00:00+08:00", "2.3", "0.50"},
	} {
		t.Run(tc.at, func(t *testing.T) {
			when, _ := time.Parse(time.RFC3339, tc.at)
			p, err := catalogRates(c, when).Price("glm-5.3-flash", "standard")
			if err != nil || p.Input != tc.input || p.Multiplier != tc.multiplier {
				t.Fatalf("wrong dated rate: %+v %v", p, err)
			}
		})
	}
	s, err := Open(filepath.Join(t.TempDir(), "rates.json"))
	if err != nil {
		t.Fatal(err)
	}
	s.nowFunc = func() time.Time { return at }
	for i := 0; i < 2; i++ {
		if _, err := s.Sync(context.Background(), serveDocument(currentOfficialDocument(t))); err != nil {
			t.Fatal(err)
		}
	}
	rates, err := s.RatesAt(at)
	if err != nil {
		t.Fatal(err)
	}
	p, err := rates.Price("glm-5.3-flash", "standard")
	if err != nil || p.Input != "1.15" || p.Cached != "0.28" || p.Output != "4" {
		t.Fatalf("sync compounded promotion: %+v %v", p, err)
	}
	reopened, err := Open(s.path)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := reopened.RatesAt(time.Date(2026, 12, 25, 0, 0, 0, 0, time.FixedZone("CST", 8*3600)))
	expired, _ := after.Price("glm-5.3-flash", "standard")
	if expired.Input != "2.3" || expired.Cached != "0.56" || expired.Output != "8" {
		t.Fatalf("restart lost original rates: %+v", expired)
	}
	if p.Input != "1.15" {
		t.Fatal("dispatch price changed after promotion expiry")
	}
	snapshot := reopened.Snapshot()
	snapshot.Catalog.Models["glm-5.3-flash"].Promotion.OriginalInput = "999"
	if reopened.Snapshot().Catalog.Models["glm-5.3-flash"].Promotion.OriginalInput != "2.3" {
		t.Fatal("snapshot leaked promotion mutation")
	}
	reopened.nowFunc = func() time.Time { return at.AddDate(1, 0, 0) }
	if _, err := reopened.Sync(context.Background(), serveDocument(currentOfficialDocument(t))); err != nil {
		t.Fatal(err)
	}
	nextYearRates, err := reopened.RatesAt(at.AddDate(1, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	nextYearPrice, _ := nextYearRates.Price("glm-5.3-flash", "standard")
	if nextYearPrice.Input != "2.3" {
		t.Fatalf("unchanged source reactivated last year's promotion: %+v", nextYearPrice)
	}
	storedBefore, err := os.ReadFile(reopened.path)
	if err != nil {
		t.Fatal(err)
	}
	broken := bytes.Replace(currentOfficialDocument(t), []byte("~~2.3~~ 1.15"), []byte("~~2.3~~ 1.15 × 2"), 1)
	before := reopened.Snapshot()
	if _, err := reopened.Sync(context.Background(), serveDocument(broken)); err == nil {
		t.Fatal("accepted ambiguous replacement during sync")
	}
	storedAfter, err := os.ReadFile(reopened.path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(storedBefore, storedAfter) || reopened.Snapshot().Catalog.Version != before.Catalog.Version {
		t.Fatal("failed promotional update overwrote last verified catalog")
	}
}

func TestCurrentOfficialDocumentRejectsAmbiguousChanges(t *testing.T) {
	raw := string(currentOfficialDocument(t))
	for _, tc := range []struct{ name, from, to string }{
		{"coefficient suffix", "~~2.3~~ 1.15", "~~2.3~~ 1.15 × 2"},
		{"two active numbers", "~~2.3~~ 1.15", "~~2.3~~ 1.15 2.3"},
		{"two old numbers", "~~2.3~~ 1.15", "~~2.3 4.6~~ 1.15"},
		{"unclosed deletion", "~~2.3~~ 1.15", "~~2.3 1.15"},
		{"partial replacement", "~~2.3~~ 1.15", "1.15"},
		{"wrong discount", "~~2.3~~ 1.15", "~~2.3~~ 1.2"},
		{"missing promotion", "**限时活动**", "**活动结束**"},
		{"ambiguous promotion suffix", "即可用额度为原来的 2 倍。", "即可用额度为原来的 2 倍，周末另算。"},
		{"invalid date", "11 月 24 日至 12 月 24 日", "13 月 24 日至 12 月 24 日"},
		{"unknown formula suffix", "/ 10000", "/ 10000 × 2"},
		{"ambiguous tool number", "<td>1.2</td>", "<td>1 . 2</td>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(raw, tc.from) {
				t.Fatalf("missing fixture text %q", tc.from)
			}
			if _, err := ParseDocument([]byte(strings.Replace(raw, tc.from, tc.to, 1)), time.Now()); err == nil {
				t.Fatal("accepted ambiguous document")
			}
		})
	}
}

func TestHTMLDeletedCoefficientAndLineBreak(t *testing.T) {
	raw := string(currentOfficialDocument(t))
	raw = strings.Replace(raw, "GLM-5.3-Flash\\\n", "GLM-5.3-Flash<br/>\n", 1)
	for _, pair := range [][2]string{{"~~2.3~~ 1.15", "<del>2.3</del>1.15"}, {"~~0.56~~ 0.28", "<s>0.56</s> 0.28"}, {"~~8~~ 4", "<del>8</del> 4"}} {
		raw = strings.Replace(raw, pair[0], pair[1], 1)
	}
	c, err := ParseDocument([]byte(raw), time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC))
	if err != nil || c.Models["glm-5.3-flash"].Input != "1.15" {
		t.Fatalf("HTML formatting not parsed: %+v %v", c.Models, err)
	}
}

func TestPromotionDateYearAndTimezone(t *testing.T) {
	for _, tc := range []struct {
		at, start, end                           string
		firstMonth, firstDay, lastMonth, lastDay int
	}{
		{"2026-11-24T10:00:00+08:00", "2026-11-23T16:00:00Z", "2026-12-24T16:00:00Z", 11, 24, 12, 24},
		{"2027-01-01T10:00:00+08:00", "2026-11-23T16:00:00Z", "2026-12-24T16:00:00Z", 11, 24, 12, 24},
		{"2027-01-01T10:00:00+08:00", "2026-12-23T16:00:00Z", "2027-01-23T16:00:00Z", 12, 24, 1, 23},
	} {
		at, _ := time.Parse(time.RFC3339, tc.at)
		start, end, err := promotionDates(tc.firstMonth, tc.firstDay, tc.lastMonth, tc.lastDay, at, 480)
		if err != nil || start.UTC().Format(time.RFC3339) != tc.start || end.UTC().Format(time.RFC3339) != tc.end {
			t.Fatalf("wrong inferred interval: %s %s %v", start, end, err)
		}
	}
}
