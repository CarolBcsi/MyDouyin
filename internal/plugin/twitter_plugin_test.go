package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func openTwitterTestInstance(t *testing.T, baseURL string) *scriptInstance {
	t.Helper()
	b, ok := BuiltinBundle("twitter")
	if !ok {
		t.Fatal("BuiltinBundle(\"twitter\") returned false")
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
		t.Fatalf("Install twitter bundle: %v", err)
	}
	if m.ID != "twitter" {
		t.Fatalf("installed manifest ID = %q, want twitter", m.ID)
	}
	inst, err := reg.Open("twitter")
	if err != nil {
		t.Fatalf("registry.Open(\"twitter\"): %v", err)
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

func TestTwitterBundleMarketAndMatchOpen(t *testing.T) {
	t.Parallel()
	b, ok := BuiltinBundle("twitter")
	if !ok {
		t.Fatal("BuiltinBundle(\"twitter\") not found")
	}
	if len(b.Files["plugin.ts"]) == 0 || len(b.Files["api.ts"]) == 0 || len(b.Files["icon.png"]) == 0 {
		t.Fatalf("twitter bundle missing expected files: keys=%v", b.Files)
	}

	seeds := SeedMarketItems()
	idx := slices.IndexFunc(seeds, func(it MarketItem) bool { return it.ID == "twitter" })
	if idx < 0 {
		t.Fatal("SeedMarketItems() missing official twitter entry")
	}
	tw := seeds[idx]
	if !tw.Official || tw.Group != GroupVideoCommunity || tw.AccentColor != "#1D9BF0" || len(tw.IconPNG) == 0 {
		t.Fatalf("unexpected twitter market seed: official=%v group=%q accent=%q iconBytes=%d", tw.Official, tw.Group, tw.AccentColor, len(tw.IconPNG))
	}

	inst := openTwitterTestInstance(t, "https://x.com")
	m := inst.Manifest()
	if m.Layout != LayoutTimeline || !m.HomePreload || m.Network.ProxyPolicy != "proxy" {
		t.Fatalf("manifest flags mismatch: layout=%q homePreload=%v proxyPolicy=%q", m.Layout, m.HomePreload, m.Network.ProxyPolicy)
	}
	if !m.HasCapability(CapCookieAuth) || m.HasCapability(CapWebLogin) {
		t.Fatalf("unexpected auth capabilities: %v", m.Capabilities)
	}
	chs, err := inst.Channels(context.Background())
	if err != nil {
		t.Fatalf("Channels (signed out): %v", err)
	}
	if len(chs) != 3 || chs[0].ID != "home" || chs[1].ID != "explore" || chs[2].ID != "video" {
		t.Fatalf("signed-out channels = %+v, want [home explore video]", chs)
	}

	openCases := []struct {
		input      string
		wantOK     bool
		wantID     string
		wantSearch string
	}{
		{"https://x.com/OpenAI/status/1890000000000000001", true, "1890000000000000001", ""},
		{"https://twitter.com/nasa/status/1890000000000000002?s=20", true, "1890000000000000002", ""},
		{"https://mobile.twitter.com/i/status/1890000000000000003", true, "1890000000000000003", ""},
		{"https://fxtwitter.com/elonmusk/status/1890000000000000004", true, "1890000000000000004", ""},
		{"https://vxtwitter.com/user/status/1890000000000000005", true, "1890000000000000005", ""},
		{"https://fixupx.com/user/status/1890000000000000006", true, "1890000000000000006", ""},
		{"https://x.com/search?q=golang+compiler&src=typed_query", true, "", "golang compiler"},
		{"1890000000000000007", true, "1890000000000000007", ""},
		// Non-hijacking checks: normal words & short numbers must not match
		{"hello world", false, "", ""},
		{"123456", false, "", ""},
		{"https://example.com/status/1890000000000000001", false, "", ""},
	}
	for _, tc := range openCases {
		gotID, _, gotSearch, gotOK := m.MatchOpen(tc.input)
		if gotOK != tc.wantOK || gotID != tc.wantID || gotSearch != tc.wantSearch {
			t.Errorf("MatchOpen(%q) = (id=%q, search=%q, ok=%v), want (id=%q, search=%q, ok=%v)",
				tc.input, gotID, gotSearch, gotOK, tc.wantID, tc.wantSearch, tc.wantOK)
		}
	}
}

// Fixtures in x-web Relay GraphQL shape
func xWebUser(restID, screenName, name string, following bool) map[string]any {
	return map[string]any{
		"__typename": "User",
		"rest_id":    restID,
		"core": map[string]any{
			"name":        name,
			"screen_name": screenName,
		},
		"avatar": map[string]any{
			"image_url": "https://pbs.twimg.com/profile_images/" + restID + "/pic_normal.jpg",
		},
		"banner": map[string]any{
			"image_url": "https://pbs.twimg.com/profile_banners/" + restID + "/1700000000",
		},
		"profile_bio": map[string]any{
			"description": "Building &amp; testing X",
		},
		"location": map[string]any{
			"location": "San Francisco, CA",
		},
		"relationship_counts": map[string]any{
			"followers": 12500,
			"following": 340,
		},
		"relationship_perspectives": map[string]any{
			"following": following,
		},
		"tweet_counts": map[string]any{
			"tweets": 980,
		},
	}
}

func xWebVideoTweet() map[string]any {
	return map[string]any{
		"__typename": "Tweet",
		"rest_id":    "1890000000000000101",
		"core": map[string]any{
			"user_results": map[string]any{
				"result": xWebUser("42001", "nasa", "NASA", false),
			},
		},
		"details": map[string]any{
			"full_text":     "Rocket launch &amp; liftoff! Check https://t.co/doc1 https://t.co/vidself",
			"created_at_ms": 1735689600000,
		},
		"entities": map[string]any{
			"urls": []any{
				map[string]any{"url": "https://t.co/doc1", "expanded_url": "https://nasa.gov/launch"},
			},
			"hashtags":      []any{map[string]any{"text": "Space"}},
			"user_mentions": []any{map[string]any{"screen_name": "SpaceX", "id_str": "42002"}},
		},
		"counts": map[string]any{
			"favorite_count": 5200,
			"retweet_count":  800,
			"reply_count":    140,
			"bookmark_count": 310,
		},
		"views": map[string]any{
			"count": "39318000",
		},
		"perspective": map[string]any{
			"favorited":  false,
			"bookmarked": false,
			"retweeted":  true,
		},
		"media_entities2": []any{
			map[string]any{
				"type":            "video",
				"url":             "https://t.co/vidself",
				"media_url_https": "https://pbs.twimg.com/ext_tw_video_thumb/101/img/thumb.jpg",
				"original_info":   map[string]any{"width": 1920, "height": 1080},
				"video_info": map[string]any{
					"duration_millis": 84000,
					"variants": []any{
						map[string]any{"content_type": "video/mp4", "bitrate": 832000, "url": "https://video.twimg.com/ext_tw_video/101/pu/vid/avc1/640x360/low.mp4"},
						map[string]any{"content_type": "video/mp4", "bitrate": 2176000, "url": "https://video.twimg.com/ext_tw_video/101/pu/vid/avc1/1920x1080/hi.mp4"},
						map[string]any{"content_type": "application/x-mpegURL", "url": "https://video.twimg.com/ext_tw_video/101/pl/master.m3u8"},
					},
				},
			},
		},
	}
}

func xWebPhotoTweet() map[string]any {
	return map[string]any{
		"__typename": "TweetWithVisibilityResults",
		"tweet": map[string]any{
			"__typename": "Tweet",
			"rest_id":    "1890000000000000102",
			"core": map[string]any{
				"user_results": map[string]any{
					"result": xWebUser("42003", "photog", "Alice Photo", true),
				},
			},
			"details": map[string]any{
				"full_text":     "Sunset gallery #Nature https://t.co/piclink",
				"created_at_ms": 1735689700000,
			},
			"entities": map[string]any{
				"hashtags": []any{map[string]any{"text": "Nature"}},
			},
			"counts": map[string]any{
				"favorite_count": 320,
				"bookmark_count": 45,
			},
			"media_entities2": []any{
				map[string]any{
					"type":            "photo",
					"url":             "https://t.co/piclink",
					"media_url_https": "https://pbs.twimg.com/media/PicOne.jpg",
					"original_info":   map[string]any{"width": 1200, "height": 1600},
				},
				map[string]any{
					"type":            "photo",
					"url":             "https://t.co/piclink",
					"media_url_https": "https://pbs.twimg.com/media/PicTwo.png",
					"original_info":   map[string]any{"width": 1600, "height": 1200},
				},
			},
		},
	}
}

func xWebLongQuotedTextTweet() map[string]any {
	return map[string]any{
		"__typename": "Tweet",
		"rest_id":    "1890000000000000103",
		"core": map[string]any{
			"user_results": map[string]any{
				"result": xWebUser("42004", "writer", "Long Writer", false),
			},
		},
		"details": map[string]any{
			"full_text":     "Truncated preview...",
			"created_at_ms": 1735689800000,
		},
		"note_tweet": map[string]any{
			"note_tweet_results": map[string]any{
				"result": map[string]any{
					"text": "Full long note with &lt;code&gt; &amp; &quot;quotes&quot; &#39;ok&#39; mentioning @gopherdev",
				},
			},
		},
		"quoted_tweet_results": map[string]any{
			"result": map[string]any{
				"__typename": "Tweet",
				"rest_id":    "1890000000000000199",
				"core": map[string]any{
					"user_results": map[string]any{
						"result": xWebUser("42005", "gopherdev", "Gopher Dev", false),
					},
				},
				"details": map[string]any{
					"full_text":     "Go 1.25 ships fast!",
					"created_at_ms": 1735689000000,
				},
			},
		},
		"counts": map[string]any{
			"favorite_count": 99,
			"reply_count":    12,
		},
	}
}

func xWebTimelineResponse(rootKey, subKey string, tweets []map[string]any, bottomCursor string) map[string]any {
	entries := make([]any, 0, len(tweets)+1)
	for i, tw := range tweets {
		entries = append(entries, map[string]any{
			"entryId": "tweet-" + string(rune('a'+i)),
			"content": map[string]any{
				"__typename": "TimelineTimelineItem",
				"itemContent": map[string]any{
					"__typename": "TimelineTweet",
					"tweet_results": map[string]any{
						"result": tw,
					},
				},
			},
		})
	}
	if bottomCursor != "" {
		entries = append(entries, map[string]any{
			"entryId": "cursor-bottom",
			"content": map[string]any{
				"__typename": "TimelineTimelineCursor",
				"cursorType": "Bottom",
				"value":      bottomCursor,
			},
		})
	}
	timeline := map[string]any{
		"instructions": []any{
			map[string]any{
				"__typename": "TimelineAddEntries",
				"entries":    entries,
			},
		},
	}
	if subKey == "home_timeline_urt" {
		return map[string]any{
			"data": map[string]any{
				rootKey: map[string]any{
					"home_timeline_urt": timeline,
				},
			},
		}
	}
	if subKey == "search_timeline" {
		return map[string]any{
			"data": map[string]any{
				rootKey: map[string]any{
					"search_timeline": map[string]any{"timeline": timeline},
				},
			},
		}
	}
	return map[string]any{
		"data": map[string]any{
			rootKey: map[string]any{
				"timeline": timeline,
			},
		},
	}
}

func TestTwitterGuestFlowRefreshAndMediaNormalization(t *testing.T) {
	t.Parallel()
	var guestActivations atomic.Int32
	var trendingHits atomic.Int32
	var lastTopicTag string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/1.1/guest/activate.json":
			n := guestActivations.Add(1)
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
				http.Error(w, "missing bearer", http.StatusUnauthorized)
				return
			}
			tok := "gt-first"
			if n >= 2 {
				tok = "gt-refreshed"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"guest_token": tok})

		case strings.Contains(r.URL.Path, "/GlobalTrendingTimelineLoggedOut"):
			hit := trendingHits.Add(1)
			// Simulate expired guest token on first hit -> plugin must refresh and retry!
			if hit == 1 && r.Header.Get("x-guest-token") == "gt-first" {
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"errors": []any{map[string]any{"code": 239, "message": "Bad guest token"}},
				})
				return
			}
			if r.Header.Get("x-guest-token") != "gt-refreshed" {
				http.Error(w, "expected refreshed guest token", http.StatusForbidden)
				return
			}
			_ = json.NewEncoder(w).Encode(xWebTimelineResponse(
				"global_trending_timeline_logged_out", "timeline",
				[]map[string]any{xWebVideoTweet(), xWebPhotoTweet(), xWebLongQuotedTextTweet()},
				"guest-cur-2",
			))

		case strings.Contains(r.URL.Path, "/GlobalTrendingSearchTimelineLoggedOut"):
			var vars map[string]any
			_ = json.Unmarshal([]byte(r.URL.Query().Get("variables")), &vars)
			if tag, ok := vars["tag"].(string); ok {
				lastTopicTag = tag
			}
			_ = json.NewEncoder(w).Encode(xWebTimelineResponse(
				"global_trending_search_timeline_logged_out", "timeline",
				[]map[string]any{xWebPhotoTweet()},
				"topic-cur-2",
			))

		case strings.Contains(r.URL.Path, "/TweetDetail"):
			var vars map[string]any
			_ = json.Unmarshal([]byte(r.URL.Query().Get("variables")), &vars)
			fid, _ := vars["focalTweetId"].(string)
			var focal map[string]any
			switch fid {
			case "1890000000000000101":
				focal = xWebVideoTweet()
			case "1890000000000000102":
				focal = xWebPhotoTweet()
			default:
				focal = xWebLongQuotedTextTweet()
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"tweet_result_by_rest_id": map[string]any{"result": focal},
					"threaded_conversation_with_injections_v2": map[string]any{
						"instructions": []any{
							map[string]any{"__typename": "TimelineAddEntries", "entries": []any{}},
						},
					},
				},
			})

		case strings.Contains(r.URL.Path, "/UserByScreenName"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"user_result_by_screen_name": map[string]any{
						"result": xWebUser("42001", "nasa", "NASA", false),
					},
				},
			})

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	inst := openTwitterTestInstance(t, srv.URL)
	ctx := context.Background()

	// AuthStatus in guest mode
	auth, err := inst.AuthStatus(ctx)
	if err != nil {
		t.Fatalf("AuthStatus guest: %v", err)
	}
	if auth.SignedIn || !auth.IsGuest {
		t.Fatalf("guest AuthStatus = %+v, want signed_in=false is_guest=true", auth)
	}

	// HomeFeed triggers guest activate -> 403 -> refresh -> success
	feed, err := inst.HomeFeed(ctx, "")
	if err != nil {
		t.Fatalf("HomeFeed guest: %v", err)
	}
	if guestActivations.Load() != 2 {
		t.Fatalf("guestActivations = %d, want 2 (initial + 403 refresh)", guestActivations.Load())
	}
	if len(feed.Sections) != 1 || len(feed.Sections[0].Cards) != 3 {
		t.Fatalf("unexpected guest HomeFeed: sections=%d cursor=%q", len(feed.Sections), feed.NextCursor)
	}
	cards := feed.Sections[0].Cards

	// 1. Video tweet card & playback (multi-bitrate MP4 + HLS) + timeline Social metadata
	if !cards[0].Playable || cards[0].ContentKind != "" || cards[0].Remarks != "01:24" {
		t.Fatalf("video card mismatch: playable=%v kind=%q remarks=%q", cards[0].Playable, cards[0].ContentKind, cards[0].Remarks)
	}
	if cards[0].AuthorHandle != "@nasa" || cards[0].TimeText == "" {
		t.Fatalf("video card timeline metadata mismatch: handle=%q time=%q", cards[0].AuthorHandle, cards[0].TimeText)
	}
	if cards[0].Social == nil || cards[0].Social.Views != 39318000 || cards[0].Social.Shares != 800 || cards[0].Social.Comments != 140 || cards[0].Social.AuthorHandle != "@nasa" || !cards[0].Social.Reposted {
		t.Fatalf("video card social mismatch: %+v", cards[0].Social)
	}
	if !strings.Contains(cards[0].Description, "Rocket launch & liftoff!") || !strings.Contains(cards[0].Description, "https://nasa.gov/launch") || strings.Contains(cards[0].Description, "t.co") {
		t.Fatalf("video text normalization mismatch: %q", cards[0].Description)
	}
	eps, err := inst.Episodes(ctx, cards[0].ID, 0, 20)
	if err != nil || len(eps.Episodes) != 1 || eps.Episodes[0].Title != "正片" {
		t.Fatalf("Episodes(video) = %+v, err=%v", eps, err)
	}
	resDefault, err := inst.ResolvePlayable(ctx, eps.Episodes[0].Token, "")
	if err != nil {
		t.Fatalf("ResolvePlayable default: %v", err)
	}
	if resDefault.URLKind != "mp4" || !strings.Contains(resDefault.StreamURL, "1920x1080/hi.mp4") || len(resDefault.Lines) != 3 {
		t.Fatalf("ResolvePlayable default mismatch: kind=%q url=%q lines=%d", resDefault.URLKind, resDefault.StreamURL, len(resDefault.Lines))
	}
	resHLS, err := inst.ResolvePlayable(ctx, eps.Episodes[0].Token, "hls")
	if err != nil || resHLS.URLKind != "hls" || !strings.HasSuffix(resHLS.StreamURL, "master.m3u8") {
		t.Fatalf("ResolvePlayable hls mismatch: %+v err=%v", resHLS, err)
	}

	// 2. Multi-photo gallery card & Detail (?name=orig + 0 episodes + 2-photo card.Media)
	if cards[1].Playable || cards[1].ContentKind != ContentKindGallery || cards[1].Remarks != "2 图" {
		t.Fatalf("photo card mismatch: %+v", cards[1])
	}
	if len(cards[1].Media) != 2 || !strings.Contains(cards[1].Media[0].URL, "PicOne.jpg") || !strings.Contains(cards[1].Media[1].URL, "PicTwo.png") {
		t.Fatalf("photo card Media mismatch: %+v", cards[1].Media)
	}
	photoDet, err := inst.Detail(ctx, cards[1].ID)
	if err != nil {
		t.Fatalf("Detail(photo): %v", err)
	}
	if len(photoDet.Images) != 2 || !strings.HasSuffix(photoDet.Images[0].URL, "PicOne.jpg?name=orig") || !strings.HasSuffix(photoDet.Images[1].URL, "PicTwo.png?name=orig") {
		t.Fatalf("photo detail images mismatch: %+v", photoDet.Images)
	}
	photoEps, err := inst.AllEpisodes(ctx, cards[1].ID)
	if err != nil || len(photoEps) != 0 {
		t.Fatalf("AllEpisodes(photo) = %+v err=%v, want 0 episodes", photoEps, err)
	}

	// 3. Pure-text long note_tweet + structured QuotedPost + HTML entity unescaping + 0 images
	if cards[2].Playable || cards[2].ContentKind != ContentKindGallery || cards[2].PosterURL != "" || cards[2].PosterAspect != 1.0 {
		t.Fatalf("text card mismatch: %+v", cards[2])
	}
	if cards[2].Quoted == nil || cards[2].Quoted.ID != "1890000000000000199" || cards[2].Quoted.AuthorHandle != "@gopherdev" || cards[2].Quoted.AuthorName != "Gopher Dev" || cards[2].Quoted.Text != "Go 1.25 ships fast!" {
		t.Fatalf("card.Quoted mismatch: %+v", cards[2].Quoted)
	}
	textDet, err := inst.Detail(ctx, cards[2].ID)
	if err != nil {
		t.Fatalf("Detail(text): %v", err)
	}
	if len(textDet.Images) != 0 {
		t.Fatalf("text detail expected 0 images, got %d", len(textDet.Images))
	}
	wantSubstr := `Full long note with <code> & "quotes" 'ok' mentioning @gopherdev`
	if !strings.Contains(textDet.Description, wantSubstr) || strings.Contains(textDet.Description, "引用 @gopherdev:") {
		t.Fatalf("text detail description should keep outer text pure (structured Quoted separate): %q", textDet.Description)
	}
	if textDet.Card.Quoted == nil || textDet.Card.Quoted.ID != "1890000000000000199" || textDet.Card.Quoted.Text != "Go 1.25 ships fast!" {
		t.Fatalf("detail.Card.Quoted mismatch: %+v", textDet.Card.Quoted)
	}
	if textDet.Social == nil || textDet.Social.AuthorName != "Long Writer" || textDet.Social.AuthorHandle != "@writer" || len(textDet.Social.AtUsers) == 0 || textDet.Social.AtUsers[0].Name != "gopherdev" {
		t.Fatalf("text detail social/@mentions mismatch: %+v", textDet.Social)
	}

	// 4. Guest topic channel & search
	topicPg, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "explore", Filters: map[string]string{"category": "AI"}, Page: 1})
	if err != nil || len(topicPg.Cards) != 1 || lastTopicTag != "AI" {
		t.Fatalf("guest topic AI mismatch: cards=%d tag=%q err=%v", len(topicPg.Cards), lastTopicTag, err)
	}
	if _, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "explore", Filters: map[string]string{"category": "following"}, Page: 1}); err == nil {
		t.Fatal("expected error for guest following channel")
	}
	if _, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "bookmarks", Page: 1}); err == nil {
		t.Fatal("expected error for guest bookmarks channel")
	}

	// 5. Guest UserProfile (Banner + Posts, no Liked overload)
	prof, err := inst.UserProfile(ctx, "nasa")
	if err != nil {
		t.Fatalf("UserProfile(nasa): %v", err)
	}
	if prof.ID != "nasa" || prof.RedID != "@nasa" || !strings.Contains(prof.Avatar, "_400x400.jpg") || !strings.Contains(prof.Banner, "profile_banners/42001") || prof.Fans != 12500 || prof.Posts != 980 || prof.Liked != 0 {
		t.Fatalf("unexpected UserProfile: %+v", prof)
	}
}

func TestTwitterAuthenticatedFlowCommentsAndInteract(t *testing.T) {
	t.Parallel()
	var (
		sawHome        bool
		sawFollowing   bool
		sawBookmarks   bool
		sawSearchQuery string
		sawUserTweets  string
		sawFav         bool
		sawUnfav       bool
		sawRetweetID   string
		sawUnretweetID string
		sawBmAdd       bool
		sawBmDel       bool
		sawCreateReply string
		sawCreatePost  string
		followCalls    []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// All authenticated calls must carry x-csrf-token and OAuth2Session
		if strings.HasPrefix(r.URL.Path, "/graphql/") || strings.HasPrefix(r.URL.Path, "/1.1/friendships/") || strings.HasPrefix(r.URL.Path, "/1.1/account/") {
			if r.Header.Get("x-csrf-token") != "csrf_tok_999" || r.Header.Get("x-twitter-auth-type") != "OAuth2Session" {
				http.Error(w, "missing auth headers", http.StatusUnauthorized)
				return
			}
			if !strings.Contains(r.Header.Get("Cookie"), "auth_token=auth_tok_123") {
				http.Error(w, "missing auth_token cookie", http.StatusUnauthorized)
				return
			}
		}

		switch {
		case strings.Contains(r.URL.Path, "/viewerQuery"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"viewer_v2": map[string]any{
						"user_results": map[string]any{
							"result": xWebUser("90001", "tester", "Test Viewer", false),
						},
					},
				},
			})

		case strings.Contains(r.URL.Path, "/HomeTimeline"):
			sawHome = true
			_ = json.NewEncoder(w).Encode(xWebTimelineResponse(
				"home_timeline", "home_timeline_urt",
				[]map[string]any{xWebVideoTweet()},
				"home-cur-2",
			))

		case strings.Contains(r.URL.Path, "/HomeLatestTimelineQuery"):
			sawFollowing = true
			_ = json.NewEncoder(w).Encode(xWebTimelineResponse(
				"home_latest_timeline", "home_timeline_urt",
				[]map[string]any{xWebPhotoTweet()},
				"",
			))

		case strings.Contains(r.URL.Path, "/BookmarkTimeline"):
			sawBookmarks = true
			_ = json.NewEncoder(w).Encode(xWebTimelineResponse(
				"bookmark_timeline_v2", "timeline",
				[]map[string]any{xWebLongQuotedTextTweet()},
				"",
			))

		case strings.Contains(r.URL.Path, "/SearchByRawQuery"):
			var vars map[string]any
			_ = json.Unmarshal([]byte(r.URL.Query().Get("variables")), &vars)
			sawSearchQuery, _ = vars["rawQuery"].(string)
			_ = json.NewEncoder(w).Encode(xWebTimelineResponse(
				"search_by_raw_query", "search_timeline",
				[]map[string]any{xWebVideoTweet(), xWebPhotoTweet()},
				"search-cur-2",
			))

		case strings.Contains(r.URL.Path, "/UserTweets"):
			var vars map[string]any
			_ = json.Unmarshal([]byte(r.URL.Query().Get("variables")), &vars)
			sawUserTweets, _ = vars["screenName"].(string)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"user_result_by_screen_name": map[string]any{
						"result": map[string]any{
							"profile_with_replies_timeline_v2": map[string]any{
								"timeline": map[string]any{
									"instructions": []any{
										map[string]any{
											"__typename": "TimelineAddEntries",
											"entries": []any{
												map[string]any{
													"entryId": "tweet-u1",
													"content": map[string]any{
														"__typename": "TimelineTimelineItem",
														"itemContent": map[string]any{
															"__typename": "TimelineTweet",
															"tweet_results": map[string]any{
																"result": xWebVideoTweet(),
															},
														},
													},
												},
												map[string]any{
													"entryId": "tweet-u2",
													"content": map[string]any{
														"__typename": "TimelineTimelineItem",
														"itemContent": map[string]any{
															"__typename": "TimelineTweet",
															"tweet_results": map[string]any{
																"result": xWebLongQuotedTextTweet(),
															},
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			})

		case strings.Contains(r.URL.Path, "/UserByRestId"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"user": map[string]any{
						"result": xWebUser("42001", "nasa", "NASA", true),
					},
				},
			})

		case strings.Contains(r.URL.Path, "/TweetDetail"):
			var vars map[string]any
			_ = json.Unmarshal([]byte(r.URL.Query().Get("variables")), &vars)
			fid, _ := vars["focalTweetId"].(string)
			if fid == "1890000000000000201" {
				// Sub-reply expansion for root comment
				_ = json.NewEncoder(w).Encode(map[string]any{
					"data": map[string]any{
						"threaded_conversation_with_injections_v2": map[string]any{
							"instructions": []any{
								map[string]any{
									"__typename": "TimelineAddEntries",
									"entries": []any{
										map[string]any{
											"entryId": "tweet-sub2",
											"content": map[string]any{
												"__typename": "TimelineTimelineItem",
												"itemContent": map[string]any{
													"__typename": "TimelineTweet",
													"tweet_results": map[string]any{
														"result": map[string]any{
															"__typename": "Tweet",
															"rest_id":    "1890000000000000203",
															"core":       map[string]any{"user_results": map[string]any{"result": xWebUser("42009", "subuser", "Sub User", false)}},
															"details":    map[string]any{"full_text": "Expanded sub-reply", "in_reply_to_screen_name": "replier1", "created_at_ms": 1735690200000},
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"tweet_result_by_rest_id": map[string]any{"result": xWebVideoTweet()},
					"threaded_conversation_with_injections_v2": map[string]any{
						"instructions": []any{
							map[string]any{
								"__typename": "TimelineAddEntries",
								"entries": []any{
									map[string]any{
										"entryId": "conversationthread-1",
										"content": map[string]any{
											"__typename": "TimelineTimelineModule",
											"items": []any{
												map[string]any{
													"entryId": "t-root",
													"item": map[string]any{
														"itemContent": map[string]any{
															"__typename": "TimelineTweet",
															"tweet_results": map[string]any{
																"result": map[string]any{
																	"__typename": "Tweet",
																	"rest_id":    "1890000000000000201",
																	"core":       map[string]any{"user_results": map[string]any{"result": xWebUser("42008", "replier1", "Replier One", false)}},
																	"details":    map[string]any{"full_text": "Awesome launch!", "created_at_ms": 1735690000000},
																	"counts":     map[string]any{"favorite_count": 7, "reply_count": 2},
																},
															},
														},
													},
												},
												map[string]any{
													"entryId": "t-sub1",
													"item": map[string]any{
														"itemContent": map[string]any{
															"__typename": "TimelineTweet",
															"tweet_results": map[string]any{
																"result": map[string]any{
																	"__typename": "Tweet",
																	"rest_id":    "1890000000000000202",
																	"core":       map[string]any{"user_results": map[string]any{"result": xWebUser("42001", "nasa", "NASA", false)}},
																	"details":    map[string]any{"full_text": "Thanks!", "in_reply_to_screen_name": "replier1", "created_at_ms": 1735690100000},
																},
															},
														},
													},
												},
												map[string]any{
													"entryId": "t-more",
													"item": map[string]any{
														"itemContent": map[string]any{
															"__typename": "TimelineTimelineCursor",
															"cursorType": "ShowMore",
															"value":      "sub-cur-1",
														},
													},
												},
											},
										},
									},
									map[string]any{
										"entryId": "cursor-bottom",
										"content": map[string]any{
											"__typename": "TimelineTimelineCursor",
											"cursorType": "Bottom",
											"value":      "cm-cur-2",
										},
									},
								},
							},
						},
					},
				},
			})

		case strings.Contains(r.URL.Path, "/FavoriteTweet"):
			sawFav = true
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"favorite_tweet": "Done"}})
		case strings.Contains(r.URL.Path, "/likeButtonControlUnfavoriteMutation"):
			sawUnfav = true
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"unfavorite_tweet": "Done"}})
		case strings.Contains(r.URL.Path, "/CreateRetweet"):
			rawBody, _ := io.ReadAll(r.Body)
			var body struct {
				Variables struct {
					TweetID string `json:"tweet_id"`
				} `json:"variables"`
			}
			_ = json.Unmarshal(rawBody, &body)
			sawRetweetID = body.Variables.TweetID
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"create_retweet": map[string]any{"retweet_results": map[string]any{}}}})
		case strings.Contains(r.URL.Path, "/DeleteRetweet") || strings.Contains(r.URL.Path, "/retweetButtonUnretweetMutation"):
			rawBody, _ := io.ReadAll(r.Body)
			var body struct {
				Variables struct {
					SourceTweetID string `json:"source_tweet_id"`
					TweetID       string `json:"tweetId"`
				} `json:"variables"`
			}
			_ = json.Unmarshal(rawBody, &body)
			sawUnretweetID = body.Variables.SourceTweetID
			if sawUnretweetID == "" {
				sawUnretweetID = body.Variables.TweetID
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"unretweet": map[string]any{}}})
		case strings.Contains(r.URL.Path, "/BookmarkAdd"):
			sawBmAdd = true
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"tweet_bookmark_put": "Done"}})
		case strings.Contains(r.URL.Path, "/BookmarkDelete"):
			sawBmDel = true
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"tweet_bookmark_delete": "Done"}})

		case strings.Contains(r.URL.Path, "/CreateTweet"):
			rawBody, _ := io.ReadAll(r.Body)
			var body struct {
				Variables struct {
					TweetText string `json:"tweet_text"`
					Reply     *struct {
						InReplyTo string `json:"in_reply_to_tweet_id"`
					} `json:"reply"`
				} `json:"variables"`
			}
			_ = json.Unmarshal(rawBody, &body)
			if body.Variables.Reply != nil && body.Variables.Reply.InReplyTo != "" {
				sawCreateReply = body.Variables.Reply.InReplyTo + ":" + body.Variables.TweetText
			} else {
				sawCreatePost = body.Variables.TweetText
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"create_tweet": map[string]any{
						"tweet_results": map[string]any{
							"result": map[string]any{
								"__typename": "Tweet",
								"rest_id":    "1890000000000000999",
								"core":       map[string]any{"user_results": map[string]any{"result": xWebUser("90001", "tester", "Test Viewer", false)}},
								"details":    map[string]any{"full_text": body.Variables.TweetText, "created_at_ms": 1735690300000},
							},
						},
					},
				},
			})

		case r.URL.Path == "/1.1/friendships/create.json" || r.URL.Path == "/1.1/friendships/destroy.json":
			rawBody, _ := io.ReadAll(r.Body)
			vals, _ := url.ParseQuery(string(rawBody))
			op := "create"
			if strings.HasSuffix(r.URL.Path, "destroy.json") {
				op = "destroy"
			}
			followCalls = append(followCalls, op+":"+vals.Get("user_id"))
			_ = json.NewEncoder(w).Encode(map[string]any{"id_str": vals.Get("user_id")})

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	inst := openTwitterTestInstance(t, srv.URL)
	ctx := context.Background()

	// Reject incomplete cookie (missing ct0)
	if err := inst.ImportCookie("auth_token=only_auth"); err == nil || !strings.Contains(err.Error(), "ct0") {
		t.Fatalf("expected missing ct0 error, got %v", err)
	}

	// Accept Cookie-Editor JSON array format
	jsonCookies := `[{"name":"auth_token","value":"auth_tok_123"},{"name":"ct0","value":"csrf_tok_999"}]`
	if err := inst.ImportCookie(jsonCookies); err != nil {
		t.Fatalf("ImportCookie JSON array: %v", err)
	}

	// Also verify Cookie: header string format works cleanly
	if err := inst.ImportCookie("Cookie: auth_token=auth_tok_123; ct0=csrf_tok_999; lang=en"); err != nil {
		t.Fatalf("ImportCookie header string: %v", err)
	}

	auth, err := inst.AuthStatus(ctx)
	if err != nil || !auth.SignedIn || auth.UserID != "tester" || auth.Nickname != "Test Viewer" || !strings.Contains(auth.Avatar, "_400x400.jpg") {
		t.Fatalf("AuthStatus signed-in = %+v, err=%v", auth, err)
	}
	chs, err := inst.Channels(ctx)
	if err != nil {
		t.Fatalf("Channels (signed in): %v", err)
	}
	if len(chs) != 5 || chs[0].ID != "home" || chs[1].ID != "explore" || chs[2].ID != "video" || chs[3].ID != "bookmarks" || chs[4].ID != "me" {
		t.Fatalf("signed-in channels = %+v, want [home explore video bookmarks me]", chs)
	}

	// HomeTimeline, Following, Bookmarks (both top-level kind and category filter)
	if _, err := inst.HomeFeed(ctx, ""); err != nil || !sawHome {
		t.Fatalf("HomeFeed signed-in failed: sawHome=%v err=%v", sawHome, err)
	}
	if _, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "home", Filters: map[string]string{"category": "following"}, Page: 1}); err != nil || !sawFollowing {
		t.Fatalf("Following channel failed: sawFollowing=%v err=%v", sawFollowing, err)
	}
	if _, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "bookmarks", Page: 1}); err != nil || !sawBookmarks {
		t.Fatalf("Bookmarks channel failed: sawBookmarks=%v err=%v", sawBookmarks, err)
	}

	// SearchByRawQuery with note_type=video appends filter:videos and filters cards to playable
	searchPg, err := inst.BrowseCatalog(ctx, BrowseQuery{
		Query:   "rocket",
		Sort:    "Latest",
		Page:    1,
		Filters: map[string]string{"note_type": "video"},
	})
	if err != nil {
		t.Fatalf("Search video: %v", err)
	}
	if sawSearchQuery != "rocket filter:videos" || len(searchPg.Cards) != 1 || !searchPg.Cards[0].Playable {
		t.Fatalf("search video mismatch: query=%q cards=%d", sawSearchQuery, len(searchPg.Cards))
	}

	// UserProfile by numeric restId + user timeline & user_media: filtering
	profByID, err := inst.UserProfile(ctx, "42001")
	if err != nil || profByID.ID != "nasa" || !profByID.Following || profByID.Posts != 980 || !strings.Contains(profByID.Banner, "profile_banners/42001") {
		t.Fatalf("UserProfile(42001) = %+v err=%v", profByID, err)
	}
	userPg, err := inst.BrowseCatalog(ctx, BrowseQuery{Filters: map[string]string{"list": "user:nasa:42001"}, Page: 1})
	if err != nil || sawUserTweets != "nasa" || len(userPg.Cards) != 2 {
		t.Fatalf("UserTweets browse failed: screenName=%q cards=%d err=%v", sawUserTweets, len(userPg.Cards), err)
	}
	userMediaPg, err := inst.BrowseCatalog(ctx, BrowseQuery{Filters: map[string]string{"list": "user_media:nasa:42001"}, Page: 1})
	if err != nil || len(userMediaPg.Cards) != 1 || !userMediaPg.Cards[0].Playable {
		t.Fatalf("user_media: browse failed: cards=%+v err=%v", userMediaPg.Cards, err)
	}

	// Comments + inline sub-replies + sub-reply expansion + PostComment (reply & top-level post)
	cmPg, err := inst.Comments(ctx, "1890000000000000101", "", "", "")
	if err != nil {
		t.Fatalf("Comments: %v", err)
	}
	if len(cmPg.Comments) != 1 || cmPg.Cursor != "cm-cur-2" || !cmPg.HasMore {
		t.Fatalf("unexpected CommentsPage: %+v", cmPg)
	}
	root := cmPg.Comments[0]
	if root.Author != "Replier One" || root.AuthorHandle != "@replier1" {
		t.Fatalf("unexpected root comment author/handle: author=%q handle=%q", root.Author, root.AuthorHandle)
	}
	if len(root.Replies) != 1 || !root.Replies[0].IsAuthor || root.ReplyCursor != "sub-cur-1" || !root.ReplyHasMore {
		t.Fatalf("unexpected root comment thread: %+v", root)
	}
	subPg, err := inst.Comments(ctx, "1890000000000000101", "", root.ID, root.ReplyCursor)
	if err != nil || len(subPg.Replies) != 1 || subPg.Replies[0].Text != "Expanded sub-reply" {
		t.Fatalf("sub-reply expansion mismatch: %+v err=%v", subPg, err)
	}
	posted, err := inst.PostComment(ctx, CommentPostInput{
		WorkID:          "1890000000000000101",
		Text:            "Nice shot!",
		TargetCommentID: root.ID,
	})
	if err != nil || posted.ID != "1890000000000000999" || sawCreateReply != root.ID+":Nice shot!" {
		t.Fatalf("PostComment mismatch: posted=%+v saw=%q err=%v", posted, sawCreateReply, err)
	}
	topPost, err := inst.PostComment(ctx, CommentPostInput{
		WorkID: "",
		Text:   "Hello X timeline!",
	})
	if err != nil || topPost.ID != "1890000000000000999" || sawCreatePost != "Hello X timeline!" {
		t.Fatalf("top-level PostComment mismatch: posted=%+v saw=%q err=%v", topPost, sawCreatePost, err)
	}

	// Interactions: like/unlike, repost/unrepost, collect/uncollect, follow/unfollow (tweet & profile)
	if err := inst.Interact(ctx, "1890000000000000101", InteractLike, true); err != nil || !sawFav {
		t.Fatalf("like failed: saw=%v err=%v", sawFav, err)
	}
	if err := inst.Interact(ctx, "1890000000000000101", InteractLike, false); err != nil || !sawUnfav {
		t.Fatalf("unlike failed: saw=%v err=%v", sawUnfav, err)
	}
	if err := inst.Interact(ctx, "1890000000000000101", InteractRepost, true); err != nil || sawRetweetID != "1890000000000000101" {
		t.Fatalf("repost failed: id=%q err=%v", sawRetweetID, err)
	}
	if err := inst.Interact(ctx, "1890000000000000101", InteractRepost, false); err != nil || sawUnretweetID != "1890000000000000101" {
		t.Fatalf("unrepost failed: id=%q err=%v", sawUnretweetID, err)
	}
	if err := inst.Interact(ctx, "1890000000000000101", InteractCollect, true); err != nil || !sawBmAdd {
		t.Fatalf("bookmark add failed: saw=%v err=%v", sawBmAdd, err)
	}
	if err := inst.Interact(ctx, "1890000000000000101", InteractCollect, false); err != nil || !sawBmDel {
		t.Fatalf("bookmark delete failed: saw=%v err=%v", sawBmDel, err)
	}
	if err := inst.Interact(ctx, "1890000000000000101", InteractFollow, true); err != nil {
		t.Fatalf("follow from tweet failed: %v", err)
	}
	if err := inst.Interact(ctx, "user:nasa:42001", InteractFollow, false); err != nil {
		t.Fatalf("unfollow from profile failed: %v", err)
	}
	if !slices.Equal(followCalls, []string{"create:42001", "destroy:42001"}) {
		t.Fatalf("followCalls = %v, want [create:42001 destroy:42001]", followCalls)
	}

	// Logout clears auth session
	if err := inst.Logout(ctx); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	afterLogout, err := inst.AuthStatus(ctx)
	if err != nil || afterLogout.SignedIn || !afterLogout.IsGuest {
		t.Fatalf("AuthStatus after logout = %+v err=%v", afterLogout, err)
	}
}

func TestTwitterVerifyGifRetweetPaginationAndSettingsFallback(t *testing.T) {
	t.Parallel()
	var seenCursors []string

	gifTweet := map[string]any{
		"__typename": "Tweet",
		"rest_id":    "1890000000000000301",
		"core": map[string]any{
			"user_results": map[string]any{
				"result": xWebUser("43001", "gifmaker", "GIF Maker", false),
			},
		},
		"details": map[string]any{
			"full_text":     "Looping cat GIF",
			"created_at_ms": 1735691000000,
		},
		"media_entities2": []any{
			map[string]any{
				"type":            "animated_gif",
				"media_url_https": "https://pbs.twimg.com/tweet_video_thumb/cat.jpg",
				"original_info":   map[string]any{"width": 480, "height": 480},
				"video_info": map[string]any{
					"variants": []any{
						map[string]any{"content_type": "video/mp4", "bitrate": 0, "url": "https://video.twimg.com/tweet_video/cat.mp4"},
					},
				},
			},
		},
	}

	retweetWrapper := map[string]any{
		"__typename": "Tweet",
		"rest_id":    "1890000000000000399",
		"core": map[string]any{
			"user_results": map[string]any{
				"result": xWebUser("43002", "retweeter", "Retweeter", false),
			},
		},
		"details": map[string]any{
			"full_text": "RT @gifmaker: Looping cat GIF",
		},
		"retweeted_status_results": map[string]any{
			"result": gifTweet,
		},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/1.1/guest/activate.json":
			_ = json.NewEncoder(w).Encode(map[string]any{"guest_token": "gt-ok"})

		case strings.Contains(r.URL.Path, "/GlobalTrendingTimelineLoggedOut"):
			var vars map[string]any
			_ = json.Unmarshal([]byte(r.URL.Query().Get("variables")), &vars)
			cur, _ := vars["cursor"].(string)
			seenCursors = append(seenCursors, cur)
			if cur == "page2-cur" {
				_ = json.NewEncoder(w).Encode(xWebTimelineResponse(
					"global_trending_timeline_logged_out", "timeline",
					[]map[string]any{xWebPhotoTweet()},
					"",
				))
				return
			}
			_ = json.NewEncoder(w).Encode(xWebTimelineResponse(
				"global_trending_timeline_logged_out", "timeline",
				[]map[string]any{retweetWrapper},
				"page2-cur",
			))

		case strings.Contains(r.URL.Path, "/viewerQuery"):
			http.Error(w, "upstream 500", http.StatusInternalServerError)

		case r.URL.Path == "/1.1/account/settings.json":
			_ = json.NewEncoder(w).Encode(map[string]any{"screen_name": "fallback_user"})

		case strings.Contains(r.URL.Path, "/UserByScreenName"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"user_result_by_screen_name": map[string]any{
						"result": xWebUser("43099", "fallback_user", "Fallback Name", false),
					},
				},
			})

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	inst := openTwitterTestInstance(t, srv.URL)
	ctx := context.Background()

	// Verify(probeNetwork=true) exercises manifest, channels, homeFeed, browseCatalog
	rep := Verify(ctx, inst, true)
	if !rep.OK {
		t.Fatalf("Verify(probeNetwork=true) failed: %+v", rep)
	}

	// Page 1 unwraps Retweet to inner GIF tweet, Page 2 uses cached cursor, Page 3 stops cleanly
	p1, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "explore", Filters: map[string]string{"category": "trending"}, Page: 1})
	if err != nil || len(p1.Cards) != 1 || !p1.HasMore {
		t.Fatalf("page 1 mismatch: %+v err=%v", p1, err)
	}
	if p1.Cards[0].ID != "1890000000000000301" || !p1.Cards[0].Playable || p1.Cards[0].Remarks != "GIF" {
		t.Fatalf("unwrapped GIF card mismatch: %+v", p1.Cards[0])
	}
	resGif, err := inst.ResolvePlayable(ctx, p1.Cards[0].ID, "")
	if err != nil || resGif.URLKind != "mp4" || !strings.HasSuffix(resGif.StreamURL, "cat.mp4") {
		t.Fatalf("ResolvePlayable(GIF) mismatch: %+v err=%v", resGif, err)
	}

	p2, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "explore", Filters: map[string]string{"category": "trending"}, Page: 2})
	if err != nil || len(p2.Cards) != 1 || p2.HasMore {
		t.Fatalf("page 2 mismatch: %+v err=%v", p2, err)
	}
	if !slices.Contains(seenCursors, "page2-cur") {
		t.Fatalf("page 2 did not send cached cursor: %v", seenCursors)
	}
	p3, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "explore", Filters: map[string]string{"category": "trending"}, Page: 3})
	if err != nil || len(p3.Cards) != 0 || p3.HasMore {
		t.Fatalf("page 3 expected empty end, got %+v err=%v", p3, err)
	}

	// Guest video channel filters to playable cards only
	vidPg, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "video", Page: 1})
	if err != nil || len(vidPg.Cards) != 1 || !vidPg.Cards[0].Playable {
		t.Fatalf("video channel mismatch: %+v err=%v", vidPg, err)
	}

	// AuthStatus falls back to /1.1/account/settings.json + UserByScreenName when viewerQuery returns 500
	if err := inst.ImportCookie("auth_token=a1; ct0=c1"); err != nil {
		t.Fatalf("ImportCookie: %v", err)
	}
	auth, err := inst.AuthStatus(ctx)
	if err != nil || !auth.SignedIn || auth.UserID != "fallback_user" || auth.Nickname != "Fallback Name" {
		t.Fatalf("AuthStatus fallback mismatch: %+v err=%v", auth, err)
	}
}

func TestTwitterLiveXWebDetailAndFlatEntities(t *testing.T) {
	t.Parallel()
	// Live 2026 x-web TweetDetail returns a shallow summary in data.tweet_result_by_rest_id
	// (omitting video_info) while threaded_conversation_with_injections_v2 holds the full
	// focal tweet with video_info, flat url_entities/mention_entities/details.hashtag_entities,
	// and media_entities2 carrying indices without a .url field.
	const fullText = "Check https://t.co/abc12345 with @alice #MyTag 🚀 https://t.co/vid99999"
	// Code point length of prefix "Check https://t.co/abc12345 with @alice #MyTag 🚀 " is 49;
	// "https://t.co/vid99999" is at code-point indices [49, 70].
	shallowFocal := map[string]any{
		"__typename": "Tweet",
		"rest_id":    "2134341360639758490",
		"core": map[string]any{
			"user_results": map[string]any{
				"result": xWebUser("777", "demo_author", "Demo Author", false),
			},
		},
		"details": map[string]any{
			"full_text":     fullText,
			"created_at_ms": 1797701609000,
		},
		"media_entities2": []any{
			map[string]any{
				"type":            "video",
				"media_url_https": "https://pbs.twimg.com/amplify_video_thumb/213434/img/thumb.jpg",
				"original_info":   map[string]any{"width": 1920, "height": 1080},
				"indices":         []int{49, 70},
				// intentionally omits video_info, matching live x-web shallow fragment
			},
		},
		"counts": map[string]any{"favorite_count": 42, "reply_count": 3},
	}

	fullFocal := map[string]any{
		"__typename": "Tweet",
		"rest_id":    "2134341360639758490",
		"core": map[string]any{
			"user_results": map[string]any{
				"result": xWebUser("777", "demo_author", "Demo Author", false),
			},
		},
		"details": map[string]any{
			"full_text":     fullText,
			"created_at_ms": 1797701609000,
			"hashtag_entities": []any{
				map[string]any{"text": "MyTag", "indices": []int{40, 46}},
			},
		},
		"url_entities": []any{
			map[string]any{
				"url":          "https://t.co/abc12345",
				"expanded_url": "https://example.org/post",
				"display_url":  "example.org/post",
				"indices":      []int{6, 27},
			},
		},
		"mention_entities": []any{
			map[string]any{
				"id_str":      "999001",
				"screen_name": "alice",
				"indices":     []int{33, 39},
			},
		},
		"media_entities2": []any{
			map[string]any{
				"type":            "video",
				"media_url_https": "https://pbs.twimg.com/amplify_video_thumb/213434/img/thumb.jpg",
				"original_info":   map[string]any{"width": 1920, "height": 1080},
				"indices":         []int{49, 70},
				"video_info": map[string]any{
					"duration_millis": 29800,
					"variants": []any{
						map[string]any{
							"bitrate":      2176000,
							"content_type": "video/mp4",
							"url":          "https://video.twimg.com/amplify_video/213434/vid/avc1/1280x720/a.mp4",
						},
					},
				},
			},
		},
		"counts": map[string]any{"favorite_count": 42, "reply_count": 3},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/1.1/guest/activate.json":
			_ = json.NewEncoder(w).Encode(map[string]any{"guest_token": "gt-live-shape"})
		case strings.Contains(r.URL.Path, "/TweetDetail"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"tweet_result_by_rest_id": map[string]any{"result": shallowFocal},
					"threaded_conversation_with_injections_v2": map[string]any{
						"instructions": []any{
							map[string]any{
								"entries": []any{
									map[string]any{
										"entryId": "tweet-2134341360639758490",
										"content": map[string]any{
											"itemContent": map[string]any{
												"tweet_results": map[string]any{"result": fullFocal},
											},
										},
									},
								},
							},
						},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	inst := openTwitterTestInstance(t, srv.URL)
	ctx := context.Background()

	det, err := inst.Detail(ctx, "2134341360639758490")
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if !det.Card.Playable || det.Card.ContentKind != "" {
		t.Fatalf("expected playable video focal from threaded_conversation, got playable=%v contentKind=%q",
			det.Card.Playable, det.Card.ContentKind)
	}
	if !strings.Contains(det.Description, "https://example.org/post") {
		t.Fatalf("url_entities was not expanded in description: %q", det.Description)
	}
	if strings.Contains(det.Description, "t.co/vid99999") {
		t.Fatalf("media_entities2 trailing t.co link was not stripped: %q", det.Description)
	}
	if det.Social == nil || !slices.Contains(det.Social.Tags, "MyTag") {
		t.Fatalf("details.hashtag_entities not extracted: social=%+v", det.Social)
	}
	foundAlice := false
	for _, u := range det.Social.AtUsers {
		if u.ID == "alice" && u.Token == "999001" {
			foundAlice = true
		}
	}
	if !foundAlice {
		t.Fatalf("mention_entities not extracted with id_str token: atUsers=%+v", det.Social.AtUsers)
	}
}

func TestTwitterImportCookieFormatsDomainAndExpiry(t *testing.T) {
	t.Parallel()
	var lastCookieHeader string
	var lastCSRFHeader string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/viewerQuery") {
			lastCookieHeader = r.Header.Get("Cookie")
			lastCSRFHeader = r.Header.Get("x-csrf-token")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"viewer_v2": map[string]any{
						"user_results": map[string]any{
							"result": xWebUser("91001", "format_tester", "@format_tester", false),
						},
					},
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	inst := openTwitterTestInstance(t, srv.URL)
	ctx := context.Background()

	assertAuth := func(t *testing.T, wantAuth, wantCT0 string, wantPresent, wantAbsent []string) {
		t.Helper()
		lastCookieHeader = ""
		lastCSRFHeader = ""
		auth, err := inst.AuthStatus(ctx)
		if err != nil {
			t.Fatalf("AuthStatus: %v", err)
		}
		if !auth.SignedIn || auth.UserID != "format_tester" {
			t.Fatalf("AuthStatus = %+v, want signed-in format_tester", auth)
		}
		if lastCSRFHeader != wantCT0 {
			t.Fatalf("x-csrf-token = %q, want %q", lastCSRFHeader, wantCT0)
		}
		if !strings.Contains(lastCookieHeader, "auth_token="+wantAuth) || !strings.Contains(lastCookieHeader, "ct0="+wantCT0) {
			t.Fatalf("Cookie header = %q, want auth_token=%s and ct0=%s", lastCookieHeader, wantAuth, wantCT0)
		}
		for _, sub := range wantPresent {
			if !strings.Contains(lastCookieHeader, sub) {
				t.Fatalf("Cookie header = %q, missing %q", lastCookieHeader, sub)
			}
		}
		for _, sub := range wantAbsent {
			if strings.Contains(lastCookieHeader, sub) {
				t.Fatalf("Cookie header = %q, should not contain %q", lastCookieHeader, sub)
			}
		}
		// Verify both https://x.com/ and https://twitter.com/ received the imported cookies.
		for _, target := range []string{"https://x.com/", "https://twitter.com/"} {
			u, _ := url.Parse(target)
			hdr := inst.net.sessions.cookieHeader(u, "x.com")
			if !strings.Contains(hdr, "auth_token="+wantAuth) || !strings.Contains(hdr, "ct0="+wantCT0) {
				t.Fatalf("session cookieHeader(%s) = %q, want auth_token=%s and ct0=%s", target, hdr, wantAuth, wantCT0)
			}
		}
	}

	t.Run("Netscape cookies.txt with HttpOnly, domain filter, and expiry", func(t *testing.T) {
		netscape := strings.Join([]string{
			"# Netscape HTTP Cookie File",
			"# This is a regular comment",
			"#HttpOnly_.x.com\tTRUE\t/\tTRUE\t4102444800\tauth_token\tnet_auth_001",
			".x.com\tTRUE\t/\tTRUE\t4102444800\tct0\tnet_ct0_001",
			".twitter.com\tTRUE\t/\tTRUE\t0\tlang\ten",
			".example.com\tTRUE\t/\tFALSE\t4102444800\tforeign_cookie\tshould_skip",
			"#HttpOnly_.x.com\tTRUE\t/\tTRUE\t1577836800\tauth_token\texpired_auth",
			".x.com\tTRUE\t/\tTRUE\t1577836800\texpired_key\texpired_val",
		}, "\n")
		if err := inst.ImportCookie(netscape); err != nil {
			t.Fatalf("ImportCookie(netscape): %v", err)
		}
		assertAuth(t, "net_auth_001", "net_ct0_001", []string{"lang=en"}, []string{"foreign_cookie", "expired_auth", "expired_key"})
	})

	t.Run("Copy as cURL bash multiline -H and -b, plus Windows cmd ^\"", func(t *testing.T) {
		if err := inst.Logout(ctx); err != nil {
			t.Fatalf("Logout: %v", err)
		}
		curlBashHeader := "curl 'https://x.com/i/api/graphql/abc/HomeTimeline' \\\n" +
			"  -H 'accept: */*' \\\n" +
			"  -H 'cookie: auth_token=curl_auth_h; ct0=curl_ct0_h; twid=u%3D42' \\\n" +
			"  --compressed"
		if err := inst.ImportCookie(curlBashHeader); err != nil {
			t.Fatalf("ImportCookie(curl bash -H): %v", err)
		}
		assertAuth(t, "curl_auth_h", "curl_ct0_h", []string{"twid=u%3D42"}, nil)

		curlBashB := "curl 'https://x.com/i/api/graphql/abc/HomeTimeline' \\\n" +
			"  -b 'auth_token=curl_auth_b; ct0=curl_ct0_b'"
		if err := inst.ImportCookie(curlBashB); err != nil {
			t.Fatalf("ImportCookie(curl bash -b): %v", err)
		}
		assertAuth(t, "curl_auth_b", "curl_ct0_b", nil, nil)

		curlCmd := "curl ^\"https://x.com/i/api/graphql/abc/HomeTimeline^\" ^\r\n" +
			"  -H ^\"accept: */*^\" ^\r\n" +
			"  -H ^\"cookie: auth_token=curl_auth_cmd; ct0=curl_ct0_cmd^\" ^\r\n"
		if err := inst.ImportCookie(curlCmd); err != nil {
			t.Fatalf("ImportCookie(curl cmd): %v", err)
		}
		assertAuth(t, "curl_auth_cmd", "curl_ct0_cmd", nil, nil)
	})

	t.Run("Copy as fetch / Copy as Node.js fetch with escaped quotes", func(t *testing.T) {
		if err := inst.Logout(ctx); err != nil {
			t.Fatalf("Logout: %v", err)
		}
		fetchSnippet := `fetch("https://x.com/i/api/graphql/abc/HomeTimeline", {
  "headers": {
    "accept": "*/*",
    "cookie": "auth_token=fetch_auth_1; ct0=fetch_ct0_1; guest_id=\"v1%3A999\"",
    "x-csrf-token": "fetch_ct0_1"
  },
  "body": null,
  "method": "GET"
});`
		if err := inst.ImportCookie(fetchSnippet); err != nil {
			t.Fatalf("ImportCookie(fetch): %v", err)
		}
		assertAuth(t, "fetch_auth_1", "fetch_ct0_1", []string{"guest_id=v1%3A999"}, nil)
	})

	t.Run("Cookie-Editor JSON with domain and expiration filtering", func(t *testing.T) {
		if err := inst.Logout(ctx); err != nil {
			t.Fatalf("Logout: %v", err)
		}
		jsonPayload := `{
  "cookies": [
    {"name": "auth_token", "value": "json_auth_ok", "domain": ".x.com", "expirationDate": 4102444800, "httpOnly": true},
    {"name": "ct0", "value": "json_ct0_ok", "domain": ".twitter.com", "expires": 4102444800},
    {"name": "empty_dom", "value": "kept_val"},
    {"name": "auth_token", "value": "wrong_google_auth", "domain": ".google.com", "expirationDate": 4102444800},
    {"name": "google_sid", "value": "drop_google", "domain": ".google.com", "expirationDate": 4102444800},
    {"name": "expired_json", "value": "drop_expired", "domain": ".x.com", "expirationDate": 1577836800},
    {"name": "expired_json_2", "value": "drop_expired_2", "domain": ".x.com", "expires": 1577836800}
  ]
}`
		if err := inst.ImportCookie(jsonPayload); err != nil {
			t.Fatalf("ImportCookie(Cookie-Editor JSON): %v", err)
		}
		assertAuth(
			t,
			"json_auth_ok",
			"json_ct0_ok",
			[]string{"empty_dom=kept_val"},
			[]string{"wrong_google_auth", "google_sid", "expired_json", "expired_json_2"},
		)
	})

	t.Run("Rejects expired-only or foreign-only auth_token", func(t *testing.T) {
		expiredOnly := `[
  {"name": "auth_token", "value": "old_auth", "domain": ".x.com", "expirationDate": 1577836800},
  {"name": "ct0", "value": "still_valid_ct0", "domain": ".x.com", "expirationDate": 4102444800}
]`
		if err := inst.ImportCookie(expiredOnly); err == nil {
			t.Fatal("expected error when auth_token is expired")
		}
	})

	t.Run("Imports into both x.com and twitter.com under default https://x.com base", func(t *testing.T) {
		prodInst := openTwitterTestInstance(t, "https://x.com")
		if err := prodInst.ImportCookie("Cookie: auth_token=prod_auth_9; ct0=prod_ct0_9"); err != nil {
			t.Fatalf("ImportCookie(prod): %v", err)
		}
		for _, target := range []string{"https://x.com/", "https://api.x.com/", "https://twitter.com/", "https://api.twitter.com/"} {
			u, _ := url.Parse(target)
			hdr := prodInst.net.sessions.cookieHeader(u, "x.com")
			if !strings.Contains(hdr, "auth_token=prod_auth_9") || !strings.Contains(hdr, "ct0=prod_ct0_9") {
				t.Fatalf("prod cookieHeader(%s) = %q, want auth_token=prod_auth_9 and ct0=prod_ct0_9", target, hdr)
			}
		}
	})
}

func TestTwitterProxyPolicyHonorsSystemProxyWithoutExplicitProxyURL(t *testing.T) {
	t.Parallel()
	b, ok := BuiltinBundle("twitter")
	if !ok {
		t.Fatal("BuiltinBundle(twitter) missing")
	}
	reg, err := NewRegistry(RegistryOptions{
		PluginsDir:     t.TempDir(),
		ProfileDir:     t.TempDir(),
		ProxyURL:       "",
		DisableBuiltin: true,
	})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })
	m, err := reg.Install(b)
	if err != nil {
		t.Fatalf("Install(twitter): %v", err)
	}
	if m.DefaultDirect("") {
		t.Fatal("twitter manifest with proxyPolicy=proxy must not default to Direct=true when explicit proxyURL is empty")
	}
	cfg := reg.defaultRuntimeConfig(m)
	if cfg.Direct {
		t.Fatal("Registry.defaultRuntimeConfig(twitter) set Direct=true with empty ProxyURL; breaks OS system proxy fallback")
	}
	if !(Manifest{ID: "dom", Network: NetworkPolicy{ProxyPolicy: "direct"}}).DefaultDirect("http://127.0.0.1:7890") {
		t.Fatal("proxyPolicy=direct must stay Direct=true")
	}
	if !(Manifest{ID: "legacy"}).DefaultDirect("") || (Manifest{ID: "legacy"}).DefaultDirect("http://127.0.0.1:7890") {
		t.Fatal("empty proxyPolicy must go direct only when proxyURL is empty")
	}
}

func TestTwitterNativeAutoTranslationAndStratoOnDemand(t *testing.T) {
	t.Parallel()
	var (
		sawClientLang        string
		sawAcceptLang        string
		sawBioAutoTrans      bool
		sawGrokPostTrans     bool
		sawNoteAutoTrans     bool
		sawTranslateTweetURL string
		sawTranslateProfURL  string
	)

	outerTweet := map[string]any{
		"__typename":      "Tweet",
		"rest_id":         "1890000000000000701",
		"is_translatable": true,
		"core": map[string]any{
			"user_results": map[string]any{
				"result": xWebUser("42001", "nasa", "NASA", false),
			},
		},
		"details": map[string]any{
			"full_text":     "Rocket launch &amp; liftoff! https://t.co/doc701 https://t.co/pic701",
			"created_at_ms": 1735689600000,
		},
		"entities": map[string]any{
			"urls": []any{
				map[string]any{"url": "https://t.co/doc701", "expanded_url": "https://nasa.gov/mission"},
			},
		},
		"media_entities2": []any{
			map[string]any{
				"type":            "photo",
				"url":             "https://t.co/pic701",
				"media_url_https": "https://pbs.twimg.com/media/Launch701.jpg",
				"original_info":   map[string]any{"width": 1200, "height": 800},
			},
		},
		"grok_translated_post_with_availability": map[string]any{
			"__typename":   "ApiGrokTranslateResponse",
			"is_available": true,
			"data": map[string]any{
				"source_language": "en",
				"translation":     "火箭发射 &amp; 升空！https://t.co/doc701 https://t.co/pic701",
				"entities": map[string]any{
					"urls": []any{
						map[string]any{"url": "https://t.co/doc701", "expanded_url": "https://nasa.gov/mission"},
					},
				},
			},
		},
		"quoted_tweet_results": map[string]any{
			"result": map[string]any{
				"__typename":      "Tweet",
				"rest_id":         "1890000000000000799",
				"is_translatable": true,
				"core": map[string]any{
					"user_results": map[string]any{
						"result": xWebUser("42005", "gopherdev", "Gopher Dev", false),
					},
				},
				"details": map[string]any{
					"full_text":     "Go 1.25 ships fast!",
					"created_at_ms": 1735689000000,
				},
				"grok_translated_post_with_availability": map[string]any{
					"__typename":   "ApiGrokTranslateResponse",
					"is_available": true,
					"data": map[string]any{
						"source_language":     "en",
						"preview_translation": "Go 1.25 发布超快！",
					},
				},
			},
		},
		"counts": map[string]any{"favorite_count": 500, "reply_count": 2},
	}

	chineseTweet := map[string]any{
		"__typename":      "Tweet",
		"rest_id":         "1890000000000000702",
		"is_translatable": false,
		"core": map[string]any{
			"user_results": map[string]any{
				"result": xWebUser("42006", "zhuser", "中文作者", false),
			},
		},
		"details": map[string]any{
			"full_text":     "已经是中文了",
			"created_at_ms": 1735689700000,
		},
		"grok_translated_post_with_availability": map[string]any{
			"__typename":   "ApiGrokTranslateResponse",
			"is_available": true,
			"data": map[string]any{
				"source_language": "zh-CN",
				"translation":     "不应该显示翻译",
			},
		},
	}

	replyTweet := map[string]any{
		"__typename":      "Tweet",
		"rest_id":         "1890000000000000711",
		"is_translatable": true,
		"core": map[string]any{
			"user_results": map[string]any{
				"result": xWebUser("42008", "replier1", "Replier One", false),
			},
		},
		"details": map[string]any{
			"full_text":     "Congrats &amp; good luck! https://t.co/rpic",
			"created_at_ms": 1735690000000,
		},
		"media_entities2": []any{
			map[string]any{
				"type":            "photo",
				"url":             "https://t.co/rpic",
				"media_url_https": "https://pbs.twimg.com/media/Reply711.jpg",
				"original_info":   map[string]any{"width": 800, "height": 600},
			},
		},
		"grok_translated_post_with_availability": map[string]any{
			"__typename":   "ApiGrokTranslateResponse",
			"is_available": true,
			"data": map[string]any{
				"source_language": "en",
				"translation":     "祝贺 &amp; 祝好运！https://t.co/rpic",
			},
		},
	}

	subReplyTweet := map[string]any{
		"__typename":      "Tweet",
		"rest_id":         "1890000000000000712",
		"is_translatable": true,
		"core": map[string]any{
			"user_results": map[string]any{
				"result": xWebUser("42001", "nasa", "NASA", false),
			},
		},
		"details": map[string]any{
			"full_text":               "Thank you!",
			"in_reply_to_screen_name": "replier1",
			"created_at_ms":           1735690100000,
		},
		"grok_translated_post_with_availability": map[string]any{
			"__typename":   "ApiGrokTranslateResponse",
			"is_available": true,
			"data": map[string]any{
				"source_language": "en",
				"translation":     "谢谢你！",
			},
		},
	}

	userWithBioTrans := xWebUser("42001", "nasa", "NASA", false)
	userWithBioTrans["is_profile_translatable"] = true
	userWithBioTrans["grok_translated_bio_with_availability"] = map[string]any{
		"is_available": true,
		"data": map[string]any{
			"source_language": "en",
			"translation":     "构建 &amp; 测试 X https://t.co/bio1",
			"entities": map[string]any{
				"urls": []any{
					map[string]any{"url": "https://t.co/bio1", "expanded_url": "https://nasa.gov"},
				},
			},
		},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/1.1/guest/activate.json":
			_ = json.NewEncoder(w).Encode(map[string]any{"guest_token": "gt-trans"})

		case strings.Contains(r.URL.Path, "/GlobalTrendingTimelineLoggedOut"):
			sawClientLang = r.Header.Get("x-twitter-client-language")
			sawAcceptLang = r.Header.Get("Accept-Language")
			var vars map[string]any
			_ = json.Unmarshal([]byte(r.URL.Query().Get("variables")), &vars)
			sawBioAutoTrans, _ = vars["__relay_internal__pv__timelineuserbioautotranslationrelayprovider"].(bool)
			sawGrokPostTrans, _ = vars["__relay_internal__pv__xclientsfeaturestranslationgroktranslatedpostenabledrelayprovider"].(bool)
			sawNoteAutoTrans, _ = vars["__relay_internal__pv__xclientsfeaturestranslationnoteautotranslationenabledrelayprovider"].(bool)
			_ = json.NewEncoder(w).Encode(xWebTimelineResponse(
				"global_trending_timeline_logged_out", "timeline",
				[]map[string]any{outerTweet, chineseTweet},
				"",
			))

		case strings.Contains(r.URL.Path, "/TweetDetail"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"tweet_result_by_rest_id": map[string]any{"result": outerTweet},
					"threaded_conversation_with_injections_v2": map[string]any{
						"instructions": []any{
							map[string]any{
								"__typename": "TimelineAddEntries",
								"entries": []any{
									map[string]any{
										"entryId": "tweet-1890000000000000701",
										"content": map[string]any{
											"__typename": "TimelineTimelineItem",
											"itemContent": map[string]any{
												"__typename":    "TimelineTweet",
												"tweet_results": map[string]any{"result": outerTweet},
											},
										},
									},
									map[string]any{
										"entryId": "conversationthread-1",
										"content": map[string]any{
											"__typename": "TimelineTimelineModule",
											"items": []any{
												map[string]any{
													"entryId": "t-r1",
													"item": map[string]any{
														"itemContent": map[string]any{
															"__typename":    "TimelineTweet",
															"tweet_results": map[string]any{"result": replyTweet},
														},
													},
												},
												map[string]any{
													"entryId": "t-r2",
													"item": map[string]any{
														"itemContent": map[string]any{
															"__typename":    "TimelineTweet",
															"tweet_results": map[string]any{"result": subReplyTweet},
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			})

		case strings.Contains(r.URL.Path, "/UserByScreenName"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"user_result_by_screen_name": map[string]any{
						"result": userWithBioTrans,
					},
				},
			})

		case strings.Contains(r.URL.Path, "/translation/service/translateTweet"):
			sawTranslateTweetURL = r.URL.Path
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id_str":            "1890000000000000701",
				"translation":       "按需翻译 &amp; 链接 https://t.co/ondem",
				"translationState":  "Success",
				"sourceLanguage":    "en",
				"translationSource": "Google",
				"entities": map[string]any{
					"urls": []any{
						map[string]any{"url": "https://t.co/ondem", "expanded_url": "https://example.org/trans"},
					},
				},
			})

		case strings.Contains(r.URL.Path, "/translation/service/translateProfile"):
			sawTranslateProfURL = r.URL.Path
			_ = json.NewEncoder(w).Encode(map[string]any{
				"profileUserId": "42001",
				"profileTranslation": map[string]any{
					"translation":       "探索宇宙 &amp; 航天",
					"sourceLanguage":    "en",
					"translationSource": "Google",
				},
			})

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	inst := openTwitterTestInstance(t, srv.URL)
	var tr Translator = inst
	ctx := context.Background()

	// 1. HomeFeed verifies relayPV booleans, zh-cn headers, and inline Grok translation on outer + quoted tweets
	feed, err := inst.HomeFeed(ctx, "")
	if err != nil {
		t.Fatalf("HomeFeed: %v", err)
	}
	if sawClientLang != "zh-cn" || !strings.Contains(sawAcceptLang, "zh-CN") {
		t.Fatalf("language headers = (%q, %q), want zh-cn + zh-CN", sawClientLang, sawAcceptLang)
	}
	if !sawBioAutoTrans || !sawGrokPostTrans || !sawNoteAutoTrans {
		t.Fatalf("relayPV translation booleans = (bio=%v, grokPost=%v, note=%v), want all true",
			sawBioAutoTrans, sawGrokPostTrans, sawNoteAutoTrans)
	}
	cards := feed.Sections[0].Cards
	if len(cards) != 2 {
		t.Fatalf("cards len = %d, want 2", len(cards))
	}
	if !cards[0].Translatable || cards[0].Translation == nil {
		t.Fatalf("outer card missing translation: %+v", cards[0])
	}
	wantOuterTrans := "火箭发射 & 升空！https://nasa.gov/mission"
	if cards[0].Translation.Text != wantOuterTrans || cards[0].Translation.SourceLang != "en" || cards[0].Translation.Provider != "Grok" {
		t.Fatalf("outer card Translation = %+v, want text=%q en Grok", cards[0].Translation, wantOuterTrans)
	}
	if cards[0].Quoted == nil || !cards[0].Quoted.Translatable || cards[0].Quoted.Translation == nil {
		t.Fatalf("quoted post missing translation: %+v", cards[0].Quoted)
	}
	if cards[0].Quoted.Translation.Text != "Go 1.25 发布超快！" || cards[0].Quoted.Translation.Provider != "Grok" {
		t.Fatalf("quoted Translation = %+v", cards[0].Quoted.Translation)
	}
	if cards[1].Translation != nil {
		t.Fatalf("zh-CN tweet should skip translation, got %+v", cards[1].Translation)
	}

	// 2. Detail + Comments populate WorkDetail.Translation and CommentItem.Translation (root + sub-reply)
	det, err := inst.Detail(ctx, "1890000000000000701")
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if det.Translation == nil || det.Translation.Text != wantOuterTrans || det.Translation.Provider != "Grok" {
		t.Fatalf("WorkDetail.Translation = %+v, want %q", det.Translation, wantOuterTrans)
	}
	cmPg, err := inst.Comments(ctx, "1890000000000000701", "", "", "")
	if err != nil || len(cmPg.Comments) != 1 {
		t.Fatalf("Comments = %+v, err=%v", cmPg, err)
	}
	cm := cmPg.Comments[0]
	if !cm.Translatable || cm.Translation == nil || cm.Translation.Text != "祝贺 & 祝好运！" || cm.Translation.SourceLang != "en" || cm.Translation.Provider != "Grok" {
		t.Fatalf("root comment Translation = %+v, translatable=%v", cm.Translation, cm.Translatable)
	}
	if len(cm.Replies) != 1 || cm.Replies[0].Translation == nil || cm.Replies[0].Translation.Text != "谢谢你！" {
		t.Fatalf("sub-reply Translation = %+v", cm.Replies)
	}

	// 3. UserProfile populates BioTranslation & BioTranslatable
	prof, err := inst.UserProfile(ctx, "nasa")
	if err != nil {
		t.Fatalf("UserProfile: %v", err)
	}
	if !prof.BioTranslatable || prof.BioTranslation == nil || prof.BioTranslation.Text != "构建 & 测试 X https://nasa.gov" || prof.BioTranslation.Provider != "Grok" {
		t.Fatalf("UserProfile bio translation = %+v, translatable=%v", prof.BioTranslation, prof.BioTranslatable)
	}

	// 4. On-demand strato translateTweet and translateProfile (numeric and screenName)
	tweetTr, err := tr.Translate(ctx, "1890000000000000701", "zh")
	if err != nil {
		t.Fatalf("Translate(tweet): %v", err)
	}
	if !strings.Contains(sawTranslateTweetURL, "/1.1/strato/column/None/tweetId=1890000000000000701,destinationLanguage=Some(zh),translationSource=Some(Google),feature=None,timeout=None,onlyCached=None/translation/service/translateTweet") {
		t.Fatalf("unexpected translateTweet path: %q", sawTranslateTweetURL)
	}
	if tweetTr.Text != "按需翻译 & 链接 https://example.org/trans" || tweetTr.SourceLang != "en" || tweetTr.Provider != "Google" {
		t.Fatalf("Translate(tweet) = %+v", tweetTr)
	}

	profTr, err := tr.Translate(ctx, "profile:42001", "zh")
	if err != nil {
		t.Fatalf("Translate(profile:42001): %v", err)
	}
	if !strings.Contains(sawTranslateProfURL, "/1.1/strato/column/None/profileUserId=42001,destinationLanguage=Some(zh),translationSource=Some(Google)/translation/service/translateProfile") {
		t.Fatalf("unexpected translateProfile path: %q", sawTranslateProfURL)
	}
	if profTr.Text != "探索宇宙 & 航天" || profTr.SourceLang != "en" || profTr.Provider != "Google" {
		t.Fatalf("Translate(profile:42001) = %+v", profTr)
	}

	sawTranslateProfURL = ""
	profByScreenTr, err := tr.Translate(ctx, "profile:nasa", "zh")
	if err != nil || profByScreenTr.Text != "探索宇宙 & 航天" || !strings.Contains(sawTranslateProfURL, "profileUserId=42001") {
		t.Fatalf("Translate(profile:nasa) = %+v url=%q err=%v", profByScreenTr, sawTranslateProfURL, err)
	}
}

func TestTwitterVerifiedBadgesRetweetPinnedAndLinkCards(t *testing.T) {
	t.Parallel()
	blueUser := xWebUser("51001", "blue_dev", "Blue Dev", false)
	blueUser["verification"] = map[string]any{"is_blue_verified": true}

	bizUser := xWebUser("51002", "acme_corp", "Acme Corp", false)
	bizUser["verification"] = map[string]any{"is_blue_verified": false, "verified_type": "Business"}

	govUser := xWebUser("51003", "city_gov", "City Gov", false)
	govUser["verification"] = map[string]any{"is_blue_verified": true, "verified_type": "Government"}

	retweeter := xWebUser("51004", "curator", "Curator Alice", false)

	pinnedTweet := map[string]any{
		"__typename": "Tweet",
		"rest_id":    "1890000000000000801",
		"core":       map[string]any{"user_results": map[string]any{"result": bizUser}},
		"details": map[string]any{
			"full_text":     "Pinned announcement https://t.co/art801",
			"created_at_ms": 1735700000000,
		},
		"url_entities": []any{
			map[string]any{"url": "https://t.co/art801", "expanded_url": "https://x.com/i/article/99887766"},
		},
		"article": map[string]any{
			"article_results": map[string]any{
				"result": map[string]any{
					"rest_id":      "99887766",
					"title":        "Deep Dive &amp; Architecture",
					"preview_text": "Preview of our native X article.",
					"cover_media_results": map[string]any{
						"result": map[string]any{
							"media_info": map[string]any{
								"original_img_url":    "https://pbs.twimg.com/media/ArtCover.jpg",
								"original_img_width":  1600,
								"original_img_height": 900,
							},
						},
					},
				},
			},
		},
		"quoted_tweet_results": map[string]any{
			"result": map[string]any{
				"__typename": "Tweet",
				"rest_id":    "1890000000000000899",
				"core":       map[string]any{"user_results": map[string]any{"result": govUser}},
				"details":    map[string]any{"full_text": "Official notice", "created_at_ms": 1735699000000},
			},
		},
		"counts": map[string]any{"favorite_count": 88},
	}

	// Retweet stored in live x-web legacy.retweeted_status_results.result shape
	innerBlueTweet := map[string]any{
		"__typename": "Tweet",
		"rest_id":    "1890000000000000802",
		"core":       map[string]any{"user_results": map[string]any{"result": blueUser}},
		"details": map[string]any{
			"full_text":     "Check out this post https://t.co/ext802",
			"created_at_ms": 1735700100000,
		},
		"url_entities": []any{
			map[string]any{"url": "https://t.co/ext802", "expanded_url": "https://blog.example.com/go-tips"},
		},
		"card": map[string]any{
			"legacy": map[string]any{
				"name": "summary_large_image",
				"url":  "https://t.co/ext802",
				"binding_values": []any{
					map[string]any{"key": "title", "value": map[string]any{"string_value": "Go Tips &amp; Tricks"}},
					map[string]any{"key": "description", "value": map[string]any{"string_value": "Fast Go patterns"}},
					map[string]any{"key": "domain", "value": map[string]any{"string_value": "blog.example.com"}},
					map[string]any{"key": "card_url", "value": map[string]any{"string_value": "https://t.co/ext802"}},
					map[string]any{"key": "photo_image_full_size_large", "value": map[string]any{
						"image_value": map[string]any{
							"url":    "https://pbs.twimg.com/card_img/ext802.jpg",
							"width":  1200,
							"height": 628,
						},
					}},
				},
			},
		},
	}
	legacyRetweetWrapper := map[string]any{
		"__typename": "Tweet",
		"rest_id":    "1890000000000000850",
		"core":       map[string]any{"user_results": map[string]any{"result": retweeter}},
		"details":    map[string]any{"full_text": "RT @blue_dev: Check out this post"},
		"perspective": map[string]any{
			"retweeted": true,
		},
		"legacy": map[string]any{
			"retweeted_status_results": map[string]any{
				"result": innerBlueTweet,
			},
		},
	}

	unifiedCardJSON := `{"component_objects":{"details_1":{"type":"details","data":{"title":{"content":"Unified Card Title"},"subtitle":{"content":"docs.example.org"}}}},"destination_objects":{"dest_1":{"data":{"url_data":{"url":"https://docs.example.org/spec"}}}},"media_entities":{"m1":{"media_url_https":"https://pbs.twimg.com/media/UniCard.jpg","original_info":{"width":1200,"height":800}}}}`
	unifiedCardTweet := map[string]any{
		"__typename": "Tweet",
		"rest_id":    "1890000000000000803",
		"core":       map[string]any{"user_results": map[string]any{"result": govUser}},
		"details": map[string]any{
			"full_text":     "Read the spec https://t.co/uni803",
			"created_at_ms": 1735700200000,
		},
		"url_entities": []any{
			map[string]any{"url": "https://t.co/uni803", "expanded_url": "https://docs.example.org/spec"},
		},
		"card": map[string]any{
			"name": "unified_card",
			"binding_values": []any{
				map[string]any{"key": "unified_card", "value": map[string]any{"string_value": unifiedCardJSON}},
			},
		},
	}

	replyComment := map[string]any{
		"__typename": "Tweet",
		"rest_id":    "1890000000000000810",
		"core":       map[string]any{"user_results": map[string]any{"result": bizUser}},
		"details":    map[string]any{"full_text": "Verified reply", "created_at_ms": 1735700300000},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/1.1/guest/activate.json":
			_ = json.NewEncoder(w).Encode(map[string]any{"guest_token": "gt-badges"})

		case strings.Contains(r.URL.Path, "/GlobalTrendingTimelineLoggedOut"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"global_trending_timeline_logged_out": map[string]any{
						"timeline": map[string]any{
							"instructions": []any{
								map[string]any{
									"__typename": "TimelinePinEntry",
									"entry": map[string]any{
										"entryId": "tweet-pin-801",
										"content": map[string]any{
											"__typename": "TimelineTimelineItem",
											"itemContent": map[string]any{
												"__typename":    "TimelineTweet",
												"tweet_results": map[string]any{"result": pinnedTweet},
											},
										},
									},
								},
								map[string]any{
									"__typename": "TimelineAddEntries",
									"entries": []any{
										map[string]any{
											"entryId": "tweet-rt-802",
											"content": map[string]any{
												"__typename": "TimelineTimelineItem",
												"itemContent": map[string]any{
													"__typename":    "TimelineTweet",
													"tweet_results": map[string]any{"result": legacyRetweetWrapper},
												},
											},
										},
										map[string]any{
											"entryId": "tweet-uc-803",
											"content": map[string]any{
												"__typename": "TimelineTimelineItem",
												"itemContent": map[string]any{
													"__typename":    "TimelineTweet",
													"tweet_results": map[string]any{"result": unifiedCardTweet},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			})

		case strings.Contains(r.URL.Path, "/TweetDetail"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"tweet_result_by_rest_id": map[string]any{"result": pinnedTweet},
					"threaded_conversation_with_injections_v2": map[string]any{
						"instructions": []any{
							map[string]any{
								"__typename": "TimelineAddEntries",
								"entries": []any{
									map[string]any{
										"entryId": "tweet-801",
										"content": map[string]any{
											"itemContent": map[string]any{
												"tweet_results": map[string]any{"result": pinnedTweet},
											},
										},
									},
									map[string]any{
										"entryId": "tweet-810",
										"content": map[string]any{
											"itemContent": map[string]any{
												"tweet_results": map[string]any{"result": replyComment},
											},
										},
									},
								},
							},
						},
					},
				},
			})

		case strings.Contains(r.URL.Path, "/UserByScreenName"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"user_result_by_screen_name": map[string]any{"result": bizUser},
				},
			})

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	inst := openTwitterTestInstance(t, srv.URL)
	ctx := context.Background()

	feed, err := inst.HomeFeed(ctx, "")
	if err != nil {
		t.Fatalf("HomeFeed: %v", err)
	}
	cards := feed.Sections[0].Cards
	if len(cards) != 3 {
		t.Fatalf("cards len = %d, want 3", len(cards))
	}

	// 1. Pinned Business tweet + X Article LinkCard + Government QuotedPost
	c0 := cards[0]
	if !c0.Pinned || c0.AuthorVerified != "business" || !c0.AuthorAvatarSquare {
		t.Fatalf("pinned business card mismatch: pinned=%v verified=%q square=%v", c0.Pinned, c0.AuthorVerified, c0.AuthorAvatarSquare)
	}
	if c0.Social == nil || c0.Social.AuthorVerified != "business" || !c0.Social.AuthorAvatarSquare {
		t.Fatalf("card.Social badge mismatch: %+v", c0.Social)
	}
	if c0.LinkCard == nil || c0.LinkCard.Kind != "article" || c0.LinkCard.Domain != "X 文章" ||
		c0.LinkCard.Title != "Deep Dive & Architecture" || c0.LinkCard.URL != "https://x.com/i/article/99887766" ||
		!strings.Contains(c0.LinkCard.ImageURL, "ArtCover.jpg?name=large") {
		t.Fatalf("X Article LinkCard mismatch: %+v", c0.LinkCard)
	}
	if strings.Contains(c0.Description, "x.com/i/article") {
		t.Fatalf("article self-URL should be stripped from tweet body: %q", c0.Description)
	}
	if c0.Quoted == nil || c0.Quoted.AuthorVerified != "government" || c0.Quoted.AuthorAvatarSquare {
		t.Fatalf("QuotedPost government badge mismatch: %+v", c0.Quoted)
	}

	// 2. Retweet unwrapped from legacy.retweeted_status_results.result + Blue badge + summary_large_image LinkCard
	c1 := cards[1]
	if c1.ID != "1890000000000000802" || c1.RepostedBy != "Curator Alice" || c1.AuthorVerified != "blue" || c1.AuthorAvatarSquare {
		t.Fatalf("unwrapped retweet mismatch: id=%q repostedBy=%q verified=%q square=%v", c1.ID, c1.RepostedBy, c1.AuthorVerified, c1.AuthorAvatarSquare)
	}
	if c1.Social == nil || !c1.Social.Reposted {
		t.Fatalf("unwrapped retweet should preserve outer perspective.retweeted: %+v", c1.Social)
	}
	if c1.LinkCard == nil || c1.LinkCard.Kind != "link" || c1.LinkCard.Title != "Go Tips & Tricks" ||
		c1.LinkCard.Domain != "blog.example.com" || c1.LinkCard.URL != "https://blog.example.com/go-tips" ||
		c1.LinkCard.ImageURL != "https://pbs.twimg.com/card_img/ext802.jpg" {
		t.Fatalf("summary_large_image LinkCard mismatch: %+v", c1.LinkCard)
	}
	if c1.Description != "Check out this post" {
		t.Fatalf("trailing link card URL should be stripped from description, got %q", c1.Description)
	}

	// 3. Government tweet + unified_card LinkCard
	c2 := cards[2]
	if c2.AuthorVerified != "government" || c2.LinkCard == nil || c2.LinkCard.Kind != "link" ||
		c2.LinkCard.Title != "Unified Card Title" || c2.LinkCard.Domain != "docs.example.org" ||
		c2.LinkCard.URL != "https://docs.example.org/spec" || !strings.Contains(c2.LinkCard.ImageURL, "UniCard.jpg?name=large") {
		t.Fatalf("unified_card mismatch: verified=%q linkCard=%+v", c2.AuthorVerified, c2.LinkCard)
	}
	if c2.Description != "Read the spec" {
		t.Fatalf("trailing unified_card URL should be stripped, got %q", c2.Description)
	}

	// 4. Detail + Comments verify clean Author/AuthorHandle & verified badges on WorkDetail.Social and CommentItem
	det, err := inst.Detail(ctx, "1890000000000000801")
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if det.Social == nil || det.Social.AuthorVerified != "business" || !det.Social.AuthorAvatarSquare {
		t.Fatalf("WorkDetail.Social badge mismatch: %+v", det.Social)
	}
	cmPg, err := inst.Comments(ctx, "1890000000000000801", "", "", "")
	if err != nil || len(cmPg.Comments) != 1 {
		t.Fatalf("Comments = %+v, err=%v", cmPg, err)
	}
	cm := cmPg.Comments[0]
	if cm.Author != "Acme Corp" || cm.AuthorHandle != "@acme_corp" || cm.AuthorVerified != "business" || !cm.AuthorAvatarSquare {
		t.Fatalf("CommentItem author/handle/badge mismatch: %+v", cm)
	}

	// 5. UserProfile verified & square avatar
	prof, err := inst.UserProfile(ctx, "acme_corp")
	if err != nil {
		t.Fatalf("UserProfile: %v", err)
	}
	if prof.Verified != "business" || !prof.AvatarSquare {
		t.Fatalf("UserProfile badge mismatch: %+v", prof)
	}
}

func TestTwitterMutationFallbacksMeAndProfileFeeds(t *testing.T) {
	t.Parallel()
	var (
		retweetPrimaryHit  bool
		retweetFallbackHit bool
		unrtPrimaryHit     bool
		unrtFallbackHit    bool
		favFallbackHit     bool
		bmFallbackHit      bool
		sawRepliesQuery    string
		sawRepliesProduct  string
		sawPhotoHits       int
		sawVideoHits       int
		sawLikesUserID     string
		sawLikesFeatures   bool
		sawLikesToggles    bool
		sawMeUserTweets    string
	)

	viewerUser := xWebUser("90077", "me_user", "Me User", false)
	viewerUser["verification"] = map[string]any{"is_blue_verified": true}

	photoTweet1 := xWebPhotoTweet()
	photoTweet1["tweet"].(map[string]any)["rest_id"] = "1890000000000000901"
	photoTweet1["tweet"].(map[string]any)["details"].(map[string]any)["created_at_ms"] = 1735710100000

	videoTweet1 := xWebVideoTweet()
	videoTweet1["rest_id"] = "1890000000000000902"
	videoTweet1["details"].(map[string]any)["created_at_ms"] = 1735710200000

	photoTweet2 := xWebPhotoTweet()
	photoTweet2["tweet"].(map[string]any)["rest_id"] = "1890000000000000903"
	photoTweet2["tweet"].(map[string]any)["details"].(map[string]any)["created_at_ms"] = 1735710050000

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/viewerQuery"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"viewer_v2": map[string]any{
						"user_results": map[string]any{"result": viewerUser},
					},
				},
			})

		case strings.Contains(r.URL.Path, "/UserByScreenName"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"user_result_by_screen_name": map[string]any{"result": viewerUser},
				},
			})

		case strings.Contains(r.URL.Path, "/UserTweets"):
			var vars map[string]any
			_ = json.Unmarshal([]byte(r.URL.Query().Get("variables")), &vars)
			sawMeUserTweets, _ = vars["screenName"].(string)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"user_result_by_screen_name": map[string]any{
						"result": map[string]any{
							"profile_with_replies_timeline_v2": map[string]any{
								"timeline": map[string]any{
									"instructions": []any{
										map[string]any{
											"__typename": "TimelineAddEntries",
											"entries": []any{
												map[string]any{
													"entryId": "tweet-me1",
													"content": map[string]any{
														"itemContent": map[string]any{
															"tweet_results": map[string]any{"result": videoTweet1},
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			})

		case strings.Contains(r.URL.Path, "/SearchByRawQuery"):
			var vars map[string]any
			_ = json.Unmarshal([]byte(r.URL.Query().Get("variables")), &vars)
			sawRepliesQuery, _ = vars["rawQuery"].(string)
			sawRepliesProduct, _ = vars["product"].(string)
			_ = json.NewEncoder(w).Encode(xWebTimelineResponse(
				"search_by_raw_query", "search_timeline",
				[]map[string]any{xWebLongQuotedTextTweet()},
				"",
			))

		case strings.Contains(r.URL.Path, "/UserPhotoTimeline"):
			sawPhotoHits++
			var vars map[string]any
			_ = json.Unmarshal([]byte(r.URL.Query().Get("variables")), &vars)
			cur, _ := vars["cursor"].(string)
			tw := photoTweet1
			nextCur := "ph-cur-2"
			if cur == "ph-cur-2" {
				tw = photoTweet2
				nextCur = ""
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"user_result_by_screen_name": map[string]any{
						"result": map[string]any{
							"profile_user_photo_timeline": map[string]any{
								"timeline": map[string]any{
									"instructions": []any{
										map[string]any{
											"__typename": "TimelineAddEntries",
											"entries": []any{
												map[string]any{
													"entryId": "ph-1",
													"content": map[string]any{
														"itemContent": map[string]any{
															"tweet_results": map[string]any{"result": tw},
														},
													},
												},
												map[string]any{
													"entryId": "cur-bot",
													"content": map[string]any{
														"__typename": "TimelineTimelineCursor",
														"cursorType": "Bottom",
														"value":      nextCur,
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			})

		case strings.Contains(r.URL.Path, "/UserVideoTimeline"):
			sawVideoHits++
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"user_result_by_screen_name": map[string]any{
						"result": map[string]any{
							"profile_user_video_timeline": map[string]any{
								"timeline": map[string]any{
									"instructions": []any{
										map[string]any{
											"__typename": "TimelineAddEntries",
											"entries": []any{
												map[string]any{
													"entryId": "vd-1",
													"content": map[string]any{
														"itemContent": map[string]any{
															"tweet_results": map[string]any{"result": videoTweet1},
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			})

		case strings.Contains(r.URL.Path, "/Likes"):
			var vars map[string]any
			_ = json.Unmarshal([]byte(r.URL.Query().Get("variables")), &vars)
			sawLikesUserID, _ = vars["userId"].(string)
			sawLikesFeatures = strings.Contains(r.URL.Query().Get("features"), `"verified_phone_label_enabled":false`)
			sawLikesToggles = strings.Contains(r.URL.Query().Get("fieldToggles"), `"withArticlePlainText":false`)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"user": map[string]any{
						"result": map[string]any{
							"timeline": map[string]any{
								"timeline": map[string]any{
									"instructions": []any{
										map[string]any{
											"__typename": "TimelineAddEntries",
											"entries": []any{
												map[string]any{
													"entryId": "like-1",
													"content": map[string]any{
														"itemContent": map[string]any{
															"tweet_results": map[string]any{"result": xWebPhotoTweet()},
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			})

		// Primary CreateRetweet returns 404 -> must fallback to x-web CreateRetweet { tweetId }
		case strings.Contains(r.URL.Path, "/mbRO74GrOvSfRcJnlMapnQ/CreateRetweet"):
			retweetPrimaryHit = true
			http.NotFound(w, r)
		case strings.Contains(r.URL.Path, "/lBRHQaQKWQwF0eaGzH209w/CreateRetweet"):
			rawBody, _ := io.ReadAll(r.Body)
			if strings.Contains(string(rawBody), `"tweetId":"1890000000000000902"`) {
				retweetFallbackHit = true
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"create_retweet": map[string]any{}}})

		// Primary DeleteRetweet returns 404 -> must fallback to retweetButtonUnretweetMutation { tweetId }
		case strings.Contains(r.URL.Path, "/ZyZigVsNiFO6v1dEks1eWg/DeleteRetweet"):
			unrtPrimaryHit = true
			http.NotFound(w, r)
		case strings.Contains(r.URL.Path, "/TSIYEnua4u_yleM5nrWzFw/retweetButtonUnretweetMutation"):
			rawBody, _ := io.ReadAll(r.Body)
			if strings.Contains(string(rawBody), `"tweetId":"1890000000000000902"`) {
				unrtFallbackHit = true
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"unretweet": map[string]any{}}})

		// Favorite & Bookmark 404 fallbacks
		case strings.Contains(r.URL.Path, "/gWHQmsY1Atd_XuOoMR2v5A/FavoriteTweet"):
			http.NotFound(w, r)
		case strings.Contains(r.URL.Path, "/lI07N6Otwv1PhnEgXILM7A/FavoriteTweet"):
			rawBody, _ := io.ReadAll(r.Body)
			if strings.Contains(string(rawBody), `"tweet_id":"1890000000000000902"`) {
				favFallbackHit = true
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"favorite_tweet": "Done"}})

		case strings.Contains(r.URL.Path, "/9559L3Eb62SZndMSVHIeNw/BookmarkAdd"):
			http.NotFound(w, r)
		case strings.Contains(r.URL.Path, "/aoDbu3RHznuiSkQ9aNM67Q/CreateBookmark"):
			rawBody, _ := io.ReadAll(r.Body)
			if strings.Contains(string(rawBody), `"tweet_id":"1890000000000000902"`) {
				bmFallbackHit = true
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"tweet_bookmark_put": "Done"}})

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	inst := openTwitterTestInstance(t, srv.URL)
	ctx := context.Background()
	if err := inst.ImportCookie("auth_token=tok_me; ct0=csrf_me"); err != nil {
		t.Fatalf("ImportCookie: %v", err)
	}

	// 1. UserProfile("me") & Kind:"me"
	meProf, err := inst.UserProfile(ctx, "me")
	if err != nil || meProf.ID != "me_user" || meProf.Verified != "blue" || !strings.Contains(meProf.Banner, "profile_banners/90077") || meProf.Posts != 980 {
		t.Fatalf("UserProfile(\"me\") = %+v err=%v", meProf, err)
	}
	mePg, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "me", Page: 1})
	if err != nil || sawMeUserTweets != "me_user" || len(mePg.Cards) != 1 {
		t.Fatalf("BrowseCatalog(kind=me) = %+v sn=%q err=%v", mePg, sawMeUserTweets, err)
	}

	// 2. Profile Replies / Media (parallel photo+video + pagination) / Likes
	repPg, err := inst.BrowseCatalog(ctx, BrowseQuery{Filters: map[string]string{"list": "user_replies:me_user:90077"}, Page: 1})
	if err != nil || sawRepliesQuery != "from:me_user filter:replies" || sawRepliesProduct != "Latest" || len(repPg.Cards) != 1 {
		t.Fatalf("user_replies mismatch: q=%q prod=%q cards=%d err=%v", sawRepliesQuery, sawRepliesProduct, len(repPg.Cards), err)
	}

	medPg1, err := inst.BrowseCatalog(ctx, BrowseQuery{Filters: map[string]string{"list": "user_media:me_user:90077"}, Page: 1})
	if err != nil || len(medPg1.Cards) != 2 || !medPg1.HasMore || medPg1.Cards[0].ID != "1890000000000000902" || medPg1.Cards[1].ID != "1890000000000000901" {
		t.Fatalf("user_media page 1 mismatch (expected sorted desc video then photo): %+v err=%v", medPg1, err)
	}
	medPg2, err := inst.BrowseCatalog(ctx, BrowseQuery{Filters: map[string]string{"list": "user_media:me_user:90077"}, Page: 2})
	if err != nil || len(medPg2.Cards) != 1 || medPg2.Cards[0].ID != "1890000000000000903" || sawPhotoHits != 2 || sawVideoHits != 1 {
		t.Fatalf("user_media page 2 mismatch: %+v ph=%d vd=%d err=%v", medPg2, sawPhotoHits, sawVideoHits, err)
	}

	likesPg, err := inst.BrowseCatalog(ctx, BrowseQuery{Filters: map[string]string{"list": "user_likes:me_user:90077"}, Page: 1})
	if err != nil || len(likesPg.Cards) != 1 || sawLikesUserID != "90077" || !sawLikesFeatures || !sawLikesToggles {
		t.Fatalf("user_likes mismatch: uid=%q feat=%v tog=%v cards=%d err=%v", sawLikesUserID, sawLikesFeatures, sawLikesToggles, len(likesPg.Cards), err)
	}

	// 3. Mutation 404 fallbacks: Repost / Unrepost / Like / Bookmark
	if err := inst.Interact(ctx, "1890000000000000902", InteractRepost, true); err != nil || !retweetPrimaryHit || !retweetFallbackHit {
		t.Fatalf("repost fallback failed: primary=%v fallback=%v err=%v", retweetPrimaryHit, retweetFallbackHit, err)
	}
	if err := inst.Interact(ctx, "1890000000000000902", InteractRepost, false); err != nil || !unrtPrimaryHit || !unrtFallbackHit {
		t.Fatalf("unrepost fallback failed: primary=%v fallback=%v err=%v", unrtPrimaryHit, unrtFallbackHit, err)
	}
	if err := inst.Interact(ctx, "1890000000000000902", InteractLike, true); err != nil || !favFallbackHit {
		t.Fatalf("favorite fallback failed: hit=%v err=%v", favFallbackHit, err)
	}
	if err := inst.Interact(ctx, "1890000000000000902", InteractCollect, true); err != nil || !bmFallbackHit {
		t.Fatalf("bookmark fallback failed: hit=%v err=%v", bmFallbackHit, err)
	}
}

// X shows a guest the same twenty trending posts all day (2026-12-24) and no
// cursor to go on with, so 主页 and 视频 bring in its topic boards and leave
// out what they gave before.
func TestTwitterGuestHomeBringsNewPosts(t *testing.T) {
	t.Parallel()
	posts := func(board string) []map[string]any {
		n := 0
		for _, r := range board {
			n = (n*31 + int(r)) % 9000
		}
		var out []map[string]any
		for i := range 12 {
			tw := xWebVideoTweet()
			tw["rest_id"] = fmt.Sprintf("189%04d0000000%04d", n, i)
			out = append(out, tw)
		}
		return out
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/1.1/guest/activate.json":
			_ = json.NewEncoder(w).Encode(map[string]any{"guest_token": "gt"})
		case strings.Contains(r.URL.Path, "/GlobalTrendingTimelineLoggedOut"):
			_ = json.NewEncoder(w).Encode(xWebTimelineResponse("global_trending_timeline_logged_out", "timeline", posts("trending"), ""))
		case strings.Contains(r.URL.Path, "/GlobalTrendingSearchTimelineLoggedOut"):
			var vars struct{ Tag string }
			_ = json.Unmarshal([]byte(r.URL.Query().Get("variables")), &vars)
			_ = json.NewEncoder(w).Encode(xWebTimelineResponse("global_trending_search_timeline_logged_out", "timeline", posts(vars.Tag), ""))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	for _, kind := range []string{"home", "video"} {
		t.Run(kind, func(t *testing.T) {
			inst := openTwitterTestInstance(t, srv.URL)
			seen := map[string]bool{}
			load := func(page int) BrowsePage {
				t.Helper()
				pg, err := inst.BrowseCatalog(t.Context(), BrowseQuery{Kind: kind, Page: page})
				if err != nil {
					t.Fatal(err)
				}
				return pg
			}
			fresh := func(what string, pg BrowsePage) {
				t.Helper()
				if len(pg.Cards) == 0 {
					t.Fatalf("%s has no posts", what)
				}
				for _, c := range pg.Cards {
					if seen[c.ID] {
						t.Fatalf("%s repeats %s", what, c.ID)
					}
					seen[c.ID] = true
				}
			}
			first := load(1)
			fresh("the first page", first)
			if want := posts("trending")[0]["rest_id"]; first.Cards[0].ID != want {
				t.Errorf("the first post is %s, want trending's %s", first.Cards[0].ID, want)
			}
			fresh("a refresh", load(1))
			pg := load(1)
			fresh("another refresh", pg)
			for page := 2; pg.HasMore; page++ {
				if page > 30 {
					t.Fatal("the list has no end")
				}
				if pg = load(page); len(pg.Cards) == 0 && !pg.HasMore {
					break // the topics left had nothing unseen
				}
				fresh(fmt.Sprintf("page %d", page), pg)
			}
			if len(seen) != 16*12 {
				t.Errorf("gave %d posts, want all of trending's and the topics' %d", len(seen), 16*12)
			}
			if again := load(1); len(again.Cards) == 0 || !again.HasMore {
				t.Errorf("a refresh once everything was seen gives %d posts, more=%v", len(again.Cards), again.HasMore)
			}
		})
	}
}

// X puts "@author" before a reply's words and says where they start in
// display_text_range, as x.com shows them (checked 2026-12-24).
func TestTwitterReplyHidesLeadingMentions(t *testing.T) {
	t.Parallel()
	reply := func(id, text string, start int, more map[string]any) map[string]any {
		tw := map[string]any{
			"__typename": "Tweet", "rest_id": id, "is_translatable": true,
			"core":                  map[string]any{"user_results": map[string]any{"result": xWebUser("42008", "teewhy", "teewhy", false)}},
			"details":               map[string]any{"full_text": text, "display_text_range": []any{start, len([]rune(text))}, "created_at_ms": 1735690000000},
			"reply_to_user_results": map[string]any{"result": map[string]any{"core": map[string]any{"screen_name": "nasa"}}},
		}
		maps.Copy(tw, more)
		return tw
	}
	replies := []map[string]any{
		reply("1890000000000000301", "@nasa it fits. ask @SpaceX too", 6, map[string]any{
			"grok_translated_post_with_availability": map[string]any{"is_available": true, "data": map[string]any{
				"source_language": "en", "translation": "@nasa 很合适。也问问 @SpaceX"}},
			"quoted_tweet_results": map[string]any{"result": xWebPhotoTweet()},
		}),
		reply("1890000000000000302", "@nasa @bob @nasa hello", 11, nil),
		reply("1890000000000000303", "@nasa is who I mean", 0, nil),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/1.1/guest/activate.json":
			_ = json.NewEncoder(w).Encode(map[string]any{"guest_token": "gt"})
		case strings.Contains(r.URL.Path, "/TweetDetail"):
			page := xWebTimelineResponse("thread", "timeline", replies, "")["data"].(map[string]any)["thread"].(map[string]any)["timeline"]
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"threaded_conversation_with_injections_v2": page}})
		case strings.Contains(r.URL.Path, "/translation/service/translateTweet"):
			_ = json.NewEncoder(w).Encode(map[string]any{"translation": "@nasa @bob @nasa 你好", "sourceLanguage": "en"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	inst := openTwitterTestInstance(t, srv.URL)
	pg, err := inst.Comments(t.Context(), "1890000000000000101", "", "", "")
	if err != nil || len(pg.Comments) != 3 {
		t.Fatalf("comments = %+v, err=%v", pg.Comments, err)
	}
	for i, want := range []string{"it fits. ask @SpaceX too", "@nasa hello", "@nasa is who I mean"} {
		c := pg.Comments[i]
		if c.Text != want || c.Card == nil || c.Card.Description != want || c.Card.ReplyTo != "@nasa" {
			t.Errorf("reply %d = %q, card %+v; want %q to @nasa", i, c.Text, c.Card, want)
		}
	}
	first := pg.Comments[0]
	if first.Translation == nil || first.Translation.Text != "很合适。也问问 @SpaceX" {
		t.Errorf("translation = %+v", first.Translation)
	}
	if first.Card != nil && first.Card.Quoted == nil {
		t.Error("the reply lost the post it quotes")
	}
	tr, err := inst.Translate(t.Context(), "1890000000000000302", "zh")
	if err != nil || tr.Text != "@nasa 你好" {
		t.Errorf("Translate = %+v, %v", tr, err)
	}
}
