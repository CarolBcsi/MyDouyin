package model

// User represents a Douyin account summary attached to posts and comments.
type User struct {
	UID          string   `json:"uid,omitempty"`
	SecUID       string   `json:"sec_uid,omitempty"`
	Nickname     string   `json:"nickname,omitempty"`
	Signature    string   `json:"signature,omitempty"`
	UniqueID     string   `json:"unique_id,omitempty"`
	ShortID      string   `json:"short_id,omitempty"`
	AvatarURL    string   `json:"avatar_url,omitempty"`
	AvatarURLs   []string `json:"avatar_urls,omitempty"`
	FollowStatus int32    `json:"follow_status,omitempty"`
}

// Handle returns the user's display handle (UniqueID if set, else ShortID).
func (u User) Handle() string {
	if u.UniqueID != "" {
		return u.UniqueID
	}
	return u.ShortID
}

// AuthorProfile represents a full user profile returned by profile endpoints.
type AuthorProfile struct {
	User
	FollowingCount  int64  `json:"following_count,omitempty"`
	FollowerCount   int64  `json:"follower_count,omitempty"`
	TotalFavorited  int64  `json:"total_favorited,omitempty"`
	AwemeCount      int64  `json:"aweme_count,omitempty"`
	FavoritingCount int64  `json:"favoriting_count,omitempty"`
	IPLocation      string `json:"ip_location,omitempty"`
	LiveStatus      int32  `json:"live_status,omitempty"`
	RoomID          string `json:"room_id,omitempty"`
	RoomData        string `json:"room_data,omitempty"`
}
