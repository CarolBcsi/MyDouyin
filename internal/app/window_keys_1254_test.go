package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestWindowKeysDefaultsAndSettingsGroup1254(t *testing.T) {
	t.Parallel()
	want := map[keyActionID][]keyCombo{
		actModeGroup1:     {{ui.Cmd, ui.Key1}},
		actModeGroup2:     {{ui.Cmd, ui.Key2}},
		actModeGroup3:     {{ui.Cmd, ui.Key3}},
		actModeGroup4:     {{ui.Cmd, ui.Key4}},
		actModeGroup5:     {{ui.Cmd, ui.Key5}},
		actModeGroup6:     {{ui.Cmd, ui.Key6}},
		actWindowPin:      {{ui.Cmd | ui.Shift, ui.KeyT}},
		actSeeThroughDown: {{ui.Cmd | ui.Shift, ui.KeyBracketLeft}},
		actSeeThroughUp:   {{ui.Cmd | ui.Shift, ui.KeyBracketRight}},
		actZoomIn:         {{ui.Cmd, ui.KeyEqual}, {ui.Cmd | ui.Shift, ui.KeyEqual}},
		actZoomOut:        {{ui.Cmd, ui.KeyMinus}},
		actZoomReset:      {{ui.Cmd, ui.Key0}},
	}
	d := resolveKeys(nil)
	for id, keys := range want {
		if !slices.Equal(d[id].combos, keys) {
			t.Errorf("%s defaults = %v, want %v", keyActions[id].id, d[id].combos, keys)
		}
		for _, k := range keys {
			if owners := keyOwners(&d, id, actNone, k); len(owners) > 0 {
				t.Errorf("default %s %v conflicts with %v", keyActions[id].id, k, owners)
			}
		}
	}

	var winActs []keyActionID
	var winFixed []fixedKey
	for _, g := range keyGroups {
		if g.title == "窗口" {
			winActs = g.acts
			winFixed = g.fixed
			break
		}
	}
	if len(winFixed) != 0 {
		t.Fatalf("窗口 group still has fixed uneditable keys: %+v", winFixed)
	}
	for _, id := range windowKeyActionIDs {
		if !slices.Contains(winActs, id) {
			t.Fatalf("窗口 group missing customizable action %s", keyActions[id].id)
		}
	}
	for _, k := range []ui.Key{ui.Key7, ui.Key8, ui.Key9} {
		if what, ok := reservedKey(keyCombo{ui.Cmd, k}); ok {
			t.Fatalf("Cmd+%v still reserved as %q", k, what)
		}
	}
}

func TestWindowKeysClearRebindAndFreeForBrowserActions1254(t *testing.T) {
	t.Parallel()
	a := newBrowserChromeTestApp()
	a.settingsFile = filepath.Join(t.TempDir(), "settings.json")
	tt := newTester(a)
	tt.Frame()

	// Default Cmd+Shift+T toggles always-on-top, Cmd+= zooms in, Cmd+0 resets zoom.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyT)
	tt.Frame()
	if !a.alwaysOnTop {
		t.Fatal("default Cmd+Shift+T did not toggle alwaysOnTop")
	}
	tt.Key(ui.Cmd, ui.KeyEqual)
	tt.Frame()
	if a.uiScale <= 1 {
		t.Fatalf("default Cmd+= did not zoom in: uiScale=%v", a.uiScale)
	}
	tt.Key(ui.Cmd, ui.Key0)
	tt.Frame()
	if a.uiScale != 1 {
		t.Fatalf("default Cmd+0 did not reset zoom: uiScale=%v", a.uiScale)
	}

	// Clearing actModeGroup1 and actWindowPin via Backspace in recorder works and disables old combos.
	a.keyRec = &keyRecording{id: actModeGroup1, slot: 0, other: actNone}
	a.recordKey(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyBackspace})
	if len(a.bound(actModeGroup1).combos) != 0 {
		t.Fatalf("actModeGroup1 not cleared: %v", a.bound(actModeGroup1).combos)
	}
	a.keyRec = &keyRecording{id: actWindowPin, slot: 0, other: actNone}
	a.recordKey(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyBackspace})
	if len(a.bound(actWindowPin).combos) != 0 {
		t.Fatalf("actWindowPin not cleared: %v", a.bound(actWindowPin).combos)
	}

	prevPin := a.alwaysOnTop
	tt.Key(ui.Cmd|ui.Shift, ui.KeyT)
	tt.Frame()
	if a.alwaysOnTop != prevPin {
		t.Fatal("cleared actWindowPin still toggled alwaysOnTop on Cmd+Shift+T")
	}

	// Freed Cmd+1 also binds cleanly onto an overlapping non-browser action (actClear).
	a.keyRec = &keyRecording{id: actClear, slot: 0, other: actNone}
	a.recordKey(ui.InputEvent{Kind: ui.InputKeyDown, Mods: ui.Cmd, Key: ui.Key1})
	if a.keyRec != nil || !slices.Equal(a.bound(actClear).combos, []keyCombo{{ui.Cmd, ui.Key1}}) {
		t.Fatalf("recording freed Cmd+1 for actClear failed: rec=%+v combos=%v", a.keyRec, a.bound(actClear).combos)
	}
	a.bindKey(actClear, 0, keyCombo{0, ui.KeyJ})

	// Freed Cmd+1, Cmd+7, and Cmd+Shift+T can be recorded onto browser/other actions with zero reservedKey rejection.
	a.keyRec = &keyRecording{id: actBrowserNewTab, slot: 0, other: actNone}
	a.recordKey(ui.InputEvent{Kind: ui.InputKeyDown, Mods: ui.Cmd, Key: ui.Key1})
	if a.keyRec != nil || !slices.Equal(a.bound(actBrowserNewTab).combos, []keyCombo{{ui.Cmd, ui.Key1}}) {
		t.Fatalf("recording Cmd+1 for actBrowserNewTab failed: rec=%+v combos=%v", a.keyRec, a.bound(actBrowserNewTab).combos)
	}

	a.keyRec = &keyRecording{id: actBrowserSwitcher, slot: 0, other: actNone}
	a.recordKey(ui.InputEvent{Kind: ui.InputKeyDown, Mods: ui.Cmd, Key: ui.Key7})
	if a.keyRec != nil || !slices.Equal(a.bound(actBrowserSwitcher).combos, []keyCombo{{ui.Cmd, ui.Key7}}) {
		t.Fatalf("recording Cmd+7 for actBrowserSwitcher failed: rec=%+v combos=%v", a.keyRec, a.bound(actBrowserSwitcher).combos)
	}

	a.unbindKey(actBrowserReopenTab, 0)
	a.keyRec = &keyRecording{id: actBrowserReopenTab, slot: 0, other: actNone}
	a.recordKey(ui.InputEvent{Kind: ui.InputKeyDown, Mods: ui.Cmd | ui.Shift, Key: ui.KeyT})
	if a.keyRec != nil || !slices.Equal(a.bound(actBrowserReopenTab).combos, []keyCombo{{ui.Cmd | ui.Shift, ui.KeyT}}) {
		t.Fatalf("recording Cmd+Shift+T for actBrowserReopenTab failed: rec=%+v combos=%v", a.keyRec, a.bound(actBrowserReopenTab).combos)
	}

	// Rebinding actZoomIn and adding a backup key works and persists across settings reload.
	a.keyRec = &keyRecording{id: actZoomIn, slot: 0, other: actNone}
	a.recordKey(ui.InputEvent{Kind: ui.InputKeyDown, Mods: ui.Alt | ui.Shift, Key: ui.KeyEqual})
	if a.keyRec != nil {
		t.Fatalf("rebinding actZoomIn failed: %+v", a.keyRec)
	}
	a.unbindKey(actZoomIn, 1)
	a.keyRec = &keyRecording{id: actZoomIn, slot: 1, other: actNone}
	a.recordKey(ui.InputEvent{Kind: ui.InputKeyDown, Mods: ui.Cmd, Key: ui.Key8})
	if a.keyRec != nil {
		t.Fatalf("adding backup Cmd+8 to actZoomIn failed: %+v", a.keyRec)
	}
	tt.Key(ui.Cmd, ui.KeyEqual)
	tt.Frame()
	if a.uiScale != 1 {
		t.Fatalf("old Cmd+= still zoomed in after rebind: uiScale=%v", a.uiScale)
	}
	tt.Key(ui.Cmd, ui.Key8)
	tt.Frame()
	if a.uiScale <= 1 {
		t.Fatalf("rebound Cmd+8 did not zoom in: uiScale=%v", a.uiScale)
	}

	flushTestSettings(t, a)
	raw, err := os.ReadFile(a.settingsFile)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, wantKey := range []string{`"modeGroup1": ""`, `"windowPin": ""`, `"zoomIn":`} {
		if !strings.Contains(text, wantKey) {
			t.Fatalf("settings.json missing %s:\n%s", wantKey, text)
		}
	}

	reloaded := &app{}
	reloaded.loadSettings(a.settingsFile)
	if len(reloaded.bound(actModeGroup1).combos) != 0 || len(reloaded.bound(actWindowPin).combos) != 0 {
		t.Fatalf("cleared bindings did not round-trip: group1=%v pin=%v", reloaded.bound(actModeGroup1).combos, reloaded.bound(actWindowPin).combos)
	}
	if !slices.Equal(reloaded.bound(actZoomIn).combos, a.bound(actZoomIn).combos) {
		t.Fatalf("reloaded zoomIn=%v, want %v", reloaded.bound(actZoomIn).combos, a.bound(actZoomIn).combos)
	}
	if !slices.Equal(reloaded.bound(actBrowserNewTab).combos, []keyCombo{{ui.Cmd, ui.Key1}}) {
		t.Fatalf("reloaded browserNewTab=%v, want [Cmd+1]", reloaded.bound(actBrowserNewTab).combos)
	}
}
