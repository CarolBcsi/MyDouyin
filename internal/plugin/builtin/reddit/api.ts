// api.ts — Reddit (www.reddit.com / oauth.reddit.com) 协议边界、鉴权、Markdown 清理与领域归一化层。
// 纯可擦除 TypeScript（moejs 运行时）：不使用 enum / namespace / TextEncoder / atob / WebCrypto / Node 内置模块。

declare const host: {
  config(): { baseUrl: string; proxyUrl: string; direct: boolean };
  nowMillis(): number;
  randomHex(numBytes?: number): string;
  kvGet(key: string): string | undefined;
  kvSet(key: string, value: string | null | undefined): void;
  cacheGet?(key: string, reserve?: boolean): string;
  cacheSet?(key: string, value: string): void;
  secretGet(key: string): string | undefined;
  secretSet(key: string, value: string | null | undefined): void;
  secretDelete(key: string): void;
  getCookieHeader(rawUrl: string): string;
  importCookie(rawCookie: string, targetUrl?: string): void;
  clearCookies(): void;
};

export const WEB_UA =
  "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/133.0.0.0 Safari/537.36";

export const OAUTH_UA = "desktop:MyDouyin.MyReddit:v0.1.0";
export const REDDIT_ORIGIN = "https://www.reddit.com";
export const REDDIT_REFERER = "https://www.reddit.com/";
const DEFAULT_WEB_BASE = "https://www.reddit.com";
const DEFAULT_OAUTH_BASE = "https://oauth.reddit.com";

export const SEC_OAUTH_TOKEN = "oauth_token";
const KV_MODHASH = "rd_modhash";
const KV_VIEWER = "rd_viewer";
const KV_EPOCH = "rd_cache_epoch";
const KV_SHOW_NSFW = "rd_show_nsfw";
const KV_FAVORITE_SUBS = "rd_favorite_subs";

const POST_CACHE_TTL_MS = 5 * 60 * 1000;
const COMMENTS_CACHE_TTL_MS = 60 * 1000;

export class ApiError extends Error {
  status: number;

  constructor(message: string, status = 0) {
    super(message);
    this.status = status;
  }
}

// ---------- 归一化领域模型 ----------

export interface SessionState {
  signedIn: boolean;
  mode: "oauth" | "cookie" | "guest";
  oauthToken: string;
  hasRedditSession: boolean;
  tokenV2: string;
}

export interface RedditViewer {
  id: string;
  name: string;
  avatar: string;
  totalKarma: number;
  linkKarma: number;
  commentKarma: number;
  modhash: string;
}

export interface NormalizedBadge {
  text: string;
  color?: string;
}

export interface NormalizedPhoto {
  url: string;
  width: number;
  height: number;
}

export interface NormalizedVideoVariant {
  id: string;
  label: string;
  url: string;
  urlKind: "hls" | "mp4";
  quality: string;
  weight: number;
}

export interface NormalizedLinkCard {
  kind: "link";
  url: string;
  domain: string;
  title: string;
  description: string;
  imageUrl: string;
  imageAspect: number;
}

export interface NormalizedQuotedPost {
  id: string;
  authorId: string;
  authorName: string;
  authorHandle: string;
  text: string;
  posterUrl: string;
  posterAspect: number;
  playable: boolean;
  createdUtcSec: number;
}

export interface NormalizedPost {
  bareId: string;
  id: string; // "t3_<bareId>"
  title: string;
  selftext: string;
  subreddit: string;
  author: string;
  avatarUrl: string;
  createdUtcSec: number;
  score: number;
  liked: boolean;
  numComments: number;
  numCrossposts: number;
  saved: boolean;
  pinned: boolean;
  over18: boolean;
  spoiler: boolean;
  isOC: boolean;
  badges: NormalizedBadge[];
  playable: boolean;
  isGif: boolean;
  durationSec: number;
  posterUrl: string;
  posterAspect: number;
  photos: NormalizedPhoto[];
  videoVariants: NormalizedVideoVariant[];
  linkCard?: NormalizedLinkCard;
  quoted?: NormalizedQuotedPost;
  permalink: string;
}

export interface NormalizedUserCommentCard {
  id: string; // "t1_<id>"
  workId: string; // "t3_<linkId>"
  linkTitle: string;
  subreddit: string;
  author: string;
  body: string;
  photos: NormalizedPhoto[];
  score: number;
  liked: boolean;
  saved: boolean;
  createdUtcSec: number;
  over18: boolean;
}

export interface NormalizedReply {
  id: string; // "t1_<id>"
  author: string;
  isAuthor: boolean;
  pinned: boolean;
  text: string;
  score: number;
  liked: boolean;
  createdUtcSec: number;
  replyTo?: string;
  authorFullname: string; // "t2_<id>"，已注销的作者没有
  images: string[];
}

export interface NormalizedCommentThread {
  id: string; // "t1_<id>"
  author: string;
  isAuthor: boolean;
  pinned: boolean;
  text: string;
  score: number;
  liked: boolean;
  createdUtcSec: number;
  replies: NormalizedReply[];
  moreChildIds: string[];
  moreCount: number;
  authorFullname: string;
  images: string[];
}

export interface ListingResult {
  posts: NormalizedPost[];
  commentCards: NormalizedUserCommentCard[];
  after: string;
}

export interface PostCommentsResult {
  post: NormalizedPost | null;
  threads: NormalizedCommentThread[];
  moreTopIds: string[];
}

export interface SubredditSuggestion {
  name: string;
  title: string;
  subscribers: number;
  over18: boolean;
}

export interface NormalizedProfile {
  id: string;
  name: string;
  redId: string;
  avatar: string;
  banner: string;
  desc: string;
  fans: number;
  liked: number;
  posts: number;
  following: boolean;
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
  if (val === "") {
    host.kvSet(key, null);
  } else {
    host.kvSet(key, val);
  }
}

export function formatDurationSec(sec: number): string {
  const total = Math.max(0, Math.floor(sec));
  if (total <= 0) return "";
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = total % 60;
  if (h > 0) {
    return `${h}:${String(m).padStart(2, "0")}:${String(s).padStart(2, "0")}`;
  }
  return `${m}:${String(s).padStart(2, "0")}`;
}

export function fmtRelativeTime(utcSec: number): string {
  if (!utcSec || utcSec <= 0) return "";
  const ms = utcSec * 1000;
  const diffSec = Math.floor((nowMs() - ms) / 1000);
  if (diffSec < 60) return "刚刚";
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)}分钟前`;
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)}小时前`;
  const diffDays = Math.floor(diffSec / 86400);
  if (diffDays < 30) return `${diffDays}天前`;
  const d = new Date(ms);
  const yyyy = d.getFullYear();
  const mm = String(d.getMonth() + 1).padStart(2, "0");
  const dd = String(d.getDate()).padStart(2, "0");
  return `${yyyy}-${mm}-${dd}`;
}

export function formatSubscriberCount(n: number): string {
  if (!n || n <= 0) return "";
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1).replace(/\.0$/, "")}M 成员`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(1).replace(/\.0$/, "")}K 成员`;
  return `${n} 成员`;
}

// ---------- 文本 / HTML 实体 / Markdown 清理 ----------

export function decodeEntities(s: string): string {
  if (!s) return "";
  let out = s
    .replace(/&#x200b;/gi, "")
    .replace(/&amp;/gi, "&")
    .replace(/&lt;/gi, "<")
    .replace(/&gt;/gi, ">")
    .replace(/&quot;/gi, '"')
    .replace(/&#39;|&apos;/gi, "'")
    .replace(/&nbsp;/gi, " ");
  out = out.replace(/&#(\d+);/g, (_m, dec) => {
    const code = parseInt(dec, 10);
    return Number.isFinite(code) && code > 0 && code <= 0x10ffff ? String.fromCodePoint(code) : "";
  });
  out = out.replace(/&#x([0-9a-f]+);/gi, (_m, hex) => {
    const code = parseInt(hex, 16);
    return Number.isFinite(code) && code > 0 && code <= 0x10ffff ? String.fromCodePoint(code) : "";
  });
  return out;
}

export function decodeUrl(raw: unknown): string {
  const s = decodeEntities(trimStr(raw));
  if (!s) return "";
  if (s.startsWith("//")) return "https:" + s;
  return s;
}

function isUsableImageUrl(u: string): boolean {
  if (!u) return false;
  if (!/^https?:\/\//i.test(u)) return false;
  return true;
}

// 「\_」是字面的「_」：先换成私用区字符，免得被当成格式，最后再还原。
const ESCAPABLE = "\\`*_{}[]()#+-.!>~|^<";

function sameLink(label: string, url: string): boolean {
  const bare = (u: string) => u.replace(/^https?:\/\/(?:www\.)?/i, "").replace(/\/$/, "");
  return bare(label) === bare(url);
}

function cleanInlineMarkdown(line: string): string {
  const unescape = (t: string) => t.replace(/[\uE000-\uE01F]/g, (c) => ESCAPABLE[c.charCodeAt(0) - 0xe000] || "");
  const escaped = line.replace(/\\([\\`*_{}\[\]()#+\-.!>~|^<])/g, (_m, c) =>
    String.fromCharCode(0xe000 + ESCAPABLE.indexOf(c)),
  );
  // Markdown links: [label](url)
  let s = escaped.replace(/\[([^\]]+)\]\((https?:\/\/[^\s)]+)(?:\s+"[^"]*")?\)/g, (_m, label, url) => {
    const lbl = trimStr(label);
    const cleanUrl = trimStr(url);
    if (!lbl || sameLink(unescape(lbl), unescape(cleanUrl))) return cleanUrl;
    // Subreddit / user mention links like [r/golang](https://reddit.com/r/golang)
    if (/^\/?[ru]\/[A-Za-z0-9_-]+$/i.test(lbl)) return lbl.replace(/^\//, "");
    return `${lbl} (${cleanUrl})`;
  });
  // Reddit spoilers >!text!<
  s = s.replace(/>!([^!<]+)!</g, "$1");
  // Bold/italic/strikethrough
  s = s.replace(/\*\*([^*]+)\*\*/g, "$1");
  s = s.replace(/__([^_]+)__/g, "$1");
  s = s.replace(/~~([^~]+)~~/g, "$1");
  s = s.replace(/(^|[\s(（\[【,;，。！？:：])\*([^*\n]+)\*(?=$|[\s)）\]】,;，。！？:：.])/g, "$1$2");
  // Superscript ^word or ^(words)
  s = s.replace(/\^\(([^)]+)\)/g, "$1");
  return unescape(s);
}

// 标题、列表与普通行；引用里面也会有这些。
function cleanBlockLine(line: string): string {
  const trimmed = line.trim();
  const heading = /^#{1,6}\s+(.*)$/.exec(trimmed);
  if (heading) return cleanInlineMarkdown(heading[1]);
  const item = /^[-*+]\s+(.*)$/.exec(trimmed);
  if (item) return `• ${cleanInlineMarkdown(item[1])}`;
  const ord = /^(\d+\.)\s+(.*)$/.exec(trimmed);
  if (ord) return `${ord[1]} ${cleanInlineMarkdown(ord[2])}`;
  return cleanInlineMarkdown(line);
}

// 正文里的图片是网址或 ![](id)，取出来单独显示，说明文字留在正文。
function takeInlineImages(raw: unknown, metadata: any): { text: string; photos: NormalizedPhoto[] } {
  const photos: NormalizedPhoto[] = [];
  const take = (target: string): boolean => {
    const giphy = /^giphy\|([A-Za-z0-9]+)/.exec(target);
    if (giphy) {
      photos.push({ url: `https://i.giphy.com/media/${giphy[1]}/480w_s.jpg`, width: 0, height: 0 });
      return true;
    }
    const file = /^https:\/\/(?:preview|i)\.redd\.it\/([A-Za-z0-9]+)\.(?:jpe?g|png|gif|webp)(?:\?|$)/i.exec(target);
    const meta = metadata?.[target] || (file && metadata?.[file[1]]);
    const still = meta?.e === "AnimatedImage" ? meta.p?.[meta.p.length - 1] : null;
    const src = still?.u ? still : meta?.s;
    const url = decodeUrl(src?.u || src?.gif) || (file ? decodeUrl(target) : "");
    if (!url) return false;
    photos.push({ url, width: parseNum(src?.x), height: parseNum(src?.y) });
    return true;
  };
  const text = trimStr(raw).replace(
    /(!?)\[([^\]]*)\]\(([^\s)]+)(?:\s+"[^"]*")?\)|https:\/\/(?:preview|i)\.redd\.it\/[^\s)\]]+/g,
    (all, bang, label, target) => {
      if (!take(target || all)) return bang && !/^https?:/i.test(target) ? "[表情]" : all;
      return !label || bang || /^https?:/i.test(label) ? "" : label;
    },
  );
  return { text, photos };
}

export function cleanRedditMarkdown(raw: unknown): string {
  const input = decodeEntities(trimStr(raw))
    .replace(/\r\n/g, "\n")
    .replace(/\r/g, "\n")
    .replace(/\u200B/g, "");
  if (!input) return "";

  const lines = input.split("\n");
  const out: string[] = [];
  let inFence = false;

  for (let i = 0; i < lines.length; i++) {
    const rawLine = lines[i];
    const trimmed = rawLine.trim();

    if (/^```/.test(trimmed)) {
      inFence = !inFence;
      out.push("```");
      continue;
    }
    if (inFence) {
      out.push(rawLine);
      continue;
    }
    // Preserve indented code lines (4 spaces or leading tab)
    if (/^(?: {4}|\t)\S/.test(rawLine)) {
      out.push(rawLine);
      continue;
    }
    // Horizontal rules
    if (/^(?:[-*_]\s*){3,}$/.test(trimmed)) {
      continue;
    }
    // Blockquotes (preserve quote marker cleanly); a line that starts with >! is a spoiler
    if (/^>(?!!)/.test(trimmed)) {
      const quoted = cleanBlockLine(trimmed.replace(/^(?:>(?!!)\s?)+/, ""));
      out.push(quoted && `> ${quoted}`);
      continue;
    }
    out.push(cleanBlockLine(rawLine));
  }

  return out
    .join("\n")
    .replace(/\n{3,}/g, "\n\n")
    .trim();
}

// ---------- ID / URL 规范化 ----------

export function extractBarePostId(raw: string): string {
  const s = trimStr(raw);
  if (!s) return "";
  if (/^t3_[a-z0-9]+$/i.test(s)) return s.slice(3).toLowerCase();
  const cm = /\/comments\/([a-z0-9]{2,12})(?:[/?#]|$)/i.exec(s);
  if (cm && cm[1]) return cm[1].toLowerCase();
  const shortM = /^https?:\/\/(?:www\.)?redd\.it\/([a-z0-9]{2,12})(?:[/?#]|$)/i.exec(s);
  if (shortM && shortM[1]) return shortM[1].toLowerCase();
  if (/^[a-z0-9]{4,12}$/i.test(s)) return s.toLowerCase();
  return "";
}

export function ensurePostFullname(raw: string): string {
  const bare = extractBarePostId(raw);
  if (bare) return "t3_" + bare;
  const s = trimStr(raw);
  if (/^t[13]_[a-z0-9]+$/i.test(s)) return s;
  return s;
}

export function ensureCommentFullname(raw: string): string {
  const s = trimStr(raw);
  if (!s) return "";
  if (/^t1_[a-z0-9]+$/i.test(s)) return s;
  if (/^[a-z0-9]{4,12}$/i.test(s)) return "t1_" + s.toLowerCase();
  return s;
}

export function extractBareCommentId(raw: string): string {
  const s = trimStr(raw);
  if (/^t1_[a-z0-9]+$/i.test(s)) return s.slice(3);
  return s;
}

export function normalizeSubredditName(raw: string): string {
  let s = trimStr(raw);
  s = s.replace(/^https?:\/\/(?:[\w-]+\.)?reddit\.com\/r\//i, "");
  s = s.replace(/^\/?r\//i, "");
  s = s.replace(/[/?#].*$/, "").trim();
  return s;
}

export function isValidSubredditName(name: string): boolean {
  return /^[A-Za-z0-9_]{2,30}$/.test(name);
}

// ---------- Base URL 路由 ----------

function configuredBase(): string {
  return trimStr(host.config()?.baseUrl).replace(/\/+$/, "");
}

function isDefaultRedditBase(raw: string): boolean {
  if (!raw) return true;
  const lower = raw.toLowerCase();
  return (
    lower === "https://www.reddit.com" ||
    lower === "https://reddit.com" ||
    lower === "https://old.reddit.com" ||
    lower === "https://new.reddit.com" ||
    lower === "https://sh.reddit.com" ||
    lower === "https://oauth.reddit.com"
  );
}

export function isLoopbackBase(): boolean {
  const raw = configuredBase().toLowerCase();
  return (
    raw.startsWith("http://127.0.0.1") ||
    raw.startsWith("http://localhost") ||
    raw.startsWith("http://[::1]") ||
    raw.startsWith("https://127.0.0.1") ||
    raw.startsWith("https://localhost")
  );
}

export function apiBase(mode: "oauth" | "cookie" | "guest"): string {
  const cfg = configuredBase();
  if (cfg && !isDefaultRedditBase(cfg)) {
    return cfg;
  }
  if (mode === "oauth") {
    return DEFAULT_OAUTH_BASE;
  }
  return DEFAULT_WEB_BASE;
}

// ---------- 设置读写 ----------

export function getShowNsfw(): boolean {
  return kvGet(KV_SHOW_NSFW) === "true";
}

export function setShowNsfw(on: boolean): void {
  kvSet(KV_SHOW_NSFW, on ? "true" : "false");
}

export function getFavoriteSubs(): string[] {
  const raw = kvGet(KV_FAVORITE_SUBS);
  if (!raw) return [];
  try {
    const arr = JSON.parse(raw);
    if (!Array.isArray(arr)) return [];
    const out: string[] = [];
    const seen: Record<string, boolean> = {};
    for (const item of arr) {
      const sub = normalizeSubredditName(String(item || ""));
      if (!sub || !isValidSubredditName(sub)) continue;
      const lower = sub.toLowerCase();
      if (seen[lower]) continue;
      seen[lower] = true;
      out.push(sub);
    }
    return out;
  } catch {
    return [];
  }
}

export function setFavoriteSubs(subs: string[]): void {
  const out: string[] = [];
  const seen: Record<string, boolean> = {};
  for (const raw of subs) {
    const sub = normalizeSubredditName(raw);
    if (!sub || !isValidSubredditName(sub)) continue;
    const lower = sub.toLowerCase();
    if (seen[lower]) continue;
    seen[lower] = true;
    out.push(sub);
  }
  kvSet(KV_FAVORITE_SUBS, out.length ? JSON.stringify(out) : "");
}

export function getOAuthToken(): string {
  return trimStr(host.secretGet(SEC_OAUTH_TOKEN));
}

export function setOAuthToken(raw: string): void {
  const clean = trimStr(raw).replace(/^bearer\s+/i, "").trim();
  if (clean) {
    host.secretSet(SEC_OAUTH_TOKEN, clean);
  } else {
    host.secretDelete(SEC_OAUTH_TOKEN);
  }
  kvSet(KV_VIEWER, "");
  kvSet(KV_MODHASH, "");
  invalidateCaches();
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
  const oauthToken = getOAuthToken();
  const cookies: Record<string, string> = {
    ...parseCookieHeader(host.getCookieHeader("https://reddit.com/")),
    ...parseCookieHeader(host.getCookieHeader("https://www.reddit.com/")),
  };
  if (isLoopbackBase()) {
    const local = parseCookieHeader(host.getCookieHeader(configuredBase() + "/"));
    for (const k of Object.keys(local)) {
      if (!cookies[k]) cookies[k] = local[k];
    }
  }
  const hasRedditSession = Boolean(trimStr(cookies.reddit_session));
  const tokenV2 = trimStr(cookies.token_v2);
  const hasCookie = hasRedditSession || Boolean(tokenV2);
  if (oauthToken) {
    return {
      signedIn: true,
      mode: "oauth",
      oauthToken,
      hasRedditSession,
      tokenV2,
    };
  }
  if (hasCookie) {
    return {
      signedIn: true,
      mode: "cookie",
      oauthToken: "",
      hasRedditSession,
      tokenV2,
    };
  }
  return {
    signedIn: false,
    mode: "guest",
    oauthToken: "",
    hasRedditSession: false,
    tokenV2: "",
  };
}

function isAllowedRedditDomain(domain: unknown): boolean {
  const d = trimStr(domain).toLowerCase().replace(/^\.+/, "");
  if (!d) return true;
  return d === "reddit.com" || d.endsWith(".reddit.com");
}

function parseExpirationSec(v: unknown): number {
  if (typeof v === "number") return Number.isFinite(v) ? v : 0;
  if (typeof v === "string") {
    const s = v.trim();
    const n = parseFloat(s);
    if (Number.isFinite(n) && /^\d+(?:\.\d+)?$/.test(s)) return n;
    const parsedMs = Date.parse(s);
    if (Number.isFinite(parsedMs) && parsedMs > 0) return parsedMs / 1000;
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
          if (!isAllowedRedditDomain(item.domain)) continue;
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
      if (!isAllowedRedditDomain(parts[0])) continue;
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
  if (!map.reddit_session && !map.token_v2) {
    throw new Error("导入失败：Cookie 中缺少 reddit_session 或 token_v2，请在已登录的 reddit.com 页面复制完整 Cookie");
  }
  const cookieStr = pairs.map(([k, v]) => `${k}=${v}`).join("; ");
  host.importCookie(cookieStr, "https://reddit.com/");
  host.importCookie(cookieStr, "https://www.reddit.com/");
  if (isLoopbackBase()) {
    host.importCookie(cookieStr);
  }
  kvSet(KV_MODHASH, "");
  kvSet(KV_VIEWER, "");
  invalidateCaches();
}

export function logoutSession(): void {
  host.clearCookies();
  host.secretDelete(SEC_OAUTH_TOKEN);
  kvSet(KV_MODHASH, "");
  kvSet(KV_VIEWER, "");
  invalidateCaches();
}

// ---------- 跨 worker 内存缓存（帖子、评论、分页游标、展开回复） ----------

let memModhash = "";

function currentEpoch(): string {
  let e = kvGet(KV_EPOCH);
  if (!e) {
    e = host.randomHex(6) || "1";
    kvSet(KV_EPOCH, e);
  }
  return e;
}

export function invalidateCaches(): void {
  memModhash = "";
  kvSet(KV_EPOCH, host.randomHex(6) || String(nowMs()));
  if (host.cacheSet) host.cacheSet("", "");
}

function cacheRead(key: string): string {
  if (host.cacheGet) return host.cacheGet(key) || "";
  return "";
}

function cacheWrite(key: string, val: string): void {
  if (host.cacheSet) host.cacheSet(key, val);
}

export function cachePost(post: NormalizedPost): void {
  if (!post?.bareId) return;
  cacheWrite("rd_post:" + post.bareId, JSON.stringify({ epoch: currentEpoch(), at: nowMs(), post }));
}

export function getCachedPost(rawId: string): NormalizedPost | null {
  const bare = extractBarePostId(rawId);
  if (!bare) return null;
  try {
    const raw = cacheRead("rd_post:" + bare);
    if (!raw) return null;
    const parsed = JSON.parse(raw);
    if (parsed.epoch !== currentEpoch() || nowMs() - parsed.at > POST_CACHE_TTL_MS) return null;
    return parsed.post as NormalizedPost;
  } catch {
    return null;
  }
}

export function updateCachedPostInteraction(
  rawId: string,
  patch: { liked?: boolean; saved?: boolean },
): void {
  const post = getCachedPost(rawId);
  if (!post) return;
  if (typeof patch.liked === "boolean" && post.liked !== patch.liked) {
    post.liked = patch.liked;
    post.score = Math.max(0, post.score + (patch.liked ? 1 : -1));
  }
  if (typeof patch.saved === "boolean") {
    post.saved = patch.saved;
  }
  cachePost(post);
}

function cacheComments(barePostId: string, sortKey: string, res: PostCommentsResult): void {
  if (!barePostId) return;
  cacheWrite(`rd_cm:${barePostId}:${sortKey}`, JSON.stringify({ epoch: currentEpoch(), at: nowMs(), res }));
}

function getCachedComments(barePostId: string, sortKey: string): PostCommentsResult | null {
  if (!barePostId) return null;
  try {
    const raw = cacheRead(`rd_cm:${barePostId}:${sortKey}`);
    if (!raw) return null;
    const parsed = JSON.parse(raw);
    if (parsed.epoch !== currentEpoch() || nowMs() - parsed.at > COMMENTS_CACHE_TTL_MS) return null;
    return parsed.res as PostCommentsResult;
  } catch {
    return null;
  }
}

export function clearCachedComments(rawPostId: string): void {
  const bare = extractBarePostId(rawPostId);
  if (!bare) return;
  for (const s of ["best", "top", "new"]) {
    cacheWrite(`rd_cm:${bare}:${s}`, "");
  }
}

export interface CachedReplyBucket {
  pending: NormalizedReply[];
  moreIds: string[];
  rootAuthor: string;
}

export function cacheReplyBucket(barePostId: string, rootFullname: string, bucket: CachedReplyBucket): void {
  if (!barePostId || !rootFullname) return;
  cacheWrite(
    `rd_rpl:${barePostId}:${rootFullname}`,
    JSON.stringify({ epoch: currentEpoch(), at: nowMs(), bucket }),
  );
}

export function getCachedReplyBucket(barePostId: string, rootFullname: string): CachedReplyBucket | null {
  if (!barePostId || !rootFullname) return null;
  try {
    const raw = cacheRead(`rd_rpl:${barePostId}:${rootFullname}`);
    if (!raw) return null;
    const parsed = JSON.parse(raw);
    if (parsed.epoch !== currentEpoch() || nowMs() - parsed.at > POST_CACHE_TTL_MS) return null;
    return parsed.bucket as CachedReplyBucket;
  } catch {
    return null;
  }
}

export function savePageCursor(feedKey: string, page: number, after: string): void {
  // 不放 cacheSet：那里只有 40 格，看几个标签的帖子就会把游标挤掉，列表就提前到底。
  // 「__」开头的 KV 只在内存里。
  kvSet(`__rd_cur:${feedKey}:${page}`, JSON.stringify({ epoch: currentEpoch(), after }));
}

export function loadPageCursor(feedKey: string, page: number): string {
  try {
    const raw = kvGet(`__rd_cur:${feedKey}:${page}`);
    if (!raw) return "";
    const parsed = JSON.parse(raw);
    if (parsed.epoch !== currentEpoch()) return "";
    return trimStr(parsed.after);
  } catch {
    return "";
  }
}

function captureModhash(data: any): void {
  const uh = trimStr(data?.data?.modhash || data?.modhash);
  if (uh) {
    memModhash = uh;
    kvSet(KV_MODHASH, uh);
  }
}

export function getCachedModhash(): string {
  if (memModhash) return memModhash;
  const stored = kvGet(KV_MODHASH);
  if (stored) memModhash = stored;
  return stored;
}

// ---------- HTTP 传输层 ----------

function looksLikeBlockHtml(text: string): boolean {
  const head = text.slice(0, 600).toLowerCase();
  return (
    head.includes("<!doctype html") ||
    head.includes("<html") ||
    head.includes("whoa there, pardner") ||
    head.includes("blocked by network security") ||
    head.includes("you've been blocked") ||
    head.includes("please log in to continue")
  );
}

// 风控页。另一种「whoa there, pardner … Try logging in」页说的是凭据没被认可，不算在内。
function isNetworkBlock(text: string): boolean {
  return /blocked by network security|you've been blocked/i.test(text);
}

function networkBlockHint(path: string): string {
  if (path.includes("/search.json")) {
    return "Reddit 风控拦截了关键词搜索，不是账号问题。可以改搜 r/社区名、u/用户名，或粘贴帖子链接";
  }
  if (/\/new\.json/.test(path)) return "Reddit 风控拦截了「最新」排序，不是账号问题，请换其他排序";
  return "Reddit 风控拦截了这个请求，不是账号问题，请稍后重试";
}

// 与登录无关的拒绝不提「登录」，免得用户白白重新登录。
function accessError(session: SessionState, status: number, text: string, path: string): ApiError {
  if (!session.signedIn) {
    return new ApiError("Reddit 限制了当前网络的访客访问，请先登录 Reddit 账号后再继续浏览", status);
  }
  if (isNetworkBlock(text)) {
    return new ApiError(`${networkBlockHint(path)} (HTTP ${status})`, status);
  }
  if (status === 403 && text.includes('"reason"')) {
    return new ApiError("Reddit 拒绝访问，这里可能是私密或受限的社区 (HTTP 403)", status);
  }
  return new ApiError(`Reddit 登录凭据已失效，请重新登录 Reddit 账号 (HTTP ${status})`, status);
}

function buildRequestHeaders(session: SessionState, isPost = false, modhash = ""): Record<string, string> {
  const headers: Record<string, string> = {
    Accept: "application/json, text/plain, */*",
    "Accept-Language": "zh-CN,zh;q=0.9,en;q=0.8",
  };
  if (session.mode === "oauth") {
    headers["Authorization"] = "Bearer " + session.oauthToken;
    headers["User-Agent"] = OAUTH_UA;
  } else {
    headers["User-Agent"] = WEB_UA;
    headers["Referer"] = REDDIT_REFERER;
    headers["Origin"] = REDDIT_ORIGIN;
  }
  if (isPost) {
    headers["Content-Type"] = "application/x-www-form-urlencoded; charset=UTF-8";
    if (modhash) {
      headers["X-Modhash"] = modhash;
    }
  }
  return headers;
}

function appendRawJson(pathAndQuery: string): string {
  if (/(?:^|[?&])raw_json=/.test(pathAndQuery)) return pathAndQuery;
  return pathAndQuery + (pathAndQuery.includes("?") ? "&" : "?") + "raw_json=1";
}

// www.reddit.com 的风控对已登录会话也拦这几种列表（/best 与评论不拦），
// oauth.reddit.com 则凭同一会话的 token_v2 放行；评论反而会被后者拦，不能整体切换。
// 「最新」和搜索两边都拦。头像接口两边都行，oauth 更快。
const TOKEN_PATH = /^\/(?:(?:r\/[^/?]+\/)?(?:hot|top|rising)|api\/user_data_by_account_ids)\.json(?:\?|$)/;

// token_v2 约一天过期。带着 reddit_session 而不带 token_v2 访问首页，Reddit 会签发新的，
// 由宿主从 Set-Cookie 存回会话。
async function renewTokenV2(stale: string): Promise<string> {
  const base = apiBase("cookie") + "/";
  const cookie = host
    .getCookieHeader(base)
    .split("; ")
    .filter((pair) => !pair.startsWith("token_v2="))
    .join("; ");
  const resp = await fetch(base, {
    method: "GET",
    headers: { Accept: "text/html", "User-Agent": WEB_UA, Cookie: cookie },
  });
  await resp.text();
  const next = getSession().tokenV2;
  return next === stale ? "" : next;
}

async function sendGet(session: SessionState, fullPath: string, signal?: AbortSignal) {
  const resp = await fetch(apiBase(session.mode) + appendRawJson(fullPath), {
    method: "GET",
    headers: buildRequestHeaders(session, false),
    signal,
  });
  return { resp, text: await resp.text() };
}

async function sendWithToken(session: SessionState, fullPath: string, signal?: AbortSignal) {
  const send = (token: string) => sendGet({ ...session, mode: "oauth", oauthToken: token }, fullPath, signal);
  const canRenew = session.hasRedditSession;
  const token = session.tokenV2 || (canRenew ? await renewTokenV2("") : "");
  if (!token) return sendGet(session, fullPath, signal);
  const first = await send(token);
  const refused =
    first.resp.status === 401 || (first.resp.status === 403 && /whoa there, pardner/i.test(first.text));
  if (!refused || !canRenew) return first;
  const renewed = await renewTokenV2(token);
  return renewed ? send(renewed) : first;
}

export async function redditGetFeedHtml(path: string): Promise<string> {
  const session = getSession();
  const resp = await fetch(apiBase("cookie") + path, {
    method: "GET",
    headers: { Accept: "text/html", "Accept-Language": "zh-CN,zh;q=0.9,en;q=0.8", "User-Agent": WEB_UA },
  });
  const text = await resp.text();
  if (resp.status === 401 || resp.status === 403) throw accessError(session, resp.status, text, path);
  if (!resp.ok) throw new ApiError(`Reddit 首页推荐加载失败 (HTTP ${resp.status})`, resp.status);
  return text;
}

export async function redditGetJson(pathAndQuery: string, signal?: AbortSignal): Promise<any> {
  const session = getSession();
  const fullPath = pathAndQuery.startsWith("/") ? pathAndQuery : "/" + pathAndQuery;
  // token 只发给 Reddit，不发给用户自设的镜像站。
  const viaToken =
    session.mode === "cookie" &&
    TOKEN_PATH.test(fullPath) &&
    (isDefaultRedditBase(configuredBase()) || isLoopbackBase());
  const { resp, text } = viaToken
    ? await sendWithToken(session, fullPath, signal)
    : await sendGet(session, fullPath, signal);
  const ct = trimStr(resp.headers?.get?.("content-type")).toLowerCase();

  if (resp.status === 401 || resp.status === 403 || ct.includes("text/html") || looksLikeBlockHtml(text)) {
    throw accessError(session, resp.status, text, fullPath);
  }
  if (resp.status === 429) {
    throw new ApiError("Reddit 请求过于频繁，请稍后重试 (HTTP 429)", 429);
  }
  if (!resp.ok) {
    throw new ApiError(`Reddit 接口请求失败 (HTTP ${resp.status})`, resp.status);
  }
  let json: any;
  try {
    json = JSON.parse(text);
  } catch {
    if (!session.signedIn) {
      throw new ApiError("Reddit 返回了非 JSON 拦截页面，请先登录 Reddit 账号后再继续浏览", resp.status);
    }
    throw new ApiError("Reddit 返回数据格式异常", resp.status);
  }
  if (json && typeof json === "object" && !Array.isArray(json)) {
    captureModhash(json);
    if (json.error === 403 || json.error === 401) {
      throw accessError(session, parseNum(json.error), text, fullPath);
    }
  }
  return json;
}

function encodeFormBody(fields: Record<string, string>): string {
  const parts: string[] = [];
  for (const k of Object.keys(fields)) {
    parts.push(`${encodeURIComponent(k)}=${encodeURIComponent(fields[k])}`);
  }
  return parts.join("&");
}

async function ensureModhash(session: SessionState): Promise<string> {
  if (session.mode === "oauth") return "";
  const cached = getCachedModhash();
  if (cached) return cached;
  const viewer = await fetchMe().catch(() => null);
  return viewer?.modhash || getCachedModhash();
}

export async function redditPostForm(path: string, fields: Record<string, string>): Promise<any> {
  const session = getSession();
  if (!session.signedIn) {
    throw new ApiError("请先登录 Reddit 账号后再进行该操作", 401);
  }
  const modhash = await ensureModhash(session);
  const bodyFields: Record<string, string> = { ...fields };
  if (modhash && !bodyFields.uh) {
    bodyFields.uh = modhash;
  }
  const base = apiBase(session.mode);
  const fullPath = path.startsWith("/") ? path : "/" + path;
  const resp = await fetch(base + fullPath, {
    method: "POST",
    headers: buildRequestHeaders(session, true, modhash),
    body: encodeFormBody(bodyFields),
  });
  const text = await resp.text();
  if (resp.status === 401 || resp.status === 403 || looksLikeBlockHtml(text)) {
    if (isNetworkBlock(text)) throw accessError(session, resp.status, text, fullPath);
    throw new ApiError(`Reddit 认证失败或无权操作，请先登录 Reddit 账号 (HTTP ${resp.status})`, resp.status);
  }
  if (resp.status === 429) {
    throw new ApiError("Reddit 操作过于频繁，请稍后重试 (HTTP 429)", 429);
  }
  if (!resp.ok) {
    throw new ApiError(`Reddit 操作失败 (HTTP ${resp.status})`, resp.status);
  }
  if (!trimStr(text)) return {};
  let json: any;
  try {
    json = JSON.parse(text);
  } catch {
    return {};
  }
  const errs = json?.json?.errors;
  if (Array.isArray(errs) && errs.length > 0) {
    const first = errs[0];
    const msg = Array.isArray(first) ? first.filter(Boolean).join(": ") : String(first);
    throw new ApiError(`Reddit 操作失败：${msg || "未知错误"}`, resp.status);
  }
  return json;
}

// ---------- 数据归一化：帖子 / 媒体 / 转发 / 外链 ----------

function extractHostname(rawUrl: string): string {
  const m = /^https?:\/\/([^/?#]+)/i.exec(rawUrl);
  return m && m[1] ? m[1].replace(/^www\./i, "") : "";
}

function isDirectImageUrl(rawUrl: string): boolean {
  if (!rawUrl) return false;
  if (/^https?:\/\/i\.redd\.it\//i.test(rawUrl)) return true;
  if (/^https?:\/\/i\.imgur\.com\/.+\.(?:jpg|jpeg|png|webp|gif)(?:[?#]|$)/i.test(rawUrl)) return true;
  return /\.(?:jpg|jpeg|png|webp|gif)(?:[?#]|$)/i.test(rawUrl);
}

function isRedditPostSelfUrl(rawUrl: string): boolean {
  if (!rawUrl) return false;
  return /^https?:\/\/(?:[\w-]+\.)?reddit\.com\/r\/[^/]+\/comments\//i.test(rawUrl);
}

function extractPreviewImage(d: any): { url: string; width: number; height: number } | null {
  const img0 = d?.preview?.images?.[0];
  if (img0?.source?.url) {
    const url = decodeUrl(img0.source.url);
    if (isUsableImageUrl(url)) {
      return {
        url,
        width: parseNum(img0.source.width),
        height: parseNum(img0.source.height),
      };
    }
  }
  const resolutions = img0?.resolutions;
  if (Array.isArray(resolutions) && resolutions.length > 0) {
    const best = resolutions[resolutions.length - 1];
    const url = decodeUrl(best?.url);
    if (isUsableImageUrl(url)) {
      return {
        url,
        width: parseNum(best.width),
        height: parseNum(best.height),
      };
    }
  }
  const thumb = decodeUrl(d?.thumbnail);
  if (isUsableImageUrl(thumb)) {
    return {
      url: thumb,
      width: parseNum(d?.thumbnail_width),
      height: parseNum(d?.thumbnail_height),
    };
  }
  return null;
}

function extractGalleryPhotos(d: any): NormalizedPhoto[] {
  const items = d?.gallery_data?.items;
  const metadata = d?.media_metadata;
  if (!Array.isArray(items) || !metadata || typeof metadata !== "object") {
    return [];
  }
  const photos: NormalizedPhoto[] = [];
  for (const item of items) {
    const mediaId = trimStr(item?.media_id);
    if (!mediaId) continue;
    const meta = metadata[mediaId];
    if (!meta || meta.status === "failed") continue;
    let url = decodeUrl(meta?.s?.u || meta?.s?.gif);
    let width = parseNum(meta?.s?.x);
    let height = parseNum(meta?.s?.y);
    if (!url && Array.isArray(meta?.p) && meta.p.length > 0) {
      const last = meta.p[meta.p.length - 1];
      url = decodeUrl(last?.u);
      width = parseNum(last?.x);
      height = parseNum(last?.y);
    }
    if (isUsableImageUrl(url)) {
      photos.push({ url, width, height });
    }
  }
  return photos;
}

function extractVideoInfo(d: any): {
  variants: NormalizedVideoVariant[];
  durationSec: number;
  isGif: boolean;
  width: number;
  height: number;
} | null {
  const rv =
    d?.secure_media?.reddit_video ||
    d?.media?.reddit_video ||
    d?.preview?.reddit_video_preview ||
    null;
  if (!rv || typeof rv !== "object") return null;

  const hlsUrl = decodeUrl(rv.hls_url);
  const fallbackUrl = decodeUrl(rv.fallback_url);
  if (!hlsUrl && !fallbackUrl) return null;

  const width = parseNum(rv.width);
  const height = parseNum(rv.height);
  const quality = height > 0 ? `${height}p` : "原画";
  const variants: NormalizedVideoVariant[] = [];

  if (hlsUrl) {
    variants.push({
      id: "hls",
      label: height > 0 ? `HLS ${height}p (含音频)` : "HLS (含音频)",
      url: hlsUrl,
      urlKind: "hls",
      quality,
      weight: 100,
    });
  }
  if (fallbackUrl) {
    variants.push({
      id: "mp4",
      label: height > 0 ? `MP4 ${height}p` : "MP4",
      url: fallbackUrl,
      urlKind: "mp4",
      quality,
      weight: 60,
    });
  }

  return {
    variants,
    durationSec: parseNum(rv.duration),
    isGif: Boolean(rv.is_gif),
    width,
    height,
  };
}

function normalizeQuotedCrosspost(parent: any): NormalizedQuotedPost | undefined {
  if (!parent || typeof parent !== "object") return undefined;
  const bareId = trimStr(parent.id);
  if (!bareId) return undefined;
  const sub = trimStr(parent.subreddit);
  const author = trimStr(parent.author) || "[deleted]";
  const title = decodeEntities(trimStr(parent.title));
  const vid = extractVideoInfo(parent);
  const gallery = parent.is_gallery ? extractGalleryPhotos(parent) : [];
  const preview = extractPreviewImage(parent);

  let posterUrl = "";
  let posterAspect = 1.0;
  if (gallery.length > 0) {
    posterUrl = gallery[0].url;
    if (gallery[0].width > 0 && gallery[0].height > 0) {
      posterAspect = gallery[0].width / gallery[0].height;
    }
  } else if (preview) {
    posterUrl = preview.url;
    if (preview.width > 0 && preview.height > 0) {
      posterAspect = preview.width / preview.height;
    }
  } else if (isDirectImageUrl(decodeUrl(parent.url_overridden_by_dest || parent.url))) {
    posterUrl = decodeUrl(parent.url_overridden_by_dest || parent.url);
  }
  if (vid && vid.width > 0 && vid.height > 0 && !preview) {
    posterAspect = vid.width / vid.height;
  }

  return {
    id: `t3_${bareId}`,
    authorId: author,
    authorName: sub ? `r/${sub}` : author,
    authorHandle: `u/${author}`,
    text: title,
    posterUrl,
    posterAspect,
    playable: Boolean(parent.is_video || vid),
    createdUtcSec: parseNum(parent.created_utc),
  };
}

export function normalizePost(thing: any): NormalizedPost | null {
  const d = thing?.data || thing;
  if (!d || typeof d !== "object") return null;
  const bareId = trimStr(d.id);
  if (!bareId) return null;

  const subreddit = trimStr(d.subreddit);
  const author = trimStr(d.author) || "[deleted]";
  const title = decodeEntities(trimStr(d.title));
  const inline = d.is_gallery ? { text: d.selftext, photos: [] } : takeInlineImages(d.selftext, d.media_metadata);
  const selftext = cleanRedditMarkdown(inline.text);
  const over18 = Boolean(d.over_18);
  const spoiler = Boolean(d.spoiler);
  const isOC = Boolean(d.is_original_content);

  const badges: NormalizedBadge[] = [];
  const flair = decodeEntities(trimStr(d.link_flair_text));
  if (flair) badges.push({ text: flair });
  if (over18) badges.push({ text: "NSFW", color: "#EF4444" });
  if (spoiler) badges.push({ text: "Spoiler", color: "#F59E0B" });
  if (isOC) badges.push({ text: "OC", color: "#10B981" });

  const srIconRaw = d.sr_detail?.community_icon || d.sr_detail?.icon_img || "";
  const avatarUrl = isUsableImageUrl(decodeUrl(srIconRaw)) ? decodeUrl(srIconRaw) : "";

  const crosspostParent =
    Array.isArray(d.crosspost_parent_list) && d.crosspost_parent_list.length > 0
      ? d.crosspost_parent_list[0]
      : null;
  const quoted = crosspostParent ? normalizeQuotedCrosspost(crosspostParent) : undefined;

  const destUrl = decodeUrl(d.url_overridden_by_dest || d.url);
  const preview = extractPreviewImage(d);

  // Media resolution priority:
  // 1) Gallery (is_gallery + gallery_data + media_metadata)
  // 2) Video (is_video / reddit_video / reddit_video_preview)
  // 3) Crosspost (non-video crosspost carries preview inside quoted)
  // 4) Single image (post_hint === "image" or i.redd.it / direct image)
  // 5) External link card
  let playable = false;
  let isGif = false;
  let durationSec = 0;
  let posterUrl = "";
  let posterAspect = 1.0;
  let photos: NormalizedPhoto[] = [];
  let videoVariants: NormalizedVideoVariant[] = [];
  let linkCard: NormalizedLinkCard | undefined;

  const galleryPhotos = d.is_gallery ? extractGalleryPhotos(d) : [];
  const ownVideo = extractVideoInfo(d);
  const parentVideo = !ownVideo && crosspostParent ? extractVideoInfo(crosspostParent) : null;
  const video = ownVideo || (d.is_video ? parentVideo : null);

  if (galleryPhotos.length > 0 && !quoted) {
    photos = galleryPhotos;
    posterUrl = photos[0].url;
    if (photos[0].width > 0 && photos[0].height > 0) {
      posterAspect = photos[0].width / photos[0].height;
    }
  } else if (video && video.variants.length > 0) {
    playable = true;
    isGif = video.isGif;
    durationSec = video.durationSec;
    videoVariants = video.variants;
    if (preview) {
      posterUrl = preview.url;
      if (preview.width > 0 && preview.height > 0) {
        posterAspect = preview.width / preview.height;
      }
    }
    if (video.width > 0 && video.height > 0) {
      posterAspect = video.width / video.height;
    }
  } else if (quoted) {
    // 非视频跨站转发：预览保留在 quoted 中，避免卡片外层重复显示相同图片/外链。
    if (parentVideo && parentVideo.variants.length > 0) {
      videoVariants = parentVideo.variants;
    }
  } else if (trimStr(d.post_hint) === "image" || isDirectImageUrl(destUrl)) {
    const imgUrl = isDirectImageUrl(destUrl) ? destUrl : preview?.url || "";
    if (imgUrl) {
      const w = preview?.width || 0;
      const h = preview?.height || 0;
      photos = [{ url: imgUrl, width: w, height: h }];
      posterUrl = imgUrl;
      if (w > 0 && h > 0) posterAspect = w / h;
    }
  } else if (inline.photos.length > 0) {
    photos = inline.photos;
    posterUrl = photos[0].url;
    if (photos[0].width > 0 && photos[0].height > 0) posterAspect = photos[0].width / photos[0].height;
  } else if (!d.is_self && destUrl && /^https?:\/\//i.test(destUrl) && !isRedditPostSelfUrl(destUrl)) {
    const domain = trimStr(d.domain) || extractHostname(destUrl);
    const imgUrl = preview?.url || "";
    const imgAspect =
      preview && preview.width > 0 && preview.height > 0 ? preview.width / preview.height : 1.0;
    linkCard = {
      kind: "link",
      url: destUrl,
      domain,
      title: title || domain,
      description: selftext ? selftext.slice(0, 140) : domain,
      imageUrl: imgUrl,
      imageAspect: imgUrl ? imgAspect : 0,
    };
  }

  const post: NormalizedPost = {
    bareId,
    id: `t3_${bareId}`,
    title,
    selftext,
    subreddit,
    author,
    avatarUrl,
    createdUtcSec: parseNum(d.created_utc),
    score: parseNum(d.score),
    liked: d.likes === true,
    numComments: parseNum(d.num_comments),
    numCrossposts: parseNum(d.num_crossposts),
    saved: Boolean(d.saved),
    pinned: Boolean(d.stickied),
    over18,
    spoiler,
    isOC,
    badges,
    playable,
    isGif,
    durationSec,
    posterUrl,
    posterAspect,
    photos,
    videoVariants,
    linkCard,
    quoted,
    permalink: trimStr(d.permalink),
  };
  cachePost(post);
  return post;
}

function normalizeUserCommentCard(thing: any): NormalizedUserCommentCard | null {
  const d = thing?.data || thing;
  if (!d || typeof d !== "object") return null;
  const bareId = trimStr(d.id);
  if (!bareId) return null;
  const linkId = trimStr(d.link_id);
  const inline = takeInlineImages(d.body, d.media_metadata);
  return {
    id: `t1_${bareId}`,
    workId: linkId || `t1_${bareId}`,
    linkTitle: decodeEntities(trimStr(d.link_title)),
    subreddit: trimStr(d.subreddit),
    author: trimStr(d.author) || "[deleted]",
    body: cleanRedditMarkdown(inline.text),
    photos: inline.photos,
    score: parseNum(d.score),
    liked: d.likes === true,
    saved: Boolean(d.saved),
    createdUtcSec: parseNum(d.created_utc),
    over18: Boolean(d.over_18),
  };
}

function parseListing(json: any): ListingResult {
  const children = json?.data?.children;
  const after = trimStr(json?.data?.after);
  const posts: NormalizedPost[] = [];
  const commentCards: NormalizedUserCommentCard[] = [];
  const showNsfw = getShowNsfw();

  if (Array.isArray(children)) {
    for (const child of children) {
      if (!child || typeof child !== "object") continue;
      if (child.kind === "t3") {
        const post = normalizePost(child);
        if (!post) continue;
        if (post.over18 && !showNsfw) continue;
        posts.push(post);
      } else if (child.kind === "t1") {
        const cc = normalizeUserCommentCard(child);
        if (!cc) continue;
        if (cc.over18 && !showNsfw) continue;
        commentCards.push(cc);
      }
    }
  }
  return { posts, commentCards, after };
}

// ---------- 评论树归一化 ----------

function commentBody(d: any): { text: string; images: string[] } {
  const { text, photos } = takeInlineImages(d.body, d.media_metadata);
  return { text: cleanRedditMarkdown(text), images: photos.map((p) => p.url) };
}

function flattenNestedReplies(
  repliesNode: any,
  parentAuthor: string,
  depth: number,
  outReplies: NormalizedReply[],
  moreIds: string[],
  moreCountRef: { total: number },
): void {
  if (!repliesNode || typeof repliesNode !== "object") return;
  const children = repliesNode?.data?.children;
  if (!Array.isArray(children)) return;

  for (const child of children) {
    if (!child || typeof child !== "object") continue;
    if (child.kind === "more") {
      const ids = Array.isArray(child.data?.children) ? child.data.children : [];
      for (const cid of ids) {
        const s = trimStr(cid);
        if (s) moreIds.push(s);
      }
      const cnt = parseNum(child.data?.count);
      moreCountRef.total += Math.max(cnt, ids.length);
      continue;
    }
    if (child.kind !== "t1") continue;
    const d = child.data;
    if (!d || typeof d !== "object") continue;
    const bareId = trimStr(d.id);
    if (!bareId) continue;
    const author = trimStr(d.author) || "[deleted]";
    outReplies.push({
      id: `t1_${bareId}`,
      author,
      isAuthor: Boolean(d.is_submitter),
      pinned: Boolean(d.stickied),
      ...commentBody(d),
      score: parseNum(d.score),
      liked: d.likes === true,
      createdUtcSec: parseNum(d.created_utc),
      replyTo: depth >= 2 && parentAuthor ? `u/${parentAuthor}` : undefined,
      authorFullname: trimStr(d.author_fullname),
    });
    if (d.replies && typeof d.replies === "object") {
      flattenNestedReplies(d.replies, author, depth + 1, outReplies, moreIds, moreCountRef);
    }
  }
}

export function parseCommentThingToThread(child: any): NormalizedCommentThread | null {
  if (!child || child.kind !== "t1") return null;
  const d = child.data;
  if (!d || typeof d !== "object") return null;
  const bareId = trimStr(d.id);
  if (!bareId) return null;
  const author = trimStr(d.author) || "[deleted]";
  const replies: NormalizedReply[] = [];
  const moreChildIds: string[] = [];
  const moreCountRef = { total: 0 };

  if (d.replies && typeof d.replies === "object") {
    flattenNestedReplies(d.replies, author, 1, replies, moreChildIds, moreCountRef);
  }
  return {
    id: `t1_${bareId}`,
    author,
    isAuthor: Boolean(d.is_submitter),
    pinned: Boolean(d.stickied),
    ...commentBody(d),
    score: parseNum(d.score),
    liked: d.likes === true,
    createdUtcSec: parseNum(d.created_utc),
    replies,
    moreChildIds,
    moreCount: moreCountRef.total,
    authorFullname: trimStr(d.author_fullname),
  };
}

// ---------- 高层 API 调用 ----------

export async function fetchMe(): Promise<RedditViewer | null> {
  const session = getSession();
  if (!session.signedIn) return null;

  let json: any = null;
  try {
    json = await redditGetJson("/api/me.json");
  } catch (err) {
    if (session.mode === "oauth") {
      json = await redditGetJson("/api/v1/me");
    } else {
      throw err;
    }
  }
  let d = json?.data && typeof json.data === "object" ? json.data : json;
  if ((!d || !trimStr(d.name)) && session.mode === "oauth") {
    try {
      const v1 = await redditGetJson("/api/v1/me");
      if (v1 && typeof v1 === "object" && trimStr(v1.name)) d = v1;
    } catch { /* keep original */ }
  }
  const name = trimStr(d?.name);
  if (!name) return null;

  const modhash = trimStr(d?.modhash || json?.data?.modhash);
  if (modhash) {
    memModhash = modhash;
    kvSet(KV_MODHASH, modhash);
  }

  const avatar = decodeUrl(d.snoovatar_img || d.icon_img);
  const viewer: RedditViewer = {
    id: trimStr(d.id) || name,
    name,
    avatar: isUsableImageUrl(avatar) ? avatar : "",
    totalKarma: parseNum(d.total_karma) || (parseNum(d.link_karma) + parseNum(d.comment_karma)),
    linkKarma: parseNum(d.link_karma),
    commentKarma: parseNum(d.comment_karma),
    modhash,
  };
  kvSet(KV_VIEWER, JSON.stringify(viewer));
  return viewer;
}

export async function getViewerUsername(): Promise<string> {
  const raw = kvGet(KV_VIEWER);
  if (raw) {
    try {
      const parsed = JSON.parse(raw);
      if (trimStr(parsed?.name)) return trimStr(parsed.name);
    } catch { /* ignore */ }
  }
  const v = await fetchMe();
  return v?.name || "";
}

export async function fetchListing(path: string, params: Record<string, string> = {}): Promise<ListingResult> {
  const queryParts: string[] = [];
  const merged: Record<string, string> = {
    limit: "25",
    sr_detail: "1",
    ...params,
  };
  for (const k of Object.keys(merged)) {
    const val = trimStr(merged[k]);
    if (val !== "") {
      queryParts.push(`${encodeURIComponent(k)}=${encodeURIComponent(val)}`);
    }
  }
  const qs = queryParts.length ? `?${queryParts.join("&")}` : "";
  const json = await redditGetJson(path + qs);
  return parseListing(json);
}

const REDDIT_SORTS: Record<string, string> = { best: "confidence", top: "top", new: "new" };

// 打开帖子时 detail 与 comments 同时要这同一份数据：后到的等先到的取完，直接用缓存。
export async function loadPostAndComments(barePostId: string, sortKey = "best"): Promise<PostCommentsResult> {
  const cached = getCachedComments(barePostId, sortKey);
  if (cached) return cached;
  if (host.cacheGet) {
    host.cacheGet(`rd_cm:${barePostId}:${sortKey}`, true);
    const loaded = getCachedComments(barePostId, sortKey);
    if (loaded) return loaded;
  }
  const res = await fetchPostAndComments(barePostId, REDDIT_SORTS[sortKey]);
  cacheComments(barePostId, sortKey, res);
  return res;
}

const AVATARS_KEY = "rd_avatars";
const AVATARS_KEPT = 500;

export interface CommentPerson {
  author_id?: string;
  author_fullname?: string;
  avatar?: string;
}

// 评论里只有作者 ID，头像要另外批量查。已查过的直接填上，返回还没查过的人。
export function fillKnownAvatars<T extends CommentPerson>(people: T[]): T[] {
  const known = readAvatars();
  const missing: Record<string, T> = {};
  for (const p of people) {
    const id = p.author_fullname || "";
    if (!id.startsWith("t2_")) continue;
    if (known[id] === undefined) missing[id] = p;
    else p.avatar = known[id] || undefined;
  }
  return Object.values(missing);
}

function readAvatars(): Record<string, string> {
  try {
    return JSON.parse(cacheRead(AVATARS_KEY) || "{}");
  } catch {
    return {};
  }
}

// 查得慢或失败就先不显示，下次再查。
export async function fetchAvatars(ids: string[], timeoutMs: number): Promise<void> {
  const ac = new AbortController();
  const timer = setTimeout(() => ac.abort(), timeoutMs);
  try {
    const users = await redditGetJson(`/api/user_data_by_account_ids.json?ids=${ids.join(",")}`, ac.signal);
    let known = readAvatars();
    if (Object.keys(known).length > AVATARS_KEPT) known = {};
    for (const id of ids) {
      const url = decodeUrl(users?.[id]?.profile_img);
      known[id] = isUsableImageUrl(url) ? url : "";
    }
    cacheWrite(AVATARS_KEY, JSON.stringify(known));
  } catch { /* 头像不值得让评论报错 */ } finally {
    clearTimeout(timer);
  }
}

// limit 数的是连同楼中楼在内的评论。取 100 条要慢半秒左右，其余的滚动时再取。
async function fetchPostAndComments(barePostId: string, redditSort: string): Promise<PostCommentsResult> {
  const qs = `?sort=${encodeURIComponent(redditSort)}&limit=30&depth=8&sr_detail=1`;
  const cachedSub = normalizeSubredditName(getCachedPost(barePostId)?.subreddit || "");
  const path =
    cachedSub && isValidSubredditName(cachedSub)
      ? `/r/${encodeURIComponent(cachedSub)}/comments/${encodeURIComponent(barePostId)}.json${qs}`
      : `/comments/${encodeURIComponent(barePostId)}.json${qs}`;
  const json = await redditGetJson(path);

  let post: NormalizedPost | null = null;
  const threads: NormalizedCommentThread[] = [];
  const moreTopIds: string[] = [];

  if (Array.isArray(json)) {
    const postChild = json[0]?.data?.children?.[0];
    if (postChild) {
      post = normalizePost(postChild);
    }
    const commentChildren = json[1]?.data?.children;
    if (Array.isArray(commentChildren)) {
      for (const ch of commentChildren) {
        if (!ch || typeof ch !== "object") continue;
        if (ch.kind === "more") {
          const ids = Array.isArray(ch.data?.children) ? ch.data.children : [];
          for (const id of ids) {
            const s = trimStr(id);
            if (s) moreTopIds.push(s);
          }
          continue;
        }
        const th = parseCommentThingToThread(ch);
        if (th) threads.push(th);
      }
    }
  }
  return { post, threads, moreTopIds };
}

export async function fetchMoreChildren(
  barePostId: string,
  childIds: string[],
  redditSort = "confidence",
  rootFullname = "",
  rootAuthor = "",
): Promise<{
  threads: NormalizedCommentThread[];
  replies: NormalizedReply[];
  extraMoreIds: string[];
}> {
  const batch = childIds.filter(Boolean).slice(0, 50);
  if (batch.length === 0) {
    return { threads: [], replies: [], extraMoreIds: [] };
  }
  const qs =
    `?api_type=json&link_id=${encodeURIComponent("t3_" + barePostId)}` +
    `&children=${encodeURIComponent(batch.join(","))}` +
    `&sort=${encodeURIComponent(redditSort)}`;
  const json = await redditGetJson(`/api/morechildren.json${qs}`);
  const things = json?.json?.data?.things;
  const threads: NormalizedCommentThread[] = [];
  const replies: NormalizedReply[] = [];
  const extraMoreIds: string[] = [];

  if (!Array.isArray(things)) {
    return { threads, replies, extraMoreIds };
  }

  const authorByFullname: Record<string, string> = {};
  if (rootFullname && rootAuthor) {
    authorByFullname[rootFullname] = rootAuthor;
  }
  for (const th of things) {
    if (th?.kind === "t1" && th.data?.id) {
      authorByFullname[`t1_${th.data.id}`] = trimStr(th.data.author) || "[deleted]";
    }
  }

  for (const th of things) {
    if (!th || typeof th !== "object") continue;
    if (th.kind === "more") {
      const ids = Array.isArray(th.data?.children) ? th.data.children : [];
      for (const cid of ids) {
        const s = trimStr(cid);
        if (s) extraMoreIds.push(s);
      }
      continue;
    }
    if (th.kind !== "t1" || !th.data?.id) continue;
    const d = th.data;
    const fullname = `t1_${d.id}`;
    const author = trimStr(d.author) || "[deleted]";
    const parentId = trimStr(d.parent_id);

    if (rootFullname) {
      const parentAuthor = parentId && parentId !== rootFullname ? authorByFullname[parentId] || "" : "";
      replies.push({
        id: fullname,
        author,
        isAuthor: Boolean(d.is_submitter),
        pinned: Boolean(d.stickied),
        ...commentBody(d),
        score: parseNum(d.score),
        liked: d.likes === true,
        createdUtcSec: parseNum(d.created_utc),
        replyTo: parentAuthor ? `u/${parentAuthor}` : undefined,
        authorFullname: trimStr(d.author_fullname),
      });
    } else {
      const parsed = parseCommentThingToThread(th);
      if (parsed) threads.push(parsed);
    }
  }
  return { threads, replies, extraMoreIds };
}

export async function fetchSubredditSuggest(prefix: string): Promise<SubredditSuggestion[]> {
  const clean = normalizeSubredditName(prefix);
  if (!clean) return [];
  const showNsfw = getShowNsfw();
  const qs =
    `?query=${encodeURIComponent(clean)}` +
    `&include_over_18=${showNsfw ? "true" : "false"}` +
    `&include_profiles=false&limit=8`;
  const json = await redditGetJson(`/api/subreddit_autocomplete_v2.json${qs}`);
  const children = json?.data?.children;
  if (!Array.isArray(children)) return [];

  const out: SubredditSuggestion[] = [];
  for (const child of children) {
    if (child?.kind !== "t5") continue;
    const d = child.data;
    const name = trimStr(d?.display_name);
    if (!name) continue;
    const over18 = Boolean(d?.over18);
    if (over18 && !showNsfw) continue;
    out.push({
      name,
      title: decodeEntities(trimStr(d?.title)),
      subscribers: parseNum(d?.subscribers),
      over18,
    });
  }
  return out;
}

export async function fetchUserAbout(username: string): Promise<NormalizedProfile> {
  const clean = trimStr(username).replace(/^\/?u\//i, "").replace(/^@/, "");
  if (!clean) throw new ApiError("用户名不能为空");
  const json = await redditGetJson(`/user/${encodeURIComponent(clean)}/about.json`);
  const d = json?.data || json;
  if (!d || typeof d !== "object" || !trimStr(d.name)) {
    throw new ApiError(`未找到 Reddit 用户 u/${clean}`);
  }
  const name = trimStr(d.name);
  const avatar = decodeUrl(d.snoovatar_img || d.icon_img);
  const banner = decodeUrl(d.subreddit?.banner_img);
  const desc = cleanRedditMarkdown(d.subreddit?.public_description || "");
  const linkKarma = parseNum(d.link_karma);
  const commentKarma = parseNum(d.comment_karma);
  const totalKarma = parseNum(d.total_karma) || (linkKarma + commentKarma);

  return {
    id: name,
    name: decodeEntities(trimStr(d.subreddit?.title)) || name,
    redId: `u/${name}`,
    avatar: isUsableImageUrl(avatar) ? avatar : "",
    banner: isUsableImageUrl(banner) ? banner : "",
    desc,
    fans: totalKarma,
    liked: commentKarma,
    posts: linkKarma,
    following: Boolean(d.subreddit?.user_is_subscriber),
  };
}

export async function fetchSubredditAbout(subRaw: string): Promise<NormalizedProfile> {
  const sub = normalizeSubredditName(subRaw);
  if (!sub) throw new ApiError("社区名不能为空");
  const json = await redditGetJson(`/r/${encodeURIComponent(sub)}/about.json`);
  const d = json?.data || json;
  if (!d || typeof d !== "object" || !trimStr(d.display_name)) {
    throw new ApiError(`未找到社区 r/${sub}`);
  }
  const display = trimStr(d.display_name);
  const avatar = decodeUrl(d.community_icon || d.icon_img);
  const banner = decodeUrl(d.banner_background_image || d.banner_img);
  return {
    id: `sub:${display}`,
    name: `r/${display}`,
    redId: `r/${display}`,
    avatar: isUsableImageUrl(avatar) ? avatar : "",
    banner: isUsableImageUrl(banner) ? banner : "",
    desc: cleanRedditMarkdown(d.public_description || d.description || ""),
    fans: parseNum(d.subscribers),
    liked: parseNum(d.accounts_active || d.active_user_count),
    posts: 0,
    following: Boolean(d.user_is_subscriber),
  };
}

// ---------- 写操作（投票、收藏、订阅、发评） ----------

export async function mutateVote(thingId: string, on: boolean): Promise<void> {
  const fullname = /^t[13]_/.test(thingId) ? thingId : ensurePostFullname(thingId);
  await redditPostForm("/api/vote", {
    id: fullname,
    dir: on ? "1" : "0",
  });
}

export async function mutateSave(thingId: string, on: boolean): Promise<void> {
  const fullname = /^t[13]_/.test(thingId) ? thingId : ensurePostFullname(thingId);
  await redditPostForm(on ? "/api/save" : "/api/unsave", {
    id: fullname,
  });
}

export async function mutateSubscribe(srName: string, on: boolean): Promise<void> {
  const clean = trimStr(srName);
  if (!clean) throw new ApiError("缺少订阅目标社区或用户");
  await redditPostForm("/api/subscribe", {
    action: on ? "sub" : "unsub",
    sr_name: clean,
  });
}

export async function mutateComment(
  thingId: string,
  text: string,
): Promise<NormalizedCommentThread | null> {
  const json = await redditPostForm("/api/comment", {
    api_type: "json",
    thing_id: thingId,
    text,
  });
  const thing = json?.json?.data?.things?.[0];
  if (thing) {
    return parseCommentThingToThread(thing);
  }
  return null;
}
