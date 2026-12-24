package app

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
)

func TestFeedLiveCandidateTimeoutRecovery(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		v := dy.Video{Live: &dy.Live{Streams: []dy.LiveStream{{FLV: "slow", URL: "backup", H264: true}}}}
		a := &app{openLive: func(ctx context.Context, url string, native bool) (players, error) {
			if url == "slow" {
				<-ctx.Done()
				return players{}, ctx.Err()
			}
			return players{}, ctx.Err()
		}}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		pl, err := a.build(ctx, v, nil, "", 0, 0, nil)
		if err != nil || pl.stream != 1 {
			t.Fatalf("backup did not open within five seconds: stream=%d err=%v", pl.stream, err)
		}
	})
}

// TestFeedLiveRoomOpensWithoutBlockingOnLiveRoomFetch verifies that a live room
// arriving in the 推荐 feed with fresh stream URLs opens immediately instead of
// blocking up to 6 s on a synchronous LiveRoom fetch (#419).
func TestFeedLiveRoomOpensWithoutBlockingOnLiveRoomFetch(t *testing.T) {
	t.Parallel()
	liveVideo := dy.Video{
		ID:     "live:1001",
		Author: "主播甲",
		Live: &dy.Live{
			RoomID:         "1001",
			WebRID:         "88001",
			DefaultQuality: "原画",
			HLS:            "https://feed.test/origin.m3u8",
			H264HLS:        "https://feed.test/origin.m3u8",
			Streams: []dy.LiveStream{{
				Name:      "原画",
				URL:       "https://feed.test/origin.m3u8",
				FLV:       "https://feed.test/origin.flv",
				BackupURL: "https://feed-bak.test/origin.m3u8",
				BackupFLV: "https://feed-bak.test/origin.flv",
				H264:      true,
				Level:     5,
			}},
		},
	}
	var fetchCalls atomic.Int32
	var opened []string
	var sent atomic.Bool
	feed := &page{
		title: "推荐",
		next: func() ([]dy.Video, error) {
			if sent.Swap(true) {
				return nil, nil
			}
			return []dy.Video{liveVideo}, nil
		},
	}
	a := withRoots(&app{
		pages:  []*page{feed},
		posted: make(chan func(), 16),
		fetchLiveRoom: func(ctx context.Context, webRID string) (dy.Video, error) {
			fetchCalls.Add(1)
			select {
			case <-time.After(5 * time.Second):
			case <-ctx.Done():
			}
			return dy.Video{}, ctx.Err()
		},
		openLive: func(ctx context.Context, url string, native bool) (players, error) {
			opened = append(opened, url)
			vp, err := ui.NewVideoPlayer(still{})
			return players{vp: vp}, err
		},
	})
	start := time.Now()
	a.more(feed)
	deadline := time.After(time.Second)
	for len(feed.list) == 0 || feed.list[0].loading {
		select {
		case fn := <-a.posted:
			fn()
		case <-deadline:
			t.Fatal("prepare timed out")
		}
	}
	elapsed := time.Since(start)

	if len(feed.list) != 1 {
		t.Fatalf("feed slots = %d, want 1", len(feed.list))
	}
	s := feed.list[0]
	defer a.release(s)
	if s.err != nil || s.vp == nil {
		t.Fatalf("prepare failed: err=%v vp=%v", s.err, s.vp)
	}
	if fetchCalls.Load() != 0 {
		t.Fatalf("fetchLiveRoom called %d times for fresh feed live room, want 0", fetchCalls.Load())
	}
	if !slices.Equal(opened, []string{"https://feed.test/origin.flv"}) {
		t.Fatalf("opened = %v, want [https://feed.test/origin.flv]", opened)
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("prepare took %v, expected immediate open without blocking on fetchLiveRoom", elapsed)
	}
}

// TestFeedLiveRoomFallsBackToLiveRoomOnFailure verifies that if a fresh feed
// live room's stream URLs fail to open, prepare falls back to fetchLiveRoom to
// either play refreshed URLs or report ErrLiveEnded (#419).
func TestFeedLiveRoomFallsBackToLiveRoomOnFailure(t *testing.T) {
	t.Parallel()
	makeLive := func() dy.Video {
		return dy.Video{
			ID:     "live:2002",
			Author: "主播乙",
			Live: &dy.Live{
				RoomID:         "2002",
				WebRID:         "88002",
				DefaultQuality: "原画",
				HLS:            "https://expired.test/live.m3u8",
				H264HLS:        "https://expired.test/live.m3u8",
				Streams: []dy.LiveStream{{
					Name: "原画",
					URL:  "https://expired.test/live.m3u8",
					FLV:  "https://expired.test/live.flv",
					H264: true,
				}},
			},
		}
	}

	// 1. Expired feed URLs fall back to fetchLiveRoom and open the refreshed URL.
	t.Run("refresh_on_open_error", func(t *testing.T) {
		t.Parallel()
		var fetchCalls atomic.Int32
		var opened []string
		var sent atomic.Bool
		feed := &page{title: "推荐", next: func() ([]dy.Video, error) {
			if sent.Swap(true) {
				return nil, nil
			}
			return []dy.Video{makeLive()}, nil
		}}
		a := withRoots(&app{
			pages:  []*page{feed},
			posted: make(chan func(), 16),
			fetchLiveRoom: func(ctx context.Context, webRID string) (dy.Video, error) {
				fetchCalls.Add(1)
				return dy.Video{
					Live: &dy.Live{
						RoomID:         "2002",
						WebRID:         webRID,
						DefaultQuality: "原画",
						HLS:            "https://fresh.test/live.m3u8",
						H264HLS:        "https://fresh.test/live.m3u8",
						Streams:        []dy.LiveStream{{Name: "原画", URL: "https://fresh.test/live.m3u8", FLV: "https://fresh.test/live.flv", H264: true}},
					},
				}, nil
			},
			openLive: func(ctx context.Context, url string, native bool) (players, error) {
				opened = append(opened, url)
				if url == "https://expired.test/live.flv" || url == "https://expired.test/live.m3u8" {
					return players{}, errors.New("404 not found")
				}
				vp, err := ui.NewVideoPlayer(still{})
				return players{vp: vp}, err
			},
		})
		a.more(feed)
		for len(feed.list) == 0 || feed.list[0].loading {
			(<-a.posted)()
		}
		s := feed.list[0]
		defer a.release(s)
		if s.err != nil || s.vp == nil || fetchCalls.Load() != 1 {
			t.Fatalf("fallback refresh: err=%v vp=%v fetchCalls=%d", s.err, s.vp, fetchCalls.Load())
		}
		want := []string{"https://expired.test/live.flv", "https://expired.test/live.m3u8", "https://fresh.test/live.flv"}
		if !slices.Equal(opened, want) {
			t.Fatalf("opened = %v, want %v", opened, want)
		}
	})

	// 2. Room that ended after feed fetch reports dy.ErrLiveEnded on fallback.
	t.Run("ended_on_open_error", func(t *testing.T) {
		t.Parallel()
		var sent atomic.Bool
		feed := &page{title: "推荐", next: func() ([]dy.Video, error) {
			if sent.Swap(true) {
				return nil, nil
			}
			return []dy.Video{makeLive()}, nil
		}}
		a := withRoots(&app{
			pages:  []*page{feed},
			posted: make(chan func(), 16),
			fetchLiveRoom: func(ctx context.Context, webRID string) (dy.Video, error) {
				return dy.Video{}, dy.ErrLiveEnded
			},
			openLive: func(ctx context.Context, url string, native bool) (players, error) {
				return players{}, errors.New("404 not found")
			},
		})
		a.more(feed)
		for len(feed.list) == 0 || feed.list[0].loading {
			(<-a.posted)()
		}
		s := feed.list[0]
		if !errors.Is(s.err, dy.ErrLiveEnded) || !s.v.Live.Ended {
			t.Fatalf("ended fallback: err=%v ended=%v", s.err, s.v.Live.Ended)
		}
	})
}
