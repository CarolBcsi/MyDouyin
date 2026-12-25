// api.ts — Zhihu HTTP/API transport, cookie/auth/QR management, and endpoint
// wrappers for moejs (erasable TS only).

import {
  buildZse96Headers,
  encryptZhihuBody,
  parseZhihuJSON,
  ZSE93_VERSION,
} from "./sign";

declare const host: {
  config(): { baseUrl: string; proxyUrl: string; direct: boolean };
  md5Hex(message: string): string;
  randomHex(numBytes: number): string;
  nowMillis(): number;
  kvGet(key: string): string | undefined;
  kvSet(key: string, value: string | null | undefined): void;
  cacheGet?(key: string, reserve?: boolean): string;
  cacheSet?(key: string, value: string): void;
  getCookieHeader(rawUrl: string): string;
  importCookie(rawCookie: string, targetUrl?: string): void;
  clearCookies(): void;
};

export const UA =
  "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36";
export const ZHIHU_REFERER = "https://www.zhihu.com/";
export const AUTH_REQUIRED_MSG =
  "知乎接口要求登录后访问，请点击右上角扫码登录或导入浏览器 Cookie";
export const QR_WAF_MSG =
  "知乎风控拦截了扫码登录（40352），请切换到「导入 Cookie」标签粘贴浏览器登录 Cookie 完成登录";

const KV_QR_STARTED_AT = "zh_qr_started_at";
const KV_ME_CACHE = "zh_me_cache";
const QR_SESSION_GUARD_MS = 3 * 60 * 1000;

export class ZhihuApiError extends Error {
  status: number;
  code: number;
  needLogin: boolean;

  constructor(status: number, code: number, message: string, needLogin: boolean) {
    super(message);
    this.status = status;
    this.code = code;
    this.needLogin = needLogin;
  }
}

// ---------- Origin Routing & BaseURL Override ----------

export function configuredBaseUrl(): string {
  const raw = (host.config().baseUrl || "https://www.zhihu.com").trim();
  return raw.replace(/\/+$/, "") || "https://www.zhihu.com";
}

export function isTestOverride(): boolean {
  return configuredBaseUrl().toLowerCase() !== "https://www.zhihu.com";
}

export function wwwOrigin(): string {
  return configuredBaseUrl();
}

export function apiOrigin(): string {
  return isTestOverride() ? configuredBaseUrl() : "https://api.zhihu.com";
}

export function billboardOrigin(): string {
  return isTestOverride() ? configuredBaseUrl() : "https://billboard-er.zhihu.com";
}

export function zhuanlanOrigin(): string {
  return isTestOverride() ? configuredBaseUrl() : "https://zhuanlan.zhihu.com";
}

export function lensOrigin(): string {
  return isTestOverride() ? configuredBaseUrl() : "https://lens.zhihu.com";
}

export function rewriteApiUrl(rawUrl: string): string {
  const trimmed = (rawUrl || "").trim();
  if (!trimmed) return "";
  if (trimmed.startsWith("/")) return wwwOrigin() + trimmed;
  try {
    const u = new URL(trimmed);
    if (isTestOverride()) {
      return wwwOrigin() + u.pathname + u.search;
    }
    if (u.protocol === "http:" && u.hostname.endsWith("zhihu.com")) {
      u.protocol = "https:";
      return u.toString();
    }
    return u.toString();
  } catch {
    return trimmed;
  }
}

// ---------- Cache & KV Helpers ----------

export function cacheGet(key: string): string {
  if (typeof host.cacheGet === "function") {
    try {
      const hit = host.cacheGet(key, false);
      if (hit) return hit;
    } catch {
      // fall through to kvGet
    }
  }
  return host.kvGet(key) || "";
}

export function cacheSet(key: string, value: string, persistKv = false): void {
  if (typeof host.cacheSet === "function") {
    try {
      host.cacheSet(key, value);
    } catch {
      // ignore cache errors
    }
  }
  if (persistKv) {
    try {
      host.kvSet(key, value);
    } catch {
      // ignore kv errors
    }
  }
}

// ---------- Cookie Helpers ----------

function parseCookieValue(header: string, name: string): string {
  if (!header) return "";
  const target = name.toLowerCase();
  const parts = header.split(";");
  for (let i = 0; i < parts.length; i++) {
    const part = parts[i].trim();
    const eq = part.indexOf("=");
    if (eq <= 0) continue;
    const k = part.slice(0, eq).trim().toLowerCase();
    if (k === target) {
      let v = part.slice(eq + 1).trim();
      if (v.length >= 2 && v.startsWith('"') && v.endsWith('"')) {
        v = v.slice(1, -1);
      }
      return v;
    }
  }
  return "";
}

export function cookieHeaderFor(targetUrl?: string): string {
  const u = targetUrl || wwwOrigin() + "/";
  const hdr = host.getCookieHeader(u) || "";
  if (hdr) return hdr;
  if (isTestOverride()) {
    return host.getCookieHeader("https://www.zhihu.com/") || "";
  }
  return "";
}

export function getCookieValue(name: string): string {
  return parseCookieValue(cookieHeaderFor(), name);
}

export function hasZc0(): boolean {
  return Boolean(getCookieValue("z_c0"));
}

export function getDc0(): string {
  return getCookieValue("d_c0");
}

export function getXsrf(): string {
  return getCookieValue("_xsrf");
}

export function extractCookieHeader(raw: string): string {
  const text = (raw || "").trim();
  if (!text) {
    throw new Error("请先粘贴 Cookie 或 Copy as cURL 命令");
  }
  if (/^\s*curl\b/i.test(text)) {
    const singleQuotedPatterns = [
      /(?:-H|--header)\s+\$'cookie:\s*([^']+)'/i,
      /(?:-H|--header)\s+'cookie:\s*([^']+)'/i,
      /(?:-b|--cookie)\s+\$'([^']+)'/i,
      /(?:-b|--cookie)\s+'([^']+)'/i,
    ];
    for (const re of singleQuotedPatterns) {
      const m = re.exec(text);
      if (m && m[1] && m[1].trim()) {
        return m[1].trim();
      }
    }
    const doubleQuotedPatterns = [
      /(?:-H|--header)\s+"cookie:\s*((?:\\.|[^"])+)"/i,
      /(?:-b|--cookie)\s+"((?:\\.|[^"])+)"/i,
    ];
    for (const re of doubleQuotedPatterns) {
      const m = re.exec(text);
      if (m && m[1] && m[1].trim()) {
        return m[1].replace(/\\"/g, '"').trim();
      }
    }
    throw new Error("这段 cURL 里没有 Cookie，请复制一个已登录状态下的请求");
  }
  if (/^cookie\s*:/i.test(text)) {
    return text.replace(/^cookie\s*:/i, "").trim();
  }
  return text.replace(/\r?\n/g, "; ").trim();
}

export function importCookieRaw(raw: string): void {
  const cookieStr = extractCookieHeader(raw);
  // Mandatory second arg "https://zhihu.com" so cookies apply across
  // www.zhihu.com, api.zhihu.com, zhuanlan.zhihu.com, and lens.zhihu.com.
  host.importCookie(cookieStr, "https://zhihu.com");
  if (isTestOverride()) {
    host.importCookie(cookieStr, wwwOrigin());
  }
  host.kvSet(KV_ME_CACHE, null);
  host.kvSet(KV_QR_STARTED_AT, null);
}

export function clearSession(): void {
  host.clearCookies();
  host.kvSet(KV_ME_CACHE, null);
  host.kvSet(KV_QR_STARTED_AT, null);
}

export async function bootstrapUdid(): Promise<string> {
  const resp = await fetch(wwwOrigin() + "/udid", {
    method: "POST",
    headers: {
      "User-Agent": UA,
      Referer: ZHIHU_REFERER,
      Origin: "https://www.zhihu.com",
    },
  });
  const text = (await resp.text()).trim();
  return text;
}

async function ensureDc0IfSignedIn(): Promise<string> {
  let dc0 = getDc0();
  if (!dc0 && hasZc0()) {
    try {
      await bootstrapUdid();
      dc0 = getDc0();
    } catch {
      // best effort
    }
  }
  return dc0;
}

// ---------- Core HTTP JSON Transport ----------

export interface RequestOptions {
  method?: string;
  sign?: boolean;
  encryptBody?: boolean;
  body?: unknown;
  headers?: Record<string, string>;
  origin?: string;
}

export async function zhihuRequest<T = any>(
  pathOrUrl: string,
  opts: RequestOptions = {},
): Promise<T> {
  const method = (opts.method || "GET").toUpperCase();
  const fullUrl = /^https?:\/\//i.test(pathOrUrl)
    ? rewriteApiUrl(pathOrUrl)
    : (opts.origin || wwwOrigin()) + (pathOrUrl.startsWith("/") ? pathOrUrl : "/" + pathOrUrl);

  const u = new URL(fullUrl);
  const pathAndQuery = u.pathname + u.search;

  const headers: Record<string, string> = {
    "User-Agent": UA,
    Accept: "application/json, text/plain, */*",
    Referer: ZHIHU_REFERER,
  };
  if (opts.headers) {
    for (const k of Object.keys(opts.headers)) {
      headers[k] = opts.headers[k];
    }
  }

  let bodyStr: string | undefined;
  if (opts.body !== undefined) {
    if (opts.encryptBody) {
      const enc = encryptZhihuBody(opts.body);
      bodyStr = enc.body;
      headers["x-zse-93"] = enc.headers["x-zse-93"];
      headers["x-frontend-encrypt"] = enc.headers["x-frontend-encrypt"];
      if (!headers["Content-Type"]) {
        headers["Content-Type"] = "text/plain;charset=UTF-8";
      }
    } else if (typeof opts.body === "string") {
      bodyStr = opts.body;
      if (!headers["Content-Type"]) {
        headers["Content-Type"] = "application/json;charset=UTF-8";
      }
    } else {
      bodyStr = JSON.stringify(opts.body);
      if (!headers["Content-Type"]) {
        headers["Content-Type"] = "application/json;charset=UTF-8";
      }
    }
  }

  if (method !== "GET" && method !== "HEAD") {
    headers["Origin"] = "https://www.zhihu.com";
    headers["x-requested-with"] = "fetch";
    const xsrf = getXsrf();
    if (xsrf && !headers["x-xsrftoken"]) {
      headers["x-xsrftoken"] = xsrf;
    }
  }

  if (opts.sign) {
    const dc0 = await ensureDc0IfSignedIn();
    const sigHeaders = buildZse96Headers(pathAndQuery, dc0, bodyStr);
    headers["x-zse-93"] = sigHeaders["x-zse-93"];
    headers["x-zse-96"] = sigHeaders["x-zse-96"];
  }

  const init: RequestInit = { method, headers };
  if (bodyStr !== undefined && method !== "GET" && method !== "HEAD") {
    init.body = bodyStr;
  }

  const resp = await fetch(fullUrl, init);
  const raw = await resp.text();
  let parsed: any = null;
  if (raw && raw.trim()) {
    try {
      parsed = parseZhihuJSON(raw);
    } catch {
      if (resp.ok) return raw as unknown as T;
    }
  }

  if (!resp.ok) {
    const errObj = parsed && typeof parsed === "object" ? parsed.error : null;
    const code = Number(errObj?.code || 0);
    const needLogin =
      resp.status === 401 ||
      code === 40352 ||
      code === 100 ||
      errObj?.need_login === true;
    const msg = needLogin
      ? AUTH_REQUIRED_MSG
      : String(errObj?.message || "知乎请求失败 (HTTP " + resp.status + ")");
    throw new ZhihuApiError(resp.status, code, msg, needLogin);
  }

  return (parsed ?? {}) as T;
}

// ---------- Auth & QR Login ----------

export interface ZhihuMe {
  id: string;
  url_token: string;
  name: string;
  avatar_url?: string;
}

export async function fetchMe(force = false): Promise<ZhihuMe | null> {
  if (!hasZc0()) return null;
  if (!force) {
    const cached = host.kvGet(KV_ME_CACHE);
    if (cached) {
      try {
        const obj = JSON.parse(cached);
        if (obj && obj.at && host.nowMillis() - obj.at < 5 * 60 * 1000 && obj.me) {
          return obj.me as ZhihuMe;
        }
      } catch {
        // ignore bad cache
      }
    }
  }
  try {
    const data = await zhihuRequest<any>("/api/v4/me");
    const id = String(data?.id || "");
    const urlToken = String(data?.url_token || "");
    const name = String(data?.name || "");
    if (!id && !urlToken) return null;
    const me: ZhihuMe = {
      id,
      url_token: urlToken,
      name: name || urlToken || id,
      avatar_url: String(data?.avatar_url || ""),
    };
    host.kvSet(KV_ME_CACHE, JSON.stringify({ at: host.nowMillis(), me }));
    return me;
  } catch (e) {
    if (e instanceof ZhihuApiError && e.needLogin) {
      host.kvSet(KV_ME_CACHE, null);
      return null;
    }
    throw e;
  }
}

export async function apiAuthStatus(): Promise<{
  signed_in: boolean;
  is_guest?: boolean;
  user_id?: string;
  nickname?: string;
}> {
  if (!hasZc0()) {
    return { signed_in: false, is_guest: true };
  }
  const me = await fetchMe();
  if (!me) {
    return { signed_in: false, is_guest: true };
  }
  return {
    signed_in: true,
    user_id: me.url_token || me.id,
    nickname: me.name,
  };
}

export async function apiQrStart(): Promise<{
  session_id: string;
  qr_url: string;
  expires_in_sec: number;
  poll_interval_sec: number;
  hint: string;
}> {
  host.kvSet(KV_QR_STARTED_AT, String(host.nowMillis()));
  const udid = await bootstrapUdid();
  const xsrf = getXsrf();
  const dc0 = getDc0();
  const bodyStr = "{}";
  const path = "/api/v3/account/api/login/qrcode";
  const headers: Record<string, string> = {
    "Content-Type": "application/json",
    "x-zse-93": ZSE93_VERSION,
  };
  if (udid) headers["x-udid"] = udid;
  if (xsrf) headers["x-xsrftoken"] = xsrf;
  if (dc0) {
    const sig = buildZse96Headers(path, dc0, bodyStr);
    headers["x-zse-93"] = sig["x-zse-93"];
    headers["x-zse-96"] = sig["x-zse-96"];
  }
  const data = await zhihuRequest<any>(path, {
    method: "POST",
    body: bodyStr,
    headers,
  });
  const token = String(data?.token || "").trim();
  const link = String(data?.link || "").trim();
  if (!token || !link) {
    throw new Error("知乎未返回有效登录二维码，请稍后重试或改用「导入 Cookie」");
  }
  const nowSec = Math.floor(host.nowMillis() / 1000);
  const expAt = Number(data?.expires_at || 0);
  const expiresIn = expAt > nowSec ? Math.max(30, expAt - nowSec) : 180;
  return {
    session_id: token,
    qr_url: link,
    expires_in_sec: expiresIn,
    poll_interval_sec: 2,
    hint: "打开知乎 App 扫一扫确认登录；若触发风控可切换「导入 Cookie」",
  };
}

export async function apiQrPoll(sessionId: string): Promise<{
  status: string;
  message?: string;
  account?: string;
}> {
  const token = (sessionId || "").trim();
  if (!token) {
    return { status: "failed", message: "缺少二维码会话 ID" };
  }
  const path = "/api/v3/account/api/login/qrcode/" + encodeURIComponent(token) + "/scan_info";
  try {
    const data = await zhihuRequest<any>(path, { method: "GET", sign: true });
    if (data?.new_token) {
      return { status: "expired", message: "二维码已过期，请刷新" };
    }
    if (data?.access_token || data?.user_id || hasZc0()) {
      host.kvSet(KV_QR_STARTED_AT, null);
      host.kvSet(KV_ME_CACHE, null);
      const me = await fetchMe(true).catch(() => null);
      return {
        status: "confirmed",
        account: me ? me.name : String(data?.name || ""),
        message: "登录成功",
      };
    }
    const st = Number(data?.status ?? 0);
    if (st === 1) {
      return { status: "scanned", message: "已扫码，请在手机知乎 App 上确认登录" };
    }
    if (st === 2 || st === -1) {
      return { status: "expired", message: "二维码已过期，请刷新" };
    }
    return { status: "waiting", message: "等待知乎 App 扫码…" };
  } catch (e) {
    if (e instanceof ZhihuApiError && (e.code === 40352 || e.status === 403)) {
      return { status: "failed", message: QR_WAF_MSG };
    }
    return { status: "failed", message: e instanceof Error ? e.message : String(e) };
  }
}

// ---------- Guest Hot List & Feeds ----------

export async function fetchGuestHotList(limit = 50): Promise<any[]> {
  const url =
    billboardOrigin() +
    "/api/v3/feed/topstory/hot-list-web?limit=" +
    Math.max(10, Math.min(50, limit)) +
    "&desktop=true";
  const doFetch = async (): Promise<Response> =>
    fetch(url, {
      method: "GET",
      headers: {
        "User-Agent": UA,
        Accept: "application/json, text/plain, */*",
        Referer: ZHIHU_REFERER,
      },
    });

  let resp = await doFetch();
  // If unauthenticated and stale guest d_c0 cookies caused a 403 on billboard-er
  // (and no QR login is active in the last 3 minutes), clear cookies and retry once.
  if (resp.status === 403 && !hasZc0()) {
    const qrTs = Number(host.kvGet(KV_QR_STARTED_AT) || "0");
    const qrActive = qrTs > 0 && host.nowMillis() - qrTs < QR_SESSION_GUARD_MS;
    if (!qrActive) {
      host.clearCookies();
      resp = await doFetch();
    }
  }

  const raw = await resp.text();
  if (!resp.ok) {
    throw new ZhihuApiError(resp.status, 0, "获取知乎热榜失败 (HTTP " + resp.status + ")", false);
  }
  const parsed = parseZhihuJSON<any>(raw);
  return Array.isArray(parsed?.data) ? parsed.data : [];
}

export async function fetchAuthHotList(limit = 50): Promise<any[]> {
  const data = await zhihuRequest<any>(
    "/api/v3/feed/topstory/hot-lists/total?limit=" + Math.max(10, Math.min(50, limit)) + "&desktop=true",
  );
  return Array.isArray(data?.data) ? data.data : [];
}

export async function fetchHotSearch(): Promise<Array<{ query: string; hot_show?: string }>> {
  const data = await zhihuRequest<any>("/api/v4/search/hot_search");
  const list = Array.isArray(data?.hot_search_queries) ? data.hot_search_queries : [];
  const out: Array<{ query: string; hot_show?: string }> = [];
  for (const item of list) {
    const q = String(item?.real_query || item?.query || "").trim();
    if (q) out.push({ query: q, hot_show: String(item?.hot_show || "").trim() || undefined });
  }
  return out;
}

export async function fetchRecommendFeed(nextUrl = "", limit = 10): Promise<{
  data: any[];
  next: string;
  isEnd: boolean;
}> {
  const target = nextUrl
    ? rewriteApiUrl(nextUrl)
    : "/api/v3/feed/topstory/recommend?limit=" + limit + "&desktop=true";
  const res = await zhihuRequest<any>(target);
  return {
    data: Array.isArray(res?.data) ? res.data : [],
    next: String(res?.paging?.next || ""),
    isEnd: res?.paging?.is_end === true,
  };
}

export async function fetchFollowFeed(nextUrl = "", limit = 10): Promise<{
  data: any[];
  next: string;
  isEnd: boolean;
}> {
  const target = nextUrl
    ? rewriteApiUrl(nextUrl)
    : "/api/v3/moments?limit=" + limit + "&desktop=true";
  const res = await zhihuRequest<any>(target);
  return {
    data: Array.isArray(res?.data) ? res.data : [],
    next: String(res?.paging?.next || ""),
    isEnd: res?.paging?.is_end === true,
  };
}

// fetchMemberActivities reads a member's timeline (动态). Zhihu has no list of
// what someone voted up; their votes stand here among everything else they did.
export async function fetchMemberActivities(urlToken: string, nextUrl = "", limit = 10): Promise<{
  data: any[];
  next: string;
  isEnd: boolean;
}> {
  const res = await zhihuRequest<any>(
    nextUrl ||
      "/api/v3/moments/" + encodeURIComponent(urlToken) + "/activities?limit=" + limit + "&desktop=true",
    { sign: true },
  );
  return {
    data: Array.isArray(res?.data) ? res.data : [],
    next: String(res?.paging?.next || ""),
    isEnd: res?.paging?.is_end === true,
  };
}

export async function fetchColumnsFeed(offset = 0, limit = 10): Promise<{
  data: any[];
  isEnd: boolean;
}> {
  try {
    const res = await zhihuRequest<any>(
      "/api/v4/column/recommend/web?limit=" + limit + "&offset=" + offset,
    );
    const items = Array.isArray(res?.data) ? res.data : [];
    if (items.length > 0 || offset > 0) {
      return { data: items, isEnd: res?.paging?.is_end === true };
    }
  } catch (e) {
    if (e instanceof ZhihuApiError && e.needLogin) throw e;
  }
  const fallback = await zhihuRequest<any>("/api/v4/column/hot-ranking");
  const items = Array.isArray(fallback?.data) ? fallback.data : [];
  return { data: items, isEnd: true };
}

export async function fetchColumnItems(
  token: string,
  offset = 0,
  limit = 10,
): Promise<{
  data: any[];
  isEnd: boolean;
}> {
  const res = await zhihuRequest<any>(
    "/api/v4/columns/" +
      encodeURIComponent(token) +
      "/items?limit=" +
      limit +
      "&offset=" +
      offset,
  );
  return {
    data: Array.isArray(res?.data) ? res.data : [],
    isEnd: res?.paging?.is_end === true,
  };
}

export async function fetchRingsPinFeed(nextUrl = "", offset = 0, limit = 10): Promise<{
  data: any[];
  next: string;
  isEnd: boolean;
}> {
  const target = nextUrl
    ? rewriteApiUrl(nextUrl)
    : "/api/v4/rings/v1/root_tab/recommend_web?limit=" + limit + "&offset=" + offset;
  const res = await zhihuRequest<any>(target);
  return {
    data: Array.isArray(res?.data) ? res.data : [],
    next: String(res?.paging?.next || ""),
    isEnd: res?.paging?.is_end === true,
  };
}

// ---------- Content Detail Endpoints ----------

const QUESTION_INCLUDE =
  "detail,excerpt,answer_count,follower_count,visit_count,comment_count,topics,author";
const ANSWER_INCLUDE =
  "content,voteup_count,comment_count,thanks_count,favlists_count,created_time,updated_time,question,question.detail,question.excerpt,question.answer_count,question.follower_count,question.visit_count,question.topics,author,relationship";
const QUESTION_FEEDS_INCLUDE =
  "data[*].content,voteup_count,comment_count,created_time,updated_time,excerpt,question,author.follower_count,author.headline,relationship.voting";

export async function fetchQuestionMeta(qid: string): Promise<any> {
  return zhihuRequest<any>(
    "/api/v4/questions/" + encodeURIComponent(qid) + "?include=" + encodeURIComponent(QUESTION_INCLUDE),
    { sign: true },
  );
}

// fetchQuestionAnswers fetches a page of a question's answers: the first, or
// the one at next, the paging.next of the page before. The feed pages by the
// cursor in next; it ignores offset.
export async function fetchQuestionAnswers(
  qid: string,
  limit = 10,
  order = "default",
  next = "",
): Promise<{ data: any[]; isEnd: boolean; next: string }> {
  const res = await zhihuRequest<any>(
    next ||
      "/api/v4/questions/" +
        encodeURIComponent(qid) +
        "/feeds?limit=" +
        limit +
        "&offset=0&order=" +
        encodeURIComponent(order) +
        "&platform=desktop&include=" +
        encodeURIComponent(QUESTION_FEEDS_INCLUDE),
  );
  return {
    data: Array.isArray(res?.data) ? res.data : [],
    isEnd: res?.paging?.is_end === true,
    next: String(res?.paging?.next || ""),
  };
}

export async function fetchAnswerDetail(aid: string): Promise<any> {
  return zhihuRequest<any>(
    "/api/v4/answers/" + encodeURIComponent(aid) + "?include=" + encodeURIComponent(ANSWER_INCLUDE),
  );
}

export async function fetchArticleDetail(artId: string): Promise<any> {
  try {
    return await zhihuRequest<any>("/api/articles/" + encodeURIComponent(artId), {
      origin: zhuanlanOrigin(),
    });
  } catch (e) {
    if (e instanceof ZhihuApiError && e.needLogin) throw e;
    return zhihuRequest<any>("/api/v4/articles/" + encodeURIComponent(artId), {
      sign: true,
    });
  }
}

export async function fetchPinDetail(pinId: string): Promise<any> {
  return zhihuRequest<any>("/api/v4/pins/" + encodeURIComponent(pinId));
}

export async function fetchZVideoDetail(zvidId: string): Promise<any> {
  return zhihuRequest<any>("/api/v4/zvideos/" + encodeURIComponent(zvidId));
}

export async function fetchLensVideo(lensId: string): Promise<any> {
  return zhihuRequest<any>("/api/v4/videos/" + encodeURIComponent(lensId), {
    origin: lensOrigin(),
  });
}

// ---------- Search & Suggest ----------

export async function fetchSearchV3(
  query: string,
  opts: { type?: string; sort?: string; offset?: number; limit?: number; nextUrl?: string } = {},
): Promise<{ data: any[]; next: string; isEnd: boolean }> {
  if (opts.nextUrl) {
    const res = await zhihuRequest<any>(rewriteApiUrl(opts.nextUrl));
    return {
      data: Array.isArray(res?.data) ? res.data : [],
      next: String(res?.paging?.next || ""),
      isEnd: res?.paging?.is_end === true,
    };
  }
  const t = opts.type || "general";
  const offset = opts.offset || 0;
  const limit = opts.limit || 10;
  let path =
    "/api/v4/search_v3?gk_version=gz-gaokao&t=" +
    encodeURIComponent(t) +
    "&q=" +
    encodeURIComponent(query) +
    "&correction=1&offset=" +
    offset +
    "&limit=" +
    limit;
  if (opts.sort && opts.sort !== "general") {
    path += "&sort=" + encodeURIComponent(opts.sort);
  }
  const res = await zhihuRequest<any>(path);
  return {
    data: Array.isArray(res?.data) ? res.data : [],
    next: String(res?.paging?.next || ""),
    isEnd: res?.paging?.is_end === true,
  };
}

export async function fetchSearchSuggest(prefix: string): Promise<string[]> {
  const res = await zhihuRequest<any>(
    "/api/v4/search/suggest?q=" + encodeURIComponent(prefix),
  );
  const list = Array.isArray(res?.suggest) ? res.suggest : [];
  const out: string[] = [];
  for (const item of list) {
    const q = String(item?.query || "").trim();
    if (q) out.push(q);
  }
  return out;
}

// ---------- Comments (comment_v5) ----------

export type CommentResourceType = "answers" | "articles" | "zvideos" | "pins";

export async function fetchRootComments(
  resourceType: CommentResourceType,
  id: string,
  offset = "",
  limit = 10,
  orderBy: "score" | "ts" = "score",
): Promise<any> {
  const path =
    "/api/v4/comment_v5/" +
    resourceType +
    "/" +
    encodeURIComponent(id) +
    "/root_comment?order_by=" +
    encodeURIComponent(orderBy) +
    "&limit=" +
    limit +
    "&offset=" +
    encodeURIComponent(offset);
  return zhihuRequest<any>(path);
}

export async function fetchChildComments(
  commentId: string,
  offset = "",
  limit = 10,
): Promise<any> {
  const path =
    "/api/v4/comment_v5/comment/" +
    encodeURIComponent(commentId) +
    "/child_comment?limit=" +
    limit +
    "&offset=" +
    encodeURIComponent(offset);
  return zhihuRequest<any>(path);
}

export async function postCommentV5(
  resourceType: CommentResourceType,
  id: string,
  content: string,
  replyCommentId = "",
): Promise<any> {
  const path =
    "/api/v4/comment_v5/" + resourceType + "/" + encodeURIComponent(id) + "/comment";
  const payload = {
    content,
    reply_comment_id: String(replyCommentId || ""),
  };
  return zhihuRequest<any>(path, {
    method: "POST",
    body: payload,
    encryptBody: true,
    sign: true,
  });
}

// ---------- Interactions ----------

export async function apiInteractVote(
  kind: "answer" | "article" | "zvideo" | "pin",
  id: string,
  on: boolean,
): Promise<void> {
  switch (kind) {
    case "answer":
      await zhihuRequest("/api/v4/answers/" + encodeURIComponent(id) + "/voters", {
        method: "POST",
        body: { type: on ? "up" : "neutral" },
      });
      return;
    case "article":
      await zhihuRequest("/api/v4/articles/" + encodeURIComponent(id) + "/voters", {
        method: "POST",
        body: { voting: on ? 1 : 0 },
      });
      return;
    case "zvideo":
      await zhihuRequest("/api/v4/zvideos/" + encodeURIComponent(id) + "/voters", {
        method: "POST",
        body: { voting: on ? 1 : 0 },
        sign: true,
      });
      return;
    case "pin":
      await zhihuRequest("/api/v4/pins/" + encodeURIComponent(id) + "/voters/up", {
        method: on ? "POST" : "DELETE",
        body: { not_sync_moments: true },
      });
      return;
  }
}

export async function apiInteractCollect(
  kind: "answer" | "article" | "zvideo" | "pin",
  id: string,
  on: boolean,
): Promise<void> {
  await zhihuRequest(
    "/api/v4/collections/contents/" + kind + "/" + encodeURIComponent(id),
    {
      method: on ? "POST" : "DELETE",
    },
  );
}

export async function apiInteractFollow(urlToken: string, on: boolean): Promise<void> {
  await zhihuRequest(
    "/api/v4/members/" + encodeURIComponent(urlToken) + "/followers",
    {
      method: on ? "POST" : "DELETE",
    },
  );
}

export async function apiInteractCommentLike(commentId: string, on: boolean): Promise<void> {
  await zhihuRequest(
    "/api/v4/comments/" + encodeURIComponent(commentId) + "/like",
    {
      method: on ? "POST" : "DELETE",
    },
  );
}

// ---------- Member Profile, Works & Collections ----------

const MEMBER_INCLUDE =
  "allow_message,is_followed,is_following,answer_count,follower_count,articles_count,gender,headline,description,voteup_count,thanked_count,favorited_count,zvideo_count,pins_count,following_count,ip_info";

export async function fetchMemberProfile(urlToken: string): Promise<any> {
  return zhihuRequest<any>(
    "/api/v4/members/" + encodeURIComponent(urlToken) + "?include=" + encodeURIComponent(MEMBER_INCLUDE),
  );
}

export async function fetchMemberWorks(
  urlToken: string,
  tab: "answers" | "articles" | "pins" | "zvideos" | "favlists",
  offset = 0,
  limit = 10,
): Promise<{ data: any[]; isEnd: boolean }> {
  const res = await zhihuRequest<any>(
    "/api/v4/members/" +
      encodeURIComponent(urlToken) +
      "/" +
      tab +
      "?limit=" +
      limit +
      "&offset=" +
      offset,
  );
  return {
    data: Array.isArray(res?.data) ? res.data : [],
    isEnd: res?.paging?.is_end === true,
  };
}

export async function fetchCollectionItems(
  collectionId: string,
  offset = 0,
  limit = 10,
): Promise<{ data: any[]; isEnd: boolean }> {
  const res = await zhihuRequest<any>(
    "/api/v4/collections/" +
      encodeURIComponent(collectionId) +
      "/items?limit=" +
      limit +
      "&offset=" +
      offset,
  );
  return {
    data: Array.isArray(res?.data) ? res.data : [],
    isEnd: res?.paging?.is_end === true,
  };
}
