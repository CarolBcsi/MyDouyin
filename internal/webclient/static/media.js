import { api, button, el, image, toast } from './ui.js'

const isPlaylist = (url, hls) => hls || /\.m3u8(?:$|\?)/i.test(url)
const nativeHls = media => media.canPlayType('application/vnd.apple.mpegurl')
const playsHls = media => nativeHls(media) && navigator.vendor.includes('Apple')

// The hls.js player warm opened on the next episode, until attach takes it.
let standby = null

// attach gives media its stream at once, or returns a promise of that where
// hls.js has yet to open it.
function attach(media, url, hls, signal, fail) {
  if (!isPlaylist(url, hls) || playsHls(media)) {
    media.src = url
    return
  }
  if (standby?.url !== url) return attachHls(media, url, signal, fail)
  const { player } = standby
  standby = null
  play(player, media, signal, fail)
}

function play(player, media, signal, fail) {
  signal.addEventListener('abort', () => player.destroy(), { once: true })
  player.on('hlsError', (_, error) => {
    if (error.fatal) fail('视频流加载失败，请重试或切换线路、画质。')
  })
  player.attachMedia(media)
}

// The full hls.js build handles the alternate audio renditions in core's DASH playlists.
async function attachHls(media, url, signal, fail) {
  unload(media) // the last episode's, until hls.js is in
  const { default: Hls } = await import('./hls.min.mjs')
  if (signal.aborted) return
  if (!Hls.isSupported()) {
    if (!nativeHls(media)) throw new Error('当前浏览器无法播放 HLS，请更新浏览器。')
    media.src = url
    return
  }
  const player = new Hls({ enableWorker: false })
  player.loadSource(url)
  play(player, media, signal, fail)
}

// openStandby has hls.js read the playlists and the first segment of url, for
// attach to take. Once signal aborts, one not taken is closed.
async function openStandby(url, signal) {
  const { default: Hls } = await import('./hls.min.mjs')
  if (signal.aborted || !Hls.isSupported()) return
  const player = new Hls({ enableWorker: false, startFragPrefetch: true })
  const close = () => {
    if (standby?.player !== player) return
    standby = null
    player.destroy()
  }
  standby = { url, player }
  signal.addEventListener('abort', close, { once: true })
  player.on('hlsError', (_, error) => { if (error.fatal) close() })
  player.loadSource(url)
}

// Hongguo serves only HEVC. Edge and Chrome decode HEVC only where the
// graphics hardware does, even with the HEVC Video Extension installed, and
// otherwise play its sound under the cover with no picture (#944).
const hevc = /^(hvc1|hev1|hevc|h\.?265|bytevc1)\b/i
const hevcMP4 = 'video/mp4; codecs="hvc1.1.6.L93.B0"'

function canDecode(video, codec) {
  return !hevc.test(codec) || video.canPlayType(hevcMP4) !== '' || !!globalThis.MediaSource?.isTypeSupported(hevcMP4)
}

// The gateway's H.264 transcode, from /session: 'auto' when the browser shows
// no HEVC picture, 'force' for every HEVC stream, 'off', or 'no-ffmpeg'.
let transcode = 'off'
export function setTranscode(state) { transcode = state || 'off' }

const headBytes = 2 << 20 // the first seconds of an MP4

// warm reads the start of session's stream before its turn, so that it plays
// without the seconds the site takes to answer (#1483). Core keeps what it
// read of an MP4 in memory. It keeps no HLS segment: hls.js holds the first
// itself, and for Safari's own player X-Play-Ahead has the gateway let the
// browser keep it, to be found by the same address and range.
export async function warm(video, session, signal) {
  const { streamUrl, videoCodec: codec } = session
  const hls = isPlaylist(streamUrl, session.streamType === 'hls')
  if (session.isLive || hls && hevc.test(codec) && (transcode === 'force' || !canDecode(video, codec))) return
  if (hls && !playsHls(video)) return openStandby(streamUrl, signal)
  const page = new URL(location.href)
  const read = async (url, headers) => {
    if (url.origin !== page.origin || !url.pathname.startsWith('/media/')) return ''
    const response = await fetch(url.href, { signal, headers })
    if (!response.ok) throw new Error(response.status)
    return response
  }
  const keep = (url, bytes) => {
    const [, size, start = 0] = /BYTERANGE[:=]"?(\d+)(?:@(\d+))?/.exec(bytes) || []
    return read(url, { 'X-Play-Ahead': '1', ...(size && { Range: `bytes=${start}-${+start + +size - 1}` }) })
  }
  const drain = async reading => (await reading).arrayBuffer?.()
  const playlist = async url => {
    const text = await (await keep(url)).text?.() || ''
    const lines = text.split('\n').map(line => line.trim()).filter(Boolean)
    const first = lines.findIndex(line => !line.startsWith('#'))
    if (first < 0) return
    const head = lines.slice(0, first), entry = new URL(lines[first], url)
    const uri = line => new URL(/URI="([^"]+)"/.exec(line)[1], url)
    const variant = head.find(line => line.startsWith('#EXT-X-STREAM-INF:'))
    if (variant) {
      const group = /AUDIO=("[^"]+")/.exec(variant)?.[1]
      const sounds = lines.filter(line => /^#EXT-X-MEDIA:.*TYPE=AUDIO/.test(line) && line.includes('GROUP-ID=' + group) && line.includes('URI="'))
      const sound = sounds.find(line => line.includes('DEFAULT=YES')) || sounds[0]
      return Promise.all([playlist(entry), sound && playlist(uri(sound))])
    }
    return Promise.all([
      ...head.filter(line => /^#EXT-X-(MAP|KEY):.*URI="/.test(line)).map(line => drain(keep(uri(line), line))),
      drain(keep(entry, head.find(line => line.startsWith('#EXT-X-BYTERANGE:')))),
    ])
  }
  const url = new URL(streamUrl, page)
  await (hls ? playlist(url) : drain(read(url, { Range: `bytes=0-${headBytes - 1}` })))
}

function noPicture(codec, converted) {
  if (!hevc.test(codec)) return `当前浏览器无法解码这个视频的画面（${codec}），请切换画质或换用其他设备观看。`
  if (converted) return '服务器转成 H.264 后仍没有画面，请换用手机、电视端观看。'
  const base = '当前浏览器无法解码 HEVC（H.265）视频，只能听到声音、看不到画面。Edge 和 Chrome 只用显卡硬件解码 HEVC，装了「HEVC 视频扩展」仍无画面说明显卡或驱动不支持。'
  if (transcode === 'no-ffmpeg') return base + 'NAS 已开启 H.264 转码，但容器里没有 ffmpeg，请改用官方 Web 镜像，或换用手机、电视端观看。'
  return base + '可在 NAS 部署时设置 MYDOUYIN_WEB_TRANSCODE_H264=auto 让服务器转成 H.264，或换用手机、电视端观看。'
}

function playedSec(media) {
  let sec = 0
  for (let i = 0; i < media.played.length; i++) sec += media.played.end(i) - media.played.start(i)
  return sec
}

function syncAudio(video, audio, resume, signal) {
  const align = () => {
    if (Math.abs(audio.currentTime - video.currentTime) > 0.2) audio.currentTime = video.currentTime
  }
  const volume = () => {
    audio.muted = video.muted
    audio.volume = video.volume
  }
  // The audio's own load resets its speed to its default: keep both on the video's.
  const rate = () => { audio.defaultPlaybackRate = audio.playbackRate = video.playbackRate }
  const start = () => {
    if (video.paused || !audio.paused || signal.aborted) return
    rate()
    align()
    audio.play().catch(err => {
      if (err.name === 'AbortError' || signal.aborted) return
      video.pause()
      resume.hidden = false
    })
  }
  volume()
  rate()
  video.addEventListener('volumechange', volume, { signal })
  video.addEventListener('ratechange', rate, { signal })
  video.addEventListener('playing', start, { signal })
  video.addEventListener('timeupdate', () => {
    if (!audio.paused && audio.readyState >= 3) align()
  }, { signal })
  for (const event of ['pause', 'waiting', 'ended', 'seeking']) {
    video.addEventListener(event, () => audio.pause(), { signal })
  }
  video.addEventListener('seeked', () => {
    align()
    if (video.readyState >= 3) start()
  }, { signal })
  // Hold the picture during an audio stall instead of skipping unbuffered sound.
  audio.addEventListener('waiting', () => {
    if (video.paused || audio.paused || audio.seeking) return
    video.pause()
    audio.addEventListener('canplay', () => video.play().catch(() => { resume.hidden = false }), { once: true, signal })
  }, { signal })
}

export function unload(media) {
  media.pause()
  media.removeAttribute('src')
  media.load()
}

// Safari had full screen under a webkit prefix alone until 16.4, and answers
// a prefixed request with no promise.
const fullscreenElement = () => document.fullscreenElement || document.webkitFullscreenElement
const exitFullscreen = async () => (document.exitFullscreen || document.webkitExitFullscreen).call(document)

// fullscreenButton puts the whole stage in full screen, with the messages and
// bullet comments over the picture. A phone browser can hand a <video> in full
// screen to a player of its own, out of reach when it closes at the end of an
// episode (#1483), so on a touch screen this is the only button. A mouse keeps
// the browser's too: without it, Chrome no longer pauses at a click. An iPhone
// has only its own.
export function fullscreenButton(stage, video) {
  const request = stage.requestFullscreen || stage.webkitRequestFullscreen
  const allowed = [document.fullscreenEnabled, document.webkitFullscreenEnabled].filter(flag => flag != null)
  if (!request || allowed.length && !allowed.includes(true)) return null
  if (matchMedia('(pointer: coarse)').matches) video.setAttribute('controlslist', 'nofullscreen')
  const on = () => fullscreenElement() === stage
  // The browser turns the screen for a <video> only.
  const turn = () => {
    if (!on() || !video.videoWidth) return
    screen.orientation?.lock?.(video.videoWidth > video.videoHeight ? 'landscape' : 'portrait').catch(() => {})
  }
  const control = button('全屏', event => {
    if (event.detail) control.blur() // a click leaves the space bar to the video
    if (on()) return exitFullscreen()
    const refused = () => toast('浏览器不允许全屏')
    try { request.call(stage)?.catch(refused) } catch { refused() }
  }, 'stage-full')
  for (const type of ['fullscreenchange', 'webkitfullscreenchange']) {
    stage.addEventListener(type, () => {
      control.textContent = on() ? '退出全屏' : '全屏'
      stage.classList.toggle('full', on())
      turn()
    })
  }
  video.addEventListener('loadedmetadata', turn)
  let idle
  for (const type of ['pointermove', 'pointerdown']) {
    stage.addEventListener(type, () => {
      stage.classList.remove('idle')
      clearTimeout(idle)
      idle = setTimeout(() => stage.classList.add('idle'), 3000)
    }, { capture: true }) // before the browser's own controls can keep it
  }
  return control
}

// leaveFullscreen shows the page again, where a message is: a <video> in
// full screen covers it. The stage in full screen shows it itself.
export function leaveFullscreen(video) {
  if (fullscreenElement() === video) exitFullscreen().catch(() => {})
  else if (video.webkitDisplayingFullscreen) video.webkitExitFullscreen()
}

// keepFullscreen puts video back in the system's own full screen, should that
// close as one episode turns into the next (#1483). Safari allows it without
// a tap once the viewer has tapped to play, and not before the next plays.
export function keepFullscreen(video, signal) {
  if (!video.webkitDisplayingFullscreen || fullscreenElement()) return
  let closed = false, playing = false, over = false
  const again = () => {
    if (!closed || !playing || over) return
    over = true
    try { video.webkitEnterFullscreen() } catch { /* it plays on in the page */ }
  }
  video.addEventListener('webkitendfullscreen', () => { closed = true; again() }, { once: true, signal })
  video.addEventListener('playing', () => {
    playing = true
    again()
    setTimeout(() => { over = true }, 1000) // closed later, it is the viewer's doing
  }, { once: true, signal })
}

// spaceKey has the space bar pause and play video, wherever the focus is but on
// a control that takes the key itself. Safari's own controls listen to it only
// with the <video> itself in full screen, not in the page or the stage (#1483).
export function spaceKey(stage, video, signal) {
  let taken = false
  document.addEventListener('keyup', event => {
    // Chrome's own controls pause a <video> with the focus as the key comes
    // up: it is kept from them.
    if (taken && event.key === ' ') {
      event.preventDefault()
      event.stopPropagation()
    }
    taken = false
  }, { capture: true, signal })
  document.addEventListener('keydown', event => {
    if (event.key !== ' ' || event.defaultPrevented || event.ctrlKey || event.metaKey || event.altKey || event.shiftKey) return
    const full = fullscreenElement()
    if (full === video || video.webkitDisplayingFullscreen) return
    const control = event.target.closest?.('button, a, input, select, textarea, summary, [contenteditable]')
    // What is behind the stage in full screen can keep the focus, out of sight.
    if (control && (full !== stage || stage.contains(control))) return
    event.preventDefault()
    taken = true
    if (event.repeat) return
    if (video.paused) video.play().catch(() => {})
    else video.pause()
  }, { signal })
}

// mountMedia plays session in video, which may still hold the episode before,
// and puts what goes over the picture in overlay. Once signal aborts, video
// keeps its last frame for the next session or unload. retry, if given, is
// called in place of the message when session fails before it plays.
export function mountMedia(overlay, video, session, position, signal, retry) {
  video.replaceChildren() // the last episode's subtitles
  if (session.cover) video.poster = image(session.cover, session.source)
  else video.removeAttribute('poster')
  const layers = el('div', { class: 'bullets', 'aria-hidden': 'true' })
  const audio = session.audioUrl ? el('audio', { preload: 'auto' }) : null
  const error = el('p', { class: 'media-error', role: 'alert' })
  const resume = button('点击播放', () => {
    // Start both elements inside the gesture on browsers that gate each track.
    const started = [video.play()]
    if (audio) started.push(audio.play())
    Promise.all(started).catch(err => {
      if (err.name !== 'AbortError') fail('无法播放，请检查浏览器的音视频播放权限。')
    })
  }, 'primary media-start')
  resume.hidden = true
  overlay.replaceChildren(layers, resume, error)
  if (audio) {
    overlay.append(audio)
    syncAudio(video, audio, resume, signal)
  }
  function fail(message) {
    if (signal.aborted) return
    if (retry) {
      queueMicrotask(retry) // once the caller is done with this session
      retry = () => {}
      return
    }
    video.pause()
    audio?.pause()
    resume.hidden = true
    error.textContent = message
    leaveFullscreen(video)
  }
  video.onplaying = () => {
    resume.hidden = true
    retry = null
  }
  video.addEventListener('loadedmetadata', () => {
    if (position > 0 && !session.isLive && position < video.duration - 1) video.currentTime = position
  }, { once: true, signal })
  for (const sub of session.subtitles || []) {
    video.append(el('track', {
      kind: 'subtitles', label: sub.label || sub.lang || '字幕', srclang: sub.lang || 'und', src: sub.url,
      onerror: () => { if (!signal.aborted) toast('无法加载所选字幕') },
    }))
  }
  const codec = session.videoCodec || ''
  // The transcode always starts at the episode's beginning: ffmpeg's
  // fragmented MP4 restarts its clock at 0 and cannot seek.
  const h264 = hevc.test(codec) && (transcode === 'auto' || transcode === 'force') && session.streamUrl?.startsWith('/media/')
    ? '/transcode?' + new URLSearchParams({ src: session.streamUrl }) : ''
  let streamUrl = session.streamUrl, isHLS = session.streamType === 'hls'
  if (h264 && (transcode === 'force' || !canDecode(video, codec))) {
    streamUrl = h264
    isHLS = false
    position = 0
  } else if (codec && !canDecode(video, codec)) {
    unload(video)
    retry = null // no other address helps
    fail(noPicture(codec))
    return { video, layers }
  }
  const stream = new AbortController()
  signal.addEventListener('abort', () => stream.abort(), { once: true })
  if (codec) {
    video.addEventListener('timeupdate', () => {
      if (video.paused || video.videoWidth !== 0 || playedSec(video) < 1) return
      if (!h264 || streamUrl === h264) return fail(noPicture(codec, streamUrl === h264))
      // The browser claimed HEVC but drew nothing: replay the episode in H.264.
      stream.abort()
      streamUrl = h264
      video.src = h264
      video.play().catch(() => { resume.hidden = false })
    }, { signal })
  }
  const tracks = audio ? [video, audio] : [video]
  for (const media of tracks) {
    media.addEventListener('error', () => fail(media === audio ? '独立音轨加载失败，请切换音质。' : '此媒体无法播放，请切换画质或兼容线路。'), { signal })
  }
  const loading = [attach(video, streamUrl, isHLS, stream.signal, fail)]
  if (audio) loading.push(attach(audio, session.audioUrl, false, signal, fail))
  const start = () => { if (!signal.aborted) return video.play() }
  const started = loading.some(Boolean) ? Promise.all(loading).then(start) : start()
  started.catch(err => {
    if (err.name === 'NotAllowedError') resume.hidden = false
    else if (err.name !== 'AbortError') fail(err.message)
  })
  signal.addEventListener('abort', () => {
    video.pause()
    if (audio) unload(audio)
  }, { once: true })
  return { video, layers }
}

export function danmakuButton({ video, layers }, info, signal) {
  if (!info?.supported) return null
  let control, lane = 0
  function render(item) {
    if (!item.text || layers.childElementCount >= 24) return
    const bullet = el('span', {}, item.text)
    bullet.style.top = `${(lane++ % 7) * 11}%`
    if (/^#[0-9a-f]{6}$/i.test(item.color)) bullet.style.color = item.color
    layers.append(bullet)
    setTimeout(() => bullet.remove(), 7100)
  }
  function stop() {
    control?.abort()
    control = null
    layers.replaceChildren()
    toggle.setAttribute('aria-pressed', 'false')
    toggle.classList.remove('active')
  }
  function start() {
    control = new AbortController()
    const { signal } = control
    toggle.setAttribute('aria-pressed', 'true')
    toggle.classList.add('active')
    function failed() {
      if (signal.aborted) return
      stop()
      toast('弹幕暂不可用，点击弹幕可重试。')
    }
    if (info.mode === 'live') {
      const url = new URL(info.wsEndpoint, location.href)
      if (url.host !== location.host || url.pathname !== '/api/v1/danmaku/ws') return failed()
      url.protocol = location.protocol === 'https:' ? 'wss:' : 'ws:'
      const socket = new WebSocket(url)
      socket.onmessage = event => {
        if (!signal.aborted && !video.paused) render(JSON.parse(event.data))
      }
      socket.onclose = failed
      signal.addEventListener('abort', () => socket.close(), { once: true })
      return
    }
    let segment = -1, queue = [], index = 0
    async function tick() {
      const now = video.currentTime, seg = Math.floor(now / 360)
      if (segment !== seg) {
        segment = seg
        queue = []
        const url = new URL(info.endpoint, location.href)
        if (url.pathname !== '/api/v1/danmaku') return failed()
        url.searchParams.set('seg', seg)
        try {
          const data = await api('/danmaku' + url.search, { signal })
          if (signal.aborted || segment !== seg) return
          queue = (data.items || []).sort((a, b) => a.timeSec - b.timeSec)
          index = 0
        } catch { return failed() }
      }
      if (video.paused) return
      while (index < queue.length && queue[index].timeSec <= now) {
        const item = queue[index++]
        if (item.timeSec >= now - 1) render(item)
      }
    }
    video.addEventListener('seeking', () => { index = 0; layers.replaceChildren() }, { signal })
    video.addEventListener('timeupdate', tick, { signal })
    tick()
  }
  const toggle = button('弹幕', () => control ? stop() : start())
  toggle.setAttribute('aria-pressed', 'false')
  signal.addEventListener('abort', stop, { once: true })
  return toggle
}
