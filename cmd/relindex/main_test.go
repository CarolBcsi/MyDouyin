package main

import (
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// raw.githubusercontent.com serves a branch's old file for up to 5 minutes
// after a push. An index signed right after one must list the new file.
func TestManifestSumsRightAfterAPluginPush(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "margbug01", "mydouyin-plugins.git")
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "push")
	head := git("rev-parse", "HEAD")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url."+filepath.ToSlash(root)+"/.insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", "https://github.com/")

	const pushed = `{"plugins":["new"]}`
	old := http.DefaultClient.Transport
	t.Cleanup(func() { http.DefaultClient.Transport = old })
	http.DefaultClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body := `{"plugins":["old"]}`
		if strings.Contains(r.URL.Path, "/"+head+"/") {
			body = pushed
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})

	sums, err := manifestSums()
	if err != nil {
		t.Fatal(err)
	}
	if got := sums["plugins/index.json"]; got != sum([]byte(pushed)) {
		t.Errorf("signs %s, the file from before the push", got)
	}
}
