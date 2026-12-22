package model

// Comment represents a single comment or reply on a post.
type Comment struct {
	ID              string      `json:"id"`
	AwemeID         string      `json:"aweme_id,omitempty"`
	Text            string      `json:"text"`
	User            User        `json:"user"`
	DiggCount       int64       `json:"digg_count,omitempty"`
	ReplyTotal      int64       `json:"reply_total,omitempty"`
	CreateTime      int64       `json:"create_time,omitempty"`
	IPLabel         string      `json:"ip_label,omitempty"`
	ReplyToUsername string      `json:"reply_to_username,omitempty"`
	ReplyToSecUID   string      `json:"reply_to_sec_uid,omitempty"`
	Digged          bool        `json:"digged,omitempty"`
	ImageURLs       []string    `json:"image_urls,omitempty"`
	TextExtras      []TextExtra `json:"text_extra,omitempty"`
	ReplyIDs        []string    `json:"reply_ids,omitempty"`
}

// CommentPage is one cursor page of comments or comment replies.
type CommentPage struct {
	Comments []Comment `json:"comments"`
	Cursor   int64     `json:"cursor"`
	HasMore  bool      `json:"has_more"`
	Total    int64     `json:"total,omitempty"`
}
