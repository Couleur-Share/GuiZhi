import { http } from '@kit.NetworkKit';
import {
  AuthMeResult,
  ServerConnection,
  ServerRequestError,
  classifyServerHttpError,
  normalizeServerOrigin,
  validateBearerToken
} from '../v2/ServerProtocol';
import { SyncItem, SyncItemsResponse, SyncWikiResponse } from '../v2/SyncModel';
import { ClientPayloadRequest } from '../v2/ClientCaptureRouter';
import {
  AskRequestBody,
  AskResponse,
  ServerImportPage,
  ThemedReadingResponse
} from '../v2/AskModel';

interface ServerErrorBody {
  error?: string;
}

export interface ClientPayloadResponse {
  ok: boolean;
  duplicate: boolean;
  taskId: string | null;
  itemId: string | null;
  status?: string;
}

export interface ImportEnqueueInput {
  kind: string;
  input: string;
  userNote?: string;
  collectionId?: string;
}

export interface ImportTaskReceipt {
  id: string;
  status: string;
}

export interface ItemUpdatePatch {
  userNote?: string;
  collectionId?: string | null;
  isFavorite?: boolean;
  isPinned?: boolean;
  tagNames?: string[];
  status?: string;
}

export interface ManualNoteInput {
  title: string;
  content: string;
  userNote?: string;
  collectionId?: string;
  sourceOrigin: string;
}

export interface ImportListQuery {
  origin: string;
  status: string;
  pageSize: number;
}

export interface ThemedReadingQuery {
  itemId: string;
  sourceKind: string;
}

export class ServerClient {
  private readonly origin: string;
  private readonly token: string;
  private active: http.HttpRequest[] = [];

  constructor(connection: ServerConnection) {
    this.origin = normalizeServerOrigin(connection.origin);
    this.token = validateBearerToken(connection.token);
  }

  cancelAll(): void {
    for (let i = 0; i < this.active.length; i++) {
      try { this.active[i].destroy(); } catch {}
    }
    this.active = [];
  }

  private async requestJson<T>(
    path: string,
    method: http.RequestMethod,
    body: string = '',
    timeoutMs: number = 25000
  ): Promise<T> {
    const req = http.createHttp();
    this.active.push(req);
    let timer: number = -1;
    let res: http.HttpResponse;
    try {
      res = await new Promise<http.HttpResponse>((resolve, reject) => {
        timer = setTimeout(() => reject(new Error('请求超时')), timeoutMs);
        req.request(`${this.origin}${path}`, {
          method: method,
          header: {
            'Authorization': `Bearer ${this.token}`,
            'Content-Type': 'application/json',
            'Accept': 'application/json'
          },
          extraData: body,
          expectDataType: http.HttpDataType.STRING,
          usingCache: false,
          maxRedirects: 0,
          connectTimeout: 8000,
          readTimeout: timeoutMs,
          maxLimit: 16 * 1024 * 1024
        }).then(resolve).catch(reject);
      });
    } catch {
      throw new ServerRequestError('network', 0, '无法连接归知服务端，请检查网络或服务地址；离线内容不受影响');
    } finally {
      clearTimeout(timer);
      try { req.destroy(); } catch {}
      this.active = this.active.filter((item: http.HttpRequest): boolean => item !== req);
    }

    const status = res.responseCode;
    const raw = typeof res.result === 'string' ? res.result : '';
    if (status < 200 || status >= 300) {
      let msg = '';
      if (raw) {
        try {
          const errObj = JSON.parse(raw) as ServerErrorBody;
          if (typeof errObj.error === 'string') msg = errObj.error;
        } catch {}
      }
      throw classifyServerHttpError(status, msg);
    }
    try {
      return JSON.parse(raw) as T;
    } catch {
      throw new ServerRequestError('server', status, '服务端返回了无法解析的响应格式');
    }
  }

  checkAuth(): Promise<AuthMeResult> {
    return this.requestJson<AuthMeResult>('/api/auth/me', http.RequestMethod.GET, '', 10000);
  }

  rpc<T>(channel: string, args: Object[]): Promise<T> {
    if (!/^[A-Za-z][A-Za-z0-9]*:[A-Za-z][A-Za-z0-9]*$/.test(channel)) {
      return Promise.reject(new ServerRequestError('client', 400, '无效的服务端频道名'));
    }
    return this.requestJson<T>(`/api/rpc/${encodeURIComponent(channel)}`, http.RequestMethod.POST, JSON.stringify(args));
  }

  syncItemsPage(since: number, after: string = '', limit: number = 200): Promise<SyncItemsResponse> {
    const q = `type=items&since=${Math.max(0, Math.floor(since))}&limit=${limit}${after ? `&after=${encodeURIComponent(after)}` : ''}`;
    return this.requestJson<SyncItemsResponse>(`/api/sync/changes?${q}`, http.RequestMethod.GET);
  }

  syncWikiPage(since: number, after: string = '', limit: number = 200): Promise<SyncWikiResponse> {
    const q = `type=wiki&since=${Math.max(0, Math.floor(since))}&limit=${limit}${after ? `&after=${encodeURIComponent(after)}` : ''}`;
    return this.requestJson<SyncWikiResponse>(`/api/sync/changes?${q}`, http.RequestMethod.GET);
  }

  enqueueImport(inputs: ImportEnqueueInput[]): Promise<ImportTaskReceipt[]> {
    return this.rpc<ImportTaskReceipt[]>('import:enqueue', [inputs]);
  }

  createManualNote(note: ManualNoteInput): Promise<SyncItem> {
    return this.rpc<SyncItem>('knowledge:create', [note]);
  }

  updateItem(id: string, patch: ItemUpdatePatch): Promise<SyncItem> {
    return this.rpc<SyncItem>('knowledge:update', [id, patch]);
  }

  moveToTrash(id: string): Promise<Object> {
    return this.rpc<Object>('knowledge:moveToTrash', [[id]]);
  }

  submitClientPayload(payload: ClientPayloadRequest): Promise<ClientPayloadResponse> {
    return this.requestJson<ClientPayloadResponse>(
      '/api/capture/client-payload',
      http.RequestMethod.POST,
      JSON.stringify(payload),
      45000
    );
  }

  ask(body: AskRequestBody): Promise<AskResponse> {
    return this.requestJson<AskResponse>(
      '/api/ask',
      http.RequestMethod.POST,
      JSON.stringify(body),
      120000
    );
  }

  listImports(pageSize: number = 8): Promise<ServerImportPage> {
    const query: ImportListQuery = { origin: 'all', status: 'all', pageSize: pageSize };
    return this.rpc<ServerImportPage>('import:list', [query]);
  }

  retryImport(taskId: string): Promise<Object> {
    return this.rpc<Object>('import:retry', [taskId]);
  }

  getThemedReading(itemId: string, sourceKind: string = 'body'): Promise<ThemedReadingResponse> {
    const query: ThemedReadingQuery = { itemId: itemId, sourceKind: sourceKind };
    return this.rpc<ThemedReadingResponse>('themedReading:get', [query]);
  }
}
