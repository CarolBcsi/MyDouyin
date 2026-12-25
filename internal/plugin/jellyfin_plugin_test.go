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
	"sync/atomic"
	"testing"
)

type mockJellyfinOptions struct {
	prefix              string // "" or "/jellyfin"
	version             string // default "10.10.6"
	legacyRoutesOnly    bool   // true => 404 on 10.9+ routes, serve /Users/{id}/...
	quickConnectEnabled bool
}

type mockJellyfinRequestLog struct {
	mu                 sync.Mutex
	paths              []string
	authHeaders        []string
	tokenHeaders       []string
	lastItemsQuery     url.Values
	favorites          map[string]bool
	played             map[string]bool
	favoritePaths      []string
	playedPaths        []string
	playingEvents      []map[string]any
	progressEvents     []map[string]any
	stoppedEvents      []map[string]any
	playbackInfoBodies []map[string]any
	qcApproved         atomic.Bool
}

func newMockJellyfinServer(t *testing.T, opts mockJellyfinOptions) (*httptest.Server, *mockJellyfinRequestLog) {
	t.Helper()
	if opts.version == "" {
		if opts.legacyRoutesOnly {
			opts.version = "10.8.13"
		} else {
			opts.version = "10.10.6"
		}
	}

	log := &mockJellyfinRequestLog{
		favorites: map[string]bool{"mov_dune": true},
		played:    map[string]bool{"ep_s1e1": true},
	}

	const (
		validUser      = "alice"
		validPass      = "jf_secret_pw_99!"
		validPassToken = "tok_jf_pw_88887777"
		validQCToken   = "tok_jf_qc_66665555"
		validAPIKey    = "apikey_jf_55554444"
		validQCSecret  = "qc_secret_opaque_xyz987"
		validQCCode    = "482916"
		adminUserID    = "u_admin_01"
		guestUserID    = "u_guest_02"
	)

	extractToken := func(r *http.Request) string {
		if tok := strings.TrimSpace(r.Header.Get("X-Emby-Token")); tok != "" {
			return tok
		}
		if tok := strings.TrimSpace(r.URL.Query().Get("api_key")); tok != "" {
			return tok
		}
		auth := r.Header.Get("Authorization")
		if idx := strings.Index(auth, `Token="`); idx >= 0 {
			rest := auth[idx+len(`Token="`):]
			if end := strings.IndexByte(rest, '"'); end >= 0 {
				return rest[:end]
			}
		}
		return ""
	}

	checkAuth := func(r *http.Request) bool {
		tok := extractToken(r)
		return tok == validPassToken || tok == validAPIKey || tok == validQCToken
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
				"ETag":               "etag_4k_01",
				"Bitrate":            62000000,
				"RunTimeTicks":       int64(9960 * 10_000_000),
				"SupportsDirectPlay": true,
				"MediaStreams": []map[string]any{
					{"Index": 0, "Type": "Video", "Codec": "hevc", "Width": 3840, "Height": 2160, "VideoRangeType": "DOVI", "DisplayTitle": "4K HEVC Dolby Vision"},
					{"Index": 1, "Type": "Audio", "Codec": "truehd", "Language": "eng", "Channels": 8, "DisplayTitle": "英语 TrueHD Atmos 7.1", "IsDefault": true},
					{"Index": 2, "Type": "Audio", "Codec": "aac", "Language": "chi", "Channels": 6, "DisplayTitle": "国语 AAC 5.1"},
					{"Index": 3, "Type": "Subtitle", "Codec": "ass", "Language": "chi", "DisplayTitle": "简体中文 ASS", "IsExternal": true, "DeliveryUrl": "/Videos/mov_dune/ms_4k/Subtitles/3/0/Stream.ass"},
					{"Index": 4, "Type": "Subtitle", "Codec": "subrip", "Language": "eng", "DisplayTitle": "English SRT", "IsExternal": true},
					{"Index": 5, "Type": "Subtitle", "Codec": "ssa", "Language": "jpn", "DisplayTitle": "Japanese SSA", "IsExternal": true, "DeliveryUrl": "https://evil.example/sub.ssa"},
					{"Index": 6, "Type": "Subtitle", "Codec": "webvtt", "Language": "fre", "DisplayTitle": "French VTT", "IsExternal": true},
					{"Index": 7, "Type": "Subtitle", "Codec": "pgssub", "Language": "chi", "DisplayTitle": "PGS Image Sub"},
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
		"RecursiveItemCount": 4,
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

	writeViews := func(w http.ResponseWriter) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Items": []map[string]any{
				{"Id": "lib_movies", "Name": "电影", "CollectionType": "movies"},
				{"Id": "lib_series", "Name": "剧集", "CollectionType": "tvshows"},
				{"Id": "lib_anime", "Name": "动漫", "CollectionType": "tvshows"},
				{"Id": "lib_music", "Name": "音乐", "CollectionType": "music"},
			},
			"TotalRecordCount": 3,
		})
	}

	writeResume := func(w http.ResponseWriter) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Items":            []map[string]any{epS1E3, movieDune},
			"TotalRecordCount": 2,
		})
	}

	writeLatest := func(w http.ResponseWriter, r *http.Request) {
		parent := r.URL.Query().Get("ParentId")
		switch parent {
		case "lib_movies":
			_ = json.NewEncoder(w).Encode([]map[string]any{movieDune, movieSparse})
		case "lib_series", "lib_anime":
			_ = json.NewEncoder(w).Encode([]map[string]any{seriesFrieren})
		default:
			_ = json.NewEncoder(w).Encode([]map[string]any{})
		}
	}

	writeItemsList := func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		log.mu.Lock()
		log.lastItemsQuery = q
		log.mu.Unlock()

		var pool []map[string]any
		switch {
		case q.Get("Ids") != "":
			for _, id := range strings.Split(q.Get("Ids"), ",") {
				if it, ok := allItemsByID[strings.TrimSpace(id)]; ok {
					pool = append(pool, it)
				}
			}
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
	}

	writeSingleItem := func(w http.ResponseWriter, id string) {
		it, ok := allItemsByID[id]
		if !ok {
			http.NotFound(w, nil)
			return
		}
		_ = json.NewEncoder(w).Encode(it)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawPath := r.URL.Path
		log.mu.Lock()
		log.paths = append(log.paths, rawPath)
		if ah := r.Header.Get("Authorization"); ah != "" {
			log.authHeaders = append(log.authHeaders, ah)
		}
		if th := r.Header.Get("X-Emby-Token"); th != "" {
			log.tokenHeaders = append(log.tokenHeaders, th)
		}
		log.mu.Unlock()

		p := rawPath
		if opts.prefix != "" {
			if !strings.HasPrefix(p, opts.prefix) {
				http.NotFound(w, r)
				return
			}
			p = strings.TrimPrefix(p, opts.prefix)
		}

		w.Header().Set("Content-Type", "application/json")

		// Public endpoints (no auth required)
		if p == "/System/Info/Public" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Id":         "srv_jf_001",
				"ServerName": "HomeJellyfin",
				"Version":    opts.version,
			})
			return
		}

		if p == "/QuickConnect/Enabled" && r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(opts.quickConnectEnabled)
			return
		}

		if p == "/QuickConnect/Initiate" {
			if want := map[bool]string{true: http.MethodGet, false: http.MethodPost}[opts.legacyRoutesOnly]; r.Method != want {
				w.WriteHeader(http.StatusMethodNotAllowed) // 10.8 has only the GET
				return
			}
			if !opts.quickConnectEnabled {
				http.Error(w, "quick connect disabled", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Secret":        validQCSecret,
				"Code":          validQCCode,
				"Authenticated": false,
			})
			return
		}

		if p == "/Users/AuthenticateWithQuickConnect" && r.Method == http.MethodPost {
			var body struct {
				Secret string `json:"Secret"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Secret != validQCSecret || !log.qcApproved.Load() {
				http.Error(w, "not authorized yet", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"AccessToken": validQCToken,
				"User": map[string]any{
					"Id":   adminUserID,
					"Name": "Alice",
				},
			})
			return
		}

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

		if !checkAuth(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}

		// Modern Jellyfin 10.9+ user routes
		if !opts.legacyRoutesOnly {
			switch {
			case p == "/UserViews" && r.URL.Query().Get("userId") != "":
				writeViews(w)
				return
			case p == "/UserItems/Resume" && r.URL.Query().Get("userId") != "":
				writeResume(w)
				return
			case p == "/Items/Latest" && r.URL.Query().Get("userId") != "":
				writeLatest(w, r)
				return
			case p == "/Items" && r.URL.Query().Get("userId") != "":
				writeItemsList(w, r)
				return
			case strings.HasPrefix(p, "/UserFavoriteItems/") && r.URL.Query().Get("userId") != "":
				id := strings.TrimPrefix(p, "/UserFavoriteItems/")
				log.mu.Lock()
				log.favorites[id] = r.Method == http.MethodPost
				log.favoritePaths = append(log.favoritePaths, p)
				log.mu.Unlock()
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `{}`)
				return
			case strings.HasPrefix(p, "/UserPlayedItems/") && r.URL.Query().Get("userId") != "":
				id := strings.TrimPrefix(p, "/UserPlayedItems/")
				log.mu.Lock()
				log.played[id] = r.Method == http.MethodPost
				log.playedPaths = append(log.playedPaths, p)
				log.mu.Unlock()
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `{}`)
				return
			case strings.HasPrefix(p, "/Items/") && !strings.Contains(strings.TrimPrefix(p, "/Items/"), "/") && r.URL.Query().Get("userId") != "":
				id := strings.TrimPrefix(p, "/Items/")
				writeSingleItem(w, id)
				return
			}
		} else {
			// Legacy Jellyfin 10.8 routes
			switch {
			case strings.HasPrefix(p, "/Users/") && strings.HasSuffix(p, "/Views"):
				writeViews(w)
				return
			case strings.HasPrefix(p, "/Users/") && strings.HasSuffix(p, "/Items/Resume"):
				writeResume(w)
				return
			case strings.HasPrefix(p, "/Users/") && strings.HasSuffix(p, "/Items/Latest"):
				writeLatest(w, r)
				return
			case strings.HasPrefix(p, "/Users/") && strings.HasSuffix(p, "/Items"):
				writeItemsList(w, r)
				return
			case strings.HasPrefix(p, "/Users/") && strings.Contains(p, "/FavoriteItems/"):
				id := p[strings.LastIndex(p, "/")+1:]
				log.mu.Lock()
				log.favorites[id] = r.Method == http.MethodPost
				log.favoritePaths = append(log.favoritePaths, p)
				log.mu.Unlock()
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `{}`)
				return
			case strings.HasPrefix(p, "/Users/") && strings.Contains(p, "/PlayedItems/"):
				id := p[strings.LastIndex(p, "/")+1:]
				log.mu.Lock()
				log.played[id] = r.Method == http.MethodPost
				log.playedPaths = append(log.playedPaths, p)
				log.mu.Unlock()
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `{}`)
				return
			case strings.HasPrefix(p, "/Users/") && strings.Contains(p, "/Items/"):
				id := p[strings.LastIndex(p, "/")+1:]
				writeSingleItem(w, id)
				return
			}
		}

		// Shared routes (both 10.8 and 10.9+)
		switch {
		case p == "/Users":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"Id": guestUserID, "Name": "Guest", "Policy": map[string]any{"IsAdministrator": false, "IsDisabled": false}},
				{"Id": adminUserID, "Name": "Alice", "Policy": map[string]any{"IsAdministrator": true, "IsDisabled": false}},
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

		case p == "/Shows/NextUp":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Items":            []map[string]any{epS2E1},
				"TotalRecordCount": 1,
			})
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
				"PlaySessionId": "ps_jf_9001",
				"MediaSources":  sources,
			})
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
		}

		http.NotFound(w, r)
	}))

	return srv, log
}

func openTestJellyfin(t *testing.T, serverURL string, opts RegistryOptions) Instance {
	t.Helper()
	opts.PluginsDir, opts.ProfileDir, opts.DisableBuiltin = t.TempDir(), t.TempDir(), true
	reg, err := NewRegistry(opts)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	t.Cleanup(func() { reg.Close() })
	bundle, ok := BuiltinBundle("jellyfin")
	if !ok {
		t.Fatal("BuiltinBundle(\"jellyfin\") not found")
	}
	if _, err := reg.Install(bundle); err != nil {
		t.Fatalf("Install(jellyfin): %v", err)
	}
	inst, err := reg.Open("jellyfin")
	if err != nil {
		t.Fatalf("Open(jellyfin): %v", err)
	}
	if _, err := inst.(Configurable).CallAction(context.Background(), "test_and_save", map[string]string{
		"server_url": serverURL, "auth_mode": "password", "username": "alice", "password": "jf_secret_pw_99!",
	}); err != nil {
		t.Fatalf("test_and_save: %v", err)
	}
	return inst
}

func TestJellyfinManifestBundleIconAndSeedMarket(t *testing.T) {
	t.Parallel()

	b, ok := BuiltinBundle("jellyfin")
	if !ok {
		t.Fatal("BuiltinBundle(\"jellyfin\") not found")
	}
	var m Manifest
	if err := json.Unmarshal(b.ManifestJSON, &m); err != nil {
		t.Fatalf("unmarshal jellyfin manifest: %v", err)
	}
	if m.ID != "jellyfin" || m.Version != "0.1.2" || m.Name != "MyJellyfin" || m.Label != "Jellyfin" {
		t.Fatalf("unexpected jellyfin manifest identity: %+v", m)
	}
	if !slices.Equal(m.Aliases, []string{"jellyfin", "myjellyfin", "jf"}) {
		t.Fatalf("unexpected jellyfin aliases: %v", m.Aliases)
	}
	if m.Group != GroupVODDrama || m.AccentColor != "#00A4DC" {
		t.Fatalf("unexpected jellyfin group/accent: group=%q accent=%q", m.Group, m.AccentColor)
	}
	if !m.Network.AllowConfiguredOrigins || m.Network.ProxyPolicy != "system" {
		t.Fatalf("unexpected jellyfin network policy: %+v", m.Network)
	}
	for _, host := range []string{"api.dandanplay.net", "api.themoviedb.org", "image.tmdb.org"} {
		if !slices.Contains(m.Network.AllowedHosts, host) {
			t.Fatalf("jellyfin manifest missing allowedHost %q: %v", host, m.Network.AllowedHosts)
		}
	}
	for _, capName := range []string{
		CapHome, CapCatalog, CapDetail, CapSearch, CapSuggest,
		CapDanmaku, CapInteract, CapSettings, CapPlayProgress,
	} {
		if !m.HasCapability(capName) {
			t.Fatalf("jellyfin manifest missing capability %q: %v", capName, m.Capabilities)
		}
	}
	for _, f := range []string{"plugin.ts", "api.ts", "danmu.ts", "tmdb.ts", "icon.svg", "icon.png"} {
		if len(b.Files[f]) == 0 {
			t.Fatalf("jellyfin bundle missing %q", f)
		}
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(b.Files["icon.png"]))
	if err != nil {
		t.Fatalf("decode jellyfin icon.png: %v", err)
	}
	if cfg.Width != 128 || cfg.Height != 128 {
		t.Fatalf("jellyfin icon.png size = %dx%d, want 128x128", cfg.Width, cfg.Height)
	}

	items := SeedMarketItems()
	var jfItem MarketItem
	var found bool
	for _, it := range items {
		if it.ID == "jellyfin" {
			jfItem = it
			found = true
			break
		}
	}
	if !found {
		t.Fatal("SeedMarketItems() missing \"jellyfin\"")
	}
	if !jfItem.Official || jfItem.Name != "MyJellyfin" || jfItem.Label != "Jellyfin" || jfItem.LabelEn != "Jellyfin" || jfItem.AccentColor != "#00A4DC" {
		t.Fatalf("unexpected jellyfin market item: %+v", jfItem)
	}
	if !strings.HasSuffix(jfItem.DownloadURL, "/jellyfin-0.1.2.mdp") {
		t.Fatalf("unexpected jellyfin DownloadURL: %q", jfItem.DownloadURL)
	}
	if len(jfItem.IconPNG) == 0 {
		t.Fatal("jellyfin market item IconPNG is empty")
	}
	if _, err := png.DecodeConfig(bytes.NewReader(jfItem.IconPNG)); err != nil {
		t.Fatalf("jellyfin market item IconPNG invalid: %v", err)
	}

	reg, err := NewRegistry(RegistryOptions{PluginsDir: t.TempDir(), ProfileDir: t.TempDir()})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	defer reg.Close()
	if _, preinstalled := reg.Manifest("jellyfin"); preinstalled {
		t.Fatal("jellyfin must NOT be preinstalled in Registry before user installs it from market")
	}
}

func TestJellyfinEndToEndWorkflow(t *testing.T) {
	t.Parallel()

	// Modern Jellyfin 10.10.6 on root path.
	jfSrv, jfLog := newMockJellyfinServer(t, mockJellyfinOptions{prefix: "", version: "10.10.6"})
	defer jfSrv.Close()

	// Reverse-proxied Jellyfin under /jellyfin subpath for subpath probing & API-key auth verification.
	subpathSrv, subpathLog := newMockJellyfinServer(t, mockJellyfinOptions{prefix: "/jellyfin", version: "10.11.0"})
	defer subpathSrv.Close()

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

	bundle, ok := BuiltinBundle("jellyfin")
	if !ok {
		t.Fatal("BuiltinBundle(\"jellyfin\") not found")
	}
	if _, err := reg.Install(bundle); err != nil {
		t.Fatalf("Install(jellyfin): %v", err)
	}

	inst, err := reg.Open("jellyfin")
	if err != nil {
		t.Fatalf("Open(jellyfin): %v", err)
	}
	cfg := inst.(Configurable)
	inter := inst.(Interactor)
	prog := inst.(PlayProgressReporter)
	ctx := context.Background()

	// 1. Unconfigured onboarding state.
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

	// 2. Password login via test_and_save.
	res, err := cfg.CallAction(ctx, "test_and_save", map[string]string{
		"server_url": jfSrv.URL + "/",
		"auth_mode":  "password",
		"username":   "alice",
		"password":   "jf_secret_pw_99!",
	})
	if err != nil {
		t.Fatalf("test_and_save(password): %v", err)
	}
	if !res.Reload || !strings.Contains(res.Message, "HomeJellyfin") {
		t.Fatalf("unexpected test_and_save result: %+v", res)
	}
	auth1, err := inst.AuthStatus(ctx)
	if err != nil || !auth1.SignedIn || auth1.UserID != "u_admin_01" || !strings.Contains(auth1.Nickname, "Alice @ HomeJellyfin") {
		t.Fatalf("unexpected AuthStatus after login: %+v, err=%v", auth1, err)
	}

	// Verify canonical Jellyfin Authorization header AND X-Emby-Token, and verify /emby was NEVER probed.
	jfLog.mu.Lock()
	hasCanonicalAuth := false
	for _, h := range jfLog.authHeaders {
		if strings.HasPrefix(h, `MediaBrowser `) &&
			strings.Contains(h, `Client="MyDouyin"`) &&
			strings.Contains(h, `Device="MyDouyin"`) &&
			strings.Contains(h, `DeviceId="`) &&
			strings.Contains(h, `Version="0.1.2"`) &&
			strings.Contains(h, `Token="tok_jf_pw_88887777"`) {
			hasCanonicalAuth = true
			break
		}
	}
	hasCompatToken := slices.Contains(jfLog.tokenHeaders, "tok_jf_pw_88887777")
	probedEmby := slices.ContainsFunc(jfLog.paths, func(p string) bool { return strings.Contains(strings.ToLower(p), "/emby") })
	usedModernViews := slices.Contains(jfLog.paths, "/UserViews")
	jfLog.mu.Unlock()
	if !hasCanonicalAuth {
		t.Fatalf("expected canonical Authorization: MediaBrowser ... header with Token, got %v", jfLog.authHeaders)
	}
	if !hasCompatToken {
		t.Fatalf("expected X-Emby-Token compatibility header, got %v", jfLog.tokenHeaders)
	}
	if probedEmby {
		t.Fatalf("Jellyfin plugin must NEVER probe /emby paths: %v", jfLog.paths)
	}
	if !usedModernViews {
		t.Fatalf("expected Jellyfin 10.10 to use /UserViews, got paths %v", jfLog.paths)
	}

	// Verify secrets never appear in jellyfin-kv.json or SettingsSchema.Value.
	kvRaw, err := os.ReadFile(filepath.Join(profileDir, "jellyfin-kv.json"))
	if err != nil {
		t.Fatalf("read jellyfin-kv.json: %v", err)
	}
	for _, secret := range []string{"jf_secret_pw_99!", "tok_jf_pw_88887777"} {
		if strings.Contains(string(kvRaw), secret) {
			t.Fatalf("secret %q leaked into jellyfin-kv.json", secret)
		}
	}
	secInfo, err := os.Stat(filepath.Join(profileDir, "jellyfin-secrets.json"))
	if err != nil || secInfo.Mode().Perm() != 0o600 {
		t.Fatalf("jellyfin-secrets.json mode err=%v perm=%v", err, secInfo)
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

	// 3. Transactional failure must preserve active connection & configured origins.
	if _, err := cfg.CallAction(ctx, "test_and_save", map[string]string{
		"server_url": subpathSrv.URL,
		"auth_mode":  "password",
		"username":   "alice",
		"password":   "wrong_password",
	}); err == nil || !strings.Contains(err.Error(), "用户名或密码错误") {
		t.Fatalf("expected readable Chinese auth error, got: %v", err)
	}
	uGood, _ := url.Parse(jfSrv.URL)
	uBad, _ := url.Parse(subpathSrv.URL)
	if !reg.IsConfiguredOrigin("jellyfin", uGood) {
		t.Fatal("failed test_and_save wiped out previously working configured origin")
	}
	if reg.IsConfiguredOrigin("jellyfin", uBad) {
		t.Fatal("failed test_and_save leaked candidate origin into configuredOrigins")
	}

	// 4. Dynamic Channels, HomeFeed shelves, and Library Toggle/Refresh.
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
	if slices.Contains(chIDs, "lib:lib_music") {
		t.Fatalf("Channels list the music library, which can't be played: %v", chIDs)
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
	if resumeCard.Remarks != "第1季 第3集 杀人魔法 · 42%" || resumeCard.PositionSec != 600 || resumeCard.DurationSec != 1440 {
		t.Fatalf("unexpected resume card: %+v", resumeCard)
	}

	// Hide lib_anime and refresh libraries.
	if toggleRes, err := cfg.CallAction(ctx, "manage_libraries", map[string]string{"id": "lib_anime", "enabled": "false"}); err != nil || !toggleRes.Reload {
		t.Fatalf("manage_libraries toggle failed: res=%+v err=%v", toggleRes, err)
	}
	if refreshRes, err := cfg.CallAction(ctx, "manage_libraries", map[string]string{"action": "refresh"}); err != nil || !refreshRes.Reload {
		t.Fatalf("manage_libraries refresh failed: res=%+v err=%v", refreshRes, err)
	}
	chsAfter, _ := inst.Channels(ctx)
	for _, c := range chsAfter {
		if c.ID == "lib:lib_anime" {
			t.Fatal("disabled library lib_anime reappeared after refresh")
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
	if err != nil || len(page1.Cards) != 2 || !page1.HasMore {
		t.Fatalf("BrowseCatalog unexpected: len=%d hasMore=%v err=%v", len(page1.Cards), page1.HasMore, err)
	}
	jfLog.mu.Lock()
	lastQ := jfLog.lastItemsQuery
	jfLog.mu.Unlock()
	if lastQ.Get("userId") != "u_admin_01" || lastQ.Get("ParentId") != "lib_movies" || lastQ.Get("SortBy") != "CommunityRating,SortName" ||
		lastQ.Get("IsPlayed") != "false" || lastQ.Get("Genres") != "科幻" || lastQ.Get("Years") != "2024" {
		t.Fatalf("unexpected Jellyfin 10.9+ /Items query params: %v", lastQ)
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
		t.Fatalf("expected 4K/DoVi/HEVC in meta_items: %v", det.Card.MetaItems)
	}

	eps, err := inst.AllEpisodes(ctx, "ser_frieren")
	if err != nil || len(eps) != 4 {
		t.Fatalf("AllEpisodes(ser_frieren): len=%d err=%v", len(eps), err)
	}
	if eps[0].Track != "第 1 季" || !eps[0].Watched || eps[0].Key != "S01E01" {
		t.Fatalf("unexpected S1E1: %+v", eps[0])
	}
	if eps[2].Track != "第 2 季" || eps[3].Track != "特别篇" {
		t.Fatalf("unexpected tracks: %q, %q", eps[2].Track, eps[3].Track)
	}
	epResolve, err := inst.ResolveEpisode(ctx, "ep_s1e3")
	if err != nil || epResolve.PrevEpisodeToken != "ep_s1e1" || epResolve.NextEpisodeToken != "ep_s2e1" {
		t.Fatalf("ResolveEpisode prev/next unexpected: %+v err=%v", epResolve, err)
	}

	// Interact: collect + watched (verify modern 10.9+ endpoints used!)
	if err := inter.Interact(ctx, "mov_dune", InteractCollect, false); err != nil {
		t.Fatalf("Interact(collect=false): %v", err)
	}
	if err := inter.Interact(ctx, "mov_dune", InteractWatched, true); err != nil {
		t.Fatalf("Interact(watched=true): %v", err)
	}
	jfLog.mu.Lock()
	favState := jfLog.favorites["mov_dune"]
	playedState := jfLog.played["mov_dune"]
	favPaths := slices.Clone(jfLog.favoritePaths)
	playedPaths := slices.Clone(jfLog.playedPaths)
	jfLog.mu.Unlock()
	if favState || !playedState {
		t.Fatalf("expected mov_dune favorite=false played=true, got fav=%v played=%v", favState, playedState)
	}
	if !slices.Contains(favPaths, "/UserFavoriteItems/mov_dune") || !slices.Contains(playedPaths, "/UserPlayedItems/mov_dune") {
		t.Fatalf("expected modern 10.9+ interact paths, got fav=%v played=%v", favPaths, playedPaths)
	}

	// TMDB enrichment on sparse movie
	if _, err := cfg.CallAction(ctx, "set_tmdb_key", map[string]string{
		"tmdb_key":      "tmdb_secret_key_777",
		"tmdb_api_base": tmdbSrv.URL,
	}); err != nil {
		t.Fatalf("set_tmdb_key: %v", err)
	}
	detSparse, err := inst.Detail(ctx, "mov_sparse")
	if err != nil {
		t.Fatalf("Detail(mov_sparse) after TMDB: %v", err)
	}
	if detSparse.Card.BackdropURL != "https://image.tmdb.org/t/p/w1280/dune1_backdrop.jpg" ||
		!strings.Contains(detSparse.Description, "TMDB 补全简介") ||
		detSparse.Card.Score != "7.9" {
		t.Fatalf("TMDB enrichment failed: %+v", detSparse)
	}

	// 7. Playback: DirectPlay with Static=true & Tag=ETag, DeliveryUrl & fallback subtitles (srt/ass/ssa/vtt), audio switch, transcode_first.
	stream, err := inst.ResolvePlayable(ctx, "mov_dune", "")
	if err != nil {
		t.Fatalf("ResolvePlayable(mov_dune): %v", err)
	}
	if stream.URLKind != "mkv" || stream.Transcoded ||
		!strings.Contains(stream.StreamURL, "/Videos/mov_dune/stream.mkv") ||
		!strings.Contains(stream.StreamURL, "Static=true") ||
		!strings.Contains(stream.StreamURL, "MediaSourceId=ms_4k") ||
		!strings.Contains(stream.StreamURL, "Tag=etag_4k_01") {
		t.Fatalf("unexpected DirectPlay stream: kind=%q transcoded=%v url=%q", stream.URLKind, stream.Transcoded, stream.StreamURL)
	}
	if stream.SubtitleLang != "zh-Hans" {
		t.Fatalf("expected SubtitleLang=zh-Hans, got %q", stream.SubtitleLang)
	}
	// Subtitles: index 3 (ASS via DeliveryUrl), 4 (SRT fallback), 5 (SSA foreign DeliveryUrl -> fallback), 6 (VTT fallback); index 7 (PGS) filtered out.
	if len(stream.Subtitles) != 4 {
		t.Fatalf("expected 4 text subtitles (ass/srt/ssa/vtt), got %d: %+v", len(stream.Subtitles), stream.Subtitles)
	}
	if !stream.Subtitles[0].Default || !strings.Contains(stream.Subtitles[0].URL, "/Videos/mov_dune/ms_4k/Subtitles/3/0/Stream.ass") || !strings.Contains(stream.Subtitles[0].URL, "api_key=") {
		t.Fatalf("expected DeliveryUrl ASS subtitle with api_key and default=true: %+v", stream.Subtitles[0])
	}
	if stream.Subtitles[1].Default || !strings.Contains(stream.Subtitles[1].URL, "/Videos/mov_dune/ms_4k/Subtitles/4/Stream.srt") {
		t.Fatalf("expected fallback SRT subtitle: %+v", stream.Subtitles[1])
	}
	if stream.Subtitles[2].Format != "ssa" || strings.Contains(stream.Subtitles[2].URL, "evil.example") || !strings.Contains(stream.Subtitles[2].URL, "/Videos/mov_dune/ms_4k/Subtitles/5/Stream.ssa") {
		t.Fatalf("expected foreign DeliveryUrl to fall back to server SSA URL without leaking token: %+v", stream.Subtitles[2])
	}
	if stream.Subtitles[3].Format != "vtt" || !strings.Contains(stream.Subtitles[3].URL, "/Videos/mov_dune/ms_4k/Subtitles/6/Stream.vtt") {
		t.Fatalf("expected fallback VTT subtitle: %+v", stream.Subtitles[3])
	}

	// Audio track override via preferredProviderID "audio:1"
	audioStream, err := inst.ResolvePlayable(ctx, "mov_dune", "audio:1")
	if err != nil || audioStream.URLKind != "hls" || !audioStream.Transcoded || !strings.Contains(audioStream.StreamURL, "AudioStreamIndex=1") {
		t.Fatalf("unexpected audio:1 stream: %+v err=%v", audioStream, err)
	}

	// Switch to transcode_first + 8Mbps + sub_lang=off
	_, _ = cfg.CallAction(ctx, "set_play_strategy", map[string]string{"value": "transcode_first"})
	_, _ = cfg.CallAction(ctx, "set_max_bitrate", map[string]string{"value": "8000000"})
	_, _ = cfg.CallAction(ctx, "set_sub_lang", map[string]string{"value": "off"})
	txStream, err := inst.ResolvePlayable(ctx, "mov_dune", "")
	if err != nil || txStream.URLKind != "hls" || !txStream.Transcoded || !strings.Contains(txStream.StreamURL, "VideoBitrate=8000000") {
		t.Fatalf("unexpected transcode_first stream: %+v err=%v", txStream, err)
	}
	if txStream.SubtitleLang != "off" {
		t.Fatalf("expected SubtitleLang=off, got %q", txStream.SubtitleLang)
	}
	for _, sub := range txStream.Subtitles {
		if sub.Default {
			t.Fatalf("expected no default subtitle when sub_lang=off: %+v", txStream.Subtitles)
		}
	}

	// 8. ReportPlayProgress: verify Transcode PlayMethod (since last resolvePlayable was transcoded) and 92% auto-played via /UserPlayedItems.
	if err := prog.ReportPlayProgress(ctx, PlayProgressEvent{
		Event: PlayEventStart, EpisodeID: "mov_dune", MediaSourceID: "ms_4k", PlaySessionID: txStream.PlaySessionID, PositionSec: 15, DurationSec: 9960,
	}); err != nil {
		t.Fatalf("ReportPlayProgress(start transcode): %v", err)
	}
	// Reset strategy to direct_first and resolve ep_s1e3 -> PlayMethod should be DirectPlay.
	_, _ = cfg.CallAction(ctx, "set_play_strategy", map[string]string{"value": "direct_first"})
	epStream, err := inst.ResolvePlayable(ctx, "ep_s1e3", "")
	if err != nil {
		t.Fatalf("ResolvePlayable(ep_s1e3): %v", err)
	}
	if err := prog.ReportPlayProgress(ctx, PlayProgressEvent{
		Event: PlayEventStart, EpisodeID: "ep_s1e3", MediaSourceID: "ms_ep3", PlaySessionID: epStream.PlaySessionID, PositionSec: 10, DurationSec: 1440,
	}); err != nil {
		t.Fatalf("ReportPlayProgress(start direct): %v", err)
	}
	if err := prog.ReportPlayProgress(ctx, PlayProgressEvent{
		Event: PlayEventPause, EpisodeID: "ep_s1e3", MediaSourceID: "ms_ep3", PlaySessionID: epStream.PlaySessionID, PositionSec: 720.5, DurationSec: 1440, Paused: true,
	}); err != nil {
		t.Fatalf("ReportPlayProgress(pause): %v", err)
	}
	if err := prog.ReportPlayProgress(ctx, PlayProgressEvent{
		Event: PlayEventStop, EpisodeID: "ep_s1e3", MediaSourceID: "ms_ep3", PlaySessionID: epStream.PlaySessionID, PositionSec: 720, DurationSec: 1440,
	}); err != nil {
		t.Fatalf("ReportPlayProgress(stop 50%%): %v", err)
	}
	jfLog.mu.Lock()
	ep3PlayedHalf := jfLog.played["ep_s1e3"]
	jfLog.mu.Unlock()
	if ep3PlayedHalf {
		t.Fatal("stop at 50% progress must NOT mark ep_s1e3 as Played")
	}
	if err := prog.ReportPlayProgress(ctx, PlayProgressEvent{
		Event: PlayEventStop, EpisodeID: "ep_s1e3", MediaSourceID: "ms_ep3", PlaySessionID: epStream.PlaySessionID, PositionSec: 1380, DurationSec: 1440,
	}); err != nil {
		t.Fatalf("ReportPlayProgress(stop 95%%): %v", err)
	}

	jfLog.mu.Lock()
	if len(jfLog.playingEvents) != 2 || jfLog.playingEvents[0]["PlayMethod"] != "Transcode" || jfLog.playingEvents[1]["PlayMethod"] != "DirectPlay" {
		t.Fatalf("unexpected PlayMethod in Playing events: %+v", jfLog.playingEvents)
	}
	if len(jfLog.progressEvents) != 1 || jfLog.progressEvents[0]["IsPaused"] != true || jfLog.progressEvents[0]["PlayMethod"] != "DirectPlay" {
		t.Fatalf("unexpected Progress events: %+v", jfLog.progressEvents)
	}
	ep3Played := jfLog.played["ep_s1e3"]
	hasModernAutoPlayed := slices.Contains(jfLog.playedPaths, "/UserPlayedItems/ep_s1e3")
	jfLog.mu.Unlock()
	if !ep3Played || !hasModernAutoPlayed {
		t.Fatalf("expected stop >=92%% to mark ep_s1e3 played via /UserPlayedItems/ep_s1e3, played=%v paths=%v", ep3Played, jfLog.playedPaths)
	}

	// 9. Danmaku matching + error fallback + toggle off.
	if _, err := cfg.CallAction(ctx, "set_danmu_api", map[string]string{"value": danmuSrv.URL}); err != nil {
		t.Fatalf("set_danmu_api: %v", err)
	}
	dms, err := inst.Danmaku(ctx, DanmakuRequest{EpisodeID: "ep_s1e3"})
	if err != nil || len(dms) != 2 || dms[0].TimeMs != 12500 || dms[1].TimeMs != 45000 {
		t.Fatalf("unexpected danmaku: %+v err=%v", dms, err)
	}
	danmuMu.Lock()
	danmuFailNext = true
	danmuMu.Unlock()
	if dmsFallback, err := inst.Danmaku(ctx, DanmakuRequest{EpisodeID: "ep_s1e3"}); err != nil || len(dmsFallback) != 0 {
		t.Fatalf("danmu error should return empty list: len=%d err=%v", len(dmsFallback), err)
	}
	danmuMu.Lock()
	danmuFailNext = false
	danmuMu.Unlock()
	_, _ = cfg.CallAction(ctx, "set_danmu_enabled", map[string]string{"value": "false"})
	if dmsDisabled, err := inst.Danmaku(ctx, DanmakuRequest{EpisodeID: "ep_s1e3"}); err != nil || len(dmsDisabled) != 0 {
		t.Fatalf("danmu disabled should return empty list: len=%d err=%v", len(dmsDisabled), err)
	}

	// 10. Subpath `/jellyfin` auto-probing + API key auth (admin default & explicit api_user_id).
	if _, err := cfg.CallAction(ctx, "set_server_url", map[string]string{"value": strings.TrimPrefix(subpathSrv.URL, "http://")}); err != nil {
		t.Fatalf("set_server_url: %v", err)
	}
	if _, err := cfg.CallAction(ctx, "set_auth_mode", map[string]string{"value": "apikey"}); err != nil {
		t.Fatalf("set_auth_mode: %v", err)
	}
	if _, err := cfg.CallAction(ctx, "set_api_key", map[string]string{"value": "apikey_jf_55554444"}); err != nil {
		t.Fatalf("set_api_key: %v", err)
	}
	apiRes, err := cfg.CallAction(ctx, "test_and_save", nil)
	if err != nil || !apiRes.Reload {
		t.Fatalf("test_and_save(/jellyfin subpath + apikey): res=%+v err=%v", apiRes, err)
	}
	authAPI, _ := inst.AuthStatus(ctx)
	if !authAPI.SignedIn || authAPI.UserID != "u_admin_01" {
		t.Fatalf("expected admin user u_admin_01 via apikey, got %+v", authAPI)
	}
	subpathLog.mu.Lock()
	probedRootFirst := len(subpathLog.paths) >= 2 && subpathLog.paths[0] == "/System/Info/Public" && subpathLog.paths[1] == "/jellyfin/System/Info/Public"
	subpathProbedEmby := slices.ContainsFunc(subpathLog.paths, func(p string) bool { return strings.Contains(strings.ToLower(p), "/emby") })
	subpathLog.mu.Unlock()
	if !probedRootFirst {
		t.Fatalf("expected root probe first then /jellyfin fallback, got paths: %v", subpathLog.paths)
	}
	if subpathProbedEmby {
		t.Fatalf("must never probe /emby on subpath server: %v", subpathLog.paths)
	}

	// Explicit api_user_id selection
	if _, err := cfg.CallAction(ctx, "test_and_save", map[string]string{
		"server_url":  subpathSrv.URL + "/jellyfin",
		"auth_mode":   "apikey",
		"api_user_id": "u_guest_02",
	}); err != nil {
		t.Fatalf("test_and_save(explicit api_user_id): %v", err)
	}
	authGuest, _ := inst.AuthStatus(ctx)
	if !authGuest.SignedIn || authGuest.UserID != "u_guest_02" {
		t.Fatalf("expected guest user u_guest_02, got %+v", authGuest)
	}

	// Logout clears credentials & origins.
	if err := inst.Logout(ctx); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	authFinal, _ := inst.AuthStatus(ctx)
	if authFinal.SignedIn {
		t.Fatalf("expected SignedIn=false after Logout: %+v", authFinal)
	}
	if reg.IsConfiguredOrigin("jellyfin", uBad) {
		t.Fatal("expected Jellyfin origin to be cleared after Logout")
	}
}

func TestJellyfinQuickConnectWorkflow(t *testing.T) {
	t.Parallel()

	disabledSrv, _ := newMockJellyfinServer(t, mockJellyfinOptions{quickConnectEnabled: false})
	defer disabledSrv.Close()

	qcSrv, qcLog := newMockJellyfinServer(t, mockJellyfinOptions{quickConnectEnabled: true})
	defer qcSrv.Close()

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

	bundle, _ := BuiltinBundle("jellyfin")
	if _, err := reg.Install(bundle); err != nil {
		t.Fatalf("Install(jellyfin): %v", err)
	}
	inst, err := reg.Open("jellyfin")
	if err != nil {
		t.Fatalf("Open(jellyfin): %v", err)
	}
	cfg := inst.(Configurable)
	ctx := context.Background()

	// 1. Server with Quick Connect disabled rejects start_quick_connect cleanly.
	if _, err := cfg.CallAction(ctx, "start_quick_connect", map[string]string{"server_url": disabledSrv.URL}); err == nil || !strings.Contains(err.Error(), "未启用 Quick Connect") {
		t.Fatalf("expected disabled Quick Connect error, got: %v", err)
	}
	uDisabled, _ := url.Parse(disabledSrv.URL)
	if reg.IsConfiguredOrigin("jellyfin", uDisabled) {
		t.Fatal("failed start_quick_connect leaked origin into configuredOrigins")
	}

	// 2. Initiate Quick Connect on enabled server.
	initRes, err := cfg.CallAction(ctx, "start_quick_connect", map[string]string{"server_url": qcSrv.URL})
	if err != nil {
		t.Fatalf("start_quick_connect: %v", err)
	}
	if !strings.Contains(initRes.Message, "482916") {
		t.Fatalf("expected 6-digit code in start_quick_connect message, got %q", initRes.Message)
	}
	uQC, _ := url.Parse(qcSrv.URL)
	if reg.IsConfiguredOrigin("jellyfin", uQC) {
		t.Fatal("start_quick_connect must only use pending origins, not commit configuredOrigins before auth")
	}

	// Verify 6-digit code is displayed in SettingsSchema, while Secret NEVER appears in KV or SettingsSchema.
	schema, err := cfg.SettingsSchema(ctx)
	if err != nil {
		t.Fatalf("SettingsSchema: %v", err)
	}
	var foundCodeField bool
	for _, sec := range schema.Sections {
		for _, f := range sec.Fields {
			if strings.Contains(f.Value, "qc_secret_opaque_xyz987") || strings.Contains(f.Description, "qc_secret_opaque_xyz987") || strings.Contains(f.Badge, "qc_secret_opaque_xyz987") {
				t.Fatalf("Quick Connect secret leaked into SettingsSchema field %+v", f)
			}
			if f.Key == "quick_connect_code" && f.Value == "482916" {
				foundCodeField = true
			}
		}
	}
	if !foundCodeField {
		t.Fatalf("expected quick_connect_code=482916 in SettingsSchema: %+v", schema)
	}

	kvRaw, err := os.ReadFile(filepath.Join(profileDir, "jellyfin-kv.json"))
	if err != nil {
		t.Fatalf("read jellyfin-kv.json: %v", err)
	}
	if strings.Contains(string(kvRaw), "qc_secret_opaque_xyz987") {
		t.Fatal("Quick Connect Secret leaked into jellyfin-kv.json")
	}
	secRaw, err := os.ReadFile(filepath.Join(profileDir, "jellyfin-secrets.json"))
	if err != nil || !strings.Contains(string(secRaw), "qc_secret_opaque_xyz987") {
		t.Fatalf("expected Quick Connect Secret in jellyfin-secrets.json: err=%v", err)
	}

	// 3. Attempting test_and_save before user approves in Jellyfin fails gracefully & keeps secret for retry.
	if _, err := cfg.CallAction(ctx, "test_and_save", map[string]string{
		"server_url": qcSrv.URL,
		"auth_mode":  "quickconnect",
	}); err == nil || !strings.Contains(err.Error(), "尚未被授权") {
		t.Fatalf("expected unapproved Quick Connect error, got: %v", err)
	}
	if reg.IsConfiguredOrigin("jellyfin", uQC) {
		t.Fatal("unapproved Quick Connect leaked origin into configuredOrigins")
	}

	// 4. User approves in Jellyfin -> test_and_save succeeds, commits origin, and clears pending QC secret.
	qcLog.qcApproved.Store(true)
	saveRes, err := cfg.CallAction(ctx, "test_and_save", map[string]string{
		"server_url": qcSrv.URL,
		"auth_mode":  "quickconnect",
	})
	if err != nil || !saveRes.Reload {
		t.Fatalf("test_and_save(quickconnect approved): res=%+v err=%v", saveRes, err)
	}
	auth, err := inst.AuthStatus(ctx)
	if err != nil || !auth.SignedIn || auth.UserID != "u_admin_01" {
		t.Fatalf("expected signed-in Alice after Quick Connect: %+v err=%v", auth, err)
	}
	if !reg.IsConfiguredOrigin("jellyfin", uQC) {
		t.Fatal("expected Quick Connect server origin to be committed after auth")
	}
	secAfter, _ := os.ReadFile(filepath.Join(profileDir, "jellyfin-secrets.json"))
	if strings.Contains(string(secAfter), "qc_secret_opaque_xyz987") {
		t.Fatal("expected pending Quick Connect secret to be cleared after successful login")
	}
	if !strings.Contains(string(secAfter), "tok_jf_qc_66665555") {
		t.Fatal("expected active Quick Connect AccessToken to be stored in jellyfin-secrets.json")
	}
}

func TestJellyfin108LegacyRouteFallback(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		version string
	}{
		{name: "explicit 10.8.13", version: "10.8.13"},
		{name: "unparseable version 404 fallback", version: "custom-dev"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv, log := newMockJellyfinServer(t, mockJellyfinOptions{
				version:             tc.version,
				legacyRoutesOnly:    true,
				quickConnectEnabled: true,
			})
			defer srv.Close()

			inst := openTestJellyfin(t, srv.URL, RegistryOptions{})
			ctx := context.Background()

			if res, err := inst.(Configurable).CallAction(ctx, "start_quick_connect", nil); err != nil || !strings.Contains(res.Message, "482916") {
				t.Fatalf("10.8 start_quick_connect = %q err=%v", res.Message, err)
			}

			// Exercise homeFeed, browseCatalog, detail, interact, and 92% stop auto-played on legacy routes.
			hf, err := inst.HomeFeed(ctx, "")
			if err != nil || len(hf.Sections) < 4 {
				t.Fatalf("10.8 HomeFeed failed: sections=%d err=%v", len(hf.Sections), err)
			}
			bp, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "lib:lib_movies", Page: 1, Limit: 10})
			if err != nil || len(bp.Cards) == 0 {
				t.Fatalf("10.8 BrowseCatalog failed: len=%d err=%v", len(bp.Cards), err)
			}
			det, err := inst.Detail(ctx, "mov_dune")
			if err != nil || det.Card.ID != "mov_dune" {
				t.Fatalf("10.8 Detail failed: %+v err=%v", det, err)
			}
			if err := inst.(Interactor).Interact(ctx, "mov_dune", InteractCollect, false); err != nil {
				t.Fatalf("10.8 Interact(collect): %v", err)
			}
			if err := inst.(PlayProgressReporter).ReportPlayProgress(ctx, PlayProgressEvent{
				Event: PlayEventStop, EpisodeID: "ep_s1e3", MediaSourceID: "ms_ep3", PlaySessionID: "ps1", PositionSec: 1380, DurationSec: 1440,
			}); err != nil {
				t.Fatalf("10.8 ReportPlayProgress(stop 95%%): %v", err)
			}

			log.mu.Lock()
			defer log.mu.Unlock()
			for _, wantPath := range []string{
				"/Users/u_admin_01/Views",
				"/Users/u_admin_01/Items/Resume",
				"/Users/u_admin_01/Items/Latest",
				"/Users/u_admin_01/Items",
				"/Users/u_admin_01/Items/mov_dune",
				"/Users/u_admin_01/FavoriteItems/mov_dune",
				"/Users/u_admin_01/PlayedItems/ep_s1e3",
			} {
				if !slices.Contains(log.paths, wantPath) {
					t.Errorf("missing legacy 10.8 route %q in requests: %v", wantPath, log.paths)
				}
			}
			if !log.played["ep_s1e3"] || log.favorites["mov_dune"] {
				t.Fatalf("legacy interact/auto-played state mismatch: fav=%v played=%v", log.favorites["mov_dune"], log.played["ep_s1e3"])
			}
		})
	}
}

func TestJellyfinEpisodeCardListsSeriesOrItself(t *testing.T) {
	t.Parallel()
	series := []string{"ep_s1e1", "ep_s1e3", "ep_s2e1", "ep_sp1"}
	for _, tc := range []struct {
		name, card string
		replace    map[string]string
		want       []string
	}{
		{name: "season 2", card: "ep_s2e1", want: series},
		{name: "series unreadable", card: "ep_s2e1", replace: map[string]string{"/Items/ser_frieren": ""}, want: []string{"ep_s2e1"}},
		{name: "episodes unreadable", card: "ep_s2e1", replace: map[string]string{"/ser_frieren/Episodes": ""}, want: []string{"ep_s2e1"}},
		{name: "not in the list", card: "ep_s2e1", replace: map[string]string{
			"/ser_frieren/Episodes": `{"Items":[{"Id":"ep_s1e1","Type":"Episode","IndexNumber":1}]}`,
		}, want: []string{"ep_s2e1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mock, _ := newMockJellyfinServer(t, mockJellyfinOptions{})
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
			inst := openTestJellyfin(t, srv.URL, RegistryOptions{})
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
