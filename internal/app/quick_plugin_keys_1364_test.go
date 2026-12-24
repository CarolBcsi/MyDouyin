package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"douyin/internal/plugin"

	"github.com/egoist/mygo/ui"
)

// newQuickPluginApp is an app with its settings in dir and the comic and
// zhihu plugins installed.
func newQuickPluginApp(t *testing.T, settings string) *app {
	t.Helper()
	file := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(file, []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	a := newBrowserChromeTestApp()
	stubOfflineServices(a)
	a.loadSettings(file)
	a.openHubLog()
	t.Cleanup(func() { stopSettingsSave(a) })
	installQuickPlugin(t, a, "comic")
	installQuickPlugin(t, a, "zhihu")
	return a
}

func installQuickPlugin(t *testing.T, a *app, id string) {
	t.Helper()
	bundle, ok := plugin.BuiltinBundle(id)
	if !ok {
		t.Fatalf("no bundle of %s", id)
	}
	if _, err := a.ensurePluginRegistry().Install(bundle); err != nil {
		t.Fatal(err)
	}
}

// Its keys open a plugin's 分区 wherever it stands in the lists, wait while
// it is hidden or uninstalled, and work again once it is back; the bindings
// of an older settings.json stay as they are (#1364).
func TestQuickOpenPluginKeys1364(t *testing.T) {
	t.Parallel()
	a := newQuickPluginApp(t, `{"keyBindings":{"quickBili":"Ctrl+Alt+B,F13","quickPlugin:comic":"Ctrl+Alt+C,Ctrl+Shift+F14"}}`)
	comic := pluginMode("comic")
	tt := newTester(a)
	opens := func(mods ui.Modifiers, key ui.Key) appMode {
		a.switchMode(modeDouyin)
		tt.Frame()
		tt.Key(mods, key)
		tt.Frame()
		return a.mode
	}
	if m := opens(0, ui.KeyF13); m != modeBili {
		t.Fatalf("旧绑定 F13 opened %v", m)
	}
	if m := opens(ui.Ctrl|ui.Alt, ui.KeyC); m != comic {
		t.Fatalf("Ctrl+Alt+C opened %v, want 漫画", m)
	}

	a.modes.move(comic, 1)
	if m := opens(ui.Ctrl|ui.Shift, ui.KeyF14); m != comic {
		t.Fatalf("the backup key opened %v after reordering, want 漫画", m)
	}
	a.modes.hide(comic, true)
	if m := opens(ui.Ctrl|ui.Alt, ui.KeyC); m != modeDouyin {
		t.Fatalf("a hidden plugin's key opened %v", m)
	}
	a.modes.hide(comic, false)
	a.switchMode(modeDouyin)
	a.uninstallPlugin("comic")
	if m := opens(ui.Ctrl|ui.Alt, ui.KeyC); m != modeDouyin {
		t.Fatalf("an uninstalled plugin's key opened %v", m)
	}

	// Another key bound and the app started again, meanwhile.
	a.bindKey(quickPluginAction(pluginMode("zhihu")), 0, keyCombo{ui.Ctrl | ui.Alt, ui.KeyZ})
	if err := a.flushSettings(); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(a.settingsFile)
	if err != nil {
		t.Fatal(err)
	}
	a = newQuickPluginApp(t, string(saved))
	tt = newTester(a)
	if m := opens(ui.Ctrl|ui.Alt, ui.KeyC); m != comic {
		t.Fatalf("Ctrl+Alt+C opened %v once 漫画 was back", m)
	}
	if m := opens(ui.Ctrl|ui.Alt, ui.KeyZ); m != pluginMode("zhihu") {
		t.Fatalf("Ctrl+Alt+Z opened %v, want 知乎", m)
	}
	if m := opens(ui.Ctrl|ui.Alt, ui.KeyB); m != modeBili {
		t.Fatalf("旧绑定 Ctrl+Alt+B opened %v", m)
	}

	a.setBrowserMode(true)
	a.openModeBrowserTab(modeDouyin, false)
	n := len(a.browser.tabs)
	tt.Frame()
	tt.Key(ui.Ctrl|ui.Alt, ui.KeyC)
	if cur := a.browserActiveTab(); len(a.browser.tabs) != n+1 || cur.pluginID != "comic" {
		t.Fatalf("with tabs on: %d tabs, active %+v; want 漫画 in a new one", len(a.browser.tabs), cur)
	}
}

// 快捷键 lists the plugins switched on, and a key one has, listed or not, is
// not taken from it unasked (#1364).
func TestQuickOpenPluginKeySettings1364(t *testing.T) {
	a := newQuickPluginApp(t, `{"keyBindings":{"quickPlugin:comic":"Ctrl+Alt+C"}}`)
	a.modes.hide(pluginMode("zhihu"), true)
	a.openSettings(settingsKeys)
	a.settingsKeyQuery = "快速打开"
	tt := newTester(a)
	tt.Frame()
	if !tt.HasText("快速打开漫画") || !tt.HasText("快速打开抖音") || tt.HasText("快速打开知乎") {
		t.Fatalf("快捷键 lists %q", tt.Texts())
	}

	press := func(id keyActionID) string {
		a.keyRec = &keyRecording{id: id, other: actNone}
		a.recordKey(ui.InputEvent{Kind: ui.InputKeyDown, Mods: ui.Ctrl | ui.Alt, Key: ui.KeyC})
		if a.keyRec == nil {
			return "bound"
		}
		return a.keyRec.note
	}
	if note := press(actQuickBili); !strings.Contains(note, "已用于「快速打开漫画」") {
		t.Fatalf("binding 漫画's key elsewhere: %s", note)
	}
	a.uninstallPlugin("comic")
	if note := press(actQuickBili); !strings.Contains(note, "已用于「快速打开漫画（未启用）」") {
		t.Fatalf("binding an uninstalled plugin's key elsewhere: %s", note)
	}
	a.bindKey(actQuickBili, 0, keyCombo{ui.Ctrl | ui.Alt, ui.KeyC}) // 交换
	if len(a.bound(quickPluginAction(pluginMode("comic"))).combos) != 0 || a.bound(actQuickBili).combos[0].key != ui.KeyC {
		t.Fatal("交换 left the key with both")
	}

	setUILang(langEnglish)
	defer setUILang(langChinese)
	for zh, en := range map[string]string{"快速打开漫画": "Quickly open Comic", "快速打开 MyFoo": "Quickly open MyFoo", "快速打开漫画（未启用）": "Quickly open Comic (off)"} {
		if got := tl(zh); got != en {
			t.Errorf("%s in English: %q, want %q", zh, got, en)
		}
	}
}
