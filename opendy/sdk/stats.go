package sdk

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/margbug01/opendy/sdk/model"
)

const (
	statsPath   = "/aweme/v1/aweme/stats/"
	skipPath    = "/aweme/v1/commit/item/skip/"
	dislikePath = "/aweme/v1/commit/dislike/item/"
)

// ReportStats posts playback and watch-progress telemetry to POST /aweme/v1/aweme/stats/.
func (c *Client) ReportStats(ctx context.Context, report model.StatsReport) error {
	if report.ItemID == "" {
		return fmt.Errorf("%w: stats report item_id is required", ErrInvalidOptions)
	}
	form := url.Values{}
	form.Set("item_id", report.ItemID)
	form.Set("aweme_type", strconv.FormatInt(int64(report.AwemeType), 10))
	if report.PlayDelta > 0 {
		form.Set("play_delta", strconv.Itoa(report.PlayDelta))
	} else {
		form.Set("play_delta", "1")
	}
	form.Set("tab_type", strconv.Itoa(report.TabType))
	if report.PreItemID != "" {
		form.Set("pre_item_id", report.PreItemID)
	}
	if report.PreItemPlaytime > 0 {
		form.Set("pre_item_playtime", strconv.FormatInt(report.PreItemPlaytime, 10))
	}
	if report.PreItemDuration > 0 {
		form.Set("pre_item_duration", strconv.FormatInt(report.PreItemDuration, 10))
	}
	if report.PreItemProgress > 0 {
		form.Set("pre_item_progress", strconv.FormatInt(report.PreItemProgress, 10))
	}
	if report.PreItemMaxProgress > 0 {
		form.Set("pre_item_max_progress", strconv.FormatInt(report.PreItemMaxProgress, 10))
	}
	if report.PreItemIsFinish != 0 {
		form.Set("pre_item_is_finish", strconv.Itoa(report.PreItemIsFinish))
	}
	if report.PreItemSeen != 0 {
		form.Set("pre_item_seen", strconv.Itoa(report.PreItemSeen))
	}
	if report.RequestID != "" {
		form.Set("request_id", report.RequestID)
	}
	if report.PreImprID != "" {
		form.Set("pre_impr_id", report.PreImprID)
	}
	if report.ImprOrder > 0 {
		form.Set("impr_order", strconv.Itoa(report.ImprOrder))
	}
	actionTime := report.ActionTime
	if actionTime <= 0 {
		actionTime = c.now().Unix()
	}
	form.Set("action_time", strconv.FormatInt(actionTime, 10))

	body, err := c.signedRequest(ctx, http.MethodPost, c.apiOrigin, statsPath, nil, "application/x-www-form-urlencoded", []byte(form.Encode()))
	if err != nil {
		return err
	}
	return checkJSONStatus(body, statsPath)
}

// ReportSkip reports a quick-skip signal to POST /aweme/v1/commit/item/skip/.
func (c *Client) ReportSkip(ctx context.Context, awemeID string) error {
	if awemeID == "" {
		return fmt.Errorf("%w: aweme_id is required", ErrInvalidOptions)
	}
	form := url.Values{}
	form.Set("aweme_id", awemeID)
	form.Set("item_id", awemeID)

	body, err := c.signedRequest(ctx, http.MethodPost, c.apiOrigin, skipPath, nil, "application/x-www-form-urlencoded", []byte(form.Encode()))
	if err != nil {
		return err
	}
	return checkJSONStatus(body, skipPath)
}

// Dislike sends a negative-feedback signal to POST /aweme/v1/commit/dislike/item/.
func (c *Client) Dislike(ctx context.Context, opt model.DislikeOption) error {
	if opt.AwemeID == "" {
		return fmt.Errorf("%w: aweme_id is required", ErrInvalidOptions)
	}
	form := url.Values{}
	form.Set("aweme_id", opt.AwemeID)
	if opt.AuthorID != "" {
		form.Set("author_id", opt.AuthorID)
	}
	if opt.DislikeReasonID != "" {
		form.Set("dislike_reason_id", opt.DislikeReasonID)
	}
	if opt.Dimensions != "" {
		form.Set("dimensions", opt.Dimensions)
	}
	if opt.ChannelID != 0 {
		form.Set("channel_id", strconv.Itoa(opt.ChannelID))
	}

	body, err := c.signedRequest(ctx, http.MethodPost, c.apiOrigin, dislikePath, nil, "application/x-www-form-urlencoded", []byte(form.Encode()))
	if err != nil {
		return err
	}
	return checkJSONStatus(body, dislikePath)
}
