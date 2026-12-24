// MyJellyfin official pure-native Jellyfin client plugin for MyDouyin.

import {
  ActiveConnection,
  apiRoot,
  AuthMode,
  backdropUrl,
  buildApiUrl,
  buildJellyfinHeaders,
  cacheItemSummary,
  calcProgressPercent,
  disconnectAll,
  dropDraftSecretsForOtherServer,
  fetchUserViews,
  formatEpisodeCode,
  getActiveConn,
  getActiveToken,
  getCachedItemSummary,
  getCachedUsers,
  getDraftConn,
  getLibraries,
  getOrCreateDeviceId,
  getPrefs,
  initiateQuickConnect,
  JellyfinItem,
  JellyfinItemsResponse,
  JellyfinMediaSource,
  JellyfinMediaStream,
  JellyfinPlaybackInfoResponse,
  JellyfinPrefs,
  jellyfinPostNoContent,
  jellyfinRequest,
  landscapeThumbUrl,
  normalizeAuthMode,
  normalizeBaseUrl,
  parseJSON,
  PlayStrategy,
  primaryPosterUrl,
  savedCredentials,
  SEC_DRAFT_API_KEY,
  SEC_DRAFT_PASSWORD,
  SEC_QC_SECRET,
  SEC_TMDB_KEY,
  setDraftConn,
  setLibraries,
  setPrefs,
  syncConfiguredOrigins,
  testAndSaveConnection,
  TICKS_PER_SECOND,
  ticksToSec,
  userRoute,
} from "./api.ts";
import { DanmakuItem, fetchDanmakuForItem } from "./danmu.ts";
import { enrichItemWithTmdb } from "./tmdb.ts";

declare const host: {
  secretGet(key: string): string | undefined;
  secretSet(key: string, val: string | null): void;
  secretDelete(key: string): void;
  cacheGet(key: string): string;
  cacheSet(key: string, val: string): void;
  randomHex(n?: number): string;
  episodeLabel?(season: number, number: number, name: string): string;
};

interface FilterOption {
  value: string;
  label: string;
  cardAspect?: string;
}

interface FilterGroup {
  key: string;
  label: string;
  options: FilterOption[];
}

interface ChannelSpec {
  id: string;
  title: string;
  kind: string;
  cardAspect?: string;
  filters?: FilterGroup[];
}

interface CardBadge {
  text?: string;
  icon?: string;
  position?: string;
  color?: string;
}

interface CatalogCard {
  id: string;
  work_id?: string;
  title: string;
  content_kind?: string;
  kind_label?: string;
  year?: number;
  area?: string;
  genres?: string[];
  actors?: string[];
  directors?: string[];
  poster_url?: string;
  backdrop_url?: string;
  remarks?: string;
  description?: string;
  score?: string;
  playable?: boolean;
  cover_aspect?: string;
  progress_percent?: number;
  position_sec?: number;
  duration_sec?: number;
  watched?: boolean;
  badges?: CardBadge[];
  meta_items?: string[];
  social?: {
    liked?: boolean;
    collected?: boolean;
  };
}

interface FeedSection {
  id: string;
  type?: string;
  title: string;
  subtitle?: string;
  more?: string;
  card_aspect?: string;
  cards: CatalogCard[];
}

interface BrowseQuery {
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

interface EpisodeItem {
  id: string;
  number: number;
  track?: string;
  key?: string;
  title: string;
  token: string;
  playback_count?: number;
  duration_sec?: number;
  position_sec?: number;
  progress_percent?: number;
  watched?: boolean;
}

interface SubtitleTrack {
  id: string;
  label: string;
  lang?: string;
  format?: string;
  url: string;
  default?: boolean;
  forced?: boolean;
}

interface AudioTrack {
  id: string;
  index: number;
  label: string;
  lang?: string;
  codec?: string;
  channels?: number;
  stream_url?: string;
  transcoded?: boolean;
  default?: boolean;
}

interface LineOption {
  id: string;
  provider_id: string;
  label: string;
  url: string;
  url_kind: string;
  transcoded?: boolean;
  preference_weight?: number;
  quality?: string;
  media_source_id?: string;
  play_session_id?: string;
  subtitles?: SubtitleTrack[];
  audio_tracks?: AudioTrack[];
}

interface PlayProgressEvent {
  event: string;
  work_id?: string;
  episode_id?: string;
  episode_token?: string;
  position_sec?: number;
  duration_sec?: number;
  paused?: boolean;
  play_session_id?: string;
  media_source_id?: string;
}

const DEFAULT_ITEM_FIELDS =
  "Overview,Genres,ProductionLocations,CommunityRating,OfficialRating,ProductionYear,PremiereDate,MediaSources,MediaStreams,UserData,People,ProviderIds,BackdropImageTags,ImageTags,ChildCount,RecursiveItemCount";

function collectionTypeBadge(ct: string): string {
  switch ((ct || "").toLowerCase()) {
    case "movies":
      return "电影";
    case "tvshows":
      return "剧集";
    case "anime":
      return "动漫";
    case "boxsets":
      return "合集";
    case "musicvideos":
      return "MV";
    case "homevideos":
      return "视频";
    case "music":
      return "音乐";
    default:
      return "媒体库";
  }
}

function includeTypesForLibrary(ct: string): string {
  switch ((ct || "").toLowerCase()) {
    case "movies":
      return "Movie";
    case "tvshows":
      return "Series";
    case "boxsets":
      return "BoxSet";
    default:
      return "Movie,Series,BoxSet,Video,MusicVideo";
  }
}

function payloadVal(payload: Record<string, string>, ...keys: string[]): string {
  if (!payload) return "";
  for (const k of keys) {
    if (payload[k] !== undefined) return String(payload[k]);
  }
  return "";
}

function parseBoolFlag(raw: string): boolean {
  const s = (raw || "").trim().toLowerCase();
  return s === "true" || s === "1" || s === "yes" || s === "on";
}

function videoRange(s: JellyfinMediaStream): string {
  const text = `${s.VideoRangeType || ""} ${s.VideoRange || ""} ${s.DisplayTitle || ""}`.toLowerCase();
  if (text.includes("dovi") || text.includes("dolby vision")) return "DoVi";
  return text.includes("hdr") ? "HDR" : "";
}

function hasAtmos(s: JellyfinMediaStream): boolean {
  return `${s.DisplayTitle || ""} ${s.Title || ""} ${s.Profile || ""}`.toLowerCase().includes("atmos");
}

function extractVideoSpecs(item: JellyfinItem): string[] {
  const streams: JellyfinMediaStream[] = [];
  if (Array.isArray(item.MediaSources) && item.MediaSources.length > 0 && Array.isArray(item.MediaSources[0].MediaStreams)) {
    streams.push(...item.MediaSources[0].MediaStreams!);
  } else if (Array.isArray(item.MediaStreams)) {
    streams.push(...item.MediaStreams);
  }

  const specs: string[] = [];
  const push = (tag: string) => {
    if (tag && !specs.includes(tag)) specs.push(tag);
  };

  for (const s of streams) {
    if (s.Type === "Video") {
      const w = s.Width || 0;
      const h = s.Height || 0;
      if (w >= 3800 || h >= 2000) push("4K");
      else if (w >= 1900 || h >= 1000) push("1080P");
      else if (w >= 1200 || h >= 700) push("720P");

      push(videoRange(s));

      const codec = (s.Codec || "").toLowerCase();
      if (codec === "hevc" || codec === "h265") push("HEVC");
      else if (codec === "av1") push("AV1");
      else if (codec === "h264" || codec === "avc") push("H.264");
    } else if (s.Type === "Audio") {
      const codec = (s.Codec || "").toLowerCase();
      if (hasAtmos(s)) push("Atmos");
      else if (codec === "truehd") push("TrueHD");
      else if (codec.includes("dts")) push("DTS");
      else if (codec === "eac3") push("EAC3");
    }
  }
  return specs;
}

function itemContentKind(item: JellyfinItem): string {
  switch ((item.Type || "").toLowerCase()) {
    case "movie":
      return "movie";
    case "series":
      return "series";
    case "episode":
      return "episode";
    case "boxset":
      return "boxset";
    default:
      return "video";
  }
}

const GENRE_KINDS: Array<{ genres: string[]; film: string; show: string }> = [
  { genres: ["纪录片", "纪录", "记录片", "紀錄片", "紀錄", "documentary"], film: "纪录片", show: "纪录片" },
  {
    genres: [
      "综艺",
      "綜藝",
      "真人秀",
      "真人實境秀",
      "脱口秀",
      "脫口秀",
      "variety",
      "variety show",
      "reality",
      "reality-tv",
      "reality tv",
      "talk",
      "talk show",
      "talk-show",
      "game show",
      "game-show",
    ],
    film: "综艺",
    show: "综艺",
  },
  { genres: ["动漫", "動漫", "动画", "動畫", "动画片", "動畫片", "番剧", "animation", "anime"], film: "动画电影", show: "动漫" },
];

function kindLabel(type?: string, genres?: string[]): string {
  const film = type === "Movie";
  if (type === "BoxSet") return "合集";
  if (!film && type !== "Series" && type !== "Season" && type !== "Episode") return "";
  const have = (genres || []).flatMap((g) => (g || "").toLowerCase().split(/[\/|,，、;；]/)).map((g) => g.trim());
  const kind = GENRE_KINDS.find((k) => k.genres.some((g) => have.includes(g)));
  if (kind) return film ? kind.film : kind.show;
  return film ? "电影" : "电视剧";
}

async function fillSeriesGenres(conn: ActiveConnection, items: JellyfinItem[]): Promise<void> {
  const episodes = items.filter((it) => it.Type === "Episode" && it.SeriesId && !it.Genres?.length);
  const ids = [...new Set(episodes.map((ep) => ep.SeriesId!))].filter((id) => !getCachedItemSummary(id)?.Genres);
  if (ids.length > 0) {
    const route = userRoute(conn, "items", undefined, { Ids: ids.join(","), Fields: DEFAULT_ITEM_FIELDS });
    const resp = await jellyfinRequest<JellyfinItemsResponse>(conn, route.path, { query: route.query }).catch(() => null);
    for (const series of Array.isArray(resp?.Items) ? resp!.Items! : []) cacheItemSummary(series);
  }
  for (const ep of episodes) ep.Genres = getCachedItemSummary(ep.SeriesId!)?.Genres;
}

function episodeLabel(ep: JellyfinItem): string {
  const name = (ep.Name || "").trim();
  if (host.episodeLabel) return host.episodeLabel(ep.ParentIndexNumber ?? -1, ep.IndexNumber ?? 0, name);
  return `${formatEpisodeCode(ep.ParentIndexNumber, ep.IndexNumber)} ${name}`.trim();
}

function mapJellyfinItemToCard(conn: ActiveConnection, item: JellyfinItem, opts?: { landscape?: boolean }): CatalogCard {
  cacheItemSummary(item);

  const isEpisode = item.Type === "Episode";
  const epLabel = isEpisode ? episodeLabel(item) : "";
  const title = isEpisode && item.SeriesName ? item.SeriesName : item.Name;
  const specs = extractVideoSpecs(item);
  const posSec = ticksToSec(item.UserData?.PlaybackPositionTicks);
  const durSec = ticksToSec(item.RunTimeTicks || item.MediaSources?.[0]?.RunTimeTicks);
  const pct = calcProgressPercent(item.UserData, item.RunTimeTicks || item.MediaSources?.[0]?.RunTimeTicks);
  const watched = Boolean(item.UserData?.Played);

  const remarkParts: string[] = [];
  if (epLabel) {
    remarkParts.push(epLabel);
  } else if (item.Type === "BoxSet" && (item.ChildCount || item.RecursiveItemCount)) {
    remarkParts.push(`共 ${item.ChildCount || item.RecursiveItemCount} 部`);
  } else if (specs.length > 0) {
    remarkParts.push(specs.slice(0, 2).join(" "));
  } else if (item.ProductionYear) {
    remarkParts.push(String(item.ProductionYear));
  }
  if (pct > 0 && !watched) {
    remarkParts.push(`${Math.round(pct)}%`);
  }

  const badges: CardBadge[] = [];
  for (const sp of specs.slice(0, 3)) {
    badges.push({ text: sp, position: "top_left" });
  }
  if (watched) {
    badges.push({ text: "已看", position: "top_right", color: "#00A4DC" });
  } else if (item.UserData?.UnplayedItemCount && item.UserData.UnplayedItemCount > 0) {
    badges.push({ text: `${item.UserData.UnplayedItemCount}`, position: "top_right", color: "#00A4DC" });
  }

  const metaItems: string[] = [];
  if (item.ProductionYear) metaItems.push(String(item.ProductionYear));
  if (item.OfficialRating) metaItems.push(item.OfficialRating);
  if (item.CommunityRating && item.CommunityRating > 0) metaItems.push(`★ ${item.CommunityRating.toFixed(1)}`);
  for (const sp of specs) {
    if (!metaItems.includes(sp)) metaItems.push(sp);
  }

  const directors: string[] = [];
  const actors: string[] = [];
  if (Array.isArray(item.People)) {
    for (const p of item.People) {
      if (!p || !p.Name) continue;
      if (p.Type === "Director" && !directors.includes(p.Name)) directors.push(p.Name);
      else if (p.Type === "Actor" && actors.length < 12 && !actors.includes(p.Name)) actors.push(p.Name);
    }
  }

  const poster = opts?.landscape ? landscapeThumbUrl(conn, item) : primaryPosterUrl(conn, item);
  const backdrop = backdropUrl(conn, item);

  return {
    id: item.Id,
    work_id: isEpisode && item.SeriesId ? item.SeriesId : item.Id,
    title,
    content_kind: itemContentKind(item),
    kind_label: kindLabel(item.Type, item.Genres) || undefined,
    year: item.ProductionYear || 0,
    area: Array.isArray(item.ProductionLocations) ? item.ProductionLocations.join(" / ") : "",
    genres: Array.isArray(item.Genres) ? item.Genres : [],
    actors,
    directors,
    poster_url: poster,
    backdrop_url: backdrop,
    remarks: remarkParts.join(" · "),
    description: (item.Overview || "").trim(),
    score: item.CommunityRating && item.CommunityRating > 0 ? item.CommunityRating.toFixed(1) : "",
    playable: item.Type !== "BoxSet",
    cover_aspect: opts?.landscape ? "16:9" : "2:3",
    progress_percent: pct,
    position_sec: posSec,
    duration_sec: durSec,
    watched,
    badges: badges.length > 0 ? badges : undefined,
    meta_items: metaItems.length > 0 ? metaItems : undefined,
    social: {
      collected: Boolean(item.UserData?.IsFavorite),
      liked: watched,
    },
  };
}

function buildSortFilter(): FilterGroup {
  return {
    key: "sort",
    label: "排序",
    options: [
      { value: "date_added", label: "最近添加" },
      { value: "premiere_date", label: "上映日期" },
      { value: "rating", label: "评分最高" },
      { value: "name", label: "名称 A-Z" },
      { value: "random", label: "随机发现" },
    ],
  };
}

function buildStatusFilter(): FilterGroup {
  return {
    key: "status",
    label: "状态",
    options: [
      { value: "all", label: "全部" },
      { value: "unplayed", label: "未观看" },
      { value: "resumable", label: "观看中" },
      { value: "played", label: "已观看" },
      { value: "favorites", label: "已收藏" },
    ],
  };
}

function buildGenreFilter(genres: string[]): FilterGroup {
  const options: FilterOption[] = [{ value: "", label: "全部类型" }];
  for (const g of genres) {
    if (g) options.push({ value: g, label: g });
  }
  return {
    key: "genre",
    label: "类型",
    options,
  };
}

function buildYearFilter(): FilterGroup {
  const options: FilterOption[] = [{ value: "", label: "全部年份" }];
  const years = ["2026", "2025", "2024", "2023", "2022", "2021", "2020", "2019", "2018", "2015", "2010"];
  for (const y of years) {
    options.push({ value: y, label: y });
  }
  return {
    key: "year",
    label: "年份",
    options,
  };
}

async function getGenresForLibrary(conn: ActiveConnection, libId: string): Promise<string[]> {
  const key = `genres:${libId}`;
  const cached = parseJSON<string[]>(host.cacheGet(key));
  if (Array.isArray(cached)) return cached;
  try {
    const resp = await jellyfinRequest<JellyfinItemsResponse>(conn, "/Genres", {
      query: {
        UserId: conn.userId,
        ParentId: libId,
        Recursive: true,
        SortBy: "SortName",
        SortOrder: "Ascending",
      },
    });
    const list = (Array.isArray(resp?.Items) ? resp.Items : [])
      .map((g) => (g.Name || "").trim())
      .filter((name) => name !== "")
      .slice(0, 30);
    host.cacheSet(key, JSON.stringify(list));
    return list;
  } catch {
    return [];
  }
}

export function settingsSchema() {
  const conn = getActiveConn();
  const draft = getDraftConn();
  const prefs = getPrefs();
  const libs = getLibraries();
  const users = getCachedUsers();

  const effectiveUrl = draft.serverUrl ?? conn?.serverUrl ?? "";
  const effectiveMode: AuthMode = draft.authMode ?? conn?.authMode ?? "password";
  const effectiveUsername = draft.username ?? conn?.username ?? "";
  const effectiveApiUserId = draft.apiUserId ?? conn?.apiUserId ?? "";
  const qcCode = (draft.quickConnectCode || "").trim();

  const saved = savedCredentials(effectiveUrl, effectiveUsername);
  const hasPassword = Boolean(saved.password);
  const hasApiKey = Boolean(saved.apiKey);
  const hasTmdbKey = Boolean(host.secretGet(SEC_TMDB_KEY));

  const connFields: Array<Record<string, unknown>> = [
    {
      key: "server_url",
      kind: "text",
      label: "服务器地址",
      description: "支持局域网 IP、Tailscale、公网域名或 /jellyfin 反代子路径",
      placeholder: "http://192.168.1.5:8096 或 https://jellyfin.example.com",
      value: effectiveUrl,
      action_id: "set_server_url",
    },
    {
      key: "auth_mode",
      kind: "select",
      label: "认证方式",
      value: effectiveMode,
      action_id: "set_auth_mode",
      options: [
        { value: "password", label: "账号密码登录" },
        { value: "apikey", label: "API 密钥直连" },
        { value: "quickconnect", label: "Quick Connect 快速连接" },
      ],
    },
  ];

  if (effectiveMode === "password") {
    connFields.push(
      {
        key: "username",
        kind: "text",
        label: "用户名",
        placeholder: "请输入 Jellyfin 账号",
        value: effectiveUsername,
        action_id: "set_username",
      },
      {
        key: "password",
        kind: "password",
        label: "密码",
        placeholder: hasPassword ? "已保存密码（留空则保持不变）" : "请输入 Jellyfin 密码",
        value: "",
        has_secret: hasPassword,
        badge: hasPassword ? "已保存" : "",
        action_id: "set_password",
      },
    );
  } else if (effectiveMode === "quickconnect") {
    connFields.push({
      key: "start_quick_connect",
      kind: "button",
      label: "Quick Connect 授权",
      description: qcCode
        ? `请在 Jellyfin 客户端或网页端「Quick Connect」输入 6 位授权码 ${qcCode} 并确认，然后点击下方「测试并保存连接」`
        : "向 Jellyfin 服务器申请 6 位 Quick Connect 授权码，无需输入账号密码",
      badge: qcCode || "",
      action_id: "start_quick_connect",
      button_label: qcCode ? "重新获取授权码" : "获取 Quick Connect 授权码",
    });
    if (qcCode) {
      connFields.push({
        key: "quick_connect_code",
        kind: "text",
        label: "6 位授权码",
        description: "在 Jellyfin 客户端或网页端输入此授权码并批准后，点击「测试并保存连接」完成登录",
        value: qcCode,
        badge: "待确认",
      });
    }
  } else {
    connFields.push({
      key: "api_key",
      kind: "password",
      label: "API 密钥",
      placeholder: hasApiKey ? "已保存 API 密钥（留空则保持不变）" : "请输入 Jellyfin API 密钥",
      value: "",
      has_secret: hasApiKey,
      badge: hasApiKey ? "已保存" : "",
      action_id: "set_api_key",
    });
    if (users.length > 0) {
      connFields.push({
        key: "api_user_id",
        kind: "select",
        label: "绑定用户",
        description: "留空自动选择默认管理员或首个可用用户",
        value: effectiveApiUserId,
        action_id: "set_api_user_id",
        options: [
          { value: "", label: "自动选择默认用户" },
          ...users.map((u) => ({
            value: u.id,
            label: u.isAdmin ? `${u.name} (管理员)` : u.name,
          })),
        ],
      });
    } else {
      connFields.push({
        key: "api_user_id",
        kind: "text",
        label: "绑定用户（可选）",
        description: "可填写用户 ID 或用户名，留空自动选择默认用户",
        placeholder: "留空自动选择",
        value: effectiveApiUserId,
        action_id: "set_api_user_id",
      });
    }
  }

  connFields.push({
    key: "test_and_save",
    kind: "button",
    label: "连接验证",
    description: "验证服务器可达性、凭证有效性与媒体库访问后再保存",
    action_id: "test_and_save",
    button_label: "测试并保存连接",
  });

  if (conn) {
    connFields.push({
      key: "disconnect",
      kind: "button",
      label: "退出连接",
      description: "清除已保存的 Token、密码/API 密钥与服务器授权",
      action_id: "disconnect",
      button_label: "断开并清除凭证",
    });
  }

  const sections: Array<Record<string, unknown>> = [
    {
      id: "connection",
      title: "Jellyfin 服务器连接",
      description: "所有凭证独立保存于 0600 安全存储，不会写入明文配置",
      fields: connFields,
    },
  ];

  if (conn && libs.length > 0) {
    sections.push({
      id: "libraries",
      title: "媒体库显示",
      description: "控制首页最近添加与侧边栏媒体库频道的显示",
      fields: [
        {
          key: "libraries",
          kind: "list",
          label: "已同步媒体库",
          action_id: "manage_libraries",
          items: libs.map((lib) => ({
            id: lib.id,
            title: lib.name,
            badge: collectionTypeBadge(lib.collectionType),
            enabled: lib.enabled,
            has_toggle: true,
          })),
        },
      ],
    });
  }

  sections.push(
    {
      id: "playback",
      title: "播放与语言偏好",
      fields: [
        {
          key: "play_strategy",
          kind: "select",
          label: "播放策略",
          value: prefs.playStrategy,
          action_id: "set_play_strategy",
          options: [
            { value: "direct_first", label: "原片直连优先" },
            { value: "transcode_first", label: "转码兼容优先" },
          ],
        },
        {
          key: "max_bitrate",
          kind: "select",
          label: "最大码率",
          value: prefs.maxBitrate,
          action_id: "set_max_bitrate",
          options: [
            { value: "0", label: "原画" },
            { value: "40000000", label: "40Mbps" },
            { value: "20000000", label: "20Mbps" },
            { value: "8000000", label: "8Mbps" },
            { value: "4000000", label: "4Mbps" },
          ],
        },
        {
          key: "audio_lang",
          kind: "select",
          label: "默认音轨语言",
          value: prefs.audioLang,
          action_id: "set_audio_lang",
          options: [
            { value: "zh", label: "中文" },
            { value: "orig", label: "原声" },
            { value: "ja", label: "日语" },
            { value: "en", label: "英语" },
          ],
        },
        {
          key: "sub_lang",
          kind: "select",
          label: "默认字幕语言",
          value: prefs.subLang,
          action_id: "set_sub_lang",
          options: [
            { value: "zh-Hans", label: "简体中文" },
            { value: "zh-Hant", label: "繁体中文" },
            { value: "en", label: "英语" },
            { value: "off", label: "关闭" },
          ],
        },
      ],
    },
    {
      id: "enhancements",
      title: "弹幕与元数据增强",
      fields: [
        {
          key: "danmu_enabled",
          kind: "toggle",
          label: "启用弹幕匹配",
          description: "自动通过弹弹play 或自建 danmu_api 匹配影视弹幕",
          bool_value: prefs.danmuEnabled,
          action_id: "set_danmu_enabled",
        },
        {
          key: "danmu_api",
          kind: "text",
          label: "自定义弹幕源（可选）",
          description: "留空默认使用 https://api.dandanplay.net，也可填写自建 danmu_api 地址",
          placeholder: "https://api.dandanplay.net",
          value: prefs.danmuApi,
          action_id: "set_danmu_api",
        },
        {
          key: "tmdb_key",
          kind: "password",
          label: "TMDB API 密钥（可选）",
          description: "当 Jellyfin 影片缺少背景图、简介、评分或演职员时自动从 TMDB 补全",
          placeholder: hasTmdbKey ? "已保存 TMDB 密钥（留空不变）" : "填写 TMDB API Key",
          value: "",
          has_secret: hasTmdbKey,
          badge: hasTmdbKey ? "已保存" : "",
          action_id: "set_tmdb_key",
        },
      ],
    },
  );

  const status = conn
    ? `已连接：${conn.serverName}${conn.serverVersion ? " v" + conn.serverVersion : ""} · ${conn.userName} (${conn.origin})`
    : "未配置 Jellyfin 服务器，请填写服务器地址与凭证并点击「测试并保存连接」";

  return {
    title: "MyJellyfin 设置",
    status,
    status_tone: conn ? "ok" : "warn",
    sections,
  };
}

export async function callAction(actionId: string, payload: Record<string, string>) {
  const act = (actionId || "").trim();
  const data = payload || {};

  if (act === "set_server_url") {
    const draft = getDraftConn();
    const nextUrl = payloadVal(data, "value", "server_url", "serverUrl").trim();
    if (draft.quickConnectServerUrl && nextUrl !== draft.quickConnectServerUrl) {
      delete draft.quickConnectCode;
      delete draft.quickConnectServerUrl;
      host.secretDelete(SEC_QC_SECRET);
    }
    dropDraftSecretsForOtherServer(nextUrl);
    draft.serverUrl = nextUrl;
    setDraftConn(draft);
    return { message: "已暂存服务器地址，点击「测试并保存连接」生效", reload: false, schema: settingsSchema() };
  }

  if (act === "set_auth_mode") {
    const raw = payloadVal(data, "value", "auth_mode", "authMode").trim();
    const draft = getDraftConn();
    draft.authMode = normalizeAuthMode(raw);
    setDraftConn(draft);
    return { message: "已切换认证方式", reload: false, schema: settingsSchema() };
  }

  if (act === "set_username") {
    const draft = getDraftConn();
    draft.username = payloadVal(data, "value", "username").trim();
    setDraftConn(draft);
    return { message: "已暂存用户名", reload: false, schema: settingsSchema() };
  }

  if (act === "set_password") {
    const val = payloadVal(data, "value", "password");
    if (val !== "") {
      host.secretSet(SEC_DRAFT_PASSWORD, val);
    }
    return { message: "已暂存密码", reload: false, schema: settingsSchema() };
  }

  if (act === "set_api_key") {
    const val = payloadVal(data, "value", "api_key", "apiKey").trim();
    if (val !== "") {
      host.secretSet(SEC_DRAFT_API_KEY, val);
    }
    return { message: "已暂存 API 密钥", reload: false, schema: settingsSchema() };
  }

  if (act === "set_api_user_id") {
    const draft = getDraftConn();
    draft.apiUserId = payloadVal(data, "value", "api_user_id", "apiUserId").trim();
    setDraftConn(draft);
    return { message: "已暂存绑定用户", reload: false, schema: settingsSchema() };
  }

  if (act === "start_quick_connect") {
    const rawUrl = payloadVal(data, "server_url", "serverUrl", "value").trim() || undefined;
    const qc = await initiateQuickConnect(rawUrl);
    return {
      message: qc.message,
      reload: false,
      schema: settingsSchema(),
    };
  }

  if (act === "test_and_save") {
    const result = await testAndSaveConnection(data);
    return {
      message: result.message,
      reload: true,
      schema: settingsSchema(),
    };
  }

  if (act === "disconnect") {
    disconnectAll();
    return {
      message: "已断开 Jellyfin 连接并清除凭证",
      reload: true,
      schema: settingsSchema(),
    };
  }

  if (act === "manage_libraries" || act === "toggle_library") {
    const subAction = (data.action || "").trim().toLowerCase();
    if (subAction === "refresh") {
      const conn = getActiveConn();
      if (!conn) throw new Error("请先连接 Jellyfin 服务器");
      const libs = await fetchUserViews(conn);
      setLibraries(libs);
      return { message: `已同步 ${libs.length} 个媒体库`, reload: true, schema: settingsSchema() };
    }
    const targetId = payloadVal(data, "id", "library_id", "item_id").trim();
    if (!targetId) {
      throw new Error("缺少媒体库 ID");
    }
    const libs = getLibraries();
    const idx = libs.findIndex((l) => l.id === targetId);
    if (idx < 0) {
      throw new Error(`未找到媒体库：${targetId}`);
    }
    const enabledRaw = data.enabled ?? data.value;
    const nextEnabled = enabledRaw !== undefined && enabledRaw !== "" ? parseBoolFlag(enabledRaw) : !libs[idx].enabled;
    libs[idx] = { ...libs[idx], enabled: nextEnabled };
    setLibraries(libs);
    return {
      message: `${nextEnabled ? "已显示" : "已隐藏"}媒体库「${libs[idx].name}」`,
      reload: true,
      schema: settingsSchema(),
    };
  }

  if (act === "set_danmu_enabled") {
    const prefs = getPrefs();
    const raw = payloadVal(data, "value", "enabled", "bool_value", "danmu_enabled");
    prefs.danmuEnabled = raw !== "" ? parseBoolFlag(raw) : !prefs.danmuEnabled;
    setPrefs(prefs);
    return {
      message: prefs.danmuEnabled ? "已启用弹幕匹配" : "已关闭弹幕匹配",
      reload: false,
      schema: settingsSchema(),
    };
  }

  if (act === "set_danmu_api") {
    const raw = payloadVal(data, "value", "danmu_api").trim();
    const prefs = getPrefs();
    if (raw) {
      const norm = normalizeBaseUrl(raw);
      const nextPrefs: JellyfinPrefs = { ...prefs, danmuApi: norm.baseUrl };
      syncConfiguredOrigins(getActiveConn(), nextPrefs);
      setPrefs(nextPrefs);
      return { message: `已设置自定义弹幕源：${norm.baseUrl}`, reload: false, schema: settingsSchema() };
    }
    const nextPrefs: JellyfinPrefs = { ...prefs, danmuApi: "" };
    syncConfiguredOrigins(getActiveConn(), nextPrefs);
    setPrefs(nextPrefs);
    return { message: "已恢复默认弹弹play 弹幕源", reload: false, schema: settingsSchema() };
  }

  if (act === "set_tmdb_key") {
    const val = payloadVal(data, "value", "tmdb_key").trim();
    if (val) {
      host.secretSet(SEC_TMDB_KEY, val);
    } else {
      host.secretDelete(SEC_TMDB_KEY);
    }
    const baseOverride = payloadVal(data, "tmdb_api_base").trim();
    if (baseOverride !== "") {
      const norm = normalizeBaseUrl(baseOverride);
      const nextPrefs: JellyfinPrefs = { ...getPrefs(), tmdbApiBase: norm.baseUrl };
      syncConfiguredOrigins(getActiveConn(), nextPrefs);
      setPrefs(nextPrefs);
    }
    return {
      message: val ? "已保存 TMDB API 密钥" : "已清除 TMDB API 密钥",
      reload: false,
      schema: settingsSchema(),
    };
  }

  if (act === "set_tmdb_api_base") {
    const raw = payloadVal(data, "value", "tmdb_api_base").trim();
    const prefs = getPrefs();
    if (raw) {
      const norm = normalizeBaseUrl(raw);
      const nextPrefs: JellyfinPrefs = { ...prefs, tmdbApiBase: norm.baseUrl };
      syncConfiguredOrigins(getActiveConn(), nextPrefs);
      setPrefs(nextPrefs);
      return { message: `已设置 TMDB API 地址：${norm.baseUrl}`, reload: false, schema: settingsSchema() };
    }
    const nextPrefs: JellyfinPrefs = { ...prefs, tmdbApiBase: "" };
    syncConfiguredOrigins(getActiveConn(), nextPrefs);
    setPrefs(nextPrefs);
    return { message: "已恢复默认 TMDB 地址", reload: false, schema: settingsSchema() };
  }

  if (act === "set_play_strategy") {
    const raw = payloadVal(data, "value", "play_strategy").trim();
    const prefs = getPrefs();
    prefs.playStrategy = (raw === "transcode_first" ? "transcode_first" : "direct_first") as PlayStrategy;
    setPrefs(prefs);
    return {
      message: prefs.playStrategy === "transcode_first" ? "已切换为转码兼容优先" : "已切换为原片直连优先",
      reload: false,
      schema: settingsSchema(),
    };
  }

  if (act === "set_max_bitrate") {
    const raw = payloadVal(data, "value", "max_bitrate").trim();
    const prefs = getPrefs();
    prefs.maxBitrate = raw || "0";
    setPrefs(prefs);
    return { message: "已更新最大码率偏好", reload: false, schema: settingsSchema() };
  }

  if (act === "set_audio_lang") {
    const raw = payloadVal(data, "value", "audio_lang").trim();
    const prefs = getPrefs();
    prefs.audioLang = raw || "zh";
    setPrefs(prefs);
    return { message: "已更新默认音轨语言", reload: false, schema: settingsSchema() };
  }

  if (act === "set_sub_lang") {
    const raw = payloadVal(data, "value", "sub_lang").trim();
    const prefs = getPrefs();
    prefs.subLang = raw || "zh-Hans";
    setPrefs(prefs);
    return { message: "已更新默认字幕语言", reload: false, schema: settingsSchema() };
  }

  throw new Error(`未知操作：${act}`);
}

export async function authStatus() {
  const conn = getActiveConn();
  if (!conn) {
    return { signed_in: false };
  }
  return {
    signed_in: true,
    user_id: conn.userId,
    nickname: `${conn.userName} @ ${conn.serverName}`,
  };
}

export async function logout() {
  disconnectAll();
}

export async function channels(): Promise<ChannelSpec[]> {
  const conn = getActiveConn();
  if (!conn) {
    return [{ id: "home", title: "首页", kind: "shelves" }];
  }

  const out: ChannelSpec[] = [{ id: "home", title: "首页", kind: "shelves" }];
  const enabledLibs = getLibraries().filter((l) => l.enabled);

  for (const lib of enabledLibs) {
    const genres = await getGenresForLibrary(conn, lib.id);
    out.push({
      id: `lib:${lib.id}`,
      title: lib.name,
      kind: "grid",
      cardAspect: "2:3",
      filters: [
        buildSortFilter(),
        buildStatusFilter(),
        buildGenreFilter(genres),
        buildYearFilter(),
      ],
    });
  }

  out.push(
    {
      id: "favorites",
      title: "我的收藏",
      kind: "grid",
      cardAspect: "2:3",
      filters: [buildSortFilter(), buildYearFilter()],
    },
    {
      id: "boxsets",
      title: "合集",
      kind: "grid",
      cardAspect: "2:3",
      filters: [buildSortFilter()],
    },
  );

  return out;
}

export async function homeFeed(_cursor: string) {
  const conn = getActiveConn();
  if (!conn) {
    return { sections: [], has_more: false };
  }

  const sections: FeedSection[] = [];
  const enabledLibs = getLibraries().filter((l) => l.enabled);

  const resumeRoute = userRoute(conn, "resume", undefined, {
    Limit: 12,
    Recursive: true,
    Fields: DEFAULT_ITEM_FIELDS,
    MediaTypes: "Video",
  });

  const [resumeRes, nextUpRes] = await Promise.all([
    jellyfinRequest<JellyfinItemsResponse>(conn, resumeRoute.path, { query: resumeRoute.query }).catch(() => ({ Items: [] })),
    jellyfinRequest<JellyfinItemsResponse>(conn, "/Shows/NextUp", {
      query: { UserId: conn.userId, Limit: 12, Fields: DEFAULT_ITEM_FIELDS },
    }).catch(() => ({ Items: [] })),
  ]);

  const resumeItems = Array.isArray(resumeRes?.Items) ? resumeRes.Items : [];
  const nextUpItems = Array.isArray(nextUpRes?.Items) ? nextUpRes.Items : [];
  await fillSeriesGenres(conn, [...resumeItems, ...nextUpItems]);

  if (resumeItems.length > 0) {
    sections.push({
      id: "resume",
      type: "resume",
      title: "继续观看",
      more: "resume",
      card_aspect: "16:9",
      cards: resumeItems.map((it) => mapJellyfinItemToCard(conn, it, { landscape: true })),
    });
  }

  if (nextUpItems.length > 0) {
    sections.push({
      id: "nextup",
      type: "nextup",
      title: "接下来播放",
      more: "nextup",
      card_aspect: "16:9",
      cards: nextUpItems.map((it) => mapJellyfinItemToCard(conn, it, { landscape: true })),
    });
  }

  const latestResults = await Promise.all(
    enabledLibs.map(async (lib) => {
      try {
        const latestRoute = userRoute(conn, "latest", undefined, {
          ParentId: lib.id,
          Limit: 12,
          Fields: DEFAULT_ITEM_FIELDS,
        });
        const items = await jellyfinRequest<JellyfinItem[] | JellyfinItemsResponse>(conn, latestRoute.path, {
          query: latestRoute.query,
        });
        const list = Array.isArray(items) ? items : Array.isArray(items?.Items) ? items.Items : [];
        return { lib, list };
      } catch {
        return { lib, list: [] as JellyfinItem[] };
      }
    }),
  );

  await fillSeriesGenres(conn, latestResults.flatMap((r) => r.list));
  for (const { lib, list } of latestResults) {
    if (list.length === 0) continue;
    sections.push({
      id: `latest:${lib.id}`,
      type: "latest",
      title: `最近添加 · ${lib.name}`,
      more: `lib:${lib.id}`,
      card_aspect: "2:3",
      cards: list.map((it) => mapJellyfinItemToCard(conn, it, { landscape: false })),
    });
  }

  return { sections, has_more: false };
}

export async function browseCatalog(q: BrowseQuery) {
  const page = Math.max(1, Math.trunc(q?.page || 1));
  const limit = Math.max(1, Math.min(100, Math.trunc(q?.limit || 24)));
  const conn = getActiveConn();
  if (!conn) {
    return { cards: [], page, has_more: false };
  }

  const startIndex = (page - 1) * limit;
  const filters = q?.filters || {};
  const listTarget = (filters.list || filters.channel || q?.kind || "").trim();
  const searchTerm = (q?.query || "").trim();

  if (!searchTerm && listTarget === "resume") {
    const resumeRoute = userRoute(conn, "resume", undefined, {
      StartIndex: startIndex,
      Limit: limit,
      Recursive: true,
      Fields: DEFAULT_ITEM_FIELDS,
      MediaTypes: "Video",
    });
    const resp = await jellyfinRequest<JellyfinItemsResponse>(conn, resumeRoute.path, { query: resumeRoute.query });
    const items = Array.isArray(resp?.Items) ? resp.Items : [];
    await fillSeriesGenres(conn, items);
    const total = resp?.TotalRecordCount ?? items.length;
    return {
      cards: items.map((it) => mapJellyfinItemToCard(conn, it, { landscape: true })),
      page,
      has_more: startIndex + items.length < total,
      card_aspect: "16:9",
    };
  }

  if (!searchTerm && listTarget === "nextup") {
    const resp = await jellyfinRequest<JellyfinItemsResponse>(conn, "/Shows/NextUp", {
      query: { UserId: conn.userId, StartIndex: startIndex, Limit: limit, Fields: DEFAULT_ITEM_FIELDS },
    });
    const items = Array.isArray(resp?.Items) ? resp.Items : [];
    await fillSeriesGenres(conn, items);
    const total = resp?.TotalRecordCount ?? items.length;
    return {
      cards: items.map((it) => mapJellyfinItemToCard(conn, it, { landscape: true })),
      page,
      has_more: startIndex + items.length < total,
      card_aspect: "16:9",
    };
  }

  let parentId = (filters.parent_id || filters.boxset_id || "").trim();
  let personId = (filters.person_id || "").trim();
  let status = (filters.status || "").trim().toLowerCase();
  let includeItemTypes = "";
  let recursive = true;

  if (listTarget.startsWith("lib:")) {
    parentId = listTarget.slice(4);
    const lib = getLibraries().find((l) => l.id === parentId);
    if (lib) {
      includeItemTypes = includeTypesForLibrary(lib.collectionType);
    }
  } else if (listTarget.startsWith("boxset:")) {
    parentId = listTarget.slice(7);
    recursive = false;
  } else if (listTarget.startsWith("person:")) {
    personId = listTarget.slice(7);
  } else if (listTarget === "favorites") {
    status = "favorites";
  } else if (listTarget === "boxsets") {
    includeItemTypes = "BoxSet";
  } else if (listTarget === "unplayed" || listTarget === "resumable" || listTarget === "played" || listTarget === "all") {
    if (!status) status = listTarget;
  }

  const queryParams: Record<string, string | number | boolean | undefined> = {
    Recursive: recursive,
    Fields: DEFAULT_ITEM_FIELDS,
    StartIndex: startIndex,
    Limit: limit,
  };

  if (parentId) queryParams.ParentId = parentId;
  if (personId) queryParams.PersonIds = personId;

  if (searchTerm) {
    queryParams.SearchTerm = searchTerm;
    queryParams.IncludeItemTypes = includeItemTypes || "Movie,Series,BoxSet,Episode";
  } else if (includeItemTypes) {
    queryParams.IncludeItemTypes = includeItemTypes;
  } else if (!parentId || recursive) {
    queryParams.IncludeItemTypes = "Movie,Series,BoxSet";
  }

  const sort = (filters.sort || q?.sort || "date_added").trim().toLowerCase();
  switch (sort) {
    case "premiere_date":
      queryParams.SortBy = "PremiereDate,SortName";
      queryParams.SortOrder = "Descending";
      break;
    case "rating":
      queryParams.SortBy = "CommunityRating,SortName";
      queryParams.SortOrder = "Descending";
      break;
    case "name":
      queryParams.SortBy = "SortName";
      queryParams.SortOrder = "Ascending";
      break;
    case "random":
      queryParams.SortBy = "Random";
      break;
    default:
      queryParams.SortBy = "DateCreated,SortName";
      queryParams.SortOrder = "Descending";
      break;
  }

  switch (status) {
    case "unplayed":
      queryParams.IsPlayed = false;
      break;
    case "resumable":
      queryParams.Filters = "IsResumable";
      break;
    case "played":
      queryParams.IsPlayed = true;
      break;
    case "favorites":
      queryParams.Filters = "IsFavorite";
      break;
  }

  const genre = (filters.genre || q?.genre || "").trim();
  if (genre) queryParams.Genres = genre;

  const year = (filters.year || q?.year || "").trim();
  if (year) queryParams.Years = year;

  const itemsRoute = userRoute(conn, "items", undefined, queryParams);
  const resp = await jellyfinRequest<JellyfinItemsResponse>(conn, itemsRoute.path, {
    query: itemsRoute.query,
  });
  const items = Array.isArray(resp?.Items) ? resp.Items : [];
  await fillSeriesGenres(conn, items);
  const total = resp?.TotalRecordCount ?? items.length;

  return {
    cards: items.map((it) => mapJellyfinItemToCard(conn, it, { landscape: false })),
    page,
    has_more: startIndex + items.length < total,
    card_aspect: "2:3",
  };
}

export async function suggest(prefix: string) {
  const conn = getActiveConn();
  const term = (prefix || "").trim();
  if (!conn || !term) return [];

  try {
    const resp = await jellyfinRequest<{
      SearchHints?: Array<{
        ItemId?: string;
        Id?: string;
        Name?: string;
        Type?: string;
        ProductionYear?: number;
        Series?: string;
      }>;
    }>(conn, "/Search/Hints", {
      query: {
        UserId: conn.userId,
        SearchTerm: term,
        Limit: 10,
      },
    });
    const hints = Array.isArray(resp?.SearchHints) ? resp.SearchHints : [];
    return hints
      .filter((h) => h && h.Name)
      .map((h) => {
        const subParts: string[] = [];
        if (h.Series) subParts.push(h.Series);
        const kind = kindLabel(h.Type) || h.Type;
        if (kind) subParts.push(kind);
        if (h.ProductionYear) subParts.push(String(h.ProductionYear));
        return {
          label: h.Name!,
          subtitle: subParts.join(" · "),
          variant_id: h.ItemId || h.Id || "",
          playable: h.Type !== "Person" && h.Type !== "Genre",
        };
      });
  } catch {
    return [];
  }
}

export async function detail(itemId: string) {
  const conn = getActiveConn();
  if (!conn) {
    throw new Error("请先在设置中连接 Jellyfin 服务器");
  }
  const id = (itemId || "").trim();
  if (!id) throw new Error("缺少影片 ID");

  const itemRoute = userRoute(conn, "item", id, { Fields: DEFAULT_ITEM_FIELDS });
  const item = await jellyfinRequest<JellyfinItem>(conn, itemRoute.path, { query: itemRoute.query });
  cacheItemSummary(item);

  const prefs = getPrefs();
  const boxsetItemsRoute = userRoute(conn, "items", undefined, { ParentId: id, Fields: DEFAULT_ITEM_FIELDS });
  const [tmdb, related] = await Promise.all([
    enrichItemWithTmdb(item, prefs),
    item.Type === "BoxSet"
      ? jellyfinRequest<JellyfinItemsResponse>(conn, boxsetItemsRoute.path, { query: boxsetItemsRoute.query }).catch(() => ({
          Items: [],
        }))
      : jellyfinRequest<JellyfinItemsResponse>(conn, `/Items/${encodeURIComponent(id)}/Similar`, {
          query: { UserId: conn.userId, Limit: 12, Fields: DEFAULT_ITEM_FIELDS },
        }).catch(() => ({ Items: [] })),
  ]);

  let totalCount = item.RecursiveItemCount || item.ChildCount || 0;
  if (item.Type === "Episode" && item.SeriesId) {
    const seriesRoute = userRoute(conn, "item", item.SeriesId, { Fields: DEFAULT_ITEM_FIELDS });
    const series = await jellyfinRequest<JellyfinItem>(conn, seriesRoute.path, { query: seriesRoute.query }).catch(
      () => null,
    );
    if (series) {
      totalCount = series.RecursiveItemCount || series.ChildCount || totalCount;
      if (!item.Genres?.length) item.Genres = series.Genres;
    }
  }

  const card = mapJellyfinItemToCard(conn, item, { landscape: false });
  if (tmdb) {
    if (!card.backdrop_url && tmdb.backdropUrl) {
      card.backdrop_url = tmdb.backdropUrl;
    }
    if (!card.description && tmdb.overview) {
      card.description = tmdb.overview;
    }
    if (!card.score && tmdb.communityRating) {
      card.score = tmdb.communityRating.toFixed(1);
    }
    if ((!card.directors || card.directors.length === 0) && tmdb.directors && tmdb.directors.length > 0) {
      card.directors = tmdb.directors;
    }
    if ((!card.actors || card.actors.length === 0) && tmdb.actors && tmdb.actors.length > 0) {
      card.actors = tmdb.actors;
    }
  }

  const tags: Array<{ label: string; namespace?: string; action?: string; query?: string; param?: string }> = [];
  const seenTag = new Set<string>();
  const addTag = (label: string, namespace: string, param?: string) => {
    const key = `${namespace}:${label}`;
    if (!label || seenTag.has(key)) return;
    seenTag.add(key);
    tags.push({
      label,
      namespace,
      action: "search",
      query: label,
      param: param || undefined,
    });
  };

  for (const g of card.genres || []) {
    addTag(g, "genre");
  }
  if (Array.isArray(item.People) && item.People.length > 0) {
    for (const p of item.People.slice(0, 16)) {
      if (!p || !p.Name) continue;
      const ns = p.Type === "Director" ? "director" : "actor";
      addTag(p.Name, ns, p.Id ? `person:${p.Id}` : undefined);
    }
  } else {
    for (const d of card.directors || []) addTag(d, "director");
    for (const a of card.actors || []) addTag(a, "actor");
  }

  const relatedItems = Array.isArray(related?.Items) ? related.Items : [];
  const variants = relatedItems.map((rel) => ({
    id: rel.Id,
    title: rel.Name,
    season: rel.ProductionYear ? String(rel.ProductionYear) : "",
    remarks: rel.CommunityRating ? `★ ${rel.CommunityRating.toFixed(1)}` : kindLabel(rel.Type, rel.Genres),
    poster_url: primaryPosterUrl(conn, rel),
  }));

  let episodeProgressText = "";
  if ((item.Type === "Series" || item.Type === "Episode") && totalCount > 0) {
    episodeProgressText = `共 ${totalCount} 集`;
  } else if (item.Type === "BoxSet" && totalCount > 0) {
    episodeProgressText = `合集共 ${totalCount} 部`;
  }

  return {
    card,
    description: card.description,
    current_episode_count: totalCount,
    total_episode_count: totalCount,
    episode_progress_text: episodeProgressText,
    variants,
    tags,
    social: {
      collected: Boolean(item.UserData?.IsFavorite),
      liked: Boolean(item.UserData?.Played),
    },
  };
}

export async function allEpisodes(itemId: string): Promise<EpisodeItem[]> {
  const conn = getActiveConn();
  if (!conn) return [];
  const id = (itemId || "").trim();
  if (!id) return [];

  let item = getCachedItemSummary(id);
  if (!item || !item.Type) {
    const route = userRoute(conn, "item", id, { Fields: DEFAULT_ITEM_FIELDS });
    item = await jellyfinRequest<JellyfinItem>(conn, route.path, { query: route.query });
    cacheItemSummary(item);
  }

  if (item.Type === "Episode" && item.SeriesId) {
    const all = await allEpisodes(item.SeriesId).catch(() => []);
    if (all.some((ep) => ep.id === id)) return all;
  }

  if (item.Type === "Series") {
    const [seasonsResp, epsResp] = await Promise.all([
      jellyfinRequest<JellyfinItemsResponse>(conn, `/Shows/${encodeURIComponent(id)}/Seasons`, {
        query: { UserId: conn.userId },
      }).catch(() => ({ Items: [] })),
      jellyfinRequest<JellyfinItemsResponse>(conn, `/Shows/${encodeURIComponent(id)}/Episodes`, {
        query: {
          UserId: conn.userId,
          Fields: "Overview,MediaSources,UserData,RunTimeTicks,ProviderIds",
        },
      }),
    ]);

    const seasonNameById = new Map<string, string>();
    const seasonNameByNum = new Map<number, string>();
    for (const s of Array.isArray(seasonsResp?.Items) ? seasonsResp.Items : []) {
      if (!s) continue;
      const label = (s.Name || "").trim() || (s.IndexNumber === 0 ? "特别篇" : `第 ${s.IndexNumber || 1} 季`);
      if (s.Id) seasonNameById.set(s.Id, label);
      if (typeof s.IndexNumber === "number") seasonNameByNum.set(s.IndexNumber, label);
    }

    const eps = Array.isArray(epsResp?.Items) ? epsResp.Items : [];
    const episodeOrder: string[] = [];
    const out: EpisodeItem[] = eps.map((ep, idx) => {
      if (!ep.SeriesName && item!.Name) ep.SeriesName = item!.Name;
      if (!ep.SeriesId) ep.SeriesId = id;
      cacheItemSummary(ep);
      episodeOrder.push(ep.Id);

      const sNum = ep.ParentIndexNumber ?? 1;
      const eNum = ep.IndexNumber || idx + 1;
      const track =
        (ep.SeasonId && seasonNameById.get(ep.SeasonId)) ||
        seasonNameByNum.get(sNum) ||
        (ep.SeasonName || "").trim() ||
        (sNum === 0 ? "特别篇" : `第 ${sNum} 季`);

      const durTicks = ep.RunTimeTicks || ep.MediaSources?.[0]?.RunTimeTicks;
      const posSec = ticksToSec(ep.UserData?.PlaybackPositionTicks);
      const durSec = ticksToSec(durTicks);
      const pct = calcProgressPercent(ep.UserData, durTicks);

      return {
        id: ep.Id,
        number: eNum,
        track,
        key: formatEpisodeCode(sNum, eNum),
        title: episodeLabel(ep),
        token: ep.Id,
        playback_count: Array.isArray(ep.MediaSources) && ep.MediaSources.length > 0 ? ep.MediaSources.length : 1,
        duration_sec: durSec,
        position_sec: posSec,
        progress_percent: pct,
        watched: Boolean(ep.UserData?.Played),
      };
    });

    if (episodeOrder.length > 0) {
      host.cacheSet(`series_eps:${id}`, JSON.stringify(episodeOrder));
    }
    return out;
  }

  if (item.Type === "BoxSet") {
    const childrenRoute = userRoute(conn, "items", undefined, { ParentId: id, Fields: DEFAULT_ITEM_FIELDS });
    const childrenResp = await jellyfinRequest<JellyfinItemsResponse>(conn, childrenRoute.path, {
      query: childrenRoute.query,
    });
    const children = Array.isArray(childrenResp?.Items) ? childrenResp.Items : [];
    return children.map((child, idx) => {
      cacheItemSummary(child);
      const durTicks = child.RunTimeTicks || child.MediaSources?.[0]?.RunTimeTicks;
      return {
        id: child.Id,
        number: idx + 1,
        track: item!.Name || "合集",
        title: child.Name || "正片",
        token: child.Id,
        playback_count: Array.isArray(child.MediaSources) && child.MediaSources.length > 0 ? child.MediaSources.length : 1,
        duration_sec: ticksToSec(durTicks),
        position_sec: ticksToSec(child.UserData?.PlaybackPositionTicks),
        progress_percent: calcProgressPercent(child.UserData, durTicks),
        watched: Boolean(child.UserData?.Played),
      };
    });
  }

  const durTicks = item.RunTimeTicks || item.MediaSources?.[0]?.RunTimeTicks;
  const eNum = item.IndexNumber || 1;
  return [
    {
      id: item.Id,
      number: eNum,
      track: item.Type === "Episode" ? item.SeasonName || `第 ${item.ParentIndexNumber || 1} 季` : "正片",
      key: item.Type === "Episode" ? formatEpisodeCode(item.ParentIndexNumber, item.IndexNumber) : "movie",
      title: item.Type === "Episode" ? episodeLabel(item) : "正片",
      token: item.Id,
      playback_count: Array.isArray(item.MediaSources) && item.MediaSources.length > 0 ? item.MediaSources.length : 1,
      duration_sec: ticksToSec(durTicks),
      position_sec: ticksToSec(item.UserData?.PlaybackPositionTicks),
      progress_percent: calcProgressPercent(item.UserData, durTicks),
      watched: Boolean(item.UserData?.Played),
    },
  ];
}

export async function episodes(itemId: string, offset: number, limit: number) {
  const all = await allEpisodes(itemId);
  const start = Math.max(0, Math.trunc(offset || 0));
  const size = Math.max(1, Math.trunc(limit || 50));
  const slice = all.slice(start, start + size);
  return {
    episodes: slice,
    offset: start,
    limit: size,
    total_count: all.length,
    has_more: start + slice.length < all.length,
  };
}

export async function interact(workId: string, action: string, on: boolean) {
  const conn = getActiveConn();
  if (!conn) {
    throw new Error("请先连接 Jellyfin 服务器");
  }
  const id = (workId || "").trim();
  if (!id) throw new Error("缺少影片 ID");

  const method = on ? "POST" : "DELETE";
  const act = (action || "").trim().toLowerCase();

  if (act === "collect") {
    const route = userRoute(conn, "favorite", id);
    await jellyfinPostNoContent(conn, route.path, { method, query: route.query });
    return;
  }
  if (act === "watched" || act === "like") {
    const route = userRoute(conn, "played", id);
    await jellyfinPostNoContent(conn, route.path, { method, query: route.query });
    return;
  }
  throw new Error(`不支持的交互操作：${action}`);
}

function normalizeContainer(raw?: string): string {
  const first = (raw || "").split(",")[0].trim().toLowerCase();
  if (first === "matroska" || first === "mkv") return "mkv";
  if (first === "mp4" || first === "m4v" || first === "mov") return "mp4";
  if (first === "webm") return "webm";
  if (first === "ts" || first === "mpegts" || first === "m2ts") return "ts";
  return first || "mp4";
}

function normalizeSubtitleFormat(codec?: string): string {
  const c = (codec || "").trim().toLowerCase();
  if (c === "subrip" || c === "srt") return "srt";
  if (c === "ass") return "ass";
  if (c === "ssa") return "ssa";
  if (c === "webvtt" || c === "vtt") return "vtt";
  return "";
}

function scoreSubtitleMatch(s: JellyfinMediaStream, subLang: string): number {
  if (subLang === "off") return -1;
  const lang = (s.Language || "").toLowerCase();
  const title = `${s.DisplayTitle || ""} ${s.Title || ""} ${s.DisplayLanguage || ""}`.toLowerCase();

  const isChinese =
    lang === "chi" ||
    lang === "zho" ||
    lang === "zh" ||
    lang.startsWith("zh-") ||
    lang === "chs" ||
    lang === "cht" ||
    title.includes("中") ||
    title.includes("chinese") ||
    title.includes("chs") ||
    title.includes("cht") ||
    title.includes("简") ||
    title.includes("繁");

  if (subLang === "zh-Hans") {
    if (lang === "zh-cn" || lang === "zh-hans" || lang === "chs" || title.includes("简") || title.includes("chs") || title.includes("sc")) {
      return 100;
    }
    if (isChinese && !title.includes("繁") && !title.includes("cht")) return 80;
    if (isChinese) return 40;
    return 0;
  }

  if (subLang === "zh-Hant") {
    if (lang === "zh-tw" || lang === "zh-hk" || lang === "zh-hant" || lang === "cht" || title.includes("繁") || title.includes("cht") || title.includes("tc")) {
      return 100;
    }
    if (isChinese) return 50;
    return 0;
  }

  if (subLang === "en") {
    if (lang === "eng" || lang === "en" || title.includes("english") || title.includes("英")) return 100;
    return 0;
  }

  return s.IsDefault ? 50 : 0;
}

function scoreAudioMatch(s: JellyfinMediaStream, audioLang: string): number {
  const lang = (s.Language || "").toLowerCase();
  const title = `${s.DisplayTitle || ""} ${s.Title || ""} ${s.DisplayLanguage || ""}`.toLowerCase();

  if (audioLang === "zh") {
    if (lang === "chi" || lang === "zho" || lang === "zh" || lang === "cmn" || title.includes("国语") || title.includes("中文") || title.includes("普通话")) {
      return 100;
    }
    return 0;
  }
  if (audioLang === "ja") {
    if (lang === "jpn" || lang === "ja" || title.includes("日语") || title.includes("japanese")) return 100;
    return 0;
  }
  if (audioLang === "en") {
    if (lang === "eng" || lang === "en" || title.includes("英语") || title.includes("english")) return 100;
    return 0;
  }
  return s.IsDefault ? 100 : 10;
}

function channelLayoutLabel(channels?: number, layout?: string): string {
  if (layout) return layout;
  if (!channels) return "";
  if (channels >= 8) return "7.1";
  if (channels >= 6) return "5.1";
  if (channels === 2) return "2.0";
  return `${channels}ch`;
}

function friendlyLanguageName(lang?: string): string {
  const l = (lang || "").trim().toLowerCase();
  switch (l) {
    case "chi":
    case "zho":
    case "zh":
    case "cmn":
      return "国语";
    case "yue":
      return "粤语";
    case "eng":
    case "en":
      return "英语";
    case "jpn":
    case "ja":
      return "日语";
    case "kor":
    case "ko":
      return "韩语";
    default:
      return lang || "默认";
  }
}

function formatAudioLabel(s: JellyfinMediaStream): string {
  if (s.DisplayTitle && s.DisplayTitle.trim()) return s.DisplayTitle.trim();
  const parts: string[] = [];
  parts.push(s.Title ? s.Title.trim() : friendlyLanguageName(s.Language));
  if (s.Codec) parts.push(s.Codec.toUpperCase());
  const ch = channelLayoutLabel(s.Channels, s.ChannelLayout);
  if (ch) parts.push(ch);
  return parts.join(" ");
}

function formatSubtitleLabel(s: JellyfinMediaStream, fmt: string): string {
  if (s.DisplayTitle && s.DisplayTitle.trim()) return s.DisplayTitle.trim();
  const parts: string[] = [];
  parts.push(s.Title ? s.Title.trim() : friendlyLanguageName(s.Language));
  parts.push(fmt.toUpperCase());
  if (s.IsForced) parts.push("强制");
  return parts.join(" · ");
}

const CODEC_NAMES: Record<string, string> = {
  hevc: "HEVC",
  h265: "HEVC",
  h264: "H.264",
  avc: "H.264",
  truehd: "TrueHD",
  mpeg2video: "MPEG-2",
  vc1: "VC-1",
  dca: "DTS",
};

function codecName(codec?: string): string {
  const c = (codec || "").trim().toLowerCase();
  if (c.startsWith("pcm")) return "PCM";
  return CODEC_NAMES[c] || c.toUpperCase();
}

function resolutionLabel(s: JellyfinMediaStream): string {
  const w = s.Width || 0;
  const h = s.Height || 0;
  if (w >= 3800 || h >= 2000) return "4K";
  if (w >= 1900 || h >= 1000) return "1080p";
  if (w >= 1200 || h >= 700) return "720p";
  return h > 0 ? `${h}p` : "";
}

function fileSizeLabel(size?: number): string {
  if (!size || size <= 0) return "";
  const gb = size / 1024 ** 3;
  return gb >= 1 ? `${gb.toFixed(1)}G` : `${Math.max(1, Math.round(size / 1024 ** 2))}M`;
}

function mediaSourceSpec(ms: JellyfinMediaSource, index: number): string {
  const streams = (ms.MediaStreams || []).filter((s) => s);
  const video = streams.find((s) => s.Type === "Video");
  const audios = streams.filter((s) => s.Type === "Audio");
  const audio = audios.find((s) => s.IsDefault) || audios[0];
  const words = (...parts: string[]) => parts.filter((p) => p).join(" ");
  const parts = [
    video ? words(resolutionLabel(video), videoRange(video), codecName(video.Codec)) : "",
    audio ? words(codecName(audio.Codec), channelLayoutLabel(audio.Channels), hasAtmos(audio) ? "Atmos" : "") : "",
    fileSizeLabel(ms.Size),
  ].filter((p) => p);
  if (parts.length > 0) return parts.join(" · ");
  return ms.Container ? normalizeContainer(ms.Container).toUpperCase() : `片源 ${index + 1}`;
}

function mediaSourceLabels(sources: JellyfinMediaSource[]): string[] {
  const specs = sources.map(mediaSourceSpec);
  return specs.map((spec, i) => (specs.filter((s) => s === spec).length > 1 ? `${spec} · 片源 ${i + 1}` : spec));
}

function resolveServerRelativeUrl(conn: ActiveConnection, rawUrl: string): { raw: string; parsed: URL; sameOrigin: boolean } | null {
  const trimmed = (rawUrl || "").trim();
  if (!trimmed) return null;
  let raw: string;
  if (/^https?:\/\//i.test(trimmed)) {
    raw = trimmed;
  } else {
    const root = apiRoot(conn);
    const rootPath = root.slice(conn.origin.length);
    const rel = trimmed.startsWith("/") ? trimmed : "/" + trimmed;
    raw = rootPath && (rel === rootPath || rel.startsWith(rootPath + "/")) ? `${conn.origin}${rel}` : `${root}${rel}`;
  }
  try {
    const parsed = new URL(raw);
    return { raw, parsed, sameOrigin: parsed.origin === conn.origin };
  } catch {
    return null;
  }
}

// TranscodeLimit is the most a transcoded line may be. Neither server's
// master.m3u8 knows MaxStreamingBitrate: without these it sends the source as is.
interface TranscodeLimit {
  width: number;
  height: number;
  bitrate: number;
}

// capParam lowers a number in the server's own address. It reads names in any
// case, so a second spelling of one must not be added.
function capParam(u: URL, name: string, limit: number): void {
  let key = name;
  u.searchParams.forEach((_, k) => {
    if (k.toLowerCase() === name.toLowerCase()) key = k;
  });
  const current = Number(u.searchParams.get(key));
  if (!(current > 0 && current <= limit)) u.searchParams.set(key, String(limit));
}

function buildHlsUrl(
  conn: ActiveConnection,
  itemId: string,
  ms: JellyfinMediaSource,
  playSessionId: string,
  token: string,
  audioStreamIndex: number | undefined,
  limit: TranscodeLimit,
  useServerTranscodingUrl: boolean,
): string {
  if (useServerTranscodingUrl && ms.TranscodingUrl) {
    const resolved = resolveServerRelativeUrl(conn, ms.TranscodingUrl);
    if (resolved) {
      // Another host's address is used as-is, without appending this server's token.
      if (!resolved.sameOrigin) return resolved.raw;
      const u = resolved.parsed;
      if (!u.searchParams.get("api_key") && !u.searchParams.get("ApiKey")) {
        u.searchParams.set("api_key", token);
      }
      if (audioStreamIndex !== undefined) u.searchParams.set("AudioStreamIndex", String(audioStreamIndex));
      capParam(u, "MaxWidth", limit.width);
      capParam(u, "MaxHeight", limit.height);
      capParam(u, "VideoBitrate", limit.bitrate);
      return u.toString();
    }
  }

  return buildApiUrl(conn, `/Videos/${encodeURIComponent(itemId)}/master.m3u8`, {
    MediaSourceId: ms.Id,
    PlaySessionId: playSessionId,
    DeviceId: getOrCreateDeviceId(),
    VideoCodec: "h264",
    AudioCodec: "aac",
    AudioStreamIndex: audioStreamIndex,
    MaxWidth: limit.width,
    MaxHeight: limit.height,
    VideoBitrate: limit.bitrate,
    TranscodingMaxAudioChannels: 2,
    SegmentContainer: "ts",
    MinSegments: 1,
    BreakOnNonKeyFrames: true,
    api_key: token,
  });
}

function extractSubtitles(
  conn: ActiveConnection,
  itemId: string,
  ms: JellyfinMediaSource,
  token: string,
  subLang: string,
): SubtitleTrack[] {
  const streams = (ms.MediaStreams || []).filter((s) => s && s.Type === "Subtitle");
  const candidates: Array<{ track: SubtitleTrack; score: number }> = [];

  for (const s of streams) {
    const fmt = normalizeSubtitleFormat(s.Codec);
    if (!fmt) continue;

    let url = "";
    if (s.DeliveryUrl && s.DeliveryUrl.trim()) {
      const resolved = resolveServerRelativeUrl(conn, s.DeliveryUrl);
      if (resolved && resolved.sameOrigin) {
        const u = resolved.parsed;
        if (!u.searchParams.get("api_key") && !u.searchParams.get("ApiKey")) {
          u.searchParams.set("api_key", token);
        }
        url = u.toString();
      }
    }
    if (!url) {
      url = buildApiUrl(
        conn,
        `/Videos/${encodeURIComponent(itemId)}/${encodeURIComponent(ms.Id)}/Subtitles/${s.Index}/Stream.${fmt}`,
        { api_key: token },
      );
    }

    const score = scoreSubtitleMatch(s, subLang);
    candidates.push({
      score,
      track: {
        id: `sub:${ms.Id}:${s.Index}`,
        label: formatSubtitleLabel(s, fmt),
        lang: s.Language || "",
        format: fmt,
        url,
        default: false,
        forced: Boolean(s.IsForced),
      },
    });
  }

  if (subLang !== "off" && candidates.length > 0) {
    let bestIdx = -1;
    let bestScore = 0;
    for (let i = 0; i < candidates.length; i++) {
      if (candidates[i].score > bestScore) {
        bestScore = candidates[i].score;
        bestIdx = i;
      }
    }
    if (bestIdx >= 0) {
      candidates[bestIdx].track.default = true;
    }
  }

  return candidates.map((c) => c.track);
}

function extractAudioTracks(
  conn: ActiveConnection,
  itemId: string,
  ms: JellyfinMediaSource,
  playSessionId: string,
  token: string,
  audioLang: string,
  limit: TranscodeLimit,
  overrideAudioIdx?: number,
): { tracks: AudioTrack[]; defaultIndex?: number } {
  const streams = (ms.MediaStreams || []).filter((s) => s && s.Type === "Audio");
  if (streams.length === 0) return { tracks: [] };

  let chosenIdx = -1;
  if (overrideAudioIdx !== undefined) {
    chosenIdx = streams.findIndex((s) => s.Index === overrideAudioIdx);
  }
  if (chosenIdx < 0) {
    let bestScore = -1;
    for (let i = 0; i < streams.length; i++) {
      const sc = scoreAudioMatch(streams[i], audioLang);
      if (sc > bestScore) {
        bestScore = sc;
        chosenIdx = i;
      }
    }
  }
  if (chosenIdx < 0) chosenIdx = 0;

  const tracks: AudioTrack[] = streams.map((s, idx) => ({
    id: `audio:${s.Index}`,
    index: s.Index,
    label: formatAudioLabel(s),
    lang: s.Language || "",
    codec: (s.Codec || "").toUpperCase(),
    channels: s.Channels || 0,
    stream_url: buildHlsUrl(conn, itemId, ms, playSessionId, token, s.Index, limit, false),
    transcoded: true,
    default: idx === chosenIdx,
  }));

  return { tracks, defaultIndex: streams[chosenIdx]?.Index };
}

function parsePreferredAudioIndex(preferredProviderID: string): number | undefined {
  const m = /(?:^|[:|])audio:(\d+)/i.exec((preferredProviderID || "").trim());
  if (!m) return undefined;
  const n = Number.parseInt(m[1], 10);
  return Number.isFinite(n) ? n : undefined;
}

async function resolvePlaybackInternal(episodeToken: string, preferredProviderID: string) {
  const conn = getActiveConn();
  if (!conn) {
    throw new Error("请先在设置中连接 Jellyfin 服务器");
  }
  const token = getActiveToken();
  let itemId = (episodeToken || "").trim();
  if (!itemId) throw new Error("缺少播放项 ID");

  let item = getCachedItemSummary(itemId);
  if (!item || !item.Type) {
    try {
      const route = userRoute(conn, "item", itemId, { Fields: DEFAULT_ITEM_FIELDS });
      item = await jellyfinRequest<JellyfinItem>(conn, route.path, { query: route.query });
      cacheItemSummary(item);
    } catch {
      item = null;
    }
  }

  if (item && item.Type === "Series") {
    const eps = await allEpisodes(item.Id);
    const chosenEp =
      eps.find((e) => e.position_sec && e.position_sec > 0 && !e.watched) || eps.find((e) => !e.watched) || eps[0];
    if (chosenEp) {
      itemId = chosenEp.token;
      item = getCachedItemSummary(itemId) || item;
    }
  }

  const prefs = getPrefs();
  const configuredBitrate = Number.parseInt(prefs.maxBitrate, 10) || 0;
  const requestMaxBitrate = configuredBitrate > 0 ? configuredBitrate : 140_000_000;
  const limit1080: TranscodeLimit = { width: 1920, height: 1080, bitrate: Math.min(20_000_000, requestMaxBitrate) };
  const limit720: TranscodeLimit = { width: 1280, height: 720, bitrate: Math.min(8_000_000, requestMaxBitrate) };

  const pbResp = await jellyfinRequest<JellyfinPlaybackInfoResponse>(conn, `/Items/${encodeURIComponent(itemId)}/PlaybackInfo`, {
    method: "POST",
    query: {
      UserId: conn.userId,
      AutoOpenLiveStream: true,
    },
    body: {
      UserId: conn.userId,
      MaxStreamingBitrate: requestMaxBitrate,
      AutoOpenLiveStream: true,
      DeviceProfile: {
        Name: "MyDouyin Native",
        MaxStreamingBitrate: requestMaxBitrate,
        DirectPlayProfiles: [
          {
            Container: "mp4,m4v,mkv,webm,mov,ts,m2ts",
            Type: "Video",
            VideoCodec: "h264,hevc,h265,vp9,av1",
            AudioCodec: "aac,mp3,ac3,eac3,flac,opus,dts,truehd",
          },
          {
            Container: "mp3,aac,flac,ogg,wav,m4a",
            Type: "Audio",
          },
        ],
        TranscodingProfiles: [
          {
            Container: "ts",
            Type: "Video",
            VideoCodec: "h264",
            AudioCodec: "aac",
            Protocol: "hls",
            Context: "Streaming",
            MaxAudioChannels: "2",
            MinSegments: "1",
            BreakOnNonKeyFrames: true,
          },
        ],
        SubtitleProfiles: [
          { Format: "srt", Method: "External" },
          { Format: "ass", Method: "External" },
          { Format: "ssa", Method: "External" },
          { Format: "vtt", Method: "External" },
        ],
      },
    },
  });

  const mediaSources = Array.isArray(pbResp?.MediaSources) ? pbResp.MediaSources : [];
  if (mediaSources.length === 0) {
    throw new Error("Jellyfin 未返回可用的播放片源");
  }

  const playSessionId = (pbResp.PlaySessionId || host.randomHex(12)).trim();
  const overrideAudioIdx = parsePreferredAudioIndex(preferredProviderID);
  const directFirst = prefs.playStrategy !== "transcode_first";

  const lines: LineOption[] = [];
  const verLabels = mediaSourceLabels(mediaSources);

  for (let i = 0; i < mediaSources.length; i++) {
    const ms = mediaSources[i];
    const verLabel = verLabels[i];
    const subtitles = extractSubtitles(conn, itemId, ms, token, prefs.subLang);
    const { tracks: audioTracks, defaultIndex: audioIdx } = extractAudioTracks(
      conn,
      itemId,
      ms,
      playSessionId,
      token,
      prefs.audioLang,
      limit1080,
      overrideAudioIdx,
    );

    if (ms.SupportsDirectPlay !== false) {
      const container = normalizeContainer(ms.Container);
      const directUrl = buildApiUrl(conn, `/Videos/${encodeURIComponent(itemId)}/stream.${container}`, {
        Static: true,
        MediaSourceId: ms.Id,
        PlaySessionId: playSessionId,
        Tag: ms.ETag || undefined,
        api_key: token,
      });
      lines.push({
        id: `direct:${ms.Id}`,
        provider_id: `direct:${ms.Id}`,
        label: `原片直连 · ${verLabel}`,
        url: directUrl,
        url_kind: container,
        preference_weight: (directFirst ? 100 : 40) - i * 5,
        quality: verLabel,
        media_source_id: ms.Id,
        play_session_id: playSessionId,
        subtitles,
        audio_tracks: audioTracks,
      });
    }

    if (i === 0 || ms.SupportsDirectPlay === false) {
      const hls1080Url = buildHlsUrl(
        conn,
        itemId,
        ms,
        playSessionId,
        token,
        audioIdx,
        limit1080,
        Boolean(ms.TranscodingUrl) && overrideAudioIdx === undefined,
      );
      lines.push({
        id: `hls1080:${ms.Id}`,
        provider_id: `hls1080:${ms.Id}`,
        label: mediaSources.length > 1 && i > 0 ? `服务器转码 · 1080p · ${verLabel}` : "服务器转码 · 1080p",
        url: hls1080Url,
        url_kind: "hls",
        transcoded: true,
        preference_weight: (directFirst ? 60 : 100) - i * 5,
        quality: "1080p",
        media_source_id: ms.Id,
        play_session_id: playSessionId,
        subtitles,
        audio_tracks: audioTracks,
      });

      const hls720Url = buildHlsUrl(conn, itemId, ms, playSessionId, token, audioIdx, limit720, false);
      lines.push({
        id: `hls720:${ms.Id}`,
        provider_id: `hls720:${ms.Id}`,
        label: mediaSources.length > 1 && i > 0 ? `服务器转码 · 720p · ${verLabel}` : "服务器转码 · 720p",
        url: hls720Url,
        url_kind: "hls",
        transcoded: true,
        preference_weight: (directFirst ? 50 : 90) - i * 5,
        quality: "720p",
        media_source_id: ms.Id,
        play_session_id: playSessionId,
        subtitles,
        audio_tracks: audioTracks,
      });
    }
  }

  lines.sort((a, b) => (b.preference_weight || 0) - (a.preference_weight || 0));

  let selectedLine: LineOption = lines[0];
  const pref = (preferredProviderID || "").trim();
  if (overrideAudioIdx !== undefined) {
    const primaryMs = mediaSources[0];
    const hlsForAudio = buildHlsUrl(conn, itemId, primaryMs, playSessionId, token, overrideAudioIdx, limit1080, false);
    const baseSub = lines[0]?.subtitles || [];
    const baseAudio = lines[0]?.audio_tracks || [];
    const matchedTrack = baseAudio.find((t) => t.index === overrideAudioIdx);
    selectedLine = {
      id: `audio:${overrideAudioIdx}`,
      provider_id: `audio:${overrideAudioIdx}`,
      label: matchedTrack ? `音轨切换 · ${matchedTrack.label}` : `音轨 #${overrideAudioIdx}`,
      url: hlsForAudio,
      url_kind: "hls",
      transcoded: true,
      preference_weight: 120,
      quality: "1080p",
      media_source_id: primaryMs.Id,
      play_session_id: playSessionId,
      subtitles: baseSub,
      audio_tracks: baseAudio,
    };
  } else if (pref) {
    const exact = lines.find((l) => l.provider_id === pref || l.id === pref);
    if (exact) selectedLine = exact;
  }

  let prevToken = "";
  let nextToken = "";
  if (item?.SeriesId) {
    const order = parseJSON<string[]>(host.cacheGet(`series_eps:${item.SeriesId}`));
    if (Array.isArray(order)) {
      const pos = order.indexOf(itemId);
      if (pos > 0) prevToken = order[pos - 1];
      if (pos >= 0 && pos + 1 < order.length) nextToken = order[pos + 1];
    }
  }

  const displayName = item
    ? item.Type === "Episode" && item.SeriesName
      ? `${item.SeriesName} ${episodeLabel(item)}`.trim()
      : item.Name
    : itemId;

  const durationSec = ticksToSec(item?.RunTimeTicks || mediaSources[0]?.RunTimeTicks);
  const resumePositionSec = ticksToSec(item?.UserData?.PlaybackPositionTicks);

  return {
    itemId,
    displayName,
    episodeNumber: item?.IndexNumber || 1,
    prevToken,
    nextToken,
    lines,
    selectedLine,
    durationSec,
    resumePositionSec,
    playSessionId,
    headers: buildJellyfinHeaders(token),
    apiBase: apiRoot(conn),
  };
}

export async function resolveEpisode(episodeToken: string) {
  const res = await resolvePlaybackInternal(episodeToken, "");
  return {
    episode_id: res.itemId,
    episode_token: res.itemId,
    display_name: res.displayName,
    episode_number: res.episodeNumber,
    prev_episode_token: res.prevToken,
    next_episode_token: res.nextToken,
    lines: res.lines,
  };
}

export async function resolvePlayable(episodeToken: string, preferredProviderID: string) {
  const res = await resolvePlaybackInternal(episodeToken, preferredProviderID);
  const line = res.selectedLine;
  const playSessionId = line.play_session_id || res.playSessionId;
  const playMethod = line.transcoded ? "Transcode" : "DirectPlay";
  if (playSessionId) {
    host.cacheSet(`play_method:${playSessionId}`, playMethod);
  }
  if (line.media_source_id) {
    host.cacheSet(`play_method_ms:${line.media_source_id}`, playMethod);
  }
  return {
    stream_url: line.url,
    url_kind: line.url_kind,
    transcoded: Boolean(line.transcoded),
    provider_id: line.provider_id,
    label: line.label,
    headers: res.headers,
    episode_id: res.itemId,
    episode_token: res.itemId,
    display_name: res.displayName,
    next_episode_token: res.nextToken,
    lines: res.lines,
    subtitles: line.subtitles || [],
    subtitle_lang: getPrefs().subLang,
    audio_tracks: line.audio_tracks || [],
    resume_position_sec: res.resumePositionSec,
    duration_sec: res.durationSec,
    play_session_id: playSessionId,
    media_source_id: line.media_source_id || "",
  };
}

export async function danmaku(episodeId: string): Promise<DanmakuItem[]> {
  const conn = getActiveConn();
  if (!conn) return [];
  const prefs = getPrefs();
  if (!prefs.danmuEnabled) return [];

  const id = (episodeId || "").trim();
  if (!id) return [];

  let item = getCachedItemSummary(id);
  if (!item || !item.Name) {
    try {
      const route = userRoute(conn, "item", id, {
        Fields: "Overview,ProviderIds,SeriesName,IndexNumber,ParentIndexNumber,ProductionYear",
      });
      item = await jellyfinRequest<JellyfinItem>(conn, route.path, { query: route.query });
      cacheItemSummary(item);
    } catch {
      return [];
    }
  }
  return fetchDanmakuForItem(item, prefs);
}

function resolvePlayMethod(playSessionId: string, mediaSourceId: string): "Transcode" | "DirectPlay" {
  if (playSessionId) {
    const cached = host.cacheGet(`play_method:${playSessionId}`);
    if (cached === "Transcode" || cached === "DirectPlay") return cached;
  }
  if (mediaSourceId) {
    const lower = mediaSourceId.toLowerCase();
    if (lower.startsWith("hls") || lower.includes("transcode")) return "Transcode";
    const cached = host.cacheGet(`play_method_ms:${mediaSourceId}`);
    if (cached === "Transcode" || cached === "DirectPlay") return cached;
  }
  return "DirectPlay";
}

export async function reportPlayProgress(ev: PlayProgressEvent): Promise<void> {
  const conn = getActiveConn();
  if (!conn || !ev) return;

  const itemId = (ev.episode_id || ev.episode_token || ev.work_id || "").trim();
  if (!itemId) return;

  const positionTicks = Math.max(0, Math.round((ev.position_sec || 0) * TICKS_PER_SECOND));
  const mediaSourceId = (ev.media_source_id || itemId).trim();
  const playSessionId = (ev.play_session_id || "").trim();
  const eventType = (ev.event || "progress").trim().toLowerCase();
  const playMethod = resolvePlayMethod(playSessionId, mediaSourceId);

  if (eventType === "start") {
    await jellyfinPostNoContent(conn, "/Sessions/Playing", {
      method: "POST",
      body: {
        ItemId: itemId,
        MediaSourceId: mediaSourceId,
        PlaySessionId: playSessionId,
        PositionTicks: positionTicks,
        IsPaused: false,
        CanSeek: true,
        PlayMethod: playMethod,
      },
    });
    return;
  }

  if (eventType === "stop") {
    await jellyfinPostNoContent(conn, "/Sessions/Playing/Stopped", {
      method: "POST",
      body: {
        ItemId: itemId,
        MediaSourceId: mediaSourceId,
        PlaySessionId: playSessionId,
        PositionTicks: positionTicks,
      },
    });
    if (ev.duration_sec && ev.duration_sec > 0 && (ev.position_sec || 0) / ev.duration_sec >= 0.92) {
      const playedRoute = userRoute(conn, "played", itemId);
      await jellyfinPostNoContent(conn, playedRoute.path, { method: "POST", query: playedRoute.query });
    }
    return;
  }

  await jellyfinPostNoContent(conn, "/Sessions/Playing/Progress", {
    method: "POST",
    body: {
      ItemId: itemId,
      MediaSourceId: mediaSourceId,
      PlaySessionId: playSessionId,
      PositionTicks: positionTicks,
      IsPaused: eventType === "pause" || Boolean(ev.paused),
      CanSeek: true,
      PlayMethod: playMethod,
      EventName: eventType === "pause" ? "Pause" : "TimeUpdate",
    },
  });
}
