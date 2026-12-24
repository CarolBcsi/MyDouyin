package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func TestComicManifestCapabilitiesAndIsAudio(t *testing.T) {
	t.Parallel()

	m := Manifest{
		ID:           "my-manga",
		Group:        GroupReadListen,
		Capabilities: []string{CapHome, CapCatalog, CapDetail, CapSearch, CapComic, CapComicSources},
	}
	if m.IsAudio() {
		t.Fatal("CapComic manifest in GroupReadListen must have IsAudio() == false")
	}
	if slices.Contains(m.EffectiveCapabilities(), CapAudio) {
		t.Fatalf("CapComic EffectiveCapabilities must not add CapAudio: %v", m.EffectiveCapabilities())
	}

	b, ok := BuiltinBundle("comic")
	if !ok {
		t.Fatal("BuiltinBundle(\"comic\") not found")
	}
	var bm Manifest
	if err := json.Unmarshal(b.ManifestJSON, &bm); err != nil {
		t.Fatalf("unmarshal comic manifest: %v", err)
	}
	if bm.ID != "comic" || bm.Name != "MyComic" || bm.Label != "漫画" {
		t.Fatalf("unexpected comic manifest identity: %+v", bm)
	}
	if bm.Group != GroupReadListen || bm.AccentColor != "#F97316" {
		t.Fatalf("unexpected comic manifest group/accent: group=%q accent=%q", bm.Group, bm.AccentColor)
	}
	if !bm.HasCapability(CapComic) || !bm.HasCapability(CapComicSources) {
		t.Fatalf("comic manifest missing comic capabilities: %v", bm.Capabilities)
	}
	if bm.IsAudio() {
		t.Fatal("builtin comic manifest must have IsAudio() == false")
	}
	if slices.Contains(bm.EffectiveCapabilities(), CapAudio) {
		t.Fatalf("builtin comic EffectiveCapabilities must not include CapAudio: %v", bm.EffectiveCapabilities())
	}
	if len(b.Files["plugin.ts"]) == 0 || len(b.Files["icon.svg"]) == 0 || len(b.Files["icon.png"]) == 0 {
		t.Fatalf("builtin comic bundle missing expected files: keys=%v", b.Files)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(b.Files["icon.png"]))
	if err != nil {
		t.Fatalf("decode builtin comic icon.png: %v", err)
	}
	if cfg.Width != 128 || cfg.Height != 128 {
		t.Fatalf("builtin comic icon.png dimensions = %dx%d, want 128x128", cfg.Width, cfg.Height)
	}
}

func TestSeedMarketIncludesComicAndNotPreinstalled(t *testing.T) {
	t.Parallel()

	items := SeedMarketItems()
	var comicItem MarketItem
	var found bool
	for _, it := range items {
		if it.ID == "comic" {
			comicItem = it
			found = true
			break
		}
	}
	if !found {
		t.Fatal("SeedMarketItems() missing \"comic\"")
	}
	if !comicItem.Official || comicItem.Name != "MyComic" || comicItem.Label != "漫画" || comicItem.LabelEn != "Comics" {
		t.Fatalf("unexpected comic market item: %+v", comicItem)
	}
	if comicItem.Group != GroupReadListen || comicItem.AccentColor != "#F97316" {
		t.Fatalf("unexpected comic market group/accent: %+v", comicItem)
	}
	if !slices.Contains(comicItem.Capabilities, CapComic) || !slices.Contains(comicItem.Capabilities, CapComicSources) {
		t.Fatalf("comic market item missing comic capabilities: %v", comicItem.Capabilities)
	}
	if !strings.HasSuffix(comicItem.DownloadURL, "/comic-"+comicItem.Version+".mdp") {
		t.Fatalf("unexpected comic DownloadURL: %q", comicItem.DownloadURL)
	}
	if len(comicItem.IconPNG) == 0 {
		t.Fatal("comic market item IconPNG is empty")
	}
	if _, err := png.DecodeConfig(bytes.NewReader(comicItem.IconPNG)); err != nil {
		t.Fatalf("comic market item IconPNG invalid PNG: %v", err)
	}

	reg, err := NewRegistry(RegistryOptions{PluginsDir: t.TempDir()})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	defer reg.Close()

	if _, installed := reg.Manifest("comic"); installed {
		t.Fatal("comic must NOT be preinstalled by default")
	}
	if _, ok := reg.Manifest("dongpian"); !ok {
		t.Fatal("expected preinstalled dongpian")
	}
	if _, ok := reg.Manifest("weread"); !ok {
		t.Fatal("expected preinstalled weread")
	}
}

type fakeNativeComicInstance struct {
	BaseInstance
	closed       atomic.Bool
	saved        ComicProgress
	fetchedImage []byte
}

func (f *fakeNativeComicInstance) ComicChapter(_ context.Context, bookID, chapterID string) (ComicChapter, error) {
	return ComicChapter{
		BookID:    bookID,
		BookTitle: "Native Manga",
		ChapterID: chapterID,
		Title:     "Ch 1",
		Index:     0,
		Total:     12,
		NextID:    "ch2",
		PageIndex: f.saved.PageIndex,
		Pages: []ComicPage{
			{Index: 0, URL: "https://img.example/p0.jpg", Width: 800, Height: 1200, ImageKey: "key0"},
		},
	}, nil
}

func (f *fakeNativeComicInstance) SaveComicProgress(_ context.Context, p ComicProgress) error {
	f.saved = p
	return nil
}

func (f *fakeNativeComicInstance) FetchImage(_ context.Context, rawURL string) ([]byte, string, bool, error) {
	if strings.HasPrefix(rawURL, "comic://") {
		return f.fetchedImage, "image/png", true, nil
	}
	return nil, "", false, nil
}

func (f *fakeNativeComicInstance) Close() error {
	f.closed.Store(true)
	return f.BaseInstance.Close()
}

var (
	_ ComicReader  = (*fakeNativeComicInstance)(nil)
	_ ImageFetcher = (*fakeNativeComicInstance)(nil)
	_ ComicReader  = (*scriptInstance)(nil)
)

func TestComicInstallBuiltinFactoryAndUninstall(t *testing.T) {
	t.Parallel()
	var created *fakeNativeComicInstance
	RegisterBuiltinFactory("comic", func(m Manifest, _ RuntimeConfig, h *HistoryStore) (Instance, error) {
		created = &fakeNativeComicInstance{
			BaseInstance: BaseInstance{M: m, Hist: h},
			fetchedImage: []byte("PNGDATA"),
		}
		return created, nil
	})
	t.Cleanup(func() {
		RegisterBuiltinFactory("comic", nil)
	})

	pluginsDir := filepath.Join(t.TempDir(), "plugins")
	reg, err := NewRegistry(RegistryOptions{PluginsDir: pluginsDir})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	defer reg.Close()

	b, ok := BuiltinBundle("comic")
	if !ok {
		t.Fatal("BuiltinBundle(\"comic\") missing")
	}
	installed, err := reg.Install(b)
	if err != nil {
		t.Fatalf("Install(comic): %v", err)
	}
	if installed.ID != "comic" || installed.IsAudio() {
		t.Fatalf("unexpected installed comic manifest: %+v", installed)
	}

	inst, err := reg.Open("comic")
	if err != nil {
		t.Fatalf("Open(comic): %v", err)
	}
	if inst != created {
		t.Fatalf("Open(comic) returned %T, expected native factory instance", inst)
	}

	ctx := context.Background()
	reader, ok := inst.(ComicReader)
	if !ok {
		t.Fatal("native comic instance does not implement ComicReader")
	}
	if err := reader.SaveComicProgress(ctx, ComicProgress{
		BookID:         "b1",
		ChapterID:      "ch1",
		ChapterTitle:   "Ch 1",
		ChapterIndex:   0,
		PageIndex:      5,
		TotalPages:     20,
		ScrollFraction: 0.42,
	}); err != nil {
		t.Fatalf("SaveComicProgress: %v", err)
	}
	ch, err := reader.ComicChapter(ctx, "b1", "ch1")
	if err != nil {
		t.Fatalf("ComicChapter: %v", err)
	}
	if ch.BookTitle != "Native Manga" || ch.PageIndex != 5 || len(ch.Pages) != 1 || ch.Pages[0].ImageKey != "key0" {
		t.Fatalf("unexpected ComicChapter: %+v", ch)
	}

	fetcher, ok := inst.(ImageFetcher)
	if !ok {
		t.Fatal("native comic instance does not implement ImageFetcher")
	}
	data, ct, handled, err := fetcher.FetchImage(ctx, "comic://src1/p0.png")
	if err != nil || !handled || ct != "image/png" || string(data) != "PNGDATA" {
		t.Fatalf("FetchImage(comic://) = (%q, %q, %v, %v)", data, ct, handled, err)
	}
	_, _, handled, err = fetcher.FetchImage(ctx, "https://other.example/x.png")
	if err != nil || handled {
		t.Fatalf("FetchImage(https://) expected fallback ok=false, got (%v, %v)", handled, err)
	}

	if err := reg.Uninstall("comic"); err != nil {
		t.Fatalf("Uninstall(comic): %v", err)
	}
	if !created.closed.Load() {
		t.Fatal("Uninstall(comic) did not close loaded instance")
	}
	if _, still := reg.Manifest("comic"); still {
		t.Fatal("uninstalled comic should not remain mounted")
	}
	if _, err := os.Stat(filepath.Join(pluginsDir, "comic")); !os.IsNotExist(err) {
		t.Fatalf("Uninstall(comic) should remove plugin directory, stat err=%v", err)
	}
	if _, ok := reg.Manifest("dongpian"); !ok {
		t.Fatal("Uninstall(comic) should leave preinstalled dongpian intact")
	}
}

func TestScriptPluginComicReaderEndToEnd(t *testing.T) {
	t.Parallel()

	pluginsDir := filepath.Join(t.TempDir(), "plugins")
	reg, err := NewRegistry(RegistryOptions{PluginsDir: pluginsDir, DisableBuiltin: true})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	defer reg.Close()

	comicScriptManifest := `{
		"id": "scriptcomic",
		"version": "1.0.0",
		"name": "ScriptComic",
		"label": "脚本漫画",
		"group": "read_listen",
		"entry": "plugin.ts",
		"capabilities": ["home", "comic"]
	}`
	comicScript := `
declare const host: {
	kvGet(k: string): string | undefined;
	kvSet(k: string, v: string): void;
};

export async function comicChapter(bookId: string, chapterId: string) {
	const raw = host.kvGet("prog:" + bookId + ":" + chapterId);
	const saved = raw ? JSON.parse(raw) : { page_index: 0 };
	return {
		book_id: bookId,
		book_title: "Script Manga",
		chapter_id: chapterId,
		title: "Episode 1",
		index: 0,
		total: 3,
		prev_id: "",
		next_id: "ch_2",
		page_index: saved.page_index || 0,
		pages: [
			{ index: 0, url: "https://cdn.example/0.webp", width: 1080, height: 1920, image_key: "k0" },
			{ index: 1, url: "https://cdn.example/1.webp", width: 1080, height: 1920, image_key: "k1" },
		],
	};
}

export async function saveComicProgress(p: {
	book_id: string;
	chapter_id: string;
	chapter_title?: string;
	chapter_index?: number;
	page_index?: number;
	total_pages?: number;
	scroll_fraction?: number;
}) {
	host.kvSet("prog:" + p.book_id + ":" + p.chapter_id, JSON.stringify(p));
}
`
	if _, err := reg.Install(Bundle{
		ID:           "scriptcomic",
		ManifestJSON: []byte(comicScriptManifest),
		Files:        map[string][]byte{"plugin.ts": []byte(comicScript)},
	}); err != nil {
		t.Fatalf("Install(scriptcomic): %v", err)
	}

	inst, err := reg.Open("scriptcomic")
	if err != nil {
		t.Fatalf("Open(scriptcomic): %v", err)
	}
	reader, ok := inst.(ComicReader)
	if !ok {
		t.Fatalf("scriptInstance does not implement ComicReader")
	}

	ctx := context.Background()
	if err := reader.SaveComicProgress(ctx, ComicProgress{
		BookID:         "bk_9",
		ChapterID:      "ch_1",
		ChapterTitle:   "Episode 1",
		ChapterIndex:   0,
		PageIndex:      1,
		TotalPages:     2,
		ScrollFraction: 0.75,
	}); err != nil {
		t.Fatalf("SaveComicProgress: %v", err)
	}

	ch, err := reader.ComicChapter(ctx, "bk_9", "ch_1")
	if err != nil {
		t.Fatalf("ComicChapter: %v", err)
	}
	if ch.BookID != "bk_9" || ch.BookTitle != "Script Manga" || ch.ChapterID != "ch_1" ||
		ch.Title != "Episode 1" || ch.Total != 3 || ch.NextID != "ch_2" || ch.PageIndex != 1 {
		t.Fatalf("unexpected script ComicChapter: %+v", ch)
	}
	if len(ch.Pages) != 2 || ch.Pages[1].URL != "https://cdn.example/1.webp" || ch.Pages[1].ImageKey != "k1" {
		t.Fatalf("unexpected script ComicChapter pages: %+v", ch.Pages)
	}

	// Verify absent hooks return ErrUnsupported.
	if _, err := reg.Install(Bundle{
		ID:           "nocomic",
		ManifestJSON: []byte(`{"id":"nocomic","version":"1.0.0","name":"NoComic","label":"NoComic","entry":"plugin.ts"}`),
		Files:        map[string][]byte{"plugin.ts": []byte(`export async function homeFeed() { return { sections: [] }; }`)},
	}); err != nil {
		t.Fatalf("Install(nocomic): %v", err)
	}
	noInst, err := reg.Open("nocomic")
	if err != nil {
		t.Fatalf("Open(nocomic): %v", err)
	}
	noReader := noInst.(ComicReader)
	if _, err := noReader.ComicChapter(ctx, "b", "c"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("omitted comicChapter err = %v, want ErrUnsupported", err)
	}
	if err := noReader.SaveComicProgress(ctx, ComicProgress{BookID: "b", ChapterID: "c"}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("omitted saveComicProgress err = %v, want ErrUnsupported", err)
	}
}
