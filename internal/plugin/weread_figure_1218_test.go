package plugin

import (
	"slices"
	"testing"

	"github.com/MoeForge/moejs"
)

// A figure sharing its block with its caption is a picture of its own, as the
// web reader shows it; a picture inside a sentence stays inline (#1218).
func TestWeReadFigureBesideCaption1218(t *testing.T) {
	t.Parallel()
	inst := openWeRead(t)
	const pic = `https://res.weread.qq.com/wrepub/epub_26542703_`
	html := `<html><body>` +
		`<div class="bodyPic"><div><img src="` + pic + `1" data-w="800px" data-ratio="0.6"/></div><p class="imgtitle">图1-1</p></div>` +
		`<p class="bodyPic"><img src="` + pic + `2" data-w="800px" data-ratio="0.75"/><br/>图1-2</p>` +
		`<p>来自山乡圪<img class="s-pic" src="` + pic + `3" data-w="175px" data-ratio="1.143"/>，第二段。</p>` +
		`</body></html>`
	var got struct {
		Paragraphs []string `json:"paragraphs"`
		Images     []struct {
			Index  int     `json:"index"`
			URL    string  `json:"url"`
			Ratio  float64 `json:"ratio"`
			Inline bool    `json:"inline"`
		} `json:"images"`
	}
	callWXR(t, inst, "xhtmlContent", &got, moejs.String(html))
	if want := []string{"", "图1-1", "", "图1-2", "来自山乡圪￼，第二段。"}; !slices.Equal(got.Paragraphs, want) {
		t.Fatalf("paragraphs %q, want %q", got.Paragraphs, want)
	}
	if len(got.Images) != 3 ||
		got.Images[0].Index != 0 || got.Images[0].URL != pic+"1" || got.Images[0].Inline ||
		got.Images[1].Index != 2 || got.Images[1].URL != pic+"2" || got.Images[1].Ratio != 0.75 || got.Images[1].Inline ||
		got.Images[2].Index != 4 || !got.Images[2].Inline {
		t.Fatalf("images %+v", got.Images)
	}
}
