package app

import (
	"image/color"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"

	"douyin/internal/plugin"
)

func TestComicImportLocalFolder(t *testing.T) {
	src := filepath.Join(t.TempDir(), "长夜行")
	page := makeTestHalfColorPNG(t, 640, 960, color.RGBA{220, 40, 40, 255}, color.RGBA{40, 80, 220, 255})
	for _, name := range []string{"第1话/1.png", "第1话/2.png", "第2话/1.png"} {
		path := filepath.Join(src, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, page, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := fqOpenDialogFn
	t.Cleanup(func() { fqOpenDialogFn = old })
	fqOpenDialogFn = func(o mygo.OpenDialogOptions) ([]string, error) {
		if !o.Directory {
			t.Error("the folder button opened a file dialog")
		}
		return []string{src}, nil
	}

	env := newPluginTestEnv(t)
	bundle, _ := plugin.BuiltinBundle("comic")
	if _, err := env.a.ensurePluginRegistry().Install(bundle); err != nil {
		t.Fatal(err)
	}
	env.a.switchMode(pluginMode("comic"))
	p := env.a.ensureActivePlugin()
	env.wait(t, "empty home", func() bool { return p.homeLoaded })
	click := func(label string) {
		t.Helper()
		env.tt.Frame()
		if err := env.tt.Click(label); err != nil {
			t.Fatalf("%v; texts %q", err, env.tt.Texts())
		}
	}
	click("导入本地漫画")
	click("选择图片文件夹")
	env.wait(t, "imported comic on the home shelf", func() bool { return p.homeLoaded && len(p.homeSections) == 1 })
	if err := os.RemoveAll(src); err != nil {
		t.Fatal(err)
	}

	click("长夜行")
	env.wait(t, "chapters", func() bool { return env.tt.HasText("第2话") })
	click("开始阅读")
	env.wait(t, "pages", func() bool {
		r := p.top().comicReader
		return r != nil && len(r.chapter.Pages) == 2 && p.img.get(r.chapter.Pages[0].URL) != nil
	})
	env.a.pluginPopFor(p)

	click("已在书架")
	click("取消")
	if mgr := pluginComicManager(p); len(mgr.Shelf()) != 1 {
		t.Fatal("cancel removed the comic")
	}
	click("已在书架")
	click("移出并删除")
	env.tt.Frame()
	if len(pluginComicManager(p).Shelf()) != 0 || p.top() != nil {
		t.Fatalf("still on the shelf, or on its page; texts %q", env.tt.Texts())
	}
}
