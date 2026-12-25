// home.ts — reddit.com 首页的个性化推荐。
// JSON 接口的 /best 只有订阅的社区，推荐只在网页自己的信息流里：每页是一段 HTML，
// 帖子是 <shreddit-post>，页尾带着下一页的地址。这里把帖子还原成 JSON 接口的样子再归一化。

import { NormalizedPost, decodeEntities, decodeUrl, getShowNsfw, normalizePost, redditGetFeedHtml } from "./api";

const FEED_PATH = "/svc/shreddit/feeds/home-feed";

// 属性值保持转义，由 normalizePost 解码。
function attrs(tag: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const m of tag.matchAll(/\s([\w:-]+)(?:="([^"]*)")?/g)) {
    if (out[m[1]] === undefined) out[m[1]] = m[2] || "";
  }
  return out;
}

function firstTag(html: string, re: RegExp): Record<string, string> {
  const m = re.exec(html);
  return m ? attrs(m[0]) : {};
}

function htmlToText(html: string): string {
  return html
    .replace(/\s+/g, " ")
    .replace(/<li\b[^>]*>/g, "\n• ")
    .replace(/<br\s*\/?>/g, "\n")
    .replace(/<\/(?:p|h[1-6]|ul|ol|blockquote|pre|tr)>/g, "\n\n")
    .replace(/<[^>]+>/g, "")
    .replace(/ *\n */g, "\n")
    .trim();
}

function videoOf(html: string, isGif: boolean) {
  const player = firstTag(html, /<shreddit-player\b[^>]*>/);
  if (!player.src) return null;
  const hls = /\.m3u8(?:[?#]|$)/.test(decodeUrl(player.src));
  let mp4s: any = null;
  try {
    mp4s = JSON.parse(decodeEntities(player["packaged-media-json"] || "null"))?.playbackMp4s;
  } catch { /* 只是少一条 MP4 线路 */ }
  const best = mp4s?.permutations?.[mp4s.permutations.length - 1]?.source;
  return {
    poster: player.poster,
    video: {
      hls_url: hls ? player.src : "",
      fallback_url: best?.url || (hls ? "" : player.src),
      duration: mp4s?.duration,
      width: best?.dimensions?.width,
      height: best?.dimensions?.height,
      is_gif: isGif,
    },
  };
}

function toThing(html: string): Record<string, unknown> {
  const a = attrs(html.slice(0, html.indexOf(">")));
  const type = a["post-type"];
  const image = (url: string, width?: string, height?: string) => ({ images: [{ source: { url, width, height } }] });
  const d: Record<string, unknown> = {
    id: a.id.replace(/^t3_/, ""),
    title: a["post-title"],
    subreddit: a["subreddit-name"],
    author: a.author,
    score: a.score,
    num_comments: a["comment-count"],
    created_utc: Date.parse(a["created-timestamp"].slice(0, 19) + "Z") / 1000,
    domain: a.domain,
    permalink: a.permalink,
    url: a["content-href"],
    is_self: type === "text" || type === "multi_media",
    over_18: a.nsfw !== undefined || html.includes("&quot;nsfw&quot;:true"),
    spoiler: a.spoiler !== undefined,
    sr_detail: { community_icon: firstTag(html, /<img [^>]*(?:communityIcon|thumbs\.redditmedia)[^>]*>/).src },
  };
  const flair = /<shreddit-post-flair\b[^>]*>([\s\S]*?)<\/shreddit-post-flair>/.exec(html);
  if (flair) d.link_flair_text = htmlToText(flair[1]);
  const body = /property="schema:articleBody"[^>]*>([\s\S]*?)<\/div>/.exec(html);
  if (body) d.selftext = htmlToText(body[1]);

  const media = html.indexOf('slot="post-media-container"');
  const thumb = html.indexOf('slot="thumbnail"');
  const video = videoOf(html, type === "gif");
  if (video) {
    const ratio = parseFloat(/aspect-ratio:\s*([\d.]+)/.exec(html.slice(media))?.[1] || "1") || 1;
    d.is_video = true;
    d.media = { reddit_video: video.video };
    d.preview = image(video.poster || "", String(Math.round(ratio * 1000)), "1000");
  } else if (type === "gallery") {
    const items: unknown[] = [];
    const metadata: Record<string, unknown> = {};
    for (const li of html.matchAll(/<li slot="page-\d+"[\s\S]*?<\/li>/g)) {
      const img = firstTag(li[0], /<img\b[^>]*>/);
      const id = String(items.length);
      const url = /src="(https:\/\/i\.redd\.it\/[^"]+)"/.exec(li[0])?.[1] || img.src || img["data-lazy-src"];
      items.push({ media_id: id });
      metadata[id] = { s: { u: url, x: img.width, y: img.height } };
    }
    d.is_gallery = true;
    d.gallery_data = { items };
    d.media_metadata = metadata;
  } else if (media >= 0) {
    const img = firstTag(html.slice(media), /<img\b[^>]*>/);
    if (img.src) d.preview = image(img.src, img.width, img.height);
    if (type === "image") d.post_hint = "image";
  } else if (thumb >= 0) {
    const src = firstTag(html.slice(thumb), /<img\b[^>]*>/).src;
    const size = /[?&;]width=(\d+)(?:&amp;|&)height=(\d+)/.exec(src || "");
    if (src) d.preview = image(src, size?.[1], size?.[2]);
  }
  return d;
}

// cursor 是上一页给的 next，空串为第一页（Reddit 首页只给 3 条，之后每页 25 条）。
export async function fetchRecommended(cursor: string): Promise<{ posts: NormalizedPost[]; after: string }> {
  const html = await redditGetFeedHtml(cursor || `${FEED_PATH}?sort=BEST`);
  const posts: NormalizedPost[] = [];
  for (const m of html.matchAll(/<shreddit-post\s[\s\S]*?<\/shreddit-post>/g)) {
    const post = normalizePost(toThing(m[0]));
    if (post && (!post.over18 || getShowNsfw())) posts.push(post);
  }
  const next = decodeEntities(/src="(\/svc\/shreddit\/feeds\/home-feed\?[^"]*)"/.exec(html)?.[1] || "");
  return { posts, after: /[?&]after=[^&]/.test(next) ? next : "" };
}
