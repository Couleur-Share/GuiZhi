import { useEffect, useRef, useState, type RefObject } from "react";
import { Columns2Icon, MessageCircleQuestionIcon, NotebookTextIcon, SendIcon } from "lucide-react";
import { useTranslation } from "react-i18next";
import type { KnowledgeItem } from "@guizhi/shared/types";
import { FrameNotes, FramePictures, SaveFrameNote, frameTime, type Frame } from "./FrameNotes";
import { Modal } from "../ui/Modal";

type Answer = { answer: string; noteQuestion: string; noteProof: string };
type Preview = Frame & { second?: Frame; model: string; host: string; preview: string };

export function FrameQuestion({ item, video }: { item: KnowledgeItem; video: RefObject<HTMLVideoElement> }) {
  const { t } = useTranslation();
  const displayed = useRef<number>();
  const [marked, setMarked] = useState<number>();
  const [atMs, setAtMs] = useState<number>();
  const [frame, setFrame] = useState<Preview>();
  const [question, setQuestion] = useState("");
  const [answer, setAnswer] = useState<Answer>();
  const [notesOpen, setNotesOpen] = useState(false);
  const [error, setError] = useState("");
  const [reselect, setReselect] = useState(false);
  const [sending, setSending] = useState(false);
  const pending = useRef<AbortController>();

  useEffect(() => {
    const player = video.current!;
    // currentTime 是播放时钟。优先取浏览器实际呈现帧的 PTS，避免暂停时偏到下一张。
    if (!player.requestVideoFrameCallback) return;
    function presented(_now: number, meta: VideoFrameCallbackMetadata) {
      displayed.current = meta.mediaTime;
      handle = player.requestVideoFrameCallback(presented);
    }
    function reset() { displayed.current = undefined; }
    player.addEventListener("seeking", reset);
    let handle = player.requestVideoFrameCallback(presented);
    return () => {
      player.cancelVideoFrameCallback(handle);
      player.removeEventListener("seeking", reset);
    };
  }, [video]);
  useEffect(() => () => pending.current?.abort(), []);

  function close() {
    pending.current?.abort();
    if (frame) setMarked(undefined);
    setAtMs(undefined);
    setFrame(undefined);
    setAnswer(undefined);
    setQuestion("");
    setSending(false);
    setError("");
  }

  async function request(at: number, selected?: Preview) {
    const controller = new AbortController();
    pending.current = controller;
    setError("");
    setAtMs(at);
    setReselect(false);
    setSending(!!selected);
    if (!selected) setFrame(undefined);
    try {
      const response = await fetch(selected ? "/api/ask/frame" : "/api/ask/frame/preview", {
        method: "POST", headers: { "Content-Type": "application/json" }, signal: controller.signal,
        body: JSON.stringify({ itemId: item.id, updatedAt: item.updatedAt, atMs: at, compareAtMs: marked,
          ...(selected && { preview: selected.preview, question: question.trim() }) }),
      });
      const result = await response.json();
      if (controller.signal.aborted) return;
      if (!response.ok) {
        const invalidPair = marked !== undefined && (response.status === 400 || response.status === 422);
        if (response.status === 409 || response.status === 403 || invalidPair) setFrame(undefined);
        setReselect(invalidPair);
        throw new Error(result.error);
      }
      if (selected) setAnswer(result);
      else if (marked !== undefined && !result.second) throw new Error(t("library.framePairUnsupported"));
      else setFrame(result);
    } catch (cause) {
      if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      if (!controller.signal.aborted) setSending(false);
    }
  }

  function seek(startMs: number) {
    const player = video.current!;
    player.pause();
    player.currentTime = startMs / 1000;
  }

  function position() {
    const player = video.current!;
    player.pause();
    return Math.floor((displayed.current ?? player.currentTime) * 1000);
  }

  const pictures = frame ? [frame, ...(frame.second ? [frame.second] : [])].map(({ image, startMs }) => ({ image, startMs })) : [];
  const comparing = marked !== undefined;
  const title = comparing ? t("library.framePairTitle") : t("library.askFrame");
  const actionClass = "inline-flex items-center gap-1.5 rounded-md px-2 py-1.5 text-xs font-medium text-primary hover:bg-accent";
  return <>
    <div className="mt-1 flex flex-wrap items-center gap-x-1 gap-y-0.5">
      {comparing ? <>
        <p role="status" className="w-full px-2 py-1 text-xs text-muted-foreground">
          {t("library.frameMarked", { time: frameTime(marked) })}
        </p>
        <button type="button" className={actionClass} onClick={() => void request(position())}>
          <Columns2Icon className="h-4 w-4" aria-hidden="true" />{t("library.framePairPreview")}
        </button>
        <button type="button" className="rounded-md px-2 py-1.5 text-xs hover:bg-accent" onClick={() => setMarked(undefined)}>
          {t("library.frameCancelPair")}
        </button>
      </> : <>
        <button type="button" className={actionClass} onClick={() => void request(position())}>
          <MessageCircleQuestionIcon className="h-4 w-4" aria-hidden="true" />{title}
        </button>
        <button type="button" className={actionClass} onClick={() => setMarked(position())}>
          <Columns2Icon className="h-4 w-4" aria-hidden="true" />{t("library.framePairStart")}
        </button>
        <button type="button" className={actionClass} onClick={() => {
          video.current!.pause();
          setNotesOpen(true);
        }}>
          <NotebookTextIcon className="h-4 w-4" aria-hidden="true" />{t("library.frameNotes")}
        </button>
      </>}
    </div>
    {notesOpen && <FrameNotes itemId={item.id} videoTitle={item.title} onSeek={seek} onClose={() => setNotesOpen(false)} />}
    {atMs !== undefined && <Modal isOpen onClose={close} closeOnBackdrop={false} size={comparing ? "2xl" : "xl"}
      title={title} subtitle={t("library.frameTemporary")} contentClassName="overflow-y-auto px-5 py-4">
      {frame ? <>
        <FramePictures frames={pictures} onSeek={ms => { seek(ms); close(); }} />
        {answer ? <div className="mt-4 space-y-2 break-words text-sm leading-6">
          <p className="whitespace-pre-wrap font-semibold">{question}</p>
          <p role="status" className="select-text whitespace-pre-wrap">{answer.answer}</p>
          <p className="text-xs text-muted-foreground">{frame.model} · {frame.host}</p>
          {answer.noteProof && <SaveFrameNote item={item} proof={answer.noteProof}
            note={{ question: answer.noteQuestion, answer: answer.answer, model: frame.model, frames: pictures }} />}
        </div> : <>
          <textarea aria-label={t(comparing ? "library.framePairQuestion" : "library.frameQuestion")} value={question} onChange={e => setQuestion(e.target.value)}
            disabled={sending} rows={2} maxLength={4000} placeholder={t(comparing ? "library.framePairExample" : "library.frameExample")}
            className="mt-4 block w-full resize-y rounded-lg border border-border bg-background p-3 text-sm" />
          <div className="mt-3 flex flex-wrap items-center gap-3">
            <p className="min-w-48 flex-1 break-words text-xs leading-5 text-muted-foreground">
              {t(comparing ? "library.framePairShare" : "library.frameShare", { model: frame.model, host: frame.host })}
            </p>
            <button type="button" disabled={sending || !question.trim()} onClick={() => void request(atMs, frame)}
              className="inline-flex items-center gap-2 rounded-lg bg-primary px-3 py-2 text-sm font-medium text-primary-foreground disabled:opacity-50">
              <SendIcon className="h-4 w-4" aria-hidden="true" />
              {sending ? t("library.frameSending") : error ? t(comparing ? "library.framePairRetry" : "library.frameRetry") : t(comparing ? "library.framePairSend" : "library.frameSend")}
            </button>
          </div>
        </>}
      </> : !error && <p role="status" className="text-sm">{t("library.framePreview")}</p>}
      {error && <div role="alert" className="mt-3 text-sm text-destructive">{error}
        {!frame && <button type="button" className="ml-2 text-primary underline" onClick={reselect ? close : () => void request(atMs)}>
          {t(reselect ? "library.frameReselect" : "library.frameAgain")}
        </button>}
      </div>}
    </Modal>}
  </>;
}
