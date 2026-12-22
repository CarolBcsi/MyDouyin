package sdk

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/margbug01/opendy/sdk/model"
)

const generalSearchPath = "/aweme/v1/general/search/single/"

// Search queries Douyin general search via GET /aweme/v1/general/search/single/.
// Returns ErrNeedLogin when the server responds with status_code=2483.
func (c *Client) Search(ctx context.Context, keyword string, offset, count int) (*model.SearchPage, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, fmt.Errorf("%w: keyword is required", ErrInvalidOptions)
	}
	if count <= 0 {
		count = defaultPageCount
	}
	if offset < 0 {
		offset = 0
	}
	query := [][2]string{
		{"keyword", keyword},
		{"offset", strconv.Itoa(offset)},
		{"count", strconv.Itoa(count)},
		{"search_source", "normal_search"},
		{"hot_search", "0"},
		{"is_pull_refresh", "0"},
		{"search_channel", "aweme_general"},
	}
	body, err := c.signedRequest(ctx, http.MethodGet, c.apiOrigin, generalSearchPath, query, "", nil)
	if err != nil {
		return nil, err
	}
	if err := checkJSONStatus(body, generalSearchPath); err != nil {
		return nil, err
	}
	return model.DecodeSearchJSON(body)
}
