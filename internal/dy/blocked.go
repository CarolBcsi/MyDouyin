package dy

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
