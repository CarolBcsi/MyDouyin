// The danmu_api server or danmaku file the user set (#1454), read before the
// site's own danmaku.

export interface DanmakuWork {
  title?: string;
  content_kind?: string;
  episode_number?: number;
}

// A client gives up on a danmaku request in the end, which must leave time for
// the site's own danmaku once this source has failed.
const SOURCE_BUDGET_MS = 20000;
const MAX_MATCHES = 3;
const CHUNK_CHARS = 1 << 18;

function isFileURL(u: URL): boolean {
  return (
    u.search !== "" ||
    /\.(xml|json|so)$/i.test(u.pathname) ||
    /\/api\/v2\/comment\/[^/]+$/i.test(u.pathname)
  );
}

export function normalizeDanmuSource(raw: string): string {
  let s = raw.trim();
  if (!s) return "";
  if (!/^[a-z][a-z0-9+.-]*:\/\//i.test(s)) s = "http://" + s;
  let u: URL;
  try {
    u = new URL(s);
  } catch {
    throw new Error("弹幕源地址格式不对，请填写完整的 http:// 或 https:// 地址");
  }
  if (u.protocol !== "http:" && u.protocol !== "https:") {
    throw new Error("弹幕源只支持 http:// 或 https:// 地址");
  }
  if (u.username || u.password) {
    throw new Error("弹幕源地址不能包含用户名或密码");
  }
  u.hash = "";
  if (isFileURL(u)) return u.toString();
  return u.toString().replace(/\/+$/, "").replace(/\/api\/v2$/i, "");
}

async function open(url: string, signal: AbortSignal): Promise<Response> {
  const resp = await fetch(url, {
    headers: { "User-Agent": "Mozilla/5.0", Accept: "application/json, text/xml, */*" },
    signal,
  });
  if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
  return resp;
}

const XML_ENTITIES: Record<string, string> = { lt: "<", gt: ">", quot: '"', apos: "'", amp: "&" };

function decodeXML(s: string): string {
  return s.replace(/&(?:#x([0-9a-f]+)|#(\d+)|(lt|gt|quot|apos|amp));/gi, (whole, hex, dec, name) => {
    if (name) return XML_ENTITIES[name.toLowerCase()];
    const code = hex ? Number.parseInt(hex, 16) : Number.parseInt(dec, 10);
    return code <= 0x10ffff ? String.fromCodePoint(code) : whole;
  });
}

const XML_COMMENT = /<d\s(?:[^>]*?\s)?p=(["'])(.*?)\1[^>]*>([^<]*)<\/d>/g;
const JSON_COMMENTS = /"comments"\s*:\s*\[/;
const JSON_COMMENT = /[\s,]*(\{[^{}"]*(?:"[^"\\]*(?:\\.[^"\\]*)*"[^{}"]*)*\})/y;

// readDanmaku gives take the danmaku in a file: the <d p="…">text</d> XML of
// Bilibili and 弹弹play, the "comments" of danmu_api, or other JSON. The first
// two have no limit in number, which the memory of a plugin has, so they are
// read as they come in.
async function readDanmaku(resp: Response, take: (data: any) => void): Promise<void> {
  const reader = resp.body!.getReader();
  const decoder = new TextDecoder();
  let buf = "";
  let record: RegExp | undefined;
  for (let done = false; !done; ) {
    const part = await reader.read();
    done = part.done;
    buf += done ? decoder.decode() : decoder.decode(part.value, { stream: true });
    if (!done && buf.length < CHUNK_CHARS) continue;
    if (!record) {
      const comments = JSON_COMMENTS.exec(buf);
      if (buf.trimStart().startsWith("<")) {
        record = XML_COMMENT;
      } else if (comments) {
        record = JSON_COMMENT;
        buf = buf.slice(comments.index + comments[0].length);
      } else {
        continue;
      }
    }
    const chunk: any[] = [];
    let end = 0;
    let m: RegExpExecArray | null;
    record.lastIndex = 0;
    while ((m = record.exec(buf)) !== null) {
      end = record.lastIndex;
      if (record === JSON_COMMENT) {
        chunk.push(JSON.parse(m[1]));
      } else if (!(Number.parseInt(m[2].split(",")[1], 10) >= 7)) {
        // Modes 7 to 9 are positioned text and scripts, not lines to show.
        chunk.push({ p: m[2], m: decodeXML(m[3]) });
      }
    }
    buf = buf.slice(end);
    take(chunk);
  }
  if (!record) take(JSON.parse(buf));
}

function seasonNumber(s: string): number {
  if (/^\d+$/.test(s)) return Number.parseInt(s, 10);
  const digits = "一二三四五六七八九十";
  return s.length === 2 && s[0] === "十" ? 11 + digits.indexOf(s[1]) : digits.indexOf(s) + 1;
}

// workKey is a title and its season without what sources add to it, as in
// "庆余年 第二季(2024)【电视剧】from qq". No season is the first.
function workKey(raw: unknown): string {
  let s = String(raw ?? "")
    .normalize("NFKC")
    .toLowerCase()
    .replace(/\s*from\s+\S+\s*$/, "")
    .replace(/(.)【[^】]*】\s*$/, "$1")
    .replace(/\((?:\d{4}|n\/a)\)/g, "")
    .trim();
  let season = 1;
  const m =
    /第\s*(\d+|十?[一二三四五六七八九十])\s*[季部]/.exec(s) ||
    /\b(?:season\s*|s)(\d{1,2})\b/.exec(s) ||
    /(?<=[\u4e00-\u9fff]\s*)([2-9])$/.exec(s);
  if (m) {
    season = seasonNumber(m[1]);
    s = s.slice(0, m.index) + s.slice(m.index + m[0].length);
  }
  return s.replace(/[^\p{L}\p{N}]+/gu, "") + "#" + season;
}

function episodeNumber(raw: unknown): number {
  const s = String(raw ?? "").replace(/【[^】]*】/g, "").trim();
  const m =
    /第\s*(\d+)\s*[集话話回期]/.exec(s) || /(?:^|[^a-z])ep?\.?\s*(\d+)/i.exec(s) || /^(\d+)(?!\d)/.exec(s);
  return m ? Number.parseInt(m[1], 10) : 0;
}

// matchEpisodes finds the ids of work's episode in the danmu_api at base. The
// title and season must be the same: danmaku of another work is worse than
// the site's own.
async function matchEpisodes(base: string, work: DanmakuWork, signal: AbortSignal): Promise<string[]> {
  const title = (work.title || "").trim();
  if (!title) return [];
  const movie = work.content_kind === "movie";
  const num = work.episode_number && work.episode_number > 0 ? work.episode_number : 1;
  const params = new URLSearchParams();
  params.set("anime", title);
  params.set("episode", movie ? "movie" : String(num));
  const data = await (await open(`${base}/api/v2/search/episodes?${params.toString()}`, signal)).json();
  const want = workKey(title);
  const ids: string[] = [];
  for (const anime of Array.isArray(data?.animes) ? data.animes : []) {
    if (workKey(anime?.animeTitle) !== want) continue;
    if (!movie && /电影|movie/i.test(`${anime.type ?? ""} ${anime.typeDescription ?? ""}`)) continue;
    const eps: any[] = Array.isArray(anime.episodes) ? anime.episodes : [];
    // A lone episode is the server's own answer to the number asked for.
    const hit =
      movie || eps.length === 1 ? eps[0] : eps.find((e) => episodeNumber(e?.episodeTitle) === num);
    if (hit?.episodeId) ids.push(String(hit.episodeId));
  }
  return ids.slice(0, MAX_MATCHES);
}

// sourceDanmaku gives take work's danmaku from source, a normalizeDanmuSource
// result. take returns how many it has had: with none the next match is tried.
// It gives none when the source fails, is slow or does not have the episode.
export async function sourceDanmaku(
  source: string,
  work: DanmakuWork,
  take: (data: any) => number,
): Promise<void> {
  const ac = new AbortController();
  const timer = setTimeout(() => ac.abort(), SOURCE_BUDGET_MS);
  let taken = 0;
  const read = async (url: string) =>
    readDanmaku(await open(url, ac.signal), (data) => {
      taken = take(data);
    });
  try {
    if (isFileURL(new URL(source))) {
      return await read(source);
    }
    for (const id of await matchEpisodes(source, work, ac.signal)) {
      try {
        await read(`${source}/api/v2/comment/${encodeURIComponent(id)}?withRelated=true`);
      } catch {}
      if (taken > 0) return;
    }
  } catch {
  } finally {
    clearTimeout(timer);
  }
}
