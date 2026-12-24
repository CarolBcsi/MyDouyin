package app

import (
	"path/filepath"
	"slices"
	"testing"

	livepkg "douyin/internal/live"
)

func TestLiveDeleteDefaultAndImportedGroupsPersistAcrossReloadAndReimport(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "live-follows.json")
	st, err := livepkg.NewFollowStore(path)
	if err != nil {
		t.Fatalf("NewFollowStore: %v", err)
	}

	// Import a backup with a channel in default group "LOL", a channel in channel-only
	// imported group "赛博", and a custom group "FPS".
	backup := []byte(`{
		"schema": "yourown-live-backup-v1",
		"customGroups": ["FPS", "LOL"],
		"channels": [
			{"platform": "huya", "roomId": "660000", "name": "LPL官方", "group": "LOL"},
			{"platform": "douyu", "roomId": "9999", "name": "赛博主播", "group": "赛博"}
		]
	}`)
	res, err := st.ImportBackup(backup)
	if err != nil || res.Added != 2 {
		t.Fatalf("ImportBackup = %+v, err=%v", res, err)
	}
	for _, want := range []string{"全部", "LOL", "王者", "户外", "娱乐", "综合", "FPS", "赛博"} {
		if !slices.Contains(st.Groups(), want) {
			t.Fatalf("initial Groups() missing %q: %v", want, st.Groups())
		}
	}

	// Delete built-in default group "LOL" and imported groups "FPS" and "赛博".
	for _, g := range []string{"LOL", "FPS", "赛博"} {
		if err := st.DeleteGroup(g); err != nil {
			t.Fatalf("DeleteGroup(%q): %v", g, err)
		}
	}
	for _, gone := range []string{"LOL", "FPS", "赛博"} {
		if slices.Contains(st.Groups(), gone) {
			t.Fatalf("Groups() still contains deleted %q: %v", gone, st.Groups())
		}
	}
	for _, ch := range st.List() {
		if ch.Group != "综合" {
			t.Fatalf("channel %s group = %q, want fallback 综合", ch.ID, ch.Group)
		}
	}

	// Delete "综合" itself: channels should move to another remaining group, and "综合" stays gone.
	if err := st.DeleteGroup("综合"); err != nil {
		t.Fatalf("DeleteGroup(综合): %v", err)
	}
	if slices.Contains(st.Groups(), "综合") {
		t.Fatalf("Groups() still contains deleted 综合: %v", st.Groups())
	}
	for _, ch := range st.List() {
		if ch.Group == "综合" {
			t.Fatalf("channel %s still assigned to deleted 综合", ch.ID)
		}
	}

	// Reload from disk (simulated restart): none of the deleted groups may reappear.
	reloaded, err := livepkg.NewFollowStore(path)
	if err != nil {
		t.Fatalf("reload NewFollowStore: %v", err)
	}
	for _, gone := range []string{"LOL", "综合", "FPS", "赛博"} {
		if slices.Contains(reloaded.Groups(), gone) {
			t.Fatalf("after restart Groups() resurrected %q: %v", gone, reloaded.Groups())
		}
	}

	// Re-importing a backup mentioning deleted default group "LOL" must NOT resurrect "LOL".
	reimport := []byte(`{
		"schema": "yourown-live-backup-v1",
		"customGroups": ["LOL", "新导入"],
		"channels": [
			{"platform": "bilibili", "roomId": "6", "name": "B站赛事", "group": "LOL"}
		]
	}`)
	if _, err := reloaded.ImportBackup(reimport); err != nil {
		t.Fatalf("re-ImportBackup: %v", err)
	}
	if slices.Contains(reloaded.Groups(), "LOL") {
		t.Fatalf("re-import resurrected hidden default group LOL: %v", reloaded.Groups())
	}
	if !slices.Contains(reloaded.Groups(), "新导入") {
		t.Fatalf("re-import dropped non-hidden group 新导入: %v", reloaded.Groups())
	}

	// Deleting ALL remaining non-"全部" groups leaves only "全部" even after restart.
	for _, g := range append([]string(nil), reloaded.Groups()...) {
		if g == "全部" {
			continue
		}
		if err := reloaded.DeleteGroup(g); err != nil {
			t.Fatalf("DeleteGroup(%q): %v", g, err)
		}
	}
	if !slices.Equal(reloaded.Groups(), []string{"全部"}) {
		t.Fatalf("after deleting all groups, Groups() = %v, want [全部]", reloaded.Groups())
	}
	reloadedAllGone, err := livepkg.NewFollowStore(path)
	if err != nil {
		t.Fatalf("reload all gone: %v", err)
	}
	if !slices.Equal(reloadedAllGone.Groups(), []string{"全部"}) {
		t.Fatalf("after restart with all groups deleted, Groups() = %v, want [全部]", reloadedAllGone.Groups())
	}

	// Restoring default groups brings back the built-in defaults.
	if err := reloadedAllGone.RestoreDefaultGroups(); err != nil {
		t.Fatalf("RestoreDefaultGroups: %v", err)
	}
	for _, d := range livepkg.DefaultGroups {
		if !slices.Contains(reloadedAllGone.Groups(), d) {
			t.Fatalf("after restore Groups() missing default %q: %v", d, reloadedAllGone.Groups())
		}
	}
}

func TestLiveRenameDefaultGroupHidesOldNameAcrossReload(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "live-follows.json")
	st, err := livepkg.NewFollowStore(path)
	if err != nil {
		t.Fatalf("NewFollowStore: %v", err)
	}
	if _, _, err := st.Add(livepkg.Channel{Platform: livepkg.PlatformHuya, RoomID: "123", Name: "主播A", Group: "王者"}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := st.RenameGroup("王者", "农药"); err != nil {
		t.Fatalf("RenameGroup: %v", err)
	}
	reloaded, err := livepkg.NewFollowStore(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if slices.Contains(reloaded.Groups(), "王者") || !slices.Contains(reloaded.Groups(), "农药") {
		t.Fatalf("after rename+reload Groups() = %v", reloaded.Groups())
	}
	if got := reloaded.List()[0].Group; got != "农药" {
		t.Fatalf("channel group = %q, want 农药", got)
	}
}

func TestLiveHubUIDeleteDefaultGroupAndRestore(t *testing.T) {
	t.Parallel()
	env := newMyLiveTestEnv(t)
	env.a.switchMode(modeLive)
	env.settle()

	if !slices.Contains(env.a.ml.follows.Groups(), "LOL") {
		t.Fatalf("expected default group LOL before delete: %v", env.a.ml.follows.Groups())
	}

	// Select default group pill "LOL" -> delete confirm button appears -> double click deletes it.
	if err := env.tt.Click("LOL"); err != nil {
		t.Fatalf("click LOL pill: %v", err)
	}
	env.tt.Frame()
	if err := env.tt.Click("删除分组"); err != nil {
		t.Fatalf("first click 删除分组 on default group LOL: %v", err)
	}
	env.tt.Frame()
	if err := env.tt.Click("确认删除"); err != nil {
		t.Fatalf("second click 确认删除 on default group LOL: %v", err)
	}
	env.tt.Frame()

	if slices.Contains(env.a.ml.follows.Groups(), "LOL") {
		t.Fatalf("LOL still present after UI delete: %v", env.a.ml.follows.Groups())
	}
	if env.a.ml.groupFilter != "全部" {
		t.Fatalf("groupFilter = %q, want 全部", env.a.ml.groupFilter)
	}

	// Restore default groups button should be shown and restore LOL.
	if err := env.tt.Click("恢复默认分组"); err != nil {
		t.Fatalf("click 恢复默认分组: %v", err)
	}
	env.tt.Frame()
	if !slices.Contains(env.a.ml.follows.Groups(), "LOL") {
		t.Fatalf("LOL not restored after clicking 恢复默认分组: %v", env.a.ml.follows.Groups())
	}
}
