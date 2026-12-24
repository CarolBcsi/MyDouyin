package dy

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	osdk "github.com/margbug01/opendy/sdk"
	omodel "github.com/margbug01/opendy/sdk/model"
)

const appPlay = "https://api-play.amemv.com/aweme/v1/play/?video_id="

func appStream(id string, w, h int32, size int64, h265 bool) omodel.PlayStream {
	return omodel.PlayStream{URLs: []string{"https://cdn.example/" + id, appPlay + id}, Width: w, Height: h, DataSize: size, IsH265: h265, Format: "mp4", GearName: id}
}

// An App entry carries what the same video has in the web's lists.
func TestAppVideosMatchTheWebs(t *testing.T) {
	t.Parallel()
	vs := appVideos([]omodel.Aweme{{
		ID: "7", Desc: "和 @阿猫 一起", CreateTime: 1700000000, Duration: 6067, Digged: true, Collected: true,
		Author: omodel.User{UID: "u1", SecUID: "sec1", Nickname: "nick", UniqueID: "handle", FollowStatus: 2, AvatarURL: "http://a"},
		Video: &omodel.Video{
			CoverURL: "http://c", OriginCoverURL: "http://o", PlayAddr: appStream("top", 576, 1024, 300, false),
			Meta: `{"loudness":"-11.7","peak":"1"}`,
		},
		Stats:      omodel.Statistics{DiggCount: 10, CommentCount: 2, CollectCount: 3, ShareCount: 4},
		Mix:        &omodel.MixInfo{MixID: "mx", MixName: "合集", Episode: 3, UpdatedTo: 11},
		Chapters:   []omodel.Chapter{{Desc: "开头", Timestamp: 1500}},
		CoCreators: []omodel.CoCreator{{UID: "u2", SecUID: "sec2", Nickname: "搭档", RoleTitle: "剪辑"}},
		TextExtras: []omodel.TextExtra{{Start: 2, End: 5, SecUID: "secCat"}},
	}})
	if len(vs) != 1 {
		t.Fatalf("videos = %+v", vs)
	}
	v := vs[0]
	if v.ID != "7" || v.Author != "nick" || v.AuthorID != "sec1" || v.AuthorUID != "u1" || v.AuthorHandle != "handle" || v.AuthorFollow != 2 || v.Avatar != "http://a" {
		t.Errorf("author: %+v", v)
	}
	if v.Likes != 10 || v.Comments != 2 || v.Collects != 3 || v.Shares != 4 || !v.Liked || !v.Saved || !v.Created.Equal(time.Unix(1700000000, 0)) {
		t.Errorf("stats: %+v", v)
	}
	if v.PlayURL != appPlay+"top" || !slices.Equal(v.PlayBackupURLs, []string{"https://cdn.example/top"}) || v.W != 576 || v.H != 1024 || v.Duration != 6067*time.Millisecond {
		t.Errorf("stream: %+v", v)
	}
	if v.Cover != "http://c" || v.Poster != "http://o" || !v.Loudness.Valid {
		t.Errorf("poster %q loudness %+v", v.Poster, v.Loudness)
	}
	if v.Mix.ID != "mx" || v.Mix.Episode != 3 || v.Mix.IsSeries {
		t.Errorf("mix: %+v", v.Mix)
	}
	if len(v.Chapters) != 1 || v.Chapters[0].At != 1500*time.Millisecond || len(v.CoCreators) != 1 || v.CoCreators[0].Role != "剪辑" {
		t.Errorf("chapters %+v co-creators %+v", v.Chapters, v.CoCreators)
	}
	if len(v.Mentions) != 1 || v.Mentions[0].SecUID != "secCat" || v.Desc[v.Mentions[0].Start:v.Mentions[0].End] != "@阿猫" {
		t.Errorf("mentions: %+v", v.Mentions)
	}
}

// The App's gears are H.265 alone: each definition offers them where the
// machine decodes them, and its one H.264 stream stays 智能's and is offered.
func TestAppQualities(t *testing.T) {
	t.Parallel()
	w := webAweme(omodel.Aweme{Video: &omodel.Video{PlayAddr: appStream("top", 576, 1024, 300, false), Streams: []omodel.PlayStream{
		appStream("1080", 1080, 1920, 200, true), appStream("720", 720, 1280, 100, true), appStream("540", 576, 1024, 50, true),
	}}})
	for hevc, want := range map[bool][]string{true: {"1080P 1080", "720P 720", "540P top"}, false: {"540P top"}} {
		u, _, qs := playURL(w.Video.PlayAddr, w.Video.Gears, hevc)
		var got []string
		for _, q := range qs {
			got = append(got, q.Name+" "+strings.TrimPrefix(q.URL, appPlay))
		}
		if u != appPlay+"top" || !slices.Equal(got, want) {
			t.Errorf("hevc=%v: 智能 %s, definitions %v, want %v", hevc, u, got, want)
		}
	}
}

func TestAppAlbum(t *testing.T) {
	t.Parallel()
	photo := func(dl string) omodel.Photo {
		return omodel.Photo{Width: 1080, Height: 1440, URLs: []string{"http://p.webp", "http://p.jpeg"}, DownloadURLs: []string{dl}}
	}
	clip := photo("http://clean.jpeg")
	clip.LiveVideo = &omodel.Video{Duration: 1400, PlayAddr: omodel.PlayStream{URLs: []string{"http://live.mp4"}}}
	vs := appVideos([]omodel.Aweme{{
		ID: "68", AwemeType: 68,
		PhotoAlbum: &omodel.PhotoAlbum{
			Music:  &omodel.Music{Title: "song", PlayURLs: []string{"http://music"}},
			Photos: []omodel.Photo{photo("http://p~tplv-dy-water-v10.jpeg"), clip},
		},
	}})
	if len(vs) != 1 || vs[0].Album == nil || vs[0].AwemeType != 68 || vs[0].W != 1080 {
		t.Fatalf("expected a 图文 post, got %+v", vs)
	}
	al := vs[0].Album
	if al.MusicTitle != "song" || al.MusicURL != "http://music" || len(al.Photos) != 2 {
		t.Fatalf("album: %+v", al)
	}
	if al.Photos[0].DownloadURL != "http://p.jpeg" || al.Photos[1].DownloadURL != "http://clean.jpeg" {
		t.Errorf("saves %q and %q, want the pictures without Douyin's watermark", al.Photos[0].DownloadURL, al.Photos[1].DownloadURL)
	}
	if al.Photos[1].LiveVideoURL != "http://live.mp4" || al.Photos[1].LiveDuration != 1400*time.Millisecond {
		t.Errorf("实况: %+v", al.Photos[1])
	}
}

func TestAppVideosLeaveOutWhatCannotPlay(t *testing.T) {
	t.Parallel()
	if vs := appVideos([]omodel.Aweme{{ID: "l", AwemeType: 101, LiveRoom: &omodel.LiveRoom{RoomID: 123}}, {ID: "x"}}); len(vs) != 0 {
		t.Errorf("an ended room and a bare entry show: %+v", vs)
	}
}

type appServer func(*http.Request) (int, []byte)

func (f appServer) RoundTrip(r *http.Request) (*http.Response, error) {
	code, body := f(r)
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(body)), Request: r}, nil
}

func appField(num int, b []byte) []byte {
	return append(binary.AppendUvarint(binary.AppendUvarint(nil, uint64(num)<<3|2), uint64(len(b))), b...)
}

func appClient(t *testing.T, feed func(r *http.Request, n int) (int, []byte)) *Client {
	t.Helper()
	c, err := NewAt(t.TempDir(), &http.Transport{})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	c.http = &http.Client{Transport: appServer(func(r *http.Request) (int, []byte) {
		if !strings.HasSuffix(r.URL.Path, "/feed/") {
			return 200, []byte(`{"device_id_str":"1","install_id_str":"2"}`)
		}
		n++
		return feed(r, n)
	})}
	return c
}

func signIn(t *testing.T, c *Client, session string) {
	t.Helper()
	b, _ := json.Marshal([]Cookie{{Name: "sessionid", Value: session}})
	if err := os.WriteFile(filepath.Join(c.configDir, "cookies.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// Each page goes as the login in use then: a list opened before 切换账号 or
// 退出登录 asks no more as the account before. A refresh is the App's own.
func TestAppRecommendFollowsTheLoginAndRefreshes(t *testing.T) {
	t.Parallel()
	var asked []string
	c := appClient(t, func(r *http.Request, n int) (int, []byte) {
		session := "none"
		if ck, err := r.Cookie("sessionid"); err == nil {
			session = ck.Value
		}
		asked = append(asked, session+" "+r.URL.Query().Get("pull_type"))
		video := appField(7, appField(1, appField(2, []byte(appPlay+"v"))))
		return 200, appField(5, append(appField(1, fmt.Append(nil, n)), video...))
	})
	signIn(t, c, "A")
	page := c.AppRecommend()
	load := func(p Pager[Video]) {
		t.Helper()
		if vs, err := p(); err != nil || len(vs) != 1 {
			t.Fatalf("page: %+v, %v", vs, err)
		}
	}
	load(page)
	load(page)
	refreshed := c.AppRecommend()
	load(refreshed)
	load(refreshed)
	signIn(t, c, "B")
	load(refreshed)
	os.Remove(filepath.Join(c.configDir, "cookies.json"))
	load(refreshed)
	if want := []string{"A 0", "A 2", "A 1", "A 2", "B 0", "none 0"}; !slices.Equal(asked, want) {
		t.Errorf("asked as (login pull_type) %q, want %q", asked, want)
	}
}

func TestAppRecommendErrorsReadInChinese(t *testing.T) {
	t.Parallel()
	code := 403
	c := appClient(t, func(*http.Request, int) (int, []byte) { return code, []byte("x") })
	if _, err := c.AppRecommend()(); !errors.Is(err, ErrNeedLogin) {
		t.Errorf("403 = %v, want the login prompt", err)
	}
	code = 429
	if _, err := c.AppRecommend()(); err == nil || strings.Contains(err.Error(), "opendy") {
		t.Errorf("429 = %v", err)
	}
	if err := appFeedError(&osdk.APIError{HTTPStatus: 200, StatusCode: 10000}); errors.Is(err, ErrVerify) || strings.Contains(err.Error(), "opendy") {
		t.Errorf("held for verification = %v: the web's verification does not lift the App's", err)
	}
}

// big_thumbs in an App entry gives the frames over the progress bar, as the
// web's does: the numbers of a real entry of 2026-12-23.
func TestAppRecommendCarriesSeekPreview(t *testing.T) {
	t.Parallel()
	num := func(field, v int) []byte {
		return binary.AppendUvarint(binary.AppendUvarint(nil, uint64(field)<<3), uint64(v))
	}
	thumbs := slices.Concat(num(1, 99), num(4, 240), num(5, 136), num(6, 5), num(7, 5),
		binary.LittleEndian.AppendUint64([]byte{9<<3 | 1}, math.Float64bits(3.003)))
	for i := range 4 {
		thumbs = append(thumbs, appField(12, fmt.Appendf(nil, "https://p26-sign.douyinpic.com/%d~tplv-noop.heif", i))...)
	}
	c := appClient(t, func(*http.Request, int) (int, []byte) {
		video := slices.Concat(appField(1, appField(2, []byte(appPlay+"v"))), appField(29, thumbs))
		return 200, appField(5, slices.Concat(appField(1, []byte("7")), appField(7, video)))
	})
	vs, err := c.AppRecommend()()
	if err != nil || len(vs) != 1 {
		t.Fatalf("page: %+v, %v", vs, err)
	}
	// 2:00 is frame 39: the 15th of the second sheet, its third row's last.
	url, x, y, w, h, ok := vs[0].Thumbs.At(2 * time.Minute)
	if !ok || url != "https://p26-sign.douyinpic.com/1~tplv-noop.heif" || x != 4*240 || y != 2*136 || w != 240 || h != 136 {
		t.Fatalf("frame at 2:00 = %q %d,%d %dx%d %v", url, x, y, w, h, ok)
	}
}
