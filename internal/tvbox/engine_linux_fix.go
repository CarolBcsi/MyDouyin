package tvbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// mavenJar is a jar's path in a Maven repository and its SHA-256.
type mavenJar struct{ path, sha256 string }

// Engine 1.3.3 unpacks shelled spiders in unidbg 0.9.9 on unicorn 1.0.15,
// whose Linux libraries, x86-64 and arm64 alike, were published without some
// of their object files: loading one fails with "undefined symbol:
// helper_div_i32", so every shelled source fails on Linux while Windows and
// macOS are fine (#1413, #1058). unidbg 0.9.8 with the unicorn 1.0.14 it was
// released against loads, and has every method the engine calls. The two
// halves of unicorn cannot be mixed across versions.
const brokenUnicorn = "unicorn-1.0.15.jar"

var (
	unidbgJars = []mavenJar{
		{"commons-logging/commons-logging/1.2/commons-logging-1.2.jar", "daddea1ea0be0f56978ab3006b8ac92834afeefbd9b7e4e6316fca57df0fa636"},
		{"com/github/zhkl0228/unidbg-api/0.9.8/unidbg-api-0.9.8.jar", "972623b78dc13f8e1ab732998f89a3bdbf55e244de47df1034f11d75cfa7dbde"},
		{"com/github/zhkl0228/unidbg-android/0.9.8/unidbg-android-0.9.8.jar", "e2f71ffc5fdec4d4aaed71e7a9a2b06a9a3c7cc86316c573d1ea5bb5da8ab1fd"},
		{"com/github/zhkl0228/unicorn/1.0.14/unicorn-1.0.14.jar", "a18596ac7a21e07b0dddaee8d7be4d70619383ecfdb217038539a679731e7fa2"},
	}
	// mavenRepos are tried in order; the hash decides what is accepted.
	mavenRepos = []string{"https://maven.aliyun.com/repository/public/", "https://repo1.maven.org/maven2/"}
)

// repairUnidbg replaces the unidbg jars of the engine in dir that cannot run
// on Linux. An engine package without [brokenUnicorn] is left alone. The old
// jars go only once every new one is in place, [brokenUnicorn] last, and jars
// already fetched are kept, so an interrupted repair resumes.
func (c *Client) repairUnidbg(ctx context.Context, dir string) error {
	lib := filepath.Join(dir, "lib-unidbg")
	if _, err := os.Stat(filepath.Join(lib, brokenUnicorn)); err != nil {
		return nil
	}
	for _, j := range unidbgJars {
		if err := c.fetchJar(ctx, j, filepath.Join(lib, path.Base(j.path))); err != nil {
			return err
		}
	}
	for _, old := range []string{"unidbg-api-0.9.9.jar", "unidbg-android-0.9.9.jar", brokenUnicorn} {
		if err := os.Remove(filepath.Join(lib, old)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	// The engine appends to these, and what they tell is now mended.
	logs, _ := filepath.Glob(filepath.Join(engineJarCache(dir), "hardshell-*-unwrap.log"))
	for _, l := range logs {
		_ = os.Remove(l)
	}
	return nil
}

// engineJarCache is where the engine in dir keeps spider jars and the logs of
// unpacking them.
func engineJarCache(dir string) string {
	home := engineHome(os.Getenv("HOME"), dir)
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return filepath.Join(home, ".xiugou_tv_companion", "jars")
}

func (c *Client) fetchJar(ctx context.Context, j mavenJar, dst string) error {
	if b, err := os.ReadFile(dst); err == nil {
		if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) == j.sha256 {
			return nil
		}
	}
	var last error
	for _, repo := range mavenRepos {
		if last = c.fetchJarFrom(ctx, repo+j.path, j.sha256, dst); last == nil || ctx.Err() != nil {
			return last
		}
	}
	return last
}

func (c *Client) fetchJarFrom(ctx context.Context, src, want, dst string) error {
	f, err := os.CreateTemp(filepath.Dir(dst), ".fetch-*") // not .jar: the engine loads every jar here
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	sum := sha256.New()
	err = c.downloadTo(ctx, src, io.MultiWriter(f, sum), nil)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if hex.EncodeToString(sum.Sum(nil)) != want {
		return fmt.Errorf("tvbox: %s 校验不符", path.Base(dst))
	}
	if err := os.Chmod(f.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(f.Name(), dst)
}

// ---------------------------------------------------------------- engine logs

var (
	shellLogRe     = regexp.MustCompile(`\b(?:guarddecrypt|hardshell)-[\w-]+\.log\b`)
	shellErrorRe   = regexp.MustCompile(`Exception|Error|failed|失败|\[GuardDecryptor\]`)
	shellURLRe     = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://\S+`)
	shellSecretRe  = regexp.MustCompile(`(?i)\b(authorization|cookie|token|password|passwd|secret|bearer)\b.*`)
	maxShellLog    = int64(64 << 10)
	maxShellReason = 240
)

// ExplainEngineReply adds to the engine's failed /spider/call reply why a
// shelled spider would not unpack. The engine writes that only to a log under
// its home directory, which a container's user, and a paired phone or TV,
// cannot see. Any other reply is returned as it is.
func (c *Client) ExplainEngineReply(reply []byte) []byte {
	var rep spiderReply
	if json.Unmarshal(reply, &rep) != nil || rep.Code.v == 0 {
		return reply
	}
	detail := c.explainShell(rep)
	if detail == string(rep.Detail) {
		return reply
	}
	var fields map[string]any
	if json.Unmarshal(reply, &fields) != nil {
		return reply
	}
	fields["detail"] = detail
	out, err := json.Marshal(fields)
	if err != nil {
		return reply
	}
	return out
}

// explainShell is rep's detail, with the last error of the shell log it is
// about when there is one.
func (c *Client) explainShell(rep spiderReply) string {
	detail := string(rep.Detail)
	jars := engineJarCache(c.CompanionStatus().EngineDir)
	log := ""
	if name := shellLogRe.FindString(detail); name != "" {
		log = filepath.Join(jars, name)
	} else if needsDexLoader(rep) {
		// The shell stayed on, so its Init ran on the JVM; the reply says
		// nothing of the unpacking that failed before (#1058).
		log = newestFile(filepath.Join(jars, "hardshell-*-unwrap.log"))
	}
	reason := lastShellError(log)
	if reason == "" {
		return detail
	}
	if strings.Contains(reason, "libunicorn_java.so") {
		detail += "。引擎的 Linux 脱壳组件无法加载，伴侣会在启动引擎时自动联网更换（约 15 MB）：请确认伴侣能上网，再停止并重新启动安卓源引擎"
	}
	reason = strings.ReplaceAll(reason, filepath.Dir(filepath.Dir(jars)), "~")
	reason = shellURLRe.ReplaceAllString(reason, "[链接已隐藏]")
	reason = shellSecretRe.ReplaceAllString(reason, "[已隐藏]")
	if r := []rune(reason); len(r) > maxShellReason {
		reason = string(r[:maxShellReason]) + "…"
	}
	return detail + "。引擎日志：" + reason
}

func newestFile(glob string) string {
	files, _ := filepath.Glob(glob)
	newest, at := "", time.Time{}
	for _, f := range files {
		if fi, err := os.Stat(f); err == nil && fi.ModTime().After(at) {
			newest, at = f, fi.ModTime()
		}
	}
	return newest
}

// lastShellError is the last line of the log at p that tells an error, stack
// frames aside, "" when there is none.
func lastShellError(p string) string {
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.Size() > maxShellLog {
		_, _ = f.Seek(-maxShellLog, io.SeekEnd)
	}
	b, _ := io.ReadAll(io.LimitReader(f, maxShellLog))
	last := ""
	for line := range strings.Lines(string(b)) {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "at ") && shellErrorRe.MatchString(line) {
			last = line
		}
	}
	return last
}
