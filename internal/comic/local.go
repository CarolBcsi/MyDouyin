package comic

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	_ "golang.org/x/image/bmp"
	"golang.org/x/text/encoding/simplifiedchinese"

	"douyin/internal/epub"
)

// LocalSourceKey is the source of comics imported from this computer's files.
const LocalSourceKey = "local"

const (
	localIndexName     = "index.json"
	maxLocalPages      = 20000
	maxLocalPageBytes  = epub.MaxFileBytes
	maxLocalComicBytes = 8 << 30
)

var (
	errNoLocalPages = errors.New("没有找到可以阅读的漫画图片（支持 webp、jpg、png、gif、bmp）")
	errLocalGone    = errors.New("这部本地漫画不在这台设备上，请重新导入")
)

// localIndex describes an imported comic: one ZIP file with the pages as they
// were, and this as index.json.
type localIndex struct {
	Title    string         `json:"title"`
	Author   string         `json:"author,omitempty"`
	Cover    string         `json:"cover"`
	Chapters []localChapter `json:"chapters"`
}

type localChapter struct {
	Title string      `json:"title"`
	Pages []ComicPage `json:"pages"`
}

func (idx localIndex) detail(id string) ComicDetail {
	d := ComicDetail{ComicSummary: ComicSummary{SourceKey: LocalSourceKey, ID: id, Title: idx.Title, Subtitle: idx.Author, Cover: idx.Cover}}
	group := ChapterGroup{}
	for i, ch := range idx.Chapters {
		group.Chapters = append(group.Chapters, ChapterItem{ID: strconv.Itoa(i + 1), Title: ch.Title, Index: i})
	}
	d.Chapters = []ChapterGroup{group}
	if idx.Author != "" {
		d.TagGroups = map[string][]string{"作者": {idx.Author}}
	}
	return d
}

// localPage is a picture to import; name places it among the others.
type localPage struct {
	name string
	read func() ([]byte, error)
}

type localImport struct {
	title, author string
	cover         *localPage // nil takes the first page
	chapters      []struct {
		title string
		pages []localPage
	}
}

func (in *localImport) add(title string, pages []localPage) {
	in.chapters = append(in.chapters, struct {
		title string
		pages []localPage
	}{title, pages})
}

// ImportLocal copies the comic at name onto the shelf: a folder of pictures, a
// .cbz or .zip of them, or an .epub made of pictures. The original is not
// needed again. skipped counts the pictures that could not be read.
func (m *Manager) ImportLocal(ctx context.Context, name string) (entry ShelfEntry, skipped int, err error) {
	if m.profileDir == "" {
		return entry, 0, errors.New("comic: no profile directory")
	}
	st, err := os.Stat(name)
	if err != nil {
		return entry, 0, err
	}
	var in localImport
	if st.IsDir() {
		in, err = folderComic(name)
	} else {
		f, oerr := os.Open(name)
		if oerr != nil {
			return entry, 0, oerr
		}
		defer f.Close()
		switch strings.ToLower(filepath.Ext(name)) {
		case ".cbz", ".zip":
			in, err = zipComic(f, st.Size())
		case ".epub":
			in, err = epubComic(f, st.Size())
		default:
			err = errors.New("只支持图片文件夹、.cbz、.zip 和 .epub")
		}
	}
	if err != nil {
		return entry, 0, err
	}
	if in.title == "" {
		in.title = filepath.Base(name)
		if !st.IsDir() {
			in.title = strings.TrimSuffix(in.title, filepath.Ext(in.title))
		}
	}
	id, idx, skipped, err := m.storeLocal(ctx, in)
	if err != nil {
		return entry, skipped, err
	}
	m.putCachedDetail(idx.detail(id))
	entry = ShelfEntry{SourceKey: LocalSourceKey, ComicID: id, Title: idx.Title, Cover: idx.Cover, Author: idx.Author, TotalChapters: len(idx.Chapters)}
	if p, ok := m.GetProgress(LocalSourceKey, id); ok {
		entry.resumeAt(p)
	}
	return entry, skipped, m.AddToShelf(entry)
}

func (e *ShelfEntry) resumeAt(p ReadProgress) {
	e.LastChapterID, e.LastChapterTitle, e.LastChapterIndex, e.LastPageIndex = p.ChapterID, p.ChapterTitle, p.ChapterIndex, p.PageIndex
}

func folderComic(dir string) (localImport, error) {
	root := os.DirFS(dir)
	var pages []localPage
	err := fs.WalkDir(root, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && name != "." && hiddenFile(name) {
			return fs.SkipDir
		}
		if !d.Type().IsRegular() || !comicPicture(name) {
			return nil
		}
		pages = append(pages, localPage{name, func() ([]byte, error) {
			f, err := root.Open(name)
			if err != nil {
				return nil, err
			}
			return readPage(f)
		}})
		return nil
	})
	if err != nil {
		return localImport{}, err
	}
	return byFolder(pages), nil
}

func zipComic(r io.ReaderAt, size int64) (localImport, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return localImport{}, errors.New("不是有效的 ZIP 或 CBZ 文件")
	}
	var pages []localPage
	for _, f := range zr.File {
		name := f.Name
		if !utf8.ValidString(name) { // Chinese Windows tools write GBK names
			if s, err := simplifiedchinese.GB18030.NewDecoder().String(name); err == nil {
				name = s
			}
		}
		name = strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(name, `\`, "/")), "/")
		if !comicPicture(name) {
			continue
		}
		if f.Flags&1 != 0 {
			return localImport{}, errors.New("压缩包有密码，请先解压再导入文件夹")
		}
		pages = append(pages, localPage{name, func() ([]byte, error) {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			return readPage(rc)
		}})
	}
	return byFolder(pages), nil
}

func epubComic(r io.ReaderAt, size int64) (localImport, error) {
	book, err := epub.Open(r, size)
	if err != nil {
		return localImport{}, err
	}
	in := localImport{title: book.Title, author: book.Author}
	page := func(name string) localPage {
		return localPage{name, func() ([]byte, error) { return book.ReadFile(name) }}
	}
	if book.Cover != "" {
		cover := page(book.Cover)
		in.cover = &cover
	}
	words, pictures := 0, 0
	for _, ch := range book.Chapters {
		var pages []localPage
		for _, bl := range ch.Blocks {
			words += utf8.RuneCountInString(bl.Text)
			if bl.Image != "" {
				pages = append(pages, page(bl.Image))
			}
		}
		if len(pages) > 0 {
			in.add(ch.Title, pages)
			pictures += len(pages)
		}
	}
	if words > 200*max(pictures, 1) {
		return localImport{}, errors.New("这本 EPUB 以文字为主，请在番茄小说的书架里导入")
	}
	if len(in.chapters) > 1 && len(in.chapters) == pictures { // no chapters, a document a page
		whole := make([]localPage, 0, pictures)
		for _, ch := range in.chapters {
			whole = append(whole, ch.pages...)
		}
		in.chapters = nil
		in.add("全一卷", whole)
	}
	return in, nil
}

// byFolder makes a chapter of each folder with pictures, in natural order.
func byFolder(pages []localPage) localImport {
	slices.SortStableFunc(pages, func(a, b localPage) int {
		return cmp.Or(naturalCompare(path.Dir(a.name), path.Dir(b.name)),
			-cmp.Compare(btoi(coverPicture(a.name)), btoi(coverPicture(b.name))),
			naturalCompare(path.Base(a.name), path.Base(b.name)))
	})
	var in localImport
	for len(pages) > 0 {
		dir := path.Dir(pages[0].name)
		n := slices.IndexFunc(pages, func(p localPage) bool { return path.Dir(p.name) != dir })
		if n < 0 {
			n = len(pages)
		}
		in.add(dir, pages[:n])
		pages = pages[n:]
	}
	switch len(in.chapters) {
	case 0:
		return in
	case 1:
		in.chapters[0].title = "全一卷"
		return in
	}
	// The first folder may hold the cover alone, the chapters being below it.
	if first := in.chapters; len(first) > 1 && len(first[0].pages) == 1 && coverPicture(first[0].pages[0].name) {
		in.cover = &first[0].pages[0]
		in.chapters = first[1:]
	}
	common := strings.Split(in.chapters[0].title, "/")
	for _, ch := range in.chapters {
		parts := strings.Split(ch.title, "/")
		n := 0
		for n < len(common) && n < len(parts)-1 && common[n] == parts[n] {
			n++
		}
		common = common[:n]
	}
	for i := range in.chapters {
		ch := &in.chapters[i]
		parts := strings.Split(ch.title, "/")[len(common):]
		if ch.title = strings.Join(parts, " / "); ch.title == "." {
			ch.title = "卷首"
		}
	}
	return in
}

// storeLocal writes the comic to its file, named by what it holds, so that
// importing it again finds the progress it had.
func (m *Manager) storeLocal(ctx context.Context, in localImport) (id string, idx localIndex, skipped int, err error) {
	dir := filepath.Join(m.profileDir, "comic-local")
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	stale, _ := filepath.Glob(filepath.Join(dir, "import-*.tmp")) // of an import the app quit during
	for _, name := range stale {
		if st, serr := os.Stat(name); serr == nil && time.Since(st.ModTime()) > 24*time.Hour {
			_ = os.Remove(name)
		}
	}
	tmp, err := os.CreateTemp(dir, "import-*.tmp")
	if err != nil {
		return
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name()) // gone already once renamed
	}()

	idx.Title, idx.Author = in.title, in.author
	sum := sha256.New()
	hash := func(b []byte) {
		_ = binary.Write(sum, binary.LittleEndian, int64(len(b)))
		sum.Write(b)
	}
	hash([]byte(idx.Title))
	zw := zip.NewWriter(tmp)
	count, total := 0, int64(0)
	put := func(folder string, n int, p localPage) (ComicPage, error) {
		if err := ctx.Err(); err != nil {
			return ComicPage{}, err
		}
		data, err := p.read()
		if err != nil {
			return ComicPage{}, fmt.Errorf("%s：%w", path.Base(p.name), err)
		}
		data, ext, cfg := checkPage(data)
		if ext == "" {
			return ComicPage{}, nil
		}
		if total += int64(len(data)); total > maxLocalComicBytes {
			return ComicPage{}, errors.New("漫画超过 8 GB")
		}
		pg := ComicPage{ImageKey: fmt.Sprintf("%s/%05d.%s", folder, n+1, ext), Index: n, Width: cfg.Width, Height: cfg.Height}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: pg.ImageKey, Method: zip.Store})
		if err != nil {
			return ComicPage{}, err
		}
		hash(data)
		_, err = w.Write(data)
		return pg, err
	}
	for _, ch := range in.chapters {
		out := localChapter{Title: ch.title}
		for _, p := range ch.pages {
			if count++; count > maxLocalPages {
				return "", idx, skipped, fmt.Errorf("漫画超过 %d 页", maxLocalPages)
			}
			pg, perr := put(fmt.Sprintf("%04d", len(idx.Chapters)+1), len(out.Pages), p)
			if perr != nil {
				return "", idx, skipped, perr
			}
			if pg.ImageKey == "" {
				skipped++
				continue
			}
			out.Pages = append(out.Pages, pg)
		}
		if len(out.Pages) > 0 {
			hash([]byte(out.Title))
			idx.Chapters = append(idx.Chapters, out)
		}
	}
	if len(idx.Chapters) == 0 {
		return "", idx, skipped, errNoLocalPages
	}
	idx.Cover = idx.Chapters[0].Pages[0].ImageKey
	if in.cover != nil {
		if pg, perr := put("cover", 0, *in.cover); perr == nil && pg.ImageKey != "" {
			idx.Cover = pg.ImageKey
		}
	}
	w, err := zw.Create(localIndexName)
	if err != nil {
		return
	}
	if err = json.NewEncoder(w).Encode(idx); err != nil {
		return
	}
	if err = cmp.Or(zw.Close(), tmp.Sync(), tmp.Close()); err != nil {
		return
	}
	id = fmt.Sprintf("%x", sum.Sum(nil))
	if m.hasLocal(id) {
		return
	}
	return id, idx, skipped, os.Rename(tmp.Name(), m.localPath(id))
}

// checkPage gives a page's bytes, extension and size; ext is empty for what is
// not a picture. BMP turns into PNG, a tenth the size and shown everywhere.
func checkPage(data []byte) (out []byte, ext string, cfg image.Config) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, "", cfg
	}
	switch format {
	case "jpeg", "png", "gif", "webp":
		return data, format, cfg
	case "bmp":
		if int64(cfg.Width)*int64(cfg.Height) > maxDecodedImagePixels {
			return nil, "", cfg
		}
		img, _, err := image.Decode(bytes.NewReader(data))
		var buf bytes.Buffer
		if err != nil || png.Encode(&buf, img) != nil {
			return nil, "", cfg
		}
		return buf.Bytes(), "png", cfg
	}
	return nil, "", cfg
}

func (m *Manager) localPath(id string) string {
	return filepath.Join(m.profileDir, "comic-local", id+".cbz")
}

func (m *Manager) hasLocal(id string) bool {
	if m.profileDir == "" || len(id) != 2*sha256.Size || strings.Trim(id, "0123456789abcdef") != "" {
		return false
	}
	_, err := os.Stat(m.localPath(id))
	return err == nil
}

// readLocal reads one file of an imported comic.
func (m *Manager) readLocal(id, name string) ([]byte, error) {
	if !m.hasLocal(id) {
		return nil, errLocalGone
	}
	zr, err := zip.OpenReader(m.localPath(id))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	f, err := zr.Open(name)
	if err != nil {
		return nil, err
	}
	return readPage(f)
}

func (m *Manager) localIndex(id string) (localIndex, error) {
	var idx localIndex
	data, err := m.readLocal(id, localIndexName)
	if err != nil {
		return idx, err
	}
	return idx, json.Unmarshal(data, &idx)
}

func (m *Manager) localDetail(id string) (ComicDetail, error) {
	idx, err := m.localIndex(id)
	if err != nil {
		return ComicDetail{}, err
	}
	d := idx.detail(id)
	m.putCachedDetail(d)
	return d, nil
}

func (m *Manager) localPages(id, chapterID string) ([]ComicPage, error) {
	idx, err := m.localIndex(id)
	if err != nil {
		return nil, err
	}
	n, err := strconv.Atoi(chapterID)
	if err != nil || n < 1 || n > len(idx.Chapters) {
		return nil, fmt.Errorf("comic: no local chapter %q", chapterID)
	}
	return idx.Chapters[n-1].Pages, nil
}

func (m *Manager) localImage(t ImageTicket) ([]byte, string, error) {
	data, err := m.readLocal(t.ComicID, t.ImageKey)
	if err != nil {
		return nil, "", err
	}
	return data, http.DetectContentType(data), nil
}

func readPage(rc io.ReadCloser) ([]byte, error) {
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, maxLocalPageBytes+1))
	if err == nil && len(data) > maxLocalPageBytes {
		err = errors.New("图片超过 64 MB")
	}
	return data, err
}

func comicPicture(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".webp", ".jpg", ".jpeg", ".png", ".gif", ".bmp":
		return !hiddenFile(name)
	}
	return false
}

// hiddenFile is what archivers and macOS leave beside the pictures.
func hiddenFile(name string) bool {
	return strings.HasPrefix(path.Base(name), ".") || strings.HasPrefix(name, "__MACOSX")
}

func coverPicture(name string) bool {
	base := path.Base(name)
	base = strings.ToLower(strings.TrimSuffix(base, path.Ext(base)))
	return base == "cover" || base == "封面"
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// naturalCompare orders names as a reader counts: 2 before 10, and 第二话
// before 第十话.
func naturalCompare(a, b string) int {
	x, y := strings.ToLower(a), strings.ToLower(b)
	afterOrdinal := false
	for x != "" && y != "" {
		nx, restX, okX := leadingNumber(x, afterOrdinal)
		ny, restY, okY := leadingNumber(y, afterOrdinal)
		if okX && okY {
			if c := cmp.Or(cmp.Compare(len(nx), len(ny)), strings.Compare(nx, ny)); c != 0 {
				return c
			}
			x, y, afterOrdinal = restX, restY, false
			continue
		}
		rx, sx := utf8.DecodeRuneInString(x)
		ry, sy := utf8.DecodeRuneInString(y)
		if rx != ry {
			return cmp.Compare(rx, ry)
		}
		afterOrdinal = rx == '第'
		x, y = x[sx:], y[sy:]
	}
	return cmp.Or(cmp.Compare(len(x), len(y)), strings.Compare(a, b))
}

// leadingNumber splits off the number s starts with, as digits without leading
// zeros. Chinese numerals count where ordinal says a number is due.
func leadingNumber(s string, ordinal bool) (digits, rest string, ok bool) {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	if n > 0 {
		return strings.TrimLeft(s[:n], "0"), s[n:], true
	}
	if !ordinal {
		return "", s, false
	}
	total, digit, end := 0, 0, 0
	for i, r := range s {
		if d := strings.IndexRune("零一二三四五六七八九", r); d >= 0 {
			digit = digit*10 + d/len("零") // 一二 reads 12, as 二〇 does 20
		} else if r == '〇' {
			digit *= 10
		} else if r == '两' {
			digit = 2
		} else if unit := map[rune]int{'十': 10, '百': 100, '千': 1000}[r]; unit > 0 {
			total += max(digit, 1) * unit
			digit = 0
		} else {
			break
		}
		if end = i + utf8.RuneLen(r); end > 64 {
			break
		}
	}
	if end == 0 {
		return "", s, false
	}
	return strings.TrimLeft(strconv.Itoa(total+digit), "0"), s[end:], true
}
