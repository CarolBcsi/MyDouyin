package sdk

import (
	"context"
	"fmt"
	"net/http"
	"strconv"

	"github.com/margbug01/opendy/sdk/model"
)

const relatedFeedPath = "/aweme/v1/related/feed/"

// RelatedFeed fetches posts related to awemeID via GET /aweme/v1/related/feed/.
func (c *Client) RelatedFeed(ctx context.Context, awemeID string, count, pullType int) (*model.FeedPage, error) {
	if awemeID == "" {
		return nil, fmt.Errorf("%w: aweme_id is required", ErrInvalidOptions)
	}
	if count <= 0 {
		count = defaultPageCount
	}
	query := [][2]string{
		{"aweme_id", awemeID},
		{"count", strconv.Itoa(count)},
		{"pull_type", strconv.Itoa(pullType)},
	}
	body, err := c.signedRequest(ctx, http.MethodGet, c.apiOrigin, relatedFeedPath, query, "", nil)
	if err != nil {
		return nil, err
	}
	if err := checkJSONStatus(body, relatedFeedPath); err != nil {
		return nil, err
	}
	return model.DecodeAwemeListJSON(body)
}
