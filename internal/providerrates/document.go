package providerrates

import (
	"bytes"
	"errors"
	"math/big"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmrates"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	"golang.org/x/net/html"
)

type sourceDocument struct {
	tables [][][]string
	fast   [][]string
	text   string
}

var codexTextModel = regexp.MustCompile(`^gpt-[0-9]+(?:\.[0-9]+)?(?:-[a-z0-9]+)*$`)
var deepSeekModel = regexp.MustCompile(`^deepseek-[a-z0-9]+(?:-[a-z0-9]+)*$`)
var decimal = regexp.MustCompile(`^(?:[0-9]+|[0-9]{1,3}(?:,[0-9]{3})+)(?:\.[0-9]+)?$`)
var businessFast = regexp.MustCompile(`(?i)Fast mode: When using credits, Fast mode is (?:usually\s+)?charged at ([0-9]+(?:\.[0-9]+)?)\s*[x×] the Standard rate for the same model\. Supported models include ([^.;]+(?:\.[0-9][^.;]*)*)`)
var codexNameInText = regexp.MustCompile(`(?i)GPT-[0-9]+(?:\.[0-9]+)? [a-z0-9]+`)
var officialVersion = regexp.MustCompile(`^official-[a-f0-9]{64}$`)
var sha256Hex = regexp.MustCompile(`^[a-f0-9]{64}$`)
var fastSection = regexp.MustCompile(`(?ms)^## Speed multipliers\s*\n.*?^Fast\s*\n(.*?)^Ultrafast\s*$`)
var markdownHeading = regexp.MustCompile(`(?m)^## (.+?)\s*$`)

func readDocument(profile string, raw []byte) (sourceDocument, error) {
	if !utf8.Valid(raw) {
		return sourceDocument{}, errors.New("official rate document is not valid UTF-8")
	}
	source := raw
	if profile == CodexPersonal {
		var found bool
		source, found = markdownSection(raw, "Token rates")
		if !found {
			return sourceDocument{}, errors.New("official personal Codex rate section is missing")
		}
	}
	root, err := html.Parse(bytes.NewReader(source))
	if err != nil {
		return sourceDocument{}, errors.New("official rate document could not be parsed")
	}
	doc := sourceDocument{}
	if profile != CodexBusiness {
		doc.text = nodeText(root, false)
	}
	workHeading := byte(0)
	var workText strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "script", "style", "template", "noscript":
				return
			case "h1", "h2", "h3", "h4", "h5", "h6":
				if profile == CodexBusiness {
					if strings.EqualFold(nodeText(n, false), "ChatGPT Work and Codex") {
						workHeading = n.Data[1]
					} else if n.Data[1] <= workHeading {
						workHeading = 0
					}
				}
			case "table":
				if profile != CodexBusiness || workHeading != 0 {
					if rows := htmlRows(n); len(rows) > 0 {
						doc.tables = append(doc.tables, rows)
					}
				}
				return
			case "p", "li":
				if profile == CodexBusiness && workHeading != 0 {
					workText.WriteString(nodeText(n, false))
					workText.WriteByte(' ')
					return
				}
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(root)
	if profile == CodexPersonal {
		doc.tables = append(doc.tables, markdownRows(string(source))...)
		if match := fastSection.FindStringSubmatch(string(raw)); len(match) == 2 {
			if tables := markdownRows(match[1]); len(tables) == 1 {
				doc.fast = tables[0]
			}
		}
	} else if profile == CodexBusiness {
		doc.text = workText.String()
	}
	return doc, nil
}

func markdownSection(raw []byte, title string) ([]byte, bool) {
	headings := markdownHeading.FindAllSubmatchIndex(raw, -1)
	for i, match := range headings {
		if !strings.EqualFold(strings.TrimSpace(string(raw[match[2]:match[3]])), title) {
			continue
		}
		end := len(raw)
		if i+1 < len(headings) {
			end = headings[i+1][0]
		}
		return raw[match[1]:end], true
	}
	return nil, false
}

func htmlRows(root *html.Node) [][]string {
	var rows [][]string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "tr" {
			var row []string
			merged := false
			for child := n.FirstChild; child != nil; child = child.NextSibling {
				if child.Type == html.ElementNode && (child.Data == "td" || child.Data == "th") {
					row = append(row, nodeText(child, true))
					for _, attr := range child.Attr {
						merged = merged || attr.Key == "colspan"
					}
				}
			}
			// Single-cell colspans contain explanatory notes in the personal
			// Codex table rather than model data.
			if len(row) == 1 && merged {
				return
			}
			if len(row) > 0 {
				rows = append(rows, row)
			}
			return
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(root)
	return rows
}

func nodeText(root *html.Node, tableCell bool) string {
	var buf strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			buf.WriteString(n.Data)
			return
		}
		if n.Type == html.ElementNode {
			switch n.Data {
			case "script", "style", "template", "noscript":
				return
			case "sup":
				if tableCell {
					return
				}
			case "br":
				if tableCell {
					buf.WriteString(" / ")
				} else {
					buf.WriteByte(' ')
				}
				return
			case "p", "div", "article", "section", "li", "h1", "h2", "h3", "td", "th", "tr":
				buf.WriteByte(' ')
				defer buf.WriteByte(' ')
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(root)
	return strings.Join(strings.Fields(buf.String()), " ")
}

func markdownRows(raw string) [][][]string {
	var tables [][][]string
	var rows [][]string
	flush := func() {
		if len(rows) > 1 {
			tables = append(tables, rows)
		}
		rows = nil
	}
	replacer := strings.NewReplacer("<br />", " / ", "<br/>", " / ", "<br>", " / ")
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") || !strings.HasSuffix(line, "|") {
			flush()
			continue
		}
		row := strings.Split(strings.Trim(line, "|"), "|")
		for i, value := range row {
			row[i] = strings.TrimSpace(replacer.Replace(value))
		}
		if strings.Trim(strings.Join(row, ""), "-: ") != "" {
			rows = append(rows, row)
		}
	}
	flush()
	return tables
}

func parseCodex(profile string, doc sourceDocument) (map[string]quotameter.Price, error) {
	var catalog map[string]quotameter.Price
	knownShape := false
	for _, rows := range doc.tables {
		columns, ok := tableColumns(rows)
		if !ok {
			continue
		}
		prices, err := parseCodexRows(rows, columns)
		if err != nil || !hasBaseline(prices, "standard") {
			continue
		}
		if catalog != nil {
			return nil, errors.New("official Codex token rate table is ambiguous")
		}
		catalog = prices
		knownShape = len(rows[0]) == 4 && columns == [4]int{0, 1, 2, 3}
	}
	if catalog == nil || !knownShape {
		return nil, errors.New("official Codex token rate table could not be verified")
	}
	return applyCodexFast(profile, doc, catalog)
}

func tableColumns(rows [][]string) ([4]int, bool) {
	columns := codexColumns(rows[0])
	for _, column := range columns {
		if column < 0 || column >= len(rows[0]) {
			return columns, false
		}
	}
	return columns, true
}

func codexColumns(header []string) [4]int {
	columns := [4]int{-1, -1, -1, -1}
	hasUnit := false
	for i, title := range header {
		title = strings.ToLower(title)
		title = strings.NewReplacer("-", " ", "/", " ", "(", " ", ")", " ", "1 million", "1m", "million", "1m").Replace(title)
		title = strings.Join(strings.Fields(title), " ")
		if strings.Contains(title, "credit") && strings.Contains(title, "1m") {
			hasUnit = true
		}
		kind := -1
		switch {
		case strings.HasPrefix(title, "output") && strings.Contains(title, "token"):
			kind = 3
		case (strings.Contains(title, "cached") || strings.Contains(title, "cache hit")) &&
			strings.Contains(title, "input") && !strings.Contains(title, "uncached") && !strings.Contains(title, "non cached"):
			kind = 2
		case strings.Contains(title, "input") && strings.Contains(title, "token"):
			kind = 1
		case title == "model" || title == "model name" || (strings.HasPrefix(title, "credits per") && strings.Contains(title, "1m")):
			kind = 0
		}
		if kind < 0 {
			continue
		}
		if columns[kind] != -1 {
			return [4]int{-1, -1, -1, -1}
		}
		columns[kind] = i
	}
	if !hasUnit {
		return [4]int{-1, -1, -1, -1}
	}
	return columns
}

func parseCodexRows(rows [][]string, columns [4]int) (map[string]quotameter.Price, error) {
	catalog := make(map[string]quotameter.Price)
	for _, row := range rows[1:] {
		if len(row) != len(rows[0]) {
			return nil, errors.New("official Codex rate row has unexpected columns")
		}
		model := codexID(row[columns[0]])
		if !codexTextModel.MatchString(model) {
			continue
		}
		input := amount(row[columns[1]], "credits")
		cached := amount(row[columns[2]], "credits")
		output := amount(row[columns[3]], "credits")
		key := model + ":standard"
		if input == "" || cached == "" || output == "" {
			return nil, errors.New("official Codex rate row lacks exact token prices")
		}
		if _, exists := catalog[key]; exists {
			return nil, errors.New("official Codex rate row repeats a model")
		}
		catalog[key] = quotameter.Price{Input: input, Cached: cached, Output: output, Divisor: 1_000_000, Multiplier: "1"}
	}
	return catalog, nil
}

func codexID(raw string) string {
	return strings.NewReplacer(" ", "-", "‑", "-", "–", "-").Replace(strings.ToLower(strings.TrimSpace(raw)))
}

func amount(raw, unit string) string {
	raw = strings.TrimSpace(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), unit))
	if !decimal.MatchString(raw) {
		return ""
	}
	return strings.ReplaceAll(raw, ",", "")
}

func hasBaseline(prices map[string]quotameter.Price, speed string) bool {
	for _, model := range []string{"gpt-6.1-sol", "gpt-6.2-sol", "gpt-6-luna"} {
		if _, ok := prices[model+":"+speed]; !ok {
			return false
		}
	}
	return true
}

func applyCodexFast(profile string, doc sourceDocument, prices map[string]quotameter.Price) (map[string]quotameter.Price, error) {
	if profile == CodexBusiness {
		matches := businessFast.FindAllStringSubmatch(doc.text, 2)
		if len(matches) == 1 {
			for _, model := range codexNameInText.FindAllString(matches[0][2], -1) {
				addFast(prices, codexID(model), matches[0][1])
			}
		}
	} else if len(doc.fast) > 0 && len(doc.fast[0]) == 3 &&
		strings.EqualFold(doc.fast[0][0], "model") && strings.EqualFold(doc.fast[0][2], "credits / payg") {
		for _, row := range doc.fast[1:] {
			if len(row) != 3 || !strings.HasSuffix(row[2], "x") {
				continue
			}
			for _, model := range strings.Split(row[0], "/") {
				addFast(prices, codexID(model), amount(row[2], "x"))
			}
		}
	}
	if !hasBaseline(prices, "fast") {
		return nil, errors.New("official Codex Fast credit multipliers could not be verified")
	}
	return prices, nil
}

func addFast(prices map[string]quotameter.Price, model, multiplier string) {
	base, ok := prices[model+":standard"]
	factor, valid := new(big.Rat).SetString(multiplier)
	if ok && valid && factor.Sign() > 0 {
		base.Multiplier = multiplier
		prices[model+":fast"] = base
	}
}

func parseDeepSeek(doc sourceDocument) (map[string]quotameter.Price, map[string]quotameter.Price, error) {
	schedule := strings.NewReplacer(" ", "", "、", ",", "－", "-", "–", "-").Replace(doc.text)
	for _, proof := range []string{"北京时间周一至周五", "中国法定节假日", "9:00-12:00", "14:00-18:00"} {
		if !strings.Contains(schedule, proof) {
			return nil, nil, errors.New("official DeepSeek pricing schedule could not be verified")
		}
	}
	for _, rows := range doc.tables {
		header := rows[0]
		if len(header) < 3 || header[0] != "模型" {
			continue
		}
		models := header[1:]
		validModels := true
		for _, model := range models {
			validModels = validModels && deepSeekModel.MatchString(model)
		}
		if !validModels {
			continue
		}
		field := ""
		prices := map[string]map[string][]string{"off": {}, "peak": {}}
		for _, row := range rows[1:] {
			firstPrice := len(row) - len(models)
			if firstPrice < 1 {
				continue
			}
			labels := strings.Join(row[:firstPrice], " ")
			switch {
			case strings.Contains(labels, "百万tokens输入") && strings.Contains(labels, "缓存命中"):
				field = "cached"
			case strings.Contains(labels, "百万tokens输入") && strings.Contains(labels, "缓存未命中"):
				field = "input"
			case strings.Contains(labels, "百万tokens输出"):
				field = "output"
			}
			mode := ""
			switch row[firstPrice-1] {
			case "空闲时段":
				mode = "off"
			case "高峰时段":
				mode = "peak"
			}
			if mode != "" && field != "" {
				if prices[mode][field] != nil {
					return nil, nil, errors.New("official DeepSeek rate table repeats a price row")
				}
				prices[mode][field] = row[firstPrice:]
			}
		}
		off, err := deepSeekPrices(models, prices["off"])
		if err != nil {
			return nil, nil, err
		}
		peak, err := deepSeekPrices(models, prices["peak"])
		return off, peak, err
	}
	return nil, nil, errors.New("official DeepSeek token rate table could not be verified")
}

func deepSeekPrices(models []string, rows map[string][]string) (map[string]quotameter.Price, error) {
	catalog := map[string]quotameter.Price{}
	for i, model := range models {
		for _, key := range []string{"input", "cached", "output"} {
			if len(rows[key]) != len(models) || !strings.HasSuffix(rows[key][i], "元") || amount(rows[key][i], "元") == "" {
				return nil, errors.New("official DeepSeek rate row lacks exact CNY prices")
			}
		}
		catalog[model+":standard"] = quotameter.Price{
			Input: amount(rows["input"][i], "元"), Cached: amount(rows["cached"][i], "元"), Output: amount(rows["output"][i], "元"),
			Divisor: 1_000_000, Multiplier: "1",
		}
	}
	return catalog, nil
}

func validateCatalog(profile string, record catalog) error {
	if profile == arkplan.EmbeddingProtocol {
		return validateArkEmbeddingCatalog(record)
	}
	if profile == arkplan.Protocol {
		return validateArkCatalog(record)
	}
	if _, known := officialURLs[profile]; !known || glmrates.ValidateSourceURL(record.Source) != nil ||
		profile != record.Profile || record.UpdatedAt.IsZero() ||
		!officialVersion.MatchString(record.Version) || !sha256Hex.MatchString(record.DocumentSHA256) ||
		record.Version != rateVersion(record.Standard, record.Peak) {
		return errors.New("stored official rate catalog provenance is invalid")
	}
	pattern := codexTextModel
	if profile == DeepSeek {
		pattern = deepSeekModel
		for _, model := range []string{"deepseek-flash:standard", "deepseek-v4-pro:standard"} {
			if _, ok := record.Standard[model]; !ok {
				return errors.New("official DeepSeek catalog lacks a previously verified model")
			}
		}
		if len(record.Standard) != len(record.Peak) {
			return errors.New("official DeepSeek catalog has mismatched rate windows")
		}
		for key := range record.Standard {
			if _, ok := record.Peak[key]; !ok {
				return errors.New("official DeepSeek catalog has mismatched rate windows")
			}
		}
	} else if !hasBaseline(record.Standard, "standard") || !hasBaseline(record.Standard, "fast") || len(record.Peak) != 0 {
		return errors.New("official Codex catalog lacks a previously verified model or mode")
	}
	for _, rows := range []map[string]quotameter.Price{record.Standard, record.Peak} {
		for key, price := range rows {
			name, speed, found := strings.Cut(key, ":")
			if !found || !pattern.MatchString(name) || (speed != "standard" && (profile == DeepSeek || speed != "fast")) ||
				price.Divisor != 1_000_000 || !validPrice(price.Input, true) || !validPrice(price.Cached, true) ||
				!validPrice(price.Output, true) || !validPrice(price.Multiplier, false) {
				return errors.New("stored official rate catalog contains invalid coefficients")
			}
		}
	}
	return nil
}

func validPrice(value string, allowZero bool) bool {
	if !decimal.MatchString(value) || strings.Contains(value, ",") || len(value) > 24 {
		return false
	}
	number, ok := new(big.Rat).SetString(value)
	return ok && (allowZero || number.Sign() > 0)
}
