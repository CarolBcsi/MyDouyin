// plugin.ts — Reddit (MyReddit) 官方插件入口。
// 实现 MyDouyin 时间线社区插件契约：channels / homeFeed / browseCatalog / suggest /
// shortDramaFeed / detail / episodes / allEpisodes / resolveEpisode / resolveLine /
// resolvePlayable / comments / postComment / interact / userProfile / authStatus /
// importCookie / logout / settingsSchema / callAction。

import {
  ApiError,
  WEB_UA,
  REDDIT_REFERER,
  NormalizedCommentThread,
  NormalizedPost,
  NormalizedReply,
  NormalizedUserCommentCard,
  kvGet,
  kvSet,
  trimStr,
  formatDurationSec,
  fmtRelativeTime,
  formatSubscriberCount,
  extractBarePostId,
  ensurePostFullname,
  ensureCommentFullname,
  extractBareCommentId,
  normalizeSubredditName,
  isValidSubredditName,
  getSession,
  importCookie as apiImportCookie,
  logoutSession,
  invalidateCaches,
  getCachedPost,
  updateCachedPostInteraction,
  clearCachedComments,
  cacheReplyBucket,
  getCachedReplyBucket,
  savePageCursor,
  loadPageCursor,
  getShowNsfw,
  setShowNsfw,
  getFavoriteSubs,
  setFavoriteSubs,
  getOAuthToken,
  setOAuthToken,
  fetchMe,
  getViewerUsername,
  fetchListing,
  loadPostAndComments,
  fillKnownAvatars,
  fetchAvatars,
  fetchMoreChildren,
  fetchSubredditSuggest,
  fetchUserAbout,
  fetchSubredditAbout,
  mutateVote,
  mutateSave,
  mutateSubscribe,
  mutateComment,
} from "./api";
import { fetchRecommended } from "./home";

// ---------- 契约类型（与 internal/plugin/types.go 对齐） ----------

export interface CardBadge {
  text?: string;
  color?: string;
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
  author_name?: string;
  author_handle?: string;
  time_text?: string;
  text?: string;
  poster_url?: string;
  poster_aspect?: number;
  playable?: boolean;
}

export interface GalleryImage {
  url: string;
  width?: number;
  height?: number;
}

export interface NoteSocial {
  author_id?: string;
  author_name?: string;
  author_handle?: string;
  author_avatar?: string;
  time_text?: string;
  likes?: number;
  comments?: number;
  shares?: number;
  liked?: boolean;
  collected?: boolean;
}

export interface CatalogCard {
  id: string;
  work_id?: string;
  title: string;
  content_kind?: string;
  area?: string;
  actors?: string[];
  poster_url?: string;
  remarks?: string;
  description?: string;
  heat_value?: number;
  playable?: boolean;
  poster_aspect?: number;
  avatar_url?: string;
  author_id?: string;
  author_handle?: string;
  reply_to?: string;
  pinned?: boolean;
  badges?: CardBadge[];
  link_card?: LinkCard;
  time_text?: string;
  media?: GalleryImage[];
  social?: NoteSocial;
  quoted?: QuotedPost;
}

export interface FeedSection {
  id: string;
  title: string;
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
}

export interface WorkDetail {
  card: CatalogCard;
  images?: GalleryImage[];
  description?: string;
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
  author_id?: string;
  author_handle?: string;
  author_fullname?: string; // 只供插件自己查头像
  avatar?: string;
  images?: string[];
  text: string;
  time_text?: string;
  like_count?: number;
  liked?: boolean;
  reply_count?: number;
  pinned?: boolean;
  is_author?: boolean;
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
  avatars_cursor?: string;
  avatars?: Record<string, string>;
}

export interface UserProfile {
  id: string;
  name: string;
  avatar?: string;
  banner?: string;
  red_id?: string;
  desc?: string;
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

// 没有「最新」：Reddit 的风控对插件一律拦截这个排序。
const HOME_CHANNEL = {
  id: "home",
  title: "首页",
  kind: "grid",
  filters: [
    {
      key: "category",
      label: "排序",
      options: [
        { value: "best", label: "推荐" },
        { value: "hot", label: "热门" },
        { value: "rising", label: "上升" },
      ],
    },
  ],
};

const POPULAR_CHANNEL = {
  id: "popular",
  title: "热门",
  kind: "grid",
  filters: [
    {
      key: "category",
      label: "排序",
      options: [
        { value: "hot", label: "热门" },
        { value: "top", label: "精华" },
        { value: "rising", label: "上升" },
      ],
    },
  ],
};

// 一个主题合看几个社区，写法同 reddit.com/r/a+b。
const DEFAULT_EXPLORE_OPTIONS = [
  { value: "all", label: "全站" },
  { value: "technology+gadgets+hardware+Futurology+science", label: "科技" },
  { value: "programming+webdev+ExperiencedDevs+Python+golang", label: "编程" },
  { value: "LocalLLaMA+OpenAI+ClaudeAI+singularity+StableDiffusion", label: "AI" },
  { value: "worldnews+news+geopolitics+UpliftingNews", label: "资讯" },
  { value: "gaming+Games+pcgaming+Steam+NintendoSwitch", label: "游戏" },
  { value: "movies+television+anime+netflix", label: "影视" },
  { value: "AskReddit+explainlikeimfive+NoStupidQuestions+askscience", label: "问答" },
];

const VIDEO_CHANNEL = {
  id: "video",
  title: "视频",
  kind: "short_feed",
};

const SAVED_CHANNEL = {
  id: "saved",
  title: "收藏",
  kind: "grid",
};

const ME_CHANNEL = {
  id: "me",
  title: "我的",
  kind: "grid",
  filters: [
    {
      key: "category",
      label: "栏目",
      options: [
        { value: "posts", label: "帖子" },
        { value: "replies", label: "评论" },
        { value: "media", label: "媒体" },
        { value: "likes", label: "已赞" },
      ],
    },
  ],
};

const LOGIN_REQUIRED_MSG = "请先登录 Reddit 账号后再查看收藏、个人内容或进行互动";
const PREVIEW_REPLY_LIMIT = 3;
const EXPAND_REPLY_PAGE = 20;

function buildExploreChannel() {
  const options = DEFAULT_EXPLORE_OPTIONS.map((o) => ({ ...o }));
  const seen: Record<string, boolean> = {};
  for (const opt of options) {
    seen[opt.value.toLowerCase()] = true;
  }
  for (const sub of getFavoriteSubs()) {
    const key = sub.toLowerCase();
    if (seen[key]) continue;
    seen[key] = true;
    options.push({ value: sub, label: `r/${sub}` });
  }
  return {
    id: "explore",
    title: "社区",
    kind: "grid",
    filters: [
      {
        key: "category",
        label: "社区",
        options,
      },
    ],
  };
}

// ---------- 领域对象 → 契约映射 ----------

function postToSocial(p: NormalizedPost): NoteSocial {
  return {
    author_id: p.author,
    author_name: p.author,
    author_handle: `u/${p.author}`,
    author_avatar: p.avatarUrl || undefined,
    time_text: fmtRelativeTime(p.createdUtcSec) || undefined,
    likes: p.score,
    liked: p.liked,
    comments: p.numComments,
    collected: p.saved,
    shares: p.numCrossposts || undefined,
  };
}

function postToCard(p: NormalizedPost): CatalogCard {
  const timeText = fmtRelativeTime(p.createdUtcSec);
  let remarks = "";
  if (p.playable) {
    remarks = p.isGif ? "GIF" : formatDurationSec(p.durationSec) || "视频";
  } else if (p.photos.length > 1) {
    remarks = `${p.photos.length} 图`;
  }

  const media: GalleryImage[] | undefined = p.photos.length
    ? p.photos.map((ph) => ({
        url: ph.url,
        width: ph.width || undefined,
        height: ph.height || undefined,
      }))
    : undefined;

  const linkCard: LinkCard | undefined = p.linkCard
    ? {
        kind: p.linkCard.kind,
        url: p.linkCard.url,
        domain: p.linkCard.domain,
        title: p.linkCard.title,
        description: p.linkCard.description,
        image_url: p.linkCard.imageUrl || undefined,
        image_aspect: p.linkCard.imageUrl ? p.linkCard.imageAspect || 1.0 : undefined,
      }
    : undefined;

  const quoted: QuotedPost | undefined = p.quoted
    ? {
        id: p.quoted.id,
        author_id: p.quoted.authorId,
        author_name: p.quoted.authorName,
        author_handle: p.quoted.authorHandle,
        text: p.quoted.text,
        poster_url: p.quoted.posterUrl || undefined,
        poster_aspect: p.quoted.posterUrl ? p.quoted.posterAspect || 1.0 : undefined,
        playable: p.quoted.playable || undefined,
        time_text: fmtRelativeTime(p.quoted.createdUtcSec) || undefined,
      }
    : undefined;

  return {
    id: p.id,
    work_id: p.id,
    title: p.title,
    content_kind: p.playable ? "" : "gallery",
    area: p.subreddit ? `r/${p.subreddit}` : undefined,
    actors: [p.author],
    poster_url: p.posterUrl || "",
    remarks: remarks || undefined,
    description: p.selftext, // 无正文时保持空字符串
    heat_value: p.score > 0 ? p.score : undefined,
    playable: p.playable,
    poster_aspect: p.posterUrl ? p.posterAspect || 1.0 : 1.0,
    avatar_url: p.avatarUrl || undefined,
    author_id: p.author,
    author_handle: `u/${p.author}`,
    pinned: p.pinned || undefined,
    badges: p.badges.length ? p.badges.map((b) => ({ text: b.text, color: b.color })) : undefined,
    link_card: linkCard,
    time_text: timeText || undefined,
    media,
    social: postToSocial(p),
    quoted,
  };
}

function userCommentToCard(c: NormalizedUserCommentCard): CatalogCard {
  const timeText = fmtRelativeTime(c.createdUtcSec);
  return {
    id: c.id,
    work_id: c.workId,
    title: c.linkTitle || (c.subreddit ? `评论于 r/${c.subreddit}` : "评论"),
    content_kind: "gallery",
    area: c.subreddit ? `r/${c.subreddit}` : undefined,
    actors: [c.author],
    poster_url: c.photos[0]?.url || "",
    media: c.photos.length ? c.photos : undefined,
    description: c.body,
    playable: false,
    poster_aspect: 1.0,
    author_id: c.author,
    author_handle: `u/${c.author}`,
    reply_to: c.subreddit ? `r/${c.subreddit}` : undefined,
    time_text: timeText || undefined,
    social: {
      author_id: c.author,
      author_name: c.author,
      author_handle: `u/${c.author}`,
      time_text: timeText || undefined,
      likes: c.score,
      liked: c.liked,
      collected: c.saved,
    },
  };
}

function replyToContract(r: NormalizedReply): CommentReplyItem {
  return {
    id: r.id,
    author: r.author,
    author_id: r.author,
    author_handle: `u/${r.author}`,
    author_fullname: r.authorFullname || undefined,
    images: r.images.length ? r.images : undefined,
    is_author: r.isAuthor || undefined,
    pinned: r.pinned || undefined,
    text: r.text,
    like_count: r.score,
    liked: r.liked,
    time_text: fmtRelativeTime(r.createdUtcSec) || undefined,
    reply_to: r.replyTo || undefined,
  };
}

function threadToComment(barePostId: string, th: NormalizedCommentThread): CommentItem {
  const preview = th.replies.slice(0, PREVIEW_REPLY_LIMIT).map(replyToContract);
  const pending = th.replies.slice(PREVIEW_REPLY_LIMIT);
  const totalReplies = th.replies.length + th.moreCount;

  let replyCursor = "";
  const hasMore = pending.length > 0 || th.moreChildIds.length > 0;
  if (hasMore) {
    cacheReplyBucket(barePostId, th.id, {
      pending,
      moreIds: th.moreChildIds,
      rootAuthor: th.author,
    });
    const morePart = th.moreChildIds.length
      ? `more:${th.moreChildIds.slice(0, 100).join(",")}`
      : "";
    if (pending.length > 0) {
      replyCursor = morePart ? `cached:0|${morePart}` : "cached:0";
    } else {
      replyCursor = morePart;
    }
  }

  return {
    id: th.id,
    author: th.author,
    author_id: th.author,
    author_handle: `u/${th.author}`,
    author_fullname: th.authorFullname || undefined,
    images: th.images.length ? th.images : undefined,
    is_author: th.isAuthor || undefined,
    pinned: th.pinned || undefined,
    text: th.text,
    like_count: th.score,
    liked: th.liked,
    time_text: fmtRelativeTime(th.createdUtcSec) || undefined,
    replies: preview.length ? preview : undefined,
    reply_count: totalReplies || undefined,
    reply_has_more: hasMore || undefined,
    reply_cursor: replyCursor || undefined,
  };
}

function videoLinesOf(p: NormalizedPost): LineOption[] {
  return p.videoVariants.map((v) => ({
    id: v.id,
    provider_id: v.id,
    label: v.label,
    url: v.url,
    url_kind: v.urlKind,
    quality: v.quality,
    preference_weight: v.weight,
  }));
}

async function resolvePost(rawId: string): Promise<NormalizedPost | null> {
  const bare = extractBarePostId(rawId);
  if (!bare) return null;
  const cached = getCachedPost(bare);
  if (cached) return cached;
  return (await loadPostAndComments(bare)).post;
}

// ---------- 分页辅助 ----------

async function pagedListing(
  feedKey: string,
  page: number,
  path: string,
  params: Record<string, string> = {},
) {
  const after = page > 1 ? loadPageCursor(feedKey, page) : "";
  if (page > 1 && !after) {
    return { posts: [] as NormalizedPost[], commentCards: [] as NormalizedUserCommentCard[], after: "" };
  }
  // 首屏少取几条，早点显示。
  const reqParams = after ? { ...params, after } : { limit: "15", ...params };
  const res = await fetchListing(path, reqParams);
  if (res.after) {
    savePageCursor(feedKey, page + 1, res.after);
  }
  return res;
}

function normalizeSubSort(raw: string): string {
  switch (trimStr(raw).toLowerCase()) {
    case "new":
      return "new";
    case "top":
      return "top";
    case "rising":
      return "rising";
    default:
      return "hot";
  }
}

function normalizeHomeSort(raw: string): string {
  switch (trimStr(raw).toLowerCase()) {
    case "hot":
      return "hot";
    case "new":
      return "new";
    case "rising":
      return "rising";
    default:
      return "best";
  }
}

function normalizeSearchSort(raw: string): string {
  switch (trimStr(raw).toLowerCase()) {
    case "hot":
      return "hot";
    case "top":
      return "top";
    case "new":
    case "latest":
      return "new";
    default:
      return "relevance";
  }
}

function normalizeTimeRange(raw: string): string {
  switch (trimStr(raw).toLowerCase()) {
    case "hour":
    case "day":
    case "week":
    case "month":
    case "year":
      return trimStr(raw).toLowerCase();
    default:
      return "all";
  }
}

function parseUserListSpec(raw: string): { prefix: string; username: string } {
  const prefixes = ["user_replies:", "user_media:", "user_likes:", "user:"];
  for (const p of prefixes) {
    if (raw.startsWith(p)) {
      const rest = raw.slice(p.length);
      const colon = rest.indexOf(":");
      const userPart = (colon >= 0 ? rest.slice(0, colon) : rest)
        .replace(/^\/?u\//i, "")
        .replace(/^@/, "")
        .trim();
      return { prefix: p, username: userPart };
    }
  }
  return { prefix: "", username: "" };
}

// 视频流先用搜索；搜索被拦或没有结果时改从热门里挑视频，游标加前缀，后续页接着翻热门。
const POPULAR_CURSOR = "popular:";

async function fetchVideoFeedListing(cursor: string) {
  const playable = (posts: NormalizedPost[]) => posts.filter((p) => p.playable && p.videoVariants.length > 0);
  if (!cursor.startsWith(POPULAR_CURSOR)) {
    try {
      const res = await fetchListing("/search.json", {
        q: "site:v.redd.it",
        sort: "hot",
        t: "week",
        include_over_18: getShowNsfw() ? "on" : "off",
        after: cursor,
      });
      const posts = playable(res.posts);
      if (cursor || posts.length > 0) return { posts, after: res.after };
    } catch (err) {
      if (cursor || !(err instanceof ApiError) || err.status !== 403) throw err;
    }
  }
  const res = await fetchListing("/r/popular/hot.json", {
    limit: "100",
    after: cursor.slice(POPULAR_CURSOR.length),
  });
  return { posts: playable(res.posts), after: res.after && POPULAR_CURSOR + res.after };
}

const HOME_FEED_CURSOR = "feed:";
const HOME_MIX_CURSOR = "mix:";
const HOME_MIN_COMMUNITIES = 3;
const KV_HOME_MIXED = "rd_home_mixed";

// 「推荐」是 reddit.com 首页的个性化推荐，与订阅无关。取不到时，以及其余排序，用 JSON 接口：
// 它只有订阅社区近一天的帖子，订阅少时几条就到底，各种排序也一个样。
// 这时与全站同一排序的帖子交替着排，并接着往下翻；订阅够多的首页保持原样。
// 混排的游标是 mix:<首页 after>:<全站 after>，首页到底后前者为空。
async function fetchHomeListing(sort: string, cursor: string) {
  const limit: Record<string, string> = cursor ? {} : { limit: "15" };
  const popular = (after: string) => fetchListing(`/r/popular/${sort}.json`, { ...limit, after });
  if (!getSession().signedIn) {
    return fetchListing(`/r/popular/${sort === "best" ? "hot" : sort}.json`, { ...limit, after: cursor });
  }
  if (sort === "best" && (!cursor || cursor.startsWith(HOME_FEED_CURSOR))) {
    const page = await fetchRecommended(cursor.slice(HOME_FEED_CURSOR.length)).catch((err) => {
      if (cursor) throw err;
      return null;
    });
    if (cursor || page?.posts.length) return { posts: page!.posts, after: page!.after && HOME_FEED_CURSOR + page!.after };
  }
  const mixing = cursor.startsWith(HOME_MIX_CURSOR);
  const [homeAfter, popularAfter] = mixing ? cursor.slice(HOME_MIX_CURSOR.length).split(":") : [cursor, ""];

  // 上次混排过，这次多半还要，两边同时取。
  const early = mixing || (!cursor && kvGet(KV_HOME_MIXED) === "1") ? popular(popularAfter) : null;
  early?.catch(() => {});
  const home = mixing && !homeAfter
    ? { posts: [] as NormalizedPost[], after: "" }
    : await fetchListing(`/${sort}.json`, { ...limit, after: homeAfter });
  const communities = new Set(home.posts.map((p) => p.subreddit.toLowerCase())).size;
  const mix = mixing || !home.after || communities < HOME_MIN_COMMUNITIES;
  if (!cursor) kvSet(KV_HOME_MIXED, mix ? "1" : "");
  if (!mix) return { posts: home.posts, after: home.after };

  let others: { posts: NormalizedPost[]; after: string };
  try {
    others = await (early || popular(popularAfter));
  } catch (err) {
    if (home.posts.length === 0) throw err;
    // 先给订阅的，下一页再试全站的。
    return { posts: home.posts, after: `${HOME_MIX_CURSOR}${home.after}:${popularAfter}` };
  }
  const [first, second] = sort === "best" ? [home.posts, others.posts] : [others.posts, home.posts];
  const posts: NormalizedPost[] = [];
  const seen = new Set<string>();
  for (let i = 0; i < Math.max(first.length, second.length); i++) {
    for (const p of [first[i], second[i]]) {
      if (!p || seen.has(p.bareId)) continue;
      seen.add(p.bareId);
      posts.push(p);
    }
  }
  return { posts, after: others.after ? `${HOME_MIX_CURSOR}${home.after}:${others.after}` : home.after };
}

// ---------- 插件导出 Hooks ----------

export async function channels(): Promise<any[]> {
  const list: any[] = [HOME_CHANNEL, POPULAR_CHANNEL, buildExploreChannel(), VIDEO_CHANNEL];
  if (getSession().signedIn) {
    list.push(SAVED_CHANNEL, ME_CHANNEL);
  }
  return list;
}

export async function homeFeed(cursor: string): Promise<HomeFeed> {
  const signedIn = getSession().signedIn;
  const res = await fetchHomeListing("best", trimStr(cursor));
  const cards = res.posts.map(postToCard);
  return {
    sections: cards.length
      ? [{ id: signedIn ? "home" : "popular", title: signedIn ? "推荐" : "热门", cards }]
      : [],
    next_cursor: res.after || undefined,
    has_more: Boolean(res.after && cards.length > 0),
  };
}

export async function browseCatalog(q: BrowseQuery): Promise<BrowsePage> {
  const query = trimStr(q?.query);
  const kind = trimStr(q?.kind);
  const page = Math.max(1, q?.page || 1);
  const list = trimStr(q?.filters?.list);
  const sort = trimStr(q?.sort || q?.filters?.sort);
  const timeRange = normalizeTimeRange(trimStr(q?.filters?.t));
  const signedIn = getSession().signedIn;

  // 1. 社区 / 用户列表过滤（filters.list）
  if (!query && list) {
    if (list.startsWith("sub:")) {
      const sub = normalizeSubredditName(list.slice(4));
      if (!sub) return { cards: [], page, has_more: false };
      const subSort = normalizeSubSort(sort);
      const params: Record<string, string> = {};
      if (subSort === "top" && timeRange !== "all") params.t = timeRange;
      else if (subSort === "top") params.t = "week";
      const res = await pagedListing(`sub:${sub.toLowerCase()}:${subSort}:${params.t || ""}`, page, `/r/${encodeURIComponent(sub)}/${subSort}.json`, params);
      const cards = res.posts.map(postToCard);
      return { cards, page, has_more: Boolean(res.after && cards.length > 0) };
    }

    const { prefix, username } = parseUserListSpec(list);
    if (prefix && username) {
      if (prefix === "user_likes:") {
        if (!signedIn) throw new Error(LOGIN_REQUIRED_MSG);
        const res = await pagedListing(`user_likes:${username.toLowerCase()}`, page, `/user/${encodeURIComponent(username)}/upvoted.json`);
        const cards = res.posts.map(postToCard);
        return { cards, page, has_more: Boolean(res.after && cards.length > 0) };
      }
      if (prefix === "user_replies:") {
        const res = await pagedListing(`user_replies:${username.toLowerCase()}`, page, `/user/${encodeURIComponent(username)}/comments.json`, { sort: "new" });
        const cards = res.commentCards.map(userCommentToCard);
        return { cards, page, has_more: Boolean(res.after && cards.length > 0) };
      }
      if (prefix === "user_media:") {
        const res = await pagedListing(`user_media:${username.toLowerCase()}`, page, `/user/${encodeURIComponent(username)}/submitted.json`, { sort: "new" });
        const cards = res.posts.filter((p) => p.playable || p.photos.length > 0).map(postToCard);
        return { cards, page, has_more: Boolean(res.after && res.posts.length > 0) };
      }
      const res = await pagedListing(`user:${username.toLowerCase()}`, page, `/user/${encodeURIComponent(username)}/submitted.json`, { sort: "new" });
      const cards = res.posts.map(postToCard);
      return { cards, page, has_more: Boolean(res.after && cards.length > 0) };
    }
  }

  // 2. 搜索（含 r/社区、u/用户、直开链接、全站与社区内搜索）
  if (query) {
    // 2a. Reddit 帖子链接或 redd.it 短链直开
    if (/^https?:\/\/(?:[\w-]+\.)?(?:reddit\.com|redd\.it)\//i.test(query)) {
      const bare = extractBarePostId(query);
      if (bare) {
        const det = await loadPostAndComments(bare);
        if (det.post) {
          return { cards: [postToCard(det.post)], page: 1, has_more: false };
        }
        return { cards: [], page: 1, has_more: false };
      }
    }

    // 2b. r/<subname> 直达社区信息流
    const subMatch = /^\/?r\/([A-Za-z0-9_]{2,30})$/i.exec(query);
    if (subMatch && subMatch[1]) {
      const sub = subMatch[1];
      const subSort = normalizeSubSort(sort);
      const res = await pagedListing(`qsub:${sub.toLowerCase()}:${subSort}`, page, `/r/${encodeURIComponent(sub)}/${subSort}.json`);
      const cards = res.posts.map(postToCard);
      return { cards, page, has_more: Boolean(res.after && cards.length > 0) };
    }

    // 2c. u/<username> 直达用户发帖
    const userMatch = /^\/?u\/([A-Za-z0-9_-]{2,30})$/i.exec(query);
    if (userMatch && userMatch[1]) {
      const username = userMatch[1];
      const res = await pagedListing(`quser:${username.toLowerCase()}`, page, `/user/${encodeURIComponent(username)}/submitted.json`, { sort: "new" });
      const cards = res.posts.map(postToCard);
      return { cards, page, has_more: Boolean(res.after && cards.length > 0) };
    }

    // 2d. 关键词搜索
    const searchSort = normalizeSearchSort(sort);
    const params: Record<string, string> = {
      q: query,
      sort: searchSort,
      t: timeRange,
      include_over_18: getShowNsfw() ? "on" : "off",
    };
    let searchPath = "/search.json";
    let scopeKey = "all";
    if (list.startsWith("sub:")) {
      const sub = normalizeSubredditName(list.slice(4));
      if (sub) {
        searchPath = `/r/${encodeURIComponent(sub)}/search.json`;
        params.restrict_sr = "1";
        scopeKey = sub.toLowerCase();
      }
    }
    const res = await pagedListing(`search:${scopeKey}:${searchSort}:${timeRange}:${query}`, page, searchPath, params);
    const cards = res.posts.map(postToCard);
    return { cards, page, has_more: Boolean(res.after && cards.length > 0) };
  }

  // 3. 视频频道
  if (kind === "video") {
    const feedKey = "video";
    const after = page > 1 ? loadPageCursor(feedKey, page) : "";
    if (page > 1 && !after) return { cards: [], page, has_more: false };
    const res = await fetchVideoFeedListing(after);
    if (res.after) savePageCursor(feedKey, page + 1, res.after);
    const cards = res.posts.map(postToCard);
    return { cards, page, has_more: Boolean(res.after && cards.length > 0) };
  }

  // 4. 收藏频道（saved）
  if (kind === "saved") {
    if (!signedIn) throw new Error(LOGIN_REQUIRED_MSG);
    const username = await getViewerUsername();
    if (!username) throw new Error(LOGIN_REQUIRED_MSG);
    const res = await pagedListing(`saved:${username.toLowerCase()}`, page, `/user/${encodeURIComponent(username)}/saved.json`);
    const cards = [
      ...res.posts.map(postToCard),
      ...res.commentCards.map(userCommentToCard),
    ];
    return { cards, page, has_more: Boolean(res.after && cards.length > 0) };
  }

  // 5. 我的频道（me: posts / replies / media / likes）
  if (kind === "me") {
    if (!signedIn) throw new Error(LOGIN_REQUIRED_MSG);
    const username = await getViewerUsername();
    if (!username) throw new Error(LOGIN_REQUIRED_MSG);
    const cat = trimStr(q?.filters?.category) || "posts";
    if (cat === "replies") {
      const res = await pagedListing(`me:replies:${username.toLowerCase()}`, page, `/user/${encodeURIComponent(username)}/comments.json`, { sort: "new" });
      const cards = res.commentCards.map(userCommentToCard);
      return { cards, page, has_more: Boolean(res.after && cards.length > 0) };
    }
    if (cat === "likes") {
      const res = await pagedListing(`me:likes:${username.toLowerCase()}`, page, `/user/${encodeURIComponent(username)}/upvoted.json`);
      const cards = res.posts.map(postToCard);
      return { cards, page, has_more: Boolean(res.after && cards.length > 0) };
    }
    if (cat === "media") {
      const res = await pagedListing(`me:media:${username.toLowerCase()}`, page, `/user/${encodeURIComponent(username)}/submitted.json`, { sort: "new" });
      const cards = res.posts.filter((p) => p.playable || p.photos.length > 0).map(postToCard);
      return { cards, page, has_more: Boolean(res.after && res.posts.length > 0) };
    }
    const res = await pagedListing(`me:posts:${username.toLowerCase()}`, page, `/user/${encodeURIComponent(username)}/submitted.json`, { sort: "new" });
    const cards = res.posts.map(postToCard);
    return { cards, page, has_more: Boolean(res.after && cards.length > 0) };
  }

  // 6. 热门频道（popular）
  if (kind === "popular") {
    const cat = normalizeSubSort(trimStr(q?.filters?.category) || "hot");
    const params: Record<string, string> = {};
    if (cat === "top") params.t = timeRange !== "all" ? timeRange : "day";
    const res = await pagedListing(`popular:${cat}:${params.t || ""}`, page, `/r/popular/${cat}.json`, params);
    const cards = res.posts.map(postToCard);
    return { cards, page, has_more: Boolean(res.after && cards.length > 0) };
  }

  // 7. 社区频道（explore）
  if (kind === "explore") {
    const sub = normalizeSubredditName(trimStr(q?.filters?.category) || "all") || "all";
    const res = await pagedListing(`explore:${sub.toLowerCase()}`, page, `/r/${encodeURIComponent(sub)}/hot.json`);
    const cards = res.posts.map(postToCard);
    return { cards, page, has_more: Boolean(res.after && cards.length > 0) };
  }

  // 8. 首页频道（home）
  const cat = normalizeHomeSort(trimStr(q?.filters?.category) || "best");
  const feedKey = `home:${signedIn ? "auth" : "guest"}:${cat}`;
  const after = page > 1 ? loadPageCursor(feedKey, page) : "";
  if (page > 1 && !after) return { cards: [], page, has_more: false };
  const res = await fetchHomeListing(cat, after);
  if (res.after) savePageCursor(feedKey, page + 1, res.after);
  const cards = res.posts.map(postToCard);
  return { cards, page, has_more: Boolean(res.after && cards.length > 0) };
}

export async function suggest(prefix: string): Promise<Suggestion[]> {
  const subs = await fetchSubredditSuggest(prefix);
  return subs.map((s) => {
    const parts: string[] = [];
    const subCount = formatSubscriberCount(s.subscribers);
    if (subCount) parts.push(subCount);
    if (s.title && s.title.toLowerCase() !== s.name.toLowerCase()) {
      parts.push(s.title.slice(0, 40));
    }
    return {
      label: `r/${s.name}`,
      subtitle: parts.join(" · ") || undefined,
    };
  });
}

export async function shortDramaFeed(_sort: string, cursor: string, limit: number): Promise<ShortDramaFeed> {
  const res = await fetchVideoFeedListing(trimStr(cursor));
  const items: ShortDramaItem[] = res.posts.slice(0, Math.max(1, limit || 20)).map((p) => {
    const card = postToCard(p);
    return {
      card,
      playback_entry: {
        episode_id: card.id,
        token: card.id,
        display_name: card.title,
        episode_number: 1,
      },
    };
  });
  return {
    items,
    next_cursor: res.after || undefined,
    has_more: Boolean(res.after && items.length > 0),
  };
}

export async function detail(variantID: string): Promise<WorkDetail> {
  const bare = extractBarePostId(variantID);
  if (!bare) throw new Error("reddit: 帖子 ID 不能为空");

  let post: NormalizedPost | null = null;
  try {
    const det = await loadPostAndComments(bare);
    // 单独缓存的那份记着之后的点赞和收藏。
    post = getCachedPost(bare) || det.post;
  } catch (err) {
    post = getCachedPost(bare);
    if (!post) throw err;
  }
  if (!post) {
    post = getCachedPost(bare);
  }
  if (!post) {
    throw new Error("reddit: 帖子不存在或暂不可访问");
  }

  const card = postToCard(post);
  const out: WorkDetail = {
    card,
    description: post.selftext || undefined,
    social: postToSocial(post),
  };

  if (post.playable) {
    out.current_episode_count = 1;
    out.total_episode_count = 1;
    out.episode_progress_text = post.isGif ? "GIF" : formatDurationSec(post.durationSec) || undefined;
    out.variants = [
      {
        id: "video",
        title: post.isGif ? "GIF" : "视频",
        remarks: post.videoVariants[0]?.label || "原画",
      },
    ];
  } else if (post.photos.length > 0) {
    out.images = post.photos.map((ph) => ({
      url: ph.url,
      width: ph.width || undefined,
      height: ph.height || undefined,
    }));
  }
  return out;
}

export async function episodes(variantID: string, offset: number, limit: number): Promise<EpisodePage> {
  const post = await resolvePost(variantID);
  if (!post || !post.playable) {
    return { episodes: [], offset, limit, total_count: 0, has_more: false };
  }
  return {
    episodes: offset === 0 ? [{ id: post.id, number: 1, title: "正片", token: post.id }] : [],
    offset,
    limit,
    total_count: 1,
    has_more: false,
  };
}

export async function allEpisodes(variantID: string): Promise<EpisodeItem[]> {
  const post = await resolvePost(variantID);
  if (!post || !post.playable) return [];
  return [{ id: post.id, number: 1, title: "正片", token: post.id }];
}

export async function resolveEpisode(token: string): Promise<EpisodeResolve> {
  const post = await resolvePost(token);
  if (!post) throw new Error("reddit: 帖子不存在或暂不可访问");
  const lines = videoLinesOf(post);
  if (!lines.length) throw new Error("reddit: 该帖子不包含可播放的视频流");
  return {
    episode_id: post.id,
    episode_token: post.id,
    display_name: post.title,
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
      Referer: REDDIT_REFERER,
      "User-Agent": WEB_UA,
    },
  };
}

function commentSortKey(rawCursor: string): string {
  const cur = trimStr(rawCursor).toLowerCase();
  return cur === "sort:top" ? "top" : cur === "sort:new" ? "new" : "best";
}

const AVATARS_CURSOR = "avatars:";

// avatarsLater：先给评论，没查过的头像由 avatars_cursor 再要一次；不带它的旧版应用等头像查完。
export async function comments(
  workID: string,
  cursor: string,
  rootCommentID: string,
  replyCursor: string,
  avatarsLater = false,
): Promise<CommentsPage> {
  if (cursor.startsWith(AVATARS_CURSOR)) {
    const people = cursor.slice(AVATARS_CURSOR.length).split(",").map((pair) => {
      const [author_fullname, author_id] = pair.split("~");
      return { author_fullname, author_id, avatar: "" };
    });
    await fetchAvatars(people.map((p) => p.author_fullname), 10000);
    fillKnownAvatars(people);
    const avatars: Record<string, string> = {};
    for (const p of people) if (p.avatar) avatars[p.author_id] = p.avatar;
    return { comments: [], avatars };
  }
  const page = await commentsPage(workID, cursor, rootCommentID, replyCursor);
  const people = [...page.comments, ...page.comments.flatMap((c) => c.replies || []), ...(page.replies || [])];
  const missing = fillKnownAvatars(people);
  if (missing.length > 0 && avatarsLater) {
    page.avatars_cursor = AVATARS_CURSOR + missing.map((p) => `${p.author_fullname}~${p.author_id}`).join(",");
  } else if (missing.length > 0) {
    // 评论在等着，别等太久。
    await fetchAvatars(missing.map((p) => p.author_fullname || ""), 1200);
    fillKnownAvatars(people);
  }
  return page;
}

async function commentsPage(
  workID: string,
  cursor: string,
  rootCommentID: string,
  replyCursor: string,
): Promise<CommentsPage> {
  const barePostId = extractBarePostId(workID);
  if (!barePostId) throw new Error("reddit: 帖子 ID 不能为空");

  const rootID = trimStr(rootCommentID);
  if (rootID) {
    const rootFullname = ensureCommentFullname(rootID);
    const rCur = trimStr(replyCursor);
    const bucket = getCachedReplyBucket(barePostId, rootFullname);

    // 1) 优先从缓存的深层嵌套回复继续分页
    if (rCur.startsWith("cached:")) {
      const pipeIdx = rCur.indexOf("|");
      const offsetPart = pipeIdx >= 0 ? rCur.slice("cached:".length, pipeIdx) : rCur.slice("cached:".length);
      const fallbackMorePart = pipeIdx >= 0 ? rCur.slice(pipeIdx + 1) : "";
      const offset = Math.max(0, parseInt(offsetPart, 10) || 0);

      if (bucket && offset < bucket.pending.length) {
        const slice = bucket.pending.slice(offset, offset + EXPAND_REPLY_PAGE);
        const nextOff = offset + slice.length;
        let nextCursor = "";
        if (nextOff < bucket.pending.length) {
          nextCursor = fallbackMorePart ? `cached:${nextOff}|${fallbackMorePart}` : `cached:${nextOff}`;
        } else if (bucket.moreIds.length > 0) {
          nextCursor = `more:${bucket.moreIds.slice(0, 100).join(",")}`;
        }
        return {
          comments: [],
          root_id: rootFullname,
          replies: slice.map(replyToContract),
          reply_cursor: nextCursor || undefined,
          reply_has_more: Boolean(nextCursor),
        };
      }
      // 缓存未命中但游标带有 more: 兜底 ID，直接请求 morechildren
      if (fallbackMorePart.startsWith("more:")) {
        const ids = fallbackMorePart.slice("more:".length).split(",").map((s) => s.trim()).filter(Boolean);
        const batch = ids.slice(0, 40);
        const rest = ids.slice(40);
        const res = await fetchMoreChildren(barePostId, batch, "confidence", rootFullname, bucket?.rootAuthor || "");
        const nextIds = [...rest, ...res.extraMoreIds];
        const nextCursor = nextIds.length ? `more:${nextIds.slice(0, 100).join(",")}` : "";
        return {
          comments: [],
          root_id: rootFullname,
          replies: res.replies.map(replyToContract),
          reply_cursor: nextCursor || undefined,
          reply_has_more: Boolean(nextCursor),
        };
      }
      return { comments: [], root_id: rootFullname, replies: [], reply_has_more: false };
    }

    // 2) 直接从 /api/morechildren.json 拉取折叠子回复
    if (rCur.startsWith("more:")) {
      const ids = rCur.slice("more:".length).split(",").map((s) => s.trim()).filter(Boolean);
      const batch = ids.slice(0, 40);
      const rest = ids.slice(40);
      const res = await fetchMoreChildren(barePostId, batch, "confidence", rootFullname, bucket?.rootAuthor || "");
      const nextIds = [...rest, ...res.extraMoreIds];
      const nextCursor = nextIds.length ? `more:${nextIds.slice(0, 100).join(",")}` : "";
      return {
        comments: [],
        root_id: rootFullname,
        replies: res.replies.map(replyToContract),
        reply_cursor: nextCursor || undefined,
        reply_has_more: Boolean(nextCursor),
      };
    }

    // 3) 无 replyCursor 时先查缓存，再按需加载单条子回复树
    if (bucket && bucket.pending.length > 0) {
      const slice = bucket.pending.slice(0, EXPAND_REPLY_PAGE);
      const nextOff = slice.length;
      let nextCursor = "";
      if (nextOff < bucket.pending.length) {
        nextCursor = `cached:${nextOff}`;
      } else if (bucket.moreIds.length > 0) {
        nextCursor = `more:${bucket.moreIds.slice(0, 100).join(",")}`;
      }
      return {
        comments: [],
        root_id: rootFullname,
        replies: slice.map(replyToContract),
        reply_cursor: nextCursor || undefined,
        reply_has_more: Boolean(nextCursor),
      };
    }

    const bareRoot = extractBareCommentId(rootFullname);
    const res = await fetchMoreChildren(barePostId, [bareRoot], "confidence", rootFullname);
    return {
      comments: [],
      root_id: rootFullname,
      replies: res.replies.map(replyToContract),
      reply_has_more: false,
    };
  }

  // 顶层评论列表
  const cur = trimStr(cursor);
  if (cur.startsWith("more:")) {
    // 格式：more:<sortKey>:<id1,id2,...>
    const restStr = cur.slice("more:".length);
    const sep = restStr.indexOf(":");
    const sortKey = sep > 0 ? restStr.slice(0, sep) : "best";
    const idListStr = sep > 0 ? restStr.slice(sep + 1) : restStr;
    const redditSort = sortKey === "top" ? "top" : sortKey === "new" ? "new" : "confidence";
    const ids = idListStr.split(",").map((s) => s.trim()).filter(Boolean);
    const batch = ids.slice(0, 40);
    const remaining = ids.slice(40);
    const moreRes = await fetchMoreChildren(barePostId, batch, redditSort);
    const items = moreRes.threads.map((th) => threadToComment(barePostId, th));
    const nextIds = [...remaining, ...moreRes.extraMoreIds];
    const nextCursor = nextIds.length ? `more:${sortKey}:${nextIds.slice(0, 150).join(",")}` : "";
    return {
      comments: items,
      cursor: nextCursor || undefined,
      has_more: Boolean(nextCursor),
    };
  }

  const sortKey = commentSortKey(cur);
  const det = await loadPostAndComments(barePostId, sortKey);
  const items = det.threads.map((th) => threadToComment(barePostId, th));
  const nextCursor = det.moreTopIds.length
    ? `more:${sortKey}:${det.moreTopIds.slice(0, 150).join(",")}`
    : "";
  return {
    comments: items,
    cursor: nextCursor || undefined,
    has_more: Boolean(nextCursor),
  };
}

export async function postComment(
  workIDOrInput: string | { work_id?: string; text?: string; target_comment_id?: string },
  textArg?: string,
  targetCommentIDArg?: string,
): Promise<CommentItem> {
  if (!getSession().signedIn) {
    throw new Error("请先登录 Reddit 账号后再发表评论或回复");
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
  if (!text) throw new Error("评论内容不能为空");
  const thingId = targetCommentID
    ? ensureCommentFullname(targetCommentID)
    : ensurePostFullname(workID);
  if (!thingId) throw new Error("缺少回复目标帖子或评论 ID");

  const created = await mutateComment(thingId, text);
  if (workID) clearCachedComments(workID);
  if (created) {
    return {
      id: created.id,
      author: created.author,
      author_id: created.author,
      author_handle: `u/${created.author}`,
      is_author: created.isAuthor || undefined,
      pinned: created.pinned || undefined,
      text: created.text || text,
      like_count: created.score || 1,
      liked: true,
      time_text: fmtRelativeTime(created.createdUtcSec) || "刚刚",
    };
  }
  const viewer = await getViewerUsername().catch(() => "");
  return {
    id: "",
    author: viewer || "我",
    author_id: viewer || undefined,
    author_handle: viewer ? `u/${viewer}` : undefined,
    text,
    like_count: 1,
    liked: true,
    time_text: "刚刚",
  };
}

export async function interact(workID: string, action: string, on: boolean): Promise<void> {
  if (!getSession().signedIn) {
    throw new Error(LOGIN_REQUIRED_MSG);
  }
  const wid = trimStr(workID);
  switch (trimStr(action)) {
    case "like":
      await mutateVote(wid, on);
      updateCachedPostInteraction(wid, { liked: on });
      break;
    case "collect":
      await mutateSave(wid, on);
      updateCachedPostInteraction(wid, { saved: on });
      break;
    case "follow": {
      if (wid.startsWith("sub:")) {
        const sr = normalizeSubredditName(wid.slice(4));
        await mutateSubscribe(sr, on);
      } else if (wid.startsWith("user:")) {
        const { username } = parseUserListSpec(wid);
        await mutateSubscribe(`u_${username}`, on);
      } else if (/^r\//i.test(wid)) {
        await mutateSubscribe(normalizeSubredditName(wid), on);
      } else {
        const post = getCachedPost(wid);
        if (post?.subreddit) {
          await mutateSubscribe(post.subreddit, on);
        } else {
          await mutateSubscribe(normalizeSubredditName(wid), on);
        }
      }
      break;
    }
    default:
      throw new Error("reddit: 不支持的互动操作 " + action);
  }
}

export async function userProfile(userID: string): Promise<UserProfile> {
  const raw = trimStr(userID);
  if (!raw || raw.toLowerCase() === "me") {
    if (!getSession().signedIn) {
      throw new Error("请先登录 Reddit 账号后再查看个人资料");
    }
    const username = await getViewerUsername();
    if (!username) throw new Error("请先登录 Reddit 账号后再查看个人资料");
    const prof = await fetchUserAbout(username);
    return {
      id: prof.id,
      name: prof.name,
      avatar: prof.avatar || undefined,
      banner: prof.banner || undefined,
      red_id: prof.redId,
      desc: prof.desc || undefined,
      fans: prof.fans || undefined,
      liked: prof.liked || undefined,
      posts: prof.posts || undefined,
      following: prof.following || undefined,
    };
  }

  if (raw.startsWith("sub:") || /^\/?r\//i.test(raw)) {
    const sub = raw.startsWith("sub:") ? raw.slice(4) : raw;
    const prof = await fetchSubredditAbout(sub);
    return {
      id: prof.id,
      name: prof.name,
      avatar: prof.avatar || undefined,
      banner: prof.banner || undefined,
      red_id: prof.redId,
      desc: prof.desc || undefined,
      fans: prof.fans || undefined,
      liked: prof.liked || undefined,
      posts: prof.posts || undefined,
      following: prof.following || undefined,
    };
  }

  const parsed = parseUserListSpec(raw);
  const username = parsed.username || raw.replace(/^\/?u\//i, "").replace(/^@/, "");
  const prof = await fetchUserAbout(username);
  return {
    id: prof.id,
    name: prof.name,
    avatar: prof.avatar || undefined,
    banner: prof.banner || undefined,
    red_id: prof.redId,
    desc: prof.desc || undefined,
    fans: prof.fans || undefined,
    liked: prof.liked || undefined,
    posts: prof.posts || undefined,
    following: prof.following || undefined,
  };
}

export async function authStatus(): Promise<AuthInfo> {
  const session = getSession();
  if (!session.signedIn) {
    return { signed_in: false, is_guest: true };
  }
  try {
    const viewer = await fetchMe();
    if (!viewer) {
      return { signed_in: false, is_guest: true };
    }
    return {
      signed_in: true,
      user_id: viewer.name,
      nickname: `u/${viewer.name}`,
      avatar: viewer.avatar || undefined,
    };
  } catch {
    return { signed_in: false, is_guest: true };
  }
}

export async function importCookie(raw: string): Promise<void> {
  apiImportCookie(raw);
}

export function logout(): void {
  logoutSession();
}

// ---------- 声明式设置与动作（CapSettings） ----------

function parseBoolPayload(val: unknown): boolean {
  if (typeof val === "boolean") return val;
  const s = trimStr(val).toLowerCase();
  return s === "true" || s === "1" || s === "yes" || s === "on";
}

export function settingsSchema() {
  const showNsfw = getShowNsfw();
  const favSubs = getFavoriteSubs();
  const hasOAuth = Boolean(getOAuthToken());
  const session = getSession();

  const statusParts: string[] = [];
  if (session.mode === "oauth") statusParts.push("OAuth 已启用");
  else if (session.mode === "cookie") statusParts.push("Cookie 已登录");
  else statusParts.push("访客模式");
  if (favSubs.length > 0) statusParts.push(`已收藏 ${favSubs.length} 个社区`);
  if (showNsfw) statusParts.push("已开启 NSFW");

  const authFields: Array<Record<string, unknown>> = [
    {
      key: "oauth_token",
      kind: "password",
      label: "可选 OAuth Bearer Token",
      description: "配置后将优先通过 oauth.reddit.com 携带 Bearer Token 访问（独立安全存储，不写入明文配置）",
      placeholder: hasOAuth
        ? "已保存 OAuth Token（留空保存可清除，或输入新 Token 替换）"
        : "输入 Reddit OAuth Bearer Token",
      value: "",
      has_secret: hasOAuth,
      badge: hasOAuth ? "已配置" : "",
      action_id: "oauth_token",
      button_label: "保存",
    },
  ];
  if (hasOAuth) {
    authFields.push({
      key: "clear_oauth_token",
      kind: "button",
      label: "清除 OAuth Token",
      description: "清除已保存的 OAuth Bearer Token 并回退至 Cookie 或访客模式",
      action_id: "clear_oauth_token",
      button_label: "清除",
    });
  }

  return {
    title: "MyReddit 设置",
    status: statusParts.join(" · "),
    status_tone: session.signedIn ? "ok" : "muted",
    sections: [
      {
        id: "browsing",
        title: "浏览偏好",
        fields: [
          {
            key: "show_nsfw",
            kind: "toggle",
            label: "显示 NSFW (18+) 内容",
            description: "开启后在信息流、社区与搜索结果中显示标记为 18+ 的帖子",
            bool_value: showNsfw,
            action_id: "show_nsfw",
          },
        ],
      },
      {
        id: "communities",
        title: "收藏社区 (Subreddits)",
        description: "添加的社区会立即出现在「社区」频道顶部标签栏中",
        fields: [
          {
            key: "add_favorite_sub",
            kind: "text",
            label: "添加收藏社区",
            description: "输入社区名（支持 r/golang 或 golang 格式）",
            placeholder: "例如：r/golang 或 rust",
            value: "",
            action_id: "add_favorite_sub",
            button_label: "添加",
          },
          {
            key: "favorite_subs",
            kind: "list",
            label: "收藏社区 (Subreddits)",
            description: "点击右侧「移除」可取消固定",
            action_id: "favorite_subs",
            items: favSubs.map((sub) => ({
              id: sub,
              title: `r/${sub}`,
              subtitle: "已固定到社区频道",
              removable: true,
            })),
          },
        ],
      },
      {
        id: "auth",
        title: "高级认证",
        fields: authFields,
      },
    ],
  };
}

export async function callAction(actionId: string, payload?: Record<string, string>) {
  const data = payload || {};
  const act = trimStr(actionId || data.key).toLowerCase();

  if (act === "show_nsfw" || act === "set_show_nsfw" || act === "toggle_show_nsfw") {
    const next = data.value !== undefined ? parseBoolPayload(data.value) : !getShowNsfw();
    setShowNsfw(next);
    invalidateCaches();
    return {
      message: next ? "已开启显示 NSFW (18+) 内容" : "已隐藏 NSFW (18+) 内容",
      reload: true,
      schema: settingsSchema(),
    };
  }

  if (
    act === "add_favorite_sub" ||
    (act === "favorite_subs" && trimStr(data.op || data.action).toLowerCase() === "add")
  ) {
    const rawSub = trimStr(data.value || data.subreddit || data.sub || data.item_id || data.id);
    const sub = normalizeSubredditName(rawSub);
    if (!sub || !isValidSubredditName(sub)) {
      throw new Error("请输入有效的社区名（2-30 位字母、数字或下划线，如 r/golang）");
    }
    const cur = getFavoriteSubs();
    const exists = cur.some((s) => s.toLowerCase() === sub.toLowerCase());
    if (!exists) {
      cur.push(sub);
      setFavoriteSubs(cur);
    }
    return {
      message: exists ? `社区 r/${sub} 已在收藏列表中` : `已收藏社区 r/${sub}`,
      reload: true,
      schema: settingsSchema(),
    };
  }

  if (
    act === "remove_favorite_sub" ||
    (act === "favorite_subs" && (trimStr(data.op || data.action).toLowerCase() === "remove" || trimStr(data.item_id || data.id) !== ""))
  ) {
    const target = normalizeSubredditName(trimStr(data.item_id || data.id || data.value || data.subreddit));
    if (!target) throw new Error("缺少要移除的社区名");
    const cur = getFavoriteSubs();
    const next = cur.filter((s) => s.toLowerCase() !== target.toLowerCase());
    setFavoriteSubs(next);
    return {
      message: `已移除社区 r/${target}`,
      reload: true,
      schema: settingsSchema(),
    };
  }

  if (act === "oauth_token" || act === "save_oauth_token" || act === "set_oauth_token") {
    const val = trimStr(data.value || data.oauth_token || data.token);
    setOAuthToken(val);
    return {
      message: val ? "已保存 OAuth Bearer Token" : "已清除 OAuth Bearer Token",
      reload: true,
      schema: settingsSchema(),
    };
  }

  if (act === "clear_oauth_token" || act === "delete_oauth_token") {
    setOAuthToken("");
    return {
      message: "已清除 OAuth Bearer Token",
      reload: true,
      schema: settingsSchema(),
    };
  }

  throw new Error("未识别的设置操作：" + actionId);
}
