package core

import (
	"encoding/json"
	"os"
	"strings"
	"sync"
	"time"

	"douyin/internal/hub"
)

// hiddenStore is the history entries the TV deleted one by one, which the
// hub's log has no way to drop: each stays hidden until watched again.
type hiddenStore struct {
	path string
	mu   sync.Mutex
	at   map[string]time.Time // Item.Key, or accountKey -> when hidden
}

// accountKey is key as account's own watch history on the site holds it.
func accountKey(key, account string) string { return key + "@" + account }

func openHidden(path string) *hiddenStore {
	h := &hiddenStore{path: path, at: map[string]time.Time{}}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &h.at)
	}
	return h
}

func (h *hiddenStore) hide(key string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.at[key] = time.Now()
	if b, err := json.Marshal(h.at); err == nil {
		_ = writeFileAtomic(h.path, b)
	}
}

// hiddenFor tells when key was hidden from account's history on the site.
// What another account hid does not count (#758); what no account is named
// for, hidden signed out or by an older version, does for every one.
func (h *hiddenStore) hiddenFor(key, account string) (time.Time, bool) {
	at, ok := h.at[key]
	if !ok || account == "" {
		return at, ok
	}
	if at, ok := h.at[accountKey(key, account)]; ok {
		return at, true
	}
	for k := range h.at {
		if strings.HasPrefix(k, accountKey(key, "")) {
			return time.Time{}, false
		}
	}
	return at, true
}

// visibleCards is account's history on a site less what was hidden from it.
// Platform shelves often omit the watch time. A later local play makes the card visible again.
func (h *hiddenStore) visibleCards(cards []MediaCard, log *hub.Log, account string) []MediaCard {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.at) == 0 {
		return cards
	}
	out := cards[:0:0]
	for _, card := range cards {
		src := hubSource(card.Source)
		at, hidden := h.hiddenFor(hub.Item{Source: src, ID: card.ID}.Key(), account)
		if hidden && (card.WatchedAt == nil || !card.WatchedAt.After(at)) {
			if it, ok := log.Get(src, card.ID); !ok || !it.WatchedAt.After(at) {
				continue
			}
		}
		out = append(out, card)
	}
	return out
}

// filter drops the hidden items not watched since they were hidden.
func (h *hiddenStore) filter(items []hub.Item) []hub.Item {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.at) == 0 {
		return items
	}
	out := items[:0:0]
	for _, it := range items {
		if at, ok := h.at[it.Key()]; ok && !it.WatchedAt.After(at) {
			continue
		}
		out = append(out, it)
	}
	return out
}
