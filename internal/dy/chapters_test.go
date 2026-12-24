package dy

import (
	"encoding/json"
	"testing"
	"time"
)

// A video's chapter_list (aweme 7660823718877317466, read 2026-12-07) becomes
// Video.Chapters in order, the untitled left out; null gives none.
func TestChaptersFromChapterList(t *testing.T) {
	t.Parallel()
	var a aweme
	raw := `{"aweme_id":"1","chapter_list":[{"desc":"去家里","detail":"","timestamp":106153,"url":""},
		{"desc":"骑马","detail":"","timestamp":65448,"url":""},{"desc":" ","timestamp":120000}]}`
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		t.Fatal(err)
	}
	got := a.chapters()
	want := []Chapter{{65448 * time.Millisecond, "骑马"}, {106153 * time.Millisecond, "去家里"}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("chapters = %v, want %v", got, want)
	}
	var none aweme
	if err := json.Unmarshal([]byte(`{"aweme_id":"2","chapter_list":null}`), &none); err != nil || none.chapters() != nil {
		t.Fatalf("null chapter_list: %v %v", none.chapters(), err)
	}
}

func TestChapterAt(t *testing.T) {
	t.Parallel()
	v := Video{Chapters: []Chapter{{65 * time.Second, "骑马"}, {106 * time.Second, "去家里"}}}
	for _, c := range []struct {
		at   time.Duration
		want string
		ok   bool
	}{{10 * time.Second, "", false}, {65 * time.Second, "骑马", true}, {107 * time.Second, "去家里", true}, {100 * time.Second, "骑马", true}} {
		ch, ok := v.ChapterAt(c.at)
		if ok != c.ok || ch.Title != c.want {
			t.Errorf("ChapterAt(%v) = %q %v, want %q %v", c.at, ch.Title, ok, c.want, c.ok)
		}
	}
	if _, ok := (Video{}).ChapterAt(time.Minute); ok {
		t.Error("a video without chapters has none")
	}
}
