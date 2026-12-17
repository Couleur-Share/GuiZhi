package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// 第 73 步：带旁白 + 画面与字幕矛盾 + 重复场景 + 首尾帧；无旁白；跨小时；四入口回到同一操作；
// 改字幕/换视频/撤权保留原文与有效记录；整片理解仅做本地模拟契约验证。

func TestStep73VideoNarratedContradictionSilentAndFourEntries(t *testing.T) {
	font := screenTestFont(t)
	f := newServerFixture(t, testMasterKey, "", nil)
	ctx, l := context.Background(), f.rt.Lib

	// 1. 合成短片 A：带旁白、首尾帧、重复场景、画面命令 (podman) 与字幕口误 (docker) 矛盾。
	fileA := "step73-narrated.webm"
	filterA := "drawtext=fontfile='" + font + "':text='Terminal':fontsize=64:fontcolor=black:x=80:y=160:enable='lt(t,2.5)+between(t,4.5,5.8)'," +
		"drawtext=fontfile='" + font + "':text='podman compose up':fontsize=58:fontcolor=black:x=80:y=260:enable='between(t,2.5,4.5)'," +
		"drawtext=fontfile='" + font + "':text='Verify Complete':fontsize=60:fontcolor=black:x=80:y=180:enable='gte(t,5.9)'"
	cmdA := exec.Command("ffmpeg", "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i", "color=white:size=1024x576:rate=10:duration=8",
		"-vf", filterA, "-c:v", "libvpx", "-deadline", "realtime", "-threads", "1", filepath.Join(f.rt.Paths.VideosDir(), fileA))
	hideChildWindow(cmdA)
	if out, err := cmdA.CombinedOutput(); err != nil {
		t.Fatalf("合成视频 A 失败: %v %s", err, out)
	}
	idA := v2CreateItem(t, l, CreateInput{
		Title:    optStr("容器部署实操"),
		ItemType: optStr("video"),
		Content:  optStr("[视频](local-video://" + fileA + ")"),
	})
	// 字幕故意与画面矛盾：口播说 docker，实际画面运行 podman。
	s1 := "第一章 初始化配置。执行 docker compose up 启动服务。"
	s2 := "第二章 验证结果。确认容器状态正常。"
	segsA := []transcriptSegment{{s1, 0, 5900}, {s2, 6000, 8000}}
	if _, err := l.knowledgeUpdate(ctx, idA, UpdateInput{
		Transcript: optStr(s1 + s2),
		timing:     &transcriptTiming{asset: fileA, cues: alignTranscript(s1+s2, segsA)},
	}); err != nil {
		t.Fatal(err)
	}
	chA := f.postJSON(chapterPath, map[string]any{"itemId": idA}, 200)
	versionA := chA["updatedAt"]
	chaptersA := chA["chapters"].([]any)
	if len(chaptersA) != 2 || asInt(chaptersA[0].(map[string]any)["startMs"]) != 0 || asInt(chaptersA[1].(map[string]any)["startMs"]) != 6000 {
		t.Fatalf("首尾章节时间不符: %v", chaptersA)
	}
	// 首帧章首 OCR + 章内场景补扫（捕获 podman，去重重复出现的 Terminal）+ 尾章首帧 OCR。
	primary0 := f.postJSON(screenPath, map[string]any{"itemId": idA, "updatedAt": versionA, "startMs": 0, "scanScenes": false}, 200)
	scanned0 := f.postJSON(screenPath, map[string]any{"itemId": idA, "updatedAt": versionA, "startMs": 0, "scanScenes": true}, 200)
	if scanned0["scanned"] != true {
		t.Fatalf("第一章场景未扫完: %v", scanned0)
	}
	scenes0 := scanned0["scenes"].([]any)
	if len(scenes0) != 1 {
		t.Fatalf("重复场景未去重或漏检 podman 场景: got %d scenes=%v", len(scenes0), scenes0)
	}
	podmanScene := scenes0[0].(map[string]any)
	podmanMS := asInt(podmanScene["startMs"])
	if !strings.Contains(strings.ToLower(str(podmanScene["text"])), "podman") {
		t.Fatalf("画面 OCR 未识别 podman 命令: %v", podmanScene)
	}
	primaryEnd := f.postJSON(screenPath, map[string]any{"itemId": idA, "updatedAt": versionA, "startMs": 6000, "scanScenes": false}, 200)
	if !strings.Contains(strings.ToUpper(str(primaryEnd["text"])), "VERIFY") {
		t.Fatalf("尾章画面 OCR 异常: %v", primaryEnd)
	}
	// 人工校正画面文字并保留原 OCR，明确标出画面与旁白差异。
	f.postJSON(correctScreenPath, map[string]any{
		"itemId": idA, "updatedAt": versionA,
		"anchorMs": podmanMS, "startMs": podmanMS,
		"expectedText": podmanScene["text"],
		"text":         "podman compose up --build（以画面为准，旁白口误为 docker）",
	}, 200)
	_ = primary0

	// 配置本机模拟视觉与问答模型（零真实外发）。
	var visionCalls atomic.Int32
	cfg := setupFrameModel(t, f, func(w http.ResponseWriter, r *http.Request) {
		visionCalls.Add(1)
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		if strings.Contains(body, "视频执行了什么命令") {
			respondJSON(w, 200, map[string]any{
				"choices": []any{map[string]any{"message": map[string]string{"content": "无旁白片段中仅可见画面由红变为蓝，未出现命令行，无法补造命令。"}}},
				"usage":   map[string]any{"prompt_tokens": 25, "completion_tokens": 16},
			})
			return
		}
		respondJSON(w, 200, map[string]any{
			"choices": []any{map[string]any{"message": map[string]string{"content": "画面实际执行 podman compose up，与旁白 docker 不一致，请以画面命令为准 [1]。"}}},
			"usage":   map[string]any{"prompt_tokens": 30, "completion_tokens": 18},
		})
	})
	cfg["modelRouteDefaults"].(map[string]any)["mainText"] = "m1"
	f.postJSON("/api/rpc/settings:set", []any{cfg}, 200)

	// 双帧对比提问（0ms -> podmanMS）并保存为图文笔记 + 人工补充。
	pairPrev := f.postJSON(previewFramePath, map[string]any{"itemId": idA, "updatedAt": versionA, "atMs": podmanMS, "compareAtMs": 0}, 200)
	pairAns := f.postJSON(askFramePath, map[string]any{
		"itemId": idA, "updatedAt": versionA, "atMs": podmanMS, "compareAtMs": 0,
		"preview": pairPrev["preview"], "question": "实际命令和旁白有什么区别？",
	}, 200)
	secondFrame := pairPrev["second"].(map[string]any)
	savedNote := f.postJSON(askFramePath+"/notes", map[string]any{
		"itemId": idA, "updatedAt": versionA,
		"question": pairAns["noteQuestion"], "answer": pairAns["answer"],
		"model": pairPrev["model"], "proof": pairAns["noteProof"],
		"frames": []any{
			map[string]any{"startMs": pairPrev["startMs"], "image": pairPrev["image"]},
			map[string]any{"startMs": secondFrame["startMs"], "image": secondFrame["image"]},
		},
	}, 200)
	noteIDA := asInt(savedNote["id"])
	f.postJSON(askFramePath+"/notes/correction", map[string]any{
		"itemId": idA, "noteId": noteIDA, "updatedAt": versionA,
		"expectedText": "", "text": "复核确认命令为 podman compose up --build",
	}, 200)

	// 四入口统一回到同一操作（podmanMS）：
	// (1) 检索入口：字幕搜 docker 保留原句；画面搜 podman 命中 podmanMS；笔记搜复核命中 noteIDA + secondStartMs。
	spokenHit := f.postJSON(transcriptSearchPath, map[string]any{"search": "docker"}, 200)
	if asInt(spokenHit["total"]) != 1 {
		t.Fatalf("原字幕搜索应保留原句 docker: %v", spokenHit)
	}
	screenHit := f.postJSON(transcriptSearchPath, map[string]any{"search": "podman", "screenOnly": true}, 200)
	if asInt(screenHit["total"]) != 1 || asInt(screenHit["entries"].([]any)[0].(map[string]any)["startMs"]) != podmanMS {
		t.Fatalf("画面搜索未回到 podman 操作时间 %d: %v", podmanMS, screenHit)
	}
	noteHit := f.postJSON(transcriptSearchPath, map[string]any{"search": "podman", "notesOnly": true}, 200)
	if asInt(noteHit["total"]) != 1 {
		t.Fatalf("笔记搜索未命中人工校正笔记: %v", noteHit)
	}
	notePassages := noteHit["entries"].([]any)[0].(map[string]any)["passages"].([]any)
	if asInt(notePassages[0].(map[string]any)["noteId"]) != noteIDA || asInt(notePassages[0].(map[string]any)["secondStartMs"]) != asInt(secondFrame["startMs"]) {
		t.Fatalf("笔记搜索定位不符: %v", notePassages)
	}

	// (2) 问答入口：带 screen + frameNotes 问答返回指向该条目的引用和时间戳。
	askRes := f.postJSON("/api/ask", map[string]any{
		"mode": "knowledge", "question": "podman compose up 和旁白有什么区别",
		"includeScreen": true, "includeFrameNotes": true,
	}, 200)
	cites := askRes["citations"].([]any)
	if len(cites) == 0 || cites[0].(map[string]any)["id"] != idA {
		t.Fatalf("问答入口未引用该视频操作: %v", askRes)
	}

	// (3) 笔记阅读入口：读回原问答 + 人工补充 + canSeek=true + 前后两帧。
	readNote := f.postJSON(askFramePath+"/notes/read", map[string]any{"itemId": idA, "noteId": noteIDA}, 200)
	if readNote["canSeek"] != true || !strings.Contains(str(readNote["correction"]), "podman compose up --build") || len(readNote["frames"].([]any)) != 2 {
		t.Fatalf("笔记入口回看数据不完整: %v", readNote)
	}

	// (4) Wiki 入口：基于同一笔记编译 Wiki 分块，校验 footer 链接与 wikiNoteTargets 精准指向同一帧。
	previewWiki := f.postJSON("/api/rpc/wiki:compiler", []any{map[string]any{"action": "preview", "model": "vision-test", "frameNotesOnly": true}}, 200)
	entries := previewWiki["preview"].(map[string]any)["entries"].([]any)
	if len(entries) != 1 || entries[0].(map[string]any)["id"] != idA {
		t.Fatalf("Wiki 笔记预览未包含该视频: %v", previewWiki)
	}
	startWiki := f.postJSON("/api/rpc/wiki:compiler", []any{map[string]any{"action": "start", "model": "vision-test", "frameNotesOnly": true, "selected": entries}}, 200)
	jobID := startWiki["job"].(map[string]any)["id"]
	nextWiki := f.postJSON("/api/rpc/wiki:compiler", []any{map[string]any{"action": "next", "id": jobID}}, 200)
	work := nextWiki["work"].(map[string]any)
	finWiki := f.postJSON("/api/rpc/wiki:compiler", []any{map[string]any{
		"action": "finish", "work": work,
		"contributions": []any{map[string]any{"title": "容器部署纠偏", "normalizedTitle": "容器部署纠偏", "kind": "topic", "summary": "以画面 podman 为准", "body": "实操命令为 podman compose up --build。", "linkTargets": []string{}}},
	}}, 200)
	if finWiki["ok"] != true {
		t.Fatalf("Wiki 笔记编译写入失败: %v", finWiki)
	}
	doneWiki := f.postJSON("/api/rpc/wiki:compiler", []any{map[string]any{"action": "next", "id": jobID}}, 200)
	if doneWiki["job"].(map[string]any)["status"] != "completed" {
		t.Fatalf("Wiki 笔记任务未发布完成: %v", doneWiki)
	}
	targets, err := l.wikiNoteTargets(ctx, "容器部署纠偏")
	if err != nil || len(targets) != 2 {
		t.Fatalf("Wiki 跳转目标未绑定双帧: %v %v", targets, err)
	}
	blockKey := str(work["block"].(map[string]any)["key"])
	footer := wikiNoteFooter(blockKey)
	if !strings.Contains(footer, "#frame-note="+blockKey) {
		t.Fatalf("Wiki 脚注未带回跳锚点: %s", footer)
	}

	// 2. 合成短片 B：纯无旁白录屏（无转写、无时间轴），验证缺证据不补造命令，仍可预览/双帧/存笔记/检索。
	fileB := "step73-silent.webm"
	cmdB := exec.Command("ffmpeg", "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i", "color=red:size=480x270:rate=10:duration=2",
		"-vf", "drawbox=color=blue:t=fill:enable='gte(t,1)'", "-c:v", "libvpx", "-deadline", "realtime", "-threads", "1", filepath.Join(f.rt.Paths.VideosDir(), fileB))
	hideChildWindow(cmdB)
	if out, err := cmdB.CombinedOutput(); err != nil {
		t.Fatalf("合成无旁白视频 B 失败: %v %s", err, out)
	}
	idB := v2CreateItem(t, l, CreateInput{Title: optStr("无旁白演示"), ItemType: optStr("video"), Content: optStr("[视频](local-video://" + fileB + ")")})
	chB := f.postJSON(chapterPath, map[string]any{"itemId": idB}, 200)
	if chB["chapters"] != nil {
		t.Fatalf("无旁白视频不应伪造文字章节: %v", chB)
	}
	silentPrev := f.postJSON(previewFramePath, map[string]any{"itemId": idB, "updatedAt": chB["updatedAt"], "atMs": 1200, "compareAtMs": 0}, 200)
	silentAns := f.postJSON(askFramePath, map[string]any{
		"itemId": idB, "updatedAt": chB["updatedAt"], "atMs": 1200, "compareAtMs": 0,
		"preview": silentPrev["preview"], "question": "视频执行了什么命令？",
	}, 200)
	if !strings.Contains(str(silentAns["answer"]), "无法补造命令") {
		t.Fatalf("无旁白缺证据回答不符合预期: %v", silentAns)
	}

	// 3. 韧性验证：改字幕、替换视频、撤权均保留原文与有效记录。
	// (a) 改字幕：清空旧 OCR 索引，但保留原视频与已保存笔记（同一视频附件仍 canSeek=true）。
	if _, err := l.knowledgeUpdate(ctx, idA, UpdateInput{Transcript: optStr("修订后文字稿：不再包含旧字幕")}); err != nil {
		t.Fatal(err)
	}
	if v2Count(t, l, "SELECT count(*) FROM server_frame_text WHERE item_id=?", idA) != 0 {
		t.Fatal("修改字幕后未清理过时画面 OCR")
	}
	afterEdit := f.postJSON(askFramePath+"/notes/read", map[string]any{"itemId": idA, "noteId": noteIDA}, 200)
	if afterEdit["canSeek"] != true || !strings.Contains(str(afterEdit["correction"]), "podman") {
		t.Fatalf("改字幕后丢失了已保存笔记或误禁跳转: %v", afterEdit)
	}
	// (b) 替换视频文件：保留原笔记和截图可读，但 canSeek 置 false 且不再进入新问答。
	if _, err := l.knowledgeUpdate(ctx, idA, UpdateInput{Content: optStr("[视频](local-video://step73-replaced.webm)")}); err != nil {
		t.Fatal(err)
	}
	afterReplace := f.postJSON(askFramePath+"/notes/read", map[string]any{"itemId": idA, "noteId": noteIDA}, 200)
	if afterReplace["canSeek"] != false || !strings.Contains(str(afterReplace["answer"]), "podman") {
		t.Fatalf("替换视频后未保留原笔记或仍允许错位跳转: %v", afterReplace)
	}
	// (c) 撤权为仅本地：零新增云端调用，原文与已保存笔记仍可本机查看。
	if err := l.saveRule(ctx, policyRequest{Kind: "item", ID: idA, Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	beforeRevoke := visionCalls.Load()
	f.postJSON(previewFramePath, map[string]any{"itemId": idA, "updatedAt": afterReplace["updatedAt"], "atMs": 0}, 403)
	if visionCalls.Load() != beforeRevoke {
		t.Fatal("撤权后仍外发请求")
	}
	stillReadable := f.postJSON(askFramePath+"/notes/read", map[string]any{"itemId": idA, "noteId": noteIDA}, 200)
	if !strings.Contains(str(stillReadable["correction"]), "podman") {
		t.Fatal("撤权后破坏了本机已保存记录")
	}
}

func TestStep73CrossHourTimestampsAndWholeVideoMockContract(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	ctx, l := context.Background(), f.rt.Lib
	file := "step73-long.webm"
	id := v2CreateItem(t, l, CreateInput{
		Title:    optStr("两小时架构演练"),
		ItemType: optStr("video"),
		Content:  optStr("[视频](local-video://" + file + ")"),
	})
	// 覆盖 0ms 首帧、跨小时 3661250ms (1:01:01.250)、片尾 7199500ms (1:59:59.500)。
	c1, c2, c3 := "第一章 初始环境准备。", "第二章 跨小时热迁移操作。", "第三章 片尾回滚校验。"
	segs := []transcriptSegment{
		{c1, 0, 2000},
		{c2, 3661250, 3665000},
		{c3, 7199500, 7200000},
	}
	if _, err := l.knowledgeUpdate(ctx, id, UpdateInput{
		Transcript: optStr(c1 + c2 + c3),
		timing:     &transcriptTiming{asset: file, cues: alignTranscript(c1+c2+c3, segs)},
	}); err != nil {
		t.Fatal(err)
	}
	ch := f.postJSON(chapterPath, map[string]any{"itemId": id}, 200)
	chapters := ch["chapters"].([]any)
	if len(chapters) != 3 || asInt(chapters[0].(map[string]any)["startMs"]) != 0 ||
		asInt(chapters[1].(map[string]any)["startMs"]) != 3661250 || asInt(chapters[2].(map[string]any)["startMs"]) != 7199500 {
		t.Fatalf("跨小时首尾章节偏移异常: %v", chapters)
	}
	// 插入跨小时双帧笔记（1:01:01.250 -> 1:59:59.500），核对 Wiki 链接与检索定位。
	v2Exec(t, l, `INSERT INTO server_frame_notes(id,item_id,fingerprint,video_ref,question,answer,model,start_ms,image,second_ms,second_image)
 VALUES(11,?,X'11',?,'跨小时迁移步骤？','执行热迁移后需核对校验和','mock',3661250,X'FFD8FFD9',7199500,X'FFD8FFD9')`, id, file)
	if err := l.backfillFrameNotes(ctx); err != nil {
		t.Fatal(err)
	}
	m := wikiMaterial{ID: id, Title: "两小时架构演练", Content: "[视频](local-video://" + file + ")"}
	if err := l.loadWikiNotes(ctx, &m); err != nil || len(m.Notes) != 1 {
		t.Fatalf("跨小时笔记未加载进 Wiki 分块: %v %v", m.Notes, err)
	}
	footer := wikiNoteFooter(m.Notes[0].Key)
	if !strings.Contains(footer, "[1:01:01.250](#frame-note=") || !strings.Contains(footer, "[1:59:59.500](#frame-note=") {
		t.Fatalf("跨小时 Wiki 脚注格式异常: %s", footer)
	}

	// 整片理解模拟契约：仅本机 httptest 模拟传输，绝不上传真实视频；验证缺证据标缺、冲突显式标注、仅本地拦截。
	type wholeVideoStep struct {
		StepIndex      int    `json:"stepIndex"`
		StartMS        int64  `json:"startMs"`
		EndMS          int64  `json:"endMs"`
		EvidenceStatus string `json:"evidenceStatus"` // verified | missing_narration | missing_screen | conflict_detected
		NarrationQuote string `json:"narrationQuote,omitempty"`
		ScreenEvidence string `json:"screenEvidence,omitempty"`
		Command        string `json:"command,omitempty"`
	}
	var mockHits atomic.Int32
	contractServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mockHits.Add(1)
		respondJSON(w, 200, map[string]any{
			"steps": []wholeVideoStep{
				{StepIndex: 1, StartMS: 0, EndMS: 2000, EvidenceStatus: "conflict_detected", NarrationQuote: "docker compose up", ScreenEvidence: "podman compose up", Command: ""},
				{StepIndex: 2, StartMS: 3661250, EndMS: 3665000, EvidenceStatus: "missing_screen", NarrationQuote: "第二章 跨小时热迁移操作。", Command: ""},
				{StepIndex: 3, StartMS: 7199500, EndMS: 7200000, EvidenceStatus: "missing_narration", ScreenEvidence: "CHECKSUM OK", Command: ""},
			},
		})
	}))
	defer contractServer.Close()

	// 先对获准条目验证模拟契约结构（缺证据与冲突绝不补造命令）。
	reqCtx, err := l.aiContext(ctx, id, true)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequestWithContext(reqCtx, http.MethodPost, contractServer.URL, strings.NewReader(`{"mode":"contract-only","uploadMedia":false}`))
	resp, err := l.chatHTTP().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var parsed struct{ Steps []wholeVideoStep }
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil || len(parsed.Steps) != 3 {
		t.Fatalf("整片模拟契约解析失败: %v", err)
	}
	for _, st := range parsed.Steps {
		if st.EvidenceStatus != "verified" && st.Command != "" {
			t.Fatalf("缺证据或冲突步骤不得补造命令: %+v", st)
		}
	}
	// 撤权后整片模拟契约同样被 aiGuardTransport 阻断（零额外请求）。
	if err := l.saveRule(ctx, policyRequest{Kind: "item", ID: id, Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	localCtx, err := l.aiContext(ctx, id, true)
	if err != nil {
		t.Fatal(err)
	}
	blockedReq, _ := http.NewRequestWithContext(localCtx, http.MethodPost, contractServer.URL, strings.NewReader(`{"mode":"contract-only"}`))
	if _, err := l.chatHTTP().Do(blockedReq); err == nil || mockHits.Load() != 1 {
		t.Fatalf("撤权后整片契约仍外发: hits=%d err=%v", mockHits.Load(), err)
	}
}
