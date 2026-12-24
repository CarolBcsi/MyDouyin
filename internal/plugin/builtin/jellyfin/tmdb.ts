// Optional TMDB v3 metadata enrichment for Jellyfin items missing backdrop, overview, cast, or rating.

import {
  DEFAULT_TMDB_API,
  JellyfinItem,
  JellyfinPrefs,
  normalizeBaseUrl,
  parseJSON,
  SEC_TMDB_KEY,
} from "./api.ts";

declare const host: {
  secretGet(key: string): string | undefined;
  cacheGet(key: string): string;
  cacheSet(key: string, val: string): void;
};

export interface TmdbEnrichment {
  backdropUrl?: string;
  overview?: string;
  communityRating?: number;
  directors?: string[];
  actors?: string[];
}

interface TmdbPayload {
  backdrop_path?: string;
  overview?: string;
  vote_average?: number;
  created_by?: Array<{ name?: string }>;
  credits?: {
    cast?: Array<{ name?: string }>;
    crew?: Array<{ name?: string; job?: string }>;
  };
}

function resolveTmdbBase(prefs: JellyfinPrefs): string {
  if (prefs.tmdbApiBase) {
    try {
      return normalizeBaseUrl(prefs.tmdbApiBase).baseUrl;
    } catch {
      return DEFAULT_TMDB_API;
    }
  }
  return DEFAULT_TMDB_API;
}

export function needsTmdbEnrichment(item: JellyfinItem): boolean {
  const hasBackdrop =
    (Array.isArray(item.BackdropImageTags) && item.BackdropImageTags.length > 0) ||
    (Array.isArray(item.ParentBackdropImageTags) && item.ParentBackdropImageTags.length > 0);
  const hasOverview = Boolean((item.Overview || "").trim());
  const hasPeople = Array.isArray(item.People) && item.People.length > 0;
  const hasRating = typeof item.CommunityRating === "number" && item.CommunityRating > 0;
  return !hasBackdrop || !hasOverview || !hasPeople || !hasRating;
}

export async function enrichItemWithTmdb(item: JellyfinItem, prefs: JellyfinPrefs): Promise<TmdbEnrichment | null> {
  const apiKey = (host.secretGet(SEC_TMDB_KEY) || "").trim();
  if (!apiKey) return null;

  const tmdbId = (item.ProviderIds?.Tmdb || item.ProviderIds?.tmdb || "").trim();
  if (!tmdbId || !needsTmdbEnrichment(item)) return null;

  const isTv = item.Type === "Series" || item.Type === "Season" || item.Type === "Episode";
  const mediaType = isTv ? "tv" : "movie";
  const cacheKey = `tmdb:${mediaType}:${tmdbId}`;

  let data = parseJSON<TmdbPayload>(host.cacheGet(cacheKey));
  if (!data) {
    try {
      const base = resolveTmdbBase(prefs);
      const isBearer = apiKey.startsWith("eyJ") && apiKey.includes(".");
      const params = new URLSearchParams();
      params.set("language", "zh-CN");
      params.set("append_to_response", "credits");
      if (!isBearer) {
        params.set("api_key", apiKey);
      }
      const headers: Record<string, string> = { Accept: "application/json" };
      if (isBearer) {
        headers["Authorization"] = `Bearer ${apiKey}`;
      }
      const url = `${base}/3/${mediaType}/${encodeURIComponent(tmdbId)}?${params.toString()}`;
      const resp = await fetch(url, { method: "GET", headers });
      if (!resp.ok) return null;
      data = (await resp.json()) as TmdbPayload;
      if (data) {
        host.cacheSet(cacheKey, JSON.stringify(data));
      }
    } catch {
      return null;
    }
  }
  if (!data) return null;

  const out: TmdbEnrichment = {};
  if (data.backdrop_path) {
    const cleanPath = data.backdrop_path.startsWith("/") ? data.backdrop_path : `/${data.backdrop_path}`;
    out.backdropUrl = `https://image.tmdb.org/t/p/w1280${cleanPath}`;
  }
  if (typeof data.overview === "string" && data.overview.trim()) {
    out.overview = data.overview.trim();
  }
  if (typeof data.vote_average === "number" && data.vote_average > 0) {
    out.communityRating = Math.round(data.vote_average * 10) / 10;
  }

  const directors: string[] = [];
  if (Array.isArray(data.credits?.crew)) {
    for (const c of data.credits!.crew!) {
      if (c && c.job === "Director" && c.name && !directors.includes(c.name)) {
        directors.push(c.name);
      }
    }
  }
  if (directors.length === 0 && Array.isArray(data.created_by)) {
    for (const c of data.created_by) {
      if (c && c.name && !directors.includes(c.name)) {
        directors.push(c.name);
      }
    }
  }
  if (directors.length > 0) {
    out.directors = directors;
  }

  const actors: string[] = [];
  if (Array.isArray(data.credits?.cast)) {
    for (const c of data.credits!.cast!.slice(0, 12)) {
      if (c && c.name && !actors.includes(c.name)) {
        actors.push(c.name);
      }
    }
  }
  if (actors.length > 0) {
    out.actors = actors;
  }

  return out;
}
