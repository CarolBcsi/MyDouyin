// plugin.ts — Twitter / X（MyTwitter）官方插件入口。
// 实现 MyDouyin 瀑布流社交插件契约：channels / homeFeed / browseCatalog /
// shortDramaFeed / detail / episodes / allEpisodes / resolveEpisode /
// resolveLine / resolvePlayable / comments / postComment / interact /
// userProfile / authStatus / importCookie / logout。

import {
  UA, X_REFERER,
  NormalizedLinkCard, NormalizedTranslation, NormalizedTweet, NormalizedQuotedTweet, NormalizedUser, ReplyThread, TimelineResult, TweetDetailResult,
  trimStr, isNumericID, kvGet, kvSet,
  getSession, importCookie as apiImportCookie, logoutSession,
  invalidateCaches, getCachedTweet, cacheDetailComments, getCachedDetailComments,
  clearCachedDetailComments, lookupRestId, lookupScreenName, rememberUser,
  formatDurationMs,
  fetchHomeTimeline, fetchFollowingTimeline, fetchTrendingTimeline,
  fetchGuestTopicTimeline, fetchGuestMix, fetchSearchTimeline, fetchBookmarksTimeline,
  fetchUserTweets, fetchUserMediaTimeline, fetchUserLikes, fetchTweetDetail, fetchTweetByRestId,
  fetchUserByScreenName, fetchUserByRestId, fetchViewer,
  mutateFavorite, mutateRetweet, mutateBookmark, mutateCreatePost, mutateCreateReply, mutateFriendship,
  translateTweet, translateProfile,
} from "./api";

// ---------- 契约类型（与 internal/plugin/types.go 对齐） ----------

export interface PostTranslation {
  text?: string;
  source_lang?: string;
  provider?: string;
}

export interface LinkCard {
  kind?: string;
  url?: string;
  domain?: string;
  title?: string;
  description?: string;
  image_url?: string;
  image_aspect?: number;
}

export interface QuotedPost {
  id: string;
  author_id?: string;
  author_token?: string;
  author_name?: string;
  author_handle?: string;
  author_avatar?: string;
  author_verified?: string;
  author_avatar_square?: boolean;
  time_text?: string;
  text?: string;
  poster_url?: string;
  poster_aspect?: number;
  playable?: boolean;
  translation?: PostTranslation;
  translatable?: boolean;
}

export interface CatalogCard {
  id: string;
  work_id?: string;
  title: string;
  content_kind?: string;
  genres?: string[];
  actors?: string[];
  poster_url?: string;
  remarks?: string;
  description?: string;
  heat_value?: number;
  playable?: boolean;
  poster_aspect?: number;
  avatar_url?: string;
  author_id?: string;
  author_token?: string;
  author_handle?: string;
  author_verified?: string;
  author_avatar_square?: boolean;
  reposted_by?: string;
  reply_to?: string;
  pinned?: boolean;
  link_card?: LinkCard;
  time_text?: string;
  media?: GalleryImage[];
  social?: NoteSocial;
  quoted?: QuotedPost;
  translation?: PostTranslation;
  translatable?: boolean;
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

export interface NoteUser {
  id: string;
  name: string;
  token?: string;
}

export interface NoteSocial {
  author_id?: string;
  author_name?: string;
  author_handle?: string;
  author_avatar?: string;
  author_verified?: string;
  author_avatar_square?: boolean;
  author_token?: string;
  at_users?: NoteUser[];
  time_text?: string;
  location?: string;
  tags?: string[];
  likes?: number;
  collects?: number;
  comments?: number;
  shares?: number;
  views?: number;
  liked?: boolean;
  collected?: boolean;
  reposted?: boolean;
  following?: boolean;
}

export interface GalleryImage {
  url: string;
  width?: number;
  height?: number;
}

export interface WorkDetail {
  card: CatalogCard;
  images?: GalleryImage[];
  description?: string;
  translation?: PostTranslation;
  current_episode_count?: number;
  total_episode_count?: number;
  episode_progress_text?: string;
  variants?: Array<{ id: string; title: string; remarks?: string }>;
  social?: NoteSocial;
}

export interface EpisodeItem {
  id: string;
  number: number;
  title: string;
  token: string;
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
  backup_urls?: string[];
  preference_weight?: number;
  quality?: string;
}

export interface EpisodeResolve {
  episode_id: string;
  episode_token: string;
  display_name?: string;
  episode_number?: number;
  lines: LineOption[];
}

export interface ResolvedStream {
  stream_url: string;
  url_kind: string;
  provider_id?: string;
  label?: string;
  headers?: Record<string, string>;
  lines: LineOption[];
}

export interface ShortDramaItem {
  card: CatalogCard;
  playback_entry: {
    episode_id: string;
    token: string;
    display_name?: string;
    episode_number?: number;
  };
}

export interface ShortDramaFeed {
  items: ShortDramaItem[];
  next_cursor?: string;
  has_more?: boolean;
}

export interface CommentItem {
  id: string;
  author: string;
  author_handle?: string;
  author_verified?: string;
  author_avatar_square?: boolean;
  avatar?: string;
  text: string;
  time_text?: string;
  like_count?: number;
  liked?: boolean;
  reply_count?: number;
  is_author?: boolean;
  images?: string[];
  author_id?: string;
  author_token?: string;
  at_users?: NoteUser[];
  translation?: PostTranslation;
  translatable?: boolean;
  card?: CatalogCard;
  replies?: CommentReplyItem[];
  reply_cursor?: string;
  reply_has_more?: boolean;
}

export interface CommentReplyItem extends CommentItem {
  reply_to?: string;
}

export interface CommentsPage {
  comments: CommentItem[];
  cursor?: string;
  has_more?: boolean;
  root_id?: string;
  replies?: CommentReplyItem[];
  reply_cursor?: string;
  reply_has_more?: boolean;
}

export interface UserProfile {
  id: string;
  name: string;
  avatar?: string;
  banner?: string;
  red_id?: string;
  verified?: string;
  avatar_square?: boolean;
  location?: string;
  desc?: string;
  bio_translation?: PostTranslation;
  bio_translatable?: boolean;
  follows?: number;
  fans?: number;
  liked?: number;
  posts?: number;
  following?: boolean;
}

export interface AuthInfo {
  signed_in: boolean;
  is_guest?: boolean;
  user_id?: string;
  nickname?: string;
  avatar?: string;
}

// ---------- 频道定义 ----------

const HOME_CHANNEL = {
  id: "home",
  title: "主页",
  kind: "grid",
  filters: [
    {
      key: "category",
      label: "频道",
      options: [
        { value: "home", label: "为你推荐" },
        { value: "following", label: "正在关注" },
      ],
    },
  ],
};

const EXPLORE_CHANNEL = {
  id: "explore",
  title: "探索",
  kind: "grid",
  filters: [
    {
      key: "category",
      label: "频道",
      options: [
        { value: "trending", label: "热门" },
        { value: "AI", label: "AI" },
        { value: "Technology", label: "科技" },
        { value: "News", label: "资讯" },
        { value: "Gaming", label: "游戏" },
        { value: "Sports", label: "体育" },
        { value: "Music", label: "音乐" },
      ],
    },
  ],
};

const VIDEO_CHANNEL = {
  id: "video",
  title: "视频",
  kind: "short_feed",
};

const BOOKMARKS_CHANNEL = {
  id: "bookmarks",
  title: "书签",
  kind: "grid",
};

const ME_CHANNEL = {
  id: "me",
  title: "个人资料",
  kind: "grid",
  filters: [
    {
      key: "category",
      label: "栏目",
      options: [
        { value: "posts", label: "帖子" },
        { value: "replies", label: "回复" },
        { value: "media", label: "媒体" },
        { value: "likes", label: "喜欢" },
      ],
    },
  ],
};

const LOGIN_REQUIRED_FEED_MSG = "请先登录 X (Twitter) 账号后再查看关注与书签";

// ---------- 领域对象 → 契约映射 ----------

function fmtTime(ms: number): string {
  if (!ms || ms <= 0) return "";
  const d = new Date(ms);
  const diffSec = Math.floor((Date.now() - ms) / 1000);
  if (diffSec >= 0 && diffSec < 60) return "刚刚";
  if (diffSec >= 60 && diffSec < 3600) return `${Math.floor(diffSec / 60)} 分钟前`;
  if (diffSec >= 3600 && diffSec < 86400) return `${Math.floor(diffSec / 3600)} 小时前`;
  const diffDays = Math.floor(diffSec / 86400);
  if (diffDays >= 1 && diffDays < 7) return `${diffDays} 天前`;
  const yyyy = d.getFullYear();
  const mm = String(d.getMonth() + 1).padStart(2, "0");
  const dd = String(d.getDate()).padStart(2, "0");
  return `${yyyy}-${mm}-${dd}`;
}

function authorDisplayName(author: NormalizedUser): string {
  return author.name || (author.screenName ? `@${author.screenName}` : "X 用户");
}

function authorHandle(author: NormalizedUser): string | undefined {
  return author.screenName ? `@${author.screenName}` : undefined;
}

function linkCardToContract(lc?: NormalizedLinkCard): LinkCard | undefined {
  if (!lc) return undefined;
  return {
    kind: lc.kind || undefined,
    url: lc.url || undefined,
    domain: lc.domain || undefined,
    title: lc.title || undefined,
    description: lc.description || undefined,
    image_url: lc.imageUrl || undefined,
    image_aspect: lc.imageUrl ? lc.imageAspect || 1.0 : undefined,
  };
}

function tweetToSocial(t: NormalizedTweet): NoteSocial {
  return {
    author_id: t.author.screenName || t.author.restId || undefined,
    author_token: t.author.restId || undefined,
    author_name: authorDisplayName(t.author),
    author_handle: authorHandle(t.author),
    author_avatar: t.author.avatar || undefined,
    author_verified: t.author.verified || undefined,
    author_avatar_square: t.author.avatarSquare || undefined,
    time_text: fmtTime(t.createdAtMs) || undefined,
    tags: t.hashtags.length ? t.hashtags : undefined,
    likes: t.likes || undefined,
    collects: t.bookmarks || undefined,
    comments: t.replies || undefined,
    shares: t.retweets || undefined,
    views: t.views || undefined,
    liked: t.favorited || undefined,
    collected: t.bookmarked || undefined,
    reposted: t.retweeted || undefined,
    following: t.author.following || undefined,
    at_users: t.mentions.length
      ? t.mentions.map((m) => ({ id: m.id, name: m.name, token: m.token || undefined }))
      : undefined,
  };
}

function translationToContract(tr?: NormalizedTranslation): PostTranslation | undefined {
  if (!tr || !tr.text) return undefined;
  return {
    text: tr.text,
    source_lang: tr.sourceLang || undefined,
    provider: tr.provider || undefined,
  };
}

function quotedToContract(q?: NormalizedQuotedTweet): QuotedPost | undefined {
  if (!q || !q.id) return undefined;
  return {
    id: q.id,
    author_id: q.author.screenName || q.author.restId || undefined,
    author_token: q.author.restId || undefined,
    author_name: authorDisplayName(q.author),
    author_handle: authorHandle(q.author),
    author_avatar: q.author.avatar || undefined,
    author_verified: q.author.verified || undefined,
    author_avatar_square: q.author.avatarSquare || undefined,
    time_text: fmtTime(q.createdAtMs) || undefined,
    text: q.fullText || undefined,
    poster_url: q.posterUrl || undefined,
    poster_aspect: q.posterUrl ? q.posterAspect || 1.0 : undefined,
    playable: q.playable || undefined,
    translation: translationToContract(q.translation),
    translatable: q.translatable || undefined,
  };
}

// 回复的是谁；接着自己的帖子往下写的不算。
function replyTo(t: NormalizedTweet): string | undefined {
  const to = t.inReplyToScreenName;
  return to && to.toLowerCase() !== t.author.screenName.toLowerCase() ? `@${to}` : undefined;
}

function tweetToCard(t: NormalizedTweet): CatalogCard {
  const actorName = authorDisplayName(t.author);
  let remarks = "";
  if (t.playable) {
    remarks = t.isGif ? "GIF" : formatDurationMs(t.durationMs) || "视频";
  } else if (t.photos.length > 1) {
    remarks = `${t.photos.length} 图`;
  }
  const media: GalleryImage[] | undefined = t.photos.length
    ? t.photos.slice(0, 4).map((p) => ({
        url: p.thumbUrl || p.url,
        width: p.width || undefined,
        height: p.height || undefined,
      }))
    : undefined;

  const card: CatalogCard = {
    id: t.id,
    work_id: t.id,
    title: t.title,
    content_kind: t.playable ? "" : "gallery",
    genres: t.hashtags.length ? t.hashtags.slice(0, 6) : undefined,
    actors: actorName ? [actorName] : undefined,
    poster_url: t.posterUrl || "",
    remarks: remarks || undefined,
    description: t.fullText || undefined,
    heat_value: t.likes || undefined,
    playable: t.playable,
    poster_aspect: t.posterAspect || 1.0,
    avatar_url: t.author.avatar || undefined,
    author_id: t.author.screenName || t.author.restId || undefined,
    author_token: t.author.restId || undefined,
    author_handle: authorHandle(t.author),
    author_verified: t.author.verified || undefined,
    author_avatar_square: t.author.avatarSquare || undefined,
    reposted_by: t.repostedBy || undefined,
    reply_to: replyTo(t),
    pinned: t.pinned || undefined,
    link_card: linkCardToContract(t.linkCard),
    time_text: fmtTime(t.createdAtMs) || undefined,
    media,
    social: tweetToSocial(t),
    quoted: quotedToContract(t.quoted),
    translation: translationToContract(t.translation),
    translatable: t.translatable || undefined,
  };
  return card;
}

function tweetToComment(t: NormalizedTweet, focalAuthorRestId?: string): CommentItem {
  const images = t.photos.length ? t.photos.map((p) => p.thumbUrl || p.url) : undefined;
  return {
    id: t.id,
    author: authorDisplayName(t.author),
    author_handle: authorHandle(t.author),
    author_verified: t.author.verified || undefined,
    author_avatar_square: t.author.avatarSquare || undefined,
    avatar: t.author.avatar || undefined,
    text: t.fullText || t.title,
    time_text: fmtTime(t.createdAtMs) || undefined,
    like_count: t.likes || undefined,
    liked: t.favorited || undefined,
    reply_count: t.replies || undefined,
    is_author: Boolean(focalAuthorRestId && t.author.restId && t.author.restId === focalAuthorRestId) || undefined,
    images,
    author_id: t.author.screenName || t.author.restId || undefined,
    author_token: t.author.restId || undefined,
    at_users: t.mentions.length
      ? t.mentions.map((m) => ({ id: m.id, name: m.name, token: m.token || undefined }))
      : undefined,
    translation: translationToContract(t.translation),
    translatable: t.translatable || undefined,
    card: tweetToCard(t),
  };
}

function threadToComment(th: ReplyThread, focalAuthorRestId?: string): CommentItem {
  const root = tweetToComment(th.root, focalAuthorRestId);
  if (th.replies.length > 0) {
    root.replies = th.replies.map((r) => ({
      ...tweetToComment(r, focalAuthorRestId),
      reply_to: replyTo(r),
    }));
  }
  if (th.replyCursor) {
    root.reply_cursor = th.replyCursor;
    root.reply_has_more = th.replyHasMore;
  }
  return root;
}

function videoLinesOf(t: NormalizedTweet): LineOption[] {
  const lines: LineOption[] = [];
  for (let i = 0; i < t.videoVariants.length; i++) {
    const v = t.videoVariants[i];
    lines.push({
      id: v.id,
      provider_id: v.id,
      label: v.label,
      url: v.url,
      url_kind: v.urlKind,
      quality: v.quality,
      preference_weight: v.urlKind === "mp4" ? Math.max(20, 100 - i * 10) : 10,
    });
  }
  return lines;
}

async function resolveTweet(tweetID: string): Promise<NormalizedTweet | null> {
  const cached = getCachedTweet(tweetID);
  if (cached) return cached;
  try {
    const det = await fetchTweetDetail(tweetID);
    if (det.focal) {
      cacheDetailComments(tweetID, det);
      return det.focal;
    }
  } catch { /* fallback to TweetResultByRestId */ }
  try {
    const byId = await fetchTweetByRestId(tweetID);
    if (byId) return byId;
  } catch { /* ignore */ }
  return null;
}

// ---------- 游标分页（整数 page ↔ GraphQL cursor） ----------

function cursorKey(feedKey: string, page: number): string {
  return `tw_cur:${feedKey}:${page}`;
}

async function pagedTimeline(
  feedKey: string,
  page: number,
  fetcher: (cursor: string) => Promise<TimelineResult>,
): Promise<TimelineResult> {
  const cursor = page > 1 ? kvGet(cursorKey(feedKey, page)) : "";
  if (page > 1 && !cursor) {
    return { tweets: [], nextCursor: "" };
  }
  const res = await fetcher(cursor);
  if (res.nextCursor) {
    kvSet(cursorKey(feedKey, page + 1), res.nextCursor);
  }
  return res;
}

// ---------- 插件导出 Hooks ----------

export async function channels(): Promise<any[]> {
  const list: any[] = [HOME_CHANNEL, EXPLORE_CHANNEL, VIDEO_CHANNEL];
  if (getSession().signedIn) {
    list.push(BOOKMARKS_CHANNEL, ME_CHANNEL);
  }
  return list;
}

export async function homeFeed(cursor: string): Promise<HomeFeed> {
  const signedIn = getSession().signedIn;
  let res: TimelineResult;
  if (signedIn) {
    res = await fetchHomeTimeline(cursor);
    if (!cursor && res.tweets.length === 0) {
      res = await fetchTrendingTimeline("");
    }
  } else {
    res = await fetchGuestMix("home", cursor);
  }
  const cards = res.tweets.map(tweetToCard);
  return {
    sections: cards.length
      ? [{ id: signedIn ? "home" : "trending", title: signedIn ? "推荐" : "热门", cards }]
      : [],
    next_cursor: res.nextCursor || undefined,
    has_more: Boolean(res.nextCursor && cards.length > 0),
  };
}

const USER_LIST_PREFIXES = ["user_replies:", "user_media:", "user_likes:", "user:"] as const;

function stripUserPrefix(raw: string): { prefix: string; rest: string } {
  for (const p of USER_LIST_PREFIXES) {
    if (raw.startsWith(p)) return { prefix: p, rest: raw.slice(p.length) };
  }
  return { prefix: "", rest: raw };
}

function parseUserSpec(raw: string): { screenName: string; restId: string } {
  let s = trimStr(raw);
  const { prefix, rest } = stripUserPrefix(s);
  if (prefix) {
    const colon = rest.indexOf(":");
    const idPart = (colon >= 0 ? rest.slice(0, colon) : rest).replace(/^@/, "").trim();
    const tokenPart = (colon >= 0 ? rest.slice(colon + 1) : "").trim();
    let screenName = "";
    let restId = "";
    if (isNumericID(tokenPart)) restId = tokenPart;
    if (isNumericID(idPart)) {
      if (!restId) restId = idPart;
      screenName = lookupScreenName(idPart);
    } else if (idPart) {
      screenName = idPart;
      if (!restId) restId = lookupRestId(idPart);
    }
    return { screenName, restId };
  }
  s = s.replace(/^@/, "").trim();
  if (isNumericID(s)) {
    return { screenName: lookupScreenName(s), restId: s };
  }
  return { screenName: s, restId: lookupRestId(s) };
}

export async function browseCatalog(q: BrowseQuery): Promise<BrowsePage> {
  const query = trimStr(q?.query);
  const kind = trimStr(q?.kind);
  const page = Math.max(1, q?.page || 1);
  const list = trimStr(q?.filters?.list);
  const signedIn = getSession().signedIn;

  // 1. 用户主页推文列表（user: / user_replies: / user_media: / user_likes:）
  const { prefix: userPrefix } = stripUserPrefix(list);
  if (!query && userPrefix) {
    let { screenName, restId } = parseUserSpec(list);
    if (userPrefix === "user_likes:") {
      if (!signedIn) throw new Error(LOGIN_REQUIRED_FEED_MSG);
      if (!restId && screenName) {
        const u = await fetchUserByScreenName(screenName).catch(() => null);
        if (u?.restId) restId = u.restId;
      }
      if (!restId) return { cards: [], page, has_more: false };
      const feedKey = `user_likes:${restId}`;
      const res = await pagedTimeline(feedKey, page, (cur) => fetchUserLikes(restId, cur));
      const cards = res.tweets.map(tweetToCard);
      return { cards, page, has_more: Boolean(res.nextCursor && res.tweets.length > 0) };
    }

    if (!screenName && restId) {
      const u = await fetchUserByRestId(restId).catch(() => null);
      if (u?.screenName) screenName = u.screenName;
    }
    if (!screenName) return { cards: [], page, has_more: false };

    if (userPrefix === "user_replies:") {
      const feedKey = `user_replies:${screenName.toLowerCase()}:${signedIn ? "auth" : "guest"}`;
      const res = await pagedTimeline(feedKey, page, (cur) =>
        signedIn
          ? fetchSearchTimeline(`from:${screenName} filter:replies`, "Latest", cur)
          : fetchGuestTopicTimeline(screenName, cur),
      );
      const cards = res.tweets.map(tweetToCard);
      return { cards, page, has_more: Boolean(res.nextCursor && res.tweets.length > 0) };
    }

    if (userPrefix === "user_media:") {
      const feedKey = `user_media:${screenName.toLowerCase()}:${signedIn ? "auth" : "guest"}`;
      const res = await pagedTimeline(feedKey, page, (cur) =>
        signedIn ? fetchUserMediaTimeline(screenName, cur) : fetchGuestTopicTimeline(screenName, cur),
      );
      const tweets = signedIn
        ? res.tweets
        : res.tweets.filter((t) => t.playable || t.photos.length > 0);
      const cards = tweets.map(tweetToCard);
      return { cards, page, has_more: Boolean(res.nextCursor && res.tweets.length > 0) };
    }

    const feedKey = `user:${screenName.toLowerCase()}:${signedIn ? "auth" : "guest"}`;
    const res = await pagedTimeline(feedKey, page, (cur) =>
      signedIn ? fetchUserTweets(screenName, cur) : fetchGuestTopicTimeline(screenName, cur),
    );
    const cards = res.tweets.map(tweetToCard);
    return { cards, page, has_more: Boolean(res.nextCursor && res.tweets.length > 0) };
  }

  // 1b. 个人资料频道（kind === "me"，支持 posts / replies / media / likes 分栏）
  if (!query && !list && kind === "me") {
    if (!signedIn) throw new Error(LOGIN_REQUIRED_FEED_MSG);
    const cat = trimStr(q?.filters?.category) || "posts";
    let screenName = kvGet("tw_viewer_sn");
    let restId = kvGet("tw_viewer_rid");
    if (!screenName || (cat === "likes" && !restId)) {
      const viewer = await fetchViewer();
      screenName = viewer?.screenName || screenName;
      restId = viewer?.restId || restId;
    }
    if (cat === "likes") {
      if (!restId && screenName) {
        const u = await fetchUserByScreenName(screenName).catch(() => null);
        if (u?.restId) restId = u.restId;
      }
      if (!restId) return { cards: [], page, has_more: false };
      const res = await pagedTimeline(`me:likes:${restId}`, page, (cur) => fetchUserLikes(restId, cur));
      const cards = res.tweets.map(tweetToCard);
      return { cards, page, has_more: Boolean(res.nextCursor && res.tweets.length > 0) };
    }
    if (!screenName) return { cards: [], page, has_more: false };
    if (cat === "replies") {
      const res = await pagedTimeline(`me:replies:${screenName.toLowerCase()}`, page, (cur) =>
        fetchSearchTimeline(`from:${screenName} filter:replies`, "Latest", cur),
      );
      const cards = res.tweets.map(tweetToCard);
      return { cards, page, has_more: Boolean(res.nextCursor && res.tweets.length > 0) };
    }
    if (cat === "media") {
      const res = await pagedTimeline(`me:media:${screenName.toLowerCase()}`, page, (cur) =>
        fetchUserMediaTimeline(screenName, cur),
      );
      const cards = res.tweets.map(tweetToCard);
      return { cards, page, has_more: Boolean(res.nextCursor && res.tweets.length > 0) };
    }
    const feedKey = `me:${screenName.toLowerCase()}`;
    const res = await pagedTimeline(feedKey, page, (cur) => fetchUserTweets(screenName, cur));
    const cards = res.tweets.map(tweetToCard);
    return { cards, page, has_more: Boolean(res.nextCursor && res.tweets.length > 0) };
  }

  // 2. 搜索（含 sort / note_type 筛选）
  if (query) {
    const sort = trimStr(q?.sort) || "Top";
    const noteType = trimStr(q?.filters?.note_type);
    const feedKey = `search:${signedIn ? "auth" : "guest"}:${sort}:${noteType}:${query}`;
    const res = await pagedTimeline(feedKey, page, (cur) => {
      if (signedIn) {
        let rawQuery = query;
        if (noteType === "video" && !/filter:videos/i.test(rawQuery)) {
          rawQuery = `${rawQuery} filter:videos`;
        }
        return fetchSearchTimeline(rawQuery, sort, cur);
      }
      const tag = query.startsWith("@")
        ? query.slice(1).trim()
        : query.replace(/^#/, "").trim();
      return fetchGuestTopicTimeline(tag || query, cur);
    });
    let cards = res.tweets.map(tweetToCard);
    if (noteType === "video") cards = cards.filter((c) => c.playable === true);
    else if (noteType === "image") cards = cards.filter((c) => c.content_kind === "gallery");
    return { cards, page, has_more: Boolean(res.nextCursor && res.tweets.length > 0) };
  }

  // 3. 视频频道（kind === "video"）
  if (kind === "video") {
    const feedKey = `video:${signedIn ? "auth" : "guest"}`;
    let res = await pagedTimeline(feedKey, page, (cur) =>
      signedIn ? fetchSearchTimeline("filter:videos", "Top", cur) : fetchGuestMix("video", cur, (t) => t.playable),
    );
    let cards = res.tweets.map(tweetToCard).filter((c) => c.playable === true);
    if (signedIn && page === 1 && cards.length === 0) {
      const fb = await fetchTrendingTimeline("").catch(() => ({ tweets: [], nextCursor: "" }));
      cards = fb.tweets.map(tweetToCard).filter((c) => c.playable === true);
      if (fb.nextCursor) {
        kvSet(cursorKey(feedKey, 2), fb.nextCursor);
        res = fb;
      }
    }
    return { cards, page, has_more: Boolean(res.nextCursor && cards.length > 0) };
  }

  // 4. 书签频道（kind === "bookmarks"）
  if (kind === "bookmarks") {
    if (!signedIn) throw new Error(LOGIN_REQUIRED_FEED_MSG);
    const res = await pagedTimeline("cat:bookmarks", page, (cur) => fetchBookmarksTimeline(cur));
    const cards = res.tweets.map(tweetToCard);
    return { cards, page, has_more: Boolean(res.nextCursor && cards.length > 0) };
  }

  // 5. 主页 / 探索频道分类筛选（home / following / trending / bookmarks / 话题）
  const defaultCat = kind === "explore" ? "trending" : "home";
  const cat = trimStr(q?.filters?.category) || defaultCat;
  if (cat === "following") {
    if (!signedIn) throw new Error(LOGIN_REQUIRED_FEED_MSG);
    const res = await pagedTimeline("cat:following", page, (cur) => fetchFollowingTimeline(cur));
    const cards = res.tweets.map(tweetToCard);
    return { cards, page, has_more: Boolean(res.nextCursor && cards.length > 0) };
  }
  if (cat === "bookmarks") {
    if (!signedIn) throw new Error(LOGIN_REQUIRED_FEED_MSG);
    const res = await pagedTimeline("cat:bookmarks", page, (cur) => fetchBookmarksTimeline(cur));
    const cards = res.tweets.map(tweetToCard);
    return { cards, page, has_more: Boolean(res.nextCursor && cards.length > 0) };
  }
  if (cat === "trending") {
    const res = await pagedTimeline("cat:trending", page, (cur) => fetchTrendingTimeline(cur));
    const cards = res.tweets.map(tweetToCard);
    return { cards, page, has_more: Boolean(res.nextCursor && cards.length > 0) };
  }
  if (cat === "home") {
    const feedKey = `cat:home:${signedIn ? "auth" : "guest"}`;
    let res = await pagedTimeline(feedKey, page, (cur) =>
      signedIn ? fetchHomeTimeline(cur) : fetchGuestMix("home", cur),
    );
    if (signedIn && page === 1 && res.tweets.length === 0) {
      res = await fetchTrendingTimeline("");
      if (res.nextCursor) kvSet(cursorKey(feedKey, 2), res.nextCursor);
    }
    const cards = res.tweets.map(tweetToCard);
    return { cards, page, has_more: Boolean(res.nextCursor && cards.length > 0) };
  }

  // 话题频道（AI / Technology / News / Gaming / Sports / Music 等）
  const feedKey = `cat:topic:${signedIn ? "auth" : "guest"}:${cat}`;
  const res = await pagedTimeline(feedKey, page, (cur) =>
    signedIn ? fetchSearchTimeline(cat, "Top", cur) : fetchGuestTopicTimeline(cat, cur),
  );
  const cards = res.tweets.map(tweetToCard);
  return { cards, page, has_more: Boolean(res.nextCursor && cards.length > 0) };
}

export async function shortDramaFeed(_sort: string, cursor: string, limit: number): Promise<ShortDramaFeed> {
  const signedIn = getSession().signedIn;
  let res = signedIn
    ? await fetchSearchTimeline("filter:videos", "Top", cursor)
    : await fetchGuestMix("video", cursor, (t) => t.playable);
  let playableTweets = res.tweets.filter((t) => t.playable);
  if (signedIn && !cursor && playableTweets.length === 0) {
    const fb = await fetchTrendingTimeline("").catch(() => ({ tweets: [], nextCursor: "" }));
    playableTweets = fb.tweets.filter((t) => t.playable);
    res = fb;
  }
  const items: ShortDramaItem[] = playableTweets.slice(0, Math.max(1, limit || 20)).map((t) => {
    const card = tweetToCard(t);
    return {
      card,
      playback_entry: {
        episode_id: t.id,
        token: t.id,
        display_name: card.title,
        episode_number: 1,
      },
    };
  });
  return {
    items,
    next_cursor: res.nextCursor || undefined,
    has_more: Boolean(res.nextCursor && items.length > 0),
  };
}

export async function detail(variantID: string): Promise<WorkDetail> {
  const id = trimStr(variantID);
  if (!id) throw new Error("twitter: 推文 ID 不能为空");

  let tweet: NormalizedTweet | null = null;
  let detRes: TweetDetailResult | null = null;
  try {
    detRes = await fetchTweetDetail(id);
    if (detRes.focal) {
      tweet = detRes.focal;
      cacheDetailComments(id, detRes);
    }
  } catch { /* fallback below */ }

  if (!tweet) {
    tweet = await fetchTweetByRestId(id).catch(() => null);
  }
  if (!tweet) {
    tweet = getCachedTweet(id);
  }
  if (!tweet) {
    throw new Error("twitter: 推文不存在或暂不可访问");
  }

  const card = tweetToCard(tweet);
  const out: WorkDetail = {
    card,
    description: tweet.fullText || undefined,
    translation: translationToContract(tweet.translation),
    social: tweetToSocial(tweet),
  };

  if (tweet.playable) {
    out.current_episode_count = 1;
    out.total_episode_count = 1;
    out.episode_progress_text = tweet.isGif ? "GIF" : formatDurationMs(tweet.durationMs) || undefined;
    out.variants = [
      {
        id: "video",
        title: tweet.isGif ? "GIF" : "视频",
        remarks: tweet.videoVariants[0]?.label || "原画",
      },
    ];
  } else {
    out.images = tweet.photos.map((p) => ({
      url: p.url,
      width: p.width || undefined,
      height: p.height || undefined,
    }));
  }
  return out;
}

export async function episodes(variantID: string, offset: number, limit: number): Promise<EpisodePage> {
  const id = trimStr(variantID);
  const tweet = await resolveTweet(id);
  if (!tweet || !tweet.playable) {
    return { episodes: [], offset, limit, total_count: 0, has_more: false };
  }
  return {
    episodes: offset === 0 ? [{ id: tweet.id, number: 1, title: "正片", token: tweet.id }] : [],
    offset,
    limit,
    total_count: 1,
    has_more: false,
  };
}

export async function allEpisodes(variantID: string): Promise<EpisodeItem[]> {
  const id = trimStr(variantID);
  const tweet = await resolveTweet(id);
  if (!tweet || !tweet.playable) return [];
  return [{ id: tweet.id, number: 1, title: "正片", token: tweet.id }];
}

export async function resolveEpisode(token: string): Promise<EpisodeResolve> {
  const id = trimStr(token);
  const tweet = await resolveTweet(id);
  if (!tweet) throw new Error("twitter: 推文不存在或暂不可访问");
  const lines = videoLinesOf(tweet);
  if (!lines.length) throw new Error("twitter: 该推文不包含可播放的视频流");
  return {
    episode_id: tweet.id,
    episode_token: tweet.id,
    display_name: tweet.title,
    episode_number: 1,
    lines,
  };
}

export async function resolveLine(ticket: string): Promise<LineOption> {
  const ep = await resolveEpisode(ticket);
  return ep.lines[0];
}

export async function resolvePlayable(token: string, preferredProviderID: string): Promise<ResolvedStream> {
  const ep = await resolveEpisode(token);
  const pref = trimStr(preferredProviderID);
  const pick = (pref && ep.lines.find((l) => l.provider_id === pref)) || ep.lines[0];
  return {
    stream_url: pick.url,
    url_kind: pick.url_kind,
    provider_id: pick.provider_id,
    label: pick.label,
    lines: ep.lines,
    headers: {
      Referer: X_REFERER,
      "User-Agent": UA,
    },
  };
}

export async function comments(
  workID: string,
  cursor: string,
  rootCommentID: string,
  replyCursor: string,
): Promise<CommentsPage> {
  const rootID = trimStr(rootCommentID);
  if (rootID) {
    const res = await fetchTweetDetail(rootID, trimStr(replyCursor));
    const focalAuthor = res.focal?.author.restId || getCachedTweet(trimStr(workID))?.author.restId;
    const replies: CommentReplyItem[] = [];
    for (const th of res.threads) {
      const items = [th.root, ...th.replies];
      for (const item of items) {
        replies.push({
          ...tweetToComment(item, focalAuthor),
          reply_to: replyTo(item),
        });
      }
    }
    return {
      comments: [],
      root_id: rootID,
      replies,
      reply_cursor: res.nextCursor || undefined,
      reply_has_more: Boolean(res.nextCursor && replies.length > 0),
    };
  }

  const wid = trimStr(workID);
  const cur = trimStr(cursor);
  let res: TweetDetailResult | null = null;
  if (!cur) {
    res = getCachedDetailComments(wid);
  }
  if (!res) {
    res = await fetchTweetDetail(wid, cur);
    if (!cur) cacheDetailComments(wid, res);
  }
  const focalAuthor = res.focal?.author.restId || getCachedTweet(wid)?.author.restId;
  const items = res.threads.map((th) => threadToComment(th, focalAuthor));
  return {
    comments: items,
    cursor: res.nextCursor || undefined,
    has_more: Boolean(res.nextCursor && items.length > 0),
  };
}

export async function postComment(
  workIDOrInput: string | { work_id?: string; text?: string; target_comment_id?: string },
  textArg?: string,
  targetCommentIDArg?: string,
): Promise<CommentItem> {
  if (!getSession().signedIn) {
    throw new Error("请先登录 X (Twitter) 账号后再发表推文或回复");
  }
  let workID = "";
  let text = "";
  let targetCommentID = "";
  if (workIDOrInput && typeof workIDOrInput === "object") {
    workID = trimStr(workIDOrInput.work_id);
    text = trimStr(workIDOrInput.text);
    targetCommentID = trimStr(workIDOrInput.target_comment_id);
  } else {
    workID = trimStr(workIDOrInput);
    text = trimStr(textArg);
    targetCommentID = trimStr(targetCommentIDArg);
  }
  if (!text) throw new Error("内容不能为空");
  const replyToId = targetCommentID || workID;

  const created = replyToId
    ? await mutateCreateReply(replyToId, text)
    : await mutateCreatePost(text);
  if (workID) clearCachedDetailComments(workID);
  if (created) {
    return tweetToComment(created);
  }
  return {
    id: "",
    author: "我",
    text,
    time_text: "刚刚",
  };
}

export async function interact(workID: string, action: string, on: boolean): Promise<void> {
  if (!getSession().signedIn) {
    throw new Error("请先登录 X (Twitter) 账号后再进行点赞、转发、收藏或关注");
  }
  const wid = trimStr(workID);
  switch (trimStr(action)) {
    case "like":
      await mutateFavorite(wid, on);
      break;
    case "repost":
      await mutateRetweet(wid, on);
      break;
    case "collect":
      await mutateBookmark(wid, on);
      break;
    case "follow": {
      let restId = "";
      let screenName = "";
      if (wid.startsWith("user:")) {
        const parsed = parseUserSpec(wid);
        restId = parsed.restId;
        screenName = parsed.screenName;
        if (!restId && screenName) {
          const u = await fetchUserByScreenName(screenName).catch(() => null);
          if (u?.restId) restId = u.restId;
        }
      } else {
        const tweet = await resolveTweet(wid);
        if (!tweet) throw new Error("twitter: 找不到推文作者");
        restId = tweet.author.restId;
        screenName = tweet.author.screenName;
      }
      await mutateFriendship({ restId, screenName }, on);
      break;
    }
    default:
      throw new Error("twitter: 不支持的互动操作 " + action);
  }
  invalidateCaches();
}

export async function userProfile(userID: string): Promise<UserProfile> {
  const rawID = trimStr(userID);
  let user: NormalizedUser | null = null;
  if (!rawID || rawID.toLowerCase() === "me") {
    if (!getSession().signedIn) {
      throw new Error("请先登录 X (Twitter) 账号后再查看个人资料");
    }
    let viewerSn = kvGet("tw_viewer_sn");
    let viewer: NormalizedUser | null = null;
    if (!viewerSn) {
      viewer = await fetchViewer();
      viewerSn = viewer?.screenName || "";
    }
    if (viewerSn) {
      user = await fetchUserByScreenName(viewerSn).catch(() => null);
    }
    if (!user) {
      user = viewer || (await fetchViewer());
    }
  } else {
    const { screenName, restId } = parseUserSpec(rawID);
    if (screenName) {
      user = await fetchUserByScreenName(screenName).catch(() => null);
    }
    if (!user && restId) {
      user = await fetchUserByRestId(restId).catch(() => null);
    }
  }
  if (!user) {
    throw new Error("twitter: 未找到该用户主页");
  }
  rememberUser(user.screenName, user.restId);
  return {
    id: user.screenName || user.restId,
    name: user.name || user.screenName || "X 用户",
    avatar: user.avatar || undefined,
    banner: user.banner || undefined,
    red_id: user.screenName ? `@${user.screenName}` : undefined,
    verified: user.verified || undefined,
    avatar_square: user.avatarSquare || undefined,
    location: user.location || undefined,
    desc: user.bio || undefined,
    bio_translation: translationToContract(user.bioTranslation),
    bio_translatable: user.bioTranslatable || undefined,
    follows: user.followingCount || undefined,
    fans: user.followers || undefined,
    posts: user.tweetsCount || undefined,
    following: user.following || undefined,
  };
}

export async function translate(targetID: string, destLang?: string): Promise<PostTranslation> {
  const raw = trimStr(targetID);
  if (!raw) throw new Error("twitter: 翻译目标 ID 不能为空");
  const lang = trimStr(destLang);
  if (raw.startsWith("profile:")) {
    let { screenName, restId } = parseUserSpec(raw.slice("profile:".length));
    if (!restId && screenName) {
      const u = await fetchUserByScreenName(screenName).catch(() => null);
      if (u?.restId) restId = u.restId;
    }
    if (!restId) {
      throw new Error("twitter: 未找到该用户，无法翻译简介");
    }
    const tr = await translateProfile(restId, lang);
    return {
      text: tr.text,
      source_lang: tr.sourceLang || undefined,
      provider: tr.provider || undefined,
    };
  }
  const tr = await translateTweet(raw, lang);
  return {
    text: tr.text,
    source_lang: tr.sourceLang || undefined,
    provider: tr.provider || undefined,
  };
}

export async function authStatus(): Promise<AuthInfo> {
  if (!getSession().signedIn) {
    return { signed_in: false, is_guest: true };
  }
  const viewer = await fetchViewer();
  if (!viewer) {
    return { signed_in: false, is_guest: true };
  }
  return {
    signed_in: true,
    user_id: viewer.screenName || viewer.restId || undefined,
    nickname: viewer.name || (viewer.screenName ? `@${viewer.screenName}` : undefined),
    avatar: viewer.avatar || undefined,
  };
}

export async function importCookie(raw: string): Promise<void> {
  apiImportCookie(raw);
}

export function logout(): void {
  logoutSession();
}
