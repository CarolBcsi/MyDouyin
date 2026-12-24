package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"douyin/internal/hub"
)

func TestSearchRetentionSettingsPersistenceAndPruneUI1252(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "settings.json")
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	a.loadSettings(file)
	a.openHubLog()

	if got := a.effectiveSearchRetentionDays(); got != hub.DefaultSearchRetentionDays {
		t.Fatalf("default retention = %d, want %d", got, hub.DefaultSearchRetentionDays)
	}
	if got := a.hub.SearchRetentionDays(); got != hub.DefaultSearchRetentionDays {
		t.Fatalf("hub retention = %d, want %d", got, hub.DefaultSearchRetentionDays)
	}

	// Open Settings → 频道与账号 and change retention to 长期保存 via UI.
	tt := newTester(a)
	tt.Frame()
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("click 设置: %v", err)
	}
	tt.Frame()
	if err := tt.Click("频道与账号"); err != nil {
		t.Fatalf("click 频道与账号: %v", err)
	}
	tt.Frame()
	if !tt.HasText("搜索历史保留时长") || !tt.HasText("清理旧搜索历史") {
		t.Fatalf("missing search retention UI: %q", tt.Texts())
	}
	// Scroll the settings body down until 长期保存 is inside the viewport.
	if nav, ok := tt.Find("频道与账号"); ok {
		for range 12 {
			if pos, found := tt.Find("长期保存"); found && pos.Y > 80 && pos.Y < 620 {
				break
			}
			tt.Scroll(nav.X+300, nav.Y+200, 0, 120)
			tt.Frame()
		}
	}
	if err := tt.Click("长期保存"); err != nil {
		t.Fatalf("click 长期保存: %v", err)
	}
	tt.Frame()

	if got := a.effectiveSearchRetentionDays(); got != hub.SearchRetentionUnlimited {
		t.Fatalf("after clicking 长期保存: %d, want %d", got, hub.SearchRetentionUnlimited)
	}
	if got := a.hub.SearchRetentionDays(); got != hub.SearchRetentionUnlimited {
		t.Fatalf("hub after clicking 长期保存: %d, want %d", got, hub.SearchRetentionUnlimited)
	}

	// Persist and reload settings.
	a.saveSettings()
	a.flushSettings()
	reloaded := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	reloaded.loadSettings(file)
	reloaded.openHubLog()
	if got := reloaded.effectiveSearchRetentionDays(); got != hub.SearchRetentionUnlimited {
		t.Fatalf("reloaded retention = %d, want %d", got, hub.SearchRetentionUnlimited)
	}
	if got := reloaded.hub.SearchRetentionDays(); got != hub.SearchRetentionUnlimited {
		t.Fatalf("reloaded hub retention = %d, want %d", got, hub.SearchRetentionUnlimited)
	}

	// Clicking a prune button removes old records and emits feedback toast.
	reloaded.hub.RecordSearch("fresh", hub.Douyin)
	removed := reloaded.pruneSearchesBeforeDays(7, "7 天前")
	if removed != 0 || !strings.Contains(reloaded.toast, "没有") {
		t.Fatalf("prune with only fresh entry: removed=%d toast=%q", removed, reloaded.toast)
	}

	// Verify ForgetSearchesOlderThan removes older records when cutoff is in the future.
	if n := reloaded.hub.ForgetSearchesOlderThan(time.Now().Add(time.Minute)); n != 1 {
		t.Fatalf("ForgetSearchesOlderThan(future) = %d, want 1", n)
	}
	if got := reloaded.hub.SearchCount(); got != 0 {
		t.Fatalf("SearchCount after prune = %d, want 0", got)
	}
}
