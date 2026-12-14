// A session's record, read only: what its agent was given, what it wrote, the steps it took, in
// order, live while it runs. Drawn by the record's page (chat.tsx TranscriptView: a subagent's
// opened by its address) and by the record's window (recordwindow.tsx, docs/route.md), from the
// same parts.
import { keepPreviousData } from "@tanstack/react-query";
import { Fragment, useEffect, useMemo, useRef, useState } from "react";
import { useQuery } from "../api/query";
import type { Device, Session, SessionState as LiveSession } from "../api/types.gen";
import { firstScreen, fresh, nodeStateAhead, stateAhead, type Chat, type Draft as Drafted } from "../chats";
import { NO_ME, useMe, useWhoList, useWorkspaces } from "../data";
import { t } from "../i18n";
import { useList, useSession } from "../store";
import { isFar } from "../node";
import { drafts, opened } from "../stream";
import { selfNode } from "../who";
import { Activity } from "./atwork";
import { renameOnly } from "./cmd";
import { SystemPrompt } from "./context";
import { Crash } from "./crash";
import { folded, foldKey } from "./fold";
import { givenOf, inlineInjections, matchGiven, type GivenEntry } from "./given";
import { injectionsQ, lastIn } from "./recordopen";
import { Draft } from "./markdown";
import { sourceOf, withDevice } from "./refs";
import { GivenText, Said } from "./said";
import { Stick } from "./stick";

const BUSY = new Set(["running", "compacting", "starting", "waiting"]);
const turning = (s: { status: string }) => BUSY.has(s.status);
const ghostOf = (row: Session): LiveSession => ({ ...row, asks: [], tasks: [], queue: [], end: 0, proc: -1 });
const renamesDraft = (d: Drafted) => !!d.tool && renameOnly({ name: d.tool.name, input: d.text });

/** Session id's record, kept in chat: its newest page asked for unless it came lately, the
 *  blocks since as its turns end, its drafts as they come; its state, its row, whether it is gone;
 *  what it was given, where it is drawn as given (asGiven: the 上下文 window). */
export function useRecord(id: string, chat: Chat, asGiven = false) {
  const list = useList();
  const row = list?.find((x) => x.id === id);
  const real = useSession(id);
  const ghost = useMemo(() => row && ghostOf(row), [row]);
  const s = real ?? ghost;
  const [lost, setLost] = useState(false);
  useEffect(() => {
    if (!real) void (isFar(id) ? nodeStateAhead(id) : stateAhead(id)).then((there) => !there && setLost(true));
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
    // A node's agent's record (recordopen.ts): read through its node alone, no first screen here.
    const more = () => void (log.loaded || isFar(id) ? log.newer() : firstScreen(id, chat, undefined, true).then(() => (log.loaded ? undefined : log.newer()))).then(() => live && changed(), () => {});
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
      log.unthink();
      const upTo = log.mark();
      void log.newer().then(() => (log.dropDrafts(upTo), changed()), () => {});
    }
    wasBusy.current = busy;
  }, [busy]);

  // What its agent was given, kept (given.ts).
  const injections = useQuery({ ...injectionsQ(id, lastIn(log.blocks)), enabled: asGiven, placeholderData: keepPreviousData, meta: { inside: true } });
  const given = useMemo(() => givenOf(injections.data), [injections.data]);
  return { s, row, list, lost, chat, log, changed, busy, given };
}

export type Rec = ReturnType<typeof useRecord>;

/** The record drawn, scrolled as a conversation is (stick.tsx): from its newest, older pages as
 *  it is gone up. asGiven: every block its agent was given drawn as given, where that is kept,
 *  its system prompt at the top (the 上下文 window; kumo, 2026-12-06: no more on its page). left: a person's
 *  words on the left, as a record's (forwardpage.tsx). plain: as its agent had it, no faces, no
 *  bubbles (Said's plain; the 上下文 window). top, bottom: room kept at its ends. */
export function RecordBody({ id, r, asGiven, plain, left, top, bottom, onJump }: { id: string; r: Rec & { s: LiveSession }; asGiven?: boolean; plain?: boolean; left?: boolean; top: number; bottom: number; onJump: (id: string) => void }) {
  const { s, row, list, log, chat, changed, busy, given } = r;
  const me = useMe().data;
  const self = me ?? NO_ME;
  const terminals = useWhoList();
  const workspaces = useWorkspaces().data;
  const scroller = useRef<HTMLDivElement>(null);
  const shown = useMemo(() => folded(log.blocks, busy), [log.blocks, busy]);
  const matched = useMemo(() => (asGiven ? matchGiven(log.blocks, given) : undefined), [asGiven, log.blocks, given]);
  const givenAt = (b: { at?: string; id?: string }) => (b.at ? matched?.get(b.at) : undefined) ?? (b.id ? given.byInput.get(b.id) : undefined);
  const cwd = s.cwd ?? row?.cwd ?? "";
  const running = shown.flatMap((b) => (b.kind === "running" ? [b.tool] : []));
  const rawRows = shown.filter((b) => b.kind !== "running");
  // Deduplicate Codex <update> / historical <prompt-now> developer blocks when the next user
  // block's matched injection already carries the exact same text.
  const rows = asGiven
    ? rawRows.filter((b, i) => {
        if (b.kind !== "system" || b.event !== "iridium" || (!b.text?.startsWith("<update ") && !b.text?.startsWith("<prompt-now "))) return true;
        const next = rawRows[i + 1];
        const nextRec = next && next.kind === "user" ? givenAt(next) : undefined;
        return !nextRec?.text.includes(b.text);
      })
    : rawRows;
  const inline = useMemo(() => (asGiven ? inlineInjections(rows, given, log.loaded, log.more) : undefined), [asGiven, rows, given, log.loaded, log.more]);
  const renderExtra = (e: GivenEntry) =>
    e.rec.kind === "system" ? (
      <SystemPrompt key={`sys-${e.id}-${e.at}`} rec={e.rec} at={e.at} updated />
    ) : (
      <GivenText key={`inj-${e.id}-${e.at}`} text={e.rec.text} rec={e.rec} label={t("given.tool-result")} session={id} />
    );
  const textDrafts = log.drafts.filter((d) => !d.tool && d.text.trim());
  const toolDrafts = log.drafts.filter((d) => d.tool && !renamesDraft(d));
  // Who sent it, by its ID: a person of this node's "<node>/<login>" (its terminal this node, its
  // login apart: Block.fromLogin); a bot's or a node's, its app's (a letter of it).
  const source = (b: { from?: string; fromTerminal?: string; fromLogin?: string; fromDevice?: Device }) => {
    const terminal = b.fromLogin && b.fromTerminal === selfNode() ? `${b.fromTerminal}/${b.fromLogin}` : b.fromTerminal;
    return withDevice(sourceOf(b.from, terminal, self, terminals, list ?? [], workspaces ?? [], s), b.fromDevice);
  };
  const grew = `${log.blocks.at(-1)?.at} ${log.drafts.length} ${log.drafts.at(-1)?.text.length}`;
  return (
    <Stick scroller={scroller} tail={grew} older={() => log.older()} draw={changed} place={chat.place} bottom={bottom} style={{ paddingTop: top, paddingBottom: bottom + 20 }}>
      <div data-column className="chat-scope mx-auto flex max-w-(--chat-w) flex-col gap-5 px-4 sm:px-6">
        {/* Its system prompt: expanded at the record's start, or collapsible at the top while earlier
            pages have not been loaded yet so the user does not have to scroll all the way up. */}
        {asGiven && log.loaded && !log.more && inline?.topSystem && <SystemPrompt rec={inline.topSystem.rec} />}
        {asGiven && log.loaded && log.more && given.system && <SystemPrompt rec={given.system} collapsible />}
        {rows.map((b) => {
          const before = inline?.beforeRow.get(b.at);
          const key = b.kind === "fold" ? (foldKey(b.steps) ?? b.at) : b.at;
          return (
            <Fragment key={key}>
              {before?.map(renderExtra)}
              <Said b={b} session={id} cwd={cwd} source={source} onJump={onJump} given={asGiven ? givenAt : undefined} left={left ? () => true : undefined} plain={plain} />
            </Fragment>
          );
        })}
        {inline?.afterAll.map(renderExtra)}
        {textDrafts.map((d) => (
          <div key={`${d.proc}.${d.n}`} className="g-fade min-w-0 pr-6">
            <Draft text={d.text} live={!d.whole && busy} />
          </div>
        ))}
        {log.loaded && busy && <Activity calls={toolDrafts} running={running} thought={log.thought} cwd={cwd} quiet={s.status !== "waiting" && !textDrafts.some((d) => !d.whole)} grew={grew} under />}
        {s.status === "error" && s.error && <Crash error={s.error} />}
      </div>
    </Stick>
  );
}
