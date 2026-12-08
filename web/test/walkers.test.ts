// The home page's walkers as a state machine (home/walk.ts): one act at a time, cut short only by
// a higher rank, along defined turns; never under the line, never a jump while seen, never a halt
// on the line; solid to each other: one in the way hopped over, one flying bounced off.
import { describe, expect, it } from "vitest";
import { ACC, GROUND, RANK, SIZE, clampAbove, cuts, drag, grab, inBounds, makeWorld, nearFace, release, set, tick, walls, type Kind, type Scene, type State, type Walker, type World } from "../src/home/walk";

const seeded = (n: number) => () => {
  n = (n + 0x6d2b79f5) | 0;
  let t = Math.imul(n ^ (n >>> 15), 1 | n);
  t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
  return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
};
const people = (n: number): Walker[] => Array.from({ length: n }, (_, i) => ({ key: `p${i}`, pic: `p${i}`, custom: true, person: true, name: `p${i}` }));
// A hilly line that rises and falls slowly as time goes (the usage changing under the faces).
const line = (k: number) => (x: number) => 150 - 50 * Math.sin(x / 70) * (0.7 + 0.3 * Math.sin(k)) - 0.02 * x;
const scene = (pool: Walker[], k = 0, over: Partial<Scene> = {}): Scene => ({ pool, g: line(k), a: 80, b: 720, w: 800, sky: -140, peaks: [], valleys: [], ...over });
const DT = 1 / 60;
const run = (wd: World, sc: Scene, s: number) => {
  for (let i = 0; i < s * 60; i++) tick(wd, sc, DT);
};

/** The turns an act may take: its own end, or a cut by a higher rank. */
const TURNS: Record<Kind, Kind[]> = {
  walk: ["hop", "vault", "out", "leap", "guard", "knocked", "held"],
  in: ["walk", "vault", "out", "knocked", "held"],
  out: ["vault", "knocked", "held"],
  hop: ["walk", "out", "knocked", "held"],
  vault: ["walk", "in", "out", "knocked", "held"],
  knocked: ["land", "held"],
  land: ["walk", "in", "out", "knocked", "held"],
  leap: ["knocked", "thrown", "held"],
  guard: ["walk", "stomped", "knocked", "held"],
  stomped: ["respawn", "held"],
  respawn: ["land", "held"],
  held: ["thrown"],
  thrown: ["land", "held"],
};

describe("walkers' ranks", () => {
  it("cuts short only for a higher rank: held > thrown > stomped > knocked > leap > land > hop > walk", () => {
    const order: Kind[] = ["walk", "hop", "land", "leap", "knocked", "stomped", "thrown", "held"];
    for (let i = 0; i < order.length; i++)
      for (let j = 0; j < order.length; j++) expect(cuts(order[i]!, order[j]!)).toBe(j > i);
    expect(RANK.respawn).toBe(RANK.stomped);
    expect(cuts("held", "held")).toBe(false);
  });
});

describe("the ground", () => {
  it("holds a point on or above the line, and inside the walls and under the sky", () => {
    const g = line(0), rnd = seeded(3);
    for (let i = 0; i < 2000; i++) {
      const x = rnd() * 1000 - 100, y = rnd() * 800 - 400;
      expect(clampAbove(x, y, g)).toBeLessThanOrEqual(g(x));
      if (y <= g(x)) expect(clampAbove(x, y, g)).toBe(y);
      const [nx, ny] = inBounds(x, y, { g, w: 800, sky: -140 });
      const [lo, hi] = walls(800);
      expect(nx).toBeGreaterThanOrEqual(lo);
      expect(nx).toBeLessThanOrEqual(hi);
      expect(ny).toBeLessThanOrEqual(g(nx));
      expect(ny).toBeGreaterThanOrEqual(Math.min(-140, g(nx)));
    }
  });

  it("never lets a held face under the line, nor a thrown one; a throw goes up and lands back", () => {
    const wd = makeWorld(seeded(7)), sc = scene(people(3));
    wd.fightAt = Infinity;
    run(wd, sc, 3);
    const s = wd.ws[0]!;
    let now = 0;
    expect(grab(wd, s.w.key, s.x, s.y - SIZE / 2, now, sc)).toBe(true);
    expect(s.act.k).toBe("held");
    // Dragged far under the line, and along it.
    for (let i = 0; i < 90; i++) {
      now += 16;
      drag(wd, s.w.key, 200 + i * 4, 600, now, sc);
      tick(wd, sc, DT);
      expect(s.y).toBeLessThanOrEqual(sc.g(s.x) + 1e-9);
    }
    // Up into the sky, then let go moving up fast.
    for (let i = 0; i < 30; i++) {
      now += 16;
      drag(wd, s.w.key, 520, 100 - i * 8, now, sc);
      tick(wd, sc, DT);
      expect(s.y).toBeGreaterThanOrEqual(sc.sky - 1e-9);
    }
    release(wd, s.w.key, now, sc);
    expect(s.act.k).toBe("thrown");
    expect(s.vy).toBeLessThan(0);
    let top = s.y, landed = false;
    for (let i = 0; i < 300; i++) {
      tick(wd, sc, DT);
      top = Math.min(top, s.y);
      expect(s.y).toBeLessThanOrEqual(sc.g(s.x) + 1e-9);
      if (s.act.k === "land") landed = true;
    }
    expect(top).toBeLessThan(sc.g(s.x) - 60);
    expect(landed).toBe(true);
    expect(["walk", "hop", "in"]).toContain(s.act.k);
    expect(s.y).toBeCloseTo(sc.g(s.x), 0);
  });

  it("does not push one held or in the air off its way", () => {
    const wd = makeWorld(seeded(11)), sc = scene(people(3));
    wd.fightAt = Infinity;
    run(wd, sc, 3);
    const [p, q] = wd.ws;
    // q held right over p.
    expect(grab(wd, q!.w.key, q!.x, q!.y, 0, sc)).toBe(true);
    const px = p!.x;
    for (let i = 0; i < 60; i++) {
      drag(wd, q!.w.key, px, sc.g(px) - 40, i * 16, sc);
      tick(wd, sc, DT);
    }
    const x = q!.x, tx = (q!.act as { tx: number }).tx;
    expect(Math.abs(x - tx)).toBeLessThan(1);
  });
});

describe("bodies (kumo, 2026-12-08: 一定要跳过对面的人 … 扔下去一定会撞到他)", () => {
  // Two on a flat line, no fights.
  const two = () => {
    const sc = scene(people(2), 0, { g: () => 150 });
    const wd = makeWorld(seeded(21));
    wd.fightAt = Infinity;
    run(wd, sc, 1);
    const [A, B] = wd.ws as [State, State];
    return { wd, sc, A, B };
  };
  const gap = (p: State, q: State) => Math.hypot(p.x - q.x, p.y - q.y);

  it("hops over one coming at it, on at its pace, never in it", () => {
    const { wd, sc, A, B } = two();
    ((A.x = 300), (A.dir = 1), (A.v = 35), (B.x = 420), (B.dir = -1), (B.v = -35));
    let hopped = false, least = Infinity;
    for (let i = 0; i < 60 * 6; i++) {
      tick(wd, sc, DT);
      if (A.act.k === "vault" || B.act.k === "vault") hopped = true;
      least = Math.min(least, gap(A, B));
      expect(Math.abs(A.vx)).toBeGreaterThan(3);
      expect(Math.abs(B.vx)).toBeGreaterThan(3);
    }
    expect(hopped).toBe(true);
    expect(least).toBeGreaterThanOrEqual(SIZE - 2);
    // Past each other.
    expect(A.x > B.x).toBe(true);
  });

  it("a throw at one standing bounces off it and sends it off along the blow", () => {
    const { wd, sc, A, B } = two();
    ((B.x = 400), (B.dir = 1), (B.v = 12));
    set(A, { k: "thrown" }, sc.g);
    ((A.x = 300), (A.y = 148), (A.vx = 1500), (A.vy = -90));
    let hitAt = -1, avx = 0;
    for (let i = 0; i < 60 * 3; i++) {
      const before = A.vx;
      tick(wd, sc, DT);
      if (hitAt < 0 && B.act.k === "knocked") ((hitAt = i), (avx = before), expect(B.vx).toBeGreaterThan(0), expect(B.vy).toBeLessThan(0));
      if (hitAt >= 0 && i === hitAt) expect(A.vx).toBeLessThan(avx * 0.5);
      if (hitAt >= 0 && i > hitAt) expect(gap(A, B)).toBeGreaterThanOrEqual(SIZE - 2);
      expect(A.y).toBeLessThanOrEqual(150 + 1e-9);
      expect(B.y).toBeLessThanOrEqual(150 + 1e-9);
    }
    expect(hitAt).toBeGreaterThanOrEqual(0);
    expect(B.x).toBeGreaterThan(420);
    expect(["walk", "hop", "land"]).toContain(B.act.k);
  });

  it("one let fall softly on a head slides off it, the other walking on", () => {
    const { wd, sc, A, B } = two();
    ((B.x = 400), (B.dir = 1), (B.v = 12));
    set(A, { k: "thrown" }, sc.g);
    ((A.x = 400.5), (A.y = 150 - SIZE - 2), (A.vx = 0), (A.vy = 0));
    for (let i = 0; i < 60 * 2; i++) {
      tick(wd, sc, DT);
      expect(B.act.k).not.toBe("knocked");
      if (i > 2) expect(gap(A, B)).toBeGreaterThanOrEqual(SIZE - 2);
    }
    expect(A.y).toBeCloseTo(150, 5);
    expect(Math.abs(A.x - B.x)).toBeGreaterThanOrEqual(SIZE - 2);
  });

  it("tells the line's readout to keep away near a face, and while one is held or flying", () => {
    const { wd, sc, A, B } = two();
    ((A.x = 300), (B.x = 500));
    tick(wd, sc, DT);
    expect(nearFace(wd.ws, A.x, A.y - 11)).toBe(true);
    expect(nearFace(wd.ws, A.x + 17, A.y - 11)).toBe(true);
    expect(nearFace(wd.ws, A.x + 40, A.y - 11)).toBe(false);
    expect(nearFace(wd.ws)).toBe(false);
    expect(grab(wd, B.w.key, B.x, B.y - 11, 0, sc)).toBe(true);
    expect(nearFace(wd.ws, 100, 0)).toBe(true);
    release(wd, B.w.key, 16, sc);
    expect(nearFace(wd.ws)).toBe(true);
    run(wd, sc, 2);
    expect(nearFace(wd.ws)).toBe(false);
  });

  it("one held shoves another aside as it is dragged into it", () => {
    const { wd, sc, A, B } = two();
    ((A.x = 300), (B.x = 420), (B.dir = 1), (B.v = 12));
    expect(grab(wd, A.w.key, A.x, A.y - 11, 0, sc)).toBe(true);
    let shoved = false;
    for (let i = 0; i < 40; i++) {
      drag(wd, A.w.key, 300 + i * 6, 150 - 11, i * 16, sc);
      tick(wd, sc, DT);
      if (B.act.k === "knocked") ((shoved = true), expect(B.vx).toBeGreaterThan(0));
    }
    expect(shoved).toBe(true);
  });
});

describe("a crowd (kumo, 2026-12-08: 来回横跳卡住了)", () => {
  // Faces bunched up on the line: on the flat, a slope and hills, mid-line and at either end;
  // three, and eight. Each pair starts within 1.2 faces (or, harder, already in each other).
  const lines = { flat: () => 150, slope: (x: number) => 260 - 0.35 * x, hills: line(0) };
  const cases: [keyof typeof lines, number, "mid" | "left" | "right", "close" | "in"][] = [];
  for (const ln of Object.keys(lines) as (keyof typeof lines)[]) {
    for (const where of ["mid", "left", "right"] as const) cases.push([ln, 3, where, "close"]);
    cases.push([ln, 8, "mid", "close"], [ln, 8, "mid", "in"], [ln, 3, "mid", "in"]);
  }
  it.each(cases)("on %s, %i at %s (%s): apart within 3 s, none hopping to and fro, nothing broken", (ln, n, where, how) => {
    for (let sd = 0; sd < 6; sd++) {
      const g = lines[ln], sc = scene(people(n), 0, { g }), rnd = seeded(100 + sd), wd = makeWorld(seeded(sd));
      wd.fightAt = Infinity;
      run(wd, sc, 1.5);
      wd.goAt = Infinity;
      const c = where === "mid" ? 400 : where === "left" ? 95 : 705;
      wd.ws.forEach((s, i) => {
        s.x = c + (i - (n - 1) / 2) * SIZE * (how === "close" ? 1 + 0.15 * rnd() : 0.5 + 0.6 * rnd());
        s.dir = rnd() < 0.5 ? 1 : -1;
        s.v = s.dir * 30;
        s.y = g(s.x);
      });
      const starts = new Map<string, number[]>(), was = new Map<string, Kind>();
      let apartAt = -1, worstOverlap = 0;
      for (let f = 0; f < 60 * 8; f++) {
        tick(wd, sc, DT);
        let close = false;
        for (const s of wd.ws) {
          expect(s.y).toBeLessThanOrEqual(g(s.x) + 1e-6);
          const k = s.act.k;
          // A hop: off its feet, over another or knocked (one over another knocked down is one).
          if ((k === "vault" || k === "knocked") && GROUND.has(was.get(s.w.key) ?? "walk")) starts.set(s.w.key, [...(starts.get(s.w.key) ?? []), f]);
          was.set(s.w.key, k);
          for (const o of wd.ws) {
            if (o === s) continue;
            const d = Math.hypot(o.x - s.x, o.y - s.y);
            if (d < SIZE * 1.2) close = true;
            if (apartAt >= 0 && GROUND.has(k) && GROUND.has(o.act.k) && wd.t - s.hit > 250 && wd.t - o.hit > 250) worstOverlap = Math.max(worstOverlap, SIZE - d);
          }
        }
        if (!close && apartAt < 0) apartAt = f;
      }
      const where_ = `${ln} ${n} ${where} ${how} seed ${sd}`;
      expect(apartAt, where_).toBeGreaterThanOrEqual(0);
      expect(apartAt, where_).toBeLessThan(60 * 3);
      // No more than three hops in any 5 s for any one.
      for (const fs of starts.values()) for (const f0 of fs) expect(fs.filter((f) => f >= f0 && f < f0 + 300).length, where_).toBeLessThanOrEqual(3);
      // Once apart, never in each other again on the line.
      expect(worstOverlap, where_).toBeLessThanOrEqual(3);
    }
  });
});

describe("a fight", () => {
  it("is over when the leaper is taken in hand; the other's guard runs out, and it walks on", () => {
    const wd = makeWorld(seeded(5)), sc = scene(people(3), 0, { a: 250, b: 520 });
    run(wd, sc, 3);
    wd.fightAt = wd.t;
    for (let i = 0; i < 600 && !wd.fights.length; i++) tick(wd, sc, DT);
    const f = wd.fights[0]!;
    expect(f).toBeDefined();
    // (Three walkers: one fight alone.)
    expect(wd.fights.length).toBe(1);
    run(wd, sc, 0.4);
    const A = wd.ws.find((s) => s.w.key === f.a)!, B = wd.ws.find((s) => s.w.key === f.b)!;
    expect(A.act.k).toBe("leap");
    expect(B.act.k).toBe("guard");
    expect(grab(wd, A.w.key, A.x, A.y, 0, sc)).toBe(true);
    tick(wd, sc, DT);
    expect(wd.fights).toEqual([]);
    // Nobody down: the next one soon.
    expect(wd.fightAt - wd.t).toBeLessThanOrEqual(3000);
    wd.fightAt = Infinity;
    run(wd, sc, 2);
    expect(["walk", "hop"]).toContain(B.act.k);
  });
});

describe("a long run", () => {
  it.each([0, 1, 2, 3])("keeps every walker on or above the line, its turns defined, no jump while seen, no halt, none in another, two fights at most, each walker in one (seed %i)", (sd) => {
    const rnd = seeded(42 + sd), wd = makeWorld(seeded(9 + 7 * sd));
    const all = [...people(4), { key: "r1", pic: "r1", custom: true }, { key: "logo:codex", pic: "logo:codex", custom: false }, { key: "logo:claude", pic: "logo:claude", custom: false }] as Walker[];
    let pool = all;
    let k = 0, before: ((x: number) => number) | undefined;
    const seen = new Set<string>(), hows = new Set<string>();
    const last = new Map<string, { x: number; y: number; op: number; k: Kind }>();
    let held: string | undefined, now = 0, stomps = 0, backs = 0;
    // On the line: each one's pace as seen (px/s) the frame before and the acts it came by; how
    // many frames on end it has been all but still.
    const pace = new Map<string, { v: number; ks: Kind[]; still: number }>();
    let worstStep = 0, worstGuardStep = 0, longestStill = 0, worstOverlap = 0, vaults = 0, knocks = 0;
    // Two seen, on their way or flying, never in each other but at a blow's moment.
    const SOLO = new Set<Kind>(["walk", "in", "out", "hop", "land", "vault", "thrown"]);
    const PACED = new Set<Kind>([...GROUND, "vault"]);
    let most = 0, soon = 0;
    for (let f = 0; f < 60 * 240; f++) {
      const had = [...wd.fights];
      if (f === 60 * 90) pool = all.slice(0, 5);
      if (f === 60 * 150) pool = all;
      k += 0.004;
      const sc = { ...scene(pool, k), before };
      // Now and then a face taken, dragged about (under the line too) and thrown.
      now += 1000 / 60;
      if (!held && rnd() < 0.004) {
        const s = wd.ws[Math.floor(rnd() * wd.ws.length)];
        if (s && grab(wd, s.w.key, s.x, s.y - 10, now, sc)) held = s.w.key;
      } else if (held) {
        drag(wd, held, 100 + 600 * rnd(), -200 + 600 * rnd(), now, sc);
        if (rnd() < 0.03) ((held = release(wd, held, now, sc) as undefined), (held = undefined));
      }
      tick(wd, sc, DT);
      before = sc.g;
      // Two at most, four walkers in two; one with nobody down brings the next soon.
      expect(wd.fights.length).toBeLessThanOrEqual(2);
      expect(new Set(wd.fights.flatMap((x) => [x.a, x.b])).size).toBe(wd.fights.length * 2);
      most = Math.max(most, wd.fights.length);
      for (const x of wd.fights) hows.add(x.how);
      for (const x of had)
        if (!wd.fights.includes(x) && x.how !== "none") (soon++, expect(wd.fightAt - wd.t).toBeLessThanOrEqual(3000));
      for (const s of wd.ws) {
        const key = s.w.key;
        expect(s.y).toBeLessThanOrEqual(sc.g(s.x) + 1e-6);
        expect(Number.isFinite(s.x) && Number.isFinite(s.y)).toBe(true);
        const p = last.get(key);
        if (p) {
          if (p.k !== s.act.k) {
            seen.add(`${p.k}>${s.act.k}`);
            // Within one frame an act may end at once (a fall from the line itself lands).
            const via = TURNS[p.k].some((m) => m === s.act.k || TURNS[m].includes(s.act.k));
            expect(via, `${p.k} > ${s.act.k}`).toBe(true);
            if (s.act.k === "stomped") stomps++;
            if (s.act.k === "respawn") backs++;
            if (s.act.k === "vault") vaults++;
            if (s.act.k === "knocked") knocks++;
          }
          // Seen (before or after): it moved no faster than the fastest throw, and a little.
          if (p.op > 0.02 || s.op > 0.02) {
            expect(Math.abs(s.x - p.x)).toBeLessThanOrEqual(2600 * DT + 3);
            expect(Math.abs(s.y - p.y)).toBeLessThanOrEqual(2600 * DT + 3);
          }
        }
        if (p) {
          const v = (s.x - p.x) / DT, q = pace.get(key), ks = [...(q?.ks ?? []), s.act.k].slice(-3);
          const ground = ks.length === 3 && ks.every((x) => PACED.has(x));
          // (Not at a blow's moment: a bump may change its pace at once.)
          if (q && ground && wd.t - s.hit > 300) {
            const step = Math.abs(v - q.v);
            if (ks.includes("guard") || ks.includes("vault")) worstGuardStep = Math.max(worstGuardStep, step);
            else worstStep = Math.max(worstStep, step);
          }
          // A landing may settle a moment (and eases back into its walk); nothing else stops.
          const still = ground && !ks.includes("land") && Math.abs(v) < 3 ? (q?.still ?? 0) + 1 : 0;
          longestStill = Math.max(longestStill, still);
          pace.set(key, { v, ks, still });
        }
        last.set(key, { x: s.x, y: s.y, op: s.op, k: s.act.k });
      }
      for (const p of wd.ws)
        for (const q of wd.ws) {
          if (p === q || p.op < 0.5 || q.op < 0.5 || !SOLO.has(p.act.k) || !SOLO.has(q.act.k) || wd.t - p.hit < 250 || wd.t - q.hit < 250) continue;
          worstOverlap = Math.max(worstOverlap, SIZE - Math.hypot(p.x - q.x, p.y - q.y));
        }
      expect(new Set(wd.ws.map((s) => s.w.pic)).size).toBe(wd.ws.length);
      expect(wd.ws.length).toBeLessThanOrEqual(8);
    }
    // Its pace on the line eased, never stepped (a dodge's step aside on top of it is quicker but
    // eased too), and never still for more than the frames a turn round passes through 0 in.
    expect(worstStep).toBeLessThanOrEqual(ACC * DT + 0.01);
    expect(worstGuardStep).toBeLessThan(25);
    // (A turn round passes through 0 in two or three frames; one turned back at once, in six.)
    expect(longestStill).toBeLessThanOrEqual(6);
    expect(worstOverlap).toBeLessThanOrEqual(3);
    expect(vaults).toBeGreaterThan(0);
    expect(most).toBe(2);
    expect(soon).toBeGreaterThan(0);
    expect(knocks).toBeGreaterThan(0);
    expect([...hows].sort()).toEqual(["brace", "counter", "dodge", "none"]);
    expect(stomps).toBeGreaterThan(0);
    expect(backs).toBeGreaterThan(0);
    expect(seen.has("held>thrown") && seen.has("thrown>land")).toBe(true);
  });
});
