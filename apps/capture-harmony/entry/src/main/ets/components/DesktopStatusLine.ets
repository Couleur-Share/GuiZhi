import { DesktopStatus } from '../core/DesktopStatus';
import { ReceiptTone } from '../core/Protocol';

export interface DesktopStatusLineParams {
  desktop: DesktopStatus;
  center?: boolean;
}

function desktopToneColor(tone: ReceiptTone): ResourceColor {
  if (tone === 'success') return $r('app.color.success');
  if (tone === 'warning') return $r('app.color.warning');
  if (tone === 'error') return $r('app.color.error');
  return $r('app.color.text_secondary');
}

// 电脑在线状态行：纯展示轻量构建函数，按引用单对象传参兼容 V1 动态刷新。
@Builder
export function DesktopStatusLine(params: DesktopStatusLineParams) {
  Row({ space: 8 }) {
    Row().width(8).height(8).borderRadius(4).backgroundColor(desktopToneColor(params.desktop.tone))
    Text(params.desktop.summary).fontSize(13).lineHeight(20).fontColor($r('app.color.text_secondary'))
      .textAlign(params.center ? TextAlign.Center : TextAlign.Start).constraintSize({ maxWidth: '85%' })
      .maxLines(3).textOverflow({ overflow: TextOverflow.Ellipsis })
  }.width('100%').alignItems(VerticalAlign.Center).justifyContent(params.center ? FlexAlign.Center : FlexAlign.Start)
    .accessibilityGroup(true).accessibilityText(params.desktop.summary)
}
