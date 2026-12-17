package settings

import (
	"errors"
	"time"

	"github.com/vivaui/viva/ui"

	"guizhi-mygo-shell/native/services"
	"guizhi-mygo-shell/viva/icons"
	"guizhi-mygo-shell/viva/kit"
	"guizhi-mygo-shell/viva/locales"
	"guizhi-mygo-shell/viva/tokens"
)

// 配置迁移的两个对话框（渲染层 ConfigExportDialog、ConfigImportDialog）：页眉由 Modal 画，内容区自己排——
// 可滚动的正文（px-6 py-4，space-y-4）加固定在底部的页脚（border-t，px-6 py-3，按钮右对齐）。

// asWrongPassword 判断错误链里有没有「密码不对」。
func asWrongPassword(err error, target **services.ConfigWrongPasswordError) bool {
	return errors.As(err, target)
}

// succeedWithDetail 弹一条带详情的成功提示（详情为空时就是普通成功提示）；没有提示通道时什么也不做。
func succeedWithDetail(g kit.Guard, message, detail string) {
	if g.Notify == nil {
		return
	}
	if detail == "" {
		g.Notify.Success(message)
		return
	}
	g.Notify.Success(message, kit.WithDetail(detail))
}

// dialogBody 排对话框内容区：正文在可滚动区里，页脚固定在底部。
// 滚动容器自己不报内容高度，要设上限：面板最高 85vh，扣掉页眉与页脚（约 10rem）剩下的给正文，内容矮时就是内容的高度。
func dialogBody(l *kit.Look, body, footer func()) {
	maxBody := max(ui.PageBounds().Height*0.85-l.Rem(10), l.Rem(8))
	ui.Column().FillWidth().Grow(1).Shrink(1).MinHeight(0).Children(func() {
		ui.Key("body")
		l.ScrollArea([4]float32{l.Space(4), l.Space(6), l.Space(4), l.Space(6)}, func() {
			ui.Key("stack")
			ui.Column().FillWidth().Gap(l.Space(4)).Children(body)
		}).FillWidth().Grow(1).Shrink(1).MinHeight(0).MaxHeight(maxBody)
		ui.Key("footer")
		ui.Row().FillWidth().Shrink(0).Items(ui.Center).Justify(ui.End).Gap(l.Space(2)).
			PadSides(l.Space(3)+1, l.Space(6), l.Space(3), l.Space(6)).
			Draw(func(d *ui.DrawContext) { l.PaintEdge(d, kit.EdgeTop, 1, l.T.Border) }).
			Children(footer)
	})
}

// boxed 声明一个圆角边框框：rounded-lg border border-border/60，内边距由调用方给。
func boxed(l *kit.Look, bg, border tokens.Color, pad [4]float32) ui.Box {
	// 1px 边框占位：盒模型里 border 在 padding 之外，内容离外框是 padding + 1。
	return ui.Column().FillWidth().PadSides(pad[0]+1, pad[1]+1, pad[2]+1, pad[3]+1).
		Draw(func(d *ui.DrawContext) {
			l.PaintSurface(d, kit.Surface{Bg: bg, Border: border, BorderW: 1, Radius: l.Rem(0.75)})
		})
}

// toggleRow 是「文字加开关」一行：flex items-center justify-between gap-3 py-1，文字 text-xs muted。
func toggleRow(l *kit.Look, on *bool, label string) {
	ui.Row().FillWidth().Items(ui.Center).Justify(ui.Between).Gap(l.Space(3)).PadSides(l.Space(1), 0, l.Space(1), 0).Children(func() {
		ui.Key("label")
		l.Text(label, kit.TextXS, kit.WeightNormal, l.T.MutedForeground, kit.Wrapped()).Grow(1).Shrink(1)
		ui.Key("switch")
		l.Switch(on, label)
	})
}

// textXSRelaxed 是 text-xs leading-relaxed：12px 字、行高 1.625 倍（19.5px），导出对话框的说明段落用它。
var textXSRelaxed = kit.TextStyle{Size: 0.75, Line: 0.75 * 1.625}

// ── 导出 ──

func (s *ConfigTransferSection) exportDialog() {
	l := s.Look
	e := &s.exp
	closed := l.Modal(&e.modal, kit.ModalSpec{
		Open: e.open, Size: kit.ModalLG, CloseLabel: locales.CommonClose(), RawBody: true,
		Title:        locales.SettingsConfigExportTitle(),
		SubtitleText: locales.SettingsConfigExportSubtitle(),
		Subtitle: func() {
			l.Text(locales.SettingsConfigExportSubtitle(), kit.TextXS, kit.WeightNormal, l.T.MutedForeground, kit.Wrapped())
		},
		Body: func() { dialogBody(l, func() { s.exportFields() }, func() { s.exportFooter() }) },
	})
	if closed && s.busy != xferExport {
		s.closeExport()
	}
}

func (s *ConfigTransferSection) exportFields() {
	l := s.Look
	t := l.T
	e := &s.exp
	pw, conf := e.password.Text(), e.confirm.Text()
	n := jsLen(pw)

	// 包含 API Key
	ui.Key("keys")
	boxed(l, t.Muted.WithAlpha(0.2), t.Border.WithAlpha(0.6), [4]float32{l.Space(3), l.Space(4), l.Space(3), l.Space(4)}).Children(func() {
		ui.Key("keys-row")
		ui.Row().FillWidth().Gap(l.Space(4)).Justify(ui.Between).Children(func() {
			ui.Key("keys-text")
			ui.Column().Grow(1).Shrink(1).MinWidth(0).Children(func() {
				ui.Key("keys-title")
				ui.Row().Items(ui.Center).Gap(l.Space(1.5)).Children(func() {
					ui.Key("icon")
					l.Icon(icons.KeyRound, l.Rem(1), t.Primary)
					ui.Key("label")
					l.Text(locales.SettingsConfigExportIncludeKeys(), kit.TextSM, kit.WeightMedium, t.Foreground)
				})
				ui.Key("desc")
				l.Text(locales.SettingsConfigExportIncludeKeysDesc(), textXSRelaxed, kit.WeightNormal, t.MutedForeground, kit.Wrapped()).MarginTop(l.Space(1))
			})
			ui.Key("switch")
			l.Switch(&e.secrets, locales.SettingsConfigExportIncludeKeys())
		})
	})

	if e.secrets {
		ui.Key("secrets")
		ui.Column().FillWidth().Gap(l.Space(3)).Children(func() {
			ui.Key("hint")
			l.Text(locales.SettingsConfigExportPasswordHint(), textXSRelaxed, kit.WeightNormal, t.MutedForeground, kit.Wrapped())
			ui.Key("password")
			l.SettingsPasswordInput(&e.password, &e.showPassword, kit.SettingsInputSpec{
				Name: locales.SettingsConfigExportPassword(), Placeholder: locales.SettingsConfigExportPasswordPlaceholder(minExportPassword),
			}, locales.CommonShowPassword(), locales.CommonHidePassword())
			ui.Key("confirm")
			l.SettingsPasswordInput(&e.confirm, &e.showConf, kit.SettingsInputSpec{
				Name: locales.SettingsConfigExportPasswordConfirm(), Placeholder: locales.SettingsConfigExportPasswordConfirm(),
			}, locales.CommonShowPassword(), locales.CommonHidePassword())
			if n > 0 && n < minExportPassword {
				ui.Key("short")
				l.Text(locales.SettingsConfigExportPasswordTooShort(minExportPassword), kit.TextXS, kit.WeightNormal, t.Destructive, kit.Wrapped())
			}
			if conf != "" && pw != conf {
				ui.Key("mismatch")
				l.Text(locales.SettingsConfigExportPasswordMismatch(), kit.TextXS, kit.WeightNormal, t.Destructive, kit.Wrapped())
			}
		})
	}

	// 选择要同步的偏好
	ui.Key("optional")
	boxed(l, tokens.Color{}, t.Border.WithAlpha(0.6), [4]float32{l.Space(3), l.Space(4), l.Space(3), l.Space(4)}).Children(func() {
		ui.Key("optional-col")
		ui.Column().FillWidth().Gap(l.Space(2)).Children(func() {
			ui.Key("title")
			l.Text(locales.SettingsConfigExportOptional(), kit.TextSM, kit.WeightMedium, t.Foreground)
			ui.Key("layout")
			toggleRow(l, &e.layout, locales.SettingsConfigExportLayout())
			ui.Key("shortcuts")
			toggleRow(l, &e.shortcuts, locales.SettingsConfigExportShortcuts())
			ui.Key("mcp")
			toggleRow(l, &e.mcp, locales.SettingsConfigExportMcpScope())
		})
	})
	ui.Key("scope")
	l.Text(locales.SettingsConfigExportScopeNote(), textXSRelaxed, kit.WeightNormal, t.MutedForeground, kit.Wrapped())
}

func (s *ConfigTransferSection) exportFooter() {
	l := s.Look
	e := &s.exp
	n := jsLen(e.password.Text())
	canExport := !e.secrets || (n >= minExportPassword && e.password.Text() == e.confirm.Text())
	cancel := kit.ButtonSpec{Label: locales.CommonCancel()}
	ui.Key("cancel")
	if btn(l, cancel, dialogGhostBtn(l, shape(l, 2.25, 3, 1.5, kit.TextSM, kit.WeightNormal)), false) && s.busy != xferExport {
		s.closeExport()
	}
	ok := kit.ButtonSpec{Label: locales.SettingsConfigExportConfirm(), Disabled: !canExport || s.busy != xferIdle}
	st := primaryBtn(l, shape(l, 2.25, 3, 1.5, kit.TextSM, kit.WeightMedium))
	st.DisabledOpacity = 0.6
	st.Surface = l.T.UiPanelStrongBg // 禁用时整层淡出：文字按它背后的面板色算（对话框面板）
	ui.Key("confirm")
	if btn(l, ok, st, s.busy == xferExport) {
		s.exportConfig()
	}
}

// ── 导入 ──

func (s *ConfigTransferSection) importDialog() {
	l := s.Look
	i := &s.imp
	spec := kit.ModalSpec{
		Open: i.pending != nil, Size: kit.ModalLG, CloseLabel: locales.CommonClose(), RawBody: true,
		Title: locales.SettingsConfigImportTitle(),
	}
	if i.pending != nil {
		p := i.pending.preview
		sub := locales.SettingsConfigImportSubtitle(formatExportedAt(p.ExportedAt, s.Locale), versionText(p.AppVersion))
		spec.SubtitleText = sub
		spec.Subtitle = func() { l.Text(sub, kit.TextXS, kit.WeightNormal, l.T.MutedForeground, kit.Wrapped()) }
	}
	spec.Body = func() { dialogBody(l, func() { s.importFields() }, func() { s.importFooter() }) }
	if l.Modal(&i.modal, spec) && s.busy != xferApply {
		s.cancelImport()
	}
}

// formatExportedAt 是文件里的导出时间；缺失或解析不了时是「未知时间」。
func formatExportedAt(value string, locale kit.DateLocale) string {
	if at, err := time.Parse(time.RFC3339, value); err == nil {
		return formatDateTime(at.UnixMilli(), false, locale)
	}
	return locales.SettingsConfigImportUnknownTime()
}

func versionText(v string) string {
	if v == "" {
		return "—"
	}
	return v
}

// describeMCPScope 是 MCP 范围三态：「文件未包含」必须单独说——它与「全部可见」的结果天差地别（一个不动本机设置、一个把范围放开）。
func describeMCPScope(scope *services.ConfigMCPScope) string {
	switch {
	case scope == nil:
		return locales.SettingsConfigImportRowMcpAbsent()
	case scope.Mode == "all":
		return locales.SettingsConfigImportRowMcpAll()
	}
	base := locales.SettingsConfigImportRowMcpSelected(scope.CollectionCount)
	if scope.AllowUncategorized {
		return locales.SettingsConfigImportRowMcpWithUncategorized(base)
	}
	return base
}

func (s *ConfigTransferSection) importFields() {
	l := s.Look
	t := l.T
	i := &s.imp
	p := i.pending.preview

	keys := locales.SettingsConfigImportRowKeysAbsent()
	if p.Encrypted {
		keys = locales.SettingsConfigImportRowKeysEncrypted()
	}
	rows := [][2]string{
		{locales.SettingsConfigImportRowEndpoints(), locales.SettingsConfigImportRowEndpointsValue(p.ProviderCount, p.ModelCount)},
		{locales.SettingsConfigImportRowRoutes(), locales.SettingsConfigImportRowCount(p.RouteCount)},
		{locales.SettingsConfigImportRowShortcuts(), locales.SettingsConfigImportRowCount(p.ShortcutCount)},
		{locales.SettingsConfigImportRowMcp(), describeMCPScope(p.MCPScope)},
		{locales.SettingsConfigImportRowKeys(), keys},
	}

	// 文件内容摘要
	ui.Key("summary")
	boxed(l, tokens.Color{}, t.Border.WithAlpha(0.6), [4]float32{}).Children(func() {
		for n, row := range rows {
			last := n == len(rows)-1
			bottom := l.Space(2.5)
			if !last {
				bottom++
			}
			ui.Key("row-" + row[0])
			ui.Row().FillWidth().Items(ui.Center).Justify(ui.Between).Gap(l.Space(3)).
				PadSides(l.Space(2.5), l.Space(4), bottom, l.Space(4)).
				DrawOver(func(d *ui.DrawContext) {
					if !last {
						l.PaintEdge(d, kit.EdgeBottom, 1, t.Border.WithAlpha(0.5))
					}
				}).
				Children(func() {
					ui.Key("label")
					l.Text(row[0], kit.TextSM, kit.WeightNormal, t.MutedForeground)
					ui.Key("value")
					l.Text(row[1], kit.TextSM, kit.WeightMedium, t.Foreground, kit.Wrapped())
				})
		}
	})

	// 加密密码
	if p.Encrypted {
		ui.Key("password")
		ui.Column().FillWidth().Gap(l.Space(2)).Children(func() {
			ui.Key("password-title")
			ui.Row().Items(ui.Center).Gap(l.Space(1.5)).Children(func() {
				ui.Key("icon")
				l.Icon(icons.Lock, l.Rem(1), t.Primary)
				ui.Key("label")
				l.Text(locales.SettingsConfigImportPassword(), kit.TextSM, kit.WeightMedium, t.Foreground)
			})
			ui.Key("input")
			l.SettingsPasswordInput(&i.password, &i.showPassword, kit.SettingsInputSpec{
				Name: locales.SettingsConfigImportPassword(), Placeholder: locales.SettingsConfigImportPasswordPlaceholder(),
			}, locales.CommonShowPassword(), locales.CommonHidePassword())
			if i.passwordError != "" {
				ui.Key("error")
				l.Text(i.passwordError, kit.TextXS, kit.WeightNormal, t.Destructive, kit.Wrapped())
			}
		})
	}

	// 选择要应用的内容
	ui.Key("selection")
	boxed(l, tokens.Color{}, t.Border.WithAlpha(0.6), [4]float32{l.Space(3), l.Space(4), l.Space(3), l.Space(4)}).Children(func() {
		ui.Key("selection-col")
		ui.Column().FillWidth().Gap(l.Space(1)).Children(func() {
			ui.Key("title")
			l.Text(locales.SettingsConfigImportSelection(), kit.TextSM, kit.WeightMedium, t.Foreground).MarginTop(0)
			ui.Key("settings")
			toggleRow(l, &i.sel.Settings, locales.SettingsConfigImportSelectionSettings())
			ui.Key("layout")
			toggleRow(l, &i.sel.UILayout, locales.SettingsConfigImportSelectionLayout())
			ui.Key("shortcuts")
			toggleRow(l, &i.sel.Shortcuts, locales.SettingsConfigImportSelectionShortcuts())
			ui.Key("mcp")
			toggleRow(l, &i.sel.MCPScope, locales.SettingsConfigImportSelectionMcp())
		})
	})

	// 覆盖警告
	ui.Key("warning")
	boxed(l, t.Destructive.WithAlpha(0.05), t.Destructive.WithAlpha(0.4), [4]float32{l.Space(3), l.Space(4), l.Space(3), l.Space(4)}).Children(func() {
		ui.Key("warning-row")
		ui.Row().FillWidth().Gap(l.Space(2)).Children(func() {
			ui.Key("icon")
			l.Icon(icons.TriangleAlert, l.Rem(1), t.Destructive).Shrink(0).MarginTop(l.Space(0.5))
			ui.Key("text")
			l.Text(locales.SettingsConfigImportWarning(), kit.TextXS, kit.WeightNormal, t.MutedForeground, kit.Wrapped()).Grow(1).Shrink(1)
		})
	})
}

func (s *ConfigTransferSection) importFooter() {
	l := s.Look
	i := &s.imp
	cancel := kit.ButtonSpec{Label: locales.CommonCancel()}
	ui.Key("cancel")
	if btn(l, cancel, dialogGhostBtn(l, shape(l, 2.25, 3, 1.5, kit.TextSM, kit.WeightNormal)), false) && s.busy != xferApply {
		s.cancelImport()
		return
	}
	canConfirm := s.busy == xferIdle && (!i.pending.preview.Encrypted || i.password.Text() != "")
	ok := kit.ButtonSpec{Label: locales.SettingsConfigImportConfirm(), Disabled: !canConfirm}
	st := destructiveBtn(l, shape(l, 2.25, 3, 1.5, kit.TextSM, kit.WeightMedium))
	st.DisabledOpacity = 0.6
	st.Surface = l.T.UiPanelStrongBg
	ui.Key("confirm")
	if btn(l, ok, st, s.busy == xferApply) {
		s.applyImport()
	}
}
