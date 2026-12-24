// Dandanplay & self-hosted danmu_api danmaku matcher for MyJellyfin.

import {
  DEFAULT_DANMU_API,
  formatEpisodeCode,
  JellyfinItem,
  JellyfinPrefs,
  normalizeBaseUrl,
} from "./api.ts";

export interface DanmakuItem {
  time_ms: number;
  text: string;
  color: number;
  mode: number;
}

interface DandanEpisodeMatch {
  episodeId: number | string;
  episodeTitle?: string;
}

interface DandanAnimeMatch {
  animeId?: number | string;
  animeTitle?: string;
  type?: string;
  episodes?: DandanEpisodeMatch[];
}

interface DandanSearchResponse {
  animes?: DandanAnimeMatch[];
}

interface DandanComment {
  cid?: number | string;
  p?: string; // "timeSec,mode,colorDec,uid"
  m?: string; // danmaku text
}

interface DandanCommentResponse {
  comments?: DandanComment[];
}

function resolveDanmuBase(prefs: JellyfinPrefs): string {
  if (prefs.danmuApi) {
    try {
      return normalizeBaseUrl(prefs.danmuApi).baseUrl;
    } catch {
      return DEFAULT_DANMU_API;
    }
  }
  return DEFAULT_DANMU_API;
}

function pickBestEpisodeId(
  animes: DandanAnimeMatch[],
  epNum: number,
  seasonNum: number,
): string {
  const code = formatEpisodeCode(seasonNum, epNum).toLowerCase();
  const epMarker = epNum > 0 ? String(epNum) : "";

  for (const anime of animes) {
    const eps = Array.isArray(anime.episodes) ? anime.episodes : [];
    if (eps.length === 0) continue;
    if (code) {
      const exactCode = eps.find((e) => (e.episodeTitle || "").toLowerCase().includes(code));
      if (exactCode && exactCode.episodeId !== undefined && exactCode.episodeId !== "") {
        return String(exactCode.episodeId);
      }
    }
    if (epMarker) {
      const exactNum = eps.find((e) => {
        const title = (e.episodeTitle || "").trim();
        return (
          title.includes(`第${epMarker}集`) ||
          title.includes(`第${epMarker}话`) ||
          new RegExp(`\\b0?${epMarker}\\b`).test(title)
        );
      });
      if (exactNum && exactNum.episodeId !== undefined && exactNum.episodeId !== "") {
        return String(exactNum.episodeId);
      }
    }
    if (eps[0] && eps[0].episodeId !== undefined && eps[0].episodeId !== "") {
      return String(eps[0].episodeId);
    }
  }
  return "";
}

function parseDandanComments(comments: DandanComment[]): DanmakuItem[] {
  const out: DanmakuItem[] = [];
  for (const c of comments) {
    if (!c || typeof c.m !== "string") continue;
    const text = c.m.trim();
    if (!text) continue;

    let timeMs = 0;
    let mode = 1;
    let color = 0xffffff;

    if (typeof c.p === "string" && c.p.trim() !== "") {
      const parts = c.p.split(",");
      if (parts.length >= 1) {
        const sec = Number.parseFloat(parts[0].trim());
        if (Number.isFinite(sec) && sec >= 0) {
          timeMs = Math.round(sec * 1000);
        }
      }
      if (parts.length >= 2) {
        const m = Number.parseInt(parts[1].trim(), 10);
        if (m === 1 || m === 4 || m === 5) {
          mode = m;
        }
      }
      if (parts.length >= 3) {
        const dec = Number.parseInt(parts[2].trim(), 10);
        if (Number.isFinite(dec) && dec >= 0) {
          color = dec & 0xffffff;
        }
      }
    }

    out.push({
      time_ms: timeMs,
      text,
      color,
      mode,
    });
  }
  out.sort((a, b) => a.time_ms - b.time_ms);
  return out;
}

async function searchEpisodeCid(
  base: string,
  animeTitle: string,
  episodeParam: string,
  tmdbId: string,
  epNum: number,
  seasonNum: number,
): Promise<string> {
  const params = new URLSearchParams();
  params.set("anime", animeTitle);
  if (episodeParam) {
    params.set("episode", episodeParam);
  }
  if (tmdbId) {
    params.set("tmdbId", tmdbId);
  }
  const searchUrl = `${base}/api/v2/search/episodes?${params.toString()}`;
  const resp = await fetch(searchUrl, {
    method: "GET",
    headers: { Accept: "application/json" },
  });
  if (!resp.ok) return "";
  const data = (await resp.json()) as DandanSearchResponse;
  const animes = Array.isArray(data?.animes) ? data.animes : [];
  if (animes.length === 0) return "";
  return pickBestEpisodeId(animes, epNum, seasonNum);
}

export async function fetchDanmakuForItem(item: JellyfinItem, prefs: JellyfinPrefs): Promise<DanmakuItem[]> {
  if (!prefs.danmuEnabled || !item) return [];

  try {
    const base = resolveDanmuBase(prefs);
    const isEpisode = item.Type === "Episode";
    const title = (isEpisode ? item.SeriesName || item.Name : item.Name || "").trim();
    if (!title) return [];

    const seasonNum = isEpisode ? item.ParentIndexNumber || 1 : 0;
    const epNum = isEpisode ? item.IndexNumber || 1 : 1;
    const tmdbId = (item.ProviderIds?.Tmdb || item.ProviderIds?.tmdb || "").trim();
    const epCode = isEpisode ? formatEpisodeCode(seasonNum, epNum) : "";

    let cid = await searchEpisodeCid(
      base,
      title,
      isEpisode ? String(epNum) : "movie",
      tmdbId,
      epNum,
      seasonNum,
    );

    if (!cid && isEpisode && epCode) {
      cid = await searchEpisodeCid(base, `${title} ${epCode}`, epCode, tmdbId, epNum, seasonNum);
    }
    if (!cid && !isEpisode) {
      cid = await searchEpisodeCid(base, title, "1", tmdbId, 1, 0);
    }
    if (!cid) return [];

    const commentUrl = `${base}/api/v2/comment/${encodeURIComponent(cid)}?withRelated=true`;
    const resp = await fetch(commentUrl, {
      method: "GET",
      headers: { Accept: "application/json" },
    });
    if (!resp.ok) return [];
    const data = (await resp.json()) as DandanCommentResponse;
    const comments = Array.isArray(data?.comments) ? data.comments : [];
    return parseDandanComments(comments);
  } catch {
    return [];
  }
}
