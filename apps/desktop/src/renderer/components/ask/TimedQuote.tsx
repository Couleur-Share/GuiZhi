import { frameTime } from "../library/FrameNotes";
import { isWebRuntime } from "../../runtime";
import type { ArticleSource } from "@guizhi/shared/types/article-ask";
import type { QaPosition } from "../../services/knowledge-ai/qa";
import { useTranslation } from "react-i18next";

export type TimedArticleSource = ArticleSource & { position?: QaPosition };

export function ScreenChoice({ checked, onChange, disabled }: {
  checked: boolean; onChange: (checked: boolean) => void; disabled: boolean;
}) {
  const { t } = useTranslation();
  if (!isWebRuntime()) return null;
  return <label className="flex cursor-pointer flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
    <input type="checkbox" checked={checked} disabled={disabled} onChange={e => onChange(e.target.checked)} />
    {t("library.askScreen")}
    {checked && <span className="text-primary">{t("library.askScreenHint")}</span>}
  </label>;
}

export function TimedQuote({ position, text, label, onLocate }: {
  position: QaPosition;
  text: string;
  label: number;
  onLocate: (end?: boolean) => void;
}) {
  const { t } = useTranslation();
  if (position.noteId) {
    const times = position.endMs === position.startMs ? [position.startMs] : [position.startMs, position.endMs];
    return <div className="mt-2 rounded-md bg-muted/40 px-3 py-2 text-xs">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 font-medium text-primary">
        <span>[{label}] {t("library.frameNotes")}</span>
        {times.map((ms, index) => <button key={ms} type="button" onClick={() => onLocate(index === 1)}
          className="rounded bg-primary/10 px-2 py-1 tabular-nums hover:underline">
          {times.length === 2 && (index ? t("library.frameLater") : t("library.frameEarlier")) + " · "}
          {t("library.frameReturn", { time: frameTime(ms) })}
        </button>)}
      </div>
      <p className="mt-1 whitespace-pre-wrap break-words leading-5">{text}</p>
    </div>;
  }
  const seconds = Math.floor(position.startMs / 1000);
  const time = `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")}`;
  const url = position.playbackUrl;
  // 会话可由备份恢复，外链只接受服务端生成的两种平台定位格式。
  const external = url && /^https:\/\/www\.(?:youtube\.com\/watch\?v=[\w-]{11}&t=\d+s|bilibili\.com\/video\/(?:BV[\da-zA-Z]{10}|av\d+)\/\?(?:p=\d+&)?t=\d+)$/.test(url);
  return (
    <div className="mt-2 flex items-baseline gap-2 rounded-md bg-muted/40 px-2 py-1.5 text-xs">
      <button type="button" className="flex min-w-0 flex-1 items-baseline gap-2 text-left hover:underline"
        onClick={() => onLocate()}>
        <span className="shrink-0 font-medium tabular-nums text-primary">[{label}] {position.screen ? `${t("library.screenText")} ${time}.${String(position.startMs % 1000).padStart(3, "0")}` : time}</span>
        <span className="break-words leading-5">{text}</span>
      </button>
      {external && <a href={url} target="_blank" rel="noopener noreferrer"
        className="shrink-0 text-primary hover:underline">{t("library.openOriginalVideo")}</a>}
    </div>
  );
}
