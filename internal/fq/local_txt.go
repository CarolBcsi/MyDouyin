// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package fq

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"douyin/internal/atomicfile"
	"douyin/internal/epub"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
)

// LocalSourceID marks the books imported from files, TXT and EPUB. Shelves
// saved before EPUB came have the name, so it stays.
const LocalSourceID = "local-txt"

const (
	txtChapterSize  = 6000
	epubChapterSize = 20000
	maxTXTBytes     = 64 << 20
	maxCoverBytes   = 12 << 20

	localCoverPrefix = "fanqie-local-cover:"
)

// The first line indexes byte ranges in the remaining UTF-8 text. This file
// survives cache eviction and a chapter read never loads the whole novel.
type txtIndex struct {
	Title    string
	Author   string `json:",omitempty"`
	Cover    bool   `json:",omitempty"` // id.cover holds it
	Words    int64
	Chapters []txtSection
}
type txtSection struct {
	Title      string
	Start, End int
}

type localBooks string

func (s *Service) localBooks() localBooks {
	if s.store.path == "" {
		return ""
	}
	return localBooks(filepath.Join(filepath.Dir(s.store.path), "fanqie-books"))
}

func decodeTXT(data []byte) (string, error) {
	var err error
	switch {
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}), bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		data, err = unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM).NewDecoder().Bytes(data)
	case utf8.Valid(data):
		data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	default:
		data, err = simplifiedchinese.GB18030.NewDecoder().Bytes(data)
		if bytes.Contains(data, []byte("\uFFFD")) {
			return "", errors.New("无法识别 TXT 编码")
		}
	}
	if err != nil {
		return "", err
	}
	if bytes.IndexByte(data, 0) >= 0 || len(bytes.TrimSpace(data)) == 0 {
		return "", errors.New("请选择非空的 TXT 文本文件")
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	return strings.ReplaceAll(text, "\r", "\n"), nil
}

func indexTXT(title, text string) txtIndex {
	idx := txtIndex{Title: title}
	start, size := 0, 0
	heading, part := "", 1
	flush := func(end int) {
		if size == 0 && (heading == "" || part > 1) {
			return
		}
		title := partTitle(heading, part)
		if heading == "" {
			title = fmt.Sprintf("第%d章", len(idx.Chapters)+1)
		}
		idx.Chapters = append(idx.Chapters, txtSection{title, start, end})
		size = 0
		part++
		start = end
	}
	pos := 0
	for line := range strings.SplitAfterSeq(text, "\n") {
		trimmed := strings.TrimSpace(line)
		n := utf8.RuneCountInString(trimmed)
		if n <= 80 && epub.Heading.MatchString(trimmed) {
			flush(pos)
			heading, part = trimmed, 1
			start = pos + len(line)
		} else if n > 0 {
			if size > 0 && size+n > txtChapterSize {
				flush(pos)
			}
			idx.Words += int64(n)
			lineStart := pos + strings.Index(line, trimmed)
			for i := range trimmed {
				if size == txtChapterSize {
					flush(lineStart + i)
				}
				size++
			}
		}
		pos += len(line)
	}
	flush(len(text))
	return idx
}

// partTitle names the parts a chapter too long for one page is cut into.
func partTitle(title string, part int) string {
	if part > 1 {
		return fmt.Sprintf("%s（%d）", title, part)
	}
	return title
}

// indexEPUB lays the book's text out as a TXT file has it: a paragraph a
// line, headings left to the index.
func indexEPUB(book *epub.Book) (txtIndex, string) {
	idx := txtIndex{Title: book.Title, Author: book.Author}
	var text strings.Builder
	for _, ch := range book.Chapters {
		start, size, part, first := text.Len(), 0, 1, true
		flush := func() {
			if size > 0 {
				idx.Chapters = append(idx.Chapters, txtSection{partTitle(ch.Title, part), start, text.Len()})
				idx.Words += int64(size)
				start, size = text.Len(), 0
				part++
			}
		}
		for _, bl := range ch.Blocks {
			if bl.Text == "" || first && strings.Join(strings.Fields(bl.Text), "") == strings.Join(strings.Fields(ch.Title), "") {
				continue
			}
			first = false
			n := utf8.RuneCountInString(bl.Text)
			if size+n > epubChapterSize {
				flush()
			}
			size += n
			text.WriteString(bl.Text)
			text.WriteByte('\n')
		}
		flush()
	}
	return idx, text.String()
}

// ImportLocalBook copies the .txt or .epub book at path onto the shelf, name
// being the file name the user knows it by. The file is not needed again.
func (s *Service) ImportLocalBook(path, name string) (ShelfItem, error) {
	books := s.localBooks()
	if books == "" {
		return ShelfItem{}, ErrInvalidID
	}
	f, err := os.Open(path)
	if err != nil {
		return ShelfItem{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return ShelfItem{}, err
	}
	name = filepath.Base(name)
	fileTitle := strings.TrimSuffix(name, filepath.Ext(name))
	var (
		idx   txtIndex
		text  string
		cover []byte
	)
	switch strings.ToLower(filepath.Ext(name)) {
	case ".txt":
		if st.Size() > maxTXTBytes {
			return ShelfItem{}, errors.New("TXT 文件超过 64 MB")
		}
		data, err := io.ReadAll(f)
		if err != nil {
			return ShelfItem{}, err
		}
		if text, err = decodeTXT(data); err != nil {
			return ShelfItem{}, err
		}
		if idx = indexTXT(fileTitle, text); idx.Words == 0 {
			return ShelfItem{}, errors.New("TXT 没有正文")
		}
	case ".epub":
		book, err := epub.Open(f, st.Size())
		if err != nil {
			return ShelfItem{}, err
		}
		if idx, text = indexEPUB(book); idx.Words == 0 {
			return ShelfItem{}, errors.New("这本 EPUB 没有文字，如果是漫画请在漫画里导入")
		}
		if idx.Title == "" {
			idx.Title = fileTitle
		}
		if book.Cover != "" {
			data, err := book.ReadFile(book.Cover)
			if err == nil && len(data) <= maxCoverBytes && strings.HasPrefix(http.DetectContentType(data), "image/") {
				cover, idx.Cover = data, true
			}
		}
	default:
		return ShelfItem{}, errors.New("只支持 .txt 和 .epub 文件")
	}

	id := fmt.Sprintf("%x", sha256.Sum256([]byte(idx.Title+"\x00"+text)))
	if idx.Cover {
		if err := atomicfile.Write(filepath.Join(string(books), id+".cover"), cover, 0600); err != nil {
			return ShelfItem{}, err
		}
	}
	header, err := json.Marshal(idx)
	if err != nil {
		return ShelfItem{}, err
	}
	if err = atomicfile.Write(filepath.Join(string(books), id+".txt"), append(append(header, '\n'), text...), 0600); err != nil {
		return ShelfItem{}, err
	}
	return s.AddToShelf(ShelfItem{SourceID: LocalSourceID, BookID: id, Title: idx.Title, Author: idx.Author, CoverURL: idx.coverURL(id), ChapterTotal: len(idx.Chapters)})
}

func (idx txtIndex) coverURL(id string) string {
	if !idx.Cover {
		return ""
	}
	return localCoverPrefix + id
}

// IsLocalCover reports whether LocalCover has the picture at rawURL.
func IsLocalCover(rawURL string) bool { return strings.HasPrefix(rawURL, localCoverPrefix) }

// LocalCover reads the cover a local book's CoverURL names; ok is false for
// any other URL.
func (s *Service) LocalCover(rawURL string) (data []byte, ok bool, err error) {
	id, ok := strings.CutPrefix(rawURL, localCoverPrefix)
	if !ok {
		return nil, false, nil
	}
	books := s.localBooks()
	if books == "" || len(id) != 64 || !isSafeToken(id) {
		return nil, true, ErrInvalidID
	}
	data, err = os.ReadFile(filepath.Join(string(books), id+".cover"))
	return data, true, err
}

// onDevice leaves out the local books whose text is on another device: the
// shelf syncs, the files do not.
func (s *Service) onDevice(items []ShelfItem) []ShelfItem {
	books := s.localBooks()
	return slices.DeleteFunc(items, func(it ShelfItem) bool {
		if it.SourceID != LocalSourceID {
			return false
		}
		_, err := os.Stat(filepath.Join(string(books), it.BookID+".txt"))
		return books == "" || err != nil
	})
}

func (books localBooks) read(id string, order int) (txtIndex, string, error) {
	var idx txtIndex
	if books == "" || len(id) != 64 || !isSafeToken(id) {
		return idx, "", ErrInvalidID
	}
	f, err := os.Open(filepath.Join(string(books), id+".txt"))
	if err != nil {
		return idx, "", err
	}
	defer f.Close()
	header, err := bufio.NewReader(f).ReadBytes('\n')
	if err != nil {
		return idx, "", err
	}
	if err = json.Unmarshal(header, &idx); err != nil {
		return idx, "", err
	}
	if order == 0 {
		return idx, "", nil
	}
	if order < 1 || order > len(idx.Chapters) {
		return idx, "", ErrNotFound
	}
	ch := idx.Chapters[order-1]
	body, err := io.ReadAll(io.NewSectionReader(f, int64(len(header)+ch.Start), int64(ch.End-ch.Start)))
	return idx, string(body), err
}

func (books localBooks) BookDetail(_ context.Context, id string) (*BookDetail, error) {
	idx, _, err := books.read(id, 0)
	if err != nil {
		return nil, err
	}
	return &BookDetail{BookSummary: BookSummary{BookID: id, SourceID: LocalSourceID, Title: idx.Title, Author: idx.Author, CoverURL: idx.coverURL(id), CreationStatus: "已完结", ChapterCount: len(idx.Chapters), WordCount: idx.Words}}, nil
}

func (books localBooks) Directory(_ context.Context, id string) (*Directory, error) {
	idx, _, err := books.read(id, 0)
	if err != nil {
		return nil, err
	}
	dir := &Directory{BookID: id, SourceID: LocalSourceID, CreationStatus: "已完结"}
	for i, ch := range idx.Chapters {
		dir.Chapters = append(dir.Chapters, ChapterMeta{BookID: id, SourceID: LocalSourceID, ItemID: strconv.Itoa(i + 1), Order: i + 1, Title: ch.Title})
	}
	return dir, nil
}

func (books localBooks) Chapter(_ context.Context, id, item string) (*ChapterContent, error) {
	order, err := strconv.Atoi(item)
	if err != nil || order < 1 {
		return nil, ErrInvalidID
	}
	idx, body, err := books.read(id, order)
	if err != nil {
		return nil, err
	}
	ch := &ChapterContent{BookID: id, SourceID: LocalSourceID, BookName: idx.Title, ItemID: item, Order: order, Title: idx.Chapters[order-1].Title}
	if order > 1 {
		ch.PrevItemID = strconv.Itoa(order - 1)
	}
	if order < len(idx.Chapters) {
		ch.NextItemID = strconv.Itoa(order + 1)
	}
	for line := range strings.SplitSeq(body, "\n") {
		if p := strings.TrimSpace(line); p != "" {
			ch.Paragraphs = append(ch.Paragraphs, p)
		}
	}
	if len(ch.Paragraphs) == 0 { // a volume heading right before a chapter's
		ch.Paragraphs = []string{ch.Title}
	}
	return ch, nil
}
