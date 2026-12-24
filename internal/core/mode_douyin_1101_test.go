package core

import (
	"encoding/json"
	"testing"

	"douyin/internal/dy"
)

// A Douyin card says its video's own size, so a phone's 推荐画幅 filter can
// tell a landscape video from a portrait one and leave a video of no known
// size alone (#1101).
func TestDouyinCardCarriesVideoSize(t *testing.T) {
	t.Parallel()
	e := &env{}
	wide := shortCard(e, ModeDouyin, dy.Video{ID: "w", W: 1920, H: 1080})
	tall := shortCard(e, ModeDouyin, dy.Video{ID: "t", W: 1080, H: 1920})
	unknown := shortCard(e, ModeDouyin, dy.Video{ID: "u"})

	raw, err := json.Marshal([]MediaCard{wide, tall, unknown})
	if err != nil {
		t.Fatal(err)
	}
	var wire []struct {
		IsVertical bool           `json:"isVertical"`
		Extra      map[string]any `json:"extra"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	size := func(i int) (any, any) { return wire[i].Extra["videoWidth"], wire[i].Extra["videoHeight"] }
	if w, h := size(0); w != float64(1920) || h != float64(1080) || wire[0].IsVertical {
		t.Fatalf("landscape card = %+v", wire[0])
	}
	if w, h := size(1); w != float64(1080) || h != float64(1920) || !wire[1].IsVertical {
		t.Fatalf("portrait card = %+v", wire[1])
	}
	if w, h := size(2); w != nil || h != nil {
		t.Fatalf("a video of no known size carries %v×%v", w, h)
	}
}
