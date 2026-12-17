package themed

import (
	"strconv"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"guizhi-mygo-shell/viva/icons"
	"guizhi-mygo-shell/viva/kit"
	"guizhi-mygo-shell/viva/locales"
)

// 阅读页资料面板（ThemedReadingPageTools.tsx）：参考资料、页面图片、版本说明三个对话框。数据在 ReadingView（tools.go）。

// panelDialog 每一帧都要经过（Modal 靠它复位）：Panel 为 PanelNone 时什么也不画。
func (s *Screen) panelDialog() {
	l := s.Look
	panel := s.view.Panel
	open := s.attached && panel != PanelNone && s.view.Page() != nil
	title := ""
	switch panel {
	case PanelReferences:
		title = locales.ThemedReadingReaderReferences()
	case PanelAssets:
		title = locales.ThemedReadingAssets()
	case PanelNotes:
		title = locales.ThemedReadingReaderPageNotes()
	}
	closed := l.Modal(&s.tools.panel, kit.ModalSpec{
		Open: open, Size: kit.ModalLG, Title: title, CloseLabel: locales.CommonClose(),
		Body: func() {
			ui.Column().FillWidth().Gap(l.Space(3)).Children(func() {
				switch panel {
				case PanelReferences:
					ui.Key("refs")
					s.referencesPanel()
				case PanelAssets:
					ui.Key("assets")
					s.assetsPanel()
				case PanelNotes:
					ui.Key("notes")
					s.notesPanel()
				}
			})
		},
	})
	if closed {
		s.Reading.ClosePanel()
	}
}

// safeURL 报告链接能否交给系统浏览器：只放行 http / https（与阅读岛的链接校验一致）。
func safeURL(u string) bool {
	low := strings.ToLower(strings.TrimSpace(u))
	return strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "http://")
}

// openLink 用系统浏览器打开参考资料；失败带原因提示。
func (s *Screen) openLink(url string) {
	if s.Hooks.OpenExternal == nil || !safeURL(url) {
		return
	}
	if err := s.Hooks.OpenExternal(url); err != nil {
		s.Guard.Fail(locales.ThemedReadingReaderReferences(), "themedReading.openLink", err)
	}
}

// referencesPanel 是参考资料列表：读取中、读取失败（可重试）、没有资料、逐条资料。
func (s *Screen) referencesPanel() {
	l := s.Look
	t := l.T
	refs := s.view.Refs
	switch {
	case refs.Error != "":
		ui.Key("error")
		if l.LoadErrorState(refs.Error) {
			s.spawn(func() { s.Reading.OpenPanel(PanelReferences) })
		}
		return
	case refs.Loading:
		ui.Key("loading")
		s.statusLine(locales.ThemedReadingLoading())
		return
	case len(refs.Items) == 0:
		ui.Key("none")
		s.bodyText(locales.ThemedReadingReaderNoReferences(), t.MutedForeground)
		return
	}
	for i, r := range refs.Items {
		ui.Key("ref" + strconv.Itoa(i))
		// <article className="border-b border-border/50 pb-3 text-sm">：链接标题、下面一行「获取于 日期」，没有网址行与外链图标。
		ui.Column().FillWidth().PadSides(0, 0, l.Space(3)+1, 0).Draw(func(d *ui.DrawContext) {
			l.PaintEdge(d, kit.EdgeBottom, 1, t.Border.WithAlpha(0.5))
		}).Children(func() {
			if safeURL(r.URL) && s.Hooks.OpenExternal != nil {
				ui.Key("link")
				ui.Row().Height(l.Rem(1.25)).Items(ui.Center).Children(func() {
					ui.Key("title")
					if s.textLinkAs(refTitle(r.Title, r.URL), kit.TextSM, gfx.RoleLink, l.Rem(1.125)) {
						s.openLink(r.URL)
					}
				})
			} else {
				ui.Key("title")
				l.Text(refTitle(r.Title, r.URL), kit.TextSM, kit.WeightNormal, t.Primary, kit.Wrapped())
			}
			ui.Key("date")
			s.smallText(ReferenceDate(r, s.Loc, s.Locale)).MarginTop(l.Space(1))
		})
	}
}

func refTitle(title, url string) string {
	if strings.TrimSpace(title) != "" {
		return title
	}
	return url
}

// assetsPanel 是页面图片列表：缩略图占位、用途、来源（AI 生成 / 原有）、失败原因与单张重做。
// 原生界面没有本地图片读取设施，缩略图位置先画占位图标；图片本身在页面里显示。
func (s *Screen) assetsPanel() {
	l := s.Look
	t := l.T
	rows := s.view.AssetRows(s.sub.ReadOnly)
	if len(rows) == 0 {
		ui.Key("none")
		s.bodyText(locales.ThemedReadingNoAssets(), t.MutedForeground)
		return
	}
	for i, row := range rows {
		ui.Key("asset" + strconv.Itoa(i))
		s.card(func() {
			ui.Key("row")
			ui.Row().FillWidth().Gap(l.Space(3)).Children(func() {
				ui.Key("thumb")
				ui.Row().Size(l.Rem(4), l.Rem(4)).Shrink(0).Items(ui.Center).Justify(ui.Center).
					Draw(func(d *ui.DrawContext) {
						l.PaintSurface(d, kit.Surface{Bg: t.Muted, Radius: l.Rem(0.5)})
					}).Children(func() {
					ui.Key("icon")
					l.Icon(icons.Image, l.Rem(1.25), t.MutedForeground)
				})
				ui.Key("info")
				ui.Column().Grow(1).Shrink(1).MinWidth(0).Gap(l.Space(1)).Children(func() {
					if row.Caption != "" {
						ui.Key("caption")
						s.bodyText(row.Caption, t.Foreground)
					}
					ui.Key("kind")
					s.smallText(row.Kind)
					if row.Asset.Error != "" {
						ui.Key("error")
						s.alertLine(row.Asset.Error)
					}
					if row.Redo {
						id := row.Asset.ID
						spec := kit.ButtonSpec{Label: row.RedoLabel, Icon: icons.RotateCcw, IconSize: l.Rem(0.75), Disabled: row.RedoDisabled}
						ui.Key("redo")
						if l.Button(spec, s.compactButton()).Clicked() {
							s.spawn(func() { s.Reading.RegenerateAsset(id) })
						}
					}
				})
			})
		})
	}
}

// notesPanel 是版本说明：原文已更新的说明与生成时留下的提示。
func (s *Screen) notesPanel() {
	t := s.Look.T
	n := s.view.Notes()
	if n.StaleDetail != "" {
		ui.Key("stale")
		s.bodyText(n.StaleDetail, t.Foreground)
	}
	for i, w := range n.Warnings {
		ui.Key("warn" + strconv.Itoa(i))
		s.bodyText(w, t.MutedForeground)
	}
}
