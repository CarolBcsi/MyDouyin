package netproxy

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// web answers requests by the longest prefix of their URL it knows; anything
// else cannot be reached.
type web struct {
	mu    sync.Mutex
	pages map[string]func(*http.Request) *http.Response
	hosts []string
}

func (w *web) RoundTrip(req *http.Request) (*http.Response, error) {
	w.mu.Lock()
	w.hosts = append(w.hosts, req.URL.Host)
	var page func(*http.Request) *http.Response
	best := -1
	for prefix, p := range w.pages {
		if len(prefix) > best && strings.HasPrefix(req.URL.String(), prefix) {
			page, best = p, len(prefix)
		}
	}
	w.mu.Unlock()
	if page == nil {
		return nil, errors.New("connection reset by peer")
	}
	resp := page(req)
	resp.Request = req
	return resp, nil
}

func text(body string) func(*http.Request) *http.Response {
	return func(req *http.Request) *http.Response {
		resp := &http.Response{StatusCode: 200, Header: http.Header{}}
		var off int
		if _, err := fmt.Sscanf(req.Header.Get("Range"), "bytes=%d-", &off); err == nil {
			resp.StatusCode = http.StatusPartialContent
			resp.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", off, len(body)-1, len(body)))
		}
		resp.Body, resp.ContentLength = io.NopCloser(strings.NewReader(body[off:])), int64(len(body)-off)
		return resp
	}
}

func redirect(to string) func(*http.Request) *http.Response {
	return func(*http.Request) *http.Response {
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": {to}}, Body: http.NoBody}
	}
}

func fetch(t *testing.T, rt http.RoundTripper, url string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	resp, err := (&http.Client{Transport: rt}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err == nil && resp.StatusCode != 200 {
		err = fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return string(b), err
}

func sum(s string) string {
	b := sha256.Sum256([]byte(s))
	return hex.EncodeToString(b[:])
}

const (
	testRelease = "https://mydouyin.pages.dev/mydouyin/"
	testPlugins = "https://raw.githubusercontent.com/margbug01/mydouyin-plugins/main/"
)

// github.com answers in mainland China where the host it sends downloads to
// does not: neither a check nor a download may stop there (#1200, #1317).
func TestReleaseMirrorWhenOnlyTheDownloadHostIsBlocked(t *testing.T) {
	for _, name := range []string{"mobile-latest.json", "mydouyin-tv-0.4.11-universal.apk"} {
		w := &web{pages: map[string]func(*http.Request) *http.Response{
			"https://github.com/": redirect("https://release-assets.githubusercontent.com/file"),
			"https://wget.la/":    text("the file"),
		}}
		if got, err := fetch(t, newReleaseMirror(w), testRelease+name); got != "the file" || err != nil {
			t.Errorf("%s = %q, %v; want it from the mirror", name, got, err)
		}
	}
}

// The index is for the mirrors that are not ours: a check that GitHub answers
// does not wait for it.
func TestReleaseMirrorDoesNotWaitForTheIndex(t *testing.T) {
	w := &web{pages: map[string]func(*http.Request) *http.Response{
		"https://github.com/": text("direct"),
		"https://mydouyin.pages.dev/": func(req *http.Request) *http.Response {
			<-req.Context().Done()
			return &http.Response{StatusCode: 504, Body: http.NoBody}
		},
	}}
	m := newReleaseMirror(w)
	m.index = &indexCache{key: ReleasePublicKey}
	start := time.Now()
	if got, err := fetch(t, m, testRelease+"SHA256SUMS"); got != "direct" || err != nil {
		t.Fatalf("SHA256SUMS = %q, %v", got, err)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("took %v with the index out of reach", took)
	}
}

// A mirror in front of GitHub is someone else's server: what it says the TVBox
// engine or a plugin is gets run, so it has to match the signed index.
func TestReleaseMirrorChecksWhatRunsCodeAgainstTheIndex(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	index := func(files map[string]string) func(*http.Request) *http.Response {
		raw, err := ReleaseIndex{Serial: 1, Mirrors: defaultGitHubProxyMirrors, Files: files}.Sign(key)
		if err != nil {
			t.Fatal(err)
		}
		return text(string(raw))
	}
	for name, url := range map[string]string{"tvbox-engine.json": testRelease + "tvbox-engine.json", "plugins/index.json": testPlugins + "index.json"} {
		for _, tc := range []struct {
			what  string
			index func(*http.Request) *http.Response
			want  string
		}{
			{"no index", nil, ""},
			{"one that does not list it", index(nil), ""},
			{"one that lists it", index(map[string]string{name: sum("genuine")}), "genuine"},
		} {
			w := &web{pages: map[string]func(*http.Request) *http.Response{
				"https://wget.la/":     text("altered"),
				"https://gh-proxy.org": text("genuine"),
			}}
			if tc.index != nil {
				w.pages["https://margbug01.github.io/"] = tc.index
			}
			m := newReleaseMirror(w)
			m.index = &indexCache{key: base64.StdEncoding.EncodeToString(pub)}
			if got, err := fetch(t, m, url); got != tc.want || (err == nil) != (tc.want != "") {
				t.Errorf("%s with %s = %q, %v; want %q", name, tc.what, got, err, tc.want)
			}
		}
	}
}

// Whoever is offline or slow, the newest index of those that answer is used,
// and with it the mirrors it lists; an unsigned one never is.
func TestReleaseMirrorFollowsTheNewestSignedIndex(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	_, stranger, _ := ed25519.GenerateKey(nil)
	index := func(key ed25519.PrivateKey, serial int64, mirror string) func(*http.Request) *http.Response {
		raw, err := ReleaseIndex{Serial: serial, Mirrors: []string{mirror}}.Sign(key)
		if err != nil {
			t.Fatal(err)
		}
		return text(string(raw))
	}
	w := &web{pages: map[string]func(*http.Request) *http.Response{
		"https://cdn.jsdelivr.net/":     index(key, 1, "https://old.example/"),
		"https://margbug01.github.io/":  index(key, 2, "https://new.example/"),
		"https://mydouyin.pages.dev/":   index(stranger, 3, "https://bad.example/"),
		"https://old.example/":          text("old"),
		"https://new.example/https://g": text("new"),
		"https://bad.example/":          text("bad"),
	}}
	m := newReleaseMirror(w)
	m.index = &indexCache{key: base64.StdEncoding.EncodeToString(pub)}
	if got, err := fetch(t, m, testRelease+"mydouyin-0.3.33-windows-amd64.tar.gz"); got != "new" || err != nil {
		t.Fatalf("download = %q, %v; want it from the mirror of the newest index", got, err)
	}

	raw, _ := ReleaseIndex{Serial: 1}.Sign(key)
	if _, err := OpenReleaseIndex([]byte(strings.Replace(string(raw), `"payload": "e`, `"payload": "f`, 1)), m.index.key); err == nil {
		t.Error("an altered index opened")
	}
}

// A plugin's package comes from someone else's server only as the file the
// market lists; an altered one is asked of the next.
func TestReleaseMirrorChecksPluginPackages(t *testing.T) {
	w := &web{pages: map[string]func(*http.Request) *http.Response{
		"https://wget.la/":      text("altered"),
		"https://gh-proxy.org/": text("package"),
	}}
	url := testPlugins + "dist/emby-0.1.2.mdp"
	if got, err := fetch(t, newReleaseMirror(w), url); err == nil {
		t.Errorf("unchecked package = %q from a mirror", got)
	}
	req, _ := http.NewRequestWithContext(ExpectSHA256(context.Background(), sum("package")), http.MethodGet, url, nil)
	resp, err := newReleaseMirror(w).RoundTrip(req)
	if err != nil {
		t.Fatalf("listed package: %v", err)
	}
	if b, _ := io.ReadAll(resp.Body); string(b) != "package" {
		t.Errorf("listed package = %q", b)
	}
}

type brokenBody struct {
	r    io.Reader
	hang <-chan struct{} // nil: breaks off
}

func (b brokenBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if err == io.EOF {
		if b.hang != nil {
			<-b.hang
		}
		return 0, errors.New("connection reset by peer")
	}
	return n, err
}

func (brokenBody) Close() error { return nil }

// A download that breaks off or stops goes on where it was from the next
// mirror, not from the start.
func TestReleaseMirrorDownloadGoesOnFromTheNextMirror(t *testing.T) {
	defer func(d time.Duration) { assetStallTimeout = d }(assetStallTimeout)
	assetStallTimeout = 50 * time.Millisecond
	const file = "0123456789abcdef"
	for _, hang := range []bool{false, true} {
		w := &web{pages: map[string]func(*http.Request) *http.Response{
			"https://github.com/": func(req *http.Request) *http.Response {
				b := brokenBody{r: strings.NewReader(file[:6])}
				if hang {
					b.hang = req.Context().Done()
				}
				return &http.Response{StatusCode: 200, Body: b, ContentLength: int64(len(file))}
			},
			"https://wget.la/": func(*http.Request) *http.Response { // knows no ranges
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(file)), ContentLength: int64(len(file))}
			},
			"https://gh-proxy.org/": text(file),
		}}
		if got, err := fetch(t, newReleaseMirror(w), testRelease+"mydouyin-tv-0.4.11-universal.apk"); got != file || err != nil {
			t.Errorf("hang=%v: download = %q, %v; want %q", hang, got, err, file)
		}
	}
}

// tricklingBody brings a byte each time every has passed.
type tricklingBody struct {
	io.Reader
	every time.Duration
}

func (b tricklingBody) Read(p []byte) (int, error) {
	time.Sleep(b.every)
	return b.Reader.Read(p[:1])
}

func (tricklingBody) Close() error { return nil }

// A mirror that answers but crawls does not get to serve the whole download,
// and when all do, the fastest finishes it.
func TestReleaseMirrorLeavesASlowMirror(t *testing.T) {
	defer func(d time.Duration, r float64) { assetSpeedWindow, assetSlowRate = d, r }(assetSpeedWindow, assetSlowRate)
	assetSpeedWindow, assetSlowRate = 30*time.Millisecond, 1000
	file := strings.Repeat("0123456789", 6)
	crawl := func(every time.Duration, served *int) func(*http.Request) *http.Response {
		whole := text(file)
		return func(req *http.Request) *http.Response {
			resp := whole(req)
			*served++
			resp.Body = tricklingBody{resp.Body, every}
			return resp
		}
	}
	var github, wget, org, com int
	w := &web{pages: map[string]func(*http.Request) *http.Response{
		"https://github.com/":   crawl(12*time.Millisecond, &github),
		"https://wget.la/":      crawl(4*time.Millisecond, &wget),
		"https://gh-proxy.org/": crawl(12*time.Millisecond, &org),
	}}
	const apk = testRelease + "mydouyin-tv-0.4.11-universal.apk"
	if got, err := fetch(t, newReleaseMirror(w), apk); got != file || err != nil {
		t.Fatalf("download = %q, %v", got, err)
	}
	if github != 1 || org != 1 || wget != 2 {
		t.Errorf("requests: github %d, gh-proxy.org %d, wget.la %d; want each tried and wget.la, the fastest, again", github, org, wget)
	}

	github, wget, org = 0, 0, 0
	w.pages["https://gh-proxy.com/"] = func(req *http.Request) *http.Response { com++; return text(file)(req) }
	if got, err := fetch(t, newReleaseMirror(w), apk); got != file || err != nil || com != 1 || wget > 1 {
		t.Errorf("download = %q, %v with gh-proxy.com asked %d times; want the fast one to finish", got, err, com)
	}
}

func TestReleaseSourceComesFirst(t *testing.T) {
	defer SetReleaseSource("")
	w := &web{pages: map[string]func(*http.Request) *http.Response{
		"https://github.com/":   text("direct"),
		"https://gh-proxy.com/": text("chosen"),
	}}
	SetReleaseSource("gh-proxy.com")
	if got, err := fetch(t, newReleaseMirror(w), testRelease+"SHA256SUMS"); got != "chosen" || err != nil {
		t.Errorf("SHA256SUMS = %q, %v; want it from the chosen source", got, err)
	}
	delete(w.pages, "https://gh-proxy.com/")
	if got, err := fetch(t, newReleaseMirror(w), testRelease+"SHA256SUMS"); got != "direct" || err != nil {
		t.Errorf("SHA256SUMS = %q, %v; want another source when the chosen one fails", got, err)
	}
	SetReleaseSource("gone.example")
	if s := ReleaseSource(); s != "" {
		t.Errorf("source = %q for one no longer known, want automatic", s)
	}
}

type delayedResetBody struct {
	r     io.Reader
	delay time.Duration
}

func (b delayedResetBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if err == io.EOF {
		time.Sleep(b.delay)
		return 0, errors.New("connection reset by peer")
	}
	return n, err
}

func (delayedResetBody) Close() error { return nil }

func TestResumingBodyStallTimerRace(t *testing.T) {
	defer func(d time.Duration) { assetStallTimeout = d }(assetStallTimeout)
	assetStallTimeout = 5 * time.Millisecond
	const file = "0123456789abcdef"
	w := &web{pages: map[string]func(*http.Request) *http.Response{
		"https://github.com/": func(*http.Request) *http.Response {
			return &http.Response{
				StatusCode:    200,
				Body:          delayedResetBody{r: strings.NewReader(file[:6]), delay: 15 * time.Millisecond},
				ContentLength: int64(len(file)),
			}
		},
		"https://wget.la/": text(file),
	}}
	if got, err := fetch(t, newReleaseMirror(w), testRelease+"mydouyin-tv-0.4.11-universal.apk"); got != file || err != nil {
		t.Fatalf("download = %q, %v; want %q", got, err, file)
	}
}
