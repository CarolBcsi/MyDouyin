package webclient_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// playerDOM opens a three-episode drama in the real static/player.js on a
// minimal DOM and fetch.
const playerDOM = `
const flat = c => c.flatMap(x => x == null || x === false ? [] : [typeof x === 'object' ? x : { text: String(x) }])
class Elem {
  constructor(tag) {
    Object.assign(this, { tag, attrs: {}, listeners: {}, children: [], hidden: false, textContent: '', style: {}, className: '' })
    const classes = new Set()
    this.classList = { toggle: (c, on) => { on ? classes.add(c) : classes.delete(c) }, add: c => classes.add(c), remove: c => classes.delete(c), contains: c => classes.has(c) }
  }
  addEventListener(type, fn, opts) { (this.listeners[type] ||= []).push({ fn, signal: opts?.signal }) }
  emit(type, event) { for (const l of [...(this.listeners[type] || [])]) if (!l.signal?.aborted) l.fn({ target: this, ...event }) }
  setAttribute(k, v) { this.attrs[k] = v; if (k === 'class') this.className = v; if (k === 'checked') this.checked = true }
  removeAttribute(k) { delete this.attrs[k] }
  append(...c) { this.children.push(...flat(c)) }
  replaceChildren(...c) { this.children = flat(c) }
  contains(node) { return holds(this, node) }
  get lastChild() { return this.children.at(-1) }
  async requestFullscreen() { full = this; exits.length = 0 }
  querySelector(sel) {
    for (const c of this.children) {
      if (!(c instanceof Elem)) continue
      if (sel.startsWith('.') ? c.className.split(' ').includes(sel.slice(1)) : c.tag === sel) return c
      const found = c.querySelector(sel)
      if (found) return found
    }
    return null
  }
}
class Media extends Elem {
  paused = true; volume = 1; muted = false; playbackRate = 1; defaultPlaybackRate = 1
  readyState = 0; currentTime = 0; duration = NaN; src = ''; played = { length: 0 }; videoWidth = 0
  canPlayType() { return '' }
  play() { this.paused = false; return Promise.resolve() }
  pause() { this.paused = true }
  load() {}
}
// As a browser does, full screen ends once its element is out of the page.
let full = null
const exits = []
const holds = (node, target) => node === target || (node.children || []).some(c => holds(c, target))
const inFull = () => { if (full && !holds(root, full)) full = null; return !!full }
const store = new Map()
globalThis.localStorage = { getItem: k => store.get(k) ?? null, setItem: (k, v) => store.set(k, String(v)) }
const toastNode = new Elem('div'), keys = []
globalThis.document = {
  createElement: tag => tag === 'video' || tag === 'audio' ? new Media(tag) : new Elem(tag),
  querySelector: () => toastNode, hidden: false,
  addEventListener(type, fn, opts) { if (type.startsWith('key')) keys.push({ type, fn, signal: opts?.signal }) },
  get fullscreenElement() { return inFull() ? full : null },
  exitFullscreen: async () => { exits.push(full.tag); full = null },
}
globalThis.matchMedia = () => ({ matches: true }) // a touch screen
globalThis.location = { hash: '', href: 'http://nas/' }
const pushed = []
globalThis.history = { state: null, pushState(state, _, url) { this.state = state; pushed.push(url) } }
globalThis.PopStateEvent = class extends Event { constructor(type, init) { super(type); this.state = init?.state } }
const popped = []
globalThis.dispatchEvent = e => popped.push(e.state?.item?.id)

const episodes = [0, 1, 2].map(index => ({ index, id: 'e' + index, title: '第' + (index + 1) + '集' }))
const plays = [], released = [], streams = {}, read = []
let refuse = false, hold = null, details = 0
globalThis.fetch = async (path, { method = 'GET', body, headers } = {}) => {
  if (path.startsWith('http://nas/media/')) {
    read.push([path.slice(17), headers.Range, headers['X-Play-Ahead'] && 'kept'].filter(Boolean).join(' '))
    return { ok: true, text: async () => streams[path.slice(10)], arrayBuffer: async () => {} }
  }
  let data = {}
  if (method === 'DELETE') released.push(path.split('/').at(-1))
  if (path.includes('/detail?')) details++
  if (path.includes('/detail?')) data = { card: { id: new URL(path, location.href).searchParams.get('id'), title: '剧' }, routes: [{ id: 'r', episodes }], resumeRouteId: 'r', resumeEpisodeIndex: 0 }
  else if (path === '/api/v1/play' && method === 'POST') {
    const req = JSON.parse(body)
    await hold
    if (refuse) return { ok: false, status: 502, headers: { get: () => null }, json: async () => ({ error: { message: '没有可用的播放流地址' } }) }
    const season = req.id === 'drama' ? '' : req.id + '-'
    plays.push(season + req.episodeIndex + ':' + req.episodeId)
    data = {
      sessionId: 's' + plays.length, source: req.source, id: req.id, title: '剧', episodes, currentEpisodeIndex: req.episodeIndex,
      streamUrl: '/media/' + season + 'ep' + req.episodeIndex + '.mp4', streamType: 'progressive', durationSec: 60,
      nextCard: !season && req.episodeIndex === 2 ? { source: 'hongguo', id: 'season2', episode: 1 } : undefined,
    }
  }
  return { ok: true, status: path.startsWith('/api/v1/play/') ? 204 : 200, headers: { get: () => null }, json: async () => data }
}
const settle = (ms = 5) => new Promise(r => setTimeout(r, ms))
const safari = process.argv[2]
if (safari) { // before 16.4, or an iPhone, whose <video> alone goes full screen
  delete Elem.prototype.requestFullscreen
  for (const name of ['fullscreenElement', 'exitFullscreen']) delete document[name]
  if (safari === 'prefixed') {
    const change = target => queueMicrotask(() => target.emit('webkitfullscreenchange'))
    Elem.prototype.webkitRequestFullscreen = function () { full = this; exits.length = 0; change(this) }
    document.webkitFullscreenEnabled = true
    Object.defineProperty(document, 'webkitFullscreenElement', { get: () => inFull() ? full : null })
    document.webkitExitFullscreen = () => { const was = full; exits.push(was.tag); full = null; change(was) }
  }
}
const { openItem } = await import('./player.js')
const root = new Elem('main')
const page = new AbortController()
await openItem(root, { source: 'hongguo', id: 'drama', title: '剧' }, page.signal)
await settle()

const find = (node, pred) => {
  for (const c of node.children || []) {
    if (pred(c)) return c
    const f = find(c, pred)
    if (f) return f
  }
}
const video = () => find(root, c => c.tag === 'video')
const speed = () => find(root, c => c.tag === 'select')
const auto = () => find(root, c => c.tag === 'input' && c.attrs.type === 'checkbox')
const press = name => find(root, c => c.tag === 'button' && (c.textContent || c.children[0]?.text) === name).emit('click')
`

// playerHarness plays the drama as a viewer would, and prints what each
// <video> the page built was given and what the page saved.
const playerHarness = playerDOM + `
const state = v => ({ src: v.src, rate: v.playbackRate, defaultRate: v.defaultPlaybackRate, volume: v.volume, muted: v.muted })
const out = { steps: [] }
const step = name => out.steps.push({ name, ...state(video()), autoNext: !!auto().checked, plays: plays.length, fullscreen: inFull() })

step('first episode with nothing saved')
speed().value = '1.5'; speed().emit('change')
const v0 = video()
full = v0
v0.readyState = 4; v0.volume = 0.3; v0.emit('volumechange')
v0.paused = true; v0.emit('ended')
out.keptWhileLoading = inFull() && v0.src === '/media/ep0.mp4'
await settle()
step('ended plays episode 2 at the saved speed and volume')
const v1 = video()
v1.playbackRate = 1; v1.readyState = 0; v1.emit('ratechange')
v1.emit('loadedmetadata')
step('a load resetting the speed is undone')
v1.readyState = 4; v1.muted = true; v1.emit('volumechange')
v1.duration = Infinity; v1.currentTime = 59.5; v1.emit('waiting')
await settle()
step('the transcode stalling at its end plays episode 3 muted')
const v2 = video()
auto().checked = false; auto().emit('change')
v2.emit('ended')
await settle()
step('auto-next off stays put')
auto().checked = true; auto().emit('change')
v2.emit('play'); v2.emit('ended')
await settle()
step('the last episode plays on into the next season')
const alert = () => find(root, c => c.attrs?.role === 'alert')?.children[0]?.text
refuse = true
press('第1集')
await settle()
out.videoExits = [...exits]
out.videoAlert = alert()
// The 全屏 button puts the stage in full screen, message and all.
refuse = false
press('重试')
await settle()
press('全屏')
await settle()
out.nativeButton = video().attrs.controlslist
video().emit('play'); video().emit('ended')
await settle()
step('ended plays the next with the stage in full screen')
refuse = true
press('第1集')
await settle()
out.stage = inFull() && holds(full, video()) && full !== video()
out.stageExits = [...exits]
out.stageAlert = alert()
out.pushed = pushed
out.popped = popped
out.saved = JSON.parse(localStorage.getItem('player-prefs'))
out.playRequests = plays
const { loadPrefs } = await import('./playback.js')
localStorage.setItem('player-prefs', '{broken')
out.broken = loadPrefs()
localStorage.setItem('player-prefs', JSON.stringify({ rate: 99, volume: -2, muted: 'yes', autoNext: 0 }))
out.outOfRange = loadPrefs()
console.log(JSON.stringify(out))
process.exit(0)
`

type playerStep struct {
	Name        string  `json:"name"`
	Src         string  `json:"src"`
	Rate        float64 `json:"rate"`
	DefaultRate float64 `json:"defaultRate"`
	Volume      float64 `json:"volume"`
	Muted       bool    `json:"muted"`
	AutoNext    bool    `json:"autoNext"`
	Plays       int     `json:"plays"`
	Fullscreen  bool    `json:"fullscreen"`
}

type playerPrefs struct {
	Rate     float64 `json:"rate"`
	Volume   float64 `json:"volume"`
	Muted    bool    `json:"muted"`
	AutoNext bool    `json:"autoNext"`
}

// runPlayer runs harness, on the scripts of the page, and returns what it prints.
func runPlayer(t *testing.T, harness string, args ...string) []byte {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	dir := t.TempDir()
	for _, name := range []string{"player.js", "media.js", "ui.js", "reader.js", "playback.js", "comic.js"} {
		b, err := os.ReadFile(filepath.Join("static", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, b := range map[string]string{"package.json": `{"type":"module"}`, "harness.js": harness} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.CommandContext(t.Context(), node, append([]string{"harness.js"}, args...)...)
	cmd.Dir = dir
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, raw)
	}
	return raw
}

// #944 and #1079: an episode that ends plays the next, at the speed and
// volume the viewer last chose. #1483: it does so in full screen, into the next
// season too. Only an episode that cannot play leaves it, to show why, and not
// where the stage is what fills the screen.
func TestPlayerAutoNextKeepsSpeedAndVolume(t *testing.T) {
	raw := runPlayer(t, playerHarness)
	var got struct {
		Steps        []playerStep
		Pushed       []string
		Popped       []string
		Saved        playerPrefs
		PlayRequests []string
		Broken       playerPrefs
		OutOfRange   playerPrefs

		KeptWhileLoading       bool
		VideoExits, StageExits []string
		VideoAlert, StageAlert string
		NativeButton           string
		Stage                  bool
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}
	want := []playerStep{
		{"first episode with nothing saved", "/media/ep0.mp4", 1, 1, 1, false, true, 1, false},
		{"ended plays episode 2 at the saved speed and volume", "/media/ep1.mp4", 1.5, 1.5, 0.3, false, true, 2, true},
		{"a load resetting the speed is undone", "/media/ep1.mp4", 1.5, 1.5, 0.3, false, true, 2, true},
		{"the transcode stalling at its end plays episode 3 muted", "/media/ep2.mp4", 1.5, 1.5, 0.3, true, true, 3, true},
		{"auto-next off stays put", "/media/ep2.mp4", 1.5, 1.5, 0.3, true, false, 3, true},
		{"the last episode plays on into the next season", "/media/season2-ep0.mp4", 1.5, 1.5, 0.3, true, true, 4, true},
		{"ended plays the next with the stage in full screen", "/media/season2-ep1.mp4", 1.5, 1.5, 0.3, true, true, 6, true},
	}
	if !reflect.DeepEqual(got.Steps, want) {
		t.Fatalf("steps:\n got  %+v\n want %+v", got.Steps, want)
	}
	if !reflect.DeepEqual(got.PlayRequests, []string{"0:e0", "1:e1", "2:e2", "season2-0:e0", "season2-0:e0", "season2-1:e1"}) {
		t.Fatalf("play requests = %v", got.PlayRequests)
	}
	if !got.KeptWhileLoading {
		t.Error("the ended episode's last frame did not stay in full screen while the next loaded")
	}
	// The message is outside a <video> in full screen, and inside the stage.
	const refused = "没有可用的播放流地址"
	if strings.Join(got.VideoExits, ",") != "video" || got.VideoAlert != refused {
		t.Errorf("an episode that cannot play: left full screen of %v, showed %q", got.VideoExits, got.VideoAlert)
	}
	if !got.Stage || len(got.StageExits) != 0 || got.StageAlert != refused || got.NativeButton != "nofullscreen" {
		t.Errorf("the stage in full screen: still %v, left %v, showed %q, controlslist %q", got.Stage, got.StageExits, got.StageAlert, got.NativeButton)
	}
	// The last episode ends into core's next card, another drama, on the same page.
	if strings.Join(got.Pushed, ",") != "#item?mode=hongguo&id=season2" || len(got.Popped) != 0 {
		t.Fatalf("next card: pushed %v, popped %v", got.Pushed, got.Popped)
	}
	if want := (playerPrefs{Rate: 1.5, Volume: 0.3, Muted: true, AutoNext: true}); got.Saved != want {
		t.Fatalf("saved = %+v, want %+v", got.Saved, want)
	}
	defaults := playerPrefs{Rate: 1, Volume: 1, AutoNext: true}
	if got.Broken != defaults {
		t.Fatalf("broken prefs = %+v, want %+v", got.Broken, defaults)
	}
	if want := (playerPrefs{Rate: 1, Volume: 0, AutoNext: true}); got.OutOfRange != want {
		t.Fatalf("out-of-range prefs = %+v, want %+v", got.OutOfRange, want)
	}
}

// #1483: Safari's full screen, prefixed until 16.4, takes the stage too, on a
// touch screen as well, and keeps it into the next episode. An iPhone has none
// for it, and keeps the button of its own player.
func TestPlayerFullScreenInSafari(t *testing.T) {
	const harness = playerDOM + `
const button = () => find(root, c => c.attrs?.class === 'stage-full')
const out = { button: !!button(), native: video().attrs.controlslist || '' }
if (out.button) {
  press('全屏')
  await settle()
  const stage = full
  out.stage = stage !== video() && holds(stage, video()) && stage.classList.contains('full')
  video().emit('play'); video().emit('ended')
  await settle()
  out.kept = full === stage && video().src === '/media/ep1.mp4'
  press('退出全屏')
  await settle()
  out.left = !inFull() && !stage.classList.contains('full') && button().textContent === '全屏'
}
console.log(JSON.stringify(out))
process.exit(0)
`
	for browser, want := range map[string]string{
		"prefixed": `{"button":true,"native":"nofullscreen","stage":true,"kept":true,"left":true}`,
		"iphone":   `{"button":false,"native":""}`,
	} {
		if got := strings.TrimSpace(string(runPlayer(t, harness, browser))); got != want {
			t.Errorf("%s:\n got  %s\n want %s", browser, got, want)
		}
	}
}

// #1483: the next episode is asked for as one plays its last minute, once,
// and plays without another request. What was asked for goes when another
// episode is chosen, the page is left, or it is too old, and is asked for again
// when its address fails.
func TestPlayerAsksForNextEpisodeAhead(t *testing.T) {
	const harness = playerDOM + `
const out = []
const note = name => out.push([name, video().src, plays.join(' '), released.join(' ')].join(' | '))
const at = sec => { const v = video(); v.paused = false; v.duration = 200; v.currentTime = sec; v.emit('timeupdate') }
const end = async () => { video().emit('play'); video().emit('ended'); await settle() }
at(139); await settle()
note('halfway')
at(141); at(142); at(150); await settle()
note('near the end')
await end()
note('ended')
video().emit('playing')
at(145); await settle()
press('第1集'); await settle()
note('chose another')
at(145); await settle()
const now = Date.now
Date.now = () => now() + 6 * 60 * 1000
await end()
Date.now = now
note('too old')
at(145); await settle()
await end()
video().emit('error'); await settle()
note('address failed')
const asked = details
at(145); await settle()
await end()
note('next season ' + (details - asked))
auto().checked = false; auto().emit('change')
at(145); await settle()
note('auto-next off')
auto().checked = true; auto().emit('change')
at(146); await settle()
page.abort(); await settle()
out.push('left | ' + plays.length + ' asked, ' + released.length + ' released')
console.log(JSON.stringify(out))
process.exit(0)
`
	var got []string
	if raw := runPlayer(t, harness); json.Unmarshal(raw, &got) != nil {
		t.Fatalf("%s", raw)
	}
	want := []string{
		"halfway | /media/ep0.mp4 | 0:e0 | ",
		"near the end | /media/ep0.mp4 | 0:e0 1:e1 | ",
		"ended | /media/ep1.mp4 | 0:e0 1:e1 | s1",
		"chose another | /media/ep0.mp4 | 0:e0 1:e1 2:e2 0:e0 | s1 s2 s3",
		"too old | /media/ep1.mp4 | 0:e0 1:e1 2:e2 0:e0 1:e1 1:e1 | s1 s2 s3 s4 s5",
		"address failed | /media/ep2.mp4 | 0:e0 1:e1 2:e2 0:e0 1:e1 1:e1 2:e2 2:e2 | s1 s2 s3 s4 s5 s6 s7",
		"next season 1 | /media/season2-ep0.mp4 | 0:e0 1:e1 2:e2 0:e0 1:e1 1:e1 2:e2 2:e2 season2-0:e0 | s1 s2 s3 s4 s5 s6 s7 s8",
		"auto-next off | /media/season2-ep0.mp4 | 0:e0 1:e1 2:e2 0:e0 1:e1 1:e1 2:e2 2:e2 season2-0:e0 | s1 s2 s3 s4 s5 s6 s7 s8",
		"left | 10 asked, 10 released",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// #1483: a turn into the next episode leaves the last frame clean, and says
// that it loads only once that takes long. A choice of the viewer's says so at
// once, and an episode that cannot play does too.
func TestPlayerTurnsToNextEpisodeQuietly(t *testing.T) {
	const harness = playerDOM + `
const says = () => find(root, c => c.attrs?.class === 'play-overlay').children.map(c => c.children?.[0]?.text).filter(Boolean).join()
let open
const slow = () => { hold = new Promise(r => { open = r }) }
const out = []
slow()
video().emit('ended'); await settle(1000)
out.push(says())
await settle(700)
out.push(says())
open(); await settle()
slow()
video().emit('play'); video().emit('ended'); await settle(300)
open(); await settle(1500)
out.push(says() + video().src)
slow()
press('第1集'); await settle()
out.push(says())
open(); await settle()
refuse = true
video().emit('play'); video().emit('ended'); await settle()
out.push(says())
await settle(1700)
out.push(says())
console.log(JSON.stringify(out))
process.exit(0)
`
	var got []string
	if raw := runPlayer(t, harness); json.Unmarshal(raw, &got) != nil {
		t.Fatalf("%s", raw)
	}
	const loading, refused = "正在获取播放地址…", "没有可用的播放流地址,重试"
	if want := []string{"", loading, "点击播放/media/ep2.mp4", loading, refused, refused}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

// #1483: in an iPhone's own full screen the next episode, asked for and its
// start read ahead, is in the <video> before ended is over, with nothing said.
// An address gone bad is asked for again as quietly. Should the system close
// full screen in the turn, the next episode opens it again; one the viewer
// closes stays closed.
func TestPlayerTurnsInSystemFullScreen(t *testing.T) {
	const harness = playerDOM + `
const says = () => find(root, c => c.attrs?.class === 'play-overlay').children.map(c => c.children?.[0]?.text).filter(t => t?.includes('正在')).join()
const v = video(), out = []
let entered = 0
v.webkitEnterFullscreen = () => { entered++; v.webkitDisplayingFullscreen = true }
v.webkitExitFullscreen = () => { out.push('page left full screen'); close() }
const close = () => { v.webkitDisplayingFullscreen = false; v.emit('webkitendfullscreen') }
const near = async () => { v.emit('playing'); v.paused = false; v.duration = 200; v.currentTime = 150; v.emit('timeupdate'); await settle() }
const note = name => out.push([name, v.src, v.paused ? 'paused' : 'playing', says(), entered].join(' | '))
v.webkitDisplayingFullscreen = true
await near()
v.paused = true; v.emit('ended')
note('ended')
v.emit('error'); await settle()
note('bad address, ' + plays.length + ' asked')
close(); v.emit('playing')
note('closed by the system')
await settle(1100)
close(); v.emit('playing')
note('closed by the viewer')
out.push(read.join(', '))
console.log(JSON.stringify(out))
process.exit(0)
`
	var got []string
	if raw := runPlayer(t, harness, "iphone"); json.Unmarshal(raw, &got) != nil {
		t.Fatalf("%s", raw)
	}
	want := []string{
		"ended | /media/ep1.mp4 | playing |  | 0",
		"bad address, 3 asked | /media/ep1.mp4 | playing |  | 0",
		"closed by the system | /media/ep1.mp4 | playing |  | 1",
		"closed by the viewer | /media/ep1.mp4 | playing |  | 1",
		"ep1.mp4 bytes=0-2097151",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// #1483: of an HLS stream, the start read ahead is what Safari's player asks
// for: the playlists, and the head and first segment of picture and sound, by
// the same byte ranges, for the browser to keep.
func TestWarmReadsStartOfHLS(t *testing.T) {
	const harness = playerDOM + `
Object.defineProperty(globalThis, 'navigator', { value: { vendor: 'Apple Computer, Inc.' } })
video().canPlayType = () => 'maybe'
const { warm } = await import('./media.js')
streams['/media/s/master.m3u8'] = ['#EXTM3U',
  '#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="audio",NAME="Audio",DEFAULT=YES,URI="audio.m3u8"',
  '#EXT-X-STREAM-INF:BANDWIDTH=600000,AUDIO="audio"', '/media/s/video.m3u8',
  '#EXT-X-STREAM-INF:BANDWIDTH=900000,AUDIO="audio"', '/media/s/big.m3u8'].join('\n')
for (const name of ['video', 'audio']) {
  streams['/media/s/' + name + '.m3u8'] = ['#EXTM3U', '#EXT-X-MAP:URI="' + name + '.mp4",BYTERANGE="800@0"',
    '#EXTINF:5,', '#EXT-X-BYTERANGE:1000@900', name + '.mp4', '#EXTINF:5,', '#EXT-X-BYTERANGE:1000@1900', name + '.mp4'].join('\n')
}
const go = session => warm(video(), session, new AbortController().signal)
go({ streamUrl: '/media/s/master.m3u8', streamType: 'hls' })
go({ streamUrl: '/media/live.m3u8', streamType: 'hls', isLive: true })
go({ streamUrl: 'https://cdn.example/ep.mp4', streamType: 'progressive' })
await settle()
console.log(JSON.stringify(read.sort()))
process.exit(0)
`
	var got []string
	if raw := runPlayer(t, harness); json.Unmarshal(raw, &got) != nil {
		t.Fatalf("%s", raw)
	}
	want := []string{
		"s/audio.m3u8 kept", "s/audio.mp4 bytes=0-799 kept", "s/audio.mp4 bytes=900-1899 kept",
		"s/master.m3u8 kept",
		"s/video.m3u8 kept", "s/video.mp4 bytes=0-799 kept", "s/video.mp4 bytes=900-1899 kept",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// #1483: the space bar pauses and plays, in the page and with the stage in
// full screen. It is left to a control that has the focus, unless the stage
// covers that, and to the browser with the <video> itself in full screen.
func TestPlayerSpaceKey(t *testing.T) {
	const harness = playerDOM + `
const away = { closest: () => null }, select = new Elem('select')
select.closest = () => select
const space = (target, more) => {
  const taken = []
  for (const type of ['keydown', 'keyup']) {
    for (const k of keys) if (k.type === type && !k.signal?.aborted) k.fn({ key: ' ', target, preventDefault() { taken.push(type) }, stopPropagation() {}, ...more })
  }
  return (video().paused ? 'paused' : 'playing') + (taken.join() === 'keydown,keyup' ? '' : taken.join() || ', left alone')
}
const out = [space(away), space(away), space(away, { repeat: true }), space(select), space(away, { metaKey: true })]
press('全屏'); await settle()
out.push(space(select), space(away))
full = video()
out.push(space(away))
full = null
press('第2集'); await settle()
out.push(space(away))
console.log(JSON.stringify(out))
process.exit(0)
`
	var got []string
	if raw := runPlayer(t, harness); json.Unmarshal(raw, &got) != nil {
		t.Fatalf("%s", raw)
	}
	want := []string{"paused", "playing", "playing", "playing, left alone", "playing, left alone", "paused", "playing", "playing, left alone", "paused"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

// Every embedded script parses: a syntax error in one breaks the whole page.
func TestStaticScriptsParse(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	files, err := filepath.Glob(filepath.Join("static", "*.js"))
	if err != nil || len(files) == 0 {
		t.Fatalf("static scripts: %v %v", files, err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"module"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		copy := filepath.Join(dir, filepath.Base(f))
		if err := os.WriteFile(copy, b, 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.CommandContext(t.Context(), node, "--check", copy).CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", f, err, out)
		}
	}
}
