package plugin

import (
	"context"
	"strings"
	"testing"
)

func TestAuthSpecThirdPartyBundleIconsAndAuth(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	pluginsDir := t.TempDir()

	reg, err := NewRegistry(RegistryOptions{
		PluginsDir:     pluginsDir,
		ProfileDir:     t.TempDir(),
		DisableBuiltin: true,
	})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	defer reg.Close()

	homeSVG := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="M3 10.5 12 3l9 7.5V21H3z"/></svg>`
	homeActiveSVG := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="M3 10.5 12 3l9 7.5V21H3z"/></svg>`

	manifestJSON := `{
		"id": "pixelfed",
		"version": "1.0.0",
		"name": "MyPixelfed",
		"label": "Pixelfed",
		"entry": "plugin.js",
		"network": {
			"baseUrl": "https://pixelfed.social",
			"loginUrl": "https://pixelfed.social/login"
		},
		"auth": {
			"webSign": true,
			"loginUrl": "https://pixelfed.social/auth/sign-in",
			"volatileCookies": ["pf_viewport", "pf_dpr"],
			"popupHosts": ["mastodon.social", ".oauth.fediverse.org"]
		},
		"capabilities": ["home", "catalog", "cookie_auth"],
		"channels": [
			{
				"id": "home",
				"title": "Home",
				"kind": "grid",
				"icon": "icons/home.svg",
				"activeIcon": "icons/home-active.svg"
			},
			{
				"id": "bad",
				"title": "Bad",
				"kind": "grid",
				"icon": "../escape.svg",
				"activeIcon": "icons/not-svg.png"
			}
		]
	}`

	installed, err := reg.Install(Bundle{
		ID:           "pixelfed",
		ManifestJSON: []byte(manifestJSON),
		Files: map[string][]byte{
			"plugin.js":             []byte(`export async function homeFeed() { return { sections: [] }; }`),
			"icons/home.svg":        []byte(homeSVG),
			"icons/home-active.svg": []byte(homeActiveSVG),
			"icons/not-svg.png":     []byte("PNG"),
		},
	})
	if err != nil {
		t.Fatalf("Install(pixelfed): %v", err)
	}

	if installed.Auth == nil || !installed.WebSignEnabled() {
		t.Fatalf("expected pixelfed WebSignEnabled=true, auth=%+v", installed.Auth)
	}
	if got := installed.EffectiveLoginURL(); got != "https://pixelfed.social/auth/sign-in" {
		t.Fatalf("EffectiveLoginURL = %q, want auth.loginUrl override", got)
	}
	if !installed.IsVolatileAuthCookie("PF_VIEWPORT") || !installed.IsVolatileAuthCookie("pf_dpr") {
		t.Fatal("expected declared volatileCookies to match case-insensitively")
	}
	if installed.IsVolatileAuthCookie("wd") {
		t.Fatal("explicit auth.volatileCookies must override legacy default wd")
	}
	hosts := installed.ExtraPopupHosts()
	if len(hosts) != 2 || hosts[0] != "mastodon.social" || hosts[1] != "oauth.fediverse.org" {
		t.Fatalf("ExtraPopupHosts = %v, want [mastodon.social oauth.fediverse.org]", hosts)
	}

	if string(installed.Icons["icons/home.svg"]) != homeSVG {
		t.Fatalf("Icons[icons/home.svg] = %q, want %q", string(installed.Icons["icons/home.svg"]), homeSVG)
	}
	if string(installed.Icons["icons/home-active.svg"]) != homeActiveSVG {
		t.Fatalf("Icons[icons/home-active.svg] = %q, want %q", string(installed.Icons["icons/home-active.svg"]), homeActiveSVG)
	}
	if _, ok := installed.Icons["icons/not-svg.png"]; ok {
		t.Fatal("non-svg channel icon must not be loaded into Manifest.Icons")
	}
	if len(installed.Icons) != 2 {
		t.Fatalf("expected exactly 2 SVG channel icons loaded, got %d (%v)", len(installed.Icons), installed.Icons)
	}

	inst, err := reg.Open("pixelfed")
	if err != nil {
		t.Fatalf("Open(pixelfed): %v", err)
	}
	chans, err := inst.Channels(context.Background())
	if err != nil {
		t.Fatalf("Channels: %v", err)
	}
	if len(chans) == 0 || chans[0].Icon != "icons/home.svg" || chans[0].ActiveIcon != "icons/home-active.svg" {
		t.Fatalf("Channels() did not preserve Icon/ActiveIcon: %+v", chans)
	}
}

func TestAuthSpecPreferWebQRWarmupAndClearCookies(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	reg, err := NewRegistry(RegistryOptions{
		PluginsDir:     t.TempDir(),
		ProfileDir:     t.TempDir(),
		DisableBuiltin: true,
	})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	defer reg.Close()

	manifestJSON := `{
		"id": "discourse",
		"version": "1.0.0",
		"name": "MyDiscourse",
		"label": "Discourse",
		"entry": "plugin.js",
		"network": {
			"baseUrl": "https://meta.discourse.org",
			"loginUrl": "https://meta.discourse.org/login"
		},
		"auth": {
			"preferWebQR": true,
			"warmupUrl": "https://meta.discourse.org/latest",
			"clearCookies": ["_t", "_forum_session"]
		},
		"capabilities": ["home", "cookie_auth", "qr_login"]
	}`

	m, err := reg.Install(Bundle{
		ID:           "discourse",
		ManifestJSON: []byte(manifestJSON),
		Files: map[string][]byte{
			"plugin.js": []byte(`export async function homeFeed() { return { sections: [] }; }`),
		},
	})
	if err != nil {
		t.Fatalf("Install(discourse): %v", err)
	}

	if !m.PreferWebQROnly() {
		t.Fatal("expected PreferWebQROnly=true from auth.preferWebQR")
	}
	if got := m.WebQRWarmupURL("discourse.org"); got != "https://meta.discourse.org/latest" {
		t.Fatalf("WebQRWarmupURL = %q, want https://meta.discourse.org/latest", got)
	}
	if !m.ShouldClearWebQRCookie("discourse.org", "_t", ".meta.discourse.org") {
		t.Fatal("expected _t on matching domain to be cleared")
	}
	if !m.ShouldClearWebQRCookie("discourse.org", "_FORUM_SESSION", "meta.discourse.org") {
		t.Fatal("expected _forum_session to match case-insensitively")
	}
	if m.ShouldClearWebQRCookie("discourse.org", "device_trust", ".meta.discourse.org") {
		t.Fatal("expected unlisted cookie to be preserved when clearCookies is configured")
	}
	if m.ShouldClearWebQRCookie("discourse.org", "_t", ".other.org") {
		t.Fatal("expected cookie on unrelated domain not to be cleared")
	}

	// Explicit Auth with empty ClearCookies clears all cookies on target domain.
	clearAll := Manifest{ID: "zhihu", Auth: &AuthSpec{}}
	if !clearAll.ShouldClearWebQRCookie("zhihu.com", "d_c0", ".zhihu.com") {
		t.Fatal("explicit Auth with empty ClearCookies must be authoritative and clear matching cookies")
	}
	if clearAll.PreferWebQROnly() {
		t.Fatal("explicit Auth with PreferWebQR=false must be authoritative")
	}
	if clearAll.WebQRWarmupURL("zhihu.com") != "" {
		t.Fatal("explicit Auth with empty WarmupURL must be authoritative")
	}

	// Explicit Auth with WebSign=false overrides legacy ins ID fallback.
	insOff := Manifest{ID: "ins", Auth: &AuthSpec{WebSign: false}}
	if insOff.WebSignEnabled() {
		t.Fatal("explicit Auth with WebSign=false must override legacy ins fallback")
	}
}

func TestAuthSpecLegacyNilFallbacks(t *testing.T) {
	t.Parallel()
	ins := Manifest{ID: "ins"}
	if !ins.WebSignEnabled() {
		t.Fatal("nil Auth fallback for ins must enable WebSign")
	}
	if !ins.IsVolatileAuthCookie("wd") || !ins.IsVolatileAuthCookie("dpr") || !ins.IsVolatileAuthCookie("rur") {
		t.Fatal("nil Auth fallback must retain default volatile cookies wd/dpr/rur")
	}
	if ins.IsVolatileAuthCookie("sessionid") {
		t.Fatal("sessionid must not be volatile")
	}
	if hosts := ins.ExtraPopupHosts(); len(hosts) != 4 {
		t.Fatalf("nil Auth fallback ExtraPopupHosts = %v, want 4 default OAuth hosts", hosts)
	}

	zh := Manifest{
		ID:      "zhihu",
		Layout:  LayoutFeed,
		Network: NetworkPolicy{LoginURL: "https://www.zhihu.com/signin"},
	}
	if !zh.PreferWebQROnly() {
		t.Fatal("nil Auth fallback for LayoutFeed must prefer WebQR")
	}
	if got := zh.WebQRWarmupURL("zhihu.com"); got != "https://www.zhihu.com/explore" {
		t.Fatalf("nil Auth zhihu warmup = %q, want https://www.zhihu.com/explore", got)
	}
	if zh.ShouldClearWebQRCookie("zhihu.com", "d_c0", ".zhihu.com") {
		t.Fatal("nil Auth zhihu fallback must preserve d_c0")
	}
	if !zh.ShouldClearWebQRCookie("zhihu.com", "z_c0", ".zhihu.com") {
		t.Fatal("nil Auth zhihu fallback must clear z_c0")
	}

	other := Manifest{ID: "other"}
	if other.WebSignEnabled() || other.PreferWebQROnly() || other.WebQRWarmupURL("example.com") != "" {
		t.Fatalf("unexpected non-default auth behavior for generic manifest: %+v", other)
	}
	if !other.ShouldClearWebQRCookie("example.com", "sid", ".example.com") {
		t.Fatal("generic manifest with nil Auth should clear matching-domain cookies")
	}
}

func TestBuiltinInsAndZhihuAuthAndIcons(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	reg, err := NewRegistry(RegistryOptions{
		PluginsDir:     t.TempDir(),
		ProfileDir:     t.TempDir(),
		DisableBuiltin: true,
	})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	defer reg.Close()

	insBundle, ok := BuiltinBundle("ins")
	if !ok {
		t.Fatal("builtin ins bundle missing")
	}
	insM, err := reg.Install(insBundle)
	if err != nil {
		t.Fatalf("Install(ins): %v", err)
	}
	if insM.Auth == nil || !insM.WebSignEnabled() {
		t.Fatalf("builtin ins missing auth.webSign: %+v", insM.Auth)
	}
	for _, ck := range []string{"wd", "dpr", "rur"} {
		if !insM.IsVolatileAuthCookie(ck) {
			t.Fatalf("builtin ins missing volatile cookie %q", ck)
		}
	}
	if len(insM.ExtraPopupHosts()) != 4 {
		t.Fatalf("builtin ins popupHosts = %v", insM.ExtraPopupHosts())
	}
	var homeIcon, videoIcon string
	for _, ch := range insM.Channels {
		switch ch.ID {
		case "home":
			homeIcon = ch.Icon
		case "video":
			videoIcon = ch.Icon
		}
	}
	if homeIcon != "icons/home.svg" || videoIcon != "icons/reels.svg" {
		t.Fatalf("builtin ins channel icons = home:%q video:%q", homeIcon, videoIcon)
	}
	for _, rel := range []string{"icons/home.svg", "icons/reels.svg"} {
		raw := string(insM.Icons[rel])
		if !strings.Contains(raw, "<svg ") || !strings.Contains(raw, `viewBox="0 0 24 24"`) {
			t.Fatalf("builtin ins icon %s missing valid 24x24 SVG markup: %q", rel, raw)
		}
	}

	zhBundle, ok := BuiltinBundle("zhihu")
	if !ok {
		t.Fatal("builtin zhihu bundle missing")
	}
	zhM, err := reg.Install(zhBundle)
	if err != nil {
		t.Fatalf("Install(zhihu): %v", err)
	}
	if zhM.Auth == nil || !zhM.PreferWebQROnly() {
		t.Fatalf("builtin zhihu missing auth.preferWebQR: %+v", zhM.Auth)
	}
	if got := zhM.WebQRWarmupURL("zhihu.com"); got != "https://www.zhihu.com/explore" {
		t.Fatalf("builtin zhihu warmupUrl = %q, want https://www.zhihu.com/explore", got)
	}
	for _, drop := range []string{"z_c0", "q_c1", "unlock_ticket", "gt_captcha_session"} {
		if !zhM.ShouldClearWebQRCookie("zhihu.com", drop, ".zhihu.com") {
			t.Fatalf("builtin zhihu must clear %q", drop)
		}
	}
	if zhM.ShouldClearWebQRCookie("zhihu.com", "d_c0", ".zhihu.com") {
		t.Fatal("builtin zhihu must preserve d_c0")
	}
}
