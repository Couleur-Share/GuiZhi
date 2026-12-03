import { common } from '@kit.AbilityKit';
import { fileIo as fs } from '@kit.CoreFileKit';
import { http } from '@kit.NetworkKit';

// 归知 2.0 媒体鉴权下载与离线本地缓存（M3）：
// 供 ArkWebReader 的 onInterceptRequest 使用，支持 Bearer Token 鉴权拉取 /api/media/* 并落盘，飞行模式离线可读。
const CACHE_SUBDIR = 'v2_media_cache';
const MAX_MEDIA_BYTES = 16 * 1024 * 1024;

export class MediaCacheStore {
  private readonly dir: string;

  constructor(context: common.Context) {
    this.dir = `${context.filesDir}/${CACHE_SUBDIR}`;
    this.ensureDir();
  }

  private ensureDir(): void {
    try {
      if (!fs.accessSync(this.dir)) {
        fs.mkdirSync(this.dir, true);
      }
    } catch {}
  }

  private filePath(kind: string, name: string): string {
    return `${this.dir}/${kind}_${name}`;
  }

  readCached(kind: string, name: string): ArrayBuffer | null {
    const path = this.filePath(kind, name);
    try {
      if (!fs.accessSync(path)) return null;
      const stat = fs.statSync(path);
      if (stat.size <= 0 || stat.size > MAX_MEDIA_BYTES) return null;
      const file = fs.openSync(path, fs.OpenMode.READ_ONLY);
      try {
        const buf = new ArrayBuffer(stat.size);
        fs.readSync(file.fd, buf);
        return buf;
      } finally {
        fs.closeSync(file);
      }
    } catch {
      return null;
    }
  }

  private writeCached(kind: string, name: string, data: ArrayBuffer): void {
    if (data.byteLength <= 0 || data.byteLength > MAX_MEDIA_BYTES) return;
    this.ensureDir();
    const target = this.filePath(kind, name);
    const tmp = `${target}.tmp`;
    try {
      const file = fs.openSync(tmp, fs.OpenMode.CREATE | fs.OpenMode.TRUNC | fs.OpenMode.WRITE_ONLY);
      try {
        fs.writeSync(file.fd, data);
      } finally {
        fs.closeSync(file);
      }
      fs.renameSync(tmp, target);
    } catch {
      try { fs.unlinkSync(tmp); } catch {}
    }
  }

  async fetchAndCache(origin: string, token: string, kind: string, name: string): Promise<ArrayBuffer | null> {
    const hit = this.readCached(kind, name);
    if (hit !== null) return hit;
    if (!origin || !token) return null;

    const cleanOrigin = origin.replace(/\/+$/, '');
    const url = `${cleanOrigin}/api/media/${kind}/${encodeURIComponent(name)}`;
    const req = http.createHttp();
    try {
      const res = await req.request(url, {
        method: http.RequestMethod.GET,
        header: {
          'Authorization': `Bearer ${token}`,
          'Accept': '*/*'
        },
        expectDataType: http.HttpDataType.ARRAY_BUFFER,
        usingCache: false,
        maxRedirects: 0,
        connectTimeout: 8000,
        readTimeout: 20000,
        maxLimit: MAX_MEDIA_BYTES
      });
      if (res.responseCode < 200 || res.responseCode >= 300) return null;
      if (!(res.result instanceof ArrayBuffer) || res.result.byteLength === 0) return null;
      this.writeCached(kind, name, res.result);
      return res.result;
    } catch {
      return null;
    } finally {
      try { req.destroy(); } catch {}
    }
  }

  // 统计已落盘媒体占用字节数（忽略写入中的 .tmp 文件）。
  byteSize(): number {
    try {
      if (!fs.accessSync(this.dir)) return 0;
      const entries = fs.listFileSync(this.dir);
      let total = 0;
      for (let i = 0; i < entries.length; i++) {
        if (entries[i].endsWith('.tmp')) continue;
        try { total += fs.statSync(`${this.dir}/${entries[i]}`).size; } catch {}
      }
      return total;
    } catch {
      return 0;
    }
  }

  clear(): void {
    try {
      if (!fs.accessSync(this.dir)) return;
      const entries = fs.listFileSync(this.dir);
      for (let i = 0; i < entries.length; i++) {
        try { fs.unlinkSync(`${this.dir}/${entries[i]}`); } catch {}
      }
    } catch {}
  }
}
