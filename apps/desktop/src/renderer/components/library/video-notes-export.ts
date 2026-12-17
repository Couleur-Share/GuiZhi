import { translate } from "../../i18n";

type NoteChapter = { title: string; startMs: number; text: string; image: Blob;
  subheading?: boolean; scene?: { startMs: number; text: string; originalText?: string } };
type VideoNotesLabels = {
  missingScreen?: string;
  missingNarration?: string;
  correctedBadge?: string;
};

function timestamp(ms: number) {
  const seconds = Math.floor(ms / 1000);
  return [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60]
    .map(n => String(n).padStart(2, "0")).join(":") + "." + String(ms % 1000).padStart(3, "0");
}

// 与服务端 redactError 一样遮盖常见凭据。只导出阅读视图的文字，图片路径由序号生成。
function redact(text: string) {
  const hidden = translate("library.videoNotesRedacted", "[已隐藏]");
  return text.replace(/(https?:\/\/)[^/\s@]+:[^/\s@]+@/gi, `$1${hidden}@`)
    .replace(/(bearer\s+)[A-Za-z0-9._~+/=-]{6,}/gi, `$1${hidden}`)
    .replace(/((?:[?&]key|(?:x-(?:goog-)?)?api[_-]?key|access[_-]?token|proxy[_-]?(?:password|pass))["']?\s*[:=]\s*["']?)[^&\s"']+/gi, `$1${hidden}`)
    .replace(/AIza[A-Za-z0-9_-]{20,}|\b(?:sk|gzt|ghp)[-_][A-Za-z0-9_-]{8,}/g, hidden);
}

// 转写稿可能包含 HTML、Markdown 或 Obsidian 嵌入语法，离线打开时仍作为原文显示。
function markdownText(text: string) {
  return redact(text).replace(/[\\`*_{}[\]<>#|~$&]/g, "\\$&")
    .replace(/^([+-]|\d+[.)])(?=\s)/gm, mark => mark.slice(0, -1) + "\\" + mark.slice(-1))
    .replace(/\r\n?|\n/g, "  \n");
}

const crcTable = Array.from({ length: 256 }, (_, value) => {
  for (let i = 0; i < 8; i++) value = (value >>> 1) ^ ((value & 1) ? 0xedb88320 : 0);
  return value;
});

// JPEG 已压缩，使用 ZIP Store。包内只有固定 ASCII 相对路径，无需上传或落盘暂存。
function notesZip() {
  const encoder = new TextEncoder();
  const files: BlobPart[] = [];
  const directory: BlobPart[] = [];
  let offset = 0;
  let directorySize = 0;
  let count = 0;
  function add(name: string, data: Uint8Array<ArrayBuffer>) {
    if (offset + directorySize + 76 + name.length * 2 + data.length + 22 > 0xffffffff || count + 1 >= 0xffff) {
      throw new Error("图文笔记超过 ZIP 格式大小限制");
    }
    count++;
    let crc = 0xffffffff;
    for (const byte of data) crc = (crc >>> 8) ^ crcTable[(crc ^ byte) & 255];
    const path = encoder.encode(name);
    // 本地文件头和中央目录共享从解压版本到文件名长度的字段。
    const header = new DataView(new ArrayBuffer(30));
    header.setUint32(0, 0x04034b50, true);
    header.setUint16(4, 20, true);
    header.setUint16(12, 33, true); // DOS 日期 1980-01-01
    header.setUint32(14, ~crc, true);
    header.setUint32(18, data.length, true);
    header.setUint32(22, data.length, true);
    header.setUint16(26, path.length, true);
    files.push(header, path, data);
    const entry = new DataView(new ArrayBuffer(46));
    entry.setUint32(0, 0x02014b50, true);
    entry.setUint16(4, 20, true);
    new Uint8Array(entry.buffer, 6, 26).set(new Uint8Array(header.buffer, 4));
    entry.setUint32(42, offset, true);
    directory.push(entry, path);
    directorySize += entry.byteLength + path.length;
    offset += header.byteLength + path.length + data.length;
  }

  function finish(lines: string[]) {
    add("notes.md", encoder.encode(lines.join("\n\n") + "\n"));
    const end = new DataView(new ArrayBuffer(22));
    end.setUint32(0, 0x06054b50, true);
    end.setUint16(8, count, true);
    end.setUint16(10, count, true);
    end.setUint32(12, directorySize, true);
    end.setUint32(16, offset, true);
    return new Blob([...files, ...directory, end], { type: "application/zip" });
  }
  return { add, finish };
}

export async function buildVideoNotes(
  title: string,
  chapters: NoteChapter[],
  screenLabel = translate("library.videoNotesScreenText", "画面文字"),
  labels?: VideoNotesLabels,
) {
  const { add, finish } = notesZip();
  const lines = ["# " + markdownText(title.replace(/[\r\n]+/g, " "))];
  for (const [index, chapter] of chapters.entries()) {
    const time = timestamp(chapter.startMs);
    const path = `images/${String(index + 1).padStart(3, "0")}.jpg`;
    add(path, new Uint8Array(await chapter.image.arrayBuffer()));
    const frameTime = chapter.scene ? timestamp(chapter.scene.startMs) : time;
    lines.push(`${chapter.subheading ? "###" : "##"} ${time} · ${markdownText(chapter.title)}`, `![${frameTime}](${path})`);
    if (chapter.text) {
      lines.push(markdownText(chapter.text));
    } else if (labels?.missingNarration) {
      lines.push(`_${markdownText(labels.missingNarration)}_`);
    }
    if (chapter.scene) {
      const badge = chapter.scene.originalText !== undefined && labels?.correctedBadge ? `（${labels.correctedBadge}）` : "";
      if (chapter.scene.text) {
        lines.push(`**${screenLabel}${badge} · ${frameTime}**\n\n${markdownText(chapter.scene.text)}`);
      } else if (labels?.missingScreen) {
        lines.push(`**${screenLabel}${badge} · ${frameTime}**\n\n_${markdownText(labels.missingScreen)}_`);
      }
    }
  }
  return finish(lines);
}

type ExportNote = {
  noteId: number;
  question: string;
  answer: string;
  correction?: string;
  frames: { startMs: number; image: Uint8Array<ArrayBuffer> }[];
};

export function buildFrameNotes(title: string, notes: ExportNote[], labels: {
  question: string; answer: string; correction: string; earlier: string; later: string;
}) {
  const { add, finish } = notesZip();
  const lines = ["# " + markdownText(title.replace(/[\r\n]+/g, " "))];
  const ordered = [...notes].sort((a, b) => a.frames[0].startMs - b.frames[0].startMs || a.noteId - b.noteId);
  let imageIndex = 0;
  for (const [index, note] of ordered.entries()) {
    const times = note.frames.map(frame => timestamp(frame.startMs));
    lines.push(`## ${index + 1} · ${times.join(" → ")}`, `**${labels.question}**\n\n${markdownText(note.question)}`);
    for (const [i, frame] of note.frames.entries()) {
      const path = `images/${String(++imageIndex).padStart(3, "0")}.jpg`;
      add(path, frame.image);
      if (times.length === 2) lines.push(`**${i ? labels.later : labels.earlier} · ${times[i]}**`);
      lines.push(`![${times[i]}](${path})`);
    }
    lines.push(`**${labels.answer}**\n\n${markdownText(note.answer)}`);
    if (note.correction) lines.push(`**${labels.correction}**\n\n${markdownText(note.correction)}`);
  }
  return finish(lines);
}

export function downloadVideoNotes(title: string, archive: Blob) {
  const link = document.createElement("a");
  const name = redact(title).replace(/[\\/:*?"<>|\p{Cc}\p{Cf}]/gu, "_").trim();
  link.download = "GuiZhi-" + Array.from(name).slice(0, 50).join("") + ".zip";
  link.href = URL.createObjectURL(archive);
  link.click();
  window.setTimeout(() => URL.revokeObjectURL(link.href), 30000);
}
