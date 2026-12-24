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
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"douyin/internal/atomicfile"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
)

const LocalTXTSourceID = "local-txt"
const txtChapterSize = 6000

var txtHeading = regexp.MustCompile(`(?i)^(?:第\s*[〇零一二三四五六七八九十百千万两壹贰叁肆伍陆柒捌玖拾\d０-９]+\s*[章节回卷部篇話话]|chapter\s+(?:\d+|[ivxlcdm]+)\b|序章|序言|楔子|引子|尾声|后记|番外|终章)`)

// The first line indexes byte ranges in the remaining UTF-8 text. This file
// survives cache eviction and a chapter read never loads the whole novel.
type txtIndex struct {
	Title    string
	Words    int64
	Chapters []txtSection
}
type txtSection struct {
	Title      string
	Start, End int
}

type localTXT string

func (s *Service) localBooks() localTXT {
	if s.store.path == "" {
		return ""
	}
	return localTXT(filepath.Join(filepath.Dir(s.store.path), "fanqie-books"))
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
	heading := ""
	flush := func(end int) {
		if size == 0 && heading == "" {
			return
		}
		if heading == "" {
			heading = fmt.Sprintf("第%d章", len(idx.Chapters)+1)
		}
		idx.Chapters = append(idx.Chapters, txtSection{heading, start, end})
		heading, size = "", 0
		start = end
	}
	pos := 0
	for line := range strings.SplitAfterSeq(text, "\n") {
		trimmed := strings.TrimSpace(line)
		n := utf8.RuneCountInString(trimmed)
		if n <= 80 && txtHeading.MatchString(trimmed) {
			flush(pos)
			heading = trimmed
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

func (s *Service) ImportTXT(name string, data []byte) (ShelfItem, error) {
	books := s.localBooks()
	if books == "" || !strings.EqualFold(filepath.Ext(name), ".txt") {
		return ShelfItem{}, ErrInvalidID
	}
	text, err := decodeTXT(data)
	if err != nil {
		return ShelfItem{}, err
	}
	title := strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(title+"\x00"+text)))
	idx := indexTXT(title, text)
	if idx.Words == 0 {
		return ShelfItem{}, errors.New("TXT 没有正文")
	}
	header, err := json.Marshal(idx)
	if err != nil {
		return ShelfItem{}, err
	}
	path := filepath.Join(string(books), id+".txt")
	if err = atomicfile.Write(path, append(append(header, '\n'), text...), 0600); err != nil {
		return ShelfItem{}, err
	}
	return s.AddToShelf(ShelfItem{SourceID: LocalTXTSourceID, BookID: id, Title: title, ChapterTotal: len(idx.Chapters)})
}

func (books localTXT) read(id string, order int) (txtIndex, string, error) {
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

func (books localTXT) BookDetail(_ context.Context, id string) (*BookDetail, error) {
	idx, _, err := books.read(id, 0)
	if err != nil {
		return nil, err
	}
	return &BookDetail{BookSummary: BookSummary{BookID: id, SourceID: LocalTXTSourceID, Title: idx.Title, ChapterCount: len(idx.Chapters), WordCount: idx.Words}}, nil
}

func (books localTXT) Directory(_ context.Context, id string) (*Directory, error) {
	idx, _, err := books.read(id, 0)
	if err != nil {
		return nil, err
	}
	dir := &Directory{BookID: id, SourceID: LocalTXTSourceID}
	for i, ch := range idx.Chapters {
		dir.Chapters = append(dir.Chapters, ChapterMeta{BookID: id, SourceID: LocalTXTSourceID, ItemID: strconv.Itoa(i + 1), Order: i + 1, Title: ch.Title})
	}
	return dir, nil
}

func (books localTXT) Chapter(_ context.Context, id, item string) (*ChapterContent, error) {
	order, err := strconv.Atoi(item)
	if err != nil || order < 1 {
		return nil, ErrInvalidID
	}
	idx, body, err := books.read(id, order)
	if err != nil {
		return nil, err
	}
	ch := &ChapterContent{BookID: id, SourceID: LocalTXTSourceID, BookName: idx.Title, ItemID: item, Order: order, Title: idx.Chapters[order-1].Title}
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
	return ch, nil
}
