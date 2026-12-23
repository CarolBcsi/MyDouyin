// Package model defines the public domain types returned by the opendy SDK.
package model

// Aweme represents a single Douyin post (video, photo album, or live card).
type Aweme struct {
	ID         string      `json:"id"`
	Desc       string      `json:"desc,omitempty"`
	CreateTime int64       `json:"create_time,omitempty"`
	AwemeType  int32       `json:"aweme_type,omitempty"`
	Duration   int32       `json:"duration,omitempty"`
	IsAd       bool        `json:"is_ad,omitempty"`
	Collected  bool        `json:"collected,omitempty"`
	Digged     bool        `json:"digged,omitempty"`
	Author     User        `json:"author"`
	Video      *Video      `json:"video,omitempty"`
	Music      *Music      `json:"music,omitempty"`
	PhotoAlbum *PhotoAlbum `json:"photo_album,omitempty"`
	LiveRoom   *LiveRoom   `json:"live_room,omitempty"`
	Stats      Statistics  `json:"stats"`
	Mix        *MixInfo    `json:"mix,omitempty"`
	Series     *SeriesInfo `json:"series,omitempty"`
	Chapters   []Chapter   `json:"chapters,omitempty"`
	CoCreators []CoCreator `json:"co_creators,omitempty"`
	TextExtras []TextExtra `json:"text_extra,omitempty"`
}

// PlayStream describes a playable media stream variant.
type PlayStream struct {
	URI      string   `json:"uri,omitempty"`
	URLs     []string `json:"urls,omitempty"`
	Width    int32    `json:"width,omitempty"`
	Height   int32    `json:"height,omitempty"`
	DataSize int64    `json:"data_size,omitempty"`
	GearName string   `json:"gear_name,omitempty"`
	Quality  int32    `json:"quality,omitempty"`
	BitRate  int32    `json:"bit_rate,omitempty"`
	IsH265   bool     `json:"is_h265,omitempty"`
	Format   string   `json:"format,omitempty"`
}

// FirstURL returns the first non-empty URL in the stream.
func (s PlayStream) FirstURL() string {
	for _, u := range s.URLs {
		if u != "" {
			return u
		}
	}
	return ""
}

// Video describes a video post's playback streams and covers.
type Video struct {
	Duration        int32        `json:"duration,omitempty"`
	Width           int32        `json:"width,omitempty"`
	Height          int32        `json:"height,omitempty"`
	Meta            string       `json:"meta,omitempty"`
	PlayAddr        PlayStream   `json:"play_addr"`
	CoverURL        string       `json:"cover_url,omitempty"`
	OriginCoverURL  string       `json:"origin_cover_url,omitempty"`
	DynamicCoverURL string       `json:"dynamic_cover_url,omitempty"`
	Streams         []PlayStream `json:"streams,omitempty"`
	SeekPreview     *SeekPreview `json:"seek_preview,omitempty"`
}

// SeekPreview is the small frames shown over a progress bar (big_thumbs):
// Count of them, one every Interval seconds, laid out Cols by Rows on the
// sheets at URLs. Douyin gives them for longer videos only.
type SeekPreview struct {
	Count    int32    `json:"count"`
	Width    int32    `json:"width"`
	Height   int32    `json:"height"`
	Cols     int32    `json:"cols"`
	Rows     int32    `json:"rows"`
	Interval float64  `json:"interval"`
	URLs     []string `json:"urls"`
}

// BestPlayURL returns the best available playback URL from Streams or PlayAddr.
func (v *Video) BestPlayURL() string {
	if v == nil {
		return ""
	}
	if u := v.PlayAddr.FirstURL(); u != "" {
		return u
	}
	for _, s := range v.Streams {
		if u := s.FirstURL(); u != "" {
			return u
		}
	}
	return ""
}

// PhotoAlbum groups the images (and optional background music) of a 图文 post.
type PhotoAlbum struct {
	Photos []Photo `json:"photos"`
	Music  *Music  `json:"music,omitempty"`
}

// Photo represents one image (and optional live-photo video clip) in a PhotoAlbum.
type Photo struct {
	URLs         []string `json:"urls,omitempty"`
	DownloadURLs []string `json:"download_urls,omitempty"`
	Width        int32    `json:"width,omitempty"`
	Height       int32    `json:"height,omitempty"`
	LiveVideo    *Video   `json:"live_video,omitempty"`
}

// FirstURL returns the first non-empty image URL.
func (p Photo) FirstURL() string {
	for _, u := range p.URLs {
		if u != "" {
			return u
		}
	}
	for _, u := range p.DownloadURLs {
		if u != "" {
			return u
		}
	}
	return ""
}

// Music describes the audio track attached to a post.
type Music struct {
	ID       int64    `json:"id,omitempty"`
	Title    string   `json:"title,omitempty"`
	Author   string   `json:"author,omitempty"`
	PlayURLs []string `json:"play_urls,omitempty"`
	Duration int32    `json:"duration,omitempty"`
}

// LiveRoom carries the room identifier and raw JSON payload of a live feed card.
type LiveRoom struct {
	RoomID  int64  `json:"room_id,omitempty"`
	RawData string `json:"raw_data,omitempty"`
}

// Statistics holds engagement counters on a post.
type Statistics struct {
	PlayCount    int64 `json:"play_count,omitempty"`
	DiggCount    int64 `json:"digg_count,omitempty"`
	CommentCount int64 `json:"comment_count,omitempty"`
	ShareCount   int64 `json:"share_count,omitempty"`
	CollectCount int64 `json:"collect_count,omitempty"`
}

// MixInfo identifies the collection (合集) a post belongs to.
type MixInfo struct {
	MixID     string `json:"mix_id,omitempty"`
	MixName   string `json:"mix_name,omitempty"`
	Episode   int64  `json:"episode,omitempty"`
	UpdatedTo int64  `json:"updated_to,omitempty"`
}

// SeriesInfo identifies the short drama series (短剧) a post belongs to.
type SeriesInfo struct {
	SeriesID  string `json:"series_id,omitempty"`
	Name      string `json:"name,omitempty"`
	Episode   int64  `json:"episode,omitempty"`
	UpdatedTo int64  `json:"updated_to,omitempty"`
}

// Chapter marks a timestamped section within a video.
type Chapter struct {
	Desc      string `json:"desc"`
	Timestamp int64  `json:"timestamp"`
}

// CoCreator represents a co-author credited on a post.
type CoCreator struct {
	UID          string   `json:"uid,omitempty"`
	SecUID       string   `json:"sec_uid,omitempty"`
	Nickname     string   `json:"nickname,omitempty"`
	RoleTitle    string   `json:"role_title,omitempty"`
	AvatarURL    string   `json:"avatar_url,omitempty"`
	AvatarURLs   []string `json:"avatar_urls,omitempty"`
	FollowStatus int32    `json:"follow_status,omitempty"`
}

// TextExtra annotates a hashtag or @mention span in a description or comment.
type TextExtra struct {
	Start   int32  `json:"start,omitempty"`
	End     int32  `json:"end,omitempty"`
	Type    int32  `json:"type,omitempty"`
	UserID  string `json:"user_id,omitempty"`
	SecUID  string `json:"sec_uid,omitempty"`
	Hashtag string `json:"hashtag,omitempty"`
}
