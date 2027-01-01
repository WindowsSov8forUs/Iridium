// What the frames of a page (probe.mjs) say of its heights and places: the lab's scenes (run.mjs) and the tapes
// (play.mjs) are held to the same. By itself: judge.mjs <out.json> [end|hold] [<tape>]: what is wrong, one a line,
// and with the tape what the page had just been told when it went so.
import { readFileSync } from "node:fs";
import { pathToFileURL } from "node:url";

/** What the frames say. mode: "end" (follows: nothing seen goes down), "hold" (read further up:
 *  nothing seen moves), "free" (only jumps, blanks and overlaps are looked at). */
export function judge({ F: all, marks, moves }, { mode = "end", foot = 20 } = {}) {
  // Looked at with a draw between the frame and the look: a row grown whose box is not told yet. Never
  // painted (the box is told before the next frame is): but twice in a row it was.
  const odd = (f) => f.G.some(([, , h, ih, gone]) => !gone && ih >= 0 && Math.abs(ih - h) > 1);
  const F = all.filter((f, i) => !odd(f) || (all[i + 1] && odd(all[i + 1])));
  const bad = [], heights = [], t0 = F[0]?.t ?? 0, at = (f) => Math.round(f.t - t0);
  const add = (kind, f, px, what) => bad.push({ kind, t: at(f), px: Math.round(px * 10) / 10, what });
  const seen = (f, top, h) => top + h > f.top + 48 && top < f.foot;
  // How far each thing seen went, frame by frame.
  const D = [];
  for (let i = 1; i < F.length; i++) {
    const a = F[i - 1], b = F[i];
    if (a.log !== b.log) { D.push(null); continue; }
    const was = new Map(a.M.map((m) => [m[0], m])), d = [];
    for (const m of b.M) {
      const p = was.get(m[0]);
      if (!p) continue;
      if (seen(a, p[1], p[2]) || seen(b, m[1], m[2])) d.push([m[0], m[1] - p[1], m[2] - p[2], m[1], m[2], m[1] - m[3] - p[1], -p[3]]);
      if (Math.abs(m[2] - p[2]) > 0.6) heights.push([at(b), m[0], p[2], m[2]]);
    }
    D.push({ d, dt: b.t - a.t });
  }
  // The turn over, the room under its last words is given up, and all goes down by it.
  const given = moves.filter((m) => m.why === "give").map((m) => (m.t ?? m.at ?? 0) - t0);
  // Room under the last row filled by words written over others: those go down by as much.
  const filled = F.flatMap((f, i) => (i && F[i - 1].log === f.log && F[i - 1].room - f.room > 1 ? [{ t: at(f), px: F[i - 1].room - f.room, fell: new Map() }] : []));
  const fills = (k, d, t) => filled.some((x) => t >= x.t && t < x.t + 500 && x.fell.set(k, (x.fell.get(k) ?? 0) + d).get(k) < x.px + 2);
  let down = 0, worst = 0, far = -Infinity;
  for (let i = 0; i < D.length; i++) {
    if (!D[i]) continue;
    const f = F[i + 1];
    let snap = null;
    // The most of a way that is gone in the time between two looks (slide.ts rising, sending).
    const part = Math.min(1, (D[i].dt + 17) * 0.0125);
    for (const [k, d, , top, h, to, left] of D[i].d) {
      // On its way to its place (to: how far off that was at the look before), or to the one it had till then
      // (left: what was behind it still); else it stands.
      const past = d - Math.min(Math.max(d, Math.min(0, to * part, left * part)), Math.max(0, to * part, left * part));
      // Up out of sight it is at its place at once, and nobody sees it.
      if (Math.abs(past) > 6 && (d > 0 || seen(f, top, h)) && (!snap || Math.abs(past) > Math.abs(snap[1]))) snap = [k, past, top];
    }
    // More than a pane of it come in one frame, what was on its way with it: at its place at once, and all that
    // comes with it till that is painted (engine.ts now).
    if (f.sh - F[i].sh + Math.max(0, ...F[i].M.map((m) => m[3])) > f.ch) far = f.t + 60;
    if (snap && f.t > far && mode !== "scroll") add("jump", f, snap[1], `${snap[0]} at ${snap[2]} dt ${Math.round(D[i].dt)}`);
    // Under a wheel all goes alike: what does not grew or shrank under the eyes.
    if (mode === "scroll" && D[i].d.length > 1) {
      const by = D[i].d.map((x) => x[1]).sort((a, b) => a - b), mid = by[by.length >> 1], odd = D[i].d.reduce((m, x) => (Math.abs(x[1] - mid) > Math.abs(m[1] - mid) ? x : m));
      if (Math.abs(odd[1] - mid) > 1.5) add("uneven", f, odd[1] - mid, `${odd[0]} at ${odd[3]}`);
    }
    if (mode === "end") for (const [k, d] of D[i].d) if (d > 1.5 && !fills(k, d, at(f)) && !given.some((t) => at(f) >= t && at(f) < t + 500 + D[i].dt)) (down++, d > worst && ((worst = d), bad.push({ kind: "down", t: at(f), px: d, what: k })));
  }
  // Read further up, what is at the top of what is seen stays; what is under a row that grows there goes by as much.
  if (mode === "hold") {
    let off = 0, most = null;
    for (let i = 1; i < F.length; i++) {
      const a = F[i - 1], b = F[i], was = new Map(a.M.map((m) => [m[0], m[1]]));
      const top = a.log === b.log && b.M.filter((m) => was.has(m[0]) && m[1] >= b.top && seen(b, m[1], m[2])).sort((x, y) => x[1] - y[1])[0];
      if (!top) continue;
      off += top[1] - was.get(top[0]);
      if (Math.abs(off) > 1.5 && (!most || Math.abs(off) > Math.abs(most[1]))) most = [b, off, top[0]];
    }
    if (most) add("drift", most[0], most[1], most[2]);
  }
  // Up, down and up again, each by more than 3px, however smooth each of them is.
  if (mode === "end") {
    const way = new Map();
    for (const f of F) for (const m of f.M) {
      if (!seen(f, m[1], m[2])) continue;
      const w = way.get(m[0]) ?? way.set(m[0], { y: m[1], dir: 0, turns: 0, first: 0 }).get(m[0]), d = m[1] - w.y;
      if (w.dir * d >= 0 && w.dir) w.y = m[1];
      else if (Math.abs(d) > 3) {
        if (w.dir && ++w.turns === 1) w.first = at(f);
        Object.assign(w, { dir: Math.sign(d), y: m[1], last: at(f) });
      }
    }
    for (const [k, w] of way) if (w.turns > 2) bad.push({ kind: "to and fro", t: w.first, px: w.turns, what: `${k} till ${w.last}` });
  }
  let most = { px: 0 };
  let blank = 0, hole = 0, over = 0, cut = 0;
  for (const f of F) {
    for (const [k, top, h, ih, gone] of f.G) {
      if (gone || !seen(f, top, h)) continue;
      if (ih < 0 && h > 30 && ++hole === 1) add("hole", f, h, k);
      if (ih >= 0 && Math.abs(ih - h) > 1 && ++cut === 1) add("cut", f, h - ih, k);
    }
    const g = f.G.filter((x) => x[2] > 0 && !x[4]);
    for (let i = 1; i < g.length; i++) if (g[i - 1][1] + g[i - 1][2] > g[i][1] + 1.5 && seen(f, g[i][1], g[i][2]) && ++over === 1) add("overlap", f, g[i - 1][1] + g[i - 1][2] - g[i][1], `${g[i - 1][0]} over ${g[i][0]}`);
    // What is seen of one thing over the next: words on words.
    const m = f.M.filter((a) => a[4] < a[2]);
    for (const a of m) for (const b of m) {
      // Laid out one in the other, or beside it: no matter.
      if (a[1] - a[3] + a[2] > b[1] - b[3] + 1 || b[1] - b[3] < a[1] - a[3]) continue;
      const px = Math.min(a[1] + a[2] - a[4], b[1] + b[2]) - Math.max(b[1], a[1]);
      if (px > 4 && px > most.px && b[1] < f.foot && a[1] + a[2] - a[4] > f.top) most = { px, f, what: `${a[0]} on ${b[0]}` };
    }
    const last = g.at(-1);
    if (last) blank = Math.max(blank, f.foot - (last[1] + last[2]));
  }
  if (most.px) add("words on words", most.f, most.px, most.what);
  const z = F.at(-1);
  if (z) {
    const left = z.sh - z.ch - z.st, last = z.G.filter((x) => x[2] > 0 && !x[4]).at(-1), gap = last ? z.foot - (last[1] + last[2]) : 0;
    if (mode === "end" && left > 2) add("not at end", z, left, "");
    if (mode === "end" && gap > foot + 12 && z.sh > z.ch) add("blank left", z, gap, `room ${z.room}`);
  }
  const long = Math.max(0, ...D.map((x) => x?.dt ?? 0));
  return { frames: F.length, bad, worstDown: Math.round(worst * 10) / 10, blank: Math.round(blank), heights, longest: Math.round(long), marks: marks.map(([t, x]) => [Math.round(t - t0), x]), moves: moves.map((m) => [Math.round((m.t ?? m.at ?? 0) - t0), m.who, m.why, m.dy ?? "", m.note ?? ""]) };
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? "").href) {
  const [file, mode = "end", from] = process.argv.slice(2), rec = JSON.parse(readFileSync(file, "utf8")), r = judge(rec, { mode });
  const wire = from ? JSON.parse(readFileSync(from, "utf8")).wire : [], first = (rec.F[0]?.t ?? 0) + (rec.at ?? 0);
  const said = (m) => { const b = JSON.parse(m).body ?? {}, e = b.message; return b.type === "state" || b.type === "draft" ? `${b.type} ${String(b.key ?? b._data?.key ?? "").slice(0, 40)}` : e ? `${b.type} ${e.id}${b._data?.writing ? " (writing)" : ""}` : ""; };
  for (const x of r.bad) {
    const t = first + x.t, near = wire.filter(([at, m]) => at > t - 400 && at < t + 20 && !m.startsWith('{"op":7')).map(([at, m]) => `${Math.round(at - t)} ${said(m)}`);
    console.log(`${x.kind}\t${(x.t / 1000).toFixed(2)}s\t${x.px}\t${x.what}${near.length ? "\t<- " + [...new Set(near)].slice(-4).join(", ") : ""}`);
  }
  console.log(rec.F.length ? `${r.bad.length ? "✗" : "✓"} ${r.frames} frames, the longest ${r.longest} ms, down ${r.worstDown} px, blank ${r.blank} px` : "✗ no frame seen");
}
