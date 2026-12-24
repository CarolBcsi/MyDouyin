package app

import (
	"path/filepath"
	"testing"

	"douyin/internal/yt"
)

// 播放时携带 YouTube 登录态 is on until switched off, reaches the client at
// once, and is kept for the next launch (#1349).
func TestYTSignedPlaySwitch(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "settings.json")
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, posted: make(chan func(), 16), settingsFile: file, volume: 1,
		newYTService: func(yt.Config) yt.Service { return &stubYTService{} }})
	a.loadSettings(file)
	tt := newTester(a)
	t.Cleanup(a.ytClose)
	anonymous := a.ytConfig().AnonymousFirst
	if anonymous() {
		t.Fatal("the login should be used in playback by default")
	}
	a.openModeSettings(modeYouTube)
	a.settingsQuery = "播放时携带 YouTube 登录态"
	tt.Frame()
	if err := tt.Click("播放时携带 YouTube 登录态开关"); err != nil {
		t.Fatalf("%v, texts %q", err, tt.Texts())
	}
	if !anonymous() {
		t.Fatal("switched off, playback still asks as the account first")
	}
	flushTestSettings(t, a)
	b := &app{}
	b.loadSettings(file)
	if !b.ytConfig().AnonymousFirst() {
		t.Fatal("the switch was not kept for the next launch")
	}
}
