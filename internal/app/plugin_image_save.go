package app

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

var pluginSaveImageDialogFn = func(opts mygo.SaveDialogOptions) (string, error) {
	return mygo.Dialog.Save(opts)
}

func prepareGalleryImageBytes(data []byte) ([]byte, string, error) {
	_, format, err := image.DecodeConfig(bytes.NewReader(webPPreview(data)))
	switch format {
	case "jpeg":
		return data, ".jpg", nil
	case "png", "webp", "gif":
		return data, "." + format, nil
	default:
		img, decodeErr := decodeNativeImage(data, 8192)
		if decodeErr != nil {
			if err != nil {
				return nil, "", errors.New("图片格式无效，请刷新后重试")
			}
			return nil, "", decodeErr
		}
		var buf bytes.Buffer
		if encErr := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); encErr != nil {
			return nil, "", encErr
		}
		return buf.Bytes(), ".jpg", nil
	}
}

func pluginGalleryBaseName(p *pluginApp, g *pluginGallery) string {
	label := "图文"
	if p != nil {
		label = pluginFirstNonEmpty(p.displayLabel(), label)
	}
	title := strings.TrimSpace(g.card.Title)
	if title == "" {
		title = label + "图片"
	}
	author := ""
	if len(g.card.Actors) > 0 {
		author = strings.TrimSpace(g.card.Actors[0])
	}
	if g.detail != nil && g.detail.Social != nil {
		author = pluginFirstNonEmpty(strings.TrimSpace(g.detail.Social.AuthorName), author)
	}
	name := label + "-" + title
	if author != "" {
		name = label + "-" + author + "-" + title
	}
	base := biliFileName(name, "image")
	if len(base) > 180 {
		base = strings.ToValidUTF8(base[:180], "")
	}
	return base
}

func pluginGalleryImageName(p *pluginApp, g *pluginGallery, idx int) string {
	base := pluginGalleryBaseName(p, g)
	if len(g.images) > 1 {
		return fmt.Sprintf("%s-%02d", base, idx+1)
	}
	return base
}

func saveImageBytesToDir(dir, base string, data []byte) (string, error) {
	out, ext, err := prepareGalleryImageBytes(data)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	stage, err := os.MkdirTemp(dir, ".img-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	src := filepath.Join(stage, "image")
	if err := writeSidecarAtomic(src, out); err != nil {
		return "", err
	}
	base = biliFileName(base, "image")
	if len(base) > 220 {
		base = strings.ToValidUTF8(base[:220], "")
	}
	for i := 1; ; i++ {
		filename := base + ext
		if i > 1 {
			filename = fmt.Sprintf("%s (%d)%s", base, i, ext)
		}
		dst := filepath.Join(dir, filename)
		if err := os.Link(src, dst); !errors.Is(err, os.ErrExist) {
			return dst, err
		}
	}
}

func unwrapFetchErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		return ue.Err
	}
	return err
}

func (a *app) pluginDownloadCurrentImage(p *pluginApp, g *pluginGallery) {
	if p == nil || p.img == nil || p.img.fetch == nil || g == nil || g.index < 0 || g.index >= len(g.images) {
		a.toast = "没有可下载的图片"
		return
	}
	imgURL := strings.TrimSpace(g.images[g.index].URL)
	if imgURL == "" {
		a.toast = "没有可下载的图片"
		return
	}
	fetch := p.img.fetch
	name := pluginGalleryImageName(p, g, g.index)
	go func() {
		data, err := fetch(imgURL)
		if err != nil {
			err = unwrapFetchErr(err)
			a.post(func() { a.toast = fmt.Sprintf("下载图片失败：%s", err.Error()) })
			return
		}
		dir, err := downloadsDir()
		if err != nil {
			a.post(func() { a.toast = fmt.Sprintf("保存图片失败：%s", err.Error()) })
			return
		}
		path, err := saveImageBytesToDir(dir, name, data)
		a.post(func() {
			if err != nil {
				a.toast = fmt.Sprintf("保存图片失败：%s", err.Error())
			} else {
				a.toast = "已保存图片：" + downloadsShownPath(path)
			}
		})
	}()
}

func (a *app) pluginSaveCurrentImageAs(p *pluginApp, g *pluginGallery) {
	if p == nil || p.img == nil || p.img.fetch == nil || g == nil || g.index < 0 || g.index >= len(g.images) {
		a.toast = "没有可下载的图片"
		return
	}
	imgURL := strings.TrimSpace(g.images[g.index].URL)
	if imgURL == "" {
		a.toast = "没有可下载的图片"
		return
	}
	fetch := p.img.fetch
	name := pluginGalleryImageName(p, g, g.index)
	win := a.win
	saveDialog := pluginSaveImageDialogFn
	go func() {
		data, err := fetch(imgURL)
		if err != nil {
			err = unwrapFetchErr(err)
			a.post(func() { a.toast = fmt.Sprintf("下载图片失败：%s", err.Error()) })
			return
		}
		out, ext, err := prepareGalleryImageBytes(data)
		if err != nil {
			a.post(func() { a.toast = fmt.Sprintf("保存图片失败：%s", err.Error()) })
			return
		}
		defaultPath := name + ext
		if dir, derr := downloadsDir(); derr == nil && dir != "" {
			defaultPath = filepath.Join(dir, defaultPath)
		}
		dst, err := saveDialog(mygo.SaveDialogOptions{
			Parent:      win,
			Title:       tl("图片另存为"),
			DefaultPath: defaultPath,
			Filters: []mygo.FileFilter{
				{Name: tl("图片文件"), Extensions: []string{"jpg", "jpeg", "png", "webp", "gif"}},
			},
			CreateDirectories: true,
		})
		if err != nil {
			a.post(func() { a.toast = fmt.Sprintf("保存图片失败：%s", err.Error()) })
			return
		}
		dst = strings.TrimSpace(dst)
		if dst == "" {
			return
		}
		if filepath.Ext(dst) == "" {
			dst += ext
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			a.post(func() { a.toast = fmt.Sprintf("保存图片失败：%s", err.Error()) })
			return
		}
		if err := writeSidecarAtomic(dst, out); err != nil {
			a.post(func() { a.toast = fmt.Sprintf("保存图片失败：%s", err.Error()) })
			return
		}
		a.post(func() {
			a.toast = "已保存图片：" + downloadsShownPath(dst)
		})
	}()
}

func (a *app) pluginDownloadAllGalleryImages(p *pluginApp, g *pluginGallery) {
	if p == nil || p.img == nil || p.img.fetch == nil || g == nil || len(g.images) == 0 {
		a.toast = "没有可下载的图片"
		return
	}
	urls := make([]string, 0, len(g.images))
	for _, im := range g.images {
		if u := strings.TrimSpace(im.URL); u != "" {
			urls = append(urls, u)
		}
	}
	if len(urls) == 0 {
		a.toast = "没有可下载的图片"
		return
	}
	fetch := p.img.fetch
	folderName := pluginGalleryBaseName(p, g)
	a.toast = "正在下载图文图片…"
	go func() {
		root, err := downloadsDir()
		if err != nil {
			a.post(func() { a.toast = fmt.Sprintf("保存图片失败：%s", err.Error()) })
			return
		}
		targetDir := filepath.Join(root, folderName)
		if err := os.MkdirAll(targetDir, 0o755); err != nil {
			a.post(func() { a.toast = fmt.Sprintf("保存图片失败：%s", err.Error()) })
			return
		}
		saved := 0
		var firstErr error
		for i, u := range urls {
			data, ferr := fetch(u)
			if ferr != nil {
				if firstErr == nil {
					firstErr = unwrapFetchErr(ferr)
				}
				continue
			}
			if _, serr := saveImageBytesToDir(targetDir, fmt.Sprintf("%02d", i+1), data); serr != nil {
				if firstErr == nil {
					firstErr = serr
				}
				continue
			}
			saved++
		}
		a.post(func() {
			switch {
			case saved == 0 && firstErr != nil:
				a.toast = fmt.Sprintf("下载图片失败：%s", firstErr.Error())
			case saved == 0:
				a.toast = "没有可下载的图片"
			default:
				a.toast = fmt.Sprintf("已保存 %d 张图片到 %s", saved, downloadsShownPath(targetDir))
			}
		})
	}()
}

// pluginGalleryImageActions renders floating download & save-as buttons at the
// bottom-left of a photo note stage (Xiaohongshu and other gallery plugins, #1271).
func (a *app) pluginGalleryImageActions(c *ui.Context, p *pluginApp, g *pluginGallery, prefix string) {
	if p == nil || g == nil || len(g.images) == 0 {
		return
	}
	pill := func(key, label string, icon *ui.SVG) bool {
		b := ui.ButtonBase(c.Key(prefix + key)).Height(30).PaddingX(10).Gap(5).Radius(15).
			AlignItems(ui.Center).FocusRing(false).Label(tl(label))
		b.Background(ui.RGBA(0, 0, 0, onOff(b.Hovered(), float32(0.72), 0.54)))
		b.Children(func() {
			if icon != nil {
				ui.Icon(c, icon).Size(13, 13).TextColor(white)
			}
			ui.Text(c, tl(label)).FontSize(12).FontWeight(boldWeight(600)).TextColor(white).SingleLine()
		})
		return b.Clicked()
	}
	ui.Row(c.Key(prefix + "-img-actions")).Absolute().Bottom(12).Left(12).Gap(6).AlignItems(ui.Center).ZIndex(2).Children(func() {
		if pill("-img-dl", "下载图片", iconDownload) {
			a.pluginDownloadCurrentImage(p, g)
		}
		if pill("-img-saveas", "另存为…", iconImage) {
			a.pluginSaveCurrentImageAs(p, g)
		}
		if len(g.images) > 1 && pill("-img-dlall", "下载全部", nil) {
			a.pluginDownloadAllGalleryImages(p, g)
		}
	})
}
