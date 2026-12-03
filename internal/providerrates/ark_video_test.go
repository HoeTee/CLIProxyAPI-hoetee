package providerrates

import (
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
)

func TestArkVideoRateConditions(t *testing.T) {
	at := time.Date(2026, 12, 3, 2, 0, 0, 0, time.UTC)
	source := officialURLs[arkplan.Protocol]
	digest := strings.Repeat("a", 64)
	document := `
### 视频生成模型
> AFP 计算公式 = 消耗的 token / 10,000 × 抵扣系数
|模型名称|输出条件|输入条件|抵扣系数|
|---|---|---|---|
|doubao-seedance-2.0|输出视频分辨率为 480p，720p|输入包含视频|140|
|^^|输出视频分辨率为 480p，720p|输入不含视频|230|
|^^|输出视频分辨率为 1080p|输入包含视频|155|
|^^|输出视频分辨率为 1080p|输入不含视频|255|
|^^|输出视频分辨率为 4K|输入包含视频|80|
|^^|输出视频分辨率为 4K|输入不含视频|130|
|doubao-seedance-2.0-fast|输出视频分辨率为 480p，720p|输入包含视频|110|
|^^|输出视频分辨率为 480p，720p|输入不含视频|185|
### Next section
`
	catalog := buildArkVideoCatalog(source, digest, []byte(document), nil, at)
	if catalog == nil || catalog.ValidUntil != at.Add(48*time.Hour) {
		t.Fatal("official video tariff did not publish")
	}
	for _, row := range []struct {
		model, resolution string
		inputVideo        bool
		afp               string
	}{
		{"doubao-seedance-2.0", "480p", false, "3450"},
		{"doubao-seedance-2.0", "720p", true, "2100"},
		{"doubao-seedance-2.0", "1080p", true, "2325"},
		{"doubao-seedance-2.0", "4k", false, "1950"},
		{"doubao-seedance-2.0-fast", "720p", true, "1650"},
		{"doubao-seedance-2.0-fast", "1080p", false, ""},
	} {
		got, priced := arkplan.VideoCharge(catalog.Freeze(row.model, row.inputVideo), row.resolution, 150000)
		if row.afp == "" && priced || row.afp != "" && (!priced || got.String() != row.afp) {
			t.Errorf("%+v produced %s, priced=%t", row, got, priced)
		}
	}
	changed := strings.Replace(document, "输入包含视频|155", "输入不含视频|155", 1)
	kept := buildArkVideoCatalog(source, strings.Repeat("b", 64), []byte(changed), catalog, at.Add(time.Hour))
	if kept != catalog || kept.ValidUntil != at.Add(48*time.Hour) {
		t.Fatal("ambiguous refresh should leave the original video tariff and expiry intact")
	}
}
