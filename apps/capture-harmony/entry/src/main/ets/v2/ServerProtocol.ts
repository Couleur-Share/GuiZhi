// 归知 2.0 服务端直连协议与鉴权纯逻辑（M2-1）：零系统依赖，ArkTS 与 Node 单测共用。

export class ServerConnection {
  origin: string = '';
  token: string = '';
  deviceName: string = '';
  deviceId: string = '';
}

export interface AuthMeResult {
  ok: boolean;
  authenticated: boolean;
  kind: string;
  version: string;
  deviceId?: string;
  masterKeyConfigured?: boolean;
}

export type ServerErrorKind = 'auth' | 'network' | 'rate_limit' | 'client' | 'server';

export class ServerRequestError extends Error {
  readonly kind: ServerErrorKind;
  readonly status: number;

  constructor(kind: ServerErrorKind, status: number, message: string) {
    super(message);
    this.kind = kind;
    this.status = status;
  }
}

export function normalizeServerOrigin(raw: string): string {
  const trimmed = raw.trim().replace(/\/+$/, '');
  const match = /^(https):\/\/([a-z0-9.-]+(?::[0-9]{1,5})?)$/i.exec(trimmed);
  if (!match) {
    throw new Error('服务地址必须是有效的 HTTPS 域名（如 https://guizhi.couleurapp.com）');
  }
  const hostPort = match[2].toLowerCase();
  const colon = hostPort.lastIndexOf(':');
  const host = colon >= 0 ? hostPort.slice(0, colon) : hostPort;
  if (!host || host.startsWith('.') || host.endsWith('.') || host.includes('..')) {
    throw new Error('服务地址的主机名格式无效');
  }
  if (colon >= 0) {
    const port = Number(hostPort.slice(colon + 1));
    if (!Number.isInteger(port) || port < 1 || port > 65535) {
      throw new Error('服务地址的端口号无效');
    }
  }
  return `https://${hostPort}`;
}

export function validateBearerToken(raw: string): string {
  const token = raw.trim();
  if (token.length < 12 || token.length > 512) {
    throw new Error('访问令牌长度无效，请检查是否完整复制');
  }
  if (/[\s\r\n]/.test(token)) {
    throw new Error('访问令牌不能包含空格或换行');
  }
  return token;
}

function decodeQueryValue(value: string): string {
  try {
    return decodeURIComponent(value.replace(/\+/g, ' '));
  } catch {
    throw new Error('连接二维码编码损坏，请重新生成');
  }
}

function parseQueryPairs(query: string): Map<string, string> {
  const map = new Map<string, string>();
  const parts = query.split('&');
  for (let i = 0; i < parts.length; i++) {
    const part = parts[i];
    if (!part) continue;
    const eq = part.indexOf('=');
    if (eq <= 0) continue;
    const key = decodeQueryValue(part.slice(0, eq)).trim();
    const val = decodeQueryValue(part.slice(eq + 1)).trim();
    if (key) map.set(key, val);
  }
  return map;
}

// 解析扫码或粘贴的连接凭据，支持三种格式：
// 1. guizhi://connect?url=https://...&token=...&name=...
// 2. https://guizhi.example.com/#connect&token=...&name=...
// 3. {"origin":"https://...","token":"...","deviceName":"..."}
export function parseServerPairingCode(raw: string): ServerConnection {
  const text = raw.trim();
  if (!text) throw new Error('请扫描归知 Web 设置页的连接二维码或粘贴连接链接');

  const conn = new ServerConnection();
  if (text.startsWith('{')) {
    let parsed: Record<string, string>;
    try {
      parsed = JSON.parse(text) as Record<string, string>;
    } catch {
      throw new Error('连接配置 JSON 格式不正确');
    }
    const rawOrigin = typeof parsed['origin'] === 'string'
      ? parsed['origin']
      : (typeof parsed['url'] === 'string' ? parsed['url'] : '');
    const rawToken = typeof parsed['token'] === 'string' ? parsed['token'] : '';
    const rawName = typeof parsed['deviceName'] === 'string'
      ? parsed['deviceName']
      : (typeof parsed['name'] === 'string' ? parsed['name'] : '');
    conn.origin = normalizeServerOrigin(rawOrigin);
    conn.token = validateBearerToken(rawToken);
    conn.deviceName = rawName.trim().slice(0, 60);
    return conn;
  }

  if (/^guizhi:\/\/connect\?/i.test(text)) {
    const query = text.slice(text.indexOf('?') + 1);
    const params = parseQueryPairs(query);
    const rawOrigin = params.get('url') || params.get('origin') || '';
    const rawToken = params.get('token') || '';
    const rawName = params.get('name') || params.get('deviceName') || '';
    conn.origin = normalizeServerOrigin(rawOrigin);
    conn.token = validateBearerToken(rawToken);
    conn.deviceName = rawName.trim().slice(0, 60);
    return conn;
  }

  const hashIndex = text.indexOf('#');
  if (hashIndex > 0 && /^https:\/\//i.test(text)) {
    const base = text.slice(0, hashIndex);
    const params = parseQueryPairs(text.slice(hashIndex + 1));
    const rawToken = params.get('token') || '';
    const rawName = params.get('name') || params.get('deviceName') || '';
    conn.origin = normalizeServerOrigin(base);
    conn.token = validateBearerToken(rawToken);
    conn.deviceName = rawName.trim().slice(0, 60);
    return conn;
  }

  throw new Error('无法识别的连接码；请扫描归知 2.0 连接二维码，或手动填写服务地址与令牌');
}

export function classifyServerHttpError(status: number, serverMessage: string): ServerRequestError {
  const detail = serverMessage.trim();
  if (status === 401) {
    return new ServerRequestError('auth', status, detail || '访问令牌无效或已被吊销，请重新连接服务端');
  }
  if (status === 403) {
    return new ServerRequestError('auth', status, detail || '当前设备令牌无权执行此操作');
  }
  if (status === 429) {
    return new ServerRequestError('rate_limit', status, detail || '请求过于频繁，请稍后重试');
  }
  if (status === 413) {
    return new ServerRequestError('client', status, detail || '提交内容超出服务端大小上限');
  }
  if (status >= 400 && status < 500) {
    return new ServerRequestError('client', status, detail || `服务端拒绝请求（HTTP ${status}）`);
  }
  return new ServerRequestError('server', status, detail || `服务端暂时异常（HTTP ${status}），请稍后重试`);
}
