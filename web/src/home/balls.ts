// The faces walking the home page's line, as a small toy (kumo, 2026-12-07 to 2026-12-22). Pure: no DOM, a
// clock of its own; stage-engine.ts steps and draws it, off the page's thread.
//
// One motion for all of it: a ball is a body with a place and a speed, either on the line (at a pace along
// it) or in the air (gravity, the four walls, the line, the others). Whatever it does, hopping at a peak,
// going over one in its way, a leap at another's head, a wave or a throw, is a speed given to it: nothing
// is moved along a path of its own, so nothing jumps and one thing runs into the next. A step is always
// STEP long, whatever the screen's pace; what is drawn lies between the last two (Ball.px, py).
//
// On the line nothing halts (kumo, 2026-12-08: 正常的动作是顺滑的): a pace is eased toward the one wanted,
// at most ACC, so it slows, speeds up and turns round smoothly.
import type { Agent } from "../api/types.gen";

/** One who may walk: a face (an agent's session, or a picture), the picture it is (pic: two with
 *  the same are one), and whether it is its own (custom) or an agent's logo. */
export type Walker = { key: string; pic: string; custom: boolean; person?: boolean; session?: string; agent?: Agent; avatar?: string; name?: string; pattern?: string };
/** What of one the world goes by. */
export type Who = Pick<Walker, "key" | "pic" | "custom" | "person">;

/** A face's size (px); the room two keep between their middles on the line. */
export const SIZE = 22, ROOM = SIZE + 8;
const R = SIZE / 2;
/** One step (s). */
export const STEP = 1 / 120;
/** Gravity for one thrown, for one hopping (px/s²): a hop is lighter; the fastest one goes (px/s). */
export const G = 1500, HOP_G = 560, FAST = 2300;
/** What is left of the speed off a wall, the sky, the line, another ball. */
const WALL = 0.62, SKY = 0.5, FLOOR = 0.52, BALL = 0.6;
/** The most a pace on the line changes (px/s²), a walk's pace, the least one (px/s). */
export const ACC = 150;
const PACE = 38, LEAST = 10;
/** A crowd never ping-pongs: how long till one turns round from another again, goes over one again (s). */
const TURN_GAP = 2.2, OVER_GAP = 1.6;

/** How a leap at one's head is met: stomped, braced against, stepped aside from, hopped up to. */
export type Guard = "none" | "brace" | "dodge" | "counter";
export type Mode =
  | "line"
  | "air"
  | "hand"
  /** Stomped, in a few sparks; then not there for a while. */
  | "gone";

export type Ball = {
  w: Who;
  /** The foot's middle, y down; as it was the step before. */
  x: number;
  y: number;
  px: number;
  py: number;
  vx: number;
  vy: number;
  mode: Mode;
  /** Its pace along the line, + to the right; which way it is going. */
  v: number;
  dir: 1 | -1;
  speed: number;
  /** Coming on or going off past the edges. */
  way?: "in" | "out";
  /** Its gravity while in the air; on a hop of its own (not run into by those on the line). */
  g: number;
  hop: boolean;
  /** In hand: where to, how far the foot is from the hand. */
  tx: number;
  ty: number;
  ox: number;
  oy: number;
  /** Squashed (-) or drawn out (+), its spring; turned (deg), what turns it besides. */
  q: number;
  qv: number;
  rot: number;
  spin: number;
  op: number;
  /** In sparks (0 … 1), or -1. */
  spark: number;
  /** Clock marks (s). */
  born: number;
  turned: number;
  over: number;
  bend: number;
  hitAt: number;
  goneAt: number;
  /** In a fight till then: walks slowly, starts nothing. */
  busy: number;
  /** Whom it keeps behind. */
  mate?: string;
};

type Fight = { a: string; b: string; how: Guard; at: number; stage: 0 | 1 };
/** A wave let go: how strong (0 … 1), how far out its front is, who has had it. */
export type Swell = { x: number; y: number; c: number; age: number; had: Set<string> };

export type World = { t: number; balls: Ball[]; fight?: Fight; swells: Swell[]; fightAt: number; goAt: number; comeAt: number; seen: Map<string, number>; away: Set<string>; rnd: () => number };
/** What the page gives: who may walk, the line (y down) and its turns, where they walk (a … b), the
 *  box's width, the highest a foot goes (< 0: above the box); calm: no fights (less motion asked). */
export type Scene = { pool: Who[]; y: (x: number) => number; a: number; b: number; w: number; sky: number; peaks: number[]; valleys: number[]; calm?: boolean };

const clamp = (v: number, lo: number, hi: number) => Math.max(lo, Math.min(hi, v));
const span = (r: readonly [number, number], rnd: () => number) => r[0] + rnd() * (r[1] - r[0]);
/** How long one walks before one may go, till the next comes in, sooner for one preferred; how long
 *  between fights, and after one called off (s). */
const STAY = [24, 40] as const, GAP = [3, 7] as const, BETTER = [4, 7] as const, FIGHTS = [11, 19] as const, AGAIN = [5, 9] as const;
/** Before whom one is preferred: a person, a face of its own, a logo. */
export const pref = (w: Who) => (w.person ? 0 : w.custom ? 1 : 2);

/** away: those worn by a planet (worn.ts), not on the line till they are brought back. */
export function makeWorld(rnd: () => number = Math.random, away: Iterable<string> = []): World {
  return { t: 0, balls: [], swells: [], fightAt: span(AGAIN, rnd), goAt: span(STAY, rnd), comeAt: 0, seen: new Map(), away: new Set(away), rnd };
}

function make(wd: World, w: Who, x: number, y: number, dir: 1 | -1, more: Partial<Ball> = {}): Ball {
  const speed = 0.65 + wd.rnd() * 0.45;
  return { w, x, y, px: x, py: y, vx: 0, vy: 0, mode: "line", v: dir * PACE * speed, dir, speed, g: G, hop: false, tx: x, ty: y, ox: 0, oy: 0, q: 0, qv: 0, rot: 0, spin: 0, op: 0, spark: -1, born: wd.t, turned: -9, over: -9, bend: -9, hitAt: -9, goneAt: 0, busy: 0, ...more };
}
export const find = (wd: World, key: string | undefined) => (key === undefined ? undefined : wd.balls.find((b) => b.w.key === key));
/** On the line and there: in the way of another. */
const solid = (b: Ball) => b.mode === "line" && b.op > 0.3;
/** The real walls a face flies between. */
export const walls = (w: number) => [R + 2, Math.max(R + 2, w - R - 2)] as const;
function inside(x: number, y: number, sc: Scene): [number, number] {
  const [lo, hi] = walls(sc.w), nx = clamp(x, lo, hi);
  return [nx, Math.min(sc.y(nx), Math.max(sc.sky, y))];
}

/** Off its feet at (vx, vy); g: how heavily it falls. */
function launch(b: Ball, vx: number, vy: number, g = G, hop = false) {
  const s = Math.hypot(vx, vy), k = s > FAST ? FAST / s : 1;
  ((b.mode = "air"), (b.vx = vx * k), (b.vy = vy * k), (b.g = g), (b.hop = hop));
  b.qv += clamp(-vy * 0.012, -3, 5);
}
/** Off its feet so as to come down at x1 on y1, h over the higher of the two; how long that takes (s). */
function jump(b: Ball, x1: number, y1: number, h: number, g = HOP_G): number {
  const top = Math.min(b.y, y1) - h, vy = -Math.sqrt(2 * g * (b.y - top)), T = -vy / g + Math.sqrt((2 * (y1 - top)) / g);
  launch(b, (x1 - b.x) / T, vy, g, true);
  return T;
}
/** A blow taken: squashed by how hard it was (px/s). */
function struck(wd: World, b: Ball, hard: number) {
  b.qv -= clamp(hard * 0.016, 0, 9);
  b.hitAt = wd.t;
}

// --- the hand ---

/** Whether one may be had in hand. */
export const loose = (b: Ball) => b.mode !== "hand" && b.mode !== "gone" && b.op > 0.5;
/** Takes one in hand, the hand at (x, y). */
export function grab(wd: World, key: string, x: number, y: number): boolean {
  const b = find(wd, key);
  if (!b || !loose(b)) return false;
  Object.assign(b, { mode: "hand", way: undefined, mate: undefined, spin: 0, goneAt: 0, ox: b.x - x, oy: b.y - y - 6, tx: b.x, ty: b.y });
  b.qv += 2;
  return true;
}
/** The hand is at (x, y); lift: how much higher than that it is drawn (a finger hides it). */
export function drag(wd: World, key: string, x: number, y: number, lift: number, sc: Scene) {
  const b = find(wd, key);
  if (b?.mode === "hand") [b.tx, b.ty] = inside(x + b.ox, y + b.oy - lift, sc);
}
/** Let go, the hand moving at (vx, vy). */
export function release(wd: World, key: string, vx: number, vy: number) {
  const b = find(wd, key);
  if (b?.mode === "hand") launch(b, vx, vy);
}
/** Off the line: a planet wears it. */
export function wear(wd: World, key: string) {
  wd.away.add(key);
  wd.balls = wd.balls.filter((b) => b.w.key !== key);
}
/** Back from the planet, its middle at (x, y): in hand, or let fall. */
export function unwear(wd: World, w: Who, x: number, y: number, held: boolean, sc: Scene) {
  wd.away.delete(w.key);
  if (find(wd, w.key)) return;
  const [bx, by] = inside(x, y + R, sc);
  wd.balls.push(make(wd, w, bx, by, x < sc.w / 2 ? 1 : -1, { op: 1, born: -9, mode: held ? "hand" : "air", ox: 0, oy: R }));
}

// --- the wave ---

/** How long a wave goes on (s), how far it reaches, its wavelength and height scale, and where its front is (px). */
export const lasts = (c: number) => 1.05 + 0.52 * c;
export const reaches = (c: number) => 140 + 480 * c;
export const waveLen = (c: number) => 46 + 38 * c;
export const waveAmp = (c: number) => 0.42 + 0.58 * c ** 0.85;
export const front = (s: Swell) => reaches(s.c) * (1 - (1 - Math.min(1, s.age / lasts(s.c))) ** 2.2);
/** Its amplitude at its current age: 0 once it has run its course, never NaN. */
export function waveStrength(s: Swell): number {
  const u = Math.min(1, s.age / lasts(s.c));
  return u >= 1 ? 0 : (1 - u) ** 1.3 * Math.min(1, s.age / 0.12) * waveAmp(s.c);
}
/** How high it stands l px from its middle, and how that leans: a few soft swells behind its front, dying. */
export function swell(s: Swell, l: number, out: [number, number] = [0, 0]): [number, number] {
  const L = waveLen(s.c), q = (front(s) - l) / L, a = waveStrength(s);
  if (q < -1 || q > 2.6 || !a) return ((out[0] = out[1] = 0), out);
  const e = q < 0 ? (1 + q) ** 2 * (1 - 2 * q) : (1 - q / 2.6) ** 2, k = e * a, p = Math.PI * 1.7 * (q + 0.25);
  return ((out[0] = Math.sin(p) * k), (out[1] = -Math.cos(p) * k), out);
}
/** Lets one go at (x, y), c strong. */
export function letGo(wd: World, x: number, y: number, c: number) {
  wd.swells.push({ x, y, c, age: 0, had: new Set() });
  if (wd.swells.length > 6) wd.swells.shift();
}
/** Its front comes to a ball: lifted and pushed away from its middle, stronger through each charge tier. */
function swept(wd: World) {
  for (const s of wd.swells) {
    const at = front(s) + R, all = reaches(s.c);
    for (const b of wd.balls) {
      if (b.mode === "gone" || b.mode === "hand" || b.op < 0.2 || s.had.has(b.w.key)) continue;
      const dx = b.x - s.x, dy = b.y - R - s.y, l = Math.hypot(dx, dy);
      if (l > at) continue;
      s.had.add(b.w.key);
      const f = Math.max(0, 1 - l / all) * (0.35 + 0.68 * s.c), side = Math.abs(dx) > 4 ? Math.sign(dx) : b.dir;
      if (f < 0.02) continue;
      const vx = (b.mode === "line" ? b.v : b.vx) + side * (35 + 340 * f), vy = Math.min(0, b.mode === "line" ? 0 : b.vy * 0.4) - (115 + 545 * f);
      if (b.way !== "out") b.dir = side as 1 | -1;
      b.mate = undefined;
      struck(wd, b, Math.min(520, 150 * f));
      launch(b, vx, vy);
    }
  }
}

// --- a step ---

/** One step on. `sc.y` as the line lies now, `rise(x)`: how fast it moves there (px/s, + down). */
export function step(wd: World, sc: Scene, rise: (x: number) => number = () => 0) {
  wd.t += STEP;
  for (let i = wd.swells.length - 1; i >= 0; i--) {
    const s = wd.swells[i]!;
    s.age += STEP;
    if (s.age >= lasts(s.c)) wd.swells.splice(i, 1);
  }
  direct(wd, sc);
  if (wd.swells.length) swept(wd);
  wd.balls.sort((p, q) => p.x - q.x);
  for (const b of wd.balls) {
    ((b.px = b.x), (b.py = b.y));
    if (b.mode === "line") walk(wd, b, sc, rise);
    else if (b.mode === "air") fly(wd, b, sc);
    else if (b.mode === "hand") hold(b, sc);
    else gone(wd, b, sc);
    pose(wd, b, sc);
  }
  meet(wd, sc);
  wd.balls = wd.balls.filter((b) => {
    wd.seen.set(b.w.key, wd.t);
    return !(b.way === "out" && b.mode === "line" && (b.x < -SIZE * 1.5 || b.x > sc.w + SIZE * 1.5));
  });
}

/** The nearest on the line that way within reach. The balls are in order across. */
function next(wd: World, b: Ball, dir: number, reach: number): Ball | undefined {
  const all = wd.balls;
  for (let i = all.indexOf(b) + dir; i >= 0 && i < all.length; i += dir) {
    const o = all[i]!;
    if (Math.abs(o.x - b.x) > reach) return;
    if (solid(o)) return o;
  }
}
const turn = (wd: World, b: Ball) => ((b.dir = -b.dir as 1 | -1), (b.turned = wd.t), (b.mate = undefined));

/** On the line: slower uphill, quicker down; a hop at a peak, a little one in a valley; behind one going
 *  its way or over it; over one coming, or round from it. */
function walk(wd: World, b: Ball, sc: Scene, rise: (x: number) => number) {
  const { t, rnd } = wd, slope = (sc.y(b.x + b.dir * 4) - sc.y(b.x)) / 4;
  if (!b.way) {
    if (b.x < sc.a && b.dir < 0) b.dir = 1;
    if (b.x > sc.b && b.dir > 0) b.dir = -1;
  } else if (b.way === "in" && b.x > sc.a && b.x < sc.b) b.way = undefined;
  let want = PACE * b.speed * clamp(1 + slope * 1.5, 0.4, 1.75) * (t < b.busy ? 0.5 : 1);
  const mate = find(wd, b.mate);
  if (b.mate !== undefined && (!mate || !solid(mate) || Math.abs(mate.x - b.x) > 150 || rnd() < 0.14 * STEP)) b.mate = undefined;
  else if (mate && mate.dir !== b.dir && t - b.turned > 0.3) ((b.dir = mate.dir), (b.turned = t));
  const o = next(wd, b, b.dir, ROOM + 60);
  if (o) {
    const gap = Math.abs(o.x - b.x), its = o.v * b.dir, close = Math.max(0, b.v * b.dir - its);
    if (o.dir === b.dir) {
      // Going its way: behind it at its pace, now and then for a while; else over it.
      if (gap < ROOM + 34) want = Math.min(want, Math.max(LEAST, its + (gap - ROOM) * 1.6));
      if (gap < ROOM + 12 && b.mate === undefined && !b.way) b.mate = o.w.key;
    } else if (gap < ROOM + 6 + close * 0.12 && t > b.busy && !past(wd, b, o, sc)) {
      if (t - b.turned > TURN_GAP && !b.way) turn(wd, b);
      else want = Math.min(want, LEAST);
    }
    if (b.mode !== "line") return;
  }
  // Too close: eased apart.
  let push = 0;
  for (const d of [-1, 1]) {
    const n = next(wd, b, d, ROOM);
    if (n) push -= d * Math.min(40, (ROOM - Math.abs(n.x - b.x)) * 2.2);
  }
  const was = b.x;
  b.v += clamp(b.dir * want + push - b.v, -ACC * STEP, ACC * STEP);
  b.x += b.v * STEP;
  if (!b.way) {
    const [lo, hi] = walls(sc.w);
    if (b.x < lo) ((b.x = lo), b.v < 0 && (b.v = 0));
    if (b.x > hi) ((b.x = hi), b.v > 0 && (b.v = 0));
  }
  // Carried by the line as it moves; thrown up a little as it stops rising under it.
  const y = sc.y(b.x), lift = rise(b.x);
  b.y = y;
  if (b.vy < -90 && lift > b.vy + 70) return launch(b, b.v, Math.max(-190, b.vy * 0.6), HOP_G, true);
  b.vy = Math.min(lift, b.vy + HOP_G * STEP);
  if (t < b.busy) return;
  const at = (xs: number[]) => xs.some((x) => (was - x) * (b.x - x) <= 0 && was !== b.x);
  if (t - b.bend > 2 && at(sc.peaks)) {
    b.bend = t;
    if (rnd() < 0.22 && !b.way && !next(wd, b, -b.dir, ROOM + 36)) ((b.dir = -b.dir as 1 | -1), (b.turned = t));
    launch(b, b.v * 0.7, -112, HOP_G, true);
  } else if (t - b.bend > 1.5 && at(sc.valleys)) ((b.bend = t), launch(b, b.v, -72, HOP_G, true));
}

/** Over one in its way, to where there is room past it; false where there is none. */
function past(wd: World, b: Ball, o: Ball, sc: Scene): boolean {
  if (wd.t - b.over < OVER_GAP || wd.balls.some((k) => k !== b && k.mode === "air" && Math.abs(k.x - b.x) < 60)) return false;
  const T = 0.62;
  let x = o.x + o.v * T + b.dir * (ROOM + 4);
  for (let i = 0; i < 3; i++) {
    const in_ = wd.balls.find((k) => k !== b && k !== o && solid(k) && Math.abs(k.x + k.v * T - x) < ROOM);
    if (!in_) break;
    x = in_.x + in_.v * T + b.dir * (ROOM + 4);
  }
  if (Math.abs(x - b.x) > 130 || (!b.way && (x < sc.a || x > sc.b))) return false;
  b.over = wd.t;
  b.mate = undefined;
  jump(b, x, sc.y(x), SIZE + 12, 900);
  return true;
}

/** In the air: gravity, the walls, the sky, the line; down on it once slow enough. */
function fly(wd: World, b: Ball, sc: Scene) {
  const [lo, hi] = walls(sc.w);
  b.vy += b.g * STEP;
  if (!b.hop) ((b.vx *= 1 - 0.28 * STEP), (b.vy *= 1 - 0.12 * STEP));
  const s = Math.hypot(b.vx, b.vy);
  if (s > FAST) ((b.vx *= FAST / s), (b.vy *= FAST / s));
  b.x += b.vx * STEP;
  b.y += b.vy * STEP;
  if (!b.way && (b.x < lo || b.x > hi)) {
    if (b.x < lo === b.vx < 0) (struck(wd, b, Math.abs(b.vx) * 0.5), (b.vx *= -WALL));
    b.x = clamp(b.x, lo, hi);
  }
  if (b.y < sc.sky) ((b.y = sc.sky), b.vy < 0 && (struck(wd, b, -b.vy * 0.5), (b.vy *= -SKY)));
  const y = sc.y(b.x);
  if (b.y < y) return;
  b.y = y;
  // Off the line's own lean there.
  const m = (sc.y(b.x + 3) - sc.y(b.x - 3)) / 6, l = Math.hypot(1, m), vn = (b.vy - b.vx * m) / l, vt = (b.vx + b.vy * m) / l;
  if (vn <= 0) return;
  struck(wd, b, vn);
  if (!b.hop && vn * FLOOR > 85) {
    const up = vn * FLOOR, t = vt * 0.93;
    ((b.vx = (t + up * m) / l), (b.vy = (t * m - up) / l), (b.g = G));
    return;
  }
  // Down: on at the pace it came with, held to a brisk one that eases back.
  ((b.mode = "line"), (b.hop = false), (b.vy = 0), (b.v = clamp(b.vx, -95, 95)));
  if (b.goneAt < 0) return void ((b.goneAt = wd.t), (b.mode = "gone"));
  if (Math.abs(b.v) > 14 && !b.way) b.dir = b.v > 0 ? 1 : -1;
  if (!b.way && (b.x < sc.a || b.x > sc.b)) b.dir = b.x < sc.a ? 1 : -1;
}

/** In hand: close after it. */
function hold(b: Ball, sc: Scene) {
  const k = 1 - Math.exp(-STEP / 0.028), x = b.x, y = b.y;
  b.x += (b.tx - b.x) * k;
  b.y = Math.min(sc.y(b.x), b.y + (b.ty - b.y) * k);
  ((b.vx = (b.x - x) / STEP), (b.vy = (b.y - y) / STEP));
}

/** Stomped: gone in a few sparks, and after a while let fall in again where there is room. */
function gone(wd: World, b: Ball, sc: Scene) {
  const q = wd.t - b.goneAt;
  b.y = sc.y(clamp(b.x, 0, sc.w));
  b.spark = q < 0.44 ? q / 0.44 : -1;
  if (q < 1.2) return;
  const free: number[] = [];
  for (let x = sc.a + R; x <= sc.b - R; x += 6) if (wd.balls.every((o) => o === b || Math.abs(o.x - x) >= ROOM + 40)) free.push(x);
  const x = free.length ? free[Math.floor(wd.rnd() * free.length)]! : sc.a + wd.rnd() * (sc.b - sc.a), y = Math.max(sc.sky, sc.y(x) - 84);
  Object.assign(b, { x, y, px: x, py: y, vx: 0, vy: 0, mode: "air", g: HOP_G, hop: true, goneAt: 0, spin: 0, rot: 0, op: 0, born: wd.t, spark: -1, q: 0, qv: 0 });
}

/** How it looks: a soft spring for its squash, its lean into the way it goes, faded at the edges. */
function pose(wd: World, b: Ball, sc: Scene) {
  b.qv += (-520 * b.q - 17 * b.qv) * STEP;
  b.q = clamp(b.q + b.qv * STEP, -0.42, 0.3);
  if (b.spin) b.rot += b.spin * STEP;
  else {
    b.rot = ((((b.rot + 180) % 360) + 360) % 360) - 180;
    const lean = b.mode === "line" || b.hop ? 0 : clamp(b.vx * 0.014, -16, 16);
    b.rot += (lean - b.rot) * (1 - Math.exp(-STEP / 0.07));
  }
  let op = b.mode === "gone" ? (wd.t - b.goneAt < 0.44 ? 1 - ((wd.t - b.goneAt) / 0.44) ** 2 : 0) : Math.min(1, (wd.t - b.born) / 0.4);
  if (b.way && b.mode !== "hand") op *= clamp(b.x / (sc.w * 0.09), 0, 1) * clamp((sc.w - b.x) / (sc.w * 0.09), 0, 1);
  b.op += (op - b.op) * (1 - Math.exp(-STEP / 0.05));
}

/** Two that touch: bodies of one weight, both off with what the blow gives them. One on its feet takes a
 *  hard one flying, a soft one as a nudge along the line. Those on the line only ease apart (walk). */
function meet(wd: World, sc: Scene) {
  const all = wd.balls;
  for (let i = 0; i < all.length; i++)
    for (let j = i + 1; j < all.length; j++) {
      const p = all[i]!, q = all[j]!;
      if (q.x - p.x >= SIZE) break;
      const moving = (b: Ball) => b.mode === "hand" || (b.mode === "air" && !b.hop);
      if (p.mode === "gone" || q.mode === "gone" || p.op < 0.3 || q.op < 0.3 || p.way === "in" || q.way === "in" || (!moving(p) && !moving(q))) continue;
      const dx = q.x - p.x, dy = q.y - p.y, d = Math.hypot(dx, dy);
      if (d >= SIZE) continue;
      const nx = d ? dx / d : 1, ny = d ? dy / d : 0, vel = (b: Ball) => (b.mode === "line" ? [b.v, 0] : [b.vx, b.vy]) as [number, number];
      const [ax, ay] = vel(p), [bx, by] = vel(q), rel = (ax - bx) * nx + (ay - by) * ny;
      for (const [b, k] of [[p, -1], [q, 1]] as const)
        if (b.mode === "air") ((b.x = clamp(b.x + (k * nx * (SIZE - d)) / 1.6, ...walls(sc.w))), (b.y = Math.min(sc.y(b.x), Math.max(sc.sky, b.y + (k * ny * (SIZE - d)) / 1.6))));
      if (rel <= 0) continue;
      const heavy = p.mode === "hand" || q.mode === "hand", blow = Math.min(heavy ? 700 : 1300, rel * (1 + BALL) * (heavy ? 0.9 : 0.5)) + (heavy ? 60 : 0);
      for (const [b, k, vx, vy] of [[p, -1, ax, ay], [q, 1, bx, by]] as const) {
        if (b.mode === "hand") continue;
        struck(wd, b, rel);
        if (b.mode === "line" && rel < 120) {
          // A nudge; the one come down on it slides off.
          b.v = clamp(b.v + k * nx * blow * 0.6, -95, 95);
          continue;
        }
        b.mate = undefined;
        const up = b.mode === "line" ? -90 - blow * 0.3 : 0;
        launch(b, vx + k * nx * blow + (Math.abs(nx) < 0.15 ? k * b.dir * 60 : 0), Math.min(b.mode === "line" ? up : 1e9, vy + k * ny * blow + up));
      }
    }
}

// --- who comes, who goes; fights ---

function direct(wd: World, sc: Scene) {
  const { t, rnd, balls } = wd;
  fight(wd, sc);
  // Who comes and goes is looked at ten times a second.
  if (Math.floor(t * 10) === Math.floor((t - STEP) * 10) && balls.length) return;
  const all = sc.pool.filter((w) => !wd.away.has(w.key)), on = new Set(balls.flatMap((b) => [b.w.key, b.w.pic])), have = new Set(all.map((w) => w.key));
  const off = (b: Ball) => ((b.way = "out"), (b.mate = undefined), (b.dir = b.x < (sc.a + sc.b) / 2 ? -1 : 1));
  for (const b of balls) if (!have.has(b.w.key) && b.mode === "line" && b.way !== "out") off(b);
  const customs = all.filter((w) => w.custom).length, people = all.filter((w) => w.person).length;
  const want = Math.min(all.length, 8, Math.max(people, 3, Math.min(6, customs))), staying = balls.filter((b) => b.way !== "out");
  const wait = all.filter((w) => !on.has(w.key) && !on.has(w.pic)).sort((p, q) => pref(p) - pref(q) || (wd.seen.get(p.key) ?? -1) - (wd.seen.get(q.key) ?? -1));
  const best = wait[0] ? pref(wait[0]) : 3;
  if (staying.some((b) => pref(b.w) > best)) wd.goAt = Math.min(wd.goAt, t + span(BETTER, rnd));
  if (staying.length < want && t >= wd.comeAt) {
    // The page just opened: the first ones are there at once, spread along the line, fading in.
    if (t < 2.5 && !balls.length)
      wait.slice(0, want).forEach((w, i, l) => {
        const x = sc.a + ((sc.b - sc.a) * (i + 0.5)) / l.length;
        balls.push(make(wd, w, x, sc.y(x), rnd() < 0.5 ? 1 : -1));
      });
    else if (wait[0]) {
      const left = rnd() < 0.5, x = left ? -SIZE : sc.w + SIZE;
      balls.push(make(wd, wait[0], x, sc.y(x), left ? 1 : -1, { way: "in" }));
      wd.comeAt = t + 1.5;
    }
  } else if (!balls.some((b) => b.way) && (staying.length > want || t >= wd.goAt)) {
    // One goes: one too many, or another waits to take its place, as preferred or more so; the least
    // preferred first. A person is never sent off.
    const free = staying.filter((b) => !b.w.person && b.mode === "line" && t > b.busy), worst = Math.max(-1, ...free.map((b) => pref(b.w)));
    const can = worst >= 1 && (staying.length > want || best <= worst) ? free.filter((b) => pref(b.w) === worst) : [], who = can[Math.floor(rnd() * can.length)];
    if (who) (off(who), (wd.comeAt = t + span(GAP, rnd)));
    wd.goAt = t + span(STAY, rnd);
  }
}

/** One leaps at another's head, which is stomped, braces, steps aside or hops up to meet it; one at a time. */
function fight(wd: World, sc: Scene) {
  const { t, rnd } = wd, f = wd.fight;
  if (!f) {
    if (sc.calm || t < wd.fightAt) return;
    wd.fightAt = t + 1.5;
    const ok = wd.balls.filter((b) => b.mode === "line" && !b.way && t - b.born > 1.2 && b.x > sc.a + SIZE && b.x < sc.b - SIZE);
    const pairs = ok.flatMap((a) => ok.filter((b) => a !== b && Math.abs(a.x - b.x) > SIZE * 1.9 && Math.abs(a.x - b.x) < 165).map((b) => [a, b] as const));
    const pair = pairs[Math.floor(rnd() * pairs.length)];
    if (!pair) return;
    const [a, b] = pair, r = rnd(), how: Guard = r < 0.42 ? "none" : r < 0.64 ? "brace" : r < 0.84 ? "dodge" : "counter";
    // It crouches first.
    a.qv = -7;
    a.busy = b.busy = t + 1.4;
    a.mate = b.mate = undefined;
    wd.fight = { a: a.w.key, b: b.w.key, how, at: t + 0.16, stage: 0 };
    return;
  }
  const a = find(wd, f.a), b = find(wd, f.b);
  const over = (long = false) => ((wd.fight = undefined), (wd.fightAt = t + span(long ? FIGHTS : AGAIN, rnd)), a && (a.busy = 0), b && b.mode !== "gone" && (b.busy = 0));
  // Either was taken away, or thrown off its feet by something else.
  if (!a || !b || a.mode === "hand" || b.mode === "hand" || (f.stage === 0 ? a.mode !== "line" : a.mode !== "air" || !a.hop) || (b.mode === "air" && f.how !== "counter" && f.how !== "dodge")) return void over();
  if (t < f.at) {
    // Just before it lands: down against it, aside, or up to it.
    if (f.stage === 1 && b.mode === "line") {
      const left = f.at - t;
      if (f.how === "brace" && left < 0.12) b.qv -= 60 * STEP;
      if (f.how === "dodge" && left < 0.3) {
        const x = b.x + (Math.sign(b.x - a.x) || 1) * SIZE * 1.7;
        if (x > sc.a && x < sc.b) jump(b, x, sc.y(x), 7);
      }
      if (f.how === "counter" && left < 0.13) launch(b, b.v, -150, HOP_G, true);
    }
    return;
  }
  if (f.stage === 0) {
    const T0 = 0.7, x = b.x + b.v * T0;
    f.stage = 1;
    f.at = t + jump(a, x, sc.y(x) - SIZE * 0.92, 40, 620) - 2 * STEP;
    return;
  }
  // The blow.
  const away = a.x <= b.x ? -1 : 1, hit = Math.abs(a.x - b.x) < SIZE;
  if (hit && f.how !== "dodge") {
    const room = [away * 1.8, -away * 1.8, away * 2.6].map((k) => a.x + k * SIZE).find((x) => x > sc.a && x < sc.b && wd.balls.every((o) => o === a || o === b || !solid(o) || Math.abs(o.x - x) > ROOM)) ?? clamp(a.x + away * SIZE * 1.8, sc.a, sc.b);
    struck(wd, a, 260);
    jump(a, room, sc.y(room), f.how === "none" ? 26 : 40, 760);
    struck(wd, b, f.how === "none" ? 700 : 420);
    if (f.how === "none") {
      // Off with a turn, and gone where it comes down.
      ((b.goneAt = -1), (b.spin = -away * 560));
      const x = clamp(b.x - away * 34, ...walls(sc.w));
      jump(b, x, sc.y(x), 26, 620);
    } else if (b.mode === "air") b.vy = 60;
  }
  over(hit && f.how === "none");
}

/** Whether the pointer (x, y) is within a face's reach, or one is in hand or thrown: the line's readout
 *  of a day is not shown then. */
export const nearBall = (balls: readonly { x: number; y: number; free: boolean }[], x: number, y: number) => balls.some((b) => b.free || Math.hypot(b.x - x, b.y - R - y) < R + 8);
