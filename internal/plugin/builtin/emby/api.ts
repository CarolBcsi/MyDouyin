// Core Emby API client, URL normalization, persistent state, and transactional auth.

declare const host: {
  config(): { baseUrl?: string; proxyUrl?: string; direct?: boolean };
  kvGet(key: string): string | undefined;
  kvSet(key: string, val: string | null): void;
  secretGet(key: string): string | undefined;
  secretSet(key: string, val: string | null): void;
  secretDelete(key: string): void;
  configuredOrigins(): string[];
  setConfiguredOrigins(origins: string[]): void;
  setPendingOrigins(origins: string[]): void;
  clearPendingOrigins(): void;
  cacheGet(key: string, lock?: boolean): string;
  cacheSet(key: string, val: string): void;
  randomHex(n?: number): string;
  sha256Hex(s: string): string;
  nowMillis(): number;
};

export const PLUGIN_VERSION = "0.1.4";
export const TICKS_PER_SECOND = 10_000_000;
export const DEFAULT_DANMU_API = "https://api.dandanplay.net";
export const DEFAULT_TMDB_API = "https://api.themoviedb.org";

export const KV_DEVICE_ID = "device_id";
export const KV_ACTIVE_CONN = "active_conn";
export const KV_DRAFT_CONN = "draft_conn";
export const KV_LIBRARIES = "libraries";
export const KV_PREFS = "prefs";
export const KV_USERS = "users";

export const SEC_ACTIVE_TOKEN = "active_token";
export const SEC_ACTIVE_PASSWORD = "active_password";
export const SEC_ACTIVE_API_KEY = "active_api_key";
export const SEC_DRAFT_PASSWORD = "draft_password";
export const SEC_DRAFT_API_KEY = "draft_api_key";
export const SEC_TMDB_KEY = "tmdb_key";

export type AuthMode = "password" | "apikey";
export type PlayStrategy = "direct_first" | "transcode_first";

export interface ActiveConnection {
  serverUrl: string;
  origin: string;
  apiPrefix: string; // "/emby" or ""
  authMode: AuthMode;
  username: string;
  userId: string;
  userName: string;
  apiUserId: string;
  serverId: string;
  serverName: string;
  serverVersion: string;
}

export interface DraftConnection {
  serverUrl?: string;
  authMode?: AuthMode;
  username?: string;
  apiUserId?: string;
}

export interface EmbyLibraryPref {
  id: string;
  name: string;
  collectionType: string;
  enabled: boolean;
}

export interface EmbyUserSummary {
  id: string;
  name: string;
  isAdmin: boolean;
  isDisabled: boolean;
}

export interface EmbyPrefs {
  danmuEnabled: boolean;
  danmuApi: string;
  tmdbApiBase: string;
  playStrategy: PlayStrategy;
  maxBitrate: string;
  audioLang: string;
  subLang: string;
}

export interface EmbyPublicSystemInfo {
  Id?: string;
  ServerName?: string;
  Version?: string;
  LocalAddress?: string;
}

export interface EmbyUserPolicy {
  IsAdministrator?: boolean;
  IsDisabled?: boolean;
}

export interface EmbyUser {
  Id: string;
  Name: string;
  Policy?: EmbyUserPolicy;
}

export interface EmbyUserData {
  PlaybackPositionTicks?: number;
  PlayedPercentage?: number;
  PlayCount?: number;
  IsFavorite?: boolean;
  Played?: boolean;
  UnplayedItemCount?: number;
}

export interface EmbyPerson {
  Id?: string;
  Name: string;
  Role?: string;
  Type?: string;
}

export interface EmbyMediaStream {
  Index: number;
  Type: string; // "Video" | "Audio" | "Subtitle"
  Codec?: string;
  Language?: string;
  Title?: string;
  DisplayTitle?: string;
  DisplayLanguage?: string;
  Width?: number;
  Height?: number;
  BitRate?: number;
  Channels?: number;
  ChannelLayout?: string;
  VideoRange?: string;
  VideoRangeType?: string;
  IsDefault?: boolean;
  IsForced?: boolean;
  IsExternal?: boolean;
  DeliveryMethod?: string;
  DeliveryUrl?: string;
  Profile?: string;
}

export interface EmbyMediaSource {
  Id: string;
  Name?: string;
  Container?: string;
  Path?: string;
  Bitrate?: number;
  RunTimeTicks?: number;
  Size?: number;
  SupportsDirectPlay?: boolean;
  SupportsDirectStream?: boolean;
  SupportsTranscoding?: boolean;
  TranscodingUrl?: string;
  MediaStreams?: EmbyMediaStream[];
}

export interface EmbyItem {
  Id: string;
  Name: string;
  OriginalTitle?: string;
  Type?: string; // "Movie" | "Series" | "Season" | "Episode" | "BoxSet" | "CollectionFolder"
  CollectionType?: string;
  Overview?: string;
  ProductionYear?: number;
  PremiereDate?: string;
  CommunityRating?: number;
  OfficialRating?: string;
  Genres?: string[];
  ProductionLocations?: string[];
  People?: EmbyPerson[];
  ProviderIds?: Record<string, string>;
  ImageTags?: Record<string, string>;
  BackdropImageTags?: string[];
  ParentBackdropItemId?: string;
  ParentBackdropImageTags?: string[];
  ParentThumbItemId?: string;
  ParentThumbImageTag?: string;
  SeriesId?: string;
  SeriesName?: string;
  SeriesPrimaryImageTag?: string;
  SeasonId?: string;
  SeasonName?: string;
  IndexNumber?: number;
  ParentIndexNumber?: number;
  RunTimeTicks?: number;
  ChildCount?: number;
  RecursiveItemCount?: number;
  UserData?: EmbyUserData;
  MediaSources?: EmbyMediaSource[];
  MediaStreams?: EmbyMediaStream[];
}

export interface EmbyItemsResponse {
  Items?: EmbyItem[];
  TotalRecordCount?: number;
  StartIndex?: number;
}

export interface EmbyPlaybackInfoResponse {
  MediaSources?: EmbyMediaSource[];
  PlaySessionId?: string;
  ErrorCode?: string;
}

export function defaultPrefs(): EmbyPrefs {
  return {
    danmuEnabled: true,
    danmuApi: "",
    tmdbApiBase: "",
    playStrategy: "direct_first",
    maxBitrate: "0",
    audioLang: "zh",
    subLang: "zh-Hans",
  };
}

export function parseJSON<T>(raw: string | undefined | null): T | null {
  if (!raw) return null;
  try {
    return JSON.parse(raw) as T;
  } catch {
    return null;
  }
}

export function getOrCreateDeviceId(): string {
  const existing = (host.kvGet(KV_DEVICE_ID) || "").trim();
  if (existing) return existing;
  const hex = host.randomHex(16);
  const formatted =
    hex.length >= 32
      ? `${hex.slice(0, 8)}-${hex.slice(8, 12)}-4${hex.slice(13, 16)}-a${hex.slice(17, 20)}-${hex.slice(20, 32)}`
      : hex || "mydouyin-emby-device";
  host.kvSet(KV_DEVICE_ID, formatted);
  return formatted;
}

export function normalizeBaseUrl(raw: string): { baseUrl: string; origin: string } {
  let s = (raw || "").trim();
  if (!s) {
    throw new Error("请输入服务器地址");
  }
  if (!/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//.test(s)) {
    s = "http://" + s;
  }
  let u: URL;
  try {
    u = new URL(s);
  } catch {
    throw new Error(`服务器地址格式无效：${raw}`);
  }
  const scheme = u.protocol.toLowerCase();
  if (scheme !== "http:" && scheme !== "https:") {
    throw new Error(`仅支持 HTTP/HTTPS 地址（收到 ${u.protocol}）`);
  }
  if (!u.hostname) {
    throw new Error(`服务器地址缺少主机名：${raw}`);
  }
  if (u.username || u.password) {
    throw new Error("服务器地址不能包含内嵌用户名或密码，请在下方表单填写");
  }
  const port = u.port && !((scheme === "http:" && u.port === "80") || (scheme === "https:" && u.port === "443"))
    ? `:${u.port}`
    : "";
  const hostPart = u.hostname.includes(":") && !u.hostname.startsWith("[") ? `[${u.hostname}]` : u.hostname.toLowerCase();
  const origin = `${scheme}//${hostPart}${port}`;
  const cleanPath = (u.pathname || "").replace(/\/+$/, "");
  const baseUrl = cleanPath ? `${origin}${cleanPath}` : origin;
  return { baseUrl, origin };
}

export function extractOrigin(raw: string): string {
  const trimmed = (raw || "").trim();
  if (!trimmed) return "";
  try {
    return normalizeBaseUrl(trimmed).origin;
  } catch {
    return "";
  }
}

export function buildEmbyHeaders(token?: string, extra?: Record<string, string>): Record<string, string> {
  const deviceId = getOrCreateDeviceId();
  let auth = `MediaBrowser Client="MyDouyin", Device="MyDouyin", DeviceId="${deviceId}", Version="${PLUGIN_VERSION}"`;
  if (token) {
    auth += `, Token="${token}"`;
  }
  const headers: Record<string, string> = {
    Accept: "application/json",
    "X-Emby-Authorization": auth,
  };
  if (token) {
    headers["X-Emby-Token"] = token;
  }
  if (extra) {
    for (const [k, v] of Object.entries(extra)) {
      headers[k] = v;
    }
  }
  return headers;
}

export function getActiveConn(): ActiveConnection | null {
  const conn = parseJSON<ActiveConnection>(host.kvGet(KV_ACTIVE_CONN));
  if (!conn || !conn.serverUrl || !conn.userId) return null;
  const token = getActiveToken();
  if (!token) return null;
  return conn;
}

export function setActiveConn(conn: ActiveConnection | null): void {
  if (!conn) {
    host.kvSet(KV_ACTIVE_CONN, null);
    return;
  }
  host.kvSet(KV_ACTIVE_CONN, JSON.stringify(conn));
}

export function getDraftConn(): DraftConnection {
  return parseJSON<DraftConnection>(host.kvGet(KV_DRAFT_CONN)) || {};
}

export function setDraftConn(draft: DraftConnection | null): void {
  if (!draft || Object.keys(draft).length === 0) {
    host.kvSet(KV_DRAFT_CONN, null);
    return;
  }
  host.kvSet(KV_DRAFT_CONN, JSON.stringify(draft));
}

export function getLibraries(): EmbyLibraryPref[] {
  const list = parseJSON<EmbyLibraryPref[]>(host.kvGet(KV_LIBRARIES));
  return Array.isArray(list) ? list : [];
}

export function setLibraries(libs: EmbyLibraryPref[] | null): void {
  if (!libs || libs.length === 0) {
    host.kvSet(KV_LIBRARIES, null);
    return;
  }
  host.kvSet(KV_LIBRARIES, JSON.stringify(libs));
}

export function getCachedUsers(): EmbyUserSummary[] {
  const list = parseJSON<EmbyUserSummary[]>(host.kvGet(KV_USERS));
  return Array.isArray(list) ? list : [];
}

export function setCachedUsers(users: EmbyUserSummary[] | null): void {
  if (!users || users.length === 0) {
    host.kvSet(KV_USERS, null);
    return;
  }
  host.kvSet(KV_USERS, JSON.stringify(users));
}

export function getPrefs(): EmbyPrefs {
  const saved = parseJSON<Partial<EmbyPrefs>>(host.kvGet(KV_PREFS)) || {};
  const def = defaultPrefs();
  return {
    danmuEnabled: typeof saved.danmuEnabled === "boolean" ? saved.danmuEnabled : def.danmuEnabled,
    danmuApi: typeof saved.danmuApi === "string" ? saved.danmuApi.trim() : def.danmuApi,
    tmdbApiBase: typeof saved.tmdbApiBase === "string" ? saved.tmdbApiBase.trim() : def.tmdbApiBase,
    playStrategy: saved.playStrategy === "transcode_first" ? "transcode_first" : "direct_first",
    maxBitrate: typeof saved.maxBitrate === "string" && saved.maxBitrate ? saved.maxBitrate : def.maxBitrate,
    audioLang: typeof saved.audioLang === "string" && saved.audioLang ? saved.audioLang : def.audioLang,
    subLang: typeof saved.subLang === "string" && saved.subLang ? saved.subLang : def.subLang,
  };
}

export function setPrefs(prefs: EmbyPrefs): void {
  host.kvSet(KV_PREFS, JSON.stringify(prefs));
}

export function getActiveToken(): string {
  return (host.secretGet(SEC_ACTIVE_TOKEN) || "").trim();
}

export function computeDesiredOrigins(conn: ActiveConnection | null, prefs: EmbyPrefs): string[] {
  const origins: string[] = [];
  const pushUnique = (origin: string) => {
    if (origin && !origins.includes(origin)) {
      origins.push(origin);
    }
  };
  if (conn?.origin) {
    pushUnique(conn.origin);
  }
  if (prefs.danmuApi) {
    const o = extractOrigin(prefs.danmuApi);
    if (o) pushUnique(o);
  }
  if (prefs.tmdbApiBase) {
    const o = extractOrigin(prefs.tmdbApiBase);
    if (o) pushUnique(o);
  }
  return origins;
}

export function syncConfiguredOrigins(connOverride?: ActiveConnection | null, prefsOverride?: EmbyPrefs): void {
  const conn = connOverride !== undefined ? connOverride : getActiveConn();
  const prefs = prefsOverride !== undefined ? prefsOverride : getPrefs();
  const origins = computeDesiredOrigins(conn, prefs);
  host.setConfiguredOrigins(origins);
}

export function disconnectAll(): void {
  setActiveConn(null);
  setDraftConn(null);
  setLibraries(null);
  setCachedUsers(null);
  host.secretDelete(SEC_ACTIVE_TOKEN);
  host.secretDelete(SEC_ACTIVE_PASSWORD);
  host.secretDelete(SEC_ACTIVE_API_KEY);
  host.secretDelete(SEC_DRAFT_PASSWORD);
  host.secretDelete(SEC_DRAFT_API_KEY);
  host.cacheSet("", "");
  syncConfiguredOrigins(null, getPrefs());
}

export function apiRoot(conn: ActiveConnection): string {
  return `${conn.serverUrl}${conn.apiPrefix}`;
}

export function buildApiUrl(conn: ActiveConnection, path: string, query?: Record<string, string | number | boolean | undefined>): string {
  const cleanPath = path.startsWith("/") ? path : "/" + path;
  let full = `${apiRoot(conn)}${cleanPath}`;
  if (query) {
    const params = new URLSearchParams();
    for (const [k, v] of Object.entries(query)) {
      if (v === undefined || v === null || v === "") continue;
      params.set(k, String(v));
    }
    const qs = params.toString();
    if (qs) {
      full += (full.includes("?") ? "&" : "?") + qs;
    }
  }
  return full;
}

export async function embyFetchJson<T>(
  url: string,
  opts?: { method?: string; token?: string; body?: unknown; headers?: Record<string, string> },
): Promise<{ status: number; ok: boolean; data: T | null; rawText: string }> {
  const method = opts?.method || "GET";
  const extraHeaders: Record<string, string> = { ...(opts?.headers || {}) };
  let bodyStr: string | undefined;
  if (opts?.body !== undefined) {
    extraHeaders["Content-Type"] = "application/json";
    bodyStr = JSON.stringify(opts.body);
  }
  const resp = await fetch(url, {
    method,
    headers: buildEmbyHeaders(opts?.token, extraHeaders),
    body: bodyStr,
  });
  const rawText = await resp.text();
  let data: T | null = null;
  if (rawText) {
    try {
      data = JSON.parse(rawText) as T;
    } catch {
      data = null;
    }
  }
  return { status: resp.status, ok: resp.ok, data, rawText };
}

export async function embyRequest<T>(
  conn: ActiveConnection,
  path: string,
  opts?: {
    method?: string;
    query?: Record<string, string | number | boolean | undefined>;
    body?: unknown;
  },
): Promise<T> {
  const token = getActiveToken();
  if (!token) {
    throw new Error("Emby 尚未连接，请先在设置中配置服务器与凭证");
  }
  const url = buildApiUrl(conn, path, opts?.query);
  const res = await embyFetchJson<T>(url, {
    method: opts?.method || "GET",
    token,
    body: opts?.body,
  });
  if (!res.ok) {
    if (res.status === 401 || res.status === 403) {
      throw new Error(`Emby 认证已失效（HTTP ${res.status}），请在设置中重新验证连接`);
    }
    throw new Error(`Emby 请求失败（HTTP ${res.status}）`);
  }
  return (res.data ?? ({} as T)) as T;
}

export async function embyPostNoContent(
  conn: ActiveConnection,
  path: string,
  opts?: { method?: string; query?: Record<string, string | number | boolean | undefined>; body?: unknown },
): Promise<void> {
  const token = getActiveToken();
  if (!token) return;
  const url = buildApiUrl(conn, path, opts?.query);
  const extraHeaders: Record<string, string> = {};
  let bodyStr: string | undefined;
  if (opts?.body !== undefined) {
    extraHeaders["Content-Type"] = "application/json";
    bodyStr = JSON.stringify(opts.body);
  }
  const resp = await fetch(url, {
    method: opts?.method || "POST",
    headers: buildEmbyHeaders(token, extraHeaders),
    body: bodyStr,
  });
  if (!resp.ok && resp.status !== 204) {
    throw new Error(`Emby 操作失败（HTTP ${resp.status}）`);
  }
}

export async function probeServerInfo(baseUrl: string): Promise<{ apiPrefix: string; info: EmbyPublicSystemInfo }> {
  const lower = baseUrl.toLowerCase();
  const candidates = lower.endsWith("/emby") ? [""] : ["/emby", ""];
  let lastStatus = 0;
  let lastNetworkErr = "";

  for (const prefix of candidates) {
    const url = `${baseUrl}${prefix}/System/Info/Public`;
    try {
      const res = await embyFetchJson<EmbyPublicSystemInfo>(url, { method: "GET" });
      if (res.ok && res.data && (res.data.ServerName || res.data.Id || res.data.Version)) {
        return { apiPrefix: prefix, info: res.data };
      }
      lastStatus = res.status;
    } catch (e: unknown) {
      lastNetworkErr = e instanceof Error ? e.message : String(e || "网络不可达");
    }
  }

  if (lastStatus > 0) {
    throw new Error(`无法识别 Emby 服务器（HTTP ${lastStatus}），请确认地址与反代路径是否正确`);
  }
  throw new Error(`无法连接到 Emby 服务器：${lastNetworkErr || "请检查地址、端口或网络连通性"}`);
}

export async function fetchUserViews(
  baseUrl: string,
  apiPrefix: string,
  userId: string,
  token: string,
): Promise<EmbyLibraryPref[]> {
  const url = `${baseUrl}${apiPrefix}/Users/${encodeURIComponent(userId)}/Views`;
  const res = await embyFetchJson<EmbyItemsResponse>(url, { method: "GET", token });
  if (!res.ok) {
    throw new Error(`读取媒体库列表失败（HTTP ${res.status}）`);
  }
  const items = Array.isArray(res.data?.Items) ? res.data!.Items! : [];
  const prevById = new Map<string, boolean>();
  for (const lib of getLibraries()) {
    prevById.set(lib.id, lib.enabled);
  }
  return items
    .filter((it) => it && it.Id && it.Name)
    .map((it) => ({
      id: it.Id,
      name: it.Name,
      collectionType: (it.CollectionType || "").toLowerCase(),
      enabled: prevById.has(it.Id) ? Boolean(prevById.get(it.Id)) : true,
    }));
}

// savedCredentials is what a password or key field left blank stands for. A
// secret goes only to the server it was entered for, never to another one.
export function savedCredentials(serverUrl: string, username: string): { password: string; apiKey: string } {
  const target = extractOrigin(serverUrl);
  const active = getActiveConn();
  const draftUrl = getDraftConn().serverUrl ?? active?.serverUrl ?? "";
  const drafted = !draftUrl || extractOrigin(draftUrl) === target;
  const current = active?.origin === target ? active : null;
  return {
    password:
      (drafted && host.secretGet(SEC_DRAFT_PASSWORD)) ||
      (current?.authMode === "password" && current.username === username && host.secretGet(SEC_ACTIVE_PASSWORD)) ||
      "",
    apiKey:
      (drafted && host.secretGet(SEC_DRAFT_API_KEY)) ||
      (current?.authMode === "apikey" && host.secretGet(SEC_ACTIVE_API_KEY)) ||
      "",
  };
}

// dropDraftSecretsForOtherServer forgets what was typed for the server the form
// named until now.
export function dropDraftSecretsForOtherServer(nextUrl: string): void {
  const prev = getDraftConn().serverUrl ?? getActiveConn()?.serverUrl ?? "";
  if (prev && extractOrigin(prev) !== extractOrigin(nextUrl)) {
    host.secretDelete(SEC_DRAFT_PASSWORD);
    host.secretDelete(SEC_DRAFT_API_KEY);
  }
}

export interface TestAndSaveInput {
  server_url?: string;
  serverUrl?: string;
  auth_mode?: string;
  authMode?: string;
  username?: string;
  password?: string;
  api_key?: string;
  apiKey?: string;
  api_user_id?: string;
  apiUserId?: string;
}

export async function testAndSaveConnection(payload: TestAndSaveInput): Promise<{
  conn: ActiveConnection;
  libraries: EmbyLibraryPref[];
  message: string;
}> {
  const draft = getDraftConn();
  const active = getActiveConn();

  const rawUrl = (payload.server_url ?? payload.serverUrl ?? draft.serverUrl ?? active?.serverUrl ?? "").trim();
  const rawMode = (payload.auth_mode ?? payload.authMode ?? draft.authMode ?? active?.authMode ?? "password").trim().toLowerCase();
  const authMode: AuthMode = rawMode === "apikey" ? "apikey" : "password";

  const username = (payload.username ?? draft.username ?? active?.username ?? "").trim();
  const apiUserIdInput = (payload.api_user_id ?? payload.apiUserId ?? draft.apiUserId ?? active?.apiUserId ?? "").trim();

  const saved = savedCredentials(rawUrl, username);
  const effectivePassword = payload.password || saved.password;
  const effectiveApiKey = payload.api_key || payload.apiKey || saved.apiKey;

  const { baseUrl, origin } = normalizeBaseUrl(rawUrl);

  if (authMode === "password" && !username) {
    throw new Error("请输入 Emby 用户名");
  }
  if (authMode === "apikey" && !effectiveApiKey) {
    throw new Error("请输入 Emby API 密钥");
  }

  // Authorize candidate origin strictly in memory for this verification attempt.
  host.setPendingOrigins([origin]);
  try {
    const { apiPrefix, info } = await probeServerInfo(baseUrl);
    const serverName = (info.ServerName || "Emby").trim();
    const serverVersion = (info.Version || "").trim();
    const serverId = (info.Id || "").trim();

    let accessToken = "";
    let userId = "";
    let userName = "";
    let fetchedUsers: EmbyUserSummary[] | null = null;

    if (authMode === "password") {
      const authUrl = `${baseUrl}${apiPrefix}/Users/AuthenticateByName`;
      let authRes: { status: number; ok: boolean; data: { AccessToken?: string; User?: EmbyUser } | null; rawText: string };
      try {
        authRes = await embyFetchJson<{ AccessToken?: string; User?: EmbyUser }>(authUrl, {
          method: "POST",
          body: { Username: username, Pw: effectivePassword },
        });
      } catch (e: unknown) {
        const msg = e instanceof Error ? e.message : String(e || "网络错误");
        throw new Error(`账号密码登录请求失败：${msg}`);
      }
      if (!authRes.ok) {
        if (authRes.status === 401 || authRes.status === 403) {
          throw new Error(`用户名或密码错误（HTTP ${authRes.status}）`);
        }
        throw new Error(`账号密码登录失败（HTTP ${authRes.status}）`);
      }
      accessToken = (authRes.data?.AccessToken || "").trim();
      userId = (authRes.data?.User?.Id || "").trim();
      userName = (authRes.data?.User?.Name || username).trim();
      if (!accessToken || !userId) {
        throw new Error("登录响应缺少 AccessToken 或用户 ID");
      }
    } else {
      const usersUrl = `${baseUrl}${apiPrefix}/Users`;
      let usersRes: { status: number; ok: boolean; data: EmbyUser[] | null; rawText: string };
      try {
        usersRes = await embyFetchJson<EmbyUser[]>(usersUrl, {
          method: "GET",
          token: effectiveApiKey,
        });
      } catch (e: unknown) {
        const msg = e instanceof Error ? e.message : String(e || "网络错误");
        throw new Error(`API 密钥验证失败：${msg}`);
      }
      if (!usersRes.ok) {
        if (usersRes.status === 401 || usersRes.status === 403) {
          throw new Error(`API 密钥无效或无权限（HTTP ${usersRes.status}）`);
        }
        throw new Error(`获取 Emby 用户列表失败（HTTP ${usersRes.status}）`);
      }
      const rawUsers = Array.isArray(usersRes.data) ? usersRes.data : [];
      fetchedUsers = rawUsers
        .filter((u) => u && u.Id)
        .map((u) => ({
          id: u.Id,
          name: u.Name || u.Id,
          isAdmin: Boolean(u.Policy?.IsAdministrator),
          isDisabled: Boolean(u.Policy?.IsDisabled),
        }));

      let chosen: EmbyUserSummary | undefined;
      if (apiUserIdInput) {
        chosen = fetchedUsers.find(
          (u) => u.id === apiUserIdInput || u.name.toLowerCase() === apiUserIdInput.toLowerCase(),
        );
        if (!chosen) {
          throw new Error(`指定的用户「${apiUserIdInput}」不存在于该 Emby 服务器`);
        }
      } else {
        chosen =
          fetchedUsers.find((u) => !u.isDisabled && u.isAdmin) ||
          fetchedUsers.find((u) => !u.isDisabled) ||
          fetchedUsers[0];
      }
      if (!chosen) {
        throw new Error("Emby 服务器未返回可用用户");
      }
      accessToken = effectiveApiKey;
      userId = chosen.id;
      userName = chosen.name;
    }

    const libraries = await fetchUserViews(baseUrl, apiPrefix, userId, accessToken);

    const committed: ActiveConnection = {
      serverUrl: baseUrl,
      origin,
      apiPrefix,
      authMode,
      username: authMode === "password" ? username : "",
      userId,
      userName,
      apiUserId: authMode === "apikey" ? apiUserIdInput || userId : "",
      serverId,
      serverName,
      serverVersion,
    };

    // Transactionally commit origins first so host authorization is guaranteed valid.
    syncConfiguredOrigins(committed, getPrefs());

    host.secretSet(SEC_ACTIVE_TOKEN, accessToken);
    // Only what this connection signed in with stays saved.
    host.secretSet(SEC_ACTIVE_PASSWORD, authMode === "password" && effectivePassword ? effectivePassword : null);
    host.secretSet(SEC_ACTIVE_API_KEY, authMode === "apikey" ? effectiveApiKey : null);
    host.secretDelete(SEC_DRAFT_PASSWORD);
    host.secretDelete(SEC_DRAFT_API_KEY);

    setActiveConn(committed);
    setDraftConn(null);
    setLibraries(libraries);
    if (fetchedUsers) {
      setCachedUsers(fetchedUsers);
    }
    host.cacheSet("", "");

    const verLabel = serverVersion ? ` (${serverVersion})` : "";
    return {
      conn: committed,
      libraries,
      message: `已连接：Emby ${serverName}${verLabel} · ${userName}`,
    };
  } finally {
    host.clearPendingOrigins();
  }
}

export function ticksToSec(ticks?: number): number {
  if (!ticks || !Number.isFinite(ticks) || ticks <= 0) return 0;
  return Math.round((ticks / TICKS_PER_SECOND) * 100) / 100;
}

export function calcProgressPercent(ud?: EmbyUserData, runTimeTicks?: number): number {
  if (!ud) return 0;
  if (typeof ud.PlayedPercentage === "number" && Number.isFinite(ud.PlayedPercentage) && ud.PlayedPercentage > 0) {
    return Math.min(100, Math.max(0, Math.round(ud.PlayedPercentage * 10) / 10));
  }
  const pos = ud.PlaybackPositionTicks || 0;
  const dur = runTimeTicks || 0;
  if (pos > 0 && dur > 0) {
    return Math.min(100, Math.max(0, Math.round((pos / dur) * 1000) / 10));
  }
  return 0;
}

export function pad2(n: number): string {
  const v = Math.max(0, Math.trunc(n));
  return v < 10 ? `0${v}` : String(v);
}

export function formatEpisodeCode(seasonNum?: number, epNum?: number): string {
  if (seasonNum !== undefined && epNum !== undefined && epNum > 0) {
    return `S${pad2(seasonNum)}E${pad2(epNum)}`;
  }
  if (epNum !== undefined && epNum > 0) {
    return `E${pad2(epNum)}`;
  }
  return "";
}

export function embyImageUrl(
  conn: ActiveConnection,
  itemId: string,
  imageType: "Primary" | "Backdrop" | "Thumb",
  tag?: string,
  maxWidth?: number,
): string {
  const token = getActiveToken();
  const query: Record<string, string | number | undefined> = {
    quality: 90,
    maxWidth: maxWidth || (imageType === "Primary" ? 600 : 1280),
    tag: tag || undefined,
    api_key: token || undefined,
  };
  return buildApiUrl(conn, `/Items/${encodeURIComponent(itemId)}/Images/${imageType}`, query);
}

export function primaryPosterUrl(conn: ActiveConnection, item: EmbyItem): string {
  if (item.ImageTags?.Primary) {
    return embyImageUrl(conn, item.Id, "Primary", item.ImageTags.Primary, 600);
  }
  if (item.Type === "Episode" && item.SeriesId && item.SeriesPrimaryImageTag) {
    return embyImageUrl(conn, item.SeriesId, "Primary", item.SeriesPrimaryImageTag, 600);
  }
  if (item.ImageTags?.Thumb) {
    return embyImageUrl(conn, item.Id, "Thumb", item.ImageTags.Thumb, 800);
  }
  if (item.BackdropImageTags && item.BackdropImageTags.length > 0) {
    return embyImageUrl(conn, item.Id, "Backdrop", item.BackdropImageTags[0], 1280);
  }
  return "";
}

export function backdropUrl(conn: ActiveConnection, item: EmbyItem): string {
  if (item.BackdropImageTags && item.BackdropImageTags.length > 0) {
    return embyImageUrl(conn, item.Id, "Backdrop", item.BackdropImageTags[0], 1280);
  }
  if (item.ParentBackdropItemId && item.ParentBackdropImageTags && item.ParentBackdropImageTags.length > 0) {
    return embyImageUrl(conn, item.ParentBackdropItemId, "Backdrop", item.ParentBackdropImageTags[0], 1280);
  }
  if (item.ImageTags?.Thumb) {
    return embyImageUrl(conn, item.Id, "Thumb", item.ImageTags.Thumb, 1280);
  }
  if (item.ParentThumbItemId && item.ParentThumbImageTag) {
    return embyImageUrl(conn, item.ParentThumbItemId, "Thumb", item.ParentThumbImageTag, 1280);
  }
  return "";
}

export function landscapeThumbUrl(conn: ActiveConnection, item: EmbyItem): string {
  if (item.ImageTags?.Thumb) {
    return embyImageUrl(conn, item.Id, "Thumb", item.ImageTags.Thumb, 960);
  }
  if (item.BackdropImageTags && item.BackdropImageTags.length > 0) {
    return embyImageUrl(conn, item.Id, "Backdrop", item.BackdropImageTags[0], 960);
  }
  if (item.ParentThumbItemId && item.ParentThumbImageTag) {
    return embyImageUrl(conn, item.ParentThumbItemId, "Thumb", item.ParentThumbImageTag, 960);
  }
  if (item.ParentBackdropItemId && item.ParentBackdropImageTags && item.ParentBackdropImageTags.length > 0) {
    return embyImageUrl(conn, item.ParentBackdropItemId, "Backdrop", item.ParentBackdropImageTags[0], 960);
  }
  if (item.ImageTags?.Primary) {
    return embyImageUrl(conn, item.Id, "Primary", item.ImageTags.Primary, 800);
  }
  return "";
}

export function cacheItemSummary(item: EmbyItem): void {
  if (!item || !item.Id) return;
  try {
    host.cacheSet("item:" + item.Id, JSON.stringify(item));
  } catch {
    // ignore cache serialization errors
  }
}

export function getCachedItemSummary(itemId: string): EmbyItem | null {
  if (!itemId) return null;
  return parseJSON<EmbyItem>(host.cacheGet("item:" + itemId));
}
