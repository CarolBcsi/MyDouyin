package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"douyin/internal/netproxy"
)

// A failed update leaves a way on: the download page and the installer at a
// mirror. 更新线路 is kept (#1200, #1317).
func TestFailedUpdateOffersTheDownloadPageAndAMirror(t *testing.T) {
	defer netproxy.SetReleaseSource("")
	defer func(f func(string)) { writeClipboardText = f }(writeClipboardText)
	copied, opened := "", ""
	writeClipboardText = func(s string) { copied = s }

	file := filepath.Join(t.TempDir(), "settings.json")
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, posted: make(chan func(), 8), openExternalURL: func(url string) error { opened = url; return nil }})
	a.loadSettings(file)
	a.upd.check = func(context.Context) (*release, error) { return nil, errors.New("offline") }
	tt := newTester(a)
	a.openSettings(settingsAbout)
	tt.Frame()
	if tt.HasText("手动下载") || !tt.HasText("更新线路") {
		t.Fatalf("before a failure: %q", tt.Texts())
	}

	a.checkUpdate(true)
	(<-a.posted)()
	tt.Frame()
	click(t, tt, "打开下载页")
	if opened != netproxy.ReleasePage {
		t.Errorf("opened %q", opened)
	}
	a.upd.found = &release{Version: "9.9.9"}
	tt.Frame()
	click(t, tt, "复制镜像链接")
	if !strings.HasPrefix(copied, "https://wget.la/https://github.com/margbug01/MyDouyin/releases/latest/download/mydouyin") || !strings.Contains(copied, "9.9.9") {
		t.Errorf("copied %q", copied)
	}

	a.setReleaseSource("gh-proxy.com")
	tt.Frame()
	click(t, tt, "复制镜像链接")
	if !strings.HasPrefix(copied, "https://gh-proxy.com/") {
		t.Errorf("with a source chosen, copied %q", copied)
	}
	flushTestSettings(t, a)
	raw, _ := os.ReadFile(file)
	back := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	back.loadSettings(file)
	if back.upd.source != "gh-proxy.com" {
		t.Errorf("更新线路 = %q after a restart: %s", back.upd.source, raw)
	}
}

func TestInstallerNamesAreThoseOfARelease(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ goos, arch, want string }{
		{"windows", "amd64", "mydouyin-setup-0.3.32-amd64.exe"},
		{"darwin", "arm64", "mydouyin-0.3.32-arm64.dmg"},
		{"linux", "amd64", "mydouyin_0.3.32_amd64.deb"},
		{"linux", "arm64", ""},
	} {
		if got := installerName(tc.goos, tc.arch, "0.3.32"); got != tc.want {
			t.Errorf("%s/%s: %q, want %q", tc.goos, tc.arch, got, tc.want)
		} else if got != "" && !strings.HasSuffix(netproxy.MirrorURL(got), "/"+got) {
			t.Errorf("%s has no mirror link: %s", got, netproxy.MirrorURL(got))
		}
	}
}
