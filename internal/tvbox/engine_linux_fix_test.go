package tvbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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
	if err := c.repairUnidbg(context.Background(), dir); err == nil {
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
	if !strings.Contains(got, "helper_div_i32") || !strings.Contains(got, "DexClassLoader") || !strings.Contains(got, "脱壳组件") {
		t.Errorf("aowu reply = %s", got)
	}

	for _, same := range []string{`{"code":0,"data":"guarddecrypt-f78e.log"}`, `{"code":500,"detail":"详见 guarddecrypt-0000.log"}`, `not json guarddecrypt-f78e.log`} {
		if got := string(c.ExplainEngineReply([]byte(same))); got != same {
			t.Errorf("%s became %s", same, got)
		}
	}
}
