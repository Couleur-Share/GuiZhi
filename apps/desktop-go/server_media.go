package main

// 服务端媒体与上传（归知 2.0 / M1-A）：
//   GET  /api/media/{kind}/{name}  替代桌面的 local-image:// 与 local-video://，kind 仅限 images|videos；
//   POST /api/files/upload         替代本机文件选择对话框，multipart 上传到 assets/uploads，返回 upload:<名字> 引用，
//                                  之后用 import:enqueue（kind=file, input=引用）导入。
// 路径安全：文件名只接受 [A-Za-z0-9_.-]，拒绝点开头与符号链接，且最终路径必须落在媒体目录内。
// Media serving and multipart upload with strict name/extension/size checks.

import (
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var mediaNameRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,200}$`)

// uploadsDir 是上传暂存目录（assets/uploads）。
func (s *HTTPServer) uploadsDir() string { return filepath.Join(s.paths.AssetsDir(), "uploads") }

// mediaDirFor 把 kind 映射到媒体目录；其他 kind 一律拒绝。
func (s *HTTPServer) mediaDirFor(kind string) (string, bool) {
	switch kind {
	case "images":
		return s.paths.ImagesDir(), true
	case "videos":
		return s.paths.VideosDir(), true
	case "documents":
		return s.paths.AttachmentsDir(), true
	}
	return "", false
}

// safeJoinFile 在 dir 内按文件名定位一个普通文件：校验名字、拒绝符号链接，并二次确认路径没有逃出 dir。
func safeJoinFile(dir, name string) (string, os.FileInfo, error) {
	if !mediaNameRe.MatchString(name) || filepath.Base(name) != name || strings.Contains(name, "..") {
		return "", nil, errors.New("文件名不合法")
	}
	full := filepath.Join(dir, name)
	if filepath.Dir(full) != filepath.Clean(dir) {
		return "", nil, errors.New("文件名不合法")
	}
	st, err := os.Lstat(full)
	if err != nil {
		return "", nil, err
	}
	if !st.Mode().IsRegular() { // 符号链接、目录、设备文件都不提供
		return "", nil, errors.New("不是普通文件")
	}
	return full, st, nil
}

func (s *HTTPServer) handleMedia(w http.ResponseWriter, r *http.Request, _ principal) {
	dir, ok := s.mediaDirFor(r.PathValue("kind"))
	if !ok {
		respondError(w, http.StatusNotFound, "媒体类型不存在")
		return
	}
	full, st, err := safeJoinFile(dir, r.PathValue("name"))
	if err != nil {
		respondError(w, http.StatusNotFound, "文件不存在")
		return
	}
	f, err := os.Open(full)
	if err != nil {
		respondError(w, http.StatusNotFound, "文件不存在")
		return
	}
	defer f.Close()
	h := w.Header()
	if ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(full))); ct != "" {
		h.Set("Content-Type", ct)
	} else {
		h.Set("Content-Type", "application/octet-stream")
	}
	// 弱 ETag：大小 + 修改时间；If-None-Match / Range / If-Range 由 ServeContent 处理。
	h.Set("ETag", `W/"`+strconv.FormatInt(st.Size(), 16)+"-"+strconv.FormatInt(st.ModTime().UnixNano(), 16)+`"`)
	h.Set("Cache-Control", "private, max-age=86400")
	// SVG 等可执行内容被直接打开时不得运行脚本；PDF 仅允许同源内联打开以便 #page=N 定位。
	if strings.EqualFold(filepath.Ext(full), ".pdf") {
		h.Set("Content-Type", "application/pdf")
		h.Set("Content-Disposition", "inline")
		h.Set("Content-Security-Policy", "default-src 'none'; object-src 'self'; frame-ancestors 'self'")
	} else {
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	}
	http.ServeContent(w, r, filepath.Base(full), st.ModTime(), f)
}

// 上传限制：与导入管线的类型与大小口径一致（import_connectors.go 的 mediaSizeLimits / textFileMaxBytes）。
var uploadTextExts = map[string]bool{".txt": true, ".md": true, ".markdown": true}

const (
	maxUploadRequest = 1<<30 + 4<<20 // 单次请求总上限：1 GiB + 表单开销
	maxUploadFiles   = 20
)

var unsafeNameChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// sanitizeUploadName 把客户端文件名收敛为安全的显示名：只保留基名、限定字符集与长度；扩展名单独校验。
func sanitizeUploadName(orig string) (base, ext string) {
	orig = strings.ReplaceAll(orig, "\\", "/")
	orig = orig[strings.LastIndex(orig, "/")+1:]
	ext = strings.ToLower(filepath.Ext(orig))
	stem := strings.TrimSuffix(orig, filepath.Ext(orig))
	stem = strings.Trim(unsafeNameChars.ReplaceAllString(stem, "_"), "._-")
	if stem == "" {
		stem = "file"
	}
	if len(stem) > 60 {
		stem = stem[:60]
	}
	return stem, ext
}

// uploadLimit 返回扩展名允许的大小上限；不在白名单返回 0。
func uploadLimit(ext string) (kind string, limit int64) {
	if uploadTextExts[ext] {
		return "text", textFileMaxBytes
	}
	if ext == ".pdf" {
		return "pdf", pdfMaxFileBytes
	}
	if k := classifyMediaFile(ext); k != "" {
		return k, mediaSizeLimits[k]
	}
	return "", 0
}

type uploadedFile struct {
	Name         string `json:"name"`         // 导入引用：upload:<名字>
	StoredName   string `json:"storedName"`   // 暂存目录里的安全文件名
	OriginalName string `json:"originalName"` // 客户端原文件名的净化版本（仅展示）
	Kind         string `json:"kind"`
	Size         int64  `json:"size"`
}

func (s *HTTPServer) handleUpload(w http.ResponseWriter, r *http.Request, _ principal) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadRequest)
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(15 * time.Minute))
	mr, err := r.MultipartReader()
	if err != nil {
		respondError(w, http.StatusBadRequest, "需要 multipart/form-data 上传")
		return
	}
	if err := os.MkdirAll(s.uploadsDir(), 0o700); err != nil {
		respondError(w, http.StatusInternalServerError, "无法创建上传目录")
		return
	}
	var saved []uploadedFile
	rollback := func() {
		for _, f := range saved {
			_ = os.Remove(filepath.Join(s.uploadsDir(), f.StoredName))
		}
	}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			rollback()
			respondError(w, http.StatusBadRequest, "上传内容不完整或格式错误")
			return
		}
		if part.FileName() == "" { // 非文件字段忽略
			continue
		}
		if len(saved) >= maxUploadFiles {
			rollback()
			respondError(w, http.StatusBadRequest, "单次最多上传 "+strconv.Itoa(maxUploadFiles)+" 个文件")
			return
		}
		f, status, err := s.saveUploadPart(part)
		if err != nil {
			rollback()
			respondError(w, status, err.Error())
			return
		}
		saved = append(saved, f)
	}
	if len(saved) == 0 {
		respondError(w, http.StatusBadRequest, "没有收到文件")
		return
	}
	paths := make([]string, len(saved))
	for i, f := range saved {
		paths[i] = f.Name
	}
	respondJSON(w, http.StatusCreated, map[string]any{"ok": true, "files": saved, "paths": paths})
}

func (s *HTTPServer) saveUploadPart(part *multipart.Part) (uploadedFile, int, error) {
	base, ext := sanitizeUploadName(part.FileName())
	kind, limit := uploadLimit(ext)
	if kind == "" {
		return uploadedFile{}, http.StatusUnsupportedMediaType, errors.New("不支持的文件类型：" + ext)
	}
	stored := randomHex(8) + "-" + base + ext // 16 位十六进制前缀避免重名，格式见 uploadNameRe
	full := filepath.Join(s.uploadsDir(), stored)
	out, err := os.OpenFile(full, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return uploadedFile{}, http.StatusInternalServerError, errors.New("无法保存文件")
	}
	n, copyErr := io.Copy(out, io.LimitReader(part, limit+1))
	closeErr := out.Close()
	switch {
	case copyErr != nil:
		_ = os.Remove(full)
		return uploadedFile{}, http.StatusBadRequest, errors.New("上传中断或请求体过大")
	case n > limit:
		_ = os.Remove(full)
		return uploadedFile{}, http.StatusRequestEntityTooLarge, errors.New("文件超过大小上限：" + base + ext)
	case closeErr != nil:
		_ = os.Remove(full)
		return uploadedFile{}, http.StatusInternalServerError, errors.New("无法保存文件")
	}
	return uploadedFile{Name: uploadRefPrefix + stored, StoredName: stored, OriginalName: base + ext, Kind: kind, Size: n}, 0, nil
}

// sweepUploads 每小时清理暂存目录里超过 24 小时的文件（导入已把文件复制进 assets，暂存件不再需要）。
func (s *HTTPServer) sweepUploads() {
	sweep := func() {
		entries, err := os.ReadDir(s.uploadsDir())
		if err != nil {
			return
		}
		cutoff := time.Now().Add(-24 * time.Hour)
		for _, e := range entries {
			if info, err := e.Info(); err == nil && info.Mode().IsRegular() && info.ModTime().Before(cutoff) {
				_ = os.Remove(filepath.Join(s.uploadsDir(), e.Name()))
			}
		}
	}
	sweep()
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
			sweep()
		}
	}
}
