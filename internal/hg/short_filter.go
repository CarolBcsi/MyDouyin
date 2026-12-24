package hg

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"strconv"
	"strings"

	"github.com/beilunyang/openhongguo/sdk"

	"douyin/internal/hg/hgsign"
)

const shortFilterPath = "/reading/distribution/category/landpage/v1/"

type shortFilterPicksKey struct{}

// withShortFilterPicks has the 分类 request sent under ctx select picks.
func withShortFilterPicks(ctx context.Context, picks map[string][]string) context.Context {
	return context.WithValue(ctx, shortFilterPicksKey{}, picks)
}

// applyShortFilterPicks returns req, or for a 分类 request under
// withShortFilterPicks a copy that selects the picks, signed again as the
// signature covers the body.
func applyShortFilterPicks(ctx context.Context, req *sdk.Request) (*sdk.Request, error) {
	picks, _ := ctx.Value(shortFilterPicksKey{}).(map[string][]string)
	base, rawQuery, _ := strings.Cut(req.URL, "?")
	if len(picks) == 0 || !strings.HasSuffix(base, shortFilterPath) {
		return req, nil
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(req.Body, &body); err != nil {
		return nil, fmt.Errorf("hg: short filter body: %w", err)
	}
	items := map[string][]string{}
	if err := json.Unmarshal(body["select_items"], &items); err != nil {
		return nil, fmt.Errorf("hg: short filter select_items: %w", err)
	}
	maps.Copy(items, picks)
	var err error
	if body["select_items"], err = json.Marshal(items); err != nil {
		return nil, err
	}
	wire, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	// The query goes out in the order the SDK wrote it; signing adds the
	// two time fields again.
	var pairs [][2]string
	values := map[string]string{}
	for part := range strings.SplitSeq(rawQuery, "&") {
		k, v, _ := strings.Cut(part, "=")
		if k, err = url.QueryUnescape(k); err != nil {
			return nil, err
		}
		if v, err = url.QueryUnescape(v); err != nil {
			return nil, err
		}
		values[k] = v
		if k != "ts" && k != "_rticket" {
			pairs = append(pairs, [2]string{k, v})
		}
	}
	ticket, err := strconv.ParseInt(values["_rticket"], 10, 64)
	if err != nil {
		return nil, fmt.Errorf("hg: short filter ticket: %w", err)
	}
	query, signed := hgsign.SignPOST(shortFilterPath, pairs, ticket, values["device_id"], values["version_name"], wire, nil)
	out := *req
	out.URL, out.Body = base+"?"+query, wire
	out.Headers = maps.Clone(req.Headers)
	maps.Copy(out.Headers, signed)
	return &out, nil
}
