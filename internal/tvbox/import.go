package tvbox

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// ListedSubscription is one subscription a pasted text or a file names.
type ListedSubscription struct{ Name, URL string }

// listedEntry is a subscription in a JSON list: an address alone, or an
// object under the names 多仓 (urls) and 仓库 (storeHouse) lists use.
type listedEntry struct {
	ListedSubscription
	site bool // an entry with an api is a site, not a subscription
}

func (e *listedEntry) UnmarshalJSON(b []byte) error {
	var o struct {
		Name       flexString `json:"name"`
		URL        flexString `json:"url"`
		SourceName flexString `json:"sourceName"`
		SourceURL  flexString `json:"sourceUrl"`
		API        flexString `json:"api"`
	}
	if json.Unmarshal(b, &e.URL) == nil {
		return nil
	}
	if json.Unmarshal(b, &o) == nil { // anything else is no entry, and the rest still are
		e.Name, e.URL = firstNonEmpty(string(o.Name), string(o.SourceName)), firstNonEmpty(string(o.URL), string(o.SourceURL))
		e.site = o.API != ""
	}
	return nil
}

// ListSubscriptions reads the subscriptions raw names (#1514): a 多仓 list
// ({"urls":[{name,url}]} or {"storeHouse":[{sourceName,sourceUrl}]}), a JSON
// array of them, or lines of an address with or without its name. It is nil
// for text that is one configuration of its own, which ParseTextConfig reads:
// a TVBox config, a list of sites, a live playlist.
func ListSubscriptions(raw string) []ListedSubscription {
	text := decodeConfigText(raw)
	if isLivePlaylist(text) {
		return nil
	}
	var entries []listedEntry
	switch {
	case strings.HasPrefix(text, "{"):
		var doc struct {
			URLs       []listedEntry     `json:"urls"`
			StoreHouse []listedEntry     `json:"storeHouse"`
			Sites      []json.RawMessage `json:"sites"`
		}
		if json.Unmarshal([]byte(stripJSONComments(text)), &doc) != nil || len(doc.Sites) > 0 {
			return nil
		}
		entries = append(doc.URLs, doc.StoreHouse...)
	case strings.HasPrefix(text, "["):
		if json.Unmarshal([]byte(stripJSONComments(text)), &entries) != nil {
			return nil
		}
	default:
		return listedLines(text)
	}
	var out []ListedSubscription
	for _, e := range entries {
		if e.site {
			return nil
		}
		if u := strings.TrimSpace(e.URL); isHTTP(u) {
			out = append(out, ListedSubscription{Name: strings.TrimSpace(e.Name), URL: u})
		}
	}
	return out
}

var listedURLRe = regexp.MustCompile(`(?i)https?://[^\s|｜]+`)

// listedLines reads "地址", "名称 地址" (or with , | ： between) and a name on
// the line above its address. Lines that all name a site's interface are the
// desktop's 名称|接口地址, one configuration.
func listedLines(text string) []ListedSubscription {
	const between = " \t,，|｜:：;；=-"
	var out []ListedSubscription
	above, sites := "", 0
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		locs := listedURLRe.FindAllStringIndex(line, -1)
		if len(locs) == 0 {
			above = strings.Trim(line, between)
			continue
		}
		end := 0
		for _, loc := range locs {
			name := firstNonEmpty(strings.Trim(line[end:loc[0]], between), above)
			if end = loc[1]; name == "" && len(locs) == 1 {
				name = strings.Trim(line[end:], between)
			}
			u := strings.TrimRight(line[loc[0]:loc[1]], ",，;；")
			above = ""
			if l := strings.ToLower(u); strings.Contains(l, "/api.php") || strings.Contains(l, "/provide/vod") {
				sites++
			}
			out = append(out, ListedSubscription{Name: name, URL: u})
		}
	}
	if sites == len(out) && (sites > 1 || sites == 1 && out[0].Name != "") {
		return nil
	}
	return out
}

// SaveInlineConfig saves pasted config text, which ParseTextConfig read as
// cfg, in dir under a content-addressed name, so pasting the same text again
// finds the same subscription. Pasted M3U/TXT playlists and full TVBox JSON
// objects are stored verbatim to avoid losing channel groups, logos, headers,
// or parse rules; site lists become TVBox JSON.
func SaveInlineConfig(dir, raw string, cfg *LoadedConfig) (string, error) {
	sum := sha1.Sum([]byte(raw))
	stem := "inline-" + hex.EncodeToString(sum[:6])
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if len(cfg.Sites) == 0 && len(cfg.Lives) > 0 {
		file := filepath.Join(dir, stem+".m3u")
		return file, os.WriteFile(file, []byte(raw), 0o644)
	}
	if strings.HasPrefix(raw, "{") {
		file := filepath.Join(dir, stem+".json")
		return file, os.WriteFile(file, []byte(raw), 0o644)
	}
	doc := struct {
		Sites  []Site       `json:"sites"`
		Lives  []LiveSource `json:"lives,omitempty"`
		Parses []ParseRule  `json:"parses,omitempty"`
		Flags  []string     `json:"flags,omitempty"`
	}{cfg.Sites, cfg.Lives, cfg.Parses, cfg.Flags}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return "", err
	}
	file := filepath.Join(dir, stem+".json")
	return file, os.WriteFile(file, data, 0o644)
}
