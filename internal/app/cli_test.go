package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"douyin/internal/bili"
	"douyin/internal/hg"
	"douyin/internal/plugin"
	"douyin/internal/yt"
)

func waitCLI(t *testing.T, a *app, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(giveUp)
	for time.Now().Before(deadline) {
		for {
			select {
			case fn := <-a.posted:
				fn()
			default:
				goto check
			}
		}
	check:
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out waiting for CLI condition")
}

func newCLIHongguoService(series []hg.Series, episodes []hg.Episode) *playerStubHGService {
	svc := &playerStubHGService{
		resolveFn: func(_ context.Context, epID string) (hg.Playback, error) {
			return hg.Playback{
				EpisodeID: epID,
				Duration:  2 * time.Minute,
				Streams:   []hg.Stream{{Definition: "720p", Codec: "h264", URL: "https://cdn.example/" + epID + ".mp4"}},
			}, nil
		},
	}
	svc.searchFn = func(_ context.Context, query, _ string, _ hg.SearchFilter) (hg.Page[hg.Series], error) {
		var matched []hg.Series
		for _, s := range series {
			if strings.Contains(s.Title, query) || query == "" {
				matched = append(matched, s)
			}
		}
		return hg.Page[hg.Series]{Items: matched}, nil
	}
	svc.episodesFn = func(_ context.Context, _ string) ([]hg.Episode, error) {
		return episodes, nil
	}
	return svc
}

func TestParseCLI(t *testing.T) {
	t.Parallel()
	t.Run("system noise and resume flag ignored", func(t *testing.T) {
		cases := [][]string{
			nil,
			{"-psn_0_123456"},
			{"-NSDocumentRevisionsDebugMode", "YES"},
			{"-AppleLanguages", "(zh-Hans)"},
			{"-test.v", "-test.run=TestFoo"},
			{"--resume=hongguo:12345"},
			{"-psn_0_999", "--resume=bili:BV1xx411c7mD"},
		}
		for _, args := range cases {
			cmd, err := ParseCLI(args)
			if err != nil {
				t.Fatalf("ParseCLI(%q) unexpected error: %v", args, err)
			}
			if cmd.Kind != cliKindNone {
				t.Fatalf("ParseCLI(%q) kind = %v, want cliKindNone", args, cmd.Kind)
			}
		}
	})

	t.Run("system noise stripped before real command", func(t *testing.T) {
		cmd, err := ParseCLI([]string{"-psn_0_123", "-NSDocumentRevisionsDebugMode", "YES", "hg", "龙王", "赘婿"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cmd.Kind != cliKindMode || cmd.Mode != modeHongguo || cmd.Query != "龙王 赘婿" || cmd.SearchOnly || cmd.Episode != 0 {
			t.Fatalf("got %+v", cmd)
		}
	})

	t.Run("help and version", func(t *testing.T) {
		for _, arg := range []string{"-h", "--help", "help"} {
			cmd, err := ParseCLI([]string{arg})
			if err != nil || cmd.Kind != cliKindHelp {
				t.Fatalf("ParseCLI(%q) = (%+v, %v), want cliKindHelp", arg, cmd, err)
			}
		}
		cmd, err := ParseCLI([]string{"hg", "--help"})
		if err != nil || cmd.Kind != cliKindHelp {
			t.Fatalf("ParseCLI(hg --help) = (%+v, %v), want cliKindHelp", cmd, err)
		}
		for _, arg := range []string{"-v", "--version", "version"} {
			cmd, err := ParseCLI([]string{arg})
			if err != nil || cmd.Kind != cliKindVersion {
				t.Fatalf("ParseCLI(%q) = (%+v, %v), want cliKindVersion", arg, cmd, err)
			}
		}
	})

	t.Run("hongguo aliases and flags", func(t *testing.T) {
		for _, alias := range []string{"hg", "/hg", "hongguo", "红果", "HG"} {
			cmd, err := ParseCLI([]string{alias, "龙王赘婿"})
			if err != nil || cmd.Mode != modeHongguo || cmd.Query != "龙王赘婿" || cmd.SearchOnly {
				t.Fatalf("alias %q -> (%+v, %v)", alias, cmd, err)
			}
		}
		cmd, err := ParseCLI([]string{"hg", "-s", "龙王赘婿"})
		if err != nil || !cmd.SearchOnly || cmd.Query != "龙王赘婿" {
			t.Fatalf("hg -s -> (%+v, %v)", cmd, err)
		}
		cmd, err = ParseCLI([]string{"hg", "龙王赘婿", "--search"})
		if err != nil || !cmd.SearchOnly || cmd.Query != "龙王赘婿" {
			t.Fatalf("hg --search -> (%+v, %v)", cmd, err)
		}
		for _, args := range [][]string{
			{"hg", "-e", "5", "龙王赘婿"},
			{"hg", "--ep", "5", "龙王赘婿"},
			{"hg", "--ep=5", "龙王赘婿"},
			{"hg", "-e=5", "龙王赘婿"},
			{"hg", "龙王赘婿", "--ep", "5"},
		} {
			cmd, err = ParseCLI(args)
			if err != nil || cmd.Episode != 5 || cmd.Query != "龙王赘婿" {
				t.Fatalf("ParseCLI(%q) = (%+v, %v), want ep=5", args, cmd, err)
			}
		}
	})

	t.Run("all modes hub search and controls", func(t *testing.T) {
		modeCases := []struct {
			arg  string
			want appMode
		}{
			{"dy", modeDouyin},
			{"/douyin", modeDouyin},
			{"tt", modeTikTok},
			{"/tiktok", modeTikTok},
			{"bili", modeBili},
			{"/bilibili", modeBili},
			{"yt", modeYouTube},
			{"youtube", modeYouTube},
			{"rr", modeRenren},
			{"renren", modeRenren},
			{"tv", modeTVBox},
			{"mytv", modeTVBox},
			{"fq", modeFanqie},
			{"fanqie", modeFanqie},
			{"live", modeLive},
			{"/mylive", modeLive},
			{"dp", pluginMode("dongpian")},
			{"dongpian", pluginMode("dongpian")},
		}
		for _, tc := range modeCases {
			cmd, err := ParseCLI([]string{tc.arg, "测试"})
			if err != nil || cmd.Kind != cliKindMode || cmd.Mode != tc.want || cmd.Query != "测试" {
				t.Fatalf("ParseCLI(%q) = (%+v, %v), want mode %v", tc.arg, cmd, err, tc.want)
			}
		}

		cmd, err := ParseCLI([]string{"search", "凡人", "修仙传"})
		if err != nil || cmd.Kind != cliKindHubSearch || cmd.Query != "凡人 修仙传" {
			t.Fatalf("search -> (%+v, %v)", cmd, err)
		}
		cmd, err = ParseCLI([]string{"hub", "三体"})
		if err != nil || cmd.Kind != cliKindHubSearch || cmd.Query != "三体" {
			t.Fatalf("hub -> (%+v, %v)", cmd, err)
		}
		cmd, err = ParseCLI([]string{"yt", "--", "-dQw4w9WgXc"})
		if err != nil || cmd.Mode != modeYouTube || cmd.Query != "-dQw4w9WgXc" {
			t.Fatalf("yt -- -> (%+v, %v)", cmd, err)
		}

		ctrlCases := []struct {
			arg  string
			want cliControl
		}{
			{"toggle", cliControlToggle},
			{"pause", cliControlPause},
			{"next", cliControlNext},
			{"prev", cliControlPrev},
			{"mute", cliControlMute},
		}
		for _, tc := range ctrlCases {
			cmd, err := ParseCLI([]string{tc.arg})
			if err != nil || cmd.Kind != cliKindControl || cmd.Control != tc.want {
				t.Fatalf("control %q -> (%+v, %v)", tc.arg, cmd, err)
			}
		}
	})

	t.Run("secondary window flags", func(t *testing.T) {
		for _, tc := range []struct {
			args     []string
			wantMode appMode
			wantQ    string
		}{
			{[]string{"--new-window"}, modeNone, ""},
			{[]string{"--secondary"}, modeNone, ""},
			{[]string{"--new-window", "live"}, modeLive, ""},
			{[]string{"--secondary", "bili", "BV1xx411c7mD"}, modeBili, "BV1xx411c7mD"},
			{[]string{"--new-window=live"}, modeLive, ""},
			{[]string{"--secondary=hg", "龙王赘婿"}, modeHongguo, "龙王赘婿"},
			{[]string{"--new-window", "--mode", "fq"}, modeFanqie, ""},
			{[]string{"live", "--new-window"}, modeLive, ""},
			{[]string{"bili", "--secondary", "凡人修仙传"}, modeBili, "凡人修仙传"},
		} {
			cmd, err := ParseCLI(tc.args)
			if err != nil || cmd.Kind != cliKindSecondary || cmd.Mode != tc.wantMode || cmd.Query != tc.wantQ {
				t.Fatalf("ParseCLI(%q) = (%+v, %v), want secondary mode=%v q=%q", tc.args, cmd, err, tc.wantMode, tc.wantQ)
			}
		}
		for _, helpArgs := range [][]string{
			{"--new-window", "--help"},
			{"--secondary", "-h"},
		} {
			cmd, err := ParseCLI(helpArgs)
			if err != nil || cmd.Kind != cliKindHelp {
				t.Fatalf("ParseCLI(%q) = (%+v, %v), want cliKindHelp", helpArgs, cmd, err)
			}
		}
	})

	t.Run("invalid commands and flags fail clearly", func(t *testing.T) {
		bad := [][]string{
			{"unknown"},
			{"--bogus"},
			{"--new-window", "bogus-mode"},
			{"--new-window="},
			{"--secondary="},
			{"--new-window", "--unknown"},
			{"hg", "--unknown", "龙王"},
			{"hg", "--ep"},
			{"hg", "--ep", "0", "龙王"},
			{"hg", "--ep", "abc", "龙王"},
			{"hg", "--ep", "3"},
			{"search"},
			{"toggle", "extra"},
		}
		for _, args := range bad {
			if _, err := ParseCLI(args); err == nil {
				t.Fatalf("ParseCLI(%q) succeeded, want error", args)
			}
		}
	})
}

func TestRunCLI(t *testing.T) {
	t.Parallel()
	var out, errBuf bytes.Buffer
	code, handled := RunCLI([]string{"--help"}, &out, &errBuf)
	if !handled || code != 0 {
		t.Fatalf("--help = (%d, %v), want (0, true)", code, handled)
	}
	if !strings.Contains(out.String(), "mydouyin hg") || !strings.Contains(out.String(), "/Applications/MyDouyin.app/Contents/MacOS/MyDouyin") {
		t.Fatalf("--help output missing expected usage: %s", out.String())
	}
	if errBuf.Len() != 0 {
		t.Fatalf("--help wrote stderr: %s", errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	code, handled = RunCLI([]string{"--version"}, &out, &errBuf)
	if !handled || code != 0 || !strings.HasPrefix(out.String(), "MyDouyin ") {
		t.Fatalf("--version = (%d, %v, %q)", code, handled, out.String())
	}

	out.Reset()
	errBuf.Reset()
	code, handled = RunCLI([]string{"bogus-cmd"}, &out, &errBuf)
	if !handled || code == 0 {
		t.Fatalf("invalid cmd = (%d, %v), want (non-zero, true)", code, handled)
	}
	if out.Len() != 0 || !strings.Contains(errBuf.String(), "--help") {
		t.Fatalf("invalid cmd stdout=%q stderr=%q", out.String(), errBuf.String())
	}

	// GUI commands and --resume= pass through to app.Run.
	for _, args := range [][]string{
		nil,
		{"--resume=hongguo:123"},
		{"-psn_0_12345"},
		{"hg", "龙王赘婿"},
		{"--new-window"},
		{"--new-window", "live"},
		{"--secondary", "bili"},
		{"pause"},
	} {
		out.Reset()
		errBuf.Reset()
		code, handled = RunCLI(args, &out, &errBuf)
		if handled || code != 0 {
			t.Fatalf("RunCLI(%q) = (%d, %v), want (0, false)", args, code, handled)
		}
	}
}

func TestCLIHongguoAutoPlayAndBackToSearch(t *testing.T) {
	t.Parallel()
	series := []hg.Series{{ID: "s-dragon", Title: "龙王赘婿", EpisodeCount: 3}}
	episodes := []hg.Episode{
		{ID: "ep-1", Index: 1, Title: "第1集"},
		{ID: "ep-2", Index: 2, Title: "第2集"},
		{ID: "ep-3", Index: 3, Title: "第3集"},
	}
	svc := newCLIHongguoService(series, episodes)
	a, _, opened, mu := newHGPlayerTestEnv(t, svc, 2*time.Minute)

	a.applyLaunchCLI([]string{"hg", "龙王赘婿"})

	waitCLI(t, a, func() bool {
		mu.Lock()
		n := len(*opened)
		mu.Unlock()
		return a.mode == modeHongguo && a.hgPlaying() && n > 0
	})

	if a.hg.player.series.ID != "s-dragon" || a.hg.player.epIdx != 0 {
		t.Fatalf("player = (%s, epIdx=%d), want (s-dragon, 0)", a.hg.player.series.ID, a.hg.player.epIdx)
	}
	if len(a.hg.stack) < 2 || a.hg.stack[len(a.hg.stack)-2].kind != hgPageSearch {
		t.Fatalf("expected hgPageSearch under player so Back returns to search results, stack=%d", len(a.hg.stack))
	}
	// Pressing Back returns to the search page for the same query.
	a.hgPop()
	top := a.hg.top()
	if top == nil || top.kind != hgPageSearch || top.search == nil || top.search.query != "龙王赘婿" {
		t.Fatalf("after hgPop top = %+v, want hgPageSearch(龙王赘婿)", top)
	}
}

func TestCLIHongguoExplicitEpisode(t *testing.T) {
	t.Parallel()
	series := []hg.Series{{ID: "s-dragon", Title: "龙王赘婿", EpisodeCount: 3}}
	episodes := []hg.Episode{
		{ID: "ep-1", Index: 1, Title: "第1集"},
		{ID: "ep-2", Index: 2, Title: "第2集"},
		{ID: "ep-3", Index: 3, Title: "第3集"},
	}
	svc := newCLIHongguoService(series, episodes)
	a, _, opened, mu := newHGPlayerTestEnv(t, svc, 2*time.Minute)

	a.applyLaunchCLI([]string{"hg", "--ep", "3", "龙王赘婿"})

	waitCLI(t, a, func() bool {
		mu.Lock()
		n := len(*opened)
		mu.Unlock()
		return a.hgPlaying() && n > 0
	})

	if a.hg.player.epIdx != 2 {
		t.Fatalf("epIdx = %d, want 2 (episode 3)", a.hg.player.epIdx)
	}
	if svc.resolveCount("ep-3") == 0 {
		t.Fatalf("expected ep-3 to be resolved, calls=%v", svc.resolveCalls)
	}
}

func TestCLIHongguoSearchOnlyAndEmptyResults(t *testing.T) {
	t.Parallel()
	series := []hg.Series{{ID: "s-dragon", Title: "龙王赘婿", EpisodeCount: 2}}
	episodes := []hg.Episode{{ID: "ep-1", Index: 1}}
	svc := newCLIHongguoService(series, episodes)
	a, _, _, _ := newHGPlayerTestEnv(t, svc, 2*time.Minute)

	a.applyLaunchCLI([]string{"hg", "--search", "龙王赘婿"})
	waitCLI(t, a, func() bool {
		top := a.hg.top()
		return top != nil && top.kind == hgPageSearch && top.search != nil && top.search.active().loaded
	})
	if a.hgPlaying() {
		t.Fatal("--search unexpectedly opened player")
	}

	// Empty search results stay on the search page without opening a player.
	a.applyLaunchCLI([]string{"hg", "不存在的剧名"})
	waitCLI(t, a, func() bool {
		top := a.hg.top()
		return top != nil && top.kind == hgPageSearch && top.search != nil &&
			top.search.query == "不存在的剧名" && top.search.active().loaded
	})
	if a.hgPlaying() {
		t.Fatal("empty search results unexpectedly opened player")
	}
}

func TestCLIHongguoReplacesRunningPlayer(t *testing.T) {
	t.Parallel()
	series := []hg.Series{
		{ID: "s-a", Title: "甲剧", EpisodeCount: 1},
		{ID: "s-b", Title: "乙剧", EpisodeCount: 1},
	}
	episodes := []hg.Episode{{ID: "ep-1", Index: 1}}
	svc := newCLIHongguoService(series, episodes)
	a, _, opened, mu := newHGPlayerTestEnv(t, svc, 2*time.Minute)

	a.applyLaunchCLI([]string{"hg", "甲剧"})
	waitCLI(t, a, func() bool {
		mu.Lock()
		n := len(*opened)
		mu.Unlock()
		return a.hgPlaying() && a.hg.player.series.ID == "s-a" && n >= 1
	})

	a.handleSecondInstance([]string{"hg", "乙剧"})
	waitCLI(t, a, func() bool {
		mu.Lock()
		n := len(*opened)
		mu.Unlock()
		return a.hgPlaying() && a.hg.player.series.ID == "s-b" && n >= 2
	})

	mu.Lock()
	firstClosed := (*opened)[0].player.closed
	mu.Unlock()
	if !firstClosed {
		t.Fatal("previous drama stream was not closed when replaced by new CLI command")
	}

	// Stack must not accumulate stale player pages underneath.
	playersOnStack := 0
	for _, p := range a.hg.stack {
		if p.kind == hgPagePlayer {
			playersOnStack++
		}
	}
	if playersOnStack != 1 {
		t.Fatalf("players on stack = %d, want 1", playersOnStack)
	}
}

func TestCLIInboxAndControlCommandsNoFocusSteal(t *testing.T) {
	t.Parallel()
	series := []hg.Series{{ID: "s-dragon", Title: "龙王赘婿", EpisodeCount: 3}}
	episodes := []hg.Episode{
		{ID: "ep-1", Index: 1},
		{ID: "ep-2", Index: 2},
		{ID: "ep-3", Index: 3},
	}
	svc := newCLIHongguoService(series, episodes)
	a, _, opened, mu := newHGPlayerTestEnv(t, svc, 2*time.Minute)

	focusCalls := 0
	a.cli.bringToFront = func() { focusCalls++ }

	// Second-instance command arriving before attach is queued and executed upon attach.
	var inbox cliInbox
	inbox.push([]string{"hg", "龙王赘婿"})
	if focusCalls != 0 {
		t.Fatalf("queued push before attach focused early: %d", focusCalls)
	}
	inbox.attach(a)
	if focusCalls != 1 {
		t.Fatalf("attach focusCalls = %d, want 1", focusCalls)
	}

	waitCLI(t, a, func() bool {
		mu.Lock()
		n := len(*opened)
		mu.Unlock()
		return a.hgPlaying() && n > 0
	})
	if a.hg.player.paused {
		t.Fatal("expected player to start playing")
	}

	// Control commands run via inbox without stealing window focus.
	inbox.push([]string{"pause"})
	waitCLI(t, a, func() bool { return a.hg.player.paused })
	if focusCalls != 1 {
		t.Fatalf("pause stole focus: focusCalls=%d", focusCalls)
	}

	inbox.push([]string{"toggle"})
	waitCLI(t, a, func() bool { return !a.hg.player.paused })
	if focusCalls != 1 {
		t.Fatalf("toggle stole focus: focusCalls=%d", focusCalls)
	}

	inbox.push([]string{"next"})
	waitCLI(t, a, func() bool { return a.hg.player.epIdx == 1 })
	if focusCalls != 1 {
		t.Fatalf("next stole focus: focusCalls=%d", focusCalls)
	}

	inbox.push([]string{"prev"})
	waitCLI(t, a, func() bool { return a.hg.player.epIdx == 0 })
	if focusCalls != 1 {
		t.Fatalf("prev stole focus: focusCalls=%d", focusCalls)
	}

	inbox.push([]string{"mute"})
	waitCLI(t, a, func() bool { return a.muted })
	if focusCalls != 1 {
		t.Fatalf("mute stole focus: focusCalls=%d", focusCalls)
	}

	// Plain second-instance launch with no args focuses the window.
	inbox.push(nil)
	waitCLI(t, a, func() bool { return focusCalls == 2 })
}

func TestCLIOtherModesAndHubSearch(t *testing.T) {
	t.Parallel()
	a := withRoots(&app{
		pages:  []*page{stub("推荐", 1)},
		posted: make(chan func(), 64),
		volume: 0.8,
		newBiliService: func(bili.Config) bili.Service {
			return &stubBiliService{}
		},
		newYTService: func(yt.Config) yt.Service {
			return &stubYTService{}
		},
	})

	a.applyLaunchCLI([]string{"bili", "BV1xx411c7mD"})
	if a.mode != modeBili || a.bili == nil || a.bili.top() == nil || a.bili.top().kind != biliPagePlayer {
		t.Fatalf("bili BV launch did not open player: mode=%v top=%v", a.mode, a.bili)
	}

	a.applyLaunchCLI([]string{"yt", "https://www.youtube.com/watch?v=dQw4w9WgXcQ"})
	if a.mode != modeYouTube || a.yt == nil || a.yt.top() == nil || a.yt.top().kind != ytPagePlayer {
		t.Fatalf("yt URL launch did not open player: mode=%v top=%v", a.mode, a.yt)
	}

	a.applyLaunchCLI([]string{"search", "凡人修仙传"})
	if !a.hubUI.open || a.hubUI.mode != hubPanelSearch || a.hubUI.query != "凡人修仙传" {
		t.Fatalf("hub search state = (open=%v mode=%v query=%q)", a.hubUI.open, a.hubUI.mode, a.hubUI.query)
	}
}

func TestCLIPluginModeFlagListAndVerify(t *testing.T) {
	t.Parallel()
	a := withRoots(&app{
		pages:  []*page{stub("推荐", 1)},
		posted: make(chan func(), 64),
	})
	registerFakeDPPlugin(a)
	registerFakeNovaPlugin(a)
	reg := a.ensurePluginRegistry()

	// --mode dongpian and --mode novavod parse and dispatch cleanly.
	for _, tc := range []struct {
		args     []string
		wantMode appMode
		wantQ    string
	}{
		{[]string{"--mode", "dongpian", "凡人"}, pluginMode("dongpian"), "凡人"},
		{[]string{"--mode=novavod", "沙丘"}, pluginMode("novavod"), "沙丘"},
		{[]string{"-m", "nova"}, pluginMode("novavod"), ""},
		{[]string{"novavod", "沙丘2"}, pluginMode("novavod"), "沙丘2"},
	} {
		cmd, err := ParseCLIWithRegistry(tc.args, reg)
		if err != nil || cmd.Kind != cliKindMode || cmd.Mode != tc.wantMode || cmd.Query != tc.wantQ {
			t.Fatalf("ParseCLIWithRegistry(%q) = (%+v, %v), want mode=%v q=%q", tc.args, cmd, err, tc.wantMode, tc.wantQ)
		}
	}

	a.applyLaunchCLI([]string{"--mode", "novavod", "沙丘"})
	waitCLI(t, a, func() bool {
		p := a.activePlugin()
		return a.mode == pluginMode("novavod") && a.activePluginID == "novavod" && p != nil && p.top() != nil && p.top().search.loaded
	})

	// mydouyin plugin list lists both dongpian and novavod.
	var stdout, stderr bytes.Buffer
	code, handled := RunCLIWithRegistry([]string{"plugin", "list"}, reg, &stdout, &stderr)
	if !handled || code != 0 {
		t.Fatalf("plugin list: code=%d handled=%v stderr=%q", code, handled, stderr.String())
	}
	if !strings.Contains(stdout.String(), "dongpian") || !strings.Contains(stdout.String(), "novavod") {
		t.Fatalf("plugin list output missing plugins:\n%s", stdout.String())
	}

	// mydouyin plugin verify novavod passes against registered plugin.
	stdout.Reset()
	stderr.Reset()
	code, handled = RunCLIWithRegistry([]string{"plugin", "verify", "novavod"}, reg, &stdout, &stderr)
	if !handled || code != 0 || !strings.Contains(stdout.String(), "PASS novavod") {
		t.Fatalf("plugin verify novavod: code=%d handled=%v out=%q err=%q", code, handled, stdout.String(), stderr.String())
	}

	// mydouyin plugin verify <dir> loads and verifies an external plugin directory on disk.
	extDir := filepath.Join(t.TempDir(), "novavod")
	if err := os.MkdirAll(extDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifestRaw := `{"id":"novavod","name":"MyNova","label":"新影视","group":"vod_drama","accentColor":"#14B8A6","entry":"plugin.ts","capabilities":["home","catalog","detail","search"],"channels":[{"id":"home","title":"推荐","kind":"shelves"}]}`
	if err := os.WriteFile(filepath.Join(extDir, "manifest.json"), []byte(manifestRaw), 0o644); err != nil {
		t.Fatal(err)
	}
	pluginTS := `export async function homeFeed(_cursor: string) { return { sections: [] }; }
export async function browseCatalog(_q: { query?: string }) { return { cards: [], page: 1, has_more: false }; }`
	if err := os.WriteFile(filepath.Join(extDir, "plugin.ts"), []byte(pluginTS), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	code, handled = RunCLIWithRegistry([]string{"plugin", "verify", extDir}, reg, &stdout, &stderr)
	if !handled || code != 0 || !strings.Contains(stdout.String(), "PASS novavod") {
		t.Fatalf("plugin verify dir: code=%d handled=%v out=%q err=%q", code, handled, stdout.String(), stderr.String())
	}

	// mydouyin plugin install <dir> and remove <id> work against a persistent registry.
	installRoot := t.TempDir()
	persistedReg, err := plugin.NewRegistry(plugin.RegistryOptions{
		PluginsDir: filepath.Join(installRoot, "plugins"),
		ProfileDir: installRoot,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = persistedReg.Close() })

	ext2Dir := filepath.Join(t.TempDir(), "cinehub")
	if err := os.MkdirAll(ext2Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ext2Dir, "manifest.json"), []byte(`{"id":"cinehub","name":"MyCine","label":"星幕影院","group":"vod_drama","accentColor":"#10B981","entry":"plugin.ts","capabilities":["home","catalog","detail","search"],"channels":[{"id":"home","title":"推荐","kind":"shelves"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ext2Dir, "plugin.ts"), []byte(pluginTS), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	code, handled = RunCLIWithRegistry([]string{"plugin", "install", ext2Dir}, persistedReg, &stdout, &stderr)
	if !handled || code != 0 || !strings.Contains(stdout.String(), "INSTALLED cinehub") {
		t.Fatalf("plugin install: code=%d handled=%v out=%q err=%q", code, handled, stdout.String(), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	code, handled = RunCLIWithRegistry([]string{"plugin", "remove", "cinehub"}, persistedReg, &stdout, &stderr)
	if !handled || code != 0 || !strings.Contains(stdout.String(), "REMOVED cinehub") {
		t.Fatalf("plugin remove: code=%d handled=%v out=%q err=%q", code, handled, stdout.String(), stderr.String())
	}
}

func TestCLISecondInstanceNewWindowForwardsToDetachedSplitWindow(t *testing.T) {
	t.Parallel()
	a := withRoots(&app{
		pages:  []*page{stub("推荐", 1)},
		posted: make(chan func(), 64),
		volume: 0.8,
		newBiliService: func(bili.Config) bili.Service {
			return &stubBiliService{}
		},
	})

	var inbox cliInbox
	inbox.attach(a)

	// Simulate launching MyDouyin.exe a second time with --new-window live (including Windows argv[0]).
	inbox.push([]string{`C:\Program Files\MyDouyin\MyDouyin.exe`, "--new-window", "live"})
	waitCLI(t, a, func() bool {
		return a.split.on && a.split.detached && a.split.side == modeLive
	})
	if a.mode != modeDouyin {
		t.Fatalf("main window mode = %v, want modeDouyin untouched on Monitor 1", a.mode)
	}

	// Forwarding --secondary bili switches the detached secondary window to MyBili while Monitor 1 stays on MyDouyin.
	inbox.push([]string{"--secondary", "bili"})
	waitCLI(t, a, func() bool {
		return a.split.on && a.split.detached && a.split.side == modeBili
	})
	if a.mode != modeDouyin {
		t.Fatalf("main window mode after --secondary bili = %v, want modeDouyin", a.mode)
	}
}
