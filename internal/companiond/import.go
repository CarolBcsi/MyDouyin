package companiond

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"douyin/internal/comic"
	"douyin/internal/companion"
	"douyin/internal/davsync"
	"douyin/internal/plugin"
	"douyin/internal/tvbox"
)

// pushedSettings are the desktop settings a companion keeps. The rest, its
// proxy included, are about that computer.
var pushedSettings = []string{"tiktokRegion", "danmakuBlock", "tts", "fqTTS"}

// importCompanionFiles merges files a paired desktop pushed into this
// machine's, the desktop's values winning. Nothing here is deleted, so a push
// cut short can be sent again. Only files the companion exports are taken.
func (s *Server) importCompanionFiles(_ context.Context, in companion.Export) (companion.ImportResult, error) {
	s.importMu.Lock()
	defer s.importMu.Unlock()

	files := map[string][]byte{}
	for _, f := range in.Files {
		if path.Clean(f.Path) == f.Path && len(f.Data) > 0 {
			files[f.Path] = f.Data
		}
	}
	res := companion.ImportResult{Applied: []string{}, Skipped: []string{}}

	applied, skipped := s.importPlugins(files)
	res.Applied = append(res.Applied, applied...)
	res.Skipped = append(res.Skipped, skipped...)

	restored, err := s.applyBackupArchive(s.pushedArchive(files))
	if err != nil {
		return res, err
	}
	res.Applied = append(res.Applied, restored...)

	for rel, data := range files {
		var err error
		switch {
		case comic.IsSyncPath(rel):
			err = comic.MergeSyncFile(s.douyinDir(), companion.File{Path: rel, Data: data})
		case path.Dir(rel) == "Douyin/tvbox/"+tvbox.SyncedSubsDir && !strings.HasPrefix(path.Base(rel), "."):
			err = writeAtomic0600(s.dataPath(rel), data)
		case rel == "Douyin/tvbox/tvbox-history.json":
			err = s.mergeDataFile(rel, data, mergeTVHistory)
		case rel == "Douyin/tvbox/tvbox-favorites.json":
			err = s.mergeDataFile(rel, data, mergeTVFavorites)
		default:
			continue
		}
		if err != nil {
			return res, err
		}
		res.Applied = append(res.Applied, rel)
	}
	if s.tvbox != nil {
		s.tvbox.ReloadFromDisk()
	}

	applied, skipped, err = s.importLogins(files)
	res.Applied = append(res.Applied, applied...)
	res.Skipped = append(res.Skipped, skipped...)
	slices.Sort(res.Applied)
	slices.Sort(res.Skipped)
	return res, err
}

func (s *Server) dataPath(rel string) string {
	return filepath.Join(s.dataDir, filepath.FromSlash(rel))
}

func (s *Server) mergeDataFile(rel string, in []byte, merge func(kept, in []byte) ([]byte, error)) error {
	kept, _ := os.ReadFile(s.dataPath(rel))
	out, err := merge(kept, in)
	if err != nil {
		return errBadInput(rel + " 格式无效：" + err.Error())
	}
	return writeAtomic0600(s.dataPath(rel), out)
}

func mergeTVHistory(kept, in []byte) ([]byte, error) {
	return companion.MergeList(kept, in, func(e tvbox.HistoryEntry) string { return e.SiteKey + "\x00" + e.VodID }, func(k, i tvbox.HistoryEntry) tvbox.HistoryEntry {
		if k.UpdatedAt.After(i.UpdatedAt) {
			return k
		}
		return i
	})
}

func mergeTVFavorites(kept, in []byte) ([]byte, error) {
	return companion.MergeList(kept, in, func(e tvbox.FavoriteEntry) string { return e.SiteKey + "\x00" + e.VodID }, func(k, _ tvbox.FavoriteEntry) tvbox.FavoriteEntry { return k })
}

// importPlugins installs the plugin packages in files, leaving one this
// machine has at the same version or a newer one.
func (s *Server) importPlugins(files map[string][]byte) (applied, skipped []string) {
	const dir = "Douyin/plugins/"
	bundles := map[string]plugin.Bundle{}
	for rel, data := range files {
		id, name, ok := strings.Cut(strings.TrimPrefix(rel, dir), "/")
		if !ok || !strings.HasPrefix(rel, dir) || sanitizeBackupPluginID(id) == "" {
			continue
		}
		b := bundles[id]
		if b.Files == nil {
			b = plugin.Bundle{ID: id, Files: map[string][]byte{}}
		}
		if name == "manifest.json" {
			b.ManifestJSON = data
		} else {
			b.Files[name] = data
		}
		bundles[id] = b
	}
	for id, b := range bundles {
		var m plugin.Manifest
		if json.Unmarshal(b.ManifestJSON, &m) != nil {
			skipped = append(skipped, "plugin:"+id)
			continue
		}
		if cur, ok := s.plugins.Manifest(id); ok && plugin.CompareVersions(cur.Version, m.Version) >= 0 {
			continue
		}
		if _, err := s.plugins.Install(b); err != nil {
			s.log.Printf("companiond: install pushed plugin %s: %v", id, err)
			skipped = append(skipped, "plugin:"+id)
			continue
		}
		applied = append(applied, "plugin:"+id)
	}
	s.syncPluginSources()
	return applied, skipped
}

// pushedArchive is what of files a backup holds too, to restore as one.
func (s *Server) pushedArchive(files map[string][]byte) BackupArchive {
	ar := BackupArchive{
		TVBoxState:      files["Douyin/tvbox/tvbox-state.json"],
		LiveFollows:     files["Douyin/live-follows.json"],
		FanqieShelf:     files["Douyin/fanqie/fanqie-shelf.json"],
		FanqieSources:   files["Douyin/fanqie/fanqie-sources.json"],
		XimalayaSubs:    files["Douyin/ximalaya-subs.json"],
		PluginHistories: map[string]json.RawMessage{},
		PluginSessions:  map[string]json.RawMessage{},
		PluginSecrets:   map[string]json.RawMessage{},
		PluginOrigins:   map[string]json.RawMessage{},
		PluginKV:        map[string]json.RawMessage{},
	}
	var all map[string]json.RawMessage
	if json.Unmarshal(files["Douyin/settings.json"], &all) == nil {
		keep := map[string]json.RawMessage{}
		for _, k := range pushedSettings {
			if v, ok := all[k]; ok {
				keep[k] = v
			}
		}
		ar.Settings, _ = json.Marshal(keep)
	}
	for _, id := range s.knownPluginIDs() {
		for suffix, to := range map[string]map[string]json.RawMessage{
			"-history.json": ar.PluginHistories,
			"-session.json": ar.PluginSessions,
			"-secrets.json": ar.PluginSecrets,
			"-origins.json": ar.PluginOrigins,
			"-kv.json":      ar.PluginKV,
		} {
			data := files["Douyin/"+id+suffix]
			if data == nil || suffix == "-session.json" && !companion.InspectPluginSession(id, data).LoggedIn {
				continue
			}
			to[id] = data
		}
	}
	return ar
}

// importLogins takes the platforms' sign-ins. One that turns out signed out
// leaves what was here.
func (s *Server) importLogins(files map[string][]byte) (applied, skipped []string, err error) {
	var in []companion.File
	for _, rel := range exportFilesByPart[companion.PartSessions] {
		if data := files[rel]; data != nil {
			in = append(in, companion.File{Path: rel, Data: data})
		}
	}
	in = davsync.MergeAccountLists(in, func(rel string) []byte {
		b, _ := os.ReadFile(s.dataPath(rel))
		return b
	})
	for _, f := range in {
		dest := s.dataPath(f.Path)
		old, readErr := os.ReadFile(dest)
		if err := writeAtomic0600(dest, f.Data); err != nil {
			return applied, skipped, err
		}
		if s.accounts.IsSessionExportable(f.Path) {
			applied = append(applied, f.Path)
			continue
		}
		skipped = append(skipped, f.Path)
		if readErr != nil {
			err = os.Remove(dest)
		} else {
			err = writeAtomic0600(dest, old)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return applied, skipped, err
		}
	}
	return applied, skipped, nil
}
