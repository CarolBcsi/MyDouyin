package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/andybalholm/brotli"
)

func TestExternalTSPluginInstallExportVerifyAllEpisodesFallbackAndRemove(t *testing.T) {
	t.Parallel()
	const totalNovavodEpisodes = 135

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/home":
			_, _ = w.Write([]byte(`{"items":[{"id":"nv_101","title":"Nova Horizon","year":2026}]}`))
		case "/api/catalog":
			q := r.URL.Query().Get("q")
			title := "Nova Catalog"
			if q != "" {
				title = "Match: " + q
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items":    []map[string]any{{"id": "nv_202", "title": title, "year": 2025}},
				"page":     1,
				"has_more": false,
			})
		case "/api/episodes/nv_101":
			off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
			lim, _ := strconv.Atoi(r.URL.Query().Get("limit"))
			if lim <= 0 {
				lim = 50
			}
			end := min(totalNovavodEpisodes, off+lim)
			var list []map[string]any
			for i := off; i < end; i++ {
				n := i + 1
				list = append(list, map[string]any{
					"id":     fmt.Sprintf("nv_ep_%d", n),
					"number": n,
					"title":  fmt.Sprintf("EP %d", n),
					"token":  fmt.Sprintf("nv_tok_%d", n),
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"episodes":    list,
				"offset":      off,
				"limit":       lim,
				"total_count": totalNovavodEpisodes,
				"has_more":    end < totalNovavodEpisodes,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	pluginsDir := filepath.Join(t.TempDir(), "plugins")
	profileDir := filepath.Join(t.TempDir(), "profile")

	reg, err := NewRegistry(RegistryOptions{
		PluginsDir: pluginsDir,
		ProfileDir: profileDir,
	})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	defer reg.Close()

	novavodManifest := fmt.Sprintf(`{
		"id": "novavod",
		"version": "1.0.0",
		"name": "NovaVOD",
		"label": "星云影视",
		"aliases": ["nova"],
		"group": "vod_drama",
		"entry": "plugin.ts",
		"network": {
			"baseUrl": %q,
			"proxyPolicy": "direct",
			"allowedHosts": ["novavod.example"]
		},
		"capabilities": ["home", "catalog", "detail"],
		"channels": [
			{"id": "home", "title": "精选", "kind": "shelves"},
			{"id": "movie", "title": "电影", "kind": "grid"}
		],
		"open": {
			"urlHosts": ["novavod.example"],
			"idPattern": "\\b(nv_[0-9]+)\\b"
		}
	}`, srv.URL)

	// 1. Broken TypeScript syntax must be rejected by Install BEFORE writing to PluginsDir.
	_, badErr := reg.Install(Bundle{
		ID:           "novavod",
		ManifestJSON: []byte(novavodManifest),
		Files: map[string][]byte{
			"plugin.ts": []byte(`export async function homeFeed(cursor: string { return ; }`),
		},
	})
	if badErr == nil {
		t.Fatal("expected broken TypeScript bundle to fail Install")
	}
	if _, statErr := os.Stat(filepath.Join(pluginsDir, "novavod")); !os.IsNotExist(statErr) {
		t.Fatalf("broken Install should not leave directory on disk, statErr=%v", statErr)
	}

	// 2. Valid multi-file TypeScript plugin with relative ES module import installs and hot-loads.
	installed, err := reg.Install(Bundle{
		ID:           "novavod",
		ManifestJSON: []byte(novavodManifest),
		Files: map[string][]byte{
			"lib/mapper.ts": []byte(`
export interface RawItem { id: string; title: string; year: number; }
export function mapCard(it: RawItem, tag: string) {
	return {
		id: it.id,
		title: it.title,
		year: it.year,
		remarks: tag,
		playable: true,
	};
}
`),
			"plugin.ts": []byte(`
import { mapCard, type RawItem } from "./lib/mapper";

declare const host: {
	config(): { baseUrl: string };
	sha256Hex(msg: string): string;
	md5Hex(msg: string): string;
};

export async function homeFeed(_cursor: string) {
	const base = host.config().baseUrl;
	const resp = await fetch(base + "/api/home");
	const data = await resp.json();
	const badge = host.sha256Hex("nova").slice(0, 6) + "-" + host.md5Hex("nova").slice(0, 4);
	return {
		sections: [{
			id: "featured",
			title: "Featured",
			cards: (data.items as RawItem[]).map((it) => mapCard(it, badge)),
		}],
		has_more: false,
	};
}

export async function browseCatalog(q: { query?: string; page?: number }) {
	const base = host.config().baseUrl;
	const u = new URL(base + "/api/catalog");
	if (q?.query) u.searchParams.set("q", q.query);
	const resp = await fetch(u.toString());
	const data = await resp.json();
	return {
		cards: (data.items as RawItem[]).map((it) => mapCard(it, "cat")),
		page: data.page || 1,
		has_more: Boolean(data.has_more),
	};
}

export async function episodes(variantId: string, offset: number, limit: number) {
	const base = host.config().baseUrl;
	const resp = await fetch(base + "/api/episodes/" + encodeURIComponent(variantId) + "?offset=" + offset + "&limit=" + limit);
	return await resp.json();
}
`),
		},
	})
	if err != nil {
		t.Fatalf("Install(novavod): %v", err)
	}
	if installed.ID != "novavod" || installed.Builtin {
		t.Fatalf("unexpected installed manifest: %+v", installed)
	}

	inst, err := reg.Open("novavod")
	if err != nil {
		t.Fatalf("Open(novavod): %v", err)
	}

	ctx := context.Background()
	rep := Verify(ctx, inst, true)
	if !rep.OK || len(rep.Steps) != 4 {
		t.Fatalf("Verify(probeNetwork=true) failed: %+v", rep)
	}

	// Verify Go-side AllEpisodes pagination fallback (plugin omits allEpisodes, exports episodes).
	allEps, err := inst.AllEpisodes(ctx, "nv_101")
	if err != nil {
		t.Fatalf("AllEpisodes fallback: %v", err)
	}
	if len(allEps) != totalNovavodEpisodes || allEps[0].Number != 1 || allEps[totalNovavodEpisodes-1].Number != totalNovavodEpisodes {
		t.Fatalf("AllEpisodes count=%d, want %d", len(allEps), totalNovavodEpisodes)
	}

	// Verify omitted optional hooks behave per contract.
	if _, err := inst.ShortDramaFeed(ctx, "", "", 10); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("omitted ShortDramaFeed err = %v, want ErrUnsupported", err)
	}
	if _, err := inst.WatchCalendar(ctx, ""); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("omitted WatchCalendar err = %v, want ErrUnsupported", err)
	}
	if _, err := inst.AISearch(ctx, "hi", nil); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("omitted AISearch err = %v, want ErrUnsupported", err)
	}
	if err := inst.ImportCookie("a=b"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("omitted ImportCookie err = %v, want ErrUnsupported", err)
	}
	if err := inst.Logout(ctx); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("omitted Logout err = %v, want ErrUnsupported", err)
	}
	if sugs, err := inst.Suggest(ctx, "n"); err != nil || len(sugs) != 0 {
		t.Fatalf("omitted Suggest = %+v, %v; want empty nil", sugs, err)
	}
	if dm, err := inst.Danmaku(ctx, DanmakuRequest{EpisodeID: "nv_ep_1"}); err != nil || len(dm) != 0 {
		t.Fatalf("omitted Danmaku = %+v, %v; want empty nil", dm, err)
	}
	if auth, err := inst.AuthStatus(ctx); err != nil || auth.SignedIn || auth.IsGuest {
		t.Fatalf("omitted AuthStatus = %+v, %v; want unsigned", auth, err)
	}

	// ExportExternal preserves subdirectory files and LoadDir opens directly from disk.
	exported, err := reg.ExportExternal()
	if err != nil || len(exported) != 1 || exported[0].ID != "novavod" {
		t.Fatalf("ExportExternal = %+v, %v", exported, err)
	}
	if _, ok := exported[0].Files["lib/mapper.ts"]; !ok {
		t.Fatalf("ExportExternal missing nested lib/mapper.ts: keys=%v", exported[0].Files)
	}

	directInst, err := LoadDir(filepath.Join(pluginsDir, "novavod"), RuntimeConfig{Direct: true})
	if err != nil {
		t.Fatalf("LoadDir(novavod): %v", err)
	}
	hf, err := directInst.HomeFeed(ctx, "")
	_ = directInst.Close()
	if err != nil || len(hf.Sections) != 1 || len(hf.Sections[0].Cards) != 1 || hf.Sections[0].Cards[0].ID != "nv_101" {
		t.Fatalf("LoadDir HomeFeed = %+v, %v", hf, err)
	}

	// Remove unloads and deletes the external plugin while builtin dongpian stays active.
	if err := reg.Remove("novavod"); err != nil {
		t.Fatalf("Remove(novavod): %v", err)
	}
	if _, ok := reg.Manifest("novavod"); ok {
		t.Fatal("expected novavod removed from registry")
	}
	if _, ok := reg.Manifest("dongpian"); !ok {
		t.Fatal("expected builtin dongpian to remain registered")
	}
}

func TestBrotliResponseDecompressionInFetch(t *testing.T) {
	t.Parallel()
	var sawBrotliAccept atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Accept-Encoding"), "br") {
			sawBrotliAccept.Store(true)
		}
		payload := `{"sections":[{"id":"br_sec","title":"Brotli Shelf","cards":[{"id":"br_1","title":"压缩流测试","playable":true}]}],"has_more":false}`
		var compressed bytes.Buffer
		bw := brotli.NewWriterLevel(&compressed, brotli.DefaultCompression)
		_, _ = bw.Write([]byte(payload))
		_ = bw.Close()

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "br")
		w.Header().Set("Content-Length", strconv.Itoa(compressed.Len()))
		_, _ = w.Write(compressed.Bytes())
	}))
	defer srv.Close()

	pdir := t.TempDir()
	manifest := fmt.Sprintf(`{
		"id": "brtest",
		"name": "BrTest",
		"label": "BrotliTest",
		"entry": "plugin.ts",
		"network": {"baseUrl": %q, "proxyPolicy": "direct", "allowedHosts": ["br.example"]}
	}`, srv.URL)
	script := `
declare const host: { config(): { baseUrl: string } };
export async function homeFeed(_cursor: string) {
	const resp = await fetch(host.config().baseUrl + "/feed");
	return await resp.json();
}
`
	if err := os.WriteFile(filepath.Join(pdir, "manifest.json"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pdir, "plugin.ts"), []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}

	inst, err := LoadDir(pdir, RuntimeConfig{Direct: true})
	if err != nil {
		t.Fatalf("LoadDir: %v", err)
	}
	defer inst.Close()

	hf, err := inst.HomeFeed(context.Background(), "")
	if err != nil {
		t.Fatalf("HomeFeed over Brotli failed: %v", err)
	}
	if !sawBrotliAccept.Load() {
		t.Fatal("expected request Accept-Encoding to advertise br")
	}
	if len(hf.Sections) != 1 || len(hf.Sections[0].Cards) != 1 || hf.Sections[0].Cards[0].Title != "压缩流测试" {
		t.Fatalf("unexpected Brotli decoded HomeFeed: %+v", hf)
	}
}

func TestSandboxAllowHostsMemoryLimitAndContextInterrupt(t *testing.T) {
	t.Parallel()
	var forbiddenHits atomic.Int32
	forbiddenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		forbiddenHits.Add(1)
		_, _ = w.Write([]byte(`{"secret":"leaked"}`))
	}))
	defer forbiddenSrv.Close()

	allowedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer allowedSrv.Close()

	// Rewrite forbidden URL from 127.0.0.1:<port> to localhost:<port> so its hostname ("localhost")
	// differs from allowedSrv's BaseURL hostname ("127.0.0.1").
	forbiddenLocalhostURL := strings.Replace(forbiddenSrv.URL, "127.0.0.1", "localhost", 1)

	pdir := t.TempDir()
	manifest := fmt.Sprintf(`{
		"id": "sandboxed",
		"name": "Sandboxed",
		"label": "沙箱测试",
		"entry": "plugin.ts",
		"network": {
			"baseUrl": %q,
			"proxyPolicy": "direct",
			"allowedHosts": ["allowed.sandbox.example"]
		}
	}`, allowedSrv.URL)

	script := fmt.Sprintf(`
declare const host: { config(): { baseUrl: string } };

export async function homeFeed(cursor: string) {
	if (cursor === "disallowed_host") {
		const r = await fetch(%q + "/steal");
		await r.text();
		return { sections: [] };
	}
	if (cursor === "oom") {
		const sink: Uint8Array[] = [];
		for (;;) {
			sink.push(new Uint8Array(1024 * 1024));
		}
	}
	if (cursor === "spin") {
		for (;;) {}
	}
	const r = await fetch(host.config().baseUrl + "/ok");
	const d = await r.json();
	return {
		sections: [{ id: "ok", title: String(d.ok), cards: [{ id: "c1", title: "Safe" }] }],
	};
}
`, forbiddenLocalhostURL)

	if err := os.WriteFile(filepath.Join(pdir, "manifest.json"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pdir, "plugin.ts"), []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}

	inst, err := LoadDir(pdir, RuntimeConfig{Direct: true})
	if err != nil {
		t.Fatalf("LoadDir: %v", err)
	}
	defer inst.Close()

	// 1. Disallowed domain must be blocked before hitting the server.
	if _, err := inst.HomeFeed(context.Background(), "disallowed_host"); err == nil {
		t.Fatal("expected fetch to disallowed host to fail")
	}
	if forbiddenHits.Load() != 0 {
		t.Fatalf("disallowed server was contacted %d times", forbiddenHits.Load())
	}

	// 2. Runaway 1 MiB allocations must hit 32 MiB MemoryLimit.
	_, oomErr := inst.HomeFeed(context.Background(), "oom")
	if !errors.Is(oomErr, moejs.ErrMemoryLimit) {
		t.Fatalf("expected moejs.ErrMemoryLimit, got %v", oomErr)
	}

	// 3. Infinite loop `for (;;) {}` must be interrupted promptly on ctx timeout.
	spinCtx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	t0 := time.Now()
	_, spinErr := inst.HomeFeed(spinCtx, "spin")
	if !errors.Is(spinErr, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got %v", spinErr)
	}
	if elapsed := time.Since(t0); elapsed > 2*time.Second {
		t.Fatalf("interrupt took too long: %v", elapsed)
	}

	// 4. Subsequent legitimate calls must recover cleanly with a fresh pooled runtime.
	okFeed, err := inst.HomeFeed(context.Background(), "")
	if err != nil || len(okFeed.Sections) != 1 || okFeed.Sections[0].Title != "true" {
		t.Fatalf("recovery HomeFeed after sandbox faults failed: feed=%+v err=%v", okFeed, err)
	}
}

func TestConcurrentRuntimePoolIsolation(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		cursor := r.URL.Query().Get("cursor")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"echo": cursor,
		})
	}))
	defer srv.Close()

	pdir := t.TempDir()
	manifest := fmt.Sprintf(`{
		"id": "poolrace",
		"name": "PoolRace",
		"label": "并发池测试",
		"entry": "plugin.ts",
		"network": {"baseUrl": %q, "proxyPolicy": "direct"}
	}`, srv.URL)
	script := `
declare const host: {
	config(): { baseUrl: string };
	kvGet(k: string): string | undefined;
	kvSet(k: string, v: string): void;
};

let localCounter = 0;

export async function homeFeed(cursor: string) {
	localCounter++;
	host.kvSet("last_" + cursor, cursor);
	const resp = await fetch(host.config().baseUrl + "/echo?cursor=" + encodeURIComponent(cursor));
	const data = await resp.json();
	return {
		sections: [{
			id: data.echo,
			title: host.kvGet("last_" + cursor) || "",
			cards: [{ id: data.echo, title: "n=" + localCounter }],
		}],
	};
}
`
	if err := os.WriteFile(filepath.Join(pdir, "manifest.json"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pdir, "plugin.ts"), []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}

	inst, err := LoadDir(pdir, RuntimeConfig{Direct: true})
	if err != nil {
		t.Fatalf("LoadDir: %v", err)
	}
	defer inst.Close()

	const goroutines = 16
	const iterations = 12
	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				tok := fmt.Sprintf("g%d_i%d", gid, i)
				hf, err := inst.HomeFeed(context.Background(), tok)
				if err != nil {
					t.Errorf("HomeFeed(%s) failed: %v", tok, err)
					return
				}
				if len(hf.Sections) != 1 || hf.Sections[0].ID != tok || hf.Sections[0].Title != tok {
					t.Errorf("HomeFeed(%s) mismatch: %+v", tok, hf)
					return
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestScriptInstanceIdleWorkerEviction(t *testing.T) {
	t.Parallel()

	pdir := t.TempDir()
	manifest := `{
  "id": "idle_evict_plugin",
  "name": "Idle Evict",
  "version": "1.0.0",
  "kind": "media",
  "capabilities": ["home"],
  "entry": "plugin.ts"
}`
	script := `
export async function homeFeed(cursor: string) {
  return { sections: [{ id: "s", title: cursor || "ok", cards: [] }] };
}
`
	if err := os.WriteFile(filepath.Join(pdir, "manifest.json"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pdir, "plugin.ts"), []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}

	inst, err := LoadDir(pdir, RuntimeConfig{Direct: true})
	if err != nil {
		t.Fatalf("LoadDir: %v", err)
	}
	defer inst.Close()

	si, ok := inst.(*scriptInstance)
	if !ok {
		t.Fatalf("unexpected instance type %T", inst)
	}
	si.poolMu.Lock()
	si.idleTTL = 30 * time.Millisecond
	si.poolMu.Unlock()

	if _, err := inst.HomeFeed(context.Background(), "first"); err != nil {
		t.Fatalf("HomeFeed before eviction: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		si.poolMu.Lock()
		n := len(si.idle)
		si.poolMu.Unlock()
		if n == 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	si.poolMu.Lock()
	remaining := len(si.idle)
	si.poolMu.Unlock()
	if remaining != 0 {
		t.Fatalf("idle plugin workers after TTL = %d, want 0", remaining)
	}

	hf, err := inst.HomeFeed(context.Background(), "second")
	if err != nil || len(hf.Sections) != 1 || hf.Sections[0].Title != "second" {
		t.Fatalf("HomeFeed after eviction = (%+v, %v), want second", hf, err)
	}
}

func TestWarmSharedIntrinsics(t *testing.T) {
	t.Parallel()
	WarmSharedIntrinsics()
	sc, err := moejs.CompileScript("warm_check.js", `typeof TextEncoder === "function" && typeof TextDecoder === "function" && typeof Intl === "object" && typeof structuredClone === "function"`)
	if err != nil {
		t.Fatalf("CompileScript: %v", err)
	}
	rt := moejs.NewRuntime(moejs.Options{})
	v, err := rt.RunScript(sc)
	if err != nil {
		t.Fatalf("RunScript after WarmSharedIntrinsics: %v", err)
	}
	got, err := rt.ToGo(v)
	if err != nil {
		t.Fatalf("ToGo: %v", err)
	}
	if ok, _ := got.(bool); !ok {
		t.Fatalf("expected deferred intrinsics available, got %#v", got)
	}
}
