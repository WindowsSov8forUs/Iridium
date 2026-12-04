// A session's record, read only: what its agent was given, what it wrote, the steps it took, in
// order, live while it runs. Drawn by the record's page (chat.tsx TranscriptView: a subagent's
// opened by its address, one elsewhere, ?record=1) and by the record's window (recordwindow.tsx,
// docs/relay.md "要改成的样子" 3), from the same parts.
import { keepPreviousData } from "@tanstack/react-query";
import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery } from "../api/query";
import type { Device, Session, SessionState as LiveSession } from "../api/types.gen";
import { firstScreen, fresh, stateAhead, type Chat, type Draft as Drafted } from "../chats";
import { LOCAL_ME, useMe, useWhoList, useWorkspaces } from "../data";
import { useList, useSession } from "../store";
import { drafts, opened } from "../stream";
import { Activity } from "./atwork";
import { renameOnly } from "./cmd";
import { SystemPrompt } from "./context";
import { Crash } from "./crash";
import { folded, foldKey } from "./fold";
import { givenOf } from "./given";
import { injectionsQ, lastIn } from "./recordopen";
import { Draft } from "./markdown";
import { sourceOf, withDevice } from "./refs";
import { Said } from "./said";
import { Stick } from "./stick";

const BUSY = new Set(["running", "compacting", "starting", "waiting"]);
const turning = (s: { status: string }) => BUSY.has(s.status);
const ghostOf = (row: Session): LiveSession => ({ ...row, asks: [], tasks: [], queue: [], end: 0, proc: -1 });
const renamesDraft = (d: Drafted) => !!d.tool && renameOnly({ name: d.tool.name, input: d.text });

/** Session id's record, kept in chat: its newest page asked for unless it came lately, the
 *  blocks since as its turns end, its drafts as they come; its state, its row, whether it is gone;
 *  what it was given. */
export function useRecord(id: string, chat: Chat) {
  const list = useList();
  const row = list?.find((x) => x.id === id);
  const real = useSession(id);
  const ghost = useMemo(() => row && ghostOf(row), [row]);
  const s = real ?? ghost;
  const [lost, setLost] = useState(false);
  useEffect(() => {
    if (!real) void stateAhead(id).then((there) => !there && setLost(true));
  }, [id]);
  const had = useRef(false);
  if (real) had.current = true;
  else if (had.current && !lost) setLost(true);
  if (real && lost) setLost(false);
  const log = chat.log;
  const [, redraw] = useState(0);
  const changed = () => redraw((n) => n + 1);

  useEffect(() => {
    let live = true;
    const more = () => void (log.loaded ? log.newer() : firstScreen(id, chat, undefined, true).then(() => (log.loaded ? undefined : log.newer()))).then(() => live && changed(), () => {});
    if (!fresh(log.came)) more();
    const hear = (d: { session: string }) => d.session === id && (log.wrote(d as never), changed());
    const back = () => (log.dropDrafts(), more());
    drafts.add(hear);
    opened.add(back);
    return () => {
      live = false;
      drafts.delete(hear);
      opened.delete(back);
    };
  }, [id]);

  const end = s?.end ?? 0;
  useEffect(() => {
    if (!log.loaded || end <= log.end) return;
    if (!log.fromTail(s?.tail)) return void log.newer().then(changed, () => {});
    changed();
  }, [end, log.loaded]);
  useEffect(() => void (real && (log.procIs(real.proc), changed())), [real?.proc]);

  const busy = !!s && turning(s);
  const wasBusy = useRef(busy);
  useEffect(() => {
    if (wasBusy.current && !busy) {
      const upTo = log.mark();
      void log.newer().then(() => (log.dropDrafts(upTo), changed()), () => {});
    }
    wasBusy.current = busy;
  }, [busy]);

  // What its agent was given, kept (given.ts).
  const injections = useQuery({ ...injectionsQ(id, lastIn(log.blocks)), placeholderData: keepPreviousData, meta: { inside: true } });
  const given = useMemo(() => givenOf(injections.data), [injections.data]);
  return { s, row, list, lost, chat, log, changed, busy, given };
}

export type Rec = ReturnType<typeof useRecord>;

/** The record drawn, scrolled as a conversation is (stick.tsx): from its newest, older pages as
 *  it is gone up. asGiven: every block its agent was given drawn as given, where that is kept
 *  (the window); else only a channel member's (given.ts givenOf's verbatim). left: a person's
 *  words on the left, as a record's (forwardpage.tsx). top, bottom: room kept at its ends. */
export function RecordBody({ id, r, asGiven, left, top, bottom, onJump }: { id: string; r: Rec & { s: LiveSession }; asGiven?: boolean; left?: boolean; top: number; bottom: number; onJump: (id: string) => void }) {
  const { s, row, list, log, chat, changed, busy, given } = r;
  const me = useMe().data;
  const self = me ?? LOCAL_ME;
  const terminals = useWhoList();
  const workspaces = useWorkspaces().data;
  const scroller = useRef<HTMLDivElement>(null);
  const shown = useMemo(() => folded(log.blocks, busy), [log.blocks, busy]);
  const verbatim = asGiven || given.verbatim;
  const givenAt = (b: { id?: string }) => (b.id ? given.byInput.get(b.id) : undefined);
  const cwd = s.cwd ?? row?.cwd ?? "";
  const running = shown.flatMap((b) => (b.kind === "running" ? [b.tool] : []));
  const rows = shown.filter((b) => b.kind !== "running");
  const textDrafts = log.drafts.filter((d) => !d.tool && d.text.trim());
  const toolDrafts = log.drafts.filter((d) => d.tool && !renamesDraft(d));
  const source = (b: { from?: string; fromTerminal?: string; fromDevice?: Device }) => withDevice(sourceOf(b.from, b.fromTerminal, self, terminals, list ?? [], workspaces ?? [], s), b.fromDevice);
  const grew = `${log.blocks.at(-1)?.at} ${log.drafts.length} ${log.drafts.at(-1)?.text.length}`;
  return (
    <Stick scroller={scroller} tail={grew} older={() => log.older()} draw={changed} place={chat.place} bottom={bottom} style={{ paddingTop: top, paddingBottom: bottom + 20 }}>
      <div data-column className="mx-auto flex max-w-(--chat-w) flex-col gap-5 px-4 sm:px-6">
        {/* Its system prompt, as given, where its record is read to its start. */}
        {verbatim && given.system && log.loaded && !log.more && <SystemPrompt text={given.system} />}
        {rows.map((b) => (
          <Said key={b.kind === "fold" ? (foldKey(b.steps) ?? b.at) : b.at} b={b} session={id} cwd={cwd} source={source} onJump={onJump} given={verbatim ? givenAt : undefined} left={left ? () => true : undefined} />
        ))}
        {textDrafts.map((d) => (
          <div key={`${d.proc}.${d.n}`} className="g-fade min-w-0 pr-6">
            <Draft text={d.text} live={!d.whole && busy} />
          </div>
        ))}
        {log.loaded && busy && <Activity calls={toolDrafts} running={running} cwd={cwd} quiet={s.status !== "waiting" && !textDrafts.some((d) => !d.whole)} grew={grew} under />}
        {s.status === "error" && s.error && <Crash error={s.error} />}
      </div>
    </Stick>
  );
}
