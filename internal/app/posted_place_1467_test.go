package app

import (
	"slices"
	"testing"
	"time"
)

// #1467: after a video's author come its day and the region Douyin names,
// and no dot stands for one that is missing.
func TestCaptionNamesDayAndPlace(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		created time.Time
		place   string
		want    []string
	}{
		{"both", time.Date(2024, 5, 3, 12, 0, 0, 0, time.Local), "广东", []string{"· 2024年5月3日", "· 广东"}},
		{"day only", time.Date(2024, 5, 3, 12, 0, 0, 0, time.Local), "", []string{"· 2024年5月3日"}},
		{"neither", time.Time{}, "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := stub("推荐", 1)
			p.list[0].v.Created, p.list[0].v.Place = tc.created, tc.place
			tt := newTester(withRoots(&app{pages: []*page{p}}))
			tt.Frame()
			var got []string
			for _, s := range tt.Texts() {
				if []rune(s)[0] == '·' {
					got = append(got, s)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("after the author: %q, want %q", got, tc.want)
			}
		})
	}
}
