import { useState, useRef, type SyntheticEvent } from "react";
import { useTranslation } from "react-i18next";
import { FrameQuestion } from "./FrameQuestion";
import { isWebRuntime } from "../../runtime";
import { resolveLocalVideoSrc } from "../../utils/media-url";
import { extractLocalAssetRef } from "@guizhi/shared/utils/media-refs";
import type { KnowledgeItem } from "@guizhi/shared/types";

/**
 * 媒体条目预览：视频 / 音频的内联播放。
 * 资产引用从内容中的 local-video:// 链接解析。
 *
 * 图片不在这里预览——正文标签页里有专门的「图片」页，顶部再放一份是重复占版面。
 */
export function MediaPreview({ item, startMs }: { item: KnowledgeItem; startMs?: number }) {
  const { t } = useTranslation();
  const [failed, setFailed] = useState(false);
  const video = useRef<HTMLVideoElement>(null);
  if (item.itemType !== "video" && item.itemType !== "audio") return null;
  const ref = extractLocalAssetRef(item.content, "local-video");
  if (!ref) return null;

  const timed = startMs !== undefined;
  const props = {
    controls: true,
    preload: "metadata" as const,
    src: resolveLocalVideoSrc(`local-video://${ref}`),
    onLoadedMetadata({ currentTarget: media }: SyntheticEvent<HTMLMediaElement>) {
      if (startMs === undefined) return;
      const seconds = startMs / 1000;
      if (seconds >= media.duration) {
        setFailed(true);
        return;
      }
      media.currentTime = seconds;
    },
    onError: timed ? () => setFailed(true) : undefined,
  };
  return (
    <>
      {item.itemType === "video" ? (
        <>
          <video ref={video} {...props} className="max-h-72 w-full rounded-xl border border-border/60 bg-black/80"
            style={timed ? { maxHeight: "min(28vh, 18rem)" } : undefined} />
          {isWebRuntime() && <FrameQuestion key={`${item.id}:${item.updatedAt}`} item={item} video={video} />}
        </>
      ) : (
        <audio {...props} className="w-full" />
      )}
      {failed && <p role="alert" className="mt-1 text-xs text-destructive">{t("library.transcriptSeekFailed")}</p>}
    </>
  );
}
