package app

import (
	"testing"

	"douyin/internal/hub"
)

// 无痕模式 on the desktop (#1151): saved on, the timeline neither records a
// play nor lists the old one; switched off in 设置, both come back.
func TestIncognitoPausesTheDesktopTimeline(t *testing.T) {
	t.Parallel()
	a := settingsApp(t, `{"incognito":true}`)
	a.openHubLog()
	old := hub.Item{Source: hub.Bili, ID: "BV1old", Title: "旧记录"}
	a.hub.SetPaused(false)
	a.hub.Record(old)
	a.hub.SetPaused(a.incognito)

	a.recordItem(hub.Item{Source: hub.Bili, ID: "BV1new", Title: "无痕时看的"})
	if got := a.hub.Recent(0); len(got) != 0 {
		t.Fatalf("timeline while incognito = %+v", got)
	}
	if !a.current().Incognito {
		t.Fatal("incognito is not saved")
	}

	a.incognito = false
	a.applyIncognito()
	if got := a.hub.Recent(0); len(got) != 1 || got[0].ID != old.ID {
		t.Fatalf("timeline after incognito = %+v, want only %s", got, old.ID)
	}
	a.recordItem(hub.Item{Source: hub.Bili, ID: "BV1after", Title: "关掉后看的"})
	if got := a.hub.Recent(0); len(got) != 2 {
		t.Fatalf("timeline records again after incognito: %+v", got)
	}
}
