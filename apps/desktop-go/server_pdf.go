package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

// 服务端 PDF 原件存储、页级索引、同词多页搜索与翻回原页（第 74 步）。

var reLocalPDFRef = regexp.MustCompile(`local-pdf://([A-Za-z0-9_][A-Za-z0-9_.-]{0,200}\.pdf)`)

func extractLocalPDFRef(content string) (string, bool) {
	m := reLocalPDFRef.FindStringSubmatch(content)
	if m == nil {
		return "", false
	}
	return m[1], true
}

func (l *Library) initPDFIndex(ctx context.Context) error {
	stmts := []sqlite.Statement{
		{SQL: `CREATE TABLE IF NOT EXISTS server_pdf_documents(
 item_id TEXT PRIMARY KEY REFERENCES knowledge_items(id) ON DELETE CASCADE,
 item_updated_at INTEGER NOT NULL,
 pdf_ref TEXT NOT NULL,
 file_sha256 TEXT NOT NULL,
 page_count INTEGER NOT NULL,
 status TEXT NOT NULL,
 limitations TEXT NOT NULL)`},
		{SQL: `CREATE TABLE IF NOT EXISTS server_pdf_pages(
 id INTEGER PRIMARY KEY,
 item_id TEXT NOT NULL REFERENCES knowledge_items(id) ON DELETE CASCADE,
 file_page INTEGER NOT NULL,
 printed_page TEXT NOT NULL,
 kind TEXT NOT NULL,
 text TEXT NOT NULL,
 table_header TEXT NOT NULL,
 continued_from_page INTEGER NOT NULL DEFAULT 0,
 UNIQUE(item_id,file_page))`},
		{SQL: `CREATE VIRTUAL TABLE IF NOT EXISTS server_pdf_fts USING fts5(item_id UNINDEXED, file_page UNINDEXED, body)`},
		{SQL: `CREATE TRIGGER IF NOT EXISTS server_pdf_item_change AFTER UPDATE OF content,deleted_at ON knowledge_items
 WHEN OLD.content IS NOT NEW.content OR OLD.deleted_at IS NOT NEW.deleted_at
 BEGIN
  DELETE FROM server_pdf_fts WHERE item_id=NEW.id;
  DELETE FROM server_pdf_pages WHERE item_id=NEW.id;
  DELETE FROM server_pdf_documents WHERE item_id=NEW.id;
 END`},
		{SQL: `CREATE TRIGGER IF NOT EXISTS server_pdf_item_delete BEFORE DELETE ON knowledge_items
 BEGIN
  DELETE FROM server_pdf_fts WHERE item_id=OLD.id;
  DELETE FROM server_pdf_pages WHERE item_id=OLD.id;
  DELETE FROM server_pdf_documents WHERE item_id=OLD.id;
 END`},
	}
	_, err := l.db.Transaction(ctx, stmts)
	return err
}

type pdfDocumentOverview struct {
	ItemID      string            `json:"itemId"`
	UpdatedAt   int64             `json:"updatedAt"`
	PDFRef      string            `json:"pdfRef"`
	MediaURL    string            `json:"mediaUrl"`
	FileSHA256  string            `json:"fileSha256"`
	PageCount   int               `json:"pageCount"`
	Status      string            `json:"status"`
	Limitations []string          `json:"limitations"`
	Pages       []pdfPageSummary  `json:"pages"`
}

type pdfPageSummary struct {
	FilePage          int    `json:"filePage"`
	PrintedPage       string `json:"printedPage"`
	Kind              string `json:"kind"`
	Excerpt           string `json:"excerpt"`
	TableHeader       string `json:"tableHeader,omitempty"`
	ContinuedFromPage int    `json:"continuedFromPage,omitempty"`
	JumpURL           string `json:"jumpUrl"`
}

type pdfSearchHit struct {
	ItemID            string `json:"itemId"`
	Title             string `json:"title"`
	UpdatedAt         int64  `json:"updatedAt"`
	PDFRef            string `json:"pdfRef"`
	FilePage          int    `json:"filePage"`
	PrintedPage       string `json:"printedPage"`
	Kind              string `json:"kind"`
	Snippet           string `json:"snippet"`
	TableHeader       string `json:"tableHeader,omitempty"`
	ContinuedFromPage int    `json:"continuedFromPage,omitempty"`
	JumpURL           string `json:"jumpUrl"`
}

func pdfJumpURL(ref string, filePage int) string {
	return fmt.Sprintf("/api/media/documents/%s#page=%d", ref, filePage)
}

var errPDFNotFound = errors.New("未找到 PDF 原件或条目已删除")

func (l *Library) ensurePDFIndexed(ctx context.Context, itemID string) (pdfDocumentOverview, error) {
	rows, err := l.rdb().Query(ctx, "SELECT content,updated_at FROM knowledge_items WHERE id=? AND deleted_at IS NULL", itemID)
	if err != nil {
		return pdfDocumentOverview{}, err
	}
	if len(rows.Values) == 0 {
		return pdfDocumentOverview{}, errPDFNotFound
	}
	content, updatedAt := str(rows.Values[0][0]), asInt(rows.Values[0][1])
	ref, ok := extractLocalPDFRef(content)
	if !ok {
		return pdfDocumentOverview{}, errPDFNotFound
	}
	full, _, err := safeJoinFile(l.paths.AttachmentsDir(), ref)
	if err != nil {
		return pdfDocumentOverview{}, errPDFNotFound
	}
	// 检查是否已有当前版本和文件摘要的缓存。
	cached, err := l.rdb().Query(ctx, "SELECT item_updated_at,pdf_ref,file_sha256,page_count,status,limitations FROM server_pdf_documents WHERE item_id=?", itemID)
	if err != nil {
		return pdfDocumentOverview{}, err
	}
	sum, err := fileSHA256(full)
	if err != nil {
		return pdfDocumentOverview{}, err
	}
	needIndex := true
	if len(cached.Values) == 1 && asInt(cached.Values[0][0]) == updatedAt && str(cached.Values[0][1]) == ref && str(cached.Values[0][2]) == sum {
		needIndex = false
	}
	if needIndex {
		parsed, err := parseLocalPDFFileWithContext(ctx, full)
		if err != nil {
			return pdfDocumentOverview{}, err
		}
		limRaw, _ := json.Marshal(parsed.Limitations)
		l.writeMu.Lock()
		stmts := []sqlite.Statement{
			{SQL: "DELETE FROM server_pdf_fts WHERE item_id=?", Args: []any{itemID}},
			{SQL: "DELETE FROM server_pdf_pages WHERE item_id=?", Args: []any{itemID}},
			{SQL: `INSERT OR REPLACE INTO server_pdf_documents(item_id,item_updated_at,pdf_ref,file_sha256,page_count,status,limitations)
 VALUES(?,?,?,?,?,?,?)`, Args: []any{itemID, updatedAt, ref, parsed.SHA256, parsed.PageCount, parsed.Status, string(limRaw)}},
		}
		for _, p := range parsed.Pages {
			stmts = append(stmts,
				sqlite.Statement{
					SQL: `INSERT INTO server_pdf_pages(item_id,file_page,printed_page,kind,text,table_header,continued_from_page)
 VALUES(?,?,?,?,?,?,?)`,
					Args: []any{itemID, p.FilePage, p.PrintedPage, p.Kind, p.Text, p.TableHeader, p.ContinuedFromPage},
				},
			)
			if p.Text != "" {
				// 索引页正文与继承表头，方便跨页表格也能按表头+行值命回原页。
				indexBody := p.Text
				if p.TableHeader != "" && p.ContinuedFromPage > 0 {
					indexBody = p.TableHeader + "\n" + p.Text
				}
				stmts = append(stmts, sqlite.Statement{
					SQL:  "INSERT INTO server_pdf_fts(rowid,item_id,file_page,body) SELECT id,item_id,file_page,? FROM server_pdf_pages WHERE item_id=? AND file_page=?",
					Args: []any{SegmentTextForFts(indexBody), itemID, p.FilePage},
				})
			}
		}
		_, txErr := l.db.Transaction(ctx, stmts)
		l.writeMu.Unlock()
		if txErr != nil {
			return pdfDocumentOverview{}, txErr
		}
	}

	docRows, err := l.rdb().Query(ctx, "SELECT item_updated_at,pdf_ref,file_sha256,page_count,status,limitations FROM server_pdf_documents WHERE item_id=?", itemID)
	if err != nil || len(docRows.Values) == 0 {
		return pdfDocumentOverview{}, err
	}
	d := docRows.Values[0]
	var limitations []string
	_ = json.Unmarshal([]byte(str(d[5])), &limitations)
	if limitations == nil {
		limitations = []string{}
	}
	pageRows, err := l.rdb().Query(ctx, `SELECT file_page,printed_page,kind,text,table_header,continued_from_page
 FROM server_pdf_pages WHERE item_id=? ORDER BY file_page`, itemID)
	if err != nil {
		return pdfDocumentOverview{}, err
	}
	pages := make([]pdfPageSummary, 0, len(pageRows.Values))
	for _, r := range pageRows.Values {
		fp := int(asInt(r[0]))
		pages = append(pages, pdfPageSummary{
			FilePage:          fp,
			PrintedPage:       str(r[1]),
			Kind:              str(r[2]),
			Excerpt:           makeSnippet(str(r[3])),
			TableHeader:       str(r[4]),
			ContinuedFromPage: int(asInt(r[5])),
			JumpURL:           pdfJumpURL(ref, fp),
		})
	}
	return pdfDocumentOverview{
		ItemID:      itemID,
		UpdatedAt:   asInt(d[0]),
		PDFRef:      str(d[1]),
		MediaURL:    "/api/media/documents/" + str(d[1]),
		FileSHA256:  str(d[2]),
		PageCount:   int(asInt(d[3])),
		Status:      str(d[4]),
		Limitations: limitations,
		Pages:       pages,
	}, nil
}

func (l *Library) searchPDFPages(ctx context.Context, query, itemID string, excludeLocal bool, limit int, rankByRelevance ...bool) ([]pdfSearchHit, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return []pdfSearchHit{}, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	// 先确保目标 PDF（或未索引 PDF 条目）已与当前版本同步。
	if itemID != "" {
		if _, err := l.ensurePDFIndexed(ctx, itemID); err != nil && !errors.Is(err, errPDFNotFound) {
			return nil, err
		}
	} else {
		stale, err := l.rdb().Query(ctx, `SELECT i.id FROM knowledge_items i LEFT JOIN server_pdf_documents d ON d.item_id=i.id
 WHERE i.deleted_at IS NULL AND instr(i.content,'local-pdf://')>0 AND (d.item_id IS NULL OR d.item_updated_at!=i.updated_at) LIMIT 20`)
		if err != nil {
			return nil, err
		}
		for _, r := range stale.Values {
			_, _ = l.ensurePDFIndexed(ctx, str(r[0]))
		}
	}
	match, ok := BuildFtsMatchQuery(query, FtsRecall)
	if !ok {
		return []pdfSearchHit{}, nil
	}
	conds := []string{"server_pdf_fts MATCH ?", "i.deleted_at IS NULL", "d.item_updated_at=i.updated_at"}
	args := []any{match}
	if itemID != "" {
		conds = append(conds, "p.item_id=?")
		args = append(args, itemID)
	}
	if excludeLocal {
		conds = append(conds, "s.mode!='local'")
	}
	orderBy := "p.item_id,p.file_page"
	if len(rankByRelevance) > 0 && rankByRelevance[0] {
		orderBy = "bm25(server_pdf_fts),p.file_page"
	}
	args = append(args, limit)
	sql := `SELECT p.item_id,i.title,i.updated_at,d.pdf_ref,p.file_page,p.printed_page,p.kind,p.text,p.table_header,p.continued_from_page
 FROM server_pdf_fts JOIN server_pdf_pages p ON p.id=server_pdf_fts.rowid
 JOIN server_pdf_documents d ON d.item_id=p.item_id
 JOIN knowledge_items i ON i.id=p.item_id
 JOIN server_ai_sources s ON s.id=i.id
 WHERE ` + strings.Join(conds, " AND ") + ` ORDER BY ` + orderBy + ` LIMIT ?`
	rows, err := l.rdb().Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	hits := make([]pdfSearchHit, 0, len(rows.Values))
	for _, r := range rows.Values {
		ref := str(r[3])
		fp := int(asInt(r[4]))
		hits = append(hits, pdfSearchHit{
			ItemID:            str(r[0]),
			Title:             str(r[1]),
			UpdatedAt:         asInt(r[2]),
			PDFRef:            ref,
			FilePage:          fp,
			PrintedPage:       str(r[5]),
			Kind:              str(r[6]),
			Snippet:           makeSnippet(str(r[7])),
			TableHeader:       str(r[8]),
			ContinuedFromPage: int(asInt(r[9])),
			JumpURL:           pdfJumpURL(ref, fp),
		})
	}
	return hits, nil
}

func (s *HTTPServer) handlePDFPages(w http.ResponseWriter, r *http.Request, _ principal) {
	var req struct {
		ItemID string `json:"itemId"`
	}
	if !readJSONBody(w, r, 4096, &req) {
		return
	}
	if strings.TrimSpace(req.ItemID) == "" {
		respondError(w, 400, "请提供 PDF 条目 ID")
		return
	}
	overview, err := s.opts.Lib.ensurePDFIndexed(r.Context(), req.ItemID)
	if errors.Is(err, errPDFNotFound) {
		respondError(w, 404, err.Error())
		return
	}
	if err != nil {
		respondError(w, 500, "读取 PDF 页级索引失败，请重试")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	respondJSON(w, 200, overview)
}

func (s *HTTPServer) handlePDFSearch(w http.ResponseWriter, r *http.Request, _ principal) {
	var req struct {
		Query  string `json:"query"`
		ItemID string `json:"itemId"`
		Limit  int    `json:"limit"`
	}
	if !readJSONBody(w, r, 8192, &req) {
		return
	}
	hits, err := s.opts.Lib.searchPDFPages(r.Context(), req.Query, strings.TrimSpace(req.ItemID), false, req.Limit)
	if err != nil {
		respondError(w, 500, "检索 PDF 页面失败，请重试")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	respondJSON(w, 200, map[string]any{"total": len(hits), "hits": hits})
}

func (l *Library) extractPDFFile(resolved string, size int64) (*extractedContent, error) {
	if size > pdfMaxFileBytes {
		return nil, fmt.Errorf("PDF 超过 %d MB 上限", pdfMaxFileBytes>>20)
	}
	parsed, err := parseLocalPDFFile(resolved)
	if err != nil {
		return nil, err
	}
	asset, err := l.paths.saveMediaAsset(resolved, "pdf")
	if err != nil {
		return nil, err
	}
	base := filepathBaseNoExt(resolved)
	src := resolved
	var body strings.Builder
	fmt.Fprintf(&body, "[%s](local-pdf://%s)\n\n", filepathBaseName(resolved), asset)
	switch parsed.Status {
	case "encrypted":
		body.WriteString("> PDF 已加密，本机未提取文字内容，未直传云端。\n")
	case "corrupted":
		body.WriteString("> PDF 文件损坏或格式无效，无法解析页面内容。\n")
	case "scanned_only":
		fmt.Fprintf(&body, "> PDF 共 %d 页，均为扫描图像页（无内嵌文字层），暂未提取正文。\n", parsed.PageCount)
	default:
		fmt.Fprintf(&body, "> PDF 共 %d 页（本地解析状态：%s）。页码按文件第 1 页起算。\n", parsed.PageCount, parsed.Status)
		for _, lim := range parsed.Limitations {
			fmt.Fprintf(&body, "> 注意：%s\n", lim)
		}
		for _, p := range parsed.Pages {
			if p.Text == "" {
				continue
			}
			label := fmt.Sprintf("文件第 %d 页", p.FilePage)
			if p.PrintedPage != "" && p.PrintedPage != strconv.Itoa(p.FilePage) {
				label += fmt.Sprintf("（印刷页 %s）", p.PrintedPage)
			}
			fmt.Fprintf(&body, "\n## %s\n\n", label)
			if p.TableHeader != "" && p.ContinuedFromPage > 0 {
				fmt.Fprintf(&body, "> 续自文件第 %d 页表格表头：%s\n\n", p.ContinuedFromPage, p.TableHeader)
			}
			body.WriteString(p.Text)
			body.WriteString("\n")
		}
	}
	ex := &extractedContent{
		Title:     base,
		Content:   strings.TrimSpace(body.String()),
		ItemType:  "document",
		SourceURI: &src,
	}
	if len(parsed.Limitations) > 0 {
		ex.WarningReason = strings.Join(parsed.Limitations, " ")
	}
	if parsed.Status == "encrypted" || parsed.Status == "corrupted" || parsed.Status == "scanned_only" {
		ex.DegradedReason = ex.WarningReason
	}
	return ex, nil
}

func filepathBaseName(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	if idx := strings.LastIndex(p, "/"); idx >= 0 {
		return p[idx+1:]
	}
	return p
}

func filepathBaseNoExt(p string) string {
	name := filepathBaseName(p)
	if idx := strings.LastIndex(name, "."); idx > 0 {
		return name[:idx]
	}
	return name
}
