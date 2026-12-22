package model

// FeedPage is a single page of posts from recommend feed, user posts, or related feed.
type FeedPage struct {
	Items              []Aweme `json:"items"`
	MinCursor          int64   `json:"min_cursor,omitempty"`
	MaxCursor          int64   `json:"max_cursor,omitempty"`
	HasMore            bool    `json:"has_more"`
	RequestID          string  `json:"request_id,omitempty"`
	ImprID             string  `json:"impr_id,omitempty"`
	EnableReRank       bool    `json:"enable_re_rank,omitempty"`
	SatiParamForPitaya string  `json:"sati_param_for_pitaya,omitempty"`
}

// SearchPage is a single page of posts returned by general search.
type SearchPage struct {
	Items     []Aweme `json:"items"`
	Offset    int64   `json:"offset"`
	HasMore   bool    `json:"has_more"`
	RequestID string  `json:"request_id,omitempty"`
	ImprID    string  `json:"impr_id,omitempty"`
}

// StatsReport holds playback and watch-progress telemetry sent to /aweme/v1/aweme/stats/.
type StatsReport struct {
	ItemID             string `json:"item_id"`
	AwemeType          int32  `json:"aweme_type,omitempty"`
	PlayDelta          int    `json:"play_delta,omitempty"`
	TabType            int    `json:"tab_type,omitempty"`
	PreItemID          string `json:"pre_item_id,omitempty"`
	PreItemPlaytime    int64  `json:"pre_item_playtime,omitempty"`
	PreItemDuration    int64  `json:"pre_item_duration,omitempty"`
	PreItemProgress    int64  `json:"pre_item_progress,omitempty"`
	PreItemMaxProgress int64  `json:"pre_item_max_progress,omitempty"`
	PreItemIsFinish    int    `json:"pre_item_is_finish,omitempty"`
	PreItemSeen        int    `json:"pre_item_seen,omitempty"`
	RequestID          string `json:"request_id,omitempty"`
	PreImprID          string `json:"pre_impr_id,omitempty"`
	ImprOrder          int    `json:"impr_order,omitempty"`
	ActionTime         int64  `json:"action_time,omitempty"`
}

// DislikeOption configures a negative-feedback signal sent to /aweme/v1/commit/dislike/item/.
type DislikeOption struct {
	AwemeID         string `json:"aweme_id"`
	AuthorID        string `json:"author_id,omitempty"`
	DislikeReasonID string `json:"dislike_reason_id,omitempty"`
	Dimensions      string `json:"dimensions,omitempty"`
	ChannelID       int    `json:"channel_id,omitempty"`
}
