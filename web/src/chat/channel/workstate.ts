// The work key's state (workkey.tsx), pure for tests: who of a channel's agents is at work, and how.
// An agent is 回复中 while its turn runs, 后台 once its turn is over and tasks of its still run
// (Claude's background subagents and commands, Codex's subagents, dsh's jobs), else idle. A task
// just ended stays a moment, marked done, then goes.
import type { Session, Task, Wait } from "../../api/types.gen";
import type { Msg } from "./lib";
import { subagentsIn } from "../../store";
import { recordID } from "../../who";

export type Phase = "reply" | "back" | "idle";

/** Statuses of a turn going on: at work, compacting, or waiting on an answer in it. */
const TURN = new Set(["running", "compacting", "waiting"]);

/** The commands an agent waits on for channel (ir sh), as tasks for the bar. */
export function waitsIn(waits: Wait[] | null | undefined, channel: string): Task[] {
  if (!waits?.length || !channel) return [];
  const out: Task[] = [];
  for (const w of waits) {
    if (w.channel !== channel) continue;
    out.push({
      id: w.id,
      type: w.type || "shell",
      ...(w.description ? { description: w.description } : {}),
      ...(w.computer ? { now: w.computer } : {}),
      ...(w.since ? { since: w.since } : {}),
    });
  }
  return out;
}

/** An agent's phase by its session's status and tasks. */
export function phaseOf(st?: { status: string; tasks?: Task[] | null }): Phase {
  if (!st) return "idle";
  if (TURN.has(st.status)) return "reply";
  return st.tasks?.length ? "back" : "idle";
}

/** What a task is: a subagent, a shell command, or another sort. */
export function taskKind(t: Pick<Task, "type">): "agent" | "shell" | "task" {
  const k = (t.type ?? "").toLowerCase();
  if (k === "local_agent" || k === "remote_agent" || k.includes("subagent") || k === "agent") return "agent";
  if (k === "local_bash" || k.includes("shell") || k.includes("bash") || k === "exec" || k === "command" || k === "job") return "shell";
  return "task";
}

/** A task as the bar lists it: ended, when it was last seen running (it then stays DONE_FOR, marked done). */
export type Shown = Task & { ended?: number };

/** How long a task that ended stays in the bar, marked done. */
export const DONE_FOR = 4000;

/** The tasks to list now: those running, then those ended in the last DONE_FOR, in the order first
 *  seen. was: what was listed before (with ended ones); now: the agent's tasks now. */
export function settle(was: Shown[], now: Task[], at: number): Shown[] {
  const live = new Map(now.map((t) => [t.id, t]));
  const out: Shown[] = [];
  for (const t of was) {
    const n = live.get(t.id);
    if (n) out.push(n);
    else if (t.ended === undefined) out.push({ ...t, ended: at });
    else if (at - t.ended < DONE_FOR) out.push(t);
  }
  const seen = new Set(was.map((t) => t.id));
  for (const t of now) if (!seen.has(t.id)) out.push(t);
  return out;
}

/** Whether a list settled still has a task marked done that will go later. */
export const settling = (l: Shown[]) => l.some((t) => t.ended !== undefined);

/** One agent at work, as the bar draws it. */
export type Worker<A> = { a: A; phase: Phase; tasks: Shown[]; running: number };

/** The agents to show, in the channel's order: those at work (a turn, a task running or just
 *  ended); a chat of one agent alike (kumo, 2026-12-07: its turn showed no lamp in the bar). */
export function workers<A extends { session: string }>(agents: A[], phase: (a: A) => Phase, tasks: (a: A) => Shown[]): Worker<A>[] {
  const out: Worker<A>[] = [];
  for (const a of agents) {
    const p = phase(a);
    const ts = tasks(a);
    const running = ts.filter((t) => t.ended === undefined).length;
    if (p === "idle" && !ts.length) continue;
    out.push({ a, phase: p === "idle" && ts.length ? "back" : p, tasks: ts, running });
  }
  return out;
}

/** The faces shown folded: at most max (3 on a computer, 2 on a phone), the rest only counted. */
export const MAX = 3;
export const folded = <T>(ws: T[], max = MAX): { shown: T[]; more: number } => ({ shown: ws.slice(0, max), more: Math.max(0, ws.length - max) });

/** A subagent's own session, where the list has it: Claude's by the call that started it, or by
 *  its id ("agent-" and the task's: one gone on with after it stopped is a task of the call that
 *  went on with it, not the one that started it; kumo, 2026-12-04: it was listed twice); Codex's
 *  and dsh's by its id. */
export const subOf = (list: Session[] | undefined, parent: string, task: Pick<Task, "id" | "call">): Session | undefined =>
  list?.find((s) => s.subagent && ((!!task.call && s.parent === parent && s.call === task.call) || s.id === task.id || (s.parent === parent && s.id === `agent-${task.id}`)));

/** The subagents at work no task of their agent's stands for (the members' old 在干活的子代理,
 *  folded in: kumo, 2026-11-26), as tasks of the agent they are under. at: whether one works now (tree.ts working); name: its words. */
export function looseSubs(list: Session[] | undefined, agents: string[], tasks: (session: string) => Pick<Task, "id" | "call">[], at: (s: Session) => boolean, name: (s: Session) => string = (s) => s.title ?? ""): Map<string, Task[]> {
  const out = new Map<string, Task[]>();
  if (!agents.length) return out;
  for (const s of list ? subagentsIn(list) : []) {
    if (!s.parent) continue;
    const owner = s.parent;
    if (!agents.includes(owner) || !at(s)) continue;
    if (tasks(owner).some((t) => subOf([s], owner, t))) continue;
    const l = out.get(owner) ?? [];
    l.push({ id: s.id, type: "subagent", description: name(s), since: s.createdAt });
    out.set(owner, l);
  }
  return out;
}

/** The message an agent's turn is writing now: its last one being written or at work. rec: where
 *  its record is here (who.ts recordID: its session, a node's agent's "<node>/<session>"). */
export function writingOf(msgs: Msg[], rec: string, chNode?: string): Msg | undefined {
  for (let i = msgs.length - 1; i >= 0; i--) {
    const m = msgs[i]!;
    if (m.author.kind === "agent" && recordID(m.author.session, chNode || m.author.node) === rec && (m.writing || m.work?.running)) return m;
  }
  return undefined;
}

/** The messages of agents at work, being written or their work going on (writingOf's), of msgs; was,
 *  while they say the same of the work: a piece more of their words changes nothing here. */
export function atWork(msgs: Msg[], was?: Msg[]): Msg[] {
  const now = msgs.filter((m) => m.author.kind === "agent" && (m.writing || m.work?.running));
  return was && was.length === now.length && now.every((m, i) => sameWork(was[i]!, m)) ? was : now;
}
const sameWork = (a: Msg, b: Msg) =>
  a === b ||
  (a.n === b.n && !a.writing === !b.writing && a.time === b.time && !a.work === !b.work &&
    (["steps", "running", "tool", "at"] as const).every((k) => a.work?.[k] === b.work?.[k]) &&
    a.author.kind === "agent" && b.author.kind === "agent" && a.author.session === b.author.session && a.author.node === b.author.node);

/** What an agent's turn is at now, for its row (kumo + Neon, 2026-11-26, in place of 回复中):
 *  waiting on an answer, compacting, a call going on (its tool's name), thinking before its first,
 *  writing its words; else just running. m: the message it writes (writingOf). */
export type Stage = { kind: "need" | "compact" | "think" | "write" | "run" } | { kind: "tool"; tool: string };
export function stageOf(status: string | undefined, m?: Pick<Msg, "work" | "writing">): Stage {
  if (status === "waiting") return { kind: "need" };
  if (status === "compacting") return { kind: "compact" };
  const w = m?.work;
  if (w?.running) return w.steps && w.tool ? { kind: "tool", tool: w.tool } : w.steps ? { kind: "run" } : { kind: "think" };
  if (m?.writing) return { kind: "write" };
  return { kind: "run" };
}

/** A timer's words: m:ss, h:mm:ss past an hour. */
export function clockOf(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const ss = String(s % 60).padStart(2, "0");
  return h ? `${h}:${String(m).padStart(2, "0")}:${ss}` : `${m}:${ss}`;
}
