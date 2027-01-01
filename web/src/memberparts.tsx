// A member's card and its parts, drawn from what they are given: the members' pages (members.tsx)
// and the desktop app's 权限配置 (appwin/roster.tsx), each giving its own words (memberKit).
import { Popover } from "@base-ui/react/popover";
import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react";
import { Check, ChevronDown, ChevronRight, Link2, LoaderCircle, ShieldCheck, Users } from "lucide-react";
import type { Agent, MachineMember } from "./api/types.gen";
import { GroupChip } from "./groupchip";
import type { Shown } from "./guest";
import { KIND_HUES } from "./hues";
import type { t as Say } from "./i18n";
import { PickList, PickPop, PickRow, type PickItem } from "./pickpop";
import { Unfold } from "./rows";
import { colorVar } from "./tagcolor";
import { agentName, cn, Logo, Switch, useSure } from "./ui";

/** What the one drawing them has of its own: its words, a group's mark. The desktop app's bundle
 *  has none of the web app's (scripts/finish-app-build.mjs). */
let kit: { say: typeof Say; mark: (g: Shown) => ReactNode };
export const memberKit = (k: typeof kit) => void (kit = k);
const t: typeof Say = (key, vars) => kit.say(key, vars);

export const ALL = "*";

/** A member's row as the page edits it (api.MachineGrant with its Harness). */
export type Row = { admin: boolean; all: boolean; guilds: number[]; harness: string[]; shareLink: boolean };

export const rowOf = (m?: MachineMember): Row | undefined =>
  m && { admin: m.admin, all: !!m.all, guilds: m.guilds ?? [], harness: m.harness ?? [], shareLink: !!m.shareLink };

/** Master has every right; a login with no host row has every Harness and no group (perms.go hostDefault). */
const MASTER: Row = { admin: true, all: true, guilds: [], harness: [ALL], shareLink: true };
export const HOST_DEFAULT: Row = { admin: false, all: false, guilds: [], harness: [ALL], shareLink: false };
export const EMPTY_LINK_DEFAULT: Row = { admin: false, all: false, guilds: [], harness: [], shareLink: false };

const uses = (h: string[], k: string) => h.includes(ALL) || h.includes(k);

/** person: a login here; peer: one of a linked Iridium, with 默认 on its card where it has no row. */
export type Kind = "person" | "peer" | "actor";

export const HUES = ["var(--tag-blue)", "var(--tag-purple)", "var(--tag-orange)", "var(--tag-green)", "var(--tag-red)", "var(--tag-yellow)"];

/** 已绑定 N: the accounts of one person, one colour a set. */
export function BoundTag({ n, hue, onClick }: { n: number; hue: number; onClick?: () => void }) {
  const color = HUES[hue % HUES.length]!;
  const cls = "flex h-5 shrink-0 items-center gap-1 rounded-full pr-2 pl-1.5 text-[11px] font-medium";
  const style = { color, background: `color-mix(in oklch, ${color} 11%, transparent)`, boxShadow: `inset 0 0 0 0.5px color-mix(in oklch, ${color} 38%, transparent)` };
  const body = (
    <>
      <Link2 size={11} strokeWidth={2.4} />
      {t("members.bound", { n })}
    </>
  );
  if (!onClick) {
    return (
      <span className={cls} style={style}>
        {body}
      </span>
    );
  }
  return (
    <button
      type="button"
      onClick={(e) => {
        e.stopPropagation();
        onClick();
      }}
      className={cn("g-press cursor-pointer", cls)}
      style={style}
    >
      {body}
    </button>
  );
}

/** The Master's crown: gold, its points round (kumo #752). */
function Crown() {
  const id = useId();
  return (
    <svg viewBox="0 0 20 15" width={18} height={13} aria-hidden className="pointer-events-none absolute -top-[7px] left-1/2 -translate-x-1/2 -rotate-[9deg] drop-shadow-[0_1px_1px_oklch(0.45_0.08_75/0.35)]">
      <defs>
        <linearGradient id={id} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="oklch(0.92 0.11 90)" />
          <stop offset=".55" stopColor="oklch(0.83 0.14 80)" />
          <stop offset="1" stopColor="oklch(0.72 0.13 70)" />
        </linearGradient>
      </defs>
      <g fill={`url(#${id})`} stroke="oklch(0.62 0.11 75)" strokeWidth=".55" strokeLinejoin="round">
        <path d="M3.2 6.2 6.9 9 10 4.6 13.1 9l3.7-2.8-1.2 6.1a1.1 1.1 0 0 1-1.1.9H5.5a1.1 1.1 0 0 1-1.1-.9Z" />
        <circle cx="3" cy="5.4" r="1.45" />
        <circle cx="10" cy="3.3" r="1.6" />
        <circle cx="17" cy="5.4" r="1.45" />
      </g>
      <path d="M5.3 12h9.4" stroke="oklch(1 0 0/.55)" strokeWidth=".7" strokeLinecap="round" />
    </svg>
  );
}

/** A member's face: the Master's crowned, 管理员 a small shield at its lower right. */
function Face({ face, master, admin }: { face: ReactNode; master?: boolean; admin?: boolean }) {
  return (
    <span className="relative grid shrink-0 place-items-center">
      {face}
      {master ? (
        <Crown />
      ) : (
        admin && (
          <span className="absolute -right-[3px] -bottom-[2px] grid size-[15px] place-items-center rounded-full bg-ink text-paper shadow-[0_0_0_1.5px_var(--paper)]" aria-label={t("members.adminTag")}>
            <ShieldCheck size={9} strokeWidth={2.8} />
          </span>
        )
      )}
    </span>
  );
}

/** A chip of a kind: its mark, its name; not picked, the mark grey (waking on hover). */
export function KindChip({
  kind,
  on,
  onClick,
  disabled,
  title,
}: {
  kind: string;
  on: boolean;
  onClick?: () => void;
  disabled?: boolean;
  title?: string;
}) {
  return (
    <GroupChip
      on={on}
      hue={kind === ALL ? "var(--tag-blue)" : KIND_HUES[kind]}
      {...(onClick ? { onClick } : {})}
      {...(disabled ? { disabled } : {})}
      {...(title ? { title } : {})}
      face={kind === ALL ? undefined : <Logo agent={kind as Agent} size={14} />}
      name={kind === ALL ? t("members.all") : agentName(kind as Agent)}
    />
  );
}

/** The chips of a list with 全部: kinds or groups. */
export function Chips<T extends string | number>({ label, options, all, picked, set, chip }: { label: string; options: T[]; all: boolean; picked: T[]; set?: (all: boolean, picked: T[]) => void; chip: (x: T | typeof ALL, on: boolean, onClick?: () => void) => ReactNode }) {
  const every = all || (options.length > 0 && options.every((x) => picked.includes(x)));
  const toggle = (x: T) => set?.(false, every ? options.filter((y) => y !== x) : picked.includes(x) ? picked.filter((y) => y !== x) : [...picked, x]);
  return (
    <div role="group" aria-label={label} className="flex flex-wrap gap-1.5">
      {chip(ALL, every, set && (() => set(!every, [])))}
      {options.map((x) => chip(x, every || picked.includes(x), set && (() => toggle(x))))}
    </div>
  );
}

export function Part({ title, aside, children }: { title: string; aside?: ReactNode; children: ReactNode }) {
  return (
    <div className="pt-2">
      <div className="mb-1.5 flex items-center justify-between gap-2 text-[11px] leading-4 font-medium tracking-[0.02em] text-ink-3">
        <span>{title}</span>
        {aside}
      </div>
      {children}
    </div>
  );
}

export function SwitchLine({ icon, label, on, set }: { icon: ReactNode; label: string; on: boolean; set?: (on: boolean) => void }) {
  return (
    <div className="flex h-9 items-center gap-2.5">
      <span className="grid w-4 place-items-center text-ink-3">{icon}</span>
      <span className="min-w-0 flex-1 truncate text-sm">{label}</span>
      <Switch label={label} on={on} onChange={(v) => set?.(v)} disabled={!set} />
    </div>
  );
}

/** What a card says folded: 管理员, the kinds' marks, its groups; 默认 where it has no row. */
export function Summary({
  row,
  kinds,
  groups,
  deflt,
  lead,
  showAdmin,
}: {
  row: Row;
  kinds: string[];
  groups: number | readonly (number | { id: number })[];
  deflt?: boolean;
  lead?: ReactNode;
  showAdmin?: boolean;
}) {
  const used = row.harness.includes(ALL) ? kinds : kinds.filter((k) => row.harness.includes(k));
  const parts: ReactNode[] = [];
  if (lead) parts.push(lead);
  else if (showAdmin && row.admin) parts.push(t("members.adminTag"));
  parts.push(
    used.length ? (
      <span className="flex items-center gap-[3px]">
        {used.map((k) => (
          <Logo key={k} agent={k as Agent} size={13} />
        ))}
      </span>
    ) : (
      t("members.noHarness")
    ),
  );
  let gCount: number;
  let everyG = row.all;
  if (typeof groups === "number") {
    gCount = groups > 0 ? Math.min(row.guilds.length, groups) : row.guilds.length;
  } else {
    const ids = groups.map((g) => (typeof g === "number" ? g : g.id));
    gCount = ids.length > 0 ? ids.filter((id) => row.guilds.includes(id)).length : row.guilds.length;
    everyG = everyG || (ids.length > 0 && gCount === ids.length);
  }
  parts.push(everyG ? t("members.allGroups") : gCount > 0 ? t("members.groupCount", { n: gCount }) : t("members.noGroups"));
  if (deflt) parts.push(t("members.default"));
  return (
    <span className="no-bar flex h-[18px] items-center gap-2 overflow-x-auto text-[11.5px] whitespace-nowrap text-ink-3">
      {parts.map((p, i) => (
        <span key={i} className="flex shrink-0 items-center">
          {p}
        </span>
      ))}
    </span>
  );
}

/** A card that folds open where its head is pressed (collapsed by default). busy: what is in it is
 *  being read, a ring in the arrow's place. bare: nothing in it, no arrow. Either way its owner
 *  keeps it shut. */
export function FoldCard({
  who,
  head,
  aside,
  children,
  defaultOpen = false,
  open: controlledOpen,
  onOpenChange,
  ariaLabel,
  faint,
  busy,
  bare,
  bodyClass,
  extra,
}: {
  who?: string;
  head: ReactNode;
  /** Interactive controls kept beside the toggle header rather than nested inside role="button". */
  aside?: ReactNode;
  children: ReactNode;
  defaultOpen?: boolean;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  ariaLabel?: string;
  faint?: boolean;
  busy?: boolean;
  bare?: boolean;
  bodyClass?: string;
  extra?: Record<string, unknown>;
}) {
  const [uncontrolled, setUncontrolled] = useState(defaultOpen);
  const open = controlledOpen !== undefined ? controlledOpen : uncontrolled;
  const [shown, setShown] = useState(open);
  if (open && !shown) setShown(true);
  const toggle = () => {
    const next = !open;
    if (controlledOpen === undefined) setUncontrolled(next);
    onOpenChange?.(next);
  };
  const inertHead = bare && !busy;
  return (
    <div data-member={who} aria-label={ariaLabel} className={cn("rounded-xl transition-[background-color,box-shadow,opacity] duration-(--dur-2)", !inertHead && "hover:g-picked", open && "g-picked", faint && "opacity-60")} {...extra}>
      <div className="relative flex min-h-[52px] items-center gap-2.5 px-2.5 py-[7px] select-none">
        {inertHead ? (
          <div className="flex min-w-0 flex-1 items-center gap-2.5">{head}</div>
        ) : (
          <div
            role="button"
            tabIndex={0}
            aria-expanded={open}
            aria-busy={busy || undefined}
            onClick={toggle}
            onKeyDown={(e) => (e.key === "Enter" || e.key === " ") && (e.preventDefault(), toggle())}
            className="flex min-w-0 flex-1 cursor-pointer items-center gap-2.5 rounded-xl after:absolute after:inset-0 after:rounded-xl focus-visible:outline-none focus-visible:after:outline-2 focus-visible:after:-outline-offset-2 focus-visible:after:outline-ink/25"
          >
            {head}
          </div>
        )}
        {aside && <div className="relative z-10 flex shrink-0 items-center">{aside}</div>}
        {busy ? (
          <LoaderCircle size={14} aria-hidden className="pointer-events-none shrink-0 animate-spin text-ink-3" />
        ) : bare ? (
          <span className="w-3.5 shrink-0" />
        ) : (
          <svg viewBox="0 0 24 24" width={14} height={14} fill="none" stroke="currentColor" strokeWidth={2} strokeLinecap="round" strokeLinejoin="round" aria-hidden className={cn("pointer-events-none shrink-0 text-ink-4 transition-transform duration-(--dur-2)", open && "rotate-z-90")}>
            <path d="m9 6 6 6-6 6" />
          </svg>
        )}
      </div>
      <div
        onTransitionEnd={(e) => e.target === e.currentTarget && !open && setShown(false)}
        className={cn("grid transition-[grid-template-rows] duration-(--dur-2)", open ? "grid-rows-[1fr]" : "grid-rows-[0fr]")}
        inert={!open || undefined}
      >
        {/* Horizontal bleed and top room keep inner g-picked hairlines, shadows, flash rings, and crowns unclipped (same pattern as Unfold in rows.tsx). */}
        <div className="-mx-2 min-h-0 overflow-hidden px-2">
          {shown && <div className={cn("pt-1", bodyClass ?? "pr-3 pb-3 pl-[52px]", "transition-opacity duration-(--dur-2)", open ? "opacity-100" : "opacity-0")}>{children}</div>}
        </div>
      </div>
    </div>
  );
}

/** 恢复默认: a row of its own given up for 默认配置. */
export function ResetKey({ onClick }: { onClick: () => void }) {
  return (
    <button type="button" onClick={onClick} className="g-press h-7 rounded-full px-3 text-xs text-ink-2 shadow-[inset_0_0_0_1px_var(--edge)] hover:text-ink">
      {t("members.reset")}
    </button>
  );
}

/** 默认配置 of a Link (docs/access.md "默认配置"): what each of its logins with no row of its own
 *  has, over the members' cards; Harness and groups, never 管理员. */
export function DefaultCard({ who, row, kinds, groups, write }: { who: string; row: Row; kinds: string[]; groups: Shown[]; write?: (next: Row) => void }) {
  return (
    <MemberCard
      who={who}
      kind="actor"
      face={
        <span className="g-disc grid size-8 place-items-center rounded-full text-ink-2">
          <Users size={16} aria-hidden />
        </span>
      }
      name={t("members.defaultAccess")}
      row={row}
      deflt={EMPTY_LINK_DEFAULT}
      kinds={kinds}
      groups={groups}
      {...(write ? { write } : {})}
    />
  );
}

/** One member's card. */
export function MemberCard({
  who,
  face,
  name,
  kind,
  master,
  row,
  deflt,
  kinds,
  groups,
  write,
  reset,
  lead,
  detail,
  detailLabel,
  onRemove,
  issue,
  own,
  tag,
  bound,
  first,
  summary,
  admin,
  noRights,
  extra,
}: {
  who: string;
  face: ReactNode;
  name: ReactNode;
  kind: Kind;
  master?: boolean;
  row: Row | undefined;
  /** What it has with no row: on a Link, 默认配置's. */
  deflt: Row;
  kinds: string[];
  groups: Shown[];
  write?: (next: Row) => void;
  /** Its row given up for deflt. */
  reset?: () => void;
  lead?: ReactNode;
  detail?: () => void;
  detailLabel?: string;
  onRemove?: () => void;
  issue?: { run: () => void; shown?: ReactNode };
  own?: ReactNode;
  /** At the head's right: 已绑定. */
  tag?: ReactNode;
  /** Under its rights: the accounts bound. */
  bound?: ReactNode;
  /** Under local rights: cross-node peer rights for this member. */
  extra?: ReactNode;
  /** Over its rights: what it has of another machine (the desktop app's 电脑). */
  first?: ReactNode;
  /** The line folded, for one with more to say than its row. */
  summary?: ReactNode;
  /** The shield, where its row does not say it. */
  admin?: boolean;
  /** Whether this machine has no row for it now (first alone), where that changes. */
  noRights?: boolean;
}) {
  const shown = master ? MASTER : (row ?? deflt);
  const set = master ? undefined : write;
  const put = (p: Partial<Row>) => set?.({ ...shown, ...p });
  const groupIds = groups.map((g) => g.id);
  const sureRemove = useSure(() => onRemove?.());
  const rights = <Rights kind={kind} row={shown} put={set && put} kinds={kinds} groups={groups} groupIds={groupIds} />;
  return (
    <FoldCard
      who={who}
      aside={tag}
      head={
        <>
          <Face face={face} master={!!master} admin={!master && (admin ?? shown.admin) && kind !== "actor"} />
          <span className="flex min-w-0 flex-1 flex-col">
            <span className="flex min-w-0 items-center gap-1.5">
              <span className="truncate text-sm leading-5">{name}</span>
            </span>
            {summary ?? <Summary row={shown} kinds={kinds} groups={groupIds} deflt={!master && !row && kind === "peer"} lead={lead} showAdmin={!master} />}
          </span>
        </>
      }
    >
      {first}
      {noRights === undefined ? rights : <Unfold open={!noRights}>{rights}</Unfold>}
      {extra}
      {bound}
      {own && (
        <>
          <div className="mt-2.5 h-px bg-edge" />
          <div data-own-login="" className="-mx-2.5 flex flex-col pt-1.5">{own}</div>
        </>
      )}
      {reset && (
        <Unfold open={!!row}>
          <div className="mt-2.5 flex">
            <ResetKey onClick={reset} />
          </div>
        </Unfold>
      )}
      {(detail || onRemove || issue) && (
        <div className="mt-2.5 flex items-center justify-between gap-1.5">
          <div className="flex gap-1.5">
            {issue && (
              <button type="button" onClick={issue.run} className="g-press h-7 rounded-full px-3 text-xs text-ink-2 shadow-[inset_0_0_0_1px_var(--edge)] hover:text-ink">
                {t("devices.issue")}
              </button>
            )}
            {detail && (
              <button type="button" onClick={detail} className="g-press flex h-7 items-center gap-0.5 rounded-full pr-2 pl-3 text-xs text-ink-2 shadow-[inset_0_0_0_1px_var(--edge)] hover:text-ink">
                {detailLabel ?? t("members.detail")}
                <ChevronRight size={13} />
              </button>
            )}
          </div>
          {onRemove && (
            <button type="button" onClick={sureRemove.press} onBlur={sureRemove.disarm} className={cn("g-press h-7 rounded-md px-2.5 text-xs text-err hover:bg-err/10", sureRemove.armed && "g-picked font-medium")}>
              {sureRemove.armed ? t("term.revokeSure") : t("apps.removeLogin")}
            </button>
          )}
        </div>
      )}
      {issue?.shown}
    </FoldCard>
  );
}

type StripOption = {
  key: string;
  label: string;
  face?: ReactNode;
  on: boolean;
  onToggle?: () => void;
};

/** Same left check column as GrantPicker (guest.tsx). */
const pickCheck = (on: boolean) => <span className="grid size-3.5 shrink-0 place-items-center text-ink">{on && <Check size={14} />}</span>;

/** Single-line horizontally scrollable chip strip (both horizontal and vertical mouse wheel scroll
 *  horizontally) with a pinned right-side PickPop/PickList multi-select dropdown (kumo #238, #240). */
function ChipStrip({
  label,
  search,
  all,
  onToggleAll,
  options,
  children,
}: {
  label: string;
  search: string;
  all: boolean;
  onToggleAll?: () => void;
  options: StripOption[];
  children: ReactNode;
}) {
  const trackRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const [fadeEnd, setFadeEnd] = useState(false);
  const pickItems = useMemo<PickItem<StripOption>[]>(
    () => options.map((o) => ({ key: o.key, find: o.label, it: o })),
    [options],
  );

  useEffect(() => {
    const el = trackRef.current;
    if (!el) return;
    const syncFade = () => setFadeEnd(el.scrollWidth - el.clientWidth - el.scrollLeft > 2);
    syncFade();
    const onWheel = (e: WheelEvent) => {
      if (el.scrollWidth <= el.clientWidth) return;
      if (Math.abs(e.deltaY) > Math.abs(e.deltaX) && e.deltaY !== 0) {
        const atStart = el.scrollLeft <= 0 && e.deltaY < 0;
        const atEnd = el.scrollLeft + el.clientWidth >= el.scrollWidth - 1 && e.deltaY > 0;
        if (!atStart && !atEnd) {
          e.preventDefault();
          el.scrollLeft += e.deltaY;
        }
      }
    };
    el.addEventListener("wheel", onWheel, { passive: false });
    el.addEventListener("scroll", syncFade, { passive: true });
    let ro: ResizeObserver | undefined;
    if (typeof ResizeObserver !== "undefined") {
      ro = new ResizeObserver(syncFade);
      ro.observe(el);
    }
    return () => {
      el.removeEventListener("wheel", onWheel);
      el.removeEventListener("scroll", syncFade);
      ro?.disconnect();
    };
  }, [options.length]);

  const fadeMask = fadeEnd
    ? {
        WebkitMaskImage: "linear-gradient(to right, #000 calc(100% - 18px), transparent)",
        maskImage: "linear-gradient(to right, #000 calc(100% - 18px), transparent)",
      }
    : undefined;

  return (
    <div className="flex min-w-0 items-center gap-1.5">
      <div
        ref={trackRef}
        role="group"
        aria-label={label}
        style={fadeMask}
        className="no-bar flex min-w-0 flex-1 flex-nowrap items-center gap-1.5 overflow-x-auto py-0.5 [&>*]:shrink-0"
      >
        {children}
      </div>
      {options.length > 0 && (
        <Popover.Root open={open} onOpenChange={setOpen}>
          <Popover.Trigger
            render={
              <button
                ref={triggerRef}
                type="button"
                aria-label={`${label} ${t("top.more")}`}
                className="g-press g-tag relative grid size-7 shrink-0 place-items-center rounded-md text-ink-2 hover:text-ink data-popup-open:g-picked-row pointer-coarse:size-8"
              >
                <ChevronDown size={14} aria-hidden />
              </button>
            }
          />
          <PickPop anchor={triggerRef.current} align="end">
            <PickList
              label={label}
              search={search}
              clearLabel={t("nav.close")}
              emptyLabel={t("managed.noMatch")}
              items={pickItems}
              lead={
                <PickRow role="checkbox" aria-checked={all} disabled={!onToggleAll} onPick={() => onToggleAll?.()}>
                  {pickCheck(all)}
                  <span className="min-w-0 flex-1 truncate font-medium">{t("members.all")}</span>
                </PickRow>
              }
            >
              {(o) => (
                <PickRow key={o.key} role="checkbox" aria-checked={o.on} disabled={!o.onToggle} onPick={() => o.onToggle?.()}>
                  {pickCheck(o.on)}
                  {o.face}
                  <span className="min-w-0 flex-1 truncate">{o.label}</span>
                </PickRow>
              )}
            </PickList>
          </PickPop>
        </Popover.Root>
      )}
    </div>
  );
}

/** A row's rights: 设为管理员 switch (ShareLink merged into admin, kumo #975/#994), then single-row
 *  scrollable Harness and groups strips with right-side multi-select dropdowns (kumo #238). */
export function Rights({
  kind,
  row,
  put,
  kinds,
  groups,
  groupIds,
}: {
  kind: Kind;
  row: Row;
  put?: (p: Partial<Row>) => void;
  kinds: string[];
  groups: Shown[];
  groupIds: number[];
}) {
  const everyH = kinds.length > 0 && (row.harness.includes(ALL) || kinds.every((k) => uses(row.harness, k)));
  const everyG = groupIds.length > 0 && (row.all || groupIds.every((id) => row.guilds.includes(id)));

  const toggleAllHarness = () => {
    if (!put) return;
    put({ harness: everyH ? [] : [ALL] });
  };
  const toggleHarness = (k: string) => {
    if (!put) return;
    put({ harness: everyH ? kinds.filter((x) => x !== k) : row.harness.includes(k) ? row.harness.filter((x) => x !== k) : [...row.harness, k] });
  };
  const toggleAllGroups = () => {
    if (!put) return;
    put({ all: !everyG, guilds: [] });
  };
  const toggleGroup = (id: number) => {
    if (!put) return;
    put({ all: false, guilds: everyG ? groupIds.filter((x) => x !== id) : row.guilds.includes(id) ? row.guilds.filter((x) => x !== id) : [...row.guilds, id] });
  };

  const harnessOpts: StripOption[] = kinds.map((k) => ({
    key: k,
    label: agentName(k as Agent),
    face: <Logo agent={k as Agent} size={14} />,
    on: row.harness.includes(ALL) || row.harness.includes(k),
    ...(put ? { onToggle: () => toggleHarness(k) } : {}),
  }));
  const groupOpts: StripOption[] = groups.map((w) => ({
    key: String(w.id),
    label: w.name,
    face: kit.mark(w),
    on: row.all || row.guilds.includes(w.id),
    ...(put ? { onToggle: () => toggleGroup(w.id) } : {}),
  }));

  return (
    <>
      {kind !== "actor" && <SwitchLine icon={<ShieldCheck size={15} />} label={t("members.manage")} on={row.admin} {...(put ? { set: (admin: boolean) => put({ admin }) } : {})} />}
      {kind !== "actor" && <div className="mt-1.5 h-px bg-edge" />}
      <Part title="Harness">
        <ChipStrip label="Harness" search={t("members.search")} all={everyH} {...(put ? { onToggleAll: toggleAllHarness } : {})} options={harnessOpts}>
          <KindChip kind={ALL} on={everyH} {...(put ? { onClick: toggleAllHarness } : { disabled: true })} />
          {kinds.map((k) => {
            const on = row.harness.includes(ALL) || row.harness.includes(k);
            return <KindChip key={k} kind={k} on={on} {...(put ? { onClick: () => toggleHarness(k) } : { disabled: true })} />;
          })}
        </ChipStrip>
      </Part>
      <Part title={t("members.groups")}>
        <ChipStrip label={t("members.groups")} search={t("group.search")} all={everyG} {...(put ? { onToggleAll: toggleAllGroups } : {})} options={groupOpts}>
          <GroupChip on={everyG} name={t("members.all")} {...(put ? { onClick: toggleAllGroups } : { disabled: true })} />
          {groups.map((w) => {
            const on = row.all || row.guilds.includes(w.id);
            return <GroupChip key={w.id} on={on} face={kit.mark(w)} {...(w.color ? { hue: colorVar(w.color) } : {})} name={w.name} {...(put ? { onClick: () => toggleGroup(w.id) } : { disabled: true })} />;
          })}
        </ChipStrip>
      </Part>
    </>
  );
}

