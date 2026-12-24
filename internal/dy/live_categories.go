package dy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"time"
)

type LivePartition struct {
	ID    string `json:"id_str"`
	Type  int    `json:"type"`
	Title string `json:"title"`
}

type LiveCategory struct {
	Partition LivePartition  `json:"partition"`
	Children  []LiveCategory `json:"sub_partition"`
}

// DefaultLiveCategories keeps the navigation usable while the homepage loads
// and if Douyin stops embedding categoryData in its scripts.
func DefaultLiveCategories() []LiveCategory {
	return withGameGroups([]LiveCategory{
		{Partition: LivePartition{"101", 4, "聊天"}},
		{Partition: LivePartition{"102", 4, "音乐"}},
		{Partition: LivePartition{"103", 4, "游戏"}, Children: []LiveCategory{
			{Partition: LivePartition{"1011032", 1, "三角洲行动"}},
			{Partition: LivePartition{"1010045", 1, "王者荣耀"}},
			{Partition: LivePartition{"1010032", 1, "和平精英"}},
			{Partition: LivePartition{"1010017", 1, "无畏契约"}},
			{Partition: LivePartition{"1010014", 1, "英雄联盟"}},
			{Partition: LivePartition{"1010146", 1, "QQ飞车端游"}},
			{Partition: LivePartition{"1010042", 1, "火影忍者手游"}},
			{Partition: LivePartition{"1010055", 1, "金铲铲之战"}},
			{Partition: LivePartition{"1010037", 1, "穿越火线"}},
		}},
		{Partition: LivePartition{"104", 4, "二次元"}},
		{Partition: LivePartition{"105", 4, "舞蹈"}},
		{Partition: LivePartition{"106", 4, "文化"}},
		{Partition: LivePartition{"107", 4, "生活"}},
		{Partition: LivePartition{"108", 4, "运动"}},
	})
}

// gameGroups is the level under 游戏 that the homepage's tree leaves out: it
// names only the hottest games. No web API lists the rest, so these are the
// partition_road_map of rooms found on air on 2026-12-24.
var gameGroups = []LiveCategory{
	gameGroup("1", "射击游戏", "1011032", "三角洲行动", "1010017", "无畏契约", "1011309", "无畏契约：源能行动", "1010032", "和平精英",
		"1010037", "穿越火线", "1010015", "穿越火线：枪战王者", "1010003", "CSGO", "1010026", "绝地求生", "1010002", "Apex英雄",
		"1010018", "暗区突围", "1011124", "暗区突围：无限", "1010213", "逆战手游", "1010064", "荒野行动", "1010336", "反恐精英OL"),
	gameGroup("2", "竞技游戏", "1010045", "王者荣耀", "1010014", "英雄联盟", "1010023", "英雄联盟手游", "1010055", "金铲铲之战",
		"1010005", "云顶之弈", "1010235", "王者万象棋", "1010016", "永劫无间", "1010041", "第五人格", "1010093", "DOTA2",
		"1010146", "QQ飞车端游", "1010033", "QQ飞车手游", "1010007", "巅峰极速", "1010131", "跑跑卡丁车官方竞速版", "1010061", "三国杀",
		"1010107", "最强NBA", "1010350", "魔兽争霸3", "1010483", "星际争霸", "1010430", "恐惧饥荒"),
	gameGroup("3", "单机游戏", "1010361", "街头霸王6", "1010334", "拳皇97", "1010981", "幻兽帕鲁", "1011359", "流放之路2",
		"1010420", "怪物猎人：崛起", "1010777", "死亡搁浅", "1011119", "英雄无敌3", "1011136", "掘地求升", "1011392", "SchoolBoy Runaway"),
	gameGroup("4", "棋牌游戏", "1010040", "指尖四川麻将", "1010721", "多乐升级"),
	gameGroup("5", "休闲益智", "1010011", "蛋仔派对", "1010022", "我的世界", "1011640", "鹅鸭杀（手游）", "1010373", "全民找茬"),
	gameGroup("6", "角色扮演", "1010042", "火影忍者手游", "1010092", "地下城与勇士", "1010150", "魔兽世界", "1010249", "剑网3",
		"1010268", "洛克王国手游", "1010035", "光遇", "1010006", "明日之后"),
	gameGroup("7", "策略卡牌", "1010067", "植物大战僵尸2"),
}

func gameGroup(id, title string, games ...string) LiveCategory {
	g := LiveCategory{Partition: LivePartition{id, 1, title}}
	for i := 0; i < len(games); i += 2 {
		g.Children = append(g.Children, LiveCategory{Partition: LivePartition{games[i], 1, games[i+1]}})
	}
	return g
}

// withGameGroups adds to 游戏 the groups its tree does not have.
func withGameGroups(tree []LiveCategory) []LiveCategory {
	for i := range tree {
		if tree[i].Partition.ID != "103" {
			continue
		}
		for _, g := range gameGroups {
			if !slices.ContainsFunc(tree[i].Children, func(c LiveCategory) bool { return c.Partition.ID == g.Partition.ID }) {
				tree[i].Children = append(tree[i].Children, g)
			}
		}
	}
	return tree
}

func (c *Client) LiveCategories(ctx context.Context) []LiveCategory {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://live.douyin.com/", nil)
	if err != nil {
		return DefaultLiveCategories()
	}
	req.Header.Set("User-Agent", ua)
	resp, err := c.http.Do(req)
	if err != nil {
		return DefaultLiveCategories()
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return DefaultLiveCategories()
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return DefaultLiveCategories()
	}
	return withGameGroups(parseLiveCategories(body))
}

func parseLiveCategories(body []byte) []LiveCategory {
	// The SSR payload may itself be a quoted JavaScript string.
	for _, key := range []string{`"categoryData"`, `\"categoryData\"`} {
		_, tail, ok := bytes.Cut(body, []byte(key))
		if !ok {
			continue
		}
		tail = bytes.TrimSpace(bytes.TrimPrefix(bytes.TrimSpace(tail), []byte(":")))
		if key[0] == '\\' {
			tail = bytes.ReplaceAll(tail, []byte(`\"`), []byte(`"`))
		}
		var tree []LiveCategory
		if json.NewDecoder(bytes.NewReader(tail)).Decode(&tree) != nil || len(tree) == 0 {
			continue
		}
		for _, node := range tree {
			if !node.Partition.valid() || (node.Partition.ID == "103" && len(node.Children) == 0) {
				return DefaultLiveCategories()
			}
			for _, sub := range node.Children {
				if !sub.Partition.valid() {
					return DefaultLiveCategories()
				}
			}
		}
		return tree
	}
	return DefaultLiveCategories()
}

func (p LivePartition) valid() bool { return p.ID != "" && p.Type > 0 && p.Title != "" }

// LivePartitionRooms uses the parent for the category URL even when the
// selected stream belongs to a game. The zero partition is the home feed.
func (c *Client) LivePartitionRooms(parent, sub LivePartition) Pager[Video] {
	if parent.ID == "" {
		return c.LiveRooms()
	}
	partition := parent
	ref := fmt.Sprintf("categorynew/%d_%s", parent.Type, url.PathEscape(parent.ID))
	if sub.ID != "" {
		partition = sub
		ref += fmt.Sprintf("_%d_%s", sub.Type, url.PathEscape(sub.ID))
	}
	const path = "/webcast/web/partition/detail/room/v2/"
	seen := make(map[string]bool)
	offset, stale := 0, 0
	return pager(func() ([]Video, bool, error) {
		q := fmt.Sprintf("%s&count=15&offset=%d&partition=%s&partition_type=%d&req_from=2", liveWebQuery, offset, url.QueryEscape(partition.ID), partition.Type)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		b, err := c.liveWebGet(ctx, path, q, ref)
		if err != nil {
			return nil, false, err
		}
		var r struct {
			StatusCode int `json:"status_code"`
			Data       struct {
				Offset int
				Data   []struct {
					Room   json.RawMessage
					WebRID string `json:"web_rid"`
				}
			}
		}
		if err := json.Unmarshal(b, &r); err != nil {
			return nil, false, fmt.Errorf("dy: %s: %w", path, err)
		}
		if r.StatusCode != 0 {
			return nil, false, fmt.Errorf("dy: %s: status %d", path, r.StatusCode)
		}
		var out []Video
		for _, card := range r.Data.Data {
			v, ok := room(card.Room, true)
			if !ok || seen[v.ID] {
				continue
			}
			if v.Live.WebRID == "" {
				v.Live.WebRID = card.WebRID
			}
			seen[v.ID] = true
			out = append(out, v)
		}
		if len(out) == 0 {
			stale++
		} else {
			stale = 0
		}
		more := len(r.Data.Data) > 0 && r.Data.Offset > offset && stale < 3
		offset = r.Data.Offset
		return out, more, nil
	})
}
