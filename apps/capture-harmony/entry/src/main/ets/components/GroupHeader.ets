// 列表分组标题（今天 / 昨天 / 更早）：纯展示轻量构建函数，按引用单对象传参兼容 V1 动态刷新。
export interface GroupHeaderParams {
  label: string;
  count: number;
}

@Builder
export function GroupHeader(params: GroupHeaderParams) {
  Row({ space: 6 }) {
    Text(params.label).fontSize(13).fontWeight(FontWeight.Medium).fontColor($r('app.color.text_secondary'))
    Text(`${params.count}`).fontSize(12).fontColor($r('app.color.text_tertiary'))
  }.width('100%').padding({ left: 16, right: 16, top: 12, bottom: 4 }).backgroundColor($r('app.color.surface'))
    .accessibilityGroup(true).accessibilityText(`${params.label}，${params.count} 条`)
}
