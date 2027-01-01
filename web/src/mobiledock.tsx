// Shared mobile permanent bottom dock controls and home-dock data hook used by both Home and
// MobileCapsule so Home, Sheet, and FileWindow overlays keep identical geometry, icons, and
// behavior: a round key pinned at the left ([≡] brings the sheet out, [⌄] puts away what is out;
// kumo, 2026-12-22), then a horizontally scrollable strip: Settings first, Plus, Inbox, Terminal,
// compact Quota/Usage, Search, File Manager, and low-priority Game + VersionKey at the tail.
import { Menu } from "@base-ui/react/menu";
import { Popover } from "@base-ui/react/popover";
import { waveTint } from "./wavehue";
import { BookOpen, ChevronDown, ChevronLeft, Clock, FileUp, FolderPlus, FolderTree, Gauge, Layers, MessageSquarePlus, Plus, Search, Settings, UserRound } from "lucide-react";
import { toggleMine, useOnlyMine } from "./onlymine";
import { toggleSidebarOverview, useSidebarOverview } from "./sidebarzoom";
import { sidebarMode } from "./sidebarmode";
import { openChat, openSettings } from "./route";
import { NewChannelPop, type PickableGroups } from "./newchannel";
import { useLayoutEffect, useRef, useState, useSyncExternalStore, type KeyboardEvent as ReactKeyboardEvent, type ReactNode } from "react";
import type { Agent, HomeWindow } from "./api/types.gen";
import { barRows, QuotaLimitVeil, quotaTone } from "./chat/meters";
import { providerName, quotaAccountKey } from "./quota";
import { adminBash, useApps, useHostAccess, useMachines, useMe, useUpdate, versionShown } from "./data";
import { openGame } from "./game/open";
import { useChangelog, useHomeSums } from "./home/data";
import { VersionKey } from "./home/version";
import { t, useLang } from "./i18n";
import { reduced } from "./motion";
import { NodeBadge, useNodeByID } from "./nodebadge";
import { mayShell, termAhead } from "./tty/open";
import { agentName, AGENTS, Bars, cn, Logo, MENU_ITEM, MenuPortal, TerminalIcon } from "./ui";
import { usageAhead } from "./usage";

/** Shared data hook for the Home capsule and MobileCapsule so shell/guest/version/quota state is
 *  derived in one place. */
export function useHomeDock() {
  const full = useHostAccess();
  const me = useMe().data;
  const machines = useMachines();
  const shut = !!me && !full && machines.length === 0;
  const host = useApps().data?.apps.find((a) => a.host);
  const shell = host ? mayShell(host, me) : !!me?.shell;
  const sums = useHomeSums();
  const logs = useChangelog();
  const up = useUpdate().data;
  const version = versionShown(up?.current ?? sums?.version ?? logs[0]?.version ?? "");
  return { full, me, shut, shell, sums, logs, up, version, newer: adminBash(me) && !!up?.available };
}

export type QuotaEntry = { key: string; agent: Agent; provider?: string; node: string; wins: HomeWindow[] };

/** Keep each node + provider's windows together, local node first, then agent & provider order. */
export function quotaByAgent(wins: readonly HomeWindow[] | undefined): QuotaEntry[] {
  const by = new Map<string, QuotaEntry>();
  for (const w of wins ?? []) {
    const node = w.node ?? "";
    const key = `${node}\u0000${quotaAccountKey(w)}`;
    const group = by.get(key);
    if (!group) {
      by.set(key, { key, agent: w.agent, provider: w.provider, node, wins: [w] });
    } else {
      const idx = group.wins.findIndex((x) => x.group === w.group && (x.model ?? "") === (w.model ?? ""));
      if (idx < 0) group.wins.push(w);
      else if (w.percent > group.wins[idx]!.percent) group.wins[idx] = w;
    }
  }
  return [...by.values()].sort(
    (a, b) =>
      (a.node ? 1 : 0) - (b.node ? 1 : 0) ||
      a.node.localeCompare(b.node) ||
      AGENTS.indexOf(a.agent) - AGENTS.indexOf(b.agent) ||
      (a.provider ?? "").localeCompare(b.provider ?? ""),
  );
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

/** Picks the peak window per row (short-term row 0, long-term row 1) using main barRows selection. */
function agentQuotaWindows(ws: HomeWindow[]): [HomeWindow | null, HomeWindow | null] {
  const [r0, r1] = barRows(ws);
  const peak = (xs: readonly HomeWindow[] | undefined) =>
    xs?.length ? xs.reduce((a, b) => (b.percent > a.percent ? b : a)) : null;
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
  const nodeById = useNodeByID();
  const apps = useApps().data;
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
  const remoteNode = current?.node ? nodeById(current.node) : undefined;
  const localName = apps?.ownName || apps?.apps.find((a) => a.host)?.name || t("term.local");
  const hasNodes = groups.some((g) => !!g.node);
  const currentTitle = current
    ? [hasNodes ? (remoteNode?.name ?? localName) : "", providerName(current.provider) || agentName(current.agent)].filter(Boolean).join(" · ")
    : undefined;
  const items: Array<{ pct: number | null; limit?: HomeWindow["limit"] }> = current
    ? agentQuotaWindows(current.wins)
        .filter((w): w is HomeWindow => w !== null)
        .map((w) => ({ pct: Math.round(w.percent), limit: w.limit }))
    : compactQuotaBars(wins).map((pct) => ({ pct }));

  return (
    <span className="flex items-center gap-1.5">
      <span
        key={agentKey}
        data-quota-agent={current?.agent}
        data-quota-node={current?.node || undefined}
        title={currentTitle}
        className={cn(fade.current && "g-fade", "relative grid shrink-0 place-items-center")}
        style={{ width: small ? 16 : 18, height: small ? 16 : 18 }}
      >
        {current ? (
          <>
            <Logo agent={current.agent} size={small ? 15 : 17} />
            {remoteNode && <NodeBadge node={remoteNode} size={9} />}
          </>
        ) : (
          <Gauge size={small ? 16 : 18} strokeWidth={1.6} aria-hidden className="text-ink-2 transition-colors duration-(--dur-1) group-hover:text-ink" />
        )}
      </span>
      <span className="flex flex-col justify-center" style={{ width: small ? 20 : 26, gap: 3 }}>
        {items.map(({ pct, limit }, i) => (
          <span key={i} className="relative block h-[3px] w-full overflow-hidden rounded-full bg-fill-2">
            {pct !== null && (
              <>
                <span
                  className={cn("absolute inset-y-0 left-0 w-full origin-left rounded-full transition-transform duration-(--dur-3)", quotaTone(pct)[0])}
                  style={{ transform: `scaleX(${Math.min(100, Math.max(0, pct)) / 100})` }}
                />
                <QuotaLimitVeil limit={limit} percent={pct} />
              </>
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
  /** The open chat's file chooser (chat/composer.tsx): 选择文件 in the +. */
  onAttach?: () => void;
  pickable?: PickableGroups;
  onPickedChannel?: (id: string) => void;
  newGroupOpen?: boolean;
  onNewGroup?: () => void;
  onNewGroupAhead?: () => void;
  onSidebarMode?: () => void;
  searching?: boolean;
  searchState?: DockSearch;
  onSearch?: () => void;
  onSettings?: () => void;
  onSettingsAhead?: () => void;
};

export type MobileDockProps = DockExtras & {
  active?: DockActive;
  quota?: readonly HomeWindow[];
  /** The round key brings the sheet out; onShut in its place: it puts away what is out. */
  onList?: () => void;
  onShut?: () => void;
  /** In place of both: it folds the dock into itself (folded: a plain ≡) and spreads it again. */
  onFold?: () => void;
  folded?: boolean;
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

// Between keys at least, px: fewer than this fits, one goes on to the next page.
const MIN_GAP = 10;
const dockScroll = new Map<string, number>();

/** Horizontal snap-paginated rail for the portrait bottom dock (restored from home.tsx Pager):
 *  page one spreads evenly across the bar, those after it left-aligned with the same gap, or the
 *  less that lets all of theirs in (kumo, 2026-12-22: with page one's, the last page ran over),
 *  and a thin progress track along the foot tracks scroll position 1:1 with the finger. */
function DockPager({ items }: { items: PagerItem[] }) {
  const box = useRef<HTMLDivElement>(null);
  const [pages, setPages] = useState<number[][]>(() => [items.map((_, i) => i)]);
  const [gaps, setGaps] = useState<number[]>([8]);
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
      const even = out.map((pg) => Math.floor((room - pg.reduce((n, i) => n + ws[i]!, 0)) / (pg.length + 1)));
      const next = even.map((g) => Math.max(MIN_GAP, Math.min(even[0]!, g)));
      setGaps((was) => (was.join() === next.join() ? was : next));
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
        className="no-bar flex min-w-0 flex-1 touch-pan-x snap-x snap-mandatory overflow-x-auto overscroll-x-contain [mask-image:linear-gradient(to_right,transparent,#000_10px,#000_calc(100%-10px),transparent)]"
      >
        {shown.map((pg, p) => (
          <div key={p} data-dock-page={p} className="flex w-full shrink-0 snap-start items-center" style={{ gap: gaps[p] ?? gaps[0], paddingLeft: gaps[p] ?? gaps[0] }}>
            {pg.map((i) => (
              <span key={items[i]!.k} data-key={items[i]!.k} className="flex shrink-0 items-center [&>button]:before:hidden!">
                {items[i]!.el}
              </span>
            ))}
          </div>
        ))}
      </div>
      {shown.length > 1 && (
        <span aria-hidden data-dock-pager-track="" className="pointer-events-none absolute right-[calc(22px*var(--s))] bottom-1 left-2.5 h-0.5 rounded-full bg-[color-mix(in_srgb,var(--ink)_6%,transparent)]">
          <i ref={thumb} className="absolute inset-y-0 rounded-full bg-(--wave-a,var(--ink-4))" />
        </span>
      )}
    </div>
  );
}

/** The dock's round key: the composer's 菜单键's size and place (menukey.tsx), the edge round it as
 *  wide as over and under it. */
const ROUND = "g-press my-auto ml-2 grid size-8 shrink-0 place-items-center rounded-full outline-none focus-visible:ring-2 focus-visible:ring-ink/30 pointer-coarse:size-10";

/** Single-row permanent mobile bottom dock interior: the round key | [Settings] [+] [Inbox]
 *  [Terminal] [Quota] [Search] [Files] [Game] [Version]. */
export function MobileDockBar({
  active = null,
  quota,
  inbox,
  onAttach,
  pickable,
  onPickedChannel,
  onNewGroup,
  onNewGroupAhead,
  onSidebarMode,
  searching = false,
  onSearch,
  onSettings,
  onSettingsAhead,
  onList,
  onShut,
  onFold,
  folded = false,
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
  const recent = sidebarMode.use() === "recent";
  const mine = useOnlyMine();
  const overview = useSidebarOverview();
  const items: PagerItem[] = [];
  if (onSettings) {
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
  const plusBtn = useRef<HTMLButtonElement>(null);
  const [pickingChannel, setPickingChannel] = useState(false);
  const canNewChannel = !!pickable && pickable.count > 0;
  const plusActive = active === "newGroup" || pickingChannel;
  if (onNewGroup || canNewChannel || onAttach) {
    const openNewChannel = () => setPickingChannel(true);
    // One thing to do: the key does it; more, a menu of them.
    const makes = [
      ...(onAttach ? [{ icon: FileUp, label: t("composer.pick"), run: onAttach }] : []),
      ...(canNewChannel ? [{ icon: MessageSquarePlus, label: t("channel.new"), run: openNewChannel }] : []),
      ...(onNewGroup ? [{ icon: FolderPlus, label: t("group.new"), run: onNewGroup }] : []),
    ];
    const direct = plusActive ? (pickingChannel ? () => setPickingChannel(false) : onNewGroup) : makes.length === 1 ? makes[0]!.run : undefined;
    const label = makes.length > 1 ? t("nav.new") : makes[0]!.label;
    items.push({
      k: "new-group",
      el: direct ? (
        <button
          ref={plusBtn}
          type="button"
          data-dock-key="new-group"
          aria-label={label}
          aria-pressed={plusActive}
          title={label}
          onClick={direct}
          onPointerEnter={onNewGroupAhead}
          onPointerDown={onNewGroupAhead}
          onFocus={onNewGroupAhead}
          className={cn(DOCK_KEY, plusActive && "g-picked text-ink")}
        >
          <Plus size={18} strokeWidth={2} aria-hidden="true" />
        </button>
      ) : (
        <Menu.Root>
          <Menu.Trigger
            onPointerEnter={onNewGroupAhead}
            onPointerDown={onNewGroupAhead}
            onFocus={onNewGroupAhead}
            render={
              <button
                ref={plusBtn}
                type="button"
                data-dock-key="new-group"
                aria-label={label}
                aria-pressed={plusActive}
                title={label}
                className={cn(DOCK_KEY, "data-popup-open:g-picked data-popup-open:text-ink", plusActive && "g-picked text-ink")}
              />
            }
          >
            <Plus size={18} strokeWidth={2} aria-hidden="true" />
          </Menu.Trigger>
          <MenuPortal>
            <Menu.Positioner side="top" align="start" sideOffset={8} collisionPadding={8} className="z-60">
              <Menu.Popup className="g-unfold glass thick float min-w-40 rounded-lg p-1.5 text-ink outline-none">
                {makes.map(({ icon: Icon, label, run }) => (
                  <Menu.Item key={label} nativeButton render={<button type="button" />} className={cn(MENU_ITEM, "w-full text-left")} onClick={run}>
                    <Icon size={15} aria-hidden="true" className="shrink-0 text-ink-3" />
                    <span>{label}</span>
                  </Menu.Item>
                ))}
              </Menu.Popup>
            </Menu.Positioner>
          </MenuPortal>
        </Menu.Root>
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
  if (onSidebarMode && mine.can) {
    items.push({
      k: "only-mine",
      el: (
        <button
          type="button"
          data-dock-key="only-mine"
          aria-label={t("menu.onlyMine")}
          aria-pressed={mine.on}
          title={t("menu.onlyMine")}
          onClick={toggleMine}
          className={cn(DOCK_KEY, mine.on && "g-picked text-ink")}
        >
          <UserRound size={17} strokeWidth={1.8} aria-hidden="true" />
        </button>
      ),
    });
  }
  if (onSidebarMode) {
    items.push({
      k: "sidebar-overview",
      el: (
        <button
          type="button"
          data-dock-key="sidebar-overview"
          aria-label={t(overview ? "sidebar.overviewExit" : "sidebar.overview")}
          aria-pressed={overview}
          title={t(overview ? "sidebar.overviewExit" : "sidebar.overview")}
          onClick={toggleSidebarOverview}
          className={cn(DOCK_KEY, overview && "g-picked text-ink")}
        >
          <Layers size={17} strokeWidth={1.8} aria-hidden="true" />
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
  if (onSidebarMode) {
    items.push({
      k: "sidebar-mode",
      // Page one's right end always, however narrow the phone: the quota goes on to the next page
      // before it does (kumo, 2026-12-23).
      last: true,
      el: (
        <button
          type="button"
          data-dock-key="sidebar-mode"
          aria-label={t(recent ? "menu.viewGroups" : "menu.viewRecent")}
          aria-pressed={recent}
          title={t(recent ? "menu.viewGroups" : "menu.viewRecent")}
          onClick={onSidebarMode}
          className={cn(DOCK_KEY, recent && "g-picked text-ink")}
        >
          {recent ? <Clock size={17} strokeWidth={1.8} aria-hidden="true" /> : <FolderTree size={17} strokeWidth={1.8} aria-hidden="true" />}
        </button>
      ),
    });
  }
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

  const round = onFold ?? onShut ?? onList;
  const [key, name, icon] = onFold
    ? (["fold", folded ? "nav.dockOut" : "nav.dockIn", folded ? <Bars size={18} /> : <ChevronLeft size={20} />] as const)
    : onShut
      ? (["shut", "nav.sheetDown", <ChevronDown size={20} />] as const)
      : (["sheet", "nav.sidebar", <Bars size={18} />] as const);

  return (
    <div ref={waveTint} data-mobile-dock="" className="flex min-w-0 flex-1 items-stretch">
      {round && (
        <button type="button" data-dock-key={key} aria-label={t(name)} aria-expanded={onFold ? !folded : undefined} title={t(name)} onClick={round} className={cn(ROUND, folded ? "text-ink-2 hover:text-ink" : "g-tint-grad")}>
          {icon}
        </button>
      )}
      <div className="flex min-w-0 flex-1 overflow-hidden rounded-r-[inherit]">
        <div inert={folded} className="dock-keys flex min-w-0 flex-1">
          <DockPager items={items} />
        </div>
      </div>
      {canNewChannel && (
        <Popover.Root open={pickingChannel} onOpenChange={setPickingChannel}>
          <NewChannelPop
            anchor={plusBtn.current}
            side="top"
            align="start"
            positionerClassName="z-60"
            groups={pickable}
            done={() => setPickingChannel(false)}
            opened={(id) => {
              setPickingChannel(false);
              (onPickedChannel ?? openChat)(id);
            }}
          />
        </Popover.Root>
      )}
    </div>
  );
}
