package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

type mockEmbyRequestLog struct {
	mu                 sync.Mutex
	authHeaders        []string
	tokenHeaders       []string
	lastItemsQuery     url.Values
	favorites          map[string]bool
	played             map[string]bool
	playingEvents      []map[string]any
	progressEvents     []map[string]any
	stoppedEvents      []map[string]any
	playbackInfoBodies []map[string]any
}

func newMockEmbyServer(t *testing.T, prefix string) (*httptest.Server, *mockEmbyRequestLog) {
	t.Helper()
	log := &mockEmbyRequestLog{
		favorites: map[string]bool{"mov_dune": true},
		played:    map[string]bool{"ep_s1e1": true},
	}

	const (
		validUser      = "alice"
		validPass      = "super_secret_pw_99!"
		validPassToken = "tok_emby_pw_88887777"
		validAPIKey    = "apikey_emby_55554444"
		adminUserID    = "u_admin_01"
		guestUserID    = "u_guest_02"
	)

	checkAuth := func(r *http.Request) bool {
		tok := strings.TrimSpace(r.Header.Get("X-Emby-Token"))
		if tok == "" {
			tok = strings.TrimSpace(r.URL.Query().Get("api_key"))
		}
		if tok == "" {
			auth := r.Header.Get("X-Emby-Authorization")
			if idx := strings.Index(auth, `Token="`); idx >= 0 {
				rest := auth[idx+len(`Token="`):]
				if end := strings.IndexByte(rest, '"'); end >= 0 {
					tok = rest[:end]
				}
			}
		}
		return tok == validPassToken || tok == validAPIKey
	}

	movieDune := map[string]any{
		"Id":                  "mov_dune",
		"Name":                "沙丘2",
		"Type":                "Movie",
		"Overview":            "保罗·厄崔迪与弗雷曼人联手展开复仇之战。",
		"ProductionYear":      2024,
		"CommunityRating":     8.6,
		"OfficialRating":      "PG-13",
		"Genres":              []string{"科幻", "冒险"},
		"ProductionLocations": []string{"美国", "加拿大"},
		"ImageTags":           map[string]string{"Primary": "tag_dune_p"},
		"BackdropImageTags":   []string{"tag_dune_b"},
		"RunTimeTicks":        int64(9960 * 10_000_000),
		"ProviderIds":         map[string]string{"Tmdb": "693134"},
		"People": []map[string]any{
			{"Id": "p_dv", "Name": "丹尼斯·维伦纽瓦", "Type": "Director"},
			{"Id": "p_tc", "Name": "提莫西·查拉梅", "Type": "Actor"},
		},
		"UserData": map[string]any{
			"PlaybackPositionTicks": int64(1800 * 10_000_000),
			"PlayedPercentage":      18.1,
			"IsFavorite":            true,
			"Played":                false,
		},
		"MediaSources": []map[string]any{
			{
				"Id":                 "ms_4k",
				"Name":               "4K Remux",
				"Container":          "mkv",
				"Bitrate":            62000000,
				"RunTimeTicks":       int64(9960 * 10_000_000),
				"SupportsDirectPlay": true,
				"MediaStreams": []map[string]any{
					{"Index": 0, "Type": "Video", "Codec": "hevc", "Width": 3840, "Height": 2160, "VideoRangeType": "DOVI", "DisplayTitle": "4K HEVC Dolby Vision"},
					{"Index": 1, "Type": "Audio", "Codec": "truehd", "Language": "eng", "Channels": 8, "DisplayTitle": "英语 TrueHD Atmos 7.1", "IsDefault": true},
					{"Index": 2, "Type": "Audio", "Codec": "aac", "Language": "chi", "Channels": 6, "DisplayTitle": "国语 AAC 5.1"},
					{"Index": 3, "Type": "Subtitle", "Codec": "ass", "Language": "chi", "DisplayTitle": "简体中文 ASS", "IsExternal": true},
					{"Index": 4, "Type": "Subtitle", "Codec": "subrip", "Language": "eng", "DisplayTitle": "English SRT", "IsExternal": true},
					{"Index": 5, "Type": "Subtitle", "Codec": "pgssub", "Language": "chi", "DisplayTitle": "PGS Image Sub"},
				},
			},
			{
				"Id":                 "ms_1080p",
				"Name":               "1080p Web-DL",
				"Container":          "mp4",
				"Bitrate":            12000000,
				"RunTimeTicks":       int64(9960 * 10_000_000),
				"SupportsDirectPlay": true,
				"MediaStreams": []map[string]any{
					{"Index": 0, "Type": "Video", "Codec": "h264", "Width": 1920, "Height": 1080},
					{"Index": 1, "Type": "Audio", "Codec": "aac", "Language": "eng", "Channels": 2, "IsDefault": true},
				},
			},
		},
	}

	movieSparse := map[string]any{
		"Id":             "mov_sparse",
		"Name":           "沙丘",
		"Type":           "Movie",
		"ProductionYear": 2021,
		"ImageTags":      map[string]string{"Primary": "tag_sparse_p"},
		"RunTimeTicks":   int64(9300 * 10_000_000),
		"ProviderIds":    map[string]string{"Tmdb": "438631"},
		"UserData":       map[string]any{"IsFavorite": false, "Played": false},
	}

	seriesFrieren := map[string]any{
		"Id":                 "ser_frieren",
		"Name":               "葬送的芙莉莲",
		"Type":               "Series",
		"Overview":           "打倒魔王之后的勇者一行人的余生故事。",
		"ProductionYear":     2023,
		"CommunityRating":    9.3,
		"Genres":             []string{"动漫", "奇幻"},
		"ImageTags":          map[string]string{"Primary": "tag_frieren_p"},
		"BackdropImageTags":  []string{"tag_frieren_b"},
		"RecursiveItemCount": 3,
		"ProviderIds":        map[string]string{"Tmdb": "209867"},
		"UserData":           map[string]any{"UnplayedItemCount": 2, "IsFavorite": false, "Played": false},
	}

	epS1E1 := map[string]any{
		"Id":                "ep_s1e1",
		"Name":              "冒险的终点",
		"Type":              "Episode",
		"SeriesId":          "ser_frieren",
		"SeriesName":        "葬送的芙莉莲",
		"SeasonId":          "sea_1",
		"SeasonName":        "第 1 季",
		"ParentIndexNumber": 1,
		"IndexNumber":       1,
		"RunTimeTicks":      int64(1500 * 10_000_000),
		"ProviderIds":       map[string]string{"Tmdb": "209867"},
		"ImageTags":         map[string]string{"Thumb": "tag_ep1_t"},
		"UserData":          map[string]any{"Played": true, "PlayedPercentage": 100},
	}
	epS1E3 := map[string]any{
		"Id":                "ep_s1e3",
		"Name":              "杀人魔法",
		"Type":              "Episode",
		"SeriesId":          "ser_frieren",
		"SeriesName":        "葬送的芙莉莲",
		"SeasonId":          "sea_1",
		"SeasonName":        "第 1 季",
		"ParentIndexNumber": 1,
		"IndexNumber":       3,
		"RunTimeTicks":      int64(1440 * 10_000_000),
		"ProviderIds":       map[string]string{"Tmdb": "209867"},
		"ImageTags":         map[string]string{"Thumb": "tag_ep3_t"},
		"UserData": map[string]any{
			"PlaybackPositionTicks": int64(600 * 10_000_000),
			"PlayedPercentage":      41.7,
			"Played":                false,
		},
	}
	epS2E1 := map[string]any{
		"Id":                "ep_s2e1",
		"Name":              "新的旅程",
		"Type":              "Episode",
		"SeriesId":          "ser_frieren",
		"SeriesName":        "葬送的芙莉莲",
		"SeasonId":          "sea_2",
		"SeasonName":        "第 2 季",
		"ParentIndexNumber": 2,
		"IndexNumber":       1,
		"RunTimeTicks":      int64(1440 * 10_000_000),
		"ProviderIds":       map[string]string{"Tmdb": "209867"},
		"ImageTags":         map[string]string{"Thumb": "tag_ep21_t"},
		"UserData":          map[string]any{"Played": false},
	}
	epSp1 := map[string]any{
		"Id":                "ep_sp1",
		"Name":              "特别篇前瞻",
		"Type":              "Episode",
		"SeriesId":          "ser_frieren",
		"SeriesName":        "葬送的芙莉莲",
		"SeasonId":          "sea_0",
		"SeasonName":        "特别篇",
		"ParentIndexNumber": 0,
		"IndexNumber":       1,
		"RunTimeTicks":      int64(900 * 10_000_000),
		"UserData":          map[string]any{"Played": false},
	}

	boxsetSciFi := map[string]any{
		"Id":         "box_scifi",
		"Name":       "沙丘合集",
		"Type":       "BoxSet",
		"ChildCount": 2,
		"ImageTags":  map[string]string{"Primary": "tag_box_p"},
		"UserData":   map[string]any{"IsFavorite": false, "Played": false},
	}

	allItemsByID := map[string]map[string]any{
		"mov_dune":    movieDune,
		"mov_sparse":  movieSparse,
		"ser_frieren": seriesFrieren,
		"ep_s1e1":     epS1E1,
		"ep_s1e3":     epS1E3,
		"ep_s2e1":     epS2E1,
		"ep_sp1":      epSp1,
		"box_scifi":   boxsetSciFi,
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if prefix != "" {
			if !strings.HasPrefix(p, prefix) {
				http.NotFound(w, r)
				return
			}
			p = strings.TrimPrefix(p, prefix)
		} else if strings.HasPrefix(p, "/emby/") {
			// Root-prefix server intentionally returns 404 on /emby/* so fallback is exercised.
			http.NotFound(w, r)
			return
		}

		log.mu.Lock()
		if ah := r.Header.Get("X-Emby-Authorization"); ah != "" {
			log.authHeaders = append(log.authHeaders, ah)
		}
		if th := r.Header.Get("X-Emby-Token"); th != "" {
			log.tokenHeaders = append(log.tokenHeaders, th)
		}
		log.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")

		// Public info endpoint (no auth required)
		if p == "/System/Info/Public" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Id":         "srv_nas_001",
				"ServerName": "HomeNAS",
				"Version":    "4.8.10.0",
			})
			return
		}

		// Password authentication
		if p == "/Users/AuthenticateByName" && r.Method == http.MethodPost {
			var body struct {
				Username string `json:"Username"`
				Pw       string `json:"Pw"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Username != validUser || body.Pw != validPass {
				http.Error(w, "invalid credentials", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"AccessToken": validPassToken,
				"User": map[string]any{
					"Id":   adminUserID,
					"Name": "Alice",
				},
			})
			return
		}

		// All remaining routes require valid token / API key
		if !checkAuth(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}

		switch {
		case p == "/Users":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"Id": guestUserID, "Name": "Guest", "Policy": map[string]any{"IsAdministrator": false, "IsDisabled": false}},
				{"Id": adminUserID, "Name": "Alice", "Policy": map[string]any{"IsAdministrator": true, "IsDisabled": false}},
			})
			return

		case strings.HasSuffix(p, "/Views"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items": []map[string]any{
					{"Id": "lib_movies", "Name": "电影", "CollectionType": "movies"},
					{"Id": "lib_series", "Name": "剧集", "CollectionType": "tvshows"},
					{"Id": "lib_anime", "Name": "动漫", "CollectionType": "tvshows"},
				},
				"TotalRecordCount": 3,
			})
			return

		case p == "/Genres":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items": []map[string]any{
					{"Id": "g_scifi", "Name": "科幻"},
					{"Id": "g_fantasy", "Name": "奇幻"},
				},
				"TotalRecordCount": 2,
			})
			return

		case strings.HasSuffix(p, "/Items/Resume"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items":            []map[string]any{epS1E3, movieDune},
				"TotalRecordCount": 2,
			})
			return

		case p == "/Shows/NextUp":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items":            []map[string]any{epS2E1},
				"TotalRecordCount": 1,
			})
			return

		case strings.HasSuffix(p, "/Items/Latest"):
			parent := r.URL.Query().Get("ParentId")
			switch parent {
			case "lib_movies":
				_ = json.NewEncoder(w).Encode([]map[string]any{movieDune, movieSparse})
			case "lib_series":
				_ = json.NewEncoder(w).Encode([]map[string]any{seriesFrieren})
			case "lib_anime":
				_ = json.NewEncoder(w).Encode([]map[string]any{seriesFrieren})
			default:
				_ = json.NewEncoder(w).Encode([]map[string]any{})
			}
			return

		case p == "/Search/Hints":
			term := r.URL.Query().Get("SearchTerm")
			hints := []map[string]any{}
			if strings.Contains("沙丘2", term) || strings.Contains("沙丘", term) {
				hints = append(hints, map[string]any{
					"ItemId":         "mov_dune",
					"Name":           "沙丘2",
					"Type":           "Movie",
					"ProductionYear": 2024,
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"SearchHints": hints})
			return

		case p == "/Shows/ser_frieren/Seasons":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items": []map[string]any{
					{"Id": "sea_1", "Name": "第 1 季", "IndexNumber": 1},
					{"Id": "sea_2", "Name": "第 2 季", "IndexNumber": 2},
					{"Id": "sea_0", "Name": "特别篇", "IndexNumber": 0},
				},
			})
			return

		case p == "/Shows/ser_frieren/Episodes":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items":            []map[string]any{epS1E1, epS1E3, epS2E1, epSp1},
				"TotalRecordCount": 4,
			})
			return

		case strings.HasPrefix(p, "/Items/") && strings.HasSuffix(p, "/Similar"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items": []map[string]any{movieSparse},
			})
			return

		case strings.HasPrefix(p, "/Items/") && strings.HasSuffix(p, "/PlaybackInfo"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			log.mu.Lock()
			log.playbackInfoBodies = append(log.playbackInfoBodies, body)
			log.mu.Unlock()
			id := strings.TrimSuffix(strings.TrimPrefix(p, "/Items/"), "/PlaybackInfo")
			sources := movieDune["MediaSources"]
			if id == "ep_s1e3" {
				sources = []map[string]any{
					{
						"Id":                 "ms_ep3",
						"Name":               "1080p HEVC",
						"Container":          "mkv",
						"RunTimeTicks":       int64(1440 * 10_000_000),
						"SupportsDirectPlay": true,
						"MediaStreams": []map[string]any{
							{"Index": 0, "Type": "Video", "Codec": "hevc", "Width": 1920, "Height": 1080},
							{"Index": 1, "Type": "Audio", "Codec": "aac", "Language": "jpn", "Channels": 2, "IsDefault": true},
						},
					},
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"PlaySessionId": "ps_session_9001",
				"MediaSources":  sources,
			})
			return

		case strings.Contains(p, "/FavoriteItems/"):
			id := p[strings.LastIndex(p, "/")+1:]
			log.mu.Lock()
			log.favorites[id] = r.Method == http.MethodPost
			log.mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{}`)
			return

		case strings.Contains(p, "/PlayedItems/"):
			id := p[strings.LastIndex(p, "/")+1:]
			log.mu.Lock()
			log.played[id] = r.Method == http.MethodPost
			log.mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{}`)
			return

		case p == "/Sessions/Playing":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			log.mu.Lock()
			log.playingEvents = append(log.playingEvents, body)
			log.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return

		case p == "/Sessions/Playing/Progress":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			log.mu.Lock()
			log.progressEvents = append(log.progressEvents, body)
			log.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return

		case p == "/Sessions/Playing/Stopped":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			log.mu.Lock()
			log.stoppedEvents = append(log.stoppedEvents, body)
			log.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return

		case strings.HasSuffix(p, "/Items"):
			q := r.URL.Query()
			log.mu.Lock()
			log.lastItemsQuery = q
			log.mu.Unlock()

			var pool []map[string]any
			switch {
			case q.Get("IncludeItemTypes") == "BoxSet":
				pool = []map[string]any{boxsetSciFi}
			case q.Get("ParentId") == "box_scifi":
				pool = []map[string]any{movieDune, movieSparse}
			case q.Get("Filters") == "IsFavorite":
				pool = []map[string]any{movieDune}
			case q.Get("SearchTerm") != "":
				term := q.Get("SearchTerm")
				for _, it := range []map[string]any{movieDune, movieSparse, seriesFrieren} {
					if strings.Contains(it["Name"].(string), term) {
						pool = append(pool, it)
					}
				}
			default:
				pool = []map[string]any{movieDune, movieSparse, seriesFrieren}
			}

			// Honor StartIndex / Limit for paging tests
			start := 0
			limit := len(pool)
			if s := q.Get("StartIndex"); s != "" {
				for _, ch := range s {
					if ch >= '0' && ch <= '9' {
						start = start*10 + int(ch-'0')
					}
				}
			}
			if l := q.Get("Limit"); l != "" {
				limit = 0
				for _, ch := range l {
					if ch >= '0' && ch <= '9' {
						limit = limit*10 + int(ch-'0')
					}
				}
			}
			end := start + limit
			if start > len(pool) {
				start = len(pool)
			}
			if end > len(pool) {
				end = len(pool)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items":            pool[start:end],
				"TotalRecordCount": len(pool),
				"StartIndex":       start,
			})
			return

		case strings.Contains(p, "/Items/"):
			id := p[strings.LastIndex(p, "/")+1:]
			it, ok := allItemsByID[id]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(it)
			return
		}

		http.NotFound(w, r)
	}))

	return srv, log
}

func TestEmbyManifestBundleIconAndSeedMarket(t *testing.T) {
	t.Parallel()

	b, ok := BuiltinBundle("emby")
	if !ok {
		t.Fatal("BuiltinBundle(\"emby\") not found")
	}
	var m Manifest
	if err := json.Unmarshal(b.ManifestJSON, &m); err != nil {
		t.Fatalf("unmarshal emby manifest: %v", err)
	}
	if m.ID != "emby" || m.Version != "0.1.3" || m.Name != "MyEmby" || m.Label != "Emby" {
		t.Fatalf("unexpected emby manifest identity: %+v", m)
	}
	if m.Group != GroupVODDrama || m.AccentColor != "#52B54B" {
		t.Fatalf("unexpected emby group/accent: group=%q accent=%q", m.Group, m.AccentColor)
	}
	if !m.Network.AllowConfiguredOrigins || m.Network.ProxyPolicy != "system" {
		t.Fatalf("unexpected emby network policy: %+v", m.Network)
	}
	for _, host := range []string{"api.dandanplay.net", "api.themoviedb.org", "image.tmdb.org"} {
		if !slices.Contains(m.Network.AllowedHosts, host) {
			t.Fatalf("emby manifest missing allowedHost %q: %v", host, m.Network.AllowedHosts)
		}
	}
	for _, capName := range []string{
		CapHome, CapCatalog, CapDetail, CapSearch, CapSuggest,
		CapDanmaku, CapInteract, CapSettings, CapPlayProgress,
	} {
		if !m.HasCapability(capName) {
			t.Fatalf("emby manifest missing capability %q: %v", capName, m.Capabilities)
		}
	}
	for _, f := range []string{"plugin.ts", "api.ts", "danmu.ts", "tmdb.ts", "icon.svg", "icon.png"} {
		if len(b.Files[f]) == 0 {
			t.Fatalf("emby bundle missing %q", f)
		}
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(b.Files["icon.png"]))
	if err != nil {
		t.Fatalf("decode emby icon.png: %v", err)
	}
	if cfg.Width != 128 || cfg.Height != 128 {
		t.Fatalf("emby icon.png size = %dx%d, want 128x128", cfg.Width, cfg.Height)
	}

	// Verify SeedMarketItems includes emby and preinstalledBuiltins does NOT include emby.
	items := SeedMarketItems()
	var embyItem MarketItem
	var found bool
	for _, it := range items {
		if it.ID == "emby" {
			embyItem = it
			found = true
			break
		}
	}
	if !found {
		t.Fatal("SeedMarketItems() missing \"emby\"")
	}
	if !embyItem.Official || embyItem.Name != "MyEmby" || embyItem.Label != "Emby" || embyItem.AccentColor != "#52B54B" {
		t.Fatalf("unexpected emby market item: %+v", embyItem)
	}
	if len(embyItem.IconPNG) == 0 {
		t.Fatal("emby market item IconPNG is empty")
	}
	if _, err := png.DecodeConfig(bytes.NewReader(embyItem.IconPNG)); err != nil {
		t.Fatalf("emby market item IconPNG invalid: %v", err)
	}

	reg, err := NewRegistry(RegistryOptions{PluginsDir: t.TempDir(), ProfileDir: t.TempDir()})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	defer reg.Close()
	if _, preinstalled := reg.Manifest("emby"); preinstalled {
		t.Fatal("emby must NOT be preinstalled in Registry before user installs it from market")
	}
}

func TestEmbyEndToEndWorkflow(t *testing.T) {
	t.Parallel()

	embySrv, embyLog := newMockEmbyServer(t, "/emby")
	defer embySrv.Close()

	// Root-prefix Emby server (no /emby subpath) for API-key auth & prefix fallback verification.
	rootEmbySrv, _ := newMockEmbyServer(t, "")
	defer rootEmbySrv.Close()

	// Mock Dandanplay / danmu_api server
	var danmuFailNext bool
	var danmuMu sync.Mutex
	danmuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		danmuMu.Lock()
		fail := danmuFailNext
		danmuMu.Unlock()
		if fail {
			http.Error(w, "upstream error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v2/search/episodes":
			anime := r.URL.Query().Get("anime")
			if strings.Contains(anime, "芙莉莲") {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"animes": []map[string]any{
						{
							"animeId":    18001,
							"animeTitle": "葬送的芙莉莲",
							"episodes": []map[string]any{
								{"episodeId": 180010003, "episodeTitle": "第3集 杀人魔法"},
							},
						},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"animes": []any{}})
		case "/api/v2/comment/180010003":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"comments": []map[string]any{
					{"cid": 2, "p": "45.0,5,16711680,u2", "m": "前方高能"},
					{"cid": 1, "p": "12.5,1,16777215,u1", "m": "阿乌拉名场面"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer danmuSrv.Close()

	// Mock TMDB server
	tmdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("api_key") != "tmdb_secret_key_777" {
			http.Error(w, "invalid api_key", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/3/movie/438631" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"backdrop_path": "/dune1_backdrop.jpg",
				"overview":      "TMDB 补全简介：保罗前往厄拉科斯星球的传奇序幕。",
				"vote_average":  7.9,
				"credits": map[string]any{
					"crew": []map[string]any{{"name": "丹尼斯·维伦纽瓦", "job": "Director"}},
					"cast": []map[string]any{{"name": "提莫西·查拉梅"}, {"name": "丽贝卡·弗格森"}},
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer tmdbSrv.Close()

	pluginsDir := t.TempDir()
	profileDir := t.TempDir()
	reg, err := NewRegistry(RegistryOptions{
		PluginsDir:     pluginsDir,
		ProfileDir:     profileDir,
		DisableBuiltin: true,
	})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	defer reg.Close()

	bundle, ok := BuiltinBundle("emby")
	if !ok {
		t.Fatal("BuiltinBundle(\"emby\") not found")
	}
	if _, err := reg.Install(bundle); err != nil {
		t.Fatalf("Install(emby): %v", err)
	}

	inst, err := reg.Open("emby")
	if err != nil {
		t.Fatalf("Open(emby): %v", err)
	}
	cfg := inst.(Configurable)
	inter := inst.(Interactor)
	prog := inst.(PlayProgressReporter)
	ctx := context.Background()

	// 1. Unconfigured onboarding state: clean empty responses, no network errors.
	auth0, err := inst.AuthStatus(ctx)
	if err != nil || auth0.SignedIn {
		t.Fatalf("unconfigured AuthStatus = %+v, err=%v", auth0, err)
	}
	ch0, err := inst.Channels(ctx)
	if err != nil || len(ch0) != 1 || ch0[0].ID != "home" {
		t.Fatalf("unconfigured Channels = %+v, err=%v", ch0, err)
	}
	hf0, err := inst.HomeFeed(ctx, "")
	if err != nil || len(hf0.Sections) != 0 {
		t.Fatalf("unconfigured HomeFeed = %+v, err=%v", hf0, err)
	}
	bp0, err := inst.BrowseCatalog(ctx, BrowseQuery{Page: 1})
	if err != nil || len(bp0.Cards) != 0 {
		t.Fatalf("unconfigured BrowseCatalog = %+v, err=%v", bp0, err)
	}
	schema0, err := cfg.SettingsSchema(ctx)
	if err != nil || schema0.StatusTone != "warn" {
		t.Fatalf("unconfigured SettingsSchema tone=%q err=%v", schema0.StatusTone, err)
	}

	// 2. Password login via test_and_save (including stripping trailing slash & auto-probing /emby).
	res, err := cfg.CallAction(ctx, "test_and_save", map[string]string{
		"server_url": embySrv.URL + "/",
		"auth_mode":  "password",
		"username":   "alice",
		"password":   "super_secret_pw_99!",
	})
	if err != nil {
		t.Fatalf("test_and_save(password): %v", err)
	}
	if !res.Reload || !strings.Contains(res.Message, "HomeNAS") {
		t.Fatalf("unexpected test_and_save result: %+v", res)
	}
	auth1, err := inst.AuthStatus(ctx)
	if err != nil || !auth1.SignedIn || auth1.UserID != "u_admin_01" || !strings.Contains(auth1.Nickname, "Alice @ HomeNAS") {
		t.Fatalf("unexpected AuthStatus after login: %+v, err=%v", auth1, err)
	}

	// Verify X-Emby-Authorization header format.
	embyLog.mu.Lock()
	hasDeviceAuth := false
	for _, h := range embyLog.authHeaders {
		if strings.Contains(h, `Client="MyDouyin"`) && strings.Contains(h, `Device="MyDouyin"`) && strings.Contains(h, `DeviceId="`) && strings.Contains(h, `Version="0.1.3"`) {
			hasDeviceAuth = true
			break
		}
	}
	embyLog.mu.Unlock()
	if !hasDeviceAuth {
		t.Fatalf("expected X-Emby-Authorization header with Client/Device/DeviceId/Version, got %v", embyLog.authHeaders)
	}

	// Verify secrets never appear in emby-kv.json or SettingsSchema.Value.
	kvRaw, err := os.ReadFile(filepath.Join(profileDir, "emby-kv.json"))
	if err != nil {
		t.Fatalf("read emby-kv.json: %v", err)
	}
	for _, secret := range []string{"super_secret_pw_99!", "tok_emby_pw_88887777"} {
		if strings.Contains(string(kvRaw), secret) {
			t.Fatalf("secret %q leaked into emby-kv.json", secret)
		}
	}
	secInfo, err := os.Stat(filepath.Join(profileDir, "emby-secrets.json"))
	if err != nil || secInfo.Mode().Perm() != 0o600 {
		t.Fatalf("emby-secrets.json mode err=%v perm=%v", err, secInfo)
	}
	schema1, err := cfg.SettingsSchema(ctx)
	if err != nil || schema1.StatusTone != "ok" {
		t.Fatalf("connected SettingsSchema err=%v tone=%q", err, schema1.StatusTone)
	}
	for _, sec := range schema1.Sections {
		for _, f := range sec.Fields {
			if f.Kind == SettingKindPassword && f.Value != "" {
				t.Fatalf("password field %q leaked Value=%q", f.Key, f.Value)
			}
			if f.Key == "password" && !f.HasSecret {
				t.Fatalf("expected password field HasSecret=true: %+v", f)
			}
		}
	}

	// 3. Transactional failure: bad credentials on another server MUST NOT overwrite working connection or origins.
	if _, err := cfg.CallAction(ctx, "test_and_save", map[string]string{
		"server_url": rootEmbySrv.URL,
		"auth_mode":  "password",
		"username":   "alice",
		"password":   "wrong_password",
	}); err == nil || !strings.Contains(err.Error(), "用户名或密码错误") {
		t.Fatalf("expected readable Chinese auth error, got: %v", err)
	}
	uGood, _ := url.Parse(embySrv.URL)
	uBad, _ := url.Parse(rootEmbySrv.URL)
	if !reg.IsConfiguredOrigin("emby", uGood) {
		t.Fatal("failed test_and_save wiped out previously working configured origin")
	}
	if reg.IsConfiguredOrigin("emby", uBad) {
		t.Fatal("failed test_and_save leaked candidate origin into configuredOrigins")
	}
	authStill, _ := inst.AuthStatus(ctx)
	if !authStill.SignedIn || authStill.UserID != "u_admin_01" {
		t.Fatalf("failed test_and_save broke active connection: %+v", authStill)
	}

	// Re-submitting test_and_save with empty password reuses stored secret cleanly.
	if _, err := cfg.CallAction(ctx, "test_and_save", map[string]string{
		"server_url": embySrv.URL,
		"auth_mode":  "password",
		"username":   "alice",
		"password":   "",
	}); err != nil {
		t.Fatalf("test_and_save with empty password should reuse saved secret: %v", err)
	}

	// 4. Dynamic Channels, HomeFeed shelves, and Library Toggle.
	chs, err := inst.Channels(ctx)
	if err != nil {
		t.Fatalf("Channels: %v", err)
	}
	var chIDs []string
	for _, c := range chs {
		chIDs = append(chIDs, c.ID)
	}
	for _, want := range []string{"home", "lib:lib_movies", "lib:lib_series", "lib:lib_anime", "favorites", "boxsets"} {
		if !slices.Contains(chIDs, want) {
			t.Fatalf("Channels missing %q: got %v", want, chIDs)
		}
	}
	// Verify dynamic /Genres filter populated on movie library channel.
	var hasScifiGenre bool
	for _, c := range chs {
		if c.ID == "lib:lib_movies" {
			for _, fg := range c.Filters {
				if fg.Key == "genre" {
					for _, opt := range fg.Options {
						if opt.Value == "科幻" {
							hasScifiGenre = true
						}
					}
				}
			}
		}
	}
	if !hasScifiGenre {
		t.Fatal("expected dynamic genre '科幻' in lib:lib_movies channel filters")
	}

	hf, err := inst.HomeFeed(ctx, "")
	if err != nil {
		t.Fatalf("HomeFeed: %v", err)
	}
	if len(hf.Sections) < 4 {
		t.Fatalf("expected resume + nextup + latest shelves, got %d sections", len(hf.Sections))
	}
	if hf.Sections[0].Title != "继续观看" || hf.Sections[0].CardAspect != "16:9" {
		t.Fatalf("unexpected resume section: %+v", hf.Sections[0])
	}
	resumeCard := hf.Sections[0].Cards[0]
	if resumeCard.Remarks != "第1季 第3集 杀人魔法 · 42%" || resumeCard.ProgressPercent < 40 || resumeCard.PositionSec != 600 || resumeCard.DurationSec != 1440 {
		t.Fatalf("unexpected resume card fields: %+v", resumeCard)
	}
	if hf.Sections[1].Title != "接下来播放" || hf.Sections[1].CardAspect != "16:9" {
		t.Fatalf("unexpected nextup section: %+v", hf.Sections[1])
	}

	// Hide lib_anime and confirm Channels() & HomeFeed() update dynamically.
	toggleRes, err := cfg.CallAction(ctx, "manage_libraries", map[string]string{
		"id":      "lib_anime",
		"enabled": "false",
	})
	if err != nil || !toggleRes.Reload {
		t.Fatalf("manage_libraries toggle failed: res=%+v err=%v", toggleRes, err)
	}
	chsAfter, err := inst.Channels(ctx)
	if err != nil {
		t.Fatalf("Channels after toggle: %v", err)
	}
	for _, c := range chsAfter {
		if c.ID == "lib:lib_anime" {
			t.Fatal("disabled library lib_anime still present in Channels()")
		}
	}
	hfAfter, err := inst.HomeFeed(ctx, "")
	if err != nil {
		t.Fatalf("HomeFeed after toggle: %v", err)
	}
	for _, s := range hfAfter.Sections {
		if s.ID == "latest:lib_anime" {
			t.Fatal("disabled library lib_anime still present in HomeFeed()")
		}
	}

	// 5. BrowseCatalog filtering, sorting, paging, search & Suggest.
	page1, err := inst.BrowseCatalog(ctx, BrowseQuery{
		Kind:  "lib:lib_movies",
		Sort:  "rating",
		Genre: "科幻",
		Year:  "2024",
		Page:  1,
		Limit: 2,
		Filters: map[string]string{
			"status": "unplayed",
		},
	})
	if err != nil {
		t.Fatalf("BrowseCatalog: %v", err)
	}
	if len(page1.Cards) != 2 || !page1.HasMore {
		t.Fatalf("unexpected page1: len=%d hasMore=%v", len(page1.Cards), page1.HasMore)
	}
	embyLog.mu.Lock()
	lastQ := embyLog.lastItemsQuery
	embyLog.mu.Unlock()
	if lastQ.Get("ParentId") != "lib_movies" || lastQ.Get("SortBy") != "CommunityRating,SortName" ||
		lastQ.Get("IsPlayed") != "false" || lastQ.Get("Genres") != "科幻" || lastQ.Get("Years") != "2024" {
		t.Fatalf("unexpected Emby /Items query params: %v", lastQ)
	}

	searchPage, err := inst.BrowseCatalog(ctx, BrowseQuery{Query: "沙丘", Page: 1, Limit: 10})
	if err != nil || len(searchPage.Cards) < 2 {
		t.Fatalf("search BrowseCatalog failed: len=%d err=%v", len(searchPage.Cards), err)
	}
	sugs, err := inst.Suggest(ctx, "沙丘")
	if err != nil || len(sugs) == 0 || sugs[0].VariantID != "mov_dune" {
		t.Fatalf("Suggest failed: %+v err=%v", sugs, err)
	}

	// 6. Detail, Multi-Season AllEpisodes, Interact & TMDB Fallback Enrichment.
	det, err := inst.Detail(ctx, "mov_dune")
	if err != nil {
		t.Fatalf("Detail(mov_dune): %v", err)
	}
	if det.Card.Score != "8.6" || !strings.Contains(det.Card.PosterURL, "api_key=") || det.Social == nil || !det.Social.Collected {
		t.Fatalf("unexpected mov_dune detail: %+v", det)
	}
	if !slices.Contains(det.Card.MetaItems, "4K") || !slices.Contains(det.Card.MetaItems, "DoVi") || !slices.Contains(det.Card.MetaItems, "HEVC") {
		t.Fatalf("expected 4K/DoVi/HEVC badges in meta_items: %v", det.Card.MetaItems)
	}
	if len(det.Variants) == 0 || len(det.Tags) == 0 {
		t.Fatalf("expected Similar variants and clickable tags: variants=%d tags=%d", len(det.Variants), len(det.Tags))
	}

	// Multi-season Series episodes with Track grouping
	eps, err := inst.AllEpisodes(ctx, "ser_frieren")
	if err != nil {
		t.Fatalf("AllEpisodes(ser_frieren): %v", err)
	}
	if len(eps) != 4 {
		t.Fatalf("expected 4 episodes across seasons, got %d", len(eps))
	}
	if eps[0].Track != "第 1 季" || !eps[0].Watched || eps[0].Title != "第1季 第1集 冒险的终点" || eps[0].Key != "S01E01" {
		t.Fatalf("unexpected S1E1 episode: %+v", eps[0])
	}
	if eps[1].Track != "第 1 季" || eps[1].PositionSec != 600 || eps[1].ProgressPercent < 40 {
		t.Fatalf("unexpected S1E3 episode: %+v", eps[1])
	}
	if eps[2].Title != "第2季 第1集 新的旅程" || eps[3].Title != "特别篇 第1集 特别篇前瞻" {
		t.Fatalf("season 2 and special titles = %q, %q", eps[2].Title, eps[3].Title)
	}
	if eps[2].Track != "第 2 季" || eps[3].Track != "特别篇" {
		t.Fatalf("expected 第 2 季 and 特别篇 tracks, got %q and %q", eps[2].Track, eps[3].Track)
	}
	epPage, err := inst.Episodes(ctx, "ser_frieren", 1, 2)
	if err != nil || len(epPage.Episodes) != 2 || epPage.TotalCount != 4 || !epPage.HasMore {
		t.Fatalf("Episodes paging unexpected: %+v err=%v", epPage, err)
	}
	epResolve, err := inst.ResolveEpisode(ctx, "ep_s1e3")
	if err != nil || epResolve.PrevEpisodeToken != "ep_s1e1" || epResolve.NextEpisodeToken != "ep_s2e1" || epResolve.DisplayName != "葬送的芙莉莲 第1季 第3集 杀人魔法" {
		t.Fatalf("ResolveEpisode prev/next unexpected: %+v err=%v", epResolve, err)
	}

	// BoxSet browsing & person filter
	boxPage, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "boxsets", Page: 1, Limit: 10})
	if err != nil || len(boxPage.Cards) != 1 || boxPage.Cards[0].ID != "box_scifi" {
		t.Fatalf("BrowseCatalog(boxsets) unexpected: %+v err=%v", boxPage, err)
	}
	boxEps, err := inst.AllEpisodes(ctx, "box_scifi")
	if err != nil || len(boxEps) != 2 {
		t.Fatalf("AllEpisodes(box_scifi) unexpected: len=%d err=%v", len(boxEps), err)
	}
	if _, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "person:p_dv", Page: 1, Limit: 10}); err != nil {
		t.Fatalf("BrowseCatalog(person:p_dv): %v", err)
	}
	embyLog.mu.Lock()
	personParam := embyLog.lastItemsQuery.Get("PersonIds")
	embyLog.mu.Unlock()
	if personParam != "p_dv" {
		t.Fatalf("expected PersonIds=p_dv, got %q", personParam)
	}

	// Interact: collect + watched
	if err := inter.Interact(ctx, "mov_dune", InteractCollect, false); err != nil {
		t.Fatalf("Interact(collect=false): %v", err)
	}
	if err := inter.Interact(ctx, "mov_dune", InteractWatched, true); err != nil {
		t.Fatalf("Interact(watched=true): %v", err)
	}
	embyLog.mu.Lock()
	favState := embyLog.favorites["mov_dune"]
	playedState := embyLog.played["mov_dune"]
	embyLog.mu.Unlock()
	if favState || !playedState {
		t.Fatalf("expected mov_dune favorite=false played=true, got fav=%v played=%v", favState, playedState)
	}

	// TMDB enrichment on sparse movie (missing backdrop, overview, cast, rating)
	detSparseBefore, err := inst.Detail(ctx, "mov_sparse")
	if err != nil {
		t.Fatalf("Detail(mov_sparse) before TMDB: %v", err)
	}
	if detSparseBefore.Card.BackdropURL != "" || detSparseBefore.Description != "" {
		t.Fatalf("expected sparse native metadata before TMDB key, got backdrop=%q desc=%q", detSparseBefore.Card.BackdropURL, detSparseBefore.Description)
	}
	if _, err := cfg.CallAction(ctx, "set_tmdb_key", map[string]string{
		"tmdb_key":      "tmdb_secret_key_777",
		"tmdb_api_base": tmdbSrv.URL,
	}); err != nil {
		t.Fatalf("set_tmdb_key: %v", err)
	}
	detSparseAfter, err := inst.Detail(ctx, "mov_sparse")
	if err != nil {
		t.Fatalf("Detail(mov_sparse) after TMDB: %v", err)
	}
	if detSparseAfter.Card.BackdropURL != "https://image.tmdb.org/t/p/w1280/dune1_backdrop.jpg" ||
		!strings.Contains(detSparseAfter.Description, "TMDB 补全简介") ||
		detSparseAfter.Card.Score != "7.9" ||
		!slices.Contains(detSparseAfter.Card.Directors, "丹尼斯·维伦纽瓦") ||
		!slices.Contains(detSparseAfter.Card.Actors, "丽贝卡·弗格森") {
		t.Fatalf("TMDB enrichment did not populate missing fields: %+v", detSparseAfter)
	}
	kvAfterTmdb, _ := os.ReadFile(filepath.Join(profileDir, "emby-kv.json"))
	if strings.Contains(string(kvAfterTmdb), "tmdb_secret_key_777") {
		t.Fatal("tmdb_key leaked into emby-kv.json")
	}

	// 7. Multi-version Playback, External Subtitles, Multi-Audio & Strategy Switching.
	stream, err := inst.ResolvePlayable(ctx, "mov_dune", "")
	if err != nil {
		t.Fatalf("ResolvePlayable(mov_dune): %v", err)
	}
	if stream.URLKind != "mkv" || !strings.Contains(stream.StreamURL, "/Videos/mov_dune/stream.mkv") || !strings.Contains(stream.StreamURL, "MediaSourceId=ms_4k") {
		t.Fatalf("expected 4K DirectPlay MKV stream first, got kind=%q url=%q", stream.URLKind, stream.StreamURL)
	}
	if stream.ResumePositionSec != 1800 || stream.DurationSec != 9960 || stream.PlaySessionID != "ps_session_9001" || stream.MediaSourceID != "ms_4k" {
		t.Fatalf("unexpected playback session/resume metadata: %+v", stream)
	}
	if len(stream.Lines) < 4 {
		t.Fatalf("expected 2 DirectPlay + 2 HLS fallback lines, got %d: %+v", len(stream.Lines), stream.Lines)
	}
	// #1441: what the server transcodes is told from what it only sends.
	if stream.Transcoded {
		t.Fatal("DirectPlay is marked transcoded")
	}
	for _, l := range stream.Lines {
		if l.Transcoded != (l.URLKind == "hls") {
			t.Fatalf("line %q kind %q transcoded=%v", l.Label, l.URLKind, l.Transcoded)
		}
	}
	for _, tr := range stream.AudioTracks {
		if !tr.Transcoded {
			t.Fatalf("audio track %q is a transcode, not marked", tr.Label)
		}
	}
	// Verify text subtitles only (ASS + SRT, PGS filtered out) and zh-Hans default match.
	if len(stream.Subtitles) != 2 {
		t.Fatalf("expected 2 text subtitles (ASS+SRT), got %d: %+v", len(stream.Subtitles), stream.Subtitles)
	}
	if stream.Subtitles[0].Format != "ass" || !stream.Subtitles[0].Default || !strings.Contains(stream.Subtitles[0].URL, "/Subtitles/3/Stream.ass") {
		t.Fatalf("unexpected primary subtitle: %+v", stream.Subtitles[0])
	}
	if stream.Subtitles[1].Format != "srt" || stream.Subtitles[1].Default || !strings.Contains(stream.Subtitles[1].URL, "/Subtitles/4/Stream.srt") {
		t.Fatalf("unexpected secondary subtitle: %+v", stream.Subtitles[1])
	}
	// Verify multi-audio tracks (Chinese track index 2 selected by default for audio_lang="zh")
	if len(stream.AudioTracks) != 2 {
		t.Fatalf("expected 2 audio tracks, got %d: %+v", len(stream.AudioTracks), stream.AudioTracks)
	}
	if !stream.AudioTracks[1].Default || stream.AudioTracks[1].Index != 2 {
		t.Fatalf("expected Chinese audio track index 2 to be default: %+v", stream.AudioTracks)
	}
	if film, err := inst.AllEpisodes(ctx, "mov_dune"); err != nil || len(film) != 1 || film[0].Title != "正片" {
		t.Fatalf("a film's only episode = %+v err=%v, want 正片", film, err)
	}
	// Audio track override via preferredProviderID "audio:1"
	audioOverrideStream, err := inst.ResolvePlayable(ctx, "mov_dune", "audio:1")
	if err != nil {
		t.Fatalf("ResolvePlayable(audio:1): %v", err)
	}
	if audioOverrideStream.URLKind != "hls" || !audioOverrideStream.Transcoded || !strings.Contains(audioOverrideStream.StreamURL, "AudioStreamIndex=1") {
		t.Fatalf("expected HLS with AudioStreamIndex=1, got kind=%q url=%q", audioOverrideStream.URLKind, audioOverrideStream.StreamURL)
	}

	// Switch to transcode_first + 8Mbps + sub_lang=off
	_, _ = cfg.CallAction(ctx, "set_play_strategy", map[string]string{"value": "transcode_first"})
	_, _ = cfg.CallAction(ctx, "set_max_bitrate", map[string]string{"value": "8000000"})
	_, _ = cfg.CallAction(ctx, "set_sub_lang", map[string]string{"value": "off"})
	transcodeStream, err := inst.ResolvePlayable(ctx, "mov_dune", "")
	if err != nil {
		t.Fatalf("ResolvePlayable(transcode_first): %v", err)
	}
	if transcodeStream.URLKind != "hls" || !transcodeStream.Transcoded || !strings.Contains(transcodeStream.StreamURL, "/Videos/mov_dune/master.m3u8") || !strings.Contains(transcodeStream.StreamURL, "MaxStreamingBitrate=8000000") {
		t.Fatalf("expected HLS 8Mbps transcode stream first, got kind=%q url=%q", transcodeStream.URLKind, transcodeStream.StreamURL)
	}
	if stream.SubtitleLang != "zh-Hans" || transcodeStream.SubtitleLang != "off" {
		t.Fatalf("subtitle languages = %q, %q; want 默认字幕语言 zh-Hans, then off", stream.SubtitleLang, transcodeStream.SubtitleLang)
	}
	for _, sub := range transcodeStream.Subtitles {
		if sub.Default {
			t.Fatalf("expected no default subtitle when sub_lang=off: %+v", transcodeStream.Subtitles)
		}
	}

	// 8. Dandanplay / danmu_api matching + silent fallback
	if _, err := cfg.CallAction(ctx, "set_danmu_api", map[string]string{"value": danmuSrv.URL}); err != nil {
		t.Fatalf("set_danmu_api: %v", err)
	}
	dms, err := inst.Danmaku(ctx, DanmakuRequest{EpisodeID: "ep_s1e3"})
	if err != nil {
		t.Fatalf("Danmaku(ep_s1e3): %v", err)
	}
	if len(dms) != 2 {
		t.Fatalf("expected 2 danmaku items, got %d: %+v", len(dms), dms)
	}
	if dms[0].TimeMs != 12500 || dms[0].Mode != 1 || dms[0].Color != 16777215 || dms[0].Text != "阿乌拉名场面" {
		t.Fatalf("unexpected danmaku[0]: %+v", dms[0])
	}
	if dms[1].TimeMs != 45000 || dms[1].Mode != 5 || dms[1].Color != 16711680 || dms[1].Text != "前方高能" {
		t.Fatalf("unexpected danmaku[1]: %+v", dms[1])
	}
	danmuMu.Lock()
	danmuFailNext = true
	danmuMu.Unlock()
	if dmsErrFallback, err := inst.Danmaku(ctx, DanmakuRequest{EpisodeID: "ep_s1e3"}); err != nil || len(dmsErrFallback) != 0 {
		t.Fatalf("danmu upstream error should silently return empty list, got len=%d err=%v", len(dmsErrFallback), err)
	}
	danmuMu.Lock()
	danmuFailNext = false
	danmuMu.Unlock()
	if _, err := cfg.CallAction(ctx, "set_danmu_enabled", map[string]string{"value": "false"}); err != nil {
		t.Fatalf("set_danmu_enabled(false): %v", err)
	}
	if dmsDisabled, err := inst.Danmaku(ctx, DanmakuRequest{EpisodeID: "ep_s1e3"}); err != nil || len(dmsDisabled) != 0 {
		t.Fatalf("danmu disabled should return empty list, got len=%d err=%v", len(dmsDisabled), err)
	}

	// 9. ReportPlayProgress writeback (start, progress, pause, stop <92%, stop >=92% auto-played)
	if err := prog.ReportPlayProgress(ctx, PlayProgressEvent{
		Event: PlayEventStart, EpisodeID: "ep_s1e3", MediaSourceID: "ms_ep3", PlaySessionID: "ps_session_9001", PositionSec: 10, DurationSec: 1440,
	}); err != nil {
		t.Fatalf("ReportPlayProgress(start): %v", err)
	}
	if err := prog.ReportPlayProgress(ctx, PlayProgressEvent{
		Event: PlayEventPause, EpisodeID: "ep_s1e3", MediaSourceID: "ms_ep3", PlaySessionID: "ps_session_9001", PositionSec: 720.5, DurationSec: 1440, Paused: true,
	}); err != nil {
		t.Fatalf("ReportPlayProgress(pause): %v", err)
	}
	if err := prog.ReportPlayProgress(ctx, PlayProgressEvent{
		Event: PlayEventStop, EpisodeID: "ep_s1e3", MediaSourceID: "ms_ep3", PlaySessionID: "ps_session_9001", PositionSec: 720, DurationSec: 1440,
	}); err != nil {
		t.Fatalf("ReportPlayProgress(stop 50%%): %v", err)
	}
	embyLog.mu.Lock()
	ep3PlayedHalf := embyLog.played["ep_s1e3"]
	embyLog.mu.Unlock()
	if ep3PlayedHalf {
		t.Fatal("stop at 50% progress must NOT mark ep_s1e3 as Played")
	}
	if err := prog.ReportPlayProgress(ctx, PlayProgressEvent{
		Event: PlayEventStop, EpisodeID: "ep_s1e3", MediaSourceID: "ms_ep3", PlaySessionID: "ps_session_9001", PositionSec: 1380, DurationSec: 1440,
	}); err != nil {
		t.Fatalf("ReportPlayProgress(stop 95%%): %v", err)
	}

	embyLog.mu.Lock()
	if len(embyLog.playingEvents) != 1 || int64(embyLog.playingEvents[0]["PositionTicks"].(float64)) != 100_000_000 {
		t.Fatalf("unexpected Playing events: %+v", embyLog.playingEvents)
	}
	if len(embyLog.progressEvents) != 1 || int64(embyLog.progressEvents[0]["PositionTicks"].(float64)) != 7_205_000_000 || embyLog.progressEvents[0]["IsPaused"] != true {
		t.Fatalf("unexpected Progress events: %+v", embyLog.progressEvents)
	}
	if len(embyLog.stoppedEvents) != 2 || int64(embyLog.stoppedEvents[1]["PositionTicks"].(float64)) != 13_800_000_000 {
		t.Fatalf("unexpected Stopped events: %+v", embyLog.stoppedEvents)
	}
	ep3Played := embyLog.played["ep_s1e3"]
	embyLog.mu.Unlock()
	if !ep3Played {
		t.Fatal("expected stop at >=92% progress to mark ep_s1e3 as Played via /PlayedItems")
	}

	// 10. Root-prefix Emby server + API Key mode login via per-field staged actions (auto-prepending http://).
	if _, err := cfg.CallAction(ctx, "set_server_url", map[string]string{"value": strings.TrimPrefix(rootEmbySrv.URL, "http://")}); err != nil {
		t.Fatalf("set_server_url: %v", err)
	}
	if _, err := cfg.CallAction(ctx, "set_auth_mode", map[string]string{"value": "apikey"}); err != nil {
		t.Fatalf("set_auth_mode: %v", err)
	}
	if _, err := cfg.CallAction(ctx, "set_api_key", map[string]string{"value": "bad_key_000"}); err != nil {
		t.Fatalf("set_api_key(bad): %v", err)
	}
	if _, err := cfg.CallAction(ctx, "test_and_save", nil); err == nil || !strings.Contains(err.Error(), "API 密钥无效") {
		t.Fatalf("expected invalid API key Chinese error, got: %v", err)
	}
	if _, err := cfg.CallAction(ctx, "set_api_key", map[string]string{"value": "apikey_emby_55554444"}); err != nil {
		t.Fatalf("set_api_key(good): %v", err)
	}
	apiRes, err := cfg.CallAction(ctx, "test_and_save", nil)
	if err != nil || !apiRes.Reload {
		t.Fatalf("test_and_save(staged apikey on root-prefix server): res=%+v err=%v", apiRes, err)
	}
	authAPI, err := inst.AuthStatus(ctx)
	if err != nil || !authAPI.SignedIn || authAPI.UserID != "u_admin_01" {
		t.Fatalf("API key auth should select admin user Alice (u_admin_01), got %+v err=%v", authAPI, err)
	}
	// Explicit api_user_id selection
	if _, err := cfg.CallAction(ctx, "test_and_save", map[string]string{
		"server_url":  rootEmbySrv.URL,
		"auth_mode":   "apikey",
		"api_user_id": "u_guest_02",
	}); err != nil {
		t.Fatalf("test_and_save(explicit api_user_id): %v", err)
	}
	authGuest, _ := inst.AuthStatus(ctx)
	if !authGuest.SignedIn || authGuest.UserID != "u_guest_02" {
		t.Fatalf("expected explicit guest user u_guest_02, got %+v", authGuest)
	}

	// Unreachable server failure must preserve existing working connection.
	deadSrv := httptest.NewServer(http.NotFoundHandler())
	deadURL := deadSrv.URL
	deadSrv.Close()
	if _, err := cfg.CallAction(ctx, "test_and_save", map[string]string{
		"server_url": deadURL,
		"auth_mode":  "apikey",
		"api_key":    "apikey_emby_55554444",
	}); err == nil {
		t.Fatal("expected unreachable server test_and_save to fail")
	}
	authAfterDead, _ := inst.AuthStatus(ctx)
	if !authAfterDead.SignedIn || authAfterDead.UserID != "u_guest_02" {
		t.Fatalf("unreachable server failure corrupted active connection: %+v", authAfterDead)
	}

	// Disconnect / Logout cleans credentials & active origin
	if err := inst.Logout(ctx); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	authFinal, _ := inst.AuthStatus(ctx)
	if authFinal.SignedIn {
		t.Fatalf("expected SignedIn=false after Logout: %+v", authFinal)
	}
	if reg.IsConfiguredOrigin("emby", uBad) {
		t.Fatal("expected Emby origin to be cleared after Logout")
	}
}

// openTestEmby installs the bundled Emby plugin and signs it in to serverURL.
func openTestEmby(t *testing.T, serverURL string, opts RegistryOptions) Instance {
	t.Helper()
	opts.PluginsDir, opts.ProfileDir, opts.DisableBuiltin = t.TempDir(), t.TempDir(), true
	reg, err := NewRegistry(opts)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	t.Cleanup(func() { reg.Close() })
	bundle, ok := BuiltinBundle("emby")
	if !ok {
		t.Fatal("BuiltinBundle(\"emby\") not found")
	}
	if _, err := reg.Install(bundle); err != nil {
		t.Fatalf("Install(emby): %v", err)
	}
	inst, err := reg.Open("emby")
	if err != nil {
		t.Fatalf("Open(emby): %v", err)
	}
	if _, err := inst.(Configurable).CallAction(context.Background(), "test_and_save", map[string]string{
		"server_url": serverURL, "auth_mode": "password", "username": "alice", "password": "super_secret_pw_99!",
	}); err != nil {
		t.Fatalf("test_and_save: %v", err)
	}
	return inst
}

// An episode card lists its whole series, or itself alone when the series can't
// be read or doesn't list it: the card must still play (#1358).
func TestEmbyEpisodeCardListsSeriesOrItself(t *testing.T) {
	t.Parallel()
	series := []string{"ep_s1e1", "ep_s1e3", "ep_s2e1", "ep_sp1"}
	for _, tc := range []struct {
		name, card string
		replace    map[string]string // path suffix -> body, "" for HTTP 500
		want       []string
	}{
		{name: "season 2", card: "ep_s2e1", want: series},
		{name: "series unreadable", card: "ep_s2e1", replace: map[string]string{"/Items/ser_frieren": ""}, want: []string{"ep_s2e1"}},
		{name: "episodes unreadable", card: "ep_s2e1", replace: map[string]string{"/ser_frieren/Episodes": ""}, want: []string{"ep_s2e1"}},
		{name: "not in the list", card: "ep_s2e1", replace: map[string]string{
			"/ser_frieren/Episodes": `{"Items":[{"Id":"ep_s1e1","Type":"Episode","IndexNumber":1}]}`,
		}, want: []string{"ep_s2e1"}},
		{name: "no SeriesId", card: "ep_orphan", replace: map[string]string{
			"/Items/ep_orphan": `{"Id":"ep_orphan","Name":"孤集","Type":"Episode","IndexNumber":7}`,
		}, want: []string{"ep_orphan"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mock, _ := newMockEmbyServer(t, "/emby")
			defer mock.Close()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				for suffix, body := range tc.replace {
					if strings.HasSuffix(r.URL.Path, suffix) {
						if body == "" {
							http.Error(w, "boom", http.StatusInternalServerError)
							return
						}
						_, _ = io.WriteString(w, body)
						return
					}
				}
				mock.Config.Handler.ServeHTTP(w, r)
			}))
			defer srv.Close()
			inst := openTestEmby(t, srv.URL, RegistryOptions{})
			eps, err := inst.AllEpisodes(context.Background(), tc.card)
			if err != nil {
				t.Fatalf("AllEpisodes(%s): %v", tc.card, err)
			}
			var got []string
			for _, ep := range eps {
				got = append(got, ep.Token)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("AllEpisodes(%s) = %v, want %v", tc.card, got, tc.want)
			}
		})
	}
}

// A card says what sort of work it is by its Type and genres, in either
// language; an episode by its series'. content_kind stays what it was (#1352).
func TestEmbyKindLabels(t *testing.T) {
	t.Parallel()
	mock, _ := newMockEmbyServer(t, "/emby")
	defer mock.Close()
	latest := `[
		{"Id":"a","Name":"漫长","Type":"Series","Genres":["剧情"]},
		{"Id":"b","Name":"沧元图","Type":"Series","Genres":["动画","奇幻"]},
		{"Id":"c","Name":"Frieren","Type":"Series","Genres":["Animation"]},
		{"Id":"d","Name":"奔跑吧","Type":"Series","Genres":["Reality"]},
		{"Id":"e","Name":"蓝色星球","Type":"Series","Genres":["Documentary"]},
		{"Id":"f","Name":"沙丘2","Type":"Movie","Genres":["科幻"]},
		{"Id":"g","Name":"哪吒","Type":"Movie","Genres":["Animation","Family"]},
		{"Id":"h","Name":"舒马赫1994","Type":"Movie","Genres":["纪录片","运动"]},
		{"Id":"i","Name":"无类型","Type":"Movie"},
		{"Id":"j","Name":"沙丘合集","Type":"BoxSet","Genres":["动画"]},
		{"Id":"k","Name":"家庭录像","Type":"Video"},
		{"Id":"l","Name":"第 1 集","Type":"Episode","SeriesId":"gone","SeriesName":"查不到的剧","ParentIndexNumber":1,"IndexNumber":1}
	]`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/Items/Latest") {
			_, _ = io.WriteString(w, latest)
			return
		}
		mock.Config.Handler.ServeHTTP(w, r)
	}))
	defer srv.Close()
	inst := openTestEmby(t, srv.URL, RegistryOptions{})
	hf, err := inst.HomeFeed(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if c := hf.Sections[0].Cards[0]; c.ID != "ep_s1e3" || c.KindLabel != "动漫" || c.ContentKind != ContentKindEpisode {
		t.Fatalf("继续观看 card = %q kind %q label %q, want ep_s1e3 episode 动漫", c.ID, c.ContentKind, c.KindLabel)
	}
	got := map[string]string{}
	for _, c := range hf.Sections[len(hf.Sections)-1].Cards {
		got[c.ID] = c.KindLabel
	}
	for id, want := range map[string]string{
		"a": "电视剧", "b": "动漫", "c": "动漫", "d": "综艺", "e": "纪录片", "f": "电影", "g": "动画电影",
		"h": "纪录片", "i": "电影", "j": "合集", "k": "", "l": "电视剧",
	} {
		if got[id] != want {
			t.Errorf("%s = %q, want %q", id, got[id], want)
		}
	}
	det, err := inst.Detail(context.Background(), "ep_s2e1")
	if err != nil || det.Card.KindLabel != "动漫" || det.Card.ContentKind != ContentKindEpisode {
		t.Fatalf("episode detail kind %q label %q err=%v", det.Card.ContentKind, det.Card.KindLabel, err)
	}
}

// A line says what its version is instead of the file's name, leaves out what
// the server does not say, and stays apart from a version like it (#1353).
func TestEmbyLineLabels(t *testing.T) {
	t.Parallel()
	const (
		uhd = `"Size":15354598195,"MediaStreams":[{"Type":"Video","Codec":"hevc","Width":3840,"Height":2160,"VideoRange":"HDR"},
			{"Type":"Audio","Codec":"aac","Channels":2},{"Type":"Audio","Codec":"eac3","Channels":6,"DisplayTitle":"EAC3 5.1 Atmos","IsDefault":true}]`
		fhd = `"MediaStreams":[{"Type":"Video","Codec":"h264","Width":1920,"Height":800}]`
	)
	for _, tc := range []struct {
		name, sources string
		want          []string
	}{
		{"specs", `{"Id":"a","Name":"漫长的季节.2023.S01E01.第1集","Container":"mkv",` + uhd + `},
			{"Id":"b","Container":"mkv","Size":33608155136,"MediaStreams":[{"Type":"Video","Codec":"hevc","Width":3840,"Height":2160},{"Type":"Audio","Codec":"pcm_s16le","Channels":2}]}`,
			[]string{"原片直连 · 4K HDR HEVC · EAC3 5.1 Atmos · 14.3G", "原片直连 · 4K HEVC · PCM 2.0 · 31.3G", "服务器转码 · 1080p", "服务器转码 · 720p"}},
		{"alike", `{"Id":"a","Name":"A",` + fhd + `},{"Id":"b","Name":"B",` + fhd + `}`,
			[]string{"原片直连 · 1080p H.264 · 片源 1", "原片直连 · 1080p H.264 · 片源 2", "服务器转码 · 1080p", "服务器转码 · 720p"}},
		{"nothing known", `{"Id":"a","Name":"长文件名.mkv","Container":"mkv"},{"Id":"b","Name":"另一个长文件名"}`,
			[]string{"原片直连 · MKV", "原片直连 · 片源 2", "服务器转码 · 1080p", "服务器转码 · 720p"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mock, _ := newMockEmbyServer(t, "/emby")
			defer mock.Close()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/PlaybackInfo") {
					_, _ = io.WriteString(w, `{"PlaySessionId":"p","MediaSources":[`+tc.sources+`]}`)
					return
				}
				mock.Config.Handler.ServeHTTP(w, r)
			}))
			defer srv.Close()
			stream, err := openTestEmby(t, srv.URL, RegistryOptions{}).ResolvePlayable(context.Background(), "mov_dune", "")
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, l := range stream.Lines {
				got = append(got, l.Label)
			}
			if !slices.Equal(got, tc.want) || stream.Label != tc.want[0] {
				t.Fatalf("lines = %q playing %q, want %q", got, stream.Label, tc.want)
			}
		})
	}
}
