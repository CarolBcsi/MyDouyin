package app

import (
	"path/filepath"
	"testing"
)

func TestTikTokRegionNormalizeAndPresets(t *testing.T) {
	t.Parallel()
	if len(tiktokRegionPresets) < 20 {
		t.Fatalf("expected at least 20 TikTok region presets, got %d", len(tiktokRegionPresets))
	}
	for _, want := range []string{"US", "JP", "GB", "SG", "KR", "TW", "HK", "MY", "CA", "AU", "DE", "FR", "TH", "VN", "ID", "PH", "BR", "MX", "ES", "IT"} {
		if !isPresetTikTokRegion(want) {
			t.Fatalf("missing preset TikTok region %q", want)
		}
		opt := tiktokRegionOptionFor(want)
		code, ok := tiktokRegionCodeFromOption(opt)
		if !ok || code != want {
			t.Fatalf("round-trip preset %q via %q = (%q, %v)", want, opt, code, ok)
		}
	}

	for _, tc := range []struct {
		raw  string
		want string
		ok   bool
	}{
		{"nl", "NL", true},
		{"  se ", "SE", true},
		{"NZ", "NZ", true},
		{"", "", false},
		{"U", "", false},
		{"USA", "", false},
		{"12", "", false},
		{"U1", "", false},
		{"中国", "", false},
	} {
		got, ok := normalizeTikTokRegion(tc.raw)
		if got != tc.want || ok != tc.ok {
			t.Fatalf("normalizeTikTokRegion(%q) = (%q, %v), want (%q, %v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

func TestTikTokRegionCustomCodeUIPersistenceAndValidation(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "settings.json")
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, settingsOpen: true})
	a.loadSettings(file)

	tt := newTester(a)
	tt.Frame()

	// Select a newly added preset with Chinese label ("HK - 中国香港").
	tvClickScrolled(t, a, tt, "TikTok 区域选择")
	tt.Frame()
	if !tt.HasText("HK") || !tt.HasText("中国香港") || !tt.HasText("DE") || !tt.HasText("德国") {
		t.Fatalf("expanded TikTok region presets missing from popup: %q", tt.Texts())
	}
	if err := tt.Click("HK - 中国香港"); err != nil {
		t.Fatalf("click HK - 中国香港: %v", err)
	}
	tt.Frame()
	if a.ttRegion != "HK" {
		t.Fatalf("a.ttRegion = %q, want HK", a.ttRegion)
	}

	// Switch to custom region code entry.
	tvClickScrolled(t, a, tt, "TikTok 区域选择")
	tt.Frame()
	if r, ok := tt.Find("DE - 德国"); ok { // the list's last choice may be below its edge
		tt.Scroll(r.X+r.W/2, r.Y+r.H/2, 0, 2000)
		tt.Frame()
	}
	if err := tt.Click(tiktokRegionCustomChoice); err != nil {
		t.Fatalf("click custom choice: %v", err)
	}
	tt.Frame()
	if !tt.HasText("自定义地区码") {
		t.Fatalf("custom region row not shown after choosing %q", tiktokRegionCustomChoice)
	}

	// Invalid code rejected with toast and leaves region unchanged.
	a.ttRegionDraft = "123"
	tt.Frame()
	tvClickScrolled(t, a, tt, "应用")
	tt.Frame()
	if a.ttRegion != "HK" {
		t.Fatalf("invalid custom code changed a.ttRegion to %q", a.ttRegion)
	}
	if !tt.HasText("请输入两位英文字母国家/地区代码") {
		t.Fatalf("expected validation error toast for invalid region code; texts=%q", tt.Texts())
	}

	// Lowercase custom ISO code "nl" is normalized to "NL", applied, and persisted.
	a.ttRegionDraft = " nl "
	tt.Frame()
	tvClickScrolled(t, a, tt, "应用")
	tt.Frame()
	if a.ttRegion != "NL" {
		t.Fatalf("a.ttRegion = %q, want NL", a.ttRegion)
	}
	flushTestSettings(t, a)

	// Reload settings into a fresh app: custom region "NL" persists and displays custom row.
	reloaded := withRoots(&app{pages: []*page{stub("推荐", 1)}, settingsOpen: true})
	reloaded.loadSettings(file)
	if reloaded.ttRegion != "NL" {
		t.Fatalf("reloaded.ttRegion = %q, want NL", reloaded.ttRegion)
	}
	tt2 := newTester(reloaded)
	tt2.Frame()
	if !tt2.HasText("自定义地区码") {
		t.Fatalf("reloaded custom region NL did not display custom input row")
	}
	if reloaded.ttRegionDraft != "NL" {
		t.Fatalf("reloaded.ttRegionDraft = %q, want NL", reloaded.ttRegionDraft)
	}
}
