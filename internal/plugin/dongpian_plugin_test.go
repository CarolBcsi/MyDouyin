package plugin

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/http2"
)

const testDongpianDefaultHMACSecret = "8b9a908a05eac640e1ee06f52acaa741bfe4ba9e004eeffdbeb635e532e06666"

func verifyDongpianHMAC(r *http.Request, secret string) error {
	if got := r.Header.Get("X-AI-Movie-Site-Host"); got != "www.dongpian.ai" {
		return fmt.Errorf("site host = %q", got)
	}
	if got := r.Header.Get("x-ai-movie-client-name"); got != "movie-search-frontend" {
		return fmt.Errorf("client name = %q", got)
	}
	if got := r.Header.Get("x-ai-movie-client-version"); got != "1.0.0" {
		return fmt.Errorf("client version = %q", got)
	}
	if got := r.Header.Get("x-ai-movie-protocol-version"); got != "2026-07-05.library-v2.playback-v1" {
		return fmt.Errorf("protocol version = %q", got)
	}
	ts := r.Header.Get("x-ai-movie-timestamp")
	nonce := r.Header.Get("x-ai-movie-nonce")
	sig := r.Header.Get("x-ai-movie-signature")
	if ts == "" || len(nonce) != 32 || len(sig) != 64 {
		return fmt.Errorf("invalid auth headers ts=%q nonce=%q sig=%q", ts, nonce, sig)
	}
	search := ""
	if r.URL.RawQuery != "" {
		search = "?" + r.URL.RawQuery
	}
	canonical := fmt.Sprintf("%s\n%s%s\n%s\n%s", r.Method, r.URL.EscapedPath(), search, ts, nonce)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(canonical))
	want := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(sig), []byte(want)) {
		return fmt.Errorf("signature mismatch: got %s want %s for %q", sig, want, canonical)
	}
	return nil
}

func newTestDongpianInstance(t *testing.T, baseURL, profileDir string) Instance {
	t.Helper()
	reg, err := NewRegistry(RegistryOptions{ProfileDir: profileDir})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	inst, err := reg.NewInstance("dongpian", RuntimeConfig{
		BaseURL:    baseURL,
		ProfileDir: profileDir,
		Direct:     true,
	})
	if err != nil {
		t.Fatalf("NewInstance(dongpian): %v", err)
	}
	t.Cleanup(func() {
		_ = inst.Close()
		_ = reg.Close()
	})
	return inst
}

func TestDongpianNewInstanceHasZeroSideEffectsAndManifestMetadata(t *testing.T) {
	profileDir := filepath.Join(t.TempDir(), "nested-profile")
	reg, err := NewRegistry(RegistryOptions{ProfileDir: profileDir})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	defer reg.Close()

	m, ok := reg.Manifest("dongpian")
	if !ok {
		t.Fatal("builtin dongpian manifest missing")
	}
	if !m.Builtin || m.Label != "懂片帝" || m.EffectiveGroup() != GroupVODDrama || m.EffectiveAccent() != "#6366F1" {
		t.Fatalf("unexpected dongpian manifest: %+v", m)
	}
	for _, alias := range []string{"dp", "mydongpian", "懂片帝"} {
		if got, found := reg.FindByAlias(alias); !found || got.ID != "dongpian" {
			t.Fatalf("FindByAlias(%q) = %+v, %v", alias, got, found)
		}
	}
	if len(m.Routes) != 6 || len(m.CatalogFilters) != 4 || len(m.ShortSortOptions) != 2 || len(m.CalendarKinds) != 5 || len(m.AIExamplePrompts) != 4 {
		t.Fatalf("incomplete dongpian manifest metadata: routes=%d filters=%d short=%d cal=%d prompts=%d",
			len(m.Routes), len(m.CatalogFilters), len(m.ShortSortOptions), len(m.CalendarKinds), len(m.AIExamplePrompts))
	}
	if pid, itemID, _, _, matched := reg.MatchOpen("看这部 https://www.dongpian.ai/watch/av_fanren_2026"); !matched || pid != "dongpian" || itemID != "av_fanren_2026" {
		t.Fatalf("MatchOpen URL failed: pid=%q itemID=%q matched=%v", pid, itemID, matched)
	}

	// Warm builtin compilation once before measuring per-instance goroutines.
	runtime.GC()
	before := runtime.NumGoroutine()

	instances := make([]Instance, 20)
	for i := range instances {
		inst, err := reg.NewInstance("dongpian", RuntimeConfig{
			BaseURL:    "http://127.0.0.1:1",
			ProfileDir: profileDir,
			Direct:     true,
		})
		if err != nil {
			t.Fatalf("NewInstance[%d]: %v", i, err)
		}
		instances[i] = inst
	}
	defer func() {
		for _, inst := range instances {
			_ = inst.Close()
		}
	}()

	if _, err := os.Stat(profileDir); !os.IsNotExist(err) {
		t.Fatalf("NewInstance created profileDir eagerly: err=%v", err)
	}
	if after := runtime.NumGoroutine(); after > before {
		t.Fatalf("goroutines grew from %d to %d across 20 NewInstance calls", before, after)
	}
}

func TestDongpianHMACSigningAndBundleKeyRotationRetry(t *testing.T) {
	t.Parallel()
	const rotatedSecret = "a1b2c3d4e5f60718293a4b5c6d7e8f90112233445566778899aabbccddeeff00"
	var v1Calls atomic.Int32
	var bundleCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, `<!doctype html><html><head><link rel="modulepreload" href="/assets/movie-card-runtime-Rotated99.js"></head><body></body></html>`)
		case "/assets/movie-card-runtime-Rotated99.js":
			bundleCalls.Add(1)
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = fmt.Fprintf(w, `const Ml="x-ai-movie-signature",Ha="%s".trim()??"";`, rotatedSecret)
		case "/v1/suggest":
			v1Calls.Add(1)
			if err := verifyDongpianHMAC(r, rotatedSecret); err != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"error":{"message":"Invalid request signature.","type":"invalid_request_error","code":"invalid_request_signature"}}`)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"object":"movie.suggestions","suggestions":[{"label":"凡人修仙传","subtitle":"2020 · 动漫","target":{"variant_id":"av_fanren","direct_playable":true}}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	inst := newTestDongpianInstance(t, srv.URL, "")

	items, err := inst.Suggest(context.Background(), "凡人")
	if err != nil {
		t.Fatalf("Suggest after secret rotation failed: %v", err)
	}
	if len(items) != 1 || items[0].VariantID != "av_fanren" || !items[0].Playable {
		t.Fatalf("unexpected suggestions: %+v", items)
	}
	if v1Calls.Load() != 2 || bundleCalls.Load() != 1 {
		t.Fatalf("expected 2 /v1 calls and 1 bundle fetch, got v1=%d bundle=%d", v1Calls.Load(), bundleCalls.Load())
	}

	// Subsequent requests must reuse the rotated secret in host KV without another 401 or bundle fetch.
	if _, err := inst.Suggest(context.Background(), "仙逆"); err != nil {
		t.Fatalf("second Suggest failed: %v", err)
	}
	if v1Calls.Load() != 3 || bundleCalls.Load() != 1 {
		t.Fatalf("expected cached rotated secret, got v1=%d bundle=%d", v1Calls.Load(), bundleCalls.Load())
	}
}

func TestDongpianCatalogFeedsDetailEpisodesAndCalendar(t *testing.T) {
	t.Parallel()
	const totalEps = 60

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			if err := verifyDongpianHMAC(r, testDongpianDefaultHMACSecret); err != nil {
				http.Error(w, err.Error(), http.StatusUnauthorized)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/feed/home":
			_, _ = io.WriteString(w, `{
				"object":"home.feed",
				"sections":[{
					"id":"sec_trend",
					"type":"trend",
					"title":"大家都在看",
					"subtitle":"热播片单",
					"cards":[{
						"id":"av_jifeng",
						"work_id":"aw_jifeng",
						"title":"疾风劲草",
						"content_kind":"series",
						"year":2026,
						"area":"中国大陆",
						"genres":["悬疑"],
						"poster_url":"https://img.example/jf.webp",
						"remarks":"更新至7集",
						"heat_value":224.16,
						"availability":{"state":"playable","playable":true}
					}]
				}],
				"next_cursor":"cur_2"
			}`)
		case "/v1/browse/catalog":
			if q := r.URL.Query().Get("q"); q != "" && r.URL.Query().Get("query_mode") != "fast_v3" {
				http.Error(w, "missing fast_v3", http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, `{
				"object":"catalog.browse",
				"cards":[{
					"id":"av_xianni",
					"work_id":"aw_xianni",
					"title":"仙逆",
					"content_kind":"anime",
					"year":2023,
					"remarks":"更新至170集",
					"score":9.1,
					"availability":{"playable":true}
				}],
				"pagination":{"page":1,"limit":24,"has_more":true}
			}`)
		case "/v1/short-drama/feed":
			_, _ = io.WriteString(w, `{
				"object":"short_drama.feed",
				"items":[{
					"id":"av_sd1",
					"work_id":"aw_sd1",
					"title":"东北甜心",
					"content_kind":"short_drama",
					"year":2026,
					"poster_url":"https://img.example/sd1.webp",
					"playback_entry":{
						"episode_id":"av_ep_sd1",
						"token":"av_tok_sd1",
						"display_name":"第1集",
						"episode_number":1,
						"provider_id":"official-o",
						"play_from":"hongguo",
						"resolve_required":true
					}
				}],
				"next_cursor":"sd_cur_2"
			}`)
		case "/v1/watch-calendar":
			_, _ = io.WriteString(w, `{
				"object":"aimovie.watch_calendar",
				"days":[{
					"date":"2026-12-07",
					"weekday":1,
					"weekday_label":"周一",
					"groups":{
						"series":{"total":1,"preview":[{"id":"av_s1","title":"多喜一家人","content_kind":"series","heat_score":242.5}]},
						"anime":{"total":1,"preview":[{"id":"av_a1","title":"吞噬星空","content_kind":"anime","heat_score":198.3}]}
					}
				}]
			}`)
		case "/v1/catalog/av_jifeng/detail":
			_, _ = io.WriteString(w, `{
				"object":"catalog.detail",
				"id":"av_jifeng",
				"work_id":"aw_jifeng",
				"title":"疾风劲草",
				"content_kind":"series",
				"year":2026,
				"description":"国安战线主线剧集。",
				"current_episode_count":7,
				"total_episode_count":14,
				"episode_progress_text":"更新至7集 / 共14集",
				"variants":[
					{"id":"av_jifeng","title":"疾风劲草 第一季","season_label":"第一季","available_episode_count":7,"episode_count":14}
				]
			}`)
		case "/v1/catalog/av_jifeng/episodes":
			off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
			lim, _ := strconv.Atoi(r.URL.Query().Get("limit"))
			if lim <= 0 {
				lim = 48
			}
			end := min(totalEps, off+lim)
			type epJSON struct {
				ID            string `json:"id"`
				Number        int    `json:"number"`
				EpisodeTrack  string `json:"episode_track"`
				Key           string `json:"key"`
				Title         string `json:"title"`
				Token         string `json:"token"`
				PlaybackCount int    `json:"playback_count"`
			}
			var list []epJSON
			for i := off; i < end; i++ {
				n := i + 1
				list = append(list, epJSON{
					ID:            fmt.Sprintf("av_ep_%d", n),
					Number:        n,
					EpisodeTrack:  "main",
					Key:           fmt.Sprintf("e-%04d", n),
					Title:         fmt.Sprintf("第%d集", n),
					Token:         fmt.Sprintf("av_tok_%d", n),
					PlaybackCount: 10 + n,
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"object":   "catalog.episodes",
				"episodes": list,
				"episode_pagination": map[string]any{
					"offset":      off,
					"limit":       lim,
					"total_count": totalEps,
					"has_more":    end < totalEps,
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	inst := newTestDongpianInstance(t, srv.URL, "")

	home, err := inst.HomeFeed(ctx, "")
	if err != nil {
		t.Fatalf("HomeFeed: %v", err)
	}
	if !home.HasMore || home.NextCursor != "cur_2" || len(home.Sections) != 1 || len(home.Sections[0].Cards) != 1 {
		t.Fatalf("unexpected HomeFeed: %+v", home)
	}
	if home.Sections[0].Cards[0].Title != "疾风劲草" || !home.Sections[0].Cards[0].Playable {
		t.Fatalf("unexpected HomeFeed card: %+v", home.Sections[0].Cards[0])
	}

	browse, err := inst.BrowseCatalog(ctx, BrowseQuery{Query: "仙逆"})
	if err != nil {
		t.Fatalf("BrowseCatalog: %v", err)
	}
	if !browse.HasMore || len(browse.Cards) != 1 || browse.Cards[0].Score != "9.1" {
		t.Fatalf("unexpected BrowseCatalog: %+v", browse)
	}

	sd, err := inst.ShortDramaFeed(ctx, "latest", "", 6)
	if err != nil {
		t.Fatalf("ShortDramaFeed: %v", err)
	}
	if len(sd.Items) != 1 || sd.Items[0].Card.ID != "av_sd1" || sd.Items[0].Entry.Token != "av_tok_sd1" {
		t.Fatalf("unexpected ShortDramaFeed: %+v", sd)
	}

	daysAll, err := inst.WatchCalendar(ctx, "")
	if err != nil || len(daysAll) != 1 || len(daysAll[0].Cards) != 2 {
		t.Fatalf("WatchCalendar all: err=%v days=%+v", err, daysAll)
	}
	daysAnime, err := inst.WatchCalendar(ctx, "anime")
	if err != nil || len(daysAnime) != 1 || len(daysAnime[0].Cards) != 1 || daysAnime[0].Cards[0].ID != "av_a1" {
		t.Fatalf("WatchCalendar anime: err=%v days=%+v", err, daysAnime)
	}

	detail, err := inst.Detail(ctx, "av_jifeng")
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if detail.CurrentEpisodeCount != 7 || detail.TotalEpisodeCount != 14 || len(detail.Variants) != 1 || detail.Variants[0].Remarks != "更新至7集 / 共14集" {
		t.Fatalf("unexpected Detail: %+v", detail)
	}

	allEps, err := inst.AllEpisodes(ctx, "av_jifeng")
	if err != nil {
		t.Fatalf("AllEpisodes: %v", err)
	}
	if len(allEps) != totalEps || allEps[0].Track != "main" || allEps[totalEps-1].Number != totalEps {
		t.Fatalf("AllEpisodes count=%d, want %d", len(allEps), totalEps)
	}
}

func TestDongpianResolvePlayableOfficialDirectAndQuotaFallback(t *testing.T) {
	t.Parallel()
	var quotaExhausted atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := verifyDongpianHMAC(r, testDongpianDefaultHMACSecret); err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/playback/resolve/av_ep_tok1":
			_, _ = io.WriteString(w, `{
				"object":"playback.resolve",
				"token":"av_ep_tok1",
				"current_episode":{
					"id":"av_ep_id1",
					"token":"av_ep_tok1",
					"display_name":"第1集",
					"episode_number":1,
					"next_episode_token":"av_ep_tok2"
				},
				"line_options":[
					{"id":"l_m3u8","provider_id":"mdzy","label":"魔都资源","url":"https://cdn.example/direct/index.m3u8","url_kind":"m3u8","resolve_required":false,"preference_weight":400},
					{"id":"l_off_s","provider_id":"bytevod-lv3","label":"1080P-官方S","url":"resolve://av_ticket_s","url_kind":"resolve_ticket","resolve_required":true,"preference_weight":960},
					{"id":"l_off_v","provider_id":"official-v","label":"1080P-官方V","url":"resolve://av_ticket_v","url_kind":"resolve_ticket","resolve_required":true,"preference_weight":995}
				]
			}`)
		case "/v1/playback/resolve-line":
			var req struct {
				Ticket string `json:"ticket"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if quotaExhausted.Load() {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = io.WriteString(w, `{"error":{"code":"token_quota_exceeded","message":"今日可用额度已用完"}}`)
				return
			}
			switch req.Ticket {
			case "av_ticket_v":
				w.WriteHeader(http.StatusCreated)
				_, _ = io.WriteString(w, `{"line":{"id":"l_off_v","provider_id":"official-v","label":"1080P-官方V","url":"https://byteimg.example/camouflaged.jpg~tplv.image","url_kind":"mp4","resolve_required":false}}`)
			case "av_ticket_s":
				w.WriteHeader(http.StatusCreated)
				_, _ = io.WriteString(w, `{"line":{"id":"l_off_s","provider_id":"bytevod-lv3","label":"1080P-官方S","url":"https://bytetos.example/video.mp4","url_kind":"mp4","resolve_required":false}}`)
			default:
				http.Error(w, "bad ticket", http.StatusBadRequest)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	inst := newTestDongpianInstance(t, srv.URL, "")

	res1, err := inst.ResolvePlayable(ctx, "av_ep_tok1", "")
	if err != nil {
		t.Fatalf("ResolvePlayable default: %v", err)
	}
	if res1.ProviderID != "official-v" || res1.URLKind != "mp4" || !res1.SniffContainerMagic || !strings.Contains(res1.StreamURL, "byteimg.example") || res1.NextEpisodeToken != "av_ep_tok2" {
		t.Fatalf("unexpected res1: %+v", res1)
	}
	if len(res1.Lines) != 3 || res1.Lines[0].ProviderID != "official-v" {
		t.Fatalf("lines not sorted by PreferenceWeight desc: %+v", res1.Lines)
	}

	resPref, err := inst.ResolvePlayable(ctx, "av_ep_tok1", "bytevod-lv3")
	if err != nil {
		t.Fatalf("ResolvePlayable preferred: %v", err)
	}
	if resPref.ProviderID != "bytevod-lv3" || !strings.Contains(resPref.StreamURL, "bytetos.example") {
		t.Fatalf("unexpected preferred stream: %+v", resPref)
	}

	resDirect, err := inst.ResolvePlayable(ctx, "av_ep_tok1", "direct")
	if err != nil {
		t.Fatalf("ResolvePlayable direct route: %v", err)
	}
	if resDirect.ProviderID != "mdzy" || resDirect.URLKind != "m3u8" {
		t.Fatalf("expected direct m3u8 route, got %+v", resDirect)
	}

	quotaExhausted.Store(true)
	resFallback, err := inst.ResolvePlayable(ctx, "av_ep_tok1", "")
	if err != nil {
		t.Fatalf("ResolvePlayable quota fallback: %v", err)
	}
	if resFallback.ProviderID != "mdzy" || resFallback.URLKind != "m3u8" || resFallback.StreamURL != "https://cdn.example/direct/index.m3u8" {
		t.Fatalf("unexpected fallback stream: %+v", resFallback)
	}
}

func TestDongpianDanmakuAISearchStreamingAndAuthLifecycle(t *testing.T) {
	t.Parallel()
	var (
		anonBootCount atomic.Int32
		forceAIFail   atomic.Bool
		srvURL        string
		deltaGate     = make(chan struct{})
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			if err := verifyDongpianHMAC(r, testDongpianDefaultHMACSecret); err != nil {
				http.Error(w, err.Error(), http.StatusUnauthorized)
				return
			}
		}
		switch r.URL.Path {
		case "/v1/danmuku/episodes/av_ep_1/source":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"protocol":"aimovie.danmu-source.v1","episodeId":"av_ep_1","status":"ready","manifestUrl":%q}`, srvURL+"/cdn/danmu/manifest.json")
		case "/cdn/danmu/manifest.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{
				"items":[
					{"timeMs":2500,"sourceMode":5,"color":16711680,"content":"高能预警"},
					[1.2, 1, "#00FF00", "u1", "前排打卡"]
				]
			}`)
		case "/v1/users/anonymous":
			anonBootCount.Add(1)
			http.SetCookie(w, &http.Cookie{
				Name:  "ai_movie_session",
				Value: "guest_tok_abc",
				Path:  "/v1",
			})
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"object":"user.session","user":{"id":"user_guest_1","display_name":"冬雪向日葵"}}`)
		case "/v1/users/me":
			ck, err := r.Cookie("ai_movie_session")
			if err != nil || ck.Value == "" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"error":{"message":"User session is required."}}`)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if ck.Value == "user_imported_tok" {
				_, _ = io.WriteString(w, `{"id":"user_vip_9","display_name":"懂片达人","authenticated":true}`)
			} else {
				_, _ = io.WriteString(w, `{"id":"user_guest_1","display_name":"冬雪向日葵","role":"guest","authenticated":false}`)
			}
		case "/v1/users/me/quota":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"used_tokens":30000,"limit_tokens":500000}`)
		case "/v1/responses":
			ck, err := r.Cookie("ai_movie_session")
			if err != nil || ck.Value == "" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"error":{"message":"User session is required."}}`)
				return
			}
			if forceAIFail.Load() {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = io.WriteString(w, `{"error":{"code":"insufficient_quota","message":"搜索服务当前额度受限"}}`)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fl, _ := w.(http.Flusher)
			_, _ = io.WriteString(w, "event: response.created\ndata: {\"response\":{\"id\":\"ar_1\"}}\n\n")
			_, _ = io.WriteString(w, "event: response.output_text.delta\ndata: {\"delta\":\"为你找到\"}\n\n")
			if fl != nil {
				fl.Flush()
			}
			// Wait until the client receives the first delta in real time before sending the rest!
			select {
			case <-deltaGate:
			case <-r.Context().Done():
				return
			}
			_, _ = io.WriteString(w, "event: response.output_text.delta\ndata: {\"delta\":\"《凡人修仙传》。\"}\n\n")
			_, _ = io.WriteString(w, "event: response.completed\ndata: {\"response\":{\"id\":\"ar_1\",\"output_text\":\"为你找到《凡人修仙传》。\",\"movie\":{\"cards\":[{\"id\":\"av_fanren\",\"work_id\":\"aw_fanren\",\"title\":\"凡人修仙传\",\"content_kind\":\"anime\",\"year\":2020}]}}}\n\n")
			if fl != nil {
				fl.Flush()
			}
		case "/v1/browse/catalog":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"cards":[{"id":"av_fast_fallback","title":"星际穿越","content_kind":"movie","year":2014}],"pagination":{"page":1,"has_more":false}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	ctx := context.Background()
	profileDir := t.TempDir()
	inst := newTestDongpianInstance(t, srv.URL, profileDir)

	dm, err := inst.Danmaku(ctx, DanmakuRequest{EpisodeID: "av_ep_1"})
	if err != nil {
		t.Fatalf("Danmaku: %v", err)
	}
	if len(dm) != 2 || dm[0].Text != "前排打卡" || dm[0].Color != 0x00FF00 || dm[1].Text != "高能预警" || dm[1].Mode != 5 || dm[1].Color != 0xFF0000 {
		t.Fatalf("unexpected danmaku: %+v", dm)
	}
	if anonBootCount.Load() != 0 {
		t.Fatalf("Danmaku should not bootstrap guest session, got %d", anonBootCount.Load())
	}

	var deltas []string
	var gateClosed bool
	aiRes, err := inst.AISearch(ctx, "找一部修仙国漫", func(text string) {
		deltas = append(deltas, text)
		if !gateClosed {
			gateClosed = true
			close(deltaGate)
		}
	})
	if err != nil {
		t.Fatalf("AISearch: %v", err)
	}
	if anonBootCount.Load() != 1 {
		t.Fatalf("expected 1 guest bootstrap call, got %d", anonBootCount.Load())
	}
	if len(deltas) != 2 || aiRes.Answer != "为你找到《凡人修仙传》。" || strings.Join(deltas, "") != aiRes.Answer {
		t.Fatalf("unexpected AISearch answer=%q deltas=%q", aiRes.Answer, deltas)
	}
	if len(aiRes.Cards) != 1 || aiRes.Cards[0].ID != "av_fanren" {
		t.Fatalf("unexpected AISearch cards: %+v", aiRes.Cards)
	}

	guestAuth, err := inst.AuthStatus(ctx)
	if err != nil {
		t.Fatalf("AuthStatus guest: %v", err)
	}
	if guestAuth.SignedIn || !guestAuth.IsGuest || guestAuth.QuotaUsed != 30000 || guestAuth.QuotaMax != 500000 {
		t.Fatalf("unexpected guest AuthStatus: %+v", guestAuth)
	}

	forceAIFail.Store(true)
	fbRes, err := inst.AISearch(ctx, "太空科幻电影", nil)
	if err != nil {
		t.Fatalf("AISearch fallback failed: %v", err)
	}
	if len(fbRes.Cards) != 1 || fbRes.Cards[0].ID != "av_fast_fallback" || fbRes.Answer == "" {
		t.Fatalf("unexpected AISearch fallback result: %+v", fbRes)
	}

	if err := inst.ImportCookie("other=1; ai_movie_session=user_imported_tok; Path=/v1; HttpOnly"); err != nil {
		t.Fatalf("ImportCookie header: %v", err)
	}
	sessionFile := filepath.Join(profileDir, "dongpian-session.json")
	if _, err := os.Stat(sessionFile); err != nil {
		t.Fatalf("expected persisted session file: %v", err)
	}

	// Reload in a fresh plugin instance to verify lazy disk session loading.
	inst2 := newTestDongpianInstance(t, srv.URL, profileDir)
	userAuth, err := inst2.AuthStatus(ctx)
	if err != nil {
		t.Fatalf("AuthStatus imported: %v", err)
	}
	if !userAuth.SignedIn || userAuth.IsGuest || userAuth.Nickname != "懂片达人" {
		t.Fatalf("unexpected user AuthStatus: %+v", userAuth)
	}

	if err := inst2.Logout(ctx); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if _, err := os.Stat(sessionFile); !os.IsNotExist(err) {
		t.Fatalf("expected session file removed on Logout, got err=%v", err)
	}
	afterLogout, err := inst2.AuthStatus(ctx)
	if err != nil || afterLogout.SignedIn || afterLogout.IsGuest {
		t.Fatalf("unexpected AuthStatus after Logout: err=%v info=%+v", err, afterLogout)
	}
}

func TestDongpianHistoryStoreAndEmbeddedIconInvariants(t *testing.T) {
	t.Parallel()
	histPath := filepath.Join(t.TempDir(), "dongpian-history.json")
	store, err := NewHistoryStore(histPath)
	if err != nil {
		t.Fatalf("NewHistoryStore: %v", err)
	}

	base := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 310; i++ {
		store.Put(HistoryEntry{
			VariantID:   fmt.Sprintf("av_%03d", i),
			Title:       fmt.Sprintf("Work %d", i),
			PositionSec: float64(i * 5),
			UpdatedAt:   base.Add(time.Duration(i) * time.Minute),
		})
	}
	store.Put(HistoryEntry{
		VariantID:   "av_050",
		Title:       "Work 50 Updated",
		PositionSec: 999,
		UpdatedAt:   base.Add(500 * time.Minute),
	})
	if err := store.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	reloaded, err := NewHistoryStore(histPath)
	if err != nil {
		t.Fatalf("reload HistoryStore: %v", err)
	}
	list := reloaded.List()
	if len(list) != 310 || list[309].VariantID != "av_000" {
		t.Fatalf("want all 310 works including the oldest after reload, got %d", len(list))
	}
	if list[0].VariantID != "av_050" || list[0].PositionSec != 999 {
		t.Fatalf("newest entry = %+v, want av_050", list[0])
	}
	reloaded.Remove("av_050")
	if _, ok := reloaded.Get("av_050"); ok {
		t.Fatal("expected av_050 removed")
	}

	reg, err := NewRegistry(RegistryOptions{})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	defer reg.Close()
	m, _ := reg.Manifest("dongpian")
	if len(m.IconBytes) == 0 || len(m.PNGBytes) == 0 {
		t.Fatalf("expected embedded dongpian SVG and PNG bytes")
	}
	img, err := png.Decode(bytes.NewReader(m.PNGBytes))
	if err != nil {
		t.Fatalf("decode embedded icon.png: %v", err)
	}
	b := img.Bounds()
	if b.Dx() != 128 || b.Dy() != 128 {
		t.Fatalf("icon.png size = %dx%d, want 128x128", b.Dx(), b.Dy())
	}
	for _, pt := range [][2]int{{0, 0}, {127, 0}, {0, 127}, {127, 127}} {
		_, _, _, alpha := img.At(pt[0], pt[1]).RGBA()
		if alpha != 0 {
			t.Fatalf("corner (%d,%d) alpha = %d, want 0", pt[0], pt[1], alpha)
		}
	}
}

func TestDongpianGatewayRetryLineDisambiguationAndProgressiveDanmaku(t *testing.T) {
	t.Parallel()
	const numWindows = 16
	const perWindowDelay = 60 * time.Millisecond

	var (
		homeAttempts atomic.Int32
		inFlight     atomic.Int32
		maxConc      atomic.Int32
		srvURL       string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			if err := verifyDongpianHMAC(r, testDongpianDefaultHMACSecret); err != nil {
				http.Error(w, err.Error(), http.StatusUnauthorized)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/feed/home":
			if homeAttempts.Add(1) == 1 {
				http.Error(w, `{"error":"upstream gateway busy"}`, http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte(`{"sections":[{"id":"s1","title":"热播","cards":[{"id":"av_retry_ok","title":"重试成功"}]}],"has_more":false}`))
		case r.URL.Path == "/v1/playback/resolve/tok_shared_prov":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"current_episode": map[string]any{"id": "ep_shared", "token": "tok_shared_prov", "display_name": "第1集"},
				"line_options": []map[string]any{
					{"id": "l_c_sd", "provider_id": "bytevod-cloudflare", "label": "海外-官方C", "url": "resolve://tk_c_sd", "resolve_required": true, "preference_weight": 950},
					{"id": "l_c_4k", "provider_id": "bytevod-cloudflare", "label": "4K海外-官方C", "url": "resolve://tk_c_4k", "resolve_required": true, "preference_weight": 900},
				},
			})
		case r.URL.Path == "/v1/playback/resolve-line":
			raw, _ := io.ReadAll(r.Body)
			if strings.Contains(string(raw), "tk_c_4k") {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"line": map[string]any{"id": "l_c_4k", "provider_id": "bytevod-cloudflare", "label": "4K海外-官方C", "url": srvURL + "/cdn/c_4k.m3u8", "url_kind": "m3u8"},
				})
			} else {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"line": map[string]any{"id": "l_c_sd", "provider_id": "bytevod-cloudflare", "label": "海外-官方C", "url": srvURL + "/cdn/c_sd.m3u8", "url_kind": "m3u8"},
				})
			}
		case r.URL.Path == "/v1/danmuku/episodes/av_ep_big/source":
			fmt.Fprintf(w, `{"status":"ready","manifestUrl":%q}`, srvURL+"/cdn/danmu/manifest.json")
		case r.URL.Path == "/cdn/danmu/manifest.json":
			var wins []map[string]any
			for i := range numWindows {
				wins = append(wins, map[string]any{
					"index": i,
					"url":   fmt.Sprintf("%s/cdn/danmu/win_%02d.json", srvURL, i),
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"windows": wins})
		case strings.HasPrefix(r.URL.Path, "/cdn/danmu/win_"):
			cur := inFlight.Add(1)
			for {
				prev := maxConc.Load()
				if cur <= prev || maxConc.CompareAndSwap(prev, cur) {
					break
				}
			}
			defer inFlight.Add(-1)
			time.Sleep(perWindowDelay)

			idxStr := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/cdn/danmu/win_"), ".json")
			idx, _ := strconv.Atoi(idxStr)
			baseMs := float64((numWindows - idx) * 10000)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"timeMs": baseMs + 500, "mode": 1, "color": 0xFFFFFF, "text": fmt.Sprintf("w%02d-b", idx)},
					{"timeMs": baseMs + 100, "mode": 1, "color": 0xFFFFFF, "text": fmt.Sprintf("w%02d-a", idx)},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	reg, err := NewRegistry(RegistryOptions{})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	defer reg.Close()

	inst, err := reg.NewInstance("dongpian", RuntimeConfig{BaseURL: srv.URL, Direct: true})
	if err != nil {
		t.Fatalf("NewInstance(dongpian): %v", err)
	}
	defer inst.Close()

	mc := inst.MediaClient()
	if mc == nil || mc.Timeout != 0 {
		t.Fatalf("MediaClient() = %+v, want non-nil zero-timeout streaming client", mc)
	}

	// 1. 503 single backoff retry succeeds transparently.
	hf, err := inst.HomeFeed(context.Background(), "")
	if err != nil || homeAttempts.Load() != 2 || len(hf.Sections) != 1 || hf.Sections[0].Cards[0].ID != "av_retry_ok" {
		t.Fatalf("HomeFeed after 503 retry = %+v, err=%v attempts=%d", hf, err, homeAttempts.Load())
	}

	// 2. Exact line ID/Label disambiguation on shared provider_id ("bytevod-cloudflare").
	res4K, err := inst.ResolvePlayable(context.Background(), "tok_shared_prov", "l_c_4k")
	if err != nil || res4K.Label != "4K海外-官方C" || !strings.HasSuffix(res4K.StreamURL, "/c_4k.m3u8") {
		t.Fatalf("ResolvePlayable(l_c_4k) = %+v, err=%v, want 4K海外-官方C", res4K, err)
	}

	// 3. Progressive multi-window DanmakuStream: window 0 arrives first, remaining 15 windows run concurrently.
	streamer, ok := inst.(DanmakuStreamer)
	if !ok {
		t.Fatalf("expected scriptInstance %T to implement DanmakuStreamer", inst)
	}
	start := time.Now()
	var batches []int
	var firstBatchAt time.Duration
	items, err := streamer.DanmakuStream(context.Background(), DanmakuRequest{EpisodeID: "av_ep_big"}, func(batch []DanmakuItem) {
		if len(batches) == 0 {
			firstBatchAt = time.Since(start)
		}
		batches = append(batches, len(batch))
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("DanmakuStream: %v", err)
	}
	if len(items) != numWindows*2 {
		t.Fatalf("DanmakuStream items = %d, want %d", len(items), numWindows*2)
	}
	var streamedTotal int
	for _, n := range batches {
		streamedTotal += n
	}
	if len(batches) < 2 || streamedTotal != numWindows*2 {
		t.Fatalf("DanmakuStream batches = %v (sum=%d), want >=2 progressive batches summing to %d", batches, streamedTotal, numWindows*2)
	}
	if firstBatchAt >= elapsed {
		t.Fatalf("first batch arrived at %v, want strictly before full completion %v", firstBatchAt, elapsed)
	}
	if maxConc.Load() < 2 {
		t.Fatalf("Danmaku window fetch max concurrency = %d, want >= 2 (elapsed=%v)", maxConc.Load(), elapsed)
	}
	if elapsed >= time.Duration(numWindows)*perWindowDelay {
		t.Fatalf("Danmaku elapsed = %v, not faster than sequential %v", elapsed, time.Duration(numWindows)*perWindowDelay)
	}
	for i := 1; i < len(items); i++ {
		if items[i].TimeMs < items[i-1].TimeMs {
			t.Fatalf("items not sorted at %d: %v < %v", i, items[i].TimeMs, items[i-1].TimeMs)
		}
	}
}

func TestDongpianGuestBootstrapFastQuotaFallbackMillisecondDanmakuAndStaleDiskUpgrade(t *testing.T) {
	t.Parallel()
	var (
		anonCalls        atomic.Int32
		resolveLineCalls atomic.Int32
		quotaExhausted   atomic.Bool
		srvURL           string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			if err := verifyDongpianHMAC(r, testDongpianDefaultHMACSecret); err != nil {
				http.Error(w, err.Error(), http.StatusUnauthorized)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/users/anonymous":
			anonCalls.Add(1)
			http.SetCookie(w, &http.Cookie{
				Name:  "ai_movie_session",
				Value: "guest_auto_tok",
				Path:  "/",
			})
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"object":"user.session","user":{"id":"u_guest","display_name":"开心观众"}}`)
		case r.URL.Path == "/v1/playback/resolve/tok_guyu_21":
			var lines []map[string]any
			for i := range 8 {
				lines = append(lines, map[string]any{
					"id":                fmt.Sprintf("l_off_%d", i),
					"provider_id":       fmt.Sprintf("bytevod-%d", i),
					"label":             fmt.Sprintf("1080P-官方%d", i),
					"url":               fmt.Sprintf("resolve://tk_off_%d", i),
					"url_kind":          "resolve_ticket",
					"resolve_required":  true,
					"preference_weight": 1000 - i,
				})
			}
			lines = append(lines, map[string]any{
				"id":                "l_hn",
				"provider_id":       "hongniu",
				"label":             "红牛资源",
				"url":               srvURL + "/cdn/hn.m3u8",
				"url_kind":          "m3u8",
				"resolve_required":  false,
				"preference_weight": 800,
			})
			_ = json.NewEncoder(w).Encode(map[string]any{
				"current_episode": map[string]any{"id": "ep_guyu_21", "token": "tok_guyu_21", "display_name": "第21集"},
				"line_options":    lines,
			})
		case r.URL.Path == "/v1/playback/resolve-line":
			resolveLineCalls.Add(1)
			if quotaExhausted.Load() {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = io.WriteString(w, `{"error":{"code":"token_quota_exceeded","message":"今日可用额度已用完"}}`)
				return
			}
			ck, err := r.Cookie("ai_movie_session")
			if err != nil || ck.Value == "" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"statusCode":401,"code":"playback_user_session_required","state":"login_required","message":"该内容需要登录后播放"}`)
				return
			}
			var req struct {
				Ticket string `json:"ticket"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"line": map[string]any{
					"id":               "l_off_0",
					"provider_id":      "bytevod-0",
					"label":            "1080P-官方0",
					"url":              srvURL + "/cdn/" + req.Ticket + ".mp4",
					"url_kind":         "mp4",
					"resolve_required": false,
				},
			})
		case r.URL.Path == "/v1/danmuku/episodes/ep_millis_big/source":
			fmt.Fprintf(w, `{"protocol":"aimovie.danmu-source.v1","episodeId":"ep_millis_big","status":"ready","manifestUrl":%q}`, srvURL+"/cdn/dm/manifest.json")
		case r.URL.Path == "/cdn/dm/manifest.json":
			var segs []map[string]any
			for i := range 9 {
				segs = append(segs, map[string]any{
					"from_ms": i * 300000,
					"to_ms":   (i + 1) * 300000,
					"count":   5200,
					"url":     fmt.Sprintf("%s/cdn/dm/seg_%d.json", srvURL, i),
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"schema_version":      "danmuku.manifest.v1",
				"timebase":            "milliseconds",
				"duration_ms":         2700000,
				"comment_count":       46800,
				"segment_duration_ms": 300000,
				"segments":            segs,
			})
		case strings.HasPrefix(r.URL.Path, "/cdn/dm/seg_"):
			idxStr := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/cdn/dm/seg_"), ".json")
			idx, _ := strconv.Atoi(idxStr)
			fromMs := idx * 300000
			items := make([][]any, 5200)
			for j := range items {
				tMs := fromMs + j*50 + 39
				items[j] = []any{tMs, 1, 16777215, 25, "修仙弹幕", fmt.Sprintf("dmc_%d_%d", idx, j)}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"schema_version": "danmuku.segment.v1",
				"timebase":       "milliseconds",
				"from_ms":        fromMs,
				"to_ms":          fromMs + 300000,
				"items":          items,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	ctx := context.Background()
	profileDir := t.TempDir()
	inst := newTestDongpianInstance(t, srv.URL, profileDir)

	res, err := inst.ResolvePlayable(ctx, "tok_guyu_21", "")
	if err != nil {
		t.Fatalf("ResolvePlayable with auto guest session: %v", err)
	}
	if res.ProviderID != "bytevod-0" || res.Label != "1080P-官方0" || anonCalls.Load() != 1 || resolveLineCalls.Load() != 2 {
		t.Fatalf("unexpected guest-bootstrapped stream: res=%+v anon=%d resolveLine=%d", res, anonCalls.Load(), resolveLineCalls.Load())
	}

	resolveLineCalls.Store(0)
	quotaExhausted.Store(true)
	fb, err := inst.ResolvePlayable(ctx, "tok_guyu_21", "")
	if err != nil {
		t.Fatalf("ResolvePlayable quota short-circuit fallback: %v", err)
	}
	if fb.ProviderID != "hongniu" || resolveLineCalls.Load() != 1 {
		t.Fatalf("expected instant direct fallback after 1 quota 429 (not 8 serial retries): fb=%+v resolveLineCalls=%d", fb, resolveLineCalls.Load())
	}

	dm, err := inst.Danmaku(ctx, DanmakuRequest{EpisodeID: "ep_millis_big"})
	if err != nil {
		t.Fatalf("46,800-item millisecond Danmaku failed: %v", err)
	}
	if len(dm) != 46800 {
		t.Fatalf("Danmaku count = %d, want 46800", len(dm))
	}
	if dm[0].TimeMs != 39 || dm[len(dm)-1].TimeMs >= 2700000 {
		t.Fatalf("millisecond timebase scaled wrongly: first=%.0f last=%.0f", dm[0].TimeMs, dm[len(dm)-1].TimeMs)
	}

	pluginsDir := filepath.Join(t.TempDir(), "plugins")
	staleDir := filepath.Join(pluginsDir, "dongpian")
	if err := os.MkdirAll(staleDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staleDir, "manifest.json"), []byte(`{"id":"dongpian","version":"0.1.0","name":"MyDongpian","label":"旧版懂片帝","entry":"plugin.ts"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staleDir, "plugin.ts"), []byte(`export async function homeFeed() { return { sections: [] }; }`), 0o600); err != nil {
		t.Fatal(err)
	}
	regUpgrade, err := NewRegistry(RegistryOptions{PluginsDir: pluginsDir})
	if err != nil {
		t.Fatalf("NewRegistry with stale disk copy: %v", err)
	}
	defer regUpgrade.Close()
	mUp, ok := regUpgrade.Manifest("dongpian")
	if !ok || !mUp.Builtin || CompareVersions(mUp.Version, "0.1.3") < 0 {
		t.Fatalf("stale disk plugin overshadowed newer builtin: %+v", mUp)
	}
}

func buildTestHEVCTSSegment(videoBytesBeforeAudio int) []byte {
	const (
		pmtPID   = 0x1000
		videoPID = 0x0100
		audioPID = 0x0101
	)
	var out bytes.Buffer
	cc := map[uint16]byte{}
	writePackets := func(pid uint16, payload []byte, psi bool) {
		first := true
		for len(payload) > 0 || first {
			var pkt [188]byte
			pkt[0] = 0x47
			pkt[1] = byte((pid >> 8) & 0x1F)
			if first {
				pkt[1] |= 0x40
			}
			pkt[2] = byte(pid & 0xFF)
			c := cc[pid] & 0x0F
			cc[pid] = (c + 1) & 0x0F

			var chunk []byte
			if psi && first {
				maxPay := 183
				if len(payload) <= maxPay {
					chunk = payload
					payload = nil
				} else {
					chunk = payload[:maxPay]
					payload = payload[maxPay:]
				}
				padLen := 184 - (1 + len(chunk))
				if padLen == 0 {
					pkt[3] = 0x10 | c
					pkt[4] = 0x00
					copy(pkt[5:], chunk)
				} else {
					pkt[3] = 0x30 | c
					pkt[4] = byte(padLen - 1)
					for i := 5; i < 4+padLen; i++ {
						pkt[i] = 0xFF
					}
					pkt[4+padLen] = 0x00
					copy(pkt[5+padLen:], chunk)
				}
			} else {
				if len(payload) >= 184 {
					chunk = payload[:184]
					payload = payload[184:]
					pkt[3] = 0x10 | c
					copy(pkt[4:], chunk)
				} else {
					chunk = payload
					payload = nil
					padLen := 184 - len(chunk)
					pkt[3] = 0x30 | c
					pkt[4] = byte(padLen - 1)
					for i := 5; i < 4+padLen; i++ {
						pkt[i] = 0xFF
					}
					copy(pkt[4+padLen:], chunk)
				}
			}
			out.Write(pkt[:])
			first = false
			if len(payload) == 0 {
				break
			}
		}
	}

	pat := []byte{
		0x00, 0xB0, 0x0D, 0x00, 0x01, 0xC1, 0x00, 0x00,
		0x00, 0x01, byte(0xE0 | ((pmtPID >> 8) & 0x1F)), byte(pmtPID & 0xFF),
		0x00, 0x00, 0x00, 0x00,
	}
	writePackets(0x0000, pat, true)

	pmt := []byte{
		0x02, 0xB0, 0x17, 0x00, 0x01, 0xC1, 0x00, 0x00,
		byte(0xE0 | ((videoPID >> 8) & 0x1F)), byte(videoPID & 0xFF),
		0xF0, 0x00,
		0x24, byte(0xE0 | ((videoPID >> 8) & 0x1F)), byte(videoPID & 0xFF), 0xF0, 0x00,
		0x0F, byte(0xE0 | ((audioPID >> 8) & 0x1F)), byte(audioPID & 0xFF), 0xF0, 0x00,
		0x00, 0x00, 0x00, 0x00,
	}
	writePackets(pmtPID, pmt, true)

	var vElem bytes.Buffer
	vElem.Write([]byte{0x00, 0x00, 0x00, 0x01, 0x40, 0x01, 0x0C, 0x01, 0xFF, 0xFF})
	vElem.Write([]byte{0x00, 0x00, 0x00, 0x01, 0x42, 0x01, 0x01, 0x01, 0x60, 0x00, 0x00, 0x03, 0x00, 0x90, 0x00, 0x00, 0x03, 0x00, 0x00, 0x03, 0x00, 0x78})
	vElem.Write([]byte{0x00, 0x00, 0x00, 0x01, 0x44, 0x01, 0xC1, 0x73, 0xD1, 0x89})
	vElem.Write([]byte{0x00, 0x00, 0x00, 0x01, 0x26, 0x01})
	for vElem.Len() < videoBytesBeforeAudio {
		vElem.WriteByte(0x5A)
	}
	vPES := append([]byte{0x00, 0x00, 0x01, 0xE0, 0x00, 0x00, 0x80, 0x80, 0x05, 0x21, 0x00, 0x01, 0x00, 0x01}, vElem.Bytes()...)
	writePackets(videoPID, vPES, false)

	adtsPayload := []byte{0x21, 0x10, 0x04, 0x60, 0x8C, 0x1C}
	frameLen := 7 + len(adtsPayload)
	adts := []byte{
		0xFF, 0xF1,
		0x4C,
		byte(0x80 | ((frameLen >> 11) & 0x03)),
		byte((frameLen >> 3) & 0xFF),
		byte(((frameLen & 0x07) << 5) | 0x1F),
		0xFC,
	}
	adts = append(adts, adtsPayload...)
	aPES := append([]byte{0x00, 0x00, 0x01, 0xC0, 0x00, byte(8 + len(adts)), 0x80, 0x80, 0x05, 0x21, 0x00, 0x01, 0x00, 0x01}, adts...)
	writePackets(audioPID, aPES, false)

	return out.Bytes()
}

func TestDongpianLegacyHostSkipsSilent4KHEVCAndDemotesAdSpliceDirectLines(t *testing.T) {
	t.Parallel()

	fanrenSeg := buildTestHEVCTSSegment(310 << 10)
	guyuSeg := buildTestHEVCTSSegment(16 << 10)

	var (
		fanrenProbeHits atomic.Int32
		fanren4KTickets atomic.Int32
		srvURL          string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			if err := verifyDongpianHMAC(r, testDongpianDefaultHMACSecret); err != nil {
				http.Error(w, err.Error(), http.StatusUnauthorized)
				return
			}
		}
		switch r.URL.Path {
		case "/v1/playback/resolve/tok_fanren_49":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"current_episode": map[string]any{"id": "ep_fanren_49", "token": "tok_fanren_49", "display_name": "第49集"},
				"line_options": []map[string]any{
					{"id": "l_4k_y", "provider_id": "bytevod-lv5", "label": "专享4K-Y", "url": "resolve://tk_fanren_4k", "resolve_required": true, "preference_weight": 980, "quality": "4K"},
					{"id": "l_off_s", "provider_id": "bytevod-lv3", "label": "1080P-官方S", "url": "resolve://tk_fanren_1080", "resolve_required": true, "preference_weight": 960, "quality": "1080P"},
					{"id": "l_yy", "provider_id": "yyzy1080", "label": "优酷", "url": srvURL + "/cdn/yyzy.m3u8", "url_kind": "m3u8", "resolve_required": false, "preference_weight": 860},
					{"id": "l_hn", "provider_id": "hongniu", "label": "红牛资源", "url": srvURL + "/cdn/hongniu.m3u8", "url_kind": "m3u8", "resolve_required": false, "preference_weight": 800},
				},
			})
		case "/v1/playback/resolve/tok_guyu_21":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"current_episode": map[string]any{"id": "ep_guyu_21", "token": "tok_guyu_21", "display_name": "第21集"},
				"line_options": []map[string]any{
					{"id": "l_4k_y", "provider_id": "bytevod-lv5", "label": "专享4K-Y", "url": "resolve://tk_guyu_4k", "resolve_required": true, "preference_weight": 940, "quality": "4K"},
					{"id": "l_off_s", "provider_id": "bytevod-lv3", "label": "1080P-官方S", "url": "resolve://tk_fanren_1080", "resolve_required": true, "preference_weight": 960, "quality": "1080P"},
				},
			})
		case "/v1/playback/resolve-line":
			w.Header().Set("Content-Type", "application/json")
			var req struct {
				Ticket string `json:"ticket"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.WriteHeader(http.StatusCreated)
			switch req.Ticket {
			case "tk_fanren_4k":
				fanren4KTickets.Add(1)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"line": map[string]any{"id": "l_4k_y", "provider_id": "bytevod-lv5", "label": "专享4K-Y", "url": srvURL + "/cdn/fanren_4k.m3u8", "url_kind": "m3u8", "quality": "4K"},
				})
			case "tk_guyu_4k":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"line": map[string]any{"id": "l_4k_y", "provider_id": "bytevod-lv5", "label": "专享4K-Y", "url": srvURL + "/cdn/guyu_4k.m3u8", "url_kind": "m3u8", "quality": "4K"},
				})
			case "tk_fanren_1080":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"line": map[string]any{"id": "l_off_s", "provider_id": "bytevod-lv3", "label": "1080P-官方S", "url": srvURL + "/cdn/fanren_1080.mp4", "url_kind": "mp4", "quality": "1080P"},
				})
			default:
				http.Error(w, "unknown ticket", http.StatusBadRequest)
			}
		case "/cdn/fanren_4k.m3u8":
			fanrenProbeHits.Add(1)
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprintf(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:6\n#EXTINF:5.0,\n%s/cdn/fanren_seg0.ts\n#EXT-X-ENDLIST\n", srvURL)
		case "/cdn/fanren_seg0.ts":
			fanrenProbeHits.Add(1)
			http.ServeContent(w, r, "fanren_seg0.ts", time.Time{}, bytes.NewReader(fanrenSeg))
		case "/cdn/guyu_4k.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprintf(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:6\n#EXTINF:5.0,\n%s/cdn/guyu_seg0.ts\n#EXT-X-ENDLIST\n", srvURL)
		case "/cdn/guyu_seg0.ts":
			http.ServeContent(w, r, "guyu_seg0.ts", time.Time{}, bytes.NewReader(guyuSeg))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	ctx := context.Background()

	legacyInst := newTestDongpianInstance(t, srv.URL, "")
	legacyInst.(*scriptInstance).legacyHostConfig = true

	epMeta, err := legacyInst.ResolveEpisode(ctx, "tok_fanren_49")
	if err != nil {
		t.Fatalf("ResolveEpisode: %v", err)
	}
	if len(epMeta.Lines) != 4 || epMeta.Lines[2].ProviderID != "hongniu" || epMeta.Lines[3].ProviderID != "yyzy1080" {
		t.Fatalf("expected clean direct line hongniu sorted ahead of ad-spliced yyzy1080, got %+v", epMeta.Lines)
	}

	autoRes, err := legacyInst.ResolvePlayable(ctx, "tok_fanren_49", "")
	if err != nil {
		t.Fatalf("legacy auto ResolvePlayable: %v", err)
	}
	if autoRes.ProviderID != "bytevod-lv3" || autoRes.URLKind != "mp4" || fanren4KTickets.Load() != 0 {
		t.Fatalf("legacy auto-select should pick 1080P MP4 before 4K HEVC without burning 4K ticket: res=%+v 4kTickets=%d", autoRes, fanren4KTickets.Load())
	}

	saved4KRes, err := legacyInst.ResolvePlayable(ctx, "tok_fanren_49", "bytevod-lv5")
	if err != nil {
		t.Fatalf("legacy saved-4K ResolvePlayable: %v", err)
	}
	if saved4KRes.ProviderID != "bytevod-lv3" || saved4KRes.URLKind != "mp4" || fanrenProbeHits.Load() < 2 {
		t.Fatalf("legacy host must skip silent-on-v0.3.1 4K HEVC and fall back to audible 1080P-官方S: res=%+v probeHits=%d", saved4KRes, fanrenProbeHits.Load())
	}

	if _, err := legacyInst.ResolveLine(ctx, "resolve://tk_fanren_4k"); err == nil {
		t.Fatal("legacy ResolveLine should reject 4K HEVC stream whose first 128 KiB lacks audio frames")
	}

	audible4KRes, err := legacyInst.ResolvePlayable(ctx, "tok_guyu_21", "bytevod-lv5")
	if err != nil {
		t.Fatalf("legacy audible-4K ResolvePlayable: %v", err)
	}
	if audible4KRes.ProviderID != "bytevod-lv5" || !strings.HasSuffix(audible4KRes.StreamURL, "/guyu_4k.m3u8") {
		t.Fatalf("legacy host should keep 4K HEVC when audio arrives within first 128 KiB: got %+v", audible4KRes)
	}

	modernInst := newTestDongpianInstance(t, srv.URL, "")
	fanrenProbeHits.Store(0)
	modern4KRes, err := modernInst.ResolvePlayable(ctx, "tok_fanren_49", "bytevod-lv5")
	if err != nil {
		t.Fatalf("modern 4K ResolvePlayable: %v", err)
	}
	if modern4KRes.ProviderID != "bytevod-lv5" || !strings.HasSuffix(modern4KRes.StreamURL, "/fanren_4k.m3u8") || fanrenProbeHits.Load() != 0 {
		t.Fatalf("modern host with hevcAudioProbe should keep 4K HEVC with zero plugin probe overhead: res=%+v probeHits=%d", modern4KRes, fanrenProbeHits.Load())
	}
}

// #1109: a TLS endpoint on the user's path spoke HTTP/2 as soon as the client
// offered h2 in ALPN, without announcing it, so Go read the server's SETTINGS
// frame as an HTTP/1.1 status line ("malformed HTTP response \x00\x00\x12\x04…").
// curl and .NET, which offer only http/1.1, worked on the same machine.
func TestDongpianFallsBackToHTTP1WhenServerSpeaksUnannouncedHTTP2(t *testing.T) {
	t.Parallel()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := verifyDongpianHMAC(r, testDongpianDefaultHMACSecret); err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"movie.suggestions","suggestions":[{"label":"凡人修仙传","subtitle":"2020 · 动漫","target":{"variant_id":"av_fanren","direct_playable":true}}]}`)
	})
	certSrv := httptest.NewTLSServer(http.NotFoundHandler())
	certs := certSrv.TLS.Certificates
	roots := certSrv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	certSrv.Close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h1Conns := make(chan net.Conn)
	h1 := &http.Server{Handler: handler}
	go h1.Serve(&chanListener{conns: h1Conns, done: make(chan struct{}), addr: ln.Addr()})
	t.Cleanup(func() { ln.Close(); h1.Close() })
	var h2Offers, h1Offers atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				var offered []string
				tc := tls.Server(c, &tls.Config{Certificates: certs, GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
					offered = hello.SupportedProtos
					return nil, nil
				}})
				if tc.Handshake() != nil {
					c.Close()
					return
				}
				if slices.Contains(offered, "h2") {
					h2Offers.Add(1)
					(&http2.Server{}).ServeConn(tc, &http2.ServeConnOpts{Handler: handler})
					tc.Close()
					return
				}
				h1Offers.Add(1)
				h1Conns <- tc
			}()
		}
	}()

	inst := newTestDongpianInstance(t, "https://"+ln.Addr().String(), "")
	host := inst.(*scriptInstance).net
	for _, tr := range []*http.Transport{host.tr, host.h1} {
		if tr.TLSClientConfig == nil {
			tr.TLSClientConfig = &tls.Config{}
		}
		tr.TLSClientConfig.RootCAs = roots
	}
	for _, q := range []string{"凡人", "仙逆"} {
		items, err := inst.Suggest(context.Background(), q)
		if err != nil {
			t.Fatalf("Suggest(%q): %v", q, err)
		}
		if len(items) != 1 || items[0].VariantID != "av_fanren" {
			t.Fatalf("Suggest(%q) = %+v", q, items)
		}
	}
	if h2Offers.Load() != 1 || h1Offers.Load() == 0 {
		t.Fatalf("want one h2 attempt then HTTP/1.1 only, got h2=%d h1=%d", h2Offers.Load(), h1Offers.Load())
	}
}

type chanListener struct {
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
	addr  net.Addr
}

func (l *chanListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}
func (l *chanListener) Close() error   { l.once.Do(func() { close(l.done) }); return nil }
func (l *chanListener) Addr() net.Addr { return l.addr }

// www.dongpian.ai answers mode=preview with the first page whatever the
// cursor, so 加载更多 brought the same shelves again; mode=page goes on.
func TestDongpianHomeFeedPagesToTheEnd(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if q := r.URL.Query(); q.Get("mode") == "page" && q.Get("cursor") == "offset6" {
			_, _ = io.WriteString(w, `{"sections":[{"id":"cold","title":"冷门好片","cards":[{"id":"av_2","title":"第二页"}]}],"meta":{"mode":"page"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"sections":[{"id":"high","title":"高分电影","cards":[{"id":"av_1","title":"第一页"}]}],"next_cursor":"offset6","meta":{"mode":"preview","next_cursor":"offset6"}}`)
	}))
	defer srv.Close()
	reg, err := NewRegistry(RegistryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	inst, err := reg.NewInstance("dongpian", RuntimeConfig{BaseURL: srv.URL, Direct: true})
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close()

	first, err := inst.HomeFeed(context.Background(), "")
	if err != nil || len(first.Sections) != 1 || first.Sections[0].ID != "high" || !first.HasMore {
		t.Fatalf("first page = %+v, err=%v", first, err)
	}
	second, err := inst.HomeFeed(context.Background(), first.NextCursor)
	if err != nil || len(second.Sections) != 1 || second.Sections[0].ID != "cold" || second.HasMore {
		t.Fatalf("second page = %+v, err=%v; want 冷门好片 and the end", second, err)
	}
}
