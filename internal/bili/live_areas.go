package bili

import (
	"cmp"
	"context"
	"encoding/json"
	"strconv"
	"strings"
)

// LiveArea is one 直播分区, such as 英雄联盟.
type LiveArea struct {
	ID   int64
	Name string
}

// LiveAreaGroup is a top-level 分区, such as 网游, and the areas in it.
type LiveAreaGroup struct {
	ID    int64
	Name  string
	Areas []LiveArea
}

// LiveAreas fetches every live area, grouped as live.bilibili.com lists them.
func (c *Client) LiveAreas(ctx context.Context) ([]LiveAreaGroup, error) {
	data, _, err := c.getAPIAt(ctx, c.liveBaseURL, "/room/v1/Area/getList", map[string]string{
		"need_entrance": "1", "parent_id": "0",
	}, false, liveReferer)
	if err != nil {
		return nil, err
	}
	var payload []struct {
		ID   flexInt64 `json:"id"`
		Name string    `json:"name"`
		List []struct {
			ID   flexInt64 `json:"id"`
			Name string    `json:"name"`
		} `json:"list"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, err
	}
	var out []LiveAreaGroup
	for _, g := range payload {
		if g.ID <= 0 || g.Name == "" {
			continue
		}
		group := LiveAreaGroup{ID: int64(g.ID), Name: strings.TrimSpace(g.Name)}
		for _, it := range g.List {
			if it.ID > 0 && it.Name != "" { // 0 is 全部, the group itself
				group.Areas = append(group.Areas, LiveArea{ID: int64(it.ID), Name: strings.TrimSpace(it.Name)})
			}
		}
		out = append(out, group)
	}
	return out, nil
}

// LiveAreaRooms lists the rooms on air in an area, the most watched first.
// Area 0 is the whole group.
func (c *Client) LiveAreaRooms(ctx context.Context, groupID, areaID int64, page int) ([]LiveRoom, bool, error) {
	const size = 30
	page = max(1, page)
	data, _, err := c.getAPIAt(ctx, c.liveBaseURL, "/room/v3/area/getRoomList", map[string]string{
		"platform":       "web",
		"parent_area_id": strconv.FormatInt(groupID, 10),
		"area_id":        strconv.FormatInt(areaID, 10),
		"sort_type":      "online",
		"page":           itoa(page),
		"page_size":      itoa(size),
	}, false, liveReferer)
	if err != nil {
		return nil, false, err
	}
	var payload struct {
		Count flexInt64 `json:"count"`
		List  []struct {
			RoomID      flexInt64 `json:"roomid"`
			UID         flexInt64 `json:"uid"`
			Title       string    `json:"title"`
			UName       string    `json:"uname"`
			Face        string    `json:"face"`
			Cover       string    `json:"cover"`
			SystemCover string    `json:"system_cover"`
			Online      flexInt64 `json:"online"`
			AreaName    string    `json:"area_name"`
			ParentName  string    `json:"parent_name"`
		} `json:"list"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, false, err
	}
	rooms := make([]LiveRoom, 0, len(payload.List))
	for _, r := range payload.List {
		if r.RoomID <= 0 {
			continue
		}
		rooms = append(rooms, LiveRoom{
			RoomID: int64(r.RoomID), UID: int64(r.UID), LiveStatus: 1,
			Title: cleanHTMLText(r.Title), UName: strings.TrimSpace(r.UName),
			Face: NormalizeImageURL(r.Face), Cover: NormalizeImageURL(cmp.Or(r.Cover, r.SystemCover)),
			AreaName: strings.TrimSpace(r.AreaName), ParentAreaName: strings.TrimSpace(r.ParentName),
			Online: int64(r.Online),
		})
	}
	return rooms, len(payload.List) > 0 && page*size < int(payload.Count), nil
}
