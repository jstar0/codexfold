// One shot, from the first line to the film. The lines are sorted, fill the window and fold away; the camera backs off,
// follows the strip while more is written, sees it fold and be checked, and backs off again: it was in the App's window.
// `T` is the moment in that shot, 0 to 8. The scroll says which moment, and the picture follows it softly.
import { createField, groups, seg, io, clamp, FLAT, PLEATS } from './field.js'
import { drawStrip, SHUT_WIDTH } from './strip.js'

// [length in screens, from moment, to moment]
const TRACK = [[1.05, 0, 1], [.1, 1, 1], [1.25, 1, 2], [.2, 2, 2], [1.35, 2, 3], [.05, 3, 3], [1.25, 3, 4], [.15, 4, 4], [1.4, 4, 5], [.15, 5, 5], [1.3, 5, 6], [.3, 6, 6], [1.15, 6, 7], [.35, 7, 7], [1.15, 7, 8]]
const SCREENS = TRACK.reduce((s, v) => s + v[0], 0), LEAVE = TRACK.at(-1)[0]
// moments at which the picture may be left standing; between them it goes on by itself
const RESTS = [[0, .015], [.94, 1.01], [1.95, 2.02], [2.56, 3.1], [3.88, 4.03], [4.42, 5.02], [5.98, 6.01], [6.98, 7.01], [8, 9]]
const FIRST = 1 // the colour that is lit before anything is pointed at
const SESSION = [[1, 62], [0, 38], [2, 74], [0, 24], [5, 46], [0, 52], [2, 74], [0, 18], [3, 56], [5, 46], [0, 30], [1, 62], [0, 26], [4, 58], [0, 44], [3, 40]]
// the strip in the App's picture, in shares of its width: where it is, how much is flat, and how many pleats it has
const APP = { x: 40 / 1080, y: 144 / 1080, w: 1000 / 1080, h: 192 / 1080, flat: .394, pleats: 9 }
const FILM = 7, RED = { fold: '#fe5266', was: '#fe5266', front: '#f0465b', back: '#ff7382' }
const $ = (s) => document.querySelector(s), all = (s) => [...document.querySelectorAll(s)]
const mix = (a, b, t) => a + (b - a) * t, smooth = (t) => t * t * (3 - 2 * t), go = (t, a, b) => io(seg(t, a, b))

// a heading in pieces that can arrive one after another: words, or characters where there are no spaces
function pieces(el) {
  const text = el.textContent.trim(), box = document.createElement('span'); let i = 0
  el.setAttribute('aria-label', text); box.setAttribute('aria-hidden', 'true')
  for (const part of text.split(/(?<=[，。、])|(\s+)/).filter(Boolean)) {
    if (!part.trim()) { box.append(' '); continue }
    const word = document.createElement('span'); word.className = 'word'
    for (const ch of /[\u3400-\u9fff]/.test(part) ? part.match(/[A-Za-z0-9.%]+|\s+|.[，。、]?/gu) : [part]) { const s = document.createElement('i'); s.textContent = ch; s.style.setProperty('--i', i++); word.append(s) }
    box.append(word)
  }
  el.replaceChildren(box)
}

export function deck(root, dark, landed, soon) {
  const stage = $('.stage'), field = createField($('.c-field'))
  if (!field) { root.classList.remove('live'); return }
  const top = $('.c-strip'), c = top.getContext('2d'), film = $('.film'), sheet = $('.c-film'), r = sheet.getContext('2d'), poster = () => film.querySelector('.screen')
  const words = $('.words'), gauge = $('.gauge'), strip = $('#strip'), win = $('#window'), app = $('.app'), same = $('.say-same'), names = $('.names'), facts = all('.fact > div'), idle = $('.t-idle'), old = $('.t-old'), fresh = $('.t-new'), appText = $('.app-text'), filmText = $('.film-text')
  const disk = all('.n-disk'), saved = $('.n-saved'), css = (k) => getComputedStyle(root).getPropertyValue(k).trim(), hex = (k) => parseInt(css(k).slice(1), 16)
  stage.append(film); root.style.setProperty('--screens', SCREENS); root.style.setProperty('--leave', LEAVE)
  for (const el of [same, ...all('.fact h2, .app h2, .film h2, .last')]) pieces(el)
  let paint = {}
  const colours = () => {
    field.colours({ lines: [0, 1, 2, 3, 4, 5].map((i) => hex('--l' + i)), quiet: [0, 1, 2].map((i) => hex('--q' + i)), strip: ['--fold', '--back', '--front', '--was'].map(hex) })
    paint = { lines: [0, 1, 2, 3, 4, 5].map((i) => css('--l' + i)), fold: css('--fold'), front: css('--back'), back: css('--front'), was: css('--was'), ink: css('--ink'), soft: css('--soft'), slot: css('--slot') }
  }
  // what is said, and between which two moments
  const said = [[same, .6, 1.5], [names, .9, 1.5], [facts[0], 2.42, 3.2], [facts[1], 3.76, 4.1], [facts[2], 4.34, 5.08], [appText, 5.7, 6.6], [idle, 3.24, 4.08], [old, 4.36, 5.06], [fresh, 4.42, 5.06], [filmText, 6.66, 7.12]]

  let G, T = -1, speed = 0, place = () => scrollY, shown = '', busy = false, last = 0, born = 0, hover = 0, dirty = true, pick = -1, inside = false, warm = false, shows = false
  const picked = [0, 0, 0, 0, 0, 0], folds = (n) => Array.from({ length: n }, (_, i) => ({ v: 0, s: 0, base: 0, k: 190 + i * 14, late: (n - 1 - i) / (n - 1) })), one = folds(PLEATS), two = folds(PLEATS)

  // `u` runs along the strip and `v` across it: to the right and down on a wide screen, down and to the right on a phone
  const layout = () => {
    const w = stage.clientWidth, full = stage.clientHeight, h = $('.probe').offsetHeight, small = w <= 860, tall = small && h > w * 1.2, px = (k, v) => stage.style.setProperty(k, v.toFixed(2) + 'px')
    root.classList.toggle('tall', tall)
    const e = parseFloat(getComputedStyle(words).paddingLeft), U = tall ? h : w, V = tall ? w : h, begin = words.offsetHeight + (tall ? 54 : small ? 30 : 44), pitch = small ? 7 : Math.max(11, w / 130)
    const say = same.offsetHeight, rise = Math.round(Math.max(tall ? h * .2 : h * .27, say + (small ? 100 : 118))), lanes = Math.max(8, Math.round((tall ? w : full - begin) / pitch), tall ? 0 : Math.round((full - rise) / 23)), over = 26
    field.layout({ w, h: full, tall, thick: .64, lanes, pitch: (tall ? w : full - begin) / lanes, from: tall ? { at: begin, length: full - begin + over, across: 0 } : { at: -over, length: w + over * 2, across: begin } })
    const dpr = Math.min(2, devicePixelRatio || 1)
    for (const [k, x] of [[top, c], [sheet, r]]) { k.width = Math.round(w * dpr); k.height = Math.round(full * dpr); x.setTransform(dpr, 0, 0, dpr, 0, 0) }
    G = { w, h, full, tall, U, V, e, begin, rise, dpr, uc: U * (tall ? .7 : .77), n: U * 1.22, l3: U * .4, lb: U * (tall ? .76 : .83), lu: -U * .06, end: tall ? full : w }
    // the sheet: under its heading, over the whole window, and as the folded strip
    G.under = tall ? { u: rise, l: full - rise, v: 0, b: w } : { u: 0, l: w, v: rise, b: full - rise }
    G.whole = tall ? { u: 0, l: full, v: 0, b: w } : { u: 0, l: w, v: 0, b: full }
    G.shut = tall ? { u: 0, l: h, v: 0, b: w - e } : { u: 0, l: w, v: h * .17, b: h * .62 }
    G.tape = tall ? { v: e, b: w * .25 } : { v: h * .53, b: h * .22 }
    G.pair = tall ? { a: e, z: e + w * .23, b: w * .17 } : { a: h * .19, z: h * .52, b: h * .22 }
    G.check = tall ? { a: e, z: e + w * .23, b: w * .17 } : { a: h * .37, z: h * .68, b: h * .22 }
    // what was written, as pieces along the strip, and the last of it as the session that is folded and checked
    const sum = SESSION.reduce((s, v) => s + v[1], 0), unit = U * .92 / sum; G.cells = []; let p = 0
    for (let i = 0; p < G.n; i++) { const [k, v] = SESSION[i % SESSION.length], l = Math.min(v * unit, G.n - p); G.cells.push([k, p, l]); p += l }
    const from = G.n - G.lb; G.part = G.cells.filter(([, a, l]) => a + l > from + .5).map(([k, a, l]) => { const x = Math.max(a, from); return [k, (a + l - x) / G.lb] })
    const put = (el, x, y) => { el.style.left = x.toFixed(1) + 'px'; el.style.top = y.toFixed(1) + 'px' }, wide = (el, v) => { el.style.maxWidth = v.toFixed(0) + 'px' }
    const s = G.shut; put(gauge, tall ? s.v : s.u, tall ? s.u : s.v); px('--sw', tall ? s.b : s.l); px('--sh', tall ? s.l : s.b)
    put(same, e, rise - say - (small ? 26 : 46)); wide(same, w - e * 2); names.style.top = rise - 30 + 'px'
    all('.names li').forEach((li, i) => { li.style.left = i ? groups[i - 1][0] * 100 + '%' : e + 'px' })
    const shutEnd = G.lu + SHUT_WIDTH * G.lb
    if (tall) {
      const x = G.tape.v + G.tape.b + 24, x3 = G.check.z + G.check.b + 20
      wide(facts[0], w - x - e); wide(facts[1], w - G.pair.z - e); wide(facts[2], w - x3 - 14)
      put(facts[0], x, h * .36); put(facts[1], G.pair.z, shutEnd + 34); put(facts[2], x3, h * .27); put(idle, e, G.uc + 22); put(old, G.check.a, G.uc + 12); put(fresh, G.check.z, G.uc + 12)
    } else {
      wide(facts[0], w - e * 2); wide(facts[1], w - e - shutEnd - 48); wide(facts[2], w - e * 2)
      put(facts[0], e, G.tape.v - facts[0].offsetHeight - Math.max(40, h * .07)); put(facts[1], shutEnd + Math.max(32, w * .035), G.pair.z + (G.pair.b - facts[1].offsetHeight) / 2); put(facts[2], e, G.check.a - facts[2].offsetHeight - Math.max(44, h * .075))
      put(idle, G.uc + 30, G.pair.a + G.pair.b / 2 - 18); put(old, e, G.check.a - 30); put(fresh, e, G.check.z + G.check.b + 10)
    }
    win.style.transform = app.style.translate = ''; const g = win.getBoundingClientRect(), o = stage.getBoundingClientRect()
    G.win = { x: g.left - o.left, y: g.top - o.top, w: g.width, h: g.height }
    G.flat = tall ? Math.min(w * 1203 / 900, full * .72) : Math.min(w * .54, full * 900 / 1203)
    shown = ''; dirty = true
  }

  const between = (a, b, k) => { const o = {}; for (const i in a) o[i] = mix(a[i], b[i], k); return o }
  // the sheet at a moment up to the second
  const sheetAt = (t) => t < 1.5 ? between(G.under, G.whole, go(t, 1, 1.42)) : between(G.whole, G.shut, go(t, 1.5, 1.94))
  // the middle, length, breadth and turn that drawStrip wants
  const at = (u, v, l, b) => (G.tall ? { x: v + b / 2, y: u + l / 2, l, b, turn: Math.PI / 2 } : { x: u + l / 2, y: v + b / 2, l, b, turn: 0 })
  const block = (u, v, l, b) => (G.tall ? c.fillRect(v, u, b, l) : c.fillRect(u, v, l, b))
  const push = (el, d) => { el.style.translate = G.tall ? `0 ${d.toFixed(2)}px` : `${d.toFixed(2)}px 0` }

  // the strip from the second moment on
  const act = (t, blink) => {
    const { w, full, tall, U, e, uc, tape, pair, check, shut } = G
    c.clearRect(0, 0, w, full)
    if (t <= 2 || t >= 6.6) return
    const deep = (b) => Math.max(4, b * .055), side = tall ? -1 : 1, z = go(t, 2, 2.5), settle = go(t, 3.24, 3.62), lower = go(t, 4.04, 4.42)
    const b = mix(mix(tape.b, pair.b, settle), check.b, lower), up = mix(mix(tape.v, pair.a, settle), check.a, lower), low = mix(mix(up, pair.z, go(t, 3.48, 3.72)), check.z, lower)
    // the folded strip gets smaller as the camera backs off, and more is written after it
    const A = { u: mix(0, e, z), v: mix(shut.v, up, z), l: mix(shut.l, G.l3, z), b: mix(shut.b, b, z) }, wrote = G.n * smooth(seg(t, 2.3, 3.34) ** 1.72), tip = A.u + SHUT_WIDTH * A.l
    const s = U * .05, cam = s * Math.log1p(Math.exp((tip + wrote - uc) / s)) - s * Math.log1p(Math.exp((tip - uc) / s)), zoom = A.l / shut.l
    gauge.style.transform = tall ? `translate(${(A.v - shut.v).toFixed(2)}px, ${A.u.toFixed(2)}px) scale(${zoom.toFixed(4)})` : `translate(${A.u.toFixed(2)}px, ${(A.v - shut.v).toFixed(2)}px) scale(${zoom.toFixed(4)})`
    gauge.style.opacity = (1 - seg(t, 2.02, 2.22)).toFixed(3)
    if (tip - cam > -20) drawStrip(c, at(A.u - cam, A.v, A.l, A.b), { flat: FLAT, side, depth: deep(A.b), weight: one.map(() => 1), shut: one.map((q) => q.v), blue: one.map(() => 1), whole: 1, cells: [], r: Math.min(12, A.b * .09) * z }, paint)
    // while it is checked, a line passes over both; what it has passed is tied together
    const scan = mix(-.03 * U, uc + .09 * U, smooth(seg(t, 4.46, 4.96))), tied = 1 - go(t, 5.02, 5.16), gone = seg(t, 5.04, 5.4)
    for (const [k, p, l] of G.cells) {
      const from = Math.max(0, tip + p - cam), to = Math.min(tip + Math.min(p + l, wrote) - cam, G.end); if (to <= from || t > 5.42) continue
      const q = 1 - io(clamp(gone * 1.9 - (from + to) / 2 / uc * .9)); if (q <= 0) continue
      c.fillStyle = paint.lines[k]; block(from, up + b * (1 - q) / 2, to - from + (to < tip + wrote - cam - .5 ? .5 : 0), b * q)
      if (t > 4.4 && tied && to < scan) { c.globalAlpha = .55; c.fillStyle = paint.soft; const m = low - up - b - 16, k2 = smooth(clamp((scan - to) / (U * .07))) * tied; block(to - .6, up + b + 8, 1.2, m * k2); c.globalAlpha = 1 }
    }
    const pen = seg(t, 2.3, 2.42) * (1 - go(t, 3.5, 3.62)); if (pen && blink) { c.fillStyle = paint.ink; block(tip + wrote - cam + 6, up + b * (1 - pen) / 2, 4, b * pen) }
    // the copy under it: folds, opens to be checked, folds for good and flies to the App
    if (t > 3.46) {
      const slot = { l: APP.w * G.win.w, b: APP.h * G.win.w, x: G.win.x + (APP.x + APP.w / 2) * G.win.w, y: G.win.y + (APP.y + APP.h / 2) * G.win.w }
      const near = go(t, 5.18, 5.56), back = go(t, 5.44, 5.97), big = tall ? 1.04 : Math.min(1.9, w * .8 / slot.l), k = big ** (1 - back), mid = { x: mix(w * .5, slot.x, back), y: mix(G.h * .46, slot.y, back) }
      const seen = smooth(seg(t, 5.46, 5.74)), x0 = mid.x - k * (APP.x + APP.w / 2) * G.win.w, y0 = mid.y - k * (APP.y + APP.h / 2) * G.win.w
      win.style.opacity = seen.toFixed(3); win.style.transform = `translate(${(x0 - G.win.x).toFixed(2)}px, ${(y0 - G.win.y).toFixed(2)}px) scale(${k.toFixed(4)})`
      if (seen) { c.globalAlpha = seen; c.fillStyle = paint.slot; c.fillRect(x0 + .034 * G.win.w * k, y0 + .13 * G.win.w * k, .52 * G.win.w * k, .2 * G.win.w * k); c.globalAlpha = 1 } // the place in the window is empty until the strip is there
      const R = between(at(G.lu, low, G.lb, b), { ...mid, l: slot.l * k, b: slot.b * k, turn: 0 }, near)
      const blue = two.map((q, i) => { const o = q.late * .1; return t < 4.05 ? go(t, 3.7 + o, 3.84 + o) : t < 5.08 ? 1 - go(t, 4.12 + .1 - o, 4.24 + .1 - o) : go(t, 5.18 + o, 5.32 + o) }), flatBlue = t < 4.05 ? go(t, 3.78, 3.95) : t < 5.08 ? 1 - go(t, 4.08, 4.22) : go(t, 5.26, 5.44)
      drawStrip(c, R, { flat: mix(FLAT, APP.flat, near), side: mix(side, 1, near), depth: Math.max(4, R.b * mix(.055, .068, near)), weight: two.map((q, i) => (i < APP.pleats ? 1 : 1 - near)), shut: two.map((q) => q.v), blue, whole: flatBlue, cells: G.part, r: Math.min(12, R.b * .09) * near }, paint)
    }
    const line = seg(t, 4.44, 4.5) * (1 - seg(scan, uc, uc + .02 * U)); if (line) { c.globalAlpha = line; c.fillStyle = paint.ink; block(scan - 1, up - 16, 2, low + b - up + 32); c.globalAlpha = 1 }
    const past = Math.max(0, cam - U * .1); push(facts[0], (3 - t) * U * .035 - past * past / (past + U * .12) * .9); push(facts[1], (4 - t) * U * .09); push(facts[2], (5 - t) * U * .06); push(appText, (6 - Math.min(t, 6)) * U * .1)
    // going back, a text is gone before the picture needs its place
    facts[2].style.opacity = seg(t, 4.26, 4.36); appText.style.opacity = seg(t, 5.62, 5.78)
    idle.style.setProperty('--run', go(t, 3.28, 3.62).toFixed(4))
  }

  // the film is on a folded strip too: it opens as it comes in, and folds as it goes
  const screenplay = (t) => {
    const { w, full, tall, end, flat } = G, on = t > 6 && t < 8
    film.style.visibility = on ? 'visible' : 'hidden'; app.style.visibility = t < 6.99 ? 'visible' : 'hidden'; root.classList.toggle('past', t >= 6.99)
    if ((t < 6.6 || t > 7.4) && shows) { shows = false; film.querySelector('video')?.pause() } else if (t > 6.9 && t < 7.1) shows = true
    if (!on) return
    const enter = seg(t, 6, 7), leave = seg(t, 7, 8), n = FILM, rest = end - flat, half = rest / n / 2
    const q = Array.from({ length: n }, (_, i) => 1 - io(clamp(seg(enter, .34, 1) * 1.6 - i / (n - 1) * .6)) + io(clamp(seg(leave, 0, .62) * 1.6 - (n - 1 - i) / (n - 1) * .6)))
    const length = flat + q.reduce((s, v) => s + half * 2 * Math.cos(Math.acos(1 / 4) * v), 0), far = leave ? length - smooth(seg(leave, .3, 1)) * (flat + rest / 4 + 40) : end + (1 - Math.sin(seg(enter, 0, .82) * Math.PI / 2)) * (flat + rest / 4)
    r.setTransform(1, 0, 0, 1, 0, 0); r.clearRect(0, 0, sheet.width, sheet.height)
    if (tall) r.setTransform(0, -G.dpr, G.dpr, 0, 0, far * G.dpr); else r.setTransform(-G.dpr, 0, 0, G.dpr, far * G.dpr, 0)
    const b = tall ? w : full
    drawStrip(r, { x: end / 2, y: b / 2, l: end, b: b + .5, turn: 0 }, { flat: flat / end, side: 1, depth: Math.min(34, b * .045), weight: q.map(() => 1), shut: q, blue: q.map(() => 1), whole: 1, cells: [], r: 0 }, RED)
    const box = poster(); if (box) box.style.translate = tall ? `0 ${(far - end).toFixed(2)}px` : `${(far - end).toFixed(2)}px 0`
    push(filmText, ((1 - enter) * .16 - leave * .3) * end); push(app, -smooth(enter) * end * .34)
    filmText.style.opacity = seg(enter, .66, .8); film.style.pointerEvents = t > 6.9 && t < 7.15 ? 'auto' : 'none'
  }

  const render = (now, still, grow) => {
    const t = T
    for (const [el, a, b] of said) { const s = t < a ? 'before' : t >= b ? 'after' : 'on'; if (el.dataset.s !== s) el.dataset.s = s }
    const gone = t > 1.97 ? 1 - Math.min(1, hover * 1.2 - .2 > 0 ? hover * 1.2 - .2 : 0) : one.reduce((s, q) => s + clamp(q.v), 0) / PLEATS, wipe = go(t, 1.78, 1.95), R = t < 2 ? sheetAt(t) : G.shut
    if (t <= 2) {
      const P = t < 1.42 ? R : G.whole, shift = G.tall ? P.u - G.under.u : P.v - G.under.v // the sheet pushes its heading out
      field.draw({ grow, now: now / 1000, lit: seg(t, 0, .4), picked, sort: seg(t, .06, .95), close: go(t, 1.02, 1.28), wipe, shut: one.map((q) => q.v), blue: one.map((q) => seg(q.base, .5, .96)), depth: R.b * .055,
        to: G.tall ? { at: R.u, length: R.l, across: R.v, width: R.b } : { at: R.u, length: R.l, across: R.v, width: R.b } })
      same.style.translate = names.style.translate = `0 ${shift.toFixed(2)}px`; gauge.style.transform = ''; gauge.style.opacity = 1; win.style.opacity = 0
    } else field.clear()
    gauge.style.visibility = t > 1.43 && t < 2.24 ? 'visible' : 'hidden'
    act(t, still ? now % 1060 < 560 : true); screenplay(t)
    const away = go(t, 0, .5); words.style.translate = `0 ${(-(G.begin + 60) * away).toFixed(2)}px`; words.style.visibility = away < 1 ? 'visible' : 'hidden'
    const text = (53.5 - 38.2 * gone).toFixed(1); if (shown !== text) { shown = text; for (const n of disk) n.textContent = text; saved.textContent = (38.2 * gone).toFixed(1) }
    stage.style.setProperty('--wipe', wipe.toFixed(4)); stage.classList.toggle('done', t > 1.93 && t < 2.06)
    const there = t > 5.985; if (there !== inside) { inside = there; stage.classList.toggle('landed', there); if (there) landed() }
    if (t > 4 && !warm) { warm = true; soon() }
  }

  // from the place of the page to the moment, and back
  const moment = (y) => { let left = y / G.full; for (const [l, a, b] of TRACK) { if (left < l) { const k = left / l; return mix(a, b, mix(k, smooth(k), .45)) } left -= l } return 8 }
  const spot = (t) => { let a = 0, b = SCREENS * G.full; if (t >= 8) return b; for (let i = 0; i < 40; i++) { const m = (a + b) / 2; if (moment(m) < t) a = m; else b = m } return b }
  const tick = (now) => {
    const dt = Math.min(.034, (now - last) / 1000 || .016), goal = moment(place()); last = now
    if (!born) { born = goal > .02 ? now - 9999 : now; T = goal }
    for (let n = 0; n < 2; n++) { speed += ((goal - T) * 300 - speed * 34) * dt / 2; T += speed * dt / 2 }
    if (Math.abs(goal - T) < 3e-4 && Math.abs(speed) < 4e-3) { T = goal; speed = 0 }
    if (hover && Math.abs(T - 2) > .03) point(0)
    if (pick < 0 && now - born > 900) pick = FIRST
    const grow = seg(now - born, 0, 1700); let moving = T !== goal || grow < 1 || pick < 0
    picked.forEach((v, i) => { const to = i && i === pick ? 1 : 0; if (v !== to) { picked[i] = Math.abs(to - v) < .01 ? to : v + (to - v) * (1 - Math.exp(-dt * (to ? 9 : 5))); moving = true } })
    const spring = (list, base, open) => list.forEach((q, i) => {
      q.base = base(q, i); const to = q.base * (1 - open)
      for (let n = 0; n < 2; n++) { q.s += ((to - q.v) * q.k - q.s * 22) * dt / 2; q.v += q.s * dt / 2 }
      if (Math.abs(to - q.v) < 4e-4 && Math.abs(q.s) < 4e-3) { q.v = to; q.s = 0 } else moving = true
    })
    spring(one, (q) => io(clamp(seg(T, 1.36, 1.92) * 1.75 - q.late * .75)), hover)
    spring(two, (q, i) => T < 4.04 ? io(clamp(seg(T, 3.66, 3.98) * 1.7 - q.late * .7)) : T < 5.08 ? 1 - io(clamp(seg(T, 4.08, 4.44) * 1.7 - (1 - q.late) * .7)) : io(clamp(seg(T, 5.12, 5.5) * 1.7 - q.late * .7)), 0)
    const caret = !moving && T > 2.36 && T < 3.6, drift = T < .9 // the lines are never quite still
    if (moving || dirty || caret || drift) render(now, !moving, grow)
    dirty = false
    if ((moving || drift) && !document.hidden) requestAnimationFrame(tick); else { busy = false; if (caret && !document.hidden) setTimeout(wake, 265) }
  }
  const wake = () => { if (!busy && G) { busy = true; last = performance.now(); requestAnimationFrame(tick) } }
  // pointing at the strip loosens it, pressing it opens it
  const point = (v) => { hover = v; strip.setAttribute('aria-pressed', v === 1 ? 'true' : 'false'); wake() }
  strip.addEventListener('pointerenter', (e) => e.pointerType === 'mouse' && hover < 1 && point(.14))
  strip.addEventListener('pointerleave', (e) => e.pointerType === 'mouse' && point(0))
  strip.addEventListener('click', () => point(hover === 1 ? 0 : 1))
  // at the start one repeated piece is lit in every line; pointing at another lights that one instead
  addEventListener('pointermove', (e) => { if (e.pointerType !== 'mouse' || !G || T > .02) return; const k = field.under(e.clientX, e.clientY - stage.getBoundingClientRect().top); if (k && k !== pick) { pick = k; wake() } })
  document.addEventListener('visibilitychange', wake); addEventListener('scroll', wake, { passive: true })
  dark.addEventListener('change', () => { colours(); dirty = true; wake() })
  colours()
  return {
    layout: () => { layout(); wake() }, wake, moment, spot, follow: (f) => { place = f }, end: () => SCREENS * G.full,
    // where the page should come to rest when it was let go at y, moving in direction `way`
    rest(y, way) {
      if (y >= SCREENS * G.full) return y
      const t = moment(y); if (RESTS.some(([a, b]) => t >= a && t <= b)) return y
      const i = RESTS.findIndex(([a]) => a > t), back = spot(RESTS[i - 1][1]), on = spot(RESTS[i][0]), k = (y - back) / (on - back)
      return (way > 0 ? k > .08 : way < 0 ? k > .92 : k > .5) ? on : back
    },
    // after a jump the picture is simply there
    settle() { last = performance.now(); T = moment(place()); speed = 0; born ||= last - 9999; for (const q of one) { q.s = 0; q.v = T >= 1.92 ? 1 : 0 } for (const q of two) { q.s = 0; q.v = T >= 3.98 && T < 4.1 || T > 5.5 ? 1 : 0 } dirty = true; tick(last) },
  }
}
