package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// 本机可选 PDF 工具增强层：在零 Go 外部依赖、零云端上传的前提下，
// 若本机 PATH 存在 pdftotext / mutool / pdftoppm，则自动增强复杂 CMap/压缩对象流与扫描页本机 OCR；
// 工具缺失或失败时诚实回落到纯 Go 解析器，绝不解密受保护 PDF，也绝不声称已读懂未解析页。

const (
	pdfMaxLocalOCRPages = 20
	pdfToolTimeout      = 30 * time.Second
)

type localPDFToolRunner interface {
	HasTextTool() string   // "pdftotext" | "mutool" | ""
	HasRenderTool() string // "pdftoppm" | "mutool" | ""
	ExtractTextPages(ctx context.Context, pdfPath string) ([]string, string, error)
	RenderPagePNG(ctx context.Context, pdfPath string, filePage int) ([]byte, string, error)
	LocalOCR(ctx context.Context, pngBytes []byte) (string, error)
}

var activePDFTools localPDFToolRunner = defaultPDFToolRunner{}

type defaultPDFToolRunner struct{}

func (defaultPDFToolRunner) HasTextTool() string {
	if _, err := exec.LookPath("pdftotext"); err == nil {
		return "pdftotext"
	}
	if _, err := exec.LookPath("mutool"); err == nil {
		return "mutool"
	}
	return ""
}

func (defaultPDFToolRunner) HasRenderTool() string {
	if _, err := exec.LookPath("pdftoppm"); err == nil {
		return "pdftoppm"
	}
	if _, err := exec.LookPath("mutool"); err == nil {
		return "mutool"
	}
	return ""
}

func (d defaultPDFToolRunner) ExtractTextPages(ctx context.Context, pdfPath string) ([]string, string, error) {
	tool := d.HasTextTool()
	if tool == "" {
		return nil, "", nil
	}
	tctx, cancel := context.WithTimeout(ctx, pdfToolTimeout)
	defer cancel()
	var cmd *exec.Cmd
	switch tool {
	case "pdftotext":
		cmd = exec.CommandContext(tctx, "pdftotext", "-enc", "UTF-8", pdfPath, "-")
	case "mutool":
		cmd = exec.CommandContext(tctx, "mutool", "draw", "-F", "txt", pdfPath)
	default:
		return nil, "", nil
	}
	hideChildWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return nil, tool, err
	}
	return splitFormFeedPages(string(out)), tool, nil
}

func (d defaultPDFToolRunner) RenderPagePNG(ctx context.Context, pdfPath string, filePage int) ([]byte, string, error) {
	tool := d.HasRenderTool()
	if tool == "" || filePage <= 0 {
		return nil, "", nil
	}
	tctx, cancel := context.WithTimeout(ctx, pdfToolTimeout)
	defer cancel()
	tmpDir, err := os.MkdirTemp("", "guizhi-pdf-page-*")
	if err != nil {
		return nil, tool, err
	}
	defer os.RemoveAll(tmpDir)

	pageArg := strconv.Itoa(filePage)
	switch tool {
	case "pdftoppm":
		prefix := filepath.Join(tmpDir, "page")
		cmd := exec.CommandContext(tctx, "pdftoppm", "-png", "-r", "150", "-f", pageArg, "-l", pageArg, "-singlefile", pdfPath, prefix)
		hideChildWindow(cmd)
		if err := cmd.Run(); err != nil {
			return nil, tool, err
		}
		raw, err := os.ReadFile(prefix + ".png")
		return raw, tool, err
	case "mutool":
		outFile := filepath.Join(tmpDir, "page.png")
		cmd := exec.CommandContext(tctx, "mutool", "draw", "-F", "png", "-r", "150", "-o", outFile, pdfPath, pageArg)
		hideChildWindow(cmd)
		if err := cmd.Run(); err != nil {
			return nil, tool, err
		}
		raw, err := os.ReadFile(outFile)
		return raw, tool, err
	default:
		return nil, "", nil
	}
}

func (defaultPDFToolRunner) LocalOCR(ctx context.Context, pngBytes []byte) (string, error) {
	return recognizeScreen(ctx, pngBytes)
}

func splitFormFeedPages(raw string) []string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.TrimSuffix(raw, "\f")
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, "\f")
	if len(parts) > pdfMaxPages {
		parts = parts[:pdfMaxPages]
	}
	return parts
}

func enhanceLocalPDFWithTools(ctx context.Context, pdfPath string, raw []byte, res localPDFResult, tools localPDFToolRunner) localPDFResult {
	if tools == nil {
		return res
	}
	// 严禁对加密 PDF 或损坏文件头/尾的 PDF 调用外部工具（不绕过加密，不伪造修复）。
	if res.Status == "encrypted" {
		return res
	}
	trimmed := bytes.TrimLeft(raw, " \t\r\n")
	if !bytes.HasPrefix(trimmed, []byte("%PDF-")) || !bytes.Contains(raw, []byte("%%EOF")) {
		return res
	}

	needTextTool := res.Status == "corrupted" && len(res.Pages) == 0
	for _, p := range res.Pages {
		if p.Kind == "unsupported_encoding" {
			needTextTool = true
			break
		}
	}

	var notes []string
	enhanced := false

	// 1. 尝试使用本机 pdftotext / mutool 补齐未支持编码页或压缩对象流页树。
	if needTextTool {
		if textTool := tools.HasTextTool(); textTool != "" {
			extPages, usedTool, err := tools.ExtractTextPages(ctx, pdfPath)
			if err == nil && len(extPages) > 0 {
				if len(res.Pages) == 0 {
					// 压缩对象流导致纯 Go 未读出页节点时，按外部工具按页输出重建 1 起算页表。
					res.Pages = make([]localPDFPage, 0, len(extPages))
					for i, rawText := range extPages {
						t := normalizePDFPageText(rawText)
						kind := "blank"
						if t != "" {
							kind = "text"
						}
						res.Pages = append(res.Pages, localPDFPage{
							FilePage:    i + 1,
							PrintedPage: strconv.Itoa(i + 1),
							Kind:        kind,
							Text:        t,
						})
					}
					enhanced = true
					notes = append(notes, fmt.Sprintf("已使用本机 %s 提取压缩对象流 PDF 文字层（共 %d 页）。", usedTool, len(res.Pages)))
				} else {
					fixed := 0
					for i := range res.Pages {
						if res.Pages[i].Kind == "unsupported_encoding" && i < len(extPages) {
							if t := normalizePDFPageText(extPages[i]); t != "" {
								res.Pages[i].Text = t
								res.Pages[i].Kind = "text"
								fixed++
							}
						}
					}
					if fixed > 0 {
						enhanced = true
						notes = append(notes, fmt.Sprintf("已使用本机 %s 补齐 %d 页自定义编码/CMap 文字层。", usedTool, fixed))
					}
				}
			}
		} else {
			notes = append(notes, "本机未检测到 pdftotext / mutool，安装后可增强复杂字体 CMap 与压缩对象流 PDF 提取。")
		}
	}

	// 2. 对仍为扫描图像页的页面，若本机装有 pdftoppm / mutool，则渲染为 PNG 后走本机系统 OCR（绝不外发云端）。
	scannedIdx := []int{}
	for i, p := range res.Pages {
		if p.Kind == "scanned_image" {
			scannedIdx = append(scannedIdx, i)
		}
	}
	ocrPages := 0
	if len(scannedIdx) > 0 {
		if renderTool := tools.HasRenderTool(); renderTool != "" {
			limit := min(len(scannedIdx), pdfMaxLocalOCRPages)
			for _, idx := range scannedIdx[:limit] {
				pngBytes, _, err := tools.RenderPagePNG(ctx, pdfPath, res.Pages[idx].FilePage)
				if err != nil || len(pngBytes) == 0 {
					continue
				}
				ocrText, err := tools.LocalOCR(ctx, pngBytes)
				if err != nil {
					continue
				}
				if t := normalizePDFPageText(ocrText); t != "" {
					res.Pages[idx].Text = t
					res.Pages[idx].Kind = "scanned_ocr"
					ocrPages++
					enhanced = true
				}
			}
			if ocrPages > 0 {
				notes = append(notes, fmt.Sprintf("已使用本机 %s + 系统本地 OCR 识别 %d 页扫描图像（零云端上传；识别结果可能存在误差，请对照原页核对）。", renderTool, ocrPages))
			}
			if len(scannedIdx) > pdfMaxLocalOCRPages {
				notes = append(notes, fmt.Sprintf("扫描页超过单次本机 OCR 上限（%d 页），其余扫描页保留原状。", pdfMaxLocalOCRPages))
			}
		} else {
			notes = append(notes, "本机未检测到 pdftoppm / mutool，无法对扫描页执行本机 OCR（绝不直传云端）。")
		}
	}

	if !enhanced {
		if len(notes) > 0 {
			res.Limitations = append(res.Limitations, notes...)
		}
		return res
	}

	// 3. 增强后重新计算跨页表格表头延续、页面统计与诚实状态说明。
	var prevHeader string
	var prevCols int
	textPages, ocrCount, scannedRem, unsupportedRem := 0, 0, 0, 0
	for i := range res.Pages {
		p := &res.Pages[i]
		p.TableHeader = ""
		p.ContinuedFromPage = 0
		switch p.Kind {
		case "text", "scanned_ocr":
			if p.Kind == "text" {
				textPages++
			} else {
				ocrCount++
			}
			header, cols, startsWithDataRow := detectPDFTableInfo(p.Text)
			if startsWithDataRow && prevHeader != "" && cols == prevCols && header == "" {
				p.TableHeader = prevHeader
				p.ContinuedFromPage = p.FilePage - 1
			}
			if header != "" {
				p.TableHeader = header
				prevHeader = header
				prevCols = cols
			} else if !startsWithDataRow {
				prevHeader = ""
				prevCols = 0
			}
		case "scanned_image":
			scannedRem++
			prevHeader = ""
			prevCols = 0
		case "unsupported_encoding":
			unsupportedRem++
			prevHeader = ""
			prevCols = 0
		default:
			prevHeader = ""
			prevCols = 0
		}
	}

	res.PageCount = len(res.Pages)
	res.Limitations = append([]string{}, notes...)
	if scannedRem > 0 {
		res.Limitations = append(res.Limitations, fmt.Sprintf("仍有 %d 页扫描图像页未能识别文字。", scannedRem))
	}
	if unsupportedRem > 0 {
		res.Limitations = append(res.Limitations, fmt.Sprintf("仍有 %d 页使用未支持的压缩滤镜或自定义字体 CMap，本机解析器未声称已读懂这些页面。", unsupportedRem))
	}
	switch {
	case textPages == 0 && ocrCount == 0 && scannedRem > 0 && unsupportedRem == 0:
		res.Status = "scanned_only"
	case unsupportedRem > 0 || scannedRem > 0:
		res.Status = "partial"
	default:
		res.Status = "ok"
	}
	return res
}
