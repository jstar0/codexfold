// The strip on a canvas, by the same rules as `FoldGauge.swift`: a flat part, and pleats that take a quarter of what they hold.
import { clamp, FLAT, PLEATS } from './field.js'

const SHUT = Math.acos(1 / 4)
export const SHUT_WIDTH = FLAT + (1 - FLAT) / 4

const quad = (c, x0, y0, x1, y1, b) => { c.beginPath(); c.moveTo(x0, y0); c.lineTo(x1, y1); c.lineTo(x1, y1 + b); c.lineTo(x0, y0 + b); c.fill() }

// R: middle, length when open, breadth and turn. Returns how much of the length the strip takes.
export function drawStrip(c, { x, y, l, b, turn }, { flat, side, depth, weight, shut, blue, whole, cells, r = Math.min(12, b * .09) }, paint) {
  const F = flat * l, sum = weight.reduce((a, v) => a + v, 0), P = [], plain = whole >= 1 && blue.every((v) => v >= 1)
  let at = F
  weight.forEach((v, i) => { const a = SHUT * shut[i], half = (l - F) * v / sum / 2, w = half * Math.cos(a), d = depth * side * Math.sin(a); P.push([at, w, 0, d, half], [at + w, w, d, 0, half]); at += w * 2 })
  c.save(); c.translate(x, y); c.rotate(turn); c.translate(-l / 2, -b / 2)
  if (!plain) {
    // what is inside, in its own colours
    const half = (l - F) / PLEATS / 2
    c.save(); c.beginPath(); c.roundRect(0, -b, l + 2, b * 3, 0); c.clip()
    let s = 0
    for (const [k, share] of cells) {
      let from = s; const to = s + share * l; s = to; c.fillStyle = paint.lines[k]
      while (to - from > .01) {
        const p = from < F - .01 ? -1 : Math.min(PLEATS * 2 - 1, Math.floor((from - F) / half + 1e-4)), end = Math.min(to, p < 0 ? F : F + (p + 1) * half)
        if (p < 0) { if (from < r) { c.beginPath(); c.roundRect(from, 0, end - from + .8, b, [r, 0, 0, r]); c.fill() } else c.fillRect(from, 0, end - from + .8, b) } else {
          const [px, w, d0, d1] = P[p], u = (from - F - p * half) / half, v = (end - F - p * half) / half; quad(c, px + u * w, d0 + (d1 - d0) * u, px + v * w + .8, d0 + (d1 - d0) * v, b)
        }
        from = end
      }
    }
    c.restore()
  }
  if (whole > 0) { c.globalAlpha = whole; c.fillStyle = paint.fold; c.beginPath(); c.roundRect(0, 0, F + .8, b, [r, 0, 0, r]); c.fill() }
  P.forEach(([px, w, d0, d1], i) => {
    const k = clamp(blue[i >> 1]); if (!k || w < .01) return
    const q = clamp(shut[i >> 1])
    if (q < 1) { c.globalAlpha = k; c.fillStyle = paint.was; quad(c, px, d0, px + w + .8, d1, b) }
    c.globalAlpha = k * q; c.fillStyle = i % 2 ? paint.back : paint.front; quad(c, px, d0, px + w + .8, d1, b)
  })
  c.restore()
  return at
}
