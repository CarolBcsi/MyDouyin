// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package fq

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"douyin/internal/netproxy"
)

// SourceClient executes declarative BookSource rules with strict SSRF protection,
// per-host QPS limiting, bounded 4 MiB responses, and mandatory HTML sanitization.
type SourceClient struct {
	limiter          *HostLimiter
	userAgent        string
	now              func() time.Time
	publicClient     *http.Client
	localClient      *http.Client
	allowLocalImport bool // internal test hook only; production always blocks local/private URLs
}

// NewSourceClient creates a SourceClient with separate HTTP transports for public
// sources (private/loopback/link-local blocked at DNS+dial time) and explicitly
// local-allowed sources (link-local/metadata still blocked).
func NewSourceClient(limiter *HostLimiter, userAgent string, now func() time.Time) *SourceClient {
	if userAgent == "" {
		userAgent = defaultUserAgent
	}
	if now == nil {
		now = time.Now
	}
	return &SourceClient{
		limiter:      limiter,
		userAgent:    userAgent,
		now:          now,
		publicClient: buildGuardedSourceHTTPClient(false, userAgent),
		localClient:  buildGuardedSourceHTTPClient(true, userAgent),
	}
}

func buildGuardedSourceHTTPClient(allowLocal bool, userAgent string) *http.Client {
	tr := netproxy.NewTransport(nil)
	tr.DialContext = newGuardedDialContext(func(ip netip.Addr) bool {
		return isSourceIPAllowed(ip, allowLocal)
	})
	return &http.Client{
		Transport: tr,
		Timeout:   time.Minute, // a page the site of #1482 has not cached takes it up to 30 s
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxHTTPRedirects {
				return fmt.Errorf("fq: too many redirects")
			}
			if len(via) > 0 && isHTTPSDowngrade(via[len(via)-1].URL, req.URL) {
				return fmt.Errorf("%w: refused HTTPS to HTTP redirect", ErrInvalidURL)
			}
			if _, err := validateSourceURL(req.URL.String(), allowLocal); err != nil {
				return err
			}
			if len(via) > 0 && !allSameOrigin(via, req.URL) {
				clear(req.Header)
				if userAgent != "" {
					req.Header.Set("User-Agent", userAgent)
				}
			}
			return nil
		},
	}
}

// CloseIdleConnections releases pooled sockets for both source transports.
func (sc *SourceClient) CloseIdleConnections() {
	if sc == nil {
		return
	}
	if sc.publicClient != nil {
		sc.publicClient.CloseIdleConnections()
	}
	if sc.localClient != nil {
		sc.localClient.CloseIdleConnections()
	}
}

// FetchSourceJSON downloads a declarative MyFanqie book source JSON document
// from rawURL using the SSRF-guarded public HTTP client (loopback/LAN/metadata
// blocked at validation and DNS+dial time, HTTPS downgrades refused, redirects
// capped, per-host rate limited, response bounded to 4 MiB).
func (sc *SourceClient) FetchSourceJSON(ctx context.Context, rawURL string) ([]byte, error) {
	target := strings.TrimSpace(rawURL)
	if target == "" {
		return nil, &SourceImportError{Kind: SourceErrURL, Index: -1, Field: "url", Reason: "required", Sentinel: ErrInvalidURL}
	}
	allowLocal := sc != nil && sc.allowLocalImport
	if _, err := validateSourceURL(target, allowLocal); err != nil {
		return nil, wrapSourceURLFetchError(err)
	}
	var (
		client  *http.Client
		limiter *HostLimiter
		ua      = defaultUserAgent
	)
	if sc != nil {
		limiter = sc.limiter
		if sc.userAgent != "" {
			ua = sc.userAgent
		}
		if allowLocal {
			client = sc.localClient
		} else {
			client = sc.publicClient
		}
	}
	if client == nil {
		client = buildGuardedSourceHTTPClient(allowLocal, ua)
		defer client.CloseIdleConnections()
	}
	resp, body, err := DoWithRetry(ctx, client, limiter, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", ua)
		req.Header.Set("Accept", "application/json, text/plain;q=0.9, */*;q=0.1")
		return req, nil
	}, maxSourceBytes)
	if err != nil {
		return nil, wrapSourceURLFetchError(err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fq: fetch source URL HTTP %d", resp.StatusCode)
	}
	return body, nil
}

func wrapSourceURLFetchError(err error) error {
	if errors.Is(err, ErrSSRFBlocked) {
		reason := strings.TrimSpace(strings.TrimPrefix(err.Error(), ErrSSRFBlocked.Error()+": "))
		return &SourceImportError{Kind: SourceErrSSRF, Index: -1, Field: "url", Reason: reason, Sentinel: ErrSSRFBlocked, Cause: err}
	}
	if errors.Is(err, ErrInvalidURL) {
		reason := strings.TrimSpace(strings.TrimPrefix(err.Error(), ErrInvalidURL.Error()+": "))
		if strings.Contains(reason, "refused HTTPS to HTTP redirect") {
			reason = "refused HTTPS to HTTP redirect"
		}
		return &SourceImportError{Kind: SourceErrURL, Index: -1, Field: "url", Reason: reason, Sentinel: ErrInvalidURL, Cause: err}
	}
	if errors.Is(err, ErrPayloadTooLarge) {
		return &SourceImportError{
			Kind:     SourceErrLimit,
			Index:    -1,
			Field:    "size",
			Limit:    maxSourceBytes,
			Reason:   fmt.Sprintf("exceeds %d MiB limit", maxSourceBytes>>20),
			Sentinel: ErrPayloadTooLarge,
			Cause:    err,
		}
	}
	return err
}

func (sc *SourceClient) fetch(ctx context.Context, src BookSource, rawURL string) ([]byte, error) {
	resolved, err := resolveSourceURL(src.BaseURL, rawURL)
	if err != nil {
		return nil, err
	}
	if _, err := validateSourceURL(resolved, src.AllowLocal); err != nil {
		return nil, err
	}
	client := sc.publicClient
	if src.AllowLocal {
		client = sc.localClient
	}
	resp, body, err := DoWithRetry(ctx, client, sc.limiter, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, resolved, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", sc.userAgent)
		for k, v := range src.Headers {
			if !strings.EqualFold(k, "host") {
				req.Header.Set(k, v)
			}
		}
		return req, nil
	}, maxSourceBytes)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fq: source %s HTTP %d", src.ID, resp.StatusCode)
	}
	return body, nil
}

func resolveSourceURL(baseURL, target string) (string, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return "", ErrInvalidURL
	}
	base, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || base.Host == "" {
		return "", ErrInvalidURL
	}
	ref, err := url.Parse(target)
	if err != nil {
		return "", ErrInvalidURL
	}
	return base.ResolveReference(ref).String(), nil
}

func decodeJSONWithNumbers(body []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var root any
	if err := dec.Decode(&root); err != nil {
		return nil, err
	}
	return root, nil
}

// Search executes src's declarative search rule.
func (sc *SourceClient) Search(ctx context.Context, src BookSource, query string, page int) (*SearchResult, error) {
	src = normalizeBookSource(src)
	if err := ValidateBookSource(src); err != nil {
		return nil, err
	}
	if !src.Enabled {
		return nil, fmt.Errorf("%w: source %s disabled", ErrInvalidSource, src.ID)
	}
	if strings.TrimSpace(src.SearchURL) == "" {
		return nil, fmt.Errorf("%w: source %s has no search_url", ErrInvalidSource, src.ID)
	}
	if page <= 0 {
		page = 1
	}
	target := expandTemplateURL(src.SearchURL, map[string]string{
		"query": query,
		"page":  strconv.Itoa(page),
	})
	body, err := sc.fetch(ctx, src, target)
	if err != nil {
		return nil, err
	}

	var items []BookSummary
	hasMore := false
	switch normalizeRuleMode(src.SearchMode) {
	case RuleModeJSON:
		root, err := decodeJSONWithNumbers(body)
		if err != nil {
			return nil, fmt.Errorf("fq: source %s search json: %w", src.ID, err)
		}
		if src.Search.HasMore != "" {
			hasMore = jsonValueBool(evalJSONPath(root, src.Search.HasMore))
		}
		listVal := evalJSONPath(root, src.Search.List)
		rows, ok := listVal.([]any)
		if !ok {
			return &SearchResult{SourceName: src.ID}, nil
		}
		items = make([]BookSummary, 0, len(rows))
		for _, row := range rows {
			id := strings.TrimSpace(evalJSONString(row, src.Search.BookID))
			title := StripHTMLText(evalJSONString(row, src.Search.Title))
			if id == "" || title == "" {
				continue
			}
			items = append(items, BookSummary{
				BookID:   id,
				SourceID: src.ID,
				Title:    title,
				Author:   StripHTMLText(evalJSONString(row, src.Search.Author)),
				Abstract: StripHTMLText(evalJSONString(row, src.Search.Abstract)),
				Category: StripHTMLText(evalJSONString(row, src.Search.Category)),
				CoverURL: maybeResolveURL(src.BaseURL, evalJSONString(row, src.Search.CoverURL)),
				PageURL:  maybeResolveURL(src.BaseURL, evalJSONString(row, src.Search.PageURL)),
				Score:    strings.TrimSpace(evalJSONString(row, src.Search.Score)),
			})
		}

	case RuleModeRegex:
		listRe, err := compileOptionalRegex(src.Search.List)
		if err != nil {
			return nil, err
		}
		hasMoreRe, err := compileOptionalRegex(src.Search.HasMore)
		if err != nil {
			return nil, err
		}
		bookIDRe, err := compileOptionalRegex(src.Search.BookID)
		if err != nil {
			return nil, err
		}
		titleRe, err := compileOptionalRegex(src.Search.Title)
		if err != nil {
			return nil, err
		}
		authorRe, err := compileOptionalRegex(src.Search.Author)
		if err != nil {
			return nil, err
		}
		abstractRe, err := compileOptionalRegex(src.Search.Abstract)
		if err != nil {
			return nil, err
		}
		categoryRe, err := compileOptionalRegex(src.Search.Category)
		if err != nil {
			return nil, err
		}
		coverRe, err := compileOptionalRegex(src.Search.CoverURL)
		if err != nil {
			return nil, err
		}
		pageRe, err := compileOptionalRegex(src.Search.PageURL)
		if err != nil {
			return nil, err
		}
		scoreRe, err := compileOptionalRegex(src.Search.Score)
		if err != nil {
			return nil, err
		}
		text := string(body)
		blocks := []string{text}
		if listRe != nil {
			blocks = matchRegexAll(listRe, text)
		}
		if hasMoreRe != nil {
			hasMore = matchRegexFirst(hasMoreRe, text) != ""
		}
		items = make([]BookSummary, 0, len(blocks))
		for _, blk := range blocks {
			id := strings.TrimSpace(matchRegexFirst(bookIDRe, blk))
			title := StripHTMLText(matchRegexFirst(titleRe, blk))
			if id == "" || title == "" {
				continue
			}
			items = append(items, BookSummary{
				BookID:   id,
				SourceID: src.ID,
				Title:    title,
				Author:   StripHTMLText(matchRegexFirst(authorRe, blk)),
				Abstract: StripHTMLText(matchRegexFirst(abstractRe, blk)),
				Category: StripHTMLText(matchRegexFirst(categoryRe, blk)),
				CoverURL: maybeResolveURL(src.BaseURL, matchRegexFirst(coverRe, blk)),
				PageURL:  maybeResolveURL(src.BaseURL, matchRegexFirst(pageRe, blk)),
				Score:    strings.TrimSpace(matchRegexFirst(scoreRe, blk)),
			})
		}
	default:
		return nil, fmt.Errorf("%w: unsupported search_mode %q", ErrInvalidSource, src.SearchMode)
	}

	return &SearchResult{
		Items:      items,
		Offset:     page,
		Cursor:     strconv.Itoa(page + 1),
		HasMore:    hasMore,
		SourceName: src.ID,
	}, nil
}

// BookDetail executes src's declarative detail rule.
func (sc *SourceClient) BookDetail(ctx context.Context, src BookSource, bookID string) (*BookDetail, error) {
	src = normalizeBookSource(src)
	if err := ValidateBookSource(src); err != nil {
		return nil, err
	}
	if !src.Enabled {
		return nil, fmt.Errorf("%w: source %s disabled", ErrInvalidSource, src.ID)
	}
	if src.Detail == nil {
		return nil, fmt.Errorf("%w: source %s has no detail rule", ErrInvalidSource, src.ID)
	}
	target := expandTemplateURL(src.Detail.URL, map[string]string{"book_id": bookID})
	body, err := sc.fetch(ctx, src, target)
	if err != nil {
		return nil, err
	}
	d := &BookDetail{
		BookSummary: BookSummary{
			BookID:   bookID,
			SourceID: src.ID,
			PageURL:  maybeResolveURL(src.BaseURL, target),
		},
		SourceName: src.ID,
	}
	switch normalizeRuleMode(src.Detail.Mode) {
	case RuleModeJSON:
		root, err := decodeJSONWithNumbers(body)
		if err != nil {
			return nil, fmt.Errorf("fq: source %s detail json: %w", src.ID, err)
		}
		d.Title = StripHTMLText(evalJSONString(root, src.Detail.Title))
		d.Author = StripHTMLText(evalJSONString(root, src.Detail.Author))
		d.Abstract = StripHTMLText(evalJSONString(root, src.Detail.Abstract))
		d.Category = StripHTMLText(evalJSONString(root, src.Detail.Category))
		d.CoverURL = maybeResolveURL(src.BaseURL, evalJSONString(root, src.Detail.CoverURL))
		d.Status = StripHTMLText(evalJSONString(root, src.Detail.Status))
		d.LastChapterTitle = StripHTMLText(evalJSONString(root, src.Detail.LastChapterTitle))
		if wc, err := strconv.ParseInt(strings.TrimSpace(evalJSONString(root, src.Detail.WordCount)), 10, 64); err == nil {
			d.WordCount = wc
		}
	case RuleModeRegex:
		regs, err := compileRegexSlice(
			src.Detail.Title,
			src.Detail.Author,
			src.Detail.Abstract,
			src.Detail.Category,
			src.Detail.CoverURL,
			src.Detail.Status,
			src.Detail.LastChapterTitle,
			src.Detail.WordCount,
		)
		if err != nil {
			return nil, err
		}
		text := string(body)
		d.Title = StripHTMLText(matchRegexFirst(regs[0], text))
		d.Author = StripHTMLText(matchRegexFirst(regs[1], text))
		d.Abstract = StripHTMLText(matchRegexFirst(regs[2], text))
		d.Category = StripHTMLText(matchRegexFirst(regs[3], text))
		d.CoverURL = maybeResolveURL(src.BaseURL, matchRegexFirst(regs[4], text))
		d.Status = StripHTMLText(matchRegexFirst(regs[5], text))
		d.LastChapterTitle = StripHTMLText(matchRegexFirst(regs[6], text))
		if wc, err := strconv.ParseInt(strings.TrimSpace(matchRegexFirst(regs[7], text)), 10, 64); err == nil {
			d.WordCount = wc
		}
	default:
		return nil, fmt.Errorf("%w: unsupported detail.mode %q", ErrInvalidSource, src.Detail.Mode)
	}
	return d, nil
}

// maxDirectoryPages bounds the pages of one directory, and directoryFetchers
// how many of them are asked for at a time.
const (
	maxDirectoryPages = 200
	directoryFetchers = 6
)

// Directory executes src's declarative directory rule on every page the
// directory has. Pages numbered index_2.html, index_3.html are read side by
// side: the reporter's site of #1482 takes 10 to 30 s over one, and a long
// book has a dozen.
func (sc *SourceClient) Directory(ctx context.Context, src BookSource, bookID string) (*Directory, error) {
	src = normalizeBookSource(src)
	if err := ValidateBookSource(src); err != nil {
		return nil, err
	}
	if !src.Enabled {
		return nil, fmt.Errorf("%w: source %s disabled", ErrInvalidSource, src.ID)
	}
	if src.Directory == nil {
		return nil, fmt.Errorf("%w: source %s has no directory rule", ErrInvalidSource, src.ID)
	}
	first, err := resolveSourceURL(src.BaseURL, expandTemplateURL(src.Directory.URL, map[string]string{"book_id": bookID}))
	if err != nil {
		return nil, err
	}
	page, err := sc.directoryPage(ctx, src, bookID, first, first, 1)
	if err != nil {
		return nil, err
	}
	chapters := page.chapters
	if page.last > 1 {
		for read, last := 1, page.last; read < last; {
			if last > maxDirectoryPages {
				return nil, errTooManyDirectoryPages(src.ID, bookID)
			}
			pages, err := sc.numberedDirectoryPages(ctx, src, bookID, first, read+1, last)
			if err != nil {
				return nil, err
			}
			read = last
			for _, p := range pages {
				chapters = append(chapters, p.chapters...)
				last = max(last, p.last) // the first page may link to the next few alone
			}
		}
	} else if chapters, err = sc.followDirectoryPages(ctx, src, bookID, first, page); err != nil {
		return nil, err
	}

	chapters = dropRepeatedChapters(chapters)
	allIDs := make([]string, len(chapters))
	for i := range chapters {
		chapters[i].Order, chapters[i].RealOrder = i+1, i+1
		allIDs[i] = chapters[i].ItemID
	}
	return &Directory{
		BookID:     bookID,
		SourceID:   src.ID,
		AllItemIDs: allIDs,
		Chapters:   chapters,
		FetchedAt:  sc.now().UTC(),
		SourceName: src.ID,
		Format:     sourcePagesFormat,
	}, nil
}

func errTooManyDirectoryPages(srcID, bookID string) error {
	return fmt.Errorf("fq: source %s directory of %s has more than %d pages", srcID, bookID, maxDirectoryPages)
}

// directoryPage is what one page of a directory holds. next is the URL of the
// page after it, and last the highest page it links to by number; "" and 0
// for none.
type directoryPage struct {
	chapters []ChapterMeta
	next     string
	last     int
}

// directoryPage reads page n, at pageURL, of the directory that starts at first.
func (sc *SourceClient) directoryPage(ctx context.Context, src BookSource, bookID, first, pageURL string, n int) (directoryPage, error) {
	body, err := sc.fetch(ctx, src, pageURL)
	if errors.Is(err, ErrNotFound) && n > 1 {
		// The book is there: not found would tell the reader it is not.
		return directoryPage{}, fmt.Errorf("fq: source %s directory of %s: page %d is missing", src.ID, bookID, n)
	}
	if err != nil {
		return directoryPage{}, err
	}
	chapters, next, err := parseDirectoryPage(src, bookID, body)
	if err != nil {
		return directoryPage{}, err
	}
	page := directoryPage{chapters: chapters}
	switch {
	case next != "":
		if page.next, err = nextSourcePage(pageURL, next); err != nil {
			return directoryPage{}, fmt.Errorf("fq: source %s directory.next_page: %w", src.ID, err)
		}
	case src.Directory.NextPage == "" && src.Directory.Mode == RuleModeRegex:
		page.last = lastNumberedPage(body, first, chapterURLs(src, bookID, chapters))
		if m := nextPageLinkRe.FindSubmatch(body); m != nil {
			// A script or another site under 下一页 is not a page to read.
			page.next, _ = nextSourcePage(pageURL, string(m[1]))
		}
	}
	return page, nil
}

// numberedDirectoryPages reads pages from to last of the directory that
// starts at first, in their order. One that cannot be read fails them all:
// without it the book would have a gap with nothing to say so.
func (sc *SourceClient) numberedDirectoryPages(ctx context.Context, src BookSource, bookID, first string, from, last int) ([]directoryPage, error) {
	u, err := url.Parse(first)
	if err != nil {
		return nil, ErrInvalidURL
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	pages := make([]directoryPage, last-from+1)
	slots := make(chan struct{}, directoryFetchers)
	var wg sync.WaitGroup
	for i := range pages {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			if ctx.Err() != nil {
				return
			}
			page, err := sc.directoryPage(ctx, src, bookID, first, numberedPage(u, from+i), from+i)
			if err != nil {
				cancel(err)
				return
			}
			pages[i] = page
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	return pages, nil
}

// followDirectoryPages reads the pages after page, the one at first, each
// linked from the one before. A page read already, or with no chapter not
// seen before, ends the walk.
func (sc *SourceClient) followDirectoryPages(ctx context.Context, src BookSource, bookID, first string, page directoryPage) ([]ChapterMeta, error) {
	var chapters []ChapterMeta
	read, known := map[string]bool{first: true}, map[string]bool{}
	for {
		before := len(known)
		for _, ch := range page.chapters {
			known[ch.ItemID] = true
		}
		if len(known) == before {
			return chapters, nil
		}
		chapters = append(chapters, page.chapters...)
		if page.next == "" || read[page.next] {
			return chapters, nil
		}
		if len(read) == maxDirectoryPages {
			return nil, errTooManyDirectoryPages(src.ID, bookID)
		}
		read[page.next] = true
		var err error
		if page, err = sc.directoryPage(ctx, src, bookID, first, page.next, len(read)); err != nil {
			return nil, err
		}
	}
}

// chapterURLs is where src finds chapters.
func chapterURLs(src BookSource, bookID string, chapters []ChapterMeta) map[string]bool {
	urls := make(map[string]bool, 2*len(chapters))
	for _, ch := range chapters {
		urls[ch.URL] = true
		if src.Chapter != nil {
			urls[maybeResolveURL(src.BaseURL, expandTemplateURL(src.Chapter.URL, map[string]string{"book_id": bookID, "item_id": ch.ItemID}))] = true
		}
	}
	return urls
}

// dropRepeatedChapters keeps each chapter where it comes last: sites put the
// newest dozen above the list, on every page of it.
func dropRepeatedChapters(chapters []ChapterMeta) []ChapterMeta {
	last := make(map[string]int, len(chapters))
	for i, ch := range chapters {
		last[ch.ItemID] = i
	}
	out := make([]ChapterMeta, 0, len(last))
	for i, ch := range chapters {
		if last[ch.ItemID] == i {
			out = append(out, ch)
		}
	}
	return out
}

// parseDirectoryPage applies src's directory rule to one page of a directory,
// and returns what next_page found on it.
func parseDirectoryPage(src BookSource, bookID string, body []byte) (chapters []ChapterMeta, next string, err error) {
	add := func(id, title, volume, chapterURL string) {
		id, title = strings.TrimSpace(id), StripHTMLText(title)
		if id == "" || title == "" {
			return
		}
		chapters = append(chapters, ChapterMeta{
			ItemID:     id,
			BookID:     bookID,
			SourceID:   src.ID,
			Title:      title,
			VolumeName: StripHTMLText(volume),
			URL:        maybeResolveURL(src.BaseURL, chapterURL),
		})
	}
	rule := src.Directory
	switch rule.Mode {
	case RuleModeJSON:
		root, err := decodeJSONWithNumbers(body)
		if err != nil {
			return nil, "", fmt.Errorf("fq: source %s directory json: %w", src.ID, err)
		}
		rows, _ := evalJSONPath(root, rule.List).([]any)
		for _, row := range rows {
			add(evalJSONString(row, rule.ItemID), evalJSONString(row, rule.Title), evalJSONString(row, rule.VolumeName), evalJSONString(row, rule.ChapterURL))
		}
		next = evalJSONString(root, rule.NextPage)
	case RuleModeRegex:
		regs, err := compileRegexSlice(rule.List, rule.ItemID, rule.Title, rule.VolumeName, rule.ChapterURL, rule.NextPage)
		if err != nil {
			return nil, "", err
		}
		text := string(body)
		for _, blk := range matchRegexAll(regs[0], text) {
			add(matchRegexFirst(regs[1], blk), matchRegexFirst(regs[2], blk), matchRegexFirst(regs[3], blk), matchRegexFirst(regs[4], blk))
		}
		next = matchRegexFirst(regs[5], text)
	default:
		return nil, "", fmt.Errorf("%w: unsupported directory.mode %q", ErrInvalidSource, rule.Mode)
	}
	return chapters, strings.TrimSpace(next), nil
}

// maxChapterPages bounds the pages of one chapter.
const maxChapterPages = 50

// sourcePagesFormat marks a custom source's chapter or directory read with all
// its pages (#1482); one cached before that may hold only the first.
const sourcePagesFormat = 1

// lacksPages reports whether a chapter or directory cached from source srcID
// in format was read before all its pages were.
func lacksPages(srcID string, format int) bool {
	return srcID != BuiltinSourceID && srcID != LocalSourceID && !IsExternalSource(srcID) && format < sourcePagesFormat
}

// Chapter executes src's declarative chapter rule on every page the chapter
// has and sanitizes extracted text.
func (sc *SourceClient) Chapter(ctx context.Context, src BookSource, bookID, itemID string) (*ChapterContent, error) {
	src = normalizeBookSource(src)
	if err := ValidateBookSource(src); err != nil {
		return nil, err
	}
	if !src.Enabled {
		return nil, fmt.Errorf("%w: source %s disabled", ErrInvalidSource, src.ID)
	}
	if src.Chapter == nil {
		return nil, fmt.Errorf("%w: source %s has no chapter rule", ErrInvalidSource, src.ID)
	}
	first, err := resolveSourceURL(src.BaseURL, expandTemplateURL(src.Chapter.URL, map[string]string{
		"book_id": bookID,
		"item_id": itemID,
	}))
	if err != nil {
		return nil, err
	}

	ch := &ChapterContent{
		BookID:     bookID,
		ItemID:     itemID,
		SourceID:   src.ID,
		SourceName: src.ID,
		Format:     sourcePagesFormat,
		FetchedAt:  sc.now().UTC(),
	}
	seen := map[string]bool{}
	for page := first; page != "" && !seen[page]; {
		if len(seen) == maxChapterPages {
			return nil, fmt.Errorf("fq: source %s chapter %s has more than %d pages", src.ID, itemID, maxChapterPages)
		}
		seen[page] = true
		body, err := sc.fetch(ctx, src, page)
		if errors.Is(err, ErrNotFound) && len(seen) > 1 {
			// The chapter is there: not found would have the reader look for another.
			return nil, fmt.Errorf("fq: source %s chapter %s: page %d is missing", src.ID, itemID, len(seen))
		}
		if err != nil {
			return nil, err
		}
		part, next, err := parseChapterPage(src, body)
		if err != nil {
			return nil, err
		}
		if len(seen) == 1 {
			ch.Title, ch.PrevItemID = part.Title, part.PrevItemID
		}
		// On the pages before the last, the site's next link is a page's.
		ch.NextItemID = part.NextItemID
		ch.Locked = ch.Locked || part.Locked
		ch.Paragraphs = append(ch.Paragraphs, part.Paragraphs...)

		switch {
		case next != "":
			if page, err = nextSourcePage(page, next); err != nil {
				return nil, fmt.Errorf("fq: source %s chapter.next_page: %w", src.ID, err)
			}
		case src.Chapter.NextPage == "" && src.Chapter.Mode == RuleModeRegex:
			page = linkedChapterPage(body, first, len(seen)+1)
		default:
			page = ""
		}
	}
	return ch, nil
}

// nextSourcePage resolves next, a link on page, which must stay on its site:
// the source's headers go with the request.
func nextSourcePage(page, next string) (string, error) {
	resolved, err := resolveSourceURL(page, html.UnescapeString(next))
	if err != nil {
		return "", err
	}
	from, err := url.Parse(page)
	if err != nil {
		return "", ErrInvalidURL
	}
	to, err := url.Parse(resolved)
	if err != nil {
		return "", ErrInvalidURL
	}
	if !strings.EqualFold(from.Scheme, to.Scheme) || !strings.EqualFold(from.Host, to.Host) {
		return "", fmt.Errorf("%w: %s leaves the site", ErrInvalidURL, to.Host)
	}
	to.Fragment = ""
	return to.String(), nil
}

var (
	hrefRe = regexp.MustCompile(`(?i)\bhref\s*=\s*["']([^"']+)["']`)
	// nextPageLinkRe is the link a site reads 下一页 or 下页.
	nextPageLinkRe = regexp.MustCompile(`(?i)<a\b[^>]*\bhref\s*=\s*["']([^"']+)["'][^>]*>[^<]*下一?页`)
)

// numberedParts is what a site puts around the number of a page after the
// first one, at u: 5_2.html for 5.html, 5/index_2.html for 5/.
func numberedParts(u *url.URL) (before, after string) {
	if strings.HasSuffix(u.Path, "/") {
		return u.Path + "index_", ".html"
	}
	ext := path.Ext(u.Path)
	return strings.TrimSuffix(u.Path, ext) + "_", ext
}

// numberedPage is the URL of page n of what starts at first.
func numberedPage(first *url.URL, n int) string {
	before, after := numberedParts(first)
	u := *first
	u.Path, u.RawPath = before+strconv.Itoa(n)+after, ""
	return u.String()
}

// lastNumberedPage is the highest page of what starts at first that body
// links to, or 0. A site may name its chapters the way others number pages,
// 7_1234.html under 7.html, so links to chapters do not count.
func lastNumberedPage(body []byte, first string, chapters map[string]bool) (last int) {
	u, err := url.Parse(first)
	if err != nil {
		return 0
	}
	before, after := numberedParts(u)
	for _, m := range hrefRe.FindAllSubmatch(body, maxSourceMatches) {
		href, err := u.Parse(html.UnescapeString(string(m[1])))
		if err != nil || href.RawQuery != u.RawQuery || chapters[href.String()] {
			continue
		}
		num, ok := strings.CutPrefix(href.Path, before)
		if num, ok = strings.CutSuffix(num, after); !ok || num == href.Path {
			continue
		}
		if n, err := strconv.Atoi(num); err == nil {
			last = max(last, n)
		}
	}
	return last
}

// linkedChapterPage returns the URL of page n of the chapter that starts at
// first, 5_2.html for 5.html, when body links to it, or "".
func linkedChapterPage(body []byte, first string, n int) string {
	u, err := url.Parse(first)
	if err != nil {
		return ""
	}
	want, err := url.Parse(numberedPage(u, n))
	if err != nil {
		return ""
	}
	for _, m := range hrefRe.FindAllSubmatch(body, maxSourceMatches) {
		href, err := u.Parse(html.UnescapeString(string(m[1])))
		if err == nil && href.Path == want.Path && href.RawQuery == want.RawQuery {
			return want.String()
		}
	}
	return ""
}

// pageMarkRe is the 第(1/3)页 a site prints above and below each page's text.
var pageMarkRe = regexp.MustCompile(`^第\s*[(（]\s*\d+\s*/\s*\d+\s*[)）]\s*页$`)

// parseChapterPage applies src's chapter rule to one page of a chapter, and
// returns what next_page found on it.
func parseChapterPage(src BookSource, body []byte) (part ChapterContent, next string, err error) {
	switch src.Chapter.Mode {
	case RuleModeJSON:
		root, err := decodeJSONWithNumbers(body)
		if err != nil {
			return part, "", fmt.Errorf("fq: source %s chapter json: %w", src.ID, err)
		}
		part.Title = StripHTMLText(evalJSONString(root, src.Chapter.Title))
		part.PrevItemID = strings.TrimSpace(evalJSONString(root, src.Chapter.PrevItemID))
		part.NextItemID = strings.TrimSpace(evalJSONString(root, src.Chapter.NextItemID))
		next = strings.TrimSpace(evalJSONString(root, src.Chapter.NextPage))
		if src.Chapter.Locked != "" {
			part.Locked = jsonValueBool(evalJSONPath(root, src.Chapter.Locked))
		}
		if src.Chapter.Paragraphs != "" {
			if arr, ok := evalJSONPath(root, src.Chapter.Paragraphs).([]any); ok {
				for _, el := range arr {
					part.Paragraphs = append(part.Paragraphs, SanitizeChapterHTML(jsonValueString(el))...)
				}
			}
		}
		if len(part.Paragraphs) == 0 && src.Chapter.Content != "" {
			part.Paragraphs = SanitizeChapterHTML(evalJSONString(root, src.Chapter.Content))
		}
	case RuleModeRegex:
		regs, err := compileRegexSlice(
			src.Chapter.Title,
			src.Chapter.PrevItemID,
			src.Chapter.NextItemID,
			src.Chapter.Locked,
			src.Chapter.Paragraphs,
			src.Chapter.Content,
			src.Chapter.NextPage,
		)
		if err != nil {
			return part, "", err
		}
		text := string(body)
		part.Title = StripHTMLText(matchRegexFirst(regs[0], text))
		part.PrevItemID = strings.TrimSpace(matchRegexFirst(regs[1], text))
		part.NextItemID = strings.TrimSpace(matchRegexFirst(regs[2], text))
		if regs[3] != nil {
			part.Locked = matchRegexFirst(regs[3], text) != ""
		}
		if regs[4] != nil {
			for _, p := range matchRegexAll(regs[4], text) {
				part.Paragraphs = append(part.Paragraphs, SanitizeChapterHTML(p)...)
			}
		}
		if len(part.Paragraphs) == 0 && regs[5] != nil {
			part.Paragraphs = SanitizeChapterHTML(matchRegexFirst(regs[5], text))
		}
		next = strings.TrimSpace(matchRegexFirst(regs[6], text))
	default:
		return part, "", fmt.Errorf("%w: unsupported chapter.mode %q", ErrInvalidSource, src.Chapter.Mode)
	}
	part.Paragraphs = slices.DeleteFunc(part.Paragraphs, pageMarkRe.MatchString)
	return part, next, nil
}

func compileRegexSlice(patterns ...string) ([]*regexp.Regexp, error) {
	out := make([]*regexp.Regexp, len(patterns))
	for i, p := range patterns {
		re, err := compileOptionalRegex(p)
		if err != nil {
			return nil, err
		}
		out[i] = re
	}
	return out, nil
}

func maybeResolveURL(base, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	resolved, err := resolveSourceURL(base, raw)
	if err != nil {
		return ""
	}
	u, err := url.Parse(resolved)
	if err != nil || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	return resolved
}
