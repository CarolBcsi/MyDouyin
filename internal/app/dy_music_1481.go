package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/atomicfile"
	"douyin/internal/dy"
	"douyin/internal/media"
)

// 音乐收藏 (#1481): the sound of a Douyin video, named at its bottom right to
// hear alone and to save, and 我的收藏 › 音乐, which plays what was saved. The
// account keeps the list; signed out, dy-music.json on this computer does.

const (
	savesMusicTabID = "__dy_music_collect__"
	dyMusicFilename = "dy-music.json"
	dyMusicOpenWait = 15 * time.Second
	dyMusicEndTick  = 300 * time.Millisecond
	dyMusicEndStall = 1500 * time.Millisecond
)

type dyMusicState struct {
	loaded bool
	local  []dy.Music      // saved on this computer, the latest first
	turned map[string]bool // what the user turned in this run, over what the lists say
	busy   map[string]bool // a write to Douyin is on its way
	now    *dyMusicPlayer
	loop   bool // 单曲循环: a music plays again once it ends; else 顺序播放, on to the list's next
}

// dyMusicPlayer is the one music sounding: a video's, over that video paused,
// or one of a list's.
type dyMusicPlayer struct {
	music  dy.Music
	slot   *slot // the video it is of, else
	page   *page // the page listing it
	audio  xmAudioPlayer
	paused bool
	resume bool // the video played: it goes on once its music stops
	cancel context.CancelFunc
	done   chan struct{}
}

type dyMusicList struct {
	next           dy.Pager[dy.Music]
	items          []dy.Music
	fetching, done bool
	msg            string
	list           ui.ListState
}

func (a *app) dyMusicState() *dyMusicState {
	st := &a.dyMusic
	if !st.loaded {
		st.loaded, st.turned, st.busy = true, map[string]bool{}, map[string]bool{}
		if a.settingsFile != "" {
			b, err := os.ReadFile(a.dyMusicFile())
			if err == nil {
				err = json.Unmarshal(b, &st.local)
			}
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				log.Printf("douyin: saved music: %v", err)
			}
		}
	}
	return st
}

func (a *app) dyMusicFile() string {
	return filepath.Join(filepath.Dir(a.settingsFile), dyMusicFilename)
}

func (st *dyMusicState) localIndex(id string) int {
	return slices.IndexFunc(st.local, func(m dy.Music) bool { return m.ID == id })
}

// setLocalMusic keeps m on this computer, or drops it.
func (a *app) setLocalMusic(m dy.Music, on bool) {
	st := a.dyMusicState()
	st.local = slices.DeleteFunc(st.local, func(o dy.Music) bool { return o.ID == m.ID })
	if on {
		st.local = slices.Insert(st.local, 0, m)
	}
	if a.settingsFile == "" {
		return
	}
	b, err := json.MarshalIndent(st.local, "", "  ")
	if err == nil {
		err = atomicfile.Write(a.dyMusicFile(), b, 0o600)
	}
	if err != nil {
		log.Printf("douyin: save music: %v", err)
		a.toast = "音乐收藏没存到本机：" + err.Error()
	}
}

func (a *app) musicSaved(m dy.Music) bool {
	st := a.dyMusicState()
	if on, ok := st.turned[m.ID]; ok {
		return on
	}
	return m.Collected || st.localIndex(m.ID) >= 0
}

// toggleMusicSaved saves m or takes it out: at once on screen, then with the
// account, the screen put back if Douyin did not take it.
func (a *app) toggleMusicSaved(m dy.Music) {
	st := a.dyMusicState()
	want := !a.musicSaved(m)
	st.turned[m.ID] = want
	if want {
		if p := a.mine["收藏"]; p != nil && p.music != nil && !slices.ContainsFunc(p.music.items, func(o dy.Music) bool { return o.ID == m.ID }) {
			p.music.items = slices.Insert(p.music.items, 0, m)
			p.find.hits = nil
		}
	}
	local := st.localIndex(m.ID) >= 0
	if !a.signedIn || a.setMusicSaved == nil {
		a.toast = onOff(want, "未登录，音乐已收藏在本机，可在左侧「我的收藏」里听", "已取消收藏音乐")
		a.setLocalMusic(m, want)
		return
	}
	a.toast = onOff(want, "已收藏音乐，可在「我的收藏 › 音乐」里听", "已取消收藏音乐")
	if local && !want {
		a.setLocalMusic(m, false)
		if !m.Collected { // the account never had it
			return
		}
	}
	if !st.busy[m.ID] {
		a.sendMusicSaved(m, !want)
	}
}

// sendMusicSaved sends what the screen shows of m; had is what Douyin has till
// it takes it.
func (a *app) sendMusicSaved(m dy.Music, had bool) {
	st, turned, send := a.dyMusicState(), a.dyMusic.turned, a.setMusicSaved
	want := turned[m.ID]
	st.busy[m.ID] = true
	go func() {
		err := send(m.ID, want)
		a.post(func() {
			delete(st.busy, m.ID)
			switch {
			case err != nil:
				turned[m.ID] = had
				if want {
					a.toast = "收藏音乐没成功：" + err.Error()
				} else {
					a.toast = "取消收藏音乐没成功：" + err.Error()
				}
				if errors.Is(err, dy.ErrNeedLogin) {
					a.recheckLogin("收藏音乐")
				}
			case turned[m.ID] != want: // pressed again meanwhile
				a.sendMusicSaved(m, want)
			}
		})
	}()
}

// forgetMusicAccount drops what was the account's, as it signs out.
func (a *app) forgetMusicAccount() {
	a.stopDyMusic(false)
	st := a.dyMusicState()
	st.turned, st.busy = map[string]bool{}, map[string]bool{}
}

// playDyMusic plays m alone: s's, the video playing, or one of p's list.
func (a *app) playDyMusic(m dy.Music, s *slot, p *page) {
	open := a.openMusicTrack
	if open == nil {
		return
	}
	if len(m.URLs) == 0 {
		a.toast = "这首音乐已下架或没有版权，听不了"
		return
	}
	a.stopDyMusic(false)
	resume := s != nil && !a.paused
	if resume {
		a.flipPlayback()
	}
	ctx, cancel := context.WithCancel(context.Background())
	pl := &dyMusicPlayer{music: m, slot: s, page: p, resume: resume, cancel: cancel, done: make(chan struct{})}
	a.dyMusic.now = pl
	go func() {
		var audio xmAudioPlayer
		var err error
		for _, u := range m.URLs {
			wait, stop := context.WithTimeout(ctx, dyMusicOpenWait)
			audio, err = open(wait, u, media.StreamOptions{Headers: videoHeaders})
			stop()
			if err == nil || ctx.Err() != nil {
				break
			}
		}
		a.post(func() {
			if a.dyMusic.now != pl {
				if audio != nil {
					audio.Close()
				}
				return
			}
			if err != nil {
				log.Printf("douyin: music %s: %v", m.ID, err)
				a.stopDyMusic(true)
				a.toast = "音乐没加载出来，请稍后再试"
				return
			}
			pl.audio = audio
			audio.SetLoudnessNorm(loudnessNormNow.Load())
			a.applyDyMusicVolume()
			if !pl.paused {
				audio.Play()
			}
			go a.watchDyMusic(pl)
		})
	}()
}

// watchDyMusic waits for pl's end. The view does not: it is not drawn while
// the window is hidden, where a list plays on. AVPlayer may stick some 0.1 s
// before a VBR MP3's end and say so seconds later or never (3 of 6 of Douyin's
// after a seek, 2026-12-24): stuck there is the end too.
func (a *app) watchDyMusic(pl *dyMusicPlayer) {
	t := time.NewTicker(dyMusicEndTick)
	defer t.Stop()
	last, moved := time.Duration(-1), time.Now()
	for {
		select {
		case <-pl.done:
			return
		case <-t.C:
		}
		at, dur := pl.audio.Position(), pl.audio.Duration()
		if at != last || !pl.audio.Playing() {
			last, moved = at, time.Now()
		}
		stuck := dur > 0 && at >= dur-time.Second && time.Since(moved) >= dyMusicEndStall
		err := pl.audio.Err()
		if err == nil && !stuck && !pl.audio.Ended() {
			continue
		}
		a.post(func() {
			switch {
			case a.dyMusic.now != pl:
			case err != nil:
				log.Printf("douyin: music %s stopped: %v", pl.music.ID, err)
				a.stopDyMusic(true)
				a.toast = "音乐播放中断了，请重新播放"
			case a.dyMusic.loop:
				pl.audio.Seek(0)
				if !pl.paused {
					pl.audio.Play()
				}
				go a.watchDyMusic(pl)
			case pl.page == nil || !a.stepDyMusic(1):
				a.stopDyMusic(true)
			}
		})
		return
	}
}

func (a *app) applyDyMusicVolume() {
	if pl := a.dyMusic.now; pl != nil && pl.audio != nil {
		v := volumeNow.Load()
		pl.audio.SetMuted(v == 0)
		pl.audio.SetVolume(v)
	}
}

// stopDyMusic ends the music; with resume, the video it paused plays on.
func (a *app) stopDyMusic(resume bool) {
	pl := a.dyMusic.now
	if pl == nil {
		return
	}
	a.dyMusic.now = nil
	pl.cancel()
	close(pl.done)
	if pl.audio != nil {
		pl.audio.Close()
	}
	if resume && pl.resume && a.paused && a.shownVideo() == pl.slot {
		a.flipPlayback()
	}
}

// dyMusicSounds reports whether music plays, or will once open.
func (a *app) dyMusicSounds() bool { return a.dyMusic.now != nil && !a.dyMusic.now.paused }

func (a *app) toggleDyMusic() {
	pl := a.dyMusic.now
	if pl == nil {
		return
	}
	pl.paused = !pl.paused
	switch {
	case pl.audio == nil:
	case pl.paused:
		pl.audio.Pause()
	default:
		pl.audio.Play()
	}
}

// dyMusicLoopButton turns 单曲循环 on and off, for a list's music and a video's.
func (a *app) dyMusicLoopButton(b ui.Element) {
	b.Role(ui.RoleSwitch).Checked(a.dyMusic.loop)
	if b.Clicked() {
		a.dyMusic.loop = !a.dyMusic.loop
		off := "顺序播放：播完接着放下一首"
		if pl := a.dyMusic.now; pl != nil && pl.page == nil {
			off = "已关闭单曲循环，播完这一遍就停"
		}
		a.toast = onOff(a.dyMusic.loop, "单曲循环：播完重新播放这一首", off)
	}
}

// stepDyMusic plays the next music of the list that can play, d ways on.
func (a *app) stepDyMusic(d int) bool {
	pl := a.dyMusic.now
	if pl == nil || pl.page == nil || pl.page.music == nil {
		return false
	}
	items := pl.page.music.items
	i := slices.IndexFunc(items, func(m dy.Music) bool { return m.ID == pl.music.ID })
	if i < 0 {
		return false
	}
	for i += d; i >= 0 && i < len(items); i += d {
		if len(items[i].URLs) > 0 {
			if i >= len(items)-3 {
				a.moreMusic(pl.page)
			}
			a.playDyMusic(items[i], nil, pl.page)
			return true
		}
	}
	return false
}

// checkDyMusic ends the music once what it belongs to is off the screen, or
// its video plays.
func (a *app) checkDyMusic() {
	pl := a.dyMusic.now
	if pl == nil {
		return
	}
	if pl.slot != nil && a.mode == modeDouyin && a.shownVideo() == pl.slot && a.paused ||
		pl.page != nil && a.mode == modeDouyin && len(a.pages) > 0 && a.cur() == pl.page && pl.page.music != nil && !pl.page.playing {
		return
	}
	a.stopDyMusic(false)
}

// dyMusicSession is the music for the system's media keys.
func (a *app) dyMusicSession() (mediaSession, bool) {
	pl := a.dyMusic.now
	if pl == nil {
		return mediaSession{}, false
	}
	ms := mediaSession{title: pl.music.Title, artist: pl.music.Author, album: "抖音音乐", rate: 1, dur: pl.music.Duration, playing: !pl.paused, toggle: a.toggleDyMusic}
	if pl.audio != nil {
		ms.at, ms.dur, ms.seek = pl.audio.Position(), cmp.Or(pl.audio.Duration(), ms.dur), pl.audio.Seek
	}
	if pl.page != nil {
		ms.step, ms.canPrev, ms.canNext = func(d int) { a.stepDyMusic(d) }, true, true
	}
	return ms, true
}

// musicChip names s's music at the bottom right of the picture: a press hears
// it alone, the star saves it. It hides with the caption, and in 清屏.
func (a *app) musicChip(c *ui.Context, s *slot, hovered *bool) {
	m := s.v.Music
	pl := a.dyMusic.now
	playing := pl != nil && pl.slot == s
	text := musicLine(m)
	ui.Row(c.Key("music")).Height(30).Padding(0, 3, 0, 10).Gap(2).Radius(8).AlignItems(ui.Center).
		Shrink(1).MinWidth(0).MaxWidth(320).Background(ui.RGBA(255, 255, 255, 0.14)).Children(func() {
		b := ui.ButtonBase(c.Key("music-play")).Height(30).Gap(6).AlignItems(ui.Center).Shrink(1).MinWidth(0).FocusRing(false).
			Label(tl(onOff(playing, "停止听配乐", "听配乐"))).Tooltip(rawStr(text))
		b.Children(func() {
			color := onOff(playing, vid.accent, white)
			ui.Icon(c, onOff(playing, iconPause, iconMusic)).Size(14, 14).TextColor(color).Shrink(0)
			ui.Text(c, rawStr(text)).FontSize(12.5).FontWeight(500).TextColor(color).SingleLine().Shrink(1).MinWidth(0)
		})
		saved := a.musicSaved(m)
		star := iconButton(c.Key("music-save"), iconStar, 12, onOff(saved, starColor, white), onOff(saved, "取消收藏音乐", "收藏音乐"))
		*hovered = *hovered || b.Hovered() || star.Hovered()
		if playing {
			loop := iconButton(c.Key("music-loop"), iconRepeatOne, 13, onOff(a.dyMusic.loop, vid.accent, white), "单曲循环")
			*hovered = *hovered || loop.Hovered()
			a.dyMusicLoopButton(loop)
		}
		switch {
		case star.Clicked():
			a.toggleMusicSaved(m)
		case b.Clicked() && playing:
			a.stopDyMusic(true)
		case b.Clicked():
			a.playDyMusic(m, s, nil)
		}
	})
}

// musicLine is m's name, with who made it where the name does not say.
func musicLine(m dy.Music) string {
	title := firstNonEmptyStr(m.Title, "视频原声")
	if m.Author == "" || strings.Contains(title, m.Author) {
		return title
	}
	return title + " · " + m.Author
}

// newDyMusicList lists the music saved: this computer's first, then the account's.
func (a *app) newDyMusicList() *dyMusicList {
	l := &dyMusicList{items: slices.Clone(a.dyMusicState().local)}
	if a.signedIn && a.c != nil {
		l.next = a.c.CollectedMusic()
	} else {
		l.done = true
	}
	return l
}

func (a *app) moreMusic(p *page) {
	l := p.music
	if l == nil || l.fetching || l.done || l.next == nil {
		return
	}
	l.fetching, l.msg = true, ""
	go func() {
		ms, err := l.next()
		a.post(func() {
			l.fetching = false
			if err != nil {
				l.msg = err.Error()
				if errors.Is(err, dy.ErrNeedLogin) {
					a.recheckLogin("读取收藏的音乐")
				}
				return
			}
			l.done = len(ms) == 0
			for _, m := range ms {
				if i := slices.IndexFunc(l.items, func(o dy.Music) bool { return o.ID == m.ID }); i >= 0 {
					l.items[i] = m // the account's addresses are the newer
				} else {
					l.items = append(l.items, m)
				}
			}
		})
	}()
}

// openLocalMusic shows a visitor what they saved on this computer: 我的收藏
// itself needs the account.
func (a *app) openLocalMusic() {
	if p := a.cur(); p.music != nil {
		p.music = a.newDyMusicList()
		return
	}
	a.open(&page{title: "本机收藏的音乐", grid: true, done: true, music: a.newDyMusicList()})
}

func (a *app) dyMusicPage(c *ui.Context, p *page) {
	l := p.music
	if len(l.items) == 0 && l.msg == "" {
		a.moreMusic(p)
	}
	ui.Column(c.Key("dy-music")).Grow(1).MinWidth(0).Children(func() {
		n := p.find.count(len(l.items))
		a.registerBackToTopList(&l.list)
		ui.List(c.Key("dy-music-list"), &l.list, n+1, func(i int) {
			if i < n {
				a.dyMusicRow(c, p, l.items[p.find.index(i)])
				return
			}
			if p.find.hits == nil && l.msg == "" {
				a.moreMusic(p)
			}
			text := ""
			switch {
			case l.msg != "":
				text = l.msg
			case l.fetching:
				text = "载入中…"
			case n == 0 && p.find.hits != nil:
				text = "已加载的内容中没有匹配结果"
			case n == 0 && l.done:
				text = "还没有收藏的音乐，刷视频时点右下角音乐名旁的星标就能收藏"
			case !a.signedIn:
				text = "登录后还能听账号里收藏的音乐"
			case l.done:
				text = "没有更多了"
			}
			ui.Row(c.Key("dy-music-foot")).Padding(20, 0, 28, 0).Gap(10).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				if text != "" {
					ui.Text(c, tl(text)).FontSize(12.5).TextColor(pal.faint)
				}
				if l.msg != "" && ui.Button(c.Key("retry"), tl("重试")).Clicked() {
					a.moreMusic(p)
				}
				if !a.signedIn && ui.Button(c.Key("login"), tl("登录")).Clicked() {
					a.openActiveLogin()
				}
			})
		}).Grow(1).Padding(4, 0, 0, 0)
		if pl := a.dyMusic.now; pl != nil && pl.page == p {
			a.dyMusicBar(c, pl)
		}
	})
}

func (a *app) dyMusicRow(c *ui.Context, p *page, m dy.Music) {
	pl := a.dyMusic.now
	current := pl != nil && pl.page == p && pl.music.ID == m.ID
	ui.Row(c.Key("music:"+m.ID)).Height(60).Margin(0, barGutter, 2, 24).Radius(10).Gap(8).PaddingEnd(8).AlignItems(ui.Center).
		Background(onOff(current, pal.accent.Alpha(0.10), ui.Transparent)).Children(func() {
		title := firstNonEmptyStr(m.Title, "视频原声")
		b := ui.ButtonBase(c.Key("play")).Grow(1).Shrink(1).MinWidth(0).Height(60).Padding(0, 10).Gap(12).Radius(10).
			AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).Label(rawStr(title))
		if b.Hovered() {
			b.Background(pal.hover)
		}
		if len(m.URLs) == 0 {
			b.Opacity(0.5)
		}
		b.Children(func() {
			a.musicCover(c, m, 44, current && !pl.paused, b.Hovered())
			ui.Column(c).Gap(4).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				ui.Text(c, rawStr(title)).FontSize(14).FontWeight(boldWeight(600)).TextColor(onOff(current, pal.accent, pal.strong)).SingleLine()
				ui.Text(c, rawStr(onOff(len(m.URLs) == 0, tl("已下架"), rawStr(m.Author)))).FontSize(12).TextColor(pal.muted).SingleLine()
			})
			if m.Duration > 0 {
				ui.Text(c, rawStr(clock(m.Duration))).FontSize(12).TextColor(pal.faint).SingleLine().Shrink(0)
			}
		})
		if b.Clicked() {
			if current {
				a.toggleDyMusic()
			} else {
				a.playDyMusic(m, nil, p)
			}
		}
		saved := a.musicSaved(m)
		if iconButton(c.Key("save"), iconStar, 15, onOff(saved, starColor, pal.faint), onOff(saved, "取消收藏音乐", "收藏音乐")).Clicked() {
			a.toggleMusicSaved(m)
		}
	})
}

func (a *app) musicCover(c *ui.Context, m dy.Music, size float32, playing, hovered bool) {
	ui.Box(c).Size(size, size).Radius(8).Clip().Shrink(0).Center().Background(pal.press).Children(func() {
		bmp := a.img.getSized(m.Cover, avatarEdge)
		if bmp != nil {
			ui.Image(c, bmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(ui.Cover)
		}
		if playing || hovered {
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Center().Background(ui.RGBA(0, 0, 0, 0.45)).Children(func() {
				ui.Icon(c, onOff(playing, iconPause, iconPlay)).Size(16, 16).TextColor(white)
			})
		} else if bmp == nil {
			ui.Icon(c, iconMusic).Size(18, 18).TextColor(pal.muted)
		}
	})
}

// dyMusicBar is under the list while one of it plays: what plays, how far, and
// the one before and after.
func (a *app) dyMusicBar(c *ui.Context, pl *dyMusicPlayer) {
	at, dur := time.Duration(0), pl.music.Duration
	if pl.audio != nil {
		at, dur = pl.audio.Position(), cmp.Or(pl.audio.Duration(), dur)
		if !pl.paused {
			c.After(500 * time.Millisecond)
		}
	}
	ui.Row(c.Key("dy-music-bar")).Height(68).Margin(0, barGutter, 12, 24).PaddingX(14).Gap(12).Radius(12).AlignItems(ui.Center).
		Background(pal.pillBg).Border(1, pal.pillBorder).Children(func() {
		a.musicCover(c, pl.music, 44, false, false)
		ui.Column(c).Gap(3).Width(190).Shrink(1).MinWidth(0).Children(func() {
			ui.Text(c, rawStr(firstNonEmptyStr(pl.music.Title, "视频原声"))).FontSize(13.5).FontWeight(boldWeight(600)).TextColor(pal.strong).SingleLine()
			ui.Text(c, rawStr(pl.music.Author)).FontSize(12).TextColor(pal.muted).SingleLine()
		})
		if iconButton(c.Key("prev"), iconBack, 16, pal.text, "上一首").Clicked() && !a.stepDyMusic(-1) {
			a.toast = "已经是第一首"
		}
		if iconButton(c.Key("toggle"), onOff(pl.paused, iconPlay, iconPause), 18, pal.strong, onOff(pl.paused, "继续播放音乐", "暂停音乐")).Clicked() {
			a.toggleDyMusic()
		}
		if iconButton(c.Key("next"), iconNext, 16, pal.text, "下一首").Clicked() && !a.stepDyMusic(1) {
			a.toast = "已经是最后一首"
		}
		mode := ui.ButtonBase(c.Key("loop")).Height(30).PaddingX(8).Gap(5).Radius(15).AlignItems(ui.Center).Shrink(0).FocusRing(false).Label(tl("单曲循环"))
		if mode.Hovered() {
			mode.Background(pal.hover)
		}
		mode.Children(func() {
			color := onOff(a.dyMusic.loop, pal.accent, pal.text)
			ui.Icon(c, onOff(a.dyMusic.loop, iconRepeatOne, iconTrackList)).Size(15, 15).TextColor(color).Shrink(0)
			ui.Text(c, tl(onOff(a.dyMusic.loop, "单曲循环", "顺序播放"))).FontSize(12).TextColor(color).SingleLine()
		})
		a.dyMusicLoopButton(mode)
		ui.Text(c, rawStr(clock(at))).FontSize(12).TextColor(pal.muted).SingleLine().Shrink(0)
		if dur > 0 {
			pos := min(at, dur).Seconds()
			if musicSlider(c, &pos, dur.Seconds()) && pl.audio != nil {
				pl.audio.Seek(time.Duration(pos * float64(time.Second)))
			}
		} else {
			ui.Box(c).Grow(1)
		}
		ui.Text(c, tl(onOff(pl.audio == nil, "载入中…", clock(dur)))).FontSize(12).TextColor(pal.muted).SingleLine().Shrink(0)
		if iconButton(c.Key("close"), iconClose, 13, pal.muted, "停止播放音乐").Clicked() {
			a.stopDyMusic(false)
		}
	})
}

func musicSlider(c *ui.Context, v *float64, dur float64) bool {
	const knob, track = 12, 4
	sl := ui.SliderBase(c.Key("progress"), v, 0, dur).Grow(1).MinWidth(60).Height(knob + 8).PaddingX(knob / 2).Step(1).
		FocusRing(false).Label(tl("音乐进度"))
	f, rail, played := float32(*v/dur), pal.press, pal.accent
	sl.Draw(func(p *ui.Painter, r ui.Rect) {
		left, right := r.X+knob/2, r.X+r.W-knob/2
		y, x := r.Y+(r.H-track)/2, left+(right-left)*f
		p.Fill(ui.Rect{X: left, Y: y, W: right - left, H: track}, rail, track/2)
		p.Fill(ui.Rect{X: left, Y: y, W: x - left, H: track}, played, track/2)
		p.Fill(ui.Rect{X: x - knob/2, Y: r.Y + (r.H-knob)/2, W: knob, H: knob}, played, knob/2)
	})
	return sl.Changed()
}
