import { pasteboard } from '@kit.BasicServicesKit';
import { AppPreferences } from '../services/AppPreferences';
import { ThemePalette } from '../services/ThemePalette';
import { CONTENT_MAX_WIDTH } from '../services/Layout';
import { AskCitation, AskMode, AskTurn, InlineRun, RichBlock, parseRichBlocks } from '../v2/AskModel';

// 归知 2.0 AI 问答半模态面板（M3）：支持全库问答与围绕本文提问，点击引用标签可直达对应知识条目。
@Component
export struct AskSheet {
  @Consume('capturePalette') palette: ThemePalette;
  @Prop mode: AskMode = 'knowledge';
  @Prop articleTitle: string = '';
  @Prop connected: boolean = false;
  @Prop turns: AskTurn[] = [];
  @Prop busy: boolean = false;
  @Prop settings: AppPreferences = new AppPreferences();
  @Prop safeBottomVp: number = 0;

  @State questionInput: string = '';
  @State copiedId: string = '';

  onAsk: (question: string) => Promise<void> = async () => {};
  onClear: () => void = () => {};
  onOpenCitation: (citation: AskCitation) => void = () => {};
  onClose: () => void = () => {};

  private starterPrompts(): string[] {
    if (this.mode === 'article') {
      return [
        '用 3 点总结这篇文章的核心结论',
        '文中有哪些可直接复用的实践步骤？',
        '结合原文帮我提炼一句个人批注'
      ];
    }
    return [
      '总结我近期笔记与批注的核心主题',
      '最近沉淀的技术笔记里有哪些关键经验？',
      '帮我梳理与服务器部署相关的记录'
    ];
  }

  private submit(q: string): void {
    const trimmed = q.trim();
    if (!trimmed || this.busy || !this.connected) return;
    this.questionInput = '';
    this.onAsk(trimmed).catch(() => {});
  }

  private async copyAnswer(turn: AskTurn): Promise<void> {
    if (!turn.answer) return;
    try {
      await pasteboard.getSystemPasteboard().setData(
        pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, turn.answer)
      );
      this.copiedId = turn.id;
      setTimeout(() => {
        if (this.copiedId === turn.id) this.copiedId = '';
      }, 1800);
    } catch {}
  }

  @Builder
  private RichAnswer(answer: string) {
    Column({ space: 6 }) {
      ForEach(parseRichBlocks(answer), (block: RichBlock, idx: number) => {
        if (block.kind === 'codeblock') {
          Column({ space: 4 }) {
            if (block.prefix) {
              Text(block.prefix).fontSize(11).fontColor($r('app.color.text_tertiary'))
            }
            Text(block.text)
              .fontFamily('monospace').fontSize(13).lineHeight(20)
              .fontColor($r('app.color.text_primary'))
              .copyOption(CopyOptions.LocalDevice)
              .width('100%')
          }.alignItems(HorizontalAlign.Start).width('100%').padding(10)
            .backgroundColor($r('app.color.surface_muted')).borderRadius(10)
        } else if (block.kind === 'quote') {
          Row() {
            Text() {
              ForEach(block.runs, (run: InlineRun, rIdx: number) => {
                if (run.kind === 'bold') {
                  Span(run.text).fontWeight(FontWeight.Bold).fontColor($r('app.color.text_primary'))
                } else if (run.kind === 'code') {
                  Span(` ${run.text} `).fontFamily('monospace').fontSize(13).fontColor(this.palette.accent)
                } else if (run.kind === 'cite') {
                  Span(run.text).fontWeight(FontWeight.Medium).fontSize(13).fontColor(this.palette.accent)
                } else {
                  Span(run.text)
                }
              }, (_run: InlineRun, rIdx: number): string => `q_${idx}_${rIdx}`)
            }.fontSize(14).lineHeight(21).fontColor($r('app.color.text_secondary'))
              .copyOption(CopyOptions.LocalDevice).width('100%')
          }.width('100%').padding({ left: 10, right: 8, top: 6, bottom: 6 })
            .border({ width: { left: 3 }, color: this.palette.accent })
            .backgroundColor($r('app.color.surface_muted')).borderRadius({ topRight: 8, bottomRight: 8 })
        } else {
          Text() {
            if (block.prefix) {
              Span(block.prefix).fontWeight(FontWeight.Medium).fontColor(this.palette.accent)
            }
            ForEach(block.runs, (run: InlineRun, rIdx: number) => {
              if (run.kind === 'bold') {
                Span(run.text).fontWeight(FontWeight.Bold).fontColor($r('app.color.text_primary'))
              } else if (run.kind === 'code') {
                Span(` ${run.text} `).fontFamily('monospace').fontSize(13).fontColor(this.palette.accent)
              } else if (run.kind === 'cite') {
                Span(run.text).fontWeight(FontWeight.Medium).fontSize(13).fontColor(this.palette.accent)
              } else {
                Span(run.text)
              }
            }, (_run: InlineRun, rIdx: number): string => `${idx}_${rIdx}`)
          }
            .fontSize(block.kind === 'heading' ? 16 : 15)
            .fontWeight(block.kind === 'heading' ? FontWeight.Bold : FontWeight.Normal)
            .lineHeight(block.kind === 'heading' ? 24 : 23)
            .fontColor($r('app.color.text_primary'))
            .copyOption(CopyOptions.LocalDevice)
            .width('100%')
        }
      }, (_block: RichBlock, idx: number): string => `blk_${idx}`)
    }.width('100%')
  }

  build() {
    Column({ space: 0 }) {
      // 顶栏
      Row({ space: 8 }) {
        Column({ space: 2 }) {
          Text(this.mode === 'article' ? '围绕本文提问' : '全库 AI 问答')
            .fontSize(20).fontWeight(FontWeight.Bold).fontColor($r('app.color.text_primary'))
          Text(this.mode === 'article'
            ? (this.articleTitle || '当前条目')
            : '优先结合你的笔记、批注与 Wiki 作答')
            .fontSize(12).fontColor($r('app.color.text_secondary')).maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }.alignItems(HorizontalAlign.Start).layoutWeight(1)

        if (this.turns.length > 0 && !this.busy) {
          Button('清空').height(36).fontSize(13).backgroundColor(Color.Transparent)
            .fontColor($r('app.color.text_secondary')).onClick(this.onClear)
        }
        Button('关闭').height(36).fontSize(14).backgroundColor(Color.Transparent)
          .fontColor($r('app.color.text_secondary')).onClick(this.onClose)
      }.width('100%').padding({ left: 20, right: 12, top: 14, bottom: 10 })

      Divider().color($r('app.color.border_subtle'))

      // 对话内容区
      Scroll() {
        Column({ space: 14 }) {
          if (!this.connected) {
            Text('请先连接归知 2.0 服务端，AI 问答由服务端模型路由执行（密钥仅留在服务端）。')
              .fontSize(13).lineHeight(20).fontColor($r('app.color.text_secondary'))
              .padding(16).width('100%').backgroundColor($r('app.color.surface')).borderRadius(16)
          } else if (this.turns.length === 0) {
            Column({ space: 10 }) {
              Text('可以直接提问，或点选下方快捷问题：')
                .fontSize(13).fontColor($r('app.color.text_secondary')).width('100%')
              ForEach(this.starterPrompts(), (prompt: string) => {
                Button(prompt, { type: ButtonType.Normal })
                  .width('100%').padding({ left: 14, right: 14, top: 12, bottom: 12 })
                  .fontSize(14).fontColor($r('app.color.text_primary'))
                  .backgroundColor($r('app.color.surface')).borderRadius(14)
                  .onClick(() => { this.submit(prompt); })
              }, (prompt: string): string => prompt)
            }.width('100%')
          } else {
            ForEach(this.turns, (turn: AskTurn) => {
              Column({ space: 8 }) {
                // 用户问题气泡
                Row() {
                  Blank().layoutWeight(1)
                  Text(turn.question).fontSize(14).lineHeight(21).fontColor(this.palette.onAccent)
                    .padding({ left: 14, right: 14, top: 10, bottom: 10 })
                    .backgroundColor(this.palette.accent).borderRadius(16)
                    .constraintSize({ maxWidth: '86%' })
                }.width('100%')

                // AI 回答卡片
                Column({ space: 8 }) {
                  if (turn.pending) {
                    Row({ space: 8 }) {
                      LoadingProgress().width(18).height(18).color(this.palette.accent)
                      Text('正在检索知识库并生成回答…').fontSize(13).fontColor($r('app.color.text_secondary'))
                    }.width('100%')
                  } else if (turn.error) {
                    Text(turn.error).fontSize(13).lineHeight(20).fontColor($r('app.color.error'))
                      .copyOption(CopyOptions.LocalDevice).width('100%')
                  } else {
                    if (turn.answer) {
                      this.RichAnswer(turn.answer)
                    } else {
                      Text('（未返回文本内容）').fontSize(14).fontColor($r('app.color.text_secondary')).width('100%')
                    }

                    if (turn.warnings.length > 0) {
                      Text(turn.warnings.join('；')).fontSize(12).lineHeight(18)
                        .fontColor($r('app.color.text_tertiary')).width('100%')
                    }

                    if (turn.citations.length > 0) {
                      Column({ space: 6 }) {
                        Text('引用来源').fontSize(12).fontWeight(FontWeight.Medium)
                          .fontColor($r('app.color.text_secondary')).width('100%')
                        Flex({ wrap: FlexWrap.Wrap }) {
                          ForEach(turn.citations, (cite: AskCitation) => {
                            Button(`[${cite.ordinal}] ${cite.title || cite.id}`, { type: ButtonType.Normal })
                              .height(30).fontSize(12).padding({ left: 10, right: 10 })
                              .margin({ right: 6, bottom: 6 }).borderRadius(10)
                              .backgroundColor(this.palette.soft).fontColor(this.palette.accent)
                              .onClick(() => { this.onOpenCitation(cite); })
                          }, (cite: AskCitation): string => `${turn.id}_${cite.ordinal}_${cite.id}`)
                        }.width('100%')
                      }.width('100%').padding({ top: 4 })
                    }

                    Row({ space: 10 }) {
                      if (turn.model) {
                        Text(`模型：${turn.model}`).fontSize(11).fontColor($r('app.color.text_tertiary')).layoutWeight(1)
                      } else {
                        Blank().layoutWeight(1)
                      }
                      Button(this.copiedId === turn.id ? '已复制' : '复制回答')
                        .height(28).fontSize(12).backgroundColor(Color.Transparent)
                        .fontColor(this.palette.accent)
                        .onClick(() => { this.copyAnswer(turn); })
                    }.width('100%')
                  }
                }.padding(14).width('100%').backgroundColor($r('app.color.surface')).borderRadius(16)
              }.width('100%')
            }, (turn: AskTurn): string => `${turn.id}_${turn.pending}_${turn.answer.length}_${turn.error.length}`)
          }
        }.width('100%').constraintSize({ maxWidth: CONTENT_MAX_WIDTH }).padding({ left: 16, right: 16, top: 14, bottom: 20 })
      }.width('100%').layoutWeight(1).align(Alignment.Top).scrollBar(BarState.Off)

      // 底部输入栏
      Row({ space: 8 }) {
        TextInput({
          placeholder: this.mode === 'article' ? '围绕本文继续提问…' : '向整个知识库提问…',
          text: this.questionInput
        })
          .layoutWeight(1).height(44).fontSize(14).borderRadius(14)
          .backgroundColor($r('app.color.surface')).fontColor($r('app.color.text_primary'))
          .defaultFocus(false).enableKeyboardOnFocus(false)
          .enabled(this.connected && !this.busy)
          .onChange((val: string) => { this.questionInput = val; })
          .onSubmit(() => { this.submit(this.questionInput); })

        Button(this.busy ? '思考中' : '发送', { type: ButtonType.Normal })
          .height(44).padding({ left: 16, right: 16 }).fontSize(14).fontWeight(FontWeight.Medium)
          .borderRadius(14).backgroundColor(this.palette.accent).fontColor(this.palette.onAccent)
          .enabled(this.connected && !this.busy && this.questionInput.trim().length > 0)
          .onClick(() => { this.submit(this.questionInput); })
      }.width('100%').padding({ left: 16, right: 16, top: 10, bottom: 16 + this.safeBottomVp })
    }.width('100%').height('100%')
  }
}
