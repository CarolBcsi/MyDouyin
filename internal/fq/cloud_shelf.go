// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package fq

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	cloudShelfCommonQuery      = "aid=1967&iid=0&version_code=57700&update_version_code=57700"
	cloudVideoShelfCommonQuery = "aid=1967&iid=0&version_code=74732&update_version_code=74732"
	cloudShelfBatchSize        = 50
	cloudVideoShelfPageSize    = 100
	cloudVideoShelfMaxPages    = 20
	cloudShelfMaxBodyBytes     = maxSourceBytes
	cloudBookTypeRead          = 0 // 0=Read (novel), 1=Listen (audio), 2=Watch (video), 3=Album, 4=PUGC
	cloudBookTypeWatch         = 2
	cloudBookTypeAlbum         = 3
	cloudBookTypePUGC          = 4

	// Verified unauthenticated JSON error codes returned with HTTP 200.
	cloudCodeShelfUnauth = 101119 // GET /reading/bookapi/bookshelf/info/v:version/
	cloudCodeNoUserInfo  = 101108 // /reading/bookapi/bookshelf/{check,add,delete}/v:version
	cloudCodeAPIUnauth   = -1     // /api/book/simple/info and /api/bookshelf/multidetail
)

var errCloudVideoEndpointNotFound = errors.New("fq: cloud video bookshelf endpoint not found")

// cloudShelfBatchTimeout bounds a single multidetail or simple/info batch call
// so one stalled batch does not consume the whole bookshelf sync budget.
var cloudShelfBatchTimeout = 15 * time.Second

// CloudShelfSyncResult summarizes a built-in Fanqie cloud bookshelf sync.
type CloudShelfSyncResult struct {
	Added      int       `json:"added"`
	Removed    int       `json:"removed"`
	Kept       int       `json:"kept"`
	Total      int       `json:"total"`
	VideoTotal int       `json:"video_total,omitempty"`
	SyncedAt   time.Time `json:"synced_at"`
	Warnings   []string  `json:"warnings,omitempty"`
}

type cloudShelfIdentify struct {
	Asterisked bool   `json:"asterisked"`
	ModifyTime int64  `json:"modify_time"`
	BookType   int    `json:"book_type"`
	BookID     string `json:"book_id"`
}

type cloudShelfAddRequest struct {
	IdentifyData  []cloudShelfIdentify `json:"identify_data"`
	AddBookSource int                  `json:"add_book_source"`
}

type cloudShelfDeleteRequest struct {
	IdentifyData []cloudShelfIdentify `json:"identify_data"`
}

type cloudMetaPatch struct {
	Title        string
	Author       string
	CoverURL     string
	Category     string
	Score        string
	ChapterTotal int
}

func validateCloudBookID(raw string) (string, error) {
	id := strings.TrimSpace(raw)
	if err := ValidateStrictID(id); err != nil {
		return "", err
	}
	if len(id) > 32 {
		return "", fmt.Errorf("%w: %q", ErrInvalidID, raw)
	}
	for i := 0; i < len(id); i++ {
		if id[i] < '0' || id[i] > '9' {
			return "", fmt.Errorf("%w: %q", ErrInvalidID, raw)
		}
	}
	return id, nil
}

func (a *AuthManager) activeSession() (cookieHeader string, gen uint64, ok bool) {
	if a == nil {
		return "", 0, false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if !hasAuthSessionCookie(a.session.Cookies) || a.session.Expired {
		return "", 0, false
	}
	return formatCookieHeader(a.session.Cookies), a.gen, true
}

func isCloudGatewayUnauth(resp *http.Response) bool {
	if resp == nil {
		return false
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return true
	}
	return strings.TrimSpace(resp.Header.Get("x-tt-agw-login")) == "0"
}

func isCloudBookAPIUnauth(resp *http.Response, code int) bool {
	return isCloudGatewayUnauth(resp) || code == cloudCodeShelfUnauth || code == cloudCodeNoUserInfo
}

func isCloudWebAPIUnauth(resp *http.Response, code int, msg string) bool {
	if isCloudBookAPIUnauth(resp, code) {
		return true
	}
	return code == cloudCodeAPIUnauth && strings.Contains(msg, "登录")
}

func cloudUnixTime(v int64) time.Time {
	if v <= 0 {
		return time.Time{}
	}
	// modify_time is 13-digit Unix milliseconds; add_shelf_time and
	// last_operate_time are 10-digit Unix seconds.
	if v >= 1_000_000_000_000 {
		return time.UnixMilli(v).UTC()
	}
	return time.Unix(v, 0).UTC()
}

func sanitizeCloudCoverURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	return s
}

func (w *webClient) doCloudJSON(ctx context.Context, method, endpoint, cookieHeader string, payload []byte) (*http.Response, []byte, error) {
	return DoWithRetry(ctx, w.httpClient, w.limiter, func() (*http.Request, error) {
		var req *http.Request
		var err error
		if method == http.MethodPost {
			req, err = http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(payload))
		} else {
			req, err = http.NewRequestWithContext(ctx, method, endpoint, nil)
		}
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", w.userAgent)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Referer", w.webBaseURL+"/")
		req.Header.Set("Cookie", cookieHeader)
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", w.webBaseURL)
		}
		return req, nil
	}, cloudShelfMaxBodyBytes)
}

// fetchCloudShelf fetches built-in Fanqie novel entries (book_type == 0) from the
// user's cloud bookshelf and hydrates metadata in batches via /api/bookshelf/multidetail,
// falling back to /api/book/simple/info only for books still missing title, author,
// or cover metadata. Any user reading progress fields returned directly on
// book_shelf_info or explicit read_* fields on multidetail are also extracted so
// books that scrolled past read_history still receive cloud progress. Non-auth
// partial hydration errors and post-list deadline expirations are reported via
// warnings while preserving every verified book ID.
func (w *webClient) fetchCloudShelf(ctx context.Context) ([]ShelfItem, []CloudProgress, []string, error) {
	return w.fetchCloudShelfWithCache(ctx, nil)
}

func (w *webClient) fetchCloudShelfWithCache(ctx context.Context, cachedMeta map[string]cloudMetaPatch) ([]ShelfItem, []CloudProgress, []string, error) {
	items, _, progress, warnings, err := w.fetchCloudShelfDetail(ctx, cachedMeta)
	return items, progress, warnings, err
}

func isCloudVideoBookType(bookType int) bool {
	return bookType == cloudBookTypeWatch || bookType == cloudBookTypeAlbum || bookType == cloudBookTypePUGC
}

func firstPositiveInt64(vals ...int64) int64 {
	for _, v := range vals {
		if v > 0 {
			return v
		}
	}
	return 0
}

func (w *webClient) fetchCloudShelfDetail(ctx context.Context, cachedMeta map[string]cloudMetaPatch) ([]ShelfItem, []CloudVideoFavorite, []CloudProgress, []string, error) {
	cookieHeader, gen, ok := w.auth.activeSession()
	if !ok {
		return nil, nil, nil, nil, ErrSessionExpired
	}

	endpoint := w.webBaseURL + "/reading/bookapi/bookshelf/info/v:version/?" + cloudShelfCommonQuery
	resp, body, err := w.doCloudJSON(ctx, http.MethodGet, endpoint, cookieHeader, nil)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		w.auth.markExpiredIfGen(gen)
		return nil, nil, nil, nil, ErrSessionExpired
	}
	if resp.StatusCode != http.StatusOK {
		return nil, nil, nil, nil, fmt.Errorf("fq: cloud bookshelf info HTTP %d", resp.StatusCode)
	}

	var env struct {
		Code    flexInt `json:"code"`
		Message string  `json:"message"`
		Data    struct {
			GroupData []struct {
				ID   flexString `json:"group_id"`
				Name string     `json:"group_name"`
			} `json:"group_data"`
			BookShelfInfo []struct {
				BookID          flexString  `json:"book_id"`
				GroupID         *flexString `json:"group_id"`
				GroupName       string      `json:"group_name"`
				SeriesID        flexString  `json:"series_id"`
				BookType        flexInt     `json:"book_type"`
				ContentType     flexInt     `json:"content_type"`
				CollectTime     flexInt64   `json:"collect_time"`
				AddShelfTime    flexInt64   `json:"add_shelf_time"`
				LastOperateTime flexInt64   `json:"last_operate_time"`
				ModifyTime      flexInt64   `json:"modify_time"`
				Asterisked      flexBool    `json:"asterisked"`
			} `json:"book_shelf_info"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		if strings.TrimSpace(resp.Header.Get("x-tt-agw-login")) == "0" {
			w.auth.markExpiredIfGen(gen)
			return nil, nil, nil, nil, ErrSessionExpired
		}
		return nil, nil, nil, nil, fmt.Errorf("fq: parse cloud bookshelf info: %w", err)
	}
	if isCloudBookAPIUnauth(resp, env.Code.Int()) {
		w.auth.markExpiredIfGen(gen)
		return nil, nil, nil, nil, ErrSessionExpired
	}
	if env.Code.Int() != 0 {
		msg := StripHTMLText(env.Message)
		if msg != "" {
			return nil, nil, nil, nil, fmt.Errorf("fq: cloud bookshelf info code %d: %s", env.Code.Int(), msg)
		}
		return nil, nil, nil, nil, fmt.Errorf("fq: cloud bookshelf info code %d", env.Code.Int())
	}

	var shelfProgress []CloudProgress
	if obj, perr := decodeJSONObject(body); perr == nil {
		for _, row := range mapSlice(mapObj(obj, "data"), "book_shelf_info") {
			if cp, ok := parseMultiDetailCloudProgressRow(row); ok {
				shelfProgress = append(shelfProgress, cp)
			}
		}
	}

	groupNames := make(map[string]string, len(env.Data.GroupData))
	for _, group := range env.Data.GroupData {
		groupNames[strings.TrimSpace(group.ID.String())] = strings.TrimSpace(group.Name)
	}
	groupsReported := env.Data.GroupData != nil
	for _, entry := range env.Data.BookShelfInfo {
		if entry.BookType.Int() != cloudBookTypeRead || entry.GroupID == nil {
			continue
		}
		groupsReported = true
		if name := strings.TrimSpace(entry.GroupName); name != "" {
			groupNames[strings.TrimSpace(entry.GroupID.String())] = name
		}
	}

	items := make([]ShelfItem, 0, len(env.Data.BookShelfInfo))
	var videoCandidates []CloudVideoFavorite
	idxByID := make(map[string]int, len(env.Data.BookShelfInfo))
	bookIDs := make([]string, 0, len(env.Data.BookShelfInfo))
	for _, entry := range env.Data.BookShelfInfo {
		bt := entry.BookType.Int()
		if isCloudVideoBookType(bt) {
			rawID := firstNonEmpty(entry.BookID.String(), entry.SeriesID.String())
			if rawID != "" && rawID != "0" {
				if id, err := validateCloudBookID(rawID); err == nil {
					collectedAt := cloudUnixTime(firstPositiveInt64(
						entry.CollectTime.Int64(),
						entry.AddShelfTime.Int64(),
						entry.ModifyTime.Int64(),
						entry.LastOperateTime.Int64(),
					))
					updatedAt := collectedAt
					if modAt := cloudUnixTime(entry.ModifyTime.Int64()); modAt.After(updatedAt) {
						updatedAt = modAt
					}
					if opAt := cloudUnixTime(entry.LastOperateTime.Int64()); opAt.After(updatedAt) {
						updatedAt = opAt
					}
					videoCandidates = append(videoCandidates, CloudVideoFavorite{
						SeriesID:    id,
						ContentType: max(0, entry.ContentType.Int()),
						BookType:    bt,
						CollectedAt: collectedAt,
						UpdatedAt:   updatedAt,
					})
				}
			}
			continue
		}
		if bt != cloudBookTypeRead {
			continue
		}
		id, err := validateCloudBookID(entry.BookID.String())
		if err != nil {
			continue
		}
		if _, dup := idxByID[id]; dup {
			continue
		}
		addedAt := cloudUnixTime(entry.AddShelfTime.Int64())
		modAt := cloudUnixTime(entry.ModifyTime.Int64())
		opAt := cloudUnixTime(entry.LastOperateTime.Int64())
		if addedAt.IsZero() {
			addedAt = modAt
		}
		if addedAt.IsZero() {
			addedAt = opAt
		}
		updatedAt := addedAt
		if opAt.After(updatedAt) {
			updatedAt = opAt
		}
		if modAt.After(updatedAt) {
			updatedAt = modAt
		}
		var gid string
		if entry.GroupID != nil {
			gid = strings.TrimSpace(entry.GroupID.String())
		}
		var group *ShelfGroup
		if gid != "" && gid != "0" {
			group = &ShelfGroup{ID: gid, Name: groupNames[gid]}
		} else if groupsReported {
			group = &ShelfGroup{}
		}
		idxByID[id] = len(items)
		bookIDs = append(bookIDs, id)
		items = append(items, ShelfItem{
			BookID:    id,
			Group:     group,
			SourceID:  BuiltinSourceID,
			InShelf:   true,
			AddedAt:   addedAt,
			UpdatedAt: updatedAt,
		})
	}
	if len(bookIDs) == 0 {
		return items, videoCandidates, shelfProgress, nil, nil
	}

	var warnings []string
	batchTimeout := cloudShelfBatchTimeout
	if batchTimeout <= 0 {
		batchTimeout = 15 * time.Second
	}
	for start := 0; start < len(bookIDs); start += cloudShelfBatchSize {
		if err := ctx.Err(); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				warnings = append(warnings, fmt.Sprintf("multidetail: %v", err))
				break
			}
			return nil, nil, nil, nil, err
		}
		end := min(start+cloudShelfBatchSize, len(bookIDs))
		chunk := bookIDs[start:end]

		bctx, cancel := context.WithTimeout(ctx, batchTimeout)
		multi, multiProg, merr := w.fetchCloudMultiDetail(bctx, cookieHeader, gen, chunk)
		cancel()
		if merr != nil {
			if errors.Is(merr, ErrSessionExpired) {
				return nil, nil, nil, nil, merr
			}
			if errors.Is(ctx.Err(), context.Canceled) {
				return nil, nil, nil, nil, cloudShelfCanceledErr(ctx, merr)
			}
			warnings = append(warnings, fmt.Sprintf("multidetail: %v", merr))
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				break
			}
		}
		if len(multiProg) > 0 {
			shelfProgress = append(shelfProgress, multiProg...)
		}

		var missingIDs []string
		for _, id := range chunk {
			it := &items[idxByID[id]]
			if p, ok := multi[id]; ok {
				applyCloudMetaPatch(it, p)
			}
			if needsCloudMetaHydration(*it, cachedMeta[id]) {
				missingIDs = append(missingIDs, id)
			}
		}
		if len(missingIDs) == 0 {
			continue
		}
		if err := ctx.Err(); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				warnings = append(warnings, fmt.Sprintf("simple/info: %v", err))
				break
			}
			return nil, nil, nil, nil, err
		}

		sctx, scancel := context.WithTimeout(ctx, batchTimeout)
		simple, serr := w.fetchCloudSimpleInfo(sctx, cookieHeader, gen, missingIDs)
		scancel()
		if serr != nil {
			if errors.Is(serr, ErrSessionExpired) {
				return nil, nil, nil, nil, serr
			}
			if errors.Is(ctx.Err(), context.Canceled) {
				return nil, nil, nil, nil, cloudShelfCanceledErr(ctx, serr)
			}
			warnings = append(warnings, fmt.Sprintf("simple/info: %v", serr))
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				break
			}
			continue
		}
		for _, id := range missingIDs {
			if p, ok := simple[id]; ok {
				applyCloudMetaPatch(&items[idxByID[id]], p)
			}
		}
	}
	return items, videoCandidates, shelfProgress, warnings, nil
}

func needsCloudMetaHydration(it ShelfItem, cached cloudMetaPatch) bool {
	return (it.Title == "" && cached.Title == "") ||
		(it.Author == "" && cached.Author == "") ||
		(it.CoverURL == "" && cached.CoverURL == "")
}

func cloudShelfCanceledErr(ctx context.Context, err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	return ctx.Err()
}

func applyCloudMetaPatch(dst *ShelfItem, p cloudMetaPatch) {
	if dst.Title == "" && p.Title != "" {
		dst.Title = p.Title
	}
	if dst.Author == "" && p.Author != "" {
		dst.Author = p.Author
	}
	if dst.CoverURL == "" && p.CoverURL != "" {
		dst.CoverURL = p.CoverURL
	}
	if dst.Category == "" && p.Category != "" {
		dst.Category = p.Category
	}
	if dst.Score == "" && p.Score != "" {
		dst.Score = p.Score
	}
	if dst.ChapterTotal <= 0 && p.ChapterTotal > 0 {
		dst.ChapterTotal = p.ChapterTotal
	}
}

func (w *webClient) fetchCloudMultiDetail(ctx context.Context, cookieHeader string, gen uint64, bookIDs []string) (map[string]cloudMetaPatch, []CloudProgress, error) {
	type reqBook struct {
		BookID string `json:"book_id"`
		ItemID string `json:"item_id"`
	}
	reqBody := struct {
		Books []reqBook `json:"books"`
	}{
		Books: make([]reqBook, len(bookIDs)),
	}
	for i, id := range bookIDs {
		reqBody.Books[i] = reqBook{BookID: id, ItemID: "0"}
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return nil, nil, err
	}
	endpoint := w.webBaseURL + "/api/bookshelf/multidetail"
	resp, body, err := w.doCloudJSON(ctx, http.MethodPost, endpoint, cookieHeader, payload)
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		w.auth.markExpiredIfGen(gen)
		return nil, nil, ErrSessionExpired
	}
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var env struct {
		Code    flexInt `json:"code"`
		Message string  `json:"message"`
		Data    struct {
			DetailList []struct {
				BookID      flexString `json:"book_id"`
				BookName    string     `json:"book_name"`
				Author      string     `json:"author"`
				ThumbURL    string     `json:"thumb_url"`
				Category    string     `json:"category"`
				Score       flexString `json:"score"`
				SerialCount flexInt    `json:"serial_count"`
			} `json:"detail_list"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		if strings.TrimSpace(resp.Header.Get("x-tt-agw-login")) == "0" {
			w.auth.markExpiredIfGen(gen)
			return nil, nil, ErrSessionExpired
		}
		return nil, nil, fmt.Errorf("parse json: %w", err)
	}
	if isCloudWebAPIUnauth(resp, env.Code.Int(), env.Message) {
		w.auth.markExpiredIfGen(gen)
		return nil, nil, ErrSessionExpired
	}
	if env.Code.Int() != 0 {
		msg := StripHTMLText(env.Message)
		if msg != "" {
			return nil, nil, fmt.Errorf("code %d: %s", env.Code.Int(), msg)
		}
		return nil, nil, fmt.Errorf("code %d", env.Code.Int())
	}
	out := make(map[string]cloudMetaPatch, len(env.Data.DetailList))
	for _, row := range env.Data.DetailList {
		id := strings.TrimSpace(row.BookID.String())
		if id == "" {
			continue
		}
		out[id] = cloudMetaPatch{
			Title:        StripHTMLText(row.BookName),
			Author:       StripHTMLText(row.Author),
			CoverURL:     sanitizeCloudCoverURL(row.ThumbURL),
			Category:     StripHTMLText(row.Category),
			Score:        NormalizeBookScore(row.Score.String()),
			ChapterTotal: max(0, row.SerialCount.Int()),
		}
	}
	var progress []CloudProgress
	if obj, perr := decodeJSONObject(body); perr == nil {
		for _, row := range mapSlice(mapObj(obj, "data"), "detail_list") {
			if cp, ok := parseMultiDetailCloudProgressRow(row); ok {
				progress = append(progress, cp)
			}
		}
	}
	return out, progress, nil
}

func (w *webClient) fetchCloudSimpleInfo(ctx context.Context, cookieHeader string, gen uint64, bookIDs []string) (map[string]cloudMetaPatch, error) {
	reqBody := struct {
		BookIDs []string `json:"book_ids"`
	}{
		BookIDs: bookIDs,
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}
	endpoint := w.webBaseURL + "/api/book/simple/info"
	resp, body, err := w.doCloudJSON(ctx, http.MethodPost, endpoint, cookieHeader, payload)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		w.auth.markExpiredIfGen(gen)
		return nil, ErrSessionExpired
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var env struct {
		Code    flexInt `json:"code"`
		Message string  `json:"message"`
		Data    struct {
			BookList []struct {
				BookID   flexString `json:"book_id"`
				BookName string     `json:"book_name"`
				Author   string     `json:"author"`
				BookType flexInt    `json:"book_type"`
				ThumbURL string     `json:"thumb_url"`
				Category string     `json:"category"`
				Score    flexString `json:"score"`
			} `json:"bookList"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		if strings.TrimSpace(resp.Header.Get("x-tt-agw-login")) == "0" {
			w.auth.markExpiredIfGen(gen)
			return nil, ErrSessionExpired
		}
		return nil, fmt.Errorf("parse json: %w", err)
	}
	if isCloudWebAPIUnauth(resp, env.Code.Int(), env.Message) {
		w.auth.markExpiredIfGen(gen)
		return nil, ErrSessionExpired
	}
	if env.Code.Int() != 0 {
		msg := StripHTMLText(env.Message)
		if msg != "" {
			return nil, fmt.Errorf("code %d: %s", env.Code.Int(), msg)
		}
		return nil, fmt.Errorf("code %d", env.Code.Int())
	}
	out := make(map[string]cloudMetaPatch, len(env.Data.BookList))
	for _, row := range env.Data.BookList {
		id := strings.TrimSpace(row.BookID.String())
		if id == "" {
			continue
		}
		out[id] = cloudMetaPatch{
			Title:    StripHTMLText(row.BookName),
			Author:   StripHTMLText(row.Author),
			CoverURL: sanitizeCloudCoverURL(row.ThumbURL),
			Category: StripHTMLText(row.Category),
			Score:    NormalizeBookScore(row.Score.String()),
		}
	}
	return out, nil
}

func (w *webClient) addCloudShelf(ctx context.Context, bookID string) error {
	id, err := validateCloudBookID(bookID)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(cloudShelfAddRequest{
		IdentifyData: []cloudShelfIdentify{{
			Asterisked: false,
			ModifyTime: w.now().UTC().UnixMilli(),
			BookType:   cloudBookTypeRead,
			BookID:     id,
		}},
		AddBookSource: 0,
	})
	if err != nil {
		return err
	}
	endpoint := w.webBaseURL + "/reading/bookapi/bookshelf/add/v:version?" + cloudShelfCommonQuery
	return w.mutateCloudShelf(ctx, "add", endpoint, payload)
}

func (w *webClient) removeCloudShelf(ctx context.Context, bookID string) error {
	id, err := validateCloudBookID(bookID)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(cloudShelfDeleteRequest{
		IdentifyData: []cloudShelfIdentify{{
			BookID:     id,
			BookType:   cloudBookTypeRead,
			ModifyTime: w.now().UTC().UnixMilli(),
			Asterisked: false,
		}},
	})
	if err != nil {
		return err
	}
	endpoint := w.webBaseURL + "/reading/bookapi/bookshelf/delete/v:version?" + cloudShelfCommonQuery
	return w.mutateCloudShelf(ctx, "delete", endpoint, payload)
}

func (w *webClient) mutateCloudShelf(ctx context.Context, op, endpoint string, payload []byte) error {
	cookieHeader, gen, ok := w.auth.activeSession()
	if !ok {
		return ErrSessionExpired
	}
	resp, body, err := w.doCloudJSON(ctx, http.MethodPost, endpoint, cookieHeader, payload)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		w.auth.markExpiredIfGen(gen)
		return ErrSessionExpired
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("fq: cloud bookshelf %s HTTP %d", op, resp.StatusCode)
	}
	var env struct {
		Code    flexInt `json:"code"`
		Message string  `json:"message"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		if strings.TrimSpace(resp.Header.Get("x-tt-agw-login")) == "0" {
			w.auth.markExpiredIfGen(gen)
			return ErrSessionExpired
		}
		return fmt.Errorf("fq: parse cloud bookshelf %s: %w", op, err)
	}
	if isCloudBookAPIUnauth(resp, env.Code.Int()) {
		w.auth.markExpiredIfGen(gen)
		return ErrSessionExpired
	}
	if env.Code.Int() != 0 {
		msg := StripHTMLText(env.Message)
		if msg != "" {
			return fmt.Errorf("fq: cloud bookshelf %s code %d: %s", op, env.Code.Int(), msg)
		}
		return fmt.Errorf("fq: cloud bookshelf %s code %d", op, env.Code.Int())
	}
	return nil
}

func (s *Service) cachedCloudMeta() map[string]cloudMetaPatch {
	shelf := s.store.ListShelf()
	if len(shelf) == 0 {
		return nil
	}
	out := make(map[string]cloudMetaPatch, len(shelf))
	for _, it := range shelf {
		if !isBuiltinSource(it.SourceID) {
			continue
		}
		if it.Title == "" && it.Author == "" && it.CoverURL == "" {
			continue
		}
		out[it.BookID] = cloudMetaPatch{
			Title:    it.Title,
			Author:   it.Author,
			CoverURL: it.CoverURL,
		}
	}
	return out
}

func (s *Service) syncCloudShelf(ctx context.Context) (CloudShelfSyncResult, error) {
	items, shelfVideoCandidates, shelfProgress, warnings, err := s.web.fetchCloudShelfDetail(ctx, s.cachedCloudMeta())
	if err != nil {
		return CloudShelfSyncResult{}, err
	}
	added, removed, kept, err := s.store.MergeCloudShelf(items)
	if err != nil {
		return CloudShelfSyncResult{}, err
	}
	// multidetail already returned these chapter counts.
	for _, it := range items {
		if it.ChapterTotal > 0 {
			s.noteShelfCheck(it.BookID)
		}
	}
	if ctx.Err() == nil {
		s.EnrichShelfScores(ctx)
	}
	var historyProgress []CloudProgress
	if ctx.Err() == nil {
		var perr error
		historyProgress, perr = s.web.fetchCloudProgress(ctx)
		if perr != nil && !errors.Is(ctx.Err(), context.Canceled) {
			warnings = append(warnings, fmt.Sprintf("read_history: %v", perr))
		}
	}
	known := mergeCloudProgressSlices(shelfProgress, historyProgress)
	mobile := s.recentBookProgress(ctx, items, known)
	allProgress := s.hydrateCloudProgress(mergeCloudProgressSlices(known, mobile))
	if len(allProgress) > 0 {
		if _, merr := s.store.MergeCloudProgress(allProgress); merr != nil {
			warnings = append(warnings, fmt.Sprintf("read_history: %v", merr))
		}
	}
	if ctx.Err() == nil {
		videoFavs, videoWarnings, verr := s.web.fetchCloudVideoShelf(ctx)
		switch {
		case errors.Is(verr, ErrSessionExpired):
			return CloudShelfSyncResult{}, ErrSessionExpired
		case errors.Is(verr, errCloudVideoEndpointNotFound):
			if len(shelfVideoCandidates) > 0 {
				merged := mergeCloudVideoFavorites(shelfVideoCandidates)
				if _, rerr := s.store.ReplaceCloudVideoFavorites(merged); rerr != nil {
					warnings = append(warnings, fmt.Sprintf("video_shelf: %v", rerr))
				}
			}
		case verr != nil:
			if errors.Is(ctx.Err(), context.Canceled) {
				return CloudShelfSyncResult{}, ctx.Err()
			}
			warnings = append(warnings, fmt.Sprintf("video_shelf: %v", verr))
		default:
			for _, vw := range videoWarnings {
				warnings = append(warnings, "video_shelf: "+vw)
			}
			merged := mergeCloudVideoFavorites(videoFavs, shelfVideoCandidates)
			if _, rerr := s.store.ReplaceCloudVideoFavorites(merged); rerr != nil {
				warnings = append(warnings, fmt.Sprintf("video_shelf: %v", rerr))
			}
		}
	}
	return CloudShelfSyncResult{
		Added:      added,
		Removed:    removed,
		Kept:       kept,
		Total:      len(items),
		VideoTotal: len(s.store.ListVideoFavorites()),
		SyncedAt:   s.now().UTC(),
		Warnings:   warnings,
	}, nil
}

func (w *webClient) decodeCloudVideoJSON(resp *http.Response, body []byte, gen uint64) (map[string]any, error) {
	if isCloudGatewayUnauth(resp) {
		w.auth.markExpiredIfGen(gen)
		return nil, ErrSessionExpired
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, errCloudVideoEndpointNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	obj, err := decodeJSONObject(body)
	if err != nil {
		return nil, fmt.Errorf("parse json: %w", err)
	}
	code64, _ := rowInt64(obj, "code")
	code := int(code64)
	msg := StripHTMLText(rowString(obj, "message"))
	if isCloudBookAPIUnauth(resp, code) {
		w.auth.markExpiredIfGen(gen)
		return nil, ErrSessionExpired
	}
	if code != 0 {
		if msg != "" {
			return nil, fmt.Errorf("code %d: %s", code, msg)
		}
		return nil, fmt.Errorf("code %d", code)
	}
	return mapObj(obj, "data"), nil
}

func videoShelfRows(data map[string]any) []map[string]any {
	for _, key := range []string{"video_shelf_info", "light_video_shelf_info", "video_list", "data_list", "list"} {
		if rows := mapSlice(data, key); len(rows) > 0 {
			return rows
		}
	}
	return nil
}

func rowBool(row map[string]any, key string) bool {
	if row == nil {
		return false
	}
	switch v := row[key].(type) {
	case bool:
		return v
	case json.Number:
		n, err := v.Int64()
		return err == nil && n != 0
	case float64:
		return v != 0
	case string:
		s := strings.TrimSpace(v)
		return strings.EqualFold(s, "true") || s == "1"
	default:
		return false
	}
}

func parseCloudVideoFavoriteRowRaw(row map[string]any) (CloudVideoFavorite, bool) {
	if row == nil {
		return CloudVideoFavorite{}, false
	}
	video := mapObj(row, "video_data")
	rawID := rowString(video, "series_id")
	if rawID == "" {
		rawID = rowString(row, "series_id", "book_id")
	}
	seriesID, err := validateCloudBookID(rawID)
	if err != nil {
		return CloudVideoFavorite{}, false
	}
	title := firstNonEmpty(
		StripHTMLText(rowString(row, "series_title")),
		StripHTMLText(rowString(video, "title")),
		StripHTMLText(rowString(video, "series_title")),
		StripHTMLText(rowString(row, "book_name")),
	)
	coverURL := firstNonEmpty(
		sanitizeCloudCoverURL(rowString(row, "series_cover_url")),
		sanitizeCloudCoverURL(rowString(video, "cover")),
		sanitizeCloudCoverURL(rowString(video, "cover_url")),
		sanitizeCloudCoverURL(rowString(video, "thumb_url")),
		sanitizeCloudCoverURL(rowString(row, "thumb_url")),
	)
	abstract := firstNonEmpty(
		StripHTMLText(rowString(row, "series_intro")),
		StripHTMLText(rowString(video, "video_desc")),
		StripHTMLText(rowString(row, "abstract")),
	)
	episodeCount := rowPositiveInt(video, "episode_cnt", "episode_count")
	if episodeCount == 0 {
		episodeCount = rowPositiveInt(row, "episode_cnt", "episode_count")
	}
	contentType := rowPositiveInt(row, "content_type")
	if contentType == 0 {
		contentType = rowPositiveInt(video, "content_type")
	}
	bookType := rowPositiveInt(row, "book_type")
	if bookType == 0 {
		bookType = rowPositiveInt(video, "book_type")
	}

	collectRaw, _ := rowInt64(row, "collect_time")
	modifyRaw, _ := rowInt64(row, "modify_time")
	lastOpRaw, _ := rowInt64(row, "last_operate_time")
	collectedAt := cloudUnixTime(firstPositiveInt64(collectRaw, modifyRaw, lastOpRaw))
	updatedAt := collectedAt
	if modAt := cloudUnixTime(modifyRaw); modAt.After(updatedAt) {
		updatedAt = modAt
	}
	if opAt := cloudUnixTime(lastOpRaw); opAt.After(updatedAt) {
		updatedAt = opAt
	}
	return CloudVideoFavorite{
		SeriesID:     seriesID,
		Title:        title,
		CoverURL:     coverURL,
		Abstract:     abstract,
		EpisodeCount: episodeCount,
		ContentType:  contentType,
		BookType:     bookType,
		CollectedAt:  collectedAt,
		UpdatedAt:    updatedAt,
	}, true
}

func mergeCloudVideoFavorites(groups ...[]CloudVideoFavorite) []CloudVideoFavorite {
	byID := make(map[string]CloudVideoFavorite)
	for _, group := range groups {
		for _, raw := range group {
			vf, ok := normalizeVideoFavorite(raw)
			if !ok {
				continue
			}
			if prev, dup := byID[vf.SeriesID]; dup {
				byID[vf.SeriesID] = mergeVideoFavorite(prev, vf)
			} else {
				byID[vf.SeriesID] = vf
			}
		}
	}
	out := make([]CloudVideoFavorite, 0, len(byID))
	for _, vf := range byID {
		if vf.BookType == 0 {
			vf.BookType = cloudBookTypeWatch
		}
		out = append(out, vf)
	}
	sortCloudVideoFavorites(out)
	return out
}

func (w *webClient) fetchCloudVideoInfo(ctx context.Context, cookieHeader string, gen uint64) ([]CloudVideoFavorite, string, error) {
	var out []CloudVideoFavorite
	offset := 0
	for page := 0; page < cloudVideoShelfMaxPages; page++ {
		endpoint := fmt.Sprintf(
			"%s/reading/bookapi/bookshelf/video/info/v1/?%s&offset=%d&count=%d",
			w.webBaseURL,
			cloudVideoShelfCommonQuery,
			offset,
			cloudVideoShelfPageSize,
		)
		resp, body, err := w.doCloudJSON(ctx, http.MethodGet, endpoint, cookieHeader, nil)
		if err != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
				return nil, "", cloudShelfCanceledErr(ctx, err)
			}
			if page > 0 {
				return out, fmt.Sprintf("video_info: %v", err), nil
			}
			return nil, "", err
		}
		data, err := w.decodeCloudVideoJSON(resp, body, gen)
		if err != nil {
			if errors.Is(err, ErrSessionExpired) {
				return nil, "", ErrSessionExpired
			}
			if page > 0 {
				if errors.Is(err, errCloudVideoEndpointNotFound) {
					return out, "", nil
				}
				return out, fmt.Sprintf("video_info: %v", err), nil
			}
			return nil, "", err
		}
		if data == nil {
			break
		}
		for _, row := range videoShelfRows(data) {
			if vf, ok := parseCloudVideoFavoriteRowRaw(row); ok {
				out = append(out, vf)
			}
		}
		nextOff64, _ := rowInt64(data, "next_offset")
		nextOff := int(nextOff64)
		if !rowBool(data, "has_more") || nextOff <= offset {
			break
		}
		offset = nextOff
	}
	return out, "", nil
}

func (w *webClient) fetchCloudVideoList(ctx context.Context, cookieHeader string, gen uint64) ([]CloudVideoFavorite, error) {
	endpoint := w.webBaseURL + "/reading/bookapi/bookshelf/video/list/v1/?" + cloudVideoShelfCommonQuery
	resp, body, err := w.doCloudJSON(ctx, http.MethodGet, endpoint, cookieHeader, nil)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil, cloudShelfCanceledErr(ctx, err)
		}
		return nil, err
	}
	data, err := w.decodeCloudVideoJSON(resp, body, gen)
	if err != nil {
		return nil, err
	}
	if data == nil {
		return nil, nil
	}
	rows := videoShelfRows(data)
	out := make([]CloudVideoFavorite, 0, len(rows))
	for _, row := range rows {
		if vf, ok := parseCloudVideoFavoriteRowRaw(row); ok {
			out = append(out, vf)
		}
	}
	return out, nil
}

func (w *webClient) fetchCloudVideoShelf(ctx context.Context) ([]CloudVideoFavorite, []string, error) {
	cookieHeader, gen, ok := w.auth.activeSession()
	if !ok {
		return nil, nil, ErrSessionExpired
	}

	infoItems, infoWarn, infoErr := w.fetchCloudVideoInfo(ctx, cookieHeader, gen)
	if errors.Is(infoErr, ErrSessionExpired) {
		return nil, nil, ErrSessionExpired
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil, nil, cloudShelfCanceledErr(ctx, infoErr)
	}

	listItems, listErr := w.fetchCloudVideoList(ctx, cookieHeader, gen)
	if errors.Is(listErr, ErrSessionExpired) {
		return nil, nil, ErrSessionExpired
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil, nil, cloudShelfCanceledErr(ctx, listErr)
	}

	if infoErr != nil && listErr != nil {
		if errors.Is(infoErr, errCloudVideoEndpointNotFound) && errors.Is(listErr, errCloudVideoEndpointNotFound) {
			return nil, nil, errCloudVideoEndpointNotFound
		}
		if !errors.Is(infoErr, errCloudVideoEndpointNotFound) {
			return nil, nil, infoErr
		}
		return nil, nil, listErr
	}

	var warnings []string
	if infoWarn != "" {
		warnings = append(warnings, infoWarn)
	}
	if infoErr != nil && !errors.Is(infoErr, errCloudVideoEndpointNotFound) {
		warnings = append(warnings, fmt.Sprintf("video_info: %v", infoErr))
	}
	if listErr != nil && !errors.Is(listErr, errCloudVideoEndpointNotFound) {
		warnings = append(warnings, fmt.Sprintf("video_list: %v", listErr))
	}
	return mergeCloudVideoFavorites(infoItems, listItems), warnings, nil
}
