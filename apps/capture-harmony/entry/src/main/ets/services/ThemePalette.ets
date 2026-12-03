// 主题色与深浅模式独立；资源由系统随颜色模式解析，避免缓存过期的深色/浅色值。
// lightHex / darkHex 同步供 ArkWeb 阅读器 CSS 令牌使用，使正文高亮与原生主题色一致。
export class ThemePalette {
  id: string;
  label: string;
  accent: Resource;
  soft: Resource;
  onAccent: Resource;
  lightHex: string;
  darkHex: string;
  constructor(
    id: string,
    label: string,
    accent: Resource,
    soft: Resource,
    onAccent: Resource,
    lightHex: string = '#245FCC',
    darkHex: string = '#A8C7FF'
  ) {
    this.id = id;
    this.label = label;
    this.accent = accent;
    this.soft = soft;
    this.onAccent = onAccent;
    this.lightHex = lightHex;
    this.darkHex = darkHex;
  }
}

export const THEME_COLOR_IDS: string[] = ['blue', 'purple', 'rose', 'amber', 'slate'];

export function themePalette(id: string): ThemePalette {
  switch (id) {
    case 'purple': return new ThemePalette(id, '柔和紫', $r('app.color.purple_accent'), $r('app.color.purple_soft'), $r('app.color.purple_on_accent'), '#7043B5', '#D0B5FA');
    case 'rose': return new ThemePalette(id, '玫瑰', $r('app.color.rose_accent'), $r('app.color.rose_soft'), $r('app.color.rose_on_accent'), '#AE3C62', '#F3AFC7');
    case 'amber': return new ThemePalette(id, '琥珀', $r('app.color.amber_accent'), $r('app.color.amber_soft'), $r('app.color.amber_on_accent'), '#925600', '#F0BF73');
    case 'slate': return new ThemePalette(id, '中性灰', $r('app.color.slate_accent'), $r('app.color.slate_soft'), $r('app.color.slate_on_accent'), '#526174', '#BAC7D8');
    default: return new ThemePalette('blue', '清爽蓝', $r('app.color.accent'), $r('app.color.accent_soft'), $r('app.color.on_accent'), '#245FCC', '#A8C7FF');
  }
}
