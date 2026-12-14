// What an agent did after a message of its own, as one line under its words (docs/next/ui.md §3
// "在干活"; a message of kind "work", no words, is this line alone). One line high whatever it says:
// where the agent works when that is not the channel's folder, then while it runs its step and the
// call, the stop key at the right; done, how many steps and how long. What older messages say they
// did before them (<iridium:activity>) is the same line. Pressed, the steps open under it in place,
// one a row, read from the agent's own record over the lines the work spans; a step pressed, its
// card (input, output, diff) from that row. Which lines are open is kept in this browser.
import { Popover } from "@base-ui/react/popover";
import { ChevronRight, FoldVertical, Image as ImageIcon, Plug } from "lucide-react";
import { useEffect, useMemo, useRef, useState, useSyncExternalStore, type ButtonHTMLAttributes, type CSSProperties, type MouseEvent, type ReactNode, type RefObject } from "react";
import type { Block, SessionState } from "../api/types.gen";
import { useHostAccess } from "../data";
import { motion } from "../motion";
import { ahead, useAhead } from "../prefetch";
import { toast } from "../toast";
import { heldStep, readStep, waitOpen } from "./recordopen";
import { CAN_ALL, type Can } from "../who";
import { useCarriedPick, useListRow } from "../store";
import { t, useLang } from "../i18n";
import { cn, keep, kept, PopSurface, useEver } from "../ui";
import { useAway, Where } from "./away";
import type { AwayPlace } from "./awayof";
import type { Did, Work } from "./channel/lib";
import { rememberedWorkRows, rememberWorkRows } from "./channel/rowheights";
import { cmdOfCall, isShell, type Cmd } from "./cmd";
import { bgLaunch, diffSum, foldLine, kindOf, runCmds, type Step } from "./fold";
import { StopKey } from "./live";
import { Pictures } from "./pictures";
import { DiffStat, KindIcon, lasted, overIt, overRow, ROW, STEP_POP, STEP_POP_MAX, StepCard, StepLine, ThinkingLine, tok, took, tookOf, type Over } from "./said";
export { overRow, STEP_POP, type Over };
import { allStepsOf, readSteps, spanBlocks, spanBrief, spanSub, spanWhole, stepsOf } from "./spans";
import { expandDown } from "./stick";

export { allStepsOf, readSteps, stepsOf };

/** Reveal transition duration scaled by row count: short lists stay at --move (220ms),
 *  while very long tool lists open and close at a readable pace (capped at 600ms). */
export function revealDuration(rows: number, base = 220): number {
  if (rows <= 6) return base;
  return Math.min(600, Math.round(base + 48 * (Math.sqrt(rows) - Math.sqrt(6))));
}

/** A compaction as one of the line's steps (kumo, 2026-11-26: a tool's row with its icon, each
 *  agent's own, not a rule across the channel): going on, the seconds so far, counted from when it
 *  began; done, the context before and after it. Several done are one step: the context before
 *  the first and after the last, and how many (else a long run's line is all compactions). */
function Compact({ since, done }: { since?: number; done?: Block[] }) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (done) return;
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [!!done]);
  const first = done?.[0]?.compact;
  const last = done?.at(-1)?.compact;
  const n = done?.length ?? 0;
  const ms = done?.reduce((a, b) => a + (b.compact?.ms ?? 0), 0) ?? 0;
  const span = first?.before ? (last?.after ? `${tok(first.before)} → ${tok(last.after)}` : tok(first.before)) : "";
  const says = done ? [span, n > 1 ? `×${n}` : ""].filter(Boolean).join(" ") : since && now - since >= 3000 ? took(now - since) : "";
  const label = t(done ? (done.every((b) => b.compact?.auto) ? "sys.compactAuto" : "sys.compact") : "sys.compacting");
  return (
    <span role={done ? undefined : "status"} title={done ? [label, ms ? took(ms) : ""].filter(Boolean).join(" · ") : undefined} className="g-fade flex shrink-0 items-center gap-1.5 whitespace-nowrap">
      <FoldVertical size={14} aria-hidden className={cn("shrink-0", done ? "text-ink-3" : "animate-pulse text-(--compact)")} />
      {!done && <span className="text-ink-2">{label}</span>}
      {says && <span className="text-xs tabular-nums">{says}</span>}
    </span>
  );
}

/** What a line's steps are narrowed to: the calls by one name ("": thinking), of one sort of
 *  shell command where its icons are apart, the failed ones apart too. */
export type Only = { name: string; cmd?: Cmd; failed?: boolean; sorted?: boolean };
const sameOnly = (a: Only | null, b: Only | null) => !!a && !!b && a.name === b.name && a.cmd === b.cmd && a.failed === b.failed && a.sorted === b.sorted;
const isOnly = (s: Step, o: Only | null) => !o || (o.name === "" ? s.kind === "thinking" : s.kind === "tool" && s.name === o.name && (!o.sorted || (cmdOfCall(s) === o.cmd && !!s.result?.error === !!o.failed)));

const useSpan = (session: string | null, from: number | undefined): Block[] | undefined => useSyncExternalStore(spanSub, () => (from === undefined || !session ? undefined : spanBlocks(session, from)));
const useSpanWhole = (session: string | null, from: number | undefined, to?: number): boolean => useSyncExternalStore(spanSub, () => (from === undefined || !session ? false : spanWhole(session, from, to)));

// --- which lines are open, kept in this browser ---

const OPEN_KEY = "work-open";
const OPEN_KEEP = 300;
let opens: string[] | undefined;
const openSubs = new Set<() => void>();
const openList = () => {
  if (!opens) {
    try {
      const v = JSON.parse(kept(OPEN_KEY) ?? "[]");
      opens = Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : [];
    } catch {
      opens = [];
    }
  }
  return opens;
};
/** Whether the line of message n of channel is open. */
export const isOpen = (channel: string, n: number) => openList().includes(`${channel} ${n}`);
function setOpen(channel: string, n: number, open: boolean) {
  const k = `${channel} ${n}`;
  const rest = openList().filter((x) => x !== k);
  opens = open ? [...rest, k].slice(-OPEN_KEEP) : rest;
  keep(OPEN_KEY, JSON.stringify(opens));
  for (const f of openSubs) f();
}
const openSub = (f: () => void) => (openSubs.add(f), () => void openSubs.delete(f));
const useOpen = (channel: string, n: number) => useSyncExternalStore(openSub, () => isOpen(channel, n));

// --- the line ---

/** How long, in words: 12 秒, 3 分 5 秒. */
const tookWords = (ms: number) => {
  const s = Math.max(1, Math.round(ms / 1000));
  if (s < 60) return t("work.sec", { s });
  const m = Math.floor(s / 60);
  if (m < 60) return t("work.min", { m, s: s % 60 });
  return t("work.hour", { h: Math.floor(m / 60), m: m % 60 });
};

/** How long since since (ms), told again each second. */
export function Elapsed({ since }: { since: number }) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(id);
  }, []);
  return <span className="ml-auto shrink-0 pl-2 text-xs text-ink-4 tabular-nums">{tookWords(Math.max(0, now - since))}</span>;
}

/** What is told of what an agent thought, as the server tells it on a channel's work
 *  (internal/satori/live.go thoughtLine): its last paragraph that has words, on one line, from its
 *  start, cut at THOUGHT_MAX. */
const THOUGHT_MAX = 160;
export function thoughtLine(text: string): string {
  const paras = text.trim().split("\n\n");
  let last = "";
  for (let i = paras.length - 1; i >= 0 && !last; i--) last = paras[i]!.replaceAll("**", "").split(/\s+/).filter(Boolean).join(" ");
  const r = [...last];
  return r.length > THOUGHT_MAX ? r.slice(0, THOUGHT_MAX - 1).join("") + "…" : last;
}

/** That the agent thinks, and the start of the last paragraph of what it thinks, if it tells any
 *  (otae-c, 2026-12-07: it thought for 13 minutes, said nothing, and looked stuck). One line:
 *  the thought cut short at its end. A new stretch of thought (its key) fades in. */
export function Thinking({ since, thought }: { since: number; thought?: string }) {
  return (
    <span key={since} className="g-fade flex min-w-0 flex-1 items-center gap-1.5">
      <KindIcon kind="thinking" />
      <span className="shrink-0">{t("work.thinking")}</span>
      {thought && <span className="min-w-0 truncate pl-1 text-ink-4">{thought}</span>}
    </span>
  );
}

/** What older messages say was done before them, in the line's words. */
function didParts(did: Did): string[] {
  const parts: string[] = [];
  if (did.bash) parts.push(`bash ${did.bash}${did.cmds ? `（${did.cmds}）` : ""}${did.failed ? t("channel.did.failed", { n: did.failed }) : ""}`);
  if (did.files) parts.push(`${t("channel.did.files", { n: did.files })} +${did.add} −${did.del}`);
  if (did.read) parts.push(t("channel.did.read", { n: did.read }));
  if (did.web) parts.push(t("channel.did.web", { n: did.web }));
  if (did.agents) parts.push(t("channel.did.agents", { n: did.agents }));
  if (did.other) parts.push(t("channel.did.other", { n: did.other }));
  return parts;
}

/** How long an agent that has done nothing yet in its turn is said to be being reached. */
const REACH = 4000;

/** Only the selected step needs a complete record. */
type Card = { step: Step; el: HTMLElement; open: boolean; over?: Over };
/** An agent's work on a message of channel (n, its number): work, as the message carries it; or
 *  did, what an older message says was done before it, and span: where that is in the record, if
 *  it says. session: the agent's, whose record it is. may: the one looking may stop it. esc: Esc
 *  in the composer stops it too (the channel's one agent). can: what may be done with its agent
 *  here (who.ts canOf). An agent of another Iridium's (docs/link.md "谁"), its record there:
 *  session "<node>/<session>" (who.ts recordID), its line opened as this one's, its steps read
 *  through the node, its turn not stopped (CAN_NODE). One whose record is not to be read (can.open
 *  off: an agent's words carried as a login's before 0.2.108, lib.ts far): its line what its
 *  message says alone (writing: its words still being written), nothing opened, nothing asked here
 *  by its session, its turn stopped by stop where can says (session: what tells its keys apart). */
export function WorkLine({ channel, n, session, work, did, span, may, esc, writing, can = CAN_ALL, stop, away: givenAway }: { channel: string; n: number; session: string; work?: Work; did?: Did; span?: { from: number; to: number }; may: boolean; esc?: boolean; writing?: boolean; can?: Can; stop?: () => Promise<unknown>; away?: AwayPlace }) {
  useLang();
  // Its session where its record is here; none else (nothing read or kept by it).
  const rec = can.open ? session : null;
  const cwd = useListRow(channel)?.cwd;
  const listedAway = useAway(channel, rec);
  const away = givenAway ?? listedAway;
  const from = work ? work.from : span?.from;
  const to = work ? work.to : span?.to;
  const running = !!work?.running;
  const steps = work?.steps ?? 0;
  // It thinks now: since when. Before its first step the line says so; after it, its thinking key
  // (otae-c, 2026-12-07: what it is at between its steps, the line kept as it was).
  const thinking = running ? (work?.thinking ?? 0) : 0;
  const thinksOn = !!thinking && steps > 0;
  // Its steps are read from the agent's own record: a non-guest's (docs/api.md "身份"); a guest's
  // line says what it did, not opened. Its turn is stopped by one of the channel's people (may),
  // a guest too.
  const full = useHostAccess();
  // Nothing to open till it has done a step: before that it only says it is being reached (kumo, 2026-11-24).
  const opens = !!rec && full && from !== undefined && (steps > 0 || !!span);
  const open = useOpen(channel, n) && opens;
  // Once the record's end is known, use it instead of the live tool count, which can differ
  // from what was recorded. This also bounds steps already cached while the work was live.
  const end = !running && to !== undefined && from !== undefined && to > from ? to : undefined;
  const blocks = useSpan(rec, from);
  const whole = useSpanWhole(rec, from, end);
  const [card, setCard] = useState<Card | null>(null);
  const [only, setOnly] = useState<Only | null>(null);
  // Before its first step: being reached for its first REACH ms, thinking after (kumo, 2026-11-24).
  const began = work?.at ?? 0;
  const [reached, setReached] = useState(() => !began || Date.now() - began >= REACH);
  useEffect(() => {
    if (reached || !work?.running || work.steps) return;
    const id = setTimeout(() => setReached(true), Math.max(0, REACH - (Date.now() - began)));
    return () => clearTimeout(id);
  }, [reached, began, work?.running, work?.steps]);
  const reveal = useRef<HTMLDivElement>(null);
  // Its record not read (a node's that does not give it: an older one, gone, offline) and none
  // of it here, its work done: the line what its message says, as one whose record is not here
  // (Told).
  const [unread, setUnread] = useState(false);
  const limit = work && end === undefined ? Math.max(steps, 1) : undefined;
  // The line and its expanded list read the same summaries. Opening or filtering the list
  // fetches no step body; once idle, only a single-step button or list rows in view are prefetched.
  useEffect(() => {
    if (!opens || from === undefined) return;
    if (whole && !running) return;
    let active = true;
    void readSteps(session, from, end, work && end === undefined ? steps : undefined)
      .catch(() => { if (active) setUnread(true); });
    return () => { active = false; };
  }, [opens, open, session, from, steps, running, end, thinking, whole]);
  const recorded = useMemo(() => (end === undefined ? blocks : blocks?.filter((b) => parseInt(b.at) < end)), [blocks, end]);
  const all = useMemo(() => (recorded ? allStepsOf(recorded, running, limit) : undefined), [recorded, running, limit]);
  useEffect(() => {
    if (!running && all && (whole || all.length > 0)) rememberWorkRows(channel, n, all.length);
  }, [channel, n, running, whole, all?.length]);
  const rememberedRows = !whole && !unread ? rememberedWorkRows(channel, n) : undefined;
  const runs = useMemo(() => (all ? foldLine(all) : []), [all]);
  // Its thinking after its first step, held till the record has it (otae-c, 2026-12-07: the key
  // went as a stretch ended and came back a moment later, read from the record, a jerk): each
  // stretch counted once a step follows it (one ended by writing is the next message's thinking:
  // counted here it was taken back as the turn ended), its key where it first stood, its last
  // words kept for the list's end.
  const think = useRef<{ base: number; seen: Map<number, number>; at: number; last: string; lastAt: number } | null>(null);
  const thoughts = runs.find((r) => !r.name)?.n ?? 0;
  if (!running) think.current = null;
  else if (thinksOn) {
    think.current ??= { base: thoughts, seen: new Map(), at: runs.findIndex((r) => !r.name) < 0 ? runs.length : -1, last: "", lastAt: 0 };
    if (!think.current.seen.has(thinking)) think.current.seen.set(thinking, steps);
    think.current.last = work?.thought ?? "";
    think.current.lastAt = thinking;
  }
  const held = think.current;
  const followed = held ? [...held.seen.values()].filter((at) => at < steps).length : 0;
  // Done, followed by a step, not yet in the record: so many more than it has.
  const pending = held && !thinksOn ? Math.max(0, held.base + followed - thoughts) : 0;
  const heldLast = held && pending > 0 && (held.seen.get(held.lastAt) ?? steps) < steps ? held.last : undefined;
  const keys = useMemo(() => {
    const n = thoughts + pending;
    if (!thinksOn && !pending) return runs;
    if (runs.some((r) => !r.name)) return runs.map((r) => (r.name ? r : { ...r, n }));
    const at = held && held.at >= 0 ? Math.min(held.at, runs.length) : runs.length;
    return [...runs.slice(0, at), { name: "", n, failed: 0 }, ...runs.slice(at)];
  }, [runs, thoughts, pending, thinksOn, held]);
  const diff = useMemo(() => diffSum(runs), [runs]);
  // Its shell commands sent to the background: begun, not done (the work bar has them).
  const bgShells = useMemo(() => (all ?? []).filter((s) => s.kind === "tool" && bgLaunch(s) === "shell").length, [all]);
  // One step done: the step itself on the line, pressed its card; nothing to fold (kumo, 2026-11-25).
  // Running too: its first step is taken for its only one till a second comes, then its sorts' icons (kumo, 2026-11-25).
  const one = !thinksOn && !pending && all?.length === 1 && (!work || steps <= 1) ? all[0] : undefined;
  // A press anywhere outside the open card puts it away; when that press lands on the button that
  // owns the open card (single-step or list row), remember its key so the click that follows (on
  // mouse or touch) does not open it again. Handled in document capture phase so it runs before
  // Base UI's Popover outside-press closes the card.
  const wasOn = useRef("");
  const wasOnTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => () => clearTimeout(wasOnTimer.current), []);
  useEffect(() => {
    if (!card?.open) return;
    const down = (e: PointerEvent) => {
      const on = e.target as Element | null;
      if (on?.closest?.("[role=dialog]")) return;
      const hit = !!on && (card.el.contains(on) || on.closest?.<HTMLElement>("[data-step-row]")?.dataset.stepRow === card.step.at);
      wasOn.current = hit ? card.step.at : "";
      clearTimeout(wasOnTimer.current);
      if (hit) {
        wasOnTimer.current = setTimeout(() => {
          if (wasOn.current === card.step.at) wasOn.current = "";
        }, 600);
      }
      setCard((c) => (c?.open ? { ...c, open: false } : c));
    };
    const cancel = () => {
      wasOn.current = "";
      clearTimeout(wasOnTimer.current);
    };
    document.addEventListener("pointerdown", down, true);
    document.addEventListener("pointercancel", cancel, true);
    return () => {
      document.removeEventListener("pointerdown", down, true);
      document.removeEventListener("pointercancel", cancel, true);
    };
  }, [card?.open, card?.step.at, card?.el]);
  const intent = useRef(0);
  useEffect(() => () => { intent.current++; }, [channel, n, session, from, opens]);
  const isBrief = () => from !== undefined && spanBrief(session, from);
  const load = (step: Step) => readStep(session, step, isBrief());
  useAhead(opens && one ? () => void load(one).catch(() => {}) : undefined, [opens, session, from, one?.at, one?.result?.at]);
  const stepKey = (step: Step) => ({
    ...ahead(() => { if (opens) void load(step).catch(() => {}); }),
    "aria-haspopup": "dialog" as const,
    "aria-expanded": !!card?.open && card.step.at === step.at,
    "data-step-row": step.at,
    onClick: (event: MouseEvent<HTMLButtonElement>) => {
      const id = ++intent.current;
      const close = (card?.open && card.step.at === step.at) || wasOn.current === step.at;
      wasOn.current = "";
      clearTimeout(wasOnTimer.current);
      if (close) return setCard(card && { ...card, open: false });
      const el = event.currentTarget;
      // Give this step alone up to OPEN_WAIT ms. A late answer can fill an
      // open card, but cannot bring it back after the user moved on.
      const show = (s: Step) => {
        if (id === intent.current && el.isConnected) setCard({ step: s, el, open: true, over: overRow(el) });
      };
      const ready = heldStep(session, step, isBrief());
      if (ready) return show(ready);
      const full = load(step);
      void waitOpen(full).then(
        (r) => {
          if (r.done) return show(r.value);
          show(step);
          void full.then(
            (late) => {
              if (id === intent.current) setCard((c) => (c?.open && c.el === el ? { ...c, step: late } : c));
            },
            () => {
              if (id === intent.current) toast(t("err.whole"), { error: true });
            },
          );
        },
        () => {
          if (id === intent.current) toast(t("err.whole"), { error: true });
        },
      );
    },
  });
  // An open card may have been read while its tool was still running.
  const selected = card?.open && all?.find((s) => s.at === card.step.at);
  useEffect(() => {
    if (!selected || !selected.result || card?.step.result?.at === selected.result.at) return;
    let active = true;
    void load(selected).then((step) => {
      if (active) setCard((c) => c?.open && c.step.at === step.at ? { ...c, step } : c);
    }, () => {});
    return () => { active = false; };
  }, [selected, card?.step]);
  // Its compactions: the one going on now (the agent's own state), and those in what it did.
  // Only whether it compacts, and since when; only while it runs: a line of work done is not
  // drawn again at each thing its agent's state says (its tokens, as it writes).
  const since = useCarriedPick<SessionState, number>(running && rec ? `session:${rec}` : null, (st) => (st?.status === "compacting" ? (st.compactingSince ?? 0) : -1));
  const compacting = running && since >= 0;
  const compacted = useMemo(() => (recorded ?? []).filter((b) => b.kind === "system" && b.event === "compact"), [recorded]);
  const parts = did && !work ? didParts(did) : [];
  if (!rec || (unread && !running && !blocks?.length)) return <Told away={away} work={work} parts={parts} did={!!did} writing={writing} reached={reached} stopKey={may && can.stop && <StopKey session={session} esc={esc} stop={stop} />} />;
  // An older message's span read and nothing in it: no line; if remembered non-empty while still
  // loading, hold its single header row so late span hydration does not shift rows below it.
  if (!work && !parts.length && !runs.length) {
    if (span && !whole && !unread && (rememberedRows ?? 0) > 0) return <div data-work-placeholder="" aria-hidden="true" className="h-7 shrink-0 pointer-coarse:h-9" />;
    return null;
  }
  /** Opened or put away; to: narrowed to that sort (pressed again while it is: put away; another
   *  while open: narrowed to that one instead, still open). */
  const toggle = (to: Only | null = null) => {
    if (!opens) return;
    intent.current++;
    setCard((c) => c && { ...c, open: false });
    const stays = open && to && !sameOnly(to, only);
    // Expanding from the header grows downward below the pointer instead of pushing the header
    // off-screen, so clicking twice in place toggles cleanly (kumo, 2026-12-13).
    if (!open && !stays) expandDown(reveal.current?.closest<HTMLElement>('[role="log"]') ?? null);
    // Keep the same rows until the fold has closed.
    if (!open || stays) setOnly(to);
    if (!stays) setOpen(channel, n, !open);
  };
  // Before any tool step (connecting / thinking): match single-line text-md height (23px) so
  // switching from "思考中" to the first line of streamed text causes zero downward sink (#107).
  const idle = !!work && running && !steps;
  return (
    <div className="min-w-0">
      {/* The room right of its keys opens all of it too (kumo, 2026-11-25); each key keeps its own. */}
      {/* data-copy: its words copied with a selection across it (copytext.ts), chosen or not. */}
      <div data-copy onClick={(e) => opens && !one && !(e.target as Element).closest("button") && toggle()} className={cn("flex min-w-0 items-center gap-1.5 text-sm text-ink-3 select-none", idle ? "h-(--body-line)" : "h-7 pointer-coarse:h-9", opens && !one && "cursor-pointer")}>
        {/* The key that opens all of it, before the rest; where it worked, pressed, the same. */}
        <button
          type="button"
          disabled={!opens}
          {...(one ? stepKey(one) : { "aria-expanded": opens ? open : undefined, onClick: () => toggle() })}
          className={cn("flex h-full min-w-0 items-center gap-1.5 rounded-sm text-left outline-none", !runs.length || one ? "flex-1" : "shrink-0", opens && "cursor-pointer hover:text-ink-2 focus-visible:text-ink-2", (open && !only) || (one && card?.open && card.step.at === one.at) ? "text-ink-2" : undefined)}
        >
          {opens && !one && <ChevronRight size={13} aria-hidden className={cn("shrink-0 text-ink-4 transition-transform duration-(--dur-2)", open && "rotate-90")} />}
          {away && <Where place={away} short />}
          {one && <StepLine s={one} cwd={cwd} />}
          {work ? (
            running ? (
              <>
                {/* No lamp of its own (its face has one): before its first step a plug being
                    reached, the thinking chip once it thinks; then its sorts as when it is done,
                    no count of steps (kumo, 2026-11-25). */}
                {!steps && !thinking && (
                  <span key={reached ? "r" : "c"} className="g-fade flex shrink-0 items-center gap-1.5">
                    {reached ? <KindIcon kind="thinking" /> : <Plug size={14} aria-hidden className="shrink-0 text-ink-3" />}
                    {reached ? t("work.thinking") : t("work.reaching")}
                  </span>
                )}
                {!!thinking && !steps && <Thinking since={thinking} thought={work.thought} />}
                {!!steps && !runs.length && (thinksOn || work.tool) && (
                  <span key={thinksOn ? "think" : `t${steps}`} className="g-fade flex min-w-0 items-center gap-1.5">
                    <KindIcon kind={thinksOn ? "thinking" : kindOf(work.tool!)} shell={!thinksOn && isShell(work.tool!)} />
                    {thinksOn ? <span className="g-breathe shrink-0 text-ink-2">{t("work.thinking")}</span> : <span className="min-w-0 truncate text-ink-2">{work.tool}</span>}
                  </span>
                )}
                {!!work.agents && (
                  <span key={`a${work.agents}`} className="g-fade shrink-0 tabular-nums">
                    {t("work.agents", { n: work.agents })}
                  </span>
                )}
              </>
            ) : (
              !!steps && !runs.length && (
                <span className="flex min-w-0 items-center gap-1.5 tabular-nums">
                  {work.tool && <KindIcon kind={kindOf(work.tool)} shell={isShell(work.tool)} />}
                  <span className="shrink-0">{t("work.steps", { n: steps })}</span>
                </span>
              )
            )
          ) : (
            !runs.length && (
              <span className="flex min-w-0 items-center gap-2 overflow-hidden whitespace-nowrap tabular-nums">
                {parts.map((p, i) => (
                  <span key={i} className={cn(i === parts.length - 1 ? "min-w-0 truncate" : "shrink-0")}>
                    {p}
                  </span>
                ))}
              </span>
            )
          )}
        </button>
        {compacted.length > 0 && <Compact done={compacted} />}
        {compacting && <Compact since={since || undefined} />}
        {/* What was done, by its sorts, as before (kumo, 2026-11-24): each pressed opens its own
            steps alone. */}
        {!one && runs.length > 0 && all && (
          <span className="g-fade flex min-w-0 flex-1 items-center gap-3 overflow-hidden whitespace-nowrap">
            {keys.map((r) => {
              const groups = r.name ? runCmds(all, r.name) : [{ cmd: undefined, n: r.n, failed: false }];
              const apart = groups.length > 1 || isShell(r.name);
              const key = (o: Only) => cn("flex h-7 shrink-0 cursor-pointer items-center gap-0.5 rounded-sm outline-none hover:text-ink-2 focus-visible:text-ink-2 pointer-coarse:h-9", open && sameOnly(o, only) && "text-ink");
              if (apart)
                return (
                  <span key={r.name} className="flex shrink-0 items-center gap-1.5">
                    {groups.map((g, j) => {
                      const o: Only = { name: r.name, sorted: true, ...(g.cmd ? { cmd: g.cmd } : {}), ...(g.failed ? { failed: true } : {}) };
                      return (
                        <button key={j} type="button" onClick={() => toggle(o)} aria-pressed={open && sameOnly(o, only)} className={key(o)}>
                          <KindIcon kind={kindOf(r.name)} cmd={g.cmd} shell={isShell(r.name)} failed={g.failed} />
                          {g.n > 1 && <span className={cn("text-xs tabular-nums", g.failed && "text-err")}>×{g.n}</span>}
                        </button>
                      );
                    })}
                  </span>
                );
              const o: Only = { name: r.name };
              if (!r.name && thinksOn) return <ThinkingKey key="think" pressed={open && sameOnly(o, only)} className={key(o)} onPress={() => toggle(o)} />;
              return (
                <button key={r.name} type="button" onClick={() => toggle(o)} aria-pressed={open && sameOnly(o, only)} className={cn(key(o), "gap-1.5")}>
                  <KindIcon kind={r.name ? kindOf(r.name) : "thinking"} cmd={groups[0]?.cmd} failed={groups[0]?.failed} />
                  <span className="text-ink-2">{r.name || t("msg.thinking")}</span>
                  {r.n > 1 && <span className="text-xs tabular-nums">×{r.n}</span>}
                </button>
              );
            })}
            {diff && <DiffStat d={diff} />}
          </span>
        )}
        {!running && !!work?.agents && <span className="shrink-0 text-xs tabular-nums">{t("work.agents", { n: work.agents })}</span>}
        {!running && !one && bgShells > 0 && <span className="shrink-0 text-xs tabular-nums">{t("work.bgShell")}{bgShells > 1 && ` ×${bgShells}`}</span>}
        {!running && !!work?.ms && <span className="ml-auto shrink-0 pl-2 text-xs text-ink-4 tabular-nums">{tookWords(work.ms)}</span>}
        {/* How long it has been at it, a second at a time (kumo, 2026-11-25); thinking, how long
            it has thought (otae-c, 2026-12-07). */}
        {running && (thinking && !steps ? <Elapsed key="think" since={thinking} /> : !!steps && !!work?.at && <Elapsed since={work.at} />)}
        {running && may && can.stop && <StopKey session={session} esc={esc} />}
      </div>
      {opens && <StepList reveal={reveal} session={session} cwd={cwd} steps={all} live={thinksOn ? (work?.thought ?? "") : undefined} held={heldLast} only={only} open={open} reserve={!whole && !unread ? Math.max(work?.steps ?? 0, rememberedRows ?? 0) : 0} card={card} setCard={setCard} stepKey={stepKey} warm={load} shut={() => toggle()} />}
    </div>
  );
}

/** A line whose steps are not in a record here (WorkLine, can none): what its message says. Its
 *  work: what it is at now, as WorkLine says it; done, its last call's icon, how many steps and how
 *  long. did (parts): what an older message (or one told whole) says was done before it, as
 *  WorkLine says that. Being written with no work yet: the line is only where its stop key is. */
function Told({ away, work: given, parts, did, writing, reached, stopKey }: { away?: AwayPlace; work?: Work; parts: string[]; did: boolean; writing?: boolean; reached: boolean; stopKey: ReactNode }) {
  if (!given && did) {
    if (!parts.length) return null;
    return (
      <div className="flex h-7 min-w-0 items-center gap-2 overflow-hidden text-sm whitespace-nowrap text-ink-3 tabular-nums select-none pointer-coarse:h-9">
        {away && <Where place={away} short />}
        {parts.map((p, i) => (
          <span key={i} className={cn(i === parts.length - 1 ? "min-w-0 truncate" : "shrink-0")}>
            {p}
          </span>
        ))}
      </div>
    );
  }
  const work: Work = given ?? { steps: 0, running: false, from: 0 };
  const going = work.running || !!writing;
  if (!going && !work.steps) return null;
  const idle = going && !work.steps;
  const thinking = work.running && !work.steps ? (work.thinking ?? 0) : 0;
  return (
    <div data-copy className={cn("flex min-w-0 items-center gap-1.5 text-sm text-ink-3 select-none", idle ? "h-(--body-line)" : "h-7 pointer-coarse:h-9")}>
      {away && <Where place={away} short />}
      {!!thinking && <Thinking since={thinking} thought={work.thought} />}
      {work.running && !work.steps && !thinking && (
        <span key={reached ? "r" : "c"} className="g-fade flex shrink-0 items-center gap-1.5">
          {reached ? <KindIcon kind="thinking" /> : <Plug size={14} aria-hidden className="shrink-0 text-ink-3" />}
          {reached ? t("work.thinking") : t("work.reaching")}
        </span>
      )}
      {!!work.steps && work.running && !!work.thinking ? (
        <span key="think" className="g-fade flex min-w-0 items-center gap-1.5">
          <KindIcon kind="thinking" />
          <span className="g-breathe shrink-0 text-ink-2">{t("work.thinking")}</span>
        </span>
      ) : (
        !!work.steps &&
        work.tool && (
          <span key={work.running ? `t${work.steps}` : "d"} className="g-fade flex min-w-0 items-center gap-1.5">
            <KindIcon kind={kindOf(work.tool)} shell={isShell(work.tool)} />
            {work.running && <span className="min-w-0 truncate text-ink-2">{work.tool}</span>}
          </span>
        )
      )}
      {!work.running && !!work.steps && <span className="shrink-0 tabular-nums">{t("work.steps", { n: work.steps })}</span>}
      {!!work.agents && <span className="shrink-0 text-xs tabular-nums">{t("work.agents", { n: work.agents })}</span>}
      {!work.running && !!work.ms && <span className="ml-auto shrink-0 pl-2 text-xs text-ink-4 tabular-nums">{tookWords(work.ms)}</span>}
      {work.running && (thinking ? <Elapsed key="think" since={thinking} /> : !!work.steps && !!work.at && <Elapsed since={work.at} />)}
      {going && stopKey}
    </div>
  );
}

/** The thinking key of a line while its agent thinks after its first step (otae-c, 2026-12-07):
 *  思考中, breathing; pressed, its thinking's steps as any key's, what it thinks now at their end. */
function ThinkingKey({ pressed, className, onPress }: { pressed: boolean; className: string; onPress: () => void }) {
  return (
    <button type="button" aria-pressed={pressed} onClick={onPress} className={cn(className, "gap-1.5")}>
      <KindIcon kind="thinking" />
      <span className="g-breathe text-ink-2">{t("work.thinking")}</span>
    </button>
  );
}

/** Where a step's card opens: under its row, from a fixed way in, so the rows' keys and names to
 *  its left stay seen and pressed one after another (kumo, 2026-11-25); where the pane is too
 *  narrow, as far left as it must. A finger's screen: from the row's start. */
const ASIDE = 176;
const aside = (el: Element) => ({
  getBoundingClientRect: () => {
    const r = el.getBoundingClientRect();
    const by = matchMedia("(pointer: coarse)").matches ? 0 : Math.min(ASIDE, r.width / 2);
    return new DOMRect(r.left + by, r.top, r.width - by, r.height);
  },
});

/** The steps under a line, opened in place: a row each, all of them, none scrolled in the list
 *  itself. A row pressed: its card out of the row; pressed again, or a press elsewhere, puts it away. */
function StepList({ reveal, session, cwd, steps, live, held, only, open, reserve, card, setCard, stepKey, warm, shut }: { reveal: RefObject<HTMLDivElement | null>; session: string; cwd?: string; steps?: Step[]; live?: string; held?: string; only: Only | null; open: boolean; reserve: number; card: Card | null; setCard: (c: Card | null) => void; stepKey: (step: Step) => ButtonHTMLAttributes<HTMLButtonElement>; warm?: (step: Step) => Promise<unknown>; shut: () => void }) {
  const list = useMemo(() => (only ? steps?.filter((s) => isOnly(s, only)) : steps) ?? [], [steps, only]);
  const missing = !only && reserve > list.length ? reserve - list.length : 0;
  // Made as it is first opened.
  const ever = useEver(open);
  const byAt = useRef(new Map<string, Step>());
  byAt.current = new Map(list.map((s) => [s.at, s]));
  const inView = useRef<string[]>([]);
  const warmed = useRef(new Set<string>());
  const [warmTick, setWarmTick] = useState(0);
  useEffect(() => {
    warmed.current.clear();
    inView.current = [];
  }, [session]);
  useEffect(() => {
    const root = reveal.current;
    if (!open || !ever || !warm || !root || typeof IntersectionObserver === "undefined") return;
    const io = new IntersectionObserver((entries) => {
      let added = false;
      for (const e of entries) {
        if (!e.isIntersecting) continue;
        const at = (e.target as HTMLElement).dataset.stepRow;
        io.unobserve(e.target);
        if (at && !warmed.current.has(at)) {
          warmed.current.add(at);
          inView.current.push(at);
          added = true;
        }
      }
      if (added) setWarmTick((n) => n + 1);
    });
    root.querySelectorAll<HTMLElement>("[data-step-row]").forEach((el) => {
      if (!warmed.current.has(el.dataset.stepRow ?? "")) io.observe(el);
    });
    return () => io.disconnect();
  }, [open, ever, list.length, only?.name, only?.cmd, only?.failed]);
  useAhead(
    open && warmTick
      ? () => {
          for (const at of inView.current.splice(0)) {
            const s = byAt.current.get(at);
            if (s) void warm?.(s).catch(() => {});
          }
        }
      : undefined,
    [open, warmTick],
  );
  // Opened already as it is first drawn (kept open): there at once, not opening under the eyes.
  const [snap, setSnap] = useState(open);
  useEffect(() => {
    if (!snap) return;
    const f = requestAnimationFrame(() => setSnap(false));
    return () => cancelAnimationFrame(f);
  }, [snap]);
  const liveRow = (live ?? held) !== undefined && (!only || only.name === "") ? 1 : 0;
  const rowCount = list.length + missing + liveRow + 1;
  const revealStyle = snap ? undefined : ({ "--reveal-dur": `${revealDuration(rowCount, motion.move())}ms` } as CSSProperties);
  return (
    <>
      <div ref={reveal} inert={!open || undefined} aria-hidden={!open || undefined} style={revealStyle} className={cn("g-reveal", snap && "g-snap")} data-open={open ? "" : undefined}>
        <div className="min-h-0 min-w-0 overflow-hidden">
          {ever && (
            <div className="ml-0.75 flex min-w-0 flex-col overflow-hidden pl-3 shadow-[inset_1px_0_0_var(--edge)]">
              {list.map((s) => (
                <WorkStep key={s.at} session={session} cwd={cwd} step={s} button={stepKey(s)} />
              ))}
              {missing > 0 && (
                <div aria-busy="true" aria-hidden="true" inert className="flex min-w-0 flex-col">
                  {Array.from({ length: missing }, (_, i) => (
                    <div key={i} data-step-placeholder="" className="h-7 shrink-0 pointer-coarse:h-9" />
                  ))}
                </div>
              )}
              {/* What it thinks now, after its steps: the last of it, whole, as it goes. */}
              {/* Its thinking now, or just done and not yet in the record (held): its last words. */}
              {(live ?? held) !== undefined && (!only || only.name === "") && (
                // As a thinking step done is (otae-c #1075).
                <div className={cn(ROW, "hover:text-ink-3")}>
                  <ThinkingLine text={live ?? held} now={live !== undefined} />
                </div>
              )}
            </div>
          )}
          {/* Put away from its end too, where a long one leaves its line far above (kumo,
              2026-11-24): the whole row from the left edge, under the line's own key, the line
              over it ending before it. */}
          {ever && (
            <button type="button" onClick={shut} className={cn(ROW, "w-full shrink-0 cursor-pointer gap-1.5 text-left text-xs text-ink-4 outline-none select-none hover:text-ink-2 focus-visible:text-ink-2")}>
              <ChevronRight size={13} aria-hidden className="shrink-0 -rotate-90" />
              {t("nav.less")}
            </button>
          )}
        </div>
      </div>
      {/* One for each row: a still card's place is taken as it opens, and another row pressed
          while the first one's card was still going away opened in that one, at its place
          (kumo, 2026-11-25). */}
      {card && (
        <Popover.Root key={card.step.at} open={card.open} onOpenChange={(o) => !o && setCard({ ...card, open: false })}>
          <PopSurface anchor={card.over ? overIt(card.over) : aside(card.el)} side={card.over?.side} still sideOffset={4} style={card.over ? { maxHeight: card.over.room } : undefined} className={cn(STEP_POP, card.over ? "bg-(--glass-thick-solid)!" : STEP_POP_MAX)}>
            <StepCard s={card.step} session={session} />
          </PopSurface>
        </Popover.Root>
      )}
    </>
  );
}

/** Image dimensions come with the summary. Only load the pixels on
 *  demand, using the result's own position, even for a cross-page result. */
function WorkStep({ step, session, cwd, button }: { step: Step; session: string; cwd?: string; button: ButtonHTMLAttributes<HTMLButtonElement> }) {
  const [show, setShow] = useState(false);
  const pictures = !!step.result?.images?.length;
  const ms = tookOf(step);
  const row = (
    <button type="button" {...button} className={cn(ROW, pictures ? "min-w-0 flex-1" : "w-full shrink-0", "text-left outline-none select-none focus-visible:text-ink-2", button["aria-expanded"] && "text-ink")}>
      <StepLine s={step} cwd={cwd} />
      {ms !== undefined && <span className="ml-auto shrink-0 pl-2 text-xs text-ink-4 tabular-nums">{lasted(ms)}</span>}
    </button>
  );
  if (!pictures) return row;
  return (
    <>
      <div className="flex min-w-0 items-center">
        {row}
        <button type="button" aria-expanded={show} aria-label={t(show ? "msg.hidePictures" : "msg.showPictures")} onClick={() => setShow(!show)} className="g-press grid size-7 shrink-0 place-items-center rounded-sm text-ink-3 hover:g-picked focus-visible:g-picked pointer-coarse:size-9">
          <ImageIcon size={14} aria-hidden />
        </button>
      </div>
      {show && <Pictures session={session} s={step} />}
    </>
  );
}
