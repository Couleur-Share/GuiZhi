package main

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf16"
)

// buildSyntheticPDF 在纯 Go 中生成标准可解析 PDF 1.4（支持 Flate 压缩、UTF-16BE 中文、
// /PageLabels 印刷页码、空白页、扫描图像页、跨页表格、50 页压测、加密与损坏样本）。
type synthPDFPageSpec struct {
	Lines      []string
	Compress   bool
	ImageOnly  bool
	Blank      bool
	UseUTF16BE bool
	RawStream  string
	RawFilter  string
}

func pdfUTF16BEHex(s string) string {
	encoded := utf16.Encode([]rune(s))
	buf := make([]byte, 2+len(encoded)*2)
	buf[0], buf[1] = 0xfe, 0xff
	for i, u := range encoded {
		binary.BigEndian.PutUint16(buf[2+i*2:], u)
	}
	return "<" + strings.ToUpper(hex.EncodeToString(buf)) + ">"
}

func pdfEscapeLiteral(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `(`, `\(`, `)`, `\)`)
	return "(" + r.Replace(s) + ")"
}

func buildSyntheticPDF(pages []synthPDFPageSpec, pageLabels string, encrypted bool) []byte {
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n")
	// Object 1: Catalog, Object 2: Pages, Object 3: Font, Object 4: Image XObject
	// Pages start at object 5: each page uses 2 objects (page dict + content stream)
	var kids []string
	var bodyObjs bytes.Buffer
	nextObj := 5
	for _, spec := range pages {
		pageID := nextObj
		streamID := nextObj + 1
		nextObj += 2
		kids = append(kids, fmt.Sprintf("%d 0 R", pageID))

		var stream bytes.Buffer
		if !spec.Blank && !spec.ImageOnly && len(spec.Lines) > 0 {
			stream.WriteString("BT\n/F1 12 Tf\n")
			for i, line := range spec.Lines {
				if i > 0 {
					stream.WriteString("0 -16 Td\n")
				}
				if spec.UseUTF16BE {
					fmt.Fprintf(&stream, "%s Tj\n", pdfUTF16BEHex(line))
				} else {
					fmt.Fprintf(&stream, "%s Tj\n", pdfEscapeLiteral(line))
				}
			}
			stream.WriteString("ET\n")
		}
		if spec.ImageOnly {
			stream.WriteString("q 100 0 0 100 0 0 cm /Im1 Do Q\n")
		}

		payload := stream.Bytes()
		filter := ""
		if spec.RawStream != "" {
			payload = []byte(spec.RawStream)
		}
		if spec.RawFilter != "" {
			filter = " /Filter " + spec.RawFilter
		} else if spec.Compress && len(payload) > 0 {
			var zbuf bytes.Buffer
			zw := zlib.NewWriter(&zbuf)
			_, _ = zw.Write(payload)
			_ = zw.Close()
			payload = zbuf.Bytes()
			filter = " /Filter /FlateDecode"
		}
		resources := "/Font << /F1 3 0 R >>"
		if spec.ImageOnly {
			resources += " /XObject << /Im1 4 0 R >>"
		}
		fmt.Fprintf(&bodyObjs, "%d 0 obj\n<< /Type /Page /Parent 2 0 R /Resources << %s >> /Contents %d 0 R >>\nendobj\n", pageID, resources, streamID)
		fmt.Fprintf(&bodyObjs, "%d 0 obj\n<< /Length %d%s >>\nstream\n", streamID, len(payload), filter)
		bodyObjs.Write(payload)
		bodyObjs.WriteString("\nendstream\nendobj\n")
	}

	labelsPart := ""
	if pageLabels != "" {
		labelsPart = " /PageLabels << /Nums [ " + pageLabels + " ] >>"
	}
	fmt.Fprintf(&out, "1 0 obj\n<< /Type /Catalog /Pages 2 0 R%s >>\nendobj\n", labelsPart)
	fmt.Fprintf(&out, "2 0 obj\n<< /Type /Pages /Kids [ %s ] /Count %d >>\nendobj\n", strings.Join(kids, " "), len(pages))
	out.WriteString("3 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>\nendobj\n")
	out.WriteString("4 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /Length 3 >>\nstream\nRGB\nendstream\nendobj\n")
	out.Write(bodyObjs.Bytes())
	if encrypted {
		fmt.Fprintf(&out, "%d 0 obj\n<< /Filter /Standard /V 2 /R 3 >>\nendobj\n", nextObj)
		fmt.Fprintf(&out, "trailer\n<< /Root 1 0 R /Encrypt %d 0 R >>\n%%%%EOF\n", nextObj)
	} else {
		out.WriteString("trailer\n<< /Root 1 0 R >>\n%%EOF\n")
	}
	return out.Bytes()
}

func TestStep74PDF50PagesLabelsTablesScannedEncryptedCorruptedAndAsk(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	ctx, l := context.Background(), f.rt.Lib

	// 1. 构造 50 页合成 PDF：
	// - 文件第 1-2 页：罗马印刷页 i, ii（前言，第 1 页含多页共词 "AnchorKeyword" 与 UTF-16BE 中文）
	// - 文件第 3 页：阿拉伯印刷页 1（正文首页）
	// - 文件第 4 页：空白页 (blank)
	// - 文件第 5 页：纯扫描图像页 (scanned_image)
	// - 文件第 10 页：跨页表格表头 "参数名 | 默认值 | 说明" + 首行
	// - 文件第 11 页：无表头续表数据行 "max_retries | 3 | 跨页续表验证项"
	// - 文件第 17 页：FlateDecode 压缩流含多页共词 "AnchorKeyword"
	// - 文件第 50 页（末页）：含多页共词 "AnchorKeyword" 与 "FinalPageMarker"
	specs := make([]synthPDFPageSpec, 50)
	for i := range specs {
		fp := i + 1
		switch fp {
		case 1:
			specs[i] = synthPDFPageSpec{Lines: []string{"前言索引 AnchorKeyword 首页校准"}, UseUTF16BE: true}
		case 2:
			specs[i] = synthPDFPageSpec{Lines: []string{"目录总览与版本说明"}, UseUTF16BE: true}
		case 4:
			specs[i] = synthPDFPageSpec{Blank: true}
		case 5:
			specs[i] = synthPDFPageSpec{ImageOnly: true}
		case 10:
			specs[i] = synthPDFPageSpec{Lines: []string{
				"参数名 | 默认值 | 说明",
				"---|---|---",
				"timeout_ms | 3000 | 首页超时阈值",
			}, UseUTF16BE: true}
		case 11:
			specs[i] = synthPDFPageSpec{Lines: []string{
				"max_retries | 3 | 跨页续表验证项",
				"cache_mode | local | 仅本机缓存",
			}, UseUTF16BE: true}
		case 17:
			specs[i] = synthPDFPageSpec{Lines: []string{"Compressed section with AnchorKeyword on page seventeen"}, Compress: true}
		case 50:
			specs[i] = synthPDFPageSpec{Lines: []string{"End appendix AnchorKeyword FinalPageMarker"}, Compress: true}
		default:
			specs[i] = synthPDFPageSpec{Lines: []string{fmt.Sprintf("Synthetic body section %d", fp)}}
		}
	}
	pdf50 := buildSyntheticPDF(specs, "0 << /S /r >> 2 << /S /D /St 1 >>", false)
	tmp50 := filepath.Join(t.TempDir(), "manual-50p.pdf")
	if err := os.WriteFile(tmp50, pdf50, 0o600); err != nil {
		t.Fatal(err)
	}

	// 验证经 /api/files/upload 上传 PDF，再走 extractFile 导入入库。
	var uploadBuf bytes.Buffer
	mw := multipart.NewWriter(&uploadBuf)
	fw, err := mw.CreateFormFile("file", "manual-50p.pdf")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write(pdf50)
	_ = mw.Close()
	upResp := f.do("POST", "/api/files/upload", testAdminToken, &uploadBuf, "Content-Type", mw.FormDataContentType())
	if upResp.StatusCode != 201 {
		t.Fatalf("PDF 上传失败: %d %s", upResp.StatusCode, srvBody(t, upResp))
	}
	ex, err := l.extractFile(tmp50)
	if err != nil {
		t.Fatalf("PDF 导入抽取失败: %v", err)
	}
	itemID := v2CreateItem(t, l, CreateInput{Title: optStr(ex.Title), Content: optStr(ex.Content), ItemType: optStr(ex.ItemType)})

	// 核对 /api/pdf/pages 1-based 页序、印刷页码区分、空白页、扫描页、跨页表头与原件媒体接口。
	overview := f.postJSON("/api/pdf/pages", map[string]any{"itemId": itemID}, 200)
	if asInt(overview["pageCount"]) != 50 || overview["status"] != "partial" {
		t.Fatalf("50 页 PDF 概览异常: pageCount=%v status=%v", overview["pageCount"], overview["status"])
	}
	pages := overview["pages"].([]any)
	p1 := pages[0].(map[string]any)
	p3 := pages[2].(map[string]any)
	p4 := pages[3].(map[string]any)
	p5 := pages[4].(map[string]any)
	p11 := pages[10].(map[string]any)
	p50 := pages[49].(map[string]any)
	if asInt(p1["filePage"]) != 1 || p1["printedPage"] != "i" || !strings.HasSuffix(str(p1["jumpUrl"]), "#page=1") {
		t.Fatalf("首页页码/印刷页/跳转异常: %v", p1)
	}
	if asInt(p3["filePage"]) != 3 || p3["printedPage"] != "1" {
		t.Fatalf("文件第 3 页与印刷页 1 区分失败: %v", p3)
	}
	if p4["kind"] != "blank" || p5["kind"] != "scanned_image" {
		t.Fatalf("空白页或扫描页分类异常: p4=%v p5=%v", p4, p5)
	}
	if asInt(p11["continuedFromPage"]) != 10 || !strings.Contains(str(p11["tableHeader"]), "参数名") {
		t.Fatalf("跨页表头延续未识别: %v", p11)
	}
	if asInt(p50["filePage"]) != 50 || p50["printedPage"] != "48" || !strings.HasSuffix(str(p50["jumpUrl"]), "#page=50") {
		t.Fatalf("末页页码异常: %v", p50)
	}
	// 原件可通过 /api/media/documents/{name} 正常读取并带 application/pdf。
	mediaResp := f.do("GET", str(overview["mediaUrl"]), testAdminToken, nil)
	if mediaResp.StatusCode != 200 || !strings.Contains(mediaResp.Header.Get("Content-Type"), "application/pdf") {
		t.Fatalf("PDF 原件访问失败: %d %s", mediaResp.StatusCode, mediaResp.Header.Get("Content-Type"))
	}

	// 同词多页检索：AnchorKeyword 必须分别命中文件第 1、17、50 页并带对应印刷页与 #page=N。
	multi := f.postJSON("/api/pdf/search", map[string]any{"query": "AnchorKeyword", "itemId": itemID}, 200)
	hits := multi["hits"].([]any)
	if len(hits) != 3 {
		t.Fatalf("同词多页命中数错误: got %d hits=%v", len(hits), hits)
	}
	wantPages := []int64{1, 17, 50}
	wantPrinted := []string{"i", "15", "48"}
	for i, h := range hits {
		m := h.(map[string]any)
		if asInt(m["filePage"]) != wantPages[i] || str(m["printedPage"]) != wantPrinted[i] ||
			!strings.HasSuffix(str(m["jumpUrl"]), fmt.Sprintf("#page=%d", wantPages[i])) {
			t.Fatalf("第 %d 条多页命中异常: %v", i, m)
		}
	}
	// 跨页表格搜索：搜索续表中的字段 "max_retries"，结果回跳第 11 页且携带第 10 页表头。
	tableSearch := f.postJSON("/api/pdf/search", map[string]any{"query": "max_retries", "itemId": itemID}, 200)
	tHits := tableSearch["hits"].([]any)
	if len(tHits) != 1 || asInt(tHits[0].(map[string]any)["filePage"]) != 11 ||
		asInt(tHits[0].(map[string]any)["continuedFromPage"]) != 10 ||
		!strings.Contains(str(tHits[0].(map[string]any)["tableHeader"]), "参数名") {
		t.Fatalf("跨页表格定位异常: %v", tableSearch)
	}

	// 问答引用翻回原页（使用本机模拟模型，不外发真实云端）+ 仅本地撤权隔离。
	var qaCalls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		qaCalls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"max_retries 默认值为 3 [1]。\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer mock.Close()
	cfg := workerSettings(mock.URL+"/v1", false)
	cfg["modelRouteDefaults"] = map[string]any{"mainText": "m1"}
	f.postJSON("/api/rpc/settings:set", []any{cfg}, 200)
	askRes := f.postJSON("/api/ask", map[string]any{"mode": "article", "itemId": itemID, "question": "max_retries 默认值是多少"}, 200)
	cites := askRes["citations"].([]any)
	if len(cites) == 0 || asInt(cites[0].(map[string]any)["filePage"]) != 11 || !strings.HasSuffix(str(cites[0].(map[string]any)["jumpUrl"]), "#page=11") {
		t.Fatalf("PDF 问答引用未绑定文件第 11 页跳转: %v", askRes)
	}
	// 撤权为 local 后，云端问答零外发，本机页搜索仍可用。
	if err := l.saveRule(ctx, policyRequest{Kind: "item", ID: itemID, Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	beforeLocal := qaCalls.Load()
	f.postJSON("/api/ask", map[string]any{"mode": "article", "itemId": itemID, "question": "max_retries"}, 403)
	if qaCalls.Load() != beforeLocal {
		t.Fatal("仅本地 PDF 仍触发了云端问答")
	}

	// 版本替换：用新 PDF 替换原件后，旧页索引清除，只返回新版内容。
	pdfV2 := buildSyntheticPDF([]synthPDFPageSpec{{Lines: []string{"VersionTwoReplacedContent only"}}}, "", false)
	tmpV2 := filepath.Join(t.TempDir(), "manual-v2.pdf")
	if err := os.WriteFile(tmpV2, pdfV2, 0o600); err != nil {
		t.Fatal(err)
	}
	exV2, err := l.extractFile(tmpV2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.knowledgeUpdate(ctx, itemID, UpdateInput{Content: optStr(exV2.Content)}); err != nil {
		t.Fatal(err)
	}
	oldHit := f.postJSON("/api/pdf/search", map[string]any{"query": "AnchorKeyword", "itemId": itemID}, 200)
	newHit := f.postJSON("/api/pdf/search", map[string]any{"query": "VersionTwoReplacedContent", "itemId": itemID}, 200)
	if asInt(oldHit["total"]) != 0 || asInt(newHit["total"]) != 1 || asInt(newHit["hits"].([]any)[0].(map[string]any)["filePage"]) != 1 {
		t.Fatalf("PDF 版本替换后索引未更新: old=%v new=%v", oldHit, newHit)
	}

	// 2. 加密 PDF 与损坏 PDF：明确返回状态与原因，绝不伪造已读懂。
	encBytes := buildSyntheticPDF([]synthPDFPageSpec{{Lines: []string{"SecretEncrypted"}}}, "", true)
	encRes := parseLocalPDFBytes(encBytes)
	if encRes.Status != "encrypted" || len(encRes.Pages) != 0 || len(encRes.Limitations) == 0 {
		t.Fatalf("加密 PDF 判定失败: %+v", encRes)
	}
	corruptRes := parseLocalPDFBytes([]byte("%PDF-1.4\ntruncated-garbage-no-eof"))
	if corruptRes.Status != "corrupted" || len(corruptRes.Pages) != 0 || len(corruptRes.Limitations) == 0 {
		t.Fatalf("损坏 PDF 判定失败: %+v", corruptRes)
	}
}
