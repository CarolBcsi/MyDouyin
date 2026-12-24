package dy

import (
	"slices"
	"strings"
)

// BlockedAuthor is one of 已屏蔽作者 (#908, #1373): an author left out of 推荐
// and App 推荐. The desktop's settings.json and the core's settings keep it
// under the same name, douyinFilter.blockedAuthors, so a backup of one
// restores on the other.
type BlockedAuthor struct {
	SecUID string `json:"secUid,omitempty"`
	UID    string `json:"uid,omitempty"`
	Name   string `json:"name,omitempty"`
}

// Matches reports whether v is b's.
func (b BlockedAuthor) Matches(v Video) bool {
	return b.SecUID != "" && b.SecUID == v.AuthorID || b.UID != "" && b.UID == v.AuthorUID
}

// HasKeyword reports whether v's caption, its #话题 included, or its author's
// name has one of words in it, ignoring case (#908, #1479).
func (v Video) HasKeyword(words []string) bool {
	desc, author := strings.ToLower(v.Desc), strings.ToLower(v.Author)
	return slices.ContainsFunc(words, func(w string) bool {
		w = strings.ToLower(strings.TrimSpace(w))
		return w != "" && (strings.Contains(desc, w) || strings.Contains(author, w))
	})
}

// CleanKeywords is 屏蔽关键词 as typed, made one word an entry: split at
// commas, semicolons and line breaks, with no blank or repeated word.
func CleanKeywords(typed []string) []string {
	out := []string{}
	for _, t := range typed {
		for _, w := range strings.FieldsFunc(t, func(r rune) bool { return strings.ContainsRune(",，、;；\r\n", r) }) {
			w = strings.TrimSpace(w)
			if w != "" && !slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, w) }) {
				out = append(out, w)
			}
		}
	}
	return out
}
