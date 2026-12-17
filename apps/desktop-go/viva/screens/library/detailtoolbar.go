package library

import (
	"unicode/utf16"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"guizhi-mygo-shell/native/services"
	"guizhi-mygo-shell/viva/icons"
	"guizhi-mygo-shell/viva/kit"
	"guizhi-mygo-shell/viva/locales"
)

// 内容面板的版面（渲染层 ContentPanel 的 return）：
//
//	flex min-h-0 flex-1 flex-col（article-content）
//	  relative flex min-h-0 flex-1 flex-col overflow-hidden app-wallpaper-panel
//	    工具栏（标签页 + 工具）、复核提醒、查找条（绝对定位）、阅读区
//
// 阅读区由岛里的页面渲染（detailreader.go；没接宿主时留白），文字稿标签是原生面板（detailtranscript.go，台账 B-067）；
// 工具栏上的转写、AI 排版、总结、讨论刷新接到 Store（M2-6d），长稿排版要先过确认框（longFormatDialog）。

// catalogAutoOpenMin 是渲染层 ForumFloorCatalog 的 CATALOG_AUTO_OPEN_MIN：讨论条数不少于它时，楼层目录默认展开。
const catalogAutoOpenMin = 20

// defaultCatalogOpen 是没有阅读记忆时楼层目录的开关。
func defaultCatalogOpen(replyCount int) bool { return replyCount >= catalogAutoOpenMin }

// editorPreview 读设置里「编辑器默认预览」（每次现读）；没接线时取默认值（开）。
func (s *Screen) editorPreview() bool {
	if s.EditorPreview == nil {
		return true
	}
	return s.EditorPreview()
}

// contentPanel 是详情下半部的内容面板。
func (s *Screen) contentPanel(v View, item services.LibraryItem, caps ItemCaps) {
	l := s.Look
	t := l.T
	p := &s.detail.panel
	s.syncPanel(item, caps)
	s.syncSnapshot(v, item, caps)
	active := p.activeTab(caps)
	s.syncEdit(item, active)
	s.bindThemed(item, caps, active) // 要在 readerLive 之前：它决定阅读区此刻是原文还是 AI 阅读页
	s.persistPanel(item, active)
	showFind := p.showFindBar(active, caps)
	p.canFind = showFind
	if !showFind {
		p.findOpen = false // 渲染层 effect：查找入口没了就关掉查找条
	}
	live := s.readerLive(item, caps, active)
	p.live = live
	if active != TabTranscript {
		s.leaveTranscript() // 离开文字稿页：补写还没写进记忆的位置，下次进来从头开始
	}
	ui.Key("content")
	ui.Column().FillWidth().Grow(1).MinHeight(0).Children(func() {
		ui.Key("panel")
		ui.Column().FillWidth().Grow(1).MinHeight(0).Clip().
			Draw(func(d *ui.DrawContext) {
				p.panelW, p.panelRect = d.Rect.Width, d.Rect
				l.PaintSurface(d, kit.Surface{Bg: t.UiPanelBg, Shadow: t.UiPanelShadow})
			}).
			Children(func() {
				if !s.HideToolbar {
					ui.Key("toolbar")
					s.panelToolbar(v, item, caps, active, showFind)
				}
				s.reviewNotice(v, item, caps.Trashed)
				if p.findOpen && showFind {
					ui.Key("find")
					s.findBar(active, live)
				} else {
					p.findFocused = false
				}
				// min-h-0 flex-1（data-article-reader）：阅读区。文字稿是原生面板，不走阅读岛（公众号网页快照在它之前，渲染层同序）。
				if active == TabTranscript && !(caps.IsWechat && p.snapshotView) {
					s.transcriptPane(v, item, caps)
				} else {
					s.readerArea(item, caps, active)
				}
			})
		s.longFormatDialog(v)
		if s.Themed != nil {
			s.Themed.Dialogs() // 生成设置、删除确认、阅读页设置菜单与资料面板：每一帧都要经过（关着的那一帧负责复位）
		}
	})
}

// longFormatDialog 是长稿排版确认框（渲染层 ContentPanel 末尾的 ConfirmDialog）：Store 发现文字稿很长时只设 PendingLongFormat，
// 等用户确认几十次串行请求的代价；确认才开始排版，取消、Esc、点遮罩都放弃。每一帧都要经过 ConfirmDialog（关着的那一帧它负责复位）。
func (s *Screen) longFormatDialog(v View) {
	var spec kit.ConfirmSpec
	if pending := v.Detail.Media.PendingLongFormat; pending != nil {
		spec = kit.ConfirmSpec{
			Open:        true,
			Title:       locales.LibraryTranscriptFormat(),
			Message:     locales.LibraryTranscriptFormatLongConfirm(pending.Chars, pending.Chunks),
			ConfirmText: locales.CommonConfirm(),
			CancelText:  locales.CommonCancel(),
		}
	}
	ui.Key("long-format")
	switch s.Look.ConfirmDialog(&s.detail.panel.longFormat, spec) {
	case kit.ConfirmAccepted:
		s.Store.ConfirmLongFormat(s.Ctx)
	case kit.ConfirmDismissed:
		s.Store.CancelLongFormat()
	}
}

// panelToolbar 是工具栏：flex min-h-12 shrink-0 flex-wrap items-center gap-x-3 gap-y-1 border-y border-border/50 px-6 py-1.5。
func (s *Screen) panelToolbar(v View, item services.LibraryItem, caps ItemCaps, active ReadingTab, showFind bool) {
	l := s.Look
	t := l.T
	pad := l.Space(1.5) + 1 // py-1.5 加上 border-y 的 1px
	// 渲染层是 flex-wrap 容器：min-h-12 比一行高时（align-content 缺省 stretch）这一行被拉到内容盒那么高、里面的项居中；
	// 折成多行时内容已经高过 min-h，不再有余量。「整块在内容盒里垂直居中」对这两种情形都成立。
	ui.Column().FillWidth().Shrink(0).MinHeight(l.Rem(3)).Justify(ui.Center).PadSides(pad, l.Space(6), pad, l.Space(6)).
		Draw(func(d *ui.DrawContext) {
			border := t.Border.WithAlpha(0.5)
			l.PaintEdge(d, kit.EdgeTop, 1, border)
			l.PaintEdge(d, kit.EdgeBottom, 1, border)
		}).
		Children(func() {
			ui.Key("line")
			ui.Flow().FillWidth().Items(ui.Center).Justify(ui.End).Gap(l.Space(3)).LineGap(l.Space(1)).Children(func() {
				ui.Key("tabs")
				s.tabGroup(item, caps, active)
				ui.Key("tools")
				s.toolGroup(item, v.Detail, caps, active, showFind)
			})
		})
}

// tabGroup 是标签页那一组：flex min-w-0 max-w-full flex-[1_0_auto] items-center gap-1 overflow-x-auto。
// 横向滚动（标签多到放不下）没有做：超出部分被裁掉（台账 B-059 的备注）。
func (s *Screen) tabGroup(item services.LibraryItem, caps ItemCaps, active ReadingTab) {
	l := s.Look
	p := &s.detail.panel
	wechatPreview := caps.IsWechat && p.snapshotView
	ui.Row().Items(ui.Center).Gap(l.Space(1)).Grow(1).Shrink(0).MinWidth(0).MaxWidthPercent(100).Clip().Children(func() {
		if caps.IsWechat {
			label := locales.ArticleAskViewSnapshot()
			if p.snapshotView {
				label = locales.LibraryBackToReading()
			}
			ui.Key("snapshot")
			if s.panelTab(label, gfx.Icon{}, p.snapshotView, "") {
				p.snapshotView = !p.snapshotView
				p.findActive, p.findCount = 0, 0
			}
		}
		if wechatPreview {
			// 公众号网页快照的工具条挂载点（flex min-w-0 items-center），内容见 detailsnapshot.go。
			ui.Key("snapshot-toolbar")
			ui.Row().Items(ui.Center).MinWidth(0).Children(func() {
				ui.Key("snapshot")
				s.snapshotToolbar(item)
			})
			return
		}
		tab := func(key string, tab ReadingTab, label string, icon gfx.Icon, suffix string) {
			ui.Key(key)
			if s.panelTab(label, icon, active == tab, suffix) {
				s.changeTab(item, caps, tab)
			}
		}
		if caps.ShowForumSummaryTab {
			tab("summary", TabSummary, locales.LibraryForumSummarySection(), icons.ScrollText, "")
		}
		body := locales.LibraryBodySection()
		if caps.ShowImagesTab {
			body = locales.LibraryCaptionSection() // sections 非空（图片条目）时正文页签叫「文案」
		}
		tab("body", TabBody, body, gfx.Icon{}, "")
		if caps.ShowRepliesTab {
			tab("replies", TabReplies, locales.LibraryForumRepliesSection(), icons.MessagesSquare, "")
		}
		if caps.ShowImagesTab {
			tab("images", TabImages, locales.LibraryImagesSection(), icons.Image, "")
		}
		if caps.ShowRecognizedTab {
			tab("recognized", TabRecognized, locales.LibraryRecognizedSection(), icons.ScanText, "")
		}
		if caps.ShowTranscriptTab {
			suffix := ""
			if caps.Transcript != "" {
				suffix = locales.LibraryTranscriptLength(len(utf16.Encode([]rune(caps.Transcript))))
			}
			tab("transcript", TabTranscript, locales.LibraryTranscript(), icons.AudioLines, suffix)
		}
	})
}

// panelTab 是一枚标签页按钮（渲染层 TabButton）：inline-flex h-8 shrink-0 items-center gap-1.5 rounded-lg px-2.5 text-xs
// font-medium；选中 bg-muted text-foreground，否则 text-muted-foreground hover:bg-accent/60 hover:text-foreground。
// suffix 是文字稿标签后面的字数（text-[10px] opacity-60）。
func (s *Screen) panelTab(label string, icon gfx.Icon, on bool, suffix string) bool {
	l := s.Look
	t := l.T
	box := l.Button(kit.ButtonSpec{
		Label: label, Icon: icon, IconSize: l.Rem(0.75), Toggle: true, On: on,
		Suffix: suffix, SuffixPx: 10, SuffixFade: 0.6,
	}, kit.ButtonStyle{
		Height: l.Rem(2), PadX: l.Space(2.5), Radius: l.Rem(0.75), Gap: l.Space(1.5), Text: kit.TextXS, Weight: kit.WeightMedium,
		Fg: t.MutedForeground, FgHover: t.Foreground, FgOn: t.Foreground,
		BgHover: t.Accent.WithAlpha(0.6), BgOn: t.Muted,
		Transition: kit.DurationDefault,
	})
	return box.Clicked()
}

// toolGroup 是工具那一组：ml-auto flex min-w-0 flex-wrap items-center gap-1。
// 主题阅读可用时（themedAvailable）工具栏最前面是读者工具条的挂载点（渲染层 setReaderToolbar 的容器，原文 / AI 阅读 / 目录 / 编辑由阅读区
// 经门户放进来，见 detailreadertoolbar.go）：没有接阅读岛（也没开 ReaderToolbar）时它是空的，但仍占一个弹性子项（相邻的 gap 照算）；
// 这时不摆「显示原文 / Markdown 渲染」（台账 B-059）。
//
// 媒体动作（渲染层 ContentPanel 的 discussionRefreshAction、summaryAction、transcriptActions）接到 Store，忙与禁用按渲染层互锁：
// 转写与区分说话人共用一个忙标记（RunningAction，只有发起的那一枚转圈，两枚都禁用）；AI 排版转圈时转写钮禁用、转写时排版钮禁用；
// 总结与刷新讨论互相禁用。Store 自己也挡重入，界面的禁用只是让用户看见「现在不能点」。
func (s *Screen) toolGroup(item services.LibraryItem, det DetailView, caps ItemCaps, active ReadingTab, showFind bool) {
	l := s.Look
	p := &s.detail.panel
	media := det.Media
	themed := p.themedAvailable(active)
	ui.Flow().Items(ui.Center).Gap(l.Space(1)).LineGap(l.Space(1)).Shrink(1).MinWidth(0).Children(func() {
		if themed {
			if s.readerToolbarOn() {
				ui.Key("reader-toolbar")
				s.readerToolbar(item, caps, active)
			} else {
				ui.Key("reader-toolbar")
				ui.Row().Items(ui.Center).MinWidth(0)
			}
		}
		if showFind {
			label := locales.LibraryPanelFindOpen()
			ui.Key("find")
			if s.toolButton(label, icons.Search, false, false) {
				p.findOpen = true
			}
		}
		if active != TabTranscript {
			if !caps.Trashed && active == TabReplies && caps.RefreshAvailable {
				// 转圈的是刷新讨论自己；总结在途时它只是禁用。
				ui.Key("refresh")
				if s.textToolButton(locales.LibraryForumDiscussionRefresh(), icons.RefreshCw, media.RefreshingDiscussion, media.Summarizing) {
					s.Store.RefreshForumDiscussion(s.Ctx)
				}
			}
			if !caps.Trashed && caps.SummaryAvailable {
				ui.Key("summary")
				if s.toolButton(caps.SummaryLabel, icons.ScrollText, media.Summarizing, media.RefreshingDiscussion) {
					s.Store.SummarizeMedia(s.Ctx)
				}
			}
			if !caps.Trashed && !themed {
				label := locales.LibraryRenderMarkdown()
				if p.isPreview {
					label = locales.LibraryShowSource()
				}
				ui.Key("preview")
				if s.textToolButton(label, gfx.Icon{}, false, false) {
					p.isPreview = !p.isPreview
				}
			}
			return
		}
		transcribing := media.RunningAction != ""
		if caps.Transcript != "" {
			// 排版在途且有逐块进度时，钮的名字就是进度（渲染层 label）；转写在途时禁用。
			label := locales.LibraryTranscriptFormat()
			if media.FormatProgress != nil {
				label = formatProgressText(media.FormatProgress)
			}
			ui.Key("format")
			if s.toolButton(label, icons.Sparkles, media.Formatting, transcribing) {
				s.Store.FormatTranscript(s.Ctx)
			}
		}
		if caps.CanTranscribe && caps.Transcript != "" {
			if det.CanDiarize {
				label := locales.LibraryTranscribeDiarize()
				ui.Key("diarize")
				if s.toolButton(label, icons.Users, media.RunningAction == MediaActionDiarize, transcribing) {
					s.Store.Transcribe(s.Ctx, true)
				}
			}
			label := locales.LibraryTranscribeRegenerate()
			ui.Key("regenerate")
			if s.toolButton(label, icons.RotateCcw, media.RunningAction == MediaActionTranscribe, transcribing) {
				s.Store.Transcribe(s.Ctx, false)
			}
		}
	})
}

// toolButton 是工具栏的图标钮（渲染层 ToolButton）：inline-flex h-8 w-8 shrink-0 rounded-lg text-muted-foreground
// hover:bg-accent/60 hover:text-foreground，图标 h-3.5 w-3.5；忙或禁用时整枚淡出（disabled:opacity-50）且不响应。
func (s *Screen) toolButton(label string, icon gfx.Icon, busy, disabled bool) bool {
	l := s.Look
	t := l.T
	spec := kit.ButtonSpec{Name: label, Hint: label, Center: true, Disabled: busy || disabled, Busy: busy, BusySize: l.Rem(0.875)}
	if !busy {
		spec.Icon, spec.IconSize = icon, l.Rem(0.875)
	}
	box := l.Button(spec, kit.ButtonStyle{
		Height: l.Rem(2), Width: l.Rem(2), Radius: l.Rem(0.75),
		Fg: t.MutedForeground, FgHover: t.Foreground, BgHover: t.Accent.WithAlpha(0.6),
		Transition: kit.DurationDefault, Surface: t.UiPanelBg,
	})
	return box.Clicked()
}

// textToolButton 是工具栏的小号文字钮（刷新讨论、显示原文 / Markdown 渲染）：inline-flex h-6 shrink-0 items-center gap-1
// rounded-md border border-border/70 px-2 text-[11px] text-muted-foreground hover:border-border hover:bg-accent/60 hover:text-foreground。
func (s *Screen) textToolButton(label string, icon gfx.Icon, busy, disabled bool) bool {
	l := s.Look
	t := l.T
	spec := kit.ButtonSpec{Label: label, Disabled: busy || disabled, Busy: busy, BusySize: l.Rem(0.875)}
	if !busy {
		spec.Icon, spec.IconSize = icon, l.Rem(0.875)
	}
	box := l.Button(spec, kit.ButtonStyle{
		Height: l.Rem(1.5), PadX: l.Space(2), Radius: l.Rem(0.75) - 2, Gap: l.Space(1), FontPx: 11, LinePx: 16.5,
		Fg: t.MutedForeground, FgHover: t.Foreground, BgHover: t.Accent.WithAlpha(0.6),
		Border: t.Border.WithAlpha(0.7), BorderHover: t.Border, BorderW: 1,
		Transition: kit.DurationDefault, Surface: t.UiPanelBg,
	})
	return box.Clicked()
}

// findBar 是查找条（渲染层 PanelFindBar，外面一层 absolute right-2 top-11 z-20 flex w-full max-w-[calc(100%-1rem)] justify-end）：
// flex h-8 w-72 max-w-[calc(100%-1rem)] items-center gap-1 rounded-lg border border-border bg-background/95 p-1 shadow-lg。
// 命中数由阅读区的页面回报（p.findCount）；没有接岛时恒为 0：输入非空时显示「无匹配」，上一个 / 下一个禁用。
//
// lifted 为真时（阅读岛在场）条画在更高的一层：原生视图盖住同层与更低层画的东西，所以条改用 ui.Overlay 放在面板的右上角（窗口坐标、取上一帧
// 量到的面板矩形，首帧没有就下一帧再画）；详情在表格视图的详情浮层里时，原生视图在浮层的层上，条要再高一层（kit.BandOverIslandInModal）。
func (s *Screen) findBar(active ReadingTab, lifted bool) {
	l := s.Look
	t := l.T
	p := &s.detail.panel
	filtering := jsTrim(p.findQuery) != ""
	hasMatches := filtering && p.findCount > 0
	placeholder := locales.LibraryPanelFindPlaceholder()
	if active == TabReplies {
		placeholder = locales.LibraryForumRepliesFilterPlaceholder()
	}
	bar := func(row ui.Box) ui.Box {
		return row.Height(l.Rem(2)).Items(ui.Center).Gap(l.Space(1)).
			PadSides(0, l.Space(1)+1, 0, l.Space(1)+1). // p-1 加 border 的 1px；竖向的 24px 子项在 32px 里居中，与 22px 内容盒里溢出居中同位
			Draw(func(d *ui.DrawContext) {
				l.PaintSurface(d, kit.Surface{Bg: t.Background.WithAlpha(0.95), Backdrop: t.Background, Border: t.Border, BorderW: 1, Radius: l.Rem(0.75), Shadows: kit.ShadowLG})
			})
	}
	body := func() {
		ui.Key("field")
		ui.Row().Grow(1).Basis(0).MinWidth(0).Height(l.Rem(1.5)).Items(ui.Center).Gap(l.Space(1)).
			PadSides(0, l.Space(1.5), 0, l.Space(1.5)).Children(func() {
			ui.Key("icon")
			l.Icon(icons.Search, l.Rem(0.75), t.MutedForeground.WithAlpha(0.7))
			// text-[11px]：<input> 的内容高是继承来的 1.5 倍行高 16.5px，Viva 的输入框至少 Size+6，取 17。
			// 渲染层的全局规则 input:focus-visible 给文本框 ring-2 ring-primary/50（框外 2 px，直角：<input> 没有圆角）；
			// 底板与输入是两个元素（Box.Draw 画在输入内容之上），环由先声明的底板读后声明的输入的聚焦状态来画（同设置页的十六进制框）。
			var input ui.Box
			var ring float32
			ui.Key("input-wrap")
			ui.Stack().Grow(1).Basis(0).MinWidth(0).Height(17).Children(func() {
				// 环围着 <input> 的边框盒，它高 16.5（11px 的 1.5 倍行高）；Viva 的输入框取 17，环按 16.5 画、与输入框同一中线（上下各让 0.25），
				// 否则框顶带小数的字号档里环的上下沿差一像素行（落进文字行矩形外扩 1 像素的墨迹区域，台账 G-028）。
				ui.Key("ring")
				ui.Row().Absolute().Top(0.25).Right(0).Bottom(0.25).Left(0).Draw(func(d *ui.DrawContext) { l.PaintInputRing(d, ring, 0) })
				ui.Key("input")
				input = l.Input(&p.find, placeholder, placeholder, kit.InputSpec{
					Size: 11, Weight: kit.WeightNormal, Color: t.Foreground, Height: 17, Placeholder: t.MutedForeground.WithAlpha(0.6),
				}).Absolute().Inset(0).AutoFocus()
				ui.Key("ring-anim")
				ring = l.InputRing(ui.ID(), input.State().Focused)
			})
			p.findFocused = input.State().Focused
			if input.Changed() {
				p.findQuery = p.find.Text()
				p.findActive = 0
			}
			if p.findQuery != "" {
				ui.Key("clear")
				if s.inputClear() {
					p.find.SetText("")
					p.findQuery, p.findActive = "", 0
				}
			}
		})
		if filtering {
			text := locales.LibraryPanelFindEmptyShort()
			if hasMatches {
				text = locales.LibraryPanelFindMatchIndex(p.findActive+1, p.findCount)
			}
			ui.Key("count")
			l.TextPx(text, 10, 15, kit.WeightNormal, t.MutedForeground.WithAlpha(0.8)).Shrink(0)
			ui.Key("prev")
			if s.findNavButton(locales.LibraryPanelFindPrevMatch(), icons.ChevronUp, !hasMatches) {
				s.findStep(-1)
			}
			ui.Key("next")
			if s.findNavButton(locales.LibraryPanelFindNextMatch(), icons.ChevronDown, !hasMatches) {
				s.findStep(1)
			}
		}
		ui.Key("close")
		if s.findNavButton(locales.CommonClose(), icons.X, false) {
			p.findOpen = false
		}
	}
	width := findBarWidth(l, p.panelW)
	if !lifted {
		bar(ui.Row().Absolute().Top(l.Space(11)).Right(l.Space(2)).Width(width)).Children(body)
		return
	}
	r := p.panelRect
	if r.Width <= 0 {
		ui.Canvas().RequestFrame() // 首帧还没有面板的矩形：下一帧再画
		return
	}
	band := kit.BandOverIsland
	if s.detail.modal.open {
		band = kit.BandOverIslandInModal
	}
	bounds := gfx.Rect{X: r.X + r.Width - l.Space(2) - width, Y: r.Y + l.Space(11), Width: width, Height: l.Rem(2)}
	layer := ui.Overlay(ui.OverlaySpec{Band: band, Bounds: bounds})
	if s.detail.modal.open {
		layer = l.WithinModal(&s.detail.modal.state, layer) // 在详情浮层里：焦点陷阱要放它进去
	}
	layer.Children(func() {
		ui.Key("bar")
		bar(ui.Row().FillWidth()).Children(body)
	})
}

// findBarWidth 是查找条的宽：外层包装是 w-full max-w-[calc(100%-1rem)]、条本身再取 max-w-[calc(100%-1rem)]，
// 所以条宽 = min(18rem, 面板宽 − 2rem)，右缘离面板 0.5rem；面板宽还没量到（首帧，panelW 为 0）时取 18rem。
func findBarWidth(l *kit.Look, panelW float32) float32 {
	width := l.Rem(18)
	if panelW > 0 {
		width = min(width, panelW-l.Rem(2))
	}
	return width
}

// findStep 在命中之间循环移动（渲染层 goPrev / goNext）：没有命中时什么也不做。
func (s *Screen) findStep(delta int) {
	p := &s.detail.panel
	if jsTrim(p.findQuery) == "" || p.findCount <= 0 {
		return
	}
	p.findActive = ((p.findActive+delta)%p.findCount + p.findCount) % p.findCount
}

// inputClear 是输入框里的清除钮：flex h-4 w-4 shrink-0 rounded text-muted-foreground hover:text-foreground，图标 h-3 w-3。
func (s *Screen) inputClear() bool {
	l := s.Look
	t := l.T
	return l.Button(kit.ButtonSpec{Icon: icons.X, IconSize: l.Rem(0.75), Center: true, Name: locales.HeaderClearSearch()}, kit.ButtonStyle{
		Height: l.Rem(1), Width: l.Rem(1), Radius: l.Rem(0.25),
		Fg: t.MutedForeground, FgHover: t.Foreground, Transition: kit.DurationDefault,
	}).Clicked()
}

// findNavButton 是查找条上的 24px 图标钮：flex h-6 w-6 shrink-0 rounded-md text-muted-foreground hover:bg-accent/60 hover:text-foreground
// disabled:opacity-40，图标 h-3.5 w-3.5。
func (s *Screen) findNavButton(label string, icon gfx.Icon, disabled bool) bool {
	l := s.Look
	t := l.T
	return l.Button(kit.ButtonSpec{Icon: icon, IconSize: l.Rem(0.875), Center: true, Name: label, Disabled: disabled}, kit.ButtonStyle{
		Height: l.Rem(1.5), Width: l.Rem(1.5), Radius: l.Rem(0.75) - 2,
		Fg: t.MutedForeground, FgHover: t.Foreground, BgHover: t.Accent.WithAlpha(0.6),
		Transition: kit.DurationDefault, DisabledOpacity: 0.4,
	}).Clicked()
}
