package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/bili"
)

// pictureBiliService records what a comment's pictures are sent as, and
// fails the upload numbered failAt, counting from 1.
type pictureBiliService struct {
	*stubBiliService
	uploads [][]byte
	failAt  int
	posted  []string
	pics    []bili.CommentPicture
}

func (s *pictureBiliService) UploadCommentPicture(_ context.Context, data []byte, format string) (bili.CommentPicture, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.uploads = append(s.uploads, data)
	if len(s.uploads) == s.failAt {
		return bili.CommentPicture{}, errors.New("网络断开")
	}
	return bili.CommentPicture{URL: "https://i0.hdslb.com/bfs/new_dyn/up." + format, Width: 160, Height: 120}, nil
}

func (s *pictureBiliService) PostCommentWithPictures(_ context.Context, kind int, oid int64, message string, pics []bili.CommentPicture) (bili.Comment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if kind != 1 || oid != 300 {
		return bili.Comment{}, errors.New("wrong thread")
	}
	s.posted, s.pics = append(s.posted, message), pics
	return bili.Comment{RPID: 900, Author: "我", Content: message, Pictures: pics, Created: time.Now()}, nil
}

func movingGIF1395(t *testing.T) []byte {
	t.Helper()
	g := &gif.GIF{}
	for i := range 4 {
		m := image.NewPaletted(image.Rect(0, 0, 160, 120), color.Palette{color.RGBA{0x3d, 0x5a, 0x80, 255}, color.RGBA{0xf4, 0xa2, 0x61, 255}})
		for y := 30; y < 90; y++ {
			for x := 10 + 25*i; x < 60+25*i; x++ {
				m.SetColorIndex(x, y, 1)
			}
		}
		g.Image, g.Delay = append(g.Image, m), append(g.Delay, 10)
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, g); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestBiliCommentPictures1395(t *testing.T) {
	moving := movingGIF1395(t)
	stub := &stubBiliService{loggedIn: true, account: bili.Account{MID: 42, Name: "我"}, fetchImageFn: func(string) ([]byte, error) { return moving, nil }}
	stub.commentsFn = func(context.Context, int64, string, int) (bili.CommentPage, error) {
		return bili.CommentPage{Items: []bili.Comment{
			{RPID: 555, MID: 7, Author: "观众", Content: "列表里的 GIF 会动", Pictures: []bili.CommentPicture{{URL: "https://i0.hdslb.com/bfs/new_dyn/x.gif", Width: 160, Height: 120}}},
		}}, nil
	}
	a, tt := newBiliPlayingApp(t, stub)
	svc := &pictureBiliService{stubBiliService: stub, failAt: 2}
	a.bili.svc = svc
	bp := a.bili.player
	bp.drawerTab = biliDrawerTabComments
	bp.paused = true
	tt.SetSize(1280, 800)
	tt.Frame()
	shot := func(name string) {
		if dir := os.Getenv("DY_HUB_SHOT"); dir != "" {
			for _, theme := range []string{"dark", "light"} {
				a.orbit.theme = theme
				for _, w := range []int{1440, 1060} {
					tt.SetSize(w, 800)
					tt.Frame()
					shoot(t, tt, filepath.Join(dir, "1395-"+name+onOff(w == 1440, "-wide-", "-narrow-")+theme+".png"))
				}
			}
			tt.SetSize(1280, 800)
			tt.Frame()
		}
	}

	// The list plays a GIF from the CDN's animated thumbnail.
	thumb := "@motion:https://i0.hdslb.com/bfs/new_dyn/x.gif@300w_300h_1c.webp"
	waitUntil(t, a, tt, "the list's GIF plays", func() bool {
		p := a.bili.img.m[thumb]
		return p != nil && p.player != nil
	})

	dir := t.TempDir()
	gifPath, pngPath := filepath.Join(dir, "cat.gif"), filepath.Join(dir, "still.png")
	still, err := solidPNG(color.RGBA{0x2a, 0x9d, 0x8f, 255})
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(gifPath, moving, 0o600)
	os.WriteFile(pngPath, still, 0o600)
	files := readClipboardFiles
	t.Cleanup(func() { readClipboardFiles = files })
	paste := func(paths ...string) {
		t.Helper()
		readClipboardFiles = func() ([]string, error) { return paths, nil }
		if err := tt.Click("评论输入框"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Key(ui.Cmd, ui.KeyV)
		waitUntil(t, a, tt, "pictures read", func() bool { return !bp.cmPicking })
	}

	cfg, _, _ := image.DecodeConfig(bytes.NewReader(still))
	if min(cfg.Width, cfg.Height) < bili.MinCommentPictureEdge {
		still = pngBytes(64, 64)
		os.WriteFile(pngPath, still, 0o600)
	}
	paste(gifPath, pngPath)
	if len(bp.cmPics) != 2 || bp.cmPics[0].motion == nil || bp.cmPics[1].motion != nil || !tt.HasText("GIF 1K") && !tt.HasText(biliPictureCaption(bp.cmPics[0])) {
		t.Fatalf("pasted %d pictures, note %q; %q", len(bp.cmPics), bp.cmPicNote, tt.Texts())
	}
	bp.cmDraft = "看这个"
	tt.Frame()
	shot("draft")

	// The second upload fails: words and pictures stay, nothing is posted.
	clickAll(t, tt, "发布")
	waitUntil(t, a, tt, "failed", func() bool { return !bp.comments.sending })
	if len(svc.posted) != 0 || bp.cmDraft != "看这个" || len(bp.cmPics) != 2 || !tt.HasText("第 2 张图片没有传上去：网络断开") {
		t.Fatalf("after a failed upload: posted=%q draft=%q pics=%d note=%q", svc.posted, bp.cmDraft, len(bp.cmPics), bp.cmPicNote)
	}
	shot("failed")

	// A reply takes no pictures, and says so rather than dropping them.
	bp.cmReplyRoot = 555
	tt.Frame()
	if !tt.HasText(biliReplyNoPictures) || bp.commentPanel().canPost() {
		t.Fatal("a reply would send pictures")
	}
	shot("reply")
	bp.cmReplyRoot = 0
	tt.Frame()

	// Sent again, only the picture that failed goes up again; the GIF went
	// as it was.
	clickAll(t, tt, "发布")
	waitUntil(t, a, tt, "posted", func() bool { return !bp.comments.sending })
	if len(svc.uploads) != 3 || !bytes.Equal(svc.uploads[0], moving) || !bytes.Equal(svc.uploads[2], still) {
		t.Fatalf("%d uploads", len(svc.uploads))
	}
	if len(svc.posted) != 1 || svc.posted[0] != "看这个" || len(svc.pics) != 2 || !strings.HasSuffix(svc.pics[0].URL, ".gif") ||
		bp.cmDraft != "" || len(bp.cmPics) != 0 || bp.comments.items[0].RPID != 900 {
		t.Fatalf("posted=%q pics=%+v draft=%q left=%d", svc.posted, svc.pics, bp.cmDraft, len(bp.cmPics))
	}
	shot("posted")

	paste(gifPath)
	clickAll(t, tt, "移除第 1 张图片")
	if len(bp.cmPics) != 0 {
		t.Fatal("picture not removed")
	}
	big := filepath.Join(dir, "big.gif")
	os.WriteFile(big, append(bytes.Clone(moving), make([]byte, bili.MaxCommentGIFBytes)...), 0o600)
	paste(big)
	if len(bp.cmPics) != 0 || !tt.HasText("GIF 要小于 8 MB，这张有 8.0 MB") {
		t.Fatalf("a GIF over the limit: %q", bp.cmPicNote)
	}
	bp.comments.noPictures = true
	clickAll(t, tt, "添加图片或 GIF")
	if !tt.HasText(biliPicturesNotGiven) {
		t.Fatalf("no word of the account's limit: %q", bp.cmPicNote)
	}
}
