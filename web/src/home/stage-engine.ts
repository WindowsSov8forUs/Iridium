// The home page's stage: its line, the faces on it, the waves let go over it and the ring of one being
// gathered, drawn on the graphics card in a worker of its own (kumo, 2026-12-22: 卡). The page's thread
// only says where the hand is, so nothing it does (a list drawn, an answer read) holds this up, and none
// of this makes it work its styles out again. balls.ts moves the faces; this steps it, always by the
// same step, and draws what lies between the last two. On a Mac's WebKit, where a worker's picture costs more
// than all the page's work, and where a worker cannot draw, it runs in the page (planet.js, craft).
import { dwell } from "../../../internal/webapp/web/planet.js";
import { SIZE, STEP, drag, find, front, grab, letGo, loose, makeWorld, release, step, swell, unwear, waveLen, waveStrength, wear, type Ball, type Scene, type Who } from "./balls";
import { across, lineOf, type Line } from "./line";

/** What the page says. Places are in the stage's own px. */
export type Tell = {
  canvas?: OffscreenCanvas;
  /** Its size and the screen's density; the line's box in it. */
  size?: [number, number, number];
  box?: { x: number; y: number; w: number; h: number; top: number };
  days?: number[];
  /** Who may walk; none: the line alone. away: those a planet wears. */
  pool?: Who[];
  away?: string[];
  /** The colours, as the page has them. */
  ink?: { a: string; b: string; paper: string };
  dark?: boolean;
  calm?: boolean;
  /** An agent is at work: today's dot breathes quicker. */
  busy?: boolean;
  on?: boolean;
  /** Said back (drawn) once it is drawn with this. */
  turn?: number;
  /** The planet over the line: one held still on it goes on it. */
  planet?: { x: number; y: number; r: number } | null;
  /** A face's picture. bare: a logo, not cut round. */
  face?: { key: string; pic: ImageBitmap; bare: boolean };
  grab?: { key: string; x: number; y: number; touch: boolean };
  move?: { x: number; y: number };
  drop?: { vx: number; vy: number };
  /** The planet has it; it came off (held: in the hand). */
  wear?: string;
  unwear?: { who: Who; x: number; y: number; held: boolean; touch: boolean };
  /** A wave gathered at the hand (big: thumb-sized on a phone / under a finger), let go there, or not. */
  press?: { x: number; y: number; big?: boolean };
  free?: boolean;
};
/** What it says to the page. */
export type Said = {
  none?: true;
  /** It can draw here. */
  up?: true;
  /** The graphics card let go of it. */
  lost?: true;
  /** A frame of what was told with that turn is there. */
  drawn?: number;
  /** One came on whose picture it has not. */
  want?: string;
  /** Where they are (the page finds what is under the hand by it): a few times a second. */
  at?: { key: string; x: number; y: number; vx: number; vy: number; free: boolean; had: boolean }[];
  /** One was held still on the planet long enough, at (x, y). */
  stick?: { key: string; x: number; y: number };
};

/** A wave is gathered from TAP on (a tap makes none), each of TIERS concentric rings filling in TIER
 *  (1/3 of the old 2 s charge) up to WHOLE; holding a face still on the planet sticks it in STICK_MS (1.5 s). */
export const TIERS = 3, TAP = 0.12, TIER = 0.6, WHOLE = TAP + TIERS * TIER, STICK_MS = 1500;
/** How many rings are gathered after s (0 … TIERS; 0 for a tap). */
export const charge = (s: number) => (s < TAP ? 0 : Math.min(TIERS, (s - TAP) / TIER));
/** How strong the wave is that was gathered for s (0 … TIERS, growing stronger through all three tiers). */
export const strength = (s: number) => {
  const u = charge(s);
  if (!u) return 0;
  const full = Math.floor(u), part = u - full;
  return Math.min(TIERS, (full ? full : 0.15) + (full ? 1 : 0.85) * part ** 1.15);
};

/** One held still over the planet, how far a hand may waver (px): a finger more than a mouse; a finger
 *  hides the face under it, so there it is drawn this much higher. How much of the line moves in a wave. */
const STILL = { touch: 28, mouse: 16 }, OVER_FINGER = 40, HEAVE = 15;
const SPARKS = 6, TAU = Math.PI * 2;

const QUAD = `#version 300 es
precision highp float;uniform vec2 view;uniform vec4 at;uniform vec4 m;out vec2 p;void main(){p=(vec2(gl_VertexID&1,gl_VertexID>>1)*2.-1.)*at.zw;gl_Position=vec4((at.xy+mat2(m)*p)/view*vec2(2,-2)+vec2(-1,1),0,1);}`;
// A face: its soft shade, its rim of paper, its picture cut round.
const FACE = `#version 300 es
precision highp float;in vec2 p;out vec4 o;uniform sampler2D pic;uniform vec3 paper;uniform vec4 f;uniform float px,r;
void main(){vec2 q=p/r;float d=length(p),a=0.;vec4 c=vec4(0);
 if(f.y>.5){vec2 u=q*.5+.5;c=texture(pic,vec2(u.x,u.y))*step(abs(q.x),1.)*step(abs(q.y),1.);float s=texture(pic,vec2(u.x,u.y-.05),2.).a*.2*step(abs(q.x),1.);o=c+vec4(0,0,0,s)*(1.-c.a);}
 else{float s=.2*(1.-smoothstep(-1.5,3.5,length(p-vec2(0,1.2))-r-1.));o=vec4(0,0,0,s);a=clamp((r+1.5-d)/px+.5,0.,1.);o=vec4(paper*a,a)+o*(1.-a);
  a=clamp((r-d)/px+.5,0.,1.);c=texture(pic,q*.5+.5);c=vec4(c.rgb+paper*(1.-c.a),1.)*a;o=c+o*(1.-a);}
 o*=f.x;}`;
// A disc, a ring, an arc of one, a glow.
const DISC = `#version 300 es
precision highp float;in vec2 p;out vec4 o;uniform vec4 c,g;uniform float px;
void main(){float d=length(p),a;if(g.w>1.5)a=pow(max(0.,1.-d/g.x),1.6);else a=clamp((g.x-abs(d-g.y))/px+.5,0.,1.);
 if(g.w<1.){float t=fract(atan(p.x,-p.y)/6.2831853);vec2 h=vec2(sin(g.w*6.2831853),-cos(g.w*6.2831853))*g.y;a*=t<g.w?1.:0.;a=max(a,clamp((g.x-min(length(p-h),length(p-vec2(0,-g.y))))/px+.5,0.,1.)*step(.001,g.w));}
 o=vec4(c.rgb,1)*c.a*a;}`;
const LINE = `#version 300 es
precision highp float;layout(location=0)in vec4 v;uniform vec2 view;uniform float half_;out vec2 q;out float d,top;void main(){float s=float(gl_VertexID&1)*2.-1.;vec2 n=v.zw;q=v.xy;d=s;top=v.y;if(half_>0.){d=s*(half_+1.);q+=n*d;}else if(s>0.)q.y=-half_;gl_Position=vec4(q/view*vec2(2,-2)+vec2(-1,1),0,1);}`;
const STROKE = `#version 300 es
precision highp float;in vec2 q;in float d,top;out vec4 o;uniform float half_,px,drawn;uniform vec4 a,b,paper;uniform vec4 box;
void main(){float u=(q.x-box.x)/box.z,k=clamp((u-.15)/.7,0.,1.);vec4 c=mix(a,b,k);float e=smoothstep(0.,.18,u)*smoothstep(0.,.18,1.-u);
 if(paper.a>0.){o=paper*smoothstep(0.,mix(36.,1.,e),q.y-top);return;}
 if(half_>0.)c.a*=e*clamp((half_-abs(d))/px+.5,0.,1.)*smoothstep(0.,.02,drawn-u);else{c=b;c.a*=.2*e*max(0.,1.-(q.y-box.y)/box.w)*smoothstep(0.,.35,drawn-u*.6-.35);}
 o=vec4(c.rgb*c.a,c.a);}`;
// Waves: no line drawn, the water itself, lit from the upper left (kumo, 2026-12-22: 用波的感觉，不要用线).
const WATER = `#version 300 es
precision highp float;in vec2 p;out vec4 o;uniform vec4 w[6];uniform vec2 l[6];uniform int n;uniform vec3 near,far;uniform float most;
void main(){vec2 g=vec2(0);float h=0.;for(int i=0;i<n;i++){vec2 d=p-w[i].xy;float r=length(d),q=(w[i].z-r)/l[i].x;if(q<-1.||q>2.6)continue;float e=q<0.?(1.+q)*(1.+q)*(1.-2.*q):(1.-q/2.6)*(1.-q/2.6),k=e*w[i].w,t=5.3407*(q+.25);h+=sin(t)*k;g-=cos(t)*k*d/max(r,1.);}
 float s=dot(g,vec2(.6,.8)),a=min(most,abs(s)*most*.95+max(0.,h)*.1);o=vec4((s<0.?near:far)*a,a);}`;

/** Draws the stage on `canvas`; null where there is no WebGL 2. */
export function stage(canvas: HTMLCanvasElement | OffscreenCanvas, say: (m: Said) => void) {
  const gl = canvas.getContext("webgl2", { alpha: true, premultipliedAlpha: true, antialias: false, depth: false, stencil: false, powerPreference: "low-power" }) as WebGL2RenderingContext | null;
  if (!gl) return null;
  const made = (v: string, f: string) => {
    const P = gl.createProgram(), us: Record<string, WebGLUniformLocation | null> = {};
    for (const [t, s] of [[gl.VERTEX_SHADER, v], [gl.FRAGMENT_SHADER, f]] as const) {
      const h = gl.createShader(t)!;
      gl.shaderSource(h, s);
      gl.compileShader(h);
      gl.attachShader(P, h);
    }
    gl.linkProgram(P);
    if (!gl.getProgramParameter(P, gl.LINK_STATUS)) throw Error(`${gl.getProgramInfoLog(P)} ${gl.getAttachedShaders(P)!.map((h) => gl.getShaderInfoLog(h)).join(" ")}`);
    return { P, u: (n: string) => (us[n] ??= gl.getUniformLocation(P, n)) };
  };
  const face = made(QUAD, FACE), disc = made(QUAD, DISC), stroke = made(LINE, STROKE), water = made(QUAD, WATER);
  const none = gl.createVertexArray(), va = gl.createVertexArray(), buf = gl.createBuffer();
  gl.bindVertexArray(va);
  gl.bindBuffer(gl.ARRAY_BUFFER, buf);
  gl.enableVertexAttribArray(0);
  gl.vertexAttribPointer(0, 4, gl.FLOAT, false, 0, 0);
  gl.enable(gl.BLEND);
  gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);

  // A colour as the page says it, in what the card takes.
  const pot = new OffscreenCanvas(1, 1).getContext("2d", { willReadFrequently: true })!;
  const colour = (c: string): number[] => {
    pot.clearRect(0, 0, 1, 1);
    pot.fillStyle = c;
    pot.fillRect(0, 0, 1, 1);
    return [...pot.getImageData(0, 0, 1, 1).data].map((v) => v / 255);
  };

  let W = 1, H = 1, dpr = 1, on = true, dark = false, calm = false, busy = false, box = { x: 0, y: 0, w: 0, h: 0, top: 0 };
  // Colours go over to new ones; the line from its old days to its new.
  let ink = { a: [0, 0, 0, 0], b: [0, 0, 0, 0], paper: [1, 1, 1, 1] }, to = ink;
  let days: number[] = [], from: number[] = [], at = -1e9, most = 1, most0 = 1, born = -1;
  let now = 0, last = -1, left = 0, told = 0, drawn = false, turn = 0;
  // How much of the faces is seen: with none to walk (the decoration turned off) all fade where they are.
  let pool: Who[] = [], planet: Tell["planet"] = null, veil = 1;
  const world = makeWorld(), faces = new Map<string, { t: WebGLTexture; bare: boolean }>(), asked = new Set<string>();
  let hand: { key: string; x: number; y: number; touch: boolean; still: ReturnType<typeof dwell>; up: number; k: number } | null = null;
  let press: { x: number; y: number; since: number; big?: boolean } | null = null;

  // --- the line: a table of its heights, every 2 px, as it lies now (its days going over, a wave under it) ---
  let base = new Float32Array(2), was = new Float32Array(2), is = new Float32Array(2), line: Line | null = null, rate = 0, still = false;
  const read = (t: Float32Array, x: number) => {
    const f = Math.max(0, Math.min(t.length - 1.001, x / 2)), i = f | 0;
    return t[i]! + (t[i + 1]! - t[i]!) * (f - i);
  };
  const y = (x: number) => read(is, x), rise = (x: number) => (rate ? (read(is, x) - read(was, x)) * rate : 0);
  const lie = (t: number) => {
    const k = Math.min(1, (t - at) / 0.9), going = k < 1;
    if (going || !still) {
      const e = 1 - (1 - k) ** 3, v = days.map((d, i) => (from[i] ?? 0) + (d - (from[i] ?? 0)) * e), n = Math.ceil(box.w / 2) + 2;
      line = lineOf(v, most0 + (most - most0) * e, box);
      if (base.length !== n) ((base = new Float32Array(n)), (is = new Float32Array(n)), (was = new Float32Array(n)));
      for (let i = 0; i < n; i++) base[i] = line.y(Math.min(box.w, i * 2));
      still = !going;
    }
    if (world.swells.length && !calm)
      for (let i = 0; i < base.length; i++) {
        let up = 0;
        for (const s of world.swells) up += swell(s, Math.hypot(i * 2 - s.x, base[i]! - s.y), out)[0];
        is[i] = base[i]! - up * HEAVE;
      }
    else is.set(base);
  };
  const out: [number, number] = [0, 0];
  const scene = (): Scene => {
    const { x0, span } = across(box.w);
    return { pool, y, a: x0, b: x0 + span, w: box.w, sky: SIZE + 2 - box.y, peaks: line?.peaks ?? [], valleys: line?.valleys ?? [], calm };
  };

  const tick = (dt: number) => {
    const sc = scene();
    left = Math.min(left + dt, 0.1);
    if (left < STEP) return;
    const n = Math.floor(left / STEP);
    was.set(is);
    lie(now);
    rate = 1 / (n * STEP);
    // A line laid anew (the page wider) is no movement of the ground.
    for (let i = 0; i < n; i++) step(world, sc, rise);
    rate = 0;
    left -= n * STEP;
  };
  const held = () => {
    if (!hand) return;
    const h = hand, b = find(world, h.key);
    if (b?.mode !== "hand") return void (hand = null);
    const near = (y: number) => !!planet && Math.hypot(h.x - planet.x, y - planet.y) < planet.r * 0.97;
    const up = h.touch && near(h.y - OVER_FINGER) ? OVER_FINGER : 0;
    drag(world, h.key, h.x - box.x, h.y - box.y, up, scene());
    h.k = h.still.at(h.x, h.y, now * 1000, near(h.y - up));
    if (h.k < 1) return;
    say({ stick: { key: h.key, x: h.x, y: h.y - up } });
    // Asked once; the page says when it is on.
    h.still = { at: () => 0 };
    h.k = 0;
  };

  // --- drawing ---
  const quad = (p: typeof face, x: number, y: number, hw: number, hh: number, sx = 1, sy = 1, rot = 0) => {
    const c = Math.cos(rot), s = Math.sin(rot);
    gl.uniform2f(p.u("view"), W, H);
    gl.uniform4f(p.u("at"), x, y, hw, hh);
    gl.uniform4f(p.u("m"), c * sx, s * sx, -s * sy, c * sy);
    gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4);
  };
  /** kind: 1 whole (a disc: r 0), 2 a glow w wide, else that much of the ring. */
  const round = (x: number, y: number, r: number, w: number, c: readonly number[], alpha: number, kind = 1, turn = 0) => {
    if (alpha <= 0.003) return;
    gl.useProgram(disc.P);
    gl.uniform4f(disc.u("c"), c[0]!, c[1]!, c[2]!, (c[3] ?? 1) * alpha);
    gl.uniform4f(disc.u("g"), w, r, 0, kind);
    gl.uniform1f(disc.u("px"), 1 / dpr);
    const e = r + w + 2;
    quad(disc, x, y, e, e, 1, 1, turn);
  };
  let verts = new Float32Array(0);
  const drawLine = () => {
    const n = is.length - 1;
    if (n < 2) return;
    if (verts.length !== n * 8) verts = new Float32Array(n * 8);
    for (let i = 0; i < n; i++) {
      const m = ((is[Math.min(n, i + 1)]! - is[Math.max(0, i - 1)]!) / 4), l = Math.sqrt(1 + m * m), j = i * 8;
      // By numbers: a list for each point, each frame, was a megabyte a second to clear up.
      verts[j] = verts[j + 4] = box.x + i * 2;
      verts[j + 1] = verts[j + 5] = box.y + is[i]!;
      verts[j + 2] = verts[j + 6] = -m / l;
      verts[j + 3] = verts[j + 7] = 1 / l;
    }
    gl.useProgram(stroke.P);
    gl.bindVertexArray(va);
    gl.bindBuffer(gl.ARRAY_BUFFER, buf);
    gl.bufferData(gl.ARRAY_BUFFER, verts, gl.DYNAMIC_DRAW);
    gl.uniform2f(stroke.u("view"), W, H);
    gl.uniform1f(stroke.u("px"), 1 / dpr);
    gl.uniform1f(stroke.u("drawn"), calm ? 3 : ((now - born) / 1.1) * (2 - Math.min(1, (now - born) / 1.1)) * 1.05 + (now - born > 1.1 ? 2 : 0));
    gl.uniform4fv(stroke.u("a"), ink.a);
    gl.uniform4fv(stroke.u("b"), ink.b);
    gl.uniform4f(stroke.u("box"), box.x, box.y, box.w, box.h);
    return (half: number, paper = false) => {
      gl.useProgram(stroke.P);
      gl.uniform4f(stroke.u("paper"), ink.paper[0]!, ink.paper[1]!, ink.paper[2]!, paper ? 1 : 0);
      gl.bindVertexArray(va);
      gl.uniform1f(stroke.u("half_"), half);
      gl.drawArrays(gl.TRIANGLE_STRIP, 0, n * 2);
      gl.bindVertexArray(none);
    };
  };
  const waves = () => {
    const all = world.swells;
    if (!all.length) return;
    const w = new Float32Array(24), l = new Float32Array(12);
    let n = 0;
    for (const s of all) {
      const amp = waveStrength(s);
      if (!amp) continue;
      w.set([s.x + box.x - W / 2, s.y + box.y - H / 2, front(s), amp], n * 4);
      l[n * 2] = waveLen(s.c);
      n++;
    }
    if (!n) return;
    gl.useProgram(water.P);
    gl.uniform4fv(water.u("w"), w);
    gl.uniform2fv(water.u("l"), l);
    gl.uniform1i(water.u("n"), n);
    gl.uniform3fv(water.u("near"), ink.a.slice(0, 3));
    gl.uniform3fv(water.u("far"), ink.b.slice(0, 3));
    gl.uniform1f(water.u("most"), dark ? 0.34 : 0.54);
    quad(water, W / 2, H / 2, W / 2, H / 2);
  };
  const drawFace = (b: Ball, k: number) => {
    const f = faces.get(b.w.key);
    if (!f || b.op < 0.01) return;
    let x = box.x + b.px + (b.x - b.px) * k, y = box.y + b.py + (b.y - b.py) * k, big = b.mode === "hand" ? 1.12 : 1;
    if (b.mode === "gone") big *= 1 - 0.75 * Math.max(0, b.spark);
    const near = hand?.key === b.w.key ? hand.k : 0;
    if (near) {
      // It swells as it is about to go on the planet, and trembles at the last.
      const shake = near > 0.6 && !calm ? (near - 0.6) * 3 : 0;
      big *= 1 + 0.55 * near * near;
      x += Math.sin(now * 70) * shake;
      y += (SIZE / 2) * (big - 1) + Math.cos(now * 61) * shake;
    }
    const sy = big * (1 + b.q), sx = big * (1 - b.q * 0.62), r = SIZE / 2, a = (b.rot * Math.PI) / 180;
    // Squashed from its foot, turned about its middle.
    const cy = y - r * sy;
    gl.useProgram(face.P);
    gl.activeTexture(gl.TEXTURE0);
    gl.bindTexture(gl.TEXTURE_2D, f.t);
    gl.uniform3fv(face.u("paper"), ink.paper.slice(0, 3));
    gl.uniform4f(face.u("f"), b.op * veil, f.bare ? 1 : 0, 0, 0);
    gl.uniform1f(face.u("px"), 1 / dpr / big);
    gl.uniform1f(face.u("r"), r);
    quad(face, x, cy, r + 6, r + 6, sx, sy, a);
    if (b.spark >= 0) {
      const e = 1 - (1 - b.spark) ** 3;
      for (let i = 0; i < SPARKS; i++) {
        const t = ((i + 0.25) / SPARKS) * TAU, d = 4 + 18 * e;
        round(x + Math.cos(t) * d, y - r + Math.sin(t) * d * 0.8 - 6 * e, 0, (i % 2 ? 2 : 2.5) * (1 - 0.7 * b.spark), i % 2 ? ink.b : ink.a, 1 - b.spark);
      }
    }
    if (near) {
      const R = (r + 2) * big + 3;
      round(x, cy, R, 1.3, [1, 1, 1], 0.35 * Math.min(1, near * 12));
      round(x, cy, R, 1.3, [1, 1, 1], 1, Math.min(0.999, near));
    }
  };
  const draw = () => {
    const k = left / STEP;
    gl.clearColor(0, 0, 0, 0);
    gl.clear(gl.COLOR_BUFFER_BIT);
    gl.bindVertexArray(none);
    const strokeOf = days.length > 1 ? drawLine() : undefined;
    // Under the line is the mountain, not seen through: a planet sets behind it (where the line fades out, softly).
    strokeOf?.(-H, true);
    strokeOf?.(-(box.y + box.h));
    gl.bindVertexArray(none);
    waves();
    strokeOf?.(1.25);
    const end = line?.at.at(-1);
    if (end && strokeOf) {
      // Today: a dot that breathes.
      const in_ = calm ? 1 : Math.max(0, Math.min(1, (now - born - 0.9) / 0.4)), x = box.x + end[0], yy = box.y + y(end[0]), s = calm ? 0 : 0.5 - 0.5 * Math.cos((now * TAU) / (busy ? 3 : 6));
      round(x, yy, 0, 22 * (1 + 0.5 * s), ink.b, 0.35 * (1 - 0.55 * s) * in_, 2);
      round(x, yy, 0, 6.25, ink.b, in_);
      round(x, yy, 0, 3.75, ink.paper, in_);
    }
    for (const b of world.balls) if (b.mode === "line" || b.mode === "gone") drawFace(b, k);
    for (const b of world.balls) if (b.mode === "air") drawFace(b, k);
    for (const b of world.balls) if (b.mode === "hand") drawFace(b, k);
    if (press && now - press.since > TAP) {
      // Up to TIERS concentric rings: each completed tier adds another ring outside it; on a phone
      // or under a finger even the innermost ring is wider than a thumb.
      const u = charge(now - press.since), allFull = u >= TIERS && !calm;
      const baseR = press.big ? 38 : 20, growR = press.big ? 6 : 5, stepR = press.big ? 18 : 13, w = press.big ? 2.2 : 1.6;
      for (let i = 0; i < TIERS; i++) {
        if (u <= i) break;
        const c = Math.min(1, u - i), in_ = Math.min(1, (u - i) * (TIER / 0.1));
        const pulse = allFull ? 0.5 + 0.5 * Math.sin(now * 10 - i * 0.65) : u > i + 1 ? Math.max(0, 1 - (u - i - 1) * 3) : 0;
        const r = baseR + i * stepR + growR * c + (allFull ? 1.5 * pulse : 0);
        round(press.x, press.y, 0, r, ink.b, (0.05 + 0.065 * c + 0.03 * pulse) * in_);
        round(press.x, press.y, r, w, ink.b, 0.24 * in_);
        round(press.x, press.y, r, w + 0.45 * pulse, ink.a, (0.86 + 0.14 * c) * in_, c >= 1 ? 1 : Math.min(0.999, c));
      }
    }
  };

  return {
    /** Whether it moves as a hand would see: then every frame, else 20 a second (a dot breathing). */
    lively: () => !!press || !!hand || world.swells.length > 0 || world.balls.length > 0 || now - at < 1.5 || now - born < 2,
    get on() {
      return on;
    },
    frame(ms: number) {
      const t = ms / 1000, dt = last < 0 ? 0 : Math.max(0, Math.min(0.1, t - last));
      last = t;
      now += dt;
      if (!box.w || !days.length) return;
      if (born < 0) born = now;
      const e = 1 - Math.exp(-dt / 0.35), mix = (p: number[], q: number[]) => p.map((v, i) => v + (q[i]! - v) * e);
      if (to !== ink) ink = { a: mix(ink.a, to.a), b: mix(ink.b, to.b), paper: mix(ink.paper, to.paper) };
      veil = Math.max(0, Math.min(1, veil + (pool.length ? dt : -dt) / 0.4));
      if (!veil && world.balls.length) ((world.balls.length = 0), (hand = null));
      held();
      tick(dt);
      if (!still || was.length !== is.length) lie(now);
      draw();
      for (const b of world.balls) if (!faces.has(b.w.key) && !asked.has(b.w.key)) (asked.add(b.w.key), say({ want: b.w.key }));
      if (now - told > 0.05) {
        told = now;
        say({ at: world.balls.map((b) => ({ key: b.w.key, x: b.x + box.x, y: b.y + box.y, vx: b.mode === "line" ? b.v : b.mode === "air" ? b.vx : 0, vy: b.mode === "air" ? b.vy : 0, free: b.mode === "hand" || (b.mode === "air" && !b.hop), had: loose(b) && faces.has(b.w.key) })) });
      }
      drawn = true;
      if (turn) (say({ drawn: turn }), (turn = 0));
    },
    tell(m: Tell) {
      if (m.away) world.away = new Set(m.away);
      if (m.size && m.size.some((v, i) => v !== [W, H, dpr][i])) {
        [W, H, dpr] = m.size;
        canvas.width = Math.round(W * dpr);
        canvas.height = Math.round(H * dpr);
        gl.viewport(0, 0, canvas.width, canvas.height);
        // Told off, nothing more is drawn: cleared once, so the page lets the last picture, as large as before, go.
        if (!on) (gl.clearColor(0, 0, 0, 0), gl.clear(gl.COLOR_BUFFER_BIT));
      }
      if (m.box) {
        const w = box.w;
        box = m.box;
        still = false;
        // The page wider or narrower: all where they were in it.
        if (w && w !== box.w) for (const b of world.balls) ((b.x *= box.w / w), (b.px = b.x));
        if (days.length) (lie(now), was.set(is));
        for (const b of world.balls) if (b.mode === "line") b.py = b.y = y(b.x);
      }
      if (m.days) {
        const first = !days.length;
        from = first ? m.days : from.map((v, i) => v + ((days[i] ?? 0) - v) * (1 - (1 - Math.min(1, (now - at) / 0.9)) ** 3));
        most0 = first ? Math.max(1, ...m.days) : most;
        if (from.length !== m.days.length) from = m.days;
        ((days = m.days), (most = Math.max(1, ...days)), (at = first ? -1e9 : now), (still = false));
        if (box.w) (lie(now), first && was.set(is));
      }
      if (m.ink) {
        to = { a: colour(m.ink.a), b: colour(m.ink.b), paper: colour(m.ink.paper) };
        if (!drawn) ink = to;
      }
      if (m.dark !== undefined) dark = m.dark;
      if (m.calm !== undefined) calm = m.calm;
      if (m.busy !== undefined) busy = m.busy;
      if (m.on !== undefined) ((on = m.on), (last = -1), !on && ((press = null), hand && (release(world, hand.key, 0, 0), (hand = null))));
      if (m.turn) turn = m.turn;
      if (m.pool) pool = m.pool;
      if (m.planet !== undefined) planet = m.planet;
      if (m.face) {
        const t = gl.createTexture(), k = m.face.key, old = faces.get(k);
        if (old) gl.deleteTexture(old.t);
        gl.bindTexture(gl.TEXTURE_2D, t);
        gl.pixelStorei(gl.UNPACK_PREMULTIPLY_ALPHA_WEBGL, true);
        gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA8, gl.RGBA, gl.UNSIGNED_BYTE, m.face.pic);
        gl.pixelStorei(gl.UNPACK_PREMULTIPLY_ALPHA_WEBGL, false);
        gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR_MIPMAP_LINEAR);
        gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
        gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
        gl.generateMipmap(gl.TEXTURE_2D);
        m.face.pic.close();
        faces.set(k, { t, bare: m.face.bare });
        const b = find(world, k);
        // Its picture come late: faded in from now.
        if (b && b.op > 0 && !old && b.mode === "line") ((b.op = 0), (b.born = world.t));
      }
      if (m.grab) {
        const { key, x, y, touch } = m.grab;
        if (grab(world, key, x - box.x, y - box.y)) hand = { key, x, y, touch, still: dwell(touch ? STILL.touch : STILL.mouse, STICK_MS), up: 0, k: 0 };
      }
      if (m.move) {
        if (hand) ((hand.x = m.move.x), (hand.y = m.move.y));
        if (press) ((press.x = m.move.x), (press.y = m.move.y));
      }
      if (m.drop && hand) (release(world, hand.key, m.drop.vx, m.drop.vy), (hand = null));
      if (m.wear) (wear(world, m.wear), hand?.key === m.wear && (hand = null));
      if (m.unwear) {
        const { who, x, y, held, touch } = m.unwear;
        unwear(world, who, x - box.x, y - box.y, held, scene());
        if (held) hand = { key: who.key, x, y, touch, still: dwell(touch ? STILL.touch : STILL.mouse, STICK_MS), up: 0, k: 0 };
      }
      if (m.press) press = { ...m.press, since: now };
      if (m.free !== undefined && press) {
        const c = m.free ? strength(now - press.since) : 0;
        if (c) letGo(world, press.x - box.x, press.y - box.y, c);
        press = null;
      }
    },
  };
}

/** Draws on `canvas` till told off; returns where to tell it. */
export function run(canvas: HTMLCanvasElement | OffscreenCanvas, say: (m: Said) => void): ((m: Tell) => void) | null {
  const s = stage(canvas, say);
  if (!s) return null;
  canvas.addEventListener("webglcontextlost", () => say({ lost: true }));
  let raf = 0, at = -1e9;
  const go = (now: number) => {
    raf = s.on ? requestAnimationFrame(go) : 0;
    if (!s.lively() && now - at < 48) return;
    at = now;
    s.frame(now);
  };
  return (m) => {
    s.tell(m);
    // A canvas given a size is empty: drawn again at once, or a window being drawn larger or smaller shows none of it
    // (in the page a size is told after the frame's own drawing); its box, told after its size, too.
    if (m.size || m.box) s.frame(performance.now());
    if (s.on && !raf) raf = requestAnimationFrame(go);
    if (!s.on && raf) raf = (cancelAnimationFrame(raf), 0);
  };
}

// In a worker of its own: the first message brings the canvas.
if (typeof document === "undefined" && typeof self !== "undefined" && "postMessage" in self) {
  let tell: ((m: Tell) => void) | null = null;
  const post = (m: Said) => (self as unknown as Worker).postMessage(m);
  self.onmessage = ({ data }: MessageEvent<Tell>) => {
    if (data.canvas) {
      tell = run(data.canvas, post);
      return post(tell ? { up: true } : { none: true });
    }
    tell?.(data);
  };
}
