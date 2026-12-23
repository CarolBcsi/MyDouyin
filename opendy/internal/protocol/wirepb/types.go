package wirepb

type FeedResponse struct {
	StatusCode         int32
	StatusMsg          string
	MinCursor          int64
	MaxCursor          int64
	HasMore            bool
	RequestID          string
	ImprID             string
	EnableReRank       bool
	SatiParamForPitaya string
	Items              []Aweme
}

type Aweme struct {
	ID            string
	Desc          string
	CreateTime    int64
	AwemeType     int32
	Duration      int32
	IsAd          bool
	CollectStatus int32
	UserDigged    int32
	Author        User
	Video         *Video
	Music         *Music
	Images        []Photo
	LiveRoom      *LiveRoom
	Stats         Statistics
	Mix           *MixInfo
	Series        *SeriesInfo
	Chapters      []Chapter
	CoCreators    []CoCreator
	TextExtras    []TextExtra
}

type User struct {
	UID          string
	SecUID       string
	Nickname     string
	Signature    string
	UniqueID     string
	ShortID      string
	AvatarURLs   []string
	FollowStatus int32
}

type URLAddr struct {
	URI      string
	URLs     []string
	Width    int32
	Height   int32
	DataSize int64
}

type BitRate struct {
	GearName string
	Quality  int32
	BitRate  int32
	IsH265   int32
	Format   string
	PlayAddr URLAddr
}

type Video struct {
	Duration     int32
	Width        int32
	Height       int32
	Meta         string
	PlayAddr     URLAddr
	Cover        URLAddr
	OriginCover  URLAddr
	DynamicCover URLAddr
	BitRates     []BitRate
	BigThumbs    []BigThumb
}

// BigThumb is a video's seek preview: Count frames, one every Interval
// seconds, laid out Cols by Rows on the sheets at URLs.
type BigThumb struct {
	Count         int32
	Width, Height int32 // a frame's pixels
	Cols, Rows    int32
	Interval      float64
	URLs          []string
}

type Photo struct {
	URLs         []string
	DownloadURLs []string
	Width        int32
	Height       int32
	LiveVideo    *Video
}

type Music struct {
	ID       int64
	Title    string
	Author   string
	PlayURLs []string
	Duration int32
}

type LiveRoom struct {
	RoomID  int64
	RawData string
}

type Statistics struct {
	PlayCount    int64
	DiggCount    int64
	CommentCount int64
	ShareCount   int64
	CollectCount int64
}

type MixInfo struct {
	MixID     string
	MixName   string
	Episode   int64
	UpdatedTo int64
}

type SeriesInfo struct {
	SeriesID  string
	Name      string
	Episode   int64
	UpdatedTo int64
}

type Chapter struct {
	Desc      string
	Timestamp int64
}

type CoCreator struct {
	UID          string
	SecUID       string
	Nickname     string
	RoleTitle    string
	AvatarURLs   []string
	FollowStatus int32
}

type TextExtra struct {
	Start   int32
	End     int32
	Type    int32
	UserID  string
	SecUID  string
	Hashtag string
}
