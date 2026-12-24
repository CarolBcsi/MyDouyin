// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package epub

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
)

// Heading matches a line that names a chapter, 第十二章 or Chapter 12.
var Heading = regexp.MustCompile(`(?i)^(?:第\s*[〇零一二三四五六七八九十百千万两壹贰叁肆伍陆柒捌玖拾\d０-９]+\s*[章节回卷部篇話话]|chapter\s+(?:\d+|[ivxlcdm]+)\b|序章|序言|楔子|引子|尾声|后记|番外|终章)`)

// tocEntry is where a chapter starts: a document, or an element of it.
type tocEntry struct{ title, file, fragment string }

func (b *Book) navTOC(nav string) []tocEntry {
	text, err := b.readText(nav)
	if err != nil {
		return nil
	}
	doc, err := parseXHTML(text)
	if err != nil {
		return nil
	}
	var list, first *html.Node
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode || n.Data != "nav" {
			continue
		}
		if first == nil {
			first = n
		}
		if attr(n, "epub:type") == "toc" {
			list = n
			break
		}
	}
	if list == nil {
		list = first
	}
	if list == nil {
		return nil
	}
	var out []tocEntry
	for n := range list.Descendants() {
		if n.Type == html.ElementNode && n.Data == "a" && attr(n, "href") != "" {
			out = addTOC(out, nav, textOf(n), attr(n, "href"))
		}
	}
	return out
}

type navPoint struct {
	Label   string `xml:"navLabel>text"`
	Content struct {
		Src string `xml:"src,attr"`
	} `xml:"content"`
	Children []navPoint `xml:"navPoint"`
}

func (b *Book) ncxTOC(ncx string) []tocEntry {
	var doc struct {
		Points []navPoint `xml:"navMap>navPoint"`
	}
	if b.readXML(ncx, &doc) != nil {
		return nil
	}
	var out []tocEntry
	var walk func([]navPoint)
	walk = func(points []navPoint) {
		for _, p := range points {
			out = addTOC(out, ncx, p.Label, p.Content.Src)
			walk(p.Children)
		}
	}
	walk(doc.Points)
	return out
}

// addTOC appends an entry. A volume often links to its first chapter; the
// chapter, listed after it, takes the place.
func addTOC(toc []tocEntry, base, title, href string) []tocEntry {
	e := tocEntry{title: collapse(title)}
	e.file, e.fragment = resolve(base, href)
	if e.title == "" {
		return toc
	}
	if n := len(toc); n > 0 && toc[n-1].file == e.file && toc[n-1].fragment == e.fragment {
		toc[n-1] = e
		return toc
	}
	return append(toc, e)
}

// readChapters cuts the spine at the table of contents. A document the table
// leaves out starts a chapter when it opens with a heading, or when there is
// no table; otherwise it goes on with the chapter before it, as a long chapter
// split over several files does.
func (b *Book) readChapters(spine []string, toc []tocEntry) error {
	starts := map[string]map[string]string{} // file, fragment, title
	inSpine := make(map[string]bool, len(spine))
	for _, name := range spine {
		inSpine[name] = true
	}
	listed := false
	for _, e := range toc {
		if !inSpine[e.file] {
			continue
		}
		listed = true
		if starts[e.file] == nil {
			starts[e.file] = map[string]string{}
		}
		if _, ok := starts[e.file][e.fragment]; !ok {
			starts[e.file][e.fragment] = e.title
		}
	}
	reached := false // the table's first entry
	open := func(title string) {
		if n := len(b.Chapters); n > 0 && len(b.Chapters[n-1].Blocks) == 0 {
			b.Chapters = b.Chapters[:n-1]
		}
		if title == "" {
			title = fmt.Sprintf("第%d章", len(b.Chapters)+1)
			if listed && !reached {
				title = "卷首"
			}
		}
		b.Chapters = append(b.Chapters, Chapter{Title: title})
	}
	seen := make(map[string]bool, len(spine))
	for _, name := range spine {
		if seen[name] {
			continue
		}
		seen[name] = true
		text, err := b.readText(name)
		if err != nil {
			return err
		}
		doc, err := parseXHTML(text)
		if err != nil {
			return err
		}
		marks := starts[name]
		w := walker{file: name, marks: marks}
		w.walk(doc)
		w.flush()

		title, listedHere := marks[""]
		if !listedHere && len(marks) > 0 && w.found == 0 { // the table names elements the document lacks
			for _, e := range toc {
				if e.file == name {
					title, listedHere = e.title, true
					break
				}
			}
		}
		switch {
		case listedHere:
			reached = true
			open(title)
		case len(w.items) > 0 && w.items[0].mark:
		case !listed, len(b.Chapters) == 0, w.heading != "":
			open(w.heading)
		}
		for _, it := range w.items {
			if it.mark {
				reached = true
				open(marks[it.Text])
				continue
			}
			if it.Image != "" && b.files[it.Image] == nil {
				continue
			}
			last := &b.Chapters[len(b.Chapters)-1]
			last.Blocks = append(last.Blocks, it.Block)
		}
	}
	if n := len(b.Chapters); n > 0 && len(b.Chapters[n-1].Blocks) == 0 {
		b.Chapters = b.Chapters[:n-1]
	}
	return nil
}

// walker turns a document into blocks, with a mark, its Text the element's
// id, where the table of contents starts a chapter.
type walker struct {
	file    string
	marks   map[string]string
	items   []walkItem
	found   int
	heading string // the document's opening heading

	text   strings.Builder
	images []string // wait for the paragraph they stand in
	inHead bool     // within h1 to h6
}

type walkItem struct {
	Block
	mark bool
}

func (w *walker) flush() {
	if s := collapse(w.text.String()); s != "" {
		if (w.inHead || utf8.RuneCountInString(s) <= 40 && Heading.MatchString(s)) && w.heading == "" && !w.hasText() {
			w.heading = s
		}
		w.items = append(w.items, walkItem{Block: Block{Text: s}})
	}
	w.text.Reset()
	for _, name := range w.images {
		w.items = append(w.items, walkItem{Block: Block{Image: name}})
	}
	w.images = nil
}

func (w *walker) hasText() bool {
	for _, it := range w.items {
		if !it.mark && it.Text != "" {
			return true
		}
	}
	return false
}

func (w *walker) walk(n *html.Node) {
	switch n.Type {
	case html.TextNode:
		w.text.WriteString(n.Data)
		return
	case html.ElementNode:
	default:
		for c := range n.ChildNodes() {
			w.walk(c)
		}
		return
	}
	for _, id := range []string{attr(n, "id"), attr(n, "name")} {
		if _, ok := w.marks[id]; ok && id != "" {
			w.flush()
			w.items = append(w.items, walkItem{Block: Block{Text: id}, mark: true})
			w.found++
			break
		}
	}
	tag := n.Data[strings.IndexByte(n.Data, ':')+1:]
	switch tag {
	case "head", "script", "style", "template", "rt", "rp":
		return // rt and rp are the readings over ruby text
	case "br", "hr":
		w.flush()
		return
	case "img", "image":
		src := attr(n, "src")
		if src == "" {
			src = attr(n, "href")
		}
		if name, _ := resolve(w.file, src); src != "" && !strings.HasPrefix(src, "data:") {
			w.images = append(w.images, name)
		}
		return
	case "pre":
		for line := range strings.SplitSeq(textOf(n), "\n") {
			w.text.WriteString(line)
			w.flush()
		}
		return
	}
	block, head := blockTags[tag], len(tag) == 2 && tag[0] == 'h' && tag[1] >= '1' && tag[1] <= '6'
	if block || head {
		w.flush()
	}
	if head {
		w.inHead = true
	}
	for c := range n.ChildNodes() {
		w.walk(c)
	}
	if block || head {
		w.flush()
	}
	switch {
	case head:
		w.inHead = false
	case tag == "td", tag == "th":
		w.text.WriteByte(' ')
	}
}

var blockTags = map[string]bool{
	"address": true, "article": true, "aside": true, "blockquote": true, "body": true, "dd": true,
	"div": true, "dl": true, "dt": true, "figcaption": true, "figure": true, "footer": true,
	"header": true, "li": true, "main": true, "nav": true, "ol": true, "p": true, "section": true,
	"table": true, "tr": true, "ul": true,
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return strings.TrimSpace(a.Val)
		}
	}
	return ""
}

func textOf(n *html.Node) string {
	var sb strings.Builder
	for c := range n.Descendants() {
		if c.Type == html.TextNode {
			sb.WriteString(c.Data)
		}
	}
	return sb.String()
}

var (
	selfClosed = regexp.MustCompile(`<([a-zA-Z][\w:-]*)((?:\s[^<>]*)?)/>`)
	voidTag    = regexp.MustCompile(`(?i)^(?:area|base|br|col|embed|hr|img|input|link|meta|param|source|track|wbr)$`)
	xmlCharset = regexp.MustCompile(`^\s*<\?xml[^>]*encoding\s*=\s*["']([\w.:-]+)["']`)
)

// parseXHTML reads XHTML with the HTML parser, which forgives the mistakes
// books have. That parser ignores the slash of <title/>, and the rest of the
// document would be the title, so such elements are closed first.
func parseXHTML(text string) (*html.Node, error) {
	return html.Parse(strings.NewReader(selfClosed.ReplaceAllStringFunc(text, func(s string) string {
		m := selfClosed.FindStringSubmatch(s)
		if voidTag.MatchString(m[1]) {
			return s
		}
		return "<" + m[1] + m[2] + "></" + m[1] + ">"
	})))
}

// decodeText gives data as UTF-8: by its byte order mark, as it is, by the
// encoding it declares, or as GB18030.
func decodeText(data []byte) string {
	if bytes.HasPrefix(data, []byte{0xff, 0xfe}) || bytes.HasPrefix(data, []byte{0xfe, 0xff}) {
		if out, err := unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM).NewDecoder().Bytes(data); err == nil {
			return string(out)
		}
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if utf8.Valid(data) {
		return string(data)
	}
	if m := xmlCharset.FindSubmatch(data); m != nil {
		if enc, _ := charset.Lookup(string(m[1])); enc != nil {
			if out, err := enc.NewDecoder().Bytes(data); err == nil {
				return string(out)
			}
		}
	}
	out, err := simplifiedchinese.GB18030.NewDecoder().Bytes(data)
	if err != nil {
		return strings.ToValidUTF8(string(data), "\uFFFD")
	}
	return string(out)
}
