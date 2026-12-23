package app

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"douyin/internal/media"
	"douyin/internal/plugin"
)

func pluginDownloadEnv(t *testing.T, handler http.HandlerFunc) (*pluginTestEnv, *pluginPlayer) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	env := newPluginTestEnv(t)
	a := env.a
	a.loadDyDownloads()
	a.dl.gap = time.Millisecond
	a.exposeStream = func(_ context.Context, src string, _ media.StreamOptions, _ bool) (string, func(), error) {
		return srv.URL + "/" + filepath.Base(src), func() {}, nil
	}
	p := a.ensurePlugin("dongpian")
	a.mode = p.mode()
	a.pluginOpenWorkAt(p, plugin.CatalogCard{ID: "av_fanren_s1"}, "", 1, "bytevod-lv5", 0)
	env.wait(t, "series", func() bool { return p.player.detailLoaded && p.player.pl.vp != nil })
	return env, p.player
}

func TestPluginDownloadAllAcrossGroupsAndRetryAfterRestart(t *testing.T) {
	dir := t.TempDir()
	useDownloads(t, dir)
	env, pl := pluginDownloadEnv(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tok_av_fanren_s1_64.mp4" {
			http.Error(w, "gone", http.StatusForbidden)
			return
		}
		io.WriteString(w, r.URL.Path)
	})
	a, tt := env.a, env.tt
	a.pluginDownload(a.activePlugin(), pl)
	drainUntil(t, a, "single download", func() bool { return a.dl.jobs[0].Completed })
	a.saveToasts = nil
	other := filepath.Join(dir, "凡人修仙传", "凡人修仙传 - 第2集.mp4")
	if err := os.WriteFile(other, []byte("other work"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("51-65"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	shot(t, tt, "1414-drawer.png")
	if err := tt.Click("下载全集"); err != nil {
		t.Fatal(err)
	}
	drainUntil(t, a, "batch", func() bool { return !a.hasActiveDownloads() })
	if len(a.dl.jobs) != 65 || len(a.saveToasts) != 0 {
		t.Fatalf("%d jobs, %d per-episode notifications", len(a.dl.jobs), len(a.saveToasts))
	}
	if calls := env.dp.resolveCalls; len(calls) != 66 || calls[2].Token != "tok_av_fanren_s1_2" || calls[2].ProviderID != "bytevod-lv5" {
		t.Fatalf("play, single save and batch resolutions: %v", calls)
	}
	if got, _ := os.ReadFile(other); string(got) != "other work" || !strings.HasSuffix(a.dl.jobs[1].Dst, "第2集 (2).mp4") {
		t.Fatalf("name conflict: %q, %s", got, a.dl.jobs[1].Dst)
	}
	if a.dl.jobs[63].Error == "" || !a.dl.jobs[64].Completed {
		t.Fatal("the failed episode should remain retryable and the next should finish")
	}

	failedPath := a.dl.jobs[63].Dst
	if err := os.WriteFile(failedPath, []byte("other work"), 0600); err != nil {
		t.Fatal(err)
	}
	restart := newPluginTestEnv(t)
	r := restart.a
	r.settingsFile = a.settingsFile
	r.loadDyDownloads()
	r.exposeStream = func(_ context.Context, src string, _ media.StreamOptions, _ bool) (string, func(), error) {
		if !strings.HasSuffix(src, "/tok_av_fanren_s1_64.mp4") {
			t.Errorf("retry resolved %q", src)
		}
		return a.exposeStream(t.Context(), "retry.mp4", media.StreamOptions{}, true)
	}
	r.dl.open = true
	restart.tt.Frame()
	if err := restart.tt.Click("重试"); err != nil {
		t.Fatal(err)
	}
	drainUntil(t, r, "retry", func() bool { return !r.hasActiveDownloads() })
	if got, _ := os.ReadFile(failedPath); string(got) != "other work" {
		t.Fatal("retry overwrote a different download")
	}
	if got, err := os.ReadFile(r.dl.jobs[63].Dst); err != nil || string(got) != "/retry.mp4" {
		t.Fatalf("retry saved %q, %v", got, err)
	}
}

func TestPluginDownloadAllSelectedTrackAndCancel(t *testing.T) {
	useDownloads(t, t.TempDir())
	started := make(chan string, 2)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	env, pl := pluginDownloadEnv(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tok_av_fanren_s1_62.mp4" {
			io.WriteString(w, "episode 62")
			return
		}
		select {
		case started <- r.URL.Path:
		case <-ctx.Done():
			return
		}
		select {
		case <-r.Context().Done():
		case <-ctx.Done():
		}
	})
	a, tt := env.a, env.tt
	pl.detail.Variants = nil
	for i := range pl.episodes {
		pl.episodes[i].Track = onOff(i < 60, "上篇", "下篇")
	}
	tt.Frame()
	if err := tt.Click("下篇"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	pl.epIdx = 60
	a.pluginDownload(a.activePlugin(), pl)
	drainUntil(t, a, "single download", func() bool { return len(started) > 0 })
	if err := tt.Click("下载全集"); err != nil {
		t.Fatal(err)
	}
	drainUntil(t, a, "second batch request", func() bool { return len(started) == 2 })
	tt.Frame()
	shot(t, tt, "1414-cancel.png")
	if err := tt.Click("下载中 1/4 · 取消"); err != nil {
		t.Fatal(err)
	}
	drainUntil(t, a, "cancel", func() bool { return a.dl.jobs[2].cancel == nil })
	if len(a.dl.jobs) != 5 || a.dl.jobs[0].cancel == nil || !a.dl.jobs[1].Completed || a.dl.jobs[2].state() != "已中断" || a.dl.jobs[4].state() != "已中断" {
		t.Fatalf("canceled jobs: %v", a.dl.jobs)
	}
	a.dl.jobs[0].cancel()
	drainUntil(t, a, "single canceled", func() bool { return !a.hasActiveDownloads() })
	if calls := env.dp.resolveCalls; len(calls) != 4 || calls[2].Token != "tok_av_fanren_s1_62" || calls[3].Token != "tok_av_fanren_s1_63" {
		t.Fatalf("resolved outside the selected track or ahead of the queue: %v", calls)
	}
}
