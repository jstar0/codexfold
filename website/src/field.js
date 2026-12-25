// The opening picture: 3,111 sessions as lines, longest first. Every line keeps to its own lane while the same
// content slides together, the lanes close up into one sheet, and the sheet folds into the strip.
// On a wide screen the lanes are rows and the sheet folds sideways; on a phone they are columns and it folds upwards.
import { sizes } from './sizes.js'

export const FLAT = 15.3 / 53.5, PLEATS = 11
const PANELS = PLEATS * 2, PW = (1 - FLAT) / PANELS, SHUT = Math.acos(1 / 4)
export const clamp = (v, a = 0, b = 1) => Math.min(b, Math.max(a, v))
export const seg = (v, a, b) => clamp((v - a) / (b - a))
export const io = (q) => (q < .5 ? 4 * q * q * q : 1 - (2 - 2 * q) ** 3 / 2)

// Where every kind of content ends up on the sheet: [from, to, colour].
// Left of FLAT: what is in one session only, then one copy of each repeat. Right: the further copies, whole pleats each.
const COPY = .011, bands = [[0, FLAT - 5 * COPY, 0]]
for (let c = 0; c < 5; c++) bands.push([FLAT - (5 - c) * COPY, FLAT - (4 - c) * COPY, c + 1])
export const groups = []
let at = 0
;[3, 3, 2, 2, 1].forEach((n, c) => {
  const band = [FLAT + at * 2 * PW, FLAT + (at + n) * 2 * PW, c + 1]
  bands.push(band); groups.push(band); at += n
})

function random(seed) {
  return () => {
    seed = (seed + 0x6D2B79F5) | 0
    let t = Math.imul(seed ^ (seed >>> 15), 1 | seed)
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

// lanes of length px each. Returns [start, length, end, share, lane, colour, panel, 0] for every piece.
function lay(lanes, length) {
  const rnd = random(3111), list = [...sizes].sort((a, b) => b - a), least = 2, gap = 2, room = lanes * length, out = []
  let lo = 0, hi = room / list.reduce((a, b) => a + b, 0)
  for (let i = 0; i < 40; i++) {
    const k = (lo + hi) / 2
    if (list.reduce((s, v) => s + Math.max(least, v * k) + gap, 0) > room) hi = k; else lo = k
  }
  let next = 0, left = 0
  for (let lane = 0; lane < lanes; lane++) {
    // the sessions run on like text: what does not fit continues in the next lane
    const runs = []
    let x = 0, ink = 0
    while (x < length - .5) {
      if (left < .01) { if (next >= list.length) break; left = Math.max(least, list[next++] * lo) }
      const len = Math.min(left, length - x)
      runs.push([x, len]); ink += len; left -= len; x += len + (left < .01 ? gap : 0)
    }
    if (!runs.length) break
    if (lane === lanes - 1) { const last = runs[runs.length - 1], more = Math.max(0, length - last[0] - last[1]); last[1] += more; ink += more }
    // every lane holds each colour in the same proportion, in pieces of any order
    const parts = []
    bands.forEach(([from, to, colour], i) => {
      let rest = to - from, pos = from
      while (rest > 1e-9) {
        let cut = rest * length < 70 ? rest : Math.min(rest, (40 + 260 * rnd() ** 1.6) / length)
        if ((rest - cut) * length < 24) cut = rest
        parts.push([pos, cut, colour, Math.floor(rnd() * 3)]); pos += cut; rest -= cut
      }
    })
    for (let i = parts.length - 1; i > 0; i--) { const j = Math.floor(rnd() * (i + 1)); [parts[i], parts[j]] = [parts[j], parts[i]] }
    for (let i = 1; i < parts.length; i++) if (parts[i][2] === parts[i - 1][2]) { const j = (i + 2 + Math.floor(rnd() * (parts.length - 3))) % parts.length; [parts[i], parts[j]] = [parts[j], parts[i]] }
    let r = 0, used = 0
    for (let [pos, cut, colour, tone] of parts) while (cut > 1e-7 && r < runs.length) {
      const panel = pos >= FLAT - 1e-7 ? Math.min(PANELS - 1, Math.floor((pos - FLAT) / PW + 1e-5)) : -1
      const edge = panel < 0 ? 1 : FLAT + (panel + 1) * PW, step = Math.min(cut, (runs[r][1] - used) / ink, Math.max(1e-6, edge - pos))
      out.push(runs[r][0] + used, step * ink, pos, step, lane, colour, panel, tone)
      pos += step; cut -= step; used += step * ink
      if (runs[r][1] - used < 1e-4) { r++; used = 0 }
    }
  }
  // drawn from left to right, so that every colour ends in a clean edge
  const order = Array.from({ length: out.length / 8 }, (_, i) => i).sort((a, b) => out[a * 8 + 2] - out[b * 8 + 2])
  return order.flatMap((i) => out.slice(i * 8, i * 8 + 8))
}

const VS = `#version 300 es
layout(location=0) in vec2 q; layout(location=1) in vec4 a; layout(location=2) in vec4 b;
uniform vec2 V; uniform vec4 A, B; uniform float lanes, line, sorted, close, grow, depth, wipe, now; uniform bool tall;
uniform vec4 P[${PANELS}]; uniform vec2 Q[${PANELS}]; uniform vec3 C[6], G[3], K[4]; uniform float lit, H[6];
out vec4 col; out vec2 at; flat out vec4 box;
float ease(float t){ return t<.5?8.*t*t*t*t:1.-pow(2.-2.*t,4.)/2.; }
void main(){
  bool solid=b.y>8.5; int n=int(b.z); float F=${FLAT.toFixed(8)}, D=${PW.toFixed(8)}, order=b.x/lanes;
  float t=solid?1.:ease(clamp(sorted*1.75-order*.75,0.,1.)), th=mix(line,1.06,solid?1.:close);
  float s=a.z+q.x*a.w, c=solid?q.y:(b.x+(1.-th)*.5+q.y*th)/lanes, up=0., deep=0.;
  if(n>=0){ float l=clamp((s-F-float(n)*D)/D,0.,1.); s=P[n].x+l*P[n].y; up=mix(P[n].z,P[n].w,l); deep=clamp(abs(P[n].w-P[n].z)/max(1.,P[n].y*A.w),0.,1.); }
  // the lines are written from their beginning when the page opens
  float edge=1.-pow(1.-clamp(grow*1.5-order*.5,0.,1.),4.);
  float s0=min(a.x+q.x*a.y,edge*A.y), c0=B.x+(b.x+(1.-line)*.5+q.y*line)*B.y;
  float s1=A.z+s*A.w+q.x*.7, c1=B.z+c*B.w+up*depth;
  float sway=sin(now*.62+b.x*.33)*11.+sin(now*.27-b.x*.13)*9.;
  float S=mix(A.x+s0+sway,s1,t), X=mix(c0,c1,t);
  vec2 p=tall?vec2(X,S):vec2(S,X); at=vec2(S-A.z,X-B.z); box=vec4(0.);
  bool front=(n&1)==0;
  if(solid){
    vec3 k=n<0?K[0]:mix(K[3],front?K[1]:K[2],Q[n].x); col=vec4(k,1.)*(n<0?1.:Q[n].y);
    if(n<0)box=vec4(F*A.w*(1.-wipe),B.w,0.,1.);
  } else { vec3 k=mix(G[int(b.w)],C[int(b.y)],max(H[int(b.y)],smoothstep(0.,1.,clamp(lit*2.2-order*1.2,0.,1.)))); if(n>=0)k=front?mix(k,k*.7,deep):mix(k,mix(k,vec3(1.),.24),deep); col=vec4(k,1.); }
  gl_Position=vec4(p.x/V.x*2.-1.,1.-p.y/V.y*2.,0.,1.);
}`
// the flat part turns blue from the pleats inwards
const FS = `#version 300 es
precision highp float; in vec4 col; in vec2 at; flat in vec4 box; out vec4 o;
void main(){ float k=1.; if(box.w>0.){ float f=max(fwidth(at.x),fwidth(at.y)); if(box.x>.5)k=clamp((at.x-box.x)/f,0.,1.); vec2 d=max(vec2(box.z-at.x,max(box.z-at.y,at.y-box.y+box.z)),0.); if(d.x>0.&&d.y>0.)k*=clamp(.5-(length(d)-box.z)/f,0.,1.); } o=col*k; }`

export function createField(canvas) {
  const gl = canvas.getContext('webgl2', { antialias: true, alpha: true, premultipliedAlpha: true, powerPreference: 'low-power' })
  if (!gl) return null
  const buf = gl.createBuffer(), quad = gl.createBuffer(), prog = gl.createProgram()
  gl.bindBuffer(gl.ARRAY_BUFFER, quad); gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([0, 0, 1, 0, 0, 1, 1, 1]), gl.STATIC_DRAW)
  for (const [type, src] of [[gl.VERTEX_SHADER, VS], [gl.FRAGMENT_SHADER, FS]]) {
    const s = gl.createShader(type); gl.shaderSource(s, src); gl.compileShader(s)
    if (!gl.getShaderParameter(s, gl.COMPILE_STATUS)) throw Error(gl.getShaderInfoLog(s))
    gl.attachShader(prog, s)
  }
  gl.linkProgram(prog); gl.useProgram(prog)
  const U = new Proxy({}, { get: (c, k) => (c[k] ??= gl.getUniformLocation(prog, k)) })
  let count = 0, vao, G, colours, line, kept = []
  return {
    // Everything in css px. from: where the lanes lie at first. to: the sheet, the same size from flat to folded.
    layout({ w, h, tall, pitch, thick, lanes, from }) {
      const dpr = Math.min(2, devicePixelRatio || 1)
      canvas.width = Math.round(w * dpr); canvas.height = Math.round(h * dpr); gl.viewport(0, 0, canvas.width, canvas.height)
      const pieces = kept = lay(lanes, from.length), solid = [0, 0, 0, FLAT, 0, 9, -1, 0]
      for (let i = 0; i < PANELS; i++) solid.push(0, 0, FLAT + i * PW, PW, 0, 9, i, 0)
      const all = new Float32Array(pieces.length + solid.length); all.set(pieces); all.set(solid, pieces.length)
      count = all.length / 8; line = thick; G = { w, h, tall, lanes, pitch, from }
      vao = gl.createVertexArray(); gl.bindVertexArray(vao)
      gl.bindBuffer(gl.ARRAY_BUFFER, quad); gl.enableVertexAttribArray(0); gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0)
      gl.bindBuffer(gl.ARRAY_BUFFER, buf); gl.bufferData(gl.ARRAY_BUFFER, all, gl.STATIC_DRAW)
      for (const i of [1, 2]) { gl.enableVertexAttribArray(i); gl.vertexAttribPointer(i, 4, gl.FLOAT, false, 32, (i - 1) * 16); gl.vertexAttribDivisor(i, 1) }
      return count
    },
    colours(c) { colours = c },
    // which colour lies at a point of the stage while the lines are where they began
    under(x, y) {
      const s = (G.tall ? y : x) - G.from.at, lane = Math.floor(((G.tall ? x : y) - G.from.across) / G.pitch)
      for (let i = 0; i < kept.length; i += 8) if (kept[i + 4] === lane && s >= kept[i] && s < kept[i] + kept[i + 1]) return kept[i + 5]
      return 0
    },
    clear() { gl.clearColor(0, 0, 0, 0); gl.clear(gl.COLOR_BUFFER_BIT) },
    // to: where the sheet is. now: seconds, for the drift. picked: how far each colour is lit because the pointer is on it. grow, lit, sort, close, wipe: 0 to 1. shut and blue: one value for each pleat, first the one next to the flat part.
    draw({ grow, now, lit, picked, to, depth, sort, close, wipe, shut, blue }) {
      const P = [], Q = []
      let X = FLAT
      for (let i = 0; i < PLEATS; i++) {
        const a = SHUT * shut[i], half = PW * Math.cos(a), up = Math.sin(a)
        P.push(X, half, 0, up, X + half, half, up, 0); X += half * 2
        const q = clamp(shut[i]); Q.push(q, blue[i], q, blue[i])
      }
      const rgb = (v) => [(v >> 16 & 255) / 255, (v >> 8 & 255) / 255, (v & 255) / 255], { w, h, tall, lanes, pitch, from } = G
      gl.clearColor(0, 0, 0, 0); gl.clear(gl.COLOR_BUFFER_BIT); gl.enable(gl.BLEND); gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA)
      gl.useProgram(prog); gl.bindVertexArray(vao)
      gl.uniform2f(U.V, w, h); gl.uniform1i(U.tall, tall ? 1 : 0); gl.uniform1f(U.lanes, lanes); gl.uniform1f(U.line, line); gl.uniform1f(U.depth, depth); gl.uniform1f(U.now, now % 4000)
      gl.uniform4f(U.A, from.at, from.length, to.at, to.length); gl.uniform4f(U.B, from.across, pitch, to.across, to.width)
      gl.uniform1f(U.grow, grow); gl.uniform1f(U.lit, lit); gl.uniform1fv(U.H, picked); gl.uniform3fv(U.G, colours.quiet.flatMap(rgb)); gl.uniform1f(U.sorted, sort); gl.uniform1f(U.close, close); gl.uniform1f(U.wipe, wipe)
      gl.uniform4fv(U.P, P); gl.uniform2fv(U.Q, Q); gl.uniform3fv(U.C, colours.lines.flatMap(rgb)); gl.uniform3fv(U.K, colours.strip.flatMap(rgb))
      // the last pieces in the buffer are the blue strip; before anything is blue they are left out
      gl.drawArraysInstanced(gl.TRIANGLE_STRIP, 0, 4, blue.some((v) => v > 0) || wipe > 0 ? count : count - 1 - PANELS)
      return X
    },
  }
}
