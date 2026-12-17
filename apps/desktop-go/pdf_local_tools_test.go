package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

type mockPDFTools struct {
	textTool   string
	renderTool string
	textPages  []string
	ocrByPage  map[int]string
	textCalls  atomic.Int32
	ocrCalls   atomic.Int32
}

func (m *mockPDFTools) HasTextTool() string   { return m.textTool }
func (m *mockPDFTools) HasRenderTool() string { return m.renderTool }
func (m *mockPDFTools) ExtractTextPages(_ context.Context, _ string) ([]string, string, error) {
	m.textCalls.Add(1)
	return m.textPages, m.textTool, nil
}
func (m *mockPDFTools) RenderPagePNG(_ context.Context, _ string, filePage int) ([]byte, string, error) {
	return []byte("fake-png-page-" + string(rune('0'+filePage))), m.renderTool, nil
}
func (m *mockPDFTools) LocalOCR(_ context.Context, pngBytes []byte) (string, error) {
	m.ocrCalls.Add(1)
	s := string(pngBytes)
	if len(s) > 0 {
		pg := int(s[len(s)-1] - '0')
		return m.ocrByPage[pg], nil
	}
	return "", nil
}

func withMockPDFTools(t *testing.T, tools localPDFToolRunner) {
	t.Helper()
	prev := activePDFTools
	activePDFTools = tools
	t.Cleanup(func() { activePDFTools = prev })
}

func TestPDFOptionalLocalToolsEnhanceCMapAndScannedAndRespectSafety(t *testing.T) {
	// 1. 构造含 1 页正常文字 + 1 页未支持编码/滤镜 + 1 页扫描图像页的 PDF
	raw := buildSyntheticPDF([]synthPDFPageSpec{
		{Lines: []string{"参数名 | 默认值 | 说明", "---|---|---", "port | 8080 | 基础端口"}},
		{Lines: []string{"ignored"}, RawStream: "BT /F1 12 Tf <0041> Tj ET", RawFilter: "/ASCII85Decode"},
		{ImageOnly: true},
	}, "", false)
	tmp := filepath.Join(t.TempDir(), "mixed-cmap-scan.pdf")
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	// 1a. 无任何外部工具时：保持纯 Go 诚实降级并给出工具缺失说明
	withMockPDFTools(t, &mockPDFTools{})
	noTools, err := parseLocalPDFFile(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if noTools.Status != "partial" || noTools.Pages[1].Kind != "unsupported_encoding" || noTools.Pages[2].Kind != "scanned_image" {
		t.Fatalf("无工具时未保持诚实状态: %+v", noTools)
	}
	joinedLim := strings.Join(noTools.Limitations, ";")
	if !strings.Contains(joinedLim, "pdftotext") || !strings.Contains(joinedLim, "pdftoppm") {
		t.Fatalf("无工具时未说明可选本机增强工具: %v", noTools.Limitations)
	}

	// 1b. 本机同时有 pdftotext + pdftoppm + 本地 OCR 时：
	// 第 2 页 CMap/滤镜由 pdftotext 补齐并延续第 1 页跨页表头；第 3 页扫描页走本机 OCR 标为 scanned_ocr！
	mock := &mockPDFTools{
		textTool:   "pdftotext",
		renderTool: "pdftoppm",
		textPages: []string{
			"参数名 | 默认值 | 说明\n---|---|---\nport | 8080 | 基础端口",
			"timeout | 30s | 中文 CMap 续表行",
			"",
		},
		ocrByPage: map[int]string{
			3: "扫描页本地 OCR 结果：证书路径 /etc/ssl/cert.pem",
		},
	}
	withMockPDFTools(t, mock)
	enhanced, err := parseLocalPDFFile(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if enhanced.Status != "ok" || mock.textCalls.Load() != 1 || mock.ocrCalls.Load() != 1 {
		t.Fatalf("本机工具增强状态或调用次数异常: status=%s textCalls=%d ocrCalls=%d lim=%v",
			enhanced.Status, mock.textCalls.Load(), mock.ocrCalls.Load(), enhanced.Limitations)
	}
	if enhanced.Pages[1].Kind != "text" || !strings.Contains(enhanced.Pages[1].Text, "中文 CMap 续表行") ||
		enhanced.Pages[1].ContinuedFromPage != 1 || !strings.Contains(enhanced.Pages[1].TableHeader, "参数名") {
		t.Fatalf("第 2 页 CMap 补齐或跨页表头延续失败: %+v", enhanced.Pages[1])
	}
	if enhanced.Pages[2].Kind != "scanned_ocr" || !strings.Contains(enhanced.Pages[2].Text, "/etc/ssl/cert.pem") {
		t.Fatalf("第 3 页扫描页本机 OCR 标记或正文异常: %+v", enhanced.Pages[2])
	}

	// 2. 加密 PDF 与损坏 PDF 绝不调用任何外部工具（不绕过加密，不伪造修复）
	encRaw := buildSyntheticPDF([]synthPDFPageSpec{{Lines: []string{"Secret"}}}, "", true)
	encPath := filepath.Join(t.TempDir(), "enc.pdf")
	_ = os.WriteFile(encPath, encRaw, 0o600)
	badPath := filepath.Join(t.TempDir(), "bad.pdf")
	_ = os.WriteFile(badPath, []byte("NOT A REAL PDF"), 0o600)

	guardMock := &mockPDFTools{textTool: "pdftotext", renderTool: "pdftoppm", textPages: []string{"should-not-run"}}
	withMockPDFTools(t, guardMock)
	encRes, _ := parseLocalPDFFile(encPath)
	badRes, _ := parseLocalPDFFile(badPath)
	if encRes.Status != "encrypted" || badRes.Status != "corrupted" ||
		guardMock.textCalls.Load() != 0 || guardMock.ocrCalls.Load() != 0 {
		t.Fatalf("加密或损坏 PDF 不应触发外部工具: enc=%s bad=%s text=%d ocr=%d",
			encRes.Status, badRes.Status, guardMock.textCalls.Load(), guardMock.ocrCalls.Load())
	}

	// 3. 压缩对象流 PDF（有合法 %PDF- 与 %%EOF、非加密，但无明文 obj 节点）-> 由 mutool 按页恢复
	objStmPath := filepath.Join(t.TempDir(), "objstm.pdf")
	_ = os.WriteFile(objStmPath, []byte("%PDF-1.7\n% compressed xref stream only\n%%EOF\n"), 0o600)
	objMock := &mockPDFTools{
		textTool:  "mutool",
		textPages: []string{"对象流第 1 页正文", "对象流第 2 页正文"},
	}
	withMockPDFTools(t, objMock)
	objRes, err := parseLocalPDFFile(objStmPath)
	if err != nil || objRes.Status != "ok" || objRes.PageCount != 2 || objRes.Pages[1].Text != "对象流第 2 页正文" {
		t.Fatalf("压缩对象流 PDF 外部增强失败: %+v %v", objRes, err)
	}
}
