package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"douyin/internal/media"
	"douyin/internal/plugin"
)

// A plugin's video saved to Downloads (#1141: 小红书's video notes, and any
// plugin's playable video) is a job of 下载列表 as a 人人 episode is, its
// platform platformPlugin, its Series the plugin and its ID the plugin and
// the episode token. The address is resolved again when the job starts, at
// the line that was playing, as plugins' addresses expire; a line's backup
// addresses are tried after it, as the player tries them.

const platformPlugin = "插件"

// pluginDownloadDst is where a plugin's video goes in Downloads: a work of
// one video (a note) as <插件>-<作者>-<标题>.mp4, an episode of several as
// <标题>/<标题> - 第N集.mp4.
func pluginDownloadDst(label, author, title string, num, total int) (string, error) {
	dir, err := downloadsDir()
	if err != nil {
		return "", err
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = label + "视频"
	}
	if total > 1 {
		return filepath.Join(dir, hgFileName(title), hgFileName(fmt.Sprintf("%s - 第%d集", title, num))+".mp4"), nil
	}
	name := label + "-" + title
	if author = strings.TrimSpace(author); author != "" {
		name = label + "-" + author + "-" + title
	}
	return filepath.Join(dir, hgFileName(name)+".mp4"), nil
}

// freeDownloadDst is dst, or dst with " (2)", " (3)"… before its extension
// where a saved file or a job under way holds the name already.
func (a *app) freeDownloadDst(dst string) string {
	ext := filepath.Ext(dst)
	base := strings.TrimSuffix(dst, ext)
	taken := func(p string) bool {
		return rrSavedFile(p) != "" || slices.ContainsFunc(a.dls().jobs, func(j *dyDownloadJob) bool { return j.Dst == p && (j.cancel != nil || j.queued) })
	}
	for n := 2; taken(dst); n++ {
		dst = fmt.Sprintf("%s (%d)%s", base, n, ext)
	}
	return dst
}

func (a *app) pluginDownloadJob(p *pluginApp, tok string) (*dyDownloadJob, bool) {
	j := a.dls().find(platformPlugin, p.id+"/"+tok)
	return j, j != nil && (j.cancel != nil || j.queued)
}

// pluginDownload is the player bar's 下载视频: what plays saved to Downloads
// at the line it plays on, a toast telling how far it is. One saving or
// saved already is not queued again.
func (a *app) pluginDownload(p *pluginApp, pl *pluginPlayer) {
	tok := pl.currentEpisodeToken()
	if tok == "" || pl.loading || strings.TrimSpace(pl.stream.StreamURL) == "" {
		a.indicate("视频还没加载好", "")
		return
	}
	j, err := a.addPluginDownload(p, pl, tok, pl.currentEpisodeNum(), "")
	if err != nil {
		a.toast = "下载失败：" + err.Error()
	} else if j != nil {
		a.runDownload(j)
	}
}

func (a *app) addPluginDownload(p *pluginApp, pl *pluginPlayer, tok string, num int, group string) (*dyDownloadJob, error) {
	j, saving := a.pluginDownloadJob(p, tok)
	if saving || j != nil && j.Completed && rrSavedFile(j.Dst) != "" {
		if group == "" {
			a.toast = "已在下载列表中"
			if !saving {
				a.toast = "已下载过：" + downloadsShownPath(rrSavedFile(j.Dst))
			}
		}
		return nil, nil
	}
	card := pl.detail.Card
	if strings.TrimSpace(card.Title) == "" {
		card = pl.card
	}
	author := ""
	if len(card.Actors) > 0 {
		author = card.Actors[0]
	}
	dst, err := pluginDownloadDst(p.displayLabel(), author, card.Title, num, len(pl.episodes))
	if err != nil {
		return nil, err
	}
	if group != "" {
		dst = a.freeDownloadDst(dst)
	}
	id := p.id + "/" + tok
	a.dls().jobs = slices.DeleteFunc(a.dls().jobs, func(j *dyDownloadJob) bool { return j.Platform == platformPlugin && j.ID == id })
	j = &dyDownloadJob{
		Platform: platformPlugin,
		ID:       id,
		Series:   p.id,
		Author:   pluginFirstNonEmpty(author, p.displayLabel()),
		Title:    strings.TrimSuffix(filepath.Base(dst), ".mp4"),
		Dst:      dst,
		quality:  pl.stream.ProviderID,
		Group:    group,
		batch:    group != "",
		queued:   group != "",
	}
	a.dls().jobs = append(a.dls().jobs, j)
	return j, nil
}

// pluginDownloadGroup is the batch the season pl's drawer shows downloads as.
func pluginDownloadGroup(p *pluginApp, pl *pluginPlayer) string {
	return fmt.Sprintf("plugin:%q/%q/%q", p.id, pl.card.ID, pl.epSeason)
}

func (a *app) pluginDownloadAllPill(c *ui.Context, p *pluginApp, pl *pluginPlayer, indices []int) {
	group := pluginDownloadGroup(p, pl)
	done, n, running := a.dls().groupBatch(platformPlugin, group)
	if !downloadAllPill(c, "下载全集", done, n, running) {
		return
	}
	if running {
		a.cancelDownloadGroup(platformPlugin, group)
		a.toast = "已取消下载全部"
		return
	}
	eps := make([]plugin.EpisodeItem, len(indices))
	for i, idx := range indices {
		eps[i] = pl.episodes[idx]
		eps[i].Number = pluginEpisodeNum(eps[i], idx)
	}
	a.pluginQueueEpisodes(p, pl, eps, group)
}

// pluginQueueEpisodes queues eps, numbered, of pl's work, but those saved or
// on their way already. They join group's batch while it runs.
func (a *app) pluginQueueEpisodes(p *pluginApp, pl *pluginPlayer, eps []plugin.EpisodeItem, group string) {
	if _, _, running := a.dls().groupBatch(platformPlugin, group); !running {
		for _, j := range a.dls().jobs {
			if j.Platform == platformPlugin && j.Group == group {
				j.batch = false
			}
		}
	}
	defer a.pumpBatch()
	defer a.persistDownloads()
	added := 0
	for _, ep := range eps {
		tok := strings.TrimSpace(ep.Token)
		if tok == "" {
			continue
		}
		j, err := a.addPluginDownload(p, pl, tok, ep.Number, group)
		if err != nil {
			a.toast = "下载失败：" + err.Error()
			return
		}
		if j != nil {
			added++
		}
	}
	a.toast = fmt.Sprintf("已加入 %d 集，跳过 %d 集", added, len(eps)-added)
}

// pluginDownloadButton is the player bar's 下载视频 (下载这一集 for a work of
// episodes): lit while it saves, and telling so once saved.
func (a *app) pluginDownloadButton(c *ui.Context, p *pluginApp, pl *pluginPlayer) {
	j, saving := a.pluginDownloadJob(p, pl.currentEpisodeToken())
	done := !saving && j != nil && j.Completed && rrSavedFile(j.Dst) != ""
	episode := len(pl.episodes) > 1
	label := onOff(episode, "下载这一集", "下载视频")
	switch {
	case saving:
		label = onOff(episode, "这一集下载中", "视频下载中")
	case done:
		label = onOff(episode, "这一集已下载", "视频已下载")
	}
	btn := iconButton(c.Key("pl-"+p.id+"-download"), iconDownload, 16, onOff(saving || done, vid.accent, white), label)
	btn.ContextMenu(func(m *ui.Menu) {
		if m.Item(tl("打开下载列表")).Chosen() {
			a.dl.open = true
		}
	})
	if btn.Clicked() {
		a.pluginDownload(p, pl)
	}
}

// pluginRunDownload starts j, a plugin's video: the plugin opened if it
// isn't, its address resolved again, then the stream saved off the UI
// thread.
func (a *app) pluginRunDownload(j *dyDownloadJob) {
	if j.cancel != nil {
		return
	}
	var inst plugin.Instance
	p := a.plugins[j.Series]
	if p == nil { // a retry from 下载列表 after a restart
		p = a.ensurePlugin(j.Series)
	}
	if p != nil {
		inst = p.inst
	}
	expose := a.exposeStream
	if expose == nil {
		expose = media.ExposeProxy
	}
	j.queued = false
	j.Dst = a.freeDownloadDst(j.Dst)
	j.Title = strings.TrimSuffix(filepath.Base(j.Dst), ".mp4")
	ctx, cancel := context.WithCancel(context.Background())
	j.cancel, j.status, j.Completed, j.Error = cancel, "正在解析播放地址…", false, ""
	tok, provider, dst := strings.TrimPrefix(j.ID, j.Series+"/"), j.quality, j.Dst
	toastID := "save:" + dst
	if !j.batch {
		a.saveToasts = append(a.saveToasts, ui.Toast{ID: toastID, Title: tl("下载中…"), Timeout: -1})
	}
	a.persistDownloads()
	show := func(status string) {
		a.post(func() {
			if j.cancel != nil {
				j.status = status
				if !j.batch {
					a.saveToasts = append(a.saveToasts, ui.Toast{ID: toastID, Title: tl(status), Timeout: -1})
				}
			}
		})
	}
	go func() {
		defer cancel()
		saved, err := pluginSaveVideo(ctx, inst, expose, tok, provider, dst, show)
		cancelled := err != nil && ctx.Err() != nil
		if err != nil && !cancelled {
			log.Printf("plugin %s: download: %v", j.Series, err)
		}
		a.post(func() {
			j.cancel, j.status = nil, ""
			j.Completed = err == nil
			if err == nil {
				j.Dst = saved
			} else if !cancelled {
				j.Error = strings.TrimPrefix(err.Error(), "Error: ")
			}
			if !j.batch {
				said := "已取消下载"
				if err == nil {
					said = "已存到 " + downloadsShownPath(saved)
				} else if !cancelled {
					said = "下载失败：" + j.Error
				}
				a.saveToasts = append(a.saveToasts, ui.Toast{ID: toastID, Title: tl(said)})
			} else if !cancelled {
				a.finishDownloadGroup(j, filepath.Base(filepath.Dir(dst)), "「%s」下载完成：%d 集，失败 %d 集")
			}
			a.persistDownloads()
			a.pumpBatch()
		})
	}()
}

// pluginSaveVideo resolves episode tok of inst at line provider and saves
// it to dst, its line's backup addresses tried where the first fails.
func pluginSaveVideo(ctx context.Context, inst plugin.Instance, expose func(context.Context, string, media.StreamOptions, bool) (string, func(), error), tok, provider, dst string, show func(string)) (string, error) {
	if inst == nil {
		return "", errors.New("插件没有打开，打开它后再重试")
	}
	rctx, rcancel := context.WithTimeout(ctx, pluginRequestTimeout)
	stream, err := inst.ResolvePlayable(rctx, tok, provider)
	rcancel()
	switch {
	case err != nil:
		return "", err
	case stream.IsLiveStream():
		return "", errors.New("直播不能下载")
	case strings.TrimSpace(stream.StreamURL) == "":
		return "", errors.New("未解析到可下载的视频地址")
	}
	srcs := []string{stream.StreamURL}
	for _, line := range stream.Lines {
		if line.URL == stream.StreamURL {
			srcs = append(srcs, line.BackupURLs...)
		}
	}
	hls := strings.EqualFold(stream.URLKind, "hls")
	for i, src := range srcs {
		var saved string
		if saved, err = saveMediaURL(ctx, expose, inst.MediaClient(), stream.Headers, src, hls, dst, show); err == nil || ctx.Err() != nil {
			return saved, err
		}
		if i+1 < len(srcs) {
			show("主线路失败，正在换备用地址重试…")
		}
	}
	return "", err
}

// downloadsShownPath is dst as 下载/… where it is in Downloads.
func downloadsShownPath(dst string) string {
	if dir, err := downloadsDir(); err == nil {
		if rel, err := filepath.Rel(dir, dst); err == nil && !strings.HasPrefix(rel, "..") {
			return "下载/" + filepath.ToSlash(rel)
		}
	}
	return dst
}
