// api.ts — Twitter / X (x-web Relay GraphQL + REST 1.1) 协议边界与领域归一化层。
// 纯 TypeScript（moejs 运行时）：不使用 TextEncoder / crypto / atob / Node 内置模块。

declare const host: {
  config(): { baseUrl: string; proxyUrl: string; direct: boolean };
  nowMillis(): number;
  randomHex(numBytes?: number): string;
  kvGet(key: string): string | undefined;
  kvSet(key: string, value: string | null | undefined): void;
  cacheGet?(key: string, reserve?: boolean): string;
  cacheSet?(key: string, value: string): void;
  getCookieHeader(rawUrl: string): string;
  importCookie(rawCookie: string, targetUrl?: string): void;
  clearCookies(): void;
};

export const BEARER_TOKEN =
  "AAAAAAAAAAAAAAAAAAAAANRILgAAAAAAnNwIzUejRCOuH5E6I8xnZz4puTs%3D1Zv7ttfk8LF81IUq16cHjhLTvJu4FA33AGWWjCpTnA";

export const UA =
  "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/133.0.0.0 Safari/537.36";

export const X_ORIGIN = "https://x.com";
export const X_REFERER = "https://x.com/";
const DEFAULT_API_BASE = "https://api.x.com";

export interface GraphQLOp {
  readonly id: string;
  readonly name: string;
}

export const OPS = {
  HomeTimeline: { id: "JQH7Fdx5lQd73Qgycf-BNg", name: "HomeTimeline" },
  HomeLatestTimelineQuery: { id: "sFLKAE3ANfxMeG59Ck3JiQ", name: "HomeLatestTimelineQuery" },
  SearchByRawQuery: { id: "AkFZ4-ZZ1IHvU36IZ7E5hA", name: "SearchByRawQuery" },
  GlobalTrendingTimelineLoggedOut: { id: "kZ3DGKMYz5BQWIzZKeDNbA", name: "GlobalTrendingTimelineLoggedOut" },
  GlobalTrendingSearchTimelineLoggedOut: { id: "fEKtqHwKs8Ltk_5_O5D9Dg", name: "GlobalTrendingSearchTimelineLoggedOut" },
  TweetDetail: { id: "EPqEz6z4WlUBptr1zuatYA", name: "TweetDetail" },
  TweetResultByRestId: { id: "tUvvDUpn1GKgBA9IWl6F_Q", name: "TweetResultByRestId" },
  UserByScreenName: { id: "GKel4CWaF_QgTXfO5guBEA", name: "UserByScreenName" },
  UserByRestId: { id: "mxaYWwt52eAb6OAzYHMVzg", name: "UserByRestId" },
  UserTweets: { id: "tLLHhQsPRaCEmDWj0x4j1w", name: "UserTweets" },
  UserPhotoTimeline: { id: "Xvd-ZRIZHnuUBJ_zo2pF8w", name: "UserPhotoTimeline" },
  UserVideoTimeline: { id: "nBhmuj9aWeJpTDdP8WE68Q", name: "UserVideoTimeline" },
  Likes: { id: "T3d9dQSqYsXq277yhUgNJQ", name: "Likes" },
  BookmarkTimeline: { id: "zdOCBXQfwDyy6ZJ0aTtvQw", name: "BookmarkTimeline" },
  viewerQuery: { id: "sUuqkmiut_Gy0VhiipdyZw", name: "viewerQuery" },
  FavoriteTweet: { id: "gWHQmsY1Atd_XuOoMR2v5A", name: "FavoriteTweet" },
  FavoriteTweetFallback: { id: "lI07N6Otwv1PhnEgXILM7A", name: "FavoriteTweet" },
  UnfavoriteTweet: { id: "jd_5MSDRzKH4MJ3c4BmrqQ", name: "likeButtonControlUnfavoriteMutation" },
  UnfavoriteTweetFallback: { id: "ZYKSe-w7KEslx3JhSIk5LA", name: "UnfavoriteTweet" },
  CreateRetweet: { id: "mbRO74GrOvSfRcJnlMapnQ", name: "CreateRetweet" },
  CreateRetweetFallback: { id: "lBRHQaQKWQwF0eaGzH209w", name: "CreateRetweet" },
  DeleteRetweet: { id: "ZyZigVsNiFO6v1dEks1eWg", name: "DeleteRetweet" },
  DeleteRetweetFallback: { id: "TSIYEnua4u_yleM5nrWzFw", name: "retweetButtonUnretweetMutation" },
  BookmarkAdd: { id: "9559L3Eb62SZndMSVHIeNw", name: "BookmarkAdd" },
  BookmarkAddFallback: { id: "aoDbu3RHznuiSkQ9aNM67Q", name: "CreateBookmark" },
  BookmarkDelete: { id: "jTTS9lZmxUq-eYwmY8pHiA", name: "BookmarkDelete" },
  BookmarkDeleteFallback: { id: "Wlmlj2-xzyS1GN3a6cj-mQ", name: "DeleteBookmark" },
  CreateTweet: { id: "poHXzt5F8IDQiUpKL2R0QQ", name: "CreateTweet" },
} as const;

const USER_BY_REST_ID_FEATURES = [
  "hidden_profile_subscriptions_enabled",
  "profile_label_improvements_pcf_label_in_post_enabled",
  "responsive_web_profile_redirect_enabled",
  "rweb_tipjar_consumption_enabled",
  "verified_phone_label_enabled",
  "highlights_tweets_tab_ui_enabled",
  "responsive_web_twitter_article_notes_tab_enabled",
  "subscriptions_feature_can_gift_premium",
  "creator_subscriptions_tweet_preview_api_enabled",
  "responsive_web_graphql_timeline_navigation_enabled",
] as const;

const USER_BY_REST_ID_TOGGLES = [
  "withPayments",
  "withDmBlocks",
  "withAuxiliaryUserLabels",
] as const;

const RWEB_TIMELINE_FEATURES = [
  "rweb_video_screen_enabled",
  "rweb_cashtags_enabled",
  "responsive_web_jetfuel_supplementary_frame_enabled",
  "profile_label_improvements_pcf_label_in_post_enabled",
  "responsive_web_profile_redirect_enabled",
  "rweb_tipjar_consumption_enabled",
  "verified_phone_label_enabled",
  "creator_subscriptions_tweet_preview_api_enabled",
  "responsive_web_graphql_timeline_navigation_enabled",
  "premium_content_api_read_enabled",
  "communities_web_enable_tweet_community_results_fetch",
  "c9s_tweet_anatomy_moderator_badge_enabled",
  "responsive_web_grok_analyze_button_fetch_trends_enabled",
  "responsive_web_grok_analyze_post_followups_enabled",
  "rweb_cashtags_composer_attachment_enabled",
  "responsive_web_jetfuel_frame",
  "rweb_sports_post_context_enabled",
  "x_elections_post_context_enabled",
  "responsive_web_grok_share_attachment_enabled",
  "responsive_web_grok_annotations_enabled",
  "articles_preview_enabled",
  "responsive_web_edit_tweet_api_enabled",
  "rweb_conversational_replies_downvote_enabled",
  "graphql_is_translatable_rweb_tweet_is_translatable_enabled",
  "view_counts_everywhere_api_enabled",
  "longform_notetweets_consumption_enabled",
  "responsive_web_twitter_article_tweet_consumption_enabled",
  "content_disclosure_indicator_enabled",
  "content_disclosure_ai_generated_indicator_enabled",
  "responsive_web_grok_show_grok_translated_post",
  "responsive_web_grok_analysis_button_from_backend",
  "post_ctas_fetch_enabled",
  "freedom_of_speech_not_reach_fetch_enabled",
  "standardized_nudges_misinfo",
  "tweet_with_visibility_results_prefer_gql_limited_actions_policy_enabled",
  "longform_notetweets_rich_text_read_enabled",
  "longform_notetweets_inline_media_enabled",
  "responsive_web_nested_quote_preview_enabled",
  "responsive_web_grok_image_annotation_enabled",
  "responsive_web_grok_imagine_annotation_enabled",
  "responsive_web_made_on_x_label_enabled",
  "responsive_web_grok_community_note_auto_translation_is_enabled",
  "responsive_web_enhance_cards_enabled",
] as const;

const RWEB_TIMELINE_TOGGLES = [
  "withPayments",
  "withDmBlocks",
  "withAuxiliaryUserLabels",
  "withArticleRichContentState",
  "withArticlePlainText",
  "withArticleSummaryText",
  "withArticleVoiceOver",
  "withGrokAnalyze",
  "withDisallowedReplyControls",
] as const;

const KV_GUEST_TOKEN = "tw_guest_token";
const KV_GUEST_TOKEN_AT = "tw_guest_token_at";
const KV_VIEWER_SN = "tw_viewer_sn";
const KV_VIEWER_RID = "tw_viewer_rid";
const KV_EPOCH = "tw_cache_epoch";
const KV_HOME_TOP = "tw_home_top";
const KV_HOME_SEEN = "tw_home_seen";
const KV_GUEST_SEEN = "tw_guest_seen:";
const KV_GUEST_NEXT = "tw_guest_next:";
const GUEST_TOKEN_TTL_MS = 20 * 60 * 1000;
const TWEET_CACHE_TTL_MS = 5 * 60 * 1000;
const COMMENTS_CACHE_TTL_MS = 60 * 1000;

export class ApiError extends Error {
  status: number;
  code: number;

  constructor(message: string, status = 0, code = 0) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

// ---------- 归一化领域模型 ----------

export interface NormalizedTranslation {
  text: string;
  sourceLang: string;
  provider: string;
}

export type VerifiedKind = "" | "blue" | "business" | "government";

export interface NormalizedUser {
  restId: string;
  screenName: string;
  name: string;
  avatar: string;
  banner: string;
  verified: VerifiedKind;
  avatarSquare: boolean;
  bio: string;
  bioTranslation?: NormalizedTranslation;
  bioTranslatable: boolean;
  location: string;
  followers: number;
  followingCount: number;
  tweetsCount: number;
  following: boolean;
}

export interface NormalizedLinkCard {
  kind: "article" | "link";
  url: string;
  domain: string;
  title: string;
  description: string;
  imageUrl: string;
  imageAspect: number;
}

export interface NormalizedPhoto {
  url: string;
  thumbUrl: string;
  width: number;
  height: number;
  aspect: number;
}

export interface NormalizedVideoVariant {
  id: string;
  label: string;
  url: string;
  urlKind: "mp4" | "hls";
  bitrate: number;
  quality: string;
}

export interface NormalizedMention {
  id: string;
  name: string;
  token: string;
}

export interface NormalizedQuotedTweet {
  id: string;
  author: NormalizedUser;
  createdAtMs: number;
  fullText: string;
  posterUrl: string;
  posterAspect: number;
  playable: boolean;
  translation?: NormalizedTranslation;
  translatable: boolean;
}

export interface NormalizedTweet {
  id: string;
  fullText: string;
  title: string;
  createdAtMs: number;
  author: NormalizedUser;
  playable: boolean;
  isGif: boolean;
  durationMs: number;
  posterUrl: string;
  posterAspect: number;
  photos: NormalizedPhoto[];
  videoVariants: NormalizedVideoVariant[];
  hashtags: string[];
  mentions: NormalizedMention[];
  likes: number;
  retweets: number;
  replies: number;
  bookmarks: number;
  views: number;
  favorited: boolean;
  bookmarked: boolean;
  retweeted: boolean;
  repostedBy?: string;
  pinned?: boolean;
  linkCard?: NormalizedLinkCard;
  quoted?: NormalizedQuotedTweet;
  translation?: NormalizedTranslation;
  translatable: boolean;
  inReplyToScreenName: string;
  replyMentions: string[]; // 回复开头自动带上的 @，正文里已去掉
}

export interface TimelineResult {
  tweets: NormalizedTweet[];
  nextCursor: string;
  topCursor?: string;
}

export interface ReplyThread {
  root: NormalizedTweet;
  replies: NormalizedTweet[];
  replyCursor: string;
  replyHasMore: boolean;
}

export interface TweetDetailResult {
  focal: NormalizedTweet | null;
  threads: ReplyThread[];
  nextCursor: string;
}

export interface SessionState {
  signedIn: boolean;
  authToken: string;
  ct0: string;
}

// ---------- 基础工具 ----------

export function trimStr(v: unknown): string {
  return typeof v === "string" ? v.trim() : "";
}

export function parseNum(v: unknown): number {
  if (typeof v === "number") return Number.isFinite(v) ? Math.trunc(v) : 0;
  if (typeof v === "string") {
    const n = parseInt(v, 10);
    return Number.isFinite(n) ? n : 0;
  }
  return 0;
}

export function nowMs(): number {
  try {
    const n = host.nowMillis();
    if (typeof n === "number" && n > 0) return n;
  } catch { /* fallback */ }
  return Date.now();
}

export function kvGet(key: string): string {
  return host.kvGet(key) || "";
}

export function kvSet(key: string, val: string): void {
  host.kvSet(key, val);
}

export function isNumericID(s: string): boolean {
  return /^\d+$/.test(s);
}

// Base URL 路由：默认（或 https://x.com / https://twitter.com）走 https://api.x.com，
// 测试覆盖为 loopback（如 httptest.NewServer）时直接走覆盖地址。
export function apiBase(): string {
  const raw = trimStr(host.config()?.baseUrl).replace(/\/+$/, "");
  if (!raw) return DEFAULT_API_BASE;
  const lower = raw.toLowerCase();
  if (
    lower === "https://x.com" ||
    lower === "https://www.x.com" ||
    lower === "https://twitter.com" ||
    lower === "https://www.twitter.com"
  ) {
    return DEFAULT_API_BASE;
  }
  return raw;
}

export function isLoopbackBase(): boolean {
  const base = apiBase().toLowerCase();
  return (
    base.startsWith("http://127.0.0.1") ||
    base.startsWith("http://localhost") ||
    base.startsWith("http://[::1]") ||
    base.startsWith("https://127.0.0.1") ||
    base.startsWith("https://localhost")
  );
}

// ---------- Cookie & 会话 ----------

function parseCookieHeader(header: string): Record<string, string> {
  const out: Record<string, string> = {};
  if (!header) return out;
  for (const part of header.split(";")) {
    const idx = part.indexOf("=");
    if (idx <= 0) continue;
    const k = part.slice(0, idx).trim();
    const v = part.slice(idx + 1).trim();
    if (k && v) out[k] = v;
  }
  return out;
}

export function getSession(): SessionState {
  const cookies = parseCookieHeader(host.getCookieHeader("https://x.com/"));
  if ((!cookies.auth_token || !cookies.ct0) && isLoopbackBase()) {
    const local = parseCookieHeader(host.getCookieHeader(apiBase() + "/"));
    if (!cookies.auth_token && local.auth_token) cookies.auth_token = local.auth_token;
    if (!cookies.ct0 && local.ct0) cookies.ct0 = local.ct0;
  }
  const authToken = trimStr(cookies.auth_token);
  const ct0 = trimStr(cookies.ct0);
  return {
    signedIn: Boolean(authToken && ct0),
    authToken,
    ct0,
  };
}

function isAllowedTwitterDomain(domain: unknown): boolean {
  const d = trimStr(domain).toLowerCase().replace(/^\.+/, "");
  if (!d) return true;
  return (
    d === "x.com" ||
    d.endsWith(".x.com") ||
    d === "twitter.com" ||
    d.endsWith(".twitter.com")
  );
}

function parseExpirationSec(v: unknown): number {
  if (typeof v === "number") return Number.isFinite(v) ? v : 0;
  if (typeof v === "string") {
    const n = parseFloat(v.trim());
    return Number.isFinite(n) ? n : 0;
  }
  return 0;
}

function unescapeCmdCurl(s: string): string {
  const joined = s.replace(/\^\r?\n/g, " ");
  let out = "";
  for (let i = 0; i < joined.length; i++) {
    if (joined[i] === "^" && i + 1 < joined.length) {
      i++;
      out += joined[i];
    } else {
      out += joined[i];
    }
  }
  return out;
}

function unescapeJSString(s: string): string {
  let out = "";
  for (let i = 0; i < s.length; i++) {
    if (s[i] === "\\" && i + 1 < s.length) {
      const next = s[i + 1];
      if (next === '"' || next === "'" || next === "\\") {
        out += next;
        i++;
        continue;
      }
    }
    out += s[i];
  }
  return out;
}

function extractCurlCookieHeader(raw: string): string {
  let flat = raw;
  if (/\^\r?\n/.test(flat) || /\^"/.test(flat)) {
    flat = unescapeCmdCurl(flat);
  }
  flat = flat.replace(/\\\r?\n/g, " ");

  const singleCookie = /(?:^|\s)(?:-b|--cookie)\s+\$?'([^']*)'/i.exec(flat);
  if (singleCookie && singleCookie[1]) return singleCookie[1].trim();

  const doubleCookie = /(?:^|\s)(?:-b|--cookie)\s+"((?:\\.|[^"\\])*)"/i.exec(flat);
  if (doubleCookie && doubleCookie[1]) return unescapeJSString(doubleCookie[1]).trim();

  const singleHeader = /(?:^|\s)(?:-H|--header)\s+\$?'cookie\s*:\s*([^']*)'/i.exec(flat);
  if (singleHeader && singleHeader[1]) return singleHeader[1].trim();

  const doubleHeader = /(?:^|\s)(?:-H|--header)\s+"cookie\s*:\s*((?:\\.|[^"\\])*)"/i.exec(flat);
  if (doubleHeader && doubleHeader[1]) return unescapeJSString(doubleHeader[1]).trim();

  return "";
}

function looksLikeFetch(raw: string): boolean {
  return /^(?:await\s+)?fetch\s*\(/i.test(raw);
}

function extractFetchCookieHeader(raw: string): string {
  const doubleRe = /(?:^|[\s,{])["']?cookie["']?\s*:\s*"((?:\\.|[^"\\])*)"/i;
  const dm = doubleRe.exec(raw);
  if (dm && dm[1]) return unescapeJSString(dm[1]).trim();

  const singleRe = /(?:^|[\s,{])["']?cookie["']?\s*:\s*'((?:\\.|[^'\\])*)'/i;
  const sm = singleRe.exec(raw);
  if (sm && sm[1]) return unescapeJSString(sm[1]).trim();

  return "";
}

function looksLikeNetscape(raw: string): boolean {
  if (raw.includes("# Netscape HTTP Cookie File") || raw.includes("# HTTP Cookie File")) {
    return true;
  }
  for (const rawLine of raw.split(/\r?\n/)) {
    let line = rawLine.trim();
    if (!line) continue;
    if (/^#HttpOnly_/i.test(line)) {
      line = line.slice("#HttpOnly_".length);
    } else if (line.startsWith("#")) {
      continue;
    }
    return line.split("\t").length >= 7;
  }
  return false;
}

export function parseImportedCookies(rawInput: string): { pairs: Array<[string, string]>; map: Record<string, string> } {
  let raw = trimStr(rawInput);
  if (!raw) return { pairs: [], map: {} };

  const pairs: Array<[string, string]> = [];
  const map: Record<string, string> = {};
  const addPair = (kRaw: unknown, vRaw: unknown) => {
    const k = trimStr(kRaw).replace(/[\r\n;]/g, "");
    const v = trimStr(vRaw).replace(/^"+|"+$/g, "").replace(/[\r\n;]/g, "");
    if (!k || !v) return;
    map[k] = v;
    const existing = pairs.findIndex(([pk]) => pk === k);
    if (existing >= 0) pairs[existing][1] = v;
    else pairs.push([k, v]);
  };

  const nowSec = nowMs() / 1000;

  if (/^curl(?:\.exe)?[\s\t]/i.test(raw)) {
    const extracted = extractCurlCookieHeader(raw);
    if (!extracted) return { pairs, map };
    raw = extracted;
  } else if (looksLikeFetch(raw)) {
    const extracted = extractFetchCookieHeader(raw);
    if (!extracted) return { pairs, map };
    raw = extracted;
  } else if (raw.startsWith("[") || raw.startsWith("{")) {
    try {
      const parsed = JSON.parse(raw);
      const list = Array.isArray(parsed)
        ? parsed
        : Array.isArray(parsed?.cookies)
          ? parsed.cookies
          : null;
      if (list) {
        for (const item of list) {
          if (!item || typeof item !== "object") continue;
          if (!isAllowedTwitterDomain(item.domain)) continue;
          const expSec = parseExpirationSec(item.expirationDate) || parseExpirationSec(item.expires);
          if (expSec > 0 && expSec <= nowSec) continue;
          addPair(item.name, item.value);
        }
        return { pairs, map };
      }
      const wrappedCookie =
        typeof parsed?.cookie === "string"
          ? parsed.cookie
          : typeof parsed?.Cookie === "string"
            ? parsed.Cookie
            : typeof parsed?.headers?.cookie === "string"
              ? parsed.headers.cookie
              : typeof parsed?.headers?.Cookie === "string"
                ? parsed.headers.Cookie
                : "";
      if (wrappedCookie) {
        return parseImportedCookies(wrappedCookie);
      }
    } catch {
      // 不是合法 JSON，按标准 key=value 列表解析
    }
  } else if (looksLikeNetscape(raw)) {
    for (const rawLine of raw.split(/\r?\n/)) {
      let line = rawLine.trim();
      if (!line) continue;
      if (/^#HttpOnly_/i.test(line)) {
        line = line.slice("#HttpOnly_".length);
      } else if (line.startsWith("#")) {
        continue;
      }
      const parts = line.split("\t");
      if (parts.length < 7) continue;
      if (!isAllowedTwitterDomain(parts[0])) continue;
      const expSec = parseExpirationSec(parts[4]);
      if (expSec > 0 && expSec <= nowSec) continue;
      addPair(parts[5], parts.slice(6).join("\t"));
    }
    return { pairs, map };
  }

  if (/^cookie\s*:/i.test(raw)) {
    raw = raw.replace(/^cookie\s*:/i, "").trim();
  }
  const normalized = raw.replace(/\r?\n/g, "; ");
  for (const part of normalized.split(";")) {
    const idx = part.indexOf("=");
    if (idx <= 0) continue;
    addPair(part.slice(0, idx), part.slice(idx + 1));
  }
  return { pairs, map };
}

export function importCookie(raw: string): void {
  const { pairs, map } = parseImportedCookies(raw);
  if (!map.auth_token || !map.ct0) {
    throw new Error("导入失败：Cookie 中缺少 auth_token 或 ct0，请在已登录的 x.com 页面复制完整 Cookie");
  }
  const cookieStr = pairs.map(([k, v]) => `${k}=${v}`).join("; ");
  host.importCookie(cookieStr, "https://twitter.com/");
  host.importCookie(cookieStr, "https://x.com/");
  if (isLoopbackBase()) {
    host.importCookie(cookieStr);
  }
  kvSet(KV_GUEST_TOKEN, "");
  kvSet(KV_GUEST_TOKEN_AT, "");
  kvSet(KV_VIEWER_SN, "");
  kvSet(KV_VIEWER_RID, "");
  kvSet(KV_HOME_TOP, "");
  kvSet(KV_HOME_SEEN, "");
  invalidateCaches();
}

export function logoutSession(): void {
  host.clearCookies();
  kvSet(KV_GUEST_TOKEN, "");
  kvSet(KV_GUEST_TOKEN_AT, "");
  kvSet(KV_VIEWER_SN, "");
  kvSet(KV_VIEWER_RID, "");
  kvSet(KV_HOME_TOP, "");
  kvSet(KV_HOME_SEEN, "");
  invalidateCaches();
}

// ---------- 跨 worker 缓存（tweet、评论、user screenName <-> restId） ----------

function currentEpoch(): string {
  let e = kvGet(KV_EPOCH);
  if (!e) {
    e = host.randomHex(6) || "1";
    kvSet(KV_EPOCH, e);
  }
  return e;
}

export function invalidateCaches(): void {
  kvSet(KV_EPOCH, host.randomHex(6) || String(nowMs()));
  if (host.cacheSet) host.cacheSet("", "");
}

interface UserMapStore {
  byScreen: Record<string, string>;
  byId: Record<string, string>;
  order: string[];
}

const USER_MAP_KEY = "tw_user_map";

function readUserMap(): UserMapStore {
  try {
    const raw = host.cacheGet ? host.cacheGet(USER_MAP_KEY) : kvGet(USER_MAP_KEY);
    if (raw) {
      const parsed = JSON.parse(raw);
      if (parsed && parsed.byScreen && parsed.byId) return parsed as UserMapStore;
    }
  } catch { /* ignore */ }
  return { byScreen: {}, byId: {}, order: [] };
}

function writeUserMap(store: UserMapStore): void {
  const raw = JSON.stringify(store);
  if (host.cacheSet) host.cacheSet(USER_MAP_KEY, raw);
  else kvSet(USER_MAP_KEY, raw);
}

export function rememberUser(screenName: string, restId: string): void {
  const sn = trimStr(screenName).replace(/^@/, "");
  const rid = trimStr(restId);
  if (!sn || !rid) return;
  const key = sn.toLowerCase();
  const store = readUserMap();
  if (store.byScreen[key] === rid && store.byId[rid] === sn) return;
  store.byScreen[key] = rid;
  store.byId[rid] = sn;
  store.order = store.order.filter((k) => k !== key);
  store.order.push(key);
  while (store.order.length > 200) {
    const evicted = store.order.shift();
    if (evicted) {
      const oldId = store.byScreen[evicted];
      delete store.byScreen[evicted];
      if (oldId && store.byId[oldId]?.toLowerCase() === evicted) {
        delete store.byId[oldId];
      }
    }
  }
  writeUserMap(store);
}

export function lookupRestId(screenName: string): string {
  const sn = trimStr(screenName).replace(/^@/, "").toLowerCase();
  if (!sn) return "";
  return readUserMap().byScreen[sn] || "";
}

export function lookupScreenName(restId: string): string {
  const rid = trimStr(restId);
  if (!rid) return "";
  return readUserMap().byId[rid] || "";
}

export function cacheTweet(tweet: NormalizedTweet): void {
  if (!tweet?.id || !host.cacheSet) return;
  const payload = JSON.stringify({ epoch: currentEpoch(), at: nowMs(), tweet });
  host.cacheSet("tw_tweet:" + tweet.id, payload);
}

export function getCachedTweet(id: string): NormalizedTweet | null {
  if (!id || !host.cacheGet) return null;
  try {
    const raw = host.cacheGet("tw_tweet:" + id);
    if (!raw) return null;
    const parsed = JSON.parse(raw);
    if (parsed.epoch !== currentEpoch() || nowMs() - parsed.at > TWEET_CACHE_TTL_MS) return null;
    return parsed.tweet as NormalizedTweet;
  } catch {
    return null;
  }
}

export function cacheDetailComments(workID: string, detailRes: TweetDetailResult): void {
  if (!workID || !host.cacheSet) return;
  const payload = JSON.stringify({ epoch: currentEpoch(), at: nowMs(), detailRes });
  host.cacheSet("tw_comments:" + workID, payload);
}

export function getCachedDetailComments(workID: string): TweetDetailResult | null {
  if (!workID || !host.cacheGet) return null;
  try {
    const raw = host.cacheGet("tw_comments:" + workID);
    if (!raw) return null;
    const parsed = JSON.parse(raw);
    if (parsed.epoch !== currentEpoch() || nowMs() - parsed.at > COMMENTS_CACHE_TTL_MS) return null;
    return parsed.detailRes as TweetDetailResult;
  } catch {
    return null;
  }
}

export function clearCachedDetailComments(workID: string): void {
  if (!workID || !host.cacheSet) return;
  host.cacheSet("tw_comments:" + workID, "");
}

// ---------- Relay Provided Variables & 传输层 ----------

export function relayPV(isSignedIn: boolean): Record<string, boolean> {
  return {
    __relay_internal__pv__brandpartnerlabelenabledrelayprovider: false,
    __relay_internal__pv__brandpartnerreviewenabledrelayprovider: false,
    __relay_internal__pv__composerv2enabledrelayprovider: false,
    __relay_internal__pv__replydownvoteenabledrelayprovider: false,
    __relay_internal__pv__timelineuserbioautotranslationrelayprovider: true,
    __relay_internal__pv__xclientsfeaturesappviewercansendmoneyrelayprovider: false,
    __relay_internal__pv__xclientsfeaturesappviewerisloggedinrelayprovider: isSignedIn,
    __relay_internal__pv__xclientsfeaturestranslationgroktranslatedpostenabledrelayprovider: true,
    __relay_internal__pv__xclientsfeaturestranslationnoteautotranslationenabledrelayprovider: true,
    __relay_internal__pv__xclientsfeaturestweetcomponentsgrokanalyzepostrelayprovider: false,
    __relay_internal__pv__xclientsfeaturestweetcomponentsmediavideochaptersfetchenabledrelayprovider: false,
    __relay_internal__pv__xclientsfeaturestweetcomponentspostctapostctafetchenabledrelayprovider: false,
    __relay_internal__pv__xclientsfeaturestweetcomponentssupplementaryframeenabledrelayprovider: false,
    __relay_internal__pv__xclientsfeaturestweetliveeventpostcontextliveeventpostcontextenabledrelayprovider: false,
    __relay_internal__pv__xclientsfeaturestweetsportspostcontextenabledrelayprovider: false,
  };
}

function baseHeaders(session: SessionState, guestToken?: string): Record<string, string> {
  const headers: Record<string, string> = {
    Authorization: "Bearer " + BEARER_TOKEN,
    "User-Agent": UA,
    "x-twitter-active-user": "yes",
    "x-twitter-client-language": "zh-cn",
    "Accept-Language": "zh-CN,zh;q=0.9,en;q=0.8",
    Origin: X_ORIGIN,
    Referer: X_REFERER,
    Accept: "*/*",
  };
  if (session.signedIn) {
    headers["x-twitter-auth-type"] = "OAuth2Session";
    headers["x-csrf-token"] = session.ct0;
  } else if (guestToken) {
    headers["x-guest-token"] = guestToken;
  }
  return headers;
}

export async function ensureGuestToken(forceRefresh = false): Promise<string> {
  if (!forceRefresh) {
    const cached = kvGet(KV_GUEST_TOKEN);
    const at = parseNum(kvGet(KV_GUEST_TOKEN_AT));
    if (cached && at > 0 && nowMs() - at < GUEST_TOKEN_TTL_MS) {
      return cached;
    }
  }
  const resp = await fetch(`${apiBase()}/1.1/guest/activate.json`, {
    method: "POST",
    headers: {
      Authorization: "Bearer " + BEARER_TOKEN,
      "User-Agent": UA,
      Origin: X_ORIGIN,
      Referer: X_REFERER,
    },
  });
  const text = await resp.text();
  let json: any = null;
  try { json = JSON.parse(text); } catch { /* ignore */ }
  const token = trimStr(json?.guest_token);
  if (!resp.ok || !token) {
    throw new ApiError(`X 访客令牌获取失败 (HTTP ${resp.status})`, resp.status);
  }
  kvSet(KV_GUEST_TOKEN, token);
  kvSet(KV_GUEST_TOKEN_AT, String(nowMs()));
  return token;
}

function extractApiError(json: any): { code: number; message: string } | null {
  const errs = Array.isArray(json?.errors) ? json.errors : [];
  if (!errs.length) return null;
  const first = errs[0] || {};
  return {
    code: parseNum(first.code),
    message: trimStr(first.message) || "X 接口返回错误",
  };
}

function isGuestTokenError(status: number, errInfo: { code: number; message: string } | null): boolean {
  if (status === 401 || status === 403) return true;
  if (errInfo && (errInfo.code === 239 || errInfo.code === 89)) return true;
  return false;
}

export async function gqlQuery(
  op: GraphQLOp,
  variables: Record<string, unknown>,
  includePV = true,
): Promise<any> {
  const session = getSession();
  const payloadVars = includePV ? { ...relayPV(session.signedIn), ...variables } : variables;
  // 去掉 undefined 字段，保持与 x-web 请求一致
  const cleanVars: Record<string, unknown> = {};
  for (const k of Object.keys(payloadVars)) {
    if (payloadVars[k] !== undefined) cleanVars[k] = payloadVars[k];
  }
  const url = `${apiBase()}/graphql/${op.id}/${op.name}?variables=${encodeURIComponent(JSON.stringify(cleanVars))}`;

  for (let attempt = 0; attempt < 2; attempt++) {
    const guestToken = session.signedIn ? "" : await ensureGuestToken(attempt > 0);
    const resp = await fetch(url, {
      method: "GET",
      headers: baseHeaders(session, guestToken),
    });
    const text = await resp.text();
    let json: any = null;
    try { json = JSON.parse(text); } catch { /* ignore */ }
    const errInfo = extractApiError(json);

    if (!session.signedIn && attempt === 0 && isGuestTokenError(resp.status, errInfo)) {
      kvSet(KV_GUEST_TOKEN, "");
      kvSet(KV_GUEST_TOKEN_AT, "");
      continue;
    }
    if (!resp.ok) {
      throw new ApiError(
        errInfo?.message || `X 请求 ${op.name} 失败 (HTTP ${resp.status})`,
        resp.status,
        errInfo?.code || 0,
      );
    }
    if (!json || (errInfo && !json.data)) {
      throw new ApiError(errInfo?.message || `X 请求 ${op.name} 响应无效`, resp.status, errInfo?.code || 0);
    }
    return json.data;
  }
  throw new ApiError(`X 请求 ${op.name} 失败`, 0);
}

export async function rwebGqlQuery(
  op: GraphQLOp,
  variables: Record<string, unknown>,
  featureNames: readonly string[],
  fieldToggleNames: readonly string[] = [],
): Promise<any> {
  const session = getSession();
  const cleanVars: Record<string, unknown> = {};
  for (const k of Object.keys(variables)) {
    if (variables[k] !== undefined) cleanVars[k] = variables[k];
  }
  const features: Record<string, boolean> = {};
  for (const f of featureNames) {
    features[f] = f !== "verified_phone_label_enabled";
  }
  let url =
    `${apiBase()}/graphql/${op.id}/${op.name}` +
    `?variables=${encodeURIComponent(JSON.stringify(cleanVars))}` +
    `&features=${encodeURIComponent(JSON.stringify(features))}`;
  if (fieldToggleNames.length > 0) {
    const fieldToggles: Record<string, boolean> = {};
    for (const ft of fieldToggleNames) {
      fieldToggles[ft] = false;
    }
    url += `&fieldToggles=${encodeURIComponent(JSON.stringify(fieldToggles))}`;
  }

  for (let attempt = 0; attempt < 2; attempt++) {
    const guestToken = session.signedIn ? "" : await ensureGuestToken(attempt > 0);
    const resp = await fetch(url, {
      method: "GET",
      headers: baseHeaders(session, guestToken),
    });
    const text = await resp.text();
    let json: any = null;
    try { json = JSON.parse(text); } catch { /* ignore */ }
    const errInfo = extractApiError(json);

    if (!session.signedIn && attempt === 0 && isGuestTokenError(resp.status, errInfo)) {
      kvSet(KV_GUEST_TOKEN, "");
      kvSet(KV_GUEST_TOKEN_AT, "");
      continue;
    }
    if (!resp.ok) {
      throw new ApiError(
        errInfo?.message || `X 请求 ${op.name} 失败 (HTTP ${resp.status})`,
        resp.status,
        errInfo?.code || 0,
      );
    }
    if (!json || (errInfo && !json.data)) {
      throw new ApiError(errInfo?.message || `X 请求 ${op.name} 响应无效`, resp.status, errInfo?.code || 0);
    }
    return json.data;
  }
  throw new ApiError(`X 请求 ${op.name} 失败`, 0);
}

export async function gqlMutate(
  op: GraphQLOp,
  variables: Record<string, unknown>,
  includePV = false,
): Promise<any> {
  const session = getSession();
  if (!session.signedIn) {
    throw new ApiError("请先登录 X (Twitter) 账号后再执行此操作", 401);
  }
  const payloadVars = includePV ? { ...relayPV(true), ...variables } : variables;
  const url = `${apiBase()}/graphql/${op.id}/${op.name}`;
  const resp = await fetch(url, {
    method: "POST",
    headers: {
      ...baseHeaders(session),
      "Content-Type": "application/json",
    },
    body: JSON.stringify({
      queryId: op.id,
      variables: payloadVars,
    }),
  });
  const text = await resp.text();
  let json: any = null;
  try { json = JSON.parse(text); } catch { /* ignore */ }
  const errInfo = extractApiError(json);
  if (!resp.ok || (errInfo && !json?.data)) {
    throw new ApiError(
      errInfo?.message || `X 操作 ${op.name} 失败 (HTTP ${resp.status})`,
      resp.status,
      errInfo?.code || 0,
    );
  }
  return json?.data ?? {};
}

async function gqlMutateWithFallback(
  primaryOp: GraphQLOp,
  primaryVars: Record<string, unknown>,
  fallbackOp: GraphQLOp,
  fallbackVars: Record<string, unknown>,
): Promise<any> {
  try {
    return await gqlMutate(primaryOp, primaryVars, false);
  } catch (e) {
    if (e instanceof ApiError && (e.status === 400 || e.status === 404 || e.status === 422)) {
      return await gqlMutate(fallbackOp, fallbackVars, false);
    }
    throw e;
  }
}

export async function restGet(path: string): Promise<any> {
  const session = getSession();
  for (let attempt = 0; attempt < 2; attempt++) {
    const guestToken = session.signedIn ? "" : await ensureGuestToken(attempt > 0);
    const resp = await fetch(`${apiBase()}${path}`, {
      method: "GET",
      headers: baseHeaders(session, guestToken),
    });
    const text = await resp.text();
    let json: any = null;
    try { json = JSON.parse(text); } catch { /* ignore */ }
    const errInfo = extractApiError(json);
    if (!session.signedIn && attempt === 0 && isGuestTokenError(resp.status, errInfo)) {
      kvSet(KV_GUEST_TOKEN, "");
      kvSet(KV_GUEST_TOKEN_AT, "");
      continue;
    }
    if (!resp.ok) {
      throw new ApiError(errInfo?.message || `X REST 请求失败 (HTTP ${resp.status})`, resp.status, errInfo?.code || 0);
    }
    return json;
  }
  throw new ApiError("X REST 请求失败", 0);
}

export async function restPostForm(path: string, fields: Record<string, string>): Promise<any> {
  const session = getSession();
  if (!session.signedIn) {
    throw new ApiError("请先登录 X (Twitter) 账号后再执行此操作", 401);
  }
  const params = new URLSearchParams();
  for (const k of Object.keys(fields)) {
    if (fields[k]) params.set(k, fields[k]);
  }
  const resp = await fetch(`${apiBase()}${path}`, {
    method: "POST",
    headers: {
      ...baseHeaders(session),
      "Content-Type": "application/x-www-form-urlencoded",
    },
    body: params.toString(),
  });
  const text = await resp.text();
  let json: any = null;
  try { json = JSON.parse(text); } catch { /* ignore */ }
  const errInfo = extractApiError(json);
  if (!resp.ok) {
    throw new ApiError(errInfo?.message || `X REST 操作失败 (HTTP ${resp.status})`, resp.status, errInfo?.code || 0);
  }
  return json;
}

// ---------- 文本与媒体归一化 ----------

export function decodeHtmlEntities(s: string): string {
  if (!s || !s.includes("&")) return s;
  return s
    .replace(/&amp;/g, "&")
    .replace(/&lt;/g, "<")
    .replace(/&gt;/g, ">")
    .replace(/&quot;/g, '"')
    .replace(/&#39;|&apos;/g, "'")
    .replace(/&#(\d+);/g, (_m, dec) => {
      const cp = parseInt(dec, 10);
      return cp > 0 && cp <= 0x10ffff ? String.fromCodePoint(cp) : _m;
    })
    .replace(/&#x([0-9a-fA-F]+);/g, (_m, hex) => {
      const cp = parseInt(hex, 16);
      return cp > 0 && cp <= 0x10ffff ? String.fromCodePoint(cp) : _m;
    });
}

export function highResAvatar(raw: string): string {
  const u = trimStr(raw);
  if (!u) return "";
  return u.replace(/_normal(\.[a-zA-Z0-9]+)(\?.*)?$/, "_400x400$1$2");
}

export function photoVariantURL(raw: string, name: "orig" | "large"): string {
  const u = trimStr(raw);
  if (!u) return "";
  if (/[?&]name=/.test(u)) {
    return u.replace(/([?&]name=)[^&]*/, `$1${name}`);
  }
  return u + (u.includes("?") ? "&" : "?") + "name=" + name;
}

function clampAspect(w: number, h: number): number {
  if (w <= 0 || h <= 0) return 1.0;
  const r = w / h;
  const clamped = Math.max(0.56, Math.min(1.8, r));
  return Math.round(clamped * 1000) / 1000;
}

export function formatDurationMs(ms: number): string {
  if (!ms || ms <= 0) return "";
  const totalSec = Math.max(1, Math.round(ms / 1000));
  const h = Math.floor(totalSec / 3600);
  const m = Math.floor((totalSec % 3600) / 60);
  const s = totalSec % 60;
  const pad = (n: number) => String(n).padStart(2, "0");
  if (h > 0) return `${h}:${pad(m)}:${pad(s)}`;
  return `${pad(m)}:${pad(s)}`;
}

function mp4QualityLabel(url: string, bitrate: number, isGif: boolean): { label: string; quality: string } {
  if (isGif) return { label: "GIF", quality: "gif" };
  const dim = /\/(\d{2,4})x(\d{2,4})\//.exec(url);
  if (dim) {
    const minSide = Math.min(parseInt(dim[1], 10), parseInt(dim[2], 10));
    if (minSide >= 2160) return { label: "4K", quality: "2160p" };
    if (minSide >= 1080) return { label: "1080P", quality: "1080p" };
    if (minSide >= 720) return { label: "720P", quality: "720p" };
    if (minSide >= 480) return { label: "480P", quality: "480p" };
    if (minSide >= 360) return { label: "360P", quality: "360p" };
    return { label: `${minSide}P`, quality: `${minSide}p` };
  }
  if (bitrate >= 2_000_000) return { label: "1080P", quality: "1080p" };
  if (bitrate >= 800_000) return { label: "720P", quality: "720p" };
  if (bitrate >= 400_000) return { label: "480P", quality: "480p" };
  return { label: "360P", quality: "360p" };
}

function isChineseLang(lang: string): boolean {
  return trimStr(lang).toLowerCase().startsWith("zh");
}

function normalizeTranslationText(
  rawText: string,
  transUrls: any[],
  fallbackUrls: any[],
  selfMediaUrls: Set<string>,
): string {
  let text = trimStr(rawText);
  if (!text) return "";
  for (const mShort of selfMediaUrls) {
    if (mShort) text = text.split(mShort).join("");
  }
  const allUrls: any[] = [];
  if (Array.isArray(transUrls)) allUrls.push(...transUrls);
  if (Array.isArray(fallbackUrls)) allUrls.push(...fallbackUrls);
  for (const u of allUrls) {
    const shortUrl = trimStr(u?.url);
    if (!shortUrl || selfMediaUrls.has(shortUrl)) continue;
    const expanded = trimStr(u?.expanded_url || u?.display_url);
    if (expanded) {
      text = text.split(shortUrl).join(expanded);
    }
  }
  return decodeHtmlEntities(text)
    .replace(/[ \t]+\n/g, "\n")
    .replace(/[ \t]{2,}/g, " ")
    .replace(/\n{3,}/g, "\n\n")
    .trim();
}

function extractGrokTranslation(
  grokObj: any,
  originalText: string,
  fallbackUrls: any[],
  selfMediaUrls: Set<string>,
  replyMentions: string[] = [],
): NormalizedTranslation | undefined {
  if (!grokObj || grokObj.is_available !== true) return undefined;
  const data = grokObj.data;
  if (!data || typeof data !== "object") return undefined;
  const sourceLang = trimStr(data.source_language || data.sourceLanguage);
  if (sourceLang && isChineseLang(sourceLang)) return undefined;
  const rawTrans = trimStr(data.translation) || trimStr(data.preview_translation);
  if (!rawTrans) return undefined;
  const transUrls = Array.isArray(data.entities?.urls) ? data.entities.urls : [];
  const cleaned = dropReplyMentions(
    normalizeTranslationText(rawTrans, transUrls, fallbackUrls, selfMediaUrls),
    replyMentions,
  );
  if (!cleaned || cleaned === trimStr(originalText)) return undefined;
  return {
    text: cleaned,
    sourceLang,
    provider: "Grok",
  };
}

export function normalizeUser(raw: any): NormalizedUser | null {
  if (!raw || typeof raw !== "object") return null;
  const u = raw.result || raw.user || raw;
  if (!u || typeof u !== "object") return null;
  const core = u.core || {};
  const legacy = u.legacy || {};
  const restId = trimStr(u.rest_id || u.id_str || u.id);
  const screenName = trimStr(core.screen_name || legacy.screen_name);
  const name = trimStr(core.name || legacy.name) || screenName;
  if (!restId && !screenName) return null;

  let bio = trimStr(u.profile_bio?.description || legacy.description);
  const bioUrls = u.profile_bio?.entities?.urls || legacy.entities?.description?.urls || [];
  if (bio && Array.isArray(bioUrls)) {
    for (const item of bioUrls) {
      const shortUrl = trimStr(item?.url);
      const expanded = trimStr(item?.expanded_url || item?.display_url);
      if (shortUrl && expanded) bio = bio.split(shortUrl).join(expanded);
    }
  }
  bio = decodeHtmlEntities(bio);

  const bioTranslation = extractGrokTranslation(
    u.grok_translated_bio_with_availability,
    bio,
    Array.isArray(bioUrls) ? bioUrls : [],
    new Set<string>(),
  );

  const ver = u.verification || {};
  const vType = trimStr(ver.verified_type || legacy.verified_type || u.verified_type).toLowerCase();
  let verified: VerifiedKind = "";
  if (vType === "business") verified = "business";
  else if (vType === "government") verified = "government";
  else if (Boolean(u.is_blue_verified || ver.is_blue_verified || ver.verified || legacy.verified)) {
    verified = "blue";
  }
  const avatarSquare = trimStr(u.profile_image_shape).toLowerCase() === "square" || verified === "business";

  const user: NormalizedUser = {
    restId,
    screenName,
    name: decodeHtmlEntities(name),
    avatar: highResAvatar(u.avatar?.image_url || legacy.profile_image_url_https),
    banner: trimStr(u.banner?.image_url || legacy.profile_banner_url),
    verified,
    avatarSquare,
    bio,
    bioTranslation,
    bioTranslatable: Boolean(u.is_profile_translatable),
    location: trimStr(u.location?.location || legacy.location),
    followers: parseNum(u.relationship_counts?.followers ?? legacy.followers_count),
    followingCount: parseNum(u.relationship_counts?.following ?? legacy.friends_count),
    tweetsCount: parseNum(u.tweet_counts?.tweets ?? legacy.statuses_count),
    following: Boolean(u.relationship_perspectives?.following ?? legacy.following),
  };
  rememberUser(user.screenName, user.restId);
  return user;
}

function unwrapTweetObject(raw: any): any {
  if (!raw || typeof raw !== "object") return null;
  let cur = raw;
  if (cur.result && typeof cur.result === "object") cur = cur.result;
  if (cur.__typename === "TweetWithVisibilityResults" && cur.tweet) cur = cur.tweet;
  if (cur.__typename === "TweetTombstone") return null;
  return cur;
}

function collectEntities(tweet: any): { urls: any[]; hashtags: any[]; mentions: any[] } {
  const noteEnt = tweet?.note_tweet?.note_tweet_results?.result?.entity_set || {};
  const sets = [noteEnt, tweet?.entities, tweet?.details?.entities, tweet?.legacy?.entities];
  const urls: any[] = [];
  const hashtags: any[] = [];
  const mentions: any[] = [];
  for (const s of sets) {
    if (!s || typeof s !== "object") continue;
    if (Array.isArray(s.urls)) urls.push(...s.urls);
    if (Array.isArray(s.hashtags)) hashtags.push(...s.hashtags);
    if (Array.isArray(s.user_mentions)) mentions.push(...s.user_mentions);
  }
  // 2026 x-web Relay 扁平实体字段
  if (Array.isArray(tweet?.url_entities)) urls.push(...tweet.url_entities);
  if (Array.isArray(tweet?.details?.hashtag_entities)) hashtags.push(...tweet.details.hashtag_entities);
  if (Array.isArray(tweet?.hashtag_entities)) hashtags.push(...tweet.hashtag_entities);
  if (Array.isArray(tweet?.mention_entities)) mentions.push(...tweet.mention_entities);
  return { urls, hashtags, mentions };
}

function rawMediaEntities(tweet: any): any[] {
  if (Array.isArray(tweet?.media_entities2) && tweet.media_entities2.length) return tweet.media_entities2;
  if (Array.isArray(tweet?.legacy?.extended_entities?.media) && tweet.legacy.extended_entities.media.length) {
    return tweet.legacy.extended_entities.media;
  }
  if (Array.isArray(tweet?.legacy?.entities?.media) && tweet.legacy.entities.media.length) {
    return tweet.legacy.entities.media;
  }
  return [];
}

function parseTimestampMs(tweet: any): number {
  const ms = parseNum(tweet?.details?.created_at_ms);
  if (ms > 0) return ms;
  const legacyDate = trimStr(tweet?.legacy?.created_at || tweet?.details?.created_at);
  if (legacyDate) {
    const parsed = Date.parse(legacyDate);
    if (Number.isFinite(parsed) && parsed > 0) return parsed;
  }
  return 0;
}

function deriveTitle(text: string, screenName: string, playable: boolean, hasPhotos: boolean): string {
  const firstLine = text
    .split(/\r?\n/)
    .map((l) => l.trim())
    .find((l) => l.length > 0);
  if (firstLine) {
    const collapsed = firstLine.replace(/\s+/g, " ");
    return collapsed.length > 80 ? collapsed.slice(0, 79) + "…" : collapsed;
  }
  const handle = screenName ? `@${screenName}` : "X";
  if (playable) return `${handle} 的视频`;
  if (hasPhotos) return `${handle} 的图片`;
  return `${handle} 的推文`;
}

// 回复的 full_text 开头是 X 自动加的「@贴主 …」，官网不显示，正文从
// display_text_range 的起点算起。返回藏起来的那几个用户名（小写）。
function hiddenReplyMentions(tweet: any, fullText: string): string[] {
  const range = tweet.details?.display_text_range ?? tweet.legacy?.display_text_range;
  const start = Array.isArray(range) ? parseNum(range[0]) : 0;
  const head = start > 0 ? Array.from(fullText).slice(0, start).join("") : "";
  if (!/^(@\w+\s+)+$/.test(head)) return [];
  return (head.match(/\w+/g) || []).map((n) => n.toLowerCase());
}

// 去掉 text 开头的这些 @，最多各去一次：写的人自己又打的一个会留下。
function dropReplyMentions(text: string, hidden: string[]): string {
  const left = [...hidden];
  for (;;) {
    const m = /^\s*@(\w+)\s*/.exec(text);
    const i = m ? left.indexOf(m[1].toLowerCase()) : -1;
    if (!m || i < 0) return text;
    left.splice(i, 1);
    text = text.slice(m[0].length);
  }
}

export function normalizeTweet(raw: any, depth = 0): NormalizedTweet | null {
  let tweet = unwrapTweetObject(raw);
  if (!tweet) return null;

  // 纯转推（Retweet）：解包内层原推文，使媒体与互动指向原推，同时保留转发人信息
  const rtRaw =
    tweet.retweeted_status_results?.result ||
    tweet.legacy?.retweeted_status_results?.result ||
    tweet.legacy?.retweeted_status_result?.result;
  if (rtRaw && depth === 0) {
    const outerAuthor = normalizeUser(tweet.core?.user_results?.result);
    const inner = normalizeTweet(rtRaw, depth + 1);
    if (inner) {
      const repostedBy = outerAuthor
        ? outerAuthor.name || (outerAuthor.screenName ? "@" + outerAuthor.screenName : "")
        : "";
      return {
        ...inner,
        repostedBy: repostedBy || inner.repostedBy,
        retweeted: Boolean(inner.retweeted || tweet.perspective?.retweeted || tweet.legacy?.retweeted),
      };
    }
  }

  const id = trimStr(tweet.rest_id || tweet.legacy?.id_str);
  if (!id) return null;

  const author = normalizeUser(tweet.core?.user_results?.result) || {
    restId: trimStr(tweet.legacy?.user_id_str),
    screenName: "",
    name: "X 用户",
    avatar: "",
    banner: "",
    verified: "" as VerifiedKind,
    avatarSquare: false,
    bio: "",
    bioTranslatable: false,
    location: "",
    followers: 0,
    followingCount: 0,
    tweetsCount: 0,
    following: false,
  };

  // 正文优先 note_tweet（长推），次选 details.full_text / legacy.full_text
  const baseFullText = trimStr(tweet.details?.full_text ?? tweet.legacy?.full_text);
  let text = trimStr(tweet.note_tweet?.note_tweet_results?.result?.text ?? baseFullText);
  const { urls, hashtags, mentions } = collectEntities(tweet);
  const mediaList = rawMediaEntities(tweet);

  // 收集正文末尾附带的媒体 t.co 自链（兼容 legacy media.url 与 x-web media_entities2.indices）
  const mediaShortUrls: string[] = [];
  let baseCodePoints: string[] | null = null;
  for (const m of mediaList) {
    const mShort = trimStr(m?.url);
    if (mShort) {
      mediaShortUrls.push(mShort);
      continue;
    }
    if (Array.isArray(m?.indices) && m.indices.length === 2 && baseFullText) {
      const start = parseNum(m.indices[0]);
      const end = parseNum(m.indices[1]);
      if (end > start) {
        if (!baseCodePoints) baseCodePoints = Array.from(baseFullText);
        if (end <= baseCodePoints.length) {
          const slice = baseCodePoints.slice(start, end).join("").trim();
          if (/^https?:\/\/t\.co\/[A-Za-z0-9]+$/i.test(slice)) {
            mediaShortUrls.push(slice);
          }
        }
      }
    }
  }

  // 替换 t.co 链接为 expanded_url
  for (const u of urls) {
    const shortUrl = trimStr(u?.url);
    const expanded = trimStr(u?.expanded_url || u?.display_url);
    if (shortUrl && expanded) {
      text = text.split(shortUrl).join(expanded);
    }
  }
  // 移除正文末尾附带的媒体 t.co 自链
  for (const mShort of mediaShortUrls) {
    text = text.split(mShort).join("");
  }
  const replyMentions = hiddenReplyMentions(tweet, baseFullText);
  text = dropReplyMentions(decodeHtmlEntities(text).replace(/[ \t]+\n/g, "\n").trim(), replyMentions);

  const selfMediaUrlSet = new Set<string>(mediaShortUrls);
  const translation = extractGrokTranslation(
    tweet.grok_translated_post_with_availability,
    text,
    urls,
    selfMediaUrlSet,
    replyMentions,
  );
  const translatable = Boolean(tweet.is_translatable);

  // 解析媒体：视频 / GIF / 多图
  const photos: NormalizedPhoto[] = [];
  const videoVariants: NormalizedVideoVariant[] = [];
  let playable = false;
  let isGif = false;
  let durationMs = 0;
  let videoPoster = "";
  let videoAspect = 1.0;

  for (const m of mediaList) {
    if (!m || typeof m !== "object") continue;
    const mType = trimStr(m.type).toLowerCase();
    const w = parseNum(m.original_info?.width ?? m.sizes?.large?.w);
    const h = parseNum(m.original_info?.height ?? m.sizes?.large?.h);
    const aspect = clampAspect(w, h);
    const baseMediaUrl = trimStr(m.media_url_https || m.media_url);

    if ((mType === "video" || mType === "animated_gif") && !playable) {
      const vi = m.video_info || {};
      const rawVariants: any[] = Array.isArray(vi.variants) ? vi.variants : [];
      const mp4s = rawVariants
        .filter((v) => trimStr(v?.content_type).toLowerCase() === "video/mp4" && trimStr(v?.url))
        .map((v) => ({ url: trimStr(v.url), bitrate: parseNum(v.bitrate) }))
        .sort((a, b) => b.bitrate - a.bitrate);

      const gifFlag = mType === "animated_gif";
      const usedIds = new Set<string>();
      for (let i = 0; i < mp4s.length; i++) {
        const v = mp4s[i];
        const q = mp4QualityLabel(v.url, v.bitrate, gifFlag);
        let vid = q.quality;
        if (usedIds.has(vid)) vid = `${q.quality}_${i + 1}`;
        usedIds.add(vid);
        videoVariants.push({
          id: vid,
          label: q.label,
          url: v.url,
          urlKind: "mp4",
          bitrate: v.bitrate,
          quality: q.quality,
        });
      }

      const hls = rawVariants.find(
        (v) => trimStr(v?.content_type).toLowerCase() === "application/x-mpegurl" && trimStr(v?.url),
      );
      if (hls) {
        videoVariants.push({
          id: "hls",
          label: "HLS 自适应",
          url: trimStr(hls.url),
          urlKind: "hls",
          bitrate: 0,
          quality: "auto",
        });
      }

      if (videoVariants.length > 0) {
        playable = true;
        isGif = gifFlag;
        durationMs = parseNum(vi.duration_millis);
        videoPoster = photoVariantURL(baseMediaUrl, "large");
        videoAspect = aspect;
      }
    } else if (mType === "photo" && baseMediaUrl) {
      photos.push({
        url: photoVariantURL(baseMediaUrl, "orig"),
        thumbUrl: photoVariantURL(baseMediaUrl, "large"),
        width: w,
        height: h,
        aspect,
      });
    }
  }

  // 引用推文（Quoted Tweet）：保留结构化对象，外层主推文正文与媒体保持纯净
  let quoted: NormalizedQuotedTweet | undefined;
  const quotedRaw =
    tweet.quoted_tweet_results?.result || tweet.quoted_status_result?.result;
  if (quotedRaw && depth === 0) {
    const q = normalizeTweet(quotedRaw, depth + 1);
    if (q) {
      quoted = {
        id: q.id,
        author: q.author,
        createdAtMs: q.createdAtMs,
        fullText: q.fullText || q.title,
        posterUrl: q.posterUrl,
        posterAspect: q.posterAspect,
        playable: q.playable,
        translation: q.translation,
        translatable: q.translatable,
      };
    }
  }

  // X Article 与外链预览卡片（LinkCard）
  let linkCard: NormalizedLinkCard | undefined;
  const ar = tweet.article?.article_results?.result;
  if (ar && typeof ar === "object") {
    const artTitle = decodeHtmlEntities(trimStr(ar.title));
    const artDesc = decodeHtmlEntities(trimStr(ar.plain_text || ar.preview_text));
    const cm = ar.cover_media_results?.result?.media_info || ar.cover_media?.media_info || {};
    const artImgRaw = trimStr(cm.original_img_url);
    const artImg = artImgRaw ? photoVariantURL(artImgRaw, "large") : "";
    const artAspect = clampAspect(parseNum(cm.original_img_width), parseNum(cm.original_img_height));
    const artId = trimStr(ar.rest_id);
    const artUrl = artId
      ? `https://x.com/i/article/${artId}`
      : author.screenName
        ? `https://x.com/${author.screenName}/status/${id}`
        : "";
    if (artTitle || artDesc || artImg) {
      linkCard = {
        kind: "article",
        url: artUrl,
        domain: "X 文章",
        title: artTitle,
        description: artDesc,
        imageUrl: artImg,
        imageAspect: artAspect,
      };
      text = text
        .replace(/https?:\/\/(?:www\.)?(?:x|twitter)\.com\/i\/article\/\S+/gi, "")
        .replace(/[ \t]+\n/g, "\n")
        .replace(/[ \t]{2,}/g, " ")
        .trim();
    }
  }

  if (!linkCard && tweet.card && !playable && photos.length === 0 && !quoted) {
    const c = tweet.card.legacy || tweet.card;
    const cName = trimStr(c?.name).toLowerCase();
    const isIgnoredCard =
      cName.includes("poll") ||
      cName.includes("audio") ||
      cName.includes("broadcast") ||
      cName.includes("live_event");
    const rawBvs: any[] = Array.isArray(c?.binding_values) ? c.binding_values : [];
    const bvs: Record<string, any> = {};
    for (const item of rawBvs) {
      const k = trimStr(item?.key);
      if (k && item?.value && typeof item.value === "object") {
        bvs[k] = item.value;
      }
    }

    const urlExpandMap = new Map<string, string>();
    for (const u of urls) {
      const s = trimStr(u?.url);
      const e = trimStr(u?.expanded_url);
      if (s && e) urlExpandMap.set(s, e);
    }
    const expandCardUrl = (rawU: string): string => {
      const trimmed = trimStr(rawU);
      if (!trimmed) return "";
      return urlExpandMap.get(trimmed) || trimmed;
    };

    let cardTitle = "";
    let cardDesc = "";
    let cardDomain = "";
    let cardUrl = "";
    let cardImg = "";
    let cardAspect = 1.0;

    if (typeof bvs.unified_card?.string_value === "string" && bvs.unified_card.string_value.trim()) {
      try {
        const uc = JSON.parse(bvs.unified_card.string_value);
        if (uc?.component_objects && typeof uc.component_objects === "object") {
          for (const k of Object.keys(uc.component_objects)) {
            const comp = uc.component_objects[k];
            if (trimStr(comp?.type).toLowerCase() === "details") {
              cardTitle = trimStr(comp?.data?.title?.content);
              cardDomain = trimStr(comp?.data?.subtitle?.content);
              break;
            }
          }
        }
        if (uc?.destination_objects && typeof uc.destination_objects === "object") {
          for (const k of Object.keys(uc.destination_objects)) {
            const dest = uc.destination_objects[k];
            const u = trimStr(dest?.data?.url_data?.url);
            if (u) {
              cardUrl = expandCardUrl(u);
              break;
            }
          }
        }
        if (uc?.media_entities && typeof uc.media_entities === "object") {
          for (const k of Object.keys(uc.media_entities)) {
            const m = uc.media_entities[k];
            const mUrl = trimStr(m?.media_url_https || m?.media_url);
            if (mUrl) {
              cardImg = photoVariantURL(mUrl, "large");
              cardAspect = clampAspect(
                parseNum(m?.original_info?.width),
                parseNum(m?.original_info?.height),
              );
              break;
            }
          }
        }
      } catch {
        // 忽略非法 unified_card JSON
      }
    } else if (!isIgnoredCard) {
      cardTitle = trimStr(bvs.title?.string_value);
      cardDesc = trimStr(bvs.description?.string_value);
      cardDomain = trimStr(bvs.domain?.string_value || bvs.vanity_url?.string_value);
      cardUrl = expandCardUrl(trimStr(bvs.card_url?.string_value || c?.url));
      const imgObj =
        bvs.photo_image_full_size_large?.image_value ||
        bvs.summary_photo_image_large?.image_value ||
        bvs.thumbnail_image_large?.image_value ||
        bvs.photo_image_full_size?.image_value ||
        bvs.thumbnail_image?.image_value;
      if (imgObj && typeof imgObj === "object") {
        const rawImg = trimStr(imgObj.url);
        if (rawImg) {
          cardImg = rawImg;
          cardAspect = clampAspect(parseNum(imgObj.width), parseNum(imgObj.height));
        }
      }
    }

    cardTitle = decodeHtmlEntities(cardTitle);
    cardDesc = decodeHtmlEntities(cardDesc);
    if (!cardDomain && cardUrl) {
      const m = /^https?:\/\/([^/?#]+)/i.exec(cardUrl);
      if (m) cardDomain = m[1].replace(/^www\./i, "");
    }
    if (!isIgnoredCard && (cardTitle || cardImg)) {
      linkCard = {
        kind: "link",
        url: cardUrl,
        domain: cardDomain,
        title: cardTitle,
        description: cardDesc,
        imageUrl: cardImg,
        imageAspect: cardAspect,
      };
      if (cardUrl) {
        const escaped = cardUrl.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
        const trailingRe = new RegExp(`(?:^|\\s)${escaped}\\s*$`);
        if (trailingRe.test(text)) {
          text = text.replace(trailingRe, "").trim();
        }
      }
    }
  }

  // 话题标签
  const tagSet = new Set<string>();
  for (const h of hashtags) {
    const t = trimStr(h?.text || h?.tag);
    if (t) tagSet.add(t);
  }
  const tagList = Array.from(tagSet);

  // @提及列表
  const mentionMap = new Map<string, NormalizedMention>();
  for (const um of mentions) {
    const sn = trimStr(um?.screen_name);
    if (!sn) continue;
    const rid = trimStr(um?.id_str || um?.rest_id);
    if (rid) rememberUser(sn, rid);
    if (!mentionMap.has(sn.toLowerCase())) {
      mentionMap.set(sn.toLowerCase(), { id: sn, name: sn, token: rid });
    }
  }
  const atRe = /(?:^|[^A-Za-z0-9_])@([A-Za-z0-9_]{1,15})\b/g;
  let atMatch: RegExpExecArray | null;
  while ((atMatch = atRe.exec(text)) !== null) {
    const sn = atMatch[1];
    if (!mentionMap.has(sn.toLowerCase())) {
      mentionMap.set(sn.toLowerCase(), { id: sn, name: sn, token: lookupRestId(sn) });
    }
  }

  let posterUrl = "";
  let posterAspect = 1.0;
  if (playable) {
    posterUrl = videoPoster;
    posterAspect = videoAspect;
  } else if (photos.length > 0) {
    posterUrl = photos[0].thumbUrl;
    posterAspect = photos[0].aspect;
  }

  const counts = tweet.counts || {};
  const legacy = tweet.legacy || {};
  const persp = tweet.perspective || {};

  const normalized: NormalizedTweet = {
    id,
    fullText: text,
    title: deriveTitle(text || linkCard?.title || "", author.screenName, playable, photos.length > 0),
    createdAtMs: parseTimestampMs(tweet),
    author,
    playable,
    isGif,
    durationMs,
    posterUrl,
    posterAspect,
    photos,
    videoVariants,
    hashtags: tagList,
    mentions: Array.from(mentionMap.values()),
    likes: parseNum(counts.favorite_count ?? legacy.favorite_count),
    retweets: parseNum(counts.retweet_count ?? legacy.retweet_count),
    replies: parseNum(counts.reply_count ?? legacy.reply_count),
    bookmarks: parseNum(counts.bookmark_count ?? legacy.bookmark_count),
    views: parseNum(tweet.views?.count),
    favorited: Boolean(persp.favorited ?? legacy.favorited),
    bookmarked: Boolean(persp.bookmarked ?? legacy.bookmarked),
    retweeted: Boolean(persp.retweeted ?? legacy.retweeted),
    linkCard,
    quoted,
    translation,
    translatable,
    inReplyToScreenName: trimStr(
      tweet.reply_to_user_results?.result?.core?.screen_name ||
        tweet.details?.in_reply_to_screen_name ||
        legacy.in_reply_to_screen_name,
    ),
    replyMentions,
  };
  cacheTweet(normalized);
  return normalized;
}

// ---------- Timeline 指令解析 ----------

function extractCursor(node: any): { isBottom: boolean; isTop: boolean; isShowMore: boolean; value: string } | null {
  if (!node || typeof node !== "object") return null;
  const tn = trimStr(node.__typename || node.entryType);
  if (tn !== "TimelineTimelineCursor" && !node.cursorType && !node.cursor_type) return null;
  const ct = trimStr(node.cursorType || node.cursor_type).toLowerCase();
  const value = trimStr(node.value);
  if (!value) return null;
  return {
    isBottom: ct === "bottom",
    isTop: ct === "top",
    isShowMore: ct === "showmore" || ct === "showmorethreads" || ct === "showmorethreadsprompt",
    value,
  };
}

function isPromotedEntry(entry: any, itemContent: any): boolean {
  const eid = trimStr(entry?.entryId).toLowerCase();
  if (eid.startsWith("promoted-") || eid.includes("promoted-tweet")) return true;
  if (itemContent?.promotedMetadata) return true;
  return false;
}

export function extractTimeline(instructions: any): TimelineResult {
  const tweets: NormalizedTweet[] = [];
  const seen = new Set<string>();
  let nextCursor = "";
  let topCursor = "";

  const pushTweet = (raw: any, pinned = false) => {
    const t = normalizeTweet(raw);
    if (t && !seen.has(t.id)) {
      seen.add(t.id);
      tweets.push(pinned ? { ...t, pinned: true } : t);
    }
  };

  const list = Array.isArray(instructions) ? instructions : [];
  for (const ins of list) {
    if (!ins || typeof ins !== "object") continue;
    const isPin = trimStr(ins.__typename || ins.type) === "TimelinePinEntry";
    const entries: any[] = [];
    if (Array.isArray(ins.entries)) entries.push(...ins.entries);
    if (ins.entry) entries.push(ins.entry);
    if (Array.isArray(ins.moduleItems)) {
      for (const mi of ins.moduleItems) {
        const ic = mi?.item?.itemContent;
        if (ic?.tweet_results?.result) pushTweet(ic.tweet_results.result);
      }
    }

    for (const entry of entries) {
      const content = entry?.content;
      if (!content || typeof content !== "object") continue;

      const entryCursor = extractCursor(content);
      if (entryCursor?.isTop && !topCursor) {
        topCursor = entryCursor.value;
        continue;
      }
      if (entryCursor?.isBottom && !nextCursor) {
        nextCursor = entryCursor.value;
        continue;
      }

      const ic = content.itemContent;
      if (ic && typeof ic === "object") {
        const icCursor = extractCursor(ic);
        if (icCursor?.isBottom && !nextCursor) {
          nextCursor = icCursor.value;
          continue;
        }
        if (ic.__typename === "TimelineMessagePrompt" || isPromotedEntry(entry, ic)) continue;
        if (ic.tweet_results?.result) pushTweet(ic.tweet_results.result, isPin);
      }

      if (Array.isArray(content.items)) {
        for (const modItem of content.items) {
          const mic = modItem?.item?.itemContent;
          if (!mic || typeof mic !== "object") continue;
          const mCursor = extractCursor(mic);
          if (mCursor?.isBottom && !nextCursor) {
            nextCursor = mCursor.value;
            continue;
          }
          if (mic.__typename === "TimelineMessagePrompt" || isPromotedEntry(modItem, mic)) continue;
          if (mic.tweet_results?.result) pushTweet(mic.tweet_results.result, isPin);
        }
      }
    }
  }
  return { tweets, nextCursor, topCursor };
}

export function extractTweetDetail(data: any, focalTweetId: string): TweetDetailResult {
  // 优先取 threaded_conversation_with_injections_v2 中的完整 focal 推文：
  // 线上 x-web 的 data.tweet_result_by_rest_id 仅为浅层摘要片段，media_entities2 常缺 video_info。
  let focal: NormalizedTweet | null = null;
  const instructions = data?.threaded_conversation_with_injections_v2?.instructions;
  const list = Array.isArray(instructions) ? instructions : [];

  const threads: ReplyThread[] = [];
  const seenReplyIds = new Set<string>();
  let nextCursor = "";
  let passedFocal = false;

  // 如果指令列表里包含 focalTweetId，跳过它之前的祖先推文，只收集之后的回复
  let hasFocalInEntries = false;
  for (const ins of list) {
    for (const entry of Array.isArray(ins?.entries) ? ins.entries : []) {
      const res = entry?.content?.itemContent?.tweet_results?.result;
      const unwrapped = unwrapTweetObject(res);
      if (unwrapped && trimStr(unwrapped.rest_id) === focalTweetId) {
        hasFocalInEntries = true;
        break;
      }
    }
  }

  for (const ins of list) {
    if (!ins || typeof ins !== "object") continue;

    // 续页回复（TimelineAddToModule）
    if (Array.isArray(ins.moduleItems)) {
      const modTweets: NormalizedTweet[] = [];
      let modCursor = "";
      for (const mi of ins.moduleItems) {
        const ic = mi?.item?.itemContent;
        const cur = extractCursor(ic);
        if (cur && (cur.isBottom || cur.isShowMore)) {
          modCursor = cur.value;
          continue;
        }
        if (ic?.tweet_results?.result) {
          const t = normalizeTweet(ic.tweet_results.result);
          if (t && t.id !== focalTweetId && !seenReplyIds.has(t.id)) {
            seenReplyIds.add(t.id);
            modTweets.push(t);
          }
        }
      }
      if (modTweets.length > 0) {
        threads.push({
          root: modTweets[0],
          replies: modTweets.slice(1),
          replyCursor: modCursor,
          replyHasMore: Boolean(modCursor),
        });
      }
      if (modCursor && !nextCursor) nextCursor = modCursor;
    }

    const entries = Array.isArray(ins.entries) ? ins.entries : [];
    for (const entry of entries) {
      const content = entry?.content;
      if (!content || typeof content !== "object") continue;

      const topCursor = extractCursor(content);
      if (topCursor && (topCursor.isBottom || topCursor.isShowMore)) {
        if (!nextCursor) nextCursor = topCursor.value;
        continue;
      }

      const ic = content.itemContent;
      if (ic && typeof ic === "object") {
        const icCursor = extractCursor(ic);
        if (icCursor && (icCursor.isBottom || icCursor.isShowMore)) {
          if (!nextCursor) nextCursor = icCursor.value;
          continue;
        }
        if (ic.__typename === "TimelineMessagePrompt" || isPromotedEntry(entry, ic)) continue;
        if (ic.tweet_results?.result) {
          const t = normalizeTweet(ic.tweet_results.result);
          if (!t) continue;
          if (t.id === focalTweetId) {
            focal = t;
            passedFocal = true;
            continue;
          }
          if (hasFocalInEntries && !passedFocal) continue;
          if (!seenReplyIds.has(t.id)) {
            seenReplyIds.add(t.id);
            threads.push({ root: t, replies: [], replyCursor: "", replyHasMore: false });
          }
        }
        continue;
      }

      if (Array.isArray(content.items)) {
        if (hasFocalInEntries && !passedFocal) continue;
        const modTweets: NormalizedTweet[] = [];
        let modCursor = "";
        for (const modItem of content.items) {
          const mic = modItem?.item?.itemContent;
          if (!mic || typeof mic !== "object") continue;
          const mCursor = extractCursor(mic);
          if (mCursor && (mCursor.isShowMore || mCursor.isBottom)) {
            modCursor = mCursor.value;
            continue;
          }
          if (mic.__typename === "TimelineMessagePrompt" || isPromotedEntry(modItem, mic)) continue;
          if (mic.tweet_results?.result) {
            const t = normalizeTweet(mic.tweet_results.result);
            if (t && t.id !== focalTweetId && !seenReplyIds.has(t.id)) {
              seenReplyIds.add(t.id);
              modTweets.push(t);
            }
          }
        }
        if (modTweets.length > 0) {
          threads.push({
            root: modTweets[0],
            replies: modTweets.slice(1),
            replyCursor: modCursor,
            replyHasMore: Boolean(modCursor),
          });
        }
      }
    }
  }

  if (!focal) {
    focal = normalizeTweet(data?.tweet_result_by_rest_id?.result);
  }

  return { focal, threads, nextCursor };
}

// ---------- 高层接口封装 ----------

// 推荐时间线照 x-web 的三种请求来（#1295）：打开发 launch；往下翻带 Bottom
// 游标、不带 requestContext；刷新发 ptr，带上次第一页的 Top 游标，只要比那
// 一页新的。seenTweetIds 是上一批给出的帖子。每次刷新都发 launch，X 就当
// 重新打开，几次之后绕回前面几批。ptr 没有新帖或出错时退回 launch。
export async function fetchHomeTimeline(cursor: string): Promise<TimelineResult> {
  const top = cursor ? "" : kvGet(KV_HOME_TOP);
  let res = top ? await homeTimeline(top, "ptr").catch(() => null) : null;
  if (!res?.tweets.length) res = await homeTimeline(cursor, cursor ? undefined : "launch");
  if (!cursor && res.topCursor) kvSet(KV_HOME_TOP, res.topCursor);
  return res;
}

async function homeTimeline(cursor: string, requestContext?: string): Promise<TimelineResult> {
  let seenTweetIds: string[] = [];
  try {
    seenTweetIds = JSON.parse(kvGet(KV_HOME_SEEN) || "[]");
  } catch { /* ignore */ }
  const data = await gqlQuery(OPS.HomeTimeline, {
    count: 20,
    cursor: cursor || undefined,
    seenTweetIds,
    requestContext,
  });
  const res = extractTimeline(
    data?.home_timeline?.home_timeline_urt?.instructions ||
      data?.home?.home_timeline_urt?.instructions,
  );
  if (res.tweets.length) kvSet(KV_HOME_SEEN, JSON.stringify(res.tweets.map((t) => t.id)));
  return res;
}

export async function fetchFollowingTimeline(cursor: string): Promise<TimelineResult> {
  const data = await gqlQuery(OPS.HomeLatestTimelineQuery, {
    count: 20,
    cursor: cursor || undefined,
    enableRanking: false,
  });
  return extractTimeline(
    data?.home_latest_timeline?.home_timeline_urt?.instructions ||
      data?.home?.home_timeline_urt?.instructions,
  );
}

export async function fetchTrendingTimeline(cursor: string): Promise<TimelineResult> {
  const data = await gqlQuery(OPS.GlobalTrendingTimelineLoggedOut, {
    count: 20,
    cursor: cursor || undefined,
  });
  return extractTimeline(data?.global_trending_timeline_logged_out?.timeline?.instructions);
}

export async function fetchGuestTopicTimeline(tag: string, cursor: string): Promise<TimelineResult> {
  const data = await gqlQuery(OPS.GlobalTrendingSearchTimelineLoggedOut, {
    count: 20,
    tag,
    cursor: cursor || undefined,
  });
  return extractTimeline(data?.global_trending_search_timeline_logged_out?.timeline?.instructions);
}

// 访客能翻的话题榜，热度高的在前。News、Animals 几百次浏览，不收。
const GUEST_TOPICS = [
  "AI", "Gaming", "Anime", "Music", "Video", "Art", "Movies", "Travel",
  "Space", "Photography", "Sports", "Technology", "Science", "Business", "Food",
];
const GUEST_PAGE = 10; // 一页至少给这么多没看过的，话题榜还有就接着取
const GUEST_SEEN_MAX = 800; // 各榜约 300 条，帖子一天后就不在榜上了

// 访客的「为你推荐」和「视频」。X 给访客的热门榜一整天都是同样 20 条，没有
// 游标，多要也只给 20 条；每个话题榜也是 20 条，彼此几乎不重复（2026-12-24
// 实测）。所以热门榜之后轮着接话题榜，去掉 feed 以前给过的。游标是这一轮还
// 剩几个话题；全看过了，刷新就从头再来。
export async function fetchGuestMix(
  feed: "home" | "video",
  cursor: string,
  want: (t: NormalizedTweet) => boolean = () => true,
): Promise<TimelineResult> {
  let seen: string[] = [];
  try {
    seen = JSON.parse(kvGet(KV_GUEST_SEEN + feed) || "[]");
  } catch { /* ignore */ }
  let next = parseNum(kvGet(KV_GUEST_NEXT + feed));
  let left = cursor ? parseNum(cursor) : GUEST_TOPICS.length;
  let failure: unknown = null;
  const board = (p: Promise<TimelineResult>) =>
    p.then((r) => r.tweets.filter(want)).catch((e) => {
      failure = e;
      return [] as NormalizedTweet[];
    });

  await ensureGuestToken(); // 一次拿好，免得下面几个请求各要一个
  const known = new Set(seen);
  const all = new Map<string, NormalizedTweet>();
  let fresh: NormalizedTweet[] = [];
  let trending = cursor ? [] : [board(fetchTrendingTimeline(""))];
  for (let take = 2; left > 0 && fresh.length < GUEST_PAGE; take = 4) {
    const topics: Promise<NormalizedTweet[]>[] = [];
    for (; topics.length < take && left > 0; left--) {
      topics.push(board(fetchGuestTopicTimeline(GUEST_TOPICS[next % GUEST_TOPICS.length], "")));
      next = (next + 1) % GUEST_TOPICS.length;
    }
    const boards = await Promise.all(topics);
    const longest = Math.max(...boards.map((b) => b.length));
    const mixed = (await Promise.all(trending)).flat();
    trending = [];
    for (let i = 0; i < longest; i++) {
      for (const b of boards) if (b[i]) mixed.push(b[i]);
    }
    for (const t of mixed) all.set(t.id, all.get(t.id) || t);
    fresh = [...all.values()].filter((t) => !known.has(t.id));
  }
  if (!all.size && failure) throw failure;
  if (!cursor && !fresh.length) {
    seen = [];
    fresh = [...all.values()].slice(0, 2 * GUEST_PAGE);
    left = GUEST_TOPICS.length;
  }
  kvSet(KV_GUEST_NEXT + feed, String(next));
  kvSet(KV_GUEST_SEEN + feed, JSON.stringify([...seen, ...fresh.map((t) => t.id)].slice(-GUEST_SEEN_MAX)));
  return { tweets: fresh, nextCursor: left > 0 ? String(left) : "" };
}

export async function fetchSearchTimeline(
  rawQuery: string,
  product: string,
  cursor: string,
): Promise<TimelineResult> {
  const prod = product || "Top";
  const data = await gqlQuery(OPS.SearchByRawQuery, {
    rawQuery,
    count: 20,
    cursor: cursor || undefined,
    product: prod,
    querySource: "typed_query",
    withMediaGridTweet: prod === "Media",
  });
  return extractTimeline(data?.search_by_raw_query?.search_timeline?.timeline?.instructions);
}

export async function fetchBookmarksTimeline(cursor: string): Promise<TimelineResult> {
  const data = await gqlQuery(OPS.BookmarkTimeline, {
    count: 20,
    cursor: cursor || undefined,
  });
  return extractTimeline(data?.bookmark_timeline_v2?.timeline?.instructions);
}

export async function fetchUserTweets(screenName: string, cursor: string): Promise<TimelineResult> {
  const data = await gqlQuery(OPS.UserTweets, {
    screenName,
    count: 20,
    cursor: cursor || undefined,
  });
  const ins =
    data?.user_result_by_screen_name?.result?.profile_with_replies_timeline_v2?.timeline?.instructions ||
    data?.user?.result?.timeline_v2?.timeline?.instructions;
  return extractTimeline(ins);
}

export async function fetchUserMediaTimeline(screenName: string, cursor: string): Promise<TimelineResult> {
  if (cursor.startsWith("tw:")) {
    const res = await fetchUserTweets(screenName, cursor.slice(3));
    return {
      tweets: res.tweets.filter((t) => t.playable || t.photos.length > 0),
      nextCursor: res.nextCursor ? "tw:" + res.nextCursor : "",
    };
  }

  let wantPh = true;
  let wantVd = true;
  let phCur = "";
  let vdCur = "";
  if (cursor) {
    wantPh = false;
    wantVd = false;
    for (const part of cursor.split("|")) {
      if (part.startsWith("ph:")) {
        const val = decodeURIComponent(part.slice(3));
        if (val) {
          wantPh = true;
          phCur = val;
        }
      } else if (part.startsWith("vd:")) {
        const val = decodeURIComponent(part.slice(3));
        if (val) {
          wantVd = true;
          vdCur = val;
        }
      }
    }
    if (!wantPh && !wantVd) {
      return { tweets: [], nextCursor: "" };
    }
  }

  const photoPromise: Promise<TimelineResult | null> = wantPh
    ? gqlQuery(OPS.UserPhotoTimeline, {
        screenName,
        count: 20,
        cursor: phCur || undefined,
      }).then((data) =>
        extractTimeline(
          data?.user_result_by_screen_name?.result?.profile_user_photo_timeline?.timeline?.instructions,
        ),
      )
    : Promise.resolve(null);

  const videoPromise: Promise<TimelineResult | null> = wantVd
    ? gqlQuery(OPS.UserVideoTimeline, {
        screenName,
        count: 20,
        cursor: vdCur || undefined,
      }).then((data) =>
        extractTimeline(
          data?.user_result_by_screen_name?.result?.profile_user_video_timeline?.timeline?.instructions,
        ),
      )
    : Promise.resolve(null);

  const [phSettled, vdSettled] = await Promise.allSettled([photoPromise, videoPromise]);
  const phRes = phSettled.status === "fulfilled" ? phSettled.value : null;
  const vdRes = vdSettled.status === "fulfilled" ? vdSettled.value : null;

  const byId = new Map<string, NormalizedTweet>();
  if (phRes) {
    for (const t of phRes.tweets) {
      if (!byId.has(t.id)) byId.set(t.id, t);
    }
  }
  if (vdRes) {
    for (const t of vdRes.tweets) {
      if (!byId.has(t.id)) byId.set(t.id, t);
    }
  }

  const merged = Array.from(byId.values()).sort((a, b) => b.createdAtMs - a.createdAtMs);
  if (!cursor && merged.length === 0) {
    const fallback = await fetchUserTweets(screenName, "");
    return {
      tweets: fallback.tweets.filter((t) => t.playable || t.photos.length > 0),
      nextCursor: fallback.nextCursor ? "tw:" + fallback.nextCursor : "",
    };
  }

  const nextPh = phRes?.nextCursor || "";
  const nextVd = vdRes?.nextCursor || "";
  const nextCursor =
    nextPh || nextVd
      ? `ph:${encodeURIComponent(nextPh)}|vd:${encodeURIComponent(nextVd)}`
      : "";
  return { tweets: merged, nextCursor };
}

export async function fetchUserLikes(restId: string, cursor: string): Promise<TimelineResult> {
  const data = await rwebGqlQuery(
    OPS.Likes,
    {
      userId: restId,
      count: 20,
      cursor: cursor || undefined,
      includePromotedContent: false,
      withClientEventToken: false,
      withBirdwatchNotes: false,
      withVoice: true,
    },
    RWEB_TIMELINE_FEATURES,
    RWEB_TIMELINE_TOGGLES,
  );
  const ins =
    data?.user?.result?.timeline?.timeline?.instructions ||
    data?.user?.result?.timeline_v2?.timeline?.instructions;
  return extractTimeline(ins);
}

export async function fetchTweetDetail(focalTweetId: string, cursor = ""): Promise<TweetDetailResult> {
  const data = await gqlQuery(OPS.TweetDetail, {
    focalTweetId,
    withFocalTweet: true,
    cursor: cursor || undefined,
  });
  return extractTweetDetail(data, focalTweetId);
}

export async function fetchTweetByRestId(restId: string): Promise<NormalizedTweet | null> {
  const data = await gqlQuery(OPS.TweetResultByRestId, {
    restId,
    withFocalTweet: true,
  });
  return normalizeTweet(data?.tweet_result_by_rest_id?.result || data?.tweetResult?.result);
}

export async function fetchUserByScreenName(screenName: string): Promise<NormalizedUser | null> {
  const data = await gqlQuery(OPS.UserByScreenName, {
    screenName,
    withIdentity: true,
  });
  return normalizeUser(data?.user_result_by_screen_name?.result || data?.user?.result);
}

export async function fetchUserByRestId(restId: string): Promise<NormalizedUser | null> {
  const data = await rwebGqlQuery(
    OPS.UserByRestId,
    { userId: restId, withSafetyModeUserFields: true },
    USER_BY_REST_ID_FEATURES,
    USER_BY_REST_ID_TOGGLES,
  );
  return normalizeUser(
    data?.user?.result || data?.user_result?.result || data?.users_results?.[0]?.result,
  );
}

function cacheViewerIdentity(u: NormalizedUser): void {
  if (u.screenName) kvSet(KV_VIEWER_SN, u.screenName);
  if (u.restId) kvSet(KV_VIEWER_RID, u.restId);
}

export async function fetchViewer(): Promise<NormalizedUser | null> {
  try {
    const data = await gqlQuery(OPS.viewerQuery, {});
    const u = normalizeUser(data?.viewer_v2?.user_results?.result || data?.viewer?.user_results?.result);
    if (u) {
      cacheViewerIdentity(u);
      return u;
    }
  } catch (e) {
    if (e instanceof ApiError && (e.status === 401 || e.status === 403)) {
      return null;
    }
  }
  // 兜底：REST 1.1 account/settings.json + UserByScreenName
  try {
    const settings = await restGet("/1.1/account/settings.json");
    const sn = trimStr(settings?.screen_name);
    if (!sn) return null;
    const profile = await fetchUserByScreenName(sn).catch(() => null);
    if (profile) {
      cacheViewerIdentity(profile);
      return profile;
    }
    const fallback: NormalizedUser = {
      restId: "",
      screenName: sn,
      name: sn,
      avatar: "",
      banner: "",
      verified: "",
      avatarSquare: false,
      bio: "",
      bioTranslatable: false,
      location: "",
      followers: 0,
      followingCount: 0,
      tweetsCount: 0,
      following: false,
    };
    cacheViewerIdentity(fallback);
    return fallback;
  } catch {
    return null;
  }
}

export async function mutateFavorite(tweetId: string, on: boolean): Promise<void> {
  if (on) {
    await gqlMutateWithFallback(
      OPS.FavoriteTweet,
      { tweetId },
      OPS.FavoriteTweetFallback,
      { tweet_id: tweetId },
    );
  } else {
    await gqlMutateWithFallback(
      OPS.UnfavoriteTweet,
      { tweetId },
      OPS.UnfavoriteTweetFallback,
      { tweet_id: tweetId },
    );
  }
}

export async function mutateRetweet(tweetId: string, on: boolean): Promise<void> {
  if (on) {
    await gqlMutateWithFallback(
      OPS.CreateRetweet,
      { tweet_id: tweetId, dark_request: false },
      OPS.CreateRetweetFallback,
      { tweetId },
    );
  } else {
    await gqlMutateWithFallback(
      OPS.DeleteRetweet,
      { source_tweet_id: tweetId, dark_request: false },
      OPS.DeleteRetweetFallback,
      { tweetId },
    );
  }
}

export async function mutateBookmark(tweetId: string, on: boolean): Promise<void> {
  if (on) {
    await gqlMutateWithFallback(
      OPS.BookmarkAdd,
      { tweetId },
      OPS.BookmarkAddFallback,
      { tweet_id: tweetId },
    );
  } else {
    await gqlMutateWithFallback(
      OPS.BookmarkDelete,
      { tweetId },
      OPS.BookmarkDeleteFallback,
      { tweet_id: tweetId },
    );
  }
}

export async function mutateCreatePost(text: string): Promise<NormalizedTweet | null> {
  const data = await gqlMutate(
    OPS.CreateTweet,
    {
      tweet_text: text,
      dark_request: false,
    },
    true,
  );
  return normalizeTweet(
    data?.create_tweet?.tweet_results?.result || data?.create_tweet?.tweet_result?.result,
  );
}

export async function mutateCreateReply(replyToTweetId: string, text: string): Promise<NormalizedTweet | null> {
  const data = await gqlMutate(
    OPS.CreateTweet,
    {
      tweet_text: text,
      reply: {
        in_reply_to_tweet_id: replyToTweetId,
        exclude_reply_user_ids: [],
      },
    },
    true,
  );
  return normalizeTweet(
    data?.create_tweet?.tweet_results?.result || data?.create_tweet?.tweet_result?.result,
  );
}

export async function mutateFriendship(
  target: { restId?: string; screenName?: string },
  on: boolean,
): Promise<void> {
  const path = on ? "/1.1/friendships/create.json" : "/1.1/friendships/destroy.json";
  const fields: Record<string, string> = {};
  if (target.restId && isNumericID(target.restId)) {
    fields.user_id = target.restId;
  } else if (target.screenName) {
    fields.screen_name = target.screenName.replace(/^@/, "");
  } else {
    throw new Error("twitter: 无法解析要关注的用户 ID");
  }
  await restPostForm(path, fields);
}

export async function translateTweet(tweetId: string, destLang = ""): Promise<NormalizedTranslation> {
  const id = trimStr(tweetId);
  if (!id) throw new Error("twitter: 推文 ID 不能为空");
  const lang = trimStr(destLang);
  const destParam = lang ? `Some(${encodeURIComponent(lang)})` : "None";
  const path = `/1.1/strato/column/None/tweetId=${encodeURIComponent(id)},destinationLanguage=${destParam},translationSource=Some(Google),feature=None,timeout=None,onlyCached=None/translation/service/translateTweet`;
  const res = await restGet(path);
  const rawText = trimStr(res?.translation);
  const transUrls = Array.isArray(res?.entities?.urls) ? res.entities.urls : [];
  const text = dropReplyMentions(
    normalizeTranslationText(rawText, transUrls, [], new Set<string>()),
    getCachedTweet(id)?.replyMentions || [],
  );
  if (!text) {
    throw new Error("twitter: 暂无可用翻译");
  }
  return {
    text,
    sourceLang: trimStr(res?.sourceLanguage || res?.source_language),
    provider: trimStr(res?.translationSource || res?.translation_source) || "Google",
  };
}

export async function translateProfile(restId: string, destLang = ""): Promise<NormalizedTranslation> {
  const id = trimStr(restId);
  if (!id) throw new Error("twitter: 用户 ID 不能为空");
  const lang = trimStr(destLang);
  const destParam = lang ? `Some(${encodeURIComponent(lang)})` : "None";
  const path = `/1.1/strato/column/None/profileUserId=${encodeURIComponent(id)},destinationLanguage=${destParam},translationSource=Some(Google)/translation/service/translateProfile`;
  const res = await restGet(path);
  const pt = res?.profileTranslation || res;
  const rawText = trimStr(pt?.translation);
  const transUrls = Array.isArray(pt?.entities?.urls) ? pt.entities.urls : [];
  const text = normalizeTranslationText(rawText, transUrls, [], new Set<string>());
  if (!text) {
    throw new Error("twitter: 暂无可用简介翻译");
  }
  return {
    text,
    sourceLang: trimStr(pt?.sourceLanguage || pt?.language || pt?.source_language),
    provider: trimStr(pt?.translationSource || pt?.translation_source) || "Google",
  };
}
