package plugin

import (
	"context"
	"math"
	"slices"
	"testing"

	"github.com/MoeForge/moejs"
)

// #1104 follow-up: illustrated technical books (e.g. Photoshop CC 2019) mix
// tutorial screenshots directly inside <p> steps or <div><img><span> captions,
// use lazy attributes (data-src / data-original / protocol-relative URLs), or
// wrap pages in <svg><image xlink:href="..."/></svg>. None of these may be
// misclassified as inline:true glyphs and dropped on mobile.
func TestWereadTutorialMixedBlockLazyAndSVGImages1104(t *testing.T) {
	t.Parallel()
	inst := openWeRead(t)
	html := `<html><body>` +
		// Step-by-step <p> with text before & after a 580px screenshot
		`<p>（1）执行【文件】→【新建】命令。<img src="https://res.weread.qq.com/wrepub/ps_step1.jpg" data-w="580px" data-ratio="0.65"/>弹出对话框后单击确定。</p>` +
		// <div> with <img> + inline <span> caption (no <br> or inner block tag)
		`<div class="pic"><img data-w="640" data-h="480" src="../Images/placeholder.gif" data-src="//res.weread.qq.com/wrepub/ps_layer.jpg?a=1&amp;b=2"/><span>图3-5 图层面板</span></div>` +
		// <figure> with data-original and <figcaption>
		`<figure><img data-original="https://res.weread.qq.com/wrepub/ps_brush.jpg" width="100%"/><figcaption>图3-6 画笔设置</figcaption></figure>` +
		// SVG <image> with xlink:href and viewBox ratio
		`<div class="svg-page"><svg viewBox="0 0 800 600"><image width="100%" height="100%" xlink:href="https://res.weread.qq.com/wrepub/ps_svg.jpg"/></svg></div>` +
		// True inline rare-character glyph (class="s-pic") AND small 24px tool icon stay inline
		`<p>来自山乡圪<img class="s-pic" src="https://res.weread.qq.com/wrepub/leng.png" data-w="175px" data-ratio="1.143"/>点击<img src="https://res.weread.qq.com/wrepub/btn.png" data-w="24px" data-h="24px"/>按钮。<img class="qqreader-footnote" src="https://res.weread.qq.com/wrepub/note.png"/></p>` +
		`</body></html>`

	var got struct {
		Paragraphs []string       `json:"paragraphs"`
		Images     []ChapterImage `json:"images"`
	}
	callWXR(t, inst, "xhtmlContent", &got, moejs.String(html))

	wantParas := []string{
		"（1）执行【文件】→【新建】命令。",
		"",
		"弹出对话框后单击确定。",
		"",
		"图3-5 图层面板",
		"",
		"图3-6 画笔设置",
		"",
		"来自山乡圪\uFFFC点击\uFFFC按钮。",
	}
	if !slices.Equal(got.Paragraphs, wantParas) {
		t.Fatalf("paragraphs =\n  %q\nwant:\n  %q", got.Paragraphs, wantParas)
	}
	if len(got.Images) != 6 {
		t.Fatalf("got %d images, want 6: %+v", len(got.Images), got.Images)
	}
	checks := []struct {
		index  int
		url    string
		ratio  float64
		inline bool
	}{
		{1, "https://res.weread.qq.com/wrepub/ps_step1.jpg", 0.65, false},
		{3, "https://res.weread.qq.com/wrepub/ps_layer.jpg?a=1&b=2", 0.75, false},
		{5, "https://res.weread.qq.com/wrepub/ps_brush.jpg", 0, false},
		{7, "https://res.weread.qq.com/wrepub/ps_svg.jpg", 0.75, false},
		{8, "https://res.weread.qq.com/wrepub/leng.png", 1.143, true},
		{8, "https://res.weread.qq.com/wrepub/btn.png", 1.0, true},
	}
	for i, w := range checks {
		g := got.Images[i]
		if g.Index != w.index || g.URL != w.url || g.Inline != w.inline || math.Abs(g.Ratio-w.ratio) > 0.002 {
			t.Errorf("image[%d] = %+v, want %+v", i, g, w)
		}
	}
}

// End-to-end through readChapter: a chapter whose early figure is a standalone
// <div><img></div> and whose later tutorial figures sit inside <p> and <span>
// blocks must keep every figure as a non-inline block ChapterImage.
func TestWereadReadChapterKeepsLaterTutorialFigures1104(t *testing.T) {
	t.Parallel()
	inst := weReadChapterServer(t, `<html><body>`+
		`<div class="bodyPic"><img src="https://res.weread.qq.com/wrepub/early.jpg" data-w="800px" data-ratio="0.6"/></div>`+
		`<p>开头文字。</p>`+
		`<p>步骤一：选择移动工具。<img data-src="https://res.weread.qq.com/wrepub/mid.jpg" data-w="600px" data-ratio="0.7"/></p>`+
		`<div class="pic"><img src="//res.weread.qq.com/wrepub/late.jpg" data-w="640px" data-ratio="0.5"/><span>图 2-8 后期效果</span></div>`+
		`</body></html>`)

	ch, err := inst.ReadChapter(context.Background(), "b1", "7")
	if err != nil {
		t.Fatalf("readChapter: %v", err)
	}
	var blockURLs []string
	for _, im := range ch.Images {
		if !im.Inline {
			blockURLs = append(blockURLs, im.URL)
			if ch.Paragraphs[im.Index] != "" {
				t.Errorf("block image at index %d has non-empty paragraph %q", im.Index, ch.Paragraphs[im.Index])
			}
		}
	}
	want := []string{
		"https://res.weread.qq.com/wrepub/early.jpg",
		"https://res.weread.qq.com/wrepub/mid.jpg",
		"https://res.weread.qq.com/wrepub/late.jpg",
	}
	if !slices.Equal(blockURLs, want) {
		t.Fatalf("block images = %q, want %q (all images=%+v)", blockURLs, want, ch.Images)
	}
}
