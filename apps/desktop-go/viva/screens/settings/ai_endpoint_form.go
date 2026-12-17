package settings

import (
	"strings"

	"github.com/vivaui/viva/ui"

	"guizhi-mygo-shell/native/services"
	"guizhi-mygo-shell/viva/kit"
	"guizhi-mygo-shell/viva/locales"
	"guizhi-mygo-shell/viva/tokens"
)

// endpointForm 是「添加供应商 / 编辑端点」弹窗的草稿（EndpointDraft）。
// 文本框的内容放在 ui.Field 里；只在保存时才写回配置，取消丢弃。
type endpointForm struct {
	adding             bool
	group              services.AIEndpointGroup // 编辑时是原分组；添加时为零值
	name, key, url     ui.Field
	provider, protocol string
	enabled            bool
	showKey            bool
	urlFocused         bool // 上一帧地址框是否有焦点：失焦的那一帧把地址规范化（onBlur）
	provSel, protoSel  kit.SelectState
}

// providerOptionLabel 是供应商预设在下拉里的显示名。
func providerOptionLabel(p services.AIProviderPreset) string { return providerLabel(p.ID) }

// openAddEndpoint 打开「添加供应商」：默认 OpenAI，名称、协议、地址取预设。
func (a *AI) openAddEndpoint() {
	preset, _ := services.AIProviderPresetByID("openai")
	f := &endpointForm{adding: true, provider: preset.ID, protocol: preset.RecommendedProtocol, enabled: true}
	f.name.SetText(providerOptionLabel(preset))
	f.url.SetText(preset.DefaultURL)
	a.endpoint = f
}

// openEditEndpoint 打开「编辑端点」，草稿取自分组当前值。
func (a *AI) openEditEndpoint(g services.AIEndpointGroup) {
	f := &endpointForm{group: g, provider: g.Provider, protocol: g.APIProtocol, enabled: g.Enabled}
	name := g.Name
	if name == "" {
		name = g.DisplayName(providerLabel)
	}
	f.name.SetText(name)
	f.key.SetText(g.EffectiveAPIKey())
	f.url.SetText(g.APIURL)
	a.endpoint = f
}

// saveEndpoint 保存草稿：名称缺省取供应商类型名；地址规范化；凭据变了，验证时间清空。
func (a *AI) saveEndpoint() {
	f := a.endpoint
	if f == nil {
		return
	}
	name := trimmed(f.name.Text())
	if name == "" {
		name = providerLabel(f.provider)
	}
	patch := endpointPatch{
		name: name, provider: trimmed(f.provider), protocol: f.protocol,
		apiKey: trimmed(f.key.Text()), apiURL: services.NormalizeAPIURL(f.url.Text()), enabled: &f.enabled,
	}
	a.endpoint = nil
	if f.adding {
		next, _ := a.cfg.AddProvider(services.AIProvider{
			Name: patch.name, Provider: patch.provider, APIProtocol: patch.protocol,
			APIKey: patch.apiKey, APIURL: patch.apiURL, Enabled: f.enabled,
		})
		a.commit(next, locales.SettingsAiWorkbenchProviderAdded())
		return
	}
	delete(a.statuses, f.group.Key)
	a.commit(applyEndpoint(a.cfg, f.group, patch), locales.SettingsAiWorkbenchEndpointUpdated())
}

// changeProvider 切换供应商类型：添加时名称若还是上一个类型名（或为空）就跟着换；协议与地址取新预设。
func (f *endpointForm) changeProvider(id string) {
	next, _ := services.AIProviderPresetByID(id)
	if f.adding {
		prev := f.provider
		if p, ok := services.AIProviderPresetByID(f.provider); ok {
			prev = providerOptionLabel(p)
		}
		if cur := trimmed(f.name.Text()); cur == "" || cur == prev {
			name := id
			if next.ID != "" {
				name = providerOptionLabel(next)
			}
			f.name.SetText(name)
		}
	}
	f.provider = id
	if next.RecommendedProtocol != "" {
		f.protocol = next.RecommendedProtocol
	}
	if next.DefaultURL != "" {
		f.url.SetText(next.DefaultURL)
	}
}

// endpointModal 声明「添加供应商 / 编辑端点」弹窗；每帧都要经过（关闭帧负责复位）。
func (a *AI) endpointModal() {
	l := a.Look
	f := a.endpoint
	spec := kit.ModalSpec{Open: f != nil, Size: kit.ModalLG, CloseLabel: locales.CommonClose()}
	if f != nil {
		spec.Title, spec.SubtitleText = locales.SettingsAiWorkbenchEditEndpoint(), locales.SettingsAiWorkbenchEditEndpointSubtitle()
		if f.adding {
			spec.Title, spec.SubtitleText = locales.SettingsAiWorkbenchAddProvider(), locales.SettingsAiWorkbenchAddProviderSubtitle()
		}
		sub := spec.SubtitleText
		spec.Subtitle = func() {
			l.Text(sub, kit.TextXS, kit.WeightNormal, l.T.MutedForeground, kit.Wrapped())
		}
		spec.Body = func() { a.endpointBody(f) }
	}
	if l.Modal(&a.epModal, spec) {
		a.endpoint = nil
	}
}

func (a *AI) endpointBody(f *endpointForm) {
	l := a.Look
	t := l.T
	preset, hasPreset := services.AIProviderPresetByID(f.provider)
	typeLabel := f.provider
	if hasPreset {
		typeLabel = providerOptionLabel(preset)
	}
	ui.Column().FillWidth().Gap(l.Space(4)).Children(func() {
		// 名称
		ui.Key("name")
		ui.Column().FillWidth().Children(func() {
			ui.Key("label")
			fieldLabel(l, locales.SettingsAiWorkbenchProviderDisplayName())
			ui.Key("field")
			modalField(l, &f.name, locales.SettingsAiWorkbenchProviderDisplayName(), locales.SettingsAiWorkbenchProviderDisplayNamePlaceholder())
		})
		// 供应商类型
		ui.Key("type")
		ui.Column().FillWidth().Children(func() {
			ui.Key("label")
			fieldLabel(l, locales.SettingsAiWorkbenchProviderType())
			options := make([]kit.SelectOption, 0, len(services.AIProviderPresets()))
			for _, p := range services.AIProviderPresets() {
				// 面板里每一行都是「图标 + 名字」（EndpointFormModal 的 providerOptions：getCategoryIcon(item.iconCategory, 18)，aria-hidden）。
				category := p.IconCategory
				options = append(options, kit.SelectOption{
					Value: p.ID, Label: providerOptionLabel(p),
					Leading: func() { l.ProviderBrandIcon(category, 18) },
				})
			}
			spec := kit.SelectSpec{Label: locales.SettingsAiWorkbenchProviderType(), Value: f.provider, Options: options, Width: -1}
			if hasPreset {
				// 触发按钮里是当前值的「图标 + 名字」：同一枚 18px 品牌图标（aria-hidden，不进可访问树，台账 B-075）。
				// 当前值不是预设时渲染层的触发钮没有选中项、也就没有图标，这里同样不画。
				category := preset.IconCategory
				spec.Leading = func() { l.ProviderBrandIcon(category, 18) }
			}
			ui.Key("select")
			if picked, changed := l.Select(&f.provSel, spec); changed {
				f.changeProvider(picked)
			}
			ui.Key("hint")
			l.TextPx(locales.SettingsAiWorkbenchProviderTypeHint(typeLabel), 11, 16.5, kit.WeightNormal, t.MutedForeground, kit.Wrapped()).MarginTop(l.Space(1))
		})
		// 协议（仅预设允许自定义协议时）
		if hasPreset && preset.AllowsCustomProtocol {
			ui.Key("protocol")
			ui.Column().FillWidth().Children(func() {
				ui.Key("label")
				fieldLabel(l, locales.SettingsProtocol())
				ui.Key("select")
				if picked, changed := l.Select(&f.protoSel, kit.SelectSpec{
					Label: locales.SettingsProtocol(), Value: f.protocol, Width: -1,
					Options: []kit.SelectOption{
						{Value: services.AIProtocolOpenAI, Label: locales.SettingsProtocolOpenAICompatible()},
						{Value: services.AIProtocolGemini, Label: locales.SettingsProtocolGeminiCompatible()},
						{Value: services.AIProtocolAnthropic, Label: locales.SettingsProtocolAnthropicCompatible()},
					},
				}); changed {
					f.protocol = picked
				}
			})
		}
		// API Key：口令框，默认圆点
		ui.Key("key")
		ui.Column().FillWidth().Children(func() {
			ui.Key("label")
			fieldLabel(l, locales.SettingsApiKey())
			ui.Key("field")
			l.SettingsPasswordInput(&f.key, &f.showKey, kit.SettingsInputSpec{
				Name: locales.SettingsApiKey(), Placeholder: locales.SettingsApiKeyPlaceholder(),
			}, locales.CommonShowPassword(), locales.CommonHidePassword())
		})
		// API 地址与说明卡
		ui.Key("url")
		ui.Column().FillWidth().Children(func() {
			ui.Key("label")
			fieldLabel(l, locales.SettingsApiUrl())
			ui.Key("field")
			box := modalField(l, &f.url, locales.SettingsApiUrl(), "")
			focused := box.State().Focused
			if f.urlFocused && !focused {
				// 失焦：把用户粘贴的完整端点规范化成基础地址（onBlur）。
				if norm := services.NormalizeAPIURL(f.url.Text()); norm != f.url.Text() {
					f.url.SetText(norm)
				}
			}
			f.urlFocused = focused
			ui.Key("guide")
			a.urlGuide(f, preset)
		})
		// 启用开关
		ui.Key("enabled")
		a.enabledRow(f)
		// 页脚
		ui.Key("footer")
		ui.Row().FillWidth().Justify(ui.End).Gap(l.Space(2)).PadSides(l.Space(4)+1, 0, 0, 0).
			Draw(func(d *ui.DrawContext) { l.PaintEdge(d, kit.EdgeTop, 1, t.Border) }).Children(func() {
			b := shape(l, 2.25, 4, 2, kit.TextSM, kit.WeightNormal)
			cancel := outlineBtn(l, b, t.Muted)
			ui.Key("cancel")
			if btn(l, kit.ButtonSpec{Label: locales.CommonCancel()}, cancel, false) {
				a.endpoint = nil
			}
			save := primaryBtn(l, shape(l, 2.25, 4, 2, kit.TextSM, kit.WeightMedium))
			ui.Key("save")
			if btn(l, kit.ButtonSpec{Label: locales.SettingsSaveChanges()}, save, false) {
				a.saveEndpoint()
			}
		})
	})
}

// enabledRow 是「供应商状态」行：`rounded-lg border border-border/70 bg-muted/20 px-3 py-2.5`，右侧开关。
func (a *AI) enabledRow(f *endpointForm) {
	l := a.Look
	t := l.T
	state := locales.SettingsAiWorkbenchEnabled()
	if !f.enabled {
		state = locales.SettingsAiWorkbenchDisabled()
	}
	ui.Row().FillWidth().Items(ui.Center).Justify(ui.Between).Gap(l.Space(3)).
		PadSides(l.Space(2.5)+1, l.Space(3)+1, l.Space(2.5)+1, l.Space(3)+1).
		Draw(func(d *ui.DrawContext) {
			l.PaintSurface(d, kit.Surface{Bg: t.Muted.WithAlpha(0.2), Border: t.Border.WithAlpha(0.7), BorderW: 1, Radius: l.Rem(0.75)})
		}).Children(func() {
		ui.Key("text")
		ui.Column().Shrink(1).MinWidth(0).Children(func() {
			ui.Key("title")
			l.Text(locales.SettingsAiWorkbenchProviderStatus(), kit.TextSM, kit.WeightMedium, t.Foreground)
			ui.Key("state")
			l.Text(state, kit.TextXS, kit.WeightNormal, t.MutedForeground)
		})
		ui.Key("switch")
		l.Switch(&f.enabled, locales.SettingsAiWorkbenchProviderStatus())
	})
}

// urlGuide 是地址框下面的说明卡：示例、识别到的基础地址与实际请求地址、完整端点提示。
func (a *AI) urlGuide(f *endpointForm, preset services.AIProviderPreset) {
	l := a.Look
	t := l.T
	raw := f.url.Text()
	trim := trimmed(raw)
	base := services.BaseURL(raw)
	request := services.APIEndpointPreview(raw, f.protocol)
	var examples []string
	switch f.protocol {
	case services.AIProtocolGemini:
		examples = []string{"https://generativelanguage.googleapis.com", "https://generativelanguage.googleapis.com/v1beta"}
	case services.AIProtocolAnthropic:
		examples = []string{"https://api.anthropic.com", "https://api.anthropic.com/v1"}
	default:
		first := preset.DefaultURL
		if first == "" {
			first = "https://api.openai.com"
		}
		examples = []string{first, "https://api.example.com/v1"}
	}
	fullEndpoint := trim != "" && !strings.HasSuffix(trim, "#") && base != "" && base != strings.TrimSuffix(trim, "/")
	amber := tokens.Tailwind("amber-600")
	if l.Dark {
		amber = tokens.Tailwind("amber-400")
	}

	ui.Column().FillWidth().Gap(l.Space(2)).MarginTop(l.Space(2)).PadSides(l.Space(3)+1, l.Space(3)+1, l.Space(3)+1, l.Space(3)+1).
		Draw(func(d *ui.DrawContext) {
			l.PaintSurface(d, kit.Surface{Bg: t.Muted.WithAlpha(0.2), Border: t.Border.WithAlpha(0.6), BorderW: 1, Radius: l.Rem(0.75)})
		}).Children(func() {
		// 折行按 Chromium 的断行机会（斜杠之后不断：「/images/generations」整词落到下一行），Viva 自带的折行会在斜杠后断开。
		ui.Key("guide")
		l.TextNoKern(locales.SettingsAiWorkbenchApiUrlGuide(), l.Rem(kit.TextXS.Size), l.Rem(kit.TextXS.Line), kit.WeightNormal, t.MutedForeground, kit.NoKernOptions{})
		ui.Key("examples")
		a.guideLine(locales.SettingsAiWorkbenchApiUrlExamplesLabel(), strings.Join(examples, " · "), t.MutedForeground, true)
		if base != "" {
			ui.Key("base")
			a.guideLine(locales.SettingsAiWorkbenchApiUrlBaseLabel(), base, t.Primary, false)
		}
		if request != "" {
			ui.Key("request")
			a.guideLine(locales.SettingsAiWorkbenchApiUrlRequestLabel(), request, t.Primary, false)
		}
		if strings.HasSuffix(trim, "#") {
			ui.Key("hash")
			ui.Row().PadSides(l.Space(1), l.Space(2), l.Space(1), l.Space(2)).
				Draw(func(d *ui.DrawContext) {
					l.PaintSurface(d, kit.Surface{Bg: amber.WithAlpha(0.1), Border: amber.WithAlpha(0.2), BorderW: 1, Radius: mdRadius(l)})
				}).Children(func() {
				ui.Key("text")
				l.TextPx(locales.SettingsAutoFillDisabled(), 11, 16.5, kit.WeightNormal, amber, kit.Wrapped())
			})
		}
		if fullEndpoint || services.NormalizeAPIURL(raw) != trim {
			ui.Key("full")
			l.TextPx(locales.SettingsAiWorkbenchApiUrlDetectedFullEndpoint(), 11, 16.5, kit.WeightNormal, amber, kit.Wrapped())
		}
	})
}

// guideLine 是说明卡里的一行：加粗的标签加等宽的值。inline 为真时同行（示例），否则值在标签下面（flex-col）。
func (a *AI) guideLine(label, value string, valueInk tokens.Color, inline bool) {
	l := a.Look
	t := l.T
	// 容器按 inline 二选一：先建 Column 再改成 Row 会留下一个空的 Column 子项，被外层的 Gap 多算一次（示例行与上一段之间曾是 16px、渲染层是 8px）。
	var box ui.Box
	if inline {
		// 同一行里夹着等宽（Consolas）文字，行盒比单纯的行高多 1px（React 参照在三个字号档都量到 +1）。
		box = ui.Row().FillWidth().Gap(l.Space(1)).MinHeight(l.Rem(kit.TextXS.Line) + 1)
	} else {
		box = ui.Column().FillWidth().Gap(l.Space(1))
	}
	box.Children(func() {
		// 标签与冒号是 JSX 里相邻的两个文本节点（{t(...)}:），各画各的，文字序列才与渲染层一致。
		ui.Key("head")
		ui.Row().Shrink(0).Children(func() {
			ui.Key("label")
			l.Text(label, kit.TextXS, kit.WeightMedium, t.Foreground).Shrink(0)
			ui.Key("colon")
			l.Text(":", kit.TextXS, kit.WeightMedium, t.Foreground).Shrink(0)
		})
		// 等宽值：基线对齐渲染层的 font-mono；与标签同一行时按基线对齐，比标签的行盒中心低 1px（React 参照读数，中档）。
		extra := float32(0)
		if inline {
			extra = 1
		}
		ui.Key("value")
		l.MonoWrapped(value, l.Rem(0.75), l.Rem(1), valueInk, extra).MinWidth(0).Shrink(1)
	})
}
