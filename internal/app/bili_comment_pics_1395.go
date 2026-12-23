package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"douyin/internal/bili"
)

const (
	biliPictureTimeout   = 2 * time.Minute // for each picture's upload
	biliReplyNoPictures  = "B 站的回复不能带图片，移除图片或取消回复后再发布"
	biliPicturesNotGiven = "B 站没有给当前账号或这个评论区开放发图片"
)

// biliDraftPicture is a picture waiting in a comment's box, its bytes as the
// user chose them: B站 takes a GIF whole, and encoding it anew would still it.
type biliDraftPicture struct {
	data          []byte
	name, format  string // format is "jpeg", "png" or "gif"
	width, height int
	still         *ui.Bitmap
	motion        *ui.VideoPlayer      // a GIF's preview
	uploaded      *bili.CommentPicture // kept so that sending again does not upload it again
}

func (p *biliDraftPicture) close() {
	if p.motion != nil {
		p.motion.Close()
	}
}

// prepareBiliPicture checks a picture against what B站's comment box takes.
func prepareBiliPicture(f pictureFile) (*biliDraftPicture, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(f.data))
	if err != nil || format != "jpeg" && format != "png" && format != "gif" {
		return nil, errors.New("B 站评论只支持 JPG、PNG 和 GIF 图片")
	}
	mb := float64(len(f.data)) / (1 << 20)
	switch {
	case format == "gif" && len(f.data) >= bili.MaxCommentGIFBytes:
		return nil, fmt.Errorf("GIF 要小于 %d MB，这张有 %.1f MB", bili.MaxCommentGIFBytes>>20, mb)
	case len(f.data) >= bili.MaxCommentPictureBytes:
		return nil, fmt.Errorf("图片要小于 %d MB，这张有 %.1f MB", bili.MaxCommentPictureBytes>>20, mb)
	}
	if min(cfg.Width, cfg.Height) < bili.MinCommentPictureEdge {
		return nil, fmt.Errorf("图片的宽和高不能小于 %d 像素", bili.MinCommentPictureEdge)
	}
	p := &biliDraftPicture{data: f.data, name: f.name, format: format, width: cfg.Width, height: cfg.Height}
	if p.still, err = decodePictureEdge(f.data, commentPreviewEdge); err != nil {
		return nil, errors.New("图片解码失败")
	}
	if d, _ := motionDecoder(f.data); d != nil {
		if p.motion, _ = ui.NewVideoPlayer(d); p.motion != nil {
			p.motion.SetLoop(true)
		}
	}
	return p, nil
}

// canPost reports whether 发布 sends the draft as it stands.
func (bp biliCommentPanel) canPost() bool {
	if bp.comments == nil || bp.comments.sending || bp.cmPicking {
		return false
	}
	if len(bp.cmPics) > 0 {
		return bp.cmReplyRoot == 0
	}
	return strings.TrimSpace(bp.cmDraft) != ""
}

// biliAddPictures puts what read returns in bp's draft, up to the most a
// comment takes.
func (a *app) biliAddPictures(bp biliCommentPanel, read func() []pictureFile) {
	bp.cmPicking, bp.cmPicNote = true, ""
	go func() {
		var pics []*biliDraftPicture
		note := ""
		for _, f := range read() {
			p, err := prepareBiliPicture(f)
			if err != nil {
				note = err.Error()
				continue
			}
			pics = append(pics, p)
		}
		a.post(func() {
			bp.cmPicking = false
			if room := bili.MaxCommentPictures - len(bp.cmPics); len(pics) > room {
				for _, p := range pics[room:] {
					p.close()
				}
				pics, note = pics[:room], fmt.Sprintf("一条评论最多 %d 张图片", bili.MaxCommentPictures)
			}
			bp.cmPics = append(bp.cmPics, pics...)
			bp.cmPicNote = note
			bp.cmWantFocus = len(pics) > 0
			a.biliInvalidateWindows()
		})
	}()
}

// biliPicturesBarred says why bp's draft takes no pictures, or "".
func (a *app) biliPicturesBarred(bp biliCommentPanel) string {
	switch {
	case bp.cmReplyRoot > 0:
		return "B 站的回复不能带图片"
	case bp.comments.noPictures:
		return biliPicturesNotGiven
	}
	return ""
}

func (a *app) biliPickPictures(bp biliCommentPanel) {
	if !a.biliRequireLogin("登录后可发表评论") {
		return
	}
	if why := a.biliPicturesBarred(bp); why != "" {
		bp.cmPicNote = why
		return
	}
	win := a.win
	if bp.player != nil && bp.player.owner != nil {
		win = bp.player.owner.win
	}
	a.biliAddPictures(bp, func() []pictureFile {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:   win,
			Title:    tl("选择评论图片"),
			Multiple: true,
			Filters:  []mygo.FileFilter{{Name: "图片", Extensions: []string{"png", "jpg", "jpeg", "gif"}, MIMETypes: []string{"image/png", "image/jpeg", "image/gif"}}},
		})
		if err != nil {
			return nil
		}
		var files []pictureFile
		for _, path := range paths[:min(len(paths), bili.MaxCommentPictures+1)] { // one over, to say so
			raw, _ := os.ReadFile(path)
			files = append(files, pictureFile{filepath.Base(path), raw})
		}
		return files
	})
}

// biliPastePictures takes the clipboard's pictures into the draft, and
// reports whether it had any.
func (a *app) biliPastePictures(bp biliCommentPanel, pasted string) bool {
	if _, ok := a.bili.svc.(bili.CommentPictureService); !ok || bp.comments.sending || bp.cmPicking {
		return false
	}
	files := clipboardPictures(pasted, bili.MaxCommentPictures+1)
	if len(files) == 0 {
		return false
	}
	if why := a.biliPicturesBarred(bp); why != "" {
		bp.cmPicNote = why
		return true
	}
	a.biliAddPictures(bp, func() []pictureFile { return files })
	return true
}

// biliPostPictureComment uploads pics in order, then posts the comment. Any
// that fails stops it, and the draft keeps them all.
func (a *app) biliPostPictureComment(ctx context.Context, bp biliCommentPanel, svc bili.Service, kind int, oid int64, msg string, pics []*biliDraftPicture) (bili.Comment, error) {
	up := svc.(bili.CommentPictureService)
	sent := make([]bili.CommentPicture, len(pics))
	for i, p := range pics {
		if p.uploaded == nil {
			a.post(func() {
				bp.cmPicNote = fmt.Sprintf("正在上传图片 %d/%d…", i+1, len(pics))
				a.biliInvalidateWindows()
			})
			ctx, cancel := context.WithTimeout(ctx, biliPictureTimeout)
			pic, err := up.UploadCommentPicture(ctx, p.data, p.format)
			cancel()
			if err != nil {
				return bili.Comment{}, fmt.Errorf("第 %d 张图片没有传上去：%w", i+1, err)
			}
			p.uploaded = &pic
		}
		sent[i] = *p.uploaded
	}
	return up.PostCommentWithPictures(ctx, kind, oid, msg, sent)
}

// biliDraftPictures shows the pictures waiting in bp's draft, each with a
// button to take it out, and what there is to say of them.
func (a *app) biliDraftPictures(c *ui.Context, bp biliCommentPanel) {
	if len(bp.cmPics) > 0 {
		ui.ScrollHorizontal(c.Key("bili-cm-pics")).Height(84 + barGutter).PaddingBottom(barGutter).Gap(8).Children(func() {
			for i, p := range bp.cmPics {
				ui.Column(c.Key(fmt.Sprintf("bili-cm-pic:%p", p))).Width(64).Shrink(0).Gap(3).Children(func() {
					ui.Box(c).Size(64, 64).Radius(8).Clip().Background(pal.press).Tooltip(rawStr(p.name)).Children(func() {
						if p.motion != nil {
							ui.Video(c, p.motion).Size(64, 64).Fit(ui.Cover)
						} else {
							ui.Image(c, p.still).Size(64, 64).Fit(ui.Cover)
						}
						if bp.comments.sending {
							return
						}
						x := ui.ButtonBase(c.Key("remove")).Absolute().Top(3).Right(3).Size(20, 20).Radius(10).Center().
							FocusRing(false).Background(ui.RGBA(0, 0, 0, 0.6)).Label(tl(fmt.Sprintf("移除第 %d 张图片", i+1)))
						x.Children(func() { ui.Icon(c, iconClose).Size(10, 10).TextColor(white) })
						if x.Clicked() {
							a.biliRemovePicture(bp, p)
						}
					})
					rawText(c, biliPictureCaption(p)).FontSize(10.5).TextColor(pal.faint).SingleLine()
				})
			}
		})
	}
	note := bp.cmPicNote
	if len(bp.cmPics) > 0 && bp.cmReplyRoot > 0 {
		note = biliReplyNoPictures
	}
	if note != "" {
		ui.Text(c, tl(note)).FontSize(12).TextColor(onOff(bp.comments.sending, pal.muted, pal.accent)).MaxLines(3)
	}
}

func (a *app) biliRemovePicture(bp biliCommentPanel, p *biliDraftPicture) {
	kept := bp.cmPics[:0:0]
	for _, q := range bp.cmPics {
		if q != p {
			kept = append(kept, q)
		}
	}
	p.close()
	bp.cmPics, bp.cmPicNote = kept, ""
}

// biliPictureCaption is what a waiting picture is sent as, so that a GIF the
// clipboard gave as a still shows before it is sent.
func biliPictureCaption(p *biliDraftPicture) string {
	name := map[string]string{"jpeg": "JPG", "png": "PNG", "gif": "GIF"}[p.format]
	if kb := float64(len(p.data)) / 1024; kb < 1024 {
		return fmt.Sprintf("%s %.0fK", name, max(1, kb))
	}
	return fmt.Sprintf("%s %.1fM", name, float64(len(p.data))/(1<<20))
}

// biliThumb is the picture at raw cut square, edge pixels a side, and the
// player of its frames if it is a GIF.
func biliThumb(b *biliApp, raw string, edge, maxEdge int) (*ui.Bitmap, *ui.VideoPlayer) {
	thumb := bili.ThumbURL(raw, edge, edge)
	if bili.IsGIFURL(raw) {
		return b.img.getMotion(thumb, thumb, maxEdge)
	}
	return b.img.getSized(thumb, maxEdge), nil
}
