package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func openRedditTestInstance(t *testing.T, baseURL string) *scriptInstance {
	t.Helper()
	b, ok := BuiltinBundle("reddit")
	if !ok {
		t.Fatal("BuiltinBundle(\"reddit\") returned false")
	}
	reg, err := NewRegistry(RegistryOptions{
		PluginsDir: t.TempDir(),
		ProfileDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })
	m, err := reg.Install(b)
	if err != nil {
		t.Fatalf("Install reddit bundle: %v", err)
	}
	if m.ID != "reddit" {
		t.Fatalf("installed manifest ID = %q, want reddit", m.ID)
	}
	inst, err := reg.Open("reddit")
	if err != nil {
		t.Fatalf("registry.Open(\"reddit\"): %v", err)
	}
	if baseURL != "" {
		if err := inst.Reconfigure(RuntimeConfig{BaseURL: baseURL}); err != nil {
			t.Fatalf("Reconfigure: %v", err)
		}
	}
	si, ok := inst.(*scriptInstance)
	if !ok {
		t.Fatalf("instance type = %T, want *scriptInstance", inst)
	}
	return si
}

func TestRedditBundleIconMarketAndMatchOpen(t *testing.T) {
	t.Parallel()
	b, ok := BuiltinBundle("reddit")
	if !ok {
		t.Fatal("BuiltinBundle(\"reddit\") not found")
	}
	for _, wantFile := range []string{"plugin.ts", "api.ts", "icon.svg", "icon.png"} {
		if len(b.Files[wantFile]) == 0 {
			t.Fatalf("reddit bundle missing %q", wantFile)
		}
	}

	// Verify icon.png is a valid 128x128 RGBA PNG.
	cfg, err := png.DecodeConfig(bytes.NewReader(b.Files["icon.png"]))
	if err != nil {
		t.Fatalf("png.DecodeConfig(icon.png): %v", err)
	}
	if cfg.Width != 128 || cfg.Height != 128 {
		t.Fatalf("reddit icon.png dimensions = %dx%d, want 128x128", cfg.Width, cfg.Height)
	}
	if cfg.ColorModel != color.NRGBAModel && cfg.ColorModel != color.RGBAModel {
		t.Fatalf("reddit icon.png color model = %T, want RGBA/NRGBA", cfg.ColorModel)
	}
	if _, err := png.Decode(bytes.NewReader(b.Files["icon.png"])); err != nil {
		t.Fatalf("png.Decode(icon.png): %v", err)
	}

	// Verify SeedMarketItems includes official reddit card and reddit is not preinstalled.
	seeds := SeedMarketItems()
	idx := slices.IndexFunc(seeds, func(it MarketItem) bool { return it.ID == "reddit" })
	if idx < 0 {
		t.Fatal("SeedMarketItems() missing official reddit entry")
	}
	rd := seeds[idx]
	if !rd.Official || rd.Name != "MyReddit" || rd.Label != "Reddit" || rd.Group != GroupVideoCommunity || rd.AccentColor != "#FF4500" || len(rd.IconPNG) == 0 {
		t.Fatalf("unexpected reddit market seed: official=%v name=%q label=%q group=%q accent=%q iconBytes=%d",
			rd.Official, rd.Name, rd.Label, rd.Group, rd.AccentColor, len(rd.IconPNG))
	}
	if preinstalledBuiltins["reddit"] {
		t.Fatal("reddit must be an on-demand Market seed, not in preinstalledBuiltins")
	}

	inst := openRedditTestInstance(t, "https://www.reddit.com")
	m := inst.Manifest()
	if m.Layout != LayoutTimeline || !m.HomePreload || m.Network.ProxyPolicy != "proxy" || m.IsAudio() {
		t.Fatalf("manifest flags mismatch: layout=%q homePreload=%v proxyPolicy=%q isAudio=%v",
			m.Layout, m.HomePreload, m.Network.ProxyPolicy, m.IsAudio())
	}
	for _, capName := range []string{
		CapHome, CapCatalog, CapDetail, CapSearch, CapSuggest,
		CapCookieAuth, CapComments, CapCommentPost, CapInteract, CapSettings,
	} {
		if !m.HasCapability(capName) {
			t.Fatalf("manifest missing capability %q: %v", capName, m.Capabilities)
		}
	}

	chs, err := inst.Channels(context.Background())
	if err != nil {
		t.Fatalf("Channels (signed out): %v", err)
	}
	if len(chs) != 4 || chs[0].ID != "home" || chs[1].ID != "popular" || chs[2].ID != "explore" || chs[3].ID != "video" {
		t.Fatalf("signed-out channels = %+v, want [home popular explore video]", chs)
	}

	openCases := []struct {
		input      string
		wantOK     bool
		wantID     string
		wantSearch string
	}{
		{"https://www.reddit.com/r/golang/comments/1abcde/go_125_released/", true, "1abcde", ""},
		{"https://old.reddit.com/r/programming/comments/9xyz12", true, "9xyz12", ""},
		{"https://sh.reddit.com/r/LocalLLaMA/comments/ab12cd34/title/?utm_source=share", true, "ab12cd34", ""},
		{"https://www.reddit.com/search/?q=golang+runtime", true, "", "golang runtime"},
		{"https://m.reddit.com/r/rust/comments/7k8m9n/", true, "7k8m9n", ""},
		// Non-hijacking checks: plain search words & unrelated domains must not match.
		{"hello world", false, "", ""},
		{"123456", false, "", ""},
		{"https://example.com/r/golang/comments/1abcde/", false, "", ""},
	}
	for _, tc := range openCases {
		gotID, _, gotSearch, gotOK := m.MatchOpen(tc.input)
		if gotOK != tc.wantOK || gotID != tc.wantID || gotSearch != tc.wantSearch {
			t.Errorf("MatchOpen(%q) = (id=%q, search=%q, ok=%v), want (id=%q, search=%q, ok=%v)",
				tc.input, gotID, gotSearch, gotOK, tc.wantID, tc.wantSearch, tc.wantOK)
		}
	}
}

func redditListing(after string, children ...map[string]any) map[string]any {
	return map[string]any{
		"kind": "Listing",
		"data": map[string]any{
			"after":    after,
			"modhash":  "",
			"children": children,
		},
	}
}

func redditPostThing(data map[string]any) map[string]any {
	return map[string]any{
		"kind": "t3",
		"data": data,
	}
}

func TestRedditMediaNormalizationMarkdownAndPlayback(t *testing.T) {
	t.Parallel()
	nowSec := time.Now().Unix()

	galleryPost := redditPostThing(map[string]any{
		"id":                  "gal001",
		"title":               "Six photos from the Alps &amp; Dolomites",
		"selftext":            "",
		"subreddit":           "EarthPorn",
		"author":              "hiker42",
		"created_utc":         nowSec - 180,
		"score":               2450,
		"likes":               nil,
		"num_comments":        88,
		"num_crossposts":      5,
		"saved":               false,
		"stickied":            true,
		"is_gallery":          true,
		"link_flair_text":     "OC Showcase",
		"is_original_content": true,
		"sr_detail": map[string]any{
			"community_icon": "https://styles.redditmedia.com/t5_ep/icon.png?width=256&amp;s=abc",
		},
		"gallery_data": map[string]any{
			"items": []any{
				map[string]any{"media_id": "m1"},
				map[string]any{"media_id": "m2"},
				map[string]any{"media_id": "m_bad"},
				map[string]any{"media_id": "m3"},
				map[string]any{"media_id": "m4"},
				map[string]any{"media_id": "m5"},
			},
		},
		"media_metadata": map[string]any{
			"m1":    map[string]any{"status": "valid", "s": map[string]any{"u": "https://preview.redd.it/1.jpg?width=1600&amp;s=1", "x": 1600, "y": 1200}},
			"m2":    map[string]any{"status": "valid", "s": map[string]any{"u": "https://preview.redd.it/2.jpg?width=1200&amp;s=2", "x": 1200, "y": 1600}},
			"m_bad": map[string]any{"status": "failed"},
			"m3":    map[string]any{"status": "valid", "s": map[string]any{"gif": "https://i.redd.it/3.gif", "x": 800, "y": 600}},
			"m4":    map[string]any{"status": "valid", "s": map[string]any{"u": "https://preview.redd.it/4.jpg", "x": 1000, "y": 1000}},
			"m5":    map[string]any{"status": "valid", "s": map[string]any{"u": "https://preview.redd.it/5.jpg", "x": 1920, "y": 1080}},
		},
	})

	videoPost := redditPostThing(map[string]any{
		"id":           "vid002",
		"title":        "Rocket booster landing",
		"selftext":     "",
		"subreddit":    "space",
		"author":       "astro",
		"created_utc":  nowSec - 7200,
		"score":        9100,
		"likes":        true,
		"num_comments": 412,
		"is_video":     true,
		"spoiler":      true,
		"preview": map[string]any{
			"images": []any{
				map[string]any{
					"source": map[string]any{"url": "https://preview.redd.it/vid002.jpg?s=1", "width": 1280, "height": 720},
				},
			},
		},
		"secure_media": map[string]any{
			"reddit_video": map[string]any{
				"hls_url":      "https://v.redd.it/vid002/HLSPlaylist.m3u8?a=1&amp;b=2",
				"fallback_url": "https://v.redd.it/vid002/DASH_720.mp4?source=fallback",
				"duration":     84,
				"width":        1280,
				"height":       720,
				"is_gif":       false,
			},
		},
	})

	gifPost := redditPostThing(map[string]any{
		"id":           "gif003",
		"title":        "Cat loop",
		"selftext":     "",
		"subreddit":    "cats",
		"author":       "catfan",
		"created_utc":  nowSec - 30,
		"score":        500,
		"num_comments": 12,
		"is_video":     true,
		"media": map[string]any{
			"reddit_video": map[string]any{
				"hls_url":      "https://v.redd.it/gif003/HLSPlaylist.m3u8",
				"fallback_url": "https://v.redd.it/gif003/DASH_480.mp4",
				"duration":     5,
				"width":        640,
				"height":       480,
				"is_gif":       true,
			},
		},
	})

	imagePost := redditPostThing(map[string]any{
		"id":                     "img004",
		"title":                  "Single wallpaper",
		"selftext":               "",
		"subreddit":              "wallpapers",
		"author":                 "designer",
		"created_utc":            nowSec - 3*86400,
		"score":                  1200,
		"post_hint":              "image",
		"url_overridden_by_dest": "https://i.redd.it/single.png",
		"preview": map[string]any{
			"images": []any{
				map[string]any{"source": map[string]any{"url": "https://preview.redd.it/single.png", "width": 2560, "height": 1440}},
			},
		},
	})

	linkPost := redditPostThing(map[string]any{
		"id":                     "lnk005",
		"title":                  "Go 1.25 Release Notes",
		"selftext":               "",
		"subreddit":              "golang",
		"author":                 "gopher",
		"created_utc":            nowSec - 3600,
		"score":                  780,
		"is_self":                false,
		"domain":                 "go.dev",
		"url_overridden_by_dest": "https://go.dev/doc/go1.25",
		"preview": map[string]any{
			"images": []any{
				map[string]any{"source": map[string]any{"url": "https://external-preview.redd.it/go125.png", "width": 1200, "height": 630}},
			},
		},
	})

	crossPost := redditPostThing(map[string]any{
		"id":          "xps006",
		"title":       "Thought r/programming would like this",
		"selftext":    "",
		"subreddit":   "programming",
		"author":      "sharer",
		"created_utc": nowSec - 600,
		"score":       310,
		"url":         "https://i.redd.it/orig.jpg",
		"crosspost_parent_list": []any{
			map[string]any{
				"id":          "orig99",
				"title":       "Original benchmark chart",
				"subreddit":   "golang",
				"author":      "benchmarker",
				"created_utc": nowSec - 7200,
				"is_video":    false,
				"preview": map[string]any{
					"images": []any{
						map[string]any{"source": map[string]any{"url": "https://preview.redd.it/orig99.jpg", "width": 1000, "height": 500}},
					},
				},
			},
		},
	})

	selfTextPost := redditPostThing(map[string]any{
		"id":          "slf007",
		"title":       "Markdown &amp; Entities Deep Dive",
		"selftext":    "### Heading\n\nCheck **bold** &amp; [Go Docs](https://go.dev) with &lt;tag&gt; &quot;q&quot; &#39;a&#39;.\n\n> Quoted insight\n\n- First item\n- Second item\n\n```go\nfmt.Println(\"hello\")\n```",
		"subreddit":   "golang",
		"author":      "writer",
		"created_utc": nowSec - 120,
		"score":       42,
		"is_self":     true,
	})

	nsfwPost := redditPostThing(map[string]any{
		"id":          "nsf008",
		"title":       "NSFW hidden by default",
		"selftext":    "18+ body",
		"subreddit":   "art",
		"author":      "artist",
		"created_utc": nowSec - 60,
		"score":       15,
		"over_18":     true,
		"is_self":     true,
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("raw_json") != "1" {
			http.Error(w, "missing raw_json=1", http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/r/popular/hot.json":
			_ = json.NewEncoder(w).Encode(redditListing("t3_next",
				galleryPost, videoPost, gifPost, imagePost, linkPost, crossPost, selfTextPost, nsfwPost))
		case "/r/EarthPorn/comments/gal001.json", "/comments/gal001.json":
			_ = json.NewEncoder(w).Encode([]any{redditListing("", galleryPost), redditListing("")})
		case "/r/space/comments/vid002.json", "/comments/vid002.json":
			_ = json.NewEncoder(w).Encode([]any{redditListing("", videoPost), redditListing("")})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	inst := openRedditTestInstance(t, srv.URL)
	ctx := context.Background()

	feed, err := inst.HomeFeed(ctx, "")
	if err != nil {
		t.Fatalf("HomeFeed: %v", err)
	}
	if len(feed.Sections) != 1 || len(feed.Sections[0].Cards) != 7 || feed.NextCursor != "t3_next" || !feed.HasMore {
		t.Fatalf("unexpected HomeFeed (NSFW should be filtered): sections=%d cards=%d cursor=%q hasMore=%v",
			len(feed.Sections), len(feed.Sections[0].Cards), feed.NextCursor, feed.HasMore)
	}
	cards := feed.Sections[0].Cards

	// 1. Gallery (ALL 5 valid images preserved, NOT capped at 4!)
	gal := cards[0]
	if gal.ID != "t3_gal001" || gal.WorkID != "t3_gal001" || gal.Area != "r/EarthPorn" || gal.AuthorHandle != "u/hiker42" {
		t.Fatalf("gallery metadata mismatch: %+v", gal)
	}
	if gal.Description != "" {
		t.Fatalf("empty selftext must produce empty card.Description, got %q", gal.Description)
	}
	if !gal.Pinned || gal.Remarks != "5 图" || len(gal.Media) != 5 {
		t.Fatalf("gallery media mismatch: pinned=%v remarks=%q mediaLen=%d", gal.Pinned, gal.Remarks, len(gal.Media))
	}
	if gal.Media[0].URL != "https://preview.redd.it/1.jpg?width=1600&s=1" || gal.Media[2].URL != "https://i.redd.it/3.gif" {
		t.Fatalf("gallery URLs mismatch: %+v", gal.Media)
	}
	if gal.AvatarURL != "https://styles.redditmedia.com/t5_ep/icon.png?width=256&s=abc" {
		t.Fatalf("sr_detail avatar mismatch: %q", gal.AvatarURL)
	}
	if len(gal.Badges) != 2 || gal.Badges[0].Text != "OC Showcase" || gal.Badges[1].Text != "OC" || gal.Badges[1].Color != "#10B981" {
		t.Fatalf("gallery badges mismatch: %+v", gal.Badges)
	}
	if gal.Social == nil || gal.Social.Likes != 2450 || gal.Social.Comments != 88 || gal.Social.Shares != 5 {
		t.Fatalf("gallery social mismatch: %+v", gal.Social)
	}
	galDet, err := inst.Detail(ctx, "gal001") // accepts bare ID too
	if err != nil || len(galDet.Images) != 5 {
		t.Fatalf("Detail(gal001) images=%d err=%v", len(galDet.Images), err)
	}

	// 2. Video (HLS preferred over MP4, duration "1:24", Spoiler badge)
	vid := cards[1]
	if !vid.Playable || vid.Remarks != "1:24" || vid.TimeText != "2小时前" {
		t.Fatalf("video card mismatch: playable=%v remarks=%q time=%q", vid.Playable, vid.Remarks, vid.TimeText)
	}
	if len(vid.Badges) != 1 || vid.Badges[0].Text != "Spoiler" || vid.Badges[0].Color != "#F59E0B" {
		t.Fatalf("video spoiler badge mismatch: %+v", vid.Badges)
	}
	eps, err := inst.Episodes(ctx, vid.ID, 0, 20)
	if err != nil || len(eps.Episodes) != 1 || eps.Episodes[0].Token != "t3_vid002" {
		t.Fatalf("Episodes(video) = %+v err=%v", eps, err)
	}
	streamDefault, err := inst.ResolvePlayable(ctx, vid.ID, "")
	if err != nil {
		t.Fatalf("ResolvePlayable default: %v", err)
	}
	if streamDefault.URLKind != "hls" || streamDefault.StreamURL != "https://v.redd.it/vid002/HLSPlaylist.m3u8?a=1&b=2" || len(streamDefault.Lines) != 2 {
		t.Fatalf("ResolvePlayable default = %+v, want HLS first + 2 lines", streamDefault)
	}
	if streamDefault.Headers["Referer"] != "https://www.reddit.com/" || streamDefault.Headers["User-Agent"] == "" {
		t.Fatalf("ResolvePlayable headers mismatch: %+v", streamDefault.Headers)
	}
	streamMP4, err := inst.ResolvePlayable(ctx, vid.ID, "mp4")
	if err != nil || streamMP4.URLKind != "mp4" || !strings.Contains(streamMP4.StreamURL, "DASH_720.mp4") {
		t.Fatalf("ResolvePlayable mp4 = %+v err=%v", streamMP4, err)
	}

	// 3. GIF video
	if !cards[2].Playable || cards[2].Remarks != "GIF" || cards[2].TimeText != "刚刚" {
		t.Fatalf("gif card mismatch: %+v", cards[2])
	}

	// 4. Single image
	img := cards[3]
	if img.Playable || img.ContentKind != ContentKindGallery || len(img.Media) != 1 || img.Media[0].URL != "https://i.redd.it/single.png" || img.TimeText != "3天前" {
		t.Fatalf("single image card mismatch: %+v", img)
	}

	// 5. External link card (no duplicate poster_url)
	lnk := cards[4]
	if lnk.LinkCard == nil || lnk.LinkCard.Kind != "link" || lnk.LinkCard.URL != "https://go.dev/doc/go1.25" || lnk.LinkCard.Domain != "go.dev" || lnk.LinkCard.ImageURL != "https://external-preview.redd.it/go125.png" {
		t.Fatalf("link card mismatch: %+v", lnk.LinkCard)
	}
	if lnk.PosterURL != "" || len(lnk.Media) != 0 {
		t.Fatalf("link post should not duplicate outer poster/media: poster=%q media=%d", lnk.PosterURL, len(lnk.Media))
	}

	// 6. Crosspost -> QuotedPost
	xp := cards[5]
	if xp.Quoted == nil || xp.Quoted.ID != "t3_orig99" || xp.Quoted.AuthorName != "r/golang" || xp.Quoted.AuthorHandle != "u/benchmarker" || xp.Quoted.Text != "Original benchmark chart" || xp.Quoted.PosterURL != "https://preview.redd.it/orig99.jpg" {
		t.Fatalf("crosspost quoted mismatch: %+v", xp.Quoted)
	}

	// 7. Selftext Markdown cleanup & HTML entities
	slf := cards[6]
	if slf.Title != "Markdown & Entities Deep Dive" {
		t.Fatalf("selftext title mismatch: %q", slf.Title)
	}
	for _, want := range []string{
		"Heading",
		`Check bold & Go Docs (https://go.dev) with <tag> "q" 'a'.`,
		"> Quoted insight",
		"• First item",
		`fmt.Println("hello")`,
	} {
		if !strings.Contains(slf.Description, want) {
			t.Fatalf("cleaned markdown missing %q in:\n%s", want, slf.Description)
		}
	}
}

func TestRedditGuestBlockReturnsSignInHint(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`<!doctype html><html><body>Whoa there, pardner! Your request has been blocked by network security.</body></html>`))
	}))
	defer srv.Close()

	inst := openRedditTestInstance(t, srv.URL)
	_, err := inst.HomeFeed(context.Background(), "")
	if err == nil {
		t.Fatal("expected error on Reddit 403 HTML block page")
	}
	if !strings.Contains(err.Error(), "请先登录 Reddit") {
		t.Fatalf("guest block error = %q, want message containing \"请先登录 Reddit\"", err.Error())
	}
	if strings.Contains(strings.ToLower(err.Error()), "<html") {
		t.Fatalf("guest block error leaked raw HTML: %q", err.Error())
	}
}

func TestRedditAuthenticatedFlowCommentsInteractAndSearch(t *testing.T) {
	t.Parallel()
	nowSec := time.Now().Unix()

	var (
		mu              sync.Mutex
		voteCalls       []url.Values
		voteModhashes   []string
		saveCalls       []string
		subscribeCalls  []url.Values
		commentCalls    []url.Values
		commentSorts    []string
		moreChildrenReq []url.Values
		searchQueries   []url.Values
		seenPaths       []string
	)

	makePost := func(id, title, sub string, playable bool) map[string]any {
		d := map[string]any{
			"id":           id,
			"title":        title,
			"selftext":     "Body of " + id,
			"subreddit":    sub,
			"author":       "alice",
			"created_utc":  nowSec - 300,
			"score":        100,
			"num_comments": 5,
			"is_self":      !playable,
		}
		if playable {
			d["is_video"] = true
			d["secure_media"] = map[string]any{
				"reddit_video": map[string]any{
					"hls_url":      "https://v.redd.it/" + id + "/HLSPlaylist.m3u8",
					"fallback_url": "https://v.redd.it/" + id + "/DASH_720.mp4",
					"duration":     42,
					"width":        1280,
					"height":       720,
				},
			}
		}
		return redditPostThing(d)
	}

	makeComment := func(id, author, body string, score int, isOP, pinned bool, replies any) map[string]any {
		return map[string]any{
			"kind": "t1",
			"data": map[string]any{
				"id":           id,
				"author":       author,
				"body":         body,
				"score":        score,
				"likes":        true,
				"is_submitter": isOP,
				"stickied":     pinned,
				"created_utc":  nowSec - 60,
				"replies":      replies,
			},
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		seenPaths = append(seenPaths, r.URL.Path)
		mu.Unlock()

		switch r.URL.Path {
		case "/api/me.json":
			ck := r.Header.Get("Cookie")
			if !strings.Contains(ck, "reddit_session=") && !strings.Contains(ck, "token_v2=") {
				_ = json.NewEncoder(w).Encode(map[string]any{})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"kind": "t2",
				"data": map[string]any{
					"id":            "u999",
					"name":          "alice",
					"snoovatar_img": "https://i.redd.it/snoovatar/alice.png",
					"total_karma":   15420,
					"link_karma":    5420,
					"comment_karma": 10000,
					"modhash":       "mh_secret_abc",
				},
			})

		case "/best.json":
			after := r.URL.Query().Get("after")
			if after == "t3_p1" {
				_ = json.NewEncoder(w).Encode(redditListing("", makePost("p2", "Page 2 Post", "golang", false)))
				return
			}
			_ = json.NewEncoder(w).Encode(redditListing("t3_p1", makePost("p1", "Page 1 Post", "golang", false)))

		case "/r/golang/top.json":
			_ = json.NewEncoder(w).Encode(redditListing("", makePost("go1", "Top Go Post", "golang", false)))

		case "/r/rust/hot.json":
			_ = json.NewEncoder(w).Encode(redditListing("", makePost("rs1", "Rust Hot Post", "rust", false)))

		case "/user/alice/saved.json":
			_ = json.NewEncoder(w).Encode(redditListing("", makePost("sav1", "Saved Post", "programming", false)))

		case "/user/alice/submitted.json":
			_ = json.NewEncoder(w).Encode(redditListing("",
				makePost("sub1", "Text Post", "golang", false),
				makePost("sub2", "Video Post", "golang", true),
			))

		case "/user/alice/comments.json":
			_ = json.NewEncoder(w).Encode(redditListing("", map[string]any{
				"kind": "t1",
				"data": map[string]any{
					"id":          "uc1",
					"link_id":     "t3_p1",
					"link_title":  "Parent Thread",
					"subreddit":   "golang",
					"author":      "alice",
					"body":        "My helpful comment",
					"score":       33,
					"likes":       true,
					"created_utc": nowSec - 120,
				},
			}))

		case "/user/alice/upvoted.json":
			_ = json.NewEncoder(w).Encode(redditListing("", makePost("up1", "Upvoted Post", "golang", false)))

		case "/search.json":
			mu.Lock()
			searchQueries = append(searchQueries, r.URL.Query())
			mu.Unlock()
			if r.URL.Query().Get("q") == "site:v.redd.it" {
				_ = json.NewEncoder(w).Encode(redditListing("t3_vnext", makePost("v1", "Short Feed Video", "videos", true)))
				return
			}
			_ = json.NewEncoder(w).Encode(redditListing("", makePost("sr1", "Search Match", "golang", false)))

		case "/api/subreddit_autocomplete_v2.json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"kind": "Listing",
				"data": map[string]any{
					"children": []any{
						map[string]any{
							"kind": "t5",
							"data": map[string]any{
								"display_name": "programming",
								"title":        "Computer Programming",
								"subscribers":  6200000,
								"over18":       false,
							},
						},
					},
				},
			})

		case "/r/golang/comments/p1.json", "/comments/p1.json":
			mu.Lock()
			commentSorts = append(commentSorts, r.URL.Query().Get("sort"))
			mu.Unlock()
			deepChild := makeComment("c1_1_1", "charlie", "Deep nested reply", 4, false, false, "")
			directChild1 := makeComment("c1_1", "bob", "Direct reply 1", 9, false, false, redditListing("", deepChild))
			directChild2 := makeComment("c1_2", "dave", "Direct reply 2", 3, false, false, "")
			directChild3 := makeComment("c1_3", "eve", "Direct reply 3 (overflow cached)", 2, false, false, "")
			moreNested := map[string]any{
				"kind": "more",
				"data": map[string]any{"count": 1, "children": []any{"c1_more1"}},
			}
			rootComment := makeComment("c1", "alice", "Root OP comment", 50, true, true,
				redditListing("", directChild1, directChild2, directChild3, moreNested))
			moreTop := map[string]any{
				"kind": "more",
				"data": map[string]any{"count": 1, "children": []any{"c2_top"}},
			}
			_ = json.NewEncoder(w).Encode([]any{
				redditListing("", makePost("p1", "Page 1 Post", "golang", false)),
				redditListing("", rootComment, moreTop),
			})

		case "/api/morechildren.json":
			mu.Lock()
			moreChildrenReq = append(moreChildrenReq, r.URL.Query())
			mu.Unlock()
			childrenParam := r.URL.Query().Get("children")
			if strings.Contains(childrenParam, "c1_more1") {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"json": map[string]any{
						"errors": []any{},
						"data": map[string]any{
							"things": []any{
								map[string]any{
									"kind": "t1",
									"data": map[string]any{
										"id":          "c1_more1",
										"parent_id":   "t1_c1",
										"author":      "frank",
										"body":        "Loaded via morechildren",
										"score":       6,
										"created_utc": nowSec - 10,
									},
								},
							},
						},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"json": map[string]any{
					"errors": []any{},
					"data": map[string]any{
						"things": []any{
							makeComment("c2_top", "grace", "Loaded top-level more comment", 11, false, false, ""),
						},
					},
				},
			})

		case "/api/vote":
			body, _ := io.ReadAll(r.Body)
			vals, _ := url.ParseQuery(string(body))
			mu.Lock()
			voteCalls = append(voteCalls, vals)
			voteModhashes = append(voteModhashes, r.Header.Get("X-Modhash"))
			mu.Unlock()
			_, _ = w.Write([]byte(`{}`))

		case "/api/save", "/api/unsave":
			body, _ := io.ReadAll(r.Body)
			vals, _ := url.ParseQuery(string(body))
			mu.Lock()
			saveCalls = append(saveCalls, r.URL.Path+":"+vals.Get("id")+":uh="+vals.Get("uh"))
			mu.Unlock()
			_, _ = w.Write([]byte(`{}`))

		case "/api/subscribe":
			body, _ := io.ReadAll(r.Body)
			vals, _ := url.ParseQuery(string(body))
			mu.Lock()
			subscribeCalls = append(subscribeCalls, vals)
			mu.Unlock()
			_, _ = w.Write([]byte(`{}`))

		case "/api/comment":
			body, _ := io.ReadAll(r.Body)
			vals, _ := url.ParseQuery(string(body))
			mu.Lock()
			commentCalls = append(commentCalls, vals)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"json": map[string]any{
					"errors": []any{},
					"data": map[string]any{
						"things": []any{
							makeComment("c_new", "alice", vals.Get("text"), 1, true, false, ""),
						},
					},
				},
			})

		case "/user/alice/about.json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"kind": "t2",
				"data": map[string]any{
					"name":          "alice",
					"snoovatar_img": "https://i.redd.it/snoovatar/alice.png",
					"total_karma":   15420,
					"link_karma":    5420,
					"comment_karma": 10000,
					"subreddit": map[string]any{
						"title":              "Alice Dev",
						"banner_img":         "https://styles.redditmedia.com/alice_banner.jpg",
						"public_description": "Systems programmer",
						"user_is_subscriber": true,
					},
				},
			})

		case "/r/golang/about.json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"kind": "t5",
				"data": map[string]any{
					"display_name":       "golang",
					"community_icon":     "https://styles.redditmedia.com/golang_icon.png",
					"subscribers":        245000,
					"public_description": "Ask questions and post articles about Go.",
					"user_is_subscriber": true,
				},
			})

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	inst := openRedditTestInstance(t, srv.URL)
	ctx := context.Background()

	// 1. Cookie import validation & formats
	if err := inst.ImportCookie("foo=bar; loid=123"); err == nil {
		t.Fatal("expected ImportCookie without reddit_session/token_v2 to fail")
	}
	// Copy as cURL with token_v2
	if err := inst.ImportCookie(`curl 'https://www.reddit.com/' -H 'cookie: token_v2=tok_v2_abc; loid=xyz'`); err != nil {
		t.Fatalf("ImportCookie(cURL token_v2): %v", err)
	}
	// Cookie-Editor JSON with reddit_session
	if err := inst.ImportCookie(`[{"name":"reddit_session","value":"sess_999","domain":".reddit.com","path":"/"},{"name":"other","value":"skip","domain":".example.com"}]`); err != nil {
		t.Fatalf("ImportCookie(JSON reddit_session): %v", err)
	}

	// 2. AuthStatus & signed-in channels
	auth, err := inst.AuthStatus(ctx)
	if err != nil || !auth.SignedIn || auth.UserID != "alice" || auth.Nickname != "u/alice" || auth.Avatar == "" {
		t.Fatalf("AuthStatus signed in = %+v err=%v", auth, err)
	}
	chs, err := inst.Channels(ctx)
	if err != nil || len(chs) != 6 || chs[4].ID != "saved" || chs[5].ID != "me" {
		t.Fatalf("signed-in channels = %+v err=%v", chs, err)
	}

	// 3. Pagination across page 1 -> page 2
	pg1, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "home", Filters: map[string]string{"category": "best"}, Page: 1})
	if err != nil || len(pg1.Cards) != 1 || pg1.Cards[0].ID != "t3_p1" || !pg1.HasMore {
		t.Fatalf("home page 1 = %+v err=%v", pg1, err)
	}
	pg2, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "home", Filters: map[string]string{"category": "best"}, Page: 2})
	if err != nil || len(pg2.Cards) != 1 || pg2.Cards[0].ID != "t3_p2" {
		t.Fatalf("home page 2 = %+v err=%v", pg2, err)
	}

	// 4. Subreddit list, user tabs, saved, me, search, suggest, shortDramaFeed
	subPg, err := inst.BrowseCatalog(ctx, BrowseQuery{Sort: "top", Filters: map[string]string{"list": "sub:golang"}, Page: 1})
	if err != nil || len(subPg.Cards) != 1 || subPg.Cards[0].ID != "t3_go1" {
		t.Fatalf("sub:golang top = %+v err=%v", subPg, err)
	}
	qSubPg, err := inst.BrowseCatalog(ctx, BrowseQuery{Query: "r/rust", Page: 1})
	if err != nil || len(qSubPg.Cards) != 1 || qSubPg.Cards[0].ID != "t3_rs1" {
		t.Fatalf("query r/rust = %+v err=%v", qSubPg, err)
	}
	qUserPg, err := inst.BrowseCatalog(ctx, BrowseQuery{Query: "u/alice", Page: 1})
	if err != nil || len(qUserPg.Cards) != 2 {
		t.Fatalf("query u/alice = %+v err=%v", qUserPg, err)
	}
	qUrlPg, err := inst.BrowseCatalog(ctx, BrowseQuery{Query: "https://redd.it/p1", Page: 1})
	if err != nil || len(qUrlPg.Cards) != 1 || qUrlPg.Cards[0].ID != "t3_p1" {
		t.Fatalf("query redd.it URL = %+v err=%v", qUrlPg, err)
	}
	searchPg, err := inst.BrowseCatalog(ctx, BrowseQuery{Query: "golang", Sort: "top", Filters: map[string]string{"t": "month"}, Page: 1})
	if err != nil || len(searchPg.Cards) != 1 || searchPg.Cards[0].ID != "t3_sr1" {
		t.Fatalf("search golang = %+v err=%v", searchPg, err)
	}
	if len(searchQueries) == 0 || searchQueries[0].Get("sort") != "top" || searchQueries[0].Get("t") != "month" {
		t.Fatalf("unexpected search params: %+v", searchQueries)
	}
	savedPg, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "saved", Page: 1})
	if err != nil || len(savedPg.Cards) != 1 || savedPg.Cards[0].ID != "t3_sav1" {
		t.Fatalf("saved = %+v err=%v", savedPg, err)
	}
	meReplies, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "me", Filters: map[string]string{"category": "replies"}, Page: 1})
	if err != nil || len(meReplies.Cards) != 1 || meReplies.Cards[0].WorkID != "t3_p1" || meReplies.Cards[0].Description != "My helpful comment" {
		t.Fatalf("me replies = %+v err=%v", meReplies, err)
	}
	meMedia, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "me", Filters: map[string]string{"category": "media"}, Page: 1})
	if err != nil || len(meMedia.Cards) != 1 || meMedia.Cards[0].ID != "t3_sub2" {
		t.Fatalf("me media = %+v err=%v", meMedia, err)
	}
	meLikes, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "me", Filters: map[string]string{"category": "likes"}, Page: 1})
	if err != nil || len(meLikes.Cards) != 1 || meLikes.Cards[0].ID != "t3_up1" {
		t.Fatalf("me likes = %+v err=%v", meLikes, err)
	}
	sugs, err := inst.Suggest(ctx, "prog")
	if err != nil || len(sugs) != 1 || sugs[0].Label != "r/programming" || !strings.Contains(sugs[0].Subtitle, "6.2M") {
		t.Fatalf("Suggest(prog) = %+v err=%v", sugs, err)
	}
	vidFeed, err := inst.ShortDramaFeed(ctx, "", "", 10)
	if err != nil || len(vidFeed.Items) != 1 || vidFeed.Items[0].Card.ID != "t3_v1" || vidFeed.NextCursor != "t3_vnext" {
		t.Fatalf("ShortDramaFeed = %+v err=%v", vidFeed, err)
	}

	// 5. Comments: sort modes + nested reply_to + cached overflow + morechildren (nested & top-level)
	cmBest, err := inst.Comments(ctx, "t3_p1", "sort:best", "", "")
	if err != nil || len(cmBest.Comments) != 1 {
		t.Fatalf("Comments(best) = %+v err=%v", cmBest, err)
	}
	root := cmBest.Comments[0]
	if root.ID != "t1_c1" || !root.IsAuthor || !root.Pinned || root.AuthorHandle != "u/alice" || root.LikeCount != 50 || !root.Liked {
		t.Fatalf("root comment mismatch: %+v", root)
	}
	// First 3 replies previewed inline: direct child c1_1 (no reply_to), deep child c1_1_1 (reply_to u/bob), direct child c1_2
	if len(root.Replies) != 3 || root.Replies[0].ReplyTo != "" || root.Replies[1].ReplyTo != "u/bob" || !root.ReplyHasMore || root.ReplyCursor == "" {
		t.Fatalf("nested replies mismatch: replies=%+v hasMore=%v cursor=%q", root.Replies, root.ReplyHasMore, root.ReplyCursor)
	}
	// Expand cached overflow reply (c1_3)
	exp1, err := inst.Comments(ctx, "t3_p1", "", root.ID, root.ReplyCursor)
	if err != nil || len(exp1.Replies) != 1 || exp1.Replies[0].ID != "t1_c1_3" || !exp1.ReplyHasMore || !strings.HasPrefix(exp1.ReplyCursor, "more:") {
		t.Fatalf("expanded cached replies = %+v err=%v", exp1, err)
	}
	// Expand nested morechildren (c1_more1)
	exp2, err := inst.Comments(ctx, "t3_p1", "", root.ID, exp1.ReplyCursor)
	if err != nil || len(exp2.Replies) != 1 || exp2.Replies[0].ID != "t1_c1_more1" || exp2.ReplyHasMore {
		t.Fatalf("expanded morechildren replies = %+v err=%v", exp2, err)
	}
	// Expand top-level more comments (c2_top)
	if !cmBest.HasMore || cmBest.Cursor == "" {
		t.Fatalf("expected top-level more cursor, got %+v", cmBest)
	}
	cmMoreTop, err := inst.Comments(ctx, "t3_p1", cmBest.Cursor, "", "")
	if err != nil || len(cmMoreTop.Comments) != 1 || cmMoreTop.Comments[0].ID != "t1_c2_top" {
		t.Fatalf("top-level morechildren = %+v err=%v", cmMoreTop, err)
	}
	// Sort top & new trigger backend requests with sort=top and sort=new
	if _, err := inst.Comments(ctx, "t3_p1", "sort:top", "", ""); err != nil {
		t.Fatalf("Comments(sort:top): %v", err)
	}
	if _, err := inst.Comments(ctx, "t3_p1", "sort:new", "", ""); err != nil {
		t.Fatalf("Comments(sort:new): %v", err)
	}
	if !slices.Contains(commentSorts, "confidence") || !slices.Contains(commentSorts, "top") || !slices.Contains(commentSorts, "new") {
		t.Fatalf("commentSorts = %v, want confidence, top, new", commentSorts)
	}

	// 6. PostComment + Interact (vote, save/unsave, subscribe sub & user) with modhash
	posted, err := inst.PostComment(ctx, CommentPostInput{WorkID: "t3_p1", Text: "Great post!", TargetCommentID: "t1_c1"})
	if err != nil || posted.ID != "t1_c_new" || posted.Text != "Great post!" {
		t.Fatalf("PostComment = %+v err=%v", posted, err)
	}
	if len(commentCalls) != 1 || commentCalls[0].Get("thing_id") != "t1_c1" || commentCalls[0].Get("uh") != "mh_secret_abc" {
		t.Fatalf("commentCalls = %+v", commentCalls)
	}

	if err := inst.Interact(ctx, "t3_p1", InteractLike, true); err != nil {
		t.Fatalf("Interact(like true): %v", err)
	}
	if err := inst.Interact(ctx, "t3_p1", InteractLike, false); err != nil {
		t.Fatalf("Interact(like false): %v", err)
	}
	if len(voteCalls) != 2 || voteCalls[0].Get("dir") != "1" || voteCalls[1].Get("dir") != "0" || voteModhashes[0] != "mh_secret_abc" {
		t.Fatalf("voteCalls=%+v modhashes=%+v", voteCalls, voteModhashes)
	}

	if err := inst.Interact(ctx, "t3_p1", InteractCollect, true); err != nil {
		t.Fatalf("Interact(collect true): %v", err)
	}
	if err := inst.Interact(ctx, "t3_p1", InteractCollect, false); err != nil {
		t.Fatalf("Interact(collect false): %v", err)
	}
	if len(saveCalls) != 2 || saveCalls[0] != "/api/save:t3_p1:uh=mh_secret_abc" || saveCalls[1] != "/api/unsave:t3_p1:uh=mh_secret_abc" {
		t.Fatalf("saveCalls = %+v", saveCalls)
	}

	if err := inst.Interact(ctx, "sub:golang", InteractFollow, true); err != nil {
		t.Fatalf("Interact(follow sub): %v", err)
	}
	if err := inst.Interact(ctx, "user:alice:tok", InteractFollow, false); err != nil {
		t.Fatalf("Interact(follow user): %v", err)
	}
	if len(subscribeCalls) != 2 ||
		subscribeCalls[0].Get("action") != "sub" || subscribeCalls[0].Get("sr_name") != "golang" ||
		subscribeCalls[1].Get("action") != "unsub" || subscribeCalls[1].Get("sr_name") != "u_alice" {
		t.Fatalf("subscribeCalls = %+v", subscribeCalls)
	}

	// 7. UserProfile (user & subreddit)
	uProf, err := inst.UserProfile(ctx, "alice")
	if err != nil || uProf.RedID != "u/alice" || uProf.Fans != 15420 || uProf.Liked != 10000 || uProf.Posts != 5420 {
		t.Fatalf("UserProfile(alice) = %+v err=%v", uProf, err)
	}
	sProf, err := inst.UserProfile(ctx, "sub:golang")
	if err != nil || sProf.Name != "r/golang" || sProf.Fans != 245000 || !sProf.Following {
		t.Fatalf("UserProfile(sub:golang) = %+v err=%v", sProf, err)
	}

	// 8. Logout clears session
	if err := inst.Logout(ctx); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	authAfter, err := inst.AuthStatus(ctx)
	if err != nil || authAfter.SignedIn {
		t.Fatalf("AuthStatus after logout = %+v err=%v", authAfter, err)
	}
	_ = moreChildrenReq
	_ = seenPaths
}

func TestRedditSettingsAndOAuthMode(t *testing.T) {
	t.Parallel()
	var (
		mu             sync.Mutex
		seenAuthHeader string
		seenUA         string
	)
	nowSec := time.Now().Unix()
	nsfwPost := redditPostThing(map[string]any{
		"id":          "nsf999",
		"title":       "Adult art showcase",
		"selftext":    "NSFW text",
		"subreddit":   "art",
		"author":      "painter",
		"created_utc": nowSec - 60,
		"score":       88,
		"over_18":     true,
		"is_self":     true,
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		seenAuthHeader = r.Header.Get("Authorization")
		seenUA = r.Header.Get("User-Agent")
		mu.Unlock()
		switch r.URL.Path {
		case "/api/me.json":
			if r.Header.Get("Authorization") != "Bearer oauth_tok_xyz" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"kind": "t2",
				"data": map[string]any{
					"id":          "oa1",
					"name":        "oauth_user",
					"total_karma": 500,
				},
			})
		case "/best.json", "/r/popular/hot.json":
			_ = json.NewEncoder(w).Encode(redditListing("", nsfwPost))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	inst := openRedditTestInstance(t, srv.URL)
	ctx := context.Background()

	// 1. Initial schema defaults: show_nsfw=false, favorite_subs=[], oauth_token has_secret=false
	schema, err := inst.SettingsSchema(ctx)
	if err != nil {
		t.Fatalf("SettingsSchema: %v", err)
	}
	findField := func(s SettingsSchema, key string) (SettingField, bool) {
		for _, sec := range s.Sections {
			for _, f := range sec.Fields {
				if f.Key == key {
					return f, true
				}
			}
		}
		return SettingField{}, false
	}
	if f, ok := findField(schema, "show_nsfw"); !ok || f.BoolValue {
		t.Fatalf("initial show_nsfw = %+v (ok=%v), want false", f, ok)
	}
	if f, ok := findField(schema, "oauth_token"); !ok || f.HasSecret || f.Value != "" {
		t.Fatalf("initial oauth_token = %+v (ok=%v)", f, ok)
	}

	// 2. Toggle show_nsfw ON -> NSFW post appears with red NSFW badge
	res, err := inst.CallAction(ctx, "show_nsfw", map[string]string{"value": "true"})
	if err != nil || !res.Reload || res.Schema == nil {
		t.Fatalf("CallAction(show_nsfw=true) = %+v err=%v", res, err)
	}
	feed, err := inst.HomeFeed(ctx, "")
	if err != nil || len(feed.Sections) != 1 || len(feed.Sections[0].Cards) != 1 {
		t.Fatalf("HomeFeed with show_nsfw=true = %+v err=%v", feed, err)
	}
	if b := feed.Sections[0].Cards[0].Badges; len(b) != 1 || b[0].Text != "NSFW" || b[0].Color != "#EF4444" {
		t.Fatalf("NSFW badge mismatch: %+v", b)
	}

	// 3. Add/remove favorite subreddit -> immediately reflected in Channels() explore filter options
	addRes, err := inst.CallAction(ctx, "add_favorite_sub", map[string]string{"value": "r/golang"})
	if err != nil || !addRes.Reload {
		t.Fatalf("add_favorite_sub = %+v err=%v", addRes, err)
	}
	chs, err := inst.Channels(ctx)
	if err != nil {
		t.Fatalf("Channels after add_favorite_sub: %v", err)
	}
	exploreOpts := chs[2].Filters[0].Options
	if !slices.ContainsFunc(exploreOpts, func(o FilterOption) bool { return o.Value == "golang" && o.Label == "r/golang" }) {
		t.Fatalf("explore filters missing pinned r/golang: %+v", exploreOpts)
	}

	rmRes, err := inst.CallAction(ctx, "favorite_subs", map[string]string{"item_id": "golang", "op": "remove"})
	if err != nil || !rmRes.Reload {
		t.Fatalf("remove favorite_sub = %+v err=%v", rmRes, err)
	}
	chs, err = inst.Channels(ctx)
	if err != nil {
		t.Fatalf("Channels after remove favorite_sub: %v", err)
	}
	exploreOpts = chs[2].Filters[0].Options
	if slices.ContainsFunc(exploreOpts, func(o FilterOption) bool { return o.Value == "golang" }) {
		t.Fatalf("explore filters still contain removed r/golang: %+v", exploreOpts)
	}

	// 4. Configure OAuth Bearer Token -> secret masked in schema, sent on requests, AuthStatus works
	saveOAuth, err := inst.CallAction(ctx, "oauth_token", map[string]string{"value": "Bearer oauth_tok_xyz"})
	if err != nil || !saveOAuth.Reload || saveOAuth.Schema == nil {
		t.Fatalf("CallAction(oauth_token) = %+v err=%v", saveOAuth, err)
	}
	if f, ok := findField(*saveOAuth.Schema, "oauth_token"); !ok || !f.HasSecret || f.Value != "" {
		t.Fatalf("oauth_token field after save = %+v, want HasSecret=true Value=\"\"", f)
	}
	auth, err := inst.AuthStatus(ctx)
	if err != nil || !auth.SignedIn || auth.UserID != "oauth_user" {
		t.Fatalf("AuthStatus(oauth) = %+v err=%v", auth, err)
	}
	if seenAuthHeader != "Bearer oauth_tok_xyz" || !strings.Contains(seenUA, "MyReddit") {
		t.Fatalf("OAuth headers mismatch: auth=%q ua=%q", seenAuthHeader, seenUA)
	}

	// 5. Clear OAuth token -> falls back to guest
	clearRes, err := inst.CallAction(ctx, "clear_oauth_token", map[string]string{})
	if err != nil || !clearRes.Reload || clearRes.Schema == nil {
		t.Fatalf("clear_oauth_token = %+v err=%v", clearRes, err)
	}
	if f, ok := findField(*clearRes.Schema, "oauth_token"); !ok || f.HasSecret {
		t.Fatalf("oauth_token field after clear = %+v, want HasSecret=false", f)
	}
	authGuest, err := inst.AuthStatus(ctx)
	if err != nil || authGuest.SignedIn {
		t.Fatalf("AuthStatus after clearing OAuth = %+v err=%v", authGuest, err)
	}
}

// Reddit's network security refuses hot/top/rising listings on
// www.reddit.com to a signed-in session, and serves them to the same session's
// token_v2 as a Bearer token. It refuses new and search either way.
func TestRedditSessionTokenReadsListingsWebRefuses(t *testing.T) {
	t.Parallel()
	const blockPage = `<!doctype html><html><head><title>Blocked</title></head><body>You've been blocked by network security.</body></html>`
	var (
		mu       sync.Mutex
		issued   int
		valid    string
		searches int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		block := func() {
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, blockPage)
		}
		bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		switch r.URL.Path {
		case "/":
			if ck := r.Header.Get("Cookie"); !strings.Contains(ck, "reddit_session=") || strings.Contains(ck, "token_v2=") {
				t.Errorf("renewal sent the wrong cookies: %q", ck)
			}
			issued++
			valid = "tok" + string(rune('0'+issued))
			http.SetCookie(w, &http.Cookie{Name: "token_v2", Value: valid, Path: "/"})
		case "/best.json":
			if bearer != "" {
				block()
				return
			}
			_ = json.NewEncoder(w).Encode(redditListing("", redditPostThing(map[string]any{"id": "best1", "title": "Best", "subreddit": "golang"})))
		case "/search.json":
			searches++
			block()
		case "/new.json":
			block()
		case "/r/secret/hot.json":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"reason":"private","message":"Forbidden","error":403}`)
		case "/hot.json", "/r/all/hot.json", "/r/popular/hot.json":
			if bearer == "" {
				block()
				return
			}
			if bearer != valid {
				w.Header().Set("Content-Type", "text/html")
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `<html><body>whoa there, pardner! Your request has been blocked due to a network policy. Try logging in</body></html>`)
				return
			}
			_ = json.NewEncoder(w).Encode(redditListing("t3_next", redditPostThing(map[string]any{
				"id": "vid" + r.URL.Query().Get("after"), "title": "Listed", "subreddit": "golang", "is_video": true,
				"secure_media": map[string]any{"reddit_video": map[string]any{"hls_url": "https://v.redd.it/x/HLSPlaylist.m3u8", "height": 720}},
			})))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	inst := openRedditTestInstance(t, srv.URL)
	ctx := context.Background()
	if err := inst.ImportCookie("reddit_session=sess_1; loid=l1"); err != nil {
		t.Fatalf("ImportCookie: %v", err)
	}
	browse := func(q BrowseQuery) (BrowsePage, error) { return inst.BrowseCatalog(ctx, q) }
	mustList := func(what string, q BrowseQuery) {
		t.Helper()
		if page, err := browse(q); err != nil || len(page.Cards) != 1 {
			t.Fatalf("%s = %d cards, err=%v; want 1 card", what, len(page.Cards), err)
		}
	}

	mustList("community", BrowseQuery{Kind: "explore", Page: 1, Filters: map[string]string{"category": "all"}})
	mustList("home by hot", BrowseQuery{Kind: "home", Page: 1, Filters: map[string]string{"category": "hot"}})
	mustList("home by best", BrowseQuery{Kind: "home", Page: 1})

	mu.Lock()
	if issued != 1 {
		t.Errorf("token renewed %d times while valid, want 1", issued)
	}
	valid = "expired-on-the-server"
	mu.Unlock()
	mustList("popular after the token expired", BrowseQuery{Kind: "popular", Page: 1})

	mustList("video page 1", BrowseQuery{Kind: "video", Page: 1})
	mustList("video page 2", BrowseQuery{Kind: "video", Page: 2})
	mu.Lock()
	if searches != 1 {
		t.Errorf("video feed searched %d times, want 1: page 2 goes on in the listing page 1 came from", searches)
	}
	renewals := issued
	mu.Unlock()

	// Signing in again helps with neither of these, so neither may ask for it.
	for what, q := range map[string]BrowseQuery{
		"关键词搜索": {Query: "golang", Page: 1},
		"「最新」":  {Kind: "home", Page: 1, Filters: map[string]string{"category": "new"}},
		"私密":    {Kind: "explore", Page: 1, Filters: map[string]string{"category": "secret"}},
	} {
		_, err := browse(q)
		if err == nil || !strings.Contains(err.Error(), what) || strings.Contains(err.Error(), "登录") {
			t.Errorf("error = %v, want one that says %s and not 登录", err, what)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if issued != renewals {
		t.Errorf("a private community renewed the token")
	}
}

// Opening a post asks for its detail and its comments at once, and Reddit gives
// both in one answer. It names comment authors without their pictures.
func TestRedditOpenPostAsksOnceAndShowsAvatars(t *testing.T) {
	t.Parallel()
	comment := func(id, user string, replies ...map[string]any) map[string]any {
		d := map[string]any{"id": id, "author": user, "author_fullname": "t2_" + user, "body": "text " + id}
		if len(replies) > 0 {
			d["replies"] = redditListing("", replies...)
		}
		return map[string]any{"kind": "t1", "data": d}
	}
	var (
		mu          sync.Mutex
		commentReqs int
		avatarReqs  []string
		explorePath string
		hang        = make(chan struct{})
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/comments/"):
			mu.Lock()
			commentReqs++
			mu.Unlock()
			time.Sleep(80 * time.Millisecond)
			id := "post1"
			user := "bob"
			if strings.Contains(r.URL.Path, "post2") {
				id, user = "post2", "slow"
			}
			if strings.Contains(r.URL.Path, "post3") {
				id, user = "post3", "gina"
			}
			_ = json.NewEncoder(w).Encode([]any{
				redditListing("", redditPostThing(map[string]any{"id": id, "title": "Post", "subreddit": "golang", "author": "op"})),
				redditListing("", comment("c1", user, comment("r1", "carol"), comment("r2", "dave"), comment("r3", "erin"), comment("r4", "frank"))),
			})
		case r.URL.Path == "/api/user_data_by_account_ids.json":
			ids := r.URL.Query().Get("ids")
			mu.Lock()
			avatarReqs = append(avatarReqs, ids)
			mu.Unlock()
			if strings.Contains(ids, "t2_slow") {
				select {
				case <-hang:
				case <-r.Context().Done():
				}
				return
			}
			out := map[string]any{}
			for id := range strings.SplitSeq(ids, ",") {
				out[id] = map[string]any{"name": id, "profile_img": "https://styles.redditmedia.com/" + id + ".png"}
			}
			_ = json.NewEncoder(w).Encode(out)
		case strings.HasSuffix(r.URL.Path, "/hot.json"):
			mu.Lock()
			explorePath = r.URL.Path
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(redditListing(""))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	defer close(hang)

	inst := openRedditTestInstance(t, srv.URL)
	ctx := context.Background()
	if err := inst.ImportCookie("reddit_session=s1; token_v2=tok"); err != nil {
		t.Fatalf("ImportCookie: %v", err)
	}

	var (
		wg   sync.WaitGroup
		page CommentsPage
	)
	wg.Go(func() {
		if _, err := inst.Detail(ctx, "post1"); err != nil {
			t.Errorf("Detail: %v", err)
		}
	})
	wg.Go(func() {
		var err error
		if page, err = inst.Comments(ctx, "post1", "", "", ""); err != nil {
			t.Errorf("Comments: %v", err)
		}
	})
	wg.Wait()
	if commentReqs != 1 {
		t.Errorf("opening a post asked for its comments %d times, want 1", commentReqs)
	}
	avatar := func(user string) string { return "https://styles.redditmedia.com/t2_" + user + ".png" }
	if len(page.Comments) != 1 || len(page.Comments[0].Replies) != 3 {
		t.Fatalf("comments = %+v, want 1 with 3 replies shown", page.Comments)
	}
	if got := page.Comments[0].Avatar; got != avatar("bob") {
		t.Errorf("comment avatar = %q", got)
	}
	if got := page.Comments[0].Replies[0].Avatar; got != avatar("carol") {
		t.Errorf("reply avatar = %q", got)
	}
	more, err := inst.Comments(ctx, "post1", "", page.Comments[0].ID, page.Comments[0].ReplyCursor)
	if err != nil || len(more.Replies) != 1 || more.Replies[0].Avatar != avatar("frank") {
		t.Errorf("expanded replies = %+v, err %v; want frank with an avatar", more.Replies, err)
	}
	before := len(avatarReqs)
	if _, err := inst.Comments(ctx, "post1", "", "", ""); err != nil || len(avatarReqs) != before {
		t.Errorf("showing the comments again asked for avatars again: %v, err %v", avatarReqs, err)
	}

	// The app shows the comments first and asks for the pictures after.
	later, err := inst.Comments(WithAvatarsLater(ctx), "post3", "", "", "")
	if err != nil || len(later.Comments) != 1 || later.Comments[0].Avatar != "" || len(avatarReqs) != before {
		t.Errorf("comments first = %+v, err %v; want them without waiting for avatars", later.Comments, err)
	}
	pics, err := inst.Comments(ctx, "post3", later.AvatarsCursor, "", "")
	if err != nil || pics.Avatars["gina"] != avatar("gina") {
		t.Errorf("avatars after = %v, err %v", pics.Avatars, err)
	}

	start := time.Now()
	page, err = inst.Comments(ctx, "post2", "", "", "")
	if err != nil || len(page.Comments) != 1 {
		t.Fatalf("comments with avatars hanging = %+v, err %v", page.Comments, err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("hanging avatars held the comments back %v", d)
	}

	chs, err := inst.Channels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range chs[2].Filters[0].Options {
		if o.Label != "AI" {
			continue
		}
		if _, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "explore", Page: 1, Filters: map[string]string{"category": o.Value}}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(explorePath, "LocalLLaMA+") {
			t.Errorf("the AI tab reads %s, one community only", explorePath)
		}
	}
}

// The cache a plugin shares keeps few entries, and every post listed takes one:
// going through other tabs must not end a list early.
func TestRedditListGoesOnAfterOtherTabs(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		sub := strings.Split(r.URL.Path, "/")[2]
		posts := make([]map[string]any, 15)
		for i := range posts {
			posts[i] = redditPostThing(map[string]any{"id": sub + r.URL.Query().Get("after") + string(rune('a'+i)), "title": "P", "subreddit": sub})
		}
		_ = json.NewEncoder(w).Encode(redditListing("next", posts...))
	}))
	defer srv.Close()
	inst := openRedditTestInstance(t, srv.URL)
	browse := func(sub string, page int) int {
		t.Helper()
		p, err := inst.BrowseCatalog(context.Background(), BrowseQuery{Kind: "explore", Page: page, Filters: map[string]string{"category": sub}})
		if err != nil {
			t.Fatal(err)
		}
		return len(p.Cards)
	}
	for _, sub := range []string{"first", "second", "third", "fourth", "fifth"} {
		browse(sub, 1)
	}
	if n := browse("first", 2); n != 15 {
		t.Errorf("page 2 of the first tab has %d posts, want 15", n)
	}
}

// An account that joined one community gets a home of a few posts, the same by
// every sort, with no next page. All of Reddit goes in between and after them.
func TestRedditHomeOfFewCommunitiesGoesOn(t *testing.T) {
	t.Parallel()
	var (
		mu         sync.Mutex
		many       bool
		popularReq int
	)
	posts := func(prefix string, n int, sub func(i int) string) []map[string]any {
		out := make([]map[string]any, n)
		for i := range out {
			out[i] = redditPostThing(map[string]any{"id": prefix + string(rune('a'+i)), "title": "P", "subreddit": sub(i)})
		}
		return out
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		after := r.URL.Query().Get("after")
		sort := strings.TrimSuffix(r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:], ".json")
		popular := func(i int) string { return "pop" + string(rune('a'+i)) }
		switch {
		case strings.HasPrefix(r.URL.Path, "/r/popular/"):
			popularReq++
			_ = json.NewEncoder(w).Encode(redditListing("pnext"+after, posts("pop"+sort+after, 5, popular)...))
		case many:
			_ = json.NewEncoder(w).Encode(redditListing("hnext", posts("many"+after, 5, popular)...))
		case sort == "rising":
			_ = json.NewEncoder(w).Encode(redditListing(""))
		default:
			_ = json.NewEncoder(w).Encode(redditListing("", posts("trade", 5, func(int) string { return "Trading" })...))
		}
	}))
	defer srv.Close()
	inst := openRedditTestInstance(t, srv.URL)
	ctx := context.Background()
	if err := inst.ImportCookie("reddit_session=s1; token_v2=tok"); err != nil {
		t.Fatal(err)
	}
	browse := func(sort string, page int) (ids []string, more bool) {
		t.Helper()
		p, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "home", Page: page, Filters: map[string]string{"category": sort}})
		if err != nil {
			t.Fatalf("%s page %d: %v", sort, page, err)
		}
		for _, c := range p.Cards {
			ids = append(ids, c.ID)
		}
		return ids, p.HasMore
	}

	seen := map[string]bool{}
	for page := 1; page <= 3; page++ {
		ids, more := browse("best", page)
		if len(ids) < 5 || !more {
			t.Fatalf("page %d has %d posts, more=%v; the list ended", page, len(ids), more)
		}
		for _, id := range ids {
			if seen[id] {
				t.Errorf("page %d repeats %s", page, id)
			}
			seen[id] = true
		}
	}
	best, _ := browse("best", 1)
	hot, _ := browse("hot", 1)
	if !slices.Contains(best, "t3_tradea") || !strings.HasPrefix(best[1], "t3_popbest") {
		t.Errorf("推荐 = %v, want the joined community and others in turn", best)
	}
	if slices.Equal(best, hot) || !slices.ContainsFunc(hot, func(id string) bool { return strings.HasPrefix(id, "t3_pophot") }) {
		t.Errorf("热门 = %v, the same as 推荐", hot)
	}
	if ids, more := browse("rising", 1); len(ids) == 0 || !more {
		t.Errorf("上升 = %v, more=%v; want posts", ids, more)
	}
	feed, err := inst.HomeFeed(ctx, "")
	if err != nil || !feed.HasMore {
		t.Fatalf("HomeFeed = %+v, err %v; want more", feed, err)
	}
	if next, err := inst.HomeFeed(ctx, feed.NextCursor); err != nil || len(next.Sections) == 0 {
		t.Errorf("HomeFeed's next page = %+v, err %v", next, err)
	}

	// A home of many communities stays the account's own.
	mu.Lock()
	many = true
	mu.Unlock()
	browse("best", 1)
	mu.Lock()
	popularReq = 0
	mu.Unlock()
	for page := 1; page <= 2; page++ {
		ids, _ := browse("best", page)
		if slices.ContainsFunc(ids, func(id string) bool { return strings.HasPrefix(id, "t3_pop") }) {
			t.Errorf("page %d of a full home = %v, has posts from outside it", page, ids)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if popularReq != 0 {
		t.Errorf("a full home asked for others' posts %d times", popularReq)
	}
}

// reddit.com's home recommends from everywhere, whatever the account joined.
// The JSON API has none of that: it is in the web page's own feed, as HTML.
func TestRedditHomeRecommends(t *testing.T) {
	t.Parallel()
	post := func(id, sub, kind, href, inner string) string {
		return `<shreddit-post class="block" permalink="/r/` + sub + `/comments/` + id + `/x/" content-href="` + href +
			`" comment-count="17" created-timestamp="2026-12-24T06:34:38.128000+0000" domain="example.com" id="t3_` + id +
			`" post-title="Tom &amp; Jerry &#39;` + id + `&#39;" post-type="` + kind + `" score="982" author="alice" subreddit-name="` + sub +
			`" user-logged-in><img src="https://styles.redditmedia.com/t5_1/styles/communityIcon_` + sub + `.png?width=48&amp;s=1">` + inner + `</shreddit-post>`
	}
	next := `/svc/shreddit/feeds/home-feed?after=abc%3D%3D&amp;distance=4&amp;sort=BEST`
	page1 := `<shreddit-ad-post id="t3_ad" post-title="Buy"></shreddit-ad-post>` +
		post("text1", "golang", "text", "https://www.reddit.com/r/golang/comments/text1/x/",
			`<div id="b" property="schema:articleBody" dir="auto"> <p> First &amp; best. </p><ul><li>one</li></ul> </div>`) +
		post("gal1", "pics", "gallery", "https://www.reddit.com/gallery/gal1",
			`<div slot="post-media-container"><ul><li slot="page-1"><img src="https://preview.redd.it/a.jpg?width=640" width="860" height="480"><zoomable-img><img src="https://i.redd.it/a.jpg"></zoomable-img></li><li slot="page-2"><img width="100" height="200" data-lazy-src="https://preview.redd.it/b.jpg?width=640&amp;s=2"></li></ul></div>`) +
		post("vid1", "videos", "video", "https://v.redd.it/v1",
			`<div slot="post-media-container"><div style="aspect-ratio: 1.76"></div><shreddit-player src="https://v.redd.it/v1/HLSPlaylist.m3u8?a=1&amp;v=1" poster="https://external-preview.redd.it/v1.png?s=1" packaged-media-json="{&quot;playbackMp4s&quot;:{&quot;duration&quot;:29,&quot;permutations&quot;:[{&quot;source&quot;:{&quot;dimensions&quot;:{&quot;height&quot;:720,&quot;width&quot;:1280},&quot;url&quot;:&quot;https://packaged-media.redd.it/v1.mp4&quot;}}]}}"></shreddit-player></div>`) +
		post("link1", "news", "link", "https://example.com/story",
			`<div slot="thumbnail"><img src="https://external-preview.redd.it/l.jpg?width=140&amp;height=70"></div>`) +
		post("adult1", "nsfw", "image", "https://i.redd.it/n.jpg", `<i telemetry="{&quot;nsfw&quot;:true}"></i>`) +
		`<faceplate-partial src="` + next + `"></faceplate-partial>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/svc/shreddit/feeds/home-feed" {
			t.Errorf("home read %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Query().Get("after") {
		case "":
			_, _ = io.WriteString(w, page1)
		case "abc==":
			_, _ = io.WriteString(w, post("last1", "golang", "text", "", ""))
		}
	}))
	defer srv.Close()
	inst := openRedditTestInstance(t, srv.URL)
	ctx := context.Background()
	if err := inst.ImportCookie("reddit_session=s1; token_v2=tok"); err != nil {
		t.Fatal(err)
	}
	home := func(page int) BrowsePage {
		t.Helper()
		p, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "home", Page: page, Filters: map[string]string{"category": "best"}})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p1 := home(1)
	if len(p1.Cards) != 4 || !p1.HasMore {
		t.Fatalf("page 1 = %d posts, more=%v; want 4 without the ad and the NSFW one", len(p1.Cards), p1.HasMore)
	}
	text, gallery, video, link := p1.Cards[0], p1.Cards[1], p1.Cards[2], p1.Cards[3]
	if text.Title != "Tom & Jerry 'text1'" || text.Area != "r/golang" || text.Description != "First & best.\n\n• one" ||
		!strings.Contains(text.AvatarURL, "communityIcon_golang.png?width=48&s=1") || text.Social == nil || text.Social.Comments != 17 || text.Social.Likes != 982 {
		t.Errorf("text post = %+v, social %+v", text, text.Social)
	}
	if len(gallery.Media) != 2 || gallery.Media[0].URL != "https://i.redd.it/a.jpg" || gallery.Media[1].URL != "https://preview.redd.it/b.jpg?width=640&s=2" {
		t.Errorf("gallery = %+v", gallery.Media)
	}
	if !video.Playable || video.PosterURL != "https://external-preview.redd.it/v1.png?s=1" {
		t.Errorf("video = %+v", video)
	}
	if s, err := inst.ResolvePlayable(ctx, video.ID, ""); err != nil || s.StreamURL != "https://v.redd.it/v1/HLSPlaylist.m3u8?a=1&v=1" {
		t.Errorf("video plays %q, err %v", s.StreamURL, err)
	}
	if link.LinkCard == nil || link.LinkCard.URL != "https://example.com/story" || link.LinkCard.ImageURL == "" {
		t.Errorf("link = %+v", link.LinkCard)
	}
	if p2 := home(2); len(p2.Cards) != 1 || p2.Cards[0].ID != "t3_last1" || p2.HasMore {
		t.Errorf("page 2 = %+v", p2)
	}
}

// Pictures in a comment or a post's text come as their addresses, and
// Markdown escapes and quotes as they were typed.
func TestRedditTextPicturesAndEscapes(t *testing.T) {
	t.Parallel()
	const (
		pic  = "https://preview.redd.it/dfl6k4.jpeg?width=320&format=pjpg&s=61716a"
		pic2 = "https://preview.redd.it/jzpz.png?width=1080&s=b783"
	)
	image := func(u string) map[string]any {
		return map[string]any{"e": "Image", "status": "valid", "s": map[string]any{"u": u, "x": 320, "y": 207}}
	}
	comment := func(id, body string, meta map[string]any, replies ...map[string]any) map[string]any {
		d := map[string]any{"id": id, "author": "bob", "body": body, "media_metadata": meta}
		if len(replies) > 0 {
			d["replies"] = redditListing("", replies...)
		}
		return map[string]any{"kind": "t1", "data": d}
	}
	posts := map[string]string{
		"esc00":   `Source: [https://x.com/gramnel\_/status/21?2A=l&s=20](https://x.com/gramnel_/status/21?2A=l&s=20) by \*me\*, [Docs](https://go.dev)`,
		"quote00": "> # Why not?\n> \n> Because **no**\n> - one\n\n>!Snape!< did it",
		"pics00":  "Look:\n\n" + pic2 + "\n\nNice",
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSuffix(r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:], ".json")
		if _, ok := posts[id]; !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]any{
			redditListing("", redditPostThing(map[string]any{"id": id, "title": "T", "subreddit": "golang", "is_self": true, "selftext": posts[id],
				"media_metadata": map[string]any{"jzpz": image(pic2)}})),
			redditListing("",
				comment("c1", pic, map[string]any{"dfl6k4": image(pic)},
					comment("r1", "He can fix her.\n\n"+pic2+"\n\n  \n", map[string]any{"jzpz": image(pic2)})),
				comment("c2", "![gif](giphy|EGZf)", map[string]any{"giphy|EGZf": map[string]any{"status": "invalid"}}),
				comment("c3", "[my cat]("+pic+") and [a site](https://example.com/x)", map[string]any{"dfl6k4": image(pic)}),
			),
		})
	}))
	defer srv.Close()
	inst := openRedditTestInstance(t, srv.URL)
	ctx := context.Background()
	if err := inst.ImportCookie("reddit_session=s1; token_v2=tok"); err != nil {
		t.Fatal(err)
	}
	text := func(id string) WorkDetail {
		t.Helper()
		d, err := inst.Detail(ctx, "t3_"+id+"00")
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	if got, want := text("esc").Description, "Source: https://x.com/gramnel_/status/21?2A=l&s=20 by *me*, Docs (https://go.dev)"; got != want {
		t.Errorf("escapes\n got %q\nwant %q", got, want)
	}
	if got, want := text("quote").Description, "> Why not?\n\n> Because no\n> • one\n\nSnape did it"; got != want {
		t.Errorf("quote\n got %q\nwant %q", got, want)
	}
	d := text("pics")
	if d.Description != "Look:\n\nNice" || len(d.Card.Media) != 1 || d.Card.Media[0].URL != pic2 {
		t.Errorf("post with a picture in its text = %q, media %+v", d.Description, d.Card.Media)
	}

	page, err := inst.Comments(ctx, "t3_esc00", "", "", "")
	if err != nil || len(page.Comments) != 3 || len(page.Comments[0].Replies) != 1 {
		t.Fatalf("comments = %+v, err %v", page.Comments, err)
	}
	for _, c := range []struct {
		it     CommentItem
		text   string
		images []string
	}{
		{page.Comments[0], "", []string{pic}},
		{page.Comments[0].Replies[0].CommentItem, "He can fix her.", []string{pic2}},
		{page.Comments[1], "", []string{"https://i.giphy.com/media/EGZf/480w_s.jpg"}},
		{page.Comments[2], "my cat and a site (https://example.com/x)", []string{pic}},
	} {
		if c.it.Text != c.text || !slices.Equal(c.it.Images, c.images) {
			t.Errorf("comment %s = %q with %v, want %q with %v", c.it.ID, c.it.Text, c.it.Images, c.text, c.images)
		}
	}
}
