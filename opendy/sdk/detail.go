package sdk

import (
	"context"
	"fmt"
	"net/http"
	"strconv"

	"github.com/margbug01/opendy/sdk/model"
)

const (
	detailPath         = "/aweme/v1/aweme/detail/"
	commentListPath    = "/aweme/v2/comment/list/"
	commentRepliesPath = "/aweme/v1/comment/list/reply/"
	defaultPageCount   = 20
)

// VideoDetail fetches a single post by ID via GET /aweme/v1/aweme/detail/.
func (c *Client) VideoDetail(ctx context.Context, awemeID string) (*model.Aweme, error) {
	if awemeID == "" {
		return nil, fmt.Errorf("%w: aweme_id is required", ErrInvalidOptions)
	}
	query := [][2]string{
		{"aweme_id", awemeID},
	}
	body, err := c.signedRequest(ctx, http.MethodGet, c.detailOrigin, detailPath, query, "", nil)
	if err != nil {
		return nil, err
	}
	if err := checkJSONStatus(body, detailPath); err != nil {
		return nil, err
	}
	item, err := model.DecodeDetailJSON(body)
	if err != nil {
		return nil, err
	}
	if item == nil {
		return nil, ErrNotFound
	}
	return item, nil
}

// Comments fetches a page of top-level comments via GET /aweme/v2/comment/list/.
func (c *Client) Comments(ctx context.Context, awemeID string, cursor int64, count int) (*model.CommentPage, error) {
	if awemeID == "" {
		return nil, fmt.Errorf("%w: aweme_id is required", ErrInvalidOptions)
	}
	if count <= 0 {
		count = defaultPageCount
	}
	query := [][2]string{
		{"aweme_id", awemeID},
		{"cursor", strconv.FormatInt(cursor, 10)},
		{"count", strconv.Itoa(count)},
	}
	body, err := c.signedRequest(ctx, http.MethodGet, c.apiOrigin, commentListPath, query, "", nil)
	if err != nil {
		return nil, err
	}
	if err := checkJSONStatus(body, commentListPath); err != nil {
		return nil, err
	}
	return model.DecodeCommentListJSON(body)
}

// CommentReplies fetches replies to a comment via GET /aweme/v1/comment/list/reply/.
func (c *Client) CommentReplies(ctx context.Context, awemeID, commentID string, cursor int64, count int) (*model.CommentPage, error) {
	if awemeID == "" || commentID == "" {
		return nil, fmt.Errorf("%w: aweme_id and comment_id are required", ErrInvalidOptions)
	}
	if count <= 0 {
		count = defaultPageCount
	}
	query := [][2]string{
		{"item_id", awemeID},
		{"comment_id", commentID},
		{"cursor", strconv.FormatInt(cursor, 10)},
		{"count", strconv.Itoa(count)},
	}
	body, err := c.signedRequest(ctx, http.MethodGet, c.apiOrigin, commentRepliesPath, query, "", nil)
	if err != nil {
		return nil, err
	}
	if err := checkJSONStatus(body, commentRepliesPath); err != nil {
		return nil, err
	}
	return model.DecodeCommentListJSON(body)
}
