package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"douyin/internal/fq"
	"github.com/gen2brain/h265/heic"
)

// #1104: Fanqie chapter illustrations come from ByteDance CDNs as HEIC; their
// proxy URLs carry format=jpeg so Android 6–10 and clients sending empty or
// HEIC Accept headers always receive universal JPEG bytes.
func TestFanqieChapterHEICImagesTranscodeToJPEG1104(t *testing.T) {
	trustImageHosts(t)
	heicBytes := heicCover(t)

	const (
		bookID = "7200000000000001104"
		itemID = "7200000000000011104"
	)

	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/heic")
		_, _ = w.Write(heicBytes)
	}))
	t.Cleanup(cdn.Close)

	picURL := cdn.URL + "/novel-pic/strip~tplv-snk2bdmkp8-31.image"
	fqSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/reader/directory/detail" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"chapterListWithVolume": [][]map[string]any{{
						{"itemId": itemID, "title": "第一章 半小时漫画", "needPay": 0},
					}},
				},
			})
			return
		}
		if r.URL.Path == "/reader/"+itemID {
			content := fmt.Sprintf(`<p>开场旁白。</p><div class="bodyPic"><img src=%q img-width="1200" img-height="1800"/></div><p>结尾旁白。</p>`, picURL)
			raw, _ := json.Marshal(map[string]any{
				"reader": map[string]any{
					"chapterData": map[string]any{
						"bookId":   bookID,
						"itemId":   itemID,
						"bookName": "半小时漫画",
						"title":    "第一章 半小时漫画",
						"content":  content,
					},
				},
			})
			fmt.Fprintf(w, `<html><script>window.__INITIAL_STATE__=%s;</script></html>`, raw)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(fqSrv.Close)

	old := newFQService
	newFQService = func(cfg fq.Config) (*fq.Service, error) {
		cfg.DisableOHG = true
		cfg.DisableAppChannel = true
		cfg.QPS, cfg.Burst = 100, 100
		cfg.WebBaseURL, cfg.SearchBaseURL = fqSrv.URL, fqSrv.URL
		cfg.HTTPClient = fqSrv.Client()
		return fq.NewService(cfg)
	}
	t.Cleanup(func() { newFQService = old })

	c := startCore(t, Config{})
	var ch ReadChapter
	if st := call(t, c, "GET", "/api/v1/fanqie/chapter?book="+bookID+"&item="+itemID, nil, &ch); st != http.StatusOK {
		t.Fatalf("GET /api/v1/fanqie/chapter: HTTP %d", st)
	}
	if len(ch.Images) != 1 || ch.Images[0].Index != 1 {
		t.Fatalf("images = %+v, want 1 image at paragraph 1", ch.Images)
	}
	u, err := url.Parse(ch.Images[0].URL)
	if err != nil || u.Path != "/api/v1/image" || u.Query().Get("format") != "jpeg" || u.Query().Get("url") != picURL {
		t.Fatalf("unexpected image proxy url: %q (err=%v)", ch.Images[0].URL, err)
	}

	// Both empty Accept (Android 6–8 / bare HTTP client) and HEIC Accept (Android 9–10)
	// must receive transcoded JPEG for chapter illustrations.
	for _, accept := range []string{"", "*/*", "image/heic,image/heif,image/webp,image/jpeg"} {
		resp, body := coverBytes(t, c, ch.Images[0].URL, accept)
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/jpeg" {
			t.Fatalf("accept=%q: status=%d content-type=%q, want 200 image/jpeg", accept, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
		if _, err := jpeg.Decode(bytes.NewReader(body)); err != nil {
			t.Fatalf("accept=%q: invalid JPEG body: %v", accept, err)
		}
	}
}

// #1104: maxCoverPixels accommodates tall vertical comic/book strips (>16M px)
// and heicToJPEG transcodes tall-aspect HEIC images cleanly.
func TestHEICToJPEGTallStripSupport1104(t *testing.T) {
	t.Parallel()
	if maxCoverPixels < 32<<20 {
		t.Fatalf("maxCoverPixels = %d, want >= %d for tall comic strips", maxCoverPixels, 32<<20)
	}
	src := image.NewRGBA(image.Rect(0, 0, 32, 384))
	for y := 0; y < 384; y++ {
		for x := 0; x < 32; x++ {
			src.SetRGBA(x, y, color.RGBA{R: uint8(y % 256), G: uint8(x * 7), B: 90, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := heic.Encode(&buf, src, heic.EncodeOptions{}); err != nil {
		t.Fatalf("heic.Encode: %v", err)
	}
	jpg := heicToJPEG(buf.Bytes())
	if len(jpg) == 0 {
		t.Fatal("heicToJPEG returned nil for tall vertical HEIC strip")
	}
	img, err := jpeg.Decode(bytes.NewReader(jpg))
	if err != nil {
		t.Fatalf("jpeg.Decode: %v", err)
	}
	if got := img.Bounds().Size(); got != image.Pt(32, 384) {
		t.Fatalf("decoded size = %v, want 32x384", got)
	}
}

// #1104: Reader plugin chapter image proxy URLs also carry format=jpeg so any
// HEIC plugin illustration transcodes cleanly while JPEG/PNG stays untouched.
func TestReaderPluginImageURLRequestsJPEGFormat1104(t *testing.T) {
	t.Parallel()
	c := startCore(t, Config{})
	u := c.env.readerImageURL(Mode("weread"), "https://res.weread.qq.com/wrepub/p1.jpg")
	if !strings.Contains(u, "format=jpeg") {
		t.Fatalf("readerImageURL = %q, want format=jpeg", u)
	}
	if got := c.env.readerImageURL(Mode("weread"), ""); got != "" {
		t.Fatalf("empty raw url returned %q, want empty", got)
	}
}
