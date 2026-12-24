package core

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"douyin/internal/plugin"
)

func installTwitterPluginForAuthTest(t *testing.T, c *Core, baseURL string) {
	t.Helper()
	b, ok := plugin.BuiltinBundle("twitter")
	if !ok {
		t.Fatal("plugin.BuiltinBundle(\"twitter\") not found")
	}
	var rawManifest map[string]any
	if err := json.Unmarshal(b.ManifestJSON, &rawManifest); err != nil {
		t.Fatalf("unmarshal twitter manifest: %v", err)
	}
	netMap, _ := rawManifest["network"].(map[string]any)
	if netMap == nil {
		netMap = map[string]any{}
		rawManifest["network"] = netMap
	}
	netMap["baseUrl"] = baseURL
	patchedManifest, err := json.Marshal(rawManifest)
	if err != nil {
		t.Fatalf("marshal patched twitter manifest: %v", err)
	}
	b.ManifestJSON = patchedManifest
	if _, err := c.installBundle(b); err != nil {
		t.Fatalf("installBundle(twitter): %v", err)
	}
}

func callRawBody(t *testing.T, c *Core, method, path, contentType string, body []byte, out any) int {
	t.Helper()
	req, err := http.NewRequest(method, c.Info().APIBaseURL+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+c.Info().Token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("%s %s read body: %v", method, path, err)
		}
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("%s %s decode %q: %v", method, path, string(raw), err)
		}
	}
	return resp.StatusCode
}

func TestTwitterPluginAuthImportEndToEnd(t *testing.T) {
	t.Parallel()
	const wantHandle = "@x_auth_user"
	var lastAuthCookie string
	var lastCSRF string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/viewerQuery") {
			lastAuthCookie = r.Header.Get("Cookie")
			lastCSRF = r.Header.Get("x-csrf-token")
			if !strings.Contains(lastAuthCookie, "auth_token=") || lastCSRF == "" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"viewer_v2": map[string]any{
						"user_results": map[string]any{
							"result": map[string]any{
								"__typename": "User",
								"rest_id":    "770001",
								"core": map[string]any{
									"name":        wantHandle,
									"screen_name": "x_auth_user",
								},
							},
						},
					},
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	c := startCore(t, Config{})
	installTwitterPluginForAuthTest(t, c, srv.URL)

	const modeTwitter = Mode("twitter")

	assertSignedIn := func(t *testing.T, wantAuth, wantCT0 string) {
		t.Helper()
		var statusResp struct {
			Modes map[Mode]AuthState `json:"modes"`
		}
		if st := call(t, c, http.MethodGet, "/api/v1/auth/status", nil, &statusResp); st != http.StatusOK {
			t.Fatalf("GET /api/v1/auth/status = %d", st)
		}
		tw := statusResp.Modes[modeTwitter]
		if !tw.SignedIn || tw.Account != wantHandle || !tw.CanImport {
			t.Fatalf("twitter AuthState = %+v, want signedIn=true account=%q canImport=true", tw, wantHandle)
		}
		if !strings.Contains(lastAuthCookie, "auth_token="+wantAuth) || lastCSRF != wantCT0 {
			t.Fatalf("upstream headers mismatch: cookie=%q csrf=%q, want auth_token=%s ct0=%s", lastAuthCookie, lastCSRF, wantAuth, wantCT0)
		}
	}

	logoutTwitter := func(t *testing.T) {
		t.Helper()
		if st := call(t, c, http.MethodPost, "/api/v1/auth/twitter/logout", nil, nil); st != http.StatusOK {
			t.Fatalf("POST /api/v1/auth/twitter/logout = %d", st)
		}
	}

	t.Run("1. Mobile WebView JSON cookie array", func(t *testing.T) {
		payload := []map[string]any{
			{"name": "auth_token", "value": "wv_auth_111", "domain": ".x.com", "httpOnly": true},
			{"name": "ct0", "value": "wv_ct0_222", "domain": ".x.com"},
		}
		var imported AuthState
		if st := call(t, c, http.MethodPost, "/api/v1/auth/twitter/import", payload, &imported); st != http.StatusOK {
			t.Fatalf("POST /api/v1/auth/twitter/import = %d, state=%+v", st, imported)
		}
		if !imported.SignedIn || imported.Account != wantHandle {
			t.Fatalf("imported AuthState = %+v, want signedIn=true account=%q", imported, wantHandle)
		}
		assertSignedIn(t, "wv_auth_111", "wv_ct0_222")
	})

	t.Run("2. Netscape cookies.txt payload (TV phone scan helper)", func(t *testing.T) {
		logoutTwitter(t)
		netscape := strings.Join([]string{
			"# Netscape HTTP Cookie File",
			"#HttpOnly_.x.com\tTRUE\t/\tTRUE\t4102444800\tauth_token\ttv_net_auth_333",
			".x.com\tTRUE\t/\tTRUE\t4102444800\tct0\ttv_net_ct0_444",
			"#HttpOnly_.x.com\tTRUE\t/\tTRUE\t1577836800\tauth_token\texpired_should_skip",
		}, "\n")
		var imported AuthState
		if st := callRawBody(t, c, http.MethodPost, "/api/v1/auth/twitter/import", "text/plain", []byte(netscape), &imported); st != http.StatusOK {
			t.Fatalf("POST netscape raw = %d, state=%+v", st, imported)
		}
		assertSignedIn(t, "tv_net_auth_333", "tv_net_ct0_444")

		// Also accept Netscape payload wrapped in {"cookie": "..."} from helper form submission.
		logoutTwitter(t)
		if st := call(t, c, http.MethodPost, "/api/v1/auth/twitter/import", map[string]string{"cookie": netscape}, &imported); st != http.StatusOK {
			t.Fatalf("POST netscape wrapped = %d, state=%+v", st, imported)
		}
		assertSignedIn(t, "tv_net_auth_333", "tv_net_ct0_444")

		// Headerless Netscape payload starting directly with #HttpOnly_.
		logoutTwitter(t)
		headerless := "#HttpOnly_.x.com\tTRUE\t/\tTRUE\t4102444800\tauth_token\ttv_hdrless_auth\n" +
			".x.com\tTRUE\t/\tTRUE\t4102444800\tct0\ttv_hdrless_ct0\n"
		if st := callRawBody(t, c, http.MethodPost, "/api/v1/auth/twitter/import", "text/plain", []byte(headerless), &imported); st != http.StatusOK {
			t.Fatalf("POST headerless netscape = %d, state=%+v", st, imported)
		}
		assertSignedIn(t, "tv_hdrless_auth", "tv_hdrless_ct0")
	})

	t.Run("3. Copy as cURL and Copy as fetch payloads", func(t *testing.T) {
		logoutTwitter(t)
		curlPayload := "curl 'https://x.com/i/api/graphql/xyz/HomeTimeline' \\\n" +
			"  -H 'accept: */*' \\\n" +
			"  -H 'cookie: auth_token=curl_auth_555; ct0=curl_ct0_666' \\\n" +
			"  --compressed"
		var imported AuthState
		if st := callRawBody(t, c, http.MethodPost, "/api/v1/auth/twitter/import", "text/plain", []byte(curlPayload), &imported); st != http.StatusOK {
			t.Fatalf("POST cURL = %d, state=%+v", st, imported)
		}
		assertSignedIn(t, "curl_auth_555", "curl_ct0_666")

		logoutTwitter(t)
		curlBFlag := "curl ^\"https://x.com/i/api/graphql/xyz/HomeTimeline^\" ^\r\n" +
			"  -b ^\"auth_token=curl_b_556; ct0=curl_b_667^\"\r\n"
		if st := callRawBody(t, c, http.MethodPost, "/api/v1/auth/twitter/import", "text/plain", []byte(curlBFlag), &imported); st != http.StatusOK {
			t.Fatalf("POST cURL -b cmd = %d, state=%+v", st, imported)
		}
		assertSignedIn(t, "curl_b_556", "curl_b_667")

		logoutTwitter(t)
		fetchPayload := `fetch("https://x.com/i/api/graphql/xyz/HomeTimeline", {
  "headers": {
    "accept": "*/*",
    "cookie": "auth_token=fetch_auth_777; ct0=fetch_ct0_888; k=\"quoted\""
  },
  "method": "GET"
});`
		if st := callRawBody(t, c, http.MethodPost, "/api/v1/auth/twitter/import", "text/plain", []byte(fetchPayload), &imported); st != http.StatusOK {
			t.Fatalf("POST fetch = %d, state=%+v", st, imported)
		}
		assertSignedIn(t, "fetch_auth_777", "fetch_ct0_888")
	})

	t.Run("4. Rejects logged-out guest cookies without auth_token with HTTP 400", func(t *testing.T) {
		logoutTwitter(t)
		guestCookies := []map[string]any{
			{"name": "ct0", "value": "guest_only", "domain": ".x.com"},
		}
		var errEnv struct {
			Error Error `json:"error"`
		}
		if st := call(t, c, http.MethodPost, "/api/v1/auth/twitter/import", guestCookies, &errEnv); st != http.StatusBadRequest {
			t.Fatalf("POST guest cookies = %d, want 400 (err=%+v)", st, errEnv.Error)
		}
		if !strings.Contains(errEnv.Error.Message, "auth_token") {
			t.Fatalf("error message = %q, want mention of auth_token", errEnv.Error.Message)
		}
	})
}

func TestTwitterTimelineLayoutCoreRoutingAndQuotedSynopsis(t *testing.T) {
	t.Parallel()
	videoTweet := map[string]any{
		"__typename": "Tweet",
		"rest_id":    "1890000000000000501",
		"core": map[string]any{
			"user_results": map[string]any{
				"result": map[string]any{
					"__typename": "User",
					"rest_id":    "55001",
					"core":       map[string]any{"name": "NASA", "screen_name": "nasa"},
				},
			},
		},
		"details": map[string]any{"full_text": "Launch video clip", "created_at_ms": 1735689600000},
		"counts":  map[string]any{"favorite_count": 1200, "retweet_count": 300, "reply_count": 40},
		"media_entities2": []any{
			map[string]any{
				"type":            "video",
				"media_url_https": "https://pbs.twimg.com/ext_tw_video_thumb/501/img/thumb.jpg",
				"original_info":   map[string]any{"width": 1920, "height": 1080},
				"video_info": map[string]any{
					"duration_millis": 45000,
					"variants": []any{
						map[string]any{"content_type": "video/mp4", "bitrate": 832000, "url": "https://video.twimg.com/ext_tw_video/501/pu/vid/avc1/1280x720/hi.mp4"},
					},
				},
			},
		},
	}

	quotedTextTweet := map[string]any{
		"__typename": "Tweet",
		"rest_id":    "1890000000000000502",
		"core": map[string]any{
			"user_results": map[string]any{
				"result": map[string]any{
					"__typename": "User",
					"rest_id":    "55002",
					"core":       map[string]any{"name": "Writer", "screen_name": "writer"},
				},
			},
		},
		"details": map[string]any{"full_text": "Outer comment about release", "created_at_ms": 1735689700000},
		"counts":  map[string]any{"favorite_count": 88},
		"quoted_tweet_results": map[string]any{
			"result": map[string]any{
				"__typename": "Tweet",
				"rest_id":    "1890000000000000599",
				"core": map[string]any{
					"user_results": map[string]any{
						"result": map[string]any{
							"__typename": "User",
							"rest_id":    "55003",
							"core":       map[string]any{"name": "Gopher Dev", "screen_name": "gopherdev"},
						},
					},
				},
				"details": map[string]any{"full_text": "Go 1.25 ships fast!", "created_at_ms": 1735689000000},
			},
		},
	}

	timelinePayload := func(field string, tweets []map[string]any) map[string]any {
		entries := make([]any, 0, len(tweets))
		for i, tw := range tweets {
			entries = append(entries, map[string]any{
				"entryId": "tweet-" + string(rune('a'+i)),
				"content": map[string]any{
					"__typename": "TimelineTimelineItem",
					"itemContent": map[string]any{
						"__typename":    "TimelineTweet",
						"tweet_results": map[string]any{"result": tw},
					},
				},
			})
		}
		return map[string]any{
			"data": map[string]any{
				field: map[string]any{
					"timeline": map[string]any{
						"instructions": []any{
							map[string]any{"__typename": "TimelineAddEntries", "entries": entries},
						},
					},
				},
			},
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/1.1/guest/activate.json":
			_ = json.NewEncoder(w).Encode(map[string]any{"guest_token": "gt-core-timeline"})
		case strings.Contains(r.URL.Path, "/GlobalTrendingTimelineLoggedOut"):
			_ = json.NewEncoder(w).Encode(timelinePayload("global_trending_timeline_logged_out", []map[string]any{videoTweet, quotedTextTweet}))
		case strings.Contains(r.URL.Path, "/GlobalTrendingSearchTimelineLoggedOut"):
			_ = json.NewEncoder(w).Encode(timelinePayload("global_trending_search_timeline_logged_out", []map[string]any{quotedTextTweet, videoTweet}))
		case strings.Contains(r.URL.Path, "/TweetDetail"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"tweet_result_by_rest_id": map[string]any{"result": quotedTextTweet},
					"threaded_conversation_with_injections_v2": map[string]any{
						"instructions": []any{
							map[string]any{"__typename": "TimelineAddEntries", "entries": []any{}},
						},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := startCore(t, Config{})
	installTwitterPluginForAuthTest(t, c, srv.URL)

	// 1. home channel routes to catalogFeed (with Filters + Items of Aspect16x9 + likeCount) rather than homeFeed shelves
	var homePg FeedPage
	if st := call(t, c, http.MethodGet, "/api/v1/modes/twitter/feed?channel=home", nil, &homePg); st != http.StatusOK {
		t.Fatalf("GET /api/v1/modes/twitter/feed?channel=home = %d", st)
	}
	if len(homePg.Filters) == 0 || len(homePg.Filters[0].Options) != 2 || homePg.Filters[0].Options[0].Label != "为你推荐" {
		t.Fatalf("home feed filters = %+v, want [为你推荐, 正在关注]", homePg.Filters)
	}
	if len(homePg.Items) != 2 || len(homePg.Shelves) != 0 {
		t.Fatalf("home feed items=%d shelves=%d, want 2 items and 0 shelves", len(homePg.Items), len(homePg.Shelves))
	}
	if homePg.Items[0].Aspect != Aspect16x9 || homePg.Items[1].Aspect != Aspect16x9 {
		t.Fatalf("timeline card aspects = [%q %q], want %q", homePg.Items[0].Aspect, homePg.Items[1].Aspect, Aspect16x9)
	}
	if gotLikes, _ := homePg.Items[0].Extra["likeCount"].(float64); gotLikes != 1200 {
		t.Fatalf("home item[0] likeCount = %v, want 1200", homePg.Items[0].Extra["likeCount"])
	}

	// 2. video channel routes to waterfallVideoFeed (filters gallery out, Aspect9x16 vertical swipe items)
	var videoPg FeedPage
	if st := call(t, c, http.MethodGet, "/api/v1/modes/twitter/feed?channel=video", nil, &videoPg); st != http.StatusOK {
		t.Fatalf("GET /api/v1/modes/twitter/feed?channel=video = %d", st)
	}
	if len(videoPg.Items) != 1 || videoPg.Items[0].ID != "1890000000000000501" || videoPg.Items[0].Aspect != Aspect9x16 || !videoPg.Items[0].IsVertical {
		t.Fatalf("video feed = %+v, want single vertical 9:16 video item", videoPg.Items)
	}

	// 3. an author's page lists every post, and with tab=video their videos alone (#1402)
	for query, want := range map[string]int{
		"channel=author:writer:55002":                    2,
		"channel=author:writer:55002&filter=tab%3Dpost":  2,
		"channel=author:writer:55002&filter=tab%3Dvideo": 1,
	} {
		var pg FeedPage
		if st := call(t, c, http.MethodGet, "/api/v1/modes/twitter/feed?"+query, nil, &pg); st != http.StatusOK {
			t.Fatalf("GET feed?%s = %d", query, st)
		}
		if len(pg.Items) != want || pg.Items[len(pg.Items)-1].ID != "1890000000000000501" {
			t.Fatalf("feed?%s = %+v, want %d items ending with the video", query, pg.Items, want)
		}
		if tabs := strings.Contains(query, "filter="); tabs != (len(pg.Filters) == 1) {
			t.Fatalf("feed?%s filters = %+v, want tabs %v", query, pg.Filters, tabs)
		}
	}

	// 4. Detail appends quoted post text to mobile/TV synopsis and PostBody
	var det Detail
	if st := call(t, c, http.MethodGet, "/api/v1/modes/twitter/detail?id=1890000000000000502", nil, &det); st != http.StatusOK {
		t.Fatalf("GET /api/v1/modes/twitter/detail = %d", st)
	}
	wantQuote := "引用 @gopherdev: Go 1.25 ships fast!"
	if !strings.Contains(det.Description, "Outer comment about release") || !strings.Contains(det.Description, wantQuote) {
		t.Fatalf("Detail.Description = %q, want outer text + %q", det.Description, wantQuote)
	}
	if det.PostBody == nil {
		t.Fatal("expected gallery PostBody on text tweet detail")
	}
	foundQuoteInBody := false
	for _, blk := range det.PostBody.Blocks {
		for _, r := range blk.Runs {
			if strings.Contains(r.Text, wantQuote) {
				foundQuoteInBody = true
			}
		}
	}
	if !foundQuoteInBody {
		t.Fatalf("Detail.PostBody missing quoted line %q: %+v", wantQuote, det.PostBody.Blocks)
	}
}

func TestTwitterDetailIncludesAutoTranslationForMobileAndTV(t *testing.T) {
	t.Parallel()
	translatedTweet := map[string]any{
		"__typename":      "Tweet",
		"rest_id":         "1890000000000000601",
		"is_translatable": true,
		"core": map[string]any{
			"user_results": map[string]any{
				"result": map[string]any{
					"__typename": "User",
					"rest_id":    "55010",
					"core":       map[string]any{"name": "Writer", "screen_name": "writer"},
				},
			},
		},
		"details": map[string]any{"full_text": "Outer comment about release", "created_at_ms": 1735689700000},
		"grok_translated_post_with_availability": map[string]any{
			"is_available": true,
			"data": map[string]any{
				"source_language": "en",
				"translation":     "关于发布的外部评论",
			},
		},
		"quoted_tweet_results": map[string]any{
			"result": map[string]any{
				"__typename":      "Tweet",
				"rest_id":         "1890000000000000699",
				"is_translatable": true,
				"core": map[string]any{
					"user_results": map[string]any{
						"result": map[string]any{
							"__typename": "User",
							"rest_id":    "55011",
							"core":       map[string]any{"name": "Gopher Dev", "screen_name": "gopherdev"},
						},
					},
				},
				"details": map[string]any{"full_text": "Go 1.25 ships fast!", "created_at_ms": 1735689000000},
				"grok_translated_post_with_availability": map[string]any{
					"is_available": true,
					"data": map[string]any{
						"source_language": "en",
						"translation":     "Go 1.25 发布很快！",
					},
				},
			},
		},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/1.1/guest/activate.json":
			_ = json.NewEncoder(w).Encode(map[string]any{"guest_token": "gt-core-trans"})
		case strings.Contains(r.URL.Path, "/TweetDetail"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"tweet_result_by_rest_id": map[string]any{"result": translatedTweet},
					"threaded_conversation_with_injections_v2": map[string]any{
						"instructions": []any{
							map[string]any{"__typename": "TimelineAddEntries", "entries": []any{}},
						},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := startCore(t, Config{})
	installTwitterPluginForAuthTest(t, c, srv.URL)

	var det Detail
	if st := call(t, c, http.MethodGet, "/api/v1/modes/twitter/detail?id=1890000000000000601", nil, &det); st != http.StatusOK {
		t.Fatalf("GET /api/v1/modes/twitter/detail = %d", st)
	}
	wantPrefix := "关于发布的外部评论\n\nOuter comment about release"
	wantQuote := "引用 @gopherdev: Go 1.25 发布很快！"
	if !strings.HasPrefix(det.Description, wantPrefix) || !strings.Contains(det.Description, wantQuote) {
		t.Fatalf("Detail.Description = %q, want prefix %q and quote %q", det.Description, wantPrefix, wantQuote)
	}
	if det.PostBody == nil {
		t.Fatal("expected gallery PostBody on translated text tweet detail")
	}
	foundTrans := false
	foundQuote := false
	for _, blk := range det.PostBody.Blocks {
		for _, r := range blk.Runs {
			if r.Text == "关于发布的外部评论" {
				foundTrans = true
			}
			if r.Text == wantQuote {
				foundQuote = true
			}
		}
	}
	if !foundTrans || !foundQuote {
		t.Fatalf("Detail.PostBody missing translation/quote blocks: foundTrans=%v foundQuote=%v blocks=%+v", foundTrans, foundQuote, det.PostBody.Blocks)
	}
}
