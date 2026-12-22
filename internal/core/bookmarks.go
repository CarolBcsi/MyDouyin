package core

import (
	"net/http"
	"strings"
	"time"

	"douyin/internal/hub"
)

func (c *Core) bookmarks(r *http.Request) (any, error) {
	log := c.env.hub
	switch r.Method {
	case http.MethodPut:
		var card MediaCard
		if err := decodeBody(r, &card); err != nil {
			return nil, err
		}
		m, ok := c.parseMode(string(card.Source))
		if !ok || strings.TrimSpace(card.ID) == "" {
			return nil, errBadRequest("收藏缺少来源或内容 ID")
		}
		kind, _ := card.Extra["contentKind"].(string)
		if playable, _ := card.Extra["playable"].(bool); playable && kind == "" {
			kind = "video"
		}
		log.SaveBookmark(hub.Item{
			Source: hubSource(m), ID: card.ID, Title: card.Title, Author: card.Author, UID: card.AuthorID,
			Cover: rawCover(card.Cover), Live: card.IsLive, ContentKind: kind, Episode: card.Episode,
			TotalEpisodes: card.TotalEpisodes, Ref: card.Ref, Duration: time.Duration(card.DurationSec) * time.Second,
			Progress: time.Duration(card.ProgressSec) * time.Second,
		})
	case http.MethodDelete:
		q := r.URL.Query()
		if q.Get("source") == "" || q.Get("id") == "" {
			return nil, errBadRequest("缺少来源或内容 ID")
		}
		log.RemoveBookmark(hub.Source(q.Get("source")), q.Get("id"))
	default:
		items := log.Bookmarks()
		cards := make([]MediaCard, 0, len(items))
		modes := c.allModes()
		for _, it := range items {
			card := c.itemCard(it)
			if it.ContentKind != "" {
				card.Extra["contentKind"] = it.ContentKind
			}
			if _, ok := parseModeIn(string(it.Source), modes); !ok {
				card.Extra["unavailable"] = true
			}
			cards = append(cards, card)
		}
		return cards, nil
	}
	return map[string]bool{"ok": true}, log.Flush()
}
