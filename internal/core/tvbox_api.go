package core

import (
	"context"
	"net/http"
	"strings"
)

// TVSourceInput is POST /api/v1/tvbox/sources, and what the phone remote
// pushes: a subscription, a disk (OpenList or WebDAV), a live playlist, or
// the TMDB key.
type TVSourceInput struct {
	Kind      string `json:"kind"` // sub disk live tmdb
	Name      string `json:"name"`
	URL       string `json:"url"`
	UserAgent string `json:"userAgent,omitempty"`
	Type      string `json:"type"` // disk: openlist webdav
	Username  string `json:"username"`
	Password  string `json:"password"`
	Token     string `json:"token"`
}

type TVSourceAdded struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// TVImportInput is POST /api/v1/tvbox/sources/import: pasted text, or a
// file's, naming any number of subscriptions, or being a configuration itself
// (Name is what that one is called).
type TVImportInput struct {
	Text string `json:"text"`
	Name string `json:"name,omitempty"`
}

// TVImportResult says what became of each subscription of an import.
type TVImportResult struct {
	Added      []TVSourceAdded   `json:"added"`
	Duplicates int               `json:"duplicates"` // already there, or named twice
	Failed     []TVImportFailure `json:"failed"`
}

// TVImportFailure names a subscription that does not load by its name or
// host, never its whole address, which may carry a token.
type TVImportFailure struct {
	Name    string `json:"name"`
	Message string `json:"message"`
}

// tvboxAPI is what MyTV answers beyond the shared adapter: its sources,
// disks and live channels (contract §6, /api/v1/tvbox/*).
type tvboxAPI interface {
	// Sources is {subscriptions, disks, lives, activeSubId, tmdbKey}.
	Sources(ctx context.Context) (any, error)
	AddSource(ctx context.Context, in TVSourceInput) (TVSourceAdded, error)
	ImportSources(ctx context.Context, in TVImportInput) (TVImportResult, error)
	RemoveSource(ctx context.Context, id, kind string) error
	ActivateSource(ctx context.Context, id string) error
	SetSkip(in TVSkipRule) error
	// DiskList is {entries:[{name,path,isDir,size,isVideo,url}]}.
	DiskList(ctx context.Context, sourceID, path string) (any, error)
	// LiveGroups is {groups:[{name,channels:[{id,name,logo,urls,group}]}]}.
	LiveGroups(ctx context.Context) (any, error)
}

func (c *Core) tvbox() (tvboxAPI, error) {
	a, err := c.modeLocked(ModeTVBox)
	if err != nil {
		return nil, err
	}
	t, ok := a.(tvboxAPI)
	if !ok {
		return nil, ErrUnsupported("MyTV 片源管理尚未接入")
	}
	return t, nil
}

func (c *Core) tvSources(r *http.Request) (any, error) {
	t, err := c.tvbox()
	if err != nil {
		return nil, err
	}
	return t.Sources(r.Context())
}

func (c *Core) tvAddSource(r *http.Request) (any, error) {
	var in TVSourceInput
	if err := decodeBody(r, &in); err != nil {
		return nil, err
	}
	return c.addTVSource(r.Context(), in)
}

// addTVSource adds in and tells the TV's screens.
func (c *Core) addTVSource(ctx context.Context, in TVSourceInput) (TVSourceAdded, error) {
	in.Kind, in.URL, in.UserAgent = strings.TrimSpace(in.Kind), strings.TrimSpace(in.URL), strings.TrimSpace(in.UserAgent)
	switch in.Kind {
	case "sub", "disk", "live", "tmdb":
	default:
		return TVSourceAdded{}, errBadRequest("kind 只能是 sub、disk、live 或 tmdb")
	}
	if in.URL == "" {
		return TVSourceAdded{}, errBadRequest("缺少地址")
	}
	t, err := c.tvbox()
	if err != nil {
		return TVSourceAdded{}, err
	}
	added, err := t.AddSource(ctx, in)
	if err != nil {
		return added, err
	}
	c.env.events.Emit(EvRemoteSourceAdded, map[string]string{"kind": added.Kind, "name": added.Name})
	return added, nil
}

func (c *Core) tvImportSources(r *http.Request) (any, error) {
	var in TVImportInput
	if err := decodeBody(r, &in); err != nil {
		return nil, err
	}
	t, err := c.tvbox()
	if err != nil {
		return nil, err
	}
	return t.ImportSources(r.Context(), in)
}

func (c *Core) tvRemoveSource(r *http.Request) (any, error) {
	t, err := c.tvbox()
	if err != nil {
		return nil, err
	}
	if err := t.RemoveSource(r.Context(), r.PathValue("id"), r.URL.Query().Get("kind")); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, nil
}

func (c *Core) tvActivate(r *http.Request) (any, error) {
	t, err := c.tvbox()
	if err != nil {
		return nil, err
	}
	if err := t.ActivateSource(r.Context(), r.PathValue("id")); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, nil
}

// TVSkipRule is POST /api/v1/tvbox/skip: the seconds left out at either end of
// each episode of the MyTV title ID, both 0 for none. The desktop shares it.
type TVSkipRule struct {
	ID       string `json:"id"`
	IntroSec int    `json:"introSec"`
	OutroSec int    `json:"outroSec"`
}

func (c *Core) tvSetSkip(r *http.Request) (any, error) {
	var in TVSkipRule
	if err := decodeBody(r, &in); err != nil {
		return nil, err
	}
	in.IntroSec, in.OutroSec = max(in.IntroSec, 0), max(in.OutroSec, 0)
	t, err := c.tvbox()
	if err != nil {
		return nil, err
	}
	if err := t.SetSkip(in); err != nil {
		return nil, err
	}
	c.downloads.update(ModeTVBox, in.ID, func(it *DownloadItem) bool {
		it.SkipIntroSec, it.SkipOutroSec = in.IntroSec, in.OutroSec
		return true
	})
	return in, nil
}

func (c *Core) tvDiskList(r *http.Request) (any, error) {
	t, err := c.tvbox()
	if err != nil {
		return nil, err
	}
	q := r.URL.Query()
	return t.DiskList(r.Context(), q.Get("sourceId"), q.Get("path"))
}

func (c *Core) tvLiveGroups(r *http.Request) (any, error) {
	t, err := c.tvbox()
	if err != nil {
		return nil, err
	}
	return t.LiveGroups(r.Context())
}
