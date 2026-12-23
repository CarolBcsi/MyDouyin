package tvbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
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
	// mavenStall is how long a repository may send nothing before the next is
	// tried, mavenRetry the wait after every one failed, doubling up to 32 times.
	mavenStall = 30 * time.Second
	mavenRetry = time.Minute

	repairsUnidbg = runtime.GOOS == "linux"
)

// unidbgRepair is one background run of [Client.repairUnidbg].
type unidbgRepair struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func hasBrokenUnidbg(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "lib-unidbg", brokenUnicorn))
	return err == nil
}

// startUnidbgRepair mends the engine in dir in the background, unless that is
// under way or not needed. Nothing waits for it: a NAS may take minutes for
// these jars, or not reach Maven at all, and sources without a shell run
// meanwhile. The engine starts a JVM on lib-unidbg/* for each shell it unpacks,
// so a running one picks the new jars up. [Client.StopCompanion] ends it.
func (m *companion) startUnidbgRepair(dir string) {
	if !repairsUnidbg || !hasBrokenUnidbg(dir) {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.repair != nil {
		select {
		case <-m.repair.done:
		default:
			return
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &unidbgRepair{cancel: cancel, done: make(chan struct{})}
	m.repair = r
	go func() {
		defer close(r.done)
		defer cancel()
		if err := m.c.repairUnidbg(ctx, dir); err != nil && ctx.Err() == nil {
			log.Printf("tvbox: could not replace the engine's Linux unidbg: %v", err)
		}
	}()
}

// repairUnidbg replaces the unidbg jars of the engine in dir that cannot run
// on Linux, trying until ctx ends. An engine without [brokenUnicorn] is left
// alone. The new jars wait under a name the engine does not load until all are
// there, and [brokenUnicorn] goes last, so an interrupted repair resumes.
func (c *Client) repairUnidbg(ctx context.Context, dir string) error {
	if !hasBrokenUnidbg(dir) {
		return nil
	}
	lib := filepath.Join(dir, "lib-unidbg")
	halves, _ := filepath.Glob(filepath.Join(lib, ".fetch-*")) // of a process killed while fetching
	for _, f := range halves {
		_ = os.Remove(f)
	}
	const ready = ".new"
	for _, j := range unidbgJars {
		dst := filepath.Join(lib, path.Base(j.path))
		if j.at(dst) || j.at(dst+ready) {
			continue
		}
		if err := c.fetchJar(ctx, j, dst+ready); err != nil {
			return err
		}
	}
	for _, j := range unidbgJars {
		dst := filepath.Join(lib, path.Base(j.path))
		if err := os.Rename(dst+ready, dst); err != nil && !errors.Is(err, os.ErrNotExist) {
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

// at reports whether the whole of j is at p.
func (j mavenJar) at(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	sum := sha256.New()
	_, err = io.Copy(sum, f)
	return err == nil && hex.EncodeToString(sum.Sum(nil)) == j.sha256
}

// fetchJar puts j at dst, asking each repository in turn, again and again
// until ctx ends. A download that breaks off goes on where it stopped, from
// whichever repository answers next, so a poor connection gets there too.
func (c *Client) fetchJar(ctx context.Context, j mavenJar, dst string) error {
	f, err := os.CreateTemp(filepath.Dir(dst), ".fetch-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	have := int64(0)
	for wait := mavenRetry; ; wait = min(2*wait, 32*mavenRetry) {
		var failed error
		for _, repo := range mavenRepos {
			failed = c.fetchMore(ctx, repo+j.path, f)
			if failed == nil {
				if j.at(f.Name()) {
					if err := errors.Join(f.Chmod(0o644), f.Close()); err != nil {
						return err
					}
					return os.Rename(f.Name(), dst)
				}
				failed = errors.New("校验不符")
				_ = f.Truncate(0)
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
		}
		log.Printf("tvbox: fetching %s for the engine: %v; trying again", path.Base(j.path), failed)
		if fi, err := f.Stat(); err == nil {
			if fi.Size() > have {
				wait = mavenRetry
			}
			have = fi.Size()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

// fetchMore appends to f what it lacks of src, giving up once src has sent
// nothing for mavenStall.
func (c *Client) fetchMore(ctx context.Context, src string, f *os.File) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	silent := time.AfterFunc(mavenStall, func() { cancel(fmt.Errorf("%s 内没有收到数据", mavenStall)) })
	defer silent.Stop()
	have, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", DefaultUserAgent)
	req.Header.Set("Accept-Encoding", "identity")
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	resp, err := (&http.Client{Transport: c.tr}).Do(req)
	if err != nil {
		return errors.Join(err, context.Cause(ctx))
	}
	defer resp.Body.Close()
	resumed := resp.StatusCode == http.StatusPartialContent &&
		strings.HasPrefix(resp.Header.Get("Content-Range"), fmt.Sprintf("bytes %d-", have))
	if !resumed && resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		return newStatusError(resp, req) // what is here stays for the next try
	}
	if !resumed {
		if err := f.Truncate(0); err != nil {
			return err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if resp.StatusCode != http.StatusOK {
			return newStatusError(resp, req)
		}
	}
	buf := make([]byte, 64<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			silent.Reset(mavenStall)
			if _, err := f.Write(buf[:n]); err != nil {
				return err
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errors.Join(err, context.Cause(ctx))
		}
	}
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
	dir := c.CompanionStatus().EngineDir
	jars := engineJarCache(dir)
	log := ""
	if name := shellLogRe.FindString(detail); name != "" {
		log = filepath.Join(jars, name)
	} else if needsDexLoader(rep) {
		// The shell stayed on, so its Init ran on the JVM; the reply says
		// nothing of the unpacking that failed before (#1058).
		log = newestFile(filepath.Join(jars, "hardshell-*-unwrap.log"))
	}
	if needsDexLoader(rep) && c.keepsShell() {
		return detail + "。引擎的 Linux 脱壳组件已经换好，但引擎还留着没脱壳的旧结果：请停止并重新启动安卓源引擎后再试"
	}
	reason := lastShellError(log)
	if reason == "" {
		return detail
	}
	if strings.Contains(reason, "libunicorn_java.so") {
		if hasBrokenUnidbg(dir) {
			detail += "。引擎的 Linux 脱壳组件无法加载，伴侣正在后台联网更换（约 15 MB），不用重启引擎，请过几分钟重试；一直不行请确认伴侣能上网"
		} else {
			detail += "。引擎的 Linux 脱壳组件刚刚换好，请直接重试"
		}
	}
	reason = strings.ReplaceAll(reason, filepath.Dir(filepath.Dir(jars)), "~")
	reason = shellURLRe.ReplaceAllString(reason, "[链接已隐藏]")
	reason = shellSecretRe.ReplaceAllString(reason, "[已隐藏]")
	if r := []rune(reason); len(r) > maxShellReason {
		reason = string(r[:maxShellReason]) + "…"
	}
	return detail + "。引擎日志：" + reason
}

// keepsShell reports an engine that has run since before its unidbg was
// mended. It keeps an aowu spider that would not unpack loaded as it was, and
// only a restart drops it: a reset would do too, but also cuts off what paired
// devices are watching through it, which nothing here can tell.
func (c *Client) keepsShell() bool {
	m := c.companion()
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.proc != nil && m.proc.brokenUnidbg && !hasBrokenUnidbg(m.status.EngineDir)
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
