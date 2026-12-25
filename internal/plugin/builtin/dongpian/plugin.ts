import { DanmakuWork, normalizeDanmuSource, sourceDanmaku } from "./danmu.ts";

declare const host: {
  config(): { baseUrl: string; proxyUrl: string; direct: boolean; hevcAudioProbe?: boolean };
  hmacSHA256Hex(secret: string, message: string): string;
  sha256Hex(message: string): string;
  md5Hex(message: string): string;
  randomHex(numBytes: number): string;
  nowMillis(): number;
  kvGet(key: string): string | undefined;
  kvSet(key: string, value: string | null | undefined): void;
  getCookieHeader(rawUrl: string): string;
  importCookie(rawCookie: string, targetUrl?: string): void;
  clearCookies(): void;
};

export interface CatalogCard {
  id: string;
  work_id?: string;
  title: string;
  content_kind?: string;
  year?: number;
  area?: string;
  language?: string;
  genres?: string[];
  actors?: string[];
  directors?: string[];
  poster_url?: string;
  backdrop_url?: string;
  remarks?: string;
  description?: string;
  heat_value?: number;
  score?: string;
  playable?: boolean;
}

export interface FeedSection {
  id: string;
  type?: string;
  title: string;
  subtitle?: string;
  cards: CatalogCard[];
}

export interface HomeFeed {
  sections: FeedSection[];
  next_cursor?: string;
  has_more?: boolean;
}

export interface BrowseQuery {
  query?: string;
  kind?: string;
  genre?: string;
  area?: string;
  year?: string;
  sort?: string;
  page?: number;
  limit?: number;
  filters?: Record<string, string>;
}

export interface BrowsePage {
  cards: CatalogCard[];
  page: number;
  has_more: boolean;
}

export interface Suggestion {
  label: string;
  subtitle?: string;
  variant_id?: string;
  playable?: boolean;
}

export interface PlaybackEntry {
  episode_id: string;
  token: string;
  display_name?: string;
  episode_number?: number;
  provider_id?: string;
  play_from?: string;
  resolve_required?: boolean;
}

export interface ShortDramaItem {
  card: CatalogCard;
  playback_entry: PlaybackEntry;
}

export interface ShortDramaFeed {
  items: ShortDramaItem[];
  next_cursor?: string;
  has_more?: boolean;
}

export interface CalendarDay {
  day: string;
  label: string;
  cards: CatalogCard[];
}

export interface SeasonVariant {
  id: string;
  title: string;
  season?: string;
  remarks?: string;
}

export interface WorkDetail {
  card: CatalogCard;
  description?: string;
  current_episode_count?: number;
  total_episode_count?: number;
  episode_progress_text?: string;
  variants?: SeasonVariant[];
}

export interface EpisodeItem {
  id: string;
  number: number;
  track?: string;
  key?: string;
  title: string;
  token: string;
  playback_count?: number;
}

export interface EpisodePage {
  episodes: EpisodeItem[];
  offset: number;
  limit: number;
  total_count: number;
  has_more: boolean;
}

export interface LineOption {
  id: string;
  provider_id: string;
  label: string;
  url: string;
  url_kind: string;
  resolve_required?: boolean;
  preference_weight?: number;
  quality?: string;
}

export interface EpisodeResolve {
  episode_id: string;
  episode_token: string;
  display_name?: string;
  episode_number?: number;
  prev_episode_token?: string;
  next_episode_token?: string;
  lines: LineOption[];
}

export interface ResolvedStream {
  stream_url: string;
  url_kind: string;
  provider_id?: string;
  label?: string;
  headers?: Record<string, string>;
  sniff_container_magic?: boolean;
  episode_id?: string;
  episode_token?: string;
  display_name?: string;
  next_episode_token?: string;
  lines?: LineOption[];
}

export interface DanmakuItem {
  time_ms: number;
  text: string;
  color: number;
  mode: number;
}

export interface AISearchResult {
  answer: string;
  cards: CatalogCard[];
}

export interface AuthInfo {
  signed_in: boolean;
  is_guest?: boolean;
  user_id?: string;
  nickname?: string;
  quota_used?: number;
  quota_max?: number;
}

const DEFAULT_BASE_URL = "https://www.dongpian.ai";
const DEFAULT_HMAC_SECRET = "8b9a908a05eac640e1ee06f52acaa741bfe4ba9e004eeffdbeb635e532e06666";
const SESSION_COOKIE_NAME = "ai_movie_session";
const AI_MODEL_NAME = "yingji/movie-agent";

const HEADER_SITE_HOST = "X-AI-Movie-Site-Host";
const HEADER_TIMESTAMP = "x-ai-movie-timestamp";
const HEADER_NONCE = "x-ai-movie-nonce";
const HEADER_SIGNATURE = "x-ai-movie-signature";
const HEADER_CLIENT_NAME = "x-ai-movie-client-name";
const HEADER_CLIENT_VERSION = "x-ai-movie-client-version";
const HEADER_PROTOCOL_VERSION = "x-ai-movie-protocol-version";

const DEFAULT_SITE_HOST = "www.dongpian.ai";
const DEFAULT_CLIENT_NAME = "movie-search-frontend";
const DEFAULT_CLIENT_VERSION = "1.0.0";
const DEFAULT_PROTOCOL_VERSION = "2026-07-05.library-v2.playback-v1";
const DEFAULT_USER_AGENT =
  "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36";

const DEFAULT_PAGE_LIMIT = 24;
const EPISODE_BATCH_LIMIT = 48;
const EPISODE_FETCH_CONCURRENCY = 4;
const MAX_ALL_EPISODES = 2000;
const MAX_OFFICIAL_RESOLVE_FAILURES = 3;
const DEAD_PROVIDER_TTL_MS = 5 * 60 * 1000;
const DEFAULT_DANMAKU_COLOR = 0xffffff;
const MAX_DANMAKU_WINDOWS = 64;
const DANMAKU_FETCH_CONCURRENCY = 3;
const DANMAKU_STALL_MS = 8000;
const DANMAKU_TRIES = 8;
const LEGACY_HOST_DANMAKU_CAP = 38000;
const KV_DANMU_SOURCE = "danmu_source";
const TS_PACKET_SIZE = 188;
const LEGACY_TS_SYNC_PEEK = 8192;
const EXTENDED_TS_SYNC_PEEK = 65536;
const LEGACY_TS_PROBE_MAX_BYTES = 131072;
const LEGACY_TS_PROBE_TIMEOUT_MS = 3000;
const DEMOTED_AD_SPLICE_PROVIDERS = new Set(["yyzy1080"]);

const MP3_RATES_V1 = [44100, 48000, 32000];
const MP3_RATES_V2 = [22050, 24000, 16000];
const MP3_RATES_V25 = [11025, 12000, 8000];
const MP3_BITRATE_L3_V1 = [0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0];
const MP3_BITRATE_L3_V2 = [0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0];
const MP3_BITRATE_L2_V1 = [0, 32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384, 0];
const MP3_BITRATE_L1_V1 = [0, 32, 64, 96, 128, 160, 192, 224, 256, 288, 320, 352, 384, 416, 448, 0];
const MP3_BITRATE_L1_V2 = [0, 32, 48, 56, 64, 80, 96, 112, 128, 144, 160, 176, 192, 224, 256, 0];

const IGNORED_COOKIE_ATTRS = new Set([
  "path",
  "domain",
  "expires",
  "max-age",
  "samesite",
  "httponly",
  "secure",
  "priority",
]);

function trimStr(v: unknown): string {
  return typeof v === "string" ? v.trim() : "";
}

function firstNonEmpty(...vals: Array<string | undefined | null>): string {
  for (const v of vals) {
    if (typeof v === "string") {
      const s = v.trim();
      if (s !== "") return s;
    }
  }
  return "";
}

function currentBaseURL(): string {
  const b = trimStr(host.config().baseUrl).replace(/\/+$/, "");
  return b || DEFAULT_BASE_URL;
}

function currentSecret(): string {
  const s = trimStr(host.kvGet("hmacSecret"));
  return s || DEFAULT_HMAC_SECRET;
}

function isAllRepeatHex(s: string): boolean {
  if (!s) return true;
  const first = s[0];
  for (let i = 1; i < s.length; i++) {
    if (s[i] !== first) return false;
  }
  return true;
}

function extractHMACSecretFromBundle(js: string): string {
  const idx = js.indexOf(HEADER_SIGNATURE);
  if (idx >= 0) {
    const slice = js.slice(Math.max(0, idx - 512), Math.min(js.length, idx + 1024));
    const near = /["']([0-9a-f]{64,68})["']/.exec(slice);
    if (near && near[1] && !isAllRepeatHex(near[1])) {
      return near[1];
    }
  }
  const re = /["']([0-9a-f]{64,68})["']/g;
  let m: RegExpExecArray | null;
  while ((m = re.exec(js)) !== null) {
    if (m[1] && !isAllRepeatHex(m[1])) {
      return m[1];
    }
  }
  return "";
}

async function refreshHMACSecret(base: string, failedSecret: string): Promise<string> {
  const cur = currentSecret();
  if (cur && cur !== failedSecret) {
    return cur;
  }

  const rootResp = await fetch(base + "/", {
    method: "GET",
    headers: { "User-Agent": DEFAULT_USER_AGENT },
  });
  if (!rootResp.ok) {
    throw new Error(`dongpian: bootstrap root HTTP ${rootResp.status}`);
  }
  const html = await rootResp.text();

  const candidates: string[] = [];
  const seen = new Set<string>();
  const collect = (re: RegExp) => {
    let m: RegExpExecArray | null;
    while ((m = re.exec(html)) !== null) {
      const ref = trimStr(m[1]);
      if (!ref) continue;
      try {
        const resolved = new URL(ref, base + "/").toString();
        if (!seen.has(resolved)) {
          seen.add(resolved);
          candidates.push(resolved);
        }
      } catch {
        // ignore invalid URL
      }
    }
  };
  collect(/(?:src|href)=["']([^"']*movie-card-runtime-[^"']*\.js[^"']*)["']/gi);
  collect(/(?:src|href)=["']([^"']*assets\/[^"']+\.js[^"']*)["']/gi);

  if (candidates.length === 0) {
    throw new Error("dongpian: no runtime JS bundle found in HTML shell");
  }
  const capped = candidates.slice(0, 6);
  for (const bundleURL of capped) {
    try {
      const resp = await fetch(bundleURL, {
        method: "GET",
        headers: { "User-Agent": DEFAULT_USER_AGENT },
      });
      if (!resp.ok) continue;
      const jsText = await resp.text();
      const secret = extractHMACSecretFromBundle(jsText);
      if (secret) {
        host.kvSet("hmacSecret", secret);
        return secret;
      }
    } catch {
      // try next bundle candidate
    }
  }
  throw new Error("dongpian: could not extract HMAC secret from runtime bundle");
}

function isInvalidSignatureResponse(status: number, bodyText: string): boolean {
  if (status !== 401) return false;
  if (bodyText.includes("invalid_request_signature")) return true;
  try {
    const parsed = JSON.parse(bodyText);
    return parsed?.error?.code === "invalid_request_signature";
  } catch {
    return false;
  }
}

function buildSignedHeaders(
  method: string,
  fullURL: string,
  secret: string,
  hasBody: boolean,
  extraHeaders?: Record<string, string>,
): Record<string, string> {
  const u = new URL(fullURL);
  const pathname = u.pathname || "/";
  const search = u.search || "";
  const ts = String(Math.trunc(host.nowMillis()));
  const nonce = host.randomHex(16);
  const canonical = `${method.toUpperCase()}\n${pathname}${search}\n${ts}\n${nonce}`;
  const sig = host.hmacSHA256Hex(secret, canonical);

  const headers: Record<string, string> = {
    "User-Agent": DEFAULT_USER_AGENT,
    Accept: "application/json",
    [HEADER_SITE_HOST]: DEFAULT_SITE_HOST,
    [HEADER_TIMESTAMP]: ts,
    [HEADER_NONCE]: nonce,
    [HEADER_SIGNATURE]: sig,
    [HEADER_CLIENT_NAME]: DEFAULT_CLIENT_NAME,
    [HEADER_CLIENT_VERSION]: DEFAULT_CLIENT_VERSION,
    [HEADER_PROTOCOL_VERSION]: DEFAULT_PROTOCOL_VERSION,
  };
  if (hasBody) {
    headers["Content-Type"] = "application/json";
  }
  const cookieHdr = host.getCookieHeader(fullURL);
  if (!cookieHdr) {
    const fallbackGuest = trimStr(host.kvGet("guest_session_token"));
    if (fallbackGuest) {
      headers["Cookie"] = `${SESSION_COOKIE_NAME}=${fallbackGuest}`;
    }
  }
  if (extraHeaders) {
    for (const [k, v] of Object.entries(extraHeaders)) {
      headers[k] = v;
    }
  }
  return headers;
}

interface SignedResponseResult {
  resp: Response;
  preReadErrorBody?: string;
}

async function openSignedStream(
  method: string,
  pathAndQuery: string,
  bodyText?: string,
  extraHeaders?: Record<string, string>,
): Promise<SignedResponseResult> {
  const base = currentBaseURL();
  const fullURL = base + pathAndQuery;
  const secret = currentSecret();
  const hasBody = bodyText !== undefined;

  const send = (sec: string) =>
    fetch(fullURL, {
      method,
      headers: buildSignedHeaders(method, fullURL, sec, hasBody, extraHeaders),
      body: bodyText,
    });

  const resp = await send(secret);
  if (resp.status === 401) {
    const errBody = await resp.text();
    if (isInvalidSignatureResponse(401, errBody)) {
      try {
        const rotated = await refreshHMACSecret(base, secret);
        if (rotated) {
          const resp2 = await send(rotated);
          return { resp: resp2 };
        }
      } catch {
        // return original 401 below
      }
    }
    return { resp, preReadErrorBody: errBody };
  }
  return { resp };
}

function parseAPIError(status: number, rawText: string): Error {
  try {
    const env = JSON.parse(rawText);
    if (typeof env?.error === "string" && env.error.trim() !== "") {
      return new Error(`dongpian: HTTP ${status}: ${env.error.trim()}`);
    }
    if (env?.error && typeof env.error === "object") {
      const msg = firstNonEmpty(env.error.message, env.error.code);
      if (msg) {
        return new Error(`dongpian: HTTP ${status}: ${msg}`);
      }
    }
    if (typeof env?.message === "string" && env.message.trim() !== "") {
      return new Error(`dongpian: HTTP ${status}: ${env.message.trim()}`);
    }
  } catch {
    // ignore JSON parse failure
  }
  return new Error(`dongpian: HTTP ${status}`);
}

function sleepMs(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

function isRetryableGatewayStatus(status: number): boolean {
  return status === 502 || status === 503 || status === 504;
}

async function doSignedRequestText(
  method: string,
  pathAndQuery: string,
  bodyText?: string,
  extraHeaders?: Record<string, string>,
): Promise<{ status: number; rawText: string }> {
  let { resp, preReadErrorBody } = await openSignedStream(method, pathAndQuery, bodyText, extraHeaders);
  let rawText = preReadErrorBody !== undefined ? preReadErrorBody : await resp.text();
  if (isRetryableGatewayStatus(resp.status)) {
    await sleepMs(250);
    const retry = await openSignedStream(method, pathAndQuery, bodyText, extraHeaders);
    resp = retry.resp;
    rawText = retry.preReadErrorBody !== undefined ? retry.preReadErrorBody : await retry.resp.text();
  }
  return { status: resp.status, rawText };
}

async function doSignedJSON<T = any>(method: string, pathAndQuery: string, payload?: unknown): Promise<T> {
  const bodyText = payload !== undefined ? JSON.stringify(payload) : undefined;
  const { status, rawText } = await doSignedRequestText(method, pathAndQuery, bodyText);
  if (status < 200 || status >= 300) {
    throw parseAPIError(status, rawText);
  }
  const trimmed = rawText.trim();
  if (!trimmed) {
    return {} as T;
  }
  return JSON.parse(trimmed) as T;
}

function compactStrings(list: unknown): string[] | undefined {
  if (!Array.isArray(list) || list.length === 0) return undefined;
  const out: string[] = [];
  for (const item of list) {
    const s = trimStr(item);
    if (s) out.push(s);
  }
  return out.length > 0 ? out : undefined;
}

function parseFlexibleInt(v: unknown): number {
  if (typeof v === "number" && Number.isFinite(v)) {
    return Math.trunc(v);
  }
  if (typeof v === "string") {
    const n = Number.parseInt(v.trim(), 10);
    return Number.isFinite(n) ? n : 0;
  }
  return 0;
}

function parseFlexibleFloat(v: unknown): number {
  if (typeof v === "number" && Number.isFinite(v)) {
    return v;
  }
  if (typeof v === "string") {
    const n = Number.parseFloat(v.trim());
    return Number.isFinite(n) ? n : 0;
  }
  return 0;
}

function parseFlexibleScore(v: unknown): string {
  if (v === null || v === undefined) return "";
  if (typeof v === "string") {
    const s = v.trim();
    if (s === "" || s === "0" || s === "0.0") return "";
    return s;
  }
  if (typeof v === "number" && Number.isFinite(v) && v > 0) {
    return v.toFixed(1);
  }
  return "";
}

function wireToCatalogCard(w: any): CatalogCard {
  if (!w || typeof w !== "object") {
    return { id: "", title: "" };
  }
  const id = firstNonEmpty(w.variant_id, w.selected_variant_id, w.default_variant_id, w.id);
  let heat = typeof w.heat_value === "number" && Number.isFinite(w.heat_value) ? w.heat_value : 0;
  if (heat === 0 && typeof w.heat_score === "number" && Number.isFinite(w.heat_score)) {
    heat = w.heat_score;
  }
  let playable = true;
  if (typeof w.playable === "boolean") {
    playable = w.playable;
  } else if (w.availability && typeof w.availability.playable === "boolean") {
    playable = w.availability.playable && !Boolean(w.availability.disabled);
  } else if (w.availability && Boolean(w.availability.disabled)) {
    playable = false;
  } else if (typeof w.has_playback === "boolean") {
    playable = w.has_playback;
  }

  return {
    id,
    work_id: trimStr(w.work_id),
    title: trimStr(w.title),
    content_kind: trimStr(w.content_kind),
    year: parseFlexibleInt(w.year),
    area: trimStr(w.area),
    language: trimStr(w.language),
    genres: compactStrings(w.genres),
    actors: compactStrings(w.actors),
    directors: compactStrings(w.directors),
    poster_url: trimStr(w.poster_url),
    backdrop_url: firstNonEmpty(w.backdrop_url, w.carousel_url),
    remarks: firstNonEmpty(w.remarks, w.episode_progress_text),
    description: firstNonEmpty(w.description, w.summary),
    heat_value: heat,
    score: firstNonEmpty(
      parseFlexibleScore(w.score),
      parseFlexibleScore(w.douban_score),
      parseFlexibleScore(w.rating),
    ),
    playable,
  };
}

export async function homeFeed(cursor: string): Promise<HomeFeed> {
  const params = new URLSearchParams();
  const cur = trimStr(cursor);
  params.set("scope", "public");
  // "preview" is always the first page, whatever the cursor.
  params.set("mode", cur ? "page" : "preview");
  params.set("sections", "6");
  params.set("cards", "12");
  if (cur) {
    params.set("cursor", cur);
  }

  const raw = await doSignedJSON<any>("GET", "/v1/feed/home?" + params.toString());
  const sections: FeedSection[] = [];
  if (Array.isArray(raw?.sections)) {
    for (const sec of raw.sections) {
      const cards: CatalogCard[] = [];
      if (Array.isArray(sec?.cards)) {
        for (const wc of sec.cards) {
          const card = wireToCatalogCard(wc);
          if (card.id || card.title) {
            cards.push(card);
          }
        }
      }
      sections.push({
        id: trimStr(sec?.id),
        type: trimStr(sec?.type),
        title: trimStr(sec?.title),
        subtitle: trimStr(sec?.subtitle),
        cards,
      });
    }
  }
  const next = firstNonEmpty(raw?.next_cursor, raw?.meta?.next_cursor);
  const hasMore = typeof raw?.has_more === "boolean" ? raw.has_more : next !== "";
  return {
    sections,
    next_cursor: next,
    has_more: hasMore,
  };
}

function normFilterValue(v: string): string {
  const s = v.trim();
  return s === "all" ? "" : s;
}

export async function browseCatalog(q: BrowseQuery): Promise<BrowsePage> {
  const page = q?.page && q.page > 0 ? Math.trunc(q.page) : 1;
  const limit = q?.limit && q.limit > 0 ? Math.trunc(q.limit) : DEFAULT_PAGE_LIMIT;
  const params = new URLSearchParams();
  params.set("page", String(page));
  params.set("limit", String(limit));

  const kw = trimStr(q?.query);
  if (kw) {
    params.set("q", kw);
    params.set("query_mode", "fast_v3");
    params.set("search_fields", "all");
  }
  const filters = q?.filters || {};
  const kind = normFilterValue(firstNonEmpty(q?.kind, filters.kind));
  if (kind) params.set("kind", kind);
  const genre = normFilterValue(firstNonEmpty(q?.genre, filters.genre));
  if (genre) params.set("genre", genre);
  const area = normFilterValue(firstNonEmpty(q?.area, filters.area));
  if (area) params.set("area", area);
  const year = normFilterValue(firstNonEmpty(q?.year, filters.year));
  if (year) params.set("year", year);
  const sort = normFilterValue(firstNonEmpty(q?.sort, filters.sort));
  if (sort) {
    params.set("sort", sort);
    if (sort === "trending") {
      params.set("window", "week");
    }
  }

  const raw = await doSignedJSON<any>("GET", "/v1/browse/catalog?" + params.toString());
  const cards: CatalogCard[] = [];
  if (Array.isArray(raw?.cards)) {
    for (const wc of raw.cards) {
      const card = wireToCatalogCard(wc);
      if (card.id || card.title) {
        cards.push(card);
      }
    }
  }
  let outPage = page;
  if (typeof raw?.pagination?.page === "number" && raw.pagination.page > 0) {
    outPage = Math.trunc(raw.pagination.page);
  } else if (typeof raw?.page === "number" && raw.page > 0) {
    outPage = Math.trunc(raw.page);
  }
  let hasMore = false;
  if (typeof raw?.pagination?.has_more === "boolean") {
    hasMore = raw.pagination.has_more;
  } else if (typeof raw?.has_more === "boolean") {
    hasMore = raw.has_more;
  }
  return {
    cards,
    page: outPage,
    has_more: hasMore,
  };
}

export async function suggest(prefix: string): Promise<Suggestion[]> {
  const params = new URLSearchParams();
  params.set("q", trimStr(prefix));
  params.set("mode", "home");
  params.set("scope", "public");

  const raw = await doSignedJSON<any>("GET", "/v1/suggest?" + params.toString());
  const out: Suggestion[] = [];
  if (Array.isArray(raw?.suggestions)) {
    for (const s of raw.suggestions) {
      const label = firstNonEmpty(s?.label, s?.target?.title, s?.prompt);
      if (!label) continue;
      out.push({
        label,
        subtitle: trimStr(s?.subtitle),
        variant_id: firstNonEmpty(s?.variant_id, s?.target?.variant_id),
        playable: Boolean(s?.playable || s?.target?.direct_playable || s?.plan?.playable),
      });
    }
  }
  return out;
}

export async function shortDramaFeed(sort: string, cursor: string, limit: number): Promise<ShortDramaFeed> {
  const cleanSort = trimStr(sort) || "latest";
  const cleanLimit = limit && limit > 0 ? Math.trunc(limit) : 12;
  const params = new URLSearchParams();
  params.set("sort", cleanSort);
  params.set("limit", String(cleanLimit));
  const cur = trimStr(cursor);
  if (cur) {
    params.set("cursor", cur);
  }

  const raw = await doSignedJSON<any>("GET", "/v1/short-drama/feed?" + params.toString());
  const items: ShortDramaItem[] = [];
  if (Array.isArray(raw?.items)) {
    for (const elem of raw.items) {
      if (!elem || typeof elem !== "object") continue;
      let card: CatalogCard;
      if (elem.card && (elem.card.id || elem.card.variant_id || elem.card.title)) {
        card = wireToCatalogCard(elem.card);
      } else {
        card = wireToCatalogCard(elem);
      }
      const pe = elem.playback_entry || {};
      items.push({
        card,
        playback_entry: {
          episode_id: trimStr(pe.episode_id),
          token: trimStr(pe.token),
          display_name: trimStr(pe.display_name),
          episode_number: parseFlexibleInt(pe.episode_number),
          provider_id: trimStr(pe.provider_id),
          play_from: trimStr(pe.play_from),
          resolve_required: Boolean(pe.resolve_required),
        },
      });
    }
  }
  const next = trimStr(raw?.next_cursor);
  const hasMore = typeof raw?.has_more === "boolean" ? raw.has_more : next !== "";
  return {
    items,
    next_cursor: next,
    has_more: hasMore,
  };
}

export async function watchCalendar(kind: string): Promise<CalendarDay[]> {
  const cleanKind = trimStr(kind);
  let pq = "/v1/watch-calendar";
  if (cleanKind && cleanKind !== "all") {
    const params = new URLSearchParams();
    params.set("kind", cleanKind);
    pq += "?" + params.toString();
  }
  const raw = await doSignedJSON<any>("GET", pq);
  const groupOrder = ["series", "anime", "variety", "movie", "short_drama"];
  const out: CalendarDay[] = [];

  if (Array.isArray(raw?.days)) {
    for (const d of raw.days) {
      const weekdayLabel = trimStr(d?.weekday_label);
      const dateStr = trimStr(d?.date);
      const dayKey = firstNonEmpty(weekdayLabel, d?.day, dateStr);
      let label = trimStr(d?.label);
      if (!label) {
        label = weekdayLabel && dateStr ? `${weekdayLabel} · ${dateStr}` : dayKey;
      }

      const cards: CatalogCard[] = [];
      const seen = new Set<string>();
      const appendWire = (list: unknown) => {
        if (!Array.isArray(list)) return;
        for (const wc of list) {
          const card = wireToCatalogCard(wc);
          if (!card.id && !card.title) continue;
          if (cleanKind && cleanKind !== "all" && card.content_kind && card.content_kind !== cleanKind) {
            continue;
          }
          const dedupKey = firstNonEmpty(card.id, card.title);
          if (seen.has(dedupKey)) continue;
          seen.add(dedupKey);
          cards.push(card);
        }
      };

      appendWire(d?.cards);
      appendWire(d?.items);
      if (cards.length === 0 && d?.groups && typeof d.groups === "object") {
        const keys = Object.keys(d.groups);
        const ordered: string[] = [];
        for (const k of groupOrder) {
          if (Object.prototype.hasOwnProperty.call(d.groups, k)) {
            ordered.push(k);
          }
        }
        const extra = keys.filter((k) => !ordered.includes(k)).sort();
        ordered.push(...extra);

        for (const gk of ordered) {
          if (cleanKind && cleanKind !== "all" && gk !== cleanKind) continue;
          const grp = d.groups[gk];
          appendWire(grp?.preview);
          appendWire(grp?.cards);
        }
      }
      out.push({ day: dayKey, label, cards });
    }
  }
  return out;
}

export async function detail(variantID: string): Promise<WorkDetail> {
  const vid = trimStr(variantID);
  if (!vid) {
    throw new Error("dongpian: empty variant id");
  }
  const env = await doSignedJSON<any>("GET", `/v1/catalog/${encodeURIComponent(vid)}/detail`);
  let card: CatalogCard;
  if (env?.card && (env.card.id || env.card.variant_id || env.card.title)) {
    card = wireToCatalogCard(env.card);
  } else {
    card = wireToCatalogCard(env);
  }
  if (!card.id) {
    card.id = vid;
  }
  const desc = firstNonEmpty(env?.description, card.description);
  card.description = desc;

  const curCount = parseFlexibleInt(env?.current_episode_count) || parseFlexibleInt(env?.available_episode_count);
  const totCount = parseFlexibleInt(env?.total_episode_count) || parseFlexibleInt(env?.episode_count);
  const progressText = firstNonEmpty(env?.episode_progress_text, env?.remarks, card.remarks);

  const srcVariants: any[] =
    Array.isArray(env?.variants) && env.variants.length > 0
      ? env.variants
      : Array.isArray(env?.seasons)
        ? env.seasons
        : [];
  const variants: SeasonVariant[] = [];
  const seenVar = new Set<string>();
  for (const v of srcVariants) {
    const id = firstNonEmpty(v?.variant_id, v?.id);
    if (!id || seenVar.has(id)) continue;
    seenVar.add(id);
    let remarks = trimStr(v?.remarks);
    if (!remarks) {
      const avail = parseFlexibleInt(v?.available_episode_count);
      const total = parseFlexibleInt(v?.episode_count);
      const yr = parseFlexibleInt(v?.year);
      if (avail > 0 && total > 0 && avail < total) {
        remarks = `更新至${avail}集 / 共${total}集`;
      } else if (avail > 0) {
        remarks = `共${avail}集`;
      } else if (yr > 0) {
        remarks = String(yr);
      }
    }
    variants.push({
      id,
      title: trimStr(v?.title),
      season: firstNonEmpty(v?.season, v?.season_label, v?.title),
      remarks,
    });
  }

  return {
    card,
    description: desc,
    current_episode_count: curCount,
    total_episode_count: totCount,
    episode_progress_text: progressText,
    variants,
  };
}

export async function episodes(variantID: string, offset: number, limit: number): Promise<EpisodePage> {
  const vid = trimStr(variantID);
  if (!vid) {
    throw new Error("dongpian: empty variant id");
  }
  const cleanOff = offset && offset > 0 ? Math.trunc(offset) : 0;
  const cleanLim = limit && limit > 0 ? Math.trunc(limit) : EPISODE_BATCH_LIMIT;
  const params = new URLSearchParams();
  params.set("limit", String(cleanLim));
  params.set("offset", String(cleanOff));
  params.set("fallback", "default");

  const raw = await doSignedJSON<any>(
    "GET",
    `/v1/catalog/${encodeURIComponent(vid)}/episodes?` + params.toString(),
  );
  const eps: EpisodeItem[] = [];
  if (Array.isArray(raw?.episodes)) {
    for (const ep of raw.episodes) {
      eps.push({
        id: trimStr(ep?.id),
        number: parseFlexibleInt(ep?.number),
        track: firstNonEmpty(ep?.track, ep?.episode_track),
        key: trimStr(ep?.key),
        title: trimStr(ep?.title),
        token: trimStr(ep?.token),
        playback_count: parseFlexibleInt(ep?.playback_count),
      });
    }
  }
  const pg = raw?.episode_pagination || {};
  const outOffset = parseFlexibleInt(pg.offset) > 0 ? parseFlexibleInt(pg.offset) : cleanOff;
  const outLimit = parseFlexibleInt(pg.limit) > 0 ? parseFlexibleInt(pg.limit) : cleanLim;
  let total = parseFlexibleInt(pg.total_count);
  if (total === 0) {
    total = Math.max(parseFlexibleInt(raw?.available_episode_count), eps.length);
  }
  const hasMore = typeof pg.has_more === "boolean" ? pg.has_more : false;
  return {
    episodes: eps,
    offset: outOffset,
    limit: outLimit,
    total_count: total,
    has_more: hasMore,
  };
}

export async function allEpisodes(variantID: string): Promise<EpisodeItem[]> {
  const all: EpisodeItem[] = [];
  const seen = new Set<string>();
  const appendUnique = (list: EpisodeItem[] | undefined): number => {
    if (!Array.isArray(list) || list.length === 0) return 0;
    let added = 0;
    for (const ep of list) {
      const key = firstNonEmpty(ep.id, ep.token, ep.key);
      if (key && seen.has(key)) continue;
      if (key) seen.add(key);
      all.push(ep);
      added++;
      if (all.length >= MAX_ALL_EPISODES) break;
    }
    return added;
  };

  const firstPage = await episodes(variantID, 0, EPISODE_BATCH_LIMIT);
  if (!firstPage.episodes || firstPage.episodes.length === 0) {
    return all;
  }
  const firstAdded = appendUnique(firstPage.episodes);
  let offset = firstPage.episodes.length;
  if (!firstPage.has_more || firstAdded === 0 || all.length >= MAX_ALL_EPISODES) {
    return all;
  }

  const targetTotal = Math.min(firstPage.total_count, MAX_ALL_EPISODES);
  if (targetTotal > offset) {
    const offsets: number[] = [];
    for (let off = offset; off < targetTotal; off += EPISODE_BATCH_LIMIT) {
      offsets.push(off);
    }
    const pages: Array<EpisodePage | null> = new Array(offsets.length).fill(null);
    let nextIdx = 0;
    const workerCount = Math.min(EPISODE_FETCH_CONCURRENCY, offsets.length);
    const workers: Array<Promise<void>> = [];
    for (let w = 0; w < workerCount; w++) {
      workers.push(
        (async () => {
          while (nextIdx < offsets.length) {
            const idx = nextIdx++;
            pages[idx] = await episodes(variantID, offsets[idx], EPISODE_BATCH_LIMIT);
          }
        })(),
      );
    }
    await Promise.all(workers);
    for (const pg of pages) {
      if (pg && pg.episodes) {
        appendUnique(pg.episodes);
      }
      if (all.length >= MAX_ALL_EPISODES) break;
    }
    return all;
  }

  while (all.length < MAX_ALL_EPISODES) {
    const page = await episodes(variantID, offset, EPISODE_BATCH_LIMIT);
    if (!page.episodes || page.episodes.length === 0) {
      break;
    }
    const added = appendUnique(page.episodes);
    offset += page.episodes.length;
    if (!page.has_more || added === 0 || (page.total_count > 0 && offset >= page.total_count)) {
      break;
    }
  }
  return all;
}

function wireToLineOption(w: any): LineOption {
  const u = trimStr(w?.url);
  let kind = trimStr(w?.url_kind);
  const resolveReq = Boolean(w?.resolve_required) || u.startsWith("resolve://") || kind === "resolve_ticket";
  if (!kind) {
    if (u.startsWith("resolve://")) {
      kind = "resolve_ticket";
    } else if (u.toLowerCase().includes(".m3u8")) {
      kind = "m3u8";
    } else {
      kind = "mp4";
    }
  }
  const label = trimStr(w?.label);
  let quality = trimStr(w?.quality);
  if (!quality) {
    const upper = label.toUpperCase();
    if (upper.includes("4K")) quality = "4K";
    else if (upper.includes("1080")) quality = "1080P";
    else if (upper.includes("720")) quality = "720P";
    else if (label.includes("高清")) quality = "HD";
  }
  return {
    id: trimStr(w?.id),
    provider_id: trimStr(w?.provider_id),
    label,
    url: u,
    url_kind: kind,
    resolve_required: resolveReq,
    preference_weight: parseFlexibleInt(w?.preference_weight),
    quality,
  };
}

function isHTTPStreamURL(raw: string): boolean {
  try {
    const u = new URL(raw.trim());
    return (u.protocol === "http:" || u.protocol === "https:") && u.host !== "";
  } catch {
    return false;
  }
}

function hostSupportsExtendedHEVCProbe(): boolean {
  return Boolean(host.config().hevcAudioProbe);
}

function isFourKLine(line: LineOption): boolean {
  if ((line.quality ?? "").toUpperCase() === "4K") {
    return true;
  }
  const prov = line.provider_id.trim().toLowerCase();
  return prov === "bytevod-lv5" || prov === "bytevod-cloudflare-4k" || line.label.toUpperCase().includes("4K");
}

function effectiveLineSortWeight(line: LineOption): number {
  const base = line.preference_weight ?? 0;
  if (!line.resolve_required && DEMOTED_AD_SPLICE_PROVIDERS.has(line.provider_id.trim().toLowerCase())) {
    return Math.min(base, 1) - 500;
  }
  return base;
}

function findTSSyncOffset(data: Uint8Array, maxPeek: number): number {
  if (data.length < TS_PACKET_SIZE) {
    return -1;
  }
  if (data.length < 3 * TS_PACKET_SIZE) {
    for (let i = 0; i <= data.length - TS_PACKET_SIZE; i++) {
      if (
        data[i] === 0x47 &&
        (i + TS_PACKET_SIZE >= data.length || data[i + TS_PACKET_SIZE] === 0x47)
      ) {
        return i;
      }
    }
    return -1;
  }
  const limit = Math.min(data.length - 2 * TS_PACKET_SIZE - 1, maxPeek);
  for (let i = 0; i <= limit; i++) {
    if (
      data[i] === 0x47 &&
      data[i + TS_PACKET_SIZE] === 0x47 &&
      data[i + 2 * TS_PACKET_SIZE] === 0x47
    ) {
      return i;
    }
  }
  return -1;
}

function concatUint8Chunks(chunks: Uint8Array[], maxBytes?: number): Uint8Array {
  if (chunks.length === 0) {
    return new Uint8Array(0);
  }
  if (chunks.length === 1) {
    const single = chunks[0];
    return maxBytes !== undefined && single.length > maxBytes ? single.subarray(0, maxBytes) : single;
  }
  let total = 0;
  for (const c of chunks) {
    total += c.length;
  }
  if (maxBytes !== undefined && total > maxBytes) {
    total = maxBytes;
  }
  const out = new Uint8Array(total);
  let pos = 0;
  for (const c of chunks) {
    if (pos >= total) break;
    const take = Math.min(c.length, total - pos);
    out.set(take === c.length ? c : c.subarray(0, take), pos);
    pos += take;
  }
  return out;
}

function mp3FrameLengthAt(b: Uint8Array, off: number): number {
  if (off + 4 > b.length || b[off] !== 0xff || (b[off + 1] & 0xe0) !== 0xe0) {
    return 0;
  }
  const ver = (b[off + 1] >> 3) & 0x03;
  const layer = (b[off + 1] >> 1) & 0x03;
  const brIdx = (b[off + 2] >> 4) & 0x0f;
  const srIdx = (b[off + 2] >> 2) & 0x03;
  const pad = (b[off + 2] >> 1) & 0x01;
  if (ver === 1 || layer === 0 || brIdx === 0 || brIdx === 15 || srIdx === 3) {
    return 0;
  }
  const sr =
    ver === 3 ? MP3_RATES_V1[srIdx] : ver === 2 ? MP3_RATES_V2[srIdx] : MP3_RATES_V25[srIdx];
  if (!sr) return 0;
  let kbps = 0;
  let frameLen = 0;
  if (layer === 3) {
    kbps = ver === 3 ? MP3_BITRATE_L1_V1[brIdx] : MP3_BITRATE_L1_V2[brIdx];
    frameLen = (Math.trunc((12 * kbps * 1000) / sr) + pad) * 4;
  } else if (layer === 2) {
    kbps = ver === 3 ? MP3_BITRATE_L2_V1[brIdx] : MP3_BITRATE_L3_V2[brIdx];
    frameLen = Math.trunc((144 * kbps * 1000) / sr) + pad;
  } else {
    kbps = ver === 3 ? MP3_BITRATE_L3_V1[brIdx] : MP3_BITRATE_L3_V2[brIdx];
    const mult = ver === 3 ? 144 : 72;
    frameLen = Math.trunc((mult * kbps * 1000) / sr) + pad;
  }
  return kbps > 0 && frameLen >= 4 ? frameLen : 0;
}

function tsHeadDropsHEVCAudioOnLegacyHost(data: Uint8Array): boolean {
  const start = findTSSyncOffset(data, EXTENDED_TS_SYNC_PEEK);
  if (start < 0) {
    return false;
  }

  let pmtPID = 0;
  let havePMT = false;
  let hasHEVC = false;
  let videoPID = 0;
  let audioPID = 0;
  let audioType = 0;
  let hasSPS = false;
  let hasPPS = false;
  let hasAudioCfg = false;
  const vChunks: Uint8Array[] = [];
  const aChunks: Uint8Array[] = [];

  const popPESPayload = (chunks: Uint8Array[]): Uint8Array | null => {
    if (chunks.length === 0) return null;
    const pes = concatUint8Chunks(chunks);
    chunks.length = 0;
    if (pes.length < 9 || pes[0] !== 0x00 || pes[1] !== 0x00 || pes[2] !== 0x01) {
      return null;
    }
    const payOff = 9 + pes[8];
    if (payOff >= pes.length) {
      return null;
    }
    return pes.subarray(payOff);
  };

  const flushVideoPES = (): void => {
    const payload = popPESPayload(vChunks);
    if (!payload) return;
    for (let i = 0; i + 5 <= payload.length; i++) {
      if (payload[i] === 0x00 && payload[i + 1] === 0x00 && payload[i + 2] === 0x01) {
        const nalType = (payload[i + 3] >> 1) & 0x3f;
        if (nalType === 33) hasSPS = true;
        else if (nalType === 34) hasPPS = true;
        i += 2;
      }
    }
  };

  const flushAudioPES = (): void => {
    const payload = popPESPayload(aChunks);
    if (!payload || hasAudioCfg) return;
    if (audioType === 0x03 || audioType === 0x04) {
      for (let off = 0; off + 4 <= payload.length; ) {
        const frameLen = mp3FrameLengthAt(payload, off);
        if (frameLen <= 0) {
          off++;
          continue;
        }
        if (off + frameLen <= payload.length) {
          hasAudioCfg = true;
        }
        break;
      }
      return;
    }
    for (let off = 0; off + 7 <= payload.length; ) {
      if (payload[off] !== 0xff || (payload[off + 1] & 0xf0) !== 0xf0) {
        off++;
        continue;
      }
      const hdrLen = (payload[off + 1] & 0x01) !== 0 ? 7 : 9;
      const freqIdx = (payload[off + 2] >> 2) & 0x0f;
      const frameLen =
        ((payload[off + 3] & 0x03) << 11) |
        (payload[off + 4] << 3) |
        ((payload[off + 5] >> 5) & 0x07);
      if (freqIdx >= 13 || frameLen < hdrLen) {
        break;
      }
      hasAudioCfg = true;
      break;
    }
  };

  for (let off = start; off + TS_PACKET_SIZE <= data.length; off += TS_PACKET_SIZE) {
    if (data[off] !== 0x47) {
      const next = findTSSyncOffset(data.subarray(off + 1), EXTENDED_TS_SYNC_PEEK);
      if (next < 0) break;
      off += next - (TS_PACKET_SIZE - 1);
      continue;
    }
    const pusi = (data[off + 1] & 0x40) !== 0;
    const pid = ((data[off + 1] & 0x1f) << 8) | data[off + 2];
    const afc = (data[off + 3] >> 4) & 0x03;
    if (afc === 0 || afc === 2) continue;
    let payOff = 4;
    if (afc === 3) {
      payOff = 5 + data[off + 4];
      if (payOff >= TS_PACKET_SIZE) continue;
    }
    const payload = data.subarray(off + payOff, off + TS_PACKET_SIZE);

    if (pid === 0) {
      let sec = payload;
      if (pusi) {
        if (sec.length < 1 || 1 + sec[0] >= sec.length) continue;
        sec = sec.subarray(1 + sec[0]);
      }
      if (sec.length >= 12 && sec[0] === 0x00) {
        const secLen = ((sec[1] & 0x0f) << 8) | sec[2];
        const end = Math.min(sec.length, 3 + secLen - 4);
        for (let p = 8; p + 4 <= end; p += 4) {
          const progNum = (sec[p] << 8) | sec[p + 1];
          if (progNum !== 0) {
            pmtPID = ((sec[p + 2] & 0x1f) << 8) | sec[p + 3];
            break;
          }
        }
      }
      continue;
    }

    if (pmtPID !== 0 && pid === pmtPID && !havePMT) {
      let sec = payload;
      if (pusi) {
        if (sec.length < 1 || 1 + sec[0] >= sec.length) continue;
        sec = sec.subarray(1 + sec[0]);
      }
      if (sec.length >= 12 && sec[0] === 0x02) {
        const secLen = ((sec[1] & 0x0f) << 8) | sec[2];
        const progInfoLen = ((sec[10] & 0x0f) << 8) | sec[11];
        const end = Math.min(sec.length, 3 + secLen - 4);
        let vPID = 0;
        let aPID = 0;
        let aTyp = 0;
        let hevc = false;
        for (let p = 12 + progInfoLen; p + 5 <= end; ) {
          const st = sec[p];
          const elemPID = ((sec[p + 1] & 0x1f) << 8) | sec[p + 2];
          const esInfoLen = ((sec[p + 3] & 0x0f) << 8) | sec[p + 4];
          p += 5 + esInfoLen;
          if (st === 0x1b) {
            if (vPID === 0) vPID = elemPID;
          } else if (st === 0x24) {
            if (!hevc) {
              vPID = elemPID;
              hevc = true;
            }
          } else if (st === 0x0f || st === 0x03 || st === 0x04) {
            if (aPID === 0) {
              aPID = elemPID;
              aTyp = st;
            }
          }
        }
        if (vPID !== 0 || aPID !== 0) {
          havePMT = true;
          hasHEVC = hevc;
          videoPID = vPID;
          audioPID = aPID;
          audioType = aTyp;
          if (!hasHEVC) {
            return false;
          }
          if (start > LEGACY_TS_SYNC_PEEK) {
            return true;
          }
        }
      }
      continue;
    }

    if (!havePMT || !hasHEVC) continue;

    if (pid === videoPID) {
      if (pusi) {
        flushVideoPES();
        vChunks.push(payload);
      } else if (vChunks.length > 0) {
        vChunks.push(payload);
      }
    } else if (audioPID !== 0 && pid === audioPID) {
      if (pusi) {
        flushAudioPES();
        aChunks.push(payload);
      } else if (aChunks.length > 0) {
        aChunks.push(payload);
      }
    }

    if (hasSPS && hasPPS && (audioPID === 0 || hasAudioCfg)) {
      return false;
    }
  }

  flushVideoPES();
  flushAudioPES();
  if (!havePMT || !hasHEVC) {
    return false;
  }
  if (!hasSPS || !hasPPS) {
    return true;
  }
  return audioPID !== 0 && !hasAudioCfg;
}

async function fetchTextWithTimeout(
  rawURL: string,
  timeoutMs: number,
): Promise<{ text: string; finalURL: string } | null> {
  const ac = new AbortController();
  const timer = setTimeout(() => ac.abort(), timeoutMs);
  try {
    const resp = await fetch(rawURL, {
      method: "GET",
      headers: { "User-Agent": DEFAULT_USER_AGENT },
      signal: ac.signal,
    });
    if (!resp.ok) {
      try {
        await resp.body?.cancel();
      } catch {}
      return null;
    }
    const text = await resp.text();
    return { text, finalURL: resp.url || rawURL };
  } catch {
    return null;
  } finally {
    clearTimeout(timer);
  }
}

function firstPotentialHEVCVariantURL(masterText: string, baseURL: string): string {
  let pending = false;
  let pureAVC = false;
  for (const rawLine of masterText.split(/\r?\n/)) {
    const line = rawLine.trim();
    if (line.startsWith("#EXT-X-STREAM-INF:")) {
      pending = true;
      pureAVC = false;
      const m = /(?:^|,)CODECS="([^"]+)"/.exec(line.slice("#EXT-X-STREAM-INF:".length));
      if (m && m[1]) {
        const codecs = m[1];
        pureAVC =
          (codecs.startsWith("avc1.") || codecs.includes(",avc1.")) &&
          !codecs.includes("hvc1") &&
          !codecs.includes("hev1");
      }
    } else if (pending && line !== "" && !line.startsWith("#")) {
      pending = false;
      if (!pureAVC) {
        try {
          return new URL(line, baseURL).toString();
        } catch {}
      }
    }
  }
  return "";
}

function firstMediaSegmentFromM3U8(
  mediaText: string,
  baseURL: string,
): { segURL: string; brStart: number; brEnd: number; hasBR: boolean; encrypted: boolean } {
  let pendingBR = "";
  let encrypted = false;
  for (const rawLine of mediaText.split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line) continue;
    if (line.startsWith("#EXT-X-KEY:")) {
      const m = /(?:^|,)METHOD=([^,\s]+)/.exec(line.slice("#EXT-X-KEY:".length));
      if (m && m[1] && m[1].replace(/^"+|"+$/g, "").toUpperCase() !== "NONE") {
        encrypted = true;
      }
      continue;
    }
    if (line.startsWith("#EXT-X-BYTERANGE:")) {
      pendingBR = line.slice("#EXT-X-BYTERANGE:".length).trim().replace(/^"+|"+$/g, "");
      continue;
    }
    if (line.startsWith("#")) {
      continue;
    }
    let segURL = "";
    try {
      segURL = new URL(line, baseURL).toString();
    } catch {
      return { segURL: "", brStart: 0, brEnd: 0, hasBR: false, encrypted };
    }
    if (pendingBR) {
      const at = pendingBR.indexOf("@");
      const lenStr = at >= 0 ? pendingBR.slice(0, at) : pendingBR;
      const startStr = at >= 0 ? pendingBR.slice(at + 1) : "0";
      const byteLen = Number.parseInt(lenStr, 10);
      const byteStart = Number.parseInt(startStr, 10);
      if (Number.isFinite(byteLen) && byteLen > 0 && Number.isFinite(byteStart) && byteStart >= 0) {
        return {
          segURL,
          brStart: byteStart,
          brEnd: byteStart + byteLen - 1,
          hasBR: true,
          encrypted,
        };
      }
    }
    return { segURL, brStart: 0, brEnd: 0, hasBR: false, encrypted };
  }
  return { segURL: "", brStart: 0, brEnd: 0, hasBR: false, encrypted };
}

async function fetchSegmentProbeHead(
  segURL: string,
  rangeStart: number,
  rangeEnd: number,
  maxReadBytes: number,
  timeoutMs: number,
): Promise<Uint8Array | null> {
  const ac = new AbortController();
  const timer = setTimeout(() => ac.abort(), timeoutMs);
  try {
    const resp = await fetch(segURL, {
      method: "GET",
      headers: {
        "User-Agent": DEFAULT_USER_AGENT,
        Range: `bytes=${rangeStart}-${rangeEnd}`,
      },
      signal: ac.signal,
    });
    if (!resp.ok) {
      try {
        await resp.body?.cancel();
      } catch {}
      return null;
    }
    if (!resp.body) {
      const ab = await resp.arrayBuffer();
      const view = new Uint8Array(ab);
      return view.length > maxReadBytes ? view.subarray(0, maxReadBytes) : view;
    }
    const reader = resp.body.getReader();
    const chunks: Uint8Array[] = [];
    let total = 0;
    while (total < maxReadBytes) {
      const { done, value } = await reader.read();
      if (done) break;
      if (value && value.byteLength > 0) {
        chunks.push(value);
        total += value.byteLength;
      }
    }
    if (total >= maxReadBytes) {
      try {
        await reader.cancel();
      } catch {}
    }
    return concatUint8Chunks(chunks, maxReadBytes);
  } catch {
    return null;
  } finally {
    clearTimeout(timer);
  }
}

async function legacyHostDropsHEVCAudio(m3u8URL: string): Promise<boolean> {
  const first = await fetchTextWithTimeout(m3u8URL, LEGACY_TS_PROBE_TIMEOUT_MS);
  if (!first) return false;
  let mediaText = first.text;
  let mediaURL = first.finalURL;
  if (mediaText.includes("#EXT-X-STREAM-INF:")) {
    const variantURL = firstPotentialHEVCVariantURL(mediaText, mediaURL);
    if (!variantURL) return false;
    const second = await fetchTextWithTimeout(variantURL, LEGACY_TS_PROBE_TIMEOUT_MS);
    if (!second) return false;
    mediaText = second.text;
    mediaURL = second.finalURL;
  }
  if (!mediaText.includes("#EXTINF:") || mediaText.includes("#EXT-X-MAP:")) {
    return false;
  }
  const seg = firstMediaSegmentFromM3U8(mediaText, mediaURL);
  if (!seg.segURL || seg.encrypted) {
    return false;
  }
  const rangeStart = seg.hasBR ? seg.brStart : 0;
  const rangeEnd = seg.hasBR
    ? Math.min(seg.brEnd, seg.brStart + LEGACY_TS_PROBE_MAX_BYTES - 1)
    : LEGACY_TS_PROBE_MAX_BYTES - 1;
  const maxRead = seg.hasBR
    ? Math.min(LEGACY_TS_PROBE_MAX_BYTES * 2, seg.brEnd - seg.brStart + 1)
    : LEGACY_TS_PROBE_MAX_BYTES * 2;
  const head = await fetchSegmentProbeHead(
    seg.segURL,
    rangeStart,
    rangeEnd,
    maxRead,
    LEGACY_TS_PROBE_TIMEOUT_MS,
  );
  if (!head || head.length < TS_PACKET_SIZE) {
    return false;
  }
  return tsHeadDropsHEVCAudioOnLegacyHost(head);
}

export async function resolveEpisode(episodeToken: string): Promise<EpisodeResolve> {
  const tok = trimStr(episodeToken);
  if (!tok) {
    throw new Error("dongpian: empty episode token");
  }
  const raw = await doSignedJSON<any>(
    "GET",
    `/v1/playback/resolve/${encodeURIComponent(tok)}?view=compact`,
  );
  const srcLines: any[] =
    Array.isArray(raw?.line_options) && raw.line_options.length > 0
      ? raw.line_options
      : Array.isArray(raw?.lines)
        ? raw.lines
        : [];
  const lines: LineOption[] = [];
  for (const wl of srcLines) {
    const lo = wireToLineOption(wl);
    if (lo.url) {
      lines.push(lo);
    }
  }
  lines.sort((a, b) => effectiveLineSortWeight(b) - effectiveLineSortWeight(a));

  const ce = raw?.current_episode || {};
  return {
    episode_id: firstNonEmpty(ce.id, ce.episode_id),
    episode_token: firstNonEmpty(ce.token, raw?.token, tok),
    display_name: firstNonEmpty(ce.display_name, ce.title),
    episode_number: parseFlexibleInt(ce.episode_number),
    prev_episode_token: firstNonEmpty(ce.previous_episode_token, ce.source_previous_episode_token),
    next_episode_token: firstNonEmpty(ce.next_episode_token, ce.source_next_episode_token),
    lines,
  };
}

function isSessionRequiredResponse(status: number, rawText: string): boolean {
  if (status !== 401) return false;
  return (
    rawText.includes("playback_user_session_required") ||
    rawText.includes("login_required") ||
    rawText.includes("User session is required") ||
    rawText.includes("登录后播放")
  );
}

function isGlobalOfficialBlockError(err: unknown): boolean {
  const msg = err instanceof Error ? err.message : String(err ?? "");
  return (
    msg.includes("HTTP 401") ||
    msg.includes("HTTP 402") ||
    msg.includes("HTTP 429") ||
    msg.includes("token_quota_exceeded") ||
    msg.includes("playback_token_insufficient") ||
    msg.includes("insufficient_quota") ||
    msg.includes("playback_user_session_required") ||
    msg.includes("今日可用额度已用完") ||
    msg.includes("词元不足") ||
    msg.includes("登录后播放")
  );
}

async function resolveLineRaw(ticket: string): Promise<LineOption> {
  let clean = trimStr(ticket);
  if (clean.startsWith("resolve://")) {
    clean = clean.slice("resolve://".length).trim();
  }
  if (!clean) {
    throw new Error("dongpian: empty resolve ticket");
  }
  const bodyText = JSON.stringify({ ticket: clean });
  let res = await doSignedRequestText("POST", "/v1/playback/resolve-line?view=compact", bodyText);
  if (isSessionRequiredResponse(res.status, res.rawText) && !hasActiveSessionCookie()) {
    try {
      await ensureSessionCookie();
      if (hasActiveSessionCookie()) {
        res = await doSignedRequestText("POST", "/v1/playback/resolve-line?view=compact", bodyText);
      }
    } catch {}
  }
  if (res.status < 200 || res.status >= 300) {
    throw parseAPIError(res.status, res.rawText);
  }
  const trimmed = res.rawText.trim();
  const raw = trimmed ? JSON.parse(trimmed) : {};
  const lo = wireToLineOption(raw?.line ? raw.line : raw);
  if (!isHTTPStreamURL(lo.url)) {
    throw new Error("dongpian: resolved line missing stream URL");
  }
  if (lo.url_kind !== "mp4" && lo.url_kind !== "m3u8") {
    lo.url_kind = lo.url.toLowerCase().includes(".m3u8") ? "m3u8" : "mp4";
  }
  lo.resolve_required = false;
  return lo;
}

export async function resolveLine(ticket: string): Promise<LineOption> {
  const lo = await resolveLineRaw(ticket);
  if (
    !hostSupportsExtendedHEVCProbe() &&
    lo.url_kind === "m3u8" &&
    (await legacyHostDropsHEVCAudio(lo.url))
  ) {
    throw new Error("dongpian: 当前客户端版本暂不支持该 4K 切片音轨，已切换备用线路");
  }
  return lo;
}

function isProviderRecentlyDead(providerID: string): boolean {
  const prov = trimStr(providerID).toLowerCase();
  if (!prov) return false;
  const raw = trimStr(host.kvGet("dead_prov:" + prov));
  if (!raw) return false;
  const ts = Number.parseInt(raw, 10);
  if (!Number.isFinite(ts)) return false;
  if (host.nowMillis() - ts > DEAD_PROVIDER_TTL_MS) {
    host.kvSet("dead_prov:" + prov, null);
    return false;
  }
  return true;
}

function markProviderDead(providerID: string): void {
  const prov = trimStr(providerID).toLowerCase();
  if (!prov) return;
  host.kvSet("dead_prov:" + prov, String(Math.trunc(host.nowMillis())));
}

function clearProviderDead(providerID: string): void {
  const prov = trimStr(providerID).toLowerCase();
  if (!prov) return;
  host.kvSet("dead_prov:" + prov, null);
}

export async function resolvePlayable(
  episodeToken: string,
  preferredProviderID: string,
): Promise<ResolvedStream> {
  const ep = await resolveEpisode(episodeToken);
  if (!ep.lines || ep.lines.length === 0) {
    throw new Error("dongpian: no playback lines available");
  }
  const pref = trimStr(preferredProviderID);
  const prefLower = pref.toLowerCase();
  const exactPreferred: LineOption[] = [];
  const providerPreferred: LineOption[] = [];
  const officialHealthy: LineOption[] = [];
  const officialDemoted: LineOption[] = [];
  const direct: LineOption[] = [];

  for (const line of ep.lines) {
    if (
      prefLower &&
      (line.id.trim().toLowerCase() === prefLower || line.label.trim().toLowerCase() === prefLower)
    ) {
      exactPreferred.push(line);
      continue;
    }
    if (prefLower && line.provider_id.trim().toLowerCase() === prefLower) {
      providerPreferred.push(line);
      continue;
    }
    if (line.resolve_required) {
      if (isProviderRecentlyDead(line.provider_id)) {
        officialDemoted.push(line);
      } else {
        officialHealthy.push(line);
      }
    } else {
      direct.push(line);
    }
  }

  const legacyHost = !hostSupportsExtendedHEVCProbe();
  let orderedHealthyOfficial = officialHealthy;
  if (legacyHost && !prefLower) {
    const non4K: LineOption[] = [];
    const fourK: LineOption[] = [];
    for (const line of officialHealthy) {
      if (isFourKLine(line)) {
        fourK.push(line);
      } else {
        non4K.push(line);
      }
    }
    orderedHealthyOfficial = [...non4K, ...fourK];
  }

  const official = [...orderedHealthyOfficial, ...officialDemoted];
  const preferred = [...exactPreferred, ...providerPreferred];
  const preferredSet = new Set<LineOption>(preferred);
  const candidates =
    prefLower === "direct"
      ? [...preferred, ...direct, ...official]
      : [...preferred, ...official, ...direct];

  let lastErr: unknown = null;
  let legacySilentFallback: ResolvedStream | null = null;
  let skipRemainingOfficial = false;
  let officialFailures = 0;
  for (const cand of candidates) {
    const needsTicketResolve = Boolean(cand.resolve_required || cand.url.startsWith("resolve://"));
    if (needsTicketResolve && skipRemainingOfficial) {
      continue;
    }
    let resolved = cand;
    if (needsTicketResolve) {
      try {
        const line = await resolveLineRaw(cand.url);
        clearProviderDead(cand.provider_id);
        resolved = {
          ...line,
          provider_id: line.provider_id || cand.provider_id,
          label: line.label || cand.label,
          quality: line.quality || cand.quality,
        };
      } catch (err) {
        lastErr = err;
        officialFailures++;
        const msg = err instanceof Error ? err.message : String(err ?? "");
        if (msg.includes("HTTP 404") || msg.includes("播放资源暂时不可用")) {
          markProviderDead(cand.provider_id);
        }
        if (
          isGlobalOfficialBlockError(err) ||
          (!preferredSet.has(cand) && officialFailures >= MAX_OFFICIAL_RESOLVE_FAILURES)
        ) {
          skipRemainingOfficial = true;
        }
        continue;
      }
    }
    if (!isHTTPStreamURL(resolved.url)) {
      lastErr = new Error("dongpian: invalid stream URL");
      continue;
    }
    let kind = resolved.url_kind;
    if (kind !== "mp4" && kind !== "m3u8") {
      kind = resolved.url.toLowerCase().includes(".m3u8") ? "m3u8" : "mp4";
    }
    const outStream: ResolvedStream = {
      stream_url: resolved.url,
      url_kind: kind,
      provider_id: resolved.provider_id,
      label: resolved.label,
      sniff_container_magic: true,
      episode_id: ep.episode_id,
      episode_token: ep.episode_token,
      display_name: ep.display_name,
      next_episode_token: ep.next_episode_token,
      lines: ep.lines,
    };
    if (
      legacyHost &&
      kind === "m3u8" &&
      (needsTicketResolve || isFourKLine(resolved)) &&
      (await legacyHostDropsHEVCAudio(resolved.url))
    ) {
      if (!legacySilentFallback) {
        legacySilentFallback = outStream;
      }
      continue;
    }
    return outStream;
  }
  if (legacySilentFallback) {
    return legacySilentFallback;
  }
  if (lastErr instanceof Error) {
    throw lastErr;
  }
  throw new Error("dongpian: failed to resolve playable stream");
}

function normalizeDanmakuMode(m: number): number {
  if (m === 4 || m === 2) return 4;
  if (m === 5) return 5;
  return 1;
}

function parseDanmakuColor(v: unknown): number {
  if (typeof v === "number" && Number.isFinite(v)) {
    const n = Math.trunc(v);
    return n <= 0 ? DEFAULT_DANMAKU_COLOR : n & 0xffffff;
  }
  if (typeof v === "string") {
    let s = v.trim();
    if (s.startsWith("#")) s = s.slice(1).trim();
    if (s.toLowerCase().startsWith("0x")) s = s.slice(2).trim();
    if (/^[0-9a-fA-F]{6}$/.test(s)) {
      const parsedHex = Number.parseInt(s, 16);
      if (Number.isFinite(parsedHex)) return parsedHex & 0xffffff;
    }
    if (/^\d+$/.test(s)) {
      const parsedDec = Number.parseInt(s, 10);
      if (Number.isFinite(parsedDec) && parsedDec > 0) {
        return parsedDec & 0xffffff;
      }
    }
  }
  return DEFAULT_DANMAKU_COLOR;
}

function isPayloadTimebaseMillis(data: any, fallbackMillis: boolean): boolean {
  if (!data || typeof data !== "object" || Array.isArray(data)) {
    return fallbackMillis;
  }
  const tb = trimStr(data.timebase).toLowerCase();
  if (tb === "milliseconds" || tb === "ms") return true;
  if (tb === "seconds" || tb === "sec" || tb === "s") return false;
  const sv = trimStr(data.schema_version).toLowerCase();
  if (sv.startsWith("danmuku.") || sv.startsWith("danmaku.")) return true;
  if (
    typeof data.from_ms === "number" ||
    typeof data.to_ms === "number" ||
    typeof data.segment_duration_ms === "number"
  ) {
    return true;
  }
  return fallbackMillis;
}

function parseSingleDanmaku(raw: any, timebaseMs = false): DanmakuItem | null {
  if (Array.isArray(raw)) {
    if (raw.length < 5) return null;
    const text = trimStr(raw[4]);
    if (!text) return null;
    const rawTime = parseFlexibleFloat(raw[0]);
    const isMillis =
      timebaseMs || (raw.length >= 6 && typeof raw[5] === "string" && raw[5].startsWith("dmc_"));
    const mode = normalizeDanmakuMode(parseFlexibleInt(raw[1]));
    const color = parseDanmakuColor(raw[2]);
    return {
      time_ms: Math.max(0, isMillis ? rawTime : rawTime * 1000),
      text,
      color,
      mode,
    };
  }
  if (!raw || typeof raw !== "object") return null;
  const text = firstNonEmpty(raw.content, raw.text, raw.m);
  if (!text) return null;

  let timeMs = 0;
  let mode = 1;
  let color = DEFAULT_DANMAKU_COLOR;

  if (typeof raw.p === "string" && raw.p.trim() !== "") {
    const parts = raw.p.split(",");
    if (parts.length >= 1) {
      const pt = Number.parseFloat(parts[0].trim());
      if (Number.isFinite(pt)) timeMs = timebaseMs ? pt : pt * 1000;
    }
    if (parts.length >= 2) {
      const pm = Number.parseInt(parts[1].trim(), 10);
      if (Number.isFinite(pm)) mode = normalizeDanmakuMode(pm);
    }
    // Bilibili has a font size before the color, 弹弹play does not.
    const sized = parts.length >= 4 && /^\s*(12|16|18|25|36|45|64)\s*$/.test(parts[2]);
    const pc = Number.parseInt(parts[sized ? 3 : 2] ?? "", 10);
    if (Number.isFinite(pc) && pc >= 0) color = pc & 0xffffff;
  }

  if (typeof raw.timeMs === "number" && Number.isFinite(raw.timeMs)) {
    timeMs = raw.timeMs;
  } else if (typeof raw.time_ms === "number" && Number.isFinite(raw.time_ms)) {
    timeMs = raw.time_ms;
  } else if (typeof raw.time === "number" && Number.isFinite(raw.time)) {
    timeMs = timebaseMs ? raw.time : raw.time * 1000;
  }

  if (typeof raw.mode === "number") {
    mode = normalizeDanmakuMode(Math.trunc(raw.mode));
  } else if (typeof raw.sourceMode === "number") {
    mode = normalizeDanmakuMode(Math.trunc(raw.sourceMode));
  } else if (typeof raw.source_mode === "number") {
    mode = normalizeDanmakuMode(Math.trunc(raw.source_mode));
  }

  if (raw.color !== undefined && raw.color !== null) {
    color = parseDanmakuColor(raw.color);
  }

  return {
    time_ms: Math.max(0, timeMs),
    text,
    color,
    mode,
  };
}

function parseDanmakuList(list: unknown, timebaseMs = false): DanmakuItem[] {
  if (!Array.isArray(list)) return [];
  const out: DanmakuItem[] = [];
  for (const elem of list) {
    const item = parseSingleDanmaku(elem, timebaseMs);
    if (item) out.push(item);
  }
  return out;
}

function appendDanmakuItems(dst: DanmakuItem[], src: DanmakuItem[]): void {
  for (let i = 0; i < src.length; i++) {
    dst.push(src[i]);
  }
}

function parseDanmakuPayload(
  data: any,
  baseURL: string,
  fallbackMillis = false,
): { items: DanmakuItem[]; windowURLs: string[]; timebaseMs: boolean } {
  const timebaseMs = isPayloadTimebaseMillis(data, fallbackMillis);
  if (Array.isArray(data)) {
    return { items: parseDanmakuList(data, timebaseMs), windowURLs: [], timebaseMs };
  }
  if (!data || typeof data !== "object") {
    return { items: [], windowURLs: [], timebaseMs };
  }
  const items: DanmakuItem[] = [];
  for (const key of ["items", "danmaku", "danmuku", "comments", "data"]) {
    if (Array.isArray(data[key]) && data[key].length > 0) {
      appendDanmakuItems(items, parseDanmakuList(data[key], timebaseMs));
    }
  }
  const windowURLs: string[] = [];
  for (const wKey of ["windows", "segments", "chunks"]) {
    const ws = data[wKey];
    if (!Array.isArray(ws)) continue;
    for (const w of ws) {
      if (Array.isArray(w?.items) && w.items.length > 0) {
        const wMillis = isPayloadTimebaseMillis(w, timebaseMs);
        appendDanmakuItems(items, parseDanmakuList(w.items, wMillis));
      } else if (trimStr(w?.url)) {
        const rawU = trimStr(w.url);
        try {
          windowURLs.push(new URL(rawU, baseURL).toString());
        } catch {
          windowURLs.push(rawU);
        }
      }
    }
  }
  return { items, windowURLs, timebaseMs };
}

// readText is a danmaku file's text. It fails once nothing has come for
// DANMAKU_STALL_MS, however long the whole takes: a slow line is no stalled one.
// It has a connection of its own: where a proxy stalls connections, files that
// share one all stop with it, and a retry too.
async function readText(url: string): Promise<{ resp: Response; text: string }> {
  const ctl = new AbortController();
  const orStall = <T>(step: Promise<T>): Promise<T> =>
    Promise.race([
      step,
      new Promise<never>((_, reject) => {
        AbortSignal.timeout(DANMAKU_STALL_MS).addEventListener("abort", () => reject(new Error("弹幕下载停滞")));
      }),
    ]);
  try {
    const resp = await orStall(
      fetch(url, {
        method: "GET",
        headers: { "User-Agent": DEFAULT_USER_AGENT, Accept: "application/json", Connection: "close" },
        signal: ctl.signal,
      }),
    );
    if (!resp.body) return { resp, text: await resp.text() };
    const reader = resp.body.getReader();
    const decoder = new TextDecoder();
    let text = "";
    for (;;) {
      const part = await orStall(reader.read());
      if (part.done) return { resp, text: text + decoder.decode() };
      text += decoder.decode(part.value, { stream: true });
    }
  } catch (err) {
    ctl.abort();
    throw err;
  }
}

async function fetchDanmakuJSON(rawURL: string): Promise<{ data: any; resolvedURL: string }> {
  const base = currentBaseURL();
  const baseU = new URL(base);
  const u = new URL(rawURL.trim(), base + "/");
  if (u.host.toLowerCase() === baseU.host.toLowerCase() && u.pathname.startsWith("/v1/")) {
    const data = await doSignedJSON<any>("GET", u.pathname + u.search);
    return { data, resolvedURL: u.toString() };
  }
  const { resp, text } = await readText(u.toString());
  if (!resp.ok) {
    throw parseAPIError(resp.status, text);
  }
  const trimmed = text.trim();
  return {
    data: trimmed ? JSON.parse(trimmed) : null,
    resolvedURL: resp.url || u.toString(),
  };
}

// retryDanmakuJSON fetches a danmaku file again when the way to it stalls, as
// a proxy's does at random: waited out, one stalled file took the rest of the
// episode's danmaku with it.
async function retryDanmakuJSON(rawURL: string): Promise<{ data: any; resolvedURL: string }> {
  for (let attempt = 1; ; attempt++) {
    try {
      return await fetchDanmakuJSON(rawURL);
    } catch (err) {
      if (attempt >= DANMAKU_TRIES || /HTTP 4\d\d/.test(String(err))) throw err;
      await sleepMs(200 * attempt);
    }
  }
}

// danmakuSink hands danmaku to the host as they come. A host before batches
// gets them as the hook's result, as far as it can decode them.
function danmakuSink(emitBatch?: (batch: DanmakuItem[]) => boolean | void) {
  const kept: DanmakuItem[] = [];
  let count = 0;
  return {
    push(batch: DanmakuItem[]): number {
      count += batch.length;
      if (batch.length === 0 || emitBatch?.(batch) === true) return count;
      const room = emitBatch ? LEGACY_HOST_DANMAKU_CAP - kept.length : batch.length;
      for (let i = 0; i < batch.length && i < room; i++) kept.push(batch[i]);
      return count;
    },
    result(): DanmakuItem[] {
      return kept.sort((a, b) => a.time_ms - b.time_ms);
    },
  };
}

export function settingsSchema() {
  return {
    title: "懂片帝设置",
    sections: [
      {
        id: "danmaku",
        title: "弹幕",
        fields: [
          {
            key: "danmu_api",
            kind: "text",
            label: "第三方弹幕源（可选）",
            description:
              "填 danmu_api 服务地址（有 TOKEN 的一起填上），会按片名和集数匹配弹幕。也可以填 XML 或 JSON 弹幕文件的直链，它对正在看的每一集都生效，换片前记得清空。留空或没匹配到时用懂片帝自带弹幕。",
            placeholder: "http://192.168.1.10:9321/TOKEN",
            value: trimStr(host.kvGet(KV_DANMU_SOURCE)),
            action_id: "set_danmu_api",
          },
        ],
      },
    ],
  };
}

export function callAction(actionID: string, payload: Record<string, string>) {
  if (actionID !== "set_danmu_api") {
    throw new Error("不支持的设置项");
  }
  const source = normalizeDanmuSource(firstNonEmpty(payload?.value, payload?.danmu_api));
  host.kvSet(KV_DANMU_SOURCE, source || null);
  return {
    message: source ? "已保存，下次播放时优先用这个弹幕源" : "已恢复为懂片帝自带弹幕",
    reload: true, // drops the danmaku the app has cached
    schema: settingsSchema(),
  };
}

export async function danmaku(
  episodeID: string,
  emitBatch?: (batch: DanmakuItem[]) => boolean | void,
  work?: DanmakuWork,
): Promise<DanmakuItem[]> {
  const epID = trimStr(episodeID);
  if (!epID) {
    throw new Error("dongpian: empty episode id");
  }
  const source = trimStr(host.kvGet(KV_DANMU_SOURCE));
  if (source) {
    const sink = danmakuSink(emitBatch);
    await sourceDanmaku(source, work || {}, (data) => sink.push(parseDanmakuPayload(data, source).items));
    if (sink.push([]) > 0) return sink.result();
  }
  const src = await doSignedJSON<any>(
    "GET",
    `/v1/danmuku/episodes/${encodeURIComponent(epID)}/source`,
  );
  const manifestURL = firstNonEmpty(src?.manifestUrl, src?.manifest_url);
  if (trimStr(src?.status).toLowerCase() !== "ready" || !manifestURL) {
    return [];
  }
  const { data, resolvedURL } = await retryDanmakuJSON(manifestURL);
  const parsed = parseDanmakuPayload(data, resolvedURL);
  const sink = danmakuSink(emitBatch);
  sink.push(parsed.items);
  if (parsed.items.length > 0) return sink.result();

  // The first window alone, so that the start of the episode has its danmaku
  // soonest; then the others. One that fails for good leaves the rest.
  const windowURLs = parsed.windowURLs.slice(0, MAX_DANMAKU_WINDOWS);
  let nextIdx = 0;
  const loadNext = async () => {
    const url = windowURLs[nextIdx++];
    try {
      const w = await retryDanmakuJSON(url);
      sink.push(parseDanmakuPayload(w.data, w.resolvedURL, parsed.timebaseMs).items);
    } catch {}
  };
  if (windowURLs.length > 0) await loadNext();
  const worker = async () => {
    while (nextIdx < windowURLs.length) await loadNext();
  };
  await Promise.all(Array.from({ length: DANMAKU_FETCH_CONCURRENCY }, worker));
  return sink.result();
}

function hasActiveSessionCookie(): boolean {
  const base = currentBaseURL();
  const hdr = host.getCookieHeader(base + "/v1/");
  if (hdr.includes(SESSION_COOKIE_NAME + "=")) {
    return true;
  }
  return trimStr(host.kvGet("guest_session_token")) !== "";
}

async function ensureSessionCookie(): Promise<void> {
  if (hasActiveSessionCookie()) {
    return;
  }
  let anonID = trimStr(host.kvGet("anonymous_id"));
  if (!anonID) {
    anonID = "web_" + host.randomHex(16);
    host.kvSet("anonymous_id", anonID);
  }
  const payload = await doSignedJSON<any>("POST", "/v1/users/anonymous", {
    anonymous_id: anonID,
  });
  const tok = trimStr(payload?.session_token);
  if (tok && !hasActiveSessionCookie()) {
    host.kvSet("guest_session_token", tok);
  }
  if (host.kvGet("__session_authenticated") !== "true") {
    if (trimStr(payload?.user?.id)) {
      host.kvSet("guest_user_id", trimStr(payload.user.id));
    }
    if (trimStr(payload?.user?.display_name)) {
      host.kvSet("guest_nickname", trimStr(payload.user.display_name));
    }
  }
}

function extractEmbeddedCards(blob: any): CatalogCard[] {
  if (!blob || typeof blob !== "object") return [];
  const out: CatalogCard[] = [];
  if (blob.card && typeof blob.card === "object") {
    out.push(wireToCatalogCard(blob.card));
  }
  for (const key of ["cards", "items", "results"]) {
    if (Array.isArray(blob[key])) {
      for (const wc of blob[key]) {
        out.push(wireToCatalogCard(wc));
      }
    }
  }
  for (const gKey of ["resultGroups", "result_groups"]) {
    if (Array.isArray(blob[gKey])) {
      for (const grp of blob[gKey]) {
        if (Array.isArray(grp?.items)) {
          for (const wc of grp.items) out.push(wireToCatalogCard(wc));
        }
        if (Array.isArray(grp?.cards)) {
          for (const wc of grp.cards) out.push(wireToCatalogCard(wc));
        }
      }
    }
  }
  if (blob.result && typeof blob.result === "object") {
    out.push(...extractEmbeddedCards(blob.result));
  }
  return out;
}

function parseCompletedAIObject(env: any): AISearchResult {
  if (!env || typeof env !== "object") {
    return { answer: "", cards: [] };
  }
  if (
    env.response &&
    typeof env.response === "object" &&
    !trimStr(env.output_text) &&
    !env.movie &&
    (!Array.isArray(env.cards) || env.cards.length === 0)
  ) {
    return parseCompletedAIObject(env.response);
  }
  let answer = firstNonEmpty(env.output_text, env.answer, env.summary);
  if (!answer && Array.isArray(env.output)) {
    let buf = "";
    for (const item of env.output) {
      if (Array.isArray(item?.content)) {
        for (const part of item.content) {
          if (typeof part?.text === "string") {
            buf += part.text;
          }
        }
      }
    }
    answer = buf;
  }

  const cards: CatalogCard[] = [];
  const seen = new Set<string>();
  const add = (list: CatalogCard[]) => {
    for (const c of list) {
      const k = firstNonEmpty(c.id, c.title);
      if (!k || seen.has(k)) continue;
      seen.add(k);
      cards.push(c);
    }
  };
  if (Array.isArray(env.cards)) {
    for (const wc of env.cards) add([wireToCatalogCard(wc)]);
  }
  if (Array.isArray(env.results)) {
    for (const wc of env.results) add([wireToCatalogCard(wc)]);
  }
  if (env.movie) {
    add(extractEmbeddedCards(env.movie));
  }
  return { answer, cards };
}

async function aiFallbackBrowse(
  prompt: string,
  partialAnswer: string,
  emitDelta: ((chunk: string) => void) | undefined,
  cause: unknown,
): Promise<AISearchResult> {
  try {
    const page = await browseCatalog({ query: prompt, page: 1, limit: 12 });
    let answer = trimStr(partialAnswer);
    if (!answer) {
      answer =
        page.cards.length > 0
          ? "AI 智能找片暂不可用，已切换快速检索结果。"
          : "未找到匹配的影视作品。";
      if (emitDelta) {
        emitDelta(answer);
      }
    }
    return {
      answer,
      cards: page.cards,
    };
  } catch (berr) {
    if (cause instanceof Error) throw cause;
    throw berr;
  }
}

export async function aiSearch(
  prompt: string,
  emitDelta?: (chunk: string) => void,
): Promise<AISearchResult> {
  const cleanPrompt = trimStr(prompt);
  if (!cleanPrompt) {
    throw new Error("dongpian: empty search prompt");
  }

  try {
    await ensureSessionCookie();
  } catch (err) {
    return aiFallbackBrowse(cleanPrompt, "", emitDelta, err);
  }

  const bodyText = JSON.stringify({
    model: AI_MODEL_NAME,
    input: cleanPrompt,
    stream: true,
    metadata: { search_mode: "thinking" },
  });

  let resp: Response;
  let preReadErrorBody: string | undefined;
  try {
    const opened = await openSignedStream("POST", "/v1/responses", bodyText, {
      Accept: "text/event-stream",
    });
    resp = opened.resp;
    preReadErrorBody = opened.preReadErrorBody;
  } catch (err) {
    return aiFallbackBrowse(cleanPrompt, "", emitDelta, err);
  }

  if (resp.status < 200 || resp.status >= 300) {
    const errText = preReadErrorBody !== undefined ? preReadErrorBody : await resp.text();
    return aiFallbackBrowse(cleanPrompt, "", emitDelta, parseAPIError(resp.status, errText));
  }

  const ct = (resp.headers.get("content-type") || "").toLowerCase();
  if (ct.includes("application/json") && !ct.includes("event-stream")) {
    try {
      const jsonObj = await resp.json();
      const res = parseCompletedAIObject(jsonObj);
      if (res.answer && emitDelta) {
        emitDelta(res.answer);
      }
      return res;
    } catch (err) {
      return aiFallbackBrowse(cleanPrompt, "", emitDelta, err);
    }
  }

  let answer = "";
  const cards: CatalogCard[] = [];
  const seenCards = new Set<string>();
  let eventName = "";
  let dataLines: string[] = [];
  let streamErr: Error | null = null;

  const addCards = (list: CatalogCard[]) => {
    for (const c of list) {
      const k = firstNonEmpty(c.id, c.title);
      if (!k || seenCards.has(k)) continue;
      seenCards.add(k);
      cards.push(c);
    }
  };

  const flushFrame = (): boolean => {
    if (dataLines.length === 0) {
      eventName = "";
      return false;
    }
    const payload = dataLines.join("\n");
    const ev = eventName;
    eventName = "";
    dataLines = [];

    if (payload.trim() === "[DONE]") {
      return true;
    }
    let env: any;
    try {
      env = JSON.parse(payload);
    } catch {
      return false;
    }
    const kind = firstNonEmpty(ev, env?.type);
    if (kind === "response.output_text.delta") {
      if (typeof env?.delta === "string" && env.delta !== "") {
        answer += env.delta;
        if (emitDelta) {
          emitDelta(env.delta);
        }
      }
    } else if (kind === "response.failed" || kind === "error") {
      const msg =
        firstNonEmpty(
          env?.error?.message,
          env?.error?.code,
          env?.response?.error?.message,
          env?.response?.error?.code,
          env?.message,
        ) || "dongpian: AI response failed";
      streamErr = new Error(msg);
      return true;
    } else if (kind === "response.completed") {
      if (env?.response) {
        const completed = parseCompletedAIObject(env.response);
        if (!answer && completed.answer) {
          answer = completed.answer;
          if (emitDelta) {
            emitDelta(completed.answer);
          }
        }
        addCards(completed.cards);
      }
    }

    if (Array.isArray(env?.cards)) {
      for (const wc of env.cards) addCards([wireToCatalogCard(wc)]);
    }
    if (Array.isArray(env?.results)) {
      for (const wc of env.results) addCards([wireToCatalogCard(wc)]);
    }
    for (const blob of [env?.preview, env?.item, env?.tool]) {
      if (blob) addCards(extractEmbeddedCards(blob));
    }
    return false;
  };

  const processLine = (rawLine: string): boolean => {
    const line = rawLine.replace(/\r$/, "");
    if (line === "") {
      return flushFrame();
    }
    if (line.startsWith("event:")) {
      eventName = line.slice("event:".length).trim();
      return false;
    }
    if (line.startsWith("data:")) {
      dataLines.push(line.slice("data:".length).replace(/^ +/, ""));
    }
    return false;
  };

  try {
    if (resp.body) {
      const reader = resp.body.getReader();
      const decoder = new TextDecoder();
      let carry = "";
      let shouldStop = false;
      while (!shouldStop) {
        const { done, value } = await reader.read();
        if (done) {
          carry += decoder.decode();
          break;
        }
        carry += decoder.decode(value, { stream: true });
        let nlIdx: number;
        while ((nlIdx = carry.indexOf("\n")) >= 0) {
          const line = carry.slice(0, nlIdx);
          carry = carry.slice(nlIdx + 1);
          if (processLine(line)) {
            shouldStop = true;
            try {
              await reader.cancel();
            } catch {
              // ignore reader cancel error
            }
            break;
          }
        }
      }
      if (!shouldStop && carry !== "") {
        processLine(carry);
      }
      if (!shouldStop && dataLines.length > 0) {
        flushFrame();
      }
    } else {
      const fullText = await resp.text();
      for (const line of fullText.split("\n")) {
        if (processLine(line)) break;
      }
      if (dataLines.length > 0) flushFrame();
    }
  } catch (err) {
    streamErr = err instanceof Error ? err : new Error(String(err));
  }

  if (streamErr) {
    if (cards.length > 0 && answer !== "") {
      return { answer, cards };
    }
    return aiFallbackBrowse(cleanPrompt, answer, emitDelta, streamErr);
  }
  if (cards.length === 0 && answer.trim() === "") {
    return aiFallbackBrowse(cleanPrompt, "", emitDelta, null);
  }
  return { answer, cards };
}

function pickQuota(q: any): { used: number; limit: number; ok: boolean } {
  if (!q || typeof q !== "object") return { used: 0, limit: 0, ok: false };
  let used = 0;
  let limit = 0;
  let ok = false;
  for (const k of ["used_tokens", "usedTokens", "quota_used"]) {
    if (typeof q[k] === "number" && Number.isFinite(q[k])) {
      used = Math.trunc(q[k]);
      ok = true;
      break;
    }
  }
  for (const k of ["limit_tokens", "limitTokens", "quota_max"]) {
    if (typeof q[k] === "number" && Number.isFinite(q[k])) {
      limit = Math.trunc(q[k]);
      ok = true;
      break;
    }
  }
  return { used, limit, ok };
}

function parseQuotaSummary(rawText: string): { used: number; limit: number } {
  try {
    const env = JSON.parse(rawText);
    for (const cand of [env, env?.quota, env?.quota_snapshot]) {
      const got = pickQuota(cand);
      if (got.ok) {
        return { used: got.used, limit: got.limit };
      }
    }
  } catch {
    // ignore
  }
  return { used: 0, limit: 0 };
}

export async function authStatus(): Promise<AuthInfo> {
  if (!hasActiveSessionCookie()) {
    return { signed_in: false, is_guest: false };
  }
  const isImportedAuth = host.kvGet("__session_authenticated") === "true";
  const info: AuthInfo = {
    signed_in: isImportedAuth,
    is_guest: !isImportedAuth,
    user_id: isImportedAuth ? "" : trimStr(host.kvGet("guest_user_id")),
    nickname: isImportedAuth ? "" : trimStr(host.kvGet("guest_nickname")),
    quota_used: 0,
    quota_max: 0,
  };

  const meRes = await doSignedRequestText("GET", "/v1/users/me");
  if (meRes.status === 401) {
    return { signed_in: false, is_guest: false };
  }
  if (meRes.status >= 200 && meRes.status < 300) {
    try {
      const me = JSON.parse(meRes.rawText);
      const uid = firstNonEmpty(me?.id, me?.user?.id);
      const nick = firstNonEmpty(
        me?.display_name,
        me?.nickname,
        me?.user?.display_name,
        me?.user?.nickname,
      );
      const role = firstNonEmpty(me?.role, me?.user?.role).toLowerCase();
      const authBool =
        typeof me?.authenticated === "boolean"
          ? me.authenticated
          : typeof me?.user?.authenticated === "boolean"
            ? me.user.authenticated
            : undefined;
      if (uid) info.user_id = uid;
      if (nick) info.nickname = nick;
      if (authBool === true || isImportedAuth) {
        info.signed_in = true;
        info.is_guest = false;
      } else if (role === "guest" || authBool === false) {
        info.signed_in = false;
        info.is_guest = true;
      }
    } catch {
      // ignore malformed me JSON
    }
  }

  try {
    const qRes = await doSignedRequestText("GET", "/v1/users/me/quota?view=summary");
    if (qRes.status >= 200 && qRes.status < 300) {
      const { used, limit } = parseQuotaSummary(qRes.rawText);
      info.quota_used = used;
      info.quota_max = limit;
    }
  } catch {
    // quota summary is best-effort
  }

  return info;
}

function parseSessionCookieToken(raw: string): string {
  let s = trimStr(raw);
  if (s.toLowerCase().startsWith("cookie:")) {
    s = s.slice("cookie:".length).trim();
  }
  if (!s || /[\r\n]/.test(s)) {
    throw new Error("dongpian: invalid cookie value");
  }
  if (!s.includes("=")) {
    const tok = s.replace(/^["'\s]+|["'\s]+$/g, "");
    if (!tok || tok.includes(";")) {
      throw new Error("dongpian: invalid session token");
    }
    return tok;
  }
  for (const part of s.split(";")) {
    const trimmed = part.trim();
    if (!trimmed) continue;
    const eq = trimmed.indexOf("=");
    if (eq < 0) continue;
    const k = trimmed.slice(0, eq).trim();
    const v = trimmed
      .slice(eq + 1)
      .trim()
      .replace(/^"+|"+$/g, "");
    if (IGNORED_COOKIE_ATTRS.has(k.toLowerCase())) {
      continue;
    }
    if (k === SESSION_COOKIE_NAME && v !== "") {
      return v;
    }
  }
  throw new Error("dongpian: cookie missing ai_movie_session");
}

export function importCookie(raw: string): void {
  const tok = parseSessionCookieToken(raw);
  host.kvSet("guest_session_token", null);
  host.importCookie(`${SESSION_COOKIE_NAME}=${tok}`, currentBaseURL());
}

export function logout(): void {
  host.kvSet("guest_session_token", null);
  host.kvSet("guest_user_id", null);
  host.kvSet("guest_nickname", null);
  host.clearCookies();
}
