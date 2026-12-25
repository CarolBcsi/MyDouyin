// plugin.ts — 知乎（MyZhihu）插件入口。
// 实现 MyDouyin 插件契约：homeFeed / browseCatalog / suggest / detail /
// episodes / allEpisodes / readChapter / saveChapterProgress / resolveEpisode /
// resolvePlayable / comments / postComment / interact / userProfile /
// authStatus / importCookie / logout / qrStart / qrPoll。

import {
  AUTH_REQUIRED_MSG,
  ZHIHU_REFERER,
  ZhihuApiError,
  apiAuthStatus,
  apiInteractCollect,
  apiInteractCommentLike,
  apiInteractFollow,
  apiInteractVote,
  apiQrPoll,
  apiQrStart,
  cacheGet,
  cacheSet,
  clearSession,
  fetchAnswerDetail,
  fetchArticleDetail,
  fetchAuthHotList,
  fetchChildComments,
  fetchCollectionItems,
  fetchColumnItems,
  fetchColumnsFeed,
  fetchFollowFeed,
  fetchGuestHotList,
  fetchHotSearch,
  fetchLensVideo,
  fetchMe,
  fetchMemberActivities,
  fetchMemberProfile,
  fetchMemberWorks,
  fetchPinDetail,
  fetchQuestionAnswers,
  fetchQuestionMeta,
  fetchRecommendFeed,
  fetchRingsPinFeed,
  fetchRootComments,
  fetchSearchSuggest,
  fetchSearchV3,
  fetchZVideoDetail,
  hasZc0,
  importCookieRaw,
  isTestOverride,
  postCommentV5,
  zhihuRequest,
} from "./api";
import type { CommentResourceType, ZhihuMe } from "./api";
import { ZHIHU_DEFAULT_EMOJIS } from "./emojis";
import { htmlToChapter, stripHtml } from "./html";
import type { ChapterImage } from "./html";
import { encryptZse96Payload, buildZse96Headers, parseZhihuJSON } from "./sign";
import {
  adblockRevision,
  recordBlockedItems,
  shouldBlockFeedItem,
  shouldBlockHotListItem,
  zhihuCallAction,
  zhihuSettingsSchema,
} from "./adblock";

declare const host: {
  config(): { baseUrl: string; proxyUrl: string; direct: boolean };
  nowMillis(): number;
  kvGet(key: string): string | undefined;
  kvSet(key: string, value: string | null | undefined): void;
  cacheGet?(key: string, reserve?: boolean): string;
  cacheSet?(key: string, value: string): void;
};

// ---------- Contract Types (aligned with internal/plugin/types.go) ----------

interface CatalogCard {
  id: string;
  work_id?: string;
  title: string;
  content_kind?: string;
  area?: string;
  poster_url?: string;
  backdrop_url?: string;
  remarks?: string;
  description?: string;
  actors?: string[];
  directors?: string[];
  genres?: string[];
  heat_value?: number;
  score?: string;
  playable?: boolean;
  poster_aspect?: number;
  avatar_url?: string;
  author_id?: string;
  author_token?: string;
  media?: GalleryImage[];
  social?: NoteSocial;
  read_at?: number;
}

interface FeedSection {
  id: string;
  type?: string;
  title: string;
  subtitle?: string;
  more?: string;
  cards: CatalogCard[];
}

interface GalleryImage {
  url: string;
  width?: number;
  height?: number;
}

interface NoteSocial {
  author_id?: string;
  author_name?: string;
  author_avatar?: string;
  author_token?: string;
  time_text?: string;
  location?: string;
  tags?: string[];
  likes?: number;
  collects?: number;
  comments?: number;
  shares?: number;
  liked?: boolean;
  collected?: boolean;
  following?: boolean;
}

interface WorkDetail {
  card: CatalogCard;
  images?: GalleryImage[];
  description?: string;
  question_desc?: string;
  question_images?: GalleryImage[];
  follower_count?: number;
  current_episode_count?: number;
  total_episode_count?: number;
  episode_progress_text?: string;
  social?: NoteSocial;
}

interface EpisodeItem {
  id: string;
  number: number;
  title: string;
  token: string;
}

interface LineOption {
  id: string;
  provider_id: string;
  label: string;
  url: string;
  url_kind: string;
  backup_urls?: string[];
  preference_weight?: number;
  quality?: string;
}

interface CommentItem {
  id: string;
  author: string;
  avatar?: string;
  text: string;
  time_text?: string;
  location?: string;
  like_count?: number;
  liked?: boolean;
  reply_count?: number;
  pinned?: boolean;
  is_author?: boolean;
  images?: string[];
  author_id?: string;
  author_token?: string;
  replies?: CommentReplyItem[];
  reply_cursor?: string;
  reply_has_more?: boolean;
}

interface CommentReplyItem extends CommentItem {
  reply_to?: string;
}

interface CachedHotItem {
  qid: string;
  title: string;
  excerpt: string;
  image: string;
  metrics: string;
  answerCount: number;
}

interface CachedAnswer {
  id: string;
  qid: string;
  questionTitle: string;
  authorName: string;
  authorToken: string;
  authorAvatar: string;
  authorHeadline?: string;
  voteupCount: number;
  commentCount: number;
  createdTime: number;
  excerpt: string;
  contentHtml: string;
}

interface SavedProgress {
  book_id: string;
  item_id: string;
  paragraph: number;
  offset: number;
  updated_at: number;
  title?: string;
  poster_url?: string;
}

// ---------- Live Guest Guard ----------

function isLiveGuest(): boolean {
  return !hasZc0() && !isTestOverride();
}

function throwNeedLogin(): never {
  throw new ZhihuApiError(401, 40352, AUTH_REQUIRED_MSG, true);
}

async function requireMe(): Promise<ZhihuMe> {
  const me = isLiveGuest() ? null : await fetchMe();
  return me || throwNeedLogin();
}

// ---------- Helpers ----------

function str(v: unknown): string {
  if (typeof v === "string") return v.trim();
  if (typeof v === "number" && Number.isFinite(v)) return String(v);
  return "";
}

function num(v: unknown): number {
  const n = Number(v);
  return Number.isFinite(n) ? n : 0;
}

function fmtCount(n: number): string {
  if (!n || n <= 0) return "";
  if (n >= 10000) return (n / 10000).toFixed(1).replace(/\.0$/, "") + " 万";
  return String(n);
}

function fmtTime(secOrMs: number): string {
  if (!secOrMs || secOrMs <= 0) return "";
  const ms = secOrMs > 1e12 ? secOrMs : secOrMs * 1000;
  const d = new Date(ms);
  const yyyy = d.getFullYear();
  const mm = String(d.getMonth() + 1).padStart(2, "0");
  const dd = String(d.getDate()).padStart(2, "0");
  const diffDays = Math.floor((host.nowMillis() - ms) / 86400000);
  if (diffDays <= 0) {
    const hh = String(d.getHours()).padStart(2, "0");
    const mi = String(d.getMinutes()).padStart(2, "0");
    return hh + ":" + mi;
  }
  if (diffDays < 7) return diffDays + " 天前";
  return yyyy + "-" + mm + "-" + dd;
}

function fmtFullTimestamp(secOrMs: number): string {
  if (!secOrMs || secOrMs <= 0) return "";
  const ms = secOrMs > 1e12 ? secOrMs : secOrMs * 1000;
  const d = new Date(ms);
  const yyyy = d.getFullYear();
  const mm = String(d.getMonth() + 1).padStart(2, "0");
  const dd = String(d.getDate()).padStart(2, "0");
  const hh = String(d.getHours()).padStart(2, "0");
  const mi = String(d.getMinutes()).padStart(2, "0");
  return yyyy + "-" + mm + "-" + dd + " " + hh + ":" + mi;
}

function fmtRelativeTime(secOrMs: number): string {
  if (!secOrMs || secOrMs <= 0) return "";
  const ms = secOrMs > 1e12 ? secOrMs : secOrMs * 1000;
  const diffSec = Math.max(0, Math.floor((host.nowMillis() - ms) / 1000));
  if (diffSec < 60) return "刚刚";
  if (diffSec < 3600) return Math.floor(diffSec / 60) + " 分钟前";
  if (diffSec < 86400) return Math.floor(diffSec / 3600) + " 小时前";
  if (diffSec < 7 * 86400) return Math.floor(diffSec / 86400) + " 天前";
  const d = new Date(ms);
  const yyyy = d.getFullYear();
  const mm = String(d.getMonth() + 1).padStart(2, "0");
  const dd = String(d.getDate()).padStart(2, "0");
  return yyyy + "-" + mm + "-" + dd;
}

function fmtCommaInt(n: number): string {
  const v = Math.max(0, Math.floor(n || 0));
  return String(v).replace(/\B(?=(\d{3})+(?!\d))/g, ",");
}

function normalizeUrl(raw: string): string {
  let u = str(raw);
  if (!u || /^data:/i.test(u)) return "";
  if (u.startsWith("//")) u = "https:" + u;
  if (/^https?:\/\/link\.zhihu\.com\//i.test(u)) {
    const target = extractUrlQueryParam(u, "target");
    if (target) {
      u = target.trim();
      if (u.startsWith("//")) u = "https:" + u;
    }
  }
  return u;
}

function extractUrlQueryParam(rawUrl: string, key: string): string {
  if (!rawUrl) return "";
  try {
    const u = new URL(rawUrl.startsWith("http") ? rawUrl : "https://www.zhihu.com" + rawUrl);
    return u.searchParams.get(key) || "";
  } catch {
    const re = new RegExp("[?&]" + key + "=([^&]+)");
    const m = re.exec(rawUrl);
    return m ? decodeURIComponent(m[1]) : "";
  }
}

// ---------- Canonical Work IDs & URL Parsing ----------

export type ZhihuKind = "question" | "answer" | "article" | "zvideo" | "video" | "pin" | "bare";

export interface ParsedWorkId {
  kind: ZhihuKind;
  id: string;
  canonical: string;
}

export function parseZhihuUrl(raw: string): { kind: ZhihuKind | "user"; id: string } | null {
  const text = str(raw);
  if (!text) return null;
  let m = /zhihu\.com\/question\/(\d+)\/answer\/(\d+)/i.exec(text);
  if (m) return { kind: "answer", id: m[2] };
  m = /zhihu\.com\/question\/(\d+)/i.exec(text);
  if (m) return { kind: "question", id: m[1] };
  m = /zhuanlan\.zhihu\.com\/p\/(\d+)/i.exec(text);
  if (m) return { kind: "article", id: m[1] };
  m = /zhihu\.com\/zvideo\/(\d+)/i.exec(text);
  if (m) return { kind: "zvideo", id: m[1] };
  m = /zhihu\.com\/video\/(\d+)/i.exec(text);
  if (m) return { kind: "video", id: m[1] };
  m = /zhihu\.com\/pin\/(\d+)/i.exec(text);
  if (m) return { kind: "pin", id: m[1] };
  m = /zhihu\.com\/people\/([^/?#\s]+)/i.exec(text);
  if (m) return { kind: "user", id: m[1] };
  return null;
}

export function parseWorkId(raw: string): ParsedWorkId {
  const s = str(raw);
  const urlHit = parseZhihuUrl(s);
  if (urlHit && urlHit.kind !== "user") {
    return { kind: urlHit.kind, id: urlHit.id, canonical: urlHit.kind + ":" + urlHit.id };
  }
  const m = /^(question|answer|article|zvideo|video|pin):(\d+)$/i.exec(s);
  if (m) {
    const kind = m[1].toLowerCase() as ZhihuKind;
    return { kind, id: m[2], canonical: kind + ":" + m[2] };
  }
  const guestM = /^guest:(\d+)$/i.exec(s);
  if (guestM) {
    return { kind: "question", id: guestM[1], canonical: "question:" + guestM[1] };
  }
  const bare = /^(\d{5,24})$/.exec(s);
  if (bare) {
    const cached = host.kvGet("zh_bare_" + bare[1]) as ZhihuKind | undefined;
    if (cached && cached !== "bare") {
      return { kind: cached, id: bare[1], canonical: cached + ":" + bare[1] };
    }
    return { kind: "bare", id: bare[1], canonical: bare[1] };
  }
  return { kind: "bare", id: s, canonical: s };
}

function rememberBareKind(numericId: string, kind: ZhihuKind): void {
  if (numericId && kind !== "bare") {
    try {
      host.kvSet("zh_bare_" + numericId, kind);
    } catch {
      // ignore
    }
  }
}

// ---------- Card Mappers ----------

function cacheHotItem(item: CachedHotItem): void {
  if (!item.qid) return;
  cacheSet("zh_hot_" + item.qid, JSON.stringify(item), true);
}

function loadHotItem(qid: string): CachedHotItem | null {
  const raw = cacheGet("zh_hot_" + qid);
  if (!raw) return null;
  try {
    return JSON.parse(raw) as CachedHotItem;
  } catch {
    return null;
  }
}

function extractShortHeat(remarks: string): string {
  const s = str(remarks);
  if (!s) return "";
  const m = /(\d+(?:\.\d+)?\s*[万亿]?)\s*热度/.exec(s);
  if (m) return m[1].trim();
  const first = s.split("·")[0].replace(/热度/g, "").trim();
  return first;
}

function mapGuestHotItem(raw: any): CatalogCard | null {
  if (!raw || typeof raw !== "object") return null;
  const target = raw.target || {};
  let qid = "";
  const cardId = str(raw.card_id);
  if (cardId.startsWith("Q_")) qid = cardId.slice(2);
  if (!qid) {
    const linkUrl = str(target?.link?.url);
    const m = /\/question\/(\d+)/.exec(linkUrl);
    if (m) qid = m[1];
  }
  if (!qid) qid = str(target.id);
  if (!qid) return null;

  const title = stripHtml(str(target?.title_area?.text || target.title));
  if (!title) return null;
  const excerpt = stripHtml(str(target?.excerpt_area?.text || target.excerpt));
  const image = normalizeUrl(str(target?.image_area?.url));
  const metrics = str(target?.metrics_area?.text || raw.detail_text);
  const answerCount = num(raw?.feed_specific?.answer_count || target.answer_count);
  const remarksParts: string[] = [];
  if (metrics) remarksParts.push(metrics);
  if (answerCount > 0) remarksParts.push(answerCount + " 回答");

  cacheHotItem({ qid, title, excerpt, image, metrics, answerCount });
  rememberBareKind(qid, "question");

  return {
    id: "question:" + qid,
    work_id: "question:" + qid,
    title,
    content_kind: "question",
    poster_url: image,
    remarks: remarksParts.join(" · ") || "知乎热榜",
    description: excerpt,
    score: answerCount > 0 ? String(answerCount) : undefined,
    playable: false,
  };
}

function mapAuthHotItem(raw: any): CatalogCard | null {
  if (!raw || typeof raw !== "object") return null;
  const target = raw.target || {};
  let qid = str(target.id);
  if (!qid) {
    const cardId = str(raw.card_id);
    if (cardId.startsWith("Q_")) qid = cardId.slice(2);
  }
  if (!qid) return null;
  const title = stripHtml(str(target.title || target?.title_area?.text));
  if (!title) return null;
  const excerpt = stripHtml(str(target.excerpt || target?.excerpt_area?.text));
  const thumb = normalizeUrl(
    str(raw?.children?.[0]?.thumbnail || target?.image_area?.url || target.thumbnail),
  );
  const metrics = str(raw.detail_text || target?.metrics_area?.text);
  const answerCount = num(target.answer_count);
  const remarksParts: string[] = [];
  if (metrics) remarksParts.push(metrics);
  if (answerCount > 0) remarksParts.push(answerCount + " 回答");

  cacheHotItem({ qid, title, excerpt, image: thumb, metrics, answerCount });
  rememberBareKind(qid, "question");

  return {
    id: "question:" + qid,
    work_id: "question:" + qid,
    title,
    content_kind: "question",
    poster_url: thumb,
    remarks: remarksParts.join(" · ") || "知乎热榜",
    description: excerpt,
    score: answerCount > 0 ? String(answerCount) : undefined,
    playable: false,
  };
}

function pinMediaInfo(pin: any): {
  kind: "gallery" | "video" | "pin";
  images: GalleryImage[];
  videoId: string;
  poster: string;
  text: string;
} {
  const images: GalleryImage[] = [];
  const seenImg: Record<string, boolean> = {};
  const addImage = (rawUrl: string, w?: number, h?: number): void => {
    const u = normalizeUrl(rawUrl);
    if (!u || seenImg[u]) return;
    seenImg[u] = true;
    images.push({
      url: u,
      width: w && w > 0 ? w : undefined,
      height: h && h > 0 ? h : undefined,
    });
  };

  const texts: string[] = [];
  let videoId = "";
  let poster = "";

  if (Array.isArray(pin?.content)) {
    for (const c of pin.content) {
      if (!c || typeof c !== "object") continue;
      const t = str(c.type).toLowerCase();
      if (t === "image") {
        addImage(
          str(c.original_url || c.watermark_url || c.url || c.thumbnail),
          num(c.width),
          num(c.height),
        );
      } else if (t === "video") {
        videoId = str(c.video_id || c.id || c.lens_id);
        poster = normalizeUrl(str(c.thumbnail || c.cover_url || c.url));
      } else if (t === "text") {
        const rawHtml = str(c.content || c.own_text);
        if (rawHtml.indexOf("<img") >= 0) {
          const parsed = htmlToChapter(rawHtml);
          for (const im of parsed.images) addImage(im.url);
        }
        const txt = stripHtml(rawHtml);
        if (txt) texts.push(txt);
      }
    }
  }

  const rawHtmlBody =
    typeof pin?.content === "string" ? str(pin.content) : str(pin?.content_html || "");
  if (rawHtmlBody && rawHtmlBody.indexOf("<img") >= 0) {
    const parsed = htmlToChapter(rawHtmlBody);
    for (const im of parsed.images) addImage(im.url);
  }

  const extraImgArrays = [pin?.images, pin?.image_list];
  for (const arr of extraImgArrays) {
    if (!Array.isArray(arr)) continue;
    for (const it of arr) {
      if (typeof it === "string") {
        addImage(it);
      } else if (it && typeof it === "object") {
        addImage(
          str(it.original_url || it.watermark_url || it.url || it.thumbnail),
          num(it.width),
          num(it.height),
        );
      }
    }
  }

  const fallbackText = stripHtml(str(pin?.excerpt_title || rawHtmlBody || ""));
  let text = texts.join("\n").trim() || fallbackText;

  if (pin?.origin_pin && typeof pin.origin_pin === "object") {
    const origin = pinMediaInfo(pin.origin_pin);
    if (images.length === 0 && !videoId) {
      for (const im of origin.images) addImage(im.url, im.width, im.height);
      if (!videoId && origin.videoId) {
        videoId = origin.videoId;
        poster = origin.poster;
      }
    }
    if (origin.text) {
      const originAuthor = str(pin.origin_pin?.author?.name);
      const quoted = (originAuthor ? "@" + originAuthor + "：" : "") + origin.text;
      if (!text) text = quoted;
      else if (text.indexOf(origin.text) < 0) text = text + "\n// " + quoted;
    }
  }

  if (images.length > 0) {
    return { kind: "gallery", images, videoId, poster: images[0].url, text };
  }
  if (videoId) {
    return { kind: "video", images: [], videoId, poster, text };
  }
  return { kind: "pin", images: [], videoId: "", poster: "", text };
}

function mapTargetCard(rawTarget: any, highlight?: any): CatalogCard | null {
  if (!rawTarget || typeof rawTarget !== "object") return null;
  const t = str(rawTarget.type).toLowerCase();
  const id = str(rawTarget.id);
  if (!id) return null;

  const author = rawTarget.author || {};
  const authorName = str(author.name);
  const authorHeadline = stripHtml(str(author.headline));
  const authorToken = str(author.url_token);
  const authorId = str(author.id);
  const authorAvatar = normalizeUrl(str(author.avatar_url));
  const voteCount = num(rawTarget.voteup_count || rawTarget.like_count || rawTarget.liked_count);
  const commentCount = num(rawTarget.comment_count);
  const collectCount = num(
    rawTarget.favlists_count || rawTarget.favorite_count || rawTarget.collect_count,
  );
  const cardSocial: NoteSocial | undefined =
    collectCount > 0
      ? {
          likes: voteCount || undefined,
          collects: collectCount,
          comments: commentCount || undefined,
        }
      : undefined;

  const remarksArr: string[] = [];
  if (authorName) remarksArr.push(authorName);
  if (voteCount > 0) remarksArr.push(fmtCount(voteCount) + " 赞同");
  else if (commentCount > 0) remarksArr.push(fmtCount(commentCount) + " 评论");

  if (t === "answer") {
    const qid = str(rawTarget?.question?.id);
    const qTitle = stripHtml(
      str(highlight?.title || rawTarget?.question?.title || rawTarget.title),
    );
    const excerpt = stripHtml(
      str(highlight?.description || rawTarget.excerpt_new || rawTarget.excerpt),
    );
    const thumb = normalizeUrl(
      str(
        rawTarget.thumbnail ||
          rawTarget?.thumbnail_extra_info?.url ||
          rawTarget.image_url,
      ),
    );
    rememberBareKind(id, "answer");
    if (str(rawTarget.content)) {
      const cached = toCachedAnswer(rawTarget, qid, qTitle);
      if (cached) cacheSet("zh_ans_" + cached.id, JSON.stringify(cached));
    }
    return {
      id: "answer:" + id,
      work_id: qid ? "question:" + qid : "answer:" + id,
      title: qTitle || excerpt.slice(0, 48) || "知乎回答",
      content_kind: "answer",
      poster_url: thumb || undefined,
      remarks: remarksArr.join(" · ") || "回答",
      description: excerpt,
      actors: authorName ? [authorName] : undefined,
      directors: authorHeadline ? [authorHeadline] : undefined,
      avatar_url: authorAvatar || undefined,
      author_id: authorToken || authorId || undefined,
      author_token: authorToken || undefined,
      heat_value: voteCount || undefined,
      score: commentCount > 0 ? String(commentCount) : undefined,
      social: cardSocial,
      playable: false,
    };
  }

  if (t === "article") {
    const title = stripHtml(str(highlight?.title || rawTarget.title));
    const excerpt = stripHtml(
      str(highlight?.description || rawTarget.excerpt || rawTarget.excerpt_new),
    );
    const thumb = normalizeUrl(
      str(rawTarget.image_url || rawTarget.title_image || rawTarget.thumbnail),
    );
    rememberBareKind(id, "article");
    if (str(rawTarget.content)) {
      cacheSet("zh_art_" + id, JSON.stringify(rawTarget));
    }
    return {
      id: "article:" + id,
      work_id: "article:" + id,
      title: title || "知乎专栏文章",
      content_kind: "article",
      poster_url: thumb || undefined,
      remarks: remarksArr.join(" · ") || "专栏",
      description: excerpt,
      actors: authorName ? [authorName] : undefined,
      directors: authorHeadline ? [authorHeadline] : undefined,
      avatar_url: authorAvatar || undefined,
      author_id: authorToken || authorId || undefined,
      author_token: authorToken || undefined,
      heat_value: voteCount || undefined,
      score: commentCount > 0 ? String(commentCount) : undefined,
      social: cardSocial,
      playable: false,
    };
  }

  if (t === "zvideo") {
    const title = stripHtml(str(highlight?.title || rawTarget.title));
    const thumb = normalizeUrl(
      str(
        rawTarget.image_url ||
          rawTarget.image_cover ||
          rawTarget?.video?.thumbnail ||
          rawTarget.thumbnail,
      ),
    );
    const dur = num(rawTarget?.video?.duration);
    const durText = dur > 0 ? Math.floor(dur / 60) + ":" + String(Math.floor(dur % 60)).padStart(2, "0") : "";
    const vidRemarks = [authorName, durText, voteCount > 0 ? fmtCount(voteCount) + " 赞" : ""].filter(Boolean);
    rememberBareKind(id, "zvideo");
    return {
      id: "zvideo:" + id,
      work_id: "zvideo:" + id,
      title: title || "知乎视频",
      content_kind: "video",
      poster_url: thumb,
      remarks: vidRemarks.join(" · ") || "视频",
      description: stripHtml(str(rawTarget.description || rawTarget.excerpt)),
      actors: authorName ? [authorName] : undefined,
      directors: authorHeadline ? [authorHeadline] : undefined,
      avatar_url: authorAvatar || undefined,
      author_id: authorToken || authorId || undefined,
      author_token: authorToken || undefined,
      heat_value: voteCount || undefined,
      score: commentCount > 0 ? String(commentCount) : undefined,
      playable: true,
    };
  }

  if (t === "pin") {
    const info = pinMediaInfo(rawTarget);
    const title = (info.text || stripHtml(str(highlight?.title || rawTarget.excerpt_title))).slice(0, 64) || "知乎想法";
    rememberBareKind(id, "pin");
    if (Array.isArray(rawTarget.content) && rawTarget.content.length > 0) {
      cacheSet("zh_pin_" + id, JSON.stringify(rawTarget));
    }
    return {
      id: "pin:" + id,
      work_id: "pin:" + id,
      title,
      content_kind: info.kind,
      poster_url: info.poster || undefined,
      media: info.images.length > 0 ? info.images : undefined,
      remarks:
        [authorName, info.kind === "gallery" ? info.images.length + " 图" : "圈子", voteCount > 0 ? fmtCount(voteCount) + " 赞" : ""]
          .filter(Boolean)
          .join(" · ") || "圈子",
      description: info.text,
      actors: authorName ? [authorName] : undefined,
      directors: authorHeadline ? [authorHeadline] : undefined,
      avatar_url: authorAvatar || undefined,
      author_id: authorToken || authorId || undefined,
      author_token: authorToken || undefined,
      heat_value: voteCount || undefined,
      score: commentCount > 0 ? String(commentCount) : undefined,
      social: cardSocial,
      playable: info.kind === "video",
    };
  }

  if (t === "question") {
    const title = stripHtml(str(highlight?.title || rawTarget.title));
    const excerpt = stripHtml(str(highlight?.description || rawTarget.excerpt));
    const ansCount = num(rawTarget.answer_count);
    rememberBareKind(id, "question");
    return {
      id: "question:" + id,
      work_id: "question:" + id,
      title: title || "知乎问题",
      content_kind: "question",
      poster_url: normalizeUrl(str(rawTarget.thumbnail)) || undefined,
      remarks: ansCount > 0 ? ansCount + " 回答" : "问答",
      description: excerpt,
      score: ansCount > 0 ? String(ansCount) : undefined,
      playable: false,
    };
  }

  if (t === "column") {
    const title = stripHtml(str(rawTarget.title));
    const intro = stripHtml(str(rawTarget.intro || rawTarget.description));
    const artCount = num(rawTarget?.stats?.articles_count || rawTarget.articles_count);
    const followers = num(rawTarget.followers || rawTarget?.stats?.followers);
    const voteups = num(rawTarget.voteup_count || rawTarget?.stats?.voteup_count);
    const colToken = str(rawTarget.url_token || rawTarget.id);
    const colRemarks = [
      authorName,
      artCount > 0 ? artCount + " 篇内容" : "专栏",
      followers > 0 ? fmtCount(followers) + " 订阅" : "",
      voteups > 0 ? fmtCount(voteups) + " 赞同" : "",
    ].filter(Boolean);
    return {
      id: "column:" + colToken,
      work_id: "column:" + colToken,
      title: title || "知乎专栏",
      content_kind: "list",
      poster_url: normalizeUrl(str(rawTarget.image_url)) || undefined,
      remarks: colRemarks.join(" · "),
      description: intro,
      actors: authorName ? [authorName] : undefined,
      directors: authorHeadline ? [authorHeadline] : undefined,
      avatar_url: authorAvatar || undefined,
      author_id: authorToken || authorId || undefined,
      author_token: authorToken || undefined,
      playable: false,
    };
  }

  return null;
}

const MOMENT_VERB_LABELS: Record<string, string> = {
  ANSWER_CREATE: "回答了问题",
  ANSWER_VOTE_UP: "赞同了回答",
  MEMBER_CREATE_ARTICLE: "发表了文章",
  ARTICLE_VOTE_UP: "赞同了文章",
  QUESTION_FOLLOW: "关注了问题",
  QUESTION_CREATE: "提出了问题",
  MEMBER_CREATE_PIN: "发布了想法",
  PIN_VOTE_UP: "赞同了想法",
  ZVIDEO_CREATE: "发布了视频",
  ZVIDEO_VOTE_UP: "赞同了视频",
  TOPIC_ACKNOWLEDGED_ANSWER: "赞同了回答",
  COLUMN_FOLLOW: "关注了专栏",
};

function buildMomentArea(item: any, target: any): string {
  const actorName = str(
    item?.actors?.[0]?.name || item?.actor?.name || target?.author?.name,
  );
  let action = stripHtml(str(item?.action_text));
  if (!action) {
    const verb = str(item?.verb).toUpperCase();
    action = MOMENT_VERB_LABELS[verb] || "";
  }
  let head = "";
  if (actorName && action) {
    head = action.startsWith(actorName) ? action : actorName + " " + action;
  } else {
    head = action || actorName;
  }
  if (!head) return "";
  const ts = num(
    item?.created_time || target?.created_time || target?.updated_time || target?.created,
  );
  if (ts > 0) {
    const rel = fmtRelativeTime(ts);
    if (rel && !head.includes(rel)) {
      head += " · " + rel;
    }
  }
  return head;
}

const ADBLOCK_REFILL_MIN_CARDS = 4;

function filterRawFeedItems(items: any[]): { kept: any[]; blocked: number } {
  const kept: any[] = [];
  let blocked = 0;
  for (const item of items) {
    if (!item || typeof item !== "object") continue;
    const itemType = str(item.type).toLowerCase();
    if (itemType === "ai_zhida") continue;
    const target = item.target || item.object;
    if (str(target?.type).toLowerCase() === "ai_zhida") continue;
    if (shouldBlockFeedItem(item).blocked) {
      blocked++;
      continue;
    }
    kept.push(item);
  }
  if (blocked > 0) {
    recordBlockedItems(blocked);
  }
  return { kept, blocked };
}

function mapRawFeedItems(items: any[], withMomentArea = false): CatalogCard[] {
  const out: CatalogCard[] = [];
  const seen: Record<string, boolean> = {};
  for (const item of items) {
    if (!item || typeof item !== "object") continue;
    const target =
      item.target ||
      item.object ||
      // An article names the column it is in; it is not that column.
      (item.column && typeof item.column === "object" && item.type !== "article"
        ? { ...item.column, type: "column" }
        : item);
    const card = mapTargetCard(target, item.highlight);
    if (card && !seen[card.id]) {
      if (withMomentArea) {
        const area = buildMomentArea(item, target);
        if (area) card.area = area;
      }
      seen[card.id] = true;
      out.push(card);
    }
  }
  return out;
}

function mapFeedArray(items: any[], withMomentArea = false): CatalogCard[] {
  const { kept } = filterRawFeedItems(items);
  return mapRawFeedItems(kept, withMomentArea);
}

function mergeUniqueCards(base: CatalogCard[], extra: CatalogCard[]): CatalogCard[] {
  const seen: Record<string, boolean> = {};
  const out: CatalogCard[] = [];
  for (const c of base) {
    if (!seen[c.id]) {
      seen[c.id] = true;
      out.push(c);
    }
  }
  for (const c of extra) {
    if (!seen[c.id]) {
      seen[c.id] = true;
      out.push(c);
    }
  }
  return out;
}

async function fetchFilteredRecommendPage(
  cursor: string,
  limit: number,
): Promise<{ cards: CatalogCard[]; next: string; isEnd: boolean }> {
  const first = await fetchRecommendFeed(cursor, limit);
  const f1 = filterRawFeedItems(first.data);
  let cards = mapRawFeedItems(f1.kept);
  let next = first.next;
  let isEnd = first.isEnd;

  if (f1.blocked > 0 && cards.length < ADBLOCK_REFILL_MIN_CARDS && !isEnd && next) {
    const second = await fetchRecommendFeed(next, limit);
    const f2 = filterRawFeedItems(second.data);
    cards = mergeUniqueCards(cards, mapRawFeedItems(f2.kept));
    next = second.next;
    isEnd = second.isEnd;
  }

  return { cards, next, isEnd };
}

async function fetchFilteredFollowPage(
  cursor: string,
  limit: number,
): Promise<{ cards: CatalogCard[]; next: string; isEnd: boolean }> {
  const first = await fetchFollowFeed(cursor, limit);
  const f1 = filterRawFeedItems(first.data);
  let cards = mapRawFeedItems(f1.kept, true);
  let next = first.next;
  let isEnd = first.isEnd;

  if (f1.blocked > 0 && cards.length < ADBLOCK_REFILL_MIN_CARDS && !isEnd && next) {
    const second = await fetchFollowFeed(next, limit);
    const f2 = filterRawFeedItems(second.data);
    cards = mergeUniqueCards(cards, mapRawFeedItems(f2.kept, true));
    next = second.next;
    isEnd = second.isEnd;
  }

  return { cards, next, isEnd };
}

const VOTED_MIN_CARDS = 5;
const VOTED_MAX_READS = 8;

// isVoteUp: the verb is ANSWER_VOTE_UP or MEMBER_VOTEUP_ARTICLE, by the kind.
function isVoteUp(activity: any): boolean {
  return /VOTE_?UP/i.test(str(activity?.verb)) || str(activity?.action_text).includes("赞同了");
}

// fetchVotedPage reads the user's timeline on from cursor until it has a few
// things they voted up: pages of it can go by without one.
async function fetchVotedPage(
  me: ZhihuMe,
  cursor: string,
): Promise<{ cards: CatalogCard[]; next: string }> {
  let cards: CatalogCard[] = [];
  let next = cursor;
  for (let read = 0; read < VOTED_MAX_READS && cards.length < VOTED_MIN_CARDS; read++) {
    const at = next;
    const res = await fetchMemberActivities(me.url_token || me.id, at);
    // Not through the ad filter: these are the user's own choices.
    const voted = res.data.filter(isVoteUp).map((activity) => ({ ...activity, actors: [me] }));
    cards = mergeUniqueCards(cards, mapRawFeedItems(voted, true));
    next = res.isEnd || res.next === at ? "" : res.next;
    if (!next) break;
  }
  return { cards, next };
}

function filterHotRawItems(items: any[]): any[] {
  const kept: any[] = [];
  let blocked = 0;
  for (const item of items) {
    if (!item || typeof item !== "object") continue;
    if (shouldBlockHotListItem(item).blocked) {
      blocked++;
      continue;
    }
    kept.push(item);
  }
  if (blocked > 0) {
    recordBlockedItems(blocked);
  }
  return kept;
}

// ---------- Progress Persistence ----------

function saveReadRecord(rec: SavedProgress): void {
  try {
    host.kvSet("zh_prog_" + rec.book_id, JSON.stringify(rec));
    const rawList = host.kvGet("zh_read_ids");
    let ids: string[] = [];
    if (rawList) {
      try {
        const parsed = JSON.parse(rawList);
        if (Array.isArray(parsed)) ids = parsed.map((x) => String(x));
      } catch {
        ids = [];
      }
    }
    ids = [rec.book_id].concat(ids.filter((x) => x !== rec.book_id)).slice(0, 30);
    host.kvSet("zh_read_ids", JSON.stringify(ids));
  } catch {
    // ignore storage failures
  }
}

function loadReadRecord(bookId: string): SavedProgress | null {
  const raw = host.kvGet("zh_prog_" + bookId);
  if (!raw) return null;
  try {
    return JSON.parse(raw) as SavedProgress;
  } catch {
    return null;
  }
}

// ---------- Channels & Home Feed ----------

const ME_CHANNEL = {
  id: "me",
  title: "主页",
  kind: "grid",
  filters: [
    {
      key: "tab",
      label: "栏目",
      options: [
        { value: "liked", label: "赞同" },
        { value: "saved", label: "收藏" },
        { value: "posts", label: "回答" },
      ],
    },
  ],
};

export function channels(): any[] {
  return [
    { id: "follow", title: "关注", kind: "grid" },
    { id: "recommend", title: "推荐", kind: "grid" },
    { id: "hot", title: "热榜", kind: "grid" },
    { id: "column", title: "专栏", kind: "grid" },
    { id: "pin", title: "圈子", kind: "grid" },
    { id: "zvideo", title: "视频", kind: "grid" },
    ME_CHANNEL,
  ];
}

async function loadHotCards(limit = 50): Promise<CatalogCard[]> {
  if (hasZc0()) {
    try {
      const items = filterHotRawItems(await fetchAuthHotList(limit));
      const cards = items.map(mapAuthHotItem).filter((x): x is CatalogCard => x !== null);
      if (cards.length > 0) {
        cacheSet("zh_hot_cards", JSON.stringify(cards));
        return cards;
      }
    } catch {
      // fall through to zero-cookie billboard-er
    }
  }
  const items = filterHotRawItems(await fetchGuestHotList(limit));
  const cards = items.map(mapGuestHotItem).filter((x): x is CatalogCard => x !== null);
  if (cards.length > 0) {
    cacheSet("zh_hot_cards", JSON.stringify(cards));
  }
  return cards;
}

const CHANNEL_TILES: CatalogCard[] = [
  { id: "recommend", title: "知乎推荐", content_kind: "list", remarks: "个性化问答、文章与视频流" },
  { id: "follow", title: "我的关注", content_kind: "list", remarks: "关注答主的最新动态" },
  { id: "column", title: "精选专栏", content_kind: "list", remarks: "深度长文与专业专栏" },
  { id: "pin", title: "想法社区", content_kind: "list", remarks: "图文想法与圈子热议" },
  { id: "zvideo", title: "知乎视频", content_kind: "list", remarks: "高清知识视频直接播放" },
  { id: "favlist", title: "我的收藏", content_kind: "list", remarks: "已登录账号的收藏夹内容" },
];

export async function homeFeed(cursor: string): Promise<any> {
  const cur = str(cursor);
  if (isLiveGuest() && cur && !cur.startsWith("hot:")) {
    throwNeedLogin();
  }
  if (cur.startsWith("hot:")) {
    const start = Math.max(0, parseInt(cur.slice(4), 10) || 0);
    let cards: CatalogCard[] = [];
    const cached = cacheGet("zh_hot_cards");
    if (cached) {
      try {
        cards = JSON.parse(cached) as CatalogCard[];
      } catch {
        cards = [];
      }
    }
    if (!cards.length) {
      cards = await loadHotCards(50);
    }
    const pageSize = 15;
    const slice = cards.slice(start, start + pageSize);
    const nextStart = start + slice.length;
    const hasMore = nextStart < cards.length;
    return {
      sections: slice.length ? [{ id: "hot_more", title: "热榜精选", cards: slice }] : [],
      next_cursor: hasMore ? "hot:" + nextStart : "",
      has_more: hasMore,
    };
  }

  if (cur) {
    const rec = await fetchFilteredRecommendPage(cur, 12);
    return {
      sections: rec.cards.length ? [{ id: "recommend", title: "为你推荐", cards: rec.cards }] : [],
      next_cursor: !rec.isEnd && rec.next ? rec.next : "",
      has_more: !rec.isEnd && Boolean(rec.next),
    };
  }

  const signedIn = hasZc0();
  if (!signedIn) {
    const hotCards = await loadHotCards(50);
    const sections: FeedSection[] = [];
    if (hotCards.length > 0) {
      sections.push({
        id: "hot",
        type: "ranking",
        title: "知乎热榜",
        subtitle: "免登录实时热榜 · 登录后解锁完整回答与推荐流",
        more: "hot",
        cards: hotCards.slice(0, 10),
      });
      if (hotCards.length > 10) {
        sections.push({
          id: "hot_rising",
          type: "ranking",
          title: "热榜焦点",
          subtitle: "实时热门议题 · 查看全部 50 条热榜",
          more: "hot",
          cards: hotCards.slice(10, 20),
        });
      }
      sections.push({
        id: "channels",
        type: "tiles",
        title: "频道导航",
        cards: CHANNEL_TILES,
      });
      if (hotCards.length > 20) {
        sections.push({
          id: "hot_more",
          type: "tiles",
          title: "热榜精选",
          cards: hotCards.slice(20, 25),
        });
      }
    }
    const hasMore = hotCards.length > 25;
    return {
      sections,
      next_cursor: hasMore ? "hot:25" : "",
      has_more: hasMore,
    };
  }

  const [hotRes, chipsRes, recRes] = await Promise.allSettled([
    loadHotCards(50),
    fetchHotSearch(),
    fetchFilteredRecommendPage("", 12),
  ]);

  if (
    hotRes.status === "rejected" &&
    chipsRes.status === "rejected" &&
    recRes.status === "rejected"
  ) {
    throw hotRes.reason;
  }

  const sections: FeedSection[] = [];
  if (chipsRes.status === "fulfilled" && chipsRes.value.length > 0) {
    sections.push({
      id: "hot_search",
      type: "chips",
      title: "大家都在搜",
      cards: chipsRes.value.slice(0, 8).map((c, idx) => ({
        id: "hotq:" + idx,
        title: c.query,
        remarks: c.hot_show || "",
      })),
    });
  }

  if (hotRes.status === "fulfilled" && hotRes.value.length > 0) {
    sections.push({
      id: "hot",
      type: "ranking",
      title: "知乎热榜",
      subtitle: "全站实时热度排行",
      more: "hot",
      cards: hotRes.value.slice(0, 10),
    });
    if (hotRes.value.length > 10) {
      sections.push({
        id: "hot_rising",
        type: "ranking",
        title: "热榜焦点",
        subtitle: "全站热门议题精选",
        more: "hot",
        cards: hotRes.value.slice(10, 20),
      });
    }
  }

  sections.push({
    id: "channels",
    type: "tiles",
    title: "频道导航",
    cards: CHANNEL_TILES,
  });

  let nextCursor = "";
  let hasMore = false;
  if (recRes.status === "fulfilled") {
    const recCards = recRes.value.cards;
    if (recCards.length > 0) {
      sections.push({
        id: "recommend",
        title: "为你推荐",
        more: "recommend",
        cards: recCards,
      });
      nextCursor = !recRes.value.isEnd && recRes.value.next ? recRes.value.next : "";
      hasMore = !recRes.value.isEnd && Boolean(nextCursor);
    }
  }

  return { sections, next_cursor: nextCursor, has_more: hasMore };
}

// ---------- Browse Catalog & Search ----------

function feedCursorKey(listName: string, page: number): string {
  return "zh_cur_" + listName + "_" + page;
}

async function collectionPage(colId: string, page: number, limit: number): Promise<any> {
  const size = Math.min(20, limit);
  const res = await fetchCollectionItems(colId, (page - 1) * size, size);
  // Not through the ad filter: the user put these here.
  const cards = mapRawFeedItems(res.data.map((it: any) => it?.content || it));
  return { cards, page, has_more: !res.isEnd && res.data.length > 0 };
}

export async function browseCatalog(q: {
  query?: string;
  kind?: string;
  sort?: string;
  page?: number;
  limit?: number;
  filters?: Record<string, string>;
}): Promise<any> {
  const page = Math.max(1, num(q?.page) || 1);
  const limit = Math.max(1, Math.min(50, num(q?.limit) || 20));
  const filters = q?.filters || {};
  const list = str(filters.list);
  const query = str(q?.query);

  // 1. Reading history sync list ("reading")
  if (list === "reading") {
    const rawIds = host.kvGet("zh_read_ids");
    const ids: string[] = [];
    if (rawIds) {
      try {
        const parsed = JSON.parse(rawIds);
        if (Array.isArray(parsed)) {
          for (const x of parsed) ids.push(String(x));
        }
      } catch {
        // ignore
      }
    }
    const extraBooks = str(filters.books)
      .split(",")
      .map((s) => s.trim())
      .filter(Boolean);
    for (const id of extraBooks) {
      if (ids.indexOf(id) < 0) ids.push(id);
    }
    const cards: CatalogCard[] = [];
    for (const id of ids) {
      const rec = loadReadRecord(id);
      if (!rec || !rec.updated_at) continue;
      cards.push({
        id: rec.book_id,
        work_id: rec.book_id,
        title: rec.title || rec.book_id,
        poster_url: rec.poster_url || "",
        read_at: rec.updated_at,
        playable: false,
      });
    }
    return { cards, page: 1, has_more: false };
  }

  // 1b. Right-sidebar "大家都在搜" ("hot_search")
  if (list === "hot_search") {
    const mapHotFallback = async (): Promise<CatalogCard[]> => {
      const hotCards = await loadHotCards(30);
      return hotCards.slice(0, 30).map((card, idx) => ({
        id: card.id,
        work_id: card.work_id,
        title: card.title,
        content_kind: card.content_kind,
        remarks: extractShortHeat(card.remarks || ""),
        score: idx === 3 || idx === 7 ? "新" : "热",
      }));
    };
    if (hasZc0()) {
      try {
        const hs = await fetchHotSearch();
        if (hs.length > 0) {
          const cards: CatalogCard[] = hs.slice(0, 30).map((c, idx) => ({
            id: "search:" + c.query,
            title: c.query,
            remarks: c.hot_show || "",
            score: idx < 6 ? "热" : idx === 6 ? "新" : "热",
          }));
          return { cards, page: 1, has_more: false };
        }
      } catch {
        // fall back to hot cards below
      }
    }
    const cards = await mapHotFallback();
    return { cards, page: 1, has_more: false };
  }

  // 2. Author page works ("user:<id>:<token>")
  if (list.startsWith("user:")) {
    if (isLiveGuest()) throwNeedLogin();
    const parts = list.slice(5).split(":");
    const urlToken = str(parts[1] || parts[0]);
    if (!urlToken) return { cards: [], page, has_more: false };
    const offset = (page - 1) * limit;
    const [ansRes, artRes, vidRes] = await Promise.allSettled([
      fetchMemberWorks(urlToken, "answers", offset, Math.min(10, limit)),
      page === 1 ? fetchMemberWorks(urlToken, "articles", 0, 5) : Promise.resolve({ data: [], isEnd: true }),
      page === 1 ? fetchMemberWorks(urlToken, "zvideos", 0, 5) : Promise.resolve({ data: [], isEnd: true }),
    ]);
    if (ansRes.status === "rejected" && artRes.status === "rejected" && vidRes.status === "rejected") {
      throw ansRes.reason;
    }
    const combined: any[] = [];
    if (ansRes.status === "fulfilled") combined.push(...ansRes.value.data);
    if (artRes.status === "fulfilled") combined.push(...artRes.value.data);
    if (vidRes.status === "fulfilled") combined.push(...vidRes.value.data);
    const hasMore = ansRes.status === "fulfilled" && !ansRes.value.isEnd;
    return { cards: mapFeedArray(combined), page, has_more: hasMore };
  }

  // 2b. A question's answers ("question:<id>"), a page of 10 at a time, as feed
  // cards; their bodies are cached so 阅读全文 opens without another request.
  if (list.startsWith("question:")) {
    if (isLiveGuest()) throwNeedLogin();
    const qid = list.slice(9).trim();
    if (!qid) return { cards: [], page, has_more: false };
    const first = await questionAnswersPage(qid, page);
    const f1 = filterRawFeedItems(first.data);
    for (const item of f1.kept) {
      const a = toCachedAnswer(item, qid);
      if (a) cacheSet("zh_ans_" + a.id, JSON.stringify(a));
    }
    let cards = mapRawFeedItems(f1.kept);
    let next = first.next;
    let isEnd = first.isEnd;

    if (f1.blocked > 0 && cards.length < ADBLOCK_REFILL_MIN_CARDS && !isEnd && next) {
      const second = await fetchQuestionAnswers(qid, 10, "default", next);
      const f2 = filterRawFeedItems(second.data);
      for (const item of f2.kept) {
        const a = toCachedAnswer(item, qid);
        if (a) cacheSet("zh_ans_" + a.id, JSON.stringify(a));
      }
      cards = mergeUniqueCards(cards, mapRawFeedItems(f2.kept));
      next = second.next;
      isEnd = second.isEnd;
      const nexts = (questionNext[qid] = questionNext[qid] || {});
      if (!isEnd && next) {
        nexts[page + 1] = next;
      } else {
        delete nexts[page + 1];
      }
    }
    return { cards, page, has_more: !isEnd && (Boolean(next) || cards.length > 0) };
  }

  // 3. Specific collection items ("favlist:<collectionId>")
  if (list.startsWith("favlist:")) {
    if (isLiveGuest()) throwNeedLogin();
    return collectionPage(list.slice(8).trim(), page, limit);
  }

  // 3b. Specific column items ("column:<token>" or "list:column:<token>")
  if (list.startsWith("column:") || list.startsWith("list:column:")) {
    if (isLiveGuest()) throwNeedLogin();
    const colToken = list.startsWith("list:column:") ? list.slice(12).trim() : list.slice(7).trim();
    if (!colToken) return { cards: [], page, has_more: false };
    const offset = (page - 1) * Math.min(10, limit);
    const res = await fetchColumnItems(colToken, offset, Math.min(10, limit));
    const cards = mapFeedArray(res.data);
    return { cards, page, has_more: !res.isEnd && cards.length > 0 };
  }

  // 4. Direct Zhihu URL pasted into search box
  if (query) {
    if (isLiveGuest()) throwNeedLogin();
    const parsedUrl = parseZhihuUrl(query);
    if (parsedUrl) {
      if (parsedUrl.kind === "user") {
        return browseCatalog({ page, limit, filters: { list: "user:" + parsedUrl.id + ":" + parsedUrl.id } });
      }
      const d = await detail(parsedUrl.kind + ":" + parsedUrl.id);
      return { cards: [d.card], page: 1, has_more: false };
    }

    const contentFilter = str(filters.content);
    const sortFilter = str(q?.sort || filters.sort);
    let searchType = "general";
    if (contentFilter === "pin") searchType = "pin";
    else if (contentFilter === "column") searchType = "column";
    else if (contentFilter === "zvideo") searchType = "general";

    const nextKey = feedCursorKey("search_" + query + "_" + searchType + "_" + sortFilter, page);
    const nextUrl = page > 1 ? host.kvGet(nextKey) || "" : "";
    const offset = (page - 1) * Math.min(10, limit);
    const searchQuery = contentFilter === "zvideo" && !query.includes("视频") ? query + " 视频" : query;
    const res = await fetchSearchV3(searchQuery, {
      type: searchType,
      sort: sortFilter,
      offset,
      limit: Math.min(20, limit),
      nextUrl,
    });
    if (res.next && !res.isEnd) {
      host.kvSet(feedCursorKey("search_" + query + "_" + searchType + "_" + sortFilter, page + 1), res.next);
    }
    let cards = mapFeedArray(res.data);
    if (contentFilter === "zvideo") {
      const vids = cards.filter((c) => c.content_kind === "video");
      if (vids.length > 0) cards = vids;
    } else if (contentFilter === "article") {
      const reads = cards.filter(
        (c) => c.content_kind === "article" || c.content_kind === "answer" || c.content_kind === "question",
      );
      if (reads.length > 0) cards = reads;
    }
    return { cards, page, has_more: !res.isEnd && (Boolean(res.next) || cards.length > 0) };
  }

  // 5. Channel / list dispatch
  const channel = list || str(q?.kind || filters.kind) || "hot";

  if (channel === "me") {
    const tab = str(filters.tab) || "liked";
    if (tab === "saved") return browseCatalog({ page, limit, filters: { list: "favlist" } });
    const me = await requireMe();
    if (tab === "posts") {
      const size = Math.min(10, limit);
      const res = await fetchMemberWorks(me.url_token || me.id, "answers", (page - 1) * size, size);
      return { cards: mapRawFeedItems(res.data), page, has_more: !res.isEnd && res.data.length > 0 };
    }
    const cursor = page > 1 ? host.kvGet(feedCursorKey("me_liked", page)) || "" : "";
    if (page > 1 && !cursor) return { cards: [], page, has_more: false };
    const res = await fetchVotedPage(me, cursor);
    host.kvSet(feedCursorKey("me_liked", page + 1), res.next || null);
    return { cards: res.cards, page, has_more: Boolean(res.next) };
  }

  if (channel === "hot") {
    const cards = await loadHotCards(50);
    const start = (page - 1) * limit;
    const slice = cards.slice(start, start + limit);
    return { cards: slice, page, has_more: start + slice.length < cards.length };
  }

  if (channel === "recommend") {
    const loadGuestRecommend = async (): Promise<any> => {
      const cards = await loadHotCards(50);
      const pageSize = 15;
      const start = (page - 1) * pageSize;
      const slice = cards.slice(start, start + pageSize);
      return { cards: slice, page, has_more: start + slice.length < cards.length };
    };
    if (!hasZc0()) {
      return loadGuestRecommend();
    }
    try {
      const nextUrl = page > 1 ? host.kvGet(feedCursorKey("recommend", page)) || "" : "";
      const res = await fetchFilteredRecommendPage(nextUrl, Math.min(12, limit));
      if (res.next && !res.isEnd) {
        host.kvSet(feedCursorKey("recommend", page + 1), res.next);
      }
      return { cards: res.cards, page, has_more: !res.isEnd && Boolean(res.next) };
    } catch (e) {
      if (e instanceof ZhihuApiError && e.needLogin) {
        return loadGuestRecommend();
      }
      throw e;
    }
  }

  if (channel === "follow") {
    if (isLiveGuest()) throwNeedLogin();
    const nextUrl = page > 1 ? host.kvGet(feedCursorKey("follow", page)) || "" : "";
    const res = await fetchFilteredFollowPage(nextUrl, Math.min(12, limit));
    if (res.next && !res.isEnd) {
      host.kvSet(feedCursorKey("follow", page + 1), res.next);
    }
    return { cards: res.cards, page, has_more: !res.isEnd && Boolean(res.next) };
  }

  if (channel === "column") {
    if (isLiveGuest()) throwNeedLogin();
    const offset = (page - 1) * Math.min(10, limit);
    const res = await fetchColumnsFeed(offset, Math.min(10, limit));
    return { cards: mapFeedArray(res.data), page, has_more: !res.isEnd };
  }

  if (channel === "pin") {
    if (isLiveGuest()) throwNeedLogin();
    const nextUrl = page > 1 ? host.kvGet(feedCursorKey("pin", page)) || "" : "";
    const offset = (page - 1) * Math.min(10, limit);
    const res = await fetchRingsPinFeed(nextUrl, offset, Math.min(10, limit));
    if (res.next && !res.isEnd) {
      host.kvSet(feedCursorKey("pin", page + 1), res.next);
    }
    return { cards: mapFeedArray(res.data), page, has_more: !res.isEnd && (Boolean(res.next) || res.data.length > 0) };
  }

  if (channel === "zvideo") {
    if (isLiveGuest()) throwNeedLogin();
    const offset = (page - 1) * Math.min(10, limit);
    const res = await fetchSearchV3("知乎视频", { type: "general", offset, limit: Math.min(12, limit) });
    const all = mapFeedArray(res.data);
    const vids = all.filter((c) => c.content_kind === "video");
    return { cards: vids.length > 0 ? vids : all, page, has_more: !res.isEnd };
  }

  if (channel === "favlist") {
    const me = await requireMe();
    const offset = (page - 1) * Math.min(20, limit);
    const res = await fetchMemberWorks(me.url_token || me.id, "favlists", offset, Math.min(20, limit));
    const cards: CatalogCard[] = res.data.map((col: any) => ({
      id: "favlist:" + str(col.id),
      work_id: "favlist:" + str(col.id),
      title: str(col.title) || "收藏夹",
      content_kind: "list",
      remarks: num(col.item_count) > 0 ? num(col.item_count) + " 条内容" : "我的收藏夹",
      description: str(col.description),
    }));
    for (const card of cards) cacheSet("zh_" + card.id, JSON.stringify(card), true);
    return { cards, page, has_more: !res.isEnd };
  }

  return { cards: [], page, has_more: false };
}

export async function suggest(prefix: string): Promise<any[]> {
  if (isLiveGuest()) return [];
  const q = str(prefix);
  if (!q) return [];
  try {
    const list = await fetchSearchSuggest(q);
    return list.slice(0, 10).map((label) => ({ label, playable: false }));
  } catch {
    return [];
  }
}

// ---------- Question Answers Cache ----------

function cacheQuestionAnswers(qid: string, answers: CachedAnswer[]): void {
  cacheSet("zh_qans_" + qid, JSON.stringify(answers), true);
  cacheSet("zh_qans_rev_" + qid, String(adblockRevision()), true);
  for (const a of answers) {
    cacheSet("zh_ans_" + a.id, JSON.stringify(a));
  }
}

function loadQuestionAnswers(qid: string): CachedAnswer[] | null {
  const savedRev = cacheGet("zh_qans_rev_" + qid);
  if (savedRev && savedRev !== String(adblockRevision())) {
    return null;
  }
  const raw = cacheGet("zh_qans_" + qid);
  if (!raw) return null;
  try {
    const parsed = JSON.parse(raw);
    return Array.isArray(parsed) ? (parsed as CachedAnswer[]) : null;
  } catch {
    return null;
  }
}

function loadCachedAnswer(aid: string): CachedAnswer | null {
  const raw = cacheGet("zh_ans_" + aid);
  if (!raw) return null;
  try {
    return JSON.parse(raw) as CachedAnswer;
  } catch {
    return null;
  }
}

function toCachedAnswer(raw: any, fallbackQid = "", fallbackTitle = ""): CachedAnswer | null {
  const t = raw?.target || raw;
  if (!t || typeof t !== "object") return null;
  const id = str(t.id);
  if (!id) return null;
  const author = t.author || {};
  return {
    id,
    qid: str(t?.question?.id) || fallbackQid,
    questionTitle: stripHtml(str(t?.question?.title)) || fallbackTitle,
    authorName: str(author.name) || "知乎用户",
    authorToken: str(author.url_token),
    authorAvatar: normalizeUrl(str(author.avatar_url)),
    authorHeadline: stripHtml(str(author.headline)) || undefined,
    voteupCount: num(t.voteup_count),
    commentCount: num(t.comment_count),
    createdTime: num(t.created_time || t.updated_time),
    excerpt: stripHtml(str(t.excerpt)),
    contentHtml: str(t.content),
  };
}

// questionNext holds, per question, the paging.next that fetches each page
// after the first: questionNext[qid][page].
const questionNext: Record<string, Record<number, string>> = {};
let questionNextAdblockRev = -1;

function resetQuestionNextIfSettingsChanged(): void {
  const curRev = adblockRevision();
  if (questionNextAdblockRev !== curRev) {
    for (const k of Object.keys(questionNext)) {
      delete questionNext[k];
    }
    questionNextAdblockRev = curRev;
  }
}

// questionAnswersPage fetches page (from 1) of a question's answers, 10 to a
// page, walking from the last page whose next it knows.
async function questionAnswersPage(
  qid: string,
  page: number,
): Promise<{ data: any[]; isEnd: boolean; next: string }> {
  resetQuestionNextIfSettingsChanged();
  const nexts = (questionNext[qid] = questionNext[qid] || {});
  let at = page;
  while (at > 1 && !nexts[at]) at--;
  for (;;) {
    const res = await fetchQuestionAnswers(qid, 10, "default", at > 1 ? nexts[at] : "");
    if (res.next && !res.isEnd) nexts[at + 1] = res.next;
    if (at === page || res.isEnd || !res.next) {
      return at === page ? res : { data: [], isEnd: true, next: "" };
    }
    at++;
  }
}

async function fetchAndCacheQuestionAnswers(qid: string, questionTitle = ""): Promise<CachedAnswer[]> {
  const out: CachedAnswer[] = [];
  const seen: Record<string, boolean> = {};
  for (let page = 1; page <= 3; page++) {
    const res = await questionAnswersPage(qid, page);
    if (!res.data.length) break;
    const { kept } = filterRawFeedItems(res.data);
    for (const item of kept) {
      const a = toCachedAnswer(item, qid, questionTitle);
      if (a && !seen[a.id]) {
        seen[a.id] = true;
        out.push(a);
      }
    }
    if (res.isEnd || out.length >= 25) break;
  }
  if (out.length > 0) {
    cacheQuestionAnswers(qid, out);
  }
  return out;
}

// ---------- Bare Numeric ID Resolution ----------

async function resolveBareId(numericId: string): Promise<ParsedWorkId> {
  const cached = host.kvGet("zh_bare_" + numericId) as ZhihuKind | undefined;
  if (cached && cached !== "bare") {
    return { kind: cached, id: numericId, canonical: cached + ":" + numericId };
  }
  if (loadHotItem(numericId)) {
    rememberBareKind(numericId, "question");
    return { kind: "question", id: numericId, canonical: "question:" + numericId };
  }
  const probes: Array<{ kind: ZhihuKind; fn: () => Promise<any> }> = [
    { kind: "question", fn: () => fetchQuestionMeta(numericId) },
    { kind: "article", fn: () => fetchArticleDetail(numericId) },
    { kind: "answer", fn: () => fetchAnswerDetail(numericId) },
    { kind: "zvideo", fn: () => fetchZVideoDetail(numericId) },
    { kind: "pin", fn: () => fetchPinDetail(numericId) },
    { kind: "video", fn: () => fetchLensVideo(numericId) },
  ];
  let lastAuthErr: unknown = null;
  for (const probe of probes) {
    try {
      const res = await probe.fn();
      if (res && (str(res.id) || (probe.kind === "video" && res.playlist))) {
        rememberBareKind(numericId, probe.kind);
        return { kind: probe.kind, id: numericId, canonical: probe.kind + ":" + numericId };
      }
    } catch (e) {
      if (e instanceof ZhihuApiError && e.needLogin && !lastAuthErr) {
        lastAuthErr = e;
      }
    }
  }
  if (lastAuthErr) throw lastAuthErr;
  throw new Error("未找到对应的知乎内容 (" + numericId + ")");
}

function resolveParsedIdLocal(raw: string): ParsedWorkId {
  const p = parseWorkId(raw);
  if (p.kind === "bare" && /^\d+$/.test(p.id)) {
    const cached = host.kvGet("zh_bare_" + p.id) as ZhihuKind | undefined;
    if (cached && cached !== "bare") {
      return { kind: cached, id: p.id, canonical: cached + ":" + p.id };
    }
    if (loadHotItem(p.id)) {
      rememberBareKind(p.id, "question");
      return { kind: "question", id: p.id, canonical: "question:" + p.id };
    }
  }
  return p;
}

async function resolveParsedId(raw: string): Promise<ParsedWorkId> {
  const p = parseWorkId(raw);
  if (p.kind === "bare" && /^\d+$/.test(p.id)) {
    return resolveBareId(p.id);
  }
  return p;
}

// ---------- Detail ----------

function buildGuestQuestionDetail(qid: string): WorkDetail {
  const hot = loadHotItem(qid);
  const title = hot?.title || "知乎热榜问题";
  const desc = hot?.excerpt || AUTH_REQUIRED_MSG;
  return {
    card: {
      id: "question:" + qid,
      work_id: "question:" + qid,
      title,
      content_kind: "question",
      poster_url: hot?.image || "",
      remarks: hot?.metrics || "登录后查看全部回答",
      description: desc,
      playable: false,
    },
    description: desc,
    current_episode_count: 1,
    total_episode_count: 1,
    episode_progress_text: "热榜摘要（需登录查看回答）",
  };
}

function cacheQuestionMeta(qid: string, meta: any): void {
  if (!qid || !meta || typeof meta !== "object") return;
  try {
    cacheSet("zh_qmeta_" + qid, JSON.stringify(meta));
  } catch {
    // ignore
  }
}

function loadQuestionMeta(qid: string): any | null {
  if (!qid) return null;
  const raw = cacheGet("zh_qmeta_" + qid);
  if (!raw) return null;
  try {
    const parsed = JSON.parse(raw);
    return parsed && typeof parsed === "object" ? parsed : null;
  } catch {
    return null;
  }
}

function mergeQuestionMeta(primary: any, fallback: any): any {
  const a = primary && typeof primary === "object" ? primary : {};
  const b = fallback && typeof fallback === "object" ? fallback : {};
  const out: any = { ...b, ...a };
  if (!str(out.title) && str(b.title)) out.title = b.title;
  if (!str(out.detail) && str(b.detail)) out.detail = b.detail;
  if (!str(out.excerpt) && str(b.excerpt)) out.excerpt = b.excerpt;
  if (num(out.answer_count) <= 0 && num(b.answer_count) > 0) out.answer_count = b.answer_count;
  if (num(out.follower_count) <= 0 && num(b.follower_count) > 0) out.follower_count = b.follower_count;
  if (num(out.visit_count) <= 0 && num(b.visit_count) > 0) out.visit_count = b.visit_count;
  if ((!Array.isArray(out.topics) || out.topics.length === 0) && Array.isArray(b.topics) && b.topics.length > 0) {
    out.topics = b.topics;
  }
  return out;
}

export async function detail(variantId: string): Promise<WorkDetail> {
  if (isLiveGuest()) {
    const p = resolveParsedIdLocal(variantId);
    if (p.kind === "question") {
      return buildGuestQuestionDetail(p.id);
    }
    throwNeedLogin();
  }
  if (variantId.startsWith("favlist:")) {
    const kept = cacheGet("zh_" + variantId);
    const card: CatalogCard = kept
      ? JSON.parse(kept)
      : { id: variantId, work_id: variantId, title: "收藏夹", content_kind: "list" };
    return { card, description: card.description };
  }
  const p = await resolveParsedId(variantId);

  if (p.kind === "question") {
    try {
      // The answers come by the page (browseCatalog "question:<id>"); only
      // when the question's own metadata fails do they stand in for it.
      let meta: any = null;
      let metaErr: unknown = null;
      try {
        meta = await fetchQuestionMeta(p.id);
        if (meta) cacheQuestionMeta(p.id, meta);
      } catch (e) {
        metaErr = e;
      }
      const answers = meta
        ? loadQuestionAnswers(p.id) || []
        : await fetchAndCacheQuestionAnswers(p.id).catch(() => [] as CachedAnswer[]);
      if (!meta && answers.length === 0) {
        throw metaErr || new Error(AUTH_REQUIRED_MSG);
      }
      const hot = loadHotItem(p.id);
      const title = stripHtml(str(meta?.title)) || answers[0]?.questionTitle || hot?.title || "知乎问题";
      const parsedDetail = htmlToChapter(str(meta?.detail || ""));
      const qImages: GalleryImage[] = parsedDetail.images.map((im) => ({ url: im.url }));
      const detailText = parsedDetail.paragraphs
        .map((line) => line.trim())
        .filter(Boolean)
        .join("\n");
      const desc = detailText || stripHtml(str(meta?.detail || meta?.excerpt)) || hot?.excerpt || "";
      const total = Math.max(num(meta?.answer_count), answers.length);
      const loaded = answers.length;
      const topics: string[] = Array.isArray(meta?.topics)
        ? meta.topics.map((tp: any) => stripHtml(str(tp?.name))).filter(Boolean)
        : [];
      const followerCount = num(meta?.follower_count);
      const visitCount = num(meta?.visit_count);
      const commentCount = num(meta?.comment_count);
      const progressText =
        followerCount > 0 || visitCount > 0
          ? "关注者 " + fmtCommaInt(followerCount) + " · 被浏览 " + fmtCommaInt(visitCount)
          : loaded > 0
            ? loaded + " 条精选回答"
            : "1 篇摘要";
      return {
        card: {
          id: "question:" + p.id,
          work_id: "question:" + p.id,
          title,
          content_kind: "question",
          poster_url: hot?.image || (qImages[0]?.url ?? ""),
          media: qImages.length > 0 ? qImages : undefined,
          remarks: total > 0 ? total + " 个回答" : "知乎问答",
          description: desc,
          genres: topics.length > 0 ? topics : undefined,
          score: commentCount > 0 ? String(commentCount) : undefined,
          playable: false,
        },
        images: qImages.length > 0 ? qImages : undefined,
        description: desc,
        question_desc: desc || undefined,
        question_images: qImages.length > 0 ? qImages : undefined,
        follower_count: followerCount > 0 ? followerCount : undefined,
        current_episode_count: loaded || total || 1,
        total_episode_count: total || 1,
        episode_progress_text: progressText,
      };
    } catch (e) {
      // Guest fallback using cached hot-list metadata so clicking a 热榜 item opens cleanly in reader.
      const hot = loadHotItem(p.id);
      if (hot || (e instanceof ZhihuApiError && e.needLogin)) {
        return buildGuestQuestionDetail(p.id);
      }
      throw e;
    }
  }

  if (p.kind === "answer") {
    const raw = await fetchAnswerDetail(p.id);
    const ans = toCachedAnswer(raw);
    if (!ans) throw new Error("回答数据解析失败");
    cacheSet("zh_ans_" + ans.id, JSON.stringify(ans));

    let qMeta: any = raw?.question && typeof raw.question === "object" ? { ...raw.question } : {};
    if (ans.qid) {
      const cachedMeta = loadQuestionMeta(ans.qid);
      if (cachedMeta) {
        qMeta = mergeQuestionMeta(qMeta, cachedMeta);
      }
      const needsMeta =
        num(qMeta?.answer_count) <= 0 ||
        (!str(qMeta?.detail) && !str(qMeta?.excerpt));
      if (needsMeta) {
        try {
          const fetchedMeta = await fetchQuestionMeta(ans.qid);
          if (fetchedMeta && typeof fetchedMeta === "object") {
            cacheQuestionMeta(ans.qid, fetchedMeta);
            qMeta = mergeQuestionMeta(qMeta, fetchedMeta);
          }
        } catch {
          // Keep inline answer question fields if question metadata cannot be fetched.
        }
      }
    }
    const hot = ans.qid ? loadHotItem(ans.qid) : null;
    const parsedQDetail = htmlToChapter(str(qMeta?.detail || ""));
    const qImages: GalleryImage[] = parsedQDetail.images.map((im) => ({ url: im.url }));
    const qDetailText = parsedQDetail.paragraphs
      .map((line) => line.trim())
      .filter(Boolean)
      .join("\n");
    const questionDesc =
      qDetailText || stripHtml(str(qMeta?.detail || qMeta?.excerpt)) || hot?.excerpt || "";
    const answerCount = Math.max(num(qMeta?.answer_count), hot?.answerCount || 0);
    const followerCount = num(qMeta?.follower_count);
    const visitCount = num(qMeta?.visit_count);
    const topics: string[] = Array.isArray(qMeta?.topics)
      ? qMeta.topics.map((tp: any) => stripHtml(str(tp?.name))).filter(Boolean)
      : [];
    const progressText =
      followerCount > 0 || visitCount > 0
        ? "关注者 " + fmtCommaInt(followerCount) + " · 被浏览 " + fmtCommaInt(visitCount)
        : undefined;

    const card: CatalogCard = {
      id: "answer:" + ans.id,
      work_id: ans.qid ? "question:" + ans.qid : "answer:" + ans.id,
      title: ans.questionTitle || stripHtml(str(qMeta?.title)) || hot?.title || "知乎回答",
      content_kind: "answer",
      poster_url: normalizeUrl(str(raw.thumbnail || ans.authorAvatar)),
      remarks: ans.authorName + (ans.voteupCount > 0 ? " · " + fmtCount(ans.voteupCount) + " 赞同" : ""),
      description: ans.excerpt,
      genres: topics.length > 0 ? topics : undefined,
      actors: [ans.authorName],
      directors: ans.authorHeadline ? [ans.authorHeadline] : undefined,
      avatar_url: ans.authorAvatar || undefined,
      author_id: ans.authorToken || str(raw?.author?.id) || undefined,
      author_token: ans.authorToken || undefined,
      playable: false,
    };
    return {
      card,
      description: ans.excerpt,
      question_desc: questionDesc || undefined,
      question_images: qImages.length > 0 ? qImages : undefined,
      follower_count: followerCount > 0 ? followerCount : undefined,
      current_episode_count: 1,
      total_episode_count: answerCount > 0 ? answerCount : 1,
      episode_progress_text: progressText,
      social: {
        author_id: ans.authorToken || str(raw?.author?.id) || undefined,
        author_name: ans.authorName,
        author_avatar: ans.authorAvatar || undefined,
        author_token: ans.authorToken || undefined,
        time_text: fmtTime(ans.createdTime),
        likes: ans.voteupCount,
        collects: num(raw?.favlists_count || raw?.favorite_count || raw?.collect_count) || undefined,
        comments: ans.commentCount,
        liked: num(raw?.relationship?.voting) === 1,
        collected: raw?.relationship?.is_favorited === true || undefined,
        following: raw?.author?.is_following === true || undefined,
      },
    };
  }

  if (p.kind === "article") {
    const art = await fetchArticleDetail(p.id);
    cacheSet("zh_art_" + p.id, JSON.stringify(art));
    const author = art.author || {};
    const authorName = str(author.name) || "知乎专栏";
    const authorHeadline = stripHtml(str(author.headline));
    const authorToken = str(author.url_token);
    const authorAvatar = normalizeUrl(str(author.avatar_url));
    const title = stripHtml(str(art.title)) || "知乎专栏文章";
    const excerpt = stripHtml(str(art.excerpt || art.excerpt_title));
    const cover = normalizeUrl(str(art.image_url || art.title_image));
    const votes = num(art.voteup_count);
    return {
      card: {
        id: "article:" + p.id,
        work_id: "article:" + p.id,
        title,
        content_kind: "article",
        poster_url: cover || authorAvatar,
        remarks: [authorName, votes > 0 ? fmtCount(votes) + " 赞同" : "专栏"].filter(Boolean).join(" · "),
        description: excerpt,
        actors: [authorName],
        directors: authorHeadline ? [authorHeadline] : undefined,
        avatar_url: authorAvatar || undefined,
        author_id: authorToken || str(author.id) || undefined,
        author_token: authorToken || undefined,
        playable: false,
      },
      description: excerpt,
      current_episode_count: 1,
      total_episode_count: 1,
      social: {
        author_id: authorToken || str(author.id) || undefined,
        author_name: authorName,
        author_avatar: authorAvatar || undefined,
        author_token: authorToken || undefined,
        time_text: fmtTime(num(art.updated || art.created)),
        likes: votes,
        collects: num(art?.favlists_count || art?.favorite_count || art?.collect_count) || undefined,
        comments: num(art.comment_count),
        collected: art?.relationship?.is_favorited === true || undefined,
        following: author?.is_following === true || undefined,
      },
    };
  }

  if (p.kind === "zvideo") {
    const zv = await fetchZVideoDetail(p.id);
    cacheSet("zh_zvid_" + p.id, JSON.stringify(zv));
    const author = zv.author || {};
    const authorName = str(author.name) || "知乎视频";
    const authorToken = str(author.url_token);
    const authorAvatar = normalizeUrl(str(author.avatar_url));
    const title = stripHtml(str(zv.title)) || "知乎视频";
    const desc = stripHtml(str(zv.description || zv.excerpt));
    const cover = normalizeUrl(str(zv.image_url || zv.image_cover || zv?.video?.thumbnail));
    const votes = num(zv.voteup_count || zv.liked_count);
    return {
      card: {
        id: "zvideo:" + p.id,
        work_id: "zvideo:" + p.id,
        title,
        content_kind: "video",
        poster_url: cover,
        remarks: [authorName, votes > 0 ? fmtCount(votes) + " 赞同" : "视频"].filter(Boolean).join(" · "),
        description: desc,
        actors: [authorName],
        avatar_url: authorAvatar || undefined,
        author_id: authorToken || str(author.id) || undefined,
        author_token: authorToken || undefined,
        playable: true,
      },
      description: desc,
      current_episode_count: 1,
      total_episode_count: 1,
      social: {
        author_id: authorToken || str(author.id) || undefined,
        author_name: authorName,
        author_avatar: authorAvatar || undefined,
        author_token: authorToken || undefined,
        time_text: fmtTime(num(zv.published_at || zv.updated_at)),
        likes: votes,
        comments: num(zv.comment_count),
      },
    };
  }

  if (p.kind === "video") {
    const lens = await fetchLensVideo(p.id);
    cacheSet("zh_lens_" + p.id, JSON.stringify(lens));
    const title = stripHtml(str(lens.title)) || "知乎视频 " + p.id;
    const cover = normalizeUrl(str(lens.cover_info?.thumbnail || lens.thumbnail));
    return {
      card: {
        id: "video:" + p.id,
        work_id: "video:" + p.id,
        title,
        content_kind: "video",
        poster_url: cover,
        remarks: "知乎视频",
        playable: true,
      },
      description: title,
      current_episode_count: 1,
      total_episode_count: 1,
    };
  }

  if (p.kind === "pin") {
    let pin: any = null;
    try {
      pin = await fetchPinDetail(p.id);
      cacheSet("zh_pin_" + p.id, JSON.stringify(pin));
    } catch (e) {
      const cached = cacheGet("zh_pin_" + p.id);
      if (cached) {
        try {
          pin = JSON.parse(cached);
        } catch {
          pin = null;
        }
      }
      if (!pin) throw e;
    }
    const info = pinMediaInfo(pin);
    const author = pin.author || {};
    const authorName = str(author.name) || "知乎用户";
    const authorHeadline = stripHtml(str(author.headline));
    const authorToken = str(author.url_token);
    const authorAvatar = normalizeUrl(str(author.avatar_url));
    const title = info.text.slice(0, 60) || "知乎想法";
    const likes = num(pin.like_count || pin.reaction_count);
    return {
      card: {
        id: "pin:" + p.id,
        work_id: "pin:" + p.id,
        title,
        content_kind: info.kind,
        poster_url: info.poster || authorAvatar,
        media: info.images.length > 0 ? info.images : undefined,
        remarks: [authorName, info.kind === "gallery" ? info.images.length + " 图" : "圈子"].filter(Boolean).join(" · "),
        description: info.text,
        actors: [authorName],
        directors: authorHeadline ? [authorHeadline] : undefined,
        avatar_url: authorAvatar || undefined,
        author_id: authorToken || str(author.id) || undefined,
        author_token: authorToken || undefined,
        playable: info.kind === "video",
      },
      images: info.images.length > 0 ? info.images : undefined,
      description: info.text,
      current_episode_count: 1,
      total_episode_count: 1,
      social: {
        author_id: authorToken || str(author.id) || undefined,
        author_name: authorName,
        author_avatar: authorAvatar || undefined,
        author_token: authorToken || undefined,
        time_text: fmtTime(num(pin.created || pin.updated)),
        likes,
        comments: num(pin.comment_count),
        shares: num(pin.repin_count),
      },
    };
  }

  throw new Error("不支持的知乎内容标识: " + variantId);
}

// ---------- Episodes / Reader TOC ----------

// favlistEpisodes is a 收藏夹 as something to read, its first 60 items the
// chapters: phones and TV open every card as a work, and have no page for a
// list (the desktop has one, browseCatalog's "favlist:<id>").
async function favlistEpisodes(favlist: string): Promise<EpisodeItem[]> {
  const out: EpisodeItem[] = [];
  for (let page = 1; page <= 3; page++) {
    const res = await collectionPage(favlist.slice(8), page, 20);
    for (const c of res.cards) {
      out.push({ id: c.id, number: out.length + 1, title: c.title, token: c.id });
    }
    if (!res.has_more) break;
  }
  cacheSet("zh_eps_" + favlist, JSON.stringify(out));
  return out;
}

async function buildEpisodesList(variantId: string): Promise<EpisodeItem[]> {
  if (isLiveGuest()) {
    const p = resolveParsedIdLocal(variantId);
    if (p.kind === "question") {
      return [
        {
          id: "guest:" + p.id,
          number: 1,
          title: "热榜摘要（登录查看全部回答）",
          token: "guest:" + p.id,
        },
      ];
    }
    throwNeedLogin();
  }
  if (variantId.startsWith("favlist:")) return favlistEpisodes(variantId);
  const p = await resolveParsedId(variantId);

  if (p.kind === "question") {
    let answers = loadQuestionAnswers(p.id);
    if (!answers || answers.length === 0) {
      try {
        answers = await fetchAndCacheQuestionAnswers(p.id);
      } catch (e) {
        if (e instanceof ZhihuApiError && e.needLogin) {
          return [
            {
              id: "guest:" + p.id,
              number: 1,
              title: "热榜摘要（登录查看全部回答）",
              token: "guest:" + p.id,
            },
          ];
        }
        throw e;
      }
    }
    if (!answers.length) {
      return [
        {
          id: "guest:" + p.id,
          number: 1,
          title: "问题简介",
          token: "guest:" + p.id,
        },
      ];
    }
    return answers.map((a, idx) => ({
      id: "answer:" + a.id,
      number: idx + 1,
      title:
        a.authorName +
        (a.voteupCount > 0 ? " · " + fmtCount(a.voteupCount) + " 赞同" : ""),
      token: "answer:" + a.id,
    }));
  }

  if (p.kind === "answer") {
    let ans = loadCachedAnswer(p.id);
    if (!ans) {
      const raw = await fetchAnswerDetail(p.id);
      ans = toCachedAnswer(raw);
      if (ans) cacheSet("zh_ans_" + ans.id, JSON.stringify(ans));
    }
    const label = ans
      ? ans.authorName + (ans.voteupCount > 0 ? " · " + fmtCount(ans.voteupCount) + " 赞同" : "")
      : "知乎回答";
    return [{ id: "answer:" + p.id, number: 1, title: label, token: "answer:" + p.id }];
  }

  if (p.kind === "article") {
    return [{ id: "article:" + p.id, number: 1, title: "专栏正文", token: "article:" + p.id }];
  }

  if (p.kind === "pin") {
    return [{ id: "pin:" + p.id, number: 1, title: "想法正文", token: "pin:" + p.id }];
  }

  if (p.kind === "zvideo") {
    return [{ id: "zvideo:" + p.id, number: 1, title: "播放视频", token: "zvideo:" + p.id }];
  }

  if (p.kind === "video") {
    return [{ id: "video:" + p.id, number: 1, title: "播放视频", token: "video:" + p.id }];
  }

  return [];
}

export async function episodes(variantId: string, offset: number, limit: number): Promise<any> {
  const all = await buildEpisodesList(variantId);
  const start = Math.max(0, offset || 0);
  const size = limit && limit > 0 ? limit : all.length || 1;
  const slice = all.slice(start, start + size);
  return {
    episodes: slice,
    offset: start,
    limit: size,
    total_count: all.length,
    has_more: start + slice.length < all.length,
  };
}

export async function allEpisodes(variantId: string): Promise<EpisodeItem[]> {
  return buildEpisodesList(variantId);
}

// ---------- Reader Chapters ----------

function buildAnswerChapter(ans: CachedAnswer): {
  title: string;
  paragraphs: string[];
  images: ChapterImage[];
} {
  const parsed = htmlToChapter(ans.contentHtml || ans.excerpt || "");
  const paragraphs: string[] = [];
  const images: ChapterImage[] = [];
  for (const im of parsed.images) {
    images.push({ ...im });
  }
  for (const para of parsed.paragraphs) {
    paragraphs.push(para);
  }
  if (paragraphs.length === 0) {
    paragraphs.push(ans.excerpt || "（该回答暂无文字内容）");
  }
  if (ans.createdTime > 0) {
    const ts = fmtFullTimestamp(ans.createdTime);
    if (ts) paragraphs.push("发布于 " + ts);
  }
  return {
    title: ans.authorName + (ans.voteupCount > 0 ? " · " + fmtCount(ans.voteupCount) + " 赞同" : ""),
    paragraphs,
    images,
  };
}

export async function readChapter(bookId: string, itemId: string): Promise<any> {
  if (bookId.startsWith("favlist:") && !isLiveGuest()) {
    const kept = cacheGet("zh_eps_" + bookId);
    const eps: EpisodeItem[] = kept ? JSON.parse(kept) : await favlistEpisodes(bookId);
    if (!eps.length) throw new Error("这个收藏夹里还没有内容");
    const index = Math.max(0, eps.findIndex((e) => e.id === itemId));
    return {
      ...(await readChapter(eps[index].id, "")),
      book_id: bookId,
      item_id: eps[index].id,
      index,
      total: eps.length,
      prev_id: eps[index - 1]?.id,
      next_id: eps[index + 1]?.id,
    };
  }
  const p = isLiveGuest() ? resolveParsedIdLocal(bookId) : await resolveParsedId(bookId);
  if (isLiveGuest() && p.kind !== "question") {
    throwNeedLogin();
  }
  const saved = loadReadRecord(bookId);
  let targetItem = str(itemId);
  let resumeParagraph = 0;
  let progressAt = 0;

  if (!targetItem && saved && saved.item_id) {
    targetItem = saved.item_id;
    resumeParagraph = saved.paragraph || 0;
    progressAt = saved.updated_at || 0;
  } else if (saved && targetItem && saved.item_id === targetItem) {
    resumeParagraph = saved.paragraph || 0;
    progressAt = saved.updated_at || 0;
  }

  if (p.kind === "question") {
    const eps = await buildEpisodesList(p.canonical);
    let idx = 0;
    if (targetItem) {
      const found = eps.findIndex((e) => e.id === targetItem || e.token === targetItem);
      if (found >= 0) idx = found;
    }
    const curEp = eps[idx] || { id: "guest:" + p.id, title: "热榜摘要", token: "guest:" + p.id };
    const prevId = idx > 0 ? eps[idx - 1].id : "";
    const nextId = idx + 1 < eps.length ? eps[idx + 1].id : "";

    if (curEp.id.startsWith("guest:")) {
      const hot = loadHotItem(p.id);
      const paragraphs: string[] = [];
      if (hot?.excerpt) paragraphs.push(hot.excerpt);
      paragraphs.push(AUTH_REQUIRED_MSG + "。登录后将自动加载该问题下的完整高赞回答与评论。");
      const images: ChapterImage[] = [];
      if (hot?.image) {
        const imgIdx = paragraphs.length;
        paragraphs.push("");
        images.push({ index: imgIdx, url: hot.image });
      }
      return {
        book_id: bookId,
        item_id: curEp.id,
        title: hot?.title || "知乎热榜摘要",
        paragraphs,
        images: images.length ? images : undefined,
        notice: AUTH_REQUIRED_MSG,
        index: 0,
        total: 1,
      };
    }

    const ansId = curEp.id.startsWith("answer:") ? curEp.id.slice(7) : curEp.id;
    let ans = loadCachedAnswer(ansId);
    if (!ans || !ans.contentHtml) {
      const raw = await fetchAnswerDetail(ansId);
      ans = toCachedAnswer(raw, p.id);
      if (ans) cacheSet("zh_ans_" + ans.id, JSON.stringify(ans));
    }
    if (!ans) throw new Error("回答正文加载失败");
    const built = buildAnswerChapter(ans);
    const out: any = {
      book_id: bookId,
      item_id: curEp.id,
      title: built.title,
      paragraphs: built.paragraphs,
      index: idx,
      total: eps.length,
    };
    if (built.images.length) out.images = built.images;
    if (prevId) out.prev_id = prevId;
    if (nextId) out.next_id = nextId;
    if (resumeParagraph > 0) out.paragraph = resumeParagraph;
    if (progressAt > 0) out.progress_at = progressAt;
    return out;
  }

  if (p.kind === "answer") {
    let ans = loadCachedAnswer(p.id);
    if (!ans || !ans.contentHtml) {
      const raw = await fetchAnswerDetail(p.id);
      ans = toCachedAnswer(raw);
      if (ans) cacheSet("zh_ans_" + ans.id, JSON.stringify(ans));
    }
    if (!ans) throw new Error("回答正文加载失败");
    const built = buildAnswerChapter(ans);
    const out: any = {
      book_id: bookId,
      item_id: "answer:" + p.id,
      title: ans.questionTitle || built.title,
      paragraphs: built.paragraphs,
      index: 0,
      total: 1,
    };
    if (built.images.length) out.images = built.images;
    if (resumeParagraph > 0) out.paragraph = resumeParagraph;
    if (progressAt > 0) out.progress_at = progressAt;
    return out;
  }

  if (p.kind === "article") {
    let art: any = null;
    const cached = cacheGet("zh_art_" + p.id);
    if (cached) {
      try {
        art = JSON.parse(cached);
      } catch {
        art = null;
      }
    }
    if (!art || !art.content) {
      art = await fetchArticleDetail(p.id);
      cacheSet("zh_art_" + p.id, JSON.stringify(art));
    }
    const title = stripHtml(str(art.title)) || "知乎专栏文章";
    const parsed = htmlToChapter(str(art.content));
    const paragraphs: string[] = [];
    const images: ChapterImage[] = [];

    const cover = normalizeUrl(str(art.title_image || art.image_url));
    if (cover) {
      const coverIdx = paragraphs.length;
      paragraphs.push("");
      images.push({ index: coverIdx, url: cover });
    }

    const shift = paragraphs.length;
    for (const im of parsed.images) {
      images.push({ ...im, index: im.index + shift });
    }
    for (const para of parsed.paragraphs) {
      paragraphs.push(para);
    }
    if (paragraphs.length === 0) {
      paragraphs.push("（该专栏文章暂无文字内容）");
    }
    const artTs = num(art.created || art.updated);
    if (artTs > 0) {
      const tsStr = fmtFullTimestamp(artTs);
      if (tsStr) paragraphs.push("发布于 " + tsStr);
    }

    const out: any = {
      book_id: bookId,
      item_id: "article:" + p.id,
      title,
      paragraphs,
      index: 0,
      total: 1,
    };
    if (images.length) out.images = images;
    if (resumeParagraph > 0) out.paragraph = resumeParagraph;
    if (progressAt > 0) out.progress_at = progressAt;
    return out;
  }

  if (p.kind === "pin") {
    const pin = await fetchPinDetail(p.id);
    const info = pinMediaInfo(pin);
    const authorName = str(pin?.author?.name) || "知乎用户";
    const paragraphs: string[] = [];
    for (const line of info.text.split("\n")) {
      const t = line.trim();
      if (t) paragraphs.push(t);
    }
    const images: ChapterImage[] = [];
    for (const img of info.images) {
      const imgIdx = paragraphs.length;
      paragraphs.push("");
      const ratio = img.width && img.height ? Math.round((img.height / img.width) * 10000) / 10000 : undefined;
      images.push({ index: imgIdx, url: img.url, ratio });
    }
    const pinTs = num(pin.created || pin.updated);
    if (pinTs > 0) {
      const tsStr = fmtFullTimestamp(pinTs);
      if (tsStr) paragraphs.push("发布于 " + tsStr);
    }
    const out: any = {
      book_id: bookId,
      item_id: "pin:" + p.id,
      title: authorName + "的想法",
      paragraphs,
      index: 0,
      total: 1,
    };
    if (images.length) out.images = images;
    if (resumeParagraph > 0) out.paragraph = resumeParagraph;
    if (progressAt > 0) out.progress_at = progressAt;
    return out;
  }

  if (p.kind === "zvideo" || p.kind === "video") {
    const d = await detail(p.canonical);
    const paragraphs: string[] = [];
    if (d.card.remarks) paragraphs.push(d.card.remarks);
    if (d.description) paragraphs.push(d.description);
    const images: ChapterImage[] = [];
    if (d.card.poster_url) {
      const imgIdx = paragraphs.length;
      paragraphs.push("");
      images.push({ index: imgIdx, url: d.card.poster_url });
    }
    paragraphs.push("[视频] " + d.card.title + " (" + p.canonical + ")");
    const out: any = {
      book_id: bookId,
      item_id: p.canonical,
      title: d.card.title || "知乎视频",
      paragraphs,
      notice: "该条目为知乎视频，请在视频卡片或播放器中播放",
      index: 0,
      total: 1,
    };
    if (images.length) out.images = images;
    return out;
  }

  throw new Error("该内容暂不支持文本阅读: " + bookId);
}

export async function saveChapterProgress(
  bookId: string,
  itemId: string,
  paragraph: number,
  offset: number,
): Promise<void> {
  const bId = str(bookId);
  if (!bId) return;
  const prev = loadReadRecord(bId);
  const p = parseWorkId(bId);
  let title = prev?.title || "";
  let posterUrl = prev?.poster_url || "";
  if (!title && p.kind === "question") {
    const hot = loadHotItem(p.id);
    if (hot) {
      title = hot.title;
      posterUrl = hot.image;
    }
  }
  saveReadRecord({
    book_id: bId,
    item_id: str(itemId) || prev?.item_id || "",
    paragraph: Math.max(0, Math.floor(num(paragraph))),
    offset: Math.max(0, Math.floor(num(offset))),
    updated_at: host.nowMillis(),
    title,
    poster_url: posterUrl,
  });
}

// ---------- Video Resolution (ZVideo & Lens) ----------

function playlistToLines(playlist: any): LineOption[] {
  if (!playlist || typeof playlist !== "object") return [];
  const norm: Record<string, any> = {};
  for (const k of Object.keys(playlist)) {
    norm[k.toUpperCase()] = playlist[k];
  }
  const defs: Array<{ key: string; id: string; label: string; quality: string; weight: number }> = [
    { key: "FHD", id: "zhihu_fhd", label: "知乎 1080P 超清", quality: "1080P", weight: 100 },
    { key: "HD", id: "zhihu_hd", label: "知乎 720P 高清", quality: "720P", weight: 80 },
    { key: "SD", id: "zhihu_sd", label: "知乎 480P 标清", quality: "480P", weight: 60 },
    { key: "LD", id: "zhihu_ld", label: "知乎 360P 流畅", quality: "360P", weight: 40 },
  ];
  const lines: LineOption[] = [];
  for (const d of defs) {
    const entry = norm[d.key];
    const playUrl = str(entry?.play_url || entry?.url);
    if (!playUrl) continue;
    lines.push({
      id: d.id,
      provider_id: d.id,
      label: d.label,
      url: playUrl,
      url_kind: str(entry?.format).toLowerCase() === "m3u8" ? "hls" : "mp4",
      preference_weight: d.weight,
      quality: d.quality,
    });
  }
  return lines;
}

async function resolveVideoLines(episodeToken: string): Promise<{
  episodeId: string;
  displayName: string;
  lines: LineOption[];
}> {
  if (isLiveGuest()) throwNeedLogin();
  const p = await resolveParsedId(episodeToken);

  if (p.kind === "video") {
    const lens = await fetchLensVideo(p.id);
    const lines = playlistToLines(lens?.playlist);
    if (!lines.length) throw new Error("未解析到知乎视频播放地址 (" + p.id + ")");
    return {
      episodeId: "video:" + p.id,
      displayName: stripHtml(str(lens?.title)) || "知乎视频",
      lines,
    };
  }

  if (p.kind === "zvideo") {
    let zv: any = null;
    const cached = cacheGet("zh_zvid_" + p.id);
    if (cached) {
      try {
        zv = JSON.parse(cached);
      } catch {
        zv = null;
      }
    }
    if (!zv) {
      zv = await fetchZVideoDetail(p.id);
      cacheSet("zh_zvid_" + p.id, JSON.stringify(zv));
    }
    let lines = playlistToLines(zv?.video?.playlist);
    if (!lines.length && str(zv?.video?.video_id)) {
      const lens = await fetchLensVideo(str(zv.video.video_id));
      lines = playlistToLines(lens?.playlist);
    }
    if (!lines.length) throw new Error("未解析到知乎视频播放地址 (" + p.id + ")");
    return {
      episodeId: "zvideo:" + p.id,
      displayName: stripHtml(str(zv?.title)) || "知乎视频",
      lines,
    };
  }

  if (p.kind === "pin") {
    const pin = await fetchPinDetail(p.id);
    const info = pinMediaInfo(pin);
    if (!info.videoId) throw new Error("该想法不包含视频");
    const lens = await fetchLensVideo(info.videoId);
    const lines = playlistToLines(lens?.playlist);
    if (!lines.length) throw new Error("未解析到想法视频播放地址");
    return {
      episodeId: "pin:" + p.id,
      displayName: info.text.slice(0, 48) || "知乎想法视频",
      lines,
    };
  }

  throw new Error("该内容不是视频类型: " + episodeToken);
}

export async function resolveEpisode(episodeToken: string): Promise<any> {
  const res = await resolveVideoLines(episodeToken);
  return {
    episode_id: res.episodeId,
    episode_token: episodeToken,
    display_name: res.displayName,
    episode_number: 1,
    lines: res.lines,
  };
}

export async function resolvePlayable(
  episodeToken: string,
  preferredProviderId: string,
): Promise<any> {
  const res = await resolveVideoLines(episodeToken);
  const pref = str(preferredProviderId);
  const chosen =
    (pref ? res.lines.find((l) => l.provider_id === pref || l.id === pref) : null) ||
    res.lines[0];
  return {
    stream_url: chosen.url,
    url_kind: chosen.url_kind,
    provider_id: chosen.provider_id,
    label: chosen.label,
    headers: { Referer: ZHIHU_REFERER },
    episode_id: res.episodeId,
    episode_token: episodeToken,
    display_name: res.displayName,
    lines: res.lines,
  };
}

// ---------- Comments (comment_v5) ----------

async function resolveCommentTarget(
  workId: string,
): Promise<{ resourceType: CommentResourceType; id: string }> {
  const p = await resolveParsedId(workId);
  if (p.kind === "answer") return { resourceType: "answers", id: p.id };
  if (p.kind === "article") return { resourceType: "articles", id: p.id };
  if (p.kind === "zvideo") return { resourceType: "zvideos", id: p.id };
  if (p.kind === "pin") return { resourceType: "pins", id: p.id };
  if (p.kind === "question") {
    let answers = loadQuestionAnswers(p.id);
    if (!answers || !answers.length) {
      answers = await fetchAndCacheQuestionAnswers(p.id);
    }
    if (answers.length > 0) {
      return { resourceType: "answers", id: answers[0].id };
    }
    throw new Error("该问题暂无可查看的回答评论");
  }
  throw new Error("暂不支持该类型的评论: " + workId);
}

function readTagAttr(tag: string, name: string): string {
  const re = new RegExp(
    "(?:^|\\s)" + name + "\\s*=\\s*(?:\"([^\"]*)\"|'([^']*)'|([^\\s\"'=<>`]+))",
    "i",
  );
  const m = re.exec(tag);
  return m ? (m[1] ?? m[2] ?? m[3] ?? "").trim() : "";
}

function isDirectZhihuImageUrl(u: string): boolean {
  if (!u) return false;
  return (
    /\.(?:jpe?g|png|webp|gif)(?:[?#]|$)/i.test(u) ||
    /\/\/[^/]*zhimg\.com\/v2-/i.test(u)
  );
}

function extractCommentMedia(rawHtml: string, rawComment?: any): { html: string; images: string[] } {
  const images: string[] = [];
  const seen: Record<string, boolean> = {};
  const addImg = (candidate: string): boolean => {
    const u = normalizeUrl(candidate);
    if (!u || !/^https?:\/\//i.test(u)) return false;
    if (!seen[u]) {
      seen[u] = true;
      images.push(u);
    }
    return true;
  };

  const pickImgTagUrl = (imgTag: string): string => {
    const attrs = ["data-original", "data-actualsrc", "data-lazy-src", "data-src", "src"];
    for (const a of attrs) {
      const v = normalizeUrl(readTagAttr(imgTag, a));
      if (v && /^https?:\/\//i.test(v)) return v;
    }
    return "";
  };

  let cleaned = rawHtml.replace(
    /<a\b([^>]*)>([\s\S]*?)<\/a>/gi,
    (full: string, attrs: string, inner: string) => {
      const cls = readTagAttr(attrs, "class");
      const href = normalizeUrl(readTagAttr(attrs, "href"));
      const orig = normalizeUrl(readTagAttr(attrs, "data-original"));
      const innerImg = /<img\b[^>]*>/i.exec(inner);
      const innerUrl = innerImg ? pickImgTagUrl(innerImg[0]) : "";
      const labelText = stripHtml(inner);
      const isMediaLabel =
        !labelText ||
        /^\[?(?:查看图片|图片|表情|动画表情)\]?$/.test(labelText);
      const isMediaAnchor =
        /comment_img|comment_sticker/i.test(cls) ||
        Boolean(innerUrl) ||
        (isMediaLabel && isDirectZhihuImageUrl(orig || href));
      if (!isMediaAnchor) {
        return full;
      }
      addImg(innerUrl || orig || href);
      return "";
    },
  );

  cleaned = cleaned.replace(/<img\b[^>]*>/gi, (imgTag: string) => {
    const u = pickImgTagUrl(imgTag);
    if (u) {
      addImg(u);
      return "";
    }
    return "";
  });

  if (rawComment && typeof rawComment === "object") {
    const extras = [
      rawComment.content_picture,
      rawComment.picture,
      rawComment.sticker,
      ...(Array.isArray(rawComment.images) ? rawComment.images : []),
      ...(Array.isArray(rawComment.pictures) ? rawComment.pictures : []),
    ];
    for (const ex of extras) {
      if (!ex) continue;
      if (typeof ex === "string") {
        addImg(ex);
      } else if (typeof ex === "object") {
        addImg(
          str(
            ex.original_url ||
              ex.watermark_url ||
              ex.image_url ||
              ex.url ||
              ex.thumbnail,
          ),
        );
      }
    }
  }

  if (images.length > 0) {
    cleaned = cleaned.replace(/\[(?:查看图片|图片)\]/g, "");
  }

  return { html: cleaned, images };
}

function mapZhihuComment(c: any): CommentItem | null {
  if (!c || typeof c !== "object") return null;
  const id = str(c.id);
  if (!id) return null;
  const author = c.author || {};
  let location = "";
  const tags: any[] = Array.isArray(c.comment_tag) ? c.comment_tag : [];
  for (const tag of tags) {
    if (str(tag?.type) === "ip_info" && str(tag?.text)) {
      location = str(tag.text);
      break;
    }
  }
  const media = extractCommentMedia(str(c.content), c);
  const out: CommentItem = {
    id,
    author: str(author.name) || "知乎用户",
    avatar: normalizeUrl(str(author.avatar_url)) || undefined,
    text: stripHtml(media.html),
    time_text: fmtTime(num(c.created_time)),
    location: location || undefined,
    like_count: num(c.like_count) || undefined,
    liked: c.liked === true || undefined,
    reply_count: num(c.child_comment_count) || undefined,
    pinned: c.top === true || c.is_author_top === true || undefined,
    is_author: c.is_author === true || undefined,
    images: media.images.length > 0 ? media.images : undefined,
    author_id: str(author.url_token || author.id) || undefined,
    author_token: str(author.url_token) || undefined,
  };
  const childList: any[] = Array.isArray(c.child_comments) ? c.child_comments : [];
  if (childList.length > 0) {
    const replies: CommentReplyItem[] = [];
    for (const sc of childList) {
      const mapped = mapZhihuComment(sc);
      if (!mapped) continue;
      replies.push({
        ...mapped,
        reply_to: str(sc?.reply_to_author?.name) || undefined,
      });
    }
    if (replies.length > 0) {
      out.replies = replies;
      out.reply_cursor = str(c.child_comment_next_offset) || undefined;
      out.reply_has_more = num(c.child_comment_count) > replies.length;
    }
  }
  return out;
}

export async function comments(
  workId: string,
  cursor: string,
  rootCommentId: string,
  replyCursor: string,
): Promise<any> {
  if (isLiveGuest()) throwNeedLogin();
  if (str(rootCommentId)) {
    const res = await fetchChildComments(str(rootCommentId), str(replyCursor), 10);
    const list: any[] = Array.isArray(res?.data) ? res.data : [];
    const replies: CommentReplyItem[] = [];
    for (const sc of list) {
      const mapped = mapZhihuComment(sc);
      if (!mapped) continue;
      replies.push({
        ...mapped,
        reply_to: str(sc?.reply_to_author?.name) || undefined,
      });
    }
    const nextOff = extractUrlQueryParam(str(res?.paging?.next), "offset");
    return {
      comments: [],
      root_id: str(rootCommentId),
      replies,
      reply_cursor: res?.paging?.is_end === true ? "" : nextOff,
      reply_has_more: res?.paging?.is_end !== true && Boolean(nextOff),
    };
  }

  const target = await resolveCommentTarget(workId);
  const rawCur = str(cursor);
  let orderBy: "score" | "ts" = "score";
  let reqOffset = rawCur;
  if (rawCur === "order:ts") {
    orderBy = "ts";
    reqOffset = "";
  } else if (rawCur.startsWith("order:ts:")) {
    orderBy = "ts";
    reqOffset = rawCur.slice(9);
  }
  const res = await fetchRootComments(target.resourceType, target.id, reqOffset, 10, orderBy);
  const list: any[] = Array.isArray(res?.data) ? res.data : [];
  const items: CommentItem[] = [];
  for (const c of list) {
    const mapped = mapZhihuComment(c);
    if (mapped) items.push(mapped);
  }
  const nextOff = extractUrlQueryParam(str(res?.paging?.next), "offset");
  const outCursor =
    res?.paging?.is_end === true || !nextOff
      ? ""
      : orderBy === "ts"
        ? "order:ts:" + nextOff
        : nextOff;
  return {
    comments: items,
    cursor: outCursor,
    has_more: res?.paging?.is_end !== true && Boolean(nextOff),
  };
}

export async function postComment(
  workId: string,
  text: string,
  targetCommentId: string,
): Promise<CommentItem> {
  if (isLiveGuest()) throwNeedLogin();
  const content = str(text);
  if (!content) throw new Error("评论内容不能为空");
  if (!hasZc0()) throw new Error(AUTH_REQUIRED_MSG);
  const target = await resolveCommentTarget(workId);
  const res = await postCommentV5(target.resourceType, target.id, content, str(targetCommentId));
  const mapped = mapZhihuComment(res?.data || res);
  if (mapped) return mapped;
  return {
    id: str(res?.id || host.nowMillis()),
    author: "我",
    text: content,
    time_text: "刚刚",
  };
}

// ---------- Interactions ----------

export async function interact(workId: string, action: string, on: boolean): Promise<void> {
  if (isLiveGuest()) throwNeedLogin();
  if (!hasZc0()) throw new Error(AUTH_REQUIRED_MSG);
  const act = str(action).toLowerCase();

  if (act === "follow") {
    let token = "";
    if (workId.startsWith("user:")) {
      const parts = workId.slice(5).split(":");
      token = str(parts[1] || parts[0]);
    } else {
      const d = await detail(workId);
      token = str(d.social?.author_token || d.card.author_token || d.card.author_id);
    }
    if (!token) throw new Error("未找到要关注的答主信息");
    await apiInteractFollow(token, on);
    return;
  }

  if (act === "like" && workId.startsWith("comment:")) {
    const cid = str(workId.slice(8));
    if (!cid) throw new Error("缺少评论标识");
    await apiInteractCommentLike(cid, on);
    return;
  }

  const target = await resolveCommentTarget(workId);
  const singular: "answer" | "article" | "zvideo" | "pin" =
    target.resourceType === "answers"
      ? "answer"
      : target.resourceType === "articles"
        ? "article"
        : target.resourceType === "zvideos"
          ? "zvideo"
          : "pin";

  if (act === "like") {
    await apiInteractVote(singular, target.id, on);
    return;
  }
  if (act === "collect") {
    await apiInteractCollect(singular, target.id, on);
    return;
  }
  throw new Error("知乎暂不支持的互动操作: " + action);
}

// ---------- User Profile ----------

export async function userProfile(userId: string): Promise<any> {
  if (isLiveGuest()) throwNeedLogin();
  let token = str(userId);
  if (token.startsWith("user:")) {
    const parts = token.slice(5).split(":");
    token = str(parts[1] || parts[0]);
  }
  if (!token) throw new Error("缺少知乎用户标识");
  const m = await fetchMemberProfile(token);
  const descParts = [stripHtml(str(m.headline)), stripHtml(str(m.description))].filter(Boolean);
  return {
    id: str(m.url_token || m.id || token),
    name: str(m.name) || token,
    avatar: normalizeUrl(str(m.avatar_url)),
    red_id: "",
    location: str(m.ip_info).replace(/^IP\s*属地[：:]?\s*/i, ""),
    desc: descParts.join(" · "),
    follows: num(m.following_count),
    fans: num(m.follower_count),
    liked: num(m.voteup_count),
    following: m.is_following === true,
  };
}

// ---------- Emojis / Stickers ----------

const KV_EMOJIS_REMOTE = "zh_emojis_remote_v1";
const EMOJI_CACHE_TTL_MS = 24 * 3600 * 1000;

export async function emojis(): Promise<Record<string, string>> {
  const out: Record<string, string> = { ...ZHIHU_DEFAULT_EMOJIS };
  if (!hasZc0() || isTestOverride()) {
    return out;
  }
  try {
    const cachedRaw = host.kvGet(KV_EMOJIS_REMOTE);
    if (cachedRaw) {
      const hit = JSON.parse(cachedRaw);
      if (hit && num(hit.at) > 0 && host.nowMillis() - num(hit.at) < EMOJI_CACHE_TTL_MS && hit.map && typeof hit.map === "object") {
        for (const k of Object.keys(hit.map)) {
          const u = normalizeUrl(str(hit.map[k]));
          if (k && u && !out[k]) out[k] = u;
        }
        return out;
      }
    }
  } catch {
    // ignore bad cache
  }
  try {
    const groupsRes = await zhihuRequest<any>("/api/v4/me/sticker-groups");
    const groups: any[] = Array.isArray(groupsRes?.data)
      ? groupsRes.data
      : Array.isArray(groupsRes?.sticker_groups)
        ? groupsRes.sticker_groups
        : Array.isArray(groupsRes)
          ? groupsRes
          : [];
    const remoteMap: Record<string, string> = {};
    const collectStickers = (list: any[]) => {
      for (const s of list) {
        if (!s || typeof s !== "object") continue;
        const placeholder = str(s.placeholder);
        const imgUrl = normalizeUrl(str(s.static_image_url || s.dynamic_image_url));
        if (placeholder && imgUrl) {
          remoteMap[placeholder] = imgUrl;
          if (!out[placeholder]) out[placeholder] = imgUrl;
        }
      }
    };
    for (const g of groups) {
      if (!g || typeof g !== "object") continue;
      if (Array.isArray(g.stickers)) {
        collectStickers(g.stickers);
      }
      const gid = str(g.id);
      if (!gid) continue;
      try {
        const det = await zhihuRequest<any>(
          "/api/v4/sticker-groups/" + encodeURIComponent(gid) + "?business=message",
        );
        const stickers: any[] = Array.isArray(det?.stickers)
          ? det.stickers
          : Array.isArray(det?.data?.stickers)
            ? det.data.stickers
            : Array.isArray(det?.data)
              ? det.data
              : [];
        collectStickers(stickers);
      } catch {
        // best effort per group
      }
    }
    try {
      host.kvSet(KV_EMOJIS_REMOTE, JSON.stringify({ at: host.nowMillis(), map: remoteMap }));
    } catch {
      // ignore kv write error
    }
  } catch {
    // silently ignore remote sticker fetch failures
  }
  return out;
}

// ---------- Auth & QR ----------

export async function authStatus(): Promise<any> {
  return apiAuthStatus();
}

export function importCookie(raw: string): void {
  importCookieRaw(raw);
}

export function logout(): void {
  clearSession();
}

export async function qrStart(): Promise<any> {
  return apiQrStart();
}

export async function qrPoll(sessionId: string): Promise<any> {
  return apiQrPoll(sessionId);
}

// ---------- Declarative Settings (CapSettings) ----------

export function settingsSchema(): any {
  return zhihuSettingsSchema();
}

export function callAction(actionId: string, payload?: Record<string, string>): any {
  const res = zhihuCallAction(actionId, payload);
  if (res && res.reload) {
    resetQuestionNextIfSettingsChanged();
  }
  return res;
}

// Test exports for direct unit verification
export { encryptZse96Payload, buildZse96Headers, parseZhihuJSON, htmlToChapter };
