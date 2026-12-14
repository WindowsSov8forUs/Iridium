// The work key (kumo + Neon, 2026-11-26, in place of the floating work bar): in the channel's top
// bar, left of the members' key and drawn as it is, there only while one of its agents works: what its
// turn is at (思考中, a tool's name, 输出中, 待确认, 压缩中, else 运行中) while a turn runs, 后台 while only its background tasks do (Claude's subagents and commands sent
// to the background, Codex's subagents, dsh's jobs). Folded it is one shape whatever the count: the
// faces of those at work overlapped (3 on a computer, 2 on a phone), how many they are, a tiny faint
// dot breathing; it grows only with the count. Pressed, the top bar's own panel: each agent a group,
// its row (what its turn is at, or 后台, and how long; pressed, its tasks folded; ⌖ to the message
// it writes; ■ stops the turn), its
// tasks under it (sort, what, steps, how long; ■ where the agent stops one alone; a subagent's
// pressed, its record in a window over the page, recordwindow.tsx). The members' old 在干活的子代理 are its tasks too. A task ended stays a
// moment, marked done. A stop key asks once (确认停止) before it stops. A chat of one agent has it
// too, its turn at work (kumo, 2026-12-07).
import { Menu } from "@base-ui/react/menu";
import { Bot, ChevronRight, ListChecks, LocateFixed, Square, SquareTerminal } from "lucide-react";
import { useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { api } from "../../api/client";
import type { ChannelMembers, Session, SessionState, Status } from "../../api/types.gen";
import { t } from "../../i18n";
import { setCapsulePulse } from "../../mobilecapsule";
import { isFar } from "../../node";
import { useNodeRow } from "../../noderows";
import { useList } from "../../store";
import { working } from "../../tree";
import { errText, toast } from "../../toast";
import { useAhead } from "../../prefetch";
import { cn, Lamp, MenuPortal, PHONE, Tip, useMedia } from "../../ui";
import { stopTurn } from "../live";
import { recordAhead, showRecord } from "../recordopen";
import { subName } from "../subwork";
import { MemberFace } from "./face";
import { mayAct, useFarAgents, useStates } from "./gate";
import { heldLog } from "./log";
import { seek } from "./seek";
import { recordOf, selfNode } from "../../who";
import { ITEM, POPUP } from "./invite";
import { agentRow, worksFor, type AgentRow, type Msg } from "./lib";
import { clockOf, DONE_FOR, folded, looseSubs, phaseOf, settle, settling, stageOf, subOf, taskKind, workers, writingOf, type Stage, type Shown, type Worker } from "./workstate";

/** What the channel's page lends the key while its conversation is drawn: its agents (a node's
 *  channel's, its node's) and their states by where each one's record is (who.ts recordOf: its
 *  session, a node's agent's "<node>/<session>", as chats.ts nodeStateAhead carries it), its
 *  messages, its way to one of them; may: the one looking may stop; solo: one agent. */
export type WorkLent = { agents: AgentRow[]; stateAt: (session: string) => SessionState | undefined; msgs: Msg[]; jump: (n: number) => void; may: boolean; solo: boolean };
const lent = new Map<string, WorkLent>();
const heard = new Set<() => void>();
const tell = () => heard.forEach((f) => f());
/** The page lends this at each of its draws. */
export function lendWork(channel: string, l: WorkLent) {
  lent.set(channel, l);
  tell();
}
/** The page gone: the key with it. */
export function unlendWork(channel: string) {
  if (lent.delete(channel)) tell();
}
const hear = (f: () => void) => (heard.add(f), () => void heard.delete(f));
const useLent = (channel: string) => useSyncExternalStore(hear, () => lent.get(channel));

/** Now, again each second while on. */
function useNow(on: boolean): number {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!on) return;
    setNow(Date.now());
    const id = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(id);
  }, [on]);
  return now;
}

/** A state at work elsewhere, as it stands here: its tasks alone. */
const idleHere = (st: SessionState | undefined) => st && { status: "idle", tasks: st.tasks };

/** Those at work in the channel and their tasks, those just ended kept DONE_FOR. */
function useWorkers(id: string, l: WorkLent | undefined, list: Session[] | undefined) {
  const [, redraw] = useState(0);
  // The tasks listed, by session, those just ended with them; when each was first seen, for one
  // that does not say when it began, and when each turn was.
  const kept = useRef(new Map<string, Shown[]>());
  const seen = useRef(new Map<string, number>());
  const at = Date.now();
  const first = (k: string) => seen.current.get(k) ?? (seen.current.set(k, at), at);
  const agents = l?.agents ?? [];
  const stateAt = l?.stateAt ?? (() => undefined);
  const own = (s: string) => stateAt(s)?.tasks ?? [];
  // Its subagents at work no task stands for (not in a chat of one: only its background shows).
  const loose = l && !l.solo ? looseSubs(list, agents.map(recordOf), own, (s) => working(s, list?.find((x) => x.id === s.parent), at), subName) : new Map();
  const tasksOf = (a: AgentRow) => {
    const rec = recordOf(a);
    const now = [...own(rec), ...(loose.get(rec) ?? [])];
    const ls = settle(kept.current.get(rec) ?? [], now, at);
    kept.current.set(rec, ls);
    return ls.map((x) => (x.since ? x : { ...x, since: first(`${rec} ${x.id}`) }));
  };
  // One at work for another channel shows here by its background tasks alone (worksFor).
  const here = (a: AgentRow) => {
    const r = list?.find((x) => x.id === recordOf(a));
    return !r || worksFor(r, id);
  };
  const ws = l ? workers(agents, (a) => phaseOf(here(a) ? stateAt(recordOf(a)) : idleHere(stateAt(recordOf(a)))), tasksOf) : [];
  // One just ended goes DONE_FOR after: drawn again then.
  const ending = ws.some((w) => settling(w.tasks));
  useEffect(() => {
    if (!ending) return;
    const tm = setTimeout(() => redraw((n) => n + 1), DONE_FOR / 4);
    return () => clearTimeout(tm);
  });
  const since = (w: Worker<AgentRow>) => {
    const rec = recordOf(w.a);
    const m = l && writingOf(l.msgs, rec);
    return m?.work?.at ?? m?.time ?? first(`turn ${rec} ${stateAt(rec)?.proc ?? 0}`);
  };
  return { ws, since };
}

/** The key, left of the members' key, and its panel. */
export function WorkKey({ id, members }: { id: string; members?: ChannelMembers }) {
  const lentDirect = useLent(id);
  const list = useList();
  const phone = useMedia(PHONE);
  // Synchronous Frame-0 fallback when switching channels before ChannelPage's layout effect lends
  // its live view: keeps WorkKey and its green lamp stable across switches without unmounting.
  const far = isFar(id);
  const farRow = useNodeRow(far ? id : undefined);
  const row = list?.find((x) => x.id === id) ?? farRow;
  const seedAgents = useMemo(() => {
    if (lentDirect) return [];
    const fromMembers = (members?.members ?? []).flatMap((m) => (m.session ? [{ session: m.session, agent: m.agent, nick: m.shown || m.nick }] : []));
    if (fromMembers.length) return fromMembers;
    return far ? [] : (row?.agents ?? []);
  }, [lentDirect, members, row, far]);
  const sessions = useMemo(() => seedAgents.map((a) => a.session), [seedAgents]);
  const states = useStates(sessions);
  const { rows: farAgents, recs: farRecs, states: farStates } = useFarAgents(id, lentDirect ? undefined : members);
  const fallback = useMemo<WorkLent | undefined>(() => {
    if (lentDirect) return undefined;
    const agents = far
      ? farAgents
      : seedAgents.map((a, i) => agentRow(a.session, members?.members.find((x) => x.session === a.session), states[i], list?.find((x) => x.id === a.session), a));
    if (!agents.length) return undefined;
    const stateAt = (rec: string) => {
      const i = sessions.indexOf(rec);
      if (i >= 0) return states[i];
      const j = farRecs.indexOf(rec);
      return j >= 0 ? farStates[j] : undefined;
    };
    const msgs = heldLog(id)?.msgs ?? [];
    return { agents, stateAt, msgs, jump: (n) => seek(id, n), may: mayAct(members), solo: agents.length === 1 };
  }, [lentDirect, far, farAgents, farRecs, farStates, seedAgents, members, states, list, sessions, id]);
  const l = lentDirect ?? fallback;
  const { ws, since } = useWorkers(id, l, list);
  const [openId, setOpenId] = useState<string | null>(null);
  const on = ws.length > 0;
  const open = on && openId === id;
  const prevId = useRef(id);
  const switched = prevId.current !== id;
  useLayoutEffect(() => {
    prevId.current = id;
  }, [id]);
  const now = useNow(open);

  const asking = l
    ? l.agents.flatMap((a) => {
        const st = l.stateAt(recordOf(a));
        const asks = st?.asks ?? [];
        if (asks.length) return asks.map((ask) => ({ who: a.nick || a.name, kind: ask.kind }));
        return st?.status === "waiting" ? [{ who: a.nick || a.name, kind: "permission" }] : [];
      })
    : [];
  const primary = l && ws[0];
  const primaryRec = primary ? recordOf(primary.a) : "";
  const primaryMsg = primary && l ? writingOf(l.msgs, primaryRec) : undefined;
  const primaryStage = primary && l
    ? primary.phase === "reply"
      ? stageWord(stageOf(l.stateAt(primaryRec)?.status, primaryMsg))
      : t("bar.back", { n: primary.running })
    : "";
  const primaryStatus: Status = primary && l
    ? primary.phase === "reply"
      ? ((l.stateAt(primaryRec)?.status as Status) ?? (primary.a.status as Status))
      : "running"
    : "running";
  const primarySteps = primary && primary.phase === "reply" ? (primaryMsg?.work?.steps || 0) : 0;
  const primaryWho = primary ? primary.a.nick || primary.a.name : "";
  const primaryMore = ws.length > 1 ? ws.length - 1 : 0;
  const jumpRef = useRef<(() => void) | undefined>(undefined);
  jumpRef.current = primaryMsg && l ? () => l.jump(primaryMsg.n) : undefined;
  const askKind = asking[0]?.kind;
  const askLabel = askKind === "plan" ? t("need.ask.plan") : askKind === "question" ? t("need.ask.question") : t("bar.need");
  const askWho = asking[0]?.who ?? "";

  useEffect(() => {
    if (!asking.length && !primary) {
      setCapsulePulse(id, null);
      return;
    }
    setCapsulePulse(id, {
      asks: asking.length ? { count: asking.length, who: askWho, label: askLabel, jump: () => jumpRef.current?.() } : undefined,
      work: primary
        ? {
            status: primaryStatus,
            who: primaryWho,
            stage: primaryStage,
            steps: primarySteps || undefined,
            more: primaryMore || undefined,
            jump: () => jumpRef.current?.(),
          }
        : undefined,
    });
  }, [id, asking.length, askWho, askLabel, !!primary, primaryStatus, primaryWho, primaryStage, primarySteps, primaryMore]);

  useEffect(() => () => setCapsulePulse(id, null), [id]);

  if (!l || !on) return null;
  const { shown: faces } = folded(ws, phone ? 2 : 3);
  const label = t("bar.label");
  return (
    <Menu.Root open={open} onOpenChange={(v) => setOpenId(v ? id : null)}>
      <Tip label={label} side="bottom">
        <Menu.Trigger
          render={
            <button
              type="button"
              aria-label={`${label} ${ws.length}`}
              className={cn(
                !switched && "g-fade",
                "g-press flex h-8 items-center rounded-md text-ink-2 hover:g-picked hover:text-ink data-popup-open:g-picked pointer-coarse:h-10",
                phone ? "gap-0.5 px-1" : "gap-1 px-2",
              )}
            >
              <span className="flex items-center">
                {faces.map((w, i) => (
                  <span
                    key={recordOf(w.a)}
                    className={cn("relative grid rounded-face ring-paper", phone ? "ring-[1.5px]" : "ring-2")}
                    style={{ marginLeft: i ? (phone ? -7 : -5) : 0, zIndex: 3 - i }}
                  >
                    <MemberFace member={w.a.member} name={w.a.nick || w.a.name} avatar={w.a.avatar} agent={w.a.agent} node={w.a.node} size={phone ? 17 : 18} />
                    {/* Its lamp on the face's lower right, as a face's anywhere (kumo, 2026-11-26: not
                        after the count, not grey): its turn's status; only background, at work.
                        One of another Iridium's has its node's badge there: the lamp at its upper right. */}
                    <span className={cn("absolute -right-0.5 grid scale-75 rounded-full bg-paper p-px", w.a.node && w.a.node !== selfNode() ? "-top-0.5" : "-bottom-0.5")}>
                      <Lamp status={w.phase === "reply" ? (w.a.status as Status) : "running"} still />
                    </span>
                  </span>
                ))}
              </span>
              <span className="text-xs tabular-nums">{ws.length}</span>
            </button>
          }
        />
      </Tip>
      <MenuPortal>
        <Menu.Positioner side="bottom" align="end" sideOffset={6} collisionPadding={8} className="z-50">
          <Menu.Popup finalFocus={false} className={cn(POPUP, "no-bar flex max-h-[min(calc(480px*var(--s)),50dvh,var(--available-height))] flex-col overflow-y-auto p-1.5", phone ? "w-[calc(100vw-16px)]" : "w-[min(calc(400px*var(--s)),calc(100vw-16px))]")}>
            <div className="g-stagger flex flex-col">
              {ws.map((w) => {
                const rec = recordOf(w.a);
                // Only to the message its turn writes now; none yet, no key (its room kept).
                const m = writingOf(l.msgs, rec);
                return <Group key={rec} w={w} now={now} since={since(w)} may={l.may} stage={stageOf(l.stateAt(rec)?.status, m)} jump={m ? () => l.jump(m.n) : undefined} record={(task) => subOf(list, rec, task)} />;
              })}
            </div>
          </Menu.Popup>
        </Menu.Positioner>
      </MenuPortal>
    </Menu.Root>
  );
}

/** A stop key that asks once: pressed, it turns red and says 确认停止; pressed again, it stops.
 *  Put away with the panel, or a while after, it asks again. */
function StopSure({ label, run }: { label: string; run: () => Promise<unknown> }) {
  const [armed, setArmed] = useState(false);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (!armed) return;
    const id = setTimeout(() => setArmed(false), 4000);
    return () => clearTimeout(id);
  }, [armed]);
  return (
    <button
      type="button"
      aria-label={armed ? t("bar.sure") : label}
      disabled={busy}
      onClick={(e) => {
        e.stopPropagation();
        if (!armed) return setArmed(true);
        setArmed(false);
        setBusy(true);
        void run().finally(() => setBusy(false));
      }}
      onBlur={() => setArmed(false)}
      className={cn("g-press grid h-6 shrink-0 place-items-center rounded-md text-xs outline-none disabled:opacity-40 pointer-coarse:h-8", armed ? "g-picked px-2 text-err" : "w-6 text-ink-3 hover:g-picked hover:text-ink pointer-coarse:w-8")}
    >
      {armed ? t("bar.sure") : <Square size={10} fill="currentColor" />}
    </button>
  );
}

/** The key's room where a row has none, so the timers stand in one column. */
const NoKey = () => <span aria-hidden className="w-6 shrink-0 pointer-coarse:w-8" />;

const TIMER = "w-[7ch] shrink-0 text-right text-xs text-ink-4 tabular-nums";
const ROW = "flex min-w-0 items-center gap-1";

const kindIcon = { agent: Bot, shell: SquareTerminal, task: ListChecks } as const;
const kindWord = { agent: "bar.agent", shell: "bar.shell", task: "bar.task" } as const;

/** A stage's words: the tool's own name while a call goes on. */
const stageWord = (st: Stage) => (st.kind === "tool" ? st.tool : t(`bar.${st.kind}`));

/** One agent's group in the panel: its row, then its tasks. The row itself only folds its tasks
 *  (none, it is no key at all); going to its message and stopping it are keys of their own at its
 *  right (kumo + Neon, 2026-11-26: the whole row a jump was too easy to press). */
function Group({ w, now, since, may, stage, jump, record }: { w: Worker<AgentRow>; now: number; since: number; may: boolean; stage: Stage; jump?: () => void; record: (t: Shown) => Session | undefined }) {
  const replying = w.phase === "reply";
  const [shut, setShut] = useState(false);
  const folds = w.tasks.length > 0;
  const body = (
    <>
      <MemberFace member={w.a.member} name={w.a.nick || w.a.name} avatar={w.a.avatar} agent={w.a.agent} node={w.a.node} size={18} />
      <span className="min-w-0 truncate font-medium text-ink">{w.a.nick || w.a.name}</span>
      {folds && <ChevronRight size={13} aria-hidden className={cn("-ml-1 shrink-0 text-ink-4 transition-transform duration-(--dur-2)", !shut && "rotate-90")} />}
      <span key={replying ? stageWord(stage) : "back"} className="g-fade min-w-0 shrink-[2] truncate text-sm text-ink-3">
        {replying ? stageWord(stage) : t("bar.back", { n: w.running })}
      </span>
      <span className="flex-1" />
      {replying && <span className={TIMER}>{clockOf(now - since)}</span>}
    </>
  );
  return (
    <>
      <div className={ROW}>
        {folds ? (
          <Menu.Item closeOnClick={false} onClick={() => setShut((v) => !v)} aria-expanded={!shut} className={cn(ITEM, "min-w-0 flex-1 gap-2")}>
            {body}
          </Menu.Item>
        ) : (
          <div className={cn(ITEM, "min-w-0 flex-1 gap-2 data-highlighted:bg-transparent")}>{body}</div>
        )}
        {replying && jump ? (
          <Tip label={t("bar.locate")} side="top">
            <Menu.Item aria-label={t("bar.locate")} onClick={jump} className="g-press grid size-6 shrink-0 place-items-center rounded-md text-ink-3 outline-none data-highlighted:g-picked-in data-highlighted:text-ink pointer-coarse:size-8">
              <LocateFixed size={13} aria-hidden />
            </Menu.Item>
          </Tip>
        ) : (
          <NoKey />
        )}
        {replying && may ? <StopSure label={t("bar.stop")} run={() => stopTurn(recordOf(w.a))} /> : <NoKey />}
      </div>
      {!shut && w.tasks.map((x) => <TaskRow key={x.id} session={recordOf(w.a)} task={x} now={now} may={may} sub={record(x)} />)}
    </>
  );
}

/** A task's row, under its agent's: its sort, what it does, its steps, how long; a subagent's
 *  with a session of its own (sub) opens its record in the record's window (recordopen.ts),
 *  fetched ahead as the row is drawn and pointed at. */
function TaskRow({ session, task, now, may, sub }: { session: string; task: Shown; now: number; may: boolean; sub?: Session }) {
  const id = sub?.id;
  const keys = useAhead(id ? () => void recordAhead(id) : undefined, [id]);
  const open = sub && (() => showRecord(sub.id, subName(sub)));
  const kind = taskKind(task);
  const Icon = kindIcon[kind];
  const done = task.ended !== undefined;
  const body: ReactNode = (
    <>
      <Icon size={14} aria-hidden className="shrink-0 text-ink-3" />
      <span className="shrink-0 text-sm text-ink-2">{t(kindWord[kind])}</span>
      <span className="min-w-[3rem] flex-auto truncate text-sm text-ink-3">{task.description}</span>
      {/* Its steps where the agent says, what it is at after them, given up first where the row is narrow. */}
      {!done && !!task.steps && <span className="shrink-0 text-xs text-ink-4 tabular-nums">{t("bar.steps", { n: task.steps })}</span>}
      {!done && !!task.now && <span className="min-w-0 shrink-[4] truncate text-xs text-ink-4">{task.now}</span>}
      <span className={cn(TIMER, done && "text-ink-3")}>{done ? t("bar.done") : clockOf(now - (task.since ?? now))}</span>
    </>
  );
  return (
    <div data-done={done || undefined} className={cn(ROW, "wb-task")}>
      {/* One whose record is not here to open (a subagent at another computer) is not pressed, but
          drawn as one that is: not faded as a key that cannot be (kumo, 2026-12-03). */}
      <Menu.Item disabled={!open || done} onClick={open} {...keys} className={cn(ITEM, "min-w-0 flex-1 gap-2 pl-8 data-disabled:data-highlighted:bg-transparent", !open && !done && "data-disabled:opacity-100")}>
        {body}
      </Menu.Item>
      <NoKey />
      {task.stop && may && !done ? (
        <StopSure
          label={t("bar.stop")}
          run={() =>
            api.stopTask(session, task.id).then(
              () => {},
              (e) => void toast(t("err.stop"), { error: true, description: errText(e) }),
            )
          }
        />
      ) : (
        <NoKey />
      )}
    </div>
  );
}
