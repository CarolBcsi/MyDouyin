package comic

import (
	"encoding/json"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"douyin/internal/atomicfile"
	"douyin/internal/companion"
)

const syncDir = "Douyin/"

// syncFiles are the files a Manager keeps in its profile folder: how each
// joins what another device has, nil to replace it.
var syncFiles = []struct {
	name  *regexp.Regexp
	merge func(kept, in []byte) ([]byte, error)
}{
	{regexp.MustCompile(`^comic-repos\.json$`), mergeRepos},
	{regexp.MustCompile(`^comic-sources\.json$`), mergeSources},
	{regexp.MustCompile(`^comic-shelf\.json$`), mergeShelf},
	{regexp.MustCompile(`^comic-progress\.json$`), mergeProgress},
	{regexp.MustCompile(`^comic-settings-[A-Za-z0-9._-]+\.json$`), companion.MergeObject},
	{regexp.MustCompile(`^comic-(data|cookies)-[A-Za-z0-9._-]+\.json$`), nil},
	{regexp.MustCompile(`^comic-sources/[A-Za-z0-9_-][A-Za-z0-9._-]*\.js$`), nil},
}

// IsSyncPath reports whether rel, a path under the config dir as the
// companion sends them, is a file MergeSyncFile takes.
func IsSyncPath(rel string) bool {
	name, ok := strings.CutPrefix(rel, syncDir)
	if !ok {
		return false
	}
	for _, f := range syncFiles {
		if f.name.MatchString(name) {
			return true
		}
	}
	return false
}

// SyncFiles are the comic files in profileDir, for another device.
func SyncFiles(profileDir string) []companion.File {
	var out []companion.File
	for _, pattern := range []string{"comic-*.json", "comic-sources/*.js"} {
		paths, _ := filepath.Glob(filepath.Join(profileDir, filepath.FromSlash(pattern)))
		for _, p := range paths {
			name, err := filepath.Rel(profileDir, p)
			if err != nil {
				continue
			}
			rel := syncDir + filepath.ToSlash(name)
			if !IsSyncPath(rel) {
				continue
			}
			if raw, err := os.ReadFile(p); err == nil && len(raw) > 0 {
				out = append(out, companion.File{Path: rel, Data: raw})
			}
		}
	}
	return out
}

// MergeSyncFile joins f, one of another device's SyncFiles, to profileDir's.
// No Manager may be open on profileDir, as it would save over the result.
func MergeSyncFile(profileDir string, f companion.File) error {
	name := strings.TrimPrefix(f.Path, syncDir)
	dest := filepath.Join(profileDir, filepath.FromSlash(name))
	data := f.Data
	for _, s := range syncFiles {
		if !s.name.MatchString(name) || s.merge == nil {
			continue
		}
		kept, _ := os.ReadFile(dest)
		merged, err := s.merge(kept, f.Data)
		if err != nil {
			return err
		}
		data = merged
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return err
	}
	return atomicfile.Write(dest, data, 0o600)
}

func mergeRepos(kept, in []byte) ([]byte, error) {
	return companion.MergeList(kept, in, func(r RepoSubscription) string { return r.URL }, func(k, i RepoSubscription) RepoSubscription {
		if k.UpdatedAt.After(i.UpdatedAt) {
			return k
		}
		return i
	})
}

// mergeSources keeps how this machine reaches a source: the other's proxy is
// often one on its own loopback.
func mergeSources(kept, in []byte) ([]byte, error) {
	var recs []persistedSourceRecord
	if err := json.Unmarshal(in, &recs); err != nil {
		return nil, err
	}
	for i := range recs {
		if isLoopbackProxy(recs[i].ProxyURL) {
			recs[i].NetworkMode, recs[i].ProxyURL = "", ""
		}
	}
	in, err := json.Marshal(recs)
	if err != nil {
		return nil, err
	}
	return companion.MergeList(kept, in, func(r persistedSourceRecord) string {
		if validateSourceKey(r.Key) != nil {
			return ""
		}
		return r.Key
	}, func(k, i persistedSourceRecord) persistedSourceRecord {
		i.NetworkMode, i.ProxyURL = k.NetworkMode, k.ProxyURL
		return i
	})
}

func isLoopbackProxy(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return u.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
}

func mergeShelf(kept, in []byte) ([]byte, error) {
	return companion.MergeList(kept, in, func(e ShelfEntry) string {
		if e.SourceKey == "" || e.ComicID == "" {
			return ""
		}
		return e.SourceKey + "\x00" + e.ComicID
	}, func(k, i ShelfEntry) ShelfEntry {
		if k.UpdatedAt.After(i.UpdatedAt) {
			return k
		}
		return i
	})
}

func mergeProgress(kept, in []byte) ([]byte, error) {
	var a, b map[string]ReadProgress
	_ = json.Unmarshal(kept, &a)
	if err := json.Unmarshal(in, &b); err != nil {
		return nil, err
	}
	if a == nil {
		a = map[string]ReadProgress{}
	}
	for k, p := range b {
		if !a[k].UpdatedAt.After(p.UpdatedAt) {
			a[k] = p
		}
	}
	return json.MarshalIndent(a, "", "  ")
}
