package dy

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Music is the sound of a video, which the account can save (音乐收藏, #1481).
type Music struct {
	ID        string        `json:"id,omitempty"`
	Title     string        `json:"title,omitempty"`
	Author    string        `json:"author,omitempty"`
	Cover     string        `json:"cover,omitempty"`
	URLs      []string      `json:"urls,omitempty"` // the same file on several hosts; none for one taken down
	Duration  time.Duration `json:"duration,omitempty"`
	Collected bool          `json:"-"` // whether the account had saved it as the list came
}

// rawMusic is music as a video and 音乐收藏 carry it (read 2026-12-24 from 精选).
type rawMusic struct {
	ID          flexID `json:"id_str"`
	MID         flexID `json:"mid"`
	Title       string
	Author      string
	Owner       string `json:"owner_nickname"`
	Duration    int    `json:"duration"` // s
	Status      *int   `json:"status"`   // 0: taken down, as Douyin's page reads it
	CollectStat int    `json:"collect_stat"`
	PlayURL     addr   `json:"play_url"`
	CoverMedium addr   `json:"cover_medium"`
	CoverLarge  addr   `json:"cover_large"`
	CoverHD     addr   `json:"cover_hd"`
	CoverThumb  addr   `json:"cover_thumb"`
}

func (m *rawMusic) music() Music {
	if m == nil {
		return Music{}
	}
	out := Music{
		ID: firstNonEmpty(string(m.ID), string(m.MID)), Title: strings.TrimSpace(m.Title), Author: firstNonEmpty(m.Author, m.Owner),
		Cover:    firstNonEmpty(m.CoverMedium.first(), m.CoverLarge.first(), m.CoverHD.first(), m.CoverThumb.first()),
		Duration: time.Duration(m.Duration) * time.Second, Collected: m.CollectStat == 1,
	}
	if m.Status == nil || *m.Status != 0 {
		for _, u := range m.PlayURL.URLs {
			if u != "" && !strings.Contains(u, silentMusic) {
				out.URLs = append(out.URLs, u)
			}
		}
	}
	return out
}

// CollectMusic saves music to the signed-in account's 音乐收藏, or removes it.
// Douyin's page sends the same number as type and action; that 1 saves and 0
// removes is as for its other collections.
func (c *Client) CollectMusic(musicID string, collect bool) error {
	if c == nil {
		return errNoWeb
	}
	musicID = strings.TrimSpace(musicID)
	if musicID == "" {
		return errors.New("缺少音乐 ID")
	}
	action := strconv.Itoa(b2i(collect))
	return c.write("/aweme/v1/web/music/collect/", url.Values{"music_id": {musicID}, "type": {action}, "action": {action}}.Encode())
}

// CollectedMusic pages through the signed-in account's saved music.
func (c *Client) CollectedMusic() Pager[Music] {
	var cursor int64
	seen := map[string]bool{}
	return pager(func() ([]Music, bool, error) {
		var r struct {
			status
			Cursor  int64      `json:"cursor"`
			HasMore flexID     `json:"has_more"`
			List    []rawMusic `json:"mc_list"`
		}
		if err := c.getJSONOrPage("/aweme/v1/web/music/listcollection/", fmt.Sprintf("cursor=%d&count=20", cursor), &r); err != nil {
			return nil, false, err
		}
		var out []Music
		for i := range r.List {
			m := r.List[i].music()
			if m.ID == "" || seen[m.ID] {
				continue
			}
			seen[m.ID] = true
			m.Collected = true
			out = append(out, m)
		}
		more := (r.HasMore == "1" || r.HasMore == "true") && r.Cursor > cursor
		cursor = r.Cursor
		return out, more, nil
	})
}
