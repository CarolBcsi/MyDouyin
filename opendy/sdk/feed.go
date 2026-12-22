package sdk

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/margbug01/opendy/internal/protocol/wirepb"
	"github.com/margbug01/opendy/sdk/model"
)

const (
	feedPath            = "/aweme/v2/feed/"
	defaultFeedCount    = 6
	maxTrackedRecentGID = 50
)

// FeedOptions controls a single POST /aweme/v2/feed/ request.
type FeedOptions struct {
	Count                 int
	PullType              int // 0: cold start, 1: refresh, 2: load more
	MaxCursor             int64
	MinCursor             int64
	FeedRecommendReqIndex int
	RecentGIDs            []string
	RecentGIDsFirstTime   int64
	ShowIDs               []string
	LastReqID             string
	ClientExtra           map[string]any
	ClientCacheInfos      []any
}

// Feed fetches one page of the Douyin recommendation feed via POST /aweme/v2/feed/
// and decodes the Protobuf wire response.
func (c *Client) Feed(ctx context.Context, opts FeedOptions) (*model.FeedPage, error) {
	count := opts.Count
	if count <= 0 {
		count = defaultFeedCount
	}
	query := [][2]string{
		{"type", "0"},
		{"max_cursor", strconv.FormatInt(opts.MaxCursor, 10)},
		{"min_cursor", strconv.FormatInt(opts.MinCursor, 10)},
		{"count", strconv.Itoa(count)},
		{"pull_type", strconv.Itoa(opts.PullType)},
		{"feed_style", "0"},
		{"filter_warn", "0"},
		{"cached_item_num", "0"},
		{"address_book_access", "2"},
		{"gps_access", "2"},
		{"feed_recommend_req_index", strconv.Itoa(opts.FeedRecommendReqIndex)},
	}
	if len(opts.RecentGIDs) > 0 {
		query = append(query, [2]string{"recent_gids", strings.Join(opts.RecentGIDs, ",")})
	}
	if opts.RecentGIDsFirstTime > 0 {
		query = append(query, [2]string{"recent_gids_first_time", strconv.FormatInt(opts.RecentGIDsFirstTime, 10)})
	}
	if len(opts.ShowIDs) > 0 {
		query = append(query, [2]string{"show_ids", strings.Join(opts.ShowIDs, ",")})
	}
	if opts.LastReqID != "" {
		query = append(query, [2]string{"last_req_id", opts.LastReqID})
	}

	payload := map[string]any{}
	if len(opts.ClientExtra) > 0 {
		payload["client_extra"] = opts.ClientExtra
	}
	if len(opts.ClientCacheInfos) > 0 {
		payload["client_cache_infos"] = opts.ClientCacheInfos
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	raw, err := c.signedRequest(ctx, http.MethodPost, c.apiOrigin, feedPath, query, "application/json; charset=utf-8", bodyBytes)
	if err != nil {
		return nil, err
	}
	decoded, err := wirepb.DecodeFeedResponse(raw)
	if err != nil {
		return nil, err
	}
	if decoded.StatusCode != 0 {
		return nil, &APIError{
			HTTPStatus: 200,
			StatusCode: decoded.StatusCode,
			StatusMsg:  decoded.StatusMsg,
			Path:       feedPath,
		}
	}
	return model.FromWireFeed(decoded), nil
}

// FeedSessionState is an immutable snapshot of a FeedSession's progression state.
type FeedSessionState struct {
	Started             bool
	MaxCursor           int64
	MinCursor           int64
	ReqIndex            int
	RecentGIDs          []string
	RecentGIDsFirstTime int64
	ShowIDs             []string
	LastReqID           string
}

// FeedSession maintains Douyin recommendation feed state across pages:
// pull_type transitions (0 -> 2 on Next, 1 on Refresh), cursors, request index,
// bounded recent_gids/show_ids history, last_req_id, and client-side dedup.
type FeedSession struct {
	client *Client
	count  int

	mu                  sync.Mutex
	started             bool
	maxCursor           int64
	minCursor           int64
	reqIndex            int
	recentGIDs          []string
	recentGIDsFirstTime int64
	showIDs             []string
	lastReqID           string
	seen                map[string]struct{}
}

// NewFeedSession creates a stateful recommendation feed session.
func (c *Client) NewFeedSession() *FeedSession {
	return &FeedSession{
		client: c,
		count:  defaultFeedCount,
		seen:   make(map[string]struct{}),
	}
}

// SetCount configures the page size requested by subsequent Next/Refresh calls.
func (s *FeedSession) SetCount(count int) {
	if count <= 0 {
		return
	}
	s.mu.Lock()
	s.count = count
	s.mu.Unlock()
}

// Snapshot returns a copy of the session's current state.
func (s *FeedSession) Snapshot() FeedSessionState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return FeedSessionState{
		Started:             s.started,
		MaxCursor:           s.maxCursor,
		MinCursor:           s.minCursor,
		ReqIndex:            s.reqIndex,
		RecentGIDs:          append([]string(nil), s.recentGIDs...),
		RecentGIDsFirstTime: s.recentGIDsFirstTime,
		ShowIDs:             append([]string(nil), s.showIDs...),
		LastReqID:           s.lastReqID,
	}
}

// Next loads the next recommendation feed page.
// The first call uses pull_type=0 (cold start); subsequent calls use pull_type=2 (load more).
func (s *FeedSession) Next(ctx context.Context) (*model.FeedPage, error) {
	s.mu.Lock()
	pullType := 0
	if s.started {
		pullType = 2
	}
	opts := s.buildOptionsLocked(pullType)
	s.mu.Unlock()

	page, err := s.client.Feed(ctx, opts)
	if err != nil {
		return nil, err
	}
	return s.recordPage(page, false), nil
}

// Refresh pulls a fresh batch of recommendations using pull_type=1 while
// preserving recent_gids history to avoid repeating recently seen items.
func (s *FeedSession) Refresh(ctx context.Context) (*model.FeedPage, error) {
	s.mu.Lock()
	s.maxCursor = 0
	s.minCursor = 0
	opts := s.buildOptionsLocked(1)
	s.mu.Unlock()

	page, err := s.client.Feed(ctx, opts)
	if err != nil {
		return nil, err
	}
	return s.recordPage(page, true), nil
}

func (s *FeedSession) buildOptionsLocked(pullType int) FeedOptions {
	return FeedOptions{
		Count:                 s.count,
		PullType:              pullType,
		MaxCursor:             s.maxCursor,
		MinCursor:             s.minCursor,
		FeedRecommendReqIndex: s.reqIndex,
		RecentGIDs:            append([]string(nil), s.recentGIDs...),
		RecentGIDsFirstTime:   s.recentGIDsFirstTime,
		ShowIDs:               append([]string(nil), s.showIDs...),
		LastReqID:             s.lastReqID,
	}
}

func (s *FeedSession) recordPage(page *model.FeedPage, isRefresh bool) *model.FeedPage {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.started = true
	s.reqIndex++
	s.maxCursor = page.MaxCursor
	s.minCursor = page.MinCursor
	if page.RequestID != "" {
		s.lastReqID = page.RequestID
	} else if page.ImprID != "" {
		s.lastReqID = page.ImprID
	}

	if isRefresh {
		s.showIDs = nil
	}

	deduped := make([]model.Aweme, 0, len(page.Items))
	nowSec := s.client.now().Unix()
	for _, item := range page.Items {
		if item.ID != "" {
			if _, dup := s.seen[item.ID]; dup {
				continue
			}
			s.seen[item.ID] = struct{}{}
			if s.recentGIDsFirstTime == 0 {
				s.recentGIDsFirstTime = nowSec
			}
			s.recentGIDs = appendBounded(s.recentGIDs, item.ID, maxTrackedRecentGID)
			s.showIDs = appendBounded(s.showIDs, item.ID, maxTrackedRecentGID)
		}
		deduped = append(deduped, item)
	}

	cp := *page
	cp.Items = deduped
	return &cp
}

func appendBounded(list []string, val string, limit int) []string {
	list = append(list, val)
	if len(list) > limit {
		copy(list, list[len(list)-limit:])
		list = list[:limit]
	}
	return list
}
