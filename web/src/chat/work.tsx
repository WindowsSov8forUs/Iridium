// What an agent did after a message of its own, as one line under its words (docs/前端设计规范.md "对话里谁在哪"
// "在干活"; a message of kind "work", no words, is this line alone). One line high whatever it says:
// where the agent works when that is not the channel's folder, then while it runs its step and the
// call, the stop key at the right; done, how many steps and how long. What older messages say they
// did before them (<iridium:activity>) is the same line. Pressed, the steps open under it in place,
// one a row, read from the agent's own record over the lines the work spans; a step pressed, its
// card (input, output, diff) from that row. Which lines are open is kept in this browser.
import { flushSync } from "react-dom";
import { Popover } from "@base-ui/react/popover";
import { ChevronRight, FoldVertical, Plug } from "lucide-react";
import { useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type ButtonHTMLAttributes, type MouseEvent, type ReactNode, type RefObject } from "react";
import type { Block, NodeRows, SessionState } from "../api/types.gen";
import { useApps, useHostAccess } from "../data";
import { farNode, nodeIn } from "../node";
import { motion, reduced } from "../motion";
import { ahead, useAhead } from "../prefetch";
import { faultOf } from "../faults";
import { toast } from "../toast";
import { heldStep, readStep, waitOpen } from "./recordopen";
import { CAN_ALL, type Can } from "../who";
import { useCarried, useCarriedPick, useRowField } from "../store";
import { AGAIN_AFTER, opened } from "../stream";
import { t, useLang } from "../i18n";
import { cn, isPhone, keep, kept, PopSurface } from "../ui";
import { useAway, Where } from "./away";
import type { AwayPlace } from "./awayof";
import type { Did, Work } from "./channel/lib";
import { rememberedWorkRows, rememberWorkRows } from "./channel/rowheights";
import { cmdOfCall, isShell, type Cmd } from "./cmd";
import { bgLaunch, diffSum, foldLine, hasScript, isImageRead, kindOf, runCmds, toolLabel, type Step } from "./fold";
import { StopKey } from "./live";
import { Pictures, PictureToggle } from "./pictures";
import { DiffStat, KindIcon, lasted, overIt, overRow, ROW, STEP_POP, STEP_POP_MAX, StepCard, StepLine, ThinkingLine, tok, took, tookOf, type Over } from "./said";
export { overRow, STEP_POP, type Over };
import { allStepsOf, readSteps, spanBlocks, spanBrief, spanSub, spanWhole, stepsOf } from "./spans";
import { engineOf } from "./scroll/engine";

export { allStepsOf, readSteps, stepsOf };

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
 *  shell command or picture read where its icons are apart, the failed ones apart too. */
export type Only = { name: string; cmd?: Cmd; image?: boolean; failed?: boolean; sorted?: boolean };
const sameOnly = (a: Only | null, b: Only | null) => !!a && !!b && a.name === b.name && a.cmd === b.cmd && !!a.image === !!b.image && !!a.failed === !!b.failed && !!a.sorted === !!b.sorted;
const isOnly = (s: Step, o: Only | null) => !o || (o.name === "" ? s.kind === "thinking" : s.kind === "tool" && s.name === o.name && (!o.sorted || (cmdOfCall(s) === o.cmd && isImageRead(s) === !!o.image && !!s.result?.error === !!o.failed)));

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
/** Whether the line of message n of channel is open (n with its part, WorkLine part: another
 *  line of the same message). */
export const isOpen = (channel: string, n: number | string) => openList().includes(`${channel} ${n}`);
function setOpen(channel: string, n: number | string, open: boolean) {
  const k = `${channel} ${n}`;
  const rest = openList().filter((x) => x !== k);
  opens = open ? [...rest, k].slice(-OPEN_KEEP) : rest;
  keep(OPEN_KEY, JSON.stringify(opens));
  for (const f of openSubs) f();
}
const openSub = (f: () => void) => (openSubs.add(f), () => void openSubs.delete(f));
const useOpen = (channel: string, n: number | string) => useSyncExternalStore(openSub, () => isOpen(channel, n));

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
 *  by its session, its turn stopped by stop where can says (session: what tells its keys apart).
 *  span.after: its steps from there on alone (those before it are another line's). part: a line
 *  of the message other than its own (rows.ts wordsBefore: "before"), opened and kept apart. */
export function WorkLine({ channel, n, part, session, work, did, span, may, esc, writing, can = CAN_ALL, stop, away: givenAway }: { channel: string; n: number; part?: string; session: string; work?: Work; did?: Did; span?: { from: number; to: number; after?: number }; may: boolean; esc?: boolean; writing?: boolean; can?: Can; stop?: () => Promise<unknown>; away?: AwayPlace }) {
  useLang();
  // Its session where its record is here; none else (nothing read or kept by it).
  const full = useHostAccess();
  const rec = can.open && full ? session : null;
  const cwd = useRowField(channel, (r) => r?.cwd);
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
  // Reading a record requires host access. Channel members can still stop a turn.
  // Nothing to open till it has done a step: before that it only says it is being reached (kumo, 2026-11-24).
  const opens = !!rec && from !== undefined && (steps > 0 || !!span);
  const key = part ? `${n}:${part}` : n;
  const open = useOpen(channel, key) && opens;
  // Once the record's end is known, use it instead of the live tool count, which can differ
  // from what was recorded. This also bounds steps already cached while the work was live.
  const end = !running && to !== undefined && from !== undefined && to > from ? to : undefined;
  const blocks = useSpan(rec, from);
  const whole = useSpanWhole(rec, from, end);
  const [card, setCard] = useState<Card | null>(null);
  const [only, setOnly] = useState<Only | null>(null);
  // Before its first step: being reached for its first REACH ms, thinking after (kumo, 2026-11-24).
  const workNodeId = away?.node ?? farNode(channel);
  const apps = useApps().data?.apps;
  const nodeRows = useCarried<NodeRows>("noderows");
  const updating = !!(workNodeId && nodeIn(workNodeId, apps, nodeRows).updating);
  const began = work?.at ?? 0;
  const [reached, setReached] = useState(() => !began || Date.now() - began >= REACH);
  useEffect(() => {
    if (reached || !work?.running || work.steps) return;
    const id = setTimeout(() => setReached(true), Math.max(0, REACH - (Date.now() - began)));
    return () => clearTimeout(id);
  }, [reached, began, work?.running, work?.steps]);
  const reveal = useRef<HTMLDivElement>(null);
  // How many reads of its record failed in a row. It is read again by itself (below); from the
  // second on that is said, over the channel's own summary, still usable.
  const [misses, setMisses] = useState(0);
  // Refused (403): not to be had by trying again; the line says so instead of offering a retry.
  const [refused, setRefused] = useState(false);
  const unread = refused || misses > 1;
  const [attempt, retry] = useState(0);
  const limit = work && end === undefined ? Math.max(steps, 1) : undefined;
  // The line and its expanded list read the same summaries. Opening or filtering the list
  // fetches no step body; once idle, only a single-step button or list rows in view are prefetched.
  useEffect(() => {
    if (!opens || from === undefined) return;
    if (whole && !running) return;
    let active = true;
    void readSteps(session, from, end, work && end === undefined ? steps : undefined)
      .then(() => { if (active) (setMisses(0), setRefused(false)); }, (e: unknown) => {
        if (!active) return;
        setMisses((n) => n + 1);
        setRefused(faultOf(e) === "no_permission");
      });
    return () => { active = false; };
  }, [opens, open, session, from, steps, running, end, thinking, whole, attempt]);
  useEffect(() => {
    if (!misses || refused) return;
    const again = () => retry((x) => x + 1);
    const at = farNode(session);
    const back = (node?: string) => { if (!node || node === at) again(); };
    opened.add(back);
    const after = AGAIN_AFTER[misses - 1];
    const id = after === undefined ? undefined : setTimeout(again, after);
    return () => { opened.delete(back); clearTimeout(id); };
  }, [misses, refused, session]);
  const after = span?.after;
  const recorded = useMemo(() => (end === undefined && after === undefined ? blocks : blocks?.filter((b) => (end === undefined || parseInt(b.at) < end) && (after === undefined || parseInt(b.at) >= after))), [blocks, end, after]);
  const all = useMemo(() => (recorded ? allStepsOf(recorded, running, limit) : undefined), [recorded, running, limit]);
  useEffect(() => {
    if (!running && all && (whole || all.length > 0)) rememberWorkRows(channel, key, all.length);
  }, [channel, key, running, whole, all?.length]);
  const rememberedRows = !whole && !unread ? rememberedWorkRows(channel, key) : undefined;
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
  const oneWithImages = opens && one && hasScript(one.name) && one.result?.images?.length ? one : undefined;
  const [previewAt, setPreviewAt] = useState<string | null>(null);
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
  useEffect(() => () => { intent.current++; }, [channel, key, session, from, opens]);
  const isBrief = () => from !== undefined && spanBrief(session, from);
  const load = (step: Step) => readStep(session, step, isBrief());
  useAhead(opens && one ? () => void load(one).catch(() => {}) : undefined, [opens, session, from, one?.at, one?.result?.at]);
  const stepKey = (step: Step, summary = false) => ({
    ...ahead(() => { if (opens) void load(step).catch(() => {}); }),
    "aria-haspopup": "dialog" as const,
    "aria-expanded": !!card?.open && card.step.at === step.at,
    "data-step-row": summary ? undefined : step.at,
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
  if (work?.steps && (!rec || (unread && !runs.length))) {
    return <ChannelSteps channel={channel} n={n} work={work} away={away} retry={rec && !refused ? () => retry((x) => x + 1) : undefined} refused={refused}
      stopKey={may && can.stop && running && <StopKey session={session} esc={esc} stop={stop} />} />;
  }
  if (!rec || (unread && !running && !blocks?.length)) return <Told away={away} updating={updating} work={work} parts={parts} did={!!did} writing={writing} reached={reached} stopKey={may && can.stop && <StopKey session={session} esc={esc} stop={stop} />} />;
  // An older message's span read and nothing in it: no line; if remembered non-empty while still
  // loading, hold its single header row so late span hydration does not shift rows below it.
  if ((!work || (whole && !running)) && !parts.length && !runs.length && !compacted.length) {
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
    if (!stays && reveal.current) engineOf(reveal.current)?.startFold(reveal.current, !open);
    // Keep the same rows until the fold has closed.
    if (!open || stays) setOnly(to);
    if (!stays) setOpen(channel, key, !open);
  };
  // A single match opens its card at the summary key without changing the fold.
  const groupKey = (o: Only, count: number) => {
    const step = opens && count === 1 && all?.find((s) => isOnly(s, o));
    return step ? stepKey(step, true) : { "aria-pressed": open && sameOnly(o, only), onClick: () => toggle(o) };
  };
  // While closing the steps are inert. A second press at the original
  // footer position belongs to the same fold, even over an inert child.
  const reverse = (event: MouseEvent<HTMLDivElement>) => {
    const row = reveal.current;
    if (open || !row || !event.detail || !row.hasAttribute("data-folding")) return;
    const bottom = engineOf(row)?.edgeOf(row);
    const height = row.previousElementSibling?.getBoundingClientRect().height ?? 0;
    if (bottom === undefined || event.clientY < bottom - height || event.clientY > bottom) return;
    event.preventDefault();
    event.stopPropagation();
    toggle(only);
  };
  // Before any tool step (connecting / thinking): match single-line text-md height (23px) so
  // switching from "思考中" to the first line of streamed text causes zero downward sink (#107).
  const idle = !!work && running && !steps;
  return (
    <div ref={drawn} className="min-w-0" onClickCapture={reverse}>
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
                {!steps && !thinking && <ReachLabel updating={updating} reached={reached} />}
                {!!thinking && !steps && <Thinking since={thinking} thought={work.thought} />}
                {!!steps && !runs.length && (thinksOn || work.tool) && (() => {
                  const hideCode = !thinksOn && kindOf(work.tool) === "code";
                  const showThink = thinksOn || hideCode;
                  return (
                    <span key={showThink ? "think" : `t${steps}`} className="g-fade flex min-w-0 items-center gap-1.5">
                      <KindIcon kind={showThink ? "thinking" : kindOf(work.tool!)} shell={!showThink && isShell(work.tool!)} />
                      {showThink ? <span className="g-breathe shrink-0 text-ink-2">{t("work.thinking")}</span> : <span className="min-w-0 truncate text-ink-2">{toolLabel(work.tool)}</span>}
                    </span>
                  );
                })()}
                {!!work.agents && (
                  <span key={`a${work.agents}`} className="g-fade shrink-0 tabular-nums">
                    {t("work.agents", { n: work.agents })}
                  </span>
                )}
              </>
            ) : (
              !!steps && !runs.length && (
                <span className="flex min-w-0 items-center gap-1.5 tabular-nums">
                  {work.tool && kindOf(work.tool) !== "code" && <KindIcon kind={kindOf(work.tool)} shell={isShell(work.tool)} />}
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
              const groups = r.name ? runCmds(all, r.name) : [{ cmd: undefined, image: undefined, n: r.n, failed: false }];
              const apart = groups.length > 1 || isShell(r.name);
              const key = (o: Only) => cn("flex h-7 shrink-0 cursor-pointer items-center gap-0.5 rounded-sm outline-none hover:text-ink-2 focus-visible:text-ink-2 pointer-coarse:h-9", open && sameOnly(o, only) && "text-ink");
              if (apart)
                return (
                  <span key={r.name} className="flex shrink-0 items-center gap-1.5">
                    {groups.map((g, j) => {
                      const o: Only = { name: r.name, sorted: true, ...(g.cmd ? { cmd: g.cmd } : {}), ...(g.image ? { image: true } : {}), ...(g.failed ? { failed: true } : {}) };
                      return (
                        <button key={j} type="button" {...groupKey(o, g.n)} className={key(o)}>
                          <KindIcon kind={g.image ? "image" : kindOf(r.name)} cmd={g.cmd} shell={isShell(r.name)} failed={g.failed} />
                          {g.n > 1 && <span className={cn("text-xs tabular-nums", g.failed && "text-err")}>×{g.n}</span>}
                        </button>
                      );
                    })}
                  </span>
                );
              const o: Only = { name: r.name };
              if (!r.name && thinksOn) return <ThinkingKey key="think" pressed={open && sameOnly(o, only)} className={key(o)} onPress={() => toggle(o)} />;
              return (
                <button key={r.name} type="button" {...groupKey(o, r.n)} className={cn(key(o), "gap-1.5")}>
                  <KindIcon kind={r.name ? (groups[0]?.image ? "image" : kindOf(r.name)) : "thinking"} cmd={groups[0]?.cmd} failed={groups[0]?.failed} />
                  <span className="text-ink-2">{toolLabel(r.name) || t("msg.thinking")}</span>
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
        {oneWithImages && <PictureToggle step={oneWithImages} shown={previewAt === oneWithImages.at} toggle={() => setPreviewAt((at) => at === oneWithImages.at ? null : oneWithImages.at)} />}
        {running && may && can.stop && <StopKey session={session} esc={esc} />}
      </div>
      {oneWithImages && previewAt === oneWithImages.at && <Pictures session={session} s={oneWithImages} />}
      {opens && <StepList reveal={reveal} session={session} cwd={cwd} steps={all} live={thinksOn ? (work?.thought ?? "") : undefined} held={heldLast} only={only} open={open} reserve={!whole && !unread ? Math.max(work?.steps ?? 0, rememberedRows ?? 0) : 0} card={card} setCard={setCard} stepKey={stepKey} warm={load} shut={() => toggle()} />}
    </div>
  );
}

/** One of a line's three forms in place of another, as tall as it, so nobody is told: with all that is on
 *  its way there, else it was at its place before them and they over it. */
const drawn = (el: HTMLElement | null) => engineOf(el)?.drawn();

/** Channel messages announce tool names even when the session record is private.
 *  Older peers only announce the latest name. Keep its actual step number. */
function ChannelSteps({ channel, n, work, away, retry, refused, stopKey }: { channel: string; n: number; work: Work; away?: AwayPlace; retry?: () => void; refused?: boolean; stopKey: ReactNode }) {
  const open = useOpen(channel, n);
  const names = !open ? [] : (work.tools ? work.tools.split(" ").slice(-work.steps) : work.tool ? [work.tool] : []).filter((name) => kindOf(name) !== "code");
  const thinking = work.running && work.thinking;
  return (
    <div ref={drawn} className="min-w-0 text-sm text-ink-3">
      <div data-copy className="flex h-7 min-w-0 items-center gap-1.5 pointer-coarse:h-9">
        <button type="button" aria-expanded={open} onClick={() => setOpen(channel, n, !open)} className="flex h-full min-w-0 flex-1 cursor-pointer items-center gap-1.5 text-left hover:text-ink-2">
          <ChevronRight size={13} aria-hidden className={cn("shrink-0 text-ink-4", open && "rotate-90")} />
          {away && <Where place={away} short />}
          <span className="shrink-0 tabular-nums">{t("work.steps", { n: work.steps })}</span>
          {thinking ? <Thinking since={thinking} /> : work.tool && kindOf(work.tool) !== "code" && (
            <>
              <KindIcon kind={kindOf(work.tool)} shell={isShell(work.tool)} />
              <span className="truncate text-ink-2">{toolLabel(work.tool)}</span>
            </>
          )}
          {work.running && !!work.at && <Elapsed since={work.at} />}
          {!!work.agents && <span className="shrink-0">{t("work.agents", { n: work.agents })}</span>}
          {!work.running && !!work.ms && <span className="ml-auto shrink-0 tabular-nums">{tookWords(work.ms)}</span>}
        </button>
        {stopKey}
      </div>
      {open && (
        <div className="ml-[3px] border-l border-edge pl-3">
          <div className="flex max-h-56 flex-col-reverse overflow-y-auto overscroll-contain pointer-coarse:max-h-72">
            <div className="shrink-0">
              {names.map((name, i) => (
                <div key={work.steps - names.length + i} className="flex h-7 items-center gap-1.5 pointer-coarse:h-9">
                  <span className="text-xs text-ink-4 tabular-nums">{work.steps - names.length + i + 1}</span>
                  <KindIcon kind={kindOf(name)} shell={isShell(name)} />
                  <span className="truncate text-ink-2">{toolLabel(name)}</span>
                </div>
              ))}
            </div>
          </div>
          <div className="flex items-center gap-2 py-1 text-xs">
            {retry ? <button type="button" onClick={retry} className="cursor-pointer hover:text-ink">{t("work.retryRecord")}</button> : t(refused ? "work.refusedRecord" : "work.privateRecord")}
            <button type="button" className="cursor-pointer hover:text-ink" onClick={() => setOpen(channel, n, false)}>{t("nav.less")}</button>
          </div>
        </div>
      )}
    </div>
  );
}

/** Before its first step: 连接中（应用更新） while its node is updating, else 连接中 / 思考中. */
function ReachLabel({ updating, reached }: { updating?: boolean; reached: boolean }) {
  return (
    <span key={updating ? "u" : reached ? "r" : "c"} className="g-fade flex shrink-0 items-center gap-1.5">
      {!updating && reached ? <KindIcon kind="thinking" /> : <Plug size={14} aria-hidden className="shrink-0 text-ink-3" />}
      {updating ? t("status.connectingUpdate") : reached ? t("work.thinking") : t("work.reaching")}
    </span>
  );
}

/** A legacy activity summary, or a channel message before its first tool call. */
function Told({ away, updating, work: given, parts, did, writing, reached, stopKey }: { away?: AwayPlace; updating?: boolean; work?: Work; parts: string[]; did: boolean; writing?: boolean; reached: boolean; stopKey: ReactNode }) {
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
  if (!going) return null;
  return (
    <div ref={drawn} data-copy className="flex h-(--body-line) min-w-0 items-center gap-1.5 text-sm text-ink-3 select-none">
      {away && <Where place={away} short />}
      {work.running && (work.thinking ? (
        <>
          <Thinking since={work.thinking} thought={work.thought} />
          <Elapsed since={work.thinking} />
        </>
      ) : (
        <ReachLabel updating={updating} reached={reached} />
      ))}
      {stopKey}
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
    const by = isPhone() ? 0 : Math.min(ASIDE, r.width / 2);
    return new DOMRect(r.left + by, r.top, r.width - by, r.height);
  },
});

/** The scroll pane is the only scroll container. Keep an extra pane on
 *  either side, reserving exactly one row for each step outside it. */
function useStepWindow(reveal: RefObject<HTMLDivElement | null>, count: number, open: boolean) {
  const [range, setRange] = useState(() => ({
    first: 0, end: Math.min(count, Math.ceil((typeof window === "undefined" ? 800 : window.innerHeight) / 20) + 1),
  }));
  const current = useRef(range);
  const list = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const root = reveal.current, body = list.current;
    if (!open || !root || !body) return;
    const pane = root.closest<HTMLElement>('[role="log"]');
    const footer = root.querySelector<HTMLElement>("[data-collapse]");
    const measure = (initial: boolean) => {
      const height = footer?.getBoundingClientRect().height || 28;
      const size = pane?.clientHeight || window.innerHeight || 800;
      const rows = Math.ceil(size / height) + 1;
      const bottom = engineOf(root)?.edgeOf(root);
      const top = pane?.getBoundingClientRect().top ?? 0;
      // A scroll event can precede ResizeObserver on the final frame, when
      // the full height replaces the clipped height. Use the pinned edge.
      let offset = bottom === undefined ? top - body.getBoundingClientRect().top : top - bottom + body.getBoundingClientRect().height + height;
      // Expanded pictures have their own height in addition to their step.
      for (const picture of body.querySelectorAll<HTMLElement>("[data-step-pictures]")) {
        const box = picture.getBoundingClientRect();
        offset -= Math.max(0, Math.min(box.height, top - box.top));
      }
      const at = Math.floor(offset / height);
      const first = Math.max(0, Math.min(count, at - rows));
      const end = Math.min(count, Math.max(0, at + rows * 2));
      const was = current.current;
      if (was.first === first && was.end === end) return;
      if (!initial && was.first <= Math.max(0, at - rows / 2) && was.end >= Math.min(count, at + rows * 1.5)) return;
      current.current = { first, end };
      if (initial) setRange(current.current);
      else flushSync(() => setRange(current.current));
    };
    measure(true);
    const update = () => measure(false);
    const observer = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(update);
    observer?.observe(body);
    if (pane) observer?.observe(pane);
    const scroller = pane ?? window;
    scroller.addEventListener("scroll", update, { passive: true });
    return () => {
      observer?.disconnect();
      scroller.removeEventListener("scroll", update);
    };
  }, [open, count, reveal]);
  return { list, first: Math.min(count, range.first), end: Math.min(count, range.end) };
}

/** Commit the full extent at rest. While opening or closing, only the
 *  visible travel matters. The far end can change outside the viewport. */
function useStepReveal(ref: RefObject<HTMLDivElement | null>, open: boolean) {
  const [retained, retain] = useState(open);
  const previous = useRef(open);
  const frame = useRef(0);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el || previous.current === open) return;
    previous.current = open;
    const pane = el.closest<HTMLElement>('[role="log"]');
    const extent = pane?.clientHeight || window.innerHeight;
    const content = el.firstElementChild;
    const height = Math.min(extent, content?.getBoundingClientRect().height ?? 0);
    const start = frame.current ? el.getBoundingClientRect().height : open ? 0 : height;
    cancelAnimationFrame(frame.current);
    const finish = () => {
      frame.current = 0;
      el.removeAttribute("data-folding");
      el.style.removeProperty("height");
      engineOf(el)?.endFold(el);
      retain(open);
    };
    const duration = motion.fold(open);
    if (!height || reduced() || !duration || start === (open ? height : 0)) return finish();
    if (open) retain(true);
    el.setAttribute("data-folding", "");
    const began = performance.now();
    const step = (now: number) => {
      const t = Math.max(0, (now - began) / duration);
      if (t >= 1) return finish();
      // A summary can arrive while opening. Keep the edge under the
      // pointer even when the final list is taller than the pane.
      const end = open ? Math.min(extent, content!.getBoundingClientRect().height) : 0;
      el.style.height = Math.round(end + (start - end) * (1 - t) ** 3) + "px";
      frame.current = requestAnimationFrame(step);
    };
    step(began);
  }, [ref, open]);
  useLayoutEffect(() => () => cancelAnimationFrame(frame.current), []);
  return open || retained;
}

/** The steps under a line, opened in place: a row each, all of them, none scrolled in the list
 *  itself. A row pressed: its card out of the row; pressed again, or a press elsewhere, puts it away. */
function StepList({ reveal, session, cwd, steps, live, held, only, open, reserve, card, setCard, stepKey, warm, shut }: { reveal: RefObject<HTMLDivElement | null>; session: string; cwd?: string; steps?: Step[]; live?: string; held?: string; only: Only | null; open: boolean; reserve: number; card: Card | null; setCard: (c: Card | null) => void; stepKey: (step: Step) => ButtonHTMLAttributes<HTMLButtonElement>; warm?: (step: Step) => Promise<unknown>; shut: () => void }) {
  const list = useMemo(() => (only ? steps?.filter((s) => isOnly(s, only)) : steps) ?? [], [steps, only]);
  // Reserve a remembered size only until summaries arrive. The advertised
  // count may include calls omitted from the displayable record.
  const missing = !only && steps === undefined ? reserve : 0;
  const { list: body, first, end } = useStepWindow(reveal, list.length + missing, open);
  const mounted = useStepReveal(reveal, open);
  const [pictures, setPictures] = useState<Set<string>>(() => new Set());
  const togglePictures = (at: string) => setPictures((prev) => {
    const next = new Set(prev);
    if (!next.delete(at)) next.add(at);
    return next;
  });
  const byAt = useMemo(() => new Map(list.map((s) => [s.at, s])), [list]);
  const inView = useRef<string[]>([]);
  const warmed = useRef(new Set<string>());
  const [warmTick, setWarmTick] = useState(0);
  useEffect(() => {
    warmed.current.clear();
    inView.current = [];
  }, [session]);
  useEffect(() => {
    const root = reveal.current;
    if (!open || !mounted || !warm || !root || typeof IntersectionObserver === "undefined") return;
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
  }, [open, mounted, first, end, list, session]);
  useAhead(
    open && warmTick
      ? () => {
          for (const at of inView.current.splice(0)) {
            const s = byAt.get(at);
            if (s) void warm?.(s).catch(() => {});
          }
        }
      : undefined,
    [open, warmTick],
  );
  const rows: ReactNode[] = [];
  if (mounted) {
    // Render a contiguous window plus the few steps with visible pictures
    // or a card. Preserve their local state while scrolling past them.
    const total = list.length + missing;
    const pinned = pictures.size || card?.open;
    const start = pinned ? 0 : Math.min(first, total);
    const limit = pinned ? total : Math.min(end, total);
    let gap = start;
    const spacer = () => {
      if (!gap) return;
      rows.push(<div key={"gap-" + rows.length} aria-hidden="true" className="step-gap" style={{ height: "calc(var(--step-height) * " + gap + ")" }} />);
      gap = 0;
    };
    for (let i = start; i < limit; i++) {
      const step = list[i];
      if ((i < first || i >= end) && !(step && (pictures.has(step.at) || (card?.open && card.step.at === step.at)))) {
        gap++;
        continue;
      }
      spacer();
      rows.push(step
        ? <WorkStep key={step.at} session={session} cwd={cwd} step={step} button={stepKey(step)} show={pictures.has(step.at)} toggle={() => togglePictures(step.at)} />
        : <div key={"missing-" + i} data-step-placeholder="" aria-hidden="true" className="flex h-7 shrink-0 items-center pointer-coarse:h-9"><span className="h-2 w-1/3 rounded-sm bg-fill" /></div>);
    }
    gap += total - limit;
    spacer();
  }
  // A quick second tap may hit a moving step before the browser has
  // applied this frame's scroll adjustment. Keep the original target.
  const onRevealClick = (event: MouseEvent<HTMLDivElement>) => {
    const box = event.currentTarget;
    if (!open || !event.detail || !box.hasAttribute("data-up")) return;
    const footer = box.querySelector<HTMLElement>("[data-collapse]");
    if (!footer || footer.contains(event.target as Node)) return;
    const bottom = engineOf(box)?.edgeOf(box) ?? footer.getBoundingClientRect().bottom;
    if (event.clientY < bottom - footer.offsetHeight || event.clientY > bottom) return;
    event.stopPropagation();
    event.preventDefault();
    shut();
  };
  return (
    <>
      <div ref={reveal} onClickCapture={onRevealClick} inert={!open || undefined} aria-hidden={!open || undefined} className="step-reveal" data-open={open ? "" : undefined}>
        <div className="min-w-0 shrink-0">
          {mounted && (
            <div ref={body} className="ml-0.75 flex min-w-0 flex-col overflow-hidden pl-3 shadow-[inset_1px_0_0_var(--edge)]">
              {rows}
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
          {mounted && (
            <button type="button" data-collapse="" onClick={shut} className={cn(ROW, "w-full shrink-0 cursor-pointer gap-1.5 text-left text-xs text-ink-4 outline-none select-none hover:text-ink-2 focus-visible:text-ink-2")}>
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
            <StepCard s={card.step} session={session} cwd={cwd} />
          </PopSurface>
        </Popover.Root>
      )}
    </>
  );
}

/** Image dimensions come with the summary. Only load the pixels on
 *  demand, using the result's own position, even for a cross-page result. */
function WorkStep({ step, session, cwd, button, show, toggle }: { show: boolean; toggle: () => void; step: Step; session: string; cwd?: string; button: ButtonHTMLAttributes<HTMLButtonElement> }) {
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
        <PictureToggle step={step} shown={show} toggle={toggle} />
      </div>
      {show && <div data-step-pictures=""><Pictures session={session} s={step} /></div>}
    </>
  );
}
