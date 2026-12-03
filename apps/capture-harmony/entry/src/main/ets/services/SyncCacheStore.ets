import { common } from '@kit.AbilityKit';
import { fileIo as fs } from '@kit.CoreFileKit';
import { util } from '@kit.ArkTS';
import { SyncSnapshot } from '../v2/SyncModel';

const CACHE_DIR = 'guizhi-v2';
const CACHE_FILE = 'sync-snapshot.json';
const MAX_CACHE_BYTES = 48 * 1024 * 1024;

export interface SyncCachePort {
  load(): SyncSnapshot;
  save(snapshot: SyncSnapshot): void;
  clear(): void;
  // 可选：缓存快照占用字节数（测试桩可不实现）。
  byteSize?(): number;
}

export class SyncCacheStore implements SyncCachePort {
  private readonly dirPath: string;
  private readonly filePath: string;

  constructor(context: common.Context) {
    this.dirPath = `${context.filesDir}/${CACHE_DIR}`;
    this.filePath = `${this.dirPath}/${CACHE_FILE}`;
  }

  private ensureDir(): void {
    if (!fs.accessSync(this.dirPath)) {
      fs.mkdirSync(this.dirPath);
    }
  }

  load(): SyncSnapshot {
    try {
      if (!fs.accessSync(this.filePath)) return new SyncSnapshot();
      const stat = fs.statSync(this.filePath);
      if (stat.size <= 0 || stat.size > MAX_CACHE_BYTES) return new SyncSnapshot();
      const raw = fs.readTextSync(this.filePath);
      const parsed = JSON.parse(raw) as SyncSnapshot;
      if (!parsed || parsed.version !== 2 || !Array.isArray(parsed.items)) {
        return new SyncSnapshot();
      }
      const snap = new SyncSnapshot();
      snap.version = 2;
      snap.itemsSince = typeof parsed.itemsSince === 'number' ? parsed.itemsSince : 0;
      snap.itemsAfter = typeof parsed.itemsAfter === 'string' ? parsed.itemsAfter : '';
      snap.wikiSince = typeof parsed.wikiSince === 'number' ? parsed.wikiSince : 0;
      snap.wikiAfter = typeof parsed.wikiAfter === 'string' ? parsed.wikiAfter : '';
      snap.lastSyncedAt = typeof parsed.lastSyncedAt === 'number' ? parsed.lastSyncedAt : 0;
      snap.items = Array.isArray(parsed.items) ? parsed.items : [];
      snap.collections = Array.isArray(parsed.collections) ? parsed.collections : [];
      snap.tags = Array.isArray(parsed.tags) ? parsed.tags : [];
      snap.wikiPages = Array.isArray(parsed.wikiPages) ? parsed.wikiPages : [];
      return snap;
    } catch {
      return new SyncSnapshot();
    }
  }

  save(snapshot: SyncSnapshot): void {
    this.ensureDir();
    const tmp = `${this.filePath}.tmp`;
    const bytes = new util.TextEncoder().encodeInto(JSON.stringify(snapshot));
    const handle = fs.openSync(tmp, fs.OpenMode.CREATE | fs.OpenMode.WRITE_ONLY | fs.OpenMode.TRUNC);
    try {
      const written = fs.writeSync(handle.fd, bytes.buffer);
      if (written !== bytes.length) {
        throw new Error('本机离线缓存写入不完整，请检查存储空间');
      }
      fs.fsyncSync(handle.fd);
    } finally {
      fs.closeSync(handle);
    }
    fs.renameSync(tmp, this.filePath);
  }

  byteSize(): number {
    try {
      if (!fs.accessSync(this.filePath)) return 0;
      const size = fs.statSync(this.filePath).size;
      return size > 0 ? size : 0;
    } catch {
      return 0;
    }
  }

  clear(): void {
    try {
      if (fs.accessSync(this.filePath)) fs.unlinkSync(this.filePath);
      const tmp = `${this.filePath}.tmp`;
      if (fs.accessSync(tmp)) fs.unlinkSync(tmp);
    } catch {
      // 忽略已不存在的文件
    }
  }
}
