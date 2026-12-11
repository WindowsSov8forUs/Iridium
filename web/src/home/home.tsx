// The home page (kumo, 2026-12-07; docs/前端设计规范.md "主页"): what the pane with no channel open
// shows, never scrolled. Its body: today's tokens large, and the last seven days drawn as one
// smooth line the pane's width, its ends and foot fading into the paper. Under it one floating
// capsule, a segment each with its own small picture: 额度 (each agent's logo and its small quota
// bars, as on an agent member's row, all at once), 文件 (the file browser), a terminal at
// this computer, the version (its changelog). A segment pressed opens its panel (panel.tsx), 文件
// the file browser's window. 进行中, 电脑 and 在线 are not drawn (kumo, 2026-12-07, 12-08); their
// panels stay. Who is online walks the line (climbers.tsx).
//
// It is never still, but moves only as it means something (kumo, 2026-12-07: 不要做那么多无意义的
// 动向): one line, no shadows, no light running; it only breathes slowly, its colour turning
// through soft hues (waveHue: held a while, then over to the next; never green), today's dot
// breathing (quicker while an agent works). And it answers: opened, the line draws itself left to
// right and the number counts up; as a turn ends the usage is asked again, the number and today's
// point going over to the new value; pointed at, the line shows that day's tokens. The capsule
// itself keeps still: no segment turns or changes its length (kumo, 2026-12-07).
import { Dialog } from "@base-ui/react/dialog";
import { Popover } from "@base-ui/react/popover";
import { useQuery } from "../api/query";
import { Fragment, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { api, queryClient } from "../api/client";
import { reduced } from "../motion";
import { HomeOnlineMax, type Agent, type HomeLogin, type HomeWindow, type Release, type Role, type Session } from "../api/types.gen";
import { useApps, useManages, useUpdate, versionShown } from "../data";
import { FileWindow } from "../file-window";
import { t, tIn, useLang, type Lang } from "../i18n";
import { createAt } from "../places";
import { useQuota } from "../quota";
import { openUsage } from "../route";
import { useCarried, useList } from "../store";
import { who } from "../who";
import { useRoles } from "../roles";
import { agentName, AGENTS, Bars, cn, keep, kept, PopSurface, SHELL, SHELL_LINE, Logo, PHONE, tokens, useMedia } from "../ui";
import { usageAhead, usageQ } from "../usage";
import { Face } from "../chat/channel/face";
import { MiniBars } from "../chat/meters";
import { mayShell, openTermAt, termAhead } from "../tty/open";
import { ArrowUp } from "lucide-react";
import { PULL } from "../sheet";
import { useMe } from "../data";
import { openGame } from "../game/open";
import { useFun } from "../fun";
import { Climbers, type Walker } from "./climbers";
import { homeQ, useChangelog, useHomeSums, useRunning, type Running } from "./data";
import { HomePanel, type Kind } from "./panel";

/** The line's height, and how far its top and foot keep from the edge. */
// The foot leaves room under a day of none: the stroke, today's dot and its glow whole (kumo,
// 2026-12-08: a zero day's line sat on the box's edge, half cut).
const BOX_H = 214, TOP = 22, FOOT = 26;

/** Values that go over to new ones (ease-out, ms long) rather than jump; from 0 the first time
 *  (there: where they are). Reduced motion: at once. */
function useTween(to: number[], ms = 700, there = false): number[] {
  const [now, setNow] = useState<number[]>(() => (reduced() || there ? to : to.map(() => 0)));
  const from = useRef(now);
  const key = to.join(",");
  useEffect(() => {
    if (reduced()) return void ((from.current = to), setNow(to));
    const start = from.current, t0 = performance.now();
    let raf = 0;
    const step = (t: number) => {
      const k = Math.min(1, (t - t0) / ms), e = 1 - (1 - k) ** 3;
      const v = to.map((x, i) => (start[i] ?? 0) + (x - (start[i] ?? 0)) * e);
      from.current = v;
      setNow(v);
      if (k < 1) raf = requestAnimationFrame(step);
    };
    raf = requestAnimationFrame(step);
    return () => cancelAnimationFrame(raf);
  }, [key, ms]);
  return now;
}

/** The slopes of a monotone cubic through pts (x growing): each the weighted mean of the slopes
 *  either side, none where the line turns, held to three times the lesser (Fritsch–Carlson). */
export function monotone(pts: readonly (readonly [number, number])[]): number[] {
  const n = pts.length;
  if (n < 2) return pts.map(() => 0);
  const h = (i: number) => pts[i + 1]![0] - pts[i]![0];
  const s = (i: number) => (h(i) ? (pts[i + 1]![1] - pts[i]![1]) / h(i) : 0);
  const out = pts.map((_, i) => {
    if (i === 0 || i === n - 1) return 0;
    const s0 = s(i - 1), s1 = s(i), h0 = h(i - 1), h1 = h(i);
    if (s0 * s1 <= 0) return 0;
    const p = (s0 * h1 + s1 * h0) / (h0 + h1);
    return Math.sign(s0) * Math.min(Math.abs(s0), Math.abs(s1), 0.5 * Math.abs(p)) * 2;
  });
  // The ends: as d3's, half way from the slope next to them to the chord's.
  out[0] = h(0) ? (3 * s(0) - out[1]!) / 2 : 0;
  out[n - 1] = h(n - 2) ? (3 * s(n - 2) - out[n - 2]!) / 2 : 0;
  // Held so the ends turn no further than their chords.
  if (out[0]! * s(0) < 0) out[0] = 0;
  if (out[n - 1]! * s(n - 2) < 0) out[n - 1] = 0;
  return out;
}

/** A day's one letter (一 … 日; M … S), from its date (YYYY-MM-DD). */
const dayLetter = (day: string, lang: Lang) => {
  const d = new Date(`${day}T12:00:00`);
  return lang === "en" ? "SMTWTFS"[d.getDay()]! : "日一二三四五六"[d.getDay()]!;
};

/** The last seven days as one smooth line (Catmull-Rom as cubic Béziers) the box's width: the
 *  days under the middle (at most 720 px), the line running on flat past both ends; today a dot. */
function Wave({ days, busy, walkers, faces, tall }: { days: { day: string; n: number }[]; busy: boolean; walkers?: Walker[]; faces?: boolean; tall?: boolean }) {
  // The walkers with 风味装饰 alone (kumo, 2026-12-08), faded in and out; gone a while after off.
  const [walking, setWalking] = useState(!!faces);
  useEffect(() => {
    if (faces) return void setWalking(true);
    const t = setTimeout(() => setWalking(false), 450);
    return () => clearTimeout(t);
  }, [faces]);
  // On a phone a touch taller (kumo, 2026-12-08: more room between the line and its days).
  const H = tall ? BOX_H + 26 : BOX_H;
  const lang = useLang();
  const vals = useTween(days.map((d) => d.n), 900);
  const [hover, setHover] = useState<number | null>(null);
  // The day's readout not over a face nor while one is in a hand or the air (kumo, 2026-12-08):
  // the pointer in the box, as the faces read it each frame (climbers.tsx).
  const point = useRef<{ x: number; y: number } | null>(null);
  const [near, setNear] = useState(false);
  // The last day pointed at, drawn while it fades out.
  const lastDay = useRef<number | null>(null);
  if (hover !== null) lastDay.current = hover;
  const day = lastDay.current;
  const box = useRef<HTMLDivElement>(null);
  const [w, setW] = useState(0);
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setW(el.clientWidth));
    ro.observe(el);
    setW(el.clientWidth);
    return () => ro.disconnect();
  }, []);
  const span = Math.min(720, w * 0.8), x0 = (w - span) / 2;
  // The scale goes over too, so a switch to other values glides, never jumps (kumo, 2026-12-08).
  const [most = 1] = useTween([Math.max(1, ...days.map((d) => d.n))], 900, true);
  const v = (i: number) => vals[i] ?? 0;
  // With faces walking, the top kept lower: a hop at the highest peak stays under the number.
  const top = walkers ? TOP + 18 : TOP;
  const y = (n: number) => H - FOOT - (n / most) * (H - top - FOOT);
  const at = days.map((_, i) => [x0 + (i * span) / Math.max(1, days.length - 1), y(v(i))] as const);
  // A smooth line (Catmull-Rom as cubic Béziers) through the days, run on flat past both ends.
  type Seg4 = [readonly [number, number], readonly [number, number], readonly [number, number], readonly [number, number]];
  const line = (segs: Seg4[]) => {
    const pts = at.length ? [[0, y(v(0) * 0.6)] as const, ...at, [w, at.at(-1)![1]] as const] : [];
    let d = pts.length ? `M${pts[0]![0]},${pts[0]![1]}` : "";
    // A monotone cubic (as d3's monotoneX, Fritsch–Carlson): between two days it never goes
    // past either, so a day of none is the line's floor, never under it (kumo, 2026-12-08).
    const m = monotone(pts);
    for (let i = 0; i < pts.length - 1; i++) {
      const p1 = pts[i]!, p2 = pts[i + 1]!, h = (p2[0] - p1[0]) / 3;
      const c1 = [p1[0] + h, p1[1] + m[i]! * h] as const, c2 = [p2[0] - h, p2[1] - m[i + 1]! * h] as const;
      segs.push([p1, c1, c2, p2]);
      d += ` C${c1[0]},${c1[1]} ${c2[0]},${c2[1]} ${p2[0]},${p2[1]}`;
    }
    return d;
  };
  const segs: Seg4[] = [];
  const d = line(segs);
  // The line's height at x: its segment's t found by halving (x grows with t along each).
  const yAt = (x: number) => {
    const sg = segs.find((g) => x >= g[0][0] && x <= g[3][0]) ?? (x < (segs[0]?.[0][0] ?? 0) ? segs[0] : segs.at(-1));
    if (!sg) return H;
    const bz = (a: number, b: number, c: number, e: number, u: number) => (1 - u) ** 3 * a + 3 * (1 - u) ** 2 * u * b + 3 * (1 - u) * u * u * c + u ** 3 * e;
    let lo = 0, hi = 1;
    for (let n = 0; n < 14; n++) {
      const mid = (lo + hi) / 2;
      if (bz(sg[0][0], sg[1][0], sg[2][0], sg[3][0], mid) < x) lo = mid;
      else hi = mid;
    }
    return bz(sg[0][1], sg[1][1], sg[2][1], sg[3][1], (lo + hi) / 2);
  };
  const peaks = at.filter((_, i) => i > 0 && i < at.length - 1 && v(i) > v(i - 1) && v(i) > v(i + 1)).map((p) => p[0]);
  const valleys = at.filter((_, i) => i > 0 && i < at.length - 1 && v(i) < v(i - 1) && v(i) < v(i + 1)).map((p) => p[0]);
  const now = at.at(-1);
  const fade = "linear-gradient(90deg, transparent, #000 18%, #000 82%, transparent)";
  return (
    <div ref={box} className="w-full">
      {w > 0 && now && (
        <div
          className="relative"
          onPointerMove={(e) => {
            const r = e.currentTarget.getBoundingClientRect();
            point.current = { x: e.clientX - r.left, y: e.clientY - r.top };
          }}
          onPointerLeave={() => (point.current = null)}
        >
        <svg
          viewBox={`0 0 ${w} ${H}`}
          width={w}
          height={H}
          aria-hidden
          className="block"
          style={{ maskImage: fade, WebkitMaskImage: fade }}
          onPointerMove={(e) => {
            const x = e.clientX - e.currentTarget.getBoundingClientRect().left;
            const i = Math.round(((x - x0) / Math.max(1, span)) * (days.length - 1));
            setHover(i >= 0 && i < days.length && Math.abs(x - (at[i]?.[0] ?? -999)) < span / days.length ? i : null);
          }}
          onPointerLeave={() => setHover(null)}
        >
          <defs>
            <linearGradient id="home-s" x1="0" x2="1">
              <stop offset=".15" stopColor="var(--wave-a)" />
              <stop offset=".85" stopColor="var(--wave-b)" />
            </linearGradient>
            <linearGradient id="home-f" x1="0" y1="0" x2="0" y2="1">
              <stop offset="0" stopColor="var(--wave-b)" stopOpacity=".2" />
              <stop offset="1" stopColor="var(--wave-b)" stopOpacity="0" />
            </linearGradient>
            <radialGradient id="home-g">
              <stop offset="0" stopColor="var(--wave-b)" stopOpacity=".35" />
              <stop offset="1" stopColor="var(--wave-b)" stopOpacity="0" />
            </radialGradient>
          </defs>
          {/* One line, breathing slowly (its light alone; kumo, 2026-12-07: 不要做那么多无意义的动向). */}
          <g className="motion-safe:animate-[home-glow_6s_ease-in-out_1.2s_infinite]">
            <path d={`${d} L${w},${H} L0,${H} Z`} fill="url(#home-f)" className="motion-safe:animate-[home-in_700ms_ease-out_300ms_backwards]" />
            <path d={d} fill="none" stroke="url(#home-s)" strokeWidth={2.5} strokeLinecap="round" pathLength={1} strokeDasharray="1 0" className="motion-safe:animate-[home-draw_1100ms_cubic-bezier(.4,0,.2,1)_backwards]" />
          </g>
          <circle cx={now[0]} cy={now[1]} r={22} fill="url(#home-g)" className={cn("origin-center [transform-box:fill-box]", busy ? "motion-safe:animate-[home-breathe_3s_ease-in-out_infinite]" : "motion-safe:animate-[home-breathe_6s_ease-in-out_infinite]")} />
          <circle cx={now[0]} cy={now[1]} r={5} fill="var(--paper)" stroke="var(--wave-b)" strokeWidth={2.5} className="motion-safe:animate-[home-in_400ms_ease-out_900ms_backwards]" />
        </svg>
        {walkers && walking && (
          <div className={cn("pointer-events-none absolute inset-0 transition-opacity duration-400 ease-(--ease-out)", faces ? "opacity-100" : "opacity-0")}>
            <Climbers pool={walkers} y={yAt} width={w} from={x0} to={x0 + span} peaks={peaks} valleys={valleys} point={point} onNear={setNear} />
          </div>
        )}
        {/* The day pointed at: over the faces walking (kumo, 2026-12-08: one passing hid it), its
            number on a little paper. */}
        {day !== null && at[day] && days[day] && (
          <svg viewBox={`0 0 ${w} ${H}`} width={w} height={H} aria-hidden className={cn("pointer-events-none absolute inset-0 overflow-visible transition-opacity duration-150 ease-out", hover !== null && !near ? "opacity-100" : "opacity-0")}>
            <line x1={at[day][0]} x2={at[day][0]} y1={at[day][1] + 8} y2={H} stroke="var(--ink)" strokeOpacity={0.15} />
            <circle cx={at[day][0]} cy={at[day][1]} r={3.5} fill="var(--ink)" stroke="var(--paper)" strokeWidth={1.5} />
            <rect x={at[day][0] - (tokens(days[day].n).length * 7.4 + 12) / 2} y={at[day][1] - 29} width={tokens(days[day].n).length * 7.4 + 12} height={19} rx={9.5} fill="var(--paper)" fillOpacity={0.92} />
            <text x={at[day][0]} y={at[day][1] - 15.5} textAnchor="middle" className="fill-ink text-[12px] font-semibold tabular-nums">{tokens(days[day].n)}</text>
          </svg>
        )}
        </div>
      )}
      <div className={cn("relative mx-auto h-5", tall ? "mt-3" : "mt-1.5")} style={{ width: span || undefined }}>
        {days.map((x, i) => {
          const today = i === days.length - 1;
          return (
            <span key={x.day} className={cn("absolute grid h-5 min-w-5 -translate-x-1/2 place-items-center rounded-full px-1 text-[11px] tabular-nums", today ? "bg-(--wave-deep) font-semibold text-[#fff]" : "text-ink-4")} style={{ left: `${(i * 100) / Math.max(1, days.length - 1)}%` }}>
              {dayLetter(x.day, lang)}
            </span>
          );
        })}
      </div>
    </div>
  );
}

/** A segment of the capsule: its picture, its number, its name; pressed, what it opens. On a
 *  phone its picture and number alone, its name in its label, so the capsule fits one row. bare:
 *  its picture alone, its name in its label (the terminal, the version). nw: the number's width,
 *  room to spare, so the capsule keeps its length as it changes. ahead: what it opens, fetched as
 *  it is pointed at or pressed. */
/** A segment's look: a key in the capsule, a hairline between it and the one before. */
// No grey pill under a key pointed at (kumo, 2026-12-08: a frame round a frame, 外面这一圈好丑): its
// name and picture go from faint to ink instead; a focus ring for the keyboard alone.
const SEG_LOOK = "group g-press relative flex shrink-0 items-center rounded-full py-2 text-[13px] whitespace-nowrap outline-none focus-visible:ring-2 focus-visible:ring-ink/20 [&+&]:before:absolute [&+&]:before:inset-y-[25%] [&+&]:before:-left-px [&+&]:before:w-px [&+&]:before:bg-edge [&+&]:before:content-['']";

function Seg({ open, pic, n, nw, name, phone, bare, ahead, big }: { open: () => void; pic: React.ReactNode; n?: string; nw?: string; name: string; phone?: boolean; bare?: boolean; ahead?: () => void; big?: boolean }) {
  const num = n !== undefined && <b className={cn("text-center font-semibold tabular-nums", nw)}>{n}</b>;
  const keys = { type: "button" as const, onClick: open, onPointerEnter: ahead, onFocus: ahead, onPointerDown: ahead, title: name };
  // big: the computer's floating capsule, a size up (kumo, 2026-12-08: it looked too small).
  const look = cn(SEG_LOOK, big && "py-2.5 text-[14px]");
  if (phone || bare)
    return (
      <button {...keys} aria-label={n === undefined ? name : `${n} ${name}`} className={cn(look, phone ? "gap-1 px-1.5" : big ? "gap-3 px-3" : "gap-2.5 px-2.5")}>
        {pic}
        {num}
      </button>
    );
  return (
    <button {...keys} className={cn(look, big ? "gap-3 pr-5 pl-3" : "gap-2.5 pr-4 pl-2.5")}>
      {pic}
      {num}
      <span className="text-ink-3 transition-colors duration-(--dur-1) group-hover:text-ink">{name}</span>
    </button>
  );
}

/** A key of the portrait bar's pages: last, kept at the right end of page one. */
type PagerItem = { k: string; el: React.ReactNode; last?: boolean };

/** The portrait bar's keys right of its list key (kumo, 2026-12-08): page one the key marked last
 *  at its right end (the version) and, before it, as many of the others in their order as fit
 *  (the quota's groups first); the rest, in order, on the next pages. A sideways swipe turns the
 *  page with a snap (the list key stays); a thin line along the bar's foot, its lit part the
 *  share seen and where, says there is more. A swipe up still brings the sessions' sheet (sheet.tsx): the pages pan sideways only. */
export function pagesOf(widths: number[], last: number, room: number): number[][] {
  const order = widths.map((_, i) => i).filter((i) => i !== last);
  const first: number[] = [];
  let used = last >= 0 ? widths[last]! : 0, i = 0;
  for (; i < order.length && used + widths[order[i]!]! <= room; i++) ((used += widths[order[i]!]!), first.push(order[i]!));
  const out = [[...first, ...(last >= 0 ? [last] : [])]];
  let page: number[] = [];
  used = 0;
  for (; i < order.length; i++) {
    const w = widths[order[i]!]!;
    if (page.length && used + w > room) ((out.push(page), (page = []), (used = 0)));
    page.push(order[i]!);
    used += w;
  }
  if (page.length) out.push(page);
  return out.filter((p) => p.length);
}

const MIN_GAP = 6;

function Pager({ items }: { items: PagerItem[] }) {
  const box = useRef<HTMLDivElement>(null);
  const [pages, setPages] = useState<number[][]>(() => [items.map((_, i) => i)]);
  // The gap between keys: page one's, spread to fill it; every page uses it, laid from the left
  // (kumo, 2026-12-08: later pages neither spread nor centred).
  const [gap, setGap] = useState(8);
  // The line under the keys: its lit part as long as the share seen, where the scroll is, moved
  // with the finger (set on the element, no draw each frame).
  const thumb = useRef<HTMLElement>(null);
  const follow = () => {
    const el = box.current, th = thumb.current;
    if (!el || !th || !el.scrollWidth) return;
    th.style.width = `${(el.clientWidth / el.scrollWidth) * 100}%`;
    th.style.left = `${(el.scrollLeft / el.scrollWidth) * 100}%`;
  };
  useLayoutEffect(follow);
  const names = items.map((x) => x.k).join();
  const itemsNow = useRef(items);
  itemsNow.current = items;
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    const fit = () => {
      const room = el.clientWidth;
      if (room <= 0) return;
      const width = new Map<string, number>();
      el.querySelectorAll<HTMLElement>("[data-key]").forEach((n) => (ro.observe(n), width.set(n.dataset.key!, n.offsetWidth)));
      const list = itemsNow.current;
      const ws = list.map((x) => width.get(x.k) ?? 44);
      // At least MIN_GAP between keys and before the first.
      const out = pagesOf(ws.map((w) => w + MIN_GAP), list.findIndex((x) => x.last), room - MIN_GAP);
      const one = out[0] ?? [];
      setGap(Math.max(MIN_GAP, Math.floor((room - one.reduce((n, i) => n + ws[i]!, 0)) / (one.length + 1))));
      setPages((was) => (JSON.stringify(was) === JSON.stringify(out) ? was : out));
      follow();
    };
    const ro = new ResizeObserver(fit);
    ro.observe(el);
    fit();
    return () => ro.disconnect();
  }, [names]);
  // Every item drawn: one not yet on a page (just come) on the last till the pages are worked out.
  const placed = new Set(pages.flat());
  const shown = pages.map((pg) => pg.filter((i) => items[i])).filter((pg) => pg.length);
  const loose = items.map((_, i) => i).filter((i) => !placed.has(i));
  if (loose.length) shown.length ? shown[shown.length - 1]!.push(...loose) : shown.push(loose);
  return (
    <div className="relative flex min-w-0 flex-1">
      <div ref={box} onScroll={follow} onWheel={(e) => Math.abs(e.deltaY) > Math.abs(e.deltaX) && (e.currentTarget.scrollLeft += e.deltaY)} className="no-bar flex min-w-0 flex-1 touch-pan-x snap-x snap-mandatory overflow-x-auto overscroll-x-contain">
        {shown.map((pg, p) => (
          <div key={p} className="flex w-full shrink-0 snap-start items-center" style={{ gap, paddingLeft: gap }}>
            {pg.map((i) => (
              <span key={items[i]!.k} data-key={items[i]!.k} className="flex shrink-0 [&>button]:min-h-11 [&>button]:min-w-11 [&>button]:justify-center [&>button]:before:hidden!">
                {items[i]!.el}
              </span>
            ))}
          </div>
        ))}
      </div>
      {/* More than a page: a thin line along the bar's foot under the keys, a faint track and its
          lit part in the line's colour (kumo, 2026-12-08: B); its right end short of the bar's
          rounded corner. */}
      {shown.length > 1 && (
        <span aria-hidden className="pointer-events-none absolute right-[calc(22px*var(--s))] bottom-1 left-2 h-0.5 rounded-full bg-[color-mix(in_srgb,var(--ink)_6%,transparent)]">
          <i ref={thumb} className="absolute inset-y-0 rounded-full bg-(--wave-a)" />
        </span>
      )}
    </div>
  );
}

/** When the home last asked for a newer release (this browser), and how often it may. */
const UPDATE_AT = "ir:homeUpdateAt", UPDATE_EVERY = 10 * 60_000;

/** The version badge's segment, the capsule's last (kumo, 2026-12-08): pressed, a small popover
 *  out of it with this version's changes (the page's language), whole as it opens (the changelog is
 *  built in, asked for as the page opens); at its foot 历史, the big window with every version. */
function VersionKey({ version, phone, big, newer, history }: { version: string; phone?: boolean; big?: boolean; newer?: boolean; history: () => void }) {
  const logs = useChangelog();
  // A beta (0.2.123-beta) has no changelog of its own (docs/changelog.md): its release's once
  // there, else the newest.
  const r = logs.find((x) => x.version === version.replace(/-.*$/, "")) ?? logs[0];
  const [open, setOpen] = useState(false);
  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Popover.Trigger aria-label={`${t("home.changelog")} ${version}`} title={t("home.changelog")} render={<button type="button" className={cn(SEG_LOOK, big && "py-2.5", phone ? "gap-1 px-1.5" : big ? "gap-3 px-3" : "gap-2.5 px-2.5")} />}>
        {/* A small piece as the sidebar's chosen row is drawn (g-picked: its paper, edge and soft
            shadow; kumo, 2026-12-08), no dot; a newer release known, a small arrow up before the
            number, in the changes' blue. */}
        <b className={cn("g-picked flex min-w-[48px] items-center justify-center gap-0.5 rounded-md font-semibold text-ink tabular-nums transition-[translate,box-shadow] duration-(--dur-2) ease-(--ease-out) group-hover:-translate-y-px group-hover:shadow-[0_0_0_0.5px_var(--edge),0_3px_8px_rgba(0,0,0,0.1)] group-data-popup-open:-translate-y-px", big ? "h-7 px-2.5 text-[12px]" : "h-6 px-2 text-[11px]")}>
          {newer && <ArrowUp aria-hidden size={big ? 12 : 11} strokeWidth={2.4} className="-ml-0.5 shrink-0 text-[oklch(0.58_0.12_255)] dark:text-[oklch(0.74_0.1_255)]" />}
          {version || "—"}
        </b>
      </Popover.Trigger>
      <PopSurface side="top" align="end" sideOffset={10} className="flex w-[min(calc(340px*var(--s)),calc(100vw-16px))] flex-col p-1.5">
        <div className="px-2.5 pt-1.5 pb-1 text-xs text-ink-3 tabular-nums">{r ? r.version : version}</div>
        <div className="no-bar max-h-[min(calc(320px*var(--s)),50dvh)] overflow-y-auto px-2.5 pb-1.5">{r ? <LogLines r={r} /> : <p className="m-0 py-3 text-sm text-ink-3">{t("home.nothing")}</p>}</div>
        <button type="button" onClick={() => (setOpen(false), history())} className="g-press mt-0.5 self-end rounded-md px-2.5 py-1.5 text-right text-sm text-ink-2 outline-none hover:g-picked hover:text-ink">
          {t("home.history")}
        </button>
      </PopSurface>
    </Popover.Root>
  );
}

/** The quota windows read, an agent's each: its logo and its small bars (MiniBars, two rows for
 *  every agent, as on an agent member's row, a little larger), every agent at once, no percent. A
 *  group as wide whatever its values; none read yet: "—" as wide as one group. An agent's
 *  windows are those of the account it is logged in to (the home route gives that one alone). */
/** The windows read by agent, in the agents' order. */
function quotaByAgent(wins: HomeWindow[] | undefined): [Agent, HomeWindow[]][] {
  const by = new Map<Agent, HomeWindow[]>();
  for (const w of wins ?? []) {
    const l = by.get(w.agent) ?? [];
    if (!l.some((x) => x.group === w.group && (x.model ?? "") === (w.model ?? ""))) l.push(w);
    by.set(w.agent, l);
  }
  return [...by.entries()].sort(([a], [b]) => AGENTS.indexOf(a) - AGENTS.indexOf(b));
}

const quotaSize = (small?: boolean, big?: boolean) => ({ logo: small ? 13 : big ? 17 : 15, width: small ? 22 : big ? 46 : 40, bar: small ? 3 : 4 });

/** One agent's group: its logo and its bars. */
function QuotaGroup({ agent, wins, small, big }: { agent: Agent; wins: HomeWindow[]; small?: boolean; big?: boolean }) {
  const { logo, width, bar } = quotaSize(small, big);
  return (
    <span className="flex items-center gap-1.5">
      <Logo agent={agent} size={logo} />
      <MiniBars q={{ agent }} windows={wins} stale={false} width={width} bar={bar} className="shrink-0" />
    </span>
  );
}

function QuotaGroups({ wins, small, big }: { wins: HomeWindow[] | undefined; small?: boolean; big?: boolean }) {
  const groups = quotaByAgent(wins);
  const { logo, width } = quotaSize(small, big);
  if (!groups.length) return <span className="text-center font-semibold text-ink-3" style={{ minWidth: logo + width + 6 }}>—</span>;
  return (
    <span className={cn("flex items-center", small ? "gap-1.5" : "gap-3")}>
      {groups.map(([a, ws]) => (
        <QuotaGroup key={a} agent={a} wins={ws} small={small} big={big} />
      ))}
    </span>
  );
}

/** The game's segment's picture: a small handheld pad drawn in ink, a cross on the left and two
 *  round buttons on the right; pointed at, its buttons light softly in the line's colour. As wide
 *  whatever happens, so the capsule keeps its length. */
function Pad({ small, big }: { small?: boolean; big?: boolean }) {
  const w = small ? 22 : big ? 30 : 26;
  return (
    <svg viewBox="0 0 26 16" width={w} height={(w * 16) / 26} className="shrink-0" aria-hidden>
      <path d="M7 1.5h12a6 6 0 0 1 5.6 8.2l-1 2.6a2.8 2.8 0 0 1-4.6.9L16.6 11H9.4l-2.4 2.2a2.8 2.8 0 0 1-4.6-.9l-1-2.6A6 6 0 0 1 7 1.5z" fill="none" strokeWidth={1.4} strokeLinejoin="round" className="stroke-ink-2 transition-[stroke] duration-(--dur-1) group-hover:stroke-ink" />
      <path d="M7 4.8v4.4M4.8 7h4.4" strokeWidth={1.4} strokeLinecap="round" className="stroke-ink-2 transition-[stroke] duration-(--dur-1) group-hover:stroke-ink" />
      {[[17.6, 7.8], [20.2, 5.4]].map(([cx, cy]) => (
        <circle key={cx} cx={cx} cy={cy} r={1.25} className="fill-ink-2 transition-[fill,opacity] duration-300 ease-out group-hover:fill-(--wave-a) group-focus-visible:fill-(--wave-a)" />
      ))}
    </svg>
  );
}

/** The terminal's picture: a prompt, ">_", drawn as the folder is (its size, stroke and colour), so
 *  the three keys' pictures read as one set (kumo, 2026-12-08: the boxed glyph was too big). */
const Prompt = ({ big }: { big?: boolean }) => (
  <svg viewBox="0 0 24 24" className={cn("fill-none stroke-ink-2 transition-[stroke] duration-(--dur-1) group-hover:stroke-ink", big ? "size-[21px]" : "size-[18px]")} strokeWidth={1.6} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
    <path d="M5 7.5l4.5 4.5L5 16.5M12.5 17h6.5" />
  </svg>
);

const Folder = ({ big }: { big?: boolean }) => (
  <svg viewBox="0 0 24 24" className={cn("fill-none stroke-ink-2 transition-[stroke] duration-(--dur-1) group-hover:stroke-ink", big ? "size-[21px]" : "size-[18px]")} strokeWidth={1.6} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
    <path d="M4 7h6l2 2h8v9a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2z" />
  </svg>
);

/** onList: the portrait layout's (a phone's, a narrow window's): its sessions' sheet brought out,
 *  by a key at the foot's left and a swipe up on the foot. */
export function Home({ onList }: { onList?: () => void } = {}) {
  const portrait = !!onList;
  useLang();
  const phone = useMedia(PHONE);
  const full = useManages();
  // Known not to manage (a guest): 文件 is not drawn (the file browser is not its). Not known yet:
  // drawn all the same, the values "—" till they come, so the capsule is as long from its first
  // draw (kumo, 2026-12-07: refreshed, the bar widened as they came).
  const meNow = useMe().data;
  const shut = !!meNow && !full;
  const [open, setOpen] = useState<Kind | null>(null);
  const [kind, setKind] = useState<Kind>("run");
  const show = (k: Kind) => (setKind(k), setOpen(k));
  const list = useList();
  const running = useRunning();
  // The numbers drawn are the home route's sums, every login's (kumo, 2026-12-07: a guest sees
  // them too); the full quota and usage, one that manages', asked ahead for the panels and the
  // usage window they open.
  const sums = useHomeSums();
  useQuota();
  useQuery({ ...usageQ(7), enabled: full });
  // Everyone's tokens (kumo, 2026-12-08: no 只看我).
  const days = (sums?.days ?? []).map((d) => ({ day: d.day, n: d.tokens }));
  const logs = useChangelog();
  const up = useUpdate().data;
  // Come to, the home asks once whether a newer release is out, as the settings' update row does
  // (one that manages, a source known), at most once in UPDATE_EVERY (kumo, 2026-12-08); one found
  // is the version badge's mark.
  const mayLook = full && !!up?.source;
  useEffect(() => {
    if (!mayLook || up?.phase === "checking" || up?.phase === "downloading" || up?.phase === "restarting") return;
    if (Date.now() - Number(kept(UPDATE_AT) ?? 0) < UPDATE_EVERY) return;
    keep(UPDATE_AT, String(Date.now()));
    void api.checkUpdate().catch(() => {}); // quiet: the settings' row says it failed
  }, [mayLook]);
  // A shell at this computer, for one who may open it (as the file browser's key, filebrowser.tsx).
  const host = useApps().data?.apps.find((a) => a.host);
  const shell = !!host && mayShell(host, meNow);
  // A turn ended (fewer at work): the usage asked again, its new values gone over to.
  const busyN = running.filter((r) => r.s && r.s.status !== "waiting").length;
  const was = useRef(busyN);
  useEffect(() => {
    if (busyN < was.current) {
      void queryClient.invalidateQueries({ queryKey: usageQ(7).queryKey });
      void queryClient.invalidateQueries({ queryKey: homeQ.queryKey });
    }
    was.current = busyN;
  }, [busyN]);
  const today = days.at(-1)?.n ?? 0;
  const [shownToday] = useTween([today]);
  const week = days.reduce((n, d) => n + d.n, 0);
  // Installed just now, no usage yet: the capsule alone (everyone's, whichever is shown).
  const first = list !== undefined && list.length === 0 && week === 0;
  const waveShown = !first && days.length > 1;
  const version = versionShown(up?.current ?? sums?.version ?? logs[0]?.version ?? "");
  // With 风味装饰 (kumo, 2026-12-08: off, none), the people online walk the line, then faces of
  // agents and roles (climbers.tsx, walkersOf).
  const fun = useFun();
  const faces = useCarried<Record<string, string>>("faces");
  const roles = useRoles();
  const [seed] = useState(() => Math.random());
  // Asked anew as the list changes; the faces walking are not set back by it (Climbers keeps them).
  const online = sums?.online;
  const walkers = useMemo(() => walkersOf(list ?? [], faces, roles, online ?? [], seed), [list, faces, roles, online, seed]);
  // The line's colour, turning slowly through soft hues (waveHue).
  const root = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = root.current;
    if (!el) return;
    let raf = 0, last = -1e9;
    const step = (t: number) => {
      if (t - last > 100) ((last = t), el.style.setProperty("--wave-h", waveHue(Date.now() / 1000).toFixed(2)));
      raf = requestAnimationFrame(step);
    };
    raf = requestAnimationFrame(step);
    return () => cancelAnimationFrame(raf);
  }, []);

  // The bar's form by the room it has, not the screen's (kumo, 2026-12-07: a narrow pane cut it
  // at both ends): the full one when its keys fit the bar, else pictures and numbers alone, as on
  // a phone; never wider than the pane (scrolled sideways inside itself at the least). The full
  // keys' width is taken while they are drawn, kept while the short ones are.
  const cap = useRef<HTMLDivElement>(null);
  const [narrow, setNarrow] = useState(false);
  const fullW = useRef(0), isNarrow = useRef(false), upright = useRef(portrait);
  upright.current = portrait;
  useLayoutEffect(() => {
    const p = root.current, c = cap.current;
    if (!p || !c) return;
    const check = () => {
      if (!isNarrow.current) fullW.current = [...c.children].reduce((n, e) => n + (e as HTMLElement).offsetWidth, 0) + 16;
      // Portrait: the bar's own width; a computer's floating capsule: the pane's, less its margins.
      const n = fullW.current > (upright.current ? c.clientWidth : p.clientWidth - 32);
      if (n !== isNarrow.current) ((isNarrow.current = n), setNarrow(n));
    };
    const ro = new ResizeObserver(check);
    ro.observe(p);
    ro.observe(c);
    check();
    return () => ro.disconnect();
  }, []);
  const tight = phone || narrow;
  // A computer's capsule full, a size up.
  const big = !portrait && !tight;
  // The 额度 keys open the usage window, whose 额度 has every agent's (kumo, 2026-12-08: no board
  // of its own); its first figures asked for as they are pointed at.
  const toUsage = () => openUsage();
  // The keys, each by a name of its own (the portrait bar pages them: Pager).
  const keyList: PagerItem[] = [
    // 进行中 not drawn for now (kumo, 2026-12-07); its panel (show("run")) stays. 电脑 and 在线 not
    // drawn (kumo, 2026-12-07, 12-08: the people online walk the line); their panel stays.
    // Portrait: each agent's group a key of its own, so the pages may part them (kumo, 2026-12-08).
    ...(portrait && quotaByAgent(sums?.quota).length
      ? quotaByAgent(sums?.quota).map(([a, ws]) => ({ k: `quota:${a}`, el: <Seg phone big={false} open={toUsage} ahead={() => usageAhead()} name={`${t("home.quota")} ${agentName(a)}`} pic={<QuotaGroup agent={a} wins={ws} small />} /> }))
      : [{ k: "quota", el: <Seg phone={tight} big={big} open={toUsage} ahead={() => usageAhead()} name={t("home.quota")} pic={<QuotaGroups wins={sums?.quota} small={tight} big={big} />} /> }]),
    ...(!shut ? [{ k: "files", el: <Seg phone={tight} big={big} open={() => createAt({ path: "" })} name={t("home.files")} pic={<Folder big={big} />} /> }] : []),
    ...(shell ? [{ k: "term", el: <Seg phone={tight} big={big} bare open={() => void openTermAt("")} ahead={termAhead} name={t("tty.title")} pic={<Prompt big={big} />} /> }] : []),
    { k: "game", el: <Seg phone={tight} big={big} bare open={openGame} name={t("game.open")} pic={<Pad small={tight} big={big} />} /> },
    // The version last, the game before it (kumo, 2026-12-08).
    { k: "version", last: true, el: <VersionKey version={version} phone={tight} big={big} newer={!!up?.available} history={() => show("log")} /> },
  ];
  const keys = keyList.map((x) => <Fragment key={x.k}>{x.el}</Fragment>);
  const bar = portrait ? (
    // Portrait: the pane's foot, where and as large as a chat's composer. At its left, a block in
    // the line's colour with three white bars: the sessions' sheet (kumo, 2026-12-08); the others spread evenly over the rest, each a finger's size, no gap left at one end.
    <div ref={cap} className={cn("relative flex w-full max-w-full items-stretch overflow-hidden", SHELL, SHELL_LINE, "rest")}>
      <button type="button" aria-label={t("nav.sidebar")} title={t("nav.sidebar")} onClick={onList} className="g-press grid w-14 shrink-0 place-items-center rounded-l-[calc(20px*var(--s))] bg-(--wave-deep) text-[#fff] outline-none focus-visible:ring-2 focus-visible:ring-ink/30 focus-visible:ring-inset">
        <Bars size={20} />
      </button>
      <Pager items={keyList} />
    </div>
  ) : (
    // A computer: a capsule floating under the line (kumo, 2026-12-08: the composer's place there
    // 完全不行).
    <div ref={cap} className={cn("no-bar flex max-w-full items-center overflow-x-auto rounded-full bg-paper shadow-[0_1px_2px_rgba(0,0,0,0.04),0_12px_36px_rgba(0,0,0,0.09),0_0_0_0.5px_var(--edge)]", tight ? "p-1" : "p-2")}>
      {keys}
    </div>
  );

  // Never selected (kumo, 2026-12-08: a face dragged lit the number and the line grey).
  const top = waveShown && (
    <div className="w-full select-none [-webkit-touch-callout:none]">
      {/* The number, larger than the two small lines at its right (今日 tokens over 近 7 天 …,
          left-aligned to each other, the lower on the number's baseline: an inline-block's
          baseline is its last line's; kumo, 2026-12-08). */}
      <div className={cn("mx-auto mb-1", phone ? "w-[88%]" : "w-[min(720px,80%)]")}>
        <button type="button" onClick={() => openUsage()} className="g-press text-left outline-none">
          <b className={cn("font-light tracking-[-0.04em] tabular-nums", phone ? "text-5xl" : "text-6xl")}>{tokens(Math.round(shownToday ?? 0))}</b>
          <span className="ml-3 inline-block align-baseline text-ink-4">
            <span className="block text-[13px] leading-[1.25]">{t("home.tokensToday")}</span>
            <span className="block text-xs leading-[1.25] tabular-nums">{t("home.week", { n: tokens(week) })}</span>
          </span>
        </button>
      </div>
      <Wave days={days} busy={busyN > 0} walkers={walkers} faces={fun} tall={portrait} />
    </div>
  );

  return (
    // data-sky: the top of the room a face thrown may fly in (climbers.tsx).
    <div ref={root} data-sky style={{ "--wave-h": waveHue(Date.now() / 1000).toFixed(2) } as React.CSSProperties} className={cn("relative flex h-full min-h-0 w-full flex-col items-center overflow-hidden [--wave-a:oklch(0.76_0.08_var(--wave-h))] [--wave-b:oklch(0.82_0.065_calc(var(--wave-h)_+_28))] dark:[--wave-a:oklch(0.78_0.08_var(--wave-h))] dark:[--wave-b:oklch(0.84_0.065_calc(var(--wave-h)_+_28))] [--wave-deep:oklch(0.56_0.1_var(--wave-h))] dark:[--wave-deep:oklch(0.58_0.1_var(--wave-h))]", !portrait && "justify-center gap-10")}>
      {portrait ? (
        <>
          {/* The line and the number in the room above the foot, a little below its middle, nearer
              the bar (kumo, 2026-12-08). */}
          <div className="flex min-h-0 w-full flex-1 flex-col justify-center pt-[12dvh]">{top}</div>
          {/* The foot as a chat's composer stands: its inset, its box (chat/channel/page.tsx); a
              swipe up on it brings the sessions' sheet, as on a composer (sheet.tsx PULL). */}
          <div {...{ [PULL]: "" }} className="w-full shrink-0 px-2.5 pb-[max(14px,calc(env(safe-area-inset-bottom)+6px))] sm:px-5">
            <div className="chat-scope mx-auto max-w-(--chat-w)">{bar}</div>
          </div>
        </>
      ) : (
        <>
          {top}
          {/* Room round it for its shadow. */}
          <div className="-my-4 flex w-full min-w-0 justify-center px-4 py-4">{bar}</div>
        </>
      )}
      <Dialog.Root open={open !== null} onOpenChange={(o) => !o && setOpen(null)}>
        <FileWindow size="s" className="@container">
          <HomePanel kind={kind} done={() => setOpen(null)} />
        </FileWindow>
      </Dialog.Root>
    </div>
  );
}

/** The line's soft hues (oklch), in the order it turns through them: there and back along the
 *  arc teal, blue, lavender, rose, peach, so no step passes through green (kumo, 2026-12-07: 不要绿). */
const HUES = [200, 238, 285, 335, 410];
const ROUND = [...HUES, ...HUES.slice(1, -1).reverse()];
/** Each hue held this long (s), drifting a little, then over to the next in MOVE (s). */
const HOLD = 16, MOVE = 7;
/** The line's hue at time t (s): held a while, drifting slowly (a tenth of the way), then going
 *  over a little quicker to the next, eased in and out. Hues past 360 are turned round by oklch. */
export function waveHue(t: number): number {
  const all = HOLD + MOVE, n = Math.floor(t / all), u = t / all - n, i = ((n % ROUND.length) + ROUND.length) % ROUND.length;
  const a = ROUND[i]!, b = ROUND[(i + 1) % ROUND.length]!;
  const k = Math.max(0, Math.min(1, (u * all - HOLD) / MOVE)), e = k * k * (3 - 2 * k);
  return a + (b - a) * (0.1 * u + 0.9 * e);
}

/** Who may walk the line, in the order they are preferred, never two of one picture (kumo,
 *  2026-12-08): the logins online first (the home summary's, the most lately seen first, at most
 *  8), each its own picture, or with none its letter (a person's of this node, its pattern face, as the page
 *  draws one elsewhere); then the faces of their own (an agent's session's or its model's, by the
 *  carried faces; a role's); then an agent's logo, one a kind (a session whose face is its logo).
 *  seed: the order of those that are not people among themselves, the same while the page is
 *  open. */
export function walkersOf(list: Session[], faces: Record<string, string> | undefined, roles: Role[], online: HomeLogin[], seed: number): Walker[] {
  const out: Walker[] = [];
  const had = new Set<string>();
  // A picture's version: the same picture is the same version, wherever it is kept.
  const pic = (url: string) => "p:" + (/[?&]v=([^&]+)/.exec(url)?.[1] ?? url);
  // Keyed by the picture: the same one reached two ways (a session's, its role's, a login's) is
  // one walker, whichever way it is had now.
  const add = (w: Walker) => !had.has(w.pic) && (had.add(w.pic), out.push({ ...w, key: w.pic }));
  const mix = (id: string) => {
    let h = Math.floor(seed * 1e9);
    for (const c of id) h = (Math.imul(h ^ c.charCodeAt(0), 2654435761) >>> 0);
    return h;
  };
  const by = <T,>(xs: T[], id: (x: T) => string) => [...xs].sort((p, q) => mix(id(p)) - mix(id(q)));
  for (const l of online.slice(0, HomeOnlineMax)) {
    const w = who(l.id);
    add({ key: l.id, pic: l.avatar ? pic(l.avatar) : "u:" + l.id, custom: true, person: true, avatar: l.avatar, name: l.name, pattern: w.kind === "person" && !w.node ? w.login : undefined });
  }
  const agents = by(list.filter((x) => !x.archived && !x.channel && x.agent), (x) => x.id);
  const own = (x: Session) => !!faces?.[x.id];
  const custom: Walker[] = [];
  for (const x of agents) if (own(x)) custom.push({ key: x.id, pic: "p:" + faces![x.id], custom: true, session: x.id, agent: x.agent });
  for (const r of roles) if (r.avatar) custom.push({ key: "role:" + r.id, pic: pic(r.avatar), custom: true, avatar: r.avatar });
  by(custom, (w) => w.key).forEach(add);
  for (const x of agents) if (!own(x)) add({ key: "logo:" + x.agent, pic: "logo:" + x.agent, custom: false, agent: x.agent });
  return out;
}

/** One at work: its face, its name, where and what; at the right how long, or 确认. */
export function RunRow({ r, onOpen }: { r: Running; onOpen?: () => void }) {
  const s = r.s;
  const waits = !!r.need || s?.status === "waiting";
  const where = r.channel ? r.channel.name || r.channel.title || "" : "";
  const what = r.need ? r.need.name || r.need.note || r.need.asker : (s?.last?.text ?? "");
  return (
    <span onClick={onOpen} className="flex min-w-0 items-center gap-2 py-0.5 text-sm">
      {s ? <Face id={s.id} agent={s.agent} size={18} /> : <span className="size-[18px] shrink-0 rounded-face bg-edge" />}
      <span className="shrink-0 font-medium">{s ? s.name || agentName(s.agent) : r.need?.asker}</span>
      <span className="min-w-0 flex-1 truncate text-ink-3">{[where, what].filter(Boolean).join(" ")}</span>
      <span className={cn("shrink-0 text-xs", waits ? "text-need" : "text-ink-3")}>{waits ? t("home.confirm") : t("home.working")}</span>
    </span>
  );
}

/** A kind of change, its word's colour: added green, changed blue, fixed amber, removed red. */
const KIND_TONE: Record<string, string> = { added: "text-(--run)", changed: "text-[oklch(0.58_0.12_255)] dark:text-[oklch(0.74_0.1_255)]", fixed: "text-need", removed: "text-err" };

/** A version's first n entries, each with its kind as a small coloured word; big: as large as a
 *  chat's words, spaced wider (the history's window). */
export function LogLines({ r, n, l, one, big }: { r: Release; n?: number; l?: Lang; one?: boolean; big?: boolean }) {
  const ui = useLang();
  const lang = l ?? ui;
  const list = (lang === "en" ? r.en : r.zh).slice(0, n);
  return (
    <ul className={cn("m-0 flex list-none flex-col p-0", big ? "chat-body-text gap-2.5 text-md" : "gap-1.5 text-sm")}>
      {/* Every version's first line (kumo, 2026-12-09): it is still in early testing. Drawn here,
          not written into each version's file. */}
      <li className="flex min-w-0 items-baseline gap-2.5 font-medium text-need">
        <span className={cn("min-w-0 flex-1", one && "truncate")}>{tIn(lang, "home.early")}</span>
      </li>
      {list.map((e, i) => (
        <li key={i} className="flex min-w-0 items-baseline gap-2.5">
          <span className={cn("shrink-0 font-medium", big ? "text-sm" : "text-xs", lang === "en" ? (big ? "w-17" : "w-14") : big ? "w-8" : "w-7", KIND_TONE[e.kind] ?? "text-ink-3")}>{tIn(lang, `home.kind.${e.kind}` as "home.kind.added")}</span>
          <span className={cn("min-w-0 flex-1", one && "truncate")}>{e.text}</span>
        </li>
      ))}
    </ul>
  );
}
