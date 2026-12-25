package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"douyin/internal/hg"
	"douyin/internal/media"
	"github.com/egoist/mygo/ui"
)

// A 红果 episode saved to Downloads (#315) is a job of 下载列表 as a 抖音
// post is, its platform platformHongguo: Downloads/<剧名>/第001集.mp4. It
// is what the player plays, as the player gets it: ResolvePlayback's
// address, decrypted and put together by the loopback proxy, which only
// episodes the account may watch have.

const platformHongguo = "红果"

// hgFileName is s as a file or folder name on Windows and macOS: without
// the characters either forbids, trailing dots and spaces, or the name of
// a Windows device, at most 80 characters.
func hgFileName(s string) string {
	name := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) || r < ' ' || r == 0x7f {
			return '_'
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(name); len(r) > 80 {
		name = string(r[:80])
	}
	name = strings.TrimRight(name, ". ")
	device, _, _ := strings.Cut(strings.ToUpper(name), ".")
	switch device {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		name = "_" + name
	}
	if name == "" {
		return "红果短剧"
	}
	return name
}

// hgEpisodeDst is where episode num of a series of total goes: a folder of
// the series' title in Downloads, 第001集.mp4 in it.
func hgEpisodeDst(title string, num, total int) (string, error) {
	dir, err := downloadsDir()
	if err != nil {
		return "", err
	}
	width := max(3, len(strconv.Itoa(total)))
	return filepath.Join(dir, hgFileName(title), "第"+fmt.Sprintf("%0*d", width, num)+"集.mp4"), nil
}

// hgSeasonEpisodeDst places an episode of a multi-season drama inside
// <Downloads>/<系列名>/<季名>/第001集.mp4 so media libraries (Emby/Jellyfin/
// Plex/Kodi) can recognize both the series poster and per-season posters (#473).
func hgSeasonEpisodeDst(rootTitle, seasonLabel string, num, total int) (string, error) {
	dir, err := downloadsDir()
	if err != nil {
		return "", err
	}
	width := max(3, len(strconv.Itoa(total)))
	return filepath.Join(dir, hgFileName(rootTitle), hgFileName(seasonLabel), "第"+fmt.Sprintf("%0*d", width, num)+"集.mp4"), nil
}

var hgSeasonSuffixRe = regexp.MustCompile(`(?i)[\s\-·•:：]*[(\[（【]?(?:第[0-9一二三四五六七八九十百零两]+[季部]|season\s*[0-9]+|s[0-9]+)[)\]）】]?\s*$`)

// hgWholeSeriesBaseTitle derives the shared folder name for a multi-season
// Hongguo drama by stripping trailing season markers like "第1季" / "Season 2".
func hgWholeSeriesBaseTitle(series hg.Series, seasons []hg.Season) string {
	raw := strings.TrimSpace(series.Title)
	if len(seasons) > 0 && strings.TrimSpace(seasons[0].Title) != "" {
		raw = strings.TrimSpace(seasons[0].Title)
	}
	stripped := strings.TrimSpace(hgSeasonSuffixRe.ReplaceAllString(raw, ""))
	if stripped != "" {
		return stripped
	}
	if raw != "" {
		return raw
	}
	return "红果短剧"
}

func hgWholeSeriesGroupKey(seasons []hg.Season, fallbackSeriesID string) string {
	for _, sn := range seasons {
		if id := strings.TrimSpace(sn.SeriesID); id != "" {
			return "hg-whole:" + id
		}
	}
	return "hg-whole:" + strings.TrimSpace(fallbackSeriesID)
}

func hgEpisodeNum(ep hg.Episode, idx int) int {
	if ep.Index > 0 {
		return ep.Index
	}
	return idx + 1
}

// addHG puts episode ep of series at the top of the list, as add does.
func (d *dyDownloads) addHG(series hg.Series, ep hg.Episode, num int, dst, quality string) *dyDownloadJob {
	d.jobs = slices.DeleteFunc(d.jobs, func(j *dyDownloadJob) bool { return j.Platform == platformHongguo && j.ID == ep.ID })
	coverURL := strings.TrimSpace(series.CoverURL)
	if coverURL == "" {
		coverURL = strings.TrimSpace(ep.CoverURL)
	}
	j := &dyDownloadJob{
		Platform: platformHongguo,
		ID:       ep.ID,
		Series:   series.ID,
		Author:   series.Title,
		Title:    fmt.Sprintf("%s 第%d集", series.Title, num),
		Dst:      dst,
		CoverURL: coverURL,
		CoverDst: filepath.Join(filepath.Dir(dst), "poster.jpg"),
		quality:  quality,
	}
	d.jobs = append(d.jobs, j)
	return j
}

func onDiskFile(dst string) bool {
	_, err := os.Stat(dst)
	return err == nil
}

// hgDownload is 下载这一集: episode idx of hp saved to Downloads at the
// definition it plays in, a toast telling how far it is.
func (a *app) hgDownload(hp *hgPlayer, idx int) {
	if hp == nil || hp.series.ID == "" || idx < 0 || idx >= len(hp.episodes) {
		a.indicate("这一集还没加载好", "")
		return
	}
	ep := hp.episodes[idx]
	if j := a.dls().find(platformHongguo, ep.ID); j != nil && (j.cancel != nil || j.queued) {
		a.toast = "已在下载列表中"
		return
	}
	dst, err := hgEpisodeDst(hp.series.Title, hp.episodeNumber(idx), len(hp.episodes))
	if err != nil {
		a.toast = "下载失败：" + err.Error()
		return
	}
	if onDiskFile(dst) {
		a.toast = "已下载过：" + hgShownPath(dst)
		return
	}
	j := a.dls().addHG(hp.series, ep, hp.episodeNumber(idx), dst, hp.quality)
	j.toasts = true
	a.runDownload(j)
}

// hgDownloadAll is 下载全部 of the 选集 drawer: every episode of hp not
// downloaded yet, one after another as 下载全部 of 我的喜欢 goes.
func (a *app) hgDownloadAll(hp *hgPlayer) {
	if hp == nil {
		return
	}
	a.hgQueueEpisodes(hp.series, hp.episodes, indexes(len(hp.episodes)), hp.quality)
}

// hgQueueEpisodes queues the episodes at picks of eps, all of series', but
// those saved or on their way already.
func (a *app) hgQueueEpisodes(series hg.Series, eps []hg.Episode, picks []int, quality string) {
	if series.ID == "" || len(picks) == 0 {
		return
	}
	if _, _, running := a.dls().hgBatch(series.ID); !running { // the last batch's are not of this one's count
		for _, j := range a.dls().jobs {
			if j.Platform == platformHongguo && j.Series == series.ID && j.Group == "" {
				j.batch = false
			}
		}
	}
	added, skipped := 0, 0
	for _, i := range picks {
		ep, num := eps[i], hgEpisodeNumber(eps, i)
		dst, err := hgEpisodeDst(series.Title, num, len(eps))
		if err != nil {
			a.toast = "下载失败：" + err.Error()
			return
		}
		if j := a.dls().find(platformHongguo, ep.ID); j != nil && (j.cancel != nil || j.queued) || onDiskFile(dst) {
			skipped++
			continue
		}
		j := a.dls().addHG(series, ep, num, dst, quality)
		j.batch, j.queued = true, true
		added++
	}
	a.persistDownloads()
	if added == 0 {
		a.toast = fmt.Sprintf("「%s」的 %d 集都已下载过", series.Title, skipped)
		return
	}
	a.toast = fmt.Sprintf("「%s」已加入 %d 集，跳过 %d 集已下载的", series.Title, added, skipped)
	a.pumpBatch()
}

// indexes is 0 to n-1.
func indexes(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

// hgBatch is how far series' 下载全部 is: done of n, while one of it
// waits or saves.
func (d *dyDownloads) hgBatch(series string) (done, n int, running bool) {
	for _, j := range d.jobs {
		if j.Platform != platformHongguo || j.Series != series || !j.batch {
			continue
		}
		n++
		if j.cancel != nil || j.queued {
			running = true
		} else {
			done++
		}
	}
	return done, n, running
}

// hgCancelAll stops series' 下载全部: the episode saving and those waiting.
func (a *app) hgCancelAll(series string) {
	for _, j := range a.dls().jobs {
		if j.Platform != platformHongguo || j.Series != series || !j.batch {
			continue
		}
		j.queued = false
		if j.cancel != nil {
			j.cancel()
		}
	}
	a.persistDownloads()
}

// hgDownloadDetailEpisode downloads a single episode directly from the Hongguo
// series detail page (#473).
func (a *app) hgDownloadDetailEpisode(p *hgPage, idx int) {
	if p == nil || p.series.ID == "" || idx < 0 || idx >= len(p.episodes) {
		a.indicate("这一集还没加载好", "")
		return
	}
	ep := p.episodes[idx]
	num := hgEpisodeNum(ep, idx)
	if j := a.dls().find(platformHongguo, ep.ID); j != nil && (j.cancel != nil || j.queued) {
		a.toast = "已在下载列表中"
		return
	}
	dst, err := hgEpisodeDst(p.series.Title, num, len(p.episodes))
	if err != nil {
		a.toast = "下载失败：" + err.Error()
		return
	}
	if onDiskFile(dst) {
		a.toast = "已下载过：" + hgShownPath(dst)
		return
	}
	j := a.dls().addHG(p.series, ep, num, dst, "")
	j.toasts = true
	a.runDownload(j)
}

// hgDownloadDetailSeason queues every episode of the currently viewed season
// from the Hongguo series detail page (#473).
func (a *app) hgDownloadDetailSeason(p *hgPage) {
	if p == nil || p.series.ID == "" || len(p.episodes) == 0 {
		a.indicate("剧集列表还没加载好", "")
		return
	}
	a.hgQueueEpisodes(p.series, p.episodes, indexes(len(p.episodes)), "")
}

// hgDownloadWholeSeries resolves episode lists for all released seasons of a
// multi-season Hongguo drama and queues them under <系列名>/<季名>/第001集.mp4,
// wiring both the whole-series cover and each season's cover (#473).
func (a *app) hgDownloadWholeSeries(p *hgPage) {
	if p == nil || len(p.seasons) == 0 {
		return
	}
	if a.hg == nil || a.hg.svc == nil {
		a.toast = "红果还没准备好，切到红果短剧后再重试"
		return
	}
	group := hgWholeSeriesGroupKey(p.seasons, p.seriesID)
	if a.dls().hgWholeLoading[group] {
		return
	}
	var targets []hg.Season
	for _, sn := range p.seasons {
		if strings.TrimSpace(sn.SeriesID) == "" || sn.IsUpcoming() {
			continue
		}
		targets = append(targets, sn)
	}
	if len(targets) == 0 {
		a.toast = "当前没有可下载的已上线剧集"
		return
	}
	if a.dls().hgWholeLoading == nil {
		a.dls().hgWholeLoading = map[string]bool{}
	}
	a.dls().hgWholeLoading[group] = true

	svc := a.hg.svc
	curSeriesID := p.seriesID
	curSeries := p.series
	curEpisodes := slices.Clone(p.episodes)
	rootTitle := hgWholeSeriesBaseTitle(p.series, targets)
	rootCoverURL := strings.TrimSpace(targets[0].CoverURL)
	if rootCoverURL == "" {
		rootCoverURL = strings.TrimSpace(p.series.CoverURL)
	}

	type resolvedSeason struct {
		season   hg.Season
		label    string
		coverURL string
		episodes []hg.Episode
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), hgRequestTimeout*time.Duration(max(2, len(targets))))
		defer cancel()

		var (
			resolved   []resolvedSeason
			usedLabels = map[string]int{}
			firstErr   error
		)
		for idx, sn := range targets {
			label := hgSeasonBaseLabel(sn, idx)
			usedLabels[label]++
			if usedLabels[label] > 1 {
				label = fmt.Sprintf("%s-%d", label, usedLabels[label])
			}
			var eps []hg.Episode
			coverURL := strings.TrimSpace(sn.CoverURL)
			if sn.SeriesID == curSeriesID && len(curEpisodes) > 0 {
				eps = curEpisodes
				if coverURL == "" {
					coverURL = strings.TrimSpace(curSeries.CoverURL)
				}
			} else {
				var err error
				eps, err = svc.ListEpisodes(ctx, sn.SeriesID)
				if err != nil {
					if firstErr == nil {
						firstErr = err
					}
					log.Printf("hongguo: whole-series list episodes %s: %v", sn.SeriesID, err)
					continue
				}
				if coverURL == "" {
					if det, derr := svc.GetSeries(ctx, sn.SeriesID); derr == nil && strings.TrimSpace(det.CoverURL) != "" {
						coverURL = strings.TrimSpace(det.CoverURL)
					}
				}
			}
			if coverURL == "" {
				coverURL = rootCoverURL
			}
			if rootCoverURL == "" && coverURL != "" {
				rootCoverURL = coverURL
			}
			if len(eps) > 0 {
				resolved = append(resolved, resolvedSeason{
					season:   sn,
					label:    label,
					coverURL: coverURL,
					episodes: eps,
				})
			}
		}

		a.post(func() {
			delete(a.dls().hgWholeLoading, group)
			if len(resolved) == 0 {
				if firstErr != nil {
					a.toast = "整剧解析失败：" + firstErr.Error()
				} else {
					a.toast = "当前没有可下载的已上线剧集"
				}
				return
			}
			dir, err := downloadsDir()
			if err != nil {
				a.toast = "下载失败：" + err.Error()
				return
			}
			rootCoverDst := filepath.Join(dir, hgFileName(rootTitle), "poster.jpg")
			added, skipped := 0, 0
			for _, rs := range resolved {
				snSeries := hg.Series{
					ID:       rs.season.SeriesID,
					Title:    hgFirstNonEmpty(rs.season.Title, rootTitle+" "+rs.label),
					CoverURL: rs.coverURL,
				}
				for i, ep := range rs.episodes {
					num := hgEpisodeNum(ep, i)
					dst, derr := hgSeasonEpisodeDst(rootTitle, rs.label, num, len(rs.episodes))
					if derr != nil {
						a.toast = "下载失败：" + derr.Error()
						return
					}
					if j := a.dls().find(platformHongguo, ep.ID); j != nil && (j.cancel != nil || j.queued) || onDiskFile(dst) {
						skipped++
						continue
					}
					j := a.dls().addHG(snSeries, ep, num, dst, "")
					j.Author = rootTitle
					j.Title = fmt.Sprintf("%s %s 第%d集", rootTitle, rs.label, num)
					j.Group = group
					j.CoverURL = rs.coverURL
					j.CoverDst = filepath.Join(filepath.Dir(dst), "poster.jpg")
					j.ParentCoverURL = rootCoverURL
					j.ParentCoverDst = rootCoverDst
					j.batch, j.queued = true, true
					added++
				}
			}
			a.persistDownloads()
			if added == 0 {
				a.toast = fmt.Sprintf("「%s」整剧的 %d 集都已下载过", rootTitle, skipped)
				return
			}
			a.toast = fmt.Sprintf("「%s」整剧（%d 季）已加入 %d 集，跳过 %d 集已下载的", rootTitle, len(resolved), added, skipped)
			a.pumpBatch()
		})
	}()
}

// hgDetailDownloadButtons renders 下载本季 / 下载全剧 and (for multi-season
// dramas) 下载整剧 buttons in the Hongguo series detail page action bar (#473).
func (a *app) hgDetailDownloadButtons(c *ui.Context, p *hgPage) {
	if p == nil || p.series.ID == "" {
		return
	}
	multiSeason := len(p.seasons) > 1
	hasEpisodes := len(p.episodes) > 0

	// 1. Current season (or single-season full drama) download button
	if hasEpisodes {
		done, n, running := a.dls().hgBatch(p.series.ID)
		label := onOff(multiSeason, "下载本季", "下载全剧")
		if running {
			if multiSeason {
				label = fmt.Sprintf("本季下载中 %d/%d · 取消", done, n)
			} else {
				label = fmt.Sprintf("下载中 %d/%d · 取消", done, n)
			}
		}
		btn := ui.ButtonBase(c.Key("hg-detail-dl-season")).Height(38).PaddingX(15).Gap(6).Radius(10).
			AlignItems(ui.Center).FocusRing(false).Label(tl(label))
		if running {
			btn.Background(pal.accent.Alpha(0.14)).Border(1, pal.accent.Alpha(0.45))
		} else {
			btn.Background(onOff(btn.Hovered(), pal.pillHoverBg, pal.pillBg)).Border(1, pal.pillBorder)
		}
		btn.Children(func() {
			ui.Icon(c, iconDownload).Size(14, 14).TextColor(onOff(running, pal.accent, pal.text))
			ui.Text(c, tl(label)).FontSize(13.5).FontWeight(boldWeight(600)).TextColor(onOff(running, pal.accent, pal.text)).SingleLine()
		})
		if btn.Clicked() {
			if running {
				a.hgCancelAll(p.series.ID)
				a.toast = "已取消下载全部"
			} else {
				a.hgDownloadDetailSeason(p)
			}
		}
	}

	// 2. 选集下载: some of the season's episodes (#1430)
	if len(p.episodes) > 1 && watchQuiet(c, "hg-detail-dl-pick", iconGrid, "选集下载").Clicked() {
		a.hgPickEpisodes(p.series, p.episodes, "")
	}

	// 3. Multi-season whole-series download button
	if multiSeason {
		group := hgWholeSeriesGroupKey(p.seasons, p.seriesID)
		loading := a.dls().hgWholeLoading[group]
		done, n, running := a.dls().groupBatch(platformHongguo, group)
		label := "下载整剧"
		switch {
		case loading:
			label = "准备整剧…"
		case running:
			label = fmt.Sprintf("整剧下载中 %d/%d · 取消", done, n)
		}
		wbtn := ui.ButtonBase(c.Key("hg-detail-dl-whole")).Height(38).PaddingX(15).Gap(6).Radius(10).
			AlignItems(ui.Center).FocusRing(false).Label(tl(label)).Disabled(loading)
		if running {
			wbtn.Background(pal.accent.Alpha(0.14)).Border(1, pal.accent.Alpha(0.45))
		} else {
			wbtn.Background(onOff(wbtn.Hovered(), pal.pillHoverBg, pal.pillBg)).Border(1, pal.pillBorder)
		}
		wbtn.Children(func() {
			ui.Icon(c, iconDownload).Size(14, 14).TextColor(onOff(running, pal.accent, pal.text))
			ui.Text(c, tl(label)).FontSize(13.5).FontWeight(boldWeight(600)).TextColor(onOff(running, pal.accent, pal.text)).SingleLine()
		})
		if wbtn.Clicked() && !loading {
			if running {
				a.cancelDownloadGroup(platformHongguo, group)
				a.toast = "已取消整剧下载"
			} else {
				a.hgDownloadWholeSeries(p)
			}
		}
	}
}

// hgDetailEpisodeDownloadToggle renders the "下载单集" mode pill in the detail
// page's 选集 header so users can click any episode tile to download it alone.
func (a *app) hgDetailEpisodeDownloadToggle(c *ui.Context, p *hgPage) bool {
	if p == nil || p.series.ID == "" || len(p.episodes) == 0 {
		return false
	}
	active := a.dls().hgDetailPickSeries == p.seriesID
	label := onOff(active, "退出单集下载", "下载单集")
	b := ui.ButtonBase(c.Key("hg-detail-ep-dl-mode")).Height(26).PaddingX(10).Gap(5).Radius(13).
		AlignItems(ui.Center).FocusRing(false).Label(tl(label))
	if active {
		b.Background(pal.accent.Alpha(0.14)).Border(1, pal.accent.Alpha(0.45))
	} else {
		b.Background(onOff(b.Hovered(), pal.pillHoverBg, pal.pillBg)).Border(1, pal.pillBorder)
	}
	b.Children(func() {
		ui.Icon(c, iconDownload).Size(12, 12).TextColor(onOff(active, pal.accent, pal.muted))
		ui.Text(c, tl(label)).FontSize(12).FontWeight(boldWeight(600)).TextColor(onOff(active, pal.accent, pal.text)).SingleLine()
	})
	if b.Clicked() {
		if active {
			a.dls().hgDetailPickSeries = ""
		} else {
			a.dls().hgDetailPickSeries = p.seriesID
		}
		active = !active
	}
	return active
}

// hgDownloadButton is the player bar's 下载这一集, lit while it saves.
func (a *app) hgDownloadButton(c *ui.Context, hp *hgPlayer) {
	saving := false
	if ep, ok := hp.currentEpisode(); ok {
		j := a.dls().find(platformHongguo, ep.ID)
		saving = j != nil && (j.cancel != nil || j.queued)
	}
	label := onOff(saving, "这一集下载中", "下载这一集")
	if iconButton(c.Key("hg-download"), iconDownload, 16, onOff(saving, vid.accent, white), label).Clicked() {
		a.hgDownload(hp, hp.epIdx)
	}
}

// hgDownloadAllPill is the 选集 drawer's 下载全部, which shows how far it
// is while it saves and stops it when pressed again.
func (a *app) hgDownloadAllPill(c *ui.Context, hp *hgPlayer) {
	if hp.series.ID == "" || len(hp.episodes) == 0 {
		return
	}
	done, n, running := a.dls().hgBatch(hp.series.ID)
	if downloadAllPill(c.Key("hg-drawer-download"), "下载全部", done, n, running) {
		if running {
			a.hgCancelAll(hp.series.ID)
			a.toast = "已取消下载全部"
		} else {
			a.hgDownloadAll(hp)
		}
	}
}

// hgShownPath is dst as a toast names it: 下载/<剧名>/第001集.mp4.
func hgShownPath(dst string) string {
	return "下载/" + filepath.Base(filepath.Dir(dst)) + "/" + filepath.Base(dst)
}

// hgRunDownload starts j, a 红果 episode: its address resolved again, as it
// expires, then the stream saved through the loopback proxy.
func (a *app) hgRunDownload(j *dyDownloadJob) {
	if j.cancel != nil {
		return
	}
	var svc hg.Service
	if a.hg != nil {
		svc = a.hg.svc
	}
	expose := a.exposeStream
	if expose == nil {
		expose = media.ExposeProxy
	}
	ctx, cancel := context.WithCancel(context.Background())
	j.cancel, j.queued, j.status, j.Completed, j.Error = cancel, false, "正在解析播放地址…", false, ""
	id, dst, quality, toasts, series := j.ID, j.Dst, j.quality, j.toasts, j.Author
	seriesID, group := j.Series, j.Group
	coverURL, coverDst := j.CoverURL, j.CoverDst
	parentCoverURL, parentCoverDst := j.ParentCoverURL, j.ParentCoverDst
	sidecarOpts := a.downloadSidecarOpts()
	toastID := "save:" + dst
	if toasts {
		a.saveToasts = append(a.saveToasts, ui.Toast{ID: toastID, Title: tl("下载中…"), Timeout: -1})
	}
	a.persistDownloads()
	show := func(status string) {
		a.post(func() {
			if j.cancel != nil {
				j.status = status
			}
			if toasts && j.cancel != nil {
				a.saveToasts = append(a.saveToasts, ui.Toast{ID: toastID, Title: tl(status), Timeout: -1})
			}
		})
	}
	go func() {
		defer cancel()
		err := hgSaveEpisode(ctx, svc, expose, id, quality, dst, show)
		if err == nil && ctx.Err() == nil {
			hgSaveEpisodeSidecars(ctx, svc, seriesID, id, dst, coverURL, coverDst, parentCoverURL, parentCoverDst, sidecarOpts)
		}
		cancelled := err != nil && ctx.Err() != nil
		if err != nil && !cancelled {
			log.Printf("hongguo: download %s: %v", id, err)
		}
		a.post(func() {
			j.cancel, j.status = nil, ""
			j.Completed = err == nil
			if err != nil && !cancelled {
				j.Error = err.Error()
			}
			if toasts {
				said := "已存到 下载/" + filepath.Base(filepath.Dir(dst)) + "/" + filepath.Base(dst)
				switch {
				case cancelled:
					said = "已取消下载"
				case err != nil:
					said = "下载失败：" + err.Error()
				}
				a.saveToasts = append(a.saveToasts, ui.Toast{ID: toastID, Title: tl(said)})
			}
			if j.batch && !cancelled {
				if group != "" {
					a.finishDownloadGroup(j, series, "「%s」整剧下载完成：%d 集，失败 %d 集")
				} else if _, _, running := a.dls().hgBatch(j.Series); !running {
					saved, failed := 0, 0
					for _, o := range a.dls().jobs {
						if o.Platform == platformHongguo && o.Series == j.Series && o.batch {
							saved += onOff(o.Completed, 1, 0)
							failed += onOff(o.Error != "", 1, 0)
						}
					}
					a.toast = fmt.Sprintf("「%s」下载完成：%d 集，失败 %d 集", series, saved, failed)
				}
			}
			a.persistDownloads()
			a.pumpBatch()
		})
	}()
}

// hgSaveEpisodeSidecars saves optional series/season poster.jpg and episode
// danmaku (.ass / .xml) alongside a completed Hongguo episode download. Best-effort:
// failures are logged and never fail the video download.
func hgSaveEpisodeSidecars(ctx context.Context, svc hg.Service, seriesID, epID, dst, coverURL, coverDst, parentCoverURL, parentCoverDst string, opts downloadSidecarOpts) {
	if svc == nil || ctx.Err() != nil {
		return
	}
	if opts.SaveCover {
		if parentCoverDst != "" && parentCoverURL != "" {
			saveCoverSidecar(ctx, parentCoverDst, parentCoverURL, svc.Image)
		}
		if coverDst == "" {
			coverDst = filepath.Join(filepath.Dir(dst), "poster.jpg")
		}
		if coverURL == "" && seriesID != "" && !onDiskFile(coverDst) {
			rctx, rcancel := context.WithTimeout(ctx, hgRequestTimeout)
			det, err := svc.GetSeries(rctx, seriesID)
			rcancel()
			if err == nil {
				coverURL = strings.TrimSpace(det.CoverURL)
			}
		}
		if coverURL != "" {
			saveCoverSidecar(ctx, coverDst, coverURL, svc.Image)
		}
	}
	if opts.SaveDanmakuSub && ctx.Err() == nil {
		entries := hgFetchEpisodeDanmaku(ctx, svc, seriesID, epID)
		writeDanmakuSidecars(dst, 0, entries, opts.DanmakuFormat, true)
	}
}

const (
	hgDanmakuSidecarMaxPages = 20
	hgDanmakuSidecarMaxItems = 5000
)

// hgFetchEpisodeDanmaku paginates Hongguo episode danmaku safely with bounded
// page/item caps and cycle detection so malformed cursors cannot spin forever.
func hgFetchEpisodeDanmaku(ctx context.Context, svc hg.Service, seriesID, epID string) []danmakuXMLEntry {
	if svc == nil || epID == "" {
		return nil
	}
	var (
		out     []danmakuXMLEntry
		seen    = map[string]struct{}{}
		startMs int64
		cursor  string
	)
	for range hgDanmakuSidecarMaxPages {
		if ctx.Err() != nil || len(out) >= hgDanmakuSidecarMaxItems {
			break
		}
		rctx, rcancel := context.WithTimeout(ctx, hgRequestTimeout)
		page, err := svc.ListDanmaku(rctx, seriesID, epID, startMs, cursor)
		rcancel()
		if err != nil {
			log.Printf("hongguo: danmaku sidecar %s: %v", epID, err)
			break
		}
		added := 0
		var maxAt time.Duration
		for _, dm := range page.Items {
			if len(out) >= hgDanmakuSidecarMaxItems {
				break
			}
			text := strings.TrimSpace(dm.Text)
			if text == "" {
				continue
			}
			key := dm.ID
			if key == "" {
				key = fmt.Sprintf("%d:%s", dm.At.Milliseconds(), text)
			}
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			var ctime int64
			if !dm.CreatedAt.IsZero() {
				ctime = dm.CreatedAt.Unix()
			}
			out = append(out, danmakuXMLEntry{
				At:    dm.At,
				Mode:  1,
				Color: 0xFFFFFF,
				CTime: ctime,
				ID:    dm.ID,
				Text:  text,
			})
			added++
			if dm.At > maxAt {
				maxAt = dm.At
			}
		}
		if !page.HasMore || added == 0 {
			break
		}
		nextCursor := strings.TrimSpace(page.Cursor)
		nextStart := maxAt.Milliseconds() + 1
		if nextCursor != "" && nextCursor != cursor {
			cursor = nextCursor
		} else if nextStart > startMs {
			startMs = nextStart
			cursor = ""
		} else {
			break
		}
	}
	return out
}

// hgSaveEpisode saves episode id to dst as the player gets it: the first
// address of the definition chosen that saves whole, show told how far.
func hgSaveEpisode(ctx context.Context, svc hg.Service, expose func(context.Context, string, media.StreamOptions, bool) (string, func(), error), id, quality, dst string, show func(string)) error {
	if svc == nil {
		return errors.New("红果还没准备好，切到红果短剧后再重试")
	}
	rctx, rcancel := context.WithTimeout(ctx, hgRequestTimeout)
	pb, err := svc.ResolvePlayback(rctx, id)
	rcancel()
	if err != nil {
		return err
	}
	var key []byte
	if pb.Protected {
		if key, err = hg.DecodeKeyHex(pb.KeyHex); err != nil {
			return err
		}
	}
	cands := hgCandidates(pb, quality, key)
	if len(cands) == 0 {
		return errors.New("这一集没有可下载的播放地址")
	}
	for _, cand := range cands {
		opts := media.StreamOptions{Client: svc.MediaClient(), DASH: cand.dash}
		if cand.dash == nil {
			opts.DecryptKey = key
		}
		var u string
		var release func()
		if u, release, err = expose(ctx, cand.url, opts, true); err == nil {
			shown := ""
			err = saveStream(ctx, u, dst, func(done, total int64) {
				if title := downloadProgress(done, total); title != shown {
					shown = title
					show(title)
				}
			})
			release()
		}
		if err == nil || ctx.Err() != nil {
			return err
		}
	}
	return err
}

// saveStream saves what u serves to dst through dst.part, renamed to dst
// once whole and removed otherwise: a file at dst is always a whole one.
func saveStream(ctx context.Context, u, dst string, progress func(done, total int64)) (err error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("播放地址返回 HTTP %d", resp.StatusCode)
	}
	part := dst + ".part"
	f, err := os.Create(part)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(part)
		}
	}()
	total := resp.ContentLength
	var done int64
	buf := make([]byte, 256<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, err = f.Write(buf[:n]); err != nil {
				return err
			}
			done += int64(n)
			progress(done, total)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return rerr
		}
	}
	if total > 0 && done != total {
		return fmt.Errorf("只收到 %d / %d 字节: %w", done, total, io.ErrUnexpectedEOF)
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(part, dst)
}
