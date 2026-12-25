import { api, back, button, el, image, toast } from './ui.js'
import { openComic } from './comic.js'
import { danmakuButton, fullscreenButton, keepFullscreen, leaveFullscreen, mountMedia, spaceKey, unload, warm } from './media.js'
import { openBook } from './reader.js'
import { keepPrefs, loadPrefs, nextEpisode, onEnded, onNearEnd, savePrefs, speeds } from './playback.js'

// The address of an episode asked for ahead is used for so long: sites sign
// theirs for a few minutes or more.
const aheadMs = 5 * 60 * 1000
// A turn into the next episode says that it loads only once it takes this
// long: until then the last frame stays clean (#1483).
const quietMs = 1500

const release = session => api('/play/' + encodeURIComponent(session.sessionId), { method: 'DELETE', keepalive: true }).catch(() => {})

export async function openItem(root, item, signal, modeInfo = null) {
  const { source } = item
  const modeIsComic = Boolean(modeInfo?.capabilities?.includes('comic'))
  const title = el('h1', {}, item.title || '正在打开…')
  const heading = el('div', { class: 'row play-heading' }, button('返回', back), title)
  root.replaceChildren(heading, el('p', { class: 'muted' }, '正在加载详情…'))
  let detail, card
  async function fetchDetail(item, signal, ahead) {
    const { id, extra } = item
    const query = new URLSearchParams({ id, siteKey: extra?.siteKey || '', extra: JSON.stringify(extra || {}) })
    let found
    try {
      found = await api(`/modes/${encodeURIComponent(source)}/detail?${query}`, { signal })
    } catch (err) {
      if (signal.aborted) return
      if (ahead || source === 'fanqie' || modeIsComic) throw err
      // Some live rooms and short videos can play even when metadata is unavailable.
      found = { card: item, routes: [] }
      toast(err.message)
    }
    return { detail: found, card: { ...item, ...found.card, extra: { ...extra, ...found.card.extra } } }
  }
  async function load(item, signal) {
    const found = await fetchDetail(item, signal)
    if (!signal.aborted) ({ detail, card } = found)
  }
  await load(item, signal)
  if (signal.aborted) return
  const isComic = modeIsComic || card.extra?.contentKind === 'comic'
  title.textContent = card.title || item.title || '详情'
  root.replaceChildren(heading)
  if (detail.postBody) {
    const post = detail.postBody
    root.append(el('article', { class: 'reader panel' }, post.blocks.map(block => {
      if (block.kind === 'image') return el('img', { src: image(post.images[block.imageIndex || 0], source), alt: '', loading: 'lazy' })
      const tag = { heading: 'h2', quote: 'blockquote' }[block.kind] || 'p'
      return el(tag, {}, block.runs?.map(run => run.text))
    })))
    return
  }
  const about = () => [el('summary', {}, '简介'),
    el('p', { class: 'muted' }, [card.author, detail.year, detail.area, ...(detail.tags || [])].filter(Boolean).join(' · ')),
    el('p', {}, detail.description || card.subtitle || '暂无简介')]
  const summary = el('details', { class: 'play-info' }, about())
  if (isComic) {
    root.append(summary)
    return openComic(root, source, detail, signal)
  }
  if (source === 'fanqie') {
    root.append(el('div', { class: 'row' }, interactionButtons(card, detail, signal), summary))
    return openBook(root, detail, signal)
  }

  // One <video> plays every episode, and those of the next season, and stays
  // in the page: a browser leaves full screen when the element goes (#1483).
  const video = el('video', { controls: true, playsinline: true })
  video.hidden = true
  const overlay = el('div', { class: 'play-overlay' })
  const stage = el('div', { class: 'play-stage' }, video, overlay)
  const full = fullscreenButton(stage, video)
  if (full) stage.append(full)
  const options = el('div', { class: 'row play-options' })
  const choices = el('aside', { class: 'play-choices panel' })
  const actions = el('div', { class: 'row play-actions' })
  const comments = el('section', { class: 'comments' })
  root.append(el('div', { class: 'play-layout' }, el('div', { class: 'play-main' }, stage, options, actions), choices), summary, comments)
  let request, current, ahead, waitTimer
  signal.addEventListener('abort', () => {
    current?.abort()
    clearTimeout(waitTimer)
    ahead?.drop()
    unload(video)
  }, { once: true })

  // waiting says text over the picture: at once, or, in a turn made by itself
  // at the time since, once that takes long.
  function waiting(text, since) {
    clearTimeout(waitTimer)
    const say = () => overlay.replaceChildren(el('p', {}, text))
    if (!since) return say()
    overlay.replaceChildren()
    waitTimer = setTimeout(say, since + quietMs - Date.now())
  }

  // firstRequest is what plays item from where it was left.
  function firstRequest(item, detail, card) {
    const route = detail.routes?.find(r => r.id === detail.resumeRouteId) || detail.routes?.[0]
    const index = detail.resumeRouteId ? detail.resumeEpisodeIndex : Math.max(0, (item.episode || 1) - 1)
    const episode = route?.episodes?.find(ep => ep.index === index)
    return { route, index, request: { source, id: card.id, extra: card.extra, routeId: route?.id, episodeIndex: index, episodeId: episode?.id } }
  }

  // start plays item, whose detail is loaded, from where it was left.
  function start(item, since) {
    const first = firstRequest(item, detail, card)
    request = first.request
    showChoices(detail.routes || [], first.route?.episodes || [], first.index, patch => play(patch))
    if (source === 'hongguo') return play({}, undefined, since)
    return play({}, detail.resumePositionSec || item.progressSec || undefined, since)
  }

  // follow plays on into another item, such as the next season, on this page.
  async function follow(item, since) {
    history.pushState({ item, fromApp: true }, '', '#item?' + new URLSearchParams({ mode: source, id: item.id }))
    current?.abort()
    current = new AbortController()
    const { signal } = current
    waiting('正在加载详情…', since)
    const early = ahead?.item === item && (ahead.detail || await ahead.found.catch(() => null))
    if (signal.aborted) return
    if (early) ({ detail, card } = early)
    else await load(item, signal)
    if (signal.aborted) return
    title.textContent = card.title
    summary.replaceChildren(...about())
    return start(item, since)
  }

  // prepare asks for what plays next, a patch of the request or another item,
  // before the episode ends, and reads the start of its stream.
  function prepare({ patch, item }) {
    ahead?.drop()
    const control = new AbortController()
    const { signal } = control
    const mine = ahead = { item, found: item && fetchDetail(item, signal, true), warming: new AbortController() }
    mine.session = (async () => {
      const found = mine.detail = await mine.found
      signal.throwIfAborted()
      const next = found ? firstRequest(item, found.detail, found.card).request : { ...request, ...patch }
      mine.body = JSON.stringify(next)
      const session = await api('/play', { method: 'POST', body: next, signal })
      mine.at = Date.now()
      mine.ready = session
      if (!mine.warming.signal.aborted) warm(video, session, mine.warming.signal).catch(() => {}) // it then loads in its turn
      return session
    })()
    mine.session.catch(() => {}) // asked for again when it is needed
    mine.drop = () => {
      control.abort()
      mine.warming.abort()
      mine.session.then(release, () => {})
    }
  }

  // takeAhead is what prepare asked for with this request, if it is still good:
  // ready once the session has come. What it asked for otherwise is let go.
  function takeAhead(request) {
    const mine = ahead
    ahead = null
    if (!mine) return
    if (mine.body !== JSON.stringify(request) || Date.now() - mine.at > aheadMs) return void mine.drop()
    return mine
  }

  async function play(patch, resumeAt, since) {
    current?.abort()
    current = new AbortController()
    const { signal } = current
    if (since) keepFullscreen(video, signal)
    request = { ...request, ...patch }
    options.replaceChildren()
    actions.replaceChildren()
    comments.replaceChildren()
    const mine = takeAhead(request)
    // A session that is ready goes into the <video> before its ended event is
    // over: the system's player in full screen never finds it without a stream.
    if (mine?.ready) show(mine.ready, true, resumeAt, since, signal)
    mine?.warming.abort() // the player reads the stream itself from here
    if (mine?.ready) return
    video.pause()
    waiting('正在获取播放地址…', since)
    const early = await mine?.session.catch(() => {})
    let session = early
    try {
      if (!early && !signal.aborted) session = await api('/play', { method: 'POST', body: request, signal })
    } catch (err) {
      if (signal.aborted) return
      clearTimeout(waitTimer)
      leaveFullscreen(video)
      overlay.replaceChildren(el('p', { role: 'alert' }, err.message), button('重试', () => play({}, resumeAt)))
      return
    }
    if (signal.aborted) return session && release(session)
    show(session, Boolean(early), resumeAt, since, signal)
  }

  // show plays session, which was asked for ahead or just now.
  function show(session, early, resumeAt, since, signal) {
    clearTimeout(waitTimer)
    const active = session.routes?.find(r => r.active)
    const episodes = session.episodes || []
    const episodeIndex = episodes.length ? session.currentEpisodeIndex : request.episodeIndex
    const ep = episodes.find(e => e.index === episodeIndex)
    request = { ...request, routeId: active?.id || request.routeId, episodeIndex, episodeId: ep?.id || request.episodeId }
    title.textContent = session.title || card.title
    video.hidden = false
    video.setAttribute('aria-label', session.title || '播放器')
    stage.classList.toggle('vertical', session.isVertical || card.isVertical)
    if (!session.isLive) trackProgress(video, session, card, episodeIndex, ep, signal)
    signal.addEventListener('abort', () => release(session), { once: true })
    keepPrefs(video, signal)
    spaceKey(stage, video, signal)
    const media = mountMedia(overlay, video, session, resumeAt ?? session.resumePositionSec, signal,
      early && (() => play({}, resumeAt, since))) // its address may have gone bad meanwhile
    const sameTime = patch => play(patch, video.currentTime)
    for (const [key, name, values] of [
      ['quality', '画质', session.qualities], ['audioQuality', '音质', session.audioQualities], ['audioTrack', '音轨', session.audioTracks],
    ]) {
      if (!values?.length) continue
      options.append(selector(name, values, values.find(v => v.active)?.id || request[key], id => sameTime({ [key]: id })))
    }
    if (!session.isLive) {
      const { rate, autoNext } = loadPrefs()
      const speed = selector('倍速', [...new Set([...speeds, rate])].sort((a, b) => a - b).map(id => ({ id, label: id + '×' })), rate, value => {
        savePrefs({ rate: Number(value) })
        video.playbackRate = Number(value)
      })
      video.addEventListener('ratechange', () => { speed.querySelector('select').value = String(video.playbackRate) }, { signal })
      const auto = el('input', { type: 'checkbox', checked: autoNext, onchange: () => savePrefs({ autoNext: auto.checked }) })
      options.append(speed, el('label', { title: '播完自动播放下一集' }, auto, '自动连播'))
      const list = episodes.length ? episodes : detail.routes?.find(r => r.id === request.routeId)?.episodes || []
      // next is what plays after the episode: another of this item, or another item.
      const next = () => {
        if (!loadPrefs().autoNext) return
        const ep = nextEpisode(list, episodeIndex)
        if (ep) return { patch: { episodeIndex: ep.index, episodeId: ep.id } }
        const after = session.nextCard
        if (!after?.id) return
        if (after.id === request.id) return { patch: { episodeIndex: Math.max(0, (after.episode || 1) - 1), episodeId: '' } }
        return { item: after }
      }
      onNearEnd(video, session.durationSec, () => {
        const then = next()
        if (!then) return false
        prepare(then)
      }, signal)
      onEnded(video, session.durationSec, () => {
        const then = next()
        if (then?.item) return follow(then.item, Date.now())
        if (then) return play(then.patch, undefined, Date.now())
      }, signal)
    }
    const toggle = danmakuButton(media, session.danmaku, signal)
    if (toggle) options.append(toggle)
    options.append(button('重新加载', () => sameTime({})))
    if (session.description) summary.lastChild.textContent = session.description
    const target = { ...session, authorId: session.authorId || card.authorId }
    // For a collection, actions and comments belong to the video being shown.
    if ((source === 'douyin' && ep?.id) || (source === 'bili' && /^(BV|ep)/.test(ep?.id))) target.id = ep.id
    actions.append(el('span', { class: 'muted' }, [session.author, session.subtitle].filter(Boolean).join(' · ')),
      ...interactionButtons(target, session.actions || {}, signal))
    showChoices(session.routes || [], episodes, episodeIndex, sameTime)
    if (!session.isLive) showComments(comments, target, signal)
  }

  function showChoices(routes, episodes, selected, switchRoute) {
    choices.replaceChildren()
    choices.hidden = routes.length <= 1 && episodes.length <= 1
    if (routes.length > 1) {
      choices.append(selector('线路', routes, request.routeId, routeId => {
        const list = routes.find(r => r.id === routeId)?.episodes || detail.routes?.find(r => r.id === routeId)?.episodes
        const ep = list?.find(e => e.index === selected) || list?.[0]
        switchRoute({ routeId, episodeIndex: ep?.index ?? selected, episodeId: ep?.id || '' })
      }))
    }
    if (episodes.length <= 1) return
    const list = el('div', { class: 'episode-list' })
    for (const ep of episodes) {
      const item = button((ep.watched ? '已看 · ' : '') + (ep.title || `第 ${ep.index + 1} 集`),
        () => play({ episodeIndex: ep.index, episodeId: ep.id }))
      if (ep.index === selected) {
        item.className = 'active'
        item.setAttribute('aria-current', 'true')
      }
      list.append(item)
    }
    choices.append(el('h2', {}, `选集 · ${episodes.length}`), list)
    const active = list.querySelector('.active')
    if (active) list.scrollTop = active.offsetTop - list.clientHeight / 2
  }
  return start(item)
}

function selector(label, values, active, onChange) {
  const select = el('select', { onchange: () => onChange(select.value) },
    values.map(v => el('option', { value: v.id, selected: v.id === active }, v.label || v.name || v.id)))
  return el('label', {}, label, select)
}

function trackProgress(video, session, card, episodeIndex, episode, signal) {
  const { source, id, sessionId } = session
  // Douyin IDs exceed JavaScript's integer precision. Older browsers can resume by episodeIndex.
  let ref = episode?.ref
  if (ref && !Number.isSafeInteger(ref)) {
    ref = /^\d+$/.test(episode.id) && Number(episode.id) === ref ? JSON.rawJSON?.(episode.id) : undefined
  }
  let last = -1
  function report(flush) {
    const positionSec = Math.floor(video.currentTime)
    if (!positionSec || last === positionSec && !flush) return
    last = positionSec
    const durationSec = Number.isFinite(video.duration) ? Math.floor(video.duration) : session.durationSec
    const body = {
      source, id, sessionId, positionSec, durationSec, episodeIndex, ref, finished: video.ended, flush,
      card: {
        source, id, title: session.title || card.title, author: session.author || card.author,
        authorId: session.authorId || card.authorId, cover: session.cover || card.cover,
        subtitle: session.subtitle || card.subtitle, episode: episodeIndex + 1, totalEpisodes: session.episodes?.length,
        durationSec, progressSec: positionSec, isVertical: session.isVertical,
      },
    }
    api('/play/progress', { method: 'POST', body, keepalive: flush }).catch(() => {
      if (!signal.aborted) toast('观看进度保存失败')
    })
  }
  const timer = setInterval(() => report(false), 10000)
  video.addEventListener('pause', () => report(true), { signal })
  if (source === 'hongguo') video.addEventListener('seeked', () => report(true), { signal })
  document.addEventListener('visibilitychange', () => { if (document.hidden) report(true) }, { signal })
  signal.addEventListener('abort', () => {
    clearInterval(timer)
    report(true)
  }, { once: true })
}

function interactionButtons({ source, id, authorId }, actions, signal) {
  const collect = { fanqie: '加入书架', comic: '加入书架', hongguo: '追剧', renren: '追剧' }[source] || '收藏'
  const result = []
  for (const [action, name, can, state] of [
    ['like', '点赞', 'canLike', 'liked'], ['collect', collect, 'canCollect', 'collected'], ['follow', '关注', 'canFollow', 'followed'],
  ]) {
    if (!actions[can]) continue
    const control = button(name, async () => {
      control.disabled = true
      try {
        const body = { source, id, authorId, action, on: !actions[state] }
        const updated = await api('/play/interact', { method: 'POST', body, signal })
        actions[state] = updated[state]
        refresh()
      } catch (err) {
        if (!signal.aborted) toast(err.message)
      } finally {
        control.disabled = false
      }
    })
    function refresh() {
      control.setAttribute('aria-pressed', String(actions[state]))
      control.classList.toggle('active', actions[state])
      control.textContent = actions[state] ? (name === '加入书架' ? '移出书架' : '取消' + name) : name
    }
    refresh()
    result.push(control)
  }
  return result
}

function showComments(root, { source, id, actions }, signal) {
  const endpoint = `/modes/${encodeURIComponent(source)}/comments`
  const messages = el('ol')
  const more = button('查看评论' + (actions?.commentCount ? ` (${actions.commentCount})` : ''), () => load())
  const input = el('textarea', { required: true, rows: 2, 'aria-label': '评论内容', placeholder: '写下你的想法' })
  const submit = el('button', { class: 'primary' }, '发表评论')
  const form = el('form', { hidden: true, onsubmit: post }, input, submit)
  root.replaceChildren(form, messages, more)
  let cursor = ''
  async function load() {
    more.disabled = true
    try {
      const page = await api(endpoint + '?' + new URLSearchParams({ id, cursor }), { signal })
      if (signal.aborted) return
      if (!cursor) {
        messages.replaceChildren()
        form.hidden = !page.canPost
        if (!page.items?.length) messages.append(el('li', { class: 'muted' }, '暂无评论'))
      }
      for (const msg of page.items || []) {
        messages.append(el('li', {}, el('strong', {}, msg.author), el('small', { class: 'muted' }, msg.timeText),
          el('p', {}, msg.text), msg.replies?.map(r => el('blockquote', {}, r.author, ' · ', r.text))))
      }
      cursor = page.nextCursor
      more.hidden = !cursor
      more.textContent = '加载更多评论'
    } catch (err) {
      if (!signal.aborted) toast(err.message)
    } finally {
      more.disabled = false
    }
  }
  async function post(event) {
    event.preventDefault()
    if (!input.value.trim()) return
    submit.disabled = true
    try {
      await api(endpoint, { method: 'POST', body: { id, text: input.value.trim() }, signal })
      input.value = ''
      toast('评论已发送')
      cursor = ''
      await load()
    } catch (err) {
      if (!signal.aborted) toast(err.message)
    } finally {
      submit.disabled = false
    }
  }
}
