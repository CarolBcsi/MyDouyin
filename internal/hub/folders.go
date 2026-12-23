package hub

import (
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"time"
)

// Folder is one of the user's own 收藏夹 over the local bookmarks (#1367). It
// keeps the keys of its works, not the works: a bookmark written whole, as
// the phone's contract does, stays in its folders, and a version that knows
// no folders still finds every bookmark where it was.
type Folder struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
	Items     []string  `json:"items,omitempty"` // Item.Key of each work
}

// Has reports whether it is in the folder.
func (f Folder) Has(it Item) bool { return slices.Contains(f.Items, it.Key()) }

func (f *Folder) drop(key string) {
	f.Items = slices.DeleteFunc(f.Items, func(k string) bool { return k == key })
}

func cloneFolders(fs []Folder) []Folder {
	out := slices.Clone(fs)
	for i := range out {
		out[i].Items = slices.Clone(out[i].Items)
	}
	return out
}

// Folders returns the bookmark folders, oldest first.
func (l *Log) Folders() []Folder {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return cloneFolders(l.folders)
}

// folderNameLocked is name as a folder other than id may take it.
func (l *Log) folderNameLocked(id, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("请输入收藏夹名称")
	}
	if slices.ContainsFunc(l.folders, func(f Folder) bool { return f.ID != id && strings.EqualFold(f.Name, name) }) {
		return "", errors.New("已经有同名的收藏夹")
	}
	return name, nil
}

// InFolder reports whether it is in any folder.
func (l *Log) InFolder(it Item) bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.ContainsFunc(l.folders, func(f Folder) bool { return f.Has(it) })
}

// CreateFolder adds an empty folder.
func (l *Log) CreateFolder(name string) (Folder, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	name, err := l.folderNameLocked("", name)
	if err != nil {
		return Folder{}, err
	}
	f := Folder{ID: rand.Text(), Name: name, CreatedAt: l.now().UTC()}
	l.folders = append(l.folders, f)
	l.scheduleLocked()
	return f, nil
}

// RenameFolder gives folder id another name.
func (l *Log) RenameFolder(id, name string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	name, err := l.folderNameLocked(id, name)
	if err != nil {
		return err
	}
	for i := range l.folders {
		if l.folders[i].ID == id {
			l.folders[i].Name = name
			l.scheduleLocked()
		}
	}
	return nil
}

// DeleteFolder removes folder id. Its works stay bookmarked.
func (l *Log) DeleteFolder(id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := len(l.folders)
	l.folders = slices.DeleteFunc(l.folders, func(f Folder) bool { return f.ID == id })
	if len(l.folders) == n {
		return false
	}
	l.scheduleLocked()
	return true
}

// SetBookmarkFolders puts it in the folders ids and out of every other,
// bookmarking it when it was not.
func (l *Log) SetBookmarkFolders(it Item, ids []string) {
	it.ID = strings.TrimSpace(it.ID)
	if l == nil || it.ID == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	key := it.Key()
	if _, ok := l.bookmarks[key]; !ok {
		l.saveBookmarkLocked(it)
	}
	for i := range l.folders {
		f := &l.folders[i]
		switch in := slices.Contains(ids, f.ID); {
		case !in:
			f.drop(key)
		case !f.Has(it):
			f.Items = append(f.Items, key)
		}
	}
	l.scheduleLocked()
}

// Graphic reports whether the item is 图文, pictures or text to look
// through, rather than something that plays. The kinds are the plugins'
// content_kind. Without one: a book is read, and a Douyin or TikTok post
// saved before its kind was kept is 图文 when it has no length, as only
// those have none.
func (i Item) Graphic() bool {
	if i.Live {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(i.ContentKind)) {
	case "gallery", "comic", "book", "article", "answer", "question", "pin":
		return true
	case "":
		switch i.Source {
		case Fanqie, Weread:
			return true
		case Douyin, TikTok, "":
			return i.Duration == 0
		}
	}
	return false
}
