package app

import (
	"context"
	"encoding/json"
	"errors"
	"image/png"
	"os"
	"testing"

	"douyin/internal/plugin"
)

const (
	noteID1493   = "xhs:6b240001000000000000000a:ABcd%2Fef%2B1%3D"
	noteLink1493 = "https://www.xiaohongshu.com/explore/6b240001000000000000000a?xsec_token=ABcd%2Fef%2B1%3D&xsec_source=pc_search"
)

func TestXHSNoteURL1493(t *testing.T) {
	t.Parallel()
	for id, want := range map[string]string{
		noteID1493:                     noteLink1493,
		"xhs:6b240001000000000000000a": "https://www.xiaohongshu.com/explore/6b240001000000000000000a",
		"xhs:":                         "",
		"1900000000000000001":          "",
		"question:123":                 "",
	} {
		if got := xhsNoteURL(id); got != want {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
}

type fakeSharedNotes struct{ fakeNotePlugin }

func (f *fakeSharedNotes) BrowseCatalog(_ context.Context, q plugin.BrowseQuery) (plugin.BrowsePage, error) {
	return plugin.BrowsePage{Page: q.Page, Cards: []plugin.CatalogCard{
		{ID: noteID1493, Title: "封面笔记", Actors: []string{"博主"}, ContentKind: plugin.ContentKindGallery},
	}}, nil
}

func (f *fakeSharedNotes) Detail(ctx context.Context, id string) (plugin.WorkDetail, error) {
	d, err := f.fakeNotePlugin.Detail(ctx, id)
	d.Card.ID = id
	return d, err
}

func TestXHSNoteShare1493(t *testing.T) {
	oldCopy := copyText
	defer func() { copyText = oldCopy }()
	copied := ""
	var copyErr error
	copyText = func(s string) error { copied = s; return copyErr }

	env := newPluginTestEnv(t)
	b, _ := plugin.BuiltinBundle("xhs")
	var m plugin.Manifest
	if err := json.Unmarshal(b.ManifestJSON, &m); err != nil {
		t.Fatal(err)
	}
	fake := &fakeSharedNotes{}
	env.a.ensurePluginRegistry().RegisterCustom(m, func(man plugin.Manifest, _ plugin.RuntimeConfig, hist *plugin.HistoryStore) (plugin.Instance, error) {
		fake.BaseInstance = plugin.BaseInstance{M: man, Hist: hist}
		return fake, nil
	})
	internPluginManifest(m)
	env.tt.SetSize(1280, 820)
	env.a.switchMode(pluginMode("xhs"))
	env.wait(t, "notes", func() bool { return env.tt.HasText("封面笔记") })
	check := func(what, want, toast string) {
		t.Helper()
		env.tt.Frame()
		if copied != want || !env.tt.HasText(toast) {
			t.Errorf("%s: copied %q, wanted toast %q: %q", what, copied, toast, env.tt.Texts())
		}
		copied = ""
	}

	// On the card.
	if err := env.tt.RightClick("封面笔记"); err != nil {
		t.Fatal(err)
	}
	if err := env.tt.ChooseMenuItem("复制笔记链接"); err != nil {
		t.Fatalf("%v; menu %q", err, env.tt.Menu())
	}
	check("card menu", noteLink1493, "已复制笔记链接，粘贴给朋友即可打开")

	// On the note.
	if err := env.tt.Click("封面笔记"); err != nil {
		t.Fatal(err)
	}
	env.wait(t, "note page", func() bool { return env.tt.HasText("作者小红") && env.tt.HasText("4801") })
	if out := os.Getenv("XHS_SHARE_PNG"); out != "" {
		f, err := os.Create(out)
		if err != nil {
			t.Fatal(err)
		}
		_ = png.Encode(f, env.tt.Image())
		f.Close()
	}
	if err := env.tt.Click("分享"); err != nil {
		t.Fatalf("%v: %q", err, env.tt.Texts())
	}
	check("分享", noteLink1493, "已复制笔记链接，粘贴给朋友即可打开")
	if err := env.tt.RightClick("分享"); err != nil {
		t.Fatal(err)
	}
	if err := env.tt.ChooseMenuItem("复制标题和链接"); err != nil {
		t.Fatalf("%v; menu %q", err, env.tt.Menu())
	}
	check("title and link", "不敢细想\n"+noteLink1493, "已复制标题和链接，粘贴给朋友即可打开")

	copyErr = errors.New("剪贴板被占用")
	if err := env.tt.Click("分享"); err != nil {
		t.Fatal(err)
	}
	check("clipboard refused", noteLink1493, "复制失败：剪贴板被占用")
}
