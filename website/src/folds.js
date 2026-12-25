// The end of the page is the strip itself: it folds as the last screen comes in.
import { clamp, io, seg } from './field.js'
import { drawStrip } from './strip.js'

export function ending(dark) {
  const end = document.querySelector('.end'), canvas = Object.assign(document.createElement('canvas'), { className: 'end-strip' }), c = canvas.getContext('2d'), root = document.documentElement
  const SEEN = 6, q = Array.from({ length: SEEN }, () => ({ v: 0, s: 0 })); let paint, busy = false, last = 0, w = 0, h = 0, born = false
  document.querySelector('.end-strip').replaceWith(canvas); canvas.setAttribute('aria-hidden', 'true')
  const colours = () => { const css = (k) => getComputedStyle(root).getPropertyValue(k).trim(); paint = { fold: css('--fold'), front: css('--back'), back: css('--front'), was: css('--was') } }
  const layout = () => { w = end.clientWidth; h = end.clientHeight; const dpr = Math.min(2, devicePixelRatio || 1); canvas.width = w * dpr; canvas.height = h * dpr; c.setTransform(dpr, 0, 0, dpr, 0, 0) }
  const tick = (now) => {
    const dt = Math.min(.034, (now - last) / 1000 || .016), p = clamp((innerHeight - end.getBoundingClientRect().top) / Math.min(h, innerHeight)); last = now; end.dataset.s = p > .55 ? 'on' : 'before'
    let moving = false
    q.forEach((o, i) => { const to = io(clamp(seg(p, .35, 1) * 1.6 - (SEEN - 1 - i) / (SEEN - 1) * .6)); if (!born) o.v = to; o.s += ((to - o.v) * (120 + i * 12) - o.s * 17) * dt; o.v += o.s * dt; if (Math.abs(to - o.v) < 5e-4 && Math.abs(o.s) < 5e-3) { o.v = to; o.s = 0 } else moving = true })
    born = true; c.clearRect(0, 0, w, h)
    const flat = .78 * w, l = flat + .22 * w * 4, depth = Math.min(30, h * .05)
    drawStrip(c, { x: l / 2, y: h / 2 + 20, l, b: h + 40, turn: 0 }, { flat: flat / l, side: 1, depth, weight: Array(SEEN).fill(1), shut: q.map((o) => o.v), blue: Array(SEEN).fill(1), whole: 1, r: 0 }, paint)
    if (moving) requestAnimationFrame(tick); else busy = false
  }
  const wake = () => { if (!busy && end.getBoundingClientRect().top < innerHeight * 1.1) { busy = true; last = performance.now(); requestAnimationFrame(tick) } }
  addEventListener('scroll', wake, { passive: true }); addEventListener('resize', () => { layout(); wake() }); dark.addEventListener('change', () => { colours(); wake() })
  colours(); layout(); wake()
}
