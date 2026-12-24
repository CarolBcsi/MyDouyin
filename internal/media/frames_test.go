package media

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// big_thumbs as read on 2026-12-07: 119 frames of 136×240, 5×5 a sheet, 5 sheets.
func TestBigThumbFramesAt(t *testing.T) {
	t.Parallel()
	var bt []BigThumb
	raw := `[{"duration":356.6,"fext":"jpg","img_num":119,"img_url":"s0",
		"img_urls":["s0","s1","s2","s3","s4"],"img_x_len":5,"img_x_size":136,"img_y_len":5,"img_y_size":240,"interval":3.003}]`
	if err := json.Unmarshal([]byte(raw), &bt); err != nil {
		t.Fatal(err)
	}
	f := BigThumbFrames(bt)
	if f == nil {
		t.Fatal("no frames")
	}
	for _, c := range []struct {
		at   time.Duration
		url  string
		x, y int
	}{
		{0, "s0", 0, 0},
		{4 * time.Second, "s0", 136, 0},     // frame 1
		{16 * time.Second, "s0", 0, 240},    // frame 5: second row
		{76 * time.Second, "s1", 0, 0},      // frame 25: next sheet
		{time.Hour, "s4", 3 * 136, 3 * 240}, // past the end: the last, 118 = 4·25+18
		{-time.Second, "s0", 0, 0},
	} {
		url, x, y, w, h, ok := f.At(c.at)
		if !ok || url != c.url || x != c.x || y != c.y || w != 136 || h != 240 {
			t.Errorf("At(%v) = %s %d,%d %dx%d %v, want %s %d,%d", c.at, url, x, y, w, h, ok, c.url, c.x, c.y)
		}
	}
	if BigThumbFrames(nil) != nil {
		t.Error("null big_thumbs gives none")
	}
	for _, bad := range []string{
		`"img_num":9,"img_urls":["s0"],"img_x_len":3,"img_y_len":3,"img_x_size":136,"img_y_size":240,"interval":0`,
		`"img_num":9,"img_urls":["s0"],"img_x_len":0,"img_y_len":3,"img_x_size":136,"img_y_size":240,"interval":3`,
		`"img_num":9,"img_urls":["s0"],"img_x_len":3,"img_y_len":3,"img_x_size":-1,"img_y_size":240,"interval":3`,
		`"img_num":9,"img_urls":["s0"],"img_x_len":100,"img_y_len":3,"img_x_size":136,"img_y_size":240,"interval":3`,
		`"img_num":9,"img_urls":[],"img_x_len":3,"img_y_len":3,"img_x_size":136,"img_y_size":240,"interval":3`,
	} {
		var b []BigThumb
		if err := json.Unmarshal([]byte(`[{`+bad+`}]`), &b); err != nil {
			t.Fatal(err)
		}
		if BigThumbFrames(b) != nil {
			t.Errorf("big_thumbs {%s} gives frames", bad)
		}
	}
	if _, _, _, _, _, ok := (*Frames)(nil).At(time.Second); ok {
		t.Error("nil Frames has no frame")
	}
}

// videoshot of BV1GJ411x7h7 as read on 2026-12-11: one 10×10 sheet of 160×90,
// index [0,0,5,11,17,…] for its 32 frames.
func TestVideoshotFramesAt(t *testing.T) {
	t.Parallel()
	index := []int64{0, 0, 5, 11, 17, 23}
	f := VideoshotFrames([]string{"v0"}, 10, 10, 160, 90, index)
	if f == nil || f.N != 5 {
		t.Fatalf("frames = %+v", f)
	}
	for _, c := range []struct {
		at time.Duration
		x  int
	}{
		{0, 0},
		{4 * time.Second, 0},
		{5 * time.Second, 160},
		{12 * time.Second, 320},
		{time.Hour, 4 * 160},
	} {
		if url, x, y, _, _, ok := f.At(c.at); !ok || url != "v0" || x != c.x || y != 0 {
			t.Errorf("At(%v) = %s %d,%d %v, want x %d", c.at, url, x, y, ok, c.x)
		}
	}
	if VideoshotFrames([]string{"v0"}, 10, 10, 160, 90, []int64{0}) != nil {
		t.Error("an index without frames gives none")
	}
}

// The spec of dQw4w9WgXcQ as read on 2026-12-11.
func TestStoryboardFramesPicksLevel(t *testing.T) {
	t.Parallel()
	spec := "https://i.ytimg.com/sb/ID/storyboard3_L$L/$N.jpg?sqp=Q" +
		"|48#27#100#10#10#0#default#rs$A" +
		"|80#45#108#10#10#2000#M$M#rs$B" +
		"|160#90#108#5#5#2000#M$M#rs$C" +
		"|320#180#108#3#3#2000#M$M#rs$D"
	f := StoryboardFrames(spec, 213*time.Second, 160)
	if f == nil || f.W != 160 || f.Cols != 5 || len(f.URLs) != 5 {
		t.Fatalf("frames = %+v", f)
	}
	url, x, y, _, _, ok := f.At(52 * time.Second) // frame 26: second sheet, second
	if !ok || url != "https://i.ytimg.com/sb/ID/storyboard3_L2/M1.jpg?sqp=Q&sigh=rs$C" || x != 160 || y != 0 {
		t.Errorf("At(52s) = %s %d,%d %v", url, x, y, ok)
	}
	small := StoryboardFrames(spec, 213*time.Second, 48)
	if small == nil || small.Interval != 213*time.Second/100 || !strings.HasSuffix(small.URLs[0], "L0/default.jpg?sqp=Q&sigh=rs$A") {
		t.Errorf("level 0 = %+v", small)
	}
	if StoryboardFrames("", time.Minute, 160) != nil {
		t.Error("no spec gives none")
	}
}
