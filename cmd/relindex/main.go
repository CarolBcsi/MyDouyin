// Command relindex signs the index of the release files and checks what the
// places and mirrors the apps download from really serve.
//
//	relindex build -out docs/mydouyin/release-index.json [-mirrors a,b] [-key file]
//	relindex check -index docs/mydouyin/release-index.json
package main

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"douyin/internal/netproxy"
)

func main() {
	if len(os.Args) < 2 {
		fail(errors.New("usage: relindex build|check"))
	}
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	switch os.Args[1] {
	case "build":
		out := fs.String("out", "", "index to write; the mirrors it lists already are kept")
		mirrors := fs.String("mirrors", "", "comma-separated prefixes to list instead")
		key := fs.String("key", "", "private key file (default: MYGO_UPDATER_PRIVATE_KEY, or mygo's key of MyDouyin)")
		fs.Parse(os.Args[2:])
		fail(build(*out, *mirrors, *key))
	case "check":
		index := fs.String("index", "", "index the places should serve")
		fs.Parse(os.Args[2:])
		fail(check(*index))
	default:
		fail(fmt.Errorf("unknown command %q", os.Args[1]))
	}
}

func fail(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "relindex:", err)
		os.Exit(1)
	}
}

func get(url string, header ...string) ([]byte, *http.Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Cache-Control", "no-cache")
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err == nil && resp.StatusCode >= 300 {
		err = fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return b, resp, err
}

func build(out, mirrors, keyFile string) error {
	if out == "" {
		return errors.New("build needs -out")
	}
	key, err := privateKey(keyFile)
	if err != nil {
		return err
	}
	x := netproxy.ReleaseIndex{Mirrors: netproxy.DefaultMirrors()}
	if raw, err := os.ReadFile(out); err == nil {
		if x, err = netproxy.OpenReleaseIndex(raw, netproxy.ReleasePublicKey); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if mirrors != "" {
		x.Mirrors = strings.Split(mirrors, ",")
	}
	x.Serial = max(time.Now().Unix(), x.Serial+1)
	if x.Files, err = manifestSums(); err != nil {
		return err
	}
	raw, err := x.Sign(key)
	if err != nil {
		return err
	}
	if _, err := netproxy.OpenReleaseIndex(raw, netproxy.ReleasePublicKey); err != nil {
		return fmt.Errorf("signed with another key than the apps know: %w", err)
	}
	if err := os.WriteFile(out, raw, 0o644); err != nil {
		return err
	}
	fmt.Printf("%s: serial %d, %d manifests, mirrors %s\n", out, x.Serial, len(x.Files), strings.Join(x.Mirrors, " "))
	return nil
}

func manifestSums() (map[string]string, error) {
	sums := map[string]string{}
	for name, url := range netproxy.ReleaseManifests() {
		url, err := atLatestCommit(url)
		if err != nil {
			return nil, err
		}
		b, _, err := get(url)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", url, err)
		}
		if strings.HasSuffix(name, ".json") && !json.Valid(b) {
			return nil, fmt.Errorf("%s: not JSON", url)
		}
		sums[name] = sum(b)
	}
	return sums, nil
}

// atLatestCommit names the branch's newest commit in a raw.githubusercontent.com
// URL, which serves a branch's old file for minutes after a push. Other URLs
// stay as they are.
func atLatestCommit(url string) (string, error) {
	const host = "https://raw.githubusercontent.com/"
	rest, ok := strings.CutPrefix(url, host)
	if !ok {
		return url, nil
	}
	parts := strings.SplitN(rest, "/", 4)
	if len(parts) != 4 {
		return "", fmt.Errorf("%s: names no file of a branch", url)
	}
	repo := parts[0] + "/" + parts[1]
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "ls-remote", "https://github.com/"+repo+".git", "refs/heads/"+parts[2]).Output()
	if err != nil {
		return "", fmt.Errorf("git ls-remote %s: %w", repo, err)
	}
	commit, _, ok := strings.Cut(string(out), "\t")
	if !ok {
		return "", fmt.Errorf("%s has no branch %s", repo, parts[2])
	}
	return host + repo + "/" + commit + "/" + parts[3], nil
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func privateKey(file string) (ed25519.PrivateKey, error) {
	text := os.Getenv("MYGO_UPDATER_PRIVATE_KEY")
	if file != "" || text == "" {
		if file = cmp.Or(file, os.Getenv("MYGO_UPDATER_KEY_FILE")); file == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, err
			}
			file = filepath.Join(home, "Library/Application Support/mygo/update-keys/MyDouyin/mygo-update.key")
		}
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		text = string(b)
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil || len(key) != ed25519.PrivateKeySize {
		return nil, errors.New("not an Ed25519 private key")
	}
	return key, nil
}

// check prints a line for each place and file, and fails when a file differs
// from the index or no mirror serves it. An index that has not reached
// jsDelivr or GitHub Pages yet is only told: apps take the newest they find.
func check(index string) error {
	raw, err := os.ReadFile(index)
	if err != nil {
		return err
	}
	want, err := netproxy.OpenReleaseIndex(raw, netproxy.ReleasePublicKey)
	if err != nil {
		return err
	}
	type job struct {
		what, url string
		mirror    string // "" for the index itself
		test      func(body []byte, resp *http.Response) string
	}
	var jobs []job
	for _, url := range netproxy.ReleaseIndexURLs() {
		jobs = append(jobs, job{what: "index", url: url, test: func(b []byte, _ *http.Response) string {
			got, err := netproxy.OpenReleaseIndex(b, netproxy.ReleasePublicKey)
			switch {
			case err != nil:
				return err.Error()
			case got.Serial != want.Serial:
				return fmt.Sprintf("has serial %d, not %d yet", got.Serial, want.Serial)
			}
			return ""
		}})
	}
	files := netproxy.ReleaseManifests()
	mirrors := append([]string{""}, want.Mirrors...)
	for _, mirror := range mirrors {
		for _, name := range slices.Sorted(maps.Keys(files)) {
			jobs = append(jobs, job{what: name, url: mirror + files[name], mirror: cmp.Or(mirror, "GitHub"), test: func(b []byte, _ *http.Response) string {
				if sum(b) != want.Files[name] {
					return "is not the file the index lists"
				}
				return ""
			}})
		}
		// The host behind GitHub's redirect is the one that gets blocked.
		apk, err := newestAPK(files["mobile-latest.json"])
		if err != nil {
			return err
		}
		jobs = append(jobs, job{what: filepath.Base(apk), url: mirror + apk, mirror: cmp.Or(mirror, "GitHub"), test: func(b []byte, resp *http.Response) string {
			if resp.StatusCode != http.StatusPartialContent || len(b) != 1<<16 {
				return "does not resume downloads"
			}
			return ""
		}})
	}

	results := make([]string, len(jobs))
	slots := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for i, j := range jobs {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			var header []string
			if strings.HasSuffix(j.what, ".apk") {
				header = []string{"Range", fmt.Sprintf("bytes=1000-%d", 1000+1<<16-1)}
			}
			b, resp, err := get(j.url, header...)
			if err != nil {
				results[i] = err.Error()
			} else {
				results[i] = j.test(b, resp)
			}
		})
	}
	wg.Wait()

	good := map[string]int{}
	bad := map[string]int{}
	for i, j := range jobs {
		if results[i] == "" {
			good[j.mirror]++
		} else {
			bad[j.mirror]++
			fmt.Printf("  %s: %s\n    %s\n", j.what, results[i], j.url)
		}
	}
	fmt.Printf("index: at %d of %d places\n", good[""], good[""]+bad[""])
	var failed []string
	for _, mirror := range mirrors {
		mirror = cmp.Or(mirror, "GitHub")
		fmt.Printf("%s: %d of %d files\n", mirror, good[mirror], good[mirror]+bad[mirror])
		if bad[mirror] > 0 {
			failed = append(failed, mirror)
		}
	}
	if good[""] == 0 {
		return errors.New("no place serves the index")
	}
	if len(failed) > 0 {
		return fmt.Errorf("not all files at %s", strings.Join(failed, ", "))
	}
	return nil
}

func newestAPK(manifest string) (string, error) {
	b, _, err := get(manifest)
	if err != nil {
		return "", err
	}
	var m struct {
		Assets map[string]any `json:"assets"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return "", err
	}
	for name := range m.Assets {
		if strings.HasSuffix(name, "-universal.apk") && !strings.Contains(name, "api22") {
			return strings.TrimSuffix(manifest, "mobile-latest.json") + name, nil
		}
	}
	return "", errors.New("mobile-latest.json lists no universal APK")
}
