// Core Jellyfin API client, URL normalization, persistent state, Quick Connect, and transactional auth.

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

export const PLUGIN_VERSION = "0.1.1";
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
export const SEC_QC_SECRET = "qc_secret";
export const SEC_TMDB_KEY = "tmdb_key";

export type AuthMode = "password" | "apikey" | "quickconnect";
export type PlayStrategy = "direct_first" | "transcode_first";
export type UserRouteKind = "views" | "resume" | "latest" | "items" | "item" | "favorite" | "played";

export interface ActiveConnection {
  serverUrl: string;
  origin: string;
  apiPrefix: string; // "" or "/jellyfin"
  authMode: AuthMode;
  username: string;
  userId: string;
  userName: string;
  apiUserId: string;
  serverId: string;
  serverName: string;
  serverVersion: string;
  useLegacyUserRoutes: boolean;
}

export interface DraftConnection {
  serverUrl?: string;
  authMode?: AuthMode;
  username?: string;
  apiUserId?: string;
  quickConnectCode?: string;
  quickConnectServerUrl?: string;
}

export interface JellyfinLibraryPref {
  id: string;
  name: string;
  collectionType: string;
  enabled: boolean;
}

export interface JellyfinUserSummary {
  id: string;
  name: string;
  isAdmin: boolean;
  isDisabled: boolean;
}

export interface JellyfinPrefs {
  danmuEnabled: boolean;
  danmuApi: string;
  tmdbApiBase: string;
  playStrategy: PlayStrategy;
  maxBitrate: string;
  audioLang: string;
  subLang: string;
}

export interface JellyfinPublicSystemInfo {
  Id?: string;
  ServerName?: string;
  Version?: string;
  LocalAddress?: string;
}

export interface JellyfinQuickConnectResult {
  Secret?: string;
  Code?: string;
  DeviceId?: string;
  Authenticated?: boolean;
}

export interface JellyfinUserPolicy {
  IsAdministrator?: boolean;
  IsDisabled?: boolean;
}

export interface JellyfinUser {
  Id: string;
  Name: string;
  Policy?: JellyfinUserPolicy;
}

export interface JellyfinUserData {
  PlaybackPositionTicks?: number;
  PlayedPercentage?: number;
  PlayCount?: number;
  IsFavorite?: boolean;
  Played?: boolean;
  UnplayedItemCount?: number;
}

export interface JellyfinPerson {
  Id?: string;
  Name: string;
  Role?: string;
  Type?: string;
}

export interface JellyfinMediaStream {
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

export interface JellyfinMediaSource {
  Id: string;
  Name?: string;
  Container?: string;
  Path?: string;
  ETag?: string;
  Bitrate?: number;
  RunTimeTicks?: number;
  Size?: number;
  SupportsDirectPlay?: boolean;
  SupportsDirectStream?: boolean;
  SupportsTranscoding?: boolean;
  TranscodingUrl?: string;
  MediaStreams?: JellyfinMediaStream[];
}

export interface JellyfinItem {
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
  People?: JellyfinPerson[];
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
  UserData?: JellyfinUserData;
  MediaSources?: JellyfinMediaSource[];
  MediaStreams?: JellyfinMediaStream[];
}

export interface JellyfinItemsResponse {
  Items?: JellyfinItem[];
  TotalRecordCount?: number;
  StartIndex?: number;
}

export interface JellyfinPlaybackInfoResponse {
  MediaSources?: JellyfinMediaSource[];
  PlaySessionId?: string;
  ErrorCode?: string;
}

export function normalizeAuthMode(raw?: string): AuthMode {
  const mode = (raw || "").trim().toLowerCase();
  if (mode === "apikey") return "apikey";
  if (mode === "quickconnect") return "quickconnect";
  return "password";
}

export function defaultPrefs(): JellyfinPrefs {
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
      : hex || "mydouyin-jellyfin-device";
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
  const port =
    u.port && !((scheme === "http:" && u.port === "80") || (scheme === "https:" && u.port === "443"))
      ? `:${u.port}`
      : "";
  const hostPart =
    u.hostname.includes(":") && !u.hostname.startsWith("[") ? `[${u.hostname}]` : u.hostname.toLowerCase();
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

export function buildJellyfinHeaders(token?: string, extra?: Record<string, string>): Record<string, string> {
  const deviceId = getOrCreateDeviceId();
  let auth = `MediaBrowser Client="MyDouyin", Device="MyDouyin", DeviceId="${deviceId}", Version="${PLUGIN_VERSION}"`;
  if (token) {
    auth += `, Token="${token}"`;
  }
  const headers: Record<string, string> = {
    Accept: "application/json",
    Authorization: auth,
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

export function supportsModernUserRoutesByVersion(version?: string): boolean {
  const raw = (version || "").trim().replace(/^[vV]/, "");
  const m = /^(\d+)\.(\d+)/.exec(raw);
  if (!m) return true;
  const major = Number.parseInt(m[1], 10);
  const minor = Number.parseInt(m[2], 10);
  if (!Number.isFinite(major) || !Number.isFinite(minor)) return true;
  return major > 10 || (major === 10 && minor >= 9);
}

export function userRoute(
  conn: ActiveConnection,
  kind: UserRouteKind,
  itemId?: string,
  extraQuery?: Record<string, string | number | boolean | undefined>,
): { path: string; query: Record<string, string | number | boolean | undefined> } {
  const uid = encodeURIComponent(conn.userId);
  const id = encodeURIComponent(itemId || "");
  const legacy = Boolean(conn.useLegacyUserRoutes);
  const q: Record<string, string | number | boolean | undefined> = { ...(extraQuery || {}) };

  if (legacy) {
    switch (kind) {
      case "views":
        return { path: `/Users/${uid}/Views`, query: q };
      case "resume":
        return { path: `/Users/${uid}/Items/Resume`, query: q };
      case "latest":
        return { path: `/Users/${uid}/Items/Latest`, query: q };
      case "items":
        return { path: `/Users/${uid}/Items`, query: q };
      case "item":
        return { path: `/Users/${uid}/Items/${id}`, query: q };
      case "favorite":
        return { path: `/Users/${uid}/FavoriteItems/${id}`, query: q };
      case "played":
        return { path: `/Users/${uid}/PlayedItems/${id}`, query: q };
    }
  }

  q.userId = conn.userId;
  switch (kind) {
    case "views":
      return { path: "/UserViews", query: q };
    case "resume":
      return { path: "/UserItems/Resume", query: q };
    case "latest":
      return { path: "/Items/Latest", query: q };
    case "items":
      return { path: "/Items", query: q };
    case "item":
      return { path: `/Items/${id}`, query: q };
    case "favorite":
      return { path: `/UserFavoriteItems/${id}`, query: q };
    case "played":
      return { path: `/UserPlayedItems/${id}`, query: q };
  }
}

export function getActiveConn(): ActiveConnection | null {
  const conn = parseJSON<ActiveConnection>(host.kvGet(KV_ACTIVE_CONN));
  if (!conn || !conn.serverUrl || !conn.userId) return null;
  const token = getActiveToken();
  if (!token) return null;
  conn.useLegacyUserRoutes = Boolean(conn.useLegacyUserRoutes);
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

export function getLibraries(): JellyfinLibraryPref[] {
  const list = parseJSON<JellyfinLibraryPref[]>(host.kvGet(KV_LIBRARIES));
  return Array.isArray(list) ? list : [];
}

export function setLibraries(libs: JellyfinLibraryPref[] | null): void {
  if (!libs || libs.length === 0) {
    host.kvSet(KV_LIBRARIES, null);
    return;
  }
  host.kvSet(KV_LIBRARIES, JSON.stringify(libs));
}

export function getCachedUsers(): JellyfinUserSummary[] {
  const list = parseJSON<JellyfinUserSummary[]>(host.kvGet(KV_USERS));
  return Array.isArray(list) ? list : [];
}

export function setCachedUsers(users: JellyfinUserSummary[] | null): void {
  if (!users || users.length === 0) {
    host.kvSet(KV_USERS, null);
    return;
  }
  host.kvSet(KV_USERS, JSON.stringify(users));
}

export function getPrefs(): JellyfinPrefs {
  const saved = parseJSON<Partial<JellyfinPrefs>>(host.kvGet(KV_PREFS)) || {};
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

export function setPrefs(prefs: JellyfinPrefs): void {
  host.kvSet(KV_PREFS, JSON.stringify(prefs));
}

export function getActiveToken(): string {
  return (host.secretGet(SEC_ACTIVE_TOKEN) || "").trim();
}

export function computeDesiredOrigins(conn: ActiveConnection | null, prefs: JellyfinPrefs): string[] {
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

export function syncConfiguredOrigins(connOverride?: ActiveConnection | null, prefsOverride?: JellyfinPrefs): void {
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
  host.secretDelete(SEC_QC_SECRET);
  host.cacheSet("", "");
  syncConfiguredOrigins(null, getPrefs());
}

export function apiRoot(conn: ActiveConnection): string {
  return `${conn.serverUrl}${conn.apiPrefix}`;
}

export function buildApiUrl(
  conn: ActiveConnection,
  path: string,
  query?: Record<string, string | number | boolean | undefined>,
): string {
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

export async function jellyfinFetchJson<T>(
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
    headers: buildJellyfinHeaders(opts?.token, extraHeaders),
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

export async function jellyfinRequest<T>(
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
    throw new Error("Jellyfin 尚未连接，请先在设置中配置服务器与凭证");
  }
  const url = buildApiUrl(conn, path, opts?.query);
  const res = await jellyfinFetchJson<T>(url, {
    method: opts?.method || "GET",
    token,
    body: opts?.body,
  });
  if (!res.ok) {
    if (res.status === 401 || res.status === 403) {
      throw new Error(`Jellyfin 认证已失效（HTTP ${res.status}），请在设置中重新验证连接`);
    }
    throw new Error(`Jellyfin 请求失败（HTTP ${res.status}）`);
  }
  return (res.data ?? ({} as T)) as T;
}

export async function jellyfinPostNoContent(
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
    headers: buildJellyfinHeaders(token, extraHeaders),
    body: bodyStr,
  });
  if (!resp.ok && resp.status !== 204) {
    throw new Error(`Jellyfin 操作失败（HTTP ${resp.status}）`);
  }
}

export async function probeServerInfo(baseUrl: string): Promise<{ apiPrefix: string; info: JellyfinPublicSystemInfo }> {
  const lower = baseUrl.toLowerCase();
  const candidates = lower.endsWith("/jellyfin") ? [""] : ["", "/jellyfin"];
  let lastStatus = 0;
  let lastNetworkErr = "";

  for (const prefix of candidates) {
    const url = `${baseUrl}${prefix}/System/Info/Public`;
    try {
      const res = await jellyfinFetchJson<JellyfinPublicSystemInfo>(url, { method: "GET" });
      if (res.ok && res.data && (res.data.ServerName || res.data.Id || res.data.Version)) {
        return { apiPrefix: prefix, info: res.data };
      }
      lastStatus = res.status;
    } catch (e: unknown) {
      lastNetworkErr = e instanceof Error ? e.message : String(e || "网络不可达");
    }
  }

  if (lastStatus > 0) {
    throw new Error(`无法识别 Jellyfin 服务器（HTTP ${lastStatus}），请确认地址与反代路径是否正确`);
  }
  throw new Error(`无法连接到 Jellyfin 服务器：${lastNetworkErr || "请检查地址、端口或网络连通性"}`);
}

// Libraries of nothing to watch: their albums and books can't be played here.
const UNPLAYABLE_LIBRARIES = ["music", "books"];

function mapViewsToLibraryPrefs(items: JellyfinItem[]): JellyfinLibraryPref[] {
  const prevById = new Map<string, boolean>();
  for (const lib of getLibraries()) {
    prevById.set(lib.id, lib.enabled);
  }
  return items
    .filter((it) => it && it.Id && it.Name && !UNPLAYABLE_LIBRARIES.includes((it.CollectionType || "").toLowerCase()))
    .map((it) => ({
      id: it.Id,
      name: it.Name,
      collectionType: (it.CollectionType || "").toLowerCase(),
      enabled: prevById.has(it.Id) ? Boolean(prevById.get(it.Id)) : true,
    }));
}

export async function fetchUserViewsWithRouteProbe(
  baseUrl: string,
  apiPrefix: string,
  userId: string,
  token: string,
  serverVersion: string,
): Promise<{ libraries: JellyfinLibraryPref[]; useLegacyUserRoutes: boolean }> {
  if (supportsModernUserRoutesByVersion(serverVersion)) {
    const modernUrl = `${baseUrl}${apiPrefix}/UserViews?userId=${encodeURIComponent(userId)}`;
    const modernRes = await jellyfinFetchJson<JellyfinItemsResponse>(modernUrl, { method: "GET", token });
    if (modernRes.ok) {
      const items = Array.isArray(modernRes.data?.Items) ? modernRes.data!.Items! : [];
      return { libraries: mapViewsToLibraryPrefs(items), useLegacyUserRoutes: false };
    }
    if (modernRes.status !== 404) {
      throw new Error(`读取媒体库列表失败（HTTP ${modernRes.status}）`);
    }
  }

  const legacyUrl = `${baseUrl}${apiPrefix}/Users/${encodeURIComponent(userId)}/Views`;
  const legacyRes = await jellyfinFetchJson<JellyfinItemsResponse>(legacyUrl, { method: "GET", token });
  if (!legacyRes.ok) {
    throw new Error(`读取媒体库列表失败（HTTP ${legacyRes.status}）`);
  }
  const items = Array.isArray(legacyRes.data?.Items) ? legacyRes.data!.Items! : [];
  return { libraries: mapViewsToLibraryPrefs(items), useLegacyUserRoutes: true };
}

export async function fetchUserViews(conn: ActiveConnection): Promise<JellyfinLibraryPref[]> {
  const route = userRoute(conn, "views");
  const resp = await jellyfinRequest<JellyfinItemsResponse>(conn, route.path, { query: route.query });
  const items = Array.isArray(resp?.Items) ? resp.Items : [];
  return mapViewsToLibraryPrefs(items);
}

export async function initiateQuickConnect(rawUrlInput?: string): Promise<{ code: string; message: string }> {
  const draft = getDraftConn();
  const active = getActiveConn();
  const rawUrl = (rawUrlInput ?? draft.serverUrl ?? active?.serverUrl ?? "").trim();
  const { baseUrl, origin } = normalizeBaseUrl(rawUrl);

  host.setPendingOrigins([origin]);
  try {
    const { apiPrefix } = await probeServerInfo(baseUrl);
    const enabledUrl = `${baseUrl}${apiPrefix}/QuickConnect/Enabled`;
    let enabledRes: { status: number; ok: boolean; data: boolean | null; rawText: string };
    try {
      enabledRes = await jellyfinFetchJson<boolean>(enabledUrl, { method: "GET" });
    } catch (e: unknown) {
      const msg = e instanceof Error ? e.message : String(e || "网络错误");
      throw new Error(`检查 Quick Connect 状态失败：${msg}`);
    }
    const isEnabled =
      enabledRes.ok && (enabledRes.data === true || enabledRes.rawText.trim().toLowerCase() === "true");
    if (!isEnabled) {
      throw new Error("该 Jellyfin 服务器未启用 Quick Connect，请在控制台开启或改用账号密码登录");
    }

    const initUrl = `${baseUrl}${apiPrefix}/QuickConnect/Initiate`;
    let initRes: { status: number; ok: boolean; data: JellyfinQuickConnectResult | null; rawText: string };
    try {
      initRes = await jellyfinFetchJson<JellyfinQuickConnectResult>(initUrl, { method: "POST" });
      // 10.8 has it as a GET only.
      if (initRes.status === 405) {
        initRes = await jellyfinFetchJson<JellyfinQuickConnectResult>(initUrl, { method: "GET" });
      }
    } catch (e: unknown) {
      const msg = e instanceof Error ? e.message : String(e || "网络错误");
      throw new Error(`发起 Quick Connect 授权请求失败：${msg}`);
    }
    if (!initRes.ok) {
      throw new Error(`发起 Quick Connect 授权失败（HTTP ${initRes.status}）`);
    }
    const secret = (initRes.data?.Secret || "").trim();
    const code = (initRes.data?.Code || "").trim();
    if (!secret || !code) {
      throw new Error("Quick Connect 响应缺少授权码或 Secret");
    }

    // Store Secret strictly in 0600 secret storage, never in KV or settingsSchema.
    host.secretSet(SEC_QC_SECRET, secret);
    const nextDraft: DraftConnection = {
      ...draft,
      serverUrl: baseUrl,
      authMode: "quickconnect",
      quickConnectCode: code,
      quickConnectServerUrl: baseUrl,
    };
    setDraftConn(nextDraft);

    return {
      code,
      message: `Quick Connect 授权码：${code}，请在 Jellyfin 中确认后再点击「测试并保存连接」`,
    };
  } finally {
    host.clearPendingOrigins();
  }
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
  libraries: JellyfinLibraryPref[];
  message: string;
}> {
  const draft = getDraftConn();
  const active = getActiveConn();

  const rawUrl = (payload.server_url ?? payload.serverUrl ?? draft.serverUrl ?? active?.serverUrl ?? "").trim();
  const rawMode = (payload.auth_mode ?? payload.authMode ?? draft.authMode ?? active?.authMode ?? "password").trim();
  const authMode: AuthMode = normalizeAuthMode(rawMode);

  const username = (payload.username ?? draft.username ?? active?.username ?? "").trim();
  const apiUserIdInput = (payload.api_user_id ?? payload.apiUserId ?? draft.apiUserId ?? active?.apiUserId ?? "").trim();

  const saved = savedCredentials(rawUrl, username);
  const effectivePassword = payload.password || saved.password;
  const effectiveApiKey = payload.api_key || payload.apiKey || saved.apiKey;

  const qcSecret = (host.secretGet(SEC_QC_SECRET) || "").trim();

  const { baseUrl, origin } = normalizeBaseUrl(rawUrl);

  if (authMode === "password" && !username) {
    throw new Error("请输入 Jellyfin 用户名");
  }
  if (authMode === "apikey" && !effectiveApiKey) {
    throw new Error("请输入 Jellyfin API 密钥");
  }
  if (authMode === "quickconnect") {
    if (!qcSecret) {
      throw new Error("请先点击「获取授权码」生成 Quick Connect 授权码，并在 Jellyfin 中确认");
    }
    if (draft.quickConnectServerUrl && draft.quickConnectServerUrl !== baseUrl) {
      throw new Error("服务器地址已变更，请重新获取 Quick Connect 授权码");
    }
  }

  // Authorize candidate origin strictly in memory for this verification attempt.
  host.setPendingOrigins([origin]);
  try {
    const { apiPrefix, info } = await probeServerInfo(baseUrl);
    const serverName = (info.ServerName || "Jellyfin").trim();
    const serverVersion = (info.Version || "").trim();
    const serverId = (info.Id || "").trim();

    let accessToken = "";
    let userId = "";
    let userName = "";
    let fetchedUsers: JellyfinUserSummary[] | null = null;

    if (authMode === "password") {
      const authUrl = `${baseUrl}${apiPrefix}/Users/AuthenticateByName`;
      let authRes: { status: number; ok: boolean; data: { AccessToken?: string; User?: JellyfinUser } | null; rawText: string };
      try {
        authRes = await jellyfinFetchJson<{ AccessToken?: string; User?: JellyfinUser }>(authUrl, {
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
    } else if (authMode === "quickconnect") {
      const authUrl = `${baseUrl}${apiPrefix}/Users/AuthenticateWithQuickConnect`;
      let authRes: { status: number; ok: boolean; data: { AccessToken?: string; User?: JellyfinUser } | null; rawText: string };
      try {
        authRes = await jellyfinFetchJson<{ AccessToken?: string; User?: JellyfinUser }>(authUrl, {
          method: "POST",
          body: { Secret: qcSecret },
        });
      } catch (e: unknown) {
        const msg = e instanceof Error ? e.message : String(e || "网络错误");
        throw new Error(`Quick Connect 登录请求失败：${msg}`);
      }
      if (!authRes.ok) {
        if (authRes.status === 401 || authRes.status === 403 || authRes.status === 404) {
          throw new Error(`Quick Connect 尚未被授权或已过期，请在 Jellyfin 中确认后重试（HTTP ${authRes.status}）`);
        }
        throw new Error(`Quick Connect 登录失败（HTTP ${authRes.status}）`);
      }
      accessToken = (authRes.data?.AccessToken || "").trim();
      userId = (authRes.data?.User?.Id || "").trim();
      userName = (authRes.data?.User?.Name || userId).trim();
      if (!accessToken || !userId) {
        throw new Error("Quick Connect 登录响应缺少 AccessToken 或用户 ID");
      }
    } else {
      const usersUrl = `${baseUrl}${apiPrefix}/Users`;
      let usersRes: { status: number; ok: boolean; data: JellyfinUser[] | null; rawText: string };
      try {
        usersRes = await jellyfinFetchJson<JellyfinUser[]>(usersUrl, {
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
        throw new Error(`获取 Jellyfin 用户列表失败（HTTP ${usersRes.status}）`);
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

      let chosen: JellyfinUserSummary | undefined;
      if (apiUserIdInput) {
        chosen = fetchedUsers.find(
          (u) => u.id === apiUserIdInput || u.name.toLowerCase() === apiUserIdInput.toLowerCase(),
        );
        if (!chosen) {
          throw new Error(`指定的用户「${apiUserIdInput}」不存在于该 Jellyfin 服务器`);
        }
      } else {
        chosen =
          fetchedUsers.find((u) => !u.isDisabled && u.isAdmin) ||
          fetchedUsers.find((u) => !u.isDisabled) ||
          fetchedUsers[0];
      }
      if (!chosen) {
        throw new Error("Jellyfin 服务器未返回可用用户");
      }
      accessToken = effectiveApiKey;
      userId = chosen.id;
      userName = chosen.name;
    }

    const { libraries, useLegacyUserRoutes } = await fetchUserViewsWithRouteProbe(
      baseUrl,
      apiPrefix,
      userId,
      accessToken,
      serverVersion,
    );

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
      useLegacyUserRoutes,
    };

    // Transactionally commit origins first so host authorization is guaranteed valid.
    syncConfiguredOrigins(committed, getPrefs());

    host.secretSet(SEC_ACTIVE_TOKEN, accessToken);
    // Only what this connection signed in with stays saved.
    host.secretSet(SEC_ACTIVE_PASSWORD, authMode === "password" && effectivePassword ? effectivePassword : null);
    host.secretSet(SEC_ACTIVE_API_KEY, authMode === "apikey" ? effectiveApiKey : null);
    host.secretDelete(SEC_DRAFT_PASSWORD);
    host.secretDelete(SEC_DRAFT_API_KEY);
    host.secretDelete(SEC_QC_SECRET);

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
      message: `已连接：Jellyfin ${serverName}${verLabel} · ${userName}`,
    };
  } finally {
    host.clearPendingOrigins();
  }
}

export function ticksToSec(ticks?: number): number {
  if (!ticks || !Number.isFinite(ticks) || ticks <= 0) return 0;
  return Math.round((ticks / TICKS_PER_SECOND) * 100) / 100;
}

export function calcProgressPercent(ud?: JellyfinUserData, runTimeTicks?: number): number {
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

export function jellyfinImageUrl(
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

export function primaryPosterUrl(conn: ActiveConnection, item: JellyfinItem): string {
  if (item.ImageTags?.Primary) {
    return jellyfinImageUrl(conn, item.Id, "Primary", item.ImageTags.Primary, 600);
  }
  if (item.Type === "Episode" && item.SeriesId && item.SeriesPrimaryImageTag) {
    return jellyfinImageUrl(conn, item.SeriesId, "Primary", item.SeriesPrimaryImageTag, 600);
  }
  if (item.ImageTags?.Thumb) {
    return jellyfinImageUrl(conn, item.Id, "Thumb", item.ImageTags.Thumb, 800);
  }
  if (item.BackdropImageTags && item.BackdropImageTags.length > 0) {
    return jellyfinImageUrl(conn, item.Id, "Backdrop", item.BackdropImageTags[0], 1280);
  }
  return "";
}

export function backdropUrl(conn: ActiveConnection, item: JellyfinItem): string {
  if (item.BackdropImageTags && item.BackdropImageTags.length > 0) {
    return jellyfinImageUrl(conn, item.Id, "Backdrop", item.BackdropImageTags[0], 1280);
  }
  if (item.ParentBackdropItemId && item.ParentBackdropImageTags && item.ParentBackdropImageTags.length > 0) {
    return jellyfinImageUrl(conn, item.ParentBackdropItemId, "Backdrop", item.ParentBackdropImageTags[0], 1280);
  }
  if (item.ImageTags?.Thumb) {
    return jellyfinImageUrl(conn, item.Id, "Thumb", item.ImageTags.Thumb, 1280);
  }
  if (item.ParentThumbItemId && item.ParentThumbImageTag) {
    return jellyfinImageUrl(conn, item.ParentThumbItemId, "Thumb", item.ParentThumbImageTag, 1280);
  }
  return "";
}

export function landscapeThumbUrl(conn: ActiveConnection, item: JellyfinItem): string {
  if (item.ImageTags?.Thumb) {
    return jellyfinImageUrl(conn, item.Id, "Thumb", item.ImageTags.Thumb, 960);
  }
  if (item.BackdropImageTags && item.BackdropImageTags.length > 0) {
    return jellyfinImageUrl(conn, item.Id, "Backdrop", item.BackdropImageTags[0], 960);
  }
  if (item.ParentThumbItemId && item.ParentThumbImageTag) {
    return jellyfinImageUrl(conn, item.ParentThumbItemId, "Thumb", item.ParentThumbImageTag, 960);
  }
  if (item.ParentBackdropItemId && item.ParentBackdropImageTags && item.ParentBackdropImageTags.length > 0) {
    return jellyfinImageUrl(conn, item.ParentBackdropItemId, "Backdrop", item.ParentBackdropImageTags[0], 960);
  }
  if (item.ImageTags?.Primary) {
    return jellyfinImageUrl(conn, item.Id, "Primary", item.ImageTags.Primary, 800);
  }
  return "";
}

export function cacheItemSummary(item: JellyfinItem): void {
  if (!item || !item.Id) return;
  try {
    host.cacheSet("item:" + item.Id, JSON.stringify(item));
  } catch {
    // ignore cache serialization errors
  }
}

export function getCachedItemSummary(itemId: string): JellyfinItem | null {
  if (!itemId) return null;
  return parseJSON<JellyfinItem>(host.cacheGet("item:" + itemId));
}
