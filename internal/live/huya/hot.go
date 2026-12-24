package huya

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"douyin/internal/live"
)

const hotListURL = "https://live.huya.com/liveHttpUI/getLiveList?iGid=0&iPageNo="

// HotRooms is a page, from 1, of the rooms on air by popularity, as Huya's
// 全部直播 lists them (120 a page), and whether more follow.
func (p *Provider) HotRooms(ctx context.Context, page int) ([]live.SearchRoom, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, hotListURL+strconv.Itoa(page), nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", live.DesktopUA)
	req.Header.Set("Referer", huyaReferer)
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPageBytes))
	if err != nil {
		return nil, false, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("huya: hot list HTTP %d", resp.StatusCode)
	}
	var list struct {
		Rooms []struct {
			Room       int64  `json:"lProfileRoom"`
			Nick       string `json:"sNick"`
			Title      string `json:"sIntroduction"`
			RoomName   string `json:"sRoomName"`
			Game       string `json:"sGameFullName"`
			Screenshot string `json:"sScreenshot"`
			Avatar     string `json:"sAvatar180"`
			Viewers    int64  `json:"lTotalCount"`
		} `json:"vList"`
		TotalPage int `json:"iTotalPage"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, false, fmt.Errorf("huya: hot list: %w", err)
	}
	rooms := make([]live.SearchRoom, 0, len(list.Rooms))
	for _, r := range list.Rooms {
		if r.Room <= 0 {
			continue
		}
		nick := strings.TrimSpace(r.Nick)
		rooms = append(rooms, live.SearchRoom{
			Platform: live.PlatformHuya,
			RoomID:   strconv.FormatInt(r.Room, 10),
			Title:    strings.TrimSpace(firstNonEmpty(r.Title, r.RoomName, nick)),
			Anchor:   nick,
			Category: strings.TrimSpace(r.Game),
			Cover:    upgradeHTTPS(strings.TrimSpace(firstNonEmpty(r.Screenshot, r.Avatar))),
			Avatar:   upgradeHTTPS(strings.TrimSpace(r.Avatar)),
			Online:   r.Viewers,
			State:    live.StateLive,
		})
	}
	return rooms, page < list.TotalPage, nil
}
