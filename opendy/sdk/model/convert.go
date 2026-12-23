package model

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/margbug01/opendy/internal/protocol/wirepb"
)

// FromWireFeed converts a decoded Protobuf FeedResponse into a domain FeedPage.
func FromWireFeed(resp *wirepb.FeedResponse) *FeedPage {
	if resp == nil {
		return &FeedPage{}
	}
	page := &FeedPage{
		MinCursor:          resp.MinCursor,
		MaxCursor:          resp.MaxCursor,
		HasMore:            resp.HasMore,
		RequestID:          resp.RequestID,
		ImprID:             resp.ImprID,
		EnableReRank:       resp.EnableReRank,
		SatiParamForPitaya: resp.SatiParamForPitaya,
	}
	if len(resp.Items) > 0 {
		page.Items = make([]Aweme, 0, len(resp.Items))
		for _, item := range resp.Items {
			page.Items = append(page.Items, FromWireAweme(item))
		}
	}
	return page
}

// FromWireAweme converts a wirepb.Aweme into a domain Aweme.
func FromWireAweme(w wirepb.Aweme) Aweme {
	a := Aweme{
		ID:         w.ID,
		Desc:       w.Desc,
		CreateTime: w.CreateTime,
		AwemeType:  w.AwemeType,
		Duration:   w.Duration,
		IsAd:       w.IsAd,
		Collected:  w.CollectStatus != 0,
		Digged:     w.UserDigged != 0,
		Author:     fromWireUser(w.Author),
		Stats: Statistics{
			PlayCount:    w.Stats.PlayCount,
			DiggCount:    w.Stats.DiggCount,
			CommentCount: w.Stats.CommentCount,
			ShareCount:   w.Stats.ShareCount,
			CollectCount: w.Stats.CollectCount,
		},
	}
	if w.Video != nil {
		a.Video = fromWireVideo(w.Video)
		if a.Duration == 0 {
			a.Duration = a.Video.Duration
		}
	}
	if w.Music != nil {
		a.Music = &Music{
			ID:       w.Music.ID,
			Title:    w.Music.Title,
			Author:   w.Music.Author,
			PlayURLs: cloneStrings(w.Music.PlayURLs),
			Duration: w.Music.Duration,
		}
	}
	if len(w.Images) > 0 {
		photos := make([]Photo, 0, len(w.Images))
		for _, img := range w.Images {
			p := Photo{
				URLs:         cloneStrings(img.URLs),
				DownloadURLs: cloneStrings(img.DownloadURLs),
				Width:        img.Width,
				Height:       img.Height,
			}
			if img.LiveVideo != nil {
				p.LiveVideo = fromWireVideo(img.LiveVideo)
			}
			photos = append(photos, p)
		}
		a.PhotoAlbum = &PhotoAlbum{Photos: photos, Music: a.Music}
	}
	if w.LiveRoom != nil {
		a.LiveRoom = &LiveRoom{
			RoomID:  w.LiveRoom.RoomID,
			RawData: w.LiveRoom.RawData,
		}
	}
	if w.Mix != nil {
		a.Mix = &MixInfo{
			MixID:     w.Mix.MixID,
			MixName:   w.Mix.MixName,
			Episode:   w.Mix.Episode,
			UpdatedTo: w.Mix.UpdatedTo,
		}
	}
	if w.Series != nil {
		a.Series = &SeriesInfo{
			SeriesID:  w.Series.SeriesID,
			Name:      w.Series.Name,
			Episode:   w.Series.Episode,
			UpdatedTo: w.Series.UpdatedTo,
		}
	}
	if len(w.Chapters) > 0 {
		a.Chapters = make([]Chapter, 0, len(w.Chapters))
		for _, ch := range w.Chapters {
			a.Chapters = append(a.Chapters, Chapter{Desc: ch.Desc, Timestamp: ch.Timestamp})
		}
	}
	if len(w.CoCreators) > 0 {
		a.CoCreators = make([]CoCreator, 0, len(w.CoCreators))
		for _, cc := range w.CoCreators {
			a.CoCreators = append(a.CoCreators, CoCreator{
				UID:          cc.UID,
				SecUID:       cc.SecUID,
				Nickname:     cc.Nickname,
				RoleTitle:    cc.RoleTitle,
				AvatarURL:    firstString(cc.AvatarURLs),
				AvatarURLs:   cloneStrings(cc.AvatarURLs),
				FollowStatus: cc.FollowStatus,
			})
		}
	}
	if len(w.TextExtras) > 0 {
		a.TextExtras = make([]TextExtra, 0, len(w.TextExtras))
		for _, te := range w.TextExtras {
			a.TextExtras = append(a.TextExtras, TextExtra{
				Start:   te.Start,
				End:     te.End,
				Type:    te.Type,
				UserID:  te.UserID,
				SecUID:  te.SecUID,
				Hashtag: te.Hashtag,
			})
		}
	}
	return a
}

func fromWireUser(u wirepb.User) User {
	return User{
		UID:          u.UID,
		SecUID:       u.SecUID,
		Nickname:     u.Nickname,
		Signature:    u.Signature,
		UniqueID:     u.UniqueID,
		ShortID:      u.ShortID,
		AvatarURL:    firstString(u.AvatarURLs),
		AvatarURLs:   cloneStrings(u.AvatarURLs),
		FollowStatus: u.FollowStatus,
	}
}

func fromWireVideo(v *wirepb.Video) *Video {
	if v == nil {
		return nil
	}
	out := &Video{
		Duration:        v.Duration,
		Width:           v.Width,
		Height:          v.Height,
		Meta:            v.Meta,
		PlayAddr:        fromWireURLAddr(v.PlayAddr),
		CoverURL:        firstString(v.Cover.URLs),
		OriginCoverURL:  firstString(v.OriginCover.URLs),
		DynamicCoverURL: firstString(v.DynamicCover.URLs),
	}
	if len(v.BitRates) > 0 {
		out.Streams = make([]PlayStream, 0, len(v.BitRates))
		for _, br := range v.BitRates {
			ps := fromWireURLAddr(br.PlayAddr)
			ps.GearName = br.GearName
			ps.Quality = br.Quality
			ps.BitRate = br.BitRate
			ps.IsH265 = br.IsH265 != 0
			ps.Format = br.Format
			out.Streams = append(out.Streams, ps)
		}
	}
	if len(v.BigThumbs) > 0 {
		t := v.BigThumbs[0]
		out.SeekPreview = &SeekPreview{Count: t.Count, Width: t.Width, Height: t.Height, Cols: t.Cols, Rows: t.Rows,
			Interval: t.Interval, URLs: cloneStrings(t.URLs)}
	}
	return out
}

func fromWireURLAddr(a wirepb.URLAddr) PlayStream {
	return PlayStream{
		URI:      a.URI,
		URLs:     cloneStrings(a.URLs),
		Width:    a.Width,
		Height:   a.Height,
		DataSize: a.DataSize,
	}
}

// --- JSON wire decoding for Douyin App JSON endpoints ---

type flexString string

func (s *flexString) UnmarshalJSON(data []byte) error {
	raw := strings.TrimSpace(string(data))
	if raw == "" || raw == "null" {
		*s = ""
		return nil
	}
	if raw[0] == '"' {
		var str string
		if err := json.Unmarshal(data, &str); err != nil {
			return err
		}
		*s = flexString(str)
		return nil
	}
	*s = flexString(raw)
	return nil
}

type flexBool bool

func (b *flexBool) UnmarshalJSON(data []byte) error {
	raw := strings.TrimSpace(string(data))
	switch raw {
	case "", "null", "false", "0", `"0"`, `"false"`:
		*b = false
		return nil
	case "true", "1", `"1"`, `"true"`:
		*b = true
		return nil
	}
	n, err := strconv.ParseInt(strings.Trim(raw, `"`), 10, 64)
	if err == nil {
		*b = n != 0
		return nil
	}
	return fmt.Errorf("invalid bool value %s", raw)
}

type flexInt64 int64

func (n *flexInt64) UnmarshalJSON(data []byte) error {
	raw := strings.TrimSpace(string(data))
	if raw == "" || raw == "null" || raw == `""` {
		*n = 0
		return nil
	}
	raw = strings.Trim(raw, `"`)
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return err
	}
	*n = flexInt64(v)
	return nil
}

type rawURLAddr struct {
	URI      string   `json:"uri"`
	URLs     []string `json:"url_list"`
	Width    int32    `json:"width"`
	Height   int32    `json:"height"`
	DataSize int64    `json:"data_size"`
}

func (a rawURLAddr) first() string { return firstString(a.URLs) }

func (a rawURLAddr) toStream() PlayStream {
	return PlayStream{
		URI:      a.URI,
		URLs:     cloneStrings(a.URLs),
		Width:    a.Width,
		Height:   a.Height,
		DataSize: a.DataSize,
	}
}

type rawUser struct {
	UID          flexString `json:"uid"`
	SecUID       string     `json:"sec_uid"`
	Nickname     string     `json:"nickname"`
	Signature    string     `json:"signature"`
	UniqueID     string     `json:"unique_id"`
	ShortID      flexString `json:"short_id"`
	AvatarThumb  rawURLAddr `json:"avatar_thumb"`
	AvatarMedium rawURLAddr `json:"avatar_medium"`
	AvatarLarger rawURLAddr `json:"avatar_larger"`
	FollowStatus int32      `json:"follow_status"`
}

func (u rawUser) toModel() User {
	urls := u.AvatarThumb.URLs
	if len(urls) == 0 {
		urls = u.AvatarMedium.URLs
	}
	if len(urls) == 0 {
		urls = u.AvatarLarger.URLs
	}
	return User{
		UID:          string(u.UID),
		SecUID:       u.SecUID,
		Nickname:     u.Nickname,
		Signature:    u.Signature,
		UniqueID:     u.UniqueID,
		ShortID:      string(u.ShortID),
		AvatarURL:    firstString(urls),
		AvatarURLs:   cloneStrings(urls),
		FollowStatus: u.FollowStatus,
	}
}

type rawBitRate struct {
	GearName  string     `json:"gear_name"`
	Quality   int32      `json:"quality_type"`
	BitRate   int32      `json:"bit_rate"`
	IsH265    int32      `json:"is_h265"`
	IsByteVC1 int32      `json:"is_bytevc1"`
	Format    string     `json:"format"`
	PlayAddr  rawURLAddr `json:"play_addr"`
}

type rawVideo struct {
	Duration     int32        `json:"duration"`
	Width        int32        `json:"width"`
	Height       int32        `json:"height"`
	Meta         string       `json:"meta"`
	PlayAddr     rawURLAddr   `json:"play_addr"`
	Cover        rawURLAddr   `json:"cover"`
	OriginCover  rawURLAddr   `json:"origin_cover"`
	DynamicCover rawURLAddr   `json:"dynamic_cover"`
	BitRates     []rawBitRate `json:"bit_rate"`
}

func (v *rawVideo) toModel() *Video {
	if v == nil {
		return nil
	}
	if v.Duration == 0 && len(v.PlayAddr.URLs) == 0 && len(v.BitRates) == 0 && len(v.Cover.URLs) == 0 {
		return nil
	}
	out := &Video{
		Duration:        v.Duration,
		Width:           v.Width,
		Height:          v.Height,
		Meta:            v.Meta,
		PlayAddr:        v.PlayAddr.toStream(),
		CoverURL:        v.Cover.first(),
		OriginCoverURL:  v.OriginCover.first(),
		DynamicCoverURL: v.DynamicCover.first(),
	}
	if len(v.BitRates) > 0 {
		out.Streams = make([]PlayStream, 0, len(v.BitRates))
		for _, br := range v.BitRates {
			ps := br.PlayAddr.toStream()
			ps.GearName = br.GearName
			ps.Quality = br.Quality
			ps.BitRate = br.BitRate
			ps.IsH265 = br.IsH265 != 0 || br.IsByteVC1 != 0
			ps.Format = br.Format
			out.Streams = append(out.Streams, ps)
		}
	}
	return out
}

type rawTextExtra struct {
	Start   int32      `json:"start"`
	End     int32      `json:"end"`
	Type    int32      `json:"type"`
	UserID  flexString `json:"user_id"`
	SecUID  string     `json:"sec_uid"`
	Hashtag string     `json:"hashtag_name"`
}

func toTextExtras(raw []rawTextExtra) []TextExtra {
	if len(raw) == 0 {
		return nil
	}
	out := make([]TextExtra, 0, len(raw))
	for _, te := range raw {
		out = append(out, TextExtra{
			Start:   te.Start,
			End:     te.End,
			Type:    te.Type,
			UserID:  string(te.UserID),
			SecUID:  te.SecUID,
			Hashtag: te.Hashtag,
		})
	}
	return out
}

type rawAweme struct {
	ID          flexString `json:"aweme_id"`
	Desc        string     `json:"desc"`
	CreateTime  int64      `json:"create_time"`
	AwemeType   int32      `json:"aweme_type"`
	Duration    int32      `json:"duration"`
	IsAds       bool       `json:"is_ads"`
	CollectStat int32      `json:"collect_stat"`
	UserDigged  int32      `json:"user_digged"`
	Author      rawUser    `json:"author"`
	Video       *rawVideo  `json:"video"`
	Music       *struct {
		ID       flexInt64  `json:"id"`
		Title    string     `json:"title"`
		Author   string     `json:"author"`
		PlayURL  rawURLAddr `json:"play_url"`
		Duration int32      `json:"duration"`
	} `json:"music"`
	Images []struct {
		URLs          []string  `json:"url_list"`
		DownloadURLs  []string  `json:"download_url_list"`
		CleanDownload []string  `json:"watermark_free_download_url_list"`
		Width         int32     `json:"width"`
		Height        int32     `json:"height"`
		Video         *rawVideo `json:"video"`
	} `json:"images"`
	CellRoom *struct {
		RoomID  flexInt64 `json:"room_id"`
		RawData string    `json:"rawdata"`
	} `json:"cell_room"`
	Stats struct {
		PlayCount    int64 `json:"play_count"`
		DiggCount    int64 `json:"digg_count"`
		CommentCount int64 `json:"comment_count"`
		ShareCount   int64 `json:"share_count"`
		CollectCount int64 `json:"collect_count"`
	} `json:"statistics"`
	Mix *struct {
		MixID   flexString `json:"mix_id"`
		MixName string     `json:"mix_name"`
		Statis  struct {
			CurrentEpisode   int64 `json:"current_episode"`
			UpdatedToEpisode int64 `json:"updated_to_episode"`
		} `json:"statis"`
	} `json:"mix_info"`
	Series *struct {
		SeriesID   flexString `json:"series_id"`
		SeriesName string     `json:"series_name"`
		Stats      struct {
			CurrentEpisode   int64 `json:"current_episode"`
			UpdatedToEpisode int64 `json:"updated_to_episode"`
		} `json:"stats"`
	} `json:"series_info"`
	Chapters []struct {
		Desc      string `json:"desc"`
		Timestamp int64  `json:"timestamp"`
	} `json:"chapter_list"`
	Cooperation *struct {
		CoCreators []struct {
			UID          flexString `json:"uid"`
			SecUID       string     `json:"sec_uid"`
			Nickname     string     `json:"nickname"`
			RoleTitle    string     `json:"role_title"`
			AvatarThumb  rawURLAddr `json:"avatar_thumb"`
			FollowStatus int32      `json:"follow_status"`
		} `json:"co_creators"`
	} `json:"cooperation_info"`
	TextExtra []rawTextExtra `json:"text_extra"`
}

func (r rawAweme) toModel() Aweme {
	a := Aweme{
		ID:         string(r.ID),
		Desc:       r.Desc,
		CreateTime: r.CreateTime,
		AwemeType:  r.AwemeType,
		Duration:   r.Duration,
		IsAd:       r.IsAds,
		Collected:  r.CollectStat != 0,
		Digged:     r.UserDigged != 0,
		Author:     r.Author.toModel(),
		Stats: Statistics{
			PlayCount:    r.Stats.PlayCount,
			DiggCount:    r.Stats.DiggCount,
			CommentCount: r.Stats.CommentCount,
			ShareCount:   r.Stats.ShareCount,
			CollectCount: r.Stats.CollectCount,
		},
		TextExtras: toTextExtras(r.TextExtra),
	}
	if r.Video != nil {
		a.Video = r.Video.toModel()
		if a.Duration == 0 && a.Video != nil {
			a.Duration = a.Video.Duration
		}
	}
	if r.Music != nil {
		a.Music = &Music{
			ID:       int64(r.Music.ID),
			Title:    r.Music.Title,
			Author:   r.Music.Author,
			PlayURLs: cloneStrings(r.Music.PlayURL.URLs),
			Duration: r.Music.Duration,
		}
	}
	if len(r.Images) > 0 {
		photos := make([]Photo, 0, len(r.Images))
		for _, img := range r.Images {
			dl := img.CleanDownload
			if len(dl) == 0 {
				dl = img.DownloadURLs
			}
			photos = append(photos, Photo{
				URLs:         cloneStrings(img.URLs),
				DownloadURLs: cloneStrings(dl),
				Width:        img.Width,
				Height:       img.Height,
				LiveVideo:    img.Video.toModel(),
			})
		}
		a.PhotoAlbum = &PhotoAlbum{Photos: photos, Music: a.Music}
	}
	if r.CellRoom != nil {
		a.LiveRoom = &LiveRoom{
			RoomID:  int64(r.CellRoom.RoomID),
			RawData: r.CellRoom.RawData,
		}
	}
	if r.Mix != nil {
		a.Mix = &MixInfo{
			MixID:     string(r.Mix.MixID),
			MixName:   r.Mix.MixName,
			Episode:   r.Mix.Statis.CurrentEpisode,
			UpdatedTo: r.Mix.Statis.UpdatedToEpisode,
		}
	}
	if r.Series != nil {
		a.Series = &SeriesInfo{
			SeriesID:  string(r.Series.SeriesID),
			Name:      r.Series.SeriesName,
			Episode:   r.Series.Stats.CurrentEpisode,
			UpdatedTo: r.Series.Stats.UpdatedToEpisode,
		}
	}
	if len(r.Chapters) > 0 {
		a.Chapters = make([]Chapter, 0, len(r.Chapters))
		for _, ch := range r.Chapters {
			a.Chapters = append(a.Chapters, Chapter{Desc: ch.Desc, Timestamp: ch.Timestamp})
		}
	}
	if r.Cooperation != nil && len(r.Cooperation.CoCreators) > 0 {
		a.CoCreators = make([]CoCreator, 0, len(r.Cooperation.CoCreators))
		for _, cc := range r.Cooperation.CoCreators {
			a.CoCreators = append(a.CoCreators, CoCreator{
				UID:          string(cc.UID),
				SecUID:       cc.SecUID,
				Nickname:     cc.Nickname,
				RoleTitle:    cc.RoleTitle,
				AvatarURL:    cc.AvatarThumb.first(),
				AvatarURLs:   cloneStrings(cc.AvatarThumb.URLs),
				FollowStatus: cc.FollowStatus,
			})
		}
	}
	return a
}

// DecodeDetailJSON decodes a /aweme/v1/aweme/detail/ JSON response into an Aweme.
// Returns (nil, nil) when the response contains no aweme_detail.
func DecodeDetailJSON(data []byte) (*Aweme, error) {
	var resp struct {
		AwemeDetail *rawAweme `json:"aweme_detail"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	if resp.AwemeDetail == nil || resp.AwemeDetail.ID == "" {
		return nil, nil
	}
	item := resp.AwemeDetail.toModel()
	return &item, nil
}

// DecodeCommentListJSON decodes /aweme/v2/comment/list/ or /aweme/v1/comment/list/reply/ JSON.
func DecodeCommentListJSON(data []byte) (*CommentPage, error) {
	var resp struct {
		Comments []struct {
			CID             flexString     `json:"cid"`
			AwemeID         flexString     `json:"aweme_id"`
			Text            string         `json:"text"`
			User            rawUser        `json:"user"`
			DiggCount       int64          `json:"digg_count"`
			ReplyTotal      int64          `json:"reply_comment_total"`
			CreateTime      int64          `json:"create_time"`
			IPLabel         string         `json:"ip_label"`
			ReplyToUsername string         `json:"reply_to_username"`
			ReplyToSecUID   string         `json:"reply_to_user_sec_id"`
			UserDigged      int32          `json:"user_digged"`
			TextExtra       []rawTextExtra `json:"text_extra"`
			ImageList       []struct {
				Origin rawURLAddr `json:"origin_url"`
				Medium rawURLAddr `json:"medium_url"`
				Thumb  rawURLAddr `json:"thumb_url"`
			} `json:"image_list"`
			ReplyComment []struct {
				CID flexString `json:"cid"`
			} `json:"reply_comment"`
		} `json:"comments"`
		Cursor  flexInt64 `json:"cursor"`
		HasMore flexBool  `json:"has_more"`
		Total   flexInt64 `json:"total"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	page := &CommentPage{
		Cursor:  int64(resp.Cursor),
		HasMore: bool(resp.HasMore),
		Total:   int64(resp.Total),
	}
	if len(resp.Comments) > 0 {
		page.Comments = make([]Comment, 0, len(resp.Comments))
		for _, c := range resp.Comments {
			cm := Comment{
				ID:              string(c.CID),
				AwemeID:         string(c.AwemeID),
				Text:            c.Text,
				User:            c.User.toModel(),
				DiggCount:       c.DiggCount,
				ReplyTotal:      c.ReplyTotal,
				CreateTime:      c.CreateTime,
				IPLabel:         c.IPLabel,
				ReplyToUsername: c.ReplyToUsername,
				ReplyToSecUID:   c.ReplyToSecUID,
				Digged:          c.UserDigged != 0,
				TextExtras:      toTextExtras(c.TextExtra),
			}
			for _, img := range c.ImageList {
				u := img.Origin.first()
				if u == "" {
					u = img.Medium.first()
				}
				if u == "" {
					u = img.Thumb.first()
				}
				if u != "" {
					cm.ImageURLs = append(cm.ImageURLs, u)
				}
			}
			for _, r := range c.ReplyComment {
				if r.CID != "" {
					cm.ReplyIDs = append(cm.ReplyIDs, string(r.CID))
				}
			}
			page.Comments = append(page.Comments, cm)
		}
	}
	return page, nil
}

// DecodeAuthorProfileJSON decodes /aweme/v1/user/profile/other/ or /self/ JSON.
func DecodeAuthorProfileJSON(data []byte) (*AuthorProfile, error) {
	var resp struct {
		User *struct {
			rawUser
			FollowingCount  int64           `json:"following_count"`
			FollowerCount   int64           `json:"follower_count"`
			TotalFavorited  int64           `json:"total_favorited"`
			AwemeCount      int64           `json:"aweme_count"`
			FavoritingCount int64           `json:"favoriting_count"`
			IPLocation      string          `json:"ip_location"`
			LiveStatus      int32           `json:"live_status"`
			RoomIDStr       string          `json:"room_id_str"`
			RoomID          flexString      `json:"room_id"`
			RoomData        json.RawMessage `json:"room_data"`
		} `json:"user"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	if resp.User == nil || (resp.User.SecUID == "" && resp.User.UID == "") {
		return nil, nil
	}
	roomID := resp.User.RoomIDStr
	if roomID == "" {
		roomID = string(resp.User.RoomID)
	}
	roomData := ""
	if len(resp.User.RoomData) > 0 && string(resp.User.RoomData) != "null" {
		if resp.User.RoomData[0] == '"' {
			_ = json.Unmarshal(resp.User.RoomData, &roomData)
		} else {
			roomData = string(resp.User.RoomData)
		}
	}
	return &AuthorProfile{
		User:            resp.User.toModel(),
		FollowingCount:  resp.User.FollowingCount,
		FollowerCount:   resp.User.FollowerCount,
		TotalFavorited:  resp.User.TotalFavorited,
		AwemeCount:      resp.User.AwemeCount,
		FavoritingCount: resp.User.FavoritingCount,
		IPLocation:      strings.TrimPrefix(resp.User.IPLocation, "IP属地："),
		LiveStatus:      resp.User.LiveStatus,
		RoomID:          roomID,
		RoomData:        roomData,
	}, nil
}

// DecodeAwemeListJSON decodes /aweme/v1/aweme/post/ or /aweme/v1/related/feed/ JSON.
func DecodeAwemeListJSON(data []byte) (*FeedPage, error) {
	var resp struct {
		AwemeList []rawAweme `json:"aweme_list"`
		MinCursor flexInt64  `json:"min_cursor"`
		MaxCursor flexInt64  `json:"max_cursor"`
		HasMore   flexBool   `json:"has_more"`
		Extra     struct {
			LogID string `json:"logid"`
		} `json:"extra"`
		LogPB struct {
			ImprID string `json:"impr_id"`
		} `json:"log_pb"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	page := &FeedPage{
		MinCursor: int64(resp.MinCursor),
		MaxCursor: int64(resp.MaxCursor),
		HasMore:   bool(resp.HasMore),
		RequestID: resp.Extra.LogID,
		ImprID:    resp.LogPB.ImprID,
	}
	if len(resp.AwemeList) > 0 {
		page.Items = make([]Aweme, 0, len(resp.AwemeList))
		for _, item := range resp.AwemeList {
			page.Items = append(page.Items, item.toModel())
		}
	}
	return page, nil
}

// DecodeSearchJSON decodes /aweme/v1/general/search/single/ JSON.
func DecodeSearchJSON(data []byte) (*SearchPage, error) {
	var resp struct {
		Data []struct {
			AwemeInfo *rawAweme  `json:"aweme_info"`
			AwemeList []rawAweme `json:"aweme_list"`
			MixInfo   struct {
				Items []rawAweme `json:"mix_items"`
			} `json:"aweme_mix_info"`
			SubCards []struct {
				CardInfo *struct {
					AwemeInfo *rawAweme `json:"aweme_info"`
				} `json:"card_info"`
			} `json:"sub_card_list"`
		} `json:"data"`
		AwemeList []rawAweme `json:"aweme_list"`
		Cursor    flexInt64  `json:"cursor"`
		HasMore   flexBool   `json:"has_more"`
		Extra     struct {
			LogID string `json:"logid"`
		} `json:"extra"`
		LogPB struct {
			ImprID string `json:"impr_id"`
		} `json:"log_pb"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	page := &SearchPage{
		Offset:    int64(resp.Cursor),
		HasMore:   bool(resp.HasMore),
		RequestID: resp.Extra.LogID,
		ImprID:    resp.LogPB.ImprID,
	}
	seen := make(map[string]struct{})
	add := func(r rawAweme) {
		a := r.toModel()
		if a.ID != "" {
			if _, ok := seen[a.ID]; ok {
				return
			}
			seen[a.ID] = struct{}{}
		}
		page.Items = append(page.Items, a)
	}
	for _, entry := range resp.Data {
		if entry.AwemeInfo != nil {
			add(*entry.AwemeInfo)
		}
		for _, a := range entry.AwemeList {
			add(a)
		}
		for _, a := range entry.MixInfo.Items {
			add(a)
		}
		for _, sc := range entry.SubCards {
			if sc.CardInfo != nil && sc.CardInfo.AwemeInfo != nil {
				add(*sc.CardInfo.AwemeInfo)
			}
		}
	}
	for _, a := range resp.AwemeList {
		add(a)
	}
	return page, nil
}

func firstString(s []string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

func cloneStrings(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	out := make([]string, len(s))
	copy(out, s)
	return out
}
