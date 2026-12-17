package main

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// 本机零外部依赖的最小 PDF 页级解析器（第 74 步）。
// 只声明实际能解析的内容：支持标准 PDF 1.4–1.7 页树、未压缩及 FlateDecode 文本流、
// 括号串/十六进制串（含 UTF-16BE）、/PageLabels 印刷页码、空白页/扫描图像页检测、
// 跨页表格表头延续、加密与损坏检测。遇到未支持编码/扫描件/加密文件时明确报告能力缺口，绝不伪造已读懂。

const (
	pdfMaxFileBytes   = 50 << 20
	pdfMaxPages       = 500
	pdfMaxStreamBytes = 8 << 20
)

type localPDFPage struct {
	FilePage          int    `json:"filePage"`
	PrintedPage       string `json:"printedPage"`
	Kind              string `json:"kind"` // text | scanned_image | blank | unsupported_encoding
	Text              string `json:"text"`
	TableHeader       string `json:"tableHeader,omitempty"`
	ContinuedFromPage int    `json:"continuedFromPage,omitempty"`
}

type localPDFResult struct {
	SHA256      string         `json:"sha256"`
	PageCount   int            `json:"pageCount"`
	Status      string         `json:"status"` // ok | partial | scanned_only | encrypted | corrupted
	Limitations []string       `json:"limitations,omitempty"`
	Pages       []localPDFPage `json:"pages"`
}

func parseLocalPDFFile(path string) (localPDFResult, error) {
	return parseLocalPDFFileWithContext(context.Background(), path)
}

func parseLocalPDFFileWithContext(ctx context.Context, path string) (localPDFResult, error) {
	info, err := os.Stat(path)
	if err != nil {
		return localPDFResult{}, err
	}
	if info.Size() > pdfMaxFileBytes {
		return localPDFResult{}, fmt.Errorf("PDF 超过 %d MB 上限", pdfMaxFileBytes>>20)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return localPDFResult{}, err
	}
	res := parseLocalPDFBytes(raw)
	return enhanceLocalPDFWithTools(ctx, path, raw, res, activePDFTools), nil
}

var (
	rePDFObj      = regexp.MustCompile(`(?s)(?:^|[\r\n])(\d+)\s+(\d+)\s+obj\b(.*?)endobj`)
	rePDFRef      = regexp.MustCompile(`(\d+)\s+\d+\s+R\b`)
	rePDFRoot     = regexp.MustCompile(`/Root\s+(\d+)\s+\d+\s+R\b`)
	rePDFPagesRef = regexp.MustCompile(`/Pages\s+(\d+)\s+\d+\s+R\b`)
	rePDFEncrypt  = regexp.MustCompile(`/Encrypt\b`)
	rePDFKids     = regexp.MustCompile(`(?s)/Kids\s*\[(.*?)\]`)
	rePDFContents = regexp.MustCompile(`(?s)/Contents\s*(?:(\d+)\s+\d+\s+R|\[(.*?)\])`)
	rePDFLabels   = regexp.MustCompile(`(?s)/PageLabels\s*(?:(\d+)\s+\d+\s+R|<<(.*?)>>)`)
	rePDFNums     = regexp.MustCompile(`(?s)/Nums\s*\[(.*?)\]`)
	rePDFNumEntry = regexp.MustCompile(`(?s)(\d+)\s*<<(.*?)>>`)
	rePDFTypePage = regexp.MustCompile(`/Type\s*/Page\b`)
	rePDFTypeTree = regexp.MustCompile(`/Type\s*/Pages\b`)
	rePDFImageObj = regexp.MustCompile(`/Subtype\s*/Image\b`)
	rePDFXObjRef  = regexp.MustCompile(`(?s)/XObject\s*(?:(\d+)\s+\d+\s+R|<<(.*?)>>)`)
	rePDFToUni    = regexp.MustCompile(`/ToUnicode\b`)
	rePDFFilter   = regexp.MustCompile(`/Filter\s*(?:\[([^\]]+)\]|/([A-Za-z0-9]+))`)
)

func parseLocalPDFBytes(raw []byte) localPDFResult {
	sum := sha256.Sum256(raw)
	res := localPDFResult{SHA256: hex.EncodeToString(sum[:])}

	trimmed := bytes.TrimLeft(raw, " \t\r\n")
	if !bytes.HasPrefix(trimmed, []byte("%PDF-")) || !bytes.Contains(raw, []byte("%%EOF")) {
		res.Status = "corrupted"
		res.Limitations = []string{"PDF 文件头或 %%EOF 标记缺失，文件可能损坏或被截断。"}
		return res
	}
	if rePDFEncrypt.Match(raw) {
		res.Status = "encrypted"
		res.Limitations = []string{"PDF 已加密（检测到 /Encrypt 字典）。本机解析器不绕过密码保护，也不直传云端。"}
		return res
	}

	objs := map[int][]byte{}
	for _, m := range rePDFObj.FindAllSubmatch(raw, -1) {
		num, err := strconv.Atoi(string(m[1]))
		if err == nil {
			objs[num] = m[3]
		}
	}
	if len(objs) == 0 {
		res.Status = "corrupted"
		res.Limitations = []string{"未能解析任何 PDF 对象，文件结构损坏或使用了未支持的交叉引用对象流。"}
		return res
	}

	// 找到 /Root（Catalog）及 /Pages 根节点。
	var catalog []byte
	if m := rePDFRoot.FindSubmatch(raw); m != nil {
		if id, err := strconv.Atoi(string(m[1])); err == nil {
			catalog = objs[id]
		}
	}
	var pageObjIDs []int
	if len(catalog) > 0 {
		if pm := rePDFPagesRef.FindSubmatch(catalog); pm != nil {
			if rootPagesID, err := strconv.Atoi(string(pm[1])); err == nil {
				visited := map[int]bool{}
				collectPDFPages(objs, rootPagesID, visited, &pageObjIDs)
			}
		}
	}
	// 回退：按对象号收集直接的 /Type /Page（排除 /Type /Pages）。
	if len(pageObjIDs) == 0 {
		ids := make([]int, 0, len(objs))
		for id := range objs {
			ids = append(ids, id)
		}
		sort.Ints(ids)
		for _, id := range ids {
			body := objs[id]
			if rePDFTypePage.Match(body) && !rePDFTypeTree.Match(body) {
				pageObjIDs = append(pageObjIDs, id)
			}
		}
	}
	if len(pageObjIDs) == 0 {
		res.Status = "corrupted"
		res.Limitations = []string{"未找到有效页面节点（/Type /Page），文件可能损坏或采用未支持的压缩对象流。"}
		return res
	}
	if len(pageObjIDs) > pdfMaxPages {
		pageObjIDs = pageObjIDs[:pdfMaxPages]
		res.Limitations = append(res.Limitations, fmt.Sprintf("文档超过 %d 页本机上限，仅解析前 %d 页。", pdfMaxPages, pdfMaxPages))
	}

	labelRules := parsePDFPageLabels(objs, catalog)
	hasCMap := rePDFToUni.Match(raw)

	textPages, scannedPages, unsupportedPages := 0, 0, 0
	var prevTableHeader string
	var prevTableCols int

	for idx, pid := range pageObjIDs {
		filePage := idx + 1
		printed := resolvePDFPrintedLabel(labelRules, idx)
		body := objs[pid]

		streamData, unsupportedFilter, streamErr := readPDFPageStreams(objs, body)
		text, hasTextOps := extractPDFTextFromStream(streamData)
		text = normalizePDFPageText(text)
		hasImage := pageHasPDFImage(objs, body)

		// 若未定义 /PageLabels，尝试从页眉/页脚识别印刷页码（例如 "- 3 -" 或 "Page 3"）。
		if len(labelRules) == 0 {
			if detected := detectPrintedPageMarker(text); detected != "" {
				printed = detected
			}
		}

		page := localPDFPage{
			FilePage:    filePage,
			PrintedPage: printed,
			Text:        text,
		}
		switch {
		case text != "":
			page.Kind = "text"
			textPages++
		case unsupportedFilter || streamErr != nil || (hasTextOps && hasCMap):
			page.Kind = "unsupported_encoding"
			unsupportedPages++
		case hasImage:
			page.Kind = "scanned_image"
			scannedPages++
		default:
			page.Kind = "blank"
		}

		// 跨页表格表头识别与延续标注（不篡改页面原文）。
		if page.Kind == "text" {
			header, cols, startsWithDataRow := detectPDFTableInfo(page.Text)
			if startsWithDataRow && prevTableHeader != "" && cols == prevTableCols && header == "" {
				page.TableHeader = prevTableHeader
				page.ContinuedFromPage = filePage - 1
			}
			if header != "" {
				page.TableHeader = header
				prevTableHeader = header
				prevTableCols = cols
			} else if !startsWithDataRow {
				prevTableHeader = ""
				prevTableCols = 0
			}
		} else {
			prevTableHeader = ""
			prevTableCols = 0
		}

		res.Pages = append(res.Pages, page)
	}

	res.PageCount = len(res.Pages)
	if scannedPages > 0 {
		res.Limitations = append(res.Limitations, fmt.Sprintf("检测到 %d 页扫描图像页（无内嵌文字层），需要 OCR 后才能检索页内文字。", scannedPages))
	}
	if unsupportedPages > 0 {
		res.Limitations = append(res.Limitations, fmt.Sprintf("检测到 %d 页使用未支持的压缩滤镜或自定义字体 CMap，本机解析器未声称已读懂这些页面。", unsupportedPages))
	}
	switch {
	case textPages == 0 && scannedPages > 0 && unsupportedPages == 0:
		res.Status = "scanned_only"
	case unsupportedPages > 0 || scannedPages > 0:
		res.Status = "partial"
	default:
		res.Status = "ok"
	}
	return res
}

func collectPDFPages(objs map[int][]byte, id int, visited map[int]bool, out *[]int) {
	if visited[id] || len(*out) >= pdfMaxPages+1 {
		return
	}
	visited[id] = true
	body, ok := objs[id]
	if !ok {
		return
	}
	if rePDFTypeTree.Match(body) {
		if km := rePDFKids.FindSubmatch(body); km != nil {
			for _, rm := range rePDFRef.FindAllSubmatch(km[1], -1) {
				if cid, err := strconv.Atoi(string(rm[1])); err == nil {
					collectPDFPages(objs, cid, visited, out)
				}
			}
		}
		return
	}
	if rePDFTypePage.Match(body) {
		*out = append(*out, id)
	}
}

type pdfLabelRule struct {
	startIndex int // 0-based file page index
	style      string
	prefix     string
	startNum   int
}

func extractBalancedPDFDict(data []byte) []byte {
	start := bytes.Index(data, []byte("<<"))
	if start < 0 {
		return nil
	}
	depth := 0
	for i := start; i+1 < len(data); i++ {
		if data[i] == '<' && data[i+1] == '<' {
			depth++
			i++
		} else if data[i] == '>' && data[i+1] == '>' {
			depth--
			i++
			if depth == 0 {
				return data[start+2 : i-1]
			}
		}
	}
	return nil
}

func parsePDFPageLabels(objs map[int][]byte, catalog []byte) []pdfLabelRule {
	if len(catalog) == 0 {
		return nil
	}
	at := bytes.Index(catalog, []byte("/PageLabels"))
	if at < 0 {
		return nil
	}
	rest := bytes.TrimLeft(catalog[at+len("/PageLabels"):], " \t\r\n")
	var dict []byte
	if bytes.HasPrefix(rest, []byte("<<")) {
		dict = extractBalancedPDFDict(rest)
	} else if rm := rePDFRef.FindSubmatch(rest); rm != nil {
		if id, err := strconv.Atoi(string(rm[1])); err == nil {
			dict = objs[id]
		}
	}
	if len(dict) == 0 {
		return nil
	}
	nm := rePDFNums.FindSubmatch(dict)
	if nm == nil {
		return nil
	}
	var rules []pdfLabelRule
	for _, em := range rePDFNumEntry.FindAllSubmatch(nm[1], -1) {
		idx, err := strconv.Atoi(string(em[1]))
		if err != nil {
			continue
		}
		rule := pdfLabelRule{startIndex: idx, startNum: 1}
		inner := string(em[2])
		if sm := regexp.MustCompile(`/S\s*/([A-Za-z]+)`).FindStringSubmatch(inner); sm != nil {
			rule.style = sm[1]
		}
		if pm := regexp.MustCompile(`/P\s*\(([^)]*)\)`).FindStringSubmatch(inner); pm != nil {
			rule.prefix = pm[1]
		}
		if stm := regexp.MustCompile(`/St\s*(\d+)`).FindStringSubmatch(inner); stm != nil {
			if n, err := strconv.Atoi(stm[1]); err == nil && n > 0 {
				rule.startNum = n
			}
		}
		rules = append(rules, rule)
	}
	sort.Slice(rules, func(i, j int) bool { return rules[i].startIndex < rules[j].startIndex })
	return rules
}

func resolvePDFPrintedLabel(rules []pdfLabelRule, zeroIndex int) string {
	var active *pdfLabelRule
	for i := range rules {
		if rules[i].startIndex <= zeroIndex {
			active = &rules[i]
		} else {
			break
		}
	}
	if active == nil {
		return strconv.Itoa(zeroIndex + 1)
	}
	n := active.startNum + (zeroIndex - active.startIndex)
	var formatted string
	switch active.style {
	case "D":
		formatted = strconv.Itoa(n)
	case "r":
		formatted = strings.ToLower(toRoman(n))
	case "R":
		formatted = toRoman(n)
	case "a":
		formatted = strings.ToLower(toAlphaLabel(n))
	case "A":
		formatted = toAlphaLabel(n)
	case "":
		formatted = ""
	default:
		formatted = strconv.Itoa(n)
	}
	return active.prefix + formatted
}

func toRoman(n int) string {
	if n <= 0 || n >= 4000 {
		return strconv.Itoa(n)
	}
	vals := []int{1000, 900, 500, 400, 100, 90, 50, 40, 10, 9, 5, 4, 1}
	syms := []string{"M", "CM", "D", "CD", "C", "XC", "L", "XL", "X", "IX", "V", "IV", "I"}
	var b strings.Builder
	for i, v := range vals {
		for n >= v {
			b.WriteString(syms[i])
			n -= v
		}
	}
	return b.String()
}

func toAlphaLabel(n int) string {
	if n <= 0 {
		return ""
	}
	letter := byte('A' + (n-1)%26)
	repeat := (n-1)/26 + 1
	return strings.Repeat(string(letter), repeat)
}

func readPDFPageStreams(objs map[int][]byte, pageBody []byte) ([]byte, bool, error) {
	cm := rePDFContents.FindSubmatch(pageBody)
	if cm == nil {
		return nil, false, nil
	}
	var refs []int
	if len(cm[1]) > 0 {
		if id, err := strconv.Atoi(string(cm[1])); err == nil {
			refs = append(refs, id)
		}
	} else {
		for _, rm := range rePDFRef.FindAllSubmatch(cm[2], -1) {
			if id, err := strconv.Atoi(string(rm[1])); err == nil {
				refs = append(refs, id)
			}
		}
	}
	var out bytes.Buffer
	unsupported := false
	for _, ref := range refs {
		obj := objs[ref]
		data, unsup, err := decodePDFObjectStream(obj)
		if unsup {
			unsupported = true
			continue
		}
		if err != nil {
			return nil, unsupported, err
		}
		out.Write(data)
		out.WriteByte('\n')
		if out.Len() > pdfMaxStreamBytes {
			break
		}
	}
	return out.Bytes(), unsupported, nil
}

func decodePDFObjectStream(obj []byte) ([]byte, bool, error) {
	startIdx := bytes.Index(obj, []byte("stream"))
	if startIdx < 0 {
		return nil, false, nil
	}
	dict := obj[:startIdx]
	rest := obj[startIdx+len("stream"):]
	if bytes.HasPrefix(rest, []byte("\r\n")) {
		rest = rest[2:]
	} else if bytes.HasPrefix(rest, []byte("\n")) || bytes.HasPrefix(rest, []byte("\r")) {
		rest = rest[1:]
	}
	endIdx := bytes.Index(rest, []byte("endstream"))
	if endIdx < 0 {
		return nil, false, errors.New("stream 缺少 endstream")
	}
	payload := bytes.TrimRight(rest[:endIdx], "\r\n")

	if fm := rePDFFilter.FindSubmatch(dict); fm != nil {
		filterSpec := strings.TrimSpace(string(fm[1]) + string(fm[2]))
		if strings.Contains(filterSpec, "FlateDecode") && !strings.Contains(filterSpec, "ASCII") && !strings.Contains(filterSpec, "LZW") {
			zr, err := zlib.NewReader(bytes.NewReader(payload))
			if err != nil {
				return nil, false, err
			}
			defer zr.Close()
			decoded, err := io.ReadAll(io.LimitReader(zr, pdfMaxStreamBytes))
			return decoded, false, err
		}
		return nil, true, nil
	}
	return payload, false, nil
}

func pageHasPDFImage(objs map[int][]byte, pageBody []byte) bool {
	if rePDFImageObj.Match(pageBody) {
		return true
	}
	xm := rePDFXObjRef.FindSubmatch(pageBody)
	if xm == nil {
		return false
	}
	xdict := xm[2]
	if len(xm[1]) > 0 {
		if id, err := strconv.Atoi(string(xm[1])); err == nil {
			xdict = objs[id]
		}
	}
	for _, rm := range rePDFRef.FindAllSubmatch(xdict, -1) {
		if id, err := strconv.Atoi(string(rm[1])); err == nil {
			if rePDFImageObj.Match(objs[id]) {
				return true
			}
		}
	}
	return false
}

// extractPDFTextFromStream 从内容流提取 BT...ET 内的文字操作符（Tj / TJ / ' / "）。
func extractPDFTextFromStream(stream []byte) (string, bool) {
	if len(stream) == 0 {
		return "", false
	}
	var out strings.Builder
	hasOps := false
	i, n := 0, len(stream)
	inBT := false
	var lastStr string
	var inArray bool
	var arrayBuf strings.Builder

	skipWS := func() {
		for i < n && (stream[i] == ' ' || stream[i] == '\t' || stream[i] == '\r' || stream[i] == '\n' || stream[i] == '\f') {
			i++
		}
	}

	for i < n {
		skipWS()
		if i >= n {
			break
		}
		ch := stream[i]
		if ch == '%' {
			for i < n && stream[i] != '\n' && stream[i] != '\r' {
				i++
			}
			continue
		}
		if ch == '(' {
			s, next := parsePDFLiteralString(stream, i)
			i = next
			if inBT {
				if inArray {
					arrayBuf.WriteString(s)
				} else {
					lastStr = s
				}
			}
			continue
		}
		if ch == '<' && i+1 < n && stream[i+1] != '<' {
			s, next := parsePDFHexString(stream, i)
			i = next
			if inBT {
				if inArray {
					arrayBuf.WriteString(s)
				} else {
					lastStr = s
				}
			}
			continue
		}
		if ch == '[' && inBT {
			inArray = true
			arrayBuf.Reset()
			i++
			continue
		}
		if ch == ']' && inBT && inArray {
			inArray = false
			lastStr = arrayBuf.String()
			i++
			continue
		}
		if ch == '\'' || ch == '"' {
			if inBT && lastStr != "" {
				hasOps = true
				out.WriteByte('\n')
				out.WriteString(lastStr)
				lastStr = ""
			}
			i++
			continue
		}
		// 读取标识符 / 操作符
		start := i
		for i < n && !isPDFDelim(stream[i]) {
			i++
		}
		if i == start {
			i++
			continue
		}
		tok := string(stream[start:i])
		switch tok {
		case "BT":
			inBT = true
			lastStr = ""
		case "ET":
			inBT = false
			if out.Len() > 0 && !strings.HasSuffix(out.String(), "\n") {
				out.WriteByte('\n')
			}
		case "Tj", "TJ":
			if inBT {
				hasOps = true
				if lastStr != "" {
					out.WriteString(lastStr)
					lastStr = ""
				}
			}
		case "T*", "Td", "TD":
			if inBT && out.Len() > 0 && !strings.HasSuffix(out.String(), "\n") {
				out.WriteByte('\n')
			}
		}
	}
	return out.String(), hasOps
}

func isPDFDelim(b byte) bool {
	switch b {
	case ' ', '\t', '\r', '\n', '\f', '(', ')', '<', '>', '[', ']', '{', '}', '/', '%', '\'', '"':
		return true
	}
	return false
}

func parsePDFLiteralString(data []byte, start int) (string, int) {
	i := start + 1
	depth := 1
	var buf []byte
	for i < len(data) && depth > 0 {
		b := data[i]
		if b == '\\' && i+1 < len(data) {
			i++
			esc := data[i]
			switch esc {
			case 'n':
				buf = append(buf, '\n')
			case 'r':
				buf = append(buf, '\r')
			case 't':
				buf = append(buf, '\t')
			case 'b':
				buf = append(buf, '\b')
			case 'f':
				buf = append(buf, '\f')
			case '(', ')', '\\':
				buf = append(buf, esc)
			case '\r':
				if i+1 < len(data) && data[i+1] == '\n' {
					i++
				}
			case '\n':
			default:
				if esc >= '0' && esc <= '7' {
					val := int(esc - '0')
					for k := 0; k < 2 && i+1 < len(data) && data[i+1] >= '0' && data[i+1] <= '7'; k++ {
						i++
						val = val*8 + int(data[i]-'0')
					}
					buf = append(buf, byte(val&0xff))
				} else {
					buf = append(buf, esc)
				}
			}
			i++
			continue
		}
		if b == '(' {
			depth++
			buf = append(buf, b)
		} else if b == ')' {
			depth--
			if depth > 0 {
				buf = append(buf, b)
			}
		} else {
			buf = append(buf, b)
		}
		i++
	}
	return decodePDFStringBytes(buf), i
}

func parsePDFHexString(data []byte, start int) (string, int) {
	i := start + 1
	var hexDigits []byte
	for i < len(data) && data[i] != '>' {
		c := data[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			hexDigits = append(hexDigits, c)
		}
		i++
	}
	if i < len(data) && data[i] == '>' {
		i++
	}
	if len(hexDigits)%2 == 1 {
		hexDigits = append(hexDigits, '0')
	}
	raw := make([]byte, len(hexDigits)/2)
	if _, err := hex.Decode(raw, hexDigits); err != nil {
		return "", i
	}
	return decodePDFStringBytes(raw), i
}

func decodePDFStringBytes(raw []byte) string {
	if len(raw) >= 2 && raw[0] == 0xfe && raw[1] == 0xff {
		body := raw[2:]
		u16 := make([]uint16, 0, len(body)/2)
		for i := 0; i+1 < len(body); i += 2 {
			u16 = append(u16, uint16(body[i])<<8|uint16(body[i+1]))
		}
		return string(utf16.Decode(u16))
	}
	return string(raw)
}

func normalizePDFPageText(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var kept []string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			kept = append(kept, line)
		}
	}
	return cleanScreenText(strings.Join(kept, "\n"))
}

var rePrintedMarker = regexp.MustCompile(`(?i)^(?:[-—]\s*(\d+|[ivxlcdm]+)\s*[-—]|(?:page|第)\s*(\d+|[ivxlcdm]+)\s*页?)$`)

func detectPrintedPageMarker(text string) string {
	lines := strings.Split(text, "\n")
	if len(lines) == 0 {
		return ""
	}
	for _, candidate := range []string{lines[len(lines)-1], lines[0]} {
		if m := rePrintedMarker.FindStringSubmatch(strings.TrimSpace(candidate)); m != nil {
			if m[1] != "" {
				return m[1]
			}
			return m[2]
		}
	}
	return ""
}

// detectPDFTableInfo 识别页面中的管道符/制表符表格表头，并判断是否以无表头续行开头（跨页表格）。
func detectPDFTableInfo(text string) (header string, cols int, startsWithDataRow bool) {
	lines := strings.Split(text, "\n")
	rowCols := func(line string) int {
		if strings.Contains(line, "|") {
			parts := strings.Split(strings.Trim(line, "| "), "|")
			if len(parts) >= 2 {
				return len(parts)
			}
		}
		if strings.Contains(line, "\t") {
			parts := strings.Split(line, "\t")
			if len(parts) >= 2 {
				return len(parts)
			}
		}
		return 0
	}
	isSep := func(line string) bool {
		t := strings.TrimSpace(line)
		return t != "" && strings.Trim(t, "|-: \t") == ""
	}
	isHeaderRow := func(line string, next string) bool {
		if isSep(next) {
			return true
		}
		lower := strings.ToLower(line)
		for _, hint := range []string{"名称", "参数", "字段", "版本", "指标", "说明", "项目", "name", "field", "metric", "value", "version", "item"} {
			if strings.Contains(lower, hint) {
				return true
			}
		}
		return false
	}
	// 检查第一条非空行是否是续表数据行。
	for idx, line := range lines {
		c := rowCols(line)
		if c < 2 {
			break
		}
		next := ""
		if idx+1 < len(lines) {
			next = lines[idx+1]
		}
		if !isHeaderRow(line, next) && !isSep(line) {
			startsWithDataRow = true
			cols = c
		}
		break
	}
	// 查找本页显式表格表头。
	for idx, line := range lines {
		c := rowCols(line)
		if c < 2 || isSep(line) {
			continue
		}
		next := ""
		if idx+1 < len(lines) {
			next = lines[idx+1]
		}
		if isHeaderRow(line, next) {
			header = strings.TrimSpace(line)
			cols = c
		}
	}
	return header, cols, startsWithDataRow
}
