package core

import (
	"testing"
	"time"

	"douyin/internal/dy"
)

// #1467: Go dates everything in UTC on Android and iOS. With the offset their
// apps send, a video posted at 01:30 in China is dated that day, not the one
// before, and a comment shows the hour the reader's clock had.
func TestStartUsesTheDevicesTimeZone(t *testing.T) {
	old := time.Local
	t.Cleanup(func() { time.Local = old })
	time.Local = time.UTC

	at := time.Date(2026, 12, 12, 17, 30, 0, 0, time.UTC).Unix()
	video := func() string { return pubDay(dy.Video{Created: time.Unix(at, 0)}) }
	if video() != "2026-12-12" {
		t.Fatalf("in UTC the video is dated %s", video())
	}
	c, err := Start(t.TempDir(), t.TempDir(), Config{UTCOffsetSec: 8 * 60 * 60})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	if video() != "2026-12-13" {
		t.Errorf("in China the video is dated %s", video())
	}
	if got := adaptTimeText(time.Unix(at, 0)); got != "2026-12-13 01:30" {
		t.Errorf("a comment reads %s", got)
	}
}
