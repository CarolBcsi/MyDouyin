package core

import (
	"context"
	"net/http"
	"testing"
	"time"

	"douyin/internal/companion"
	"douyin/internal/hg"
	"douyin/internal/hub"
)

// #1156 on the phone: the desktop played a drama further than the phone
// did. A companion sync moves the phone's 红果 record on to there, whether
// 红果 was open when it came or opens after.
func TestHongguoTakesTheDesktopsSyncedProgress1156(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cdn := fakeCDN(t)
	swap(t, &newHGService, func(hg.Config) (hg.Service, error) { return &fakeHG{cdn: cdn.URL}, nil })

	desk, _ := hub.OpenLog("")
	srv := companion.NewServer(companion.ServerConfig{Port: companionPort(t), StateDir: t.TempDir(), Name: "书房电脑"}, companion.Handlers{
		Export:  func(context.Context, []string) (companion.Export, error) { return companion.Export{}, nil },
		History: desk,
	})
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	c := startCore(t, Config{DeviceID: "phone-1156", DeviceName: "手机"})
	adapter, err := c.mode(ModeHongguo)
	if err != nil {
		t.Fatal(err)
	}
	h := adapter.(*hongguoMode)
	call(t, c, "POST", "/api/v1/play/progress", ProgressReport{Source: ModeHongguo, ID: "s1", EpisodeIndex: 0, PositionSec: 30, DurationSec: 90}, nil)
	if e, _ := h.hist.Get("s1"); e.EpisodeIndex != 1 {
		t.Fatalf("phone's own record = ep %d, want 1", e.EpisodeIndex)
	}

	later := time.Now().Add(time.Minute)
	desk.Record(hub.Item{Source: hub.Hongguo, ID: "s1", Episode: 2, TotalEpisodes: 2, Progress: 40 * time.Second, Duration: 95 * time.Second, WatchedAt: later})
	desk.Record(hub.Item{Source: hub.Hongguo, ID: "s2", Episode: 2, TotalEpisodes: 2, Progress: 20 * time.Second, Duration: 95 * time.Second, WatchedAt: later})
	code, _ := srv.NewCode()
	if st := call(t, c, "POST", "/api/v1/companion/pair", map[string]any{"host": "127.0.0.1", "port": srv.Port(), "code": code}, nil); st != http.StatusOK {
		t.Fatalf("pair: %d", st)
	}
	if _, err := c.syncCompanion(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"s1", "s2"} {
		if e, _ := h.hist.Get(id); e.EpisodeIndex != 2 || e.Position != 40*time.Second && id == "s1" {
			t.Fatalf("%s after sync = ep %d at %v, want the desktop's ep 2", id, e.EpisodeIndex, e.Position)
		}
	}

	// 红果 opened after the sync came in: it starts from the synced record.
	fresh, err := newHongguoMode(c.env)
	if err != nil {
		t.Fatal(err)
	}
	if e, _ := fresh.(*hongguoMode).hist.Get("s2"); e.EpisodeIndex != 2 {
		t.Fatalf("红果 opened after the sync: s2 = ep %d, want 2", e.EpisodeIndex)
	}
}
