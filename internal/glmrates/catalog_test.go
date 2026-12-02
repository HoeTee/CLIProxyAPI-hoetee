package glmrates

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func officialDocument(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/official-overview.md")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

type documentDoer func(*http.Request) (*http.Response, error)

func (f documentDoer) Do(r *http.Request) (*http.Response, error) { return f(r) }

func serveDocument(raw []byte) HTTPDoer {
	return documentDoer(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != DocumentURL || r.Method != http.MethodGet || r.Header.Get("Authorization") != "" {
			return nil, errors.New("unexpected request or credential forwarding")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(raw)), Request: r}, nil
	})
}

func TestParseOfficialDocumentAndDispatchPrices(t *testing.T) {
	raw := officialDocument(t)
	observed := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	c, err := ParseDocument(raw, observed)
	if err != nil {
		t.Fatal(err)
	}
	if c.Models["glm-5.4"] != (ModelRate{Input: "4.6", Cached: "1.1", Output: "16"}) || c.Divisor != 10000 || c.Unit != "points" {
		t.Fatalf("wrong GLM-5.4 coefficients: %+v", c)
	}
	if c.OffPeakMultiplier != "0.50" || c.Peak.StartMinute != 840 || c.Peak.EndMinute != 1080 || c.Peak.UTCOffsetMinutes != 480 {
		t.Fatalf("wrong time rules: %+v", c)
	}
	s := &Store{current: Snapshot{Catalog: c}}
	for _, tc := range []struct {
		time       string
		multiplier string
	}{
		{"2026-11-24T13:59:00+08:00", "0.50"},
		{"2026-11-24T14:00:00+08:00", "1"},
		{"2026-11-24T17:59:00+08:00", "1"},
		{"2026-11-24T18:00:00+08:00", "0.50"},
		{"2026-11-28T15:00:00+08:00", "0.50"},
	} {
		at, _ := time.Parse(time.RFC3339, tc.time)
		r, errRate := s.RatesAt(at)
		if errRate != nil {
			t.Fatal(errRate)
		}
		p, errPrice := r.Price("glm-5.4", "standard")
		if errPrice != nil || p.Multiplier != tc.multiplier || r.ToolRates["mcp_search"] != "1.2" {
			t.Fatalf("at %s price=%+v err=%v", tc.time, p, errPrice)
		}
	}
}

func TestInvalidOfficialDocumentDoesNotInventRates(t *testing.T) {
	original := string(officialDocument(t))
	for _, tc := range []struct {
		name, from, to string
	}{
		{"missing coefficient", "<td>4.6</td>", "<td></td>"},
		{"negative coefficient", "<td>4.6</td>", "<td>-4.6</td>"},
		{"null coefficient", "<td>4.6</td>", "<td>null</td>"},
		{"missing header", "Cached Input 抵扣系数", "Unknown coefficient"},
		{"currency formula", "/ 10000", "元 / 10000"},
		{"changed operator", "输入 Token × Input", "输入 Token / Input"},
		{"zero divisor", "/ 10000", "/ 0"},
		{"unknown time", "14:00～18:00", "14:00 until 18:00"},
		{"reversed time", "14:00～18:00", "18:00～14:00"},
		{"invalid minute", "14:00～18:00", "14:90～18:00"},
		{"unknown discount", "50%", "half"},
		{"invalid discount", "50%", "150%"},
		{"missing tool", "<td>开源仓库</td>", "<td>unknown tool</td>"},
		{"duplicate model", "<td>GLM-5.3</td>", "<td>GLM-5.4</td>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(original, tc.from) {
				t.Fatalf("fixture missing %q", tc.from)
			}
			raw := strings.Replace(original, tc.from, tc.to, 1)
			if _, err := ParseDocument([]byte(raw), time.Now()); err == nil {
				t.Fatal("accepted incomplete or ambiguous pricing document")
			}
		})
	}
	for _, raw := range [][]byte{nil, []byte("null"), []byte("{}"), []byte(""), {0xff}, bytes.Repeat([]byte("x"), maxDocumentBytes+1)} {
		if _, err := ParseDocument(raw, time.Now()); err == nil {
			t.Fatal("accepted non-document")
		}
	}
	zero := strings.Replace(original, "<td>4.6</td>", "<td>0</td>", 1)
	if _, err := ParseDocument([]byte(zero), time.Now()); err != nil {
		t.Fatalf("explicit zero is a valid coefficient: %v", err)
	}
}

func TestMarkdownCoefficientTableAndPrecision(t *testing.T) {
	raw := string(officialDocument(t))
	start, end := strings.Index(raw, "<table>"), strings.Index(raw, "</table>")+len("</table>")
	markdown := `| 产品类型 | 产品名称 | Input 抵扣系数 | Cached Input 抵扣系数 | Output 抵扣系数 |
| --- | --- | --- | --- | --- |
| 模型 | GLM-5.4 | 4.60000000000001 | 1.1 | 16 |
| 模型 | GLM-5.3 | 6.9 | 1.7 | 24 |
| 模型 | GLM-5.3-Flash（含视觉理解 MCP） | 2.3 | 0.56 | 8 |
| MCP 工具 | 联网搜索 | — | — | 1.2 |
| MCP 工具 | 网页读取 | — | — | 1.2 |
| MCP 工具 | 开源仓库 | — | — | 1.2 |
`
	catalog, err := ParseDocument([]byte(raw[:start]+markdown+raw[end:]), time.Now())
	if err != nil || catalog.Models["glm-5.4"].Input != "4.60000000000001" {
		t.Fatalf("markdown table or exact decimal precision lost: %v %+v", err, catalog)
	}
}

func TestCatalogPersistsAndFailuresKeepLastGoodRates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "glm-rate-catalog.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.RatesAt(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Price("glm-5.4", "standard"); err == nil {
		t.Fatal("bootstrap invented a new model rate")
	}
	if _, err = r.Price("glm-5.3", "standard"); err != nil {
		t.Fatal("bootstrap lost existing model", err)
	}
	if _, err = s.Sync(context.Background(), serveDocument(officialDocument(t))); err != nil {
		t.Fatal(err)
	}
	before := s.Snapshot()
	storedBefore, _ := os.ReadFile(path)
	failures := []HTTPDoer{
		documentDoer(func(*http.Request) (*http.Response, error) { return nil, errors.New("network down") }),
		serveDocument([]byte("page changed")),
		documentDoer(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(strings.NewReader("maintenance"))}, nil
		}),
	}
	for _, client := range failures {
		after, errSync := s.Sync(context.Background(), client)
		if errSync == nil || after.LastError == "" || !reflect.DeepEqual(before.Catalog, after.Catalog) {
			t.Fatalf("failure replaced verified rates: err=%v snapshot=%+v", errSync, after)
		}
		storedAfter, _ := os.ReadFile(path)
		if !bytes.Equal(storedBefore, storedAfter) {
			t.Fatal("failed sync changed durable snapshot")
		}
	}
	reopened, err := Open(path)
	if err != nil || !reflect.DeepEqual(before.Catalog, reopened.Snapshot().Catalog) || reopened.Snapshot().Bootstrap {
		t.Fatalf("restart lost rate snapshot: %v", err)
	}
	if err = os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	corrupt, err := Open(path)
	if err == nil || corrupt == nil || !corrupt.Snapshot().Bootstrap || corrupt.Snapshot().LastError == "" {
		t.Fatal("corrupt storage was silently treated as a fresh successful catalog")
	}
	if _, err = corrupt.RatesAt(time.Now()); err != nil {
		t.Fatal("bootstrap must keep old verified rates usable", err)
	}
}

func TestSnapshotsRemainIndependentDuringSyncAndRateUpdates(t *testing.T) {
	s, _ := Open("")
	if _, err := s.Sync(context.Background(), serveDocument(officialDocument(t))); err != nil {
		t.Fatal(err)
	}
	frozen, _ := s.RatesAt(time.Now())
	snapshot := s.Snapshot()
	snapshot.Catalog.Models["glm-5.4"] = ModelRate{Input: "999", Cached: "999", Output: "999"}
	snapshot.Catalog.ToolRates["mcp_search"] = "999"
	snapshot.Catalog.Peak.Weekdays[0] = time.Sunday
	if s.Snapshot().Catalog.Models["glm-5.4"].Input != "4.6" {
		t.Fatal("snapshot mutation leaked into store")
	}
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	changed := bytes.Replace(officialDocument(t), []byte("<td>4.6</td>"), []byte("<td>8.25</td>"), 1)
	go func() {
		_, err := s.Sync(context.Background(), documentDoer(func(r *http.Request) (*http.Response, error) {
			close(started)
			<-release
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(changed)), Request: r}, nil
		}))
		done <- err
	}()
	<-started
	if s.Snapshot().Catalog.Models["glm-5.4"].Input != "4.6" {
		t.Fatal("in-flight network request changed live rates")
	}
	if _, err := s.RatesAt(time.Now()); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	current, _ := s.RatesAt(time.Now())
	pOld, _ := frozen.Price("glm-5.4", "standard")
	pNew, _ := current.Price("glm-5.4", "standard")
	if pOld.Input != "4.6" || pNew.Input != "8.25" || frozen.Version == current.Version {
		t.Fatal("new sync changed a previously frozen request or did not publish its new version")
	}
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Go(func() {
			for j := 0; j < 20; j++ {
				_ = s.Snapshot()
				_, _ = s.RatesAt(time.Now())
			}
		})
	}
	wg.Wait()
}

func TestFailedPersistenceCannotPublishNewRates(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(filepath.Join(dir, "catalog.json"))
	if _, err := s.Sync(context.Background(), serveDocument(officialDocument(t))); err != nil {
		t.Fatal(err)
	}
	before := s.Snapshot()
	s.path = dir
	if _, err := s.Sync(context.Background(), serveDocument(bytes.ReplaceAll(officialDocument(t), []byte("<td>4.6</td>"), []byte("<td>9</td>")))); err == nil {
		t.Fatal("published rates after persistence failed")
	}
	if !reflect.DeepEqual(before.Catalog, s.Snapshot().Catalog) {
		t.Fatal("persistence failure altered live rates")
	}
}

func TestSuccessiveSyncReplacesDurableCatalog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.json")
	s, _ := Open(path)
	raw := officialDocument(t)
	if _, err := s.Sync(context.Background(), serveDocument(raw)); err != nil {
		t.Fatal(err)
	}
	first, _ := os.ReadFile(path)
	changed := bytes.Replace(raw, []byte("<td>4.6</td>"), []byte("<td>4.7</td>"), 1)
	if _, err := s.Sync(context.Background(), serveDocument(changed)); err != nil {
		t.Fatal(err)
	}
	second, _ := os.ReadFile(path)
	reopened, err := Open(path)
	if err != nil || bytes.Equal(first, second) || reopened.Snapshot().Catalog.Models["glm-5.4"].Input != "4.7" {
		t.Fatalf("updated durable catalog not restored: %v", err)
	}
}

func TestSyncRejectsMissingPreviouslyVerifiedModelAndUnsafeResponses(t *testing.T) {
	s, _ := Open("")
	raw := officialDocument(t)
	if _, err := s.Sync(context.Background(), serveDocument(raw)); err != nil {
		t.Fatal(err)
	}
	before := s.Snapshot()
	if before.LastCheckedAt.IsZero() || before.LastSuccessAt.Before(before.LastCheckedAt) {
		t.Fatalf("missing GLM check status: %+v", before)
	}
	replaced := bytes.Replace(raw, []byte("<td>GLM-5.4</td>"), []byte("<td>GLM-5.5</td>"), 1)
	for _, doer := range []HTTPDoer{
		serveDocument(replaced),
		serveDocument(bytes.Repeat([]byte("x"), maxDocumentBytes+1)),
		documentDoer(func(*http.Request) (*http.Response, error) { return nil, nil }),
		documentDoer(func(r *http.Request) (*http.Response, error) {
			other, _ := http.NewRequest(http.MethodGet, "https://example.invalid/overview.md", nil)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(raw)), Request: other}, nil
		}),
	} {
		if _, err := s.Sync(context.Background(), doer); err == nil {
			t.Fatal("accepted missing model or unsafe document response")
		}
		after := s.Snapshot()
		if !reflect.DeepEqual(before.Catalog, after.Catalog) || !before.LastSuccessAt.Equal(after.LastSuccessAt) {
			t.Fatal("unsafe sync replaced last good catalog")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Sync(ctx, documentDoer(func(*http.Request) (*http.Response, error) {
		t.Fatal("canceled sync made a network request")
		return nil, nil
	})); !errors.Is(err, context.Canceled) {
		t.Fatalf("wrong cancellation error: %v", err)
	}
}
