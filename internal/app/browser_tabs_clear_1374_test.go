package app

import (
	"os"
	"path/filepath"
	"testing"
)

// #1374: 清屏 is saved, so a machine where it was once left on hid the tabs
// on every page from launch on, back only while the pointer was at the top.
// It is the video's captions and bullet comments that it takes away.
func TestClearScreenKeepsBrowserTabs1374(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, layout, shown string }{
		{"top", "", "全部标签页"},
		{"side", "side", "收起侧边标签栏"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "settings.json")
			if err := os.WriteFile(file, []byte(`{"browserMode":true,"clearScreen":true,"browserTabLayout":"`+tc.layout+`"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			a := newBrowserChromeTestApp()
			a.loadSettings(file)
			t.Cleanup(func() { stopSettingsSave(a) })
			tt := newTester(a)
			tt.Frame()
			if !a.clear || !a.browser.on {
				t.Fatalf("settings not loaded: clear %v, tabs %v", a.clear, a.browser.on)
			}
			if _, ok := tt.Find(tc.shown); !ok {
				t.Fatal("清屏 hid the tabs of a normal window")
			}

			a.theater = true // 网页全屏 leaves the video alone in the window
			tt.Frame()
			if _, ok := tt.Find(tc.shown); ok {
				t.Fatal("网页全屏 kept the tabs")
			}
		})
	}
}
