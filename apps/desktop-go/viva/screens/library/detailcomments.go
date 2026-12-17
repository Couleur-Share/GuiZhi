package library

import (
	"strconv"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"guizhi-mygo-shell/native/services"
	"guizhi-mygo-shell/viva/icons"
	"guizhi-mygo-shell/viva/kit"
	"guizhi-mygo-shell/viva/locales"
	"guizhi-mygo-shell/viva/tokens"
)

// 来源评论卡片（渲染层 SourceCommentsCard 与它的提供者 SourceCommentsContext）：抖音与小红书条目可以采集来源评论，
// 卡片折叠在工具侧栏的内容处理里；头部「更多」菜单的「采集评论 / 查看来源评论」把它展开并打开侧栏。
// 评论的读取、重新采集与失败原因在 Store（store_tools.go），这里只管画与开合。

// commentsUI 是评论卡片的界面状态：展开与否（提供者的 open）、采集数量档位（limit，0 取默认的 20）与档位下拉。
type commentsUI struct {
	open     bool
	limit    int
	limitSel kit.SelectState
}

// limitValue 是当前的采集数量档位。
func (u *commentsUI) limitValue() int {
	if u.limit == 0 {
		return services.LibraryCommentLimitDefault
	}
	return u.limit
}

// commentsCard 声明评论卡片：w-full overflow-hidden rounded-xl border border-border bg-background/55。
// 不支持来源评论的条目没有它；支持时，展开着、已有评论或读取失败才摆出来（否则整块隐藏，入口只有头部菜单）。
func (s *Screen) commentsCard(v View, item services.LibraryItem) {
	l := s.Look
	t := l.T
	cm := v.Detail.Tools.Comments
	cu := &s.detail.tools.comments
	if v.Detail.Tools.ItemID != item.ID || !cm.Supported {
		return
	}
	if !cu.open && len(cm.Comments) == 0 && cm.LoadError == "" {
		return
	}
	// w-full 在换行的 flex 行里是「基准宽 100%」：卡片独占一行，不与前面的 chip 并排（FillWidth 是占满本行剩余宽度，会挤在 chip 旁边）。
	ui.Column().WidthPercent(100).Pad(1).
		Draw(func(d *ui.DrawContext) {
			l.PaintSurface(d, kit.Surface{Bg: t.Background.WithAlpha(0.55), Border: t.Border, BorderW: 1, Radius: l.Rem(0.75)})
		}).
		Children(func() {
			s.commentsHeader(cm, cu)
			if cm.LoadError != "" {
				ui.Key("load-error")
				if l.LoadErrorState(cm.LoadError) {
					s.Store.Spawn(func() { s.Store.RetryComments(s.Ctx) })
				}
			}
			if cu.open && cm.LoadError == "" {
				s.commentsBody(cm, cu)
			}
		})
}

// commentsHeader 是卡片头：flex min-h-9 items-center gap-2 px-3 py-2，一枚占满的展开钮（箭头、评论图标、标题、条数）。
func (s *Screen) commentsHeader(cm CommentsView, cu *commentsUI) {
	l := s.Look
	t := l.T
	title := locales.LibrarySourceComments()
	name := title
	if n := len(cm.Comments); n > 0 {
		name += " " + strconv.Itoa(n)
	}
	ui.Key("head")
	ui.Row().FillWidth().MinHeight(l.Rem(2.25)).Items(ui.Center).Gap(l.Space(2)).PadSides(l.Space(2), l.Space(3), l.Space(2), l.Space(3)).Children(func() {
		ui.Key("toggle")
		toggle := s.inlineButton(inlineSpec{
			Name: name, Disclosure: true, Open: cu.open, Fg: t.Foreground, Gap: l.Space(2),
		}, func(fg tokens.Color) {
			chevron := icons.ChevronRight
			if cu.open {
				chevron = icons.ChevronDown
			}
			ui.Key("chevron")
			l.Icon(chevron, l.Rem(0.875), fg)
			ui.Key("icon")
			l.Icon(icons.MessageCircle, l.Rem(0.875), t.MutedForeground)
			ui.Key("title")
			l.Text(title, kit.TextXS, kit.WeightMedium, fg)
			if n := len(cm.Comments); n > 0 {
				ui.Key("count")
				l.Text(strconv.Itoa(n), kit.TextXS, kit.WeightMedium, t.MutedForeground)
			}
		}).Grow(1).Shrink(1).MinWidth(0)
		if toggle.Clicked() {
			cu.open = !cu.open
		}
	})
}

// commentsBody 是展开后的内容：max-h-64 overflow-y-auto border-t border-border/60 px-3 py-2。
// 先是工具行（采集数量、刷新），然后是失败原因、加载中、空状态或评论列表。
func (s *Screen) commentsBody(cm CommentsView, cu *commentsUI) {
	l := s.Look
	t := l.T
	busy := cm.Reading || cm.Loading
	ui.Key("body")
	ui.Column().FillWidth().PadSides(1, 0, 0, 0).
		Draw(func(d *ui.DrawContext) { l.PaintEdge(d, kit.EdgeTop, 1, t.Border.WithAlpha(0.6)) }).
		Children(func() {
			ui.Key("scroll")
			l.ScrollAreaView([4]float32{l.Space(2), l.Space(3), l.Space(2), l.Space(3)}, func(kit.ScrollView) {
				ui.Key("content")
				ui.Column().FillWidth().Children(func() {
					s.commentsToolbar(cm, cu)
					if cm.Error != "" {
						ui.Key("error")
						l.Text(cm.Error, kit.TextXS, kit.WeightNormal, t.Destructive, kit.Wrapped()).MarginBottom(l.Space(2))
					}
					if busy {
						ui.Key("loading")
						ui.Row().FillWidth().PadSides(l.Space(2), 0, l.Space(2), 0).Draw(func(d *ui.DrawContext) {
							d.Canvas.ContainerWithOptions(d.Rect, gfx.RoleStatus, "", gfx.HitOptions{Live: gfx.LivePolite})
						}).Children(func() {
							ui.Key("text")
							l.Text(locales.CommonLoading(), kit.TextXS, kit.WeightNormal, t.MutedForeground)
						})
					}
					if len(cm.Comments) == 0 && !busy && cm.Error == "" {
						empty := locales.LibraryNoSourceComments()
						if cm.Attempted {
							empty = locales.LibraryCommentsLoadedEmpty()
						}
						ui.Key("empty")
						ui.Row().FillWidth().PadSides(l.Space(4), 0, l.Space(4), 0).Children(func() {
							ui.Key("text")
							l.Text(empty, kit.TextXS, kit.WeightNormal, t.MutedForeground, kit.Wrapped(), kit.Centered()).Grow(1)
						})
						return
					}
					ui.Key("list")
					ui.Column().FillWidth().Children(func() {
						for i, comment := range cm.Comments {
							ui.Key("comment-" + comment.ID)
							s.commentArticle(comment, i == 0)
						}
					})
				})
			}).FillWidth().MaxHeight(l.Rem(16) - 1)
		})
}

// commentsToolbar 是工具行：mb-2 flex items-center justify-end gap-2。采集数量下拉（w-20，h-7 rounded-md bg-muted px-2 text-xs）与刷新钮
// （inline-flex h-7 items-center gap-1 rounded-md border border-border px-2 text-[11px]，加载中是转圈，读取中、加载中与读取失败时禁用）。
func (s *Screen) commentsToolbar(cm CommentsView, cu *commentsUI) {
	l := s.Look
	t := l.T
	ui.Key("toolbar")
	ui.Row().FillWidth().Items(ui.Center).Justify(ui.End).Gap(l.Space(2)).MarginBottom(l.Space(2)).Children(func() {
		options := make([]kit.SelectOption, len(services.LibraryCommentLimits))
		for i, n := range services.LibraryCommentLimits {
			text := strconv.Itoa(n)
			options[i] = kit.SelectOption{Value: text, Label: text}
		}
		trigger := kit.SelectTriggerStyle{
			Height: l.Rem(1.75), MinWidth: l.Space(20), PadX: l.Space(2), Gap: l.Space(1), Radius: l.Rem(0.75) - 2,
			Bg: t.Muted, BgHover: t.Muted.WithAlpha(0.8), FontPx: l.Rem(0.75), LinePx: l.Rem(1), Transition: kit.DurationDefault,
		}
		ui.Key("limit")
		picked, changed := l.Select(&cu.limitSel, kit.SelectSpec{
			Label: locales.LibraryCommentCaptureLimit(), Value: strconv.Itoa(cu.limitValue()), Options: options,
			MenuMinWidth: 80, Trigger: &trigger,
		})
		if changed {
			if n, err := strconv.Atoi(picked); err == nil {
				cu.limit = n
			}
		}
		label := locales.LibraryCollectSourceComments()
		if len(cm.Comments) > 0 {
			label = locales.LibraryRefreshComments()
		}
		spec := kit.ButtonSpec{Label: label, Disabled: cm.Loading || cm.Reading || cm.LoadError != "", Busy: cm.Loading, BusySize: l.Rem(0.75)}
		if !cm.Loading {
			spec.Icon, spec.IconSize = icons.RefreshCw, l.Rem(0.75)
		}
		ui.Key("refresh")
		refresh := l.Button(spec, kit.ButtonStyle{
			Height: l.Rem(1.75), PadX: l.Space(2), Radius: l.Rem(0.75) - 2, Gap: l.Space(1), FontPx: 11, LinePx: 16.5, Weight: kit.WeightNormal,
			Fg: t.MutedForeground, FgHover: t.Foreground, BgHover: t.Muted.WithAlpha(0.6),
			Border: t.Border, BorderW: 1, Transition: kit.DurationDefault, DisabledOpacity: 0.5, Surface: t.Background,
		})
		if refresh.Clicked() {
			limit := cu.limitValue()
			s.Store.Spawn(func() { s.Store.RefreshComments(s.Ctx, limit) })
		}
	})
}

// commentArticle 是一条评论：py-2.5，第二条起带 border-border/60 的上边线（divide-y）。
// 第一行是作者（font-medium text-foreground/80，没有名字是「未知用户」）、点赞数、发布日期（有才有）；
// 正文 mt-1 whitespace-pre-wrap break-words text-xs leading-relaxed text-foreground/85。
func (s *Screen) commentArticle(comment services.LibrarySourceComment, first bool) {
	l := s.Look
	t := l.T
	top := l.Space(2.5)
	if !first {
		top++ // divide-y 的上边线占在盒内一像素
	}
	ui.Column().FillWidth().PadSides(top, 0, l.Space(2.5), 0).
		Draw(func(d *ui.DrawContext) {
			if !first {
				l.PaintEdge(d, kit.EdgeTop, 1, t.Border.WithAlpha(0.6))
			}
		}).
		Children(func() {
			ui.Key("meta")
			ui.Row().FillWidth().Items(ui.Center).Gap(l.Space(2)).Children(func() {
				author := comment.AuthorName
				if author == "" {
					author = locales.LibraryUnknownAuthor()
				}
				ui.Key("author")
				l.TextPx(author, 11, 16.5, kit.WeightMedium, t.Foreground.WithAlpha(0.8))
				ui.Key("likes")
				l.TextPx(locales.LibraryCommentLikes(comment.LikeCount), 11, 16.5, kit.WeightNormal, t.MutedForeground)
				if comment.PublishedAt != nil && *comment.PublishedAt != 0 {
					ui.Key("time")
					l.TextPx(kit.FormatDate(*comment.PublishedAt, s.loc(), s.Locale), 11, 16.5, kit.WeightNormal, t.MutedForeground)
				}
			})
			// text-xs leading-relaxed：0.75rem、行高 1.625 倍，随字号档缩放（作者、赞数与时间那一行是 text-[11px]，px 字面量不缩放）。
			ui.Key("content")
			l.TextPx(comment.Content, l.Rem(0.75), l.Rem(0.75)*1.625, kit.WeightNormal, t.Foreground.WithAlpha(0.85), kit.Wrapped()).MarginTop(l.Space(1))
		})
}
