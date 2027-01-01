// The channels held while another is on screen, kept as they would be drawn (kumo, 2026-12-23: 后台
// 跑的一点进去高度重新计算): what is said there put in as it comes, and the steps of its agents'
// lines read, so that going back to one draws it at its full height at once. A channel on screen
// hears its own (page.tsx) and its lines read theirs (work.tsx).
import { api, ApiError, queryClient, type ChannelMessage } from "../../api/client";
import type { Me } from "../../api/types.gen";
import { mayWarm } from "../../chats";
import { canUseHost } from "../../data";
import { events } from "../../stream";
import { farNode } from "../../node";
import { recordID } from "../../who";
import { readSteps, seedSpans, spanBlocks, spanKey, spanWhole, stepsOf } from "../spans";
import type { Msg } from "./lib";
import { heldLog, onChannelLog, type Told } from "./log";
import { doneBefore, wordsBefore, workRuns } from "./rows";

/** How long what was said waits to be put in: a message being written comes a dozen times a second,
 *  the whole of it each time, and only its latest counts. */
const SOON = 1_000;
/** How many of its newest messages have their steps read: a tall screen of them. */
const LAST = 40;
/** How often the steps of work still going on are read. */
const AGAIN = 4_000;

const said = new Map<string, Map<string, { m: ChannelMessage; told: Told }>>();
let soon: ReturnType<typeof setTimeout> | undefined;

events.add((e) => {
  if ((e.type !== "message-created" && e.type !== "message-updated" && e.type !== "message-deleted") || !e.channel || !e.message) return;
  const id = e.channel.id;
  const log = heldLog(id);
  if (!log || log.shown) return;
  const mine = said.get(id) ?? new Map<string, { m: ChannelMessage; told: Told }>();
  said.set(id, mine);
  const was = mine.get(e.message.id);
  mine.set(e.message.id, { m: { ...e.message, _data: { ...e._data, ...e.message._data } }, told: e.type === "message-updated" && was ? was.told : e.type });
  soon ??= setTimeout(() => {
    soon = undefined;
    for (const x of [...said.keys()]) putIn(x);
  }, SOON);
});

/** Puts in what was said in channel id since. */
function putIn(id: string) {
  const mine = said.get(id);
  if (!mine) return;
  said.delete(id);
  const log = heldLog(id);
  for (const { m, told } of mine.values()) log?.heard(m, told, false);
}

/** Channel id is about to be drawn (its row pointed at, pressed): all said there put in now, and
 *  the steps of its lines read now, those of work still going on too. */
export function overheard(id: string) {
  putIn(id);
  const log = heldLog(id);
  if (!log || log.shown) return;
  for (const s of lineSpans(log.msgs, farNode(id))) if (s.to === undefined) notBefore.delete(waitKey(s));
  want(id);
}

type LineSpan = { session: string; from: number; to?: number; steps?: number };

/** Where in its agent's record the lines of the newest of msgs have their steps, as each line reads
 *  them (page.tsx AgentLine, work.tsx WorkLine): up to where, or how many so far while it goes on. */
export function lineSpans(msgs: readonly Msg[], chNode?: string): LineSpan[] {
  const runs = workRuns(msgs), before = wordsBefore(msgs), done = doneBefore(msgs);
  return msgs.slice(-LAST).flatMap((m): LineSpan[] => {
    if (m.author.kind !== "agent") return [];
    const session = recordID(m.src?.session ?? m.author.session, chNode || m.author.node);
    const { src } = m, run = runs.get(m.n), first = before.get(m.n);
    const to = run && !run.running && run.to !== undefined && run.to > run.from ? run.to : undefined;
    return [
      ...(!m.work && !done.has(m.n) && src?.from !== undefined && src.to ? [{ session, from: src.from, to: src.to }] : []),
      ...(m.work && first ? [{ session, from: first.from, to: first.to }] : []),
      ...(run?.steps ? [{ session, from: run.from, ...(to !== undefined ? { to } : { steps: run.steps }) }] : []),
    ];
  });
}

/** The channels whose lines are to be looked at. */
const due = new Set<string>();
/** When steps may be asked for next: those of work going on, AGAIN after the last time; those that
 *  were refused, never (their line asks once it is drawn, and says so). */
const notBefore = new Map<string, number>();
const waitKey = (s: LineSpan) => `${spanKey(s.session, s.from)} ${s.to ?? ""}`;
let reading = false;

function want(id: string) {
  due.add(id);
  void read();
}
onChannelLog(want);
if (typeof document !== "undefined") document.addEventListener("visibilitychange", () => void read());

/** Reads them one after another, at low priority, while the page is in view. */
async function read() {
  if (reading) return;
  reading = true;
  try {
    for (const id of due) {
      if (!mayWarm() || !canUseHost(queryClient.getQueryData<Me>(["me"]))) return;
      due.delete(id);
      const log = heldLog(id);
      if (!log || log.shown) continue;
      const need = lineSpans(log.msgs, farNode(id)).reverse().filter((s) => !spanWhole(s.session, s.from, s.to) && (notBefore.get(waitKey(s)) ?? 0) <= Date.now());
      if (!need.length) continue;
      for (const s of need) if (s.to === undefined) notBefore.set(waitKey(s), Date.now() + AGAIN);
      const work = await api.channelWork(id, { limit: LAST }, { priority: "low" } as RequestInit).catch(() => undefined);
      if (Array.isArray(work) && work.length) seedSpans(work);
      for (const s of need) {
        const key = waitKey(s);
        const satisfied = s.to !== undefined ? spanWhole(s.session, s.from, s.to) : stepsOf(spanBlocks(s.session, s.from) ?? [], false).length >= (s.steps ?? 0);
        if (satisfied) continue;
        await readSteps(s.session, s.from, s.to, s.steps, { low: true }).catch((e: unknown) => void notBefore.set(key, e instanceof ApiError ? Infinity : Date.now() + AGAIN));
      }
    }
  } finally {
    reading = false;
  }
}
