package app

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"douyin/internal/companion"
	"douyin/internal/hg"
	"douyin/internal/hub"
)

// #1156: this desktop stopped a drama at season 1 episode 20; a phone paired
// with it went on to episode 40, of season 1 (A) or of season 2 (B), and
// synced. The 历史 card says where the phone got to, and opening it plays
// from there, not from this desktop's episode 20 or season 2's first.
func TestHGCompanionSyncedProgressPlaysFromThere1156(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		series string
	}{
		{"A same season", "fr1"},
		{"B next season", "fr2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &playerStubHGService{}
			svc.episodesFn = func(_ context.Context, id string) ([]hg.Episode, error) {
				eps := make([]hg.Episode, 60)
				for i := range eps {
					eps[i] = hg.Episode{ID: fmt.Sprintf("%s-e%d", id, i+1), Index: i + 1, Duration: time.Minute}
				}
				return eps, nil
			}
			a, tt, _, _ := newHGPlayerTestEnv(t, svc, time.Minute)
			a.hub, _ = hub.OpenLog("")
			a.switchMode(modeHongguo)
			h := a.hg
			s1 := hg.Series{ID: "fr1", Title: "凡人百世书", AlbumID: "fanren", EpisodeCount: 60}
			if err := h.hist.RecordProgress(s1, hg.Episode{ID: "fr1-e20", Index: 20, Duration: time.Minute}, 10*time.Second); err != nil {
				t.Fatal(err)
			}
			a.hgRecordWatch(s1, hg.Episode{ID: "fr1-e20", Index: 20}, 10*time.Second, time.Minute)

			srv := companion.NewServer(companion.ServerConfig{Port: companionPort(t), StateDir: t.TempDir(), Name: "电脑"}, a.companionHandlers())
			if err := srv.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(srv.Close)
			phone := companion.NewClient(filepath.Join(t.TempDir(), "pair.json"), "phone-1", "手机")
			code, _ := srv.NewCode()
			ctx := context.Background()
			if _, err := phone.Pair(ctx, "127.0.0.1", srv.Port(), code); err != nil {
				t.Fatal(err)
			}
			played := hub.Item{Source: hub.Hongguo, ID: tc.series, Episode: 40, TotalEpisodes: 60,
				Title: "凡人百世书", Duration: time.Minute, Progress: 25 * time.Second, WatchedAt: time.Now().Add(time.Minute)}
			if _, err := phone.SyncHistory(ctx, []hub.Item{played}); err != nil {
				t.Fatal(err)
			}
			card, ok := a.hub.Get(hub.Hongguo, tc.series)
			if !ok || card.Episode != 40 {
				t.Fatalf("历史 card = %+v, want episode 40", card)
			}

			a.hubOpenItem(card)
			waitUntil(t, a, tt, "the synced episode playing", func() bool {
				hp := h.player
				return hp != nil && hp.series.ID == tc.series && len(hp.episodes) == 60
			})
			if hp := h.player; hp.series.ID != tc.series || hp.epIdx != 39 || hp.resume != 25*time.Second {
				t.Fatalf("opened %s episode %d at %v, want %s episode 40 at 25s", hp.series.ID, hp.epIdx+1, hp.resume, tc.series)
			}
		})
	}
}
