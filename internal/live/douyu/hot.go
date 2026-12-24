package douyu

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"douyin/internal/live"
)

// HotRooms is a page, from 1, of the rooms on air by popularity, as Douyu's
// 全部直播 lists them (40 a page), and whether more follow. Past the last
// page Douyu answers code 1 with no data.
func (c *Client) HotRooms(ctx context.Context, page int) ([]live.SearchRoom, bool, error) {
	raw, err := c.doGet(ctx, c.webBase()+"/gapi/rkc/directory/mixListV1/0_0/"+strconv.Itoa(page), DesktopUA, c.webBase()+"/directory/all", "")
	if err != nil {
		return nil, false, err
	}
	var answer struct {
		Code int             `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, false, fmt.Errorf("douyu: hot list: %w", err)
	}
	if answer.Code != 0 {
		if page > 1 {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("douyu: hot list: code %d %s", answer.Code, answer.Msg)
	}
	var list struct {
		Rooms []struct {
			Type     int    `json:"type"`
			RID      int64  `json:"rid"`
			Title    string `json:"rn"`
			Nick     string `json:"nn"`
			Category string `json:"c2name"`
			Cover    string `json:"rs16"`
			Avatar   string `json:"av"`
			Hot      int64  `json:"ol"`
		} `json:"rl"`
	}
	if err := json.Unmarshal(answer.Data, &list); err != nil {
		return nil, false, fmt.Errorf("douyu: hot list: %w", err)
	}
	rooms := make([]live.SearchRoom, 0, len(list.Rooms))
	for _, r := range list.Rooms {
		if r.Type != 1 || r.RID <= 0 {
			continue
		}
		nick := strings.TrimSpace(r.Nick)
		title := strings.TrimSpace(r.Title)
		if title == "" {
			title = nick
		}
		rooms = append(rooms, live.SearchRoom{
			Platform: live.PlatformDouyu,
			RoomID:   strconv.FormatInt(r.RID, 10),
			Title:    title,
			Anchor:   nick,
			Category: strings.TrimSpace(r.Category),
			Cover:    strings.TrimSpace(r.Cover),
			Avatar:   strings.TrimSpace(r.Avatar),
			Online:   r.Hot,
			State:    live.StateLive,
		})
	}
	return rooms, len(list.Rooms) > 0, nil
}
