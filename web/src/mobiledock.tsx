// Shared mobile permanent bottom dock controls and home-dock data hook used by both Home and
// MobileCapsule so Home, Sheet, and FileWindow overlays keep identical geometry, icons, and
// behavior (pinned [≡], horizontally scrollable priority strip: Inbox, Search, Plus, compact
// Quota/Usage, Terminal, File Manager, Settings, and low-priority Game + VersionKey at the tail).
import { waveTint } from "./wavehue";
import { BookOpen, Gauge, Plus, Search, Settings } from "lucide-react";
import { openSettings } from "./route";
import { useLayoutEffect, useRef, useState, useSyncExternalStore, type KeyboardEvent as ReactKeyboardEvent, type ReactNode } from "react";
import type { Agent, HomeWindow } from "./api/types.gen";
import { barRows, quotaTone } from "./chat/meters";
import { quotaAccountKey } from "./quota";
import { adminBash, useApps, useHostAccess, useMe, useUpdate, versionShown } from "./data";
import { openGame } from "./game/open";
import { useChangelog, useHomeSums } from "./home/data";
import { VersionKey } from "./home/version";
import { t, useLang } from "./i18n";
import { reduced } from "./motion";
import { mayShell, termAhead } from "./tty/open";
import { AGENTS, Bars, cn, Logo, TerminalIcon } from "./ui";
import { usageAhead } from "./usage";

/** Shared data hook for the Home capsule and MobileCapsule so shell/guest/version/quota state is
 *  derived in one place. */
export function useHomeDock() {
  const full = useHostAccess();
  const me = useMe().data;
  const shut = !!me && !full;
  const host = useApps().data?.apps.find((a) => a.host);
  const shell = host ? mayShell(host, me) : !!me?.shell;
  const sums = useHomeSums();
  const logs = useChangelog();
  const up = useUpdate().data;
  const version = versionShown(up?.current ?? sums?.version ?? logs[0]?.version ?? "");
  return { full, me, shut, shell, sums, logs, up, version, newer: adminBash(me) && !!up?.available };
}

/** Keep each provider's windows together, in agent order. */
export function quotaByAgent(wins: readonly HomeWindow[] | undefined) {
  const by = new Map<string, { key: string; agent: Agent; provider?: string; wins: HomeWindow[] }>();
  for (const w of wins ?? []) {
    const key = quotaAccountKey(w);
    const group = by.get(key);
    if (!group) {
      by.set(key, { key, agent: w.agent, provider: w.provider, wins: [w] });
    } else if (!group.wins.some((x) => x.group === w.group && (x.model ?? "") === (w.model ?? ""))) {
      group.wins.push(w);
    }
  }
  return [...by.values()].sort((a, b) => AGENTS.indexOf(a.agent) - AGENTS.indexOf(b.agent));
}

/** Merges every logged-in agent's windows into two rows via meters.tsx barRows (short-term row 0,
 *  long-term row 1), taking the highest utilization in each row. */
export function compactQuotaBars(wins: readonly HomeWindow[] | undefined): [number | null, number | null] {
  const groups = quotaByAgent(wins);
  if (!groups.length) return [null, null];
  const rows: [number[], number[]] = [[], []];
  for (const { wins: ws } of groups) {
    const [r0, r1] = barRows(ws);
    if (r0?.length) rows[0].push(...r0.map((w) => w.percent));
    if (r1?.length) rows[1].push(...r1.map((w) => w.percent));
  }
  const peak = (xs: number[]) => (xs.length ? Math.round(Math.max(...xs)) : null);
  return [peak(rows[0]), peak(rows[1])];
}

/** Extracts two summary bar percentages (short-term row 0, long-term row 1) for a single agent's windows. */
function agentQuotaBars(ws: HomeWindow[]): [number | null, number | null] {
  const [r0, r1] = barRows(ws);
  const peak = (xs: readonly HomeWindow[] | undefined) => (xs?.length ? Math.round(Math.max(...xs.map((w) => w.percent))) : null);
  return [peak(r0), peak(r1)];
}

const QUOTA_ROTATE_MS = 4500;
let quotaStep = Math.floor(Math.random() * 1024);
const quotaSubs = new Set<() => void>();
let quotaTimer: number | undefined;
const subscribeQuotaStep = (fn: () => void) => {
  quotaSubs.add(fn);
  if (quotaSubs.size === 1 && typeof window !== "undefined" && !reduced()) {
    quotaTimer = window.setInterval(() => {
      quotaStep += 1;
      quotaSubs.forEach((f) => f());
    }, QUOTA_ROTATE_MS);
  }
  return () => {
    quotaSubs.delete(fn);
    if (!quotaSubs.size && quotaTimer !== undefined) {
      window.clearInterval(quotaTimer);
      quotaTimer = undefined;
    }
  };
};
const getQuotaStep = () => quotaStep;

/** Compact quota indicator: starts from a random logged-in agent and calmly rotates through each
 *  agent's Logo + its own two-row quota tracks in lockstep across Home and MobileCapsule. */
export function CompactQuota({ wins, small = true }: { wins: readonly HomeWindow[] | undefined; small?: boolean }) {
  const groups = quotaByAgent(wins);
  const step = useSyncExternalStore(subscribeQuotaStep, getQuotaStep, getQuotaStep);
  const count = groups.length;

  const current = count ? groups[step % count] : undefined;
  const agentKey = current?.key ?? "none";
  const prevKey = useRef(agentKey);
  const fade = useRef(false);
  if (prevKey.current !== agentKey) {
    prevKey.current = agentKey;
    fade.current = true;
  }
  const bars = current ? agentQuotaBars(current.wins) : compactQuotaBars(wins);
  const shown = current ? bars.filter((pct): pct is number => pct !== null) : bars;

  return (
    <span className="flex items-center gap-1.5">
      <span
        key={agentKey}
        data-quota-agent={current?.agent}
        title={current?.provider}
        className={cn(fade.current && "g-fade", "grid shrink-0 place-items-center")}
        style={{ width: small ? 16 : 18, height: small ? 16 : 18 }}
      >
        {current ? (
          <Logo agent={current.agent} size={small ? 15 : 17} />
        ) : (
          <Gauge size={small ? 16 : 18} strokeWidth={1.6} aria-hidden className="text-ink-2 transition-colors duration-(--dur-1) group-hover:text-ink" />
        )}
      </span>
      <span className="flex flex-col justify-center" style={{ width: small ? 20 : 26, gap: 3 }}>
        {shown.map((pct, i) => (
          <span key={i} className="relative block h-[3px] w-full overflow-hidden rounded-full bg-fill-2">
            {pct !== null && (
              <span
                className={cn("absolute inset-y-0 left-0 w-full origin-left rounded-full transition-transform duration-(--dur-3)", quotaTone(pct)[0])}
                style={{ transform: `scaleX(${Math.min(100, Math.max(0, pct)) / 100})` }}
              />
            )}
          </span>
        ))}
      </span>
    </span>
  );
}

/** The file manager's picture: a folder outline matching TerminalIcon and Gauge. */
export const DockFolderIcon = ({ big }: { big?: boolean }) => (
  <svg viewBox="0 0 24 24" className={cn("fill-none stroke-ink-2 transition-[stroke] duration-(--dur-1) group-hover:stroke-ink", big ? "size-[21px]" : "size-[18px]")} strokeWidth={1.6} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
    <path d="M4 7h6l2 2h8v9a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2z" />
  </svg>
);

/** The game's segment's picture: a small handheld pad drawn in ink, a cross on the left and two
 *  round buttons on the right; pointed at, its buttons light softly in the line's colour. */
export const DockPadIcon = ({ small, big }: { small?: boolean; big?: boolean }) => {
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
};

export type DockActive = "sheet" | "newGroup" | "usage" | "files" | "term" | "settings" | null;

const DOCK_KEY =
  "group g-press relative flex h-8 min-w-8 shrink-0 items-center justify-center rounded-lg px-2 text-ink-2 outline-none transition-colors duration-(--dur-1) hover:text-ink focus-visible:ring-2 focus-visible:ring-ink/25 pointer-coarse:h-9 pointer-coarse:min-w-9";

/** Mobile dock search bar state: turns the entire bottom capsule into a composer-style search bar. */
export type DockSearch = {
  query: string;
  onChange: (v: string) => void;
  onBack: () => void;
  onSubmit: () => void;
  onKeyDown: (e: ReactKeyboardEvent<HTMLInputElement>) => void;
};

/** Sheet/header tools unified into the horizontally scrollable mobile bottom dock. */
export type DockExtras = {
  inbox?: ReactNode;
  newGroupOpen?: boolean;
  onNewGroup?: () => void;
  onNewGroupAhead?: () => void;
  searching?: boolean;
  searchState?: DockSearch;
  onSearch?: () => void;
  onSettings?: () => void;
  onSettingsAhead?: () => void;
};

export type MobileDockProps = DockExtras & {
  active?: DockActive;
  homeTint?: boolean;
  quota?: readonly HomeWindow[];
  onList?: () => void;
  onQuota: () => void;
  onFiles?: () => void;
  onFilesAhead?: () => void;
  onTerm?: () => void;
  onGame?: () => void;
  version: string;
  newer?: boolean;
  onHistory?: () => void;
};

/** A key of the portrait dock's horizontal snap pages: last, optionally kept at the right end of page one. */
type PagerItem = { k: string; el: ReactNode; last?: boolean; later?: boolean };

/** Splits portrait dock keys into width-fitted horizontal snap pages (kumo, 2026-12-08):
 *  optional `last` pinned at the right end of page one, filling before it in priority order;
 *  remaining lower-priority keys spill onto subsequent pages in order; those in later never on
 *  page one (导览, kumo #560: on the page after). */
export function pagesOf(widths: number[], last: number, room: number, later: readonly number[] = []): number[][] {
  const order = widths.map((_, i) => i).filter((i) => i !== last && !later.includes(i));
  const first: number[] = [];
  let used = last >= 0 ? widths[last]! : 0, i = 0;
  for (; i < order.length && used + widths[order[i]!]! <= room; i++) ((used += widths[order[i]!]!), first.push(order[i]!));
  const out = [[...first, ...(last >= 0 ? [last] : [])]];
  const rest = [...order.slice(i), ...later].sort((a, b) => a - b);
  let page: number[] = [];
  used = 0;
  for (i = 0; i < rest.length; i++) {
    const w = widths[rest[i]!]!;
    if (page.length && used + w > room) ((out.push(page), (page = []), (used = 0)));
    page.push(rest[i]!);
    used += w;
  }
  if (page.length) out.push(page);
  return out.filter((p) => p.length);
}

const MIN_GAP = 6;
const dockScroll = new Map<string, number>();

/** Horizontal snap-paginated rail for the portrait bottom dock (restored from home.tsx Pager):
 *  page one spreads evenly across the bar, subsequent pages reuse the same gap left-aligned,
 *  and a thin progress track along the foot tracks scroll position 1:1 with the finger. */
function DockPager({ items }: { items: PagerItem[] }) {
  const box = useRef<HTMLDivElement>(null);
  const [pages, setPages] = useState<number[][]>(() => [items.map((_, i) => i)]);
  const [gap, setGap] = useState(8);
  const thumb = useRef<HTMLElement>(null);
  const names = items.map((x) => x.k).join();
  const restored = useRef<string | null>(null);
  const follow = () => {
    const el = box.current, th = thumb.current;
    if (!el || !th || !el.scrollWidth) return;
    th.style.width = `${(el.clientWidth / el.scrollWidth) * 100}%`;
    th.style.left = `${(el.scrollLeft / el.scrollWidth) * 100}%`;
  };
  useLayoutEffect(() => {
    const el = box.current;
    if (el && restored.current !== names && el.scrollWidth > el.clientWidth) {
      const saved = dockScroll.get(names);
      if (saved) el.scrollLeft = saved;
      restored.current = names;
    }
    follow();
  });
  const itemsNow = useRef(items);
  itemsNow.current = items;
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    const fit = () => {
      const room = el.clientWidth;
      if (room <= 0) return;
      const width = new Map<string, number>();
      el.querySelectorAll<HTMLElement>("[data-key]").forEach((n) => (ro?.observe(n), width.set(n.dataset.key!, n.offsetWidth)));
      const list = itemsNow.current;
      const ws = list.map((x) => width.get(x.k) ?? 40);
      const out = pagesOf(ws.map((w) => w + MIN_GAP), list.findIndex((x) => x.last), room - MIN_GAP, list.flatMap((x, i) => (x.later ? [i] : [])));
      const one = out[0] ?? [];
      setGap(Math.max(MIN_GAP, Math.floor((room - one.reduce((n, i) => n + ws[i]!, 0)) / (one.length + 1))));
      setPages((was) => (JSON.stringify(was) === JSON.stringify(out) ? was : out));
      follow();
    };
    const ro = typeof ResizeObserver !== "undefined" ? new ResizeObserver(fit) : null;
    ro?.observe(el);
    fit();
    return () => ro?.disconnect();
  }, [names]);

  const placed = new Set(pages.flat());
  const shown = pages.map((pg) => pg.filter((i) => items[i])).filter((pg) => pg.length);
  const loose = items.map((_, i) => i).filter((i) => !placed.has(i));
  if (loose.length) shown.length ? shown[shown.length - 1]!.push(...loose) : shown.push(loose);

  return (
    <div className="relative flex min-w-0 flex-1">
      <div
        ref={box}
        data-dock-rail=""
        onScroll={() => {
          if (box.current) dockScroll.set(names, box.current.scrollLeft);
          follow();
        }}
        onWheel={(e) => Math.abs(e.deltaY) > Math.abs(e.deltaX) && (e.currentTarget.scrollLeft += e.deltaY)}
        className="no-bar flex min-w-0 flex-1 touch-pan-x snap-x snap-mandatory overflow-x-auto overscroll-x-contain"
      >
        {shown.map((pg, p) => (
          <div key={p} data-dock-page={p} className="flex w-full shrink-0 snap-start items-center" style={{ gap, paddingLeft: gap }}>
            {pg.map((i) => (
              <span key={items[i]!.k} data-key={items[i]!.k} className="flex shrink-0 items-center [&>button]:before:hidden!">
                {items[i]!.el}
              </span>
            ))}
          </div>
        ))}
      </div>
      {shown.length > 1 && (
        <span aria-hidden data-dock-pager-track="" className="pointer-events-none absolute right-[calc(22px*var(--s))] bottom-1 left-2 h-0.5 rounded-full bg-[color-mix(in_srgb,var(--ink)_6%,transparent)]">
          <i ref={thumb} className="absolute inset-y-0 rounded-full bg-(--wave-a,var(--ink-4))" />
        </span>
      )}
    </div>
  );
}

const PINNED_GRADIENT =
  "g-press relative grid w-13 shrink-0 place-items-center rounded-l-(--phone-dock-radius) bg-[linear-gradient(135deg,var(--wave-a),var(--wave-deep))] text-(--wave-on,#fff) outline-none transition-[filter,opacity] duration-(--dur-1) focus-visible:ring-2 focus-visible:ring-ink/30 focus-visible:ring-inset";

/** Single-row permanent mobile bottom dock interior:
 *  - Home (`homeTint`): Pinned gradient [≡ Sessions] | [+ New Group] [Inbox] [Terminal] [Settings] [Quota] [Search] [Files] [Game] [Version]
 *  - Pulled up from Chat (`!homeTint`): Pinned gradient [⚙ Settings] | [+ New Group] [Inbox] [Terminal] [Quota] [Search] [Files] [Game] [Version] */
export function MobileDockBar({
  active = null,
  homeTint = false,
  quota,
  inbox,
  onNewGroup,
  onNewGroupAhead,
  searching = false,
  onSearch,
  onSettings,
  onSettingsAhead,
  onList,
  onQuota,
  onFiles,
  onFilesAhead,
  onTerm,
  onGame = openGame,
  version,
  newer,
  onHistory,
}: MobileDockProps) {
  useLang();
  const listActive = active === "sheet";
  const pinSettings = !homeTint && !!onSettings;
  const items: PagerItem[] = [];
  if (onNewGroup) {
    items.push({
      k: "new-group",
      el: (
        <button
          type="button"
          data-dock-key="new-group"
          aria-label={t("group.new")}
          aria-pressed={active === "newGroup"}
          title={t("group.new")}
          onClick={onNewGroup}
          onPointerEnter={onNewGroupAhead}
          onPointerDown={onNewGroupAhead}
          onFocus={onNewGroupAhead}
          className={cn(DOCK_KEY, active === "newGroup" && "g-picked text-ink")}
        >
          <Plus size={18} strokeWidth={2} aria-hidden="true" />
        </button>
      ),
    });
  }
  if (inbox) items.push({ k: "inbox", el: inbox });
  if (onTerm) {
    items.push({
      k: "term",
      el: (
        <button
          type="button"
          data-dock-key="term"
          aria-label={t("tty.title")}
          aria-pressed={active === "term"}
          title={t("tty.title")}
          onClick={onTerm}
          onPointerEnter={termAhead}
          onPointerDown={termAhead}
          onFocus={termAhead}
          className={cn(DOCK_KEY, active === "term" && "g-picked text-ink")}
        >
          <TerminalIcon size={18} strokeWidth={1.6} />
        </button>
      ),
    });
  }
  if (!pinSettings && onSettings) {
    items.push({
      k: "settings",
      el: (
        <button
          type="button"
          data-dock-key="settings"
          aria-label={t("nav.me")}
          aria-pressed={active === "settings"}
          title={t("nav.me")}
          onClick={onSettings}
          onPointerEnter={onSettingsAhead}
          onPointerDown={onSettingsAhead}
          onFocus={onSettingsAhead}
          className={cn(DOCK_KEY, active === "settings" && "g-picked text-ink")}
        >
          <Settings size={17} strokeWidth={1.7} aria-hidden="true" />
        </button>
      ),
    });
  }
  items.push({
    k: "quota",
    el: (
      <button
        type="button"
        data-dock-key="quota"
        aria-label={t("home.quota")}
        aria-pressed={active === "usage"}
        title={t("home.quota")}
        onClick={onQuota}
        onPointerEnter={() => usageAhead()}
        onPointerDown={() => usageAhead()}
        onFocus={() => usageAhead()}
        className={cn(DOCK_KEY, active === "usage" && "g-picked text-ink")}
      >
        <CompactQuota wins={quota} small />
      </button>
    ),
  });
  if (onSearch) {
    items.push({
      k: "search",
      el: (
        <button
          type="button"
          data-dock-key="search"
          data-search-key=""
          aria-label={t("nav.search")}
          aria-pressed={searching}
          title={t("nav.search")}
          onClick={onSearch}
          className={cn(DOCK_KEY, searching && "g-picked text-ink")}
        >
          <Search size={17} strokeWidth={1.7} aria-hidden="true" />
        </button>
      ),
    });
  }
  if (onFiles) {
    items.push({
      k: "files",
      el: (
        <button
          type="button"
          data-dock-key="files"
          aria-label={t("home.files")}
          aria-pressed={active === "files"}
          title={t("home.files")}
          onClick={onFiles}
          onPointerEnter={onFilesAhead}
          onPointerDown={onFilesAhead}
          onFocus={onFilesAhead}
          className={cn(DOCK_KEY, active === "files" && "g-picked text-ink")}
        >
          <DockFolderIcon />
        </button>
      ),
    });
  }
  items.push({
    k: "game",
    el: (
      <button
        type="button"
        data-dock-key="game"
        aria-label={t("game.open")}
        title={t("game.open")}
        onClick={onGame}
        className={DOCK_KEY}
      >
        <DockPadIcon small />
      </button>
    ),
  });
  items.push({
    k: "version",
    el: <VersionKey version={version} phone big={false} newer={newer} onHistory={onHistory} />,
  });
  // 导览 (kumo #554, #560): the settings' guide page, on the page after the first.
  items.push({
    k: "guide",
    later: true,
    el: (
      <button type="button" data-dock-key="guide" aria-label={t("guide.title")} title={t("guide.title")} onClick={() => openSettings("guide")} onPointerEnter={onSettingsAhead} onPointerDown={onSettingsAhead} onFocus={onSettingsAhead} className={DOCK_KEY}>
        <BookOpen size={18} strokeWidth={1.6} />
      </button>
    ),
  });

  const hasPinned = pinSettings || !!onList;

  return (
    <div ref={waveTint} data-mobile-dock="" className="flex min-w-0 flex-1 items-stretch">
      {pinSettings ? (
        <button
          type="button"
          data-dock-key="settings"
          aria-label={t("nav.me")}
          aria-pressed={active === "settings"}
          title={t("nav.me")}
          onClick={onSettings}
          onPointerEnter={onSettingsAhead}
          onPointerDown={onSettingsAhead}
          onFocus={onSettingsAhead}
          className={cn(PINNED_GRADIENT, active === "settings" && "brightness-95")}
        >
          <Settings size={19} strokeWidth={1.8} aria-hidden="true" />
        </button>
      ) : (
        onList && (
          <button
            type="button"
            data-dock-key="sheet"
            aria-label={t("nav.sidebar")}
            aria-pressed={listActive}
            title={t("nav.sidebar")}
            onClick={onList}
            className={cn(PINNED_GRADIENT, listActive && "brightness-95")}
          >
            <Bars size={20} />
          </button>
        )
      )}
      {hasPinned && (
        <span
          aria-hidden
          data-dock-seam=""
          className="pointer-events-none relative w-1.5 shrink-0 bg-[linear-gradient(to_right,color-mix(in_srgb,var(--wave-deep)_16%,transparent),transparent)]"
        />
      )}
      <DockPager items={items} />
    </div>
  );
}
