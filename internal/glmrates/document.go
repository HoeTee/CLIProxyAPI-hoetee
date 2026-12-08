package glmrates

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html"
)

var formulaPattern = regexp.MustCompile(`(?m)^模型消耗积分数\s*=\s*[（(]\s*输入\s*Token\s*×\s*Input\s*抵扣系数\s*\+\s*缓存命中\s*Token\s*×\s*Cached\s*Input\s*抵扣系数\s*\+\s*输出\s*Token\s*×\s*Output\s*抵扣系数\s*[）)]\s*/\s*([0-9]+(?:,[0-9]{3})*)$`)
var discountPattern = regexp.MustCompile(`(?m)^非高峰时段内[，,]\s*模型调用按基础积分消耗的\s*([0-9]+(?:\.[0-9]+)?)%\s*抵扣$`)
var peakPattern = regexp.MustCompile(`(?m)^高峰时段[：:]\s*每周([一二三四五六日天])至周?([一二三四五六日天])的\s*([0-9]{1,2}):([0-9]{2})\s*[~～〜至-]\s*([0-9]{1,2}):([0-9]{2})\s*[（(]UTC\+([0-9]{1,2})[）)]$`)
var toolFormulaPattern = regexp.MustCompile(`(?m)^MCP\s+消耗积分数\s*=\s*调用次数\s*×\s*Output\s+抵扣系数$`)
var describedModelPattern = regexp.MustCompile(`(?i)^(glm-[0-9]+(?:\.[0-9]+)?(?:-[a-z0-9]+)*)(?:[（(].*[）)])?$`)
var hardBreakPattern = regexp.MustCompile(`\\[ \t]*\r?\n[ \t]*`)
var replacedCoefficientPattern = regexp.MustCompile(`^~~((?:0|[1-9][0-9]*)(?:\.[0-9]+)?)~~[ \t\r\n]+((?:0|[1-9][0-9]*)(?:\.[0-9]+)?)$`)
var promotionPattern = regexp.MustCompile(`(?m)^\*\*限时活动\*\*[：:]\s*([0-9]{1,2})\s*月\s*([0-9]{1,2})\s*日至\s*([0-9]{1,2})\s*月\s*([0-9]{1,2})\s*日[，,]\s*调用\s*(GLM-[0-9]+(?:\.[0-9]+)?(?:-[A-Za-z0-9]+)*)\s*所产生的消耗全部按原抵扣系数的\s*([0-9]+(?:\.[0-9]+)?)%\s*结算[，,]\s*即可用额度为原来的\s*([0-9]+(?:\.[0-9]+)?)\s*倍$`)

func ParseDocument(raw []byte, observedAt time.Time) (Catalog, error) {
	return ParseDocumentWithSource(raw, observedAt, DocumentURL)
}

func ParseDocumentWithSource(raw []byte, observedAt time.Time, sourceURL string) (Catalog, error) {
	if sourceURL == "" {
		sourceURL = DocumentURL
	}
	if err := ValidateSourceURL(sourceURL); err != nil {
		return Catalog{}, errors.New("official GLM rate document source URL is invalid")
	}
	if len(raw) == 0 || len(raw) > maxDocumentBytes || !utf8.Valid(raw) {
		return Catalog{}, errors.New("official GLM rate document is empty, too large or invalid UTF-8")
	}
	plain := normalizedRuleText(string(raw))
	formula, discount, peak := formulaPattern.FindAllStringSubmatch(plain, -1), discountPattern.FindAllStringSubmatch(plain, -1), peakPattern.FindAllStringSubmatch(plain, -1)
	if len(formula) != 1 || len(discount) != 1 || len(peak) != 1 || len(toolFormulaPattern.FindAllString(plain, -1)) != 1 ||
		strings.Count(plain, "模型消耗积分数") != 1 || strings.Count(plain, "MCP 消耗积分数") != 1 ||
		strings.Count(plain, "非高峰时段内") != 1 || strings.Count(plain, "高峰时段：")+strings.Count(plain, "高峰时段:") != 1 {
		return Catalog{}, errors.New("official GLM rate formula, tool formula or peak rules are missing or ambiguous")
	}
	divisor, err := strconv.ParseInt(strings.ReplaceAll(formula[0][1], ",", ""), 10, 64)
	if err != nil {
		return Catalog{}, errors.New("official GLM rate divisor is invalid")
	}
	percentage, ok := new(big.Rat).SetString(discount[0][1])
	if !ok {
		return Catalog{}, errors.New("official GLM off-peak percentage is invalid")
	}
	percentage.Quo(percentage, big.NewRat(100, 1))
	first, last := weekday(peak[0][1]), weekday(peak[0][2])
	if first == time.Sunday || last < first {
		return Catalog{}, errors.New("official GLM peak weekday range is unsupported")
	}
	weekdays := []time.Weekday{}
	for day := first; day <= last; day++ {
		weekdays = append(weekdays, day)
	}
	number := func(s string) int { v, _ := strconv.Atoi(s); return v }
	if number(peak[0][4]) > 59 || number(peak[0][6]) > 59 {
		return Catalog{}, errors.New("official GLM peak minute is invalid")
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(raw))
	c := Catalog{FormatVersion: 1, Version: "glm-doc-" + digest, Source: sourceURL, DocumentSHA256: digest,
		UpdatedAt: observedAt.UTC(), Unit: "points", Divisor: divisor,
		Models: map[string]ModelRate{}, ToolRates: map[string]string{}, OffPeakMultiplier: percentage.FloatString(decimalPlaces(discount[0][1]) + 2),
		Peak: PeakWindow{UTCOffsetMinutes: number(peak[0][7]) * 60, Weekdays: weekdays,
			StartMinute: number(peak[0][3])*60 + number(peak[0][4]), EndMinute: number(peak[0][5])*60 + number(peak[0][6])}}
	tables, err := documentTables(raw)
	if err != nil {
		return Catalog{}, err
	}
	matched := 0
	replaced := map[string]ModelRate{}
	for _, rows := range tables {
		if len(rows) == 0 {
			continue
		}
		columns := rateColumns(rows[0])
		if columns == nil {
			continue
		}
		matched++
		for _, row := range rows[1:] {
			if len(row) != len(rows[0]) {
				return Catalog{}, errors.New("official GLM rate table row is incomplete")
			}
			name := compact(hardBreakPattern.ReplaceAllString(row[columns["name"]], ""))
			input, cached, output := strings.TrimSpace(row[columns["input"]]), strings.TrimSpace(row[columns["cached"]]), strings.TrimSpace(row[columns["output"]])
			if model := describedModelPattern.FindStringSubmatch(name); len(model) == 2 {
				id := strings.ToLower(model[1])
				if _, exists := c.Models[id]; exists {
					return Catalog{}, errors.New("official GLM rate table contains a duplicate model")
				}
				current, original, revised, errCoefficients := modelCoefficients(row[columns["input"]], row[columns["cached"]], row[columns["output"]])
				if errCoefficients != nil {
					return Catalog{}, fmt.Errorf("official GLM model %q: %w", id, errCoefficients)
				}
				c.Models[id] = current
				if revised {
					replaced[id] = original
				}
				continue
			}
			tool := map[string]string{"联网搜索": "mcp_search", "网页读取": "mcp_read", "开源仓库": "mcp_repo"}[name]
			if tool == "" || (input != "—" && input != "-") || (cached != "—" && cached != "-") {
				label := []rune(name)
				if len(label) > 80 {
					label = append(label[:80], '…')
				}
				return Catalog{}, fmt.Errorf("official GLM rate table contains an unrecognized product %q", string(label))
			}
			if _, exists := c.ToolRates[tool]; exists {
				return Catalog{}, errors.New("official GLM rate table contains a duplicate tool")
			}
			c.ToolRates[tool] = output
		}
	}
	if matched != 1 {
		return Catalog{}, errors.New("official GLM coefficient table is missing or ambiguous")
	}
	if err = applyDocumentPromotion(&c, replaced, plain, observedAt); err != nil {
		return Catalog{}, err
	}
	if err = validateCatalog(c, true); err != nil {
		return Catalog{}, err
	}
	return c, nil
}

func normalizedRuleText(raw string) string {
	lines := strings.Split(raw, "\n")
	for i, line := range lines {
		line = strings.TrimSpace(line)
		for strings.HasPrefix(line, ">") {
			line = strings.TrimSpace(strings.TrimPrefix(line, ">"))
		}
		for _, bullet := range []string{"* ", "- ", "+ "} {
			if strings.HasPrefix(line, bullet) {
				line = strings.TrimSpace(strings.TrimPrefix(line, bullet))
				break
			}
		}
		line = strings.TrimSpace(strings.TrimSuffix(line, "\\"))
		for _, emphasis := range []string{"**", "__"} {
			if len(line) >= 2*len(emphasis) && strings.HasPrefix(line, emphasis) && strings.HasSuffix(line, emphasis) {
				line = strings.TrimSpace(line[len(emphasis) : len(line)-len(emphasis)])
			}
		}
		if strings.HasSuffix(line, "。") {
			line = strings.TrimSpace(strings.TrimSuffix(line, "。"))
		} else if strings.HasSuffix(line, ".") {
			line = strings.TrimSpace(strings.TrimSuffix(line, "."))
		}
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}

func weekday(value string) time.Weekday {
	return map[string]time.Weekday{"一": time.Monday, "二": time.Tuesday, "三": time.Wednesday, "四": time.Thursday, "五": time.Friday, "六": time.Saturday, "日": time.Sunday, "天": time.Sunday}[value]
}

func decimalPlaces(value string) int {
	if i := strings.IndexByte(value, '.'); i >= 0 {
		return len(value) - i - 1
	}
	return 0
}

func compact(s string) string { return strings.Join(strings.Fields(s), "") }

func rateColumns(header []string) map[string]int {
	if len(header) != 4 && len(header) != 5 {
		return nil
	}
	columns := map[string]int{}
	for i, field := range header {
		switch strings.ToLower(compact(field)) {
		case "产品类型":
		case "产品名称":
			columns["name"] = i
		case "input抵扣系数":
			columns["input"] = i
		case "cachedinput抵扣系数":
			columns["cached"] = i
		case "output抵扣系数":
			columns["output"] = i
		default:
			return nil
		}
	}
	if len(columns) != 4 {
		return nil
	}
	return columns
}

func documentTables(raw []byte) ([][][]string, error) {
	doc, err := html.Parse(bytes.NewReader(raw))
	if err != nil {
		return nil, errors.New("official GLM document markup is invalid")
	}
	tables := [][][]string{}
	var walk func(*html.Node) error
	walk = func(n *html.Node) error {
		if n.Type == html.ElementNode && n.Data == "table" {
			rows, errTable := htmlTable(n)
			if errTable != nil {
				return errTable
			}
			tables = append(tables, rows)
			return nil
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			if errWalk := walk(child); errWalk != nil {
				return errWalk
			}
		}
		return nil
	}
	if err = walk(doc); err != nil {
		return nil, err
	}
	lines := strings.Split(string(raw), "\n")
	for i := 0; i+1 < len(lines); i++ {
		if !strings.HasPrefix(strings.TrimSpace(lines[i]), "|") || !markdownSeparator(lines[i+1]) {
			continue
		}
		rows := [][]string{markdownRow(lines[i])}
		i += 2
		for ; i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), "|"); i++ {
			rows = append(rows, markdownRow(lines[i]))
		}
		tables = append(tables, rows)
		i--
	}
	return tables, nil
}

func markdownRow(line string) []string {
	parts := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func markdownSeparator(line string) bool {
	for _, field := range markdownRow(line) {
		if strings.Trim(field, " :-\t\r") != "" || !strings.Contains(field, "-") {
			return false
		}
	}
	return strings.Contains(line, "|")
}

func nodeText(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	if n.Type == html.ElementNode && (n.Data == "script" || n.Data == "style") {
		return ""
	}
	var b strings.Builder
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		b.WriteString(nodeText(child))
	}
	if n.Type == html.ElementNode && (n.Data == "del" || n.Data == "s") {
		return "~~" + strings.TrimSpace(b.String()) + "~~ "
	}
	return b.String()
}

func htmlTable(table *html.Node) ([][]string, error) {
	var trs []*html.Node
	var collect func(*html.Node)
	collect = func(n *html.Node) {
		if n != table && n.Type == html.ElementNode && n.Data == "table" {
			return
		}
		if n.Type == html.ElementNode && n.Data == "tr" {
			trs = append(trs, n)
			return
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			collect(child)
		}
	}
	collect(table)
	type span struct {
		text string
		left int
	}
	pending := map[int]span{}
	rows := [][]string{}
	for _, tr := range trs {
		cells := map[int]string{}
		for col, value := range pending {
			cells[col] = value.text
			value.left--
			if value.left == 0 {
				delete(pending, col)
			} else {
				pending[col] = value
			}
		}
		col := 0
		for cell := tr.FirstChild; cell != nil; cell = cell.NextSibling {
			if cell.Type != html.ElementNode || (cell.Data != "td" && cell.Data != "th") {
				continue
			}
			for {
				if _, occupied := cells[col]; !occupied {
					break
				}
				col++
			}
			rowspan, colspan := 1, 1
			for _, attr := range cell.Attr {
				if attr.Key == "rowspan" || attr.Key == "colspan" {
					value, errSpan := strconv.Atoi(attr.Val)
					if errSpan != nil || value < 1 || value > 32 {
						return nil, errors.New("official GLM table span is invalid")
					}
					if attr.Key == "rowspan" {
						rowspan = value
					} else {
						colspan = value
					}
				}
			}
			for j := 0; j < colspan; j++ {
				if _, occupied := cells[col+j]; occupied {
					return nil, errors.New("official GLM table spans overlap")
				}
				cells[col+j] = strings.TrimSpace(nodeText(cell))
				if rowspan > 1 {
					pending[col+j] = span{text: cells[col+j], left: rowspan - 1}
				}
			}
			col += colspan
		}
		if len(cells) > 32 {
			return nil, errors.New("official GLM table has too many columns")
		}
		row := make([]string, len(cells))
		for j := range row {
			value, exists := cells[j]
			if !exists {
				return nil, errors.New("official GLM table has a missing column")
			}
			row[j] = value
		}
		rows = append(rows, row)
	}
	if len(pending) > 0 {
		return nil, errors.New("official GLM table has an unfinished row span")
	}
	return rows, nil
}
