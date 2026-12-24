package app

import (
	"fmt"
	"os"
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// downloadDir is 设置 → 通用's 下载位置 (#366): the folder every download
// goes to, "" for the system's Downloads. Batches work their paths out off
// the UI thread, hence the atomic.
var downloadDir atomic.Pointer[string]

func setDownloadDir(dir string) {
	dir = strings.TrimSpace(dir)
	downloadDir.Store(&dir)
}

func customDownloadDir() string {
	if p := downloadDir.Load(); p != nil {
		return *p
	}
	return ""
}

// downloadsDir is where downloads go: the folder picked, made again if it
// was removed since, or else the system's. A variable, for tests to keep
// off the real one.
var downloadsDir = func() (string, error) {
	if dir := customDownloadDir(); dir != "" {
		return dir, os.MkdirAll(dir, 0o755)
	}
	return systemDownloadsDir()
}

// pickDownloadDir is 更改目录: the system's folder picker, off the UI
// thread, its pick the new 下载位置.
func (a *app) pickDownloadDir() {
	if a.dls().pickingDir {
		return
	}
	a.dls().pickingDir = true
	start := customDownloadDir()
	if start == "" {
		start, _ = systemDownloadsDir()
	}
	opts := mygo.OpenDialogOptions{Parent: a.win, Title: tl("选择下载位置"), DefaultPath: start, Directory: true, CreateDirectories: true}
	go func() {
		paths, err := mygo.Dialog.Open(opts)
		a.post(func() {
			a.dls().pickingDir = false
			if err != nil || len(paths) == 0 {
				return
			}
			setDownloadDir(paths[0])
			a.toast = "下载位置已改为 " + paths[0]
		})
	}()
}

// shownDownloadDir is the 下载位置 as 设置 and 下载列表 say it, for tl.
func shownDownloadDir() string {
	if dir := customDownloadDir(); dir != "" {
		return dir
	}
	if dir, err := systemDownloadsDir(); err == nil {
		return fmt.Sprintf("系统下载文件夹：%s", dir)
	}
	return "系统下载文件夹"
}

// downloadDirRow is 下载位置 in 设置 → 通用.
func (a *app) downloadDirRow(c *ui.Context, row func(string, string, func())) {
	row("下载位置", shownDownloadDir(), func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if ui.Button(c.Key("dl-dir-pick"), tl("更改目录")).Disabled(a.dls().pickingDir).Clicked() {
				a.pickDownloadDir()
			}
			if customDownloadDir() != "" && ui.Button(c.Key("dl-dir-reset"), tl("恢复默认")).Clicked() {
				setDownloadDir("")
				a.toast = "下载位置已恢复为系统下载文件夹"
			}
		})
	})
}
