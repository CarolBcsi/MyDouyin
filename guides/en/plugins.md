# Plugin ecosystem and Dongpian guide

[Back to README](../../README.en.md) · [简体中文](../plugins.md)

Starting in `v0.3.1`, MyDouyin ships a pure-Go TypeScript plugin runtime powered by [`moejs`](https://github.com/MoeForge/moejs) alongside an on-demand **Plugin Market** across desktop, headless companion, and Android TV. Third-party site plugins that you do not install never execute locally and generate zero network traffic.

---

## Encrypted posters

Set `poster_transform` or `posterTransform` on a catalog card or `detail().card`.

```ts
const card = { id, title, poster_url, poster_transform: { type: "aes-cbc", key: "hex:" + keyHex, iv: "base64:" + ivBase64, padding: "pkcs7" } }
```

Use a 16, 24 or 32 byte key and a 16 byte IV. Prefix each value independently with `hex:`, `base64:` or `utf8:`. Bare strings use UTF-8. Padding defaults to `pkcs7` and also accepts `zero` or `nopadding`. The host keeps declarations in memory and binds each reference to its plugin and image URL. Reload cards after a restart.

---

## Plugin Market and management

- **In-app management**: Browse, install, hide, or uninstall third-party plugins from the top-bar brand switcher or **Settings > Plugin Market**.
- **Background update indicator**: Checks installed plugins for updates automatically, shows a red dot indicator in the top bar and settings, and supports one-click **Update all** with clean local replacement.
- **A Plugins group of their own**: Every installed plugin shows in the Plugins group at the end of the mode menu, as a grid of tiles, rather than crowding a built-in group such as Short Video or Series & Movies. Its number key (`Cmd+7` / `Ctrl+7` by default) enters it, and pressing it again steps through the plugins. Plugins still join cross-source search, unified global history, and AI subtitles. The manifest's `group` no longer decides where a plugin sits in the menu; it only tells reading and listening plugins apart.

---

## Preload the next page on desktop

Set `"homePreload": true` at the top level of the plugin's `manifest.json`. When the user scrolls down to within one viewport of the end of the home feed, the desktop app calls `homeFeed(cursor)` early. Preloading is off by default. The usual automatic loading near the footer still works. Catalog, search and short drama lists are unchanged.

Return `has_more` and `next_cursor` for pagination. To extend a section, reuse its `id`. The app skips repeated cards on subsequent pages using `work_id`, falling back to `id`. If the cursor stays the same or no new cards arrive, automatic loading pauses. Users can still select **Load more** if another page is available. A failed request keeps the list and scroll position. **Retry** requests the same cursor again.

---

## First release: Dongpian plugin

**Dongpian** (`懂片帝`, plugin ID `dongpian`, CLI aliases `dp` / `mydongpian`) is the first site plugin published in the Plugin Market:

- **Fast startup and automatic line fallback**: Quick first-frame playback with inline episode drawer expansion and automatic line switching on failure.
- **Millisecond full danmaku**: Parses full millisecond-precision danmaku timelines and renders them natively over video.
- **Third-party danmaku source (optional)**: Enter the address of your own [danmu_api](https://github.com/huangxd-/danmu_api) server in **Plugin settings**, with its token (`http://192.168.1.10:9321/TOKEN`). Danmaku are then matched by title, season, and episode number. A direct link to an XML or JSON danmaku file works too, but applies to every episode, so clear it before you watch something else. If the source is down, takes longer than 20 seconds, or has no match, the plugin uses Dongpian's own danmaku.
- **Isolated local data**: Saves plugin history and sessions locally (`dongpian-history.json`, `dongpian-session.json`) while syncing titles into global cross-mode history (`hub.json`).
- **Direct links and AI subtitles**: Accepts `dongpian.ai/watch/...` links directly in search and works with desktop AI subtitles.

---

## Zhihu (`MyZhihu`) plugin

**Zhihu** (`知乎`, plugin ID `zhihu`, CLI aliases `zhihu` / `myzhihu` / `zh` / `zhuanlan`) brings Zhihu Q&A, Hot List, Zhuanlan articles, Pin photo galleries, and ZVideos into a single `moejs` plugin with automatic per-card routing across reader, gallery, and video player:

- **Guest Hot List and full feeds**: Browse the live 50-item Hot List and summaries without signing in; sign in via Zhihu QR code or browser Cookie import (`z_c0` + `d_c0`) to unlock Recommend, Following, Columns, Pins, ZVideos, search suggestions, and favorites.
- **My page (主页)**: Once signed in, see your profile, what you upvoted, your favorites folders, and your own answers. Zhihu has no list of upvotes, so they are picked out of your activity timeline.
- **Mixed-content native surfaces**: Questions open in the chapter reader with top answers as chapters and HD inline images; Zhuanlan articles open in the reader; photo Pins open in the gallery viewer; ZVideos and embedded `lens` videos resolve FHD/HD/SD/LD MP4 streams directly.
- **Signing, comments, and interactions**: Pure-TS `x-zse-96` (`101_3_3.0`) request signing, `zsEncrypt` encrypted `comment_v5` posting, 64-bit integer safe JSON parsing for 19-digit snowflake IDs, likes/collects/follows, and author profiles.

---

## Twitter / X (MyTwitter) plugin

**MyTwitter** (`推特`, plugin ID `twitter`, CLI aliases `twitter` / `x` / `mytwitter` / `myx`) speaks the `x-web` Relay GraphQL and REST 1.1 endpoints in pure TypeScript and renders an `x.com`-aligned 3-column timeline (`layout: "timeline"`) on desktop:

- **Guest browsing without sign-in**: Activates a guest token automatically for trending feeds, Explore topics (AI, Technology, News, Gaming, Sports, Music), video feeds, threaded tweet detail with connector rails, and banner user profiles (`Posts` / `Media` tabs).
- **Built-in WebView auto-login (with Google / Apple OAuth popups)**: Desktop, iOS, Android Phone, and Android TV open an in-app `x.com` login view by default (supporting direct username/email/phone sign-in and in-app Google / Apple OAuth popups without leaving the app) and capture `auth_token` and `ct0` automatically once sign-in finishes, unlocking composing posts, For You, Following, Bookmarks, full search (Top/Latest/Media), replies, reposts, likes, bookmarks, and follow actions.
- **One-click clipboard & file smart import**: Desktop, mobile, CLI, and the TV Phone Scan Helper accept all five common credential formats automatically: raw `Cookie:` headers, DevTools **Copy as cURL** (bash and Windows cmd), **Copy as fetch / Node.js fetch**, **Cookie-Editor / EditThisCookie JSON**, and **Netscape `cookies.txt`** (preserving `#HttpOnly_` rows while skipping unrelated domains and expired entries).
- **Cross-device session sync**: Sync signed-in Twitter / X sessions across Desktop, mobile, and TV via **Desktop Companion** LAN pairing or WebDAV backup.
- **Inline media, quote cards, native auto-translation, and direct links**: Renders 1-to-4 photo grids opening `?name=orig` lightboxes, inline hardware-decoded multi-bitrate MP4 / HLS video stages inside thread detail, structured Quote-Tweet cards, X native Grok auto-translation across posts, quotes, replies, and profile bios (with instant Show original / Show translation toggles and on-demand `strato` translation fallback), full `note_tweet` prose, clickable `#hashtags`, and `@mentions`. Paste `x.com`, `twitter.com`, `fxtwitter.com`, `vxtwitter.com`, or `fixupx.com` links to open directly.

---

## Instagram (MyIns) plugin

**Instagram** (plugin ID `ins`, CLI aliases `ins` / `instagram` / `ig` / `myins`) aligns its desktop layout and interactions with Instagram Web:

- **Feeds and channels**: Left navigation provides **Home** (centered single-column feed with For You / Following tabs and inline like, bookmark save, and comment actions), **Explore** (`3:4` edge-to-edge mosaic grid with hover like and comment counts), **Reels** (`9:16` vertical video grid with continuous playback and next-item preloading), and **Profile** (personal header stats with a 3-column Posts / Saved grid when signed in).
- **Profiles, search, and direct links**: Search by keyword, `#hashtag`, or `@username` to open creator profiles, click `#hashtags` and `@mentions` directly inside captions and comments, or paste `instagram.com/p/...`, `instagram.com/reel/...`, `instagram.com/reels/...`, `instagram.com/tv/...`, or `instagr.am/p/...` links into plugin search, the browser omnibox, or clipboard detection to open the post.
- **Gallery, video, and interactions**: Photo and carousel posts open in the full-resolution `gallery` viewer, Reels resolve multi-bitrate video lines with automatic fallback, and signed-in sessions support comments, likes, saves, and follows.
- **Sign-in**: Supports in-app **Web sign-in** (official Instagram web page with password, 2FA, passkeys, Facebook OAuth popups, overseas proxy routing, and automatic cookie sync) alongside **Import Cookie** (browser cURL, JSON export, or raw Cookie header with `sessionid`, `csrftoken`, and `ds_user_id`) to unlock your following timeline and personal posts, saved items, and likes.

---

## CLI plugin management

Manage plugins from the terminal using the desktop CLI:

```sh
# List available Plugin Market entries and install status
mydouyin plugin market

# List currently installed plugins
mydouyin plugin list

# Install from Plugin Market, direct URL / GitHub, or local directory
mydouyin plugin install dongpian
mydouyin plugin install <URL-or-local-dir>

# Uninstall a plugin
mydouyin plugin remove dongpian

# Verify manifest, channels, and lifecycle (add --probe to test home feed)
mydouyin plugin verify dongpian --probe

# Jump straight into Dongpian search from CLI
mydouyin dp 凡人修仙传
```
