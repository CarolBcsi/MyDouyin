package sdk

import (
	"context"
	"fmt"
	"net/http"
	"strconv"

	"github.com/margbug01/opendy/sdk/model"
)

const (
	userProfilePath = "/aweme/v1/user/profile/other/"
	userPostsPath   = "/aweme/v1/aweme/post/"
)

// UserProfile fetches a user's public profile via GET /aweme/v1/user/profile/other/.
func (c *Client) UserProfile(ctx context.Context, secUserID string) (*model.AuthorProfile, error) {
	if secUserID == "" {
		return nil, fmt.Errorf("%w: sec_user_id is required", ErrInvalidOptions)
	}
	query := [][2]string{
		{"sec_user_id", secUserID},
	}
	body, err := c.signedRequest(ctx, http.MethodGet, c.detailOrigin, userProfilePath, query, "", nil)
	if err != nil {
		return nil, err
	}
	if err := checkJSONStatus(body, userProfilePath); err != nil {
		return nil, err
	}
	prof, err := model.DecodeAuthorProfileJSON(body)
	if err != nil {
		return nil, err
	}
	if prof == nil {
		return nil, ErrNotFound
	}
	return prof, nil
}

// UserPosts fetches a page of posts published by secUserID via GET /aweme/v1/aweme/post/.
func (c *Client) UserPosts(ctx context.Context, secUserID string, maxCursor int64, count int) (*model.FeedPage, error) {
	if secUserID == "" {
		return nil, fmt.Errorf("%w: sec_user_id is required", ErrInvalidOptions)
	}
	if count <= 0 {
		count = defaultPageCount
	}
	query := [][2]string{
		{"sec_user_id", secUserID},
		{"max_cursor", strconv.FormatInt(maxCursor, 10)},
		{"count", strconv.Itoa(count)},
		{"source", "0"},
		{"publish_video_strategy_type", "2"},
	}
	body, err := c.signedRequest(ctx, http.MethodGet, c.detailOrigin, userPostsPath, query, "", nil)
	if err != nil {
		return nil, err
	}
	if err := checkJSONStatus(body, userPostsPath); err != nil {
		return nil, err
	}
	return model.DecodeAwemeListJSON(body)
}
