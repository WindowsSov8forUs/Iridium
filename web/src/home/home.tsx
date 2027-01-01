// The home page (kumo, 2026-12-07; docs/前端设计规范.md "主页"): what the pane with no channel open
// shows, never scrolled. Its body: today's tokens large, and the last seven days drawn as one
// smooth line the pane's width, its ends and foot fading into the paper. Under it one floating
// capsule, a segment each with its own small picture: 额度 (each agent's logo and its small quota
// bars, as on an agent member's row, all at once), 文件 (the file browser), a terminal at
// this computer, the version (its changelog). A segment pressed opens its panel (panel.tsx), 文件
// the file browser's window. 进行中, 电脑 and 在线 are not drawn (kumo, 2026-12-07, 12-08); their
// panels stay. Who is online walks the line, a planet over it (stage.tsx, planet.tsx).
//
// It is never still, but moves only as it means something (kumo, 2026-12-07: 不要做那么多无意义的
// 动向): one line, no shadows, no light running; it only breathes slowly, its colour turning
// through soft hues (waveHue: held a while, then over to the next; never green), today's dot
// breathing (quicker while an agent works). And it answers: opened, the line draws itself left to
// right and the number counts up; as a turn ends the usage is asked again, the number and today's
// point going over to the new value; pointed at, the line shows that day's tokens; pressed
// and held anywhere, it gathers a wave, the longer the stronger, that lifts the line and the faces on
// it as it goes out (kumo, 2026-12-22). The capsule itself keeps still: no segment turns or
// changes its length (kumo, 2026-12-07).
import { waveTint } from "../wavehue";
import { useQuery } from "../api/query";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { api, queryClient } from "../api/client";
import { reduced } from "../motion";
import { HomeOnlineMax, type Agent, type HomeLogin, type HomeWindow, type Appearance, type Session } from "../api/types.gen";
import { t, useLang, type Lang } from "../i18n";
import { createAt } from "../places";
import { useApps } from "../data";
import { NodeChip, useNodeByID } from "../nodebadge";
import { useHorizontalWheel } from "../wheel";
import { providerName, shortWindowTag, useQuota } from "../quota";
import { openSettings, openUsage } from "../route";
import { BookOpen } from "lucide-react";
import { useCarried, useList } from "../store";
import { personPattern } from "../who";
import { useAppearances } from "../libraries";
import { agentName, cn, keep, kept, Logo, PeerFace, PHONE, TerminalIcon, Tip, tokens, useMedia } from "../ui";
import { CompactQuota, DockFolderIcon, DockPadIcon, MobileDockBar, pagesOf, quotaByAgent, useHomeDock, type DockExtras } from "../mobiledock";
import { usageAhead, usageQ } from "../usage";
import { Face } from "../chat/channel/face";
import { MiniBars } from "../chat/meters";
import { openTermAt, termAhead } from "../tty/open";
import { PULL } from "../sheet";
import { openGame } from "../game/open";
import { useChoices, useFun } from "../fun";
import { PLANETS, REACH, placed, type Layout } from "../../../internal/webapp/web/planet.js";
import { PlanetDots, usePlanet } from "../planet";
import { isInHand, onHand } from "../inhand";
import { stands } from "../panel";
import { useUpgrading } from "../upgrade";
import { arrived } from "../arrive";
import { worn } from "./worn";
import { SIZE, type Walker, type Who } from "./balls";
import { across, lineOf, type Box } from "./line";
import { Wardrobe, mountStage, pics, type Stage } from "./stage";
import { homeQ, useRunning, type Running } from "./data";
import { LogLines, VersionKey } from "./version";

export { LogLines, pagesOf };

/** The line's height, and how far its highest keeps from the top (its foot: line.ts). */
const BOX_H = 214, TOP = 40;

/** Values that go over to new ones (ease-out, ms long) rather than jump; initial sets where each
 *  starts the first time (0 by default). Reduced motion: at once. */
function useTween(to: number[], ms = 700, initial?: (v: number, i: number) => number): number[] {
  const [now, setNow] = useState<number[]>(() => (reduced() ? to : to.map((v, i) => (initial ? initial(v, i) : 0))));
  const from = useRef(now);
  const key = to.join(",");
  useEffect(() => {
    if (reduced()) return void ((from.current = to), setNow(to));
    const start = from.current, t0 = performance.now();
    if (to.every((x, i) => Math.abs(x - (start[i] ?? 0)) < 1e-4)) return;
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

/** The number as last shown: it counts up the first time alone, then goes on from there. */
let counted = 0;

/** Isolated count-up so its 700ms rAF never re-renders the dock, quota bars, or walkers. */
function TodayNumber({ today, phone }: { today: number; phone: boolean }) {
  const [shown] = useTween([today], 700, () => counted);
  useEffect(() => void (counted = today), [today]);
  return <b className={cn("font-light tracking-[-0.04em] tabular-nums", phone ? "text-5xl" : "text-6xl")}>{tokens(Math.round(shown ?? 0))}</b>;
}

/** The line's box, for the planet over it and the stage. */
type Curve = Box & { el: HTMLElement };

/** Where the planet is: over the line, whole, wherever the line goes (kumo, 2026-12-22: 这个线我们控制不了的).
 *  On a wide page beside the number, its foot no lower than the line's highest peak could be; on an upright
 *  one the number is at the top left and the planet low at the right of it (kumo, 2026-12-23: between the dots
 *  and the number it touched both, the left empty). */
function aloft(root: HTMLElement, c: Curve): Layout {
  const b = c.el.getBoundingClientRect(), r0 = root.getBoundingClientRect(), left = b.left - r0.left, { x0, span } = across(c.w);
  const head = root.querySelector("[data-today]")?.getBoundingClientRect(), bar = 40, upright = root.hasAttribute("data-upright") && head;
  const peak = b.top - r0.top + c.top;
  let cx: number, cy: number, r: number;
  if (upright) {
    r = Math.max(34, Math.min(c.w * 0.2, 110, (peak - bar) / 3.4));
    cx = c.w * 0.665;
    cy = Math.max(bar + r * 1.9, peak - r * 1.42);
  } else {
    cx = left + x0 + span * 0.79;
    r = Math.max(48, Math.min(118, (peak - bar) / 3, head ? (cx - (head.right - r0.left)) / 1.6 : 1e9));
    cy = peak - r * 1.32;
  }
  const places = Object.fromEntries(PLANETS.map((n) => [n, placed(n, cx, cy, r, -0.26, upright ? 1 : 0.5)])) as Layout["places"];
  // Changed, the one there sets behind the mountain of the line and the next rises from behind it (kumo, 2026-12-23):
  // down to the line's foot, lower than its lowest valley. The stage covers what is under the line (stage-engine.ts).
  const foot = b.top - r0.top + c.h, rx = r * 1.95, ry = foot - cy + r * REACH;
  const x = Math.max(0, cx - rx - r * REACH * 1.07), y = Math.max(0, cy - r * REACH * 1.07), w = root.clientWidth - x, h = Math.min(root.clientHeight, foot + 40) - y;
  for (const p of Object.values(places)) ((p.cx -= x), (p.cy -= y));
  return { box: [x, y, w, h], places, move: { rx, ry } };
}

/** A day's one letter (一 … 日; M … S), from its date (YYYY-MM-DD). */
const dayLetter = (day: string, lang: Lang) => {
  const d = new Date(`${day}T12:00:00`);
  return lang === "en" ? "SMTWTFS"[d.getDay()]! : "日一二三四五六"[d.getDay()]!;
};

/** The last seven days' line: its box, its days' letters and the number of the one pointed at. The line
 *  itself is the stage's (stage-engine.ts); drawn here where that cannot be (plain). */
function Wave({ days, tall, near, plain, onCurve }: { days: { day: string; n: number }[]; tall?: boolean; near?: boolean; plain?: boolean; onCurve?: (c: Curve) => void }) {
  // On a phone a touch taller (kumo, 2026-12-08: more room between the line and its days).
  const H = tall ? BOX_H + 26 : BOX_H;
  const lang = useLang();
  const [hover, setHover] = useState<number | null>(null);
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
  const { span, x0 } = across(w), key = days.map((d) => d.n).join(",");
  const line = useMemo(() => lineOf(days.map((d) => d.n), Math.max(1, ...days.map((d) => d.n)), { w, h: H, top: TOP }), [key, w, H]);
  useLayoutEffect(() => {
    if (box.current && w) onCurve?.({ el: box.current, w, h: H, top: TOP });
  }, [w, H]);
  const p = day !== null ? line.at[day] : undefined, n = day !== null ? days[day]?.n : undefined;
  return (
    <div className="w-full">
      <div
        ref={box}
        className="relative w-full"
        style={{ height: H }}
        onPointerMove={(e) => {
          const x = e.clientX - e.currentTarget.getBoundingClientRect().left, i = Math.round(((x - x0) / Math.max(1, span)) * (days.length - 1));
          const next = i >= 0 && i < days.length && Math.abs(x - (line.at[i]?.[0] ?? -999)) < span / days.length ? i : null;
          if (next !== hover) setHover(next);
        }}
        onPointerLeave={() => setHover(null)}
      >
        {plain && w > 0 && (
          <svg viewBox={`0 0 ${w} ${H}`} width={w} height={H} aria-hidden className="absolute inset-0 overflow-visible">
            <path d={line.path()} fill="none" stroke="var(--wave-a)" strokeWidth={2.5} strokeLinecap="round" />
          </svg>
        )}
        {/* The day pointed at: over the faces walking (kumo, 2026-12-08: one passing hid it), its
            number on a little paper. */}
        {p && n !== undefined && (
          <svg viewBox={`0 0 ${w} ${H}`} width={w} height={H} aria-hidden className={cn("pointer-events-none absolute inset-0 z-2 overflow-visible transition-opacity duration-150 ease-out", hover !== null && !near ? "opacity-100" : "opacity-0")}>
            <line x1={p[0]} x2={p[0]} y1={p[1] + 8} y2={H} stroke="var(--ink)" strokeOpacity={0.15} />
            <circle cx={p[0]} cy={p[1]} r={3.5} fill="var(--ink)" stroke="var(--paper)" strokeWidth={1.5} />
            <rect x={p[0] - (tokens(n).length * 7.4 + 12) / 2} y={p[1] - 29} width={tokens(n).length * 7.4 + 12} height={19} rx={9.5} fill="var(--paper)" fillOpacity={0.92} />
            <text x={p[0]} y={p[1] - 15.5} textAnchor="middle" className="fill-ink text-[12px] font-semibold tabular-nums">{tokens(n)}</text>
          </svg>
        )}
      </div>
      <div ref={waveTint} data-tint-surface="" className={cn("relative mx-auto h-5", tall ? "mt-3" : "mt-1.5")} style={{ width: span || undefined }}>
        {days.map((x, i) => {
          const today = i === days.length - 1;
          return (
            <span key={x.day} className={cn("absolute grid h-5 min-w-5 -translate-x-1/2 place-items-center rounded-full px-1 text-[11px] tabular-nums", today ? "bg-(--wave-deep) font-semibold text-(--wave-on,#fff)" : "text-ink-4")} style={{ left: `${(i * 100) / Math.max(1, days.length - 1)}%` }}>
              {dayLetter(x.day, lang)}
            </span>
          );
        })}
      </div>
    </div>
  );
}

/** What of a walker the stage goes by. */
const who = (w: Walker): Who => ({ key: w.key, pic: w.pic, custom: w.custom, person: w.person });

/** A segment of the capsule: its picture, its number, its name; pressed, what it opens. On a
 *  phone its picture and number alone, its name in its label, so the capsule fits one row. bare:
 *  its picture alone, its name in its label (the terminal, the version). nw: the number's width,
 *  room to spare, so the capsule keeps its length as it changes. ahead: what it opens, fetched as
 *  it is pointed at or pressed. */
/** A segment's look: a key in the capsule, a hairline between it and the one before. */
// No grey pill under a key pointed at (kumo, 2026-12-08: a frame round a frame, 外面这一圈好丑): its
// name and picture go from faint to ink instead; a focus ring for the keyboard alone.
const SEG_LOOK = "group g-press relative flex items-center rounded-full py-2 text-[13px] whitespace-nowrap outline-none focus-visible:ring-2 focus-visible:ring-ink/20 [&+&]:before:absolute [&+&]:before:inset-y-[25%] [&+&]:before:-left-px [&+&]:before:w-px [&+&]:before:bg-edge [&+&]:before:content-['']";

function Seg({ open, pic, n, nw, name, phone, bare, ahead, big, flex, noTitle }: { open: () => void; pic: React.ReactNode; n?: string; nw?: string; name: string; phone?: boolean; bare?: boolean; ahead?: () => void; big?: boolean; flex?: boolean; noTitle?: boolean }) {
  const num = n !== undefined && <b className={cn("text-center font-semibold tabular-nums", nw)}>{n}</b>;
  const keys = { type: "button" as const, onClick: open, onPointerEnter: ahead, onFocus: ahead, onPointerDown: ahead, title: noTitle ? undefined : name };
  // big: the computer's floating capsule, a size up (kumo, 2026-12-08: it looked too small).
  const look = cn(SEG_LOOK, big && "py-2.5 text-[14px]", flex ? "min-w-0 shrink overflow-hidden" : "shrink-0");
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
      <span className="shrink-0 text-ink-3 transition-colors duration-(--dur-1) group-hover:text-ink">{name}</span>
    </button>
  );
}

/** When the home last asked for a newer release (this browser), and how often it may. */
const UPDATE_AT = "ir:homeUpdateAt", UPDATE_EVERY = 10 * 60_000;

const quotaSize = (small?: boolean, big?: boolean, compact?: boolean) =>
  compact
    ? { logo: 15, width: 24, bar: 3.5 }
    : { logo: small ? 13 : big ? 17 : 15, width: small ? 22 : big ? 46 : 40, bar: small ? 3 : 4 };

/** One agent/provider's quota item: logo + compact bars, with a crisp provider caption for
 *  multi-provider harnesses (pi, dsh, opencode) and a hover tooltip with server & window breakdown. */
function QuotaGroup({
  agent,
  provider,
  nodeName,
  wins,
  small,
  big,
  compact,
}: {
  agent: Agent;
  provider?: string;
  nodeName?: string;
  wins: HomeWindow[];
  small?: boolean;
  big?: boolean;
  compact?: boolean;
}) {
  const { logo, width, bar } = quotaSize(small, big, compact);
  const prov = providerName(provider);
  const detail = wins.map((w) => `${shortWindowTag(w, wins)} ${Math.round(w.percent)}%`).join(" · ");
  const tip = [nodeName, prov || agentName(agent), detail].filter(Boolean).join(" · ");
  return (
    <Tip label={tip}>
      <span data-quota-item="" data-quota-provider={provider || undefined} className={cn("flex shrink-0 items-center", compact ? "gap-1" : "gap-1.5")}>
        <Logo agent={agent} size={logo} />
        {prov ? (
          <span className="flex flex-col justify-center gap-[3px]">
            <span
              className={cn(
                "truncate leading-none font-medium text-ink-3 transition-colors duration-(--dur-1) group-hover:text-ink-2",
                compact ? "max-w-12 text-[8.5px]" : small ? "max-w-12 text-[8.5px]" : "max-w-18 text-[9.5px]",
              )}
            >
              {prov}
            </span>
            <MiniBars q={{ agent, provider }} windows={wins} stale={false} width={width} bar={bar} className="shrink-0" />
          </span>
        ) : (
          <MiniBars q={{ agent, provider }} windows={wins} stale={false} width={width} bar={bar} className="shrink-0" />
        )}
      </span>
    </Tip>
  );
}

/** Home floating capsule quota strip: groups by server (local unlabelled per spec; remote servers
 *  carry NodeChip in full mode or circular PeerFace avatar with hover name in compact mode; kumo #249).
 *  Scrolls horizontally inside itself when still wider than the capsule rather than collapsing into
 *  a single rotating icon. */
export function QuotaGroups({
  wins,
  small,
  big,
  compact,
}: {
  wins: HomeWindow[] | undefined;
  small?: boolean;
  big?: boolean;
  compact?: boolean;
}) {
  const groups = quotaByAgent(wins);
  const apps = useApps().data;
  const nodeById = useNodeByID();
  const stripRef = useRef<HTMLSpanElement>(null);
  const { logo, width } = quotaSize(small, big, compact);

  const syncMask = useCallback(() => {
    const s = stripRef.current;
    if (!s) return;
    const sl = s.scrollLeft;
    const max = Math.max(0, s.scrollWidth - s.clientWidth);
    const fadeL = sl > 2;
    const fadeR = max - sl > 2;
    const mask =
      fadeL || fadeR
        ? `linear-gradient(to right, ${fadeL ? "transparent 0, #000 14px" : "#000 0"}, ${fadeR ? "#000 calc(100% - 14px), transparent 100%" : "#000 100%"})`
        : "";
    if (s.dataset.mask !== mask) {
      s.dataset.mask = mask;
      s.style.maskImage = mask;
      s.style.webkitMaskImage = mask;
    }
  }, []);

  useHorizontalWheel(stripRef, groups.length > 0, syncMask);
  useLayoutEffect(() => {
    const s = stripRef.current;
    if (!s) return;
    syncMask();
    const ro = new ResizeObserver(syncMask);
    ro.observe(s);
    return () => ro.disconnect();
  }, [groups.length, compact, syncMask]);

  if (!groups.length) return <span className="text-center font-semibold text-ink-3" style={{ minWidth: logo + width + 6 }}>—</span>;

  const byNode = new Map<string, typeof groups>();
  for (const g of groups) {
    const list = byNode.get(g.node);
    if (list) list.push(g);
    else byNode.set(g.node, [g]);
  }
  const appRank = new Map<string, number>([["", -1]]);
  (apps?.apps ?? []).forEach((a, i) => {
    if (!a.host) appRank.set(a.id, i);
  });
  const localName = apps?.ownName || apps?.apps.find((a) => a.host)?.name || t("term.local");
  const nodeLabel = (id: string) => (id ? nodeById(id).name : localName);
  const nodeIds = [...byNode.keys()].sort(
    (a, b) => (appRank.get(a) ?? appRank.size) - (appRank.get(b) ?? appRank.size) || nodeLabel(a).localeCompare(nodeLabel(b)) || a.localeCompare(b),
  );
  const hasRemote = nodeIds.some((id) => id !== "");

  return (
    <span
      ref={stripRef}
      data-quota-strip=""
      data-quota-compact={compact ? "" : undefined}
      onScroll={syncMask}
      className={cn("no-bar flex min-w-0 items-center overflow-x-auto overscroll-none", compact ? "gap-2" : small ? "gap-1.5" : "gap-3")}
    >
      {nodeIds.map((id, idx) => {
        const list = byNode.get(id)!;
        const remote = id ? nodeById(id) : undefined;
        const tipNode = hasRemote ? (remote ? remote.name : localName) : undefined;
        return (
          <span key={id || "local"} data-quota-node={id || "local"} className={cn("flex shrink-0 items-center", compact ? "gap-1.5" : small ? "gap-1.5" : "gap-2.5")}>
            {idx > 0 && <span aria-hidden className={cn("w-px shrink-0 bg-edge", compact || small ? "h-3.5" : "h-4")} />}
            {remote &&
              (compact ? (
                <Tip label={remote.name}>
                  <span
                    data-quota-node-badge={remote.id}
                    aria-label={remote.name}
                    className={cn("inline-flex shrink-0 items-center", !remote.online && "opacity-50 grayscale")}
                  >
                    <PeerFace src={remote.face} id={remote.id} name={remote.name} size={15} />
                  </span>
                </Tip>
              ) : (
                <NodeChip node={remote} compact />
              ))}
            {list.map(({ key, agent, provider, wins: ws }) => (
              <QuotaGroup key={key} agent={agent} provider={provider} nodeName={tipNode} wins={ws} small={small} big={big} compact={compact} />
            ))}
          </span>
        );
      })}
    </span>
  );
}

/** Whether it was once seen whole in this page. */
let opened = false;

/** onList: the portrait layout's (a phone's, a narrow window's): its sessions' sheet brought out,
 *  by a key at the foot's left and a swipe up on the foot. */
export function Home({ onList, dockExtras }: { onList?: () => void; dockExtras?: DockExtras } = {}) {
  const portrait = !!onList;
  const lang = useLang();
  const phone = useMedia(PHONE);
  const { full, shut, shell, sums, up, version, newer } = useHomeDock();
  const list = useList();
  const running = useRunning();
  // The numbers drawn are the home route's sums, every login's (kumo, 2026-12-07: a guest sees
  // them too); the full quota and usage, one that manages', asked ahead for the panels and the
  // usage window they open.
  useQuota();
  useQuery({ ...usageQ(7), enabled: full });
  // Everyone's tokens (kumo, 2026-12-08: no 只看我).
  const days = (sums?.days ?? []).map((d) => ({ day: d.day, n: d.tokens }));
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
  // A turn ended (fewer at work): the usage asked again, its new values gone over to.
  const busyN = running.filter((r) => r.s && r.s.status !== "waiting").length;
  const was = useRef(busyN);
  useEffect(() => {
    if (busyN < was.current) {
      void queryClient.invalidateQueries({ queryKey: ["usage"] });
      void queryClient.invalidateQueries({ queryKey: homeQ.queryKey });
    }
    was.current = busyN;
  }, [busyN]);
  const today = days.at(-1)?.n ?? 0;
  const week = days.reduce((n, d) => n + d.n, 0);
  // Installed just now, no usage yet: the capsule alone (everyone's, whichever is shown).
  const first = list !== undefined && list.length === 0 && week === 0;
  const waveShown = !first && days.length > 1;
  // With 风味装饰 (kumo, 2026-12-08: off, none), the people online walk the line, then faces of
  // agents and roles (balls.ts, walkersOf).
  const enabled = useFun();
  const fun = useChoices().walkers && enabled;
  const faces = useCarried<Record<string, string>>("faces");
  const roles = useAppearances();
  const [seed] = useState(() => Math.random());
  // Asked anew as the list changes; the faces walking are not set back by it (Climbers keeps them).
  const online = sums?.online;
  const walkers = useMemo(() => walkersOf(list ?? [], faces, roles, online ?? [], seed), [list, faces, roles, online, seed]);
  const root = useRef<HTMLDivElement>(null);
  // The planet rising from behind the line, the same as the login page's (planet.tsx).
  const [curve, setCurve] = useState<Curve | null>(null);
  const curveNow = useRef(curve);
  curveNow.current = curve;
  const stage = useRef<Stage | null>(null);
  const [turning, setTurning] = useState(false), [near, setNear] = useState(false), [plain, setPlain] = useState(false);
  const planet = usePlanet(root, waveShown && !!curve, () => ({
    level: 0,
    layout: () => aloft(root.current!, curveNow.current!),
    busy: setTurning,
    blocked: (e) => !!stage.current?.hit(e),
    stuck: () => (fun ? [...worn.values()] : []),
    onStuck: (s) => {
      const of = worn.get(s.key);
      if (of) worn.set(s.key, { ...of, ...s });
    },
    // Another put in its place: it falls from there.
    onOff: (key) => {
      const was = worn.get(key), p = over.current?.spot();
      worn.delete(key);
      if (was && p) stage.current?.tell({ unwear: { who: who(was.walker), x: p.x, y: p.y + p.r, held: false, touch: false } });
    },
    onLift: (key, x, y, id) => {
      const was = worn.get(key);
      if (!was || !stage.current) return false;
      worn.delete(key);
      stage.current.take(was.walker, x, y, id);
      return true;
    },
  }));
  const over = useRef(planet);
  over.current = planet;
  // The line and the faces on it, in a worker of their own (stage-engine.ts).
  const [asked, setAsked] = useState<string[]>([]);
  const all = useRef(walkers);
  all.current = walkers;
  useEffect(() => {
    if (!waveShown || !root.current || typeof ResizeObserver === "undefined") return;
    const s = mountStage(root.current, {
      planet: () => over.current,
      onNear: setNear,
      onNone: () => setPlain(true),
      onWant: (key) => (pics.has(key) ? show(key) : setAsked((l) => (l.includes(key) ? l : [...l, key]))),
      onStick: (key, x, y) => {
        const pl = over.current, pic = pics.get(key)?.pic, walker = all.current.find((w) => w.key === key);
        if (!pl || !pic || !walker) return;
        // Kept before the planet says where on it: said then (onStuck).
        worn.set(key, { key, on: pl.name, dir: [0, 0, 1], up: [0, 1, 0], walker, pic });
        s.tell({ wear: key });
        pl.stick(key, pic, x, y, SIZE * 1.7);
        navigator.vibrate?.(15);
      },
    });
    s.tell({ away: [...worn.keys()] });
    stage.current = s;
    return () => {
      s.close();
      stage.current = null;
      setAsked([]);
    };
  }, [waveShown]);
  const show = useCallback((key: string) => {
    const { pic, bare } = pics.get(key)!;
    void createImageBitmap(pic, { resizeWidth: 96, resizeHeight: 96, resizeQuality: "high" }).then((small) => stage.current?.tell({ face: { key, pic: small, bare } }));
  }, []);
  const onPic = useCallback((w: Walker, pic: ImageBitmap, bare: boolean) => (pics.set(w.key, { pic, bare }), show(w.key)), [show]);
  const drawn = days.map((d) => d.n).join(",");
  useEffect(() => void (waveShown && stage.current?.tell({ days: days.map((d) => d.n) })), [drawn, waveShown]);
  useEffect(() => void stage.current?.tell({ busy: busyN > 0 }), [busyN > 0, waveShown]);
  useEffect(() => void stage.current?.tell({ pool: fun ? walkers.map(who) : [] }), [walkers, fun, waveShown]);
  useLayoutEffect(() => {
    // Where the line's box is in the page: it moves with what is round it.
    const p = root.current;
    if (!p || !curve || !waveShown) return;
    let was = "";
    const lay = () => {
      const b = curve.el.getBoundingClientRect(), r = p.getBoundingClientRect(), box = { x: b.left - r.left, y: b.top - r.top, w: curve.w, h: curve.h, top: curve.top };
      if (was === (was = JSON.stringify(box))) return;
      stage.current?.tell({ box });
      planet?.layout();
      stage.current?.tell({ planet: planet?.spot() ?? null });
    };
    const ro = new ResizeObserver(lay);
    ro.observe(p);
    ro.observe(curve.el);
    lay();
    const off = planet?.onName(() => stage.current?.tell({ planet: planet.spot() }));
    return () => {
      ro.disconnect();
      off?.();
    };
  }, [planet, curve, waveShown]);
  // The number, the line and the planet are seen together, the first time (kumo, 2026-12-23: they came one after
  // another); from then on all of it is kept, and there as the page is.
  const [open, setOpen] = useState(opened);
  useEffect(() => {
    if (open || !waveShown) return;
    let on = true;
    const show = () => on && ((opened = true), setOpen(true));
    const late = setTimeout(show, 1000);
    if (planet) void Promise.all([planet.ready, stage.current?.ready]).then(show);
    return () => ((on = false), clearTimeout(late));
  }, [planet, waveShown, open]);
  useEffect(() => {
    if (open || (sums && !waveShown)) arrived();
  }, [open, waveShown, !!sums]);
  const upgrading = useUpgrading();
  // Still while a panel moves over it, nothing of the page drawn for that.
  useEffect(() => {
    const tell = () => {
      const still = isInHand() || upgrading;
      planet?.pause(still);
      stage.current?.tell({ on: !still });
    };
    tell();
    return onHand(tell);
  }, [planet, upgrading]);

  // The bar's form by the room it has, not the screen's (kumo, 2026-12-07: a narrow pane cut it
  // at both ends): the full one when its keys fit the bar, else pictures and numbers alone, as on
  // a phone; never wider than the pane (scrolled sideways inside itself at the least). The full
  // keys' width is taken while they are drawn, kept while the short ones are.
  const cap = useRef<HTMLDivElement>(null);
  const [narrow, setNarrow] = useState(false);
  const [quotaCompact, setQuotaCompact] = useState(false);
  const fullW = useRef(0), isCompact = useRef(false), isNarrow = useRef(false), upright = useRef(portrait);
  upright.current = portrait;
  const quotaCount = sums?.quota?.length ?? 0;
  useLayoutEffect(() => {
    // Re-measure full capsule width whenever the quota count changes.
    fullW.current = 0;
    if (isCompact.current) {
      isCompact.current = false;
      setQuotaCompact(false);
    }
  }, [quotaCount]);
  useLayoutEffect(() => {
    const p = root.current, c = cap.current;
    if (!p || !c) return;
    const check = () => {
      const avail = upright.current ? c.clientWidth : p.clientWidth - 32;
      if (avail <= 0) return;
      // Only collapse the whole capsule to single-icon CompactQuota on truly narrow panes (<580px).
      const n = avail < 580;
      if (n !== isNarrow.current) {
        isNarrow.current = n;
        setNarrow(n);
      }
      if (n || upright.current) return;
      // Measure natural full width while in full mode (sum of non-scrolling natural widths + padding).
      if (!isCompact.current) {
        const strip = c.querySelector<HTMLElement>("[data-quota-strip]");
        const stripExtra = strip ? Math.max(0, strip.scrollWidth - strip.clientWidth) : 0;
        fullW.current = [...c.children].reduce((sum, e) => sum + (e as HTMLElement).offsetWidth, 0) + stripExtra + 16;
      }
      const needCompact = fullW.current > avail;
      if (needCompact !== isCompact.current) {
        isCompact.current = needCompact;
        setQuotaCompact(needCompact);
      }
    };
    const ro = new ResizeObserver(check);
    ro.observe(p);
    ro.observe(c);
    check();
    return () => ro.disconnect();
  }, [quotaCount]);
  // Its colours turn with the line's (its keys pointed at).
  const bars = useCallback((el: HTMLDivElement | null) => {
    cap.current = el;
    return waveTint(el);
  }, []);
  const tight = phone || narrow;
  // A computer's capsule full, a size up.
  const big = !portrait && !tight;
  // The 额度 keys open the usage window, whose 额度 has every agent's (kumo, 2026-12-08: no board
  // of its own); its first figures asked for as they are pointed at.
  const toUsage = () => openUsage();
  const bar = portrait ? (
    // Portrait: permanent bottom dock sharing exact geometry, opaque bg-paper, and float shadow
    // with overlay MobileCapsule so swiping up to open Sheet never bleeds through or blinks.
    <div ref={cap} data-home-bar className="float relative flex min-h-(--phone-dock-h) w-full max-w-full items-stretch overflow-hidden rounded-(--phone-dock-radius) bg-paper text-sm text-ink select-none touch-pan-x [-webkit-touch-callout:none]">
      <MobileDockBar
        {...dockExtras}
        quota={sums?.quota}
        onList={onList}
        onQuota={toUsage}
        onTerm={shell ? () => void openTermAt("") : undefined}
        onFiles={!shut ? () => createAt({ path: "" }) : undefined}
        onGame={openGame}
        version={version}
        newer={newer}
      />
    </div>
  ) : (
    // A computer: a capsule floating under the line (kumo, 2026-12-08: the composer's place there
    // 完全不行).
    <div ref={bars} data-tint-surface="" data-home-bar className={cn("no-bar flex max-w-full items-center rounded-full bg-paper shadow-[0_1px_2px_rgba(0,0,0,0.04),0_12px_36px_rgba(0,0,0,0.09),0_0_0_0.5px_var(--edge)]", tight ? "overflow-x-auto p-1" : "overflow-hidden p-2")}>
      <Seg phone={tight} big={big} flex={!tight} noTitle={!tight} open={toUsage} ahead={() => usageAhead()} name={t("home.quota")} pic={tight ? <CompactQuota wins={sums?.quota} small /> : <QuotaGroups wins={sums?.quota} small={tight} big={big} compact={quotaCompact} />} />
      {shell && <Seg phone={tight} big={big} bare open={() => void openTermAt("")} ahead={termAhead} name={t("tty.title")} pic={<TerminalIcon size={big ? 21 : 18} strokeWidth={1.6} className="text-ink-2 transition-colors duration-(--dur-1) group-hover:text-ink" />} />}
      {!shut && <Seg phone={tight} big={big} open={() => createAt({ path: "" })} name={t("home.files")} pic={<DockFolderIcon big={big} />} />}
      {/* 导览 (kumo #554): the settings' guide page. */}
      <Seg phone={tight} big={big} open={() => openSettings("guide")} ahead={dockExtras?.onSettingsAhead} name={t("guide.title")} pic={<BookOpen size={big ? 21 : 18} strokeWidth={1.6} className="text-ink-2 transition-colors duration-(--dur-1) group-hover:text-ink" />} />
      <Seg phone={tight} big={big} bare open={openGame} name={t("game.open")} pic={<DockPadIcon small={tight} big={big} />} />
      <VersionKey version={version} phone={tight} big={big} newer={newer} />
    </div>
  );

  // Never selected (kumo, 2026-12-08: a face dragged lit the number and the line grey).
  const top = waveShown && (
    <div data-whole="" className="w-full select-none [-webkit-touch-callout:none]">
      {/* The number, larger than the two small lines at its right (今日 tokens over 近 7 天 …,
          left-aligned to each other, the lower on the number's baseline: an inline-block's
          baseline is its last line's; kumo, 2026-12-08). Upright, all at the top left, the two
          under the number: the planet has the right. */}
      <div className={cn("z-2", portrait ? "absolute top-[clamp(38px,6dvh,64px)] left-3.5" : cn("relative mx-auto mb-1", phone ? "w-[88%]" : "w-[min(720px,80%)]"))}>
        <button type="button" data-today="" onClick={() => openUsage()} className="g-press text-left outline-none">
          <TodayNumber today={today} phone={phone} />
          <span className={cn("text-ink-4", portrait ? "mt-1 block" : "ml-3 inline-block align-baseline")}>
            <span className="block text-[13px] leading-[1.25]">{t("home.tokensToday")}</span>
            <span className="block text-xs leading-[1.25] tabular-nums">{t("home.week", { n: tokens(week) })}</span>
          </span>
        </button>
      </div>
      <Wave days={days} tall={portrait} near={near || turning} plain={plain} onCurve={setCurve} />
    </div>
  );

  // All of it is the stage: a face taken in hand, a wave gathered anywhere on it (stage.tsx).
  const stagePane = (
    <div
      ref={root}
      data-upright={portrait || undefined}
      data-opening={waveShown && !open ? "" : undefined}
      className={cn("[&_[data-whole]]:transition-opacity [&_[data-whole]]:duration-280 [&>canvas]:transition-opacity [&>canvas]:duration-280 [&[data-opening]_[data-whole]]:opacity-0 [&[data-opening]>canvas]:opacity-0! relative isolate flex h-full min-h-0 w-full flex-col items-center touch-none overflow-hidden [-webkit-touch-callout:none] [&>.home-stage]:pointer-events-none [&>.home-stage]:absolute [&>.home-stage]:inset-0 [&>.home-stage]:size-full [&>.ir-planet]:-z-1", !portrait && "justify-center gap-10 pt-[7dvh]")}
    >
      <Wardrobe walkers={walkers.filter((w) => asked.includes(w.key))} onPic={onPic} />
      {waveShown && <div data-whole="" className="absolute top-1 right-3 z-2"><PlanetDots planet={planet} zh={lang === "zh"} /></div>}
      {portrait ? (
        <>
          {/* The line and the number low in the room above the foot (kumo, 2026-12-08), the planet's
              over them. */}
          <div className="flex min-h-0 w-full flex-1 flex-col justify-end pb-[clamp(12px,7dvh,72px)]">{top}</div>
          {/* The foot's room, as tall as it is. */}
          <div aria-hidden className="phone-dock-inset w-full shrink-0">
            <div className="h-(--phone-dock-h)" />
          </div>
        </>
      ) : (
        <>
          {top}
          {/* Room round it for its shadow. */}
          <div className="relative z-2 -my-4 flex w-full min-w-0 justify-center px-4 py-4">{bar}</div>
        </>
      )}
    </div>
  );
  return (
    <>
      {stagePane}
      {/* The foot as a chat's composer stands (z-41 above Sheet z-40, below MobileCapsule z-45):
          a swipe up on it pulls Sheet up behind this dock, never over it. Beside the stage, not in
          it: the stage is a layer by itself (isolate), and in there it was under the sheet whatever
          its z (kumo, 2026-12-23). */}
      {portrait && (
        <div ref={stands} {...{ [PULL]: "" }} className="phone-dock-inset absolute inset-x-0 bottom-0 z-41 px-2.5 sm:px-5">
          <div className="chat-scope mx-auto max-w-(--chat-w)">{bar}</div>
        </div>
      )}
    </>
  );
}

export { waveHue } from "../wavehue";

/** Who may walk the line, in the order they are preferred, never two of one picture (kumo,
 *  2026-12-08): the logins online first (the home summary's, the most lately seen first, at most
 *  8), each its own picture, or with none its letter (a person's of this node, its pattern face, as the page
 *  draws one elsewhere); then the faces of their own (an agent's session's or its model's, by the
 *  carried faces; a role's); then an agent's logo, one a kind (a session whose face is its logo).
 *  seed: the order of those that are not people among themselves, the same while the page is
 *  open. */
export function walkersOf(list: Session[], faces: Record<string, string> | undefined, roles: Appearance[], online: HomeLogin[], seed: number): Walker[] {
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
    add({ key: l.id, pic: l.avatar ? pic(l.avatar) : "u:" + l.id, custom: true, person: true, avatar: l.avatar, name: l.name, pattern: personPattern(l.id) });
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
