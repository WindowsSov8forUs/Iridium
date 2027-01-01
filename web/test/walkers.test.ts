import { describe, expect, test } from "vitest";
import { ROOM, SIZE, STEP, drag, find, grab, lasts, letGo, makeWorld, release, step, unwear, walls, waveStrength, wear, type Scene, type Who, type World } from "../src/home/balls";
import { lineOf } from "../src/home/line";
import { TAP, TIER, WHOLE, strength } from "../src/home/stage-engine";

function mulberry32(seed: number) {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

const POOL: Who[] = Array.from({ length: 8 }, (_, i) => ({ key: `u:${i}`, pic: `u:${i}`, custom: true, person: i < 4 }));

function hilly(pool = POOL, w = 1000): Scene {
  const y = (x: number) => 170 - 32 * Math.sin((x / w) * Math.PI * 2.2) - 14 * Math.cos((x / w) * Math.PI * 4.1);
  return { pool, y, a: w * 0.11, b: w * 0.89, w, sky: -260, peaks: [w * 0.23, w * 0.68], valleys: [w * 0.455] };
}
const go = (wd: World, sc: Scene, s: number, each?: () => void) => {
  for (let i = 0; i < s / STEP; i++) (step(wd, sc), each?.());
};
/** Nothing out of its bounds, nothing further in a step than it may go. */
const sound = (wd: World, sc: Scene) => {
  const [lo, hi] = walls(sc.w);
  for (const b of wd.balls) {
    expect(Number.isFinite(b.x + b.y + b.q + b.rot)).toBe(true);
    if (!b.way) expect(b.x >= lo - 1e-6 && b.x <= hi + 1e-6).toBe(true);
    expect(b.y).toBeLessThanOrEqual(sc.y(b.x) + 1e-6);
  }
};

describe("the faces on the home page's line", () => {
  test("one thrown bounces off the walls and is walking again", () => {
    const wd = makeWorld(mulberry32(7)), sc = hilly(POOL.slice(0, 3), 900);
    go(wd, sc, 1);
    const b = wd.balls[1]!;
    expect(grab(wd, b.w.key, b.x, b.y - 10)).toBe(true);
    drag(wd, b.w.key, b.x + 60, b.y - 120, 0, sc);
    go(wd, sc, 0.2);
    release(wd, b.w.key, 1900, -900);
    let left = false, right = false, t = 0;
    const [lo, hi] = walls(sc.w);
    while (b.mode === "air" && t < 60) {
      (step(wd, sc), (t += STEP), sound(wd, sc));
      if (b.x <= lo + 1) left = true;
      if (b.x >= hi - 1) right = true;
    }
    expect(right).toBe(true);
    expect(left).toBe(true);
    expect(b.mode).toBe("line");
  });

  test("a wave held for longer throws higher, up to the last tier; a tap makes none", () => {
    expect(strength(TAP / 2)).toBe(0);
    expect(strength(WHOLE + 2)).toBe(strength(WHOLE));
    const lift = (s: number) => {
      const wd = makeWorld(mulberry32(19)), sc = { ...hilly(POOL, 1400), calm: true };
      go(wd, sc, 1);
      const from = wd.balls[2]!, top = new Map<string, number>();
      letGo(wd, from.x + 14, from.y - 40, strength(s));
      go(wd, sc, 2.8, () => {
        sound(wd, sc);
        for (const b of wd.balls) if (b.mode === "air" && !b.hop) top.set(b.w.key, Math.max(top.get(b.w.key) ?? 0, sc.y(b.x) - b.y));
      });
      return Math.max(0, ...top.values());
    };
    const tier1 = lift(TAP + TIER), tier2 = lift(TAP + 2 * TIER), tier3 = lift(WHOLE);
    expect(tier1).toBeGreaterThan(0);
    expect(tier2).toBeGreaterThan(tier1);
    expect(tier3).toBeGreaterThan(tier2);
  });

  test("a short wave after a long wave expires on time without leaving NaN amplitude", () => {
    const wd = makeWorld(mulberry32(23)), sc = { ...hilly(POOL.slice(0, 2), 1000), calm: true };
    const big = strength(WHOLE), small = strength(TAP + 0.08);
    letGo(wd, 500, 140, big);
    go(wd, sc, 0.2);
    letGo(wd, 500, 140, small);
    expect(wd.swells).toHaveLength(2);
    go(wd, sc, lasts(small) + 0.05, () => {
      for (const s of wd.swells) expect(Number.isFinite(waveStrength(s))).toBe(true);
    });
    expect(wd.swells).toHaveLength(1);
    expect(wd.swells[0]!.c).toBe(big);
    expect(waveStrength({ x: 500, y: 140, c: small, age: lasts(small) + 0.2, had: new Set() })).toBe(0);
  });

  test("a crowd in one heap comes apart", () => {
    const wd = makeWorld(mulberry32(42)), sc = hilly();
    step(wd, sc);
    wd.balls.forEach((b, i) => Object.assign(b, { x: 460 + (i - 3.5) * 8, dir: i % 2 ? -1 : 1, v: i % 2 ? -30 : 30 }));
    const apart = () => {
      const on = wd.balls.filter((b) => b.mode === "line").sort((p, q) => p.x - q.x);
      return on.length > 2 && on.every((b, i) => !i || b.x - on[i - 1]!.x >= SIZE * 0.8);
    };
    expect(apart()).toBe(false);
    for (let t = 0; !apart() && t < 60; t += STEP) (step(wd, sc), sound(wd, sc));
    expect(apart()).toBe(true);
  });

  test("one taken off the line by the planet is not let on again till it is given back", () => {
    const wd = makeWorld(mulberry32(3)), sc = hilly(POOL.slice(0, 4));
    go(wd, sc, 1);
    const key = wd.balls[0]!.w.key, who = wd.balls[0]!.w;
    grab(wd, key, 200, 100);
    wear(wd, key);
    go(wd, sc, 20);
    expect(find(wd, key)).toBeUndefined();
    unwear(wd, who, 600, -60, false, sc);
    expect(find(wd, key)?.mode).toBe("air");
    go(wd, sc, 4);
    const b = find(wd, key)!;
    expect(b.mode === "line" || b.hop).toBe(true);
  });

  test("the ground rising carries those on it, and moves none of them across", () => {
    const wd = makeWorld(mulberry32(5)), low = hilly(POOL.slice(0, 3)), sc = { ...low, calm: true };
    go(wd, sc, 1);
    let up = 0;
    const y = (x: number) => low.y(x) - up, x0 = wd.balls.map((b) => b.x);
    for (let i = 0; i < 0.3 / STEP; i++) ((up += 40 * (STEP / 0.3)), step(wd, { ...sc, y }, () => -40 / 0.3));
    for (const b of wd.balls) expect(b.y).toBeLessThanOrEqual(y(b.x) + 1e-6);
    wd.balls.forEach((b, i) => expect(Math.abs(b.x - x0[i]!)).toBeLessThan(ROOM));
  });

  test("the line goes through its days and never past one", () => {
    const l = lineOf([3, 0, 0, 9, 4, 4, 7], 9, { w: 1000, h: 214, top: 40 });
    for (const [x, y] of l.at) expect(l.y(x)).toBeCloseTo(y, 4);
    for (let x = 0; x <= 1000; x += 3) expect(l.y(x) >= 40 - 1e-6 && l.y(x) <= 214 - 26 + 1e-6).toBe(true);
    expect(l.peaks).toHaveLength(1);
  });
});
