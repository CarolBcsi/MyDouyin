package app

import (
	"bytes"
	"context"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/hg"
)

// hgDownloadService plays what pb gives for an episode, its streams
// fetched with the default client.
type hgDownloadService struct {
	fakeHGService
	pb func(id string) (hg.Playback, error)
}

func (s *hgDownloadService) ResolvePlayback(_ context.Context, id string) (hg.Playback, error) {
	return s.pb(id)
}
func (s *hgDownloadService) MediaClient() *http.Client { return http.DefaultClient }

func drainUntil(t *testing.T, a *app, what string, ok func() bool) {
	t.Helper()
	deadline := time.After(20 * time.Second)
	for !ok() {
		select {
		case fn := <-a.posted:
			fn()
		case <-time.After(5 * time.Millisecond):
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func hgDownloadApp(t *testing.T, svc hg.Service, episodes int) (*app, *hgPlayer) {
	t.Helper()
	hp := &hgPlayer{series: hg.Series{ID: "s1", Title: `穿越: 王妃/归来?`}}
	for i := range episodes {
		hp.episodes = append(hp.episodes, hg.Episode{ID: "e" + string(rune('1'+i)), Index: i + 1})
	}
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, posted: make(chan func(), 256)})
	a.hg = &hgApp{svc: svc, player: hp}
	a.dl.gap = time.Millisecond
	return a, hp
}

// Episode files are named for Windows and macOS alike: none of the
// characters either forbids, no trailing dot or space, no device name.
func TestHGFileName(t *testing.T) {
	for in, want := range map[string]string{
		`穿越: 王妃/归来?`:             "穿越_ 王妃_归来_",
		`a<b>c|d*e"f\g`:          "a_b_c_d_e_f_g",
		"名字. . ":                 "名字",
		"CON":                    "_CON",
		"nul.txt":                "_nul.txt",
		"  ":                     "红果短剧",
		"tab\there":              "tab_here",
		strings.Repeat("长", 100): strings.Repeat("长", 80),
	} {
		if got := hgFileName(in); got != want {
			t.Errorf("hgFileName(%q) = %q, want %q", in, got, want)
		}
	}
	dir := t.TempDir()
	useDownloads(t, dir)
	if got, _ := hgEpisodeDst("剧", 7, 80); got != filepath.Join(dir, "剧", "第007集.mp4") {
		t.Errorf("episode 7 of 80 goes to %s", got)
	}
	if got, _ := hgEpisodeDst("剧", 7, 1200); got != filepath.Join(dir, "剧", "第0007集.mp4") {
		t.Errorf("episode 7 of 1200 goes to %s", got)
	}
}

// 下载全部 saves each episode not downloaded yet, one after another, the
// drawer telling how far it is; one already in Downloads is left alone.
func TestHGDownloadAllSkipsSavedEpisodes(t *testing.T) {
	downloads := t.TempDir()
	useDownloads(t, downloads)
	var asked atomic.Int32
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "ep.mp4", time.Time{}, strings.NewReader("episode "+r.URL.Path))
	}))
	defer cdn.Close()
	a, hp := hgDownloadApp(t, &hgDownloadService{pb: func(id string) (hg.Playback, error) {
		asked.Add(1)
		return hg.Playback{Streams: []hg.Stream{{URL: cdn.URL + "/" + id + ".mp4"}}}, nil
	}}, 3)
	saved := filepath.Join(downloads, "穿越_ 王妃_归来_", "第002集.mp4")
	os.MkdirAll(filepath.Dir(saved), 0o755)
	os.WriteFile(saved, []byte("mine"), 0o644)

	a.hgDownloadAll(hp)
	if done, n, running := a.dl.hgBatch("s1"); done != 0 || n != 2 || !running || a.toast != "「穿越: 王妃/归来?」已加入 2 集，跳过 1 集已下载的" {
		t.Fatalf("queued %d/%d running %v, toast %q", done, n, running, a.toast)
	}
	drainUntil(t, a, "both episodes", func() bool { _, _, running := a.dl.hgBatch("s1"); return !running })
	for _, ep := range []string{"001", "003"} {
		got, err := os.ReadFile(filepath.Join(filepath.Dir(saved), "第"+ep+"集.mp4"))
		if err != nil || !strings.HasPrefix(string(got), "episode /e") {
			t.Fatalf("episode %s: %q %v", ep, got, err)
		}
	}
	if got, _ := os.ReadFile(saved); string(got) != "mine" || asked.Load() != 2 {
		t.Fatalf("the saved episode became %q; %d episodes resolved", got, asked.Load())
	}
	if a.toast != "「穿越: 王妃/归来?」下载完成：2 集，失败 0 集" {
		t.Fatalf("toast %q", a.toast)
	}
	a.hgDownloadAll(hp)
	if a.toast != "「穿越: 王妃/归来?」的 3 集都已下载过" {
		t.Fatalf("again: %q", a.toast)
	}
}

// Cancelled, an episode leaves neither its file nor a .part, and the ones
// waiting stay unsaved.
func TestHGDownloadCancelLeavesNoFile(t *testing.T) {
	downloads := t.TempDir()
	useDownloads(t, downloads)
	started := make(chan struct{}, 4)
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000000")
		w.Write(bytes.Repeat([]byte("x"), 1000))
		w.(http.Flusher).Flush()
		started <- struct{}{}
		<-r.Context().Done()
	}))
	defer cdn.Close()
	a, hp := hgDownloadApp(t, &hgDownloadService{pb: func(id string) (hg.Playback, error) {
		return hg.Playback{Streams: []hg.Stream{{URL: cdn.URL + "/" + id + ".mp4"}}}, nil
	}}, 2)
	a.hgDownloadAll(hp)
	drainUntil(t, a, "the first episode saving", func() bool {
		j := a.dl.find(platformHongguo, "e1")
		return j != nil && strings.HasPrefix(j.status, "下载中")
	})
	<-started
	a.hgCancelAll("s1")
	drainUntil(t, a, "the cancel", func() bool { _, _, running := a.dl.hgBatch("s1"); return !running })
	dir := filepath.Join(downloads, "穿越_ 王妃_归来_")
	if es, _ := os.ReadDir(dir); len(es) != 0 {
		t.Fatalf("left behind %v", es)
	}
	if j := a.dl.find(platformHongguo, "e2"); j == nil || j.state() != "已中断" {
		t.Fatalf("the waiting episode: %+v", j)
	}
}

// A body shorter than it said is no file.
func TestSaveStreamRefusesShortBody(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "10")
		w.Write([]byte("abc"))
	}))
	defer srv.Close()
	dst := filepath.Join(t.TempDir(), "a", "第001集.mp4")
	if err := saveStream(t.Context(), srv.URL, dst, func(int64, int64) {}); err == nil {
		t.Fatal("a short body saved")
	}
	if es, _ := os.ReadDir(filepath.Dir(dst)); len(es) != 0 {
		t.Fatalf("left behind %v", es)
	}
}

// An encrypted episode (CENC, as 红果's single MP4s are) is saved decrypted:
// its pictures and sound decode as the clear file's do.
func TestHGDownloadDecryptsEncryptedEpisode(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found in PATH")
	}
	tmp := t.TempDir()
	run := func(args ...string) []byte {
		t.Helper()
		out, err := exec.Command(ffmpeg, append([]string{"-v", "error", "-y"}, args...)...).Output()
		if err != nil {
			t.Fatalf("ffmpeg %v: %v", args, err)
		}
		return out
	}
	clear, enc := filepath.Join(tmp, "clear.mp4"), filepath.Join(tmp, "enc.mp4")
	const keyHex = "00112233445566778899aabbccddeeff"
	run("-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100",
		"-t", "3", "-c:v", "libx264", "-g", "25", "-pix_fmt", "yuv420p", "-c:a", "aac", "-ac", "2", "-movflags", "+faststart", clear)
	run("-i", clear, "-c", "copy", "-movflags", "+faststart", "-encryption_scheme", "cenc-aes-ctr",
		"-encryption_key", keyHex, "-encryption_kid", "0102030405060708090a0b0c0d0e0f10", enc)
	data, err := os.ReadFile(enc)
	if err != nil {
		t.Fatal(err)
	}
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "ep.mp4", time.Time{}, bytes.NewReader(data))
	}))
	defer cdn.Close()
	downloads := filepath.Join(tmp, "Downloads")
	useDownloads(t, downloads)
	if _, err := hex.DecodeString(keyHex); err != nil {
		t.Fatal(err)
	}
	a, hp := hgDownloadApp(t, &hgDownloadService{pb: func(string) (hg.Playback, error) {
		return hg.Playback{Protected: true, KeyHex: keyHex, Streams: []hg.Stream{{URL: cdn.URL + "/ep.mp4", Protected: true}}}, nil
	}}, 1)
	a.hgDownload(hp, 0)
	j := a.dl.find(platformHongguo, "e1")
	drainUntil(t, a, "the episode", func() bool { return j.cancel == nil })
	if !j.Completed {
		t.Fatalf("download failed: %s", j.Error)
	}
	got := filepath.Join(downloads, "穿越_ 王妃_归来_", "第001集.mp4")
	if _, err := os.Stat(got + ".part"); !os.IsNotExist(err) {
		t.Fatalf(".part left: %v", err)
	}
	for _, stream := range []string{"0:v", "0:a"} {
		want := run("-i", clear, "-map", stream, "-f", "md5", "-")
		if have := run("-i", got, "-map", stream, "-f", "md5", "-"); !bytes.Equal(have, want) {
			t.Fatalf("%s decodes as %s, the clear file as %s", stream, have, want)
		}
	}
}

type hgRichDownloadService struct {
	fakeHGService
	pb      func(id string) (hg.Playback, error)
	eps     func(seriesID string) ([]hg.Episode, error)
	series  func(seriesID string) (hg.Series, error)
	seasons func(seriesID string) ([]hg.Season, error)
	danmaku func(seriesID, epID string, startMs int64, cursor string) (hg.DanmakuPage, error)
	image   func(rawURL string) ([]byte, error)
}

func (s *hgRichDownloadService) ResolvePlayback(_ context.Context, id string) (hg.Playback, error) {
	return s.pb(id)
}
func (s *hgRichDownloadService) ListEpisodes(_ context.Context, seriesID string) ([]hg.Episode, error) {
	if s.eps != nil {
		return s.eps(seriesID)
	}
	return nil, nil
}
func (s *hgRichDownloadService) GetSeries(_ context.Context, seriesID string) (hg.Series, error) {
	if s.series != nil {
		return s.series(seriesID)
	}
	return hg.Series{ID: seriesID}, nil
}
func (s *hgRichDownloadService) Seasons(_ context.Context, seriesID string) ([]hg.Season, error) {
	if s.seasons != nil {
		return s.seasons(seriesID)
	}
	return nil, nil
}
func (s *hgRichDownloadService) ListDanmaku(_ context.Context, seriesID, epID string, startMs int64, cursor string) (hg.DanmakuPage, error) {
	if s.danmaku != nil {
		return s.danmaku(seriesID, epID, startMs, cursor)
	}
	return hg.DanmakuPage{}, nil
}
func (s *hgRichDownloadService) Image(_ context.Context, rawURL string) ([]byte, error) {
	if s.image != nil {
		return s.image(rawURL)
	}
	return nil, nil
}
func (s *hgRichDownloadService) MediaClient() *http.Client { return http.DefaultClient }

// TestHGDetailSingleSeasonAndWholeSeriesDownloadWithSidecars exercises Hongguo
// series detail page single-episode, current-season, and multi-season whole-
// series downloads with media-library cover posters and XML danmaku sidecars,
// plus clean skipping when toggles are disabled and best-effort resilience.
func TestHGDetailSingleSeasonAndWholeSeriesDownloadWithSidecars(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	downloads := t.TempDir()
	useDownloads(t, downloads)

	cover1 := []byte("JPEG-SEASON-1-POSTER")
	cover2 := []byte("JPEG-SEASON-2-POSTER")
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cover-s1.jpg":
			_, _ = w.Write(cover1)
		case "/cover-s2.jpg":
			_, _ = w.Write(cover2)
		default:
			http.ServeContent(w, r, "ep.mp4", time.Time{}, strings.NewReader("mp4:"+r.URL.Path))
		}
	}))
	defer cdn.Close()

	var coverFetches atomic.Int32
	svc := &hgRichDownloadService{
		pb: func(id string) (hg.Playback, error) {
			return hg.Playback{Streams: []hg.Stream{{URL: cdn.URL + "/" + id + ".mp4"}}}, nil
		},
		eps: func(seriesID string) ([]hg.Episode, error) {
			switch seriesID {
			case "s1":
				return []hg.Episode{
					{ID: "s1e1", Index: 1, Title: "第1集"},
					{ID: "s1e2", Index: 2, Title: "第2集"},
				}, nil
			case "s2":
				return []hg.Episode{
					{ID: "s2e1", Index: 1, Title: "第1集"},
					{ID: "s2e2", Index: 2, Title: "第2集"},
				}, nil
			default:
				return nil, nil
			}
		},
		series: func(seriesID string) (hg.Series, error) {
			if seriesID == "s2" {
				return hg.Series{ID: "s2", Title: "权宠天下 第2季", CoverURL: cdn.URL + "/cover-s2.jpg"}, nil
			}
			return hg.Series{ID: "s1", Title: "权宠天下 第1季", CoverURL: cdn.URL + "/cover-s1.jpg"}, nil
		},
		seasons: func(string) ([]hg.Season, error) {
			return []hg.Season{
				{SeriesID: "s1", Title: "权宠天下 第1季", Label: "第1季", CoverURL: cdn.URL + "/cover-s1.jpg", ReleaseStatus: hg.ReleaseFinished, Current: true},
				{SeriesID: "s2", Title: "权宠天下 第2季", Label: "第2季", CoverURL: cdn.URL + "/cover-s2.jpg", ReleaseStatus: hg.ReleaseFinished},
				{SeriesID: "s3", Title: "权宠天下 第3季", Label: "第3季", ReleaseStatus: hg.ReleaseUpcoming},
			}, nil
		},
		danmaku: func(_ string, epID string, _ int64, cursor string) (hg.DanmakuPage, error) {
			if epID == "s2e2" {
				// Simulate sidecar fetch error: must not fail the video download.
				return hg.DanmakuPage{}, http.ErrHandlerTimeout
			}
			if cursor == "" {
				return hg.DanmakuPage{
					Items: []hg.Danmaku{
						{ID: "d1", At: 3500 * time.Millisecond, Text: "前方高能 & <精彩>"},
					},
					Cursor:  "p2",
					HasMore: true,
				}, nil
			}
			return hg.DanmakuPage{
				Items: []hg.Danmaku{
					{ID: "d2", At: 12 * time.Second, Text: "二刷打卡"},
				},
				HasMore: false,
			}, nil
		},
		image: func(rawURL string) ([]byte, error) {
			coverFetches.Add(1)
			resp, err := http.Get(rawURL)
			if err != nil {
				return nil, err
			}
			defer resp.Body.Close()
			var buf bytes.Buffer
			_, err = buf.ReadFrom(resp.Body)
			return buf.Bytes(), err
		},
	}

	a := withRoots(&app{
		pages:        []*page{stub("推荐", 1)},
		posted:       make(chan func(), 256),
		settingsFile: filepath.Join(t.TempDir(), "settings.json"),
		mode:         modeHongguo,
	})
	a.hg = &hgApp{svc: svc, img: newImages(func(string) ([]byte, error) { return nil, nil }, func(fn func()) { a.post(fn) })}
	a.dl.gap = time.Millisecond
	detailPage := &hgPage{
		kind:     hgPageDetail,
		seriesID: "s1",
		series:   hg.Series{ID: "s1", Title: "权宠天下 第1季", CoverURL: cdn.URL + "/cover-s1.jpg"},
		episodes: []hg.Episode{
			{ID: "s1e1", Index: 1, Title: "第1集"},
			{ID: "s1e2", Index: 2, Title: "第2集"},
		},
		seasons: []hg.Season{
			{SeriesID: "s1", Title: "权宠天下 第1季", Label: "第1季", CoverURL: cdn.URL + "/cover-s1.jpg", ReleaseStatus: hg.ReleaseFinished, Current: true},
			{SeriesID: "s2", Title: "权宠天下 第2季", Label: "第2季", CoverURL: cdn.URL + "/cover-s2.jpg", ReleaseStatus: hg.ReleaseFinished},
			{SeriesID: "s3", Title: "权宠天下 第3季", Label: "第3季", ReleaseStatus: hg.ReleaseUpcoming},
		},
		epLoaded: true,
	}
	a.hg.stack = []*hgPage{detailPage}

	tt := newTester(a)
	tt.SetSize(1400, 900)
	tt.Frame()

	// Detail page exposes current-season download, whole-series download, and single-episode download toggle.
	if !tt.HasText("下载本季") || !tt.HasText("下载整剧") || !tt.HasText("下载单集") {
		t.Fatalf("detail page missing download actions: %q", tt.Texts())
	}

	// 选集下载 offers the season's episodes (#1430).
	if err := tt.Click("选集下载"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.epPick.open || len(a.epPick.items) != 2 || !tt.HasText("选择要下载的集数") {
		t.Fatalf("选集下载 on the detail page: %+v", a.epPick)
	}
	a.epPick.open = false
	tt.Frame()

	// 1. Toggles OFF: pick single episode 1 -> writes only .mp4, no poster.jpg and no .xml.
	if err := tt.Click("下载单集"); err != nil {
		t.Fatalf("click 下载单集: %v", err)
	}
	tt.Frame()
	if err := tt.Click("下载第1集"); err != nil {
		t.Fatalf("click 下载第1集: %v", err)
	}
	drainUntil(t, a, "s1e1 without sidecars", func() bool {
		j := a.dl.find(platformHongguo, "s1e1")
		return j != nil && j.cancel == nil && j.Completed
	})
	season1Dir := filepath.Join(downloads, "权宠天下 第1季")
	if !onDiskFile(filepath.Join(season1Dir, "第001集.mp4")) {
		t.Fatalf("missing s1e1 mp4")
	}
	if onDiskFile(filepath.Join(season1Dir, "poster.jpg")) || onDiskFile(filepath.Join(season1Dir, "第001集.xml")) {
		t.Fatalf("sidecars should be skipped when toggles are off")
	}

	// 2. Turn both sidecar toggles ON -> download episode 2 via detail page single-episode mode.
	a.dl.saveCover = true
	a.dl.saveDanmakuSub = true
	tt.Frame()
	if err := tt.Click("下载第2集"); err != nil {
		t.Fatalf("click 下载第2集: %v", err)
	}
	drainUntil(t, a, "s1e2 with sidecars", func() bool {
		j := a.dl.find(platformHongguo, "s1e2")
		return j != nil && j.cancel == nil && j.Completed
	})
	if gotPoster, err := os.ReadFile(filepath.Join(season1Dir, "poster.jpg")); err != nil || !bytes.Equal(gotPoster, cover1) {
		t.Fatalf("season poster mismatch: err=%v got=%q", err, gotPoster)
	}
	gotXML, err := os.ReadFile(filepath.Join(season1Dir, "第002集.xml"))
	if err != nil {
		t.Fatalf("missing danmaku xml: %v", err)
	}
	xmlStr := string(gotXML)
	if !strings.Contains(xmlStr, "前方高能 &amp; &lt;精彩&gt;") || !strings.Contains(xmlStr, "二刷打卡") || !strings.Contains(xmlStr, `p="3.500,1,25,16777215,`) {
		t.Fatalf("unexpected danmaku xml: %s", xmlStr)
	}

	// 3. Click 下载整剧 -> downloads released seasons (Season 1 + Season 2, skipping upcoming Season 3)
	// into <Downloads>/权宠天下/第1季/第001集.mp4 and <Downloads>/权宠天下/第2季/第001集.mp4
	// with whole-series poster.jpg and per-season poster.jpg.
	if err := tt.Click("下载整剧"); err != nil {
		t.Fatalf("click 下载整剧: %v", err)
	}
	group := hgWholeSeriesGroupKey(detailPage.seasons, detailPage.seriesID)
	drainUntil(t, a, "whole series batch queued", func() bool {
		_, n, running := a.dl.groupBatch(platformHongguo, group)
		return n == 4 && (running || !a.dl.hgWholeLoading[group])
	})
	drainUntil(t, a, "whole series batch finished", func() bool {
		_, n, running := a.dl.groupBatch(platformHongguo, group)
		return n == 4 && !running
	})

	wholeRoot := filepath.Join(downloads, "权宠天下")
	if got, err := os.ReadFile(filepath.Join(wholeRoot, "poster.jpg")); err != nil || !bytes.Equal(got, cover1) {
		t.Fatalf("whole-series poster.jpg mismatch: err=%v got=%q", err, got)
	}
	if got, err := os.ReadFile(filepath.Join(wholeRoot, "第1季", "poster.jpg")); err != nil || !bytes.Equal(got, cover1) {
		t.Fatalf("season 1 poster.jpg mismatch: err=%v got=%q", err, got)
	}
	if got, err := os.ReadFile(filepath.Join(wholeRoot, "第2季", "poster.jpg")); err != nil || !bytes.Equal(got, cover2) {
		t.Fatalf("season 2 poster.jpg mismatch: err=%v got=%q", err, got)
	}
	for _, rel := range []string{
		filepath.Join("第1季", "第001集.mp4"),
		filepath.Join("第1季", "第001集.xml"),
		filepath.Join("第1季", "第002集.mp4"),
		filepath.Join("第2季", "第001集.mp4"),
		filepath.Join("第2季", "第001集.xml"),
		filepath.Join("第2季", "第002集.mp4"),
	} {
		if !onDiskFile(filepath.Join(wholeRoot, rel)) {
			t.Fatalf("expected file missing: %s", rel)
		}
	}
	// s2e2 had danmaku error: .mp4 succeeded and no broken .xml or .part was created.
	if onDiskFile(filepath.Join(wholeRoot, "第2季", "第002集.xml")) || onDiskFile(filepath.Join(wholeRoot, "第2季", "第002集.xml.part")) {
		t.Fatalf("s2e2 should not create xml on danmaku fetch failure")
	}
	// Upcoming season 3 must not create a folder.
	if _, err := os.Stat(filepath.Join(wholeRoot, "第3季")); !os.IsNotExist(err) {
		t.Fatalf("upcoming season 3 should be skipped")
	}
	if coverFetches.Load() == 0 {
		t.Fatalf("expected cover image fetches")
	}
}
