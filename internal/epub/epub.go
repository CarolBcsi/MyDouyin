// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

// Package epub reads EPUB 2 and 3 books as chapters of paragraphs and
// pictures, in reading order.
package epub

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"strings"
)

const (
	// MaxFileBytes bounds one file inside a book.
	MaxFileBytes = 64 << 20
	maxTextBytes = 256 << 20
)

var (
	ErrNotEPUB   = errors.New("不是有效的 EPUB 文件")
	ErrEncrypted = errors.New("这本 EPUB 有 DRM 加密，无法导入")
)

// Block is a paragraph, or a picture named by its path in the book.
type Block struct {
	Text  string
	Image string
}

// Chapter is one table of contents entry, or a spine document the table of
// contents leaves out.
type Chapter struct {
	Title  string
	Blocks []Block
}

// Book is an open EPUB; its reader must outlive ReadFile.
type Book struct {
	Title, Author string
	Cover         string // path of the cover picture, if any
	Chapters      []Chapter

	files     map[string]*zip.File
	textBytes int64
}

type opfPackage struct {
	Titles   []string `xml:"metadata>title"`
	Creators []string `xml:"metadata>creator"`
	Metas    []struct {
		Name    string `xml:"name,attr"`
		Content string `xml:"content,attr"`
	} `xml:"metadata>meta"`
	Items []opfItem `xml:"manifest>item"`
	Spine struct {
		TOC  string `xml:"toc,attr"`
		Refs []struct {
			IDRef string `xml:"idref,attr"`
		} `xml:"itemref"`
	} `xml:"spine"`
}

type opfItem struct {
	ID         string `xml:"id,attr"`
	Href       string `xml:"href,attr"`
	MediaType  string `xml:"media-type,attr"`
	Properties string `xml:"properties,attr"`
}

func (it opfItem) has(property string) bool {
	for p := range strings.FieldsSeq(it.Properties) {
		if p == property {
			return true
		}
	}
	return false
}

// Open reads the book's metadata, table of contents and text.
func Open(r io.ReaderAt, size int64) (*Book, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, ErrNotEPUB
	}
	b := &Book{files: make(map[string]*zip.File, len(zr.File))}
	for _, f := range zr.File {
		b.files[strings.TrimPrefix(path.Clean("/"+f.Name), "/")] = f
	}
	opfPath, err := b.opfPath()
	if err != nil {
		return nil, err
	}
	var opf opfPackage
	if err := b.readXML(opfPath, &opf); err != nil {
		return nil, fmt.Errorf("%w：%v", ErrNotEPUB, err)
	}
	b.Title, b.Author = joinText(opf.Titles[:min(1, len(opf.Titles))]), joinText(opf.Creators)

	items := make(map[string]opfItem, len(opf.Items))
	coverID, nav, ncx := "", "", ""
	for _, m := range opf.Metas {
		if m.Name == "cover" {
			coverID = m.Content
		}
	}
	for _, it := range opf.Items {
		it.Href, _ = resolve(opfPath, it.Href)
		items[it.ID] = it
		switch {
		case it.has("nav"):
			nav = it.Href
		case it.has("cover-image"):
			b.Cover = it.Href
		case it.ID == opf.Spine.TOC, ncx == "" && it.MediaType == "application/x-dtbncx+xml":
			ncx = it.Href
		}
	}
	if it, ok := items[coverID]; ok && b.Cover == "" && strings.HasPrefix(it.MediaType, "image/") {
		b.Cover = it.Href
	}

	var spine []string
	for _, ref := range opf.Spine.Refs {
		if it, ok := items[ref.IDRef]; ok && b.files[it.Href] != nil && it.Href != nav {
			spine = append(spine, it.Href)
		}
	}
	if len(spine) == 0 {
		return nil, fmt.Errorf("%w：没有正文", ErrNotEPUB)
	}
	if b.encrypted(spine) {
		return nil, ErrEncrypted
	}
	var toc []tocEntry
	if nav != "" {
		toc = b.navTOC(nav)
	}
	if len(toc) == 0 && ncx != "" {
		toc = b.ncxTOC(ncx)
	}
	return b, b.readChapters(spine, toc)
}

// ReadFile reads a file of the book, as Cover and Block.Image name it.
func (b *Book) ReadFile(name string) ([]byte, error) {
	f := b.files[name]
	if f == nil {
		return nil, fmt.Errorf("EPUB 里缺少 %s", name)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, MaxFileBytes+1))
	if err == nil && len(data) > MaxFileBytes {
		err = fmt.Errorf("EPUB 里的 %s 过大", name)
	}
	return data, err
}

func (b *Book) readText(name string) (string, error) {
	data, err := b.ReadFile(name)
	if err != nil {
		return "", err
	}
	if b.textBytes += int64(len(data)); b.textBytes > maxTextBytes {
		return "", errors.New("EPUB 正文过大")
	}
	return decodeText(data), nil
}

func (b *Book) readXML(name string, v any) error {
	text, err := b.readText(name)
	if err != nil {
		return err
	}
	d := xml.NewDecoder(strings.NewReader(text))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil } // decodeText made it UTF-8
	return d.Decode(v)
}

func (b *Book) opfPath() (string, error) {
	var container struct {
		Roots []struct {
			Path string `xml:"full-path,attr"`
		} `xml:"rootfiles>rootfile"`
	}
	if b.readXML("META-INF/container.xml", &container) == nil {
		for _, root := range container.Roots {
			if name, _ := resolve("", root.Path); b.files[name] != nil {
				return name, nil
			}
		}
	}
	return "", ErrNotEPUB
}

// encrypted reports whether a spine document is encrypted. Obfuscated fonts,
// which plain books have too, do not count.
func (b *Book) encrypted(spine []string) bool {
	var enc struct {
		Refs []struct {
			URI string `xml:"URI,attr"`
		} `xml:"EncryptedData>CipherData>CipherReference"`
	}
	if b.files["META-INF/encryption.xml"] == nil || b.readXML("META-INF/encryption.xml", &enc) != nil {
		return false
	}
	docs := make(map[string]bool, len(spine))
	for _, name := range spine {
		docs[name] = true
	}
	for _, ref := range enc.Refs {
		if name, _ := resolve("", ref.URI); docs[name] {
			return true
		}
	}
	return false
}

// resolve gives the path in the book of href as base links to it, and the
// fragment.
func resolve(base, href string) (name, fragment string) {
	href, fragment, _ = strings.Cut(strings.TrimSpace(href), "#")
	if p, err := url.PathUnescape(href); err == nil {
		href = p
	}
	if f, err := url.PathUnescape(fragment); err == nil {
		fragment = f
	}
	if href == "" {
		return base, fragment
	}
	if !strings.HasPrefix(href, "/") {
		href = path.Join("/", path.Dir(base), href)
	}
	return strings.TrimPrefix(path.Clean(href), "/"), fragment
}

func joinText(parts []string) string {
	var out []string
	for _, p := range parts {
		if p = collapse(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "、")
}

func collapse(s string) string { return strings.Join(strings.Fields(s), " ") }
