// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package fq

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRemovedRecentStaysHiddenAcrossRestartAndCloudSync(t *testing.T) {
	dir := t.TempDir()
	st, err := NewStore(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"1", "2"} {
		if _, err := st.SetProgress(ShelfItem{BookID: id, LastItemID: "100"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.RemoveRecent(BuiltinSourceID, "1"); err != nil {
		t.Fatal(err)
	}
	st, err = NewStore(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := st.MergeCloudShelf([]ShelfItem{{BookID: "1"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.MergeCloudProgress([]CloudProgress{{BookID: "1", ItemID: "200", UpdatedAt: time.Now().Add(time.Hour)}}); err != nil {
		t.Fatal(err)
	}
	if got := st.ListRecent(0); len(got) != 1 || got[0].BookID != "2" {
		t.Fatalf("recent after sync = %+v", got)
	}
	if got := st.ListShelf(); len(got) != 1 || got[0].LastItemID != "200" {
		t.Fatalf("shelf progress after sync = %+v", got)
	}
}

func TestStoreAtomicBookmarksAndExportImportMerge(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	now := base

	st, err := NewStore(dir, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddToShelf(ShelfItem{BookID: "b1", Title: "书一", Author: "甲"}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, shelfFileName))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("shelf file mode = %o, want 0600", perm)
		}
	}

	now = base.Add(time.Minute)
	if _, err := st.SetProgress(ShelfItem{BookID: "b1", LastItemID: "c5", LastTitle: "第五章", LastOrder: 5, ParagraphIndex: 12}); err != nil {
		t.Fatal(err)
	}
	bm, err := st.AddBookmark(Bookmark{BookID: "b1", ItemID: "c5", ParagraphIndex: 12, Snippet: "关键伏笔", Note: "记住"})
	if err != nil || bm.ID == "" {
		t.Fatalf("AddBookmark failed: bm=%+v err=%v", bm, err)
	}

	exported, err := st.ExportJSON()
	if err != nil {
		t.Fatal(err)
	}

	// Build a second store with one older and one newer entry for merge verification.
	dir2 := t.TempDir()
	st2, err := NewStore(dir2, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	now = base.Add(10 * time.Minute)
	if _, err := st2.AddToShelf(ShelfItem{BookID: "b1", Title: "书一（更新）", LastItemID: "c9", LastOrder: 9}); err != nil {
		t.Fatal(err)
	}
	// Importing older b1 from exported should NOT overwrite newer b1 in st2,
	// while new bookmark bm SHOULD be imported.
	nItems, nBms, err := st2.ImportJSON(exported)
	if err != nil {
		t.Fatal(err)
	}
	if nItems != 0 || nBms != 1 {
		t.Fatalf("import counts = (%d, %d), want (0, 1)", nItems, nBms)
	}
	gotB1, _ := st2.GetShelfItem("", "b1")
	if gotB1.LastItemID != "c9" {
		t.Fatalf("older import overwrote newer progress: %+v", gotB1)
	}

	// Remove from shelf preserves recent reading history.
	if err := st.RemoveFromShelf("", "b1"); err != nil {
		t.Fatal(err)
	}
	if len(st.ListShelf()) != 0 {
		t.Fatalf("expected empty shelf after removal")
	}
	if rec := st.ListRecent(10); len(rec) != 1 || rec[0].BookID != "b1" {
		t.Fatalf("expected b1 preserved in ListRecent, got %+v", rec)
	}

	if err := st.DeleteBookmark(bm.ID); err != nil {
		t.Fatal(err)
	}
	if len(st.ListBookmarks("", "b1")) != 0 {
		t.Fatal("expected bookmark deleted")
	}

	// Reload from disk.
	reloaded, err := NewStore(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.ListRecent(10)) != 1 {
		t.Fatal("reloaded store lost recent history")
	}

	// Invalid schema version rejected.
	if _, _, err := st.ImportJSON([]byte(`{"version":99,"items":[]}`)); err == nil {
		t.Fatal("expected unsupported version error")
	}

	// Files users pick by mistake (#341) say so instead of importing nothing.
	for name, raw := range map[string]string{
		"book source export": `{"version":1,"sources":[{"id":"s","name":"S","base_url":"https://s.example"}]}`,
		"single book source": `{"id":"s","name":"S","base_url":"https://s.example"}`,
		"novel text json":    `{"title":"书名","chapters":[{"title":"第一章","content":"正文"}]}`,
		"json array":         `[{"bookSourceName":"S"}]`,
		"not json":           "第一章 正文",
	} {
		if _, _, err := st.ImportJSON([]byte(raw)); !errors.Is(err, ErrNotShelfBackup) {
			t.Errorf("%s: err = %v, want ErrNotShelfBackup", name, err)
		}
	}
	if _, _, err := st.ImportJSON([]byte(`{"version":1,"items":null}`)); err != nil {
		t.Fatalf("empty shelf backup rejected: %v", err)
	}
	if _, _, err := st.ImportJSON(make([]byte, maxShelfImportSize+1)); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("oversized import: err = %v, want ErrPayloadTooLarge", err)
	}
}

func TestDiskCacheLRUEvictionPathTraversalAndInBookSearch(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

	// Measure one encoded chapter size so we set a tight 2.5x limit.
	sample := &ChapterContent{
		BookID:     "7001",
		ItemID:     "1",
		Title:      "第一章",
		Order:      1,
		Paragraphs: []string{strings.Repeat("风起云涌", 50) + " 特殊关键词 " + strings.Repeat("云淡风轻", 20)},
	}
	raw, _ := json.Marshal(sample)
	limit := int64(len(raw)*2 + len(raw)/2)

	c, err := NewDiskCache(dir, limit, DefaultDirectoryTTL, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}

	// Path traversal rejected strictly on built-in IDs.
	for _, bad := range []string{"", "../secret", "a/b", `a\b`, "bad\x00id", "123.json"} {
		if err := c.PutChapter("", bad, "1", sample); !errors.Is(err, ErrInvalidID) {
			t.Fatalf("bookID %q: got err=%v, want ErrInvalidID", bad, err)
		}
		if err := c.PutChapter("", "7001", bad, sample); !errors.Is(err, ErrInvalidID) {
			t.Fatalf("itemID %q: got err=%v, want ErrInvalidID", bad, err)
		}
	}

	// Custom source non-alphanumeric ID hashes safely to sha256 without error (unless containing '..').
	if err := c.PutChapter("my_src", "novel:abc?id=1", "ch:1", sample); err != nil {
		t.Fatalf("custom source sha256 key failed: %v", err)
	}
	if err := c.Clear(); err != nil {
		t.Fatal(err)
	}

	// Write c1 (t=0), c2 (t=1), touch c1 (t=2), write c3 (t=3) -> c2 must be evicted, c1 & c3 kept.
	c1 := *sample
	c2 := *sample
	c2.ItemID, c2.Order, c2.Title = "2", 2, "第二章"
	c3 := *sample
	c3.ItemID, c3.Order, c3.Title = "3", 3, "第三章"
	c3.Paragraphs = []string{strings.Repeat("云海翻腾", 50) + " 第三章特殊关键词 " + strings.Repeat("山高水长", 20)}

	if err := c.PutChapter("", "7001", "1", &c1); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	if err := c.PutChapter("", "7001", "2", &c2); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	if _, ok, err := c.GetChapter("", "7001", "1"); err != nil || !ok {
		t.Fatalf("expected c1 hit: ok=%v err=%v", ok, err)
	}
	now = now.Add(time.Second)
	if err := c.PutChapter("", "7001", "3", &c3); err != nil {
		t.Fatal(err)
	}

	if _, ok, _ := c.GetChapter("", "7001", "2"); ok {
		t.Fatal("expected c2 (LRU) to be evicted")
	}
	if _, ok, _ := c.GetChapter("", "7001", "1"); !ok {
		t.Fatal("expected touched c1 to survive LRU eviction")
	}
	if _, ok, _ := c.GetChapter("", "7001", "3"); !ok {
		t.Fatal("expected newest c3 to survive")
	}
	st := c.Stats()
	if !st.Enabled || st.Files != 2 || st.Bytes > limit {
		t.Fatalf("unexpected cache stats: %+v (limit=%d)", st, limit)
	}

	// In-book search across cached chapters via Service.
	svc := &Service{cache: c}
	hits, err := svc.SearchCachedBook("", "7001", "特殊关键词", 10)
	if err != nil || len(hits) != 2 || hits[0].ItemID != "1" || hits[1].ItemID != "3" {
		t.Fatalf("SearchCachedBook = %+v, err=%v", hits, err)
	}

	// CacheLimitMB == 0 disables disk cache.
	disabledCfg := DefaultConfig(t.TempDir())
	disabledCfg.CacheLimitMB = 0
	disabledCfg.DisableOHG = true
	dsvc, err := NewService(disabledCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer dsvc.Close()
	if dsvc.CacheStats().Enabled {
		t.Fatal("expected CacheLimitMB=0 to disable disk cache")
	}
}

func TestAuthCookieValidationSecretStoreAndVerify(t *testing.T) {
	var mode string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/reader/user/info" {
			http.NotFound(w, r)
			return
		}
		if mode == "expired" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if !strings.Contains(r.Header.Get("Cookie"), "sessionid=tok123") {
			t.Errorf("missing cookie header: %q", r.Header.Get("Cookie"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{
				"user_id":    "u888",
				"nickname":   "书虫一号",
				"avatar_url": "https://img/u.png",
				"is_vip":     true,
			},
		})
	}))
	defer srv.Close()

	secrets := NewMemorySecretStore()
	am, err := NewAuthManager(secrets, srv.Client(), nil, srv.URL, "", nil)
	if err != nil {
		t.Fatal(err)
	}

	// Reject CRLF / control chars / non-ASCII / zero allowlisted cookies.
	for _, bad := range []string{
		"sessionid=abc\r\nX-Injected: 1",
		"sessionid=abc\nfoo=bar",
		"sessionid=中文",
		"unknown_cookie=123",
		"",
	} {
		if _, err := am.SetCookieString(bad); !errors.Is(err, ErrInvalidCookie) {
			t.Fatalf("cookie %q: got err=%v, want ErrInvalidCookie", bad, err)
		}
	}

	status, err := am.SetCookieString("Cookie: sid_tt=s1; evil=dropme; sessionid=tok123")
	if err != nil {
		t.Fatal(err)
	}
	if !status.Authenticated || status.CookieCount != 2 {
		t.Fatalf("unexpected status: %+v", status)
	}
	if hdr := am.CookieHeader(); hdr != "sessionid=tok123; sid_tt=s1" {
		t.Fatalf("unexpected header: %q", hdr)
	}
	// Verify Status JSON never leaks raw secret values.
	statusJSON, _ := json.Marshal(status)
	if strings.Contains(string(statusJSON), "tok123") || strings.Contains(string(statusJSON), "s1") {
		t.Fatalf("AuthStatus leaked cookie value: %s", string(statusJSON))
	}

	verified, err := am.VerifyWebSession(context.Background())
	if err != nil || verified.Nickname != "书虫一号" || !verified.IsVIP || verified.UserID != "u888" {
		t.Fatalf("VerifyWebSession failed: status=%+v err=%v", verified, err)
	}

	// Reload from same SecretStore.
	reloaded, err := NewAuthManager(secrets, srv.Client(), nil, srv.URL, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Status().Nickname != "书虫一号" {
		t.Fatalf("reloaded auth status lost user info: %+v", reloaded.Status())
	}

	// 401 marks session expired and stops sending cookies.
	mode = "expired"
	expStatus, err := reloaded.VerifyWebSession(context.Background())
	if !errors.Is(err, ErrSessionExpired) || !expStatus.Expired || expStatus.Authenticated {
		t.Fatalf("expected expired status: status=%+v err=%v", expStatus, err)
	}
	if reloaded.CookieHeader() != "" {
		t.Fatal("expired session must not emit CookieHeader")
	}

	if err := reloaded.Clear(); err != nil {
		t.Fatal(err)
	}
	if reloaded.Status().CookieCount != 0 {
		t.Fatal("Clear did not remove cookies")
	}
}

func TestSidecarLoopbackGuardShapesAndWebFallback(t *testing.T) {
	// Guard tests.
	for _, cfg := range []SidecarConfig{
		{BaseURL: "http://example.com:8080"},
		{BaseURL: "http://192.168.1.50:8080"},
		{BaseURL: "http://169.254.169.254/latest"},
		{BaseURL: "http://169.254.169.254/latest", AllowRemote: true},
		{BaseURL: "http://[fe80::1]:8080", AllowRemote: true},
		{BaseURL: "http://[fd00:ec2::254]/", AllowRemote: true},
		{BaseURL: "http://0.0.0.0:8080", AllowRemote: true},
	} {
		if err := ValidateSidecarConfig(cfg); !errors.Is(err, ErrSSRFBlocked) {
			t.Fatalf("cfg %+v: got err=%v, want ErrSSRFBlocked", cfg, err)
		}
	}
	for _, cfg := range []SidecarConfig{
		{BaseURL: "http://127.0.0.1:8080"},
		{BaseURL: "http://[::1]:8080"},
		{BaseURL: "http://localhost:8080"},
		{BaseURL: "https://sidecar.example.com", AllowRemote: true},
	} {
		if err := ValidateSidecarConfig(cfg); err != nil {
			t.Fatalf("expected valid sidecar cfg %+v, got %v", cfg, err)
		}
	}

	var scMode string
	sidecarSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			t.Errorf("Fanqie web cookies leaked to sidecar: %q", r.Header.Get("Cookie"))
		}
		if r.Header.Get("Authorization") != "Bearer secret-tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/health" {
			w.WriteHeader(http.StatusOK)
			return
		}
		switch scMode {
		case "unwrapped":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"title":   "第一章（Sidecar）",
				"content": "<p>完整正文<script>bad()</script></p><p>第二段</p>",
				"next_id": "102",
			})
		case "wrapped":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"title":      "第二章（Wrapped）",
					"paragraphs": []string{"<b>段落一</b>", "段落二"},
					"prev_id":    "101",
				},
			})
		default:
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer sidecarSrv.Close()

	webSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><script>window.__INITIAL_STATE__ = {"reader":{"chapterData":{"bookId":"b1","itemId":"103","title":"第三章（Web回退）","content":"<p>Web SSR 回退内容</p>"}}};</script></html>`)
	}))
	defer webSrv.Close()

	cfg := DefaultConfig(t.TempDir())
	cfg.WebBaseURL = webSrv.URL
	cfg.DisableOHG = true
	cfg.QPS = 100
	cfg.Burst = 50
	cfg.Sidecar = SidecarConfig{BaseURL: sidecarSrv.URL, Token: "secret-tok"}
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	_, _ = svc.SetAuthCookieString("sessionid=must-not-leak")

	health := svc.TestSidecar(context.Background())
	if !health.Enabled || !health.Healthy || health.StatusCode != 200 {
		t.Fatalf("unexpected sidecar health: %+v", health)
	}

	scMode = "unwrapped"
	ch1, err := svc.Chapter(context.Background(), "", "b1", "101", false)
	if err != nil || ch1.SourceName != SourceSidecar || len(ch1.Paragraphs) != 2 || ch1.Paragraphs[0] != "完整正文" || ch1.NextItemID != "102" {
		t.Fatalf("unexpected unwrapped sidecar chapter: ch=%+v err=%v", ch1, err)
	}

	scMode = "wrapped"
	ch2, err := svc.Chapter(context.Background(), "", "b1", "102", false)
	if err != nil || ch2.SourceName != SourceSidecar || len(ch2.Paragraphs) != 2 || ch2.Paragraphs[0] != "段落一" || ch2.PrevItemID != "101" {
		t.Fatalf("unexpected wrapped sidecar chapter: ch=%+v err=%v", ch2, err)
	}

	// Sidecar failure falls back transparently to Web SSR.
	scMode = "fail"
	ch3, err := svc.Chapter(context.Background(), "", "b1", "103", false)
	if err != nil || ch3.SourceName != SourceWeb || len(ch3.Paragraphs) != 1 || ch3.Paragraphs[0] != "Web SSR 回退内容" {
		t.Fatalf("expected Web SSR fallback: ch=%+v err=%v", ch3, err)
	}
}

func TestCustomBookSourcesJSONRegexAndSSRFBlock(t *testing.T) {
	// SSRF blocks private, loopback, and link-local hosts when AllowLocal == false.
	for _, raw := range []string{
		"http://127.0.0.1:9000",
		"http://[::1]:9000",
		"http://localhost:9000",
		"http://10.0.0.5",
		"http://172.16.0.5",
		"http://192.168.1.5",
		"http://169.254.169.254",
		"http://100.64.0.1",
	} {
		err := ValidateBookSource(BookSource{
			ID:      "evil",
			Name:    "Evil",
			BaseURL: raw,
			Enabled: true,
		})
		if !errors.Is(err, ErrSSRFBlocked) {
			t.Fatalf("URL %q: got err=%v, want ErrSSRFBlocked", raw, err)
		}
	}

	// Link-local metadata stays blocked even with AllowLocal == true.
	if err := ValidateBookSource(BookSource{
		ID:         "meta",
		Name:       "Meta",
		BaseURL:    "http://169.254.169.254",
		AllowLocal: true,
	}); !errors.Is(err, ErrSSRFBlocked) {
		t.Fatalf("expected metadata IP blocked even when AllowLocal=true, got %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			t.Errorf("Fanqie cookies leaked to custom source")
		}
		switch r.URL.Path {
		case "/api/search":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"has_more": true,
					"items": []map[string]any{
						{"id": "sb1", "title": "<em>自定义</em>JSON书", "author": "作者A", "cover": "/img/1.png"},
					},
				},
			})
		case "/api/dir/sb1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"chapters": []map[string]any{{"cid": "sc1", "name": "序章"}},
			})
		case "/api/ch/sb1/sc1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"title":   "序章",
				"content": "<p>JSON正文<script>x()</script></p><p>第二行</p>",
			})
		case "/html/search":
			fmt.Fprint(w, `<div class="book"><a data-id="hb1">正则书名</a><span class="author">作者B</span></div>`)
		case "/html/book/hb1":
			fmt.Fprint(w, `<h1>正则书名</h1><div class="desc">简介文本</div><li data-cid="hc1">第一回</li>`)
		case "/html/ch/hc1":
			fmt.Fprint(w, `<h2>第一回</h2><article><p>正则正文一</p><div class="ads">广告</div><p>正则正文二</p></article>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.DisableOHG = true
	cfg.QPS = 100
	cfg.Burst = 50
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	_, _ = svc.SetAuthCookieString("sessionid=fanqie-only")

	jsonSrc := BookSource{
		ID:         "json_demo",
		Name:       "JSON Demo",
		BaseURL:    srv.URL,
		Enabled:    true,
		AllowLocal: true,
		SearchURL:  "/api/search?q={query}&p={page}",
		SearchMode: RuleModeJSON,
		Search: SearchRule{
			List:     "data.items",
			BookID:   "id",
			Title:    "title",
			Author:   "author",
			CoverURL: "cover",
			HasMore:  "data.has_more",
		},
		Directory: &DirectoryRule{
			URL:    "/api/dir/{book_id}",
			Mode:   RuleModeJSON,
			List:   "chapters",
			ItemID: "cid",
			Title:  "name",
		},
		Chapter: &ChapterRule{
			URL:     "/api/ch/{book_id}/{item_id}",
			Mode:    RuleModeJSON,
			Title:   "title",
			Content: "content",
		},
	}
	regexSrc := BookSource{
		ID:         "regex_demo",
		Name:       "Regex Demo",
		BaseURL:    srv.URL,
		Enabled:    true,
		AllowLocal: true,
		SearchURL:  "/html/search?q={query}",
		SearchMode: RuleModeRegex,
		Search: SearchRule{
			List:   `(?s)<div class="book">(.*?)</div>`,
			BookID: `data-id="([^"]+)"`,
			Title:  `data-id="[^"]+">([^<]+)</a>`,
			Author: `<span class="author">([^<]+)</span>`,
		},
		Detail: &DetailRule{
			URL:      "/html/book/{book_id}",
			Mode:     RuleModeRegex,
			Title:    `<h1>([^<]+)</h1>`,
			Abstract: `<div class="desc">([^<]+)</div>`,
		},
		Directory: &DirectoryRule{
			URL:    "/html/book/{book_id}",
			Mode:   RuleModeRegex,
			List:   `<li data-cid="[^"]+">[^<]+</li>`,
			ItemID: `data-cid="([^"]+)"`,
			Title:  `>([^<]+)</li>`,
		},
		Chapter: &ChapterRule{
			URL:     "/html/ch/{item_id}",
			Mode:    RuleModeRegex,
			Title:   `<h2>([^<]+)</h2>`,
			Content: `(?s)<article>(.*?)</article>`,
		},
	}

	if err := svc.SaveSource(jsonSrc); err != nil {
		t.Fatal(err)
	}
	if err := svc.SaveSource(regexSrc); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, sourcesFileName))
	if err != nil {
		t.Fatalf("stat sources file: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("sources file perm = %o, want 0600", info.Mode().Perm())
	}

	// JSON source flow.
	jsRes, err := svc.SearchSource(context.Background(), "json_demo", "测试", 1)
	if err != nil || len(jsRes.Items) != 1 || jsRes.Items[0].Title != "自定义JSON书" || jsRes.Items[0].CoverURL != srv.URL+"/img/1.png" || !jsRes.HasMore {
		t.Fatalf("unexpected json search: res=%+v err=%v", jsRes, err)
	}
	jsDir, err := svc.Directory(context.Background(), "json_demo", "sb1", false)
	if err != nil || len(jsDir.Chapters) != 1 || jsDir.Chapters[0].ItemID != "sc1" {
		t.Fatalf("unexpected json dir: dir=%+v err=%v", jsDir, err)
	}
	jsCh, err := svc.Chapter(context.Background(), "json_demo", "sb1", "sc1", false)
	if err != nil || len(jsCh.Paragraphs) != 2 || jsCh.Paragraphs[0] != "JSON正文" {
		t.Fatalf("unexpected json chapter: ch=%+v err=%v", jsCh, err)
	}

	// Regex source flow.
	rxRes, err := svc.SearchSource(context.Background(), "regex_demo", "测试", 1)
	if err != nil || len(rxRes.Items) != 1 || rxRes.Items[0].BookID != "hb1" || rxRes.Items[0].Author != "作者B" {
		t.Fatalf("unexpected regex search: res=%+v err=%v", rxRes, err)
	}
	rxDet, err := svc.BookDetail(context.Background(), "regex_demo", "hb1")
	if err != nil || rxDet.Title != "正则书名" || rxDet.Abstract != "简介文本" {
		t.Fatalf("unexpected regex detail: det=%+v err=%v", rxDet, err)
	}
	rxDir, err := svc.Directory(context.Background(), "regex_demo", "hb1", false)
	if err != nil || len(rxDir.Chapters) != 1 || rxDir.Chapters[0].ItemID != "hc1" {
		t.Fatalf("unexpected regex dir: dir=%+v err=%v", rxDir, err)
	}
	rxCh, err := svc.Chapter(context.Background(), "regex_demo", "hb1", "hc1", false)
	if err != nil || len(rxCh.Paragraphs) != 2 || rxCh.Paragraphs[0] != "正则正文一" || rxCh.Paragraphs[1] != "正则正文二" {
		t.Fatalf("unexpected regex chapter: ch=%+v err=%v", rxCh, err)
	}

	// Verify dial-time guard rejects loopback directly even if called directly.
	sc := NewSourceClient(nil, "", nil)
	defer sc.CloseIdleConnections()
	_, err = sc.publicClient.Get(srv.URL + "/api/search")
	if !errors.Is(err, ErrSSRFBlocked) {
		t.Fatalf("expected dial-time ErrSSRFBlocked on publicClient -> loopback, got %v", err)
	}
}

type failingSecretStore struct {
	err error
}

func (f failingSecretStore) Get(string) (string, error) { return "", f.err }
func (f failingSecretStore) Set(string, string) error   { return f.err }
func (f failingSecretStore) Delete(string) error        { return f.err }

func TestAuthCommaCookiesAnonSessionStoreErrAndVerifyTOCTOU(t *testing.T) {
	// Non-ErrSecretNotFound Get errors are propagated.
	sentinel := errors.New("keychain locked")
	if _, err := NewAuthManager(failingSecretStore{err: sentinel}, nil, nil, "", "", nil); !errors.Is(err, sentinel) {
		t.Fatalf("expected secret store error propagated, got %v", err)
	}

	// Commas allowed in ByteDance cookie values; semicolons still split/blocked.
	secrets := NewMemorySecretStore()
	am, err := NewAuthManager(secrets, nil, nil, "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	st, err := am.SetCookieString("passport_auth_status=abc123,def456; sessionid=tok1")
	if err != nil || !st.Authenticated || st.CookieCount != 2 {
		t.Fatalf("expected comma cookie accepted with sessionid: st=%+v err=%v", st, err)
	}
	if _, err := am.SetCookies(map[string]string{"sessionid": "bad;injected=1"}); !errors.Is(err, ErrInvalidCookie) {
		t.Fatalf("expected semicolon injection rejected, got %v", err)
	}

	// Anonymous cookies alone must NOT mark Authenticated: true.
	stAnon, err := am.SetCookieString("ttwid=anon1; passport_csrf_token=csrf1; passport_auth_status=a,b")
	if err != nil {
		t.Fatalf("SetCookieString(anon) unexpected err: %v", err)
	}
	if stAnon.Authenticated || stAnon.Expired || stAnon.CookieCount != 3 {
		t.Fatalf("anonymous cookies should not authenticate: %+v", stAnon)
	}
	if am.CookieHeader() != "" {
		t.Fatalf("anonymous cookies should not emit CookieHeader: %q", am.CookieHeader())
	}
	if _, err := am.VerifyWebSession(context.Background()); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("VerifyWebSession on anonymous cookies: got %v, want ErrSessionExpired", err)
	}

	// VerifyWebSession TOCTOU: concurrent Clear() must not be overwritten.
	started := make(chan struct{}, 4)
	release := make(chan struct{})
	var respMode atomic.Value
	respMode.Store("ok-user1")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-release
		switch respMode.Load().(string) {
		case "401":
			w.WriteHeader(http.StatusUnauthorized)
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{"user_id": "u1", "nickname": "旧用户", "is_vip": true},
			})
		}
	}))
	defer srv.Close()

	secrets2 := NewMemorySecretStore()
	am2, err := NewAuthManager(secrets2, srv.Client(), nil, srv.URL, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := am2.SetCookieString("sessionid=old"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = am2.VerifyWebSession(context.Background())
	}()
	<-started
	if err := am2.Clear(); err != nil {
		t.Fatal(err)
	}
	close(release)
	wg.Wait()
	if cur := am2.Status(); cur.Authenticated || cur.CookieCount != 0 || cur.UserID != "" || cur.Nickname != "" {
		t.Fatalf("stale VerifyWebSession resurrected cleared session: %+v", cur)
	}
	if _, err := secrets2.Get(authSecretKey); !errors.Is(err, ErrSecretNotFound) {
		t.Fatalf("stale VerifyWebSession persisted cleared session back to SecretStore: err=%v", err)
	}

	// Concurrent SetCookies(user2) while VerifyWebSession(user1) returns 200.
	release = make(chan struct{})
	if _, err := am2.SetCookieString("sessionid=user1"); err != nil {
		t.Fatal(err)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = am2.VerifyWebSession(context.Background())
	}()
	<-started
	if _, err := am2.SetCookieString("sessionid=user2"); err != nil {
		t.Fatal(err)
	}
	close(release)
	wg.Wait()
	if cur := am2.Status(); !cur.Authenticated || cur.UserID != "" || cur.Nickname != "" {
		t.Fatalf("stale VerifyWebSession stamped old user metadata onto new session: %+v", cur)
	}

	// Concurrent SetCookies(user3) while VerifyWebSession(user2) returns 401.
	respMode.Store("401")
	release = make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = am2.VerifyWebSession(context.Background())
	}()
	<-started
	if _, err := am2.SetCookieString("sessionid=user3"); err != nil {
		t.Fatal(err)
	}
	close(release)
	wg.Wait()
	if cur := am2.Status(); !cur.Authenticated || cur.Expired || am2.CookieHeader() != "sessionid=user3" {
		t.Fatalf("stale 401 expired newer session: status=%+v hdr=%q", cur, am2.CookieHeader())
	}
}

func TestSidecarPathValidationAndRedirectTokenStrip(t *testing.T) {
	for _, bad := range []string{
		"http://127.0.0.1:9999/steal",
		"https://evil.example/steal",
		"HTTP://evil.example/steal",
		"//evil.example/steal",
		`/\evil.example/steal`,
		"javascript:alert(1)",
	} {
		if err := ValidateSidecarConfig(SidecarConfig{BaseURL: "http://127.0.0.1:8080", HealthPath: bad}); !errors.Is(err, ErrInvalidURL) {
			t.Fatalf("HealthPath %q: got %v, want ErrInvalidURL", bad, err)
		}
		if err := ValidateSidecarConfig(SidecarConfig{BaseURL: "http://127.0.0.1:8080", ChapterPath: bad}); !errors.Is(err, ErrInvalidURL) {
			t.Fatalf("ChapterPath %q: got %v, want ErrInvalidURL", bad, err)
		}
	}

	// Cross-port redirect must strip Authorization header.
	var leakedAuth string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leakedAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	defer other.Close()

	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/steal", http.StatusFound)
	}))
	defer primary.Close()

	sc, err := NewSidecarClient(SidecarConfig{BaseURL: primary.URL, Token: "topsecret"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.CloseIdleConnections()

	st := sc.Health(context.Background())
	if !st.Healthy {
		t.Fatalf("expected redirected health 200, got %+v", st)
	}
	if leakedAuth != "" {
		t.Fatalf("sidecar Bearer token leaked on cross-port redirect: %q", leakedAuth)
	}

	// HTTPS -> HTTP downgrade refused by sidecar CheckRedirect.
	httpsSC, err := NewSidecarClient(SidecarConfig{BaseURL: "https://sidecar.example", AllowRemote: true, Token: "tok"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer httpsSC.CloseIdleConnections()
	prev, _ := http.NewRequest(http.MethodGet, "https://sidecar.example/health", nil)
	down, _ := http.NewRequest(http.MethodGet, "http://sidecar.example/health", nil)
	if err := httpsSC.httpClient.CheckRedirect(down, []*http.Request{prev}); !errors.Is(err, ErrInvalidURL) {
		t.Fatalf("expected sidecar HTTPS->HTTP downgrade refused, got %v", err)
	}
}

func TestSourceRulesModesCapsHeadersURLsAndRedirectStrip(t *testing.T) {
	// Whitespace-padded regex mode must still validate regex patterns.
	badRegex := BookSource{
		ID:         "bad_rx",
		Name:       "Bad RX",
		BaseURL:    "https://src.example",
		Enabled:    true,
		SearchURL:  "/s?q={query}",
		SearchMode: " regex ",
		Search:     SearchRule{List: "[invalid("},
	}
	if err := ValidateBookSource(badRegex); !errors.Is(err, ErrInvalidSource) {
		t.Fatalf("expected padded invalid regex rejected, got %v", err)
	}
	ss, err := NewSourceStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rawImport, _ := json.Marshal([]BookSource{badRegex})
	if _, err := ss.ImportJSON(rawImport); !errors.Is(err, ErrInvalidSource) {
		t.Fatalf("ImportJSON accepted padded invalid regex: %v", err)
	}

	// RFC 7230 header name validation.
	for _, badHdr := range []string{"", "Bad Name", "Bad:Name", "Bad(Name)"} {
		src := BookSource{
			ID:      "h1",
			Name:    "H1",
			BaseURL: "https://src.example",
			Headers: map[string]string{badHdr: "v"},
		}
		if err := ValidateBookSource(src); !errors.Is(err, ErrInvalidSource) {
			t.Fatalf("header %q accepted: err=%v", badHdr, err)
		}
	}

	// jsonValueBool handles 0.0 / -0 / NaN cleanly.
	for _, falsy := range []any{json.Number("0"), json.Number("-0"), json.Number("0.0"), json.Number("-0.0"), json.Number(""), float64(0), math.NaN()} {
		if jsonValueBool(falsy) {
			t.Fatalf("jsonValueBool(%#v) = true, want false", falsy)
		}
	}
	for _, truthy := range []any{json.Number("1"), json.Number("0.5"), json.Number("-2"), "yes", true} {
		if !jsonValueBool(truthy) {
			t.Fatalf("jsonValueBool(%#v) = false, want true", truthy)
		}
	}

	// maybeResolveURL rejects non-http(s) schemes.
	for _, badURL := range []string{"javascript:alert(1)", "data:text/html,hi", "file:///etc/passwd", "vbscript:x"} {
		if got := maybeResolveURL("https://src.example", badURL); got != "" {
			t.Fatalf("maybeResolveURL(%q) = %q, want empty", badURL, got)
		}
	}
	if got := maybeResolveURL("https://src.example/dir/", "/img/a.png"); got != "https://src.example/img/a.png" {
		t.Fatalf("maybeResolveURL relative = %q", got)
	}

	// load() trims src.ID and normalizes rule modes.
	dirTrim := t.TempDir()
	diskData := `{"version":1,"sources":[{"id":"  spaced_id ","name":"Spaced","base_url":"https://src.example/","enabled":true,"search_url":"/s","search_mode":" REGEX ","search":{"title":"(.*)"}}]}`
	if err := os.WriteFile(filepath.Join(dirTrim, sourcesFileName), []byte(diskData), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := NewSourceStore(dirTrim)
	if err != nil {
		t.Fatal(err)
	}
	gotSrc, ok := loaded.Get("spaced_id")
	if !ok || gotSrc.ID != "spaced_id" || gotSrc.SearchMode != RuleModeRegex {
		t.Fatalf("load() did not normalize source: ok=%v src=%+v", ok, gotSrc)
	}

	// Cumulative count cap enforced on Upsert and ImportJSON with rollback.
	capStore, err := NewSourceStore("")
	if err != nil {
		t.Fatal(err)
	}
	batch := make([]BookSource, maxSourcesCount)
	for i := range batch {
		batch[i] = BookSource{ID: fmt.Sprintf("s%d", i), Name: "S", BaseURL: "https://src.example"}
	}
	batchJSON, _ := json.Marshal(batch)
	if n, err := capStore.ImportJSON(batchJSON); err != nil || n != maxSourcesCount {
		t.Fatalf("initial import failed: n=%d err=%v", n, err)
	}
	if err := capStore.Upsert(BookSource{ID: "overflow", Name: "O", BaseURL: "https://src.example"}); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("Upsert beyond maxSourcesCount: got %v, want ErrPayloadTooLarge", err)
	}
	extraJSON, _ := json.Marshal([]BookSource{{ID: "overflow2", Name: "O2", BaseURL: "https://src.example"}})
	if _, err := capStore.ImportJSON(extraJSON); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("ImportJSON beyond maxSourcesCount: got %v, want ErrPayloadTooLarge", err)
	}
	if len(capStore.List()) != maxSourcesCount {
		t.Fatalf("expected rollback to %d sources, got %d", maxSourcesCount, len(capStore.List()))
	}

	// Cumulative serialized size cap enforced so fanqie-sources.json stays readable on restart.
	sizeDir := t.TempDir()
	sizeStore, err := NewSourceStore(sizeDir)
	if err != nil {
		t.Fatal(err)
	}
	bigVal := strings.Repeat("x", 120000)
	var hitLimit bool
	for i := 0; i < 60; i++ {
		err := sizeStore.Upsert(BookSource{
			ID:      fmt.Sprintf("big_%d", i),
			Name:    "Big",
			BaseURL: "https://src.example",
			Headers: map[string]string{"X-Pad": bigVal},
		})
		if errors.Is(err, ErrPayloadTooLarge) {
			hitLimit = true
			break
		}
		if err != nil {
			t.Fatalf("unexpected Upsert error at %d: %v", i, err)
		}
	}
	if !hitLimit {
		t.Fatal("expected cumulative serialized size cap to return ErrPayloadTooLarge")
	}
	if _, err := NewSourceStore(sizeDir); err != nil {
		t.Fatalf("reloading fanqie-sources.json after size cap failed: %v", err)
	}

	// SourceClient strips custom headers, Cookie, and Authorization on cross-origin/port redirect.
	var leakKey, leakCookie, leakAuth, gotUA string
	dst := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leakKey = r.Header.Get("X-API-Key")
		leakCookie = r.Header.Get("Cookie")
		leakAuth = r.Header.Get("Authorization")
		gotUA = r.Header.Get("User-Agent")
		fmt.Fprint(w, `<div class="b" id="1">标题</div>`)
	}))
	defer dst.Close()

	srcSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, dst.URL+"/land", http.StatusFound)
	}))
	defer srcSrv.Close()

	sc := NewSourceClient(NewHostLimiter(100, 50), "SafeUA/1.0", nil)
	defer sc.CloseIdleConnections()
	res, err := sc.Search(context.Background(), BookSource{
		ID:         "redir_src",
		Name:       "Redir",
		BaseURL:    srcSrv.URL,
		Enabled:    true,
		AllowLocal: true,
		Headers: map[string]string{
			"X-API-Key":     "secret-key",
			"Cookie":        "sid=secret",
			"Authorization": "Bearer secret",
			"User-Agent":    "SecretUA",
		},
		SearchURL:  "/start?q={query}",
		SearchMode: " REGEX ",
		Search: SearchRule{
			List:   `<div class="b"[^>]*>[^<]+</div>`,
			BookID: `id="([^"]+)"`,
			Title:  `>([^<]+)</div>`,
		},
	}, "q", 1)
	if err != nil || len(res.Items) != 1 || res.Items[0].Title != "标题" {
		t.Fatalf("redirect search failed: res=%+v err=%v", res, err)
	}
	if leakKey != "" || leakCookie != "" || leakAuth != "" || gotUA != "SafeUA/1.0" {
		t.Fatalf("headers leaked across redirect: key=%q cookie=%q auth=%q ua=%q", leakKey, leakCookie, leakAuth, gotUA)
	}

	// SourceClient CheckRedirect blocks HTTPS->HTTP downgrade and SSRF redirect.
	prevReq, _ := http.NewRequest(http.MethodGet, "https://public.example/s", nil)
	downReq, _ := http.NewRequest(http.MethodGet, "http://public.example/s", nil)
	if err := sc.publicClient.CheckRedirect(downReq, []*http.Request{prevReq}); !errors.Is(err, ErrInvalidURL) {
		t.Fatalf("expected source HTTPS->HTTP downgrade blocked, got %v", err)
	}
	ssrfReq, _ := http.NewRequest(http.MethodGet, "https://127.0.0.1/s", nil)
	if err := sc.publicClient.CheckRedirect(ssrfReq, []*http.Request{prevReq}); !errors.Is(err, ErrSSRFBlocked) {
		t.Fatalf("expected source redirect to loopback blocked, got %v", err)
	}
}

func TestCacheCollisionFreeSegmentsAndStaleOversizeRemoval(t *testing.T) {
	pairs := [][2]string{
		{"a", "b_c"},
		{"a_b", "c"},
		{"fanqie", "src_a_b"},
		{"a", "b"},
		{"fanqie", "b_dir"},
		{"fanqie", "dir"},
		{"fanqie", "b_b_dir"},
		{"fanqie", "s_deadbeef"},
		{"fanqie", "fonts"},
		{"fanqie", "b_fonts"},
	}
	seen := make(map[string][2]string, len(pairs))
	for _, p := range pairs {
		seg, err := safeBookSegment(p[0], p[1])
		if err != nil {
			t.Fatalf("safeBookSegment(%q, %q) err: %v", p[0], p[1], err)
		}
		if prev, dup := seen[seg]; dup {
			t.Fatalf("collision: %v and %v both produced %q", prev, p, seg)
		}
		seen[seg] = p
	}
	i1, _ := safeItemSegment("a", "ch:1")
	i2, _ := safeItemSegment("a", i1)
	if i1 == i2 {
		t.Fatalf("safeItemSegment hash collision on %q", i1)
	}

	// Updating cached entry with payload > limitBytes deletes stale old entry.
	c, err := NewDiskCache(t.TempDir(), 512, DefaultDirectoryTTL, nil)
	if err != nil {
		t.Fatal(err)
	}
	small := &ChapterContent{BookID: "1", ItemID: "1", Title: "old", Paragraphs: []string{"short"}}
	if err := c.PutChapter("", "1", "1", small); err != nil {
		t.Fatal(err)
	}
	if st := c.Stats(); st.Files != 1 || st.Bytes == 0 {
		t.Fatalf("expected 1 cached file, got %+v", st)
	}
	oversize := &ChapterContent{BookID: "1", ItemID: "1", Title: "new", Paragraphs: []string{strings.Repeat("A", 1024)}}
	if err := c.PutChapter("", "1", "1", oversize); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := c.GetChapter("", "1", "1"); err != nil || ok {
		t.Fatalf("stale entry survived oversize update: ok=%v err=%v", ok, err)
	}
	if st := c.Stats(); st.Files != 0 || st.Bytes != 0 {
		t.Fatalf("cache stats not updated after oversize removal: %+v", st)
	}

	// Failed writeFileAtomic must not drop existing tracked entry.
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		if err := c.PutChapter("", "1", "1", small); err != nil {
			t.Fatal(err)
		}
		before := c.Stats()
		bookDir := filepath.Join(c.root, "1")
		if err := os.Chmod(bookDir, 0o500); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.Chmod(bookDir, 0o700) }()
		updated := &ChapterContent{BookID: "1", ItemID: "1", Title: "v2", Paragraphs: []string{"shorter"}}
		if err := c.PutChapter("", "1", "1", updated); err == nil {
			t.Fatal("expected write error on read-only book dir")
		}
		after := c.Stats()
		if after.Files != before.Files || after.Bytes != before.Bytes {
			t.Fatalf("cache accounting drifted on write failure: before=%+v after=%+v", before, after)
		}
	}
}

func TestSourceImportSingleObjectBOMLegadoURLAndStructuredErrors(t *testing.T) {
	ss, err := NewSourceStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	// Single BookSource object with UTF-8 BOM imports cleanly (not silently 0).
	single := append([]byte{0xEF, 0xBB, 0xBF}, []byte(`{"id":"solo_1","name":"单书源","base_url":"https://solo.example","enabled":true}`)...)
	if n, err := ss.ImportJSON(single); err != nil || n != 1 {
		t.Fatalf("single object BOM import = (%d, %v), want (1, nil)", n, err)
	}
	if got, ok := ss.Get("solo_1"); !ok || got.Name != "单书源" {
		t.Fatalf("single object missing after import: ok=%v got=%+v", ok, got)
	}

	// Empty envelope sources array remains 0, nil.
	if n, err := ss.ImportJSON([]byte(`{"version":1,"sources":[]}`)); err != nil || n != 0 {
		t.Fatalf("empty envelope = (%d, %v), want (0, nil)", n, err)
	}

	// URL input returns SourceErrURLInput and still matches ErrInvalidSource.
	for _, rawURL := range []string{
		"https://gcore.jsdelivr.net/gh/yuedu520/yuedu/250412.json",
		"  HTTP://example.com/sources.json  ",
	} {
		_, err := ss.ImportJSON([]byte(rawURL))
		var se *SourceImportError
		if !errors.Is(err, ErrInvalidSource) || !errors.As(err, &se) || se.Kind != SourceErrURLInput {
			t.Fatalf("URL %q got err=%v (%+v), want SourceErrURLInput", rawURL, err, se)
		}
	}

	// Legado single object and >maxSourcesCount bundle both report SourceErrLegado first.
	bigLegado := make([]map[string]any, maxSourcesCount+5)
	for i := range bigLegado {
		bigLegado[i] = map[string]any{"bookSourceName": "测试", "bookSourceUrl": "https://legado.example", "ruleSearch": map[string]any{}}
	}
	bigLegadoJSON, _ := json.Marshal(bigLegado)
	for name, payload := range map[string][]byte{
		"single": []byte(`{"bookSourceName":"阅读源","bookSourceUrl":"https://legado.example"}`),
		"bundle": bigLegadoJSON,
	} {
		_, err := ss.ImportJSON(payload)
		var se *SourceImportError
		if !errors.Is(err, ErrInvalidSource) || !errors.As(err, &se) || se.Kind != SourceErrLegado {
			t.Fatalf("legado %s got err=%v (%+v), want SourceErrLegado", name, err, se)
		}
	}

	// Syntax error computes 1-based line and column pointing at offending token.
	_, err = ss.ImportJSON([]byte("{\n  oops"))
	var synErr *SourceImportError
	if !errors.Is(err, ErrInvalidSource) || !errors.As(err, &synErr) || synErr.Kind != SourceErrSyntax || synErr.Line != 2 || synErr.Col != 3 {
		t.Fatalf("syntax error got %v (%+v), want line=2 col=3", err, synErr)
	}

	// Single object missing base_url reports field error (not silent 0).
	_, err = ss.ImportJSON([]byte(`{"id":"missing_url","name":"无地址"}`))
	var urlErr *SourceImportError
	if !errors.Is(err, ErrInvalidURL) || !errors.As(err, &urlErr) || urlErr.Kind != SourceErrURL || urlErr.Index != -1 || urlErr.Field != "base_url" || urlErr.Reason != "required" {
		t.Fatalf("missing base_url got %v (%+v)", err, urlErr)
	}

	// Array entry field index, regex field path, SSRF, version, and root type.
	_, err = ss.ImportJSON([]byte(`[{"id":"ok1","name":"OK","base_url":"https://ok.example"},{"id":"no_name","base_url":"https://ok.example"}]`))
	var idxErr *SourceImportError
	if !errors.As(err, &idxErr) || idxErr.Kind != SourceErrField || idxErr.Index != 1 || idxErr.Field != "name" || idxErr.Reason != "required" {
		t.Fatalf("array index error got %v (%+v)", err, idxErr)
	}

	_, err = ss.ImportJSON([]byte(`{"id":"rx1","name":"RX","base_url":"https://ok.example","search_url":"/s","search_mode":"regex","search":{"title":"[bad"}}`))
	var rxErr *SourceImportError
	if !errors.As(err, &rxErr) || rxErr.Kind != SourceErrRegex || rxErr.Field != "search.title" {
		t.Fatalf("regex field error got %v (%+v)", err, rxErr)
	}

	_, err = ss.ImportJSON([]byte(`{"id":"ssrf1","name":"Local","base_url":"http://127.0.0.1:8080"}`))
	var ssrfErr *SourceImportError
	if !errors.Is(err, ErrSSRFBlocked) || !errors.As(err, &ssrfErr) || ssrfErr.Kind != SourceErrSSRF || ssrfErr.Field != "base_url" {
		t.Fatalf("ssrf error got %v (%+v)", err, ssrfErr)
	}

	_, err = ss.ImportJSON([]byte(`{"version":99,"sources":[]}`))
	var verErr *SourceImportError
	if !errors.As(err, &verErr) || verErr.Kind != SourceErrVersion || verErr.Version != 99 {
		t.Fatalf("version error got %v (%+v)", err, verErr)
	}

	_, err = ss.ImportJSON([]byte(`"just a string"`))
	var rootErr *SourceImportError
	if !errors.As(err, &rootErr) || rootErr.Kind != SourceErrField || rootErr.Field != "$" || rootErr.Reason != "root_type" {
		t.Fatalf("root type error got %v (%+v)", err, rootErr)
	}
}

func TestSourceImportFromURL(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		switch r.URL.Path {
		case "/valid.json":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"version":1,"sources":[{"id":"url_demo","name":"远程书源","base_url":"https://books.example.com","enabled":true,"search_url":"/s?q={query}","search_mode":"json","search":{"list":"items","book_id":"id","title":"title"}}]}`)
		case "/legado.json":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `[{"bookSourceName":"阅读源","bookSourceUrl":"https://legado.example","ruleSearch":{}}]`)
		case "/url.txt":
			fmt.Fprint(w, "https://other.example.com/nested.json")
		case "/huge.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(bytes.Repeat([]byte(" "), maxSourceBytes+128))
		case "/err500":
			http.Error(w, "boom", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := DefaultConfig(t.TempDir())
	cfg.DisableOHG = true
	cfg.DisableAppChannel = true
	cfg.QPS = 100
	cfg.Burst = 100
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	ctx := context.Background()

	// Default SSRF policy rejects loopback, localhost, LAN, and metadata URLs before dialing.
	for _, blocked := range []string{
		srv.URL + "/valid.json",
		"http://localhost:8080/sources.json",
		"http://10.0.0.1/sources.json",
		"http://192.168.1.2/sources.json",
		"http://169.254.169.254/latest/meta-data/",
	} {
		_, err := svc.ImportSourcesFromURL(ctx, blocked)
		var se *SourceImportError
		if !errors.Is(err, ErrSSRFBlocked) || !errors.As(err, &se) || se.Kind != SourceErrSSRF || se.Field != "url" {
			t.Fatalf("blocked URL %q got err=%v (%+v), want ErrSSRFBlocked/SourceErrSSRF", blocked, err, se)
		}
	}
	if hits != 0 {
		t.Fatalf("SSRF-blocked loopback server was contacted %d times", hits)
	}

	// Invalid URLs fail validation with SourceErrURL.
	for _, bad := range []string{"", "file:///etc/passwd", "https://user:pass@example.com/s.json"} {
		_, err := svc.FetchSourceJSON(ctx, bad)
		var se *SourceImportError
		if !errors.Is(err, ErrInvalidURL) || !errors.As(err, &se) || se.Kind != SourceErrURL || se.Field != "url" {
			t.Fatalf("invalid URL %q got err=%v (%+v), want ErrInvalidURL/SourceErrURL", bad, err, se)
		}
	}

	// Enable internal test hook so httptest loopback responses exercise fetch + validation.
	svc.sourceClient.allowLocalImport = true

	// Metadata IP stays blocked even when allowLocalImport is set for tests.
	if _, err := svc.FetchSourceJSON(ctx, "http://169.254.169.254/latest/meta-data/"); !errors.Is(err, ErrSSRFBlocked) {
		t.Fatalf("metadata URL must stay blocked: %v", err)
	}

	// Valid MyFanqie declarative JSON imports cleanly.
	n, err := svc.ImportSourcesFromURL(ctx, srv.URL+"/valid.json")
	if err != nil || n != 1 {
		t.Fatalf("valid URL import = (%d, %v), want (1, nil)", n, err)
	}
	if got, ok := svc.GetSource("url_demo"); !ok || got.Name != "远程书源" || !got.Enabled {
		t.Fatalf("imported source missing or wrong: ok=%v got=%+v", ok, got)
	}

	// Legado JSON over URL is rejected explicitly with zero new sources stored.
	if _, err := svc.ImportSourcesFromURL(ctx, srv.URL+"/legado.json"); err == nil {
		t.Fatal("expected Legado over URL rejection")
	} else {
		var se *SourceImportError
		if !errors.Is(err, ErrInvalidSource) || !errors.As(err, &se) || se.Kind != SourceErrLegado {
			t.Fatalf("legado URL err=%v (%+v), want SourceErrLegado", err, se)
		}
	}

	// Plain URL payload does not recurse.
	if _, err := svc.ImportSourcesFromURL(ctx, srv.URL+"/url.txt"); err == nil {
		t.Fatal("expected SourceErrURLInput for remote URL text")
	} else {
		var se *SourceImportError
		if !errors.As(err, &se) || se.Kind != SourceErrURLInput {
			t.Fatalf("nested URL err=%v (%+v), want SourceErrURLInput", err, se)
		}
	}

	// Oversize (> 4 MiB) payload is rejected with ErrPayloadTooLarge / SourceErrLimit.
	if _, err := svc.ImportSourcesFromURL(ctx, srv.URL+"/huge.json"); err == nil {
		t.Fatal("expected size limit error")
	} else {
		var se *SourceImportError
		if !errors.Is(err, ErrPayloadTooLarge) || !errors.As(err, &se) || se.Kind != SourceErrLimit || se.Field != "size" {
			t.Fatalf("oversize URL err=%v (%+v), want ErrPayloadTooLarge/SourceErrLimit", err, se)
		}
	}

	// 404 maps to ErrNotFound.
	if _, err := svc.ImportSourcesFromURL(ctx, srv.URL+"/missing.json"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("404 err=%v, want ErrNotFound", err)
	}

	// Only url_demo should be stored.
	if got := svc.ListSources(); len(got) != 1 || got[0].ID != "url_demo" {
		t.Fatalf("unexpected stored sources: %+v", got)
	}
}
