package tvbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// #1413, #1058: the engine package's unicorn 1.0.15 cannot be loaded on
// Linux, so no shelled source unpacked in the Docker companion. The jars are
// replaced by a matching set, from the second repository when the first one
// fails or hands out something else, and an engine without the broken jar is
// left alone.
func TestRepairUnidbg(t *testing.T) {
	bodies := map[string]string{}
	var jars []mavenJar
	for _, j := range unidbgJars {
		name := path.Base(j.path)
		bodies[name] = "good " + name
		sum := sha256.Sum256([]byte(bodies[name]))
		jars = append(jars, mavenJar{j.path, hex.EncodeToString(sum[:])})
	}
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "unicorn") {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("tampered"))
	}))
	defer mirror.Close()
	hits := 0
	central := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		_, _ = w.Write([]byte(bodies[path.Base(r.URL.Path)]))
	}))
	defer central.Close()
	oldJars, oldRepos := unidbgJars, mavenRepos
	t.Cleanup(func() { unidbgJars, mavenRepos = oldJars, oldRepos })
	unidbgJars, mavenRepos = jars, []string{mirror.URL + "/", central.URL + "/"}

	names := func(dir string) (out []string) {
		es, _ := os.ReadDir(filepath.Join(dir, "lib-unidbg"))
		for _, e := range es {
			out = append(out, e.Name())
		}
		return out
	}
	c := newCompanionClient(t, Config{})
	dir := t.TempDir()
	for _, n := range []string{"jna-5.14.0.jar", "unicorn-1.0.15.jar", "unidbg-android-0.9.9.jar", "unidbg-api-0.9.9.jar"} {
		writeFile(t, filepath.Join(dir, "lib-unidbg", n), "old")
	}

	mavenRepos = []string{mirror.URL + "/"}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := c.repairUnidbg(ctx, dir); err == nil {
		t.Fatal("tampered jars were accepted")
	}
	if got := names(dir); !slices.Contains(got, "unicorn-1.0.15.jar") || len(got) != 4 {
		t.Fatalf("a failed repair left %v", got)
	}

	mavenRepos = []string{mirror.URL + "/", central.URL + "/"}
	if err := c.repairUnidbg(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	want := []string{"commons-logging-1.2.jar", "jna-5.14.0.jar", "unicorn-1.0.14.jar", "unidbg-android-0.9.8.jar", "unidbg-api-0.9.8.jar"}
	if got := names(dir); !slices.Equal(got, want) {
		t.Fatalf("repaired lib-unidbg = %v, want %v", got, want)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "lib-unidbg", "unicorn-1.0.14.jar")); string(b) != bodies["unicorn-1.0.14.jar"] {
		t.Fatalf("unicorn = %q", b)
	}
	n := hits
	if err := c.repairUnidbg(context.Background(), dir); err != nil || hits != n {
		t.Fatalf("a repaired engine was fetched again: %v, %d requests", err, hits-n)
	}
}

// The engine leaves why a shell would not unpack in a log file a container's
// user never sees: a failed reply carries its last error, without addresses
// or credentials.
func TestExplainEngineReply(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	jars := filepath.Join(home, ".xiugou_tv_companion", "jars")
	writeFile(t, filepath.Join(jars, "guarddecrypt-f78e.log"), "== getLoader\n"+
		"Exception in thread \"main\" java.io.IOException: "+home+"/x http://pan.example/a?sign=SECRET1 cookie: SECRET2\n"+
		"\tat java.base/java.lang.Error.load(Native Method)\n")
	writeFile(t, filepath.Join(jars, "hardshell-aowu-unwrap.log"), "[Hardshell/unwrap] failed: java.lang.UnsatisfiedLinkError: "+
		"/data/libunicorn_java.so: undefined symbol: helper_div_i32\n\tat unicorn.Unicorn.<clinit>(Unicorn.java:43)\n")

	c := newCompanionClient(t, Config{ProfileDir: t.TempDir()})
	got := string(c.ExplainEngineReply([]byte(`{"code":500,"error":"站点暂不可用","detail":"解密失败 exit=1，详见 guarddecrypt-f78e.log"}`)))
	if !strings.Contains(got, "java.io.IOException") || !strings.Contains(got, `"error":"站点暂不可用"`) {
		t.Errorf("no reason in %s", got)
	}
	for _, leak := range []string{"SECRET1", "SECRET2", "pan.example", home, "Native Method"} {
		if strings.Contains(got, leak) {
			t.Errorf("%q leaked into %s", leak, got)
		}
	}

	// aowu's failure names no log; the reply must still read as a missing dex loader.
	got = string(c.ExplainEngineReply([]byte(`{"code":500,"detail":"com.github.catvod.spider.Init: java.lang.NoClassDefFoundError: dalvik/system/DexClassLoader"}`)))
	if !strings.Contains(got, "helper_div_i32") || !strings.Contains(got, "DexClassLoader") || !strings.Contains(got, "请直接重试") {
		t.Errorf("aowu reply = %s", got)
	}

	for _, same := range []string{`{"code":0,"data":"guarddecrypt-f78e.log"}`, `{"code":500,"detail":"详见 guarddecrypt-0000.log"}`, `not json guarddecrypt-f78e.log`} {
		if got := string(c.ExplainEngineReply([]byte(same))); got != same {
			t.Errorf("%s became %s", same, got)
		}
	}
}

// fakeMaven has the client fetch the unidbg jars from repos, handlers given
// each jar's body, with short waits. The client is closed before this is undone.
func fakeMaven(t *testing.T, repos ...func(w http.ResponseWriter, r *http.Request, body string)) {
	t.Helper()
	oldJars, oldRepos, oldStall, oldRetry, oldOn := unidbgJars, mavenRepos, mavenStall, mavenRetry, repairsUnidbg
	t.Cleanup(func() {
		unidbgJars, mavenRepos, mavenStall, mavenRetry, repairsUnidbg = oldJars, oldRepos, oldStall, oldRetry, oldOn
	})
	bodies := map[string]string{}
	unidbgJars, mavenRepos = nil, nil
	for _, j := range oldJars {
		name := path.Base(j.path)
		bodies[name] = strings.Repeat(name+"\n", 20)
		sum := sha256.Sum256([]byte(bodies[name]))
		unidbgJars = append(unidbgJars, mavenJar{j.path, hex.EncodeToString(sum[:])})
	}
	for _, serve := range repos {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			serve(w, r, bodies[path.Base(r.URL.Path)])
		}))
		t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
		mavenRepos = append(mavenRepos, srv.URL+"/")
	}
	mavenStall, mavenRetry, repairsUnidbg = 120*time.Millisecond, 20*time.Millisecond, true
}

// brokenEngine is a client whose installed engine has the broken unicorn.
func brokenEngine(t *testing.T) (c *Client, lib string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake java is a shell script")
	}
	fake := newFakeCompanion(t)
	engine := t.TempDir()
	writeFile(t, filepath.Join(engine, companionJar), "jar")
	lib = filepath.Join(engine, "lib-unidbg")
	for _, n := range []string{"jna-5.14.0.jar", "unicorn-1.0.15.jar", "unidbg-android-0.9.9.jar", "unidbg-api-0.9.9.jar"} {
		writeFile(t, filepath.Join(lib, n), "old")
	}
	java, _ := fakeJava(t, fake.port, "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	c = newCompanionClient(t, Config{})
	c.ConfigureCompanion(engine, java, "")
	return c, lib
}

func libNames(lib string) string {
	es, _ := os.ReadDir(lib)
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return strings.Join(out, " ")
}

const (
	brokenLib = "jna-5.14.0.jar unicorn-1.0.15.jar unidbg-android-0.9.9.jar unidbg-api-0.9.9.jar"
	mendedLib = "commons-logging-1.2.jar jna-5.14.0.jar unicorn-1.0.14.jar unidbg-android-0.9.8.jar unidbg-api-0.9.8.jar"
)

// hang sends the first bytes of body and then nothing more.
func hang(w http.ResponseWriter, r *http.Request, body string) {
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = io.WriteString(w, body[:10])
	w.(http.Flusher).Flush()
	<-r.Context().Done()
}

// A NAS whose way to Maven is slow or stuck starts its engine at once, and
// still ends up with the working jars. No repository finishes a jar before the
// engine is up, so a launch that waited for one would never return.
func TestEngineStartsWhileUnidbgIsFetched(t *testing.T) {
	started := make(chan struct{})
	var requests atomic.Int32
	whole := func(w http.ResponseWriter, r *http.Request, body string) {
		requests.Add(1)
		<-started
		_, _ = io.WriteString(w, body)
	}
	seen := sync.Map{}
	for _, tc := range []struct {
		name  string
		stall time.Duration
		repos []func(http.ResponseWriter, *http.Request, string)
		check func(t *testing.T)
	}{
		{name: "goes silent once connected, then recovers", repos: []func(http.ResponseWriter, *http.Request, string){
			func(w http.ResponseWriter, r *http.Request, body string) {
				if _, again := seen.LoadOrStore(r.URL.Path, true); !again {
					hang(w, r, body)
					return
				}
				whole(w, r, body)
			},
		}},
		{name: "slow but never silent", stall: 250 * time.Millisecond, repos: []func(http.ResponseWriter, *http.Request, string){
			func(w http.ResponseWriter, r *http.Request, body string) {
				requests.Add(1)
				// Drip while waiting for the engine to start so the stream is never silent,
				// then take longer in total for unicorn than the stall timeout.
				i := 0
				for i < len(body)-1 {
					select {
					case <-started:
						goto finish
					case <-r.Context().Done():
						return
					case <-time.After(25 * time.Millisecond):
						_, _ = io.WriteString(w, body[i:i+1])
						w.(http.Flusher).Flush()
						i++
					}
				}
				select {
				case <-started:
				case <-r.Context().Done():
					return
				}
			finish:
				if strings.Contains(r.URL.Path, "unicorn") {
					rest := body[i:]
					step := max(len(rest)/18, 1)
					for pos := 0; pos < len(rest); pos += step {
						_, _ = io.WriteString(w, rest[pos:min(pos+step, len(rest))])
						w.(http.Flusher).Flush()
						select {
						case <-r.Context().Done():
							return
						case <-time.After(20 * time.Millisecond):
						}
					}
					return
				}
				_, _ = io.WriteString(w, body[i:])
				w.(http.Flusher).Flush()
			},
		}, check: func(t *testing.T) {
			if n := requests.Load(); n != 4 {
				t.Errorf("a slow download was given up: %d requests for 4 jars", n)
			}
		}},
		{name: "first repository stuck", repos: []func(http.ResponseWriter, *http.Request, string){hang, whole}},
		{name: "breaks off every time", repos: []func(http.ResponseWriter, *http.Request, string){
			func(w http.ResponseWriter, r *http.Request, body string) {
				<-started
				if requests.Add(1)%2 == 0 {
					w.WriteHeader(http.StatusBadGateway) // keeps what is fetched
					return
				}
				from := 0
				if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &from); err == nil {
					w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(body)-1, len(body)))
					w.Header().Set("Content-Length", strconv.Itoa(len(body)-from))
					w.WriteHeader(http.StatusPartialContent)
				} else {
					w.Header().Set("Content-Length", strconv.Itoa(len(body)))
				}
				_, _ = io.WriteString(w, body[from:min(from+len(body)/3+1, len(body))])
			},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			started = make(chan struct{})
			requests.Store(0)
			fakeMaven(t, tc.repos...)
			if tc.stall > 0 {
				mavenStall = tc.stall
			}
			c, lib := brokenEngine(t)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			st, err := c.StartCompanion(ctx)
			got := libNames(lib)
			close(started)
			if err != nil || !st.Running {
				t.Fatalf("the engine did not start: %+v, %v", st, err)
			}
			if !strings.Contains(got, brokenUnicorn) {
				t.Fatalf("the engine started after the jars were replaced: %s", got)
			}
			if _, err := c.Home(ctx, spiderSite); err != nil {
				t.Errorf("a source without a shell: %v", err)
			}
			waitFor(t, "the working jars", func() bool { return libNames(lib) == mendedLib })
			if st := c.CompanionStatus(); !st.Running {
				t.Error("replacing the jars stopped the engine")
			}
			if tc.check != nil {
				tc.check(t)
			}
		})
	}
}

// Stopping the engine, as the companion does when it quits, ends the download
// at once and leaves no half-written file; jars already whole are not fetched
// again.
func TestStoppingTheEngineEndsTheUnidbgDownload(t *testing.T) {
	var stuck atomic.Bool
	stuck.Store(true)
	var small atomic.Int32
	reached := make(chan struct{}, 8)
	fakeMaven(t, func(w http.ResponseWriter, r *http.Request, body string) {
		if !strings.Contains(r.URL.Path, "unicorn") {
			small.Add(1)
			_, _ = io.WriteString(w, body)
			return
		}
		if stuck.Load() {
			reached <- struct{}{}
			hang(w, r, body)
			return
		}
		_, _ = io.WriteString(w, body)
	})
	mavenStall = time.Minute
	c, lib := brokenEngine(t)
	writeFile(t, filepath.Join(lib, ".fetch-killed"), "half") // a companion killed before
	if _, err := c.StartCompanion(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reached:
	case <-time.After(5 * time.Second):
		t.Fatal("the last jar was never asked for")
	}
	stopped := make(chan error, 1)
	go func() { stopped <- c.StopCompanion() }()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stopping waited for the download")
	}
	if got := libNames(lib); strings.Contains(got, ".fetch-") || !strings.Contains(got, brokenUnicorn) {
		t.Fatalf("stopping left %s", got)
	}
	stuck.Store(false)
	if _, err := c.StartCompanion(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the working jars", func() bool { return libNames(lib) == mendedLib })
	if n := small.Load(); n != 3 {
		t.Errorf("whole jars were fetched again: %d requests for 3", n)
	}
}

// An engine that tried an aowu source before its unidbg was mended keeps the
// spider as it was (#1058): the error asks for the restart it takes. One
// started since does not say so.
func TestStaleShellAsksForARestart(t *testing.T) {
	fakeMaven(t, func(w http.ResponseWriter, r *http.Request, body string) { _, _ = io.WriteString(w, body) })
	c, lib := brokenEngine(t)
	shelled := spiderSite
	shelled.Key = "shelled"
	ask := func() string {
		if _, err := c.StartCompanion(context.Background()); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the working jars", func() bool { return libNames(lib) == mendedLib })
		_, err := c.Home(context.Background(), shelled)
		return fmt.Sprint(err)
	}
	if got := ask(); !strings.Contains(got, "重新启动安卓源引擎") {
		t.Errorf("stale shell: %s", got)
	}
	if err := c.StopCompanion(); err != nil {
		t.Fatal(err)
	}
	if got := ask(); strings.Contains(got, "重新启动安卓源引擎") {
		t.Errorf("after the restart: %s", got)
	}
}
