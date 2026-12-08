package providerrates

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmrates"
)

var arkVideoSection = regexp.MustCompile(`(?ms)^### 视频生成模型[ \t]*\r?\n(.*?)^#{1,3} `)

type arkVideoCatalog struct {
	arkplan.VideoRates
	Digest     string    `json:"document_sha256"`
	ValidFrom  time.Time `json:"valid_from"`
	ValidUntil time.Time `json:"valid_until"`
}

func buildArkVideoCatalog(source, digest string, body []byte, previous *arkVideoCatalog, at time.Time) *arkVideoCatalog {
	matches := arkVideoSection.FindAllStringSubmatch(string(body), -1)
	if len(matches) != 1 || !strings.Contains(matches[0][1], "消耗的 token / 10,000 × 抵扣系数") {
		return previous
	}
	const header = "模型名称|输出条件|输入条件|抵扣系数"
	prices := make(map[string]arkplan.VideoPrice)
	var model string
	inTable := false
	for line := range strings.SplitSeq(matches[0][1], "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		if !inTable {
			if strings.Join(cells, "|") != header {
				return previous
			}
			inTable = true
			continue
		}
		if len(cells) != 4 {
			return previous
		}
		if cells[0] != "^^" {
			model = cells[0]
		}
		if !arkplan.SupportsVideoModel(model) {
			continue
		}
		var resolutions []string
		switch cells[1] {
		case "输出视频分辨率为 480p，720p":
			resolutions = []string{"480p", "720p"}
		case "输出视频分辨率为 1080p":
			resolutions = []string{"1080p"}
		case "输出视频分辨率为 4K":
			resolutions = []string{"4k"}
		default:
			return previous
		}
		value, err := strconv.ParseInt(cells[3], 10, 32)
		if err != nil || value <= 0 {
			return previous
		}
		for _, resolution := range resolutions {
			key := model + ":" + resolution
			price := prices[key]
			switch {
			case cells[2] == "输入包含视频" && price.WithVideo == 0:
				price.WithVideo = value
			case cells[2] == "输入不含视频" && price.WithoutVideo == 0:
				price.WithoutVideo = value
			default:
				return previous
			}
			prices[key] = price
		}
	}
	video := &arkVideoCatalog{VideoRates: arkplan.VideoRates{Source: source, Prices: prices}, Digest: digest,
		ValidFrom: at, ValidUntil: at.Add(arkVerificationTTL)}
	video.Version = video.version()
	if !video.valid() {
		return previous
	}
	if previous != nil && previous.Version == video.Version && at.Before(previous.ValidUntil) {
		video.ValidFrom = previous.ValidFrom
	}
	return video
}

func (v arkVideoCatalog) version() string {
	encoded, _ := json.Marshal(v.Prices)
	return fmt.Sprintf("official-video-%x", sha256.Sum256([]byte(v.Source+"\n"+v.Digest+"\n"+string(encoded))))
}

func (v arkVideoCatalog) valid() bool {
	if v.Source == "" || glmrates.ValidateSourceURL(v.Source) != nil || !sha256Hex.MatchString(v.Digest) || v.Version != v.version() ||
		v.ValidFrom.IsZero() || !v.ValidUntil.After(v.ValidFrom) || len(v.Prices) == 0 {
		return false
	}
	for key, price := range v.Prices {
		model, resolution, ok := strings.Cut(key, ":")
		if !ok || !arkplan.SupportsVideoModel(model) || price.WithVideo <= 0 || price.WithoutVideo <= 0 {
			return false
		}
		switch resolution {
		case "480p", "720p", "1080p", "4k":
		default:
			return false
		}
	}
	return true
}
