import { asset } from '@kit.AssetStoreKit';
import { util } from '@kit.ArkTS';
import { BusinessError } from '@kit.BasicServicesKit';
import { ServerConnection, normalizeServerOrigin, validateBearerToken } from '../v2/ServerProtocol';

const ALIAS = new util.TextEncoder().encodeInto('guizhi.v2.server.connection.v1');

export class ServerCredentialStore {
  async load(): Promise<ServerConnection | undefined> {
    const query: asset.AssetMap = new Map();
    query.set(asset.Tag.ALIAS, ALIAS);
    query.set(asset.Tag.RETURN_TYPE, asset.ReturnType.ALL);
    let rows: asset.AssetMap[];
    try {
      rows = await asset.query(query);
    } catch (error) {
      if ((error as BusinessError).code === asset.ErrorCode.NOT_FOUND) return undefined;
      throw new Error('无法读取系统安全存储，请解锁手机后重试');
    }
    if (rows.length === 0) return undefined;
    const bytes = rows[0].get(asset.Tag.SECRET) as Uint8Array;
    let parsed: ServerConnection;
    try {
      parsed = JSON.parse(new util.TextDecoder().decodeToString(bytes)) as ServerConnection;
    } catch {
      throw new Error('服务端连接凭据已损坏，请清除本机连接后重新配对');
    }
    const conn = new ServerConnection();
    conn.origin = normalizeServerOrigin(parsed.origin || '');
    conn.token = validateBearerToken(parsed.token || '');
    conn.deviceName = (parsed.deviceName || '').trim().slice(0, 60);
    conn.deviceId = (parsed.deviceId || '').trim();
    return conn;
  }

  async save(connection: ServerConnection): Promise<void> {
    const clean = new ServerConnection();
    clean.origin = normalizeServerOrigin(connection.origin);
    clean.token = validateBearerToken(connection.token);
    clean.deviceName = (connection.deviceName || '').trim().slice(0, 60);
    clean.deviceId = (connection.deviceId || '').trim();
    const attributes: asset.AssetMap = new Map();
    attributes.set(asset.Tag.ALIAS, ALIAS);
    attributes.set(asset.Tag.SECRET, new util.TextEncoder().encodeInto(JSON.stringify(clean)));
    attributes.set(asset.Tag.ACCESSIBILITY, asset.Accessibility.DEVICE_UNLOCKED);
    attributes.set(asset.Tag.SYNC_TYPE, asset.SyncType.NEVER);
    attributes.set(asset.Tag.CONFLICT_RESOLUTION, asset.ConflictResolution.OVERWRITE);
    try {
      await asset.add(attributes);
    } catch {
      throw new Error('系统安全存储写入失败，未保存连接凭据；请解锁手机后重试');
    }
  }

  async clear(): Promise<void> {
    const query: asset.AssetMap = new Map();
    query.set(asset.Tag.ALIAS, ALIAS);
    try {
      await asset.remove(query);
    } catch (error) {
      if ((error as BusinessError).code !== asset.ErrorCode.NOT_FOUND) {
        throw new Error('未能清除本机服务端凭据，请重试');
      }
    }
  }
}
