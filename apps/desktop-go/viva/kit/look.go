// Package kit 是 Viva 原生界面的统一封装层：外观（令牌 → gfx.Theme）、排版与间距单位、
// 以及按渲染层 Tailwind 写法复刻出来的共享控件（开关、选择触发器、设置卡片……）。
//
// 界面代码（viva/screens/*）只通过这里取颜色、尺寸与控件，不直接散落 Viva 的易变细节；
// 文本输入类控件是 V-a 的风险面，只能出现在本包（见 viva/inputguard_test.go 的规则）。
//
// Package kit is the shared layer of the Viva UI: appearance, units and the shared controls.
package kit

import (
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"guizhi-mygo-shell/viva/tokens"
)

// Spec 描述一次外观装配的输入，对应设置里的外观项。
type Spec struct {
	Mode            tokens.Mode // 浅色 / 深色 / 跟随系统
	SystemDark      bool        // 系统当前是否深色（仅 ModeSystem 用到）
	Hue, Saturation float64     // 主题色相与饱和度
	FontSize        string      // tokens.FontSizes 里的档位 ID；未知取默认档
	Glass           bool        // 壁纸（玻璃）模式
	// Motion 是动效偏好与系统「减少动态效果」合并后的实际档位（见 ResolveMotion）。
	// 零值是关闭：所有过渡直接到终态，对照渲染与单测因此不受动画时钟影响；真实窗口由外壳解析后填入。
	Motion MotionLevel
}

// DefaultSpec 返回出厂外观：浅色、默认主题色与字号档、标准动效。
func DefaultSpec() Spec {
	p := tokens.FindHuePreset(tokens.DefaultHuePreset)
	return Spec{
		Mode: tokens.ModeLight, Hue: p.Hue, Saturation: p.Saturation, FontSize: tokens.DefaultFontSize,
		Motion: MotionLevelStandard,
	}
}

// Look 是装配好的外观：渲染层语义令牌、由它们派生的 Viva 主题，以及 rem 的像素值。
// 界面函数接收 *Look，这样令牌与控件主题永远出自同一次装配。
type Look struct {
	T      tokens.Tokens
	Theme  gfx.Theme
	Spec   Spec
	Dark   bool
	Glass  bool
	RootPx float32 // 根字号（字号档对应的像素）：Tailwind 的 1rem

	// Viewport 是响应式断点依据的窗口宽度（逻辑像素）；0 表示取页面自身宽度（外壳里两者相同）。
	Viewport float32

	// Scale 是设备像素与逻辑像素之比（窗口缩放 100% 为 1）；0 按 1。文字基线的取整按设备像素算，需要它。
	Scale float32

	// IconSink 非空时，Icon 画出的每枚看得见的图标都把外框（窗口坐标）与所在层级报给它：对照工具用它取 Viva 一侧的图标位置。
	// 被祖先裁剪整个裁掉的图标不报（见 reportIcon）。正常运行为空。
	IconSink func(IconDraw)

	// modalScope 是最近一次打开的 Modal 的焦点作用域（Modal 每帧在声明时写入，关闭时撤销）：
	// Modal 把焦点与指针限制在自己的作用域里，渲染层里高于它的浮层（Toast）借用它才仍能被点到（见 pushModalScope）。
	modalScope gfx.ID

	// tips 是窗口根上的提示层状态（Tooltips 每帧写入）：宿主在悬停或聚焦期间不再有可访问描述（见 HintDescription）。
	tips *TooltipState

	// reach 是各滚动区的 Tab 停靠点登记（B-030，见 reach.go）：控件声明时写入，窗口的 OnKey 经 TabKey 读取。
	reach reachSet

	// HoverRefresh 请求窗口在指针此刻的位置补一次指针移动，让悬停跟上（台账 B-037）：窗口接线时设置，nil 表示不补（对照与单测）。
	// 窗口实现要自己判断指针在不在窗口里：不在就什么也不做。
	HoverRefresh func()
	// KeyHook 是界面的窗口级键盘（知识库列表的方向键、Home、End、空格，台账 B-045）：在 Look 自己的按键处理之后运行，
	// 结果与它合并（MergeKey）。窗口接线时设置；nil 表示没有（对照用自己的接线，单测）。
	KeyHook func(gfx.KeyEvent) gfx.EventResult
	// ShortcutHook 是界面的窗口级快捷键（知识库详情的 Ctrl+S、Ctrl+F、Alt+Z）：带修饰键的可打印字符不走 OnKey、走 OnShortcut，
	// 窗口接线时设置；nil 表示没有。每敲一个字都会来问一遍，钩子要立刻放行不相干的键。
	ShortcutHook func(gfx.KeyEvent) gfx.EventResult
	// WheelHook 是界面的窗口级滚轮（Wiki 关系图谱的滚轮缩放）：Viva 没有「某个控件接走滚轮」的钩子，滚轮只交给滚动区；
	// 画布自己要缩放时，由外壳在 OnScroll 里先问它。事件的坐标是窗口坐标，钩子自己判断指针在不在它的矩形里，不在就放行
	// （返回零值）；返回 Handled 表示滚轮被它接走，不再交给滚动区。窗口接线时设置；nil 表示没有。
	WheelHook func(gfx.ScrollEvent) gfx.EventResult

	// advances 是单个字符前进量的缓存（TextNoKern 逐字符求和用，见 textnokern.go）。
	advances noKernCache
	// inside 是各命中区「整个包在自己外框里的后代命中区」的登记（行悬停对后代成立，见 hoverinside.go）。
	inside insideHits
	// markShapes 是命中词底色的圆角矩形（按尺寸与圆角缓存，见 marktext.go 的 markShape）。
	markShapes map[markShapeKey]gfx.Icon
	// redeclare 供绘制回调回读版面尺寸或程序化滚动后请求下一帧重新执行声明（跳过 Viva v0.7.0 悬停/计时器帧复用）。
	redeclare ui.Var[uint64]
}

// IconDraw 是 IconSink 收到的一次图标绘制：外框（窗口坐标），以及它是否画在浮层层级里（对话框、下拉面板、提示）。
// 浮层图标与页面层图标在遮罩场景里的对照口径不同（页面层的在遮罩背后，被模糊或被面板盖住），与文字的 Overlay 标记同理。
type IconDraw struct {
	Rect    gfx.Rect
	Overlay bool
}

// NewLook 把外观输入装配成 Look。
func NewLook(spec Spec) *Look {
	dark := spec.Mode == tokens.ModeDark || (spec.Mode != tokens.ModeLight && spec.SystemDark)
	t := tokens.For(dark, spec.Glass, spec.Hue, spec.Saturation)
	l := &Look{
		T: t, Spec: spec, Dark: dark, Glass: spec.Glass,
		RootPx: float32(tokens.FindFontSize(spec.FontSize).Px),
	}
	l.Theme = themeOf(l)
	return l
}

// Rem 把 rem 数换成像素（Tailwind 的长度都以根字号为 1rem）。
func (l *Look) Rem(n float32) float32 { return n * l.RootPx }

// Space 是 Tailwind 间距刻度：Space(4) = 1rem（p-4、gap-4），Space(0.5) = 2px（在中档）。
func (l *Look) Space(n float32) float32 { return n * 0.25 * l.RootPx }

// Col 把令牌颜色换成 Viva 的颜色。
func (l *Look) Col(c tokens.Color) gfx.Color { return gfxColor(c) }

// gfxColor 把令牌颜色换成 gfx.Color：通道除以 255，alpha 不预乘（与 gfx.RGBA 一致）。
func gfxColor(c tokens.Color) gfx.Color { return gfx.RGBA(c.R, c.G, c.B, c.A) }

// ShadowStyle 把令牌阴影换成 Viva 的阴影样式与颜色。
func ShadowStyle(s tokens.Shadow) (gfx.ShadowStyle, gfx.Color) {
	return gfx.ShadowStyle{OffsetX: s.X, OffsetY: s.Y, Blur: s.Blur, Spread: s.Spread}, gfxColor(s.Color)
}

// WatchLayout 在声明期间订阅绘制期量尺寸触发的重排信号；稳态不写入，不影响 Viva 的帧复用优化。
func (l *Look) WatchLayout() { _ = l.redeclare.Get() }

// RequestLayout 在绘制回调量到新尺寸或程序化调整滚动后请求下一帧重新声明并重算版面。
func (l *Look) RequestLayout(d *ui.DrawContext) {
	l.redeclare.Update(func(n *uint64) { *n++ })
	d.Canvas.RequestFrame()
}
