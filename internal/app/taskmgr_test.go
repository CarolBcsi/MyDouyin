package app

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/egoist/mygo"
)

func decodeVerStringValue(t *testing.T, n peVerNode) string {
	t.Helper()
	if !n.text {
		t.Fatalf("node %q is not text", n.key)
	}
	if len(n.value)%2 != 0 {
		t.Fatalf("node %q odd utf-16 byte length %d", n.key, len(n.value))
	}
	u := make([]uint16, len(n.value)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(n.value[2*i:])
	}
	for len(u) > 0 && u[len(u)-1] == 0 {
		u = u[:len(u)-1]
	}
	return string(utf16.Decode(u))
}

func buildTestMygoVersionInfo(t *testing.T, tables map[string][][2]string) []byte {
	t.Helper()
	fixed := make([]byte, 52)
	le := binary.LittleEndian
	le.PutUint32(fixed[0:], 0xFEEF04BD)
	le.PutUint32(fixed[4:], 0x00010000)
	le.PutUint32(fixed[8:], 0x00010002)
	le.PutUint32(fixed[12:], 0x00030000)
	copy(fixed[16:24], fixed[8:16])
	le.PutUint32(fixed[24:], 0x3F)
	le.PutUint32(fixed[32:], 0x00040004)
	le.PutUint32(fixed[36:], 1)

	var tableNodes []peVerNode
	for _, lang := range []string{"040904b0", "080404b0"} {
		kvs, ok := tables[lang]
		if !ok {
			continue
		}
		var children []peVerNode
		for _, kv := range kvs {
			children = append(children, makeVerStringNode(kv[0], kv[1]))
		}
		tableNodes = append(tableNodes, peVerNode{key: lang, text: true, children: children})
	}
	translation := []byte{0x09, 0x04, 0xB0, 0x04, 0x04, 0x08, 0xB0, 0x04}
	root := peVerNode{
		key:      "VS_VERSION_INFO",
		value:    fixed,
		valueLen: len(fixed),
		children: []peVerNode{
			{key: "StringFileInfo", text: true, children: tableNodes},
			{key: "VarFileInfo", text: true, children: []peVerNode{{key: "Translation", value: translation, valueLen: len(translation)}}},
		},
	}
	out, err := root.encode()
	if err != nil {
		t.Fatalf("encode test version info: %v", err)
	}
	return out
}

func TestTaskMgrDisguiseNormalizationAndNaming(t *testing.T) {
	if got := normalizeTaskMgrName("  \x00Windows\t服务\n宿主\x7f  "); got != "Windows服务宿主" {
		t.Fatalf("normalizeTaskMgrName = %q, want %q", got, "Windows服务宿主")
	}
	long := strings.Repeat("汉", 80)
	if got := normalizeTaskMgrName(long); len([]rune(got)) != taskMgrNameMaxRunes {
		t.Fatalf("rune length = %d, want %d", len([]rune(got)), taskMgrNameMaxRunes)
	}

	if d := normalizeTaskMgrDisguise("", ""); d.active() {
		t.Fatal("empty disguise should not be active")
	}
	if d := normalizeTaskMgrDisguise("Windows 服务宿主", ""); d.windowTitle("MyDouyin") != "Windows 服务宿主" {
		t.Fatalf("proc-only windowTitle = %q, want proc name", d.windowTitle("MyDouyin"))
	}
	if d := normalizeTaskMgrDisguise("Windows 服务宿主", "系统设置"); d.windowTitle("MyDouyin") != "系统设置" {
		t.Fatalf("branch windowTitle = %q, want branch name", d.windowTitle("MyDouyin"))
	}
	if d := normalizeTaskMgrDisguise("", ""); d.windowTitle("MyDouyin") != "MyDouyin" {
		t.Fatalf("empty windowTitle = %q, want fallback", d.windowTitle("MyDouyin"))
	}
	if d := normalizeTaskMgrDisguise("", ""); d.trayName() != "MyDouyin" {
		t.Fatalf("empty trayName = %q, want MyDouyin", d.trayName())
	}
	if d := normalizeTaskMgrDisguise("", "文档中心"); d.trayName() != "文档中心" {
		t.Fatalf("branch-only trayName = %q, want 文档中心", d.trayName())
	}
	if d := normalizeTaskMgrDisguise("系统宿主", "文档中心"); d.trayName() != "系统宿主" {
		t.Fatalf("proc trayName = %q, want 系统宿主", d.trayName())
	}

	cases := []struct {
		proc       string
		sourceBase string
		want       string
	}{
		{"Windows 服务宿主", "MyDouyin.exe", "Windows 服务宿主.exe"},
		{"RuntimeBroker.EXE", "MyDouyin.exe", "RuntimeBroker.exe"},
		{"a<b>c:d\"e/f\\g|h?i*j...", "MyDouyin.exe", "a_b_c_d_e_f_g_h_i_j.exe"},
		{"   ...   ", "MyDouyin.exe", "AppHost.exe"},
		{"CON", "MyDouyin.exe", "CON_app.exe"},
		{"nul", "MyDouyin.exe", "nul_app.exe"},
		{"COM1", "MyDouyin.exe", "COM1_app.exe"},
		{"lpt9.helper", "MyDouyin.exe", "lpt9.helper_app.exe"},
		{"mydouyin", "MyDouyin.exe", "mydouyin_host.exe"},
		{"MyDouyin.exe", "MyDouyin.exe", "MyDouyin_host.exe"},
		{strings.Repeat("名", 60), "MyDouyin.exe", strings.Repeat("名", taskMgrExeStemMaxRunes) + ".exe"},
	}
	for _, tc := range cases {
		got := taskMgrDisguise{ProcessName: tc.proc}.exeFilename(tc.sourceBase)
		if got != tc.want {
			t.Errorf("exeFilename(%q, %q) = %q, want %q", tc.proc, tc.sourceBase, got, tc.want)
		}
	}
}

func TestTaskMgrPatchVersionInfo(t *testing.T) {
	orig := buildTestMygoVersionInfo(t, map[string][][2]string{
		"040904b0": {
			{"CompanyName", "MyDouyin"},
			{"FileDescription", "MyDouyin"},
			{"FileVersion", "1.2.3"},
			{"InternalName", "MyDouyin.exe"},
			{"LegalCopyright", "Copyright"},
			{"OriginalFilename", "MyDouyin.exe"},
			{"ProductName", "MyDouyin"},
			{"ProductVersion", "1.2.3"},
			{"MyGoIdentifier", "com.mydouyin.desktop"},
		},
		"080404b0": {
			{"ProductName", "MyDouyin"},
			{"ProductVersion", "1.2.3"},
			{"MyGoIdentifier", "com.mydouyin.desktop"},
		},
	})
	origRoot, _, err := parseVerNode(orig)
	if err != nil {
		t.Fatalf("parse orig: %v", err)
	}

	patched, err := patchVersionInfo(orig, "Windows 服务宿主", "Windows 服务宿主.exe")
	if err != nil {
		t.Fatalf("patchVersionInfo: %v", err)
	}
	root, consumed, err := parseVerNode(patched)
	if err != nil {
		t.Fatalf("parse patched: %v", err)
	}
	if consumed != len(patched) {
		t.Fatalf("consumed = %d, len = %d", consumed, len(patched))
	}
	if !bytes.Equal(root.value, origRoot.value) {
		t.Fatal("VS_FIXEDFILEINFO was modified")
	}

	var sfi, vfi *peVerNode
	for i := range root.children {
		switch root.children[i].key {
		case "StringFileInfo":
			sfi = &root.children[i]
		case "VarFileInfo":
			vfi = &root.children[i]
		}
	}
	if sfi == nil || len(sfi.children) != 2 {
		t.Fatalf("StringFileInfo tables = %v, want 2", sfi)
	}
	for _, tbl := range sfi.children {
		got := map[string]string{}
		for _, kv := range tbl.children {
			got[kv.key] = decodeVerStringValue(t, kv)
		}
		if got["FileDescription"] != "Windows 服务宿主" {
			t.Errorf("%s FileDescription = %q", tbl.key, got["FileDescription"])
		}
		if got["InternalName"] != "Windows 服务宿主.exe" {
			t.Errorf("%s InternalName = %q", tbl.key, got["InternalName"])
		}
		if got["OriginalFilename"] != "Windows 服务宿主.exe" {
			t.Errorf("%s OriginalFilename = %q", tbl.key, got["OriginalFilename"])
		}
		if got["ProductName"] != "MyDouyin" || got["ProductVersion"] != "1.2.3" || got["MyGoIdentifier"] != "com.mydouyin.desktop" {
			t.Errorf("%s preserved identity fields damaged: %+v", tbl.key, got)
		}
	}
	if vfi == nil || len(vfi.children) != 1 || vfi.children[0].key != "Translation" || len(vfi.children[0].value) != 8 {
		t.Fatalf("VarFileInfo damaged: %+v", vfi)
	}

	// Empty input constructs a valid minimal resource with en-US and zh-CN tables.
	minimal, err := patchVersionInfo(nil, "SvcHost", "SvcHost.exe")
	if err != nil {
		t.Fatalf("patchVersionInfo(nil): %v", err)
	}
	minRoot, _, err := parseVerNode(minimal)
	if err != nil {
		t.Fatalf("parse minimal: %v", err)
	}
	if minRoot.key != "VS_VERSION_INFO" || len(minRoot.value) != 52 || len(minRoot.children) != 2 {
		t.Fatalf("unexpected minimal root: key=%q fixed=%d children=%d", minRoot.key, len(minRoot.value), len(minRoot.children))
	}
	if len(minRoot.children[0].children) != 2 {
		t.Fatalf("minimal StringTable count = %d, want 2", len(minRoot.children[0].children))
	}

	// Truncated data returns error cleanly.
	if _, err := patchVersionInfo([]byte{1, 2, 3}, "X", "X.exe"); err == nil {
		t.Fatal("expected error for truncated version info")
	}
}

func TestTaskMgrAliasPlanner(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "install")
	srcExe := filepath.Join(dir, "MyDouyin.exe")
	aliasA := filepath.Join(dir, "ServiceHost.exe")
	aliasB := filepath.Join(dir, "DocViewer.exe")
	metaA := &taskMgrAliasMeta{
		SourceExe:   srcExe,
		SourceSize:  1024,
		SourceMtime: 1000,
		ProcessName: "ServiceHost",
		ExeName:     "ServiceHost.exe",
	}

	// 1. Off: running original with empty config cleans up stale alias.
	p := planTaskMgrAlias(taskMgrAliasPlanInput{
		curExe:       srcExe,
		sourceExe:    srcExe,
		sourceExists: true,
		sourceSize:   1024,
		sourceMtime:  1000,
		aliasDir:     dir,
		meta:         metaA,
	})
	if p.action != aliasActionRun || !sameAliasPath(p.staleExe, aliasA) || p.runningName != "" {
		t.Fatalf("off plan = %+v", p)
	}

	// 2. Enable from original -> materialize and launch.
	p = planTaskMgrAlias(taskMgrAliasPlanInput{
		configuredName: "ServiceHost",
		curExe:         srcExe,
		sourceExe:      srcExe,
		sourceExists:   true,
		sourceSize:     1024,
		sourceMtime:    1000,
		aliasDir:       dir,
	})
	if p.action != aliasActionMaterializeAndLaunch || !sameAliasPath(p.targetExe, aliasA) || p.exeName != "ServiceHost.exe" {
		t.Fatalf("enable plan = %+v", p)
	}

	// 3. Already running matching alias -> run and record runningName.
	p = planTaskMgrAlias(taskMgrAliasPlanInput{
		configuredName: "ServiceHost",
		curExe:         aliasA,
		sourceExe:      srcExe,
		sourceExists:   true,
		sourceSize:     1024,
		sourceMtime:    1000,
		aliasDir:       dir,
		meta:           metaA,
	})
	if p.action != aliasActionRun || p.runningName != "ServiceHost" {
		t.Fatalf("matching alias plan = %+v", p)
	}

	// 4. Source updated after auto-update -> rematerialize same path.
	p = planTaskMgrAlias(taskMgrAliasPlanInput{
		configuredName: "ServiceHost",
		curExe:         aliasA,
		sourceExe:      srcExe,
		sourceExists:   true,
		sourceSize:     2048,
		sourceMtime:    2000,
		aliasDir:       dir,
		meta:           metaA,
	})
	if p.action != aliasActionMaterializeAndLaunch || !sameAliasPath(p.targetExe, aliasA) {
		t.Fatalf("auto-update rematerialize plan = %+v", p)
	}

	// 5. Name changed -> materialize new exe.
	p = planTaskMgrAlias(taskMgrAliasPlanInput{
		configuredName: "DocViewer",
		curExe:         aliasA,
		sourceExe:      srcExe,
		sourceExists:   true,
		sourceSize:     1024,
		sourceMtime:    1000,
		aliasDir:       dir,
		meta:           metaA,
	})
	if p.action != aliasActionMaterializeAndLaunch || !sameAliasPath(p.targetExe, aliasB) || p.exeName != "DocViewer.exe" {
		t.Fatalf("rename plan = %+v", p)
	}

	// 6. Reset while running as alias -> relaunch original.
	p = planTaskMgrAlias(taskMgrAliasPlanInput{
		configuredName: "",
		curExe:         aliasA,
		sourceExe:      srcExe,
		sourceExists:   true,
		sourceSize:     1024,
		sourceMtime:    1000,
		aliasDir:       dir,
		meta:           metaA,
	})
	if p.action != aliasActionRelaunchOriginal || !sameAliasPath(p.relaunchExe, srcExe) {
		t.Fatalf("reset plan = %+v", p)
	}

	// 7. Hop limit guard prevents relaunch loops.
	p = planTaskMgrAlias(taskMgrAliasPlanInput{
		hop:            taskMgrAliasMaxHops,
		configuredName: "DocViewer",
		curExe:         aliasA,
		sourceExe:      srcExe,
		sourceExists:   true,
		sourceSize:     1024,
		sourceMtime:    1000,
		aliasDir:       dir,
		meta:           metaA,
	})
	if p.action != aliasActionRun || p.runningName != "ServiceHost" {
		t.Fatalf("hop-limit plan = %+v", p)
	}

	// 8. Dev build and temp dir skip alias launching.
	p = planTaskMgrAlias(taskMgrAliasPlanInput{
		isDev:          true,
		configuredName: "ServiceHost",
		curExe:         srcExe,
		sourceExe:      srcExe,
		sourceExists:   true,
		aliasDir:       dir,
	})
	if p.action != aliasActionRun {
		t.Fatalf("dev build plan = %+v", p)
	}
	p = planTaskMgrAlias(taskMgrAliasPlanInput{
		inTempDir:      true,
		configuredName: "ServiceHost",
		curExe:         srcExe,
		sourceExe:      srcExe,
		sourceExists:   true,
		aliasDir:       dir,
	})
	if p.action != aliasActionRun {
		t.Fatalf("temp dir plan = %+v", p)
	}

	// 9. Previous alias exe history is carried forward without duplicates or current target.
	merged := mergePrevAliasExes(&taskMgrAliasMeta{
		ExeName:  "OldOne.exe",
		PrevExes: []string{"Older.exe", "oldone.exe", "NewOne.exe"},
	}, "NewOne.exe")
	if len(merged) != 2 || merged[0] != "Older.exe" || !strings.EqualFold(merged[1], "OldOne.exe") {
		t.Fatalf("mergePrevAliasExes = %q, want [Older.exe OldOne.exe]", merged)
	}
}

func TestTaskMgrSettingsPersistenceAndBackup(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.json")
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	a.loadSettings(file)
	a.taskMgrName = "Windows 服务宿主"
	a.taskMgrBranchName = "系统诊断"
	flushTestSettings(t, a)

	reloaded := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	reloaded.loadSettings(file)
	if reloaded.taskMgrName != "Windows 服务宿主" || reloaded.taskMgrBranchName != "系统诊断" {
		t.Fatalf("reloaded = (%q, %q)", reloaded.taskMgrName, reloaded.taskMgrBranchName)
	}
	if reloaded.taskMgrNameDraft != "Windows 服务宿主" || reloaded.taskMgrBranchDraft != "系统诊断" {
		t.Fatalf("drafts not synced on load: (%q, %q)", reloaded.taskMgrNameDraft, reloaded.taskMgrBranchDraft)
	}

	// Backup strips local-only TaskMgr fields.
	rawBackup, err := reloaded.settingsBackupJSON(time.Unix(1700000000, 0))
	if err != nil {
		t.Fatalf("settingsBackupJSON: %v", err)
	}
	if strings.Contains(string(rawBackup), "taskMgrName") || strings.Contains(string(rawBackup), "taskMgrBranchName") {
		t.Fatalf("backup leaked local taskMgr fields: %s", rawBackup)
	}

	// Restore preserves the local machine's TaskMgr fields.
	other := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	otherFile := filepath.Join(t.TempDir(), "other-settings.json")
	other.loadSettings(otherFile)
	other.taskMgrName = "本地进程名"
	other.taskMgrBranchName = "本地分支名"
	flushTestSettings(t, other)

	if _, err := other.restoreSettings(rawBackup); err != nil {
		t.Fatalf("restoreSettings: %v", err)
	}
	if other.taskMgrName != "本地进程名" || other.taskMgrBranchName != "本地分支名" {
		t.Fatalf("restore overwrote local taskMgr settings: (%q, %q)", other.taskMgrName, other.taskMgrBranchName)
	}
}

type fakeTitledPip struct {
	title string
}

func (f *fakeTitledPip) Close()                 {}
func (f *fakeTitledPip) OnClosed(func()) func() { return func() {} }
func (f *fakeTitledPip) SetTitle(s string)      { f.title = s }

func TestTaskMgrWindowTitlesAndTray(t *testing.T) {
	factory, created := fakeTrayFactory()
	p := stub("推荐", 1)
	host := withRoots(&app{pages: []*page{p}, newTray: factory})
	child := &app{host: host, mode: modeBili}
	host.windows = []*app{child}
	pip := &fakeTitledPip{}
	host.pipWins = []pipWindow{pip}

	host.setAlwaysShowTray(true)
	tr := (*created)[0]
	if tr.tip != "MyDouyin" {
		t.Fatalf("initial tray tip = %q, want MyDouyin", tr.tip)
	}
	if host.windowTitle() != "MyDouyin" || host.splitWindowTitle() != "MyDouyin 副屏窗口" {
		t.Fatalf("brand titles changed unexpectedly: (%q, %q)", host.windowTitle(), host.splitWindowTitle())
	}

	host.taskMgrName = "Windows 服务宿主"
	host.taskMgrBranchName = "工作台"
	host.syncAllWindowTitles()

	// Brand titles stay intact while OS titles follow disguise.
	if host.windowTitle() != "MyDouyin" || host.splitWindowTitle() != "MyDouyin 副屏窗口" {
		t.Fatalf("in-app brand titles should stay unchanged: (%q, %q)", host.windowTitle(), host.splitWindowTitle())
	}
	if got := host.osWindowTitle(tl(host.windowTitle())); got != "工作台" {
		t.Fatalf("host osWindowTitle = %q, want 工作台", got)
	}
	if got := child.osWindowTitle(tl(child.windowTitle())); got != "工作台" {
		t.Fatalf("child osWindowTitle = %q, want 工作台", got)
	}
	if pip.title != "工作台" {
		t.Fatalf("pip title = %q, want 工作台", pip.title)
	}
	if tr.tip != "Windows 服务宿主" {
		t.Fatalf("tray tip = %q, want Windows 服务宿主", tr.tip)
	}

	hasMenuLabel := func(items []*mygo.MenuItem, want string) bool {
		for _, it := range items {
			if it.Label == want {
				return true
			}
		}
		return false
	}
	if !hasMenuLabel(host.trayMenuItems(), "打开 Windows 服务宿主") {
		t.Fatalf("tray menu missing disguised open item")
	}

	// Clearing branch falls back to process name for window titles.
	host.taskMgrBranchName = ""
	host.syncAllWindowTitles()
	if pip.title != "Windows 服务宿主" {
		t.Fatalf("pip title with proc-only = %q, want Windows 服务宿主", pip.title)
	}

	// Clearing both restores default tray tooltip and open menu label.
	host.taskMgrName = ""
	host.syncAllWindowTitles()
	if tr.tip != "MyDouyin" || !hasMenuLabel(host.trayMenuItems(), "打开 MyDouyin") || pip.title != "MyDouyin 小窗" {
		t.Fatalf("restored state mismatch: tip=%q pip=%q", tr.tip, pip.title)
	}
}

func TestTaskMgrSettingsUIInteractions(t *testing.T) {
	origPrepare := prepareTaskMgrAliasFn
	origRelaunch := relaunchApp
	t.Cleanup(func() {
		prepareTaskMgrAliasFn = origPrepare
		relaunchApp = origRelaunch
	})

	var prepared []string
	var prepareErr error
	var relaunched int
	prepareTaskMgrAliasFn = func(name string) error {
		prepared = append(prepared, name)
		return prepareErr
	}
	relaunchApp = func(...string) { relaunched++ }

	file := filepath.Join(t.TempDir(), "settings.json")
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, taskMgrSettingsForce: true})
	a.loadSettings(file)

	tt := newTester(a)
	tt.Frame()
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("click 设置: %v", err)
	}
	tt.Frame()
	if err := tt.Click("外观与窗口"); err != nil {
		t.Fatalf("click 外观与窗口: %v", err)
	}
	tt.Frame()
	clickScrolled := func(label string) {
		t.Helper()
		if err := tt.Click(label); err == nil {
			return
		}
		for range 25 {
			dy := float32(180)
			if r, ok := tt.Find(label); ok && r.Y < 120 {
				dy = -180
			}
			tt.Scroll(650, 360, 0, dy)
			tt.Frame()
			if err := tt.Click(label); err == nil {
				return
			}
		}
		t.Fatalf("could not click %q after scrolling", label)
	}
	clickScrolled("任务管理器显示名称")
	tt.Frame()
	if !tt.HasText("任务管理器显示名称") || !tt.HasText("任务管理器名称") || !tt.HasText("分支名称（窗口标题）") {
		t.Fatalf("taskmgr settings UI not rendered: %q", tt.Texts())
	}

	// 1. Branch-only edit applies live without preparing alias or relaunching.
	a.taskMgrBranchDraft = "文档阅读器"
	tt.Frame()
	if !tt.HasText("应用") || tt.HasText("应用并重启") {
		t.Fatalf("expected '应用' button for branch-only change: %q", tt.Texts())
	}
	clickScrolled("应用")
	if len(prepared) != 0 || relaunched != 0 {
		t.Fatalf("branch-only edit should not prepare or relaunch: prepared=%v relaunched=%d", prepared, relaunched)
	}
	if a.taskMgrBranchName != "文档阅读器" || !tt.HasText("已更新任务管理器分支名称") {
		t.Fatalf("branch apply state: branch=%q texts=%q", a.taskMgrBranchName, tt.Texts())
	}
	if b, err := os.ReadFile(file); err != nil || !strings.Contains(string(b), `"taskMgrBranchName": "文档阅读器"`) {
		t.Fatalf("branch setting not flushed: %s %v", b, err)
	}

	// 2. Process-name edit with prepare error shows toast and does not relaunch or overwrite saved name.
	prepareErr = errors.New("access denied")
	a.taskMgrNameDraft = "Windows 服务宿主"
	tt.Frame()
	if !tt.HasText("应用并重启") {
		t.Fatalf("expected '应用并重启' button when process name differs: %q", tt.Texts())
	}
	if !tt.HasText("应用后将自动重启；进程文件名将显示为 Windows 服务宿主.exe") {
		t.Fatalf("missing live exe hint in UI: %q", tt.Texts())
	}
	clickScrolled("应用并重启")
	if relaunched != 0 || a.taskMgrName != "" || !tt.HasText("应用任务管理器名称失败：access denied") {
		t.Fatalf("prepare error path mismatch: relaunched=%d name=%q texts=%q", relaunched, a.taskMgrName, tt.Texts())
	}

	// 3. Process-name edit succeeds -> calls prepare and relaunch, flushes settings.
	prepareErr = nil
	clickScrolled("应用并重启")
	if relaunched != 1 || a.taskMgrName != "Windows 服务宿主" {
		t.Fatalf("process apply mismatch: relaunched=%d name=%q prepared=%v", relaunched, a.taskMgrName, prepared)
	}
	if b, err := os.ReadFile(file); err != nil || !strings.Contains(string(b), `"taskMgrName": "Windows 服务宿主"`) {
		t.Fatalf("process setting not flushed before relaunch: %s %v", b, err)
	}

	// 4. Reset when NOT running as alias clears settings without relaunching.
	a.taskMgrRunningName = ""
	a.taskMgrName = ""
	a.taskMgrNameDraft = ""
	a.taskMgrBranchName = "文档阅读器"
	a.taskMgrBranchDraft = "文档阅读器"
	tt.Frame()
	clickScrolled("恢复默认")
	if relaunched != 1 || a.taskMgrBranchName != "" || !tt.HasText("已恢复默认显示名称") {
		t.Fatalf("reset without alias mismatch: relaunched=%d branch=%q texts=%q", relaunched, a.taskMgrBranchName, tt.Texts())
	}

	// 5. Reset when running as alias clears settings AND relaunches.
	a.taskMgrRunningName = "Windows 服务宿主"
	a.taskMgrName = "Windows 服务宿主"
	a.taskMgrNameDraft = "Windows 服务宿主"
	tt.Frame()
	clickScrolled("恢复默认")
	if relaunched != 2 || a.taskMgrName != "" || a.taskMgrBranchName != "" {
		t.Fatalf("reset with alias mismatch: relaunched=%d name=%q branch=%q", relaunched, a.taskMgrName, a.taskMgrBranchName)
	}

	// 6. English mode translates all taskmgr settings texts cleanly, including the live .exe hint.
	defer setUILang(uiLang())
	setUILang(langEnglish)
	a.taskMgrNameDraft = "ServiceHost"
	a.settingsTaskMgrOpen = true
	ttEn := newTester(a)
	ttEn.Frame()
	keep := []string{"Language · 界面语言", "Language / 界面语言", "简体中文", "@作者", "作"}
	sawLiveHint := false
	for range 25 {
		if left := han(ttEn.Texts(), keep...); len(left) > 0 {
			t.Fatalf("English taskmgr settings still show Chinese: %q", left)
		}
		if ttEn.HasText("Restarts automatically after applying; process file name will appear as ServiceHost.exe") {
			sawLiveHint = true
		}
		ttEn.Scroll(650, 360, 0, 180)
		ttEn.Frame()
	}
	if !sawLiveHint {
		t.Fatalf("did not observe translated live exe hint in English mode")
	}
}
