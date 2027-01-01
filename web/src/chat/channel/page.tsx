// A channel as a chat (docs/channels.md): every chat in Iridium — 0, 1, or several agents — is
// drawn by this one page. Its members are a key at the bar's right (top.tsx). The conversation is
// the channel's messages and nothing else (docs/前端设计规范.md "对话里谁在哪"), as the log holds them (log.ts,
// rows.ts): your words a bubble on the right, anyone else's on the left under their face, one face
// for a run of one sender's; an agent's as Markdown under its face, nick and what it runs as, its
// usage (context ring, quota bars) after that, what it did after each one line under it (work.tsx);
// Iridium's lines small and centred.
// When the channel has a single agent, /commands, /model, /mode, /clear, Shift+Tab and Esc work
// directly on that agent.
import { useActiveFestival } from "../../festival";
import { useMyLook } from "../../packs";
import { faultOf, faultText } from "../../faults";
import { JoiningRows } from "./joining";
import { flushSync } from "react-dom";
import { memo, useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, type DragEvent, type ReactNode, type RefObject } from "react";
import { Popover } from "@base-ui/react/popover";
import { api, sat } from "../../api/client";
import type { Ask, Block, ChannelReads, ChannelUnreads, Need, NodeRows, Reader, SessionState as LiveSession, Session } from "../../api/types.gen";
import { commandDone, firstPending, firstScreen, fresh, freshState, isWhole, nodeStateSoon, QUEUE_LAG, stateAhead, type Sent } from "../../chats";
import { NO_ME, useApps, useMe, useHostAccess, useWhoList, useWorkspaces } from "../../data";
import { t, useLang } from "../../i18n";
import { motion, pushIn } from "../../motion";
import { fly } from "../scroll/send";
import { openUsage, type UsageAt } from "../../route";
import { useAhead } from "../../prefetch";
import { useQueryClient } from "@tanstack/react-query";
import { recordAhead, showRecord } from "../recordopen";
import { stands } from "../../panel";
import { PULL } from "../../sheet";
import { getCarried, rowIn, setCarried, useCarried, useConfirms, useList, useListed, useRowField, useSession, useCarriedPick, useItems } from "../../store";
import { also, carries, events, opened, type SatoriEvent } from "../../stream";
import { errText, toast } from "../../toast";
import { agentName, cn, PHONE, PopSurface, ServerFace, useEver, useMedia } from "../../ui";
import { useAgentColor } from "../../agentcolor";
import { Marked } from "../../marked";
import { useHeldConfirms } from "../../confirms";
import { useSecret } from "../../secrets";
import { AskLine, Asks } from "../asks";
import { placeDropped, procDropped } from "../at";
import { Composer, type ComposerHandle } from "../composer";
import { BotBadge, ChannelWork } from "../../botwork";
import { Copyable, Picking, type Pick } from "../copyable";
import { Crash } from "../crash";
import { ContextRing, ModeKey, ModelKey, modelView, QuotaBars, useMode } from "../meters";
import { fromSatori, PLACE_DRAG, PROC_DRAG, PROC_DROP, SESSION_DRAG, SESSION_DROP, sourceOf, withDevice, yours, type Source } from "../refs";
import { ProcCards } from "../mention";
import { useProcDragging, type DraggedProc } from "../../procsopen";
import { shownAs } from "../files";
import { Gallery } from "../gallery";
import { shotsOf, type Said } from "../gallery-lib";
import { Assistant, type AsDraft, Attached, ChoiceLine, clock, Compaction, dayOf, EditedMark, Letter, Line, markDay, MsgRow, Pending, QUOTE_LINE, QuoteLine, Run, RunLine, When, YouBubble } from "../said";
import { ShellRuns } from "../shell";
import { chatLogoSize, useChatFace } from "../size";
import { toEnd } from "../scroll/engine";
import { Row, Scroll } from "../scroll/scroll";
import { agentMemberKey, ReplyActions, replyStatesOf } from "./actions";
import { EntryJump, useEntryUnread } from "./entryjump";
import { justMade } from "./adding";
import { Hand } from "./hand";
import { CUScreenOverlay } from "./cuscreen";
import { closeTimelineState, isTimelineOpen, lendTimeline, openTimelineState, unlendTimeline } from "./timeline-ctl";
import { prefetchTimeline, TimelineLayer } from "./timeline";
import { useZoomGesture } from "../../zoomgesture";
import { StageSeat } from "./stage";
import { hideStage, StageHost, useResolvedStage } from "./stagestate";
import { setCUScreenMode, useCUScreenMode } from "./custream";
import { isOpen, WorkLine } from "../work";
import { agentRow, farAgentRow, askQueue, atWords, plain, quoteAt, waitingSeqs, watchExtra, type AgentRow, type Author, type Did, type Msg, type Work, eventParts, eventBy, eventSelf, isEvent, personName, type EventWords } from "./lib";
import { channelLog } from "./log";
import { contentKey, preparedHeight, usePrepareRows } from "./prepare";
import { overheard } from "./overhear";
import { doneBefore, openAsks, readMarks, wordsBefore, workRuns, type Before, type Group, type Person } from "./rows";
import { lendActs } from "./menu";
import { appsNamed, useRecvLabel } from "./recv";
import { fromOf, wakesFor } from "./scripts";
import { betweenAgents, linesOf, oldRead } from "./folds";
import { Foldable } from "../longwords";
import { foldOf, foldsOnce, useReadTo } from "../foldstate";
import { NEAR, around, goTo, seqEl } from "./jump";
import { LogBack } from "./chatlogback";
import { onSeek, takeSeek } from "./seek";
import { LazyRows } from "./lazyrows";
import { PickPlates } from "./pickplates";
import { Forwards, quoteText } from "../forwardcard";
import { fwdFileRefs, fwdMsgOf, msgWords, withForwards } from "../forward";
import { clipOf, writeClip } from "../fwdclip";
import { PickBar } from "./pickbar";
import { pickable, stepPick, type Ends } from "./pickrange";
import { pressPick } from "./pickblank";
import { mayAct, useFarAgents, useMembers, useStates } from "./gate";
import { FolderGone, NotJoined } from "./key";
import { Face as ChannelFace, MemberFace } from "./face";
import { AgentFace } from "./members";
import { PersonCard, PersonMenu, useNamed } from "./person";
import { ActorLink, nickBy, NickLink, Nicks, NickWords, SeqRefs, type Seqs } from "./nick";
import { useRecalled } from "../reactions";
import { lendWork, unlendWork } from "./workkey";
import { useOver } from "../../keepover";
import { runsAhead, ScriptMenu, ScriptPop, useScripts, type ScriptPage } from "./script";
import { useFacePop } from "../facepop";
import { farNode, isFar, nodeIn } from "../../node";
import { NodeChip, useNode } from "../../nodebadge";
import { agentID, CAN_ALL, CAN_NODE, CAN_NONE, canOf, localSession, pairOf, personPattern, recordID, recordOf, who as whoIs, type Can } from "../../who";
import { nodeRowOf, nodeRowsRead, useNodeRow } from "../../noderows";

// At work: in a turn. Not "starting" (its harness coming up, no turn yet: an invited agent's face
// flashed up as if to speak and went; kumo, 2026-11-16).
const WORKING = new Set(["running", "compacting"]);
/** Whether an agent is in a turn: by its state, not its lamp, which is green too for work that goes on
 *  past the turn (ui.tsx lampOf). */
const inTurn = (a: AgentRow, st?: { status: string }) => WORKING.has(st?.status ?? a.status);
const BUSY = new Set(["running", "compacting", "starting", "waiting"]);
const turning = (s?: { status: string }) => !!s && BUSY.has(s.status);

/** What the conversation's end keeps free over the composer for a pack's trim (packs.css .pack-trim, 64
 *  high), with the room there already (Scroll's foot). */
const TRIM_ROOM = 40;
let lastStackH = 120;

const ghostOf = (row: Session): LiveSession => ({ ...row, asks: [], tasks: [], queue: [], end: 0, proc: -1 });

/** record: opens a session's read-only TranscriptView. */
export function ChannelPage({ id, record }: { id: string; record: (session: string, name?: string) => void }) {
  useLang();
  const phone = useMedia(PHONE);
  const [whole, setWhole] = useState(() => isWhole(id));
  useState(() => void (isWhole(id) || firstScreen(id)));
  useEffect(() => {
    if (whole) return;
    let live = true;
    void (isWhole(id) ? Promise.resolve() : firstScreen(id)).then(() => live && setWhole(true));
    return () => void (live = false);
  }, [id]);
  const hold = !whole;
  const list = useList();
  // A node's channel: its row as the node shares it (noderows.ts), not in this one's list.
  const farRow = useNodeRow(id);
  const row = rowIn(list, id) ?? farRow;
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
  const [entry] = useState(() => channelLog(id));
  const entryUnread = useEntryUnread(id);
  const log = entry.log;
  const [, redraw] = useState(0);
  const changed = () => redraw((n) => n + 1);
  const me = useMe().data;
  const self = me ?? NO_ME;
  const qc = useQueryClient();
  const apps = useApps().data?.apps;
  const nodeRows = useCarried<NodeRows>("noderows");
  const terminals = useWhoList();
  const workspaces = useWorkspaces().data;
  const confirms = useConfirms();

  // Its agents: from members once loaded, else from the list row.
  const members = useMembers(id);
  const seedAgents = useMemo(() => {
    const fromMembers = (members?.members ?? []).flatMap((m) => (m.session ? [{ session: m.session, agent: m.agent, nick: m.shown || m.nick }] : []));
    if (fromMembers.length) return fromMembers;
    // A node's channel: its agents are sessions there, none of this Iridium's (its members say who).
    return isFar(id) ? [] : (row?.agents ?? []);
  }, [members, row]);
  const sessions = useItems(seedAgents.map((a) => a.session));
  const states = useStates(sessions);
  const sig = states.map((st) => `${st?.model ?? ""}:${st?.effort ?? ""}:${st?.effortNow ?? ""}`).join(" ");
  useMembers(id, sig);
  // Not of its people: read, not spoken in (docs/channels.md).
  const may = mayAct(members);
  // The same rows till one of what they are made of changes: the page is drawn at each piece of a
  // message, and its composer and its bar are not (ChannelComposer, lendWork).
  const agentRows = useListed(sessions);
  const agents = useMemo<AgentRow[]>(
    () => seedAgents.map((a, i) => agentRow(a.session, members?.members.find((x) => x.session === a.session), states[i], agentRows?.[i], a)),
    [seedAgents, members, states, agentRows],
  );
  // When the channel has exactly one agent, keyboard shortcuts and /commands target it directly.
  const solo = agents.length === 1 ? agents[0] : undefined;
  // A node's channel: its agents are its members that are agents (who.ts), their states as their
  // node gave them, carried by where their records are ("<node>/<session>", who.ts recordOf;
  // chats.ts nodeStateAhead): what is done to one done there (docs/link.md "谁": 远端和本地一样).
  const { rows: farAgents, recs: farRecs, states: farStates } = useFarAgents(id, members);
  const farSolo = farAgents.length === 1 ? farStates[0] : undefined;
  const soloState = solo ? states[0] : farSolo;
  // Agents configured to automatically wake when the current user speaks (shown as quiet visual
  // hint inside the empty composer: `→ [avatar] Name, ...`). Before its members come, by
  // the list row's wakeFrom and this login: there on the first frame.
  const listenerMe = members?.me || self.id || undefined;
  const listeners = useMemo(() => {
    const seen = new Set<string>();
    const out: AgentRow[] = [];
    // A node's channel has its agents from its members alone (seedAgents): till they come, its row's.
    const source =
      !members && isFar(id)
        ? (row?.agents ?? []).map((a) => farAgentRow({ member: agentID({ session: a.session, node: a.node || farNode(id) }), session: a.session, nick: a.nick, agent: a.agent, avatar: a.avatar, node: a.node || farNode(id), on: a.wakeFrom?.length ? [{ message: { from: a.wakeFrom } }] : [] }, undefined, farNode(id)))
        : [...agents, ...farAgents];
    for (const a of source) {
      if (seen.has(a.member)) continue;
      seen.add(a.member);
      if (wakesFor(fromOf(a.on), listenerMe)) out.push(a);
    }
    return out;
  }, [agents, farAgents, id, listenerMe, members, row]);

  // The stream carries the agents' states too, as far as it has room; the rest are asked for as
  // the list says they changed.
  const key = sessions.join(" ");
  useEffect(() => {
    also(watchExtra(id, sessions));
    for (const x of sessions) if (!getCarried(`session:${x}`)) void stateAhead(x);
    return () => also([]);
  }, [id, key]);
  const moved = sessions.map((_, i) => `${agentRows?.[i]?.status}:${agentRows?.[i]?.updatedAt}`);
  const opening = useRef(true);
  useEffect(() => {
    const now = opening.current;
    opening.current = false;
    sessions.forEach((x) => {
      if (carries(`session:${x}`) || (now && freshState(x))) return;
      void api.session(x, { priority: "low" } as RequestInit).then(
        (st) => setCarried(`session:${x}`, st),
        () => {},
      );
    });
  }, [moved.join(" ")]);

  const farAgentsRef = useRef(farAgents);
  farAgentsRef.current = farAgents;
  const retryRef = useRef<((x: Sent) => Promise<void>) | null>(null);

  // The newest page, or what was kept; then each message as its events bring it: made, changed,
  // taken back (log.ts heard). What the events may have missed (the stream down a while) is read
  // once it is back, the messages still being written then with it.
  useEffect(() => {
    let live = true;
    const drawn = log.version;
    overheard(id);
    log.shown++;
    if (log.version !== drawn) changed();
    const back = (node?: string) => {
      if (node && node !== farNode(id)) return;
      if (node) {
        void qc.invalidateQueries({ queryKey: ["members", id] });
        for (const a of farAgentsRef.current) nodeStateSoon(recordID(a.session, node));
        for (const x of [...log.sent]) {
          if (x.failed !== undefined && !x.leaving) void retryRef.current?.(x);
        }
      }
      const pending = firstPending(id);
      if (pending) {
        void pending.then(() => {
          if (!live) return;
          changed();
          const more = firstPending(id);
          if (more && more !== pending) return void back();
          if (!fresh(log.came)) void log.newer(true).then(() => live && changed(), () => {});
        });
        return;
      }
      void log.newer(true).then(() => live && changed(), () => {});
    };
    // Held from before and not on screen since: what was at work then may have ended unheard
    // (its lines kept their stop keys: kumo, 2026-11-25), so those are read again.
    if (!fresh(log.came)) back();
    const hear = (e: SatoriEvent) => {
      if ((e.type !== "message-created" && e.type !== "message-updated" && e.type !== "message-deleted") || e.channel?.id !== id || !e.message) return;
      log.heard({ ...e.message, _data: { ...e._data, ...e.message._data } }, e.type);
      // Another Iridium's agent said something: its state as its node has it, again (its lamp).
      const by = e.message.user && whoIs(e.message.user);
      if (isFar(id) && by?.kind === "agent" && by.session) nodeStateSoon(recordID(by.session, farNode(id)));
      changed();
    };
    events.add(hear);
    opened.add(back);
    return () => {
      live = false;
      log.shown--;
      events.delete(hear);
      opened.delete(back);
      // Left while far back (log.ts hold): opened again at its newest.
      void log.latest().catch(() => {});
    };
  }, [id]);

  // What was sent from here, till the log has it (log.ts: by its input id or its number).
  const sent = log.sent;
  const scroller = useRef<HTMLDivElement>(null);
  usePrepareRows(id, scroller);
  const sentNow = useRef(false);
  useLayoutEffect(() => {
    if (!sentNow.current) return;
    sentNow.current = false;
    toEnd(scroller.current);
  });
  // Back from far back to the newest (log.ts hold), at its end.
  const toLatest = () => void log.latest().then(() => (changed(), toEnd(scroller.current)), () => {});
  const onSent = (x: Sent) => {
    closeTimelineState(id);
    if (log.behind) toLatest();
    x.mid = agents.some((a, i) => inTurn(a, states[i]));
    log.send(x);
    arriving.add(x);
    sentNow.current = true;
    changed();
  };
  const sentDone = (x: Sent, restored = false) => {
    x.at = Date.now();
    // A rejected card send is editable in the composer again. A second retry
    // from a failed bubble would invite the same agents twice.
    if (restored) log.unsend(x);
    else log.answered(x);
    changed();
  };
  // A bubble that will never be a message going: it fades where it stood, then is let go.
  const leave = (x: Sent) => {
    if (x.leaving) return;
    log.leave(x);
    changed();
    setTimeout(() => (log.unsend(x), changed()), motion.fade());
  };
  const retry = async (x: Sent) => {
    x.failed = undefined;
    x.at = undefined;
    log.resend(x);
    changed();
    try {
      if (x.prepare) await x.prepare();
      const r = await api.send(id, x.text, x.files.map((f) => f.ref), x.input, x.quote, x.content, x.members, x.choice);
      x.seq = r.seq;
    } catch (e) {
      x.failed = errText(e);
    }
    sentDone(x);
  };
  retryRef.current = retry;

  // The bottom stack's height pads the conversation's end.
  const stack = useRef<HTMLDivElement>(null);
  const foot = useCallback(
    (el: HTMLDivElement | null) => {
      stack.current = el;
      const off = phone ? stands(el) : undefined;
      return () => ((stack.current = null), off?.());
    },
    [phone],
  );
  const [stackH, setStackH] = useState(lastStackH);
  // The composer's stack sits on the window's foot as the window is, in the frame it is: the
  // keyboard gone, it is down with it, not held up and let down after (kumo, 2026-11-25).
  useLayoutEffect(() => {
    const el = stack.current;
    if (!el) return;
    const measure = () => setStackH((lastStackH = el.offsetHeight));
    measure();
    // Drawn at once, in the frame the stack changed in: drawn whenever React next got to it, the
    // conversation's padding was a frame behind the stack.
    const ro = new ResizeObserver(() => flushSync(measure));
    ro.observe(el);
    return () => ro.disconnect();
  }, [!!s]);

  const composer = useRef<ComposerHandle>(null);
  const call = (nick: string) => composer.current?.insert(atWords(nick));
  // Lend @ and record actions to the top bar's Members menu (top.tsx).
  useEffect(() => lendActs(id, { call: may ? call : undefined, record }), [id, may, record]);
  // Its members as words name them and as @ lists them (agents, people and apps: peers).
  // Faces and usage controls subscribe independently of message bodies.
  const identity = useMemo(() => JSON.stringify(agents.map(({ status, ...rest }) => rest)), [agents]);
  const rowAgents = useMemo(() => agents, [identity]);

  const { named: nicks, others: peopleRows } = useNamed({ channel: id, agents: rowAgents, members, may, call, record });

  const [modelOpen, setModelOpen] = useState(false);
  const [modeOpen, setModeOpen] = useState(false);

  const draggingProc = useProcDragging();
  const [procDropOver, setProcDropOver] = useState(false);

  const files = (e: DragEvent) => e.dataTransfer.types.includes("Files") && (e.preventDefault(), true);
  const session = (e: DragEvent) => e.dataTransfer.types.includes(SESSION_DRAG) && (e.preventDefault(), (e.dataTransfer.dropEffect = "copy"), true);
  const place = (e: DragEvent) => e.dataTransfer.types.includes(PLACE_DRAG) && (e.preventDefault(), (e.dataTransfer.dropEffect = "copy"), true);
  const proc = (e: DragEvent) => may && e.dataTransfer.types.includes(PROC_DRAG) && (e.preventDefault(), (e.dataTransfer.dropEffect = "copy"), true);
  const dragOver = (e: DragEvent) => {
    if (proc(e)) {
      if (!procDropOver) setProcDropOver(true);
      return;
    }
    files(e) || session(e) || place(e);
  };
  const dragLeave = (e: DragEvent) => {
    if (procDropOver && !e.currentTarget.contains(e.relatedTarget as Node | null)) setProcDropOver(false);
  };
  const drop = (e: DragEvent) => {
    setProcDropOver(false);
    if (proc(e)) {
      const p = procDropped(e.dataTransfer.getData(PROC_DRAG));
      return p && composer.current?.handProc({ id: p.id, name: p.name });
    }
    if (files(e)) return composer.current?.attach([...e.dataTransfer.files]);
    if (place(e)) {
      const p = placeDropped(e.dataTransfer.getData(PLACE_DRAG));
      return p && composer.current?.name(p);
    }
    if (session(e)) named(e.dataTransfer.getData(SESSION_DRAG));
  };
  // A session or a channel dropped here, by a mouse (drop) or a finger (reorder.ts touchDrag,
  // SESSION_DROP): named in the composer, the same link either way; another Iridium's channel as a
  // channel here is (its ID "<node>/<id>"); whether it was. This one's own: nothing.
  const named = (sid: string) => {
    const to = rowIn(list, sid) ?? nodeRowOf(sid);
    if (!to || to.id === id) return false;
    composer.current?.name(to.id);
    return true;
  };
  const namedNow = useRef(named);
  namedNow.current = named;
  const mayDrop = useRef(may);
  mayDrop.current = may;
  // Its pane takes it as it is drawn (it is not, till the session is known).
  const pane = useCallback((el: HTMLDivElement | null) => {
    if (!el) return;
    const take = (e: Event) => void (namedNow.current((e as CustomEvent<string>).detail) && e.preventDefault());
    const takeProc = (e: Event) => {
      if (!mayDrop.current) return;
      const d = (e as CustomEvent<DraggedProc>).detail;
      if (!d?.id) return;
      composer.current?.handProc({ id: d.id, name: d.name || d.id });
      e.preventDefault();
    };
    el.addEventListener(SESSION_DROP, take);
    el.addEventListener(PROC_DROP, takeProc);
    return () => {
      el.removeEventListener(SESSION_DROP, take);
      el.removeEventListener(PROC_DROP, takeProc);
    };
  }, []);

  // Who said a person's words, and whether it is the one looking: only those are on the right
  // (the user, 2026-11-13); another login, an app, a Bot or another session's ir on the left, under its own face.
  const who = personWho(self, terminals, list ?? [], workspaces ?? [], s);
  const whoNow = useRef(who);
  whoNow.current = who;
  const mine = useMemo(() => mineBy(whoNow), [self.id, terminals]);
  // The conversation, as the log gives it (log.ts, rows.ts): its rows in order, under their heads.
  const groups = log.groups(mine);
  useEffect(() => () => log.undraw(), [log]);
  const hidden = useMemo(() => doneBefore(log.msgs), [log.msgs]);
  const before = useMemo(() => wordsBefore(log.msgs), [log.msgs]);
  // Words between agents fold when long (folds.ts betweenAgents).
  // A node's channel: its agents are its members that are agents there (who.ts), no session here.
  const nickSet = new Set([...agents.map((a) => a.nick), ...(isFar(id) ? (members?.members ?? []).filter((m) => whoIs(m).kind === "agent").map((m) => m.name ?? "") : [])].map((n) => n.toLowerCase()).filter(Boolean));
  const fold = (m: Msg) => betweenAgents(m, log.msgs, nickSet);
  // Each agent's usage after its model's name, a strip of its own as small as a phone's. By where
  // its record is (who.ts recordOf): this Iridium's by its session, a node's by "<node>/<session>".
  const stateAt = useCallback((rec: string) => {
    const i = sessions.indexOf(rec);
    if (i >= 0) return states[i];
    const j = farRecs.indexOf(rec);
    return j >= 0 ? farStates[j] : undefined;
  }, [sessions, states, farRecs, farStates]);
  // A command sent from here (Sent.to) never becomes a message: its bubble goes once it is done
  // with (chats.ts commandDone), as its agent takes it from the queue or as it is answered. One
  // answered as kept but not yet seen in the queue is looked at again once the state has had time.
  useEffect(() => {
    let again = Infinity;
    for (const x of log.sent) {
      if (!x.to || x.leaving) continue;
      if (commandDone(x, !!x.input && !!stateAt(x.to)?.queue?.some((q) => q.id === x.input))) leave(x);
      else if (x.queued && !x.waited && x.at !== undefined) again = Math.min(again, x.at + QUEUE_LAG - Date.now());
    }
    if (again === Infinity) return;
    const t = setTimeout(changed, Math.max(0, again) + 50);
    return () => clearTimeout(t);
  });
  // The message being answered (<quote>), over the composer till it is sent; its author named
  // at the composer's start, as QQ does (kumo, 2026-11-21): the @, not the quote, calls.
  // Kept over a load for a new build (keepover.ts), as the composer's words are.
  const [quote, setQuote] = useOver<Msg | null>(`quote:${id}`, null);
  // The quote's row says the message is being changed (编辑): its words in the composer, sent as
  // its new words (message.update), not as a new message.
  const [editing, setEditing] = useOver(`editing:${id}`, false);
  const nameOf = (m: Msg) => {
    const a = m.author;
    // An agent with no name: as its row shows it (its model's), else what it runs as.
    if (a.kind === "agent") return a.nick || nickBy(nicks, agentID(a)) || a.name;
    return a.kind === "person" ? who(a).who.name : a.kind === "script" ? a.name : "Iridium";
  };
  const quoting = (m: Msg) => {
    setQuote(m);
    setEditing(false);
    const p = m.author.kind === "person" ? who(m.author) : undefined;
    const at = quoteAt(m, !!p && (p.mine || (p.who.kind === "letter" && !p.who.channel)), [...nicks.agents, ...nicks.people]);
    if (at) composer.current?.atStart(at);
    else composer.current?.focus();
  };
  const quoteChoice = (m: Msg) => {
    setQuote(m);
    setEditing(false);
  };
  // One's own message changed (kumo, 2026-12-01): its words into the composer, over it the row
  // that says which; sent, they are its words for everyone, marked edited (docs/channels.md "编辑").
  const editingMsg = (m: Msg) => {
    setQuote(m);
    setEditing(true);
    const w = msgWords(m);
    composer.current?.edit(w.words, w.procs);
  };
  const edited = async (n: number, words: string) => {
    try {
      await sat("message.update", { channel_id: id, message_id: String(n), _data: { text: words } });
    } catch (e) {
      toast(t("err.action"), { error: true, description: errText(e) });
    }
  };
  // Messages picked to forward (copyable.tsx Picking; kumo, 2026-12-01: 多选转发): null, not
  // picking; the bar in the composer's place till they go or it is given up. Its two ends, the
  // joystick's (pickrange.ts; kumo, 2026-12-03): the first picked both, till one is moved.
  const [picked, setPicked] = useState<ReadonlySet<number> | null>(null);
  const [ends, setEnds] = useState<Ends | null>(null);
  const pickValueRef = useRef<Pick | null>(null);
  const pickValue = useMemo<Pick>(
    () => ({
      on: picked !== null,
      has: (n) => !!picked?.has(n),
      toggle: (n) => setPicked((p) => (p ? (p.has(n) ? new Set([...p].filter((x) => x !== n)) : new Set([...p, n])) : p)),
      start: (n) => (setPicked(new Set([n])), setEnds({ start: n, end: n })),
    }),
    [picked],
  );
  pickValueRef.current = pickValue;
  const stopPicking = useCallback(() => (setPicked(null), setEnds(null)), []);
  // The messages that may be picked, in order, while picking.
  const order = useMemo(() => (picked ? log.msgs.filter(pickable).map((m) => m.n) : []), [!!picked, log.msgs]);
  const pickNow = useRef({ picked, ends, order });
  pickNow.current = { picked, ends, order };
  const stepEnd = (which: "start" | "end", by: -1 | 1) => {
    const { picked: p, ends: e, order: o } = pickNow.current;
    const next = p && e && stepPick(o, p, e, which, by);
    if (!next) return;
    // Taken at once: the joystick steps several times a frame, each from the last.
    pickNow.current = { ...pickNow.current, picked: next.picked, ends: next.ends };
    setPicked(next.picked);
    setEnds(next.ends);
    return next.moved;
  };
  const endsAt = () => {
    const e = pickNow.current.ends;
    if (!e) return {};
    const top = seqEl(scroller.current, e.start)?.getBoundingClientRect();
    const foot = seqEl(scroller.current, e.end)?.getBoundingClientRect();
    return { ...(top?.height ? { start: top.top } : {}), ...(foot?.height ? { end: foot.bottom } : {}) };
  };
  // While picking, a press on blank by a message picks it or puts it back (pickblank.ts).
  const mayNow = useRef(may);
  mayNow.current = may;
  useEffect(() => {
    const el = scroller.current;
    if (!el) return;
    return pressPick(el, {
      may: () => mayNow.current,
      order: () => log.msgs.filter(pickable).map((m) => m.n),
      picked: () => pickNow.current.picked,
      toggle: (n) => pickValueRef.current?.toggle(n),
    });
    // Its scroller as it is drawn: none while the channel loads, so looked at again each time.
  }, [id, hold, !!s, scroller.current]);
  const pickedMsgs = () => log.msgs.filter((m) => picked?.has(m.n)).map((m) => fwdMsgOf(m, nameOf(m)));
  // 复制: the forward on the clipboard (fwdclip.ts), pasted as one piece in any composer.
  const copyPicked = () => {
    const ms = pickedMsgs();
    if (!ms.length) return;
    stopPicking();
    void writeClip(clipOf(id, ms.map((m) => ({ n: Number(m.id), who: m.who, text: m.text })))).then(
      () => toast(t("msg.copied")),
      (e) => toast(t("err.action"), { error: true, description: errText(e) }),
    );
  };
  const quoteOf = (m: Msg): QuotedPreview => ({
    who: nameOf(m),
    author: m.author,
    text: quoteText(m),
    plainNicks: m.author.kind !== "agent" && !m.far,
    n: m.n,
  });
  const quoted = (n: number): QuotedPreview | undefined => {
    const m = log.msgs.find((x) => x.n === n);
    return m ? quoteOf(m) : undefined;
  };
  // A quote pressed: the message it answers, brought if the page has not got it (channel/jump.ts).
  const jump = (n: number) => void goTo(scroller.current, () => (log.msgs.some((m) => m.n === n) ? seqEl(scroller.current, n) : null), () => around(log, n), changed);
  // "#n" in the words, a key to message n (nick.tsx SeqLink): one object, its fields kept current.
  const seqs = useRef<Seqs>({ end: 0, jump }).current;
  seqs.jump = jump;
  seqs.end = log.loaded || log.msgs.length ? log.end : 0;
  // A hit of the search pressed (seek.ts): gone to once the log is in and drawn, a frame after.
  useEffect(() => {
    if (hold || !log.loaded) return;
    const go = () => {
      const n = takeSeek(id);
      if (n !== undefined) {
        closeTimelineState(id);
        requestAnimationFrame(() => seqs.jump(n));
      }
    };
    go();
    return onSeek(go);
  }, [id, hold, log.loaded]);
  // Who works, lent to the top bar's work key (workkey.tsx) before paint at each draw: its agents,
  // a node's channel's its node's (their states by stateAt, as their records are). Stopping a turn
  // is one of the channel's people's, a guest's too (docs/access.md "成员").
  const workers = isFar(id) ? farAgents : agents;
  useLayoutEffect(() => void lendWork(id, { agents: workers, stateAt, msgs: log.msgs, jump: fx.jump, may, solo: workers.length === 1 }));
  useLayoutEffect(() => () => unlendWork(id), [id]);

  // Semantic zoom timeline overview (kumo #1, #144, #146, #148): open/anchor state lives in
  // timeline-ctl.ts so toggling the overlay only re-renders TimelineLayer + the bar button, never
  // ChannelPage or the conversation tree.
  const chatWrapRef = useRef<HTMLDivElement>(null);
  const atEndRef = useRef(true);
  const logEndRef = useRef(log.end);
  logEndRef.current = log.end;
  const visibleCenterSeq = useCallback((): number | undefined => {
    if (atEndRef.current) return logEndRef.current || undefined;
    const el = scroller.current;
    if (!el) return logEndRef.current || undefined;
    const nodes = el.querySelectorAll<HTMLElement>("[data-seq]");
    if (!nodes.length) return logEndRef.current || undefined;
    const mid = el.getBoundingClientRect().top + el.clientHeight / 2;
    let lo = 0;
    let hi = nodes.length - 1;
    while (lo < hi) {
      const m = (lo + hi) >> 1;
      const r = nodes[m]!.getBoundingClientRect();
      if (r.top + r.height / 2 < mid) lo = m + 1;
      else hi = m;
    }
    let bestIdx = lo;
    const rLo = nodes[lo]!.getBoundingClientRect();
    const bestDist = Math.abs(rLo.top + rLo.height / 2 - mid);
    if (lo > 0) {
      const rPrev = nodes[lo - 1]!.getBoundingClientRect();
      if (Math.abs(rPrev.top + rPrev.height / 2 - mid) < bestDist) bestIdx = lo - 1;
    }
    const n = Number(nodes[bestIdx]!.dataset.seq);
    return Number.isFinite(n) ? n : (logEndRef.current || undefined);
  }, []);
  const stage = useResolvedStage(id);
  const cuMode = useCUScreenMode(id);
  const overlayBlocks = phone && (stage.shown || cuMode === "open");
  const dismissOverlays = useCallback(() => {
    if (!phone) return;
    if (stage.shown) hideStage(id, stage.latestAt, stage.guildPages);
    if (cuMode === "open") setCUScreenMode(id, "hidden");
  }, [phone, id, stage.shown, stage.latestAt, stage.guildPages, cuMode]);
  // On phone, webpage/CU panels cover the chat viewport so keep them mutually exclusive with the
  // timeline; on desktop, they float alongside the chat column and remain open independently.
  const prevOverlayBlocks = useRef(overlayBlocks);
  useLayoutEffect(() => {
    if (overlayBlocks && !prevOverlayBlocks.current && isTimelineOpen(id)) closeTimelineState(id);
    prevOverlayBlocks.current = overlayBlocks;
  }, [overlayBlocks, id]);
  const timelineOpsRef = useRef({ overlayBlocks, dismissOverlays, visibleCenterSeq });
  timelineOpsRef.current = { overlayBlocks, dismissOverlays, visibleCenterSeq };
  const openTimeline = useCallback(() => {
    timelineOpsRef.current.dismissOverlays();
    if (isTimelineOpen(id)) return;
    openTimelineState(id, timelineOpsRef.current.visibleCenterSeq());
  }, [id]);
  const closeTimeline = useCallback(() => {
    closeTimelineState(id);
  }, [id]);
  const toggleTimeline = useCallback(() => {
    if (timelineOpsRef.current.overlayBlocks || !isTimelineOpen(id)) openTimeline();
    else closeTimeline();
  }, [id, openTimeline, closeTimeline]);
  const prefetchChannelTimeline = useCallback(() => {
    prefetchTimeline(id, logEndRef.current);
  }, [id]);
  // Prefetch the lightweight timeline once per channel visit on idle (not on every incoming message)
  // so opening the timeline draws immediately without hammering the server while it stays closed.
  const prefetchedTimelineId = useRef<string | null>(null);
  const hasLog = log.loaded && log.end > 0;
  useEffect(() => {
    if (hold || !hasLog || prefetchedTimelineId.current === id) return;
    let alive = true;
    const run = () => {
      if (!alive) return;
      prefetchedTimelineId.current = id;
      prefetchTimeline(id, logEndRef.current);
    };
    if (typeof requestIdleCallback === "function") {
      const h = requestIdleCallback(run, { timeout: 1200 });
      return () => {
        alive = false;
        cancelIdleCallback(h);
      };
    }
    const h = setTimeout(run, 200);
    return () => {
      alive = false;
      clearTimeout(h);
    };
  }, [id, hold, hasLog]);
  const pickTimelineSeq = useCallback((seq: number) => {
    closeTimelineState(id);
    requestAnimationFrame(() => latest.current.jump(seq));
  }, [id]);
  useLayoutEffect(() => void lendTimeline(id, { toggle: toggleTimeline, prefetch: prefetchChannelTimeline }), [id, toggleTimeline, prefetchChannelTimeline]);
  useLayoutEffect(() => () => unlendTimeline(id), [id]);
  const [paneEl, setPaneEl] = useState<HTMLDivElement | null>(null);
  const paneRef = useCallback((el: HTMLDivElement | null) => {
    setPaneEl(el);
    return pane(el);
  }, [pane]);
  useZoomGesture(paneEl, {
    zoomedOut: () => isTimelineOpen(id),
    onZoomOut: openTimeline,
    onZoomIn: closeTimeline,
    disabled: hold || !!picked,
  });
  // A bubble of what was sent from here, not yet its message. A command ("@nick /compact": no
  // message of the channel) its agent keeps for the turn's end may be taken back while it waits.
  const pending = (x: Sent, bare: boolean) => (
    <Pending
      s={x}
      who={yours(self)}
      bare={bare}
      withdraw={
        x.to && x.input
          ? {
              on: !!stateAt(x.to)?.queue?.some((q) => q.id === x.input),
              press: () => api.takeBack(id, x.input!).then(() => leave(x)),
            }
          : undefined
      }
      words={<NickWords text={msgWords(x).words} />}
      quote={x.choice !== undefined ? <Chosen n={x.choice} q={quoted(x.choice)} channel={id} jump={jump} /> : x.quote !== undefined ? <Quoted n={x.quote} q={quoted(x.quote)} channel={id} jump={jump} /> : undefined}
      retry={() => retry(x)}
      drop={() => (log.unsend(x), changed())}
    />
  );

  // How far each member has read (docs/channels.md "已读"): asked once, then as the stream
  // brings it. This page has read what it shows: said as the log's end moves while it is seen,
  // and as it is seen again.
  const reads = useCarried<ChannelReads>(`reads:${id}`);
  useEffect(() => {
    let live = true;
    const read = async () => {
      await firstPending(id);
      if (!live || (getCarried(`reads:${id}`) && fresh(log.came))) return;
      const r = await api.reads(id);
      if (live && !getCarried(`reads:${id}`)) setCarried(`reads:${id}`, r);
    };
    void read().catch(() => {});
    return () => void (live = false);
  }, [id]);
  // Far back (log.ts hold), the end held is not the channel's: not read to, not copied.
  const end = log.loaded && !log.behind ? log.end : 0;
  // Seen: the tab in front. Back in front, what came meanwhile is read then.
  const [seen, setSeen] = useState(() => document.visibilityState === "visible");
  useEffect(() => {
    const look = () => setSeen(document.visibilityState === "visible");
    document.addEventListener("visibilitychange", look);
    return () => document.removeEventListener("visibilitychange", look);
  }, []);
  // Read as far as it has been gone down to: what came under a view not at its end (scrolled up,
  // or come all at once as the page opened) is not read by being there (kumo, 2026-11-26).
  const [atEnd, setAtEnd] = useState(true);
  atEndRef.current = atEnd;
  const trim = useMyLook("trim");
  const fall = useMyLook("fall");
  const festival = useActiveFestival();
  const trimRoom = trim?.img || trim?.right || (!trim && !fall && festival) ? TRIM_ROOM : 0;
  const knownEnd = end || getCarried<ChannelUnreads>("unread")?.[id]?.end || 0;
  const readSent = useRef<{ id: string; end: number }>({ id: "", end: 0 });
  useEffect(() => {
    if (!knownEnd || !may || !seen || !atEnd) return;
    const send = () => {
      readSent.current = { id, end: knownEnd };
      void api.read(id, knownEnd).then((r) => setCarried(`reads:${id}`, r), () => {});
    };
    // First read after entering a channel fires immediately (even before log.loaded settles, using
    // the daemon's carried unread.end) so badges clear at 0ms and never bounce back on quick switch.
    if (readSent.current.id !== id) {
      send();
      return;
    }
    if (knownEnd <= readSent.current.end) return;
    const timer = setTimeout(send, 400);
    return () => clearTimeout(timer);
  }, [id, knownEnd, may, seen, atEnd]);
  // This device's copy goes on with the channel as messages come, not only as a turn ends: loaded
  // again in the middle of one, the page is drawn as it was, not as it was a turn ago (kumo,
  // 2026-11-26).
  useEffect(() => {
    if (end) void import("../../device/chats").then((m) => m.saveSoon(id)).catch(() => {});
  }, [id, end]);
  const marks = useMemo(() => SHOW_READS && readMarks(groups, reads?.readers ?? [], members?.me), [groups, reads, members?.me]);
  // Long words read before the latest rounds fold of themselves (channel/folds.ts), as each is
  // first drawn once the place read to is known.
  const readTo = useReadTo(id, reads?.readers, members?.me, log.loaded ? log.end : undefined);
  const olds = useMemo(() => (readTo === undefined ? undefined : oldRead(log.msgs, readTo)), [log.msgs, readTo]);
  const old = (m: Msg) => foldsOnce(id, `m${m.n}`, olds?.has(m.n));
  const secretAt = useSecret()?.at;
  const secretHere = secretAt === id || (!!solo && secretAt === solo.session);
  // The asks open, as the channel's messages say (an ask's message carries it while it is open).
  // Those with a message of theirs are drawn in it (GroupView); only one with none (its message
  // not come yet) over the composer still.
  const asks = useMemo(() => {
    const open = openAsks(log.msgs, agents.map((a) => ({ session: a.session, asks: stateAt(a.session)?.asks ?? [] })));
    const said = new Set(log.msgs.flatMap((m) => (m.kind === "ask" && m.card ? [m.card] : [])));
    const out = new Map<string, Ask[]>();
    for (const [k, v] of open) {
      const left = v.filter((a) => !said.has(a.card.id));
      if (left.length) out.set(k, left);
    }
    return out;
  }, [log.msgs, agents.map((a) => `${a.session}:${(stateAt(a.session)?.asks ?? []).map((x) => x.requestId).join(",")}`).join(" ")]);
  const asking = agents.some((a) => !!asks.get(a.session)?.length) || agents.some((a) => confirms.some((c) => c.session === a.session && c.kind !== "ask")) || secretHere;
  // A compaction is said on the agent's own line of work, with its steps (work.tsx; kumo,
  // 2026-11-26); the rule across the channel only where there is no such line going (a /compact
  // of the channel's one agent with no turn of its own).
  const compacting = soloState?.status === "compacting" && !log.msgs.some((m) => m.work?.running);
  const compactSince = useRef(0);
  if (!compacting) compactSince.current = 0;
  else if (soloState?.compactingSince) compactSince.current = soloState.compactingSince;
  else if (!compactSince.current) compactSince.current = Date.now();
  // The conversation grew at its end: a message come, a bubble, the last message written on.
  const last = log.msgs.at(-1);
  const grew = `${log.end} ${sent.length} ${last?.text.length ?? 0} ${last?.work?.running ? last.work.steps : 0}`;
  const lastSentTime = sent.reduce<number | undefined>((maxT, x) => (x.made !== undefined ? (maxT !== undefined ? Math.max(maxT, x.made) : x.made) : maxT), undefined);
  const rowSig = useCallback(
    (g: Group<Sent>) =>
      `${g.key}|${g.mark ?? ""}|${g.bare ? 1 : 0}|${g.lines
        .map((l) =>
          l.m
            ? `${l.key}:${contentKey(l.m)}:${l.m.files.length}:${l.m.work?.steps ?? 0}:${l.m.work?.running ? 1 : 0}:${isOpen(id, l.m.n) ? 1 : 0}${isOpen(id, `${l.m.n}:before`) ? 1 : 0}:${foldOf(id, `m${l.m.n}`) ?? ""}:${l.m.edited ?? 0}:${l.m.ask ? 1 : 0}`
            : l.key,
        )
        .join(",")}`,
    [id],
  );
  const padTop = 64; // the bar's 48px, a gap
  // Each draws itself again by what it reads, not with the page at each piece of a message.
  const overlays = useMemo(() => <><CUScreenOverlay id={id} /><StageSeat id={id} /></>, [id]);
  // What the rows call, the latest of it behind functions that stay the same, and the agents and
  // their strips as what they say: a group is drawn again for its own change alone, not for each
  // piece of another's draft (GroupView; a long channel streamed at a few frames a second).
  // Your messages still waiting in their agents' queues (none has taken them yet): each with its
  // key to take it back (said.tsx WithdrawKey), gone as the last agent takes it.
  const waitSig = waitingSeqs(id, agents.map((a) => stateAt(a.session)?.queue));
  const waits = useMemo(() => new Set(waitSig.split(",").filter(Boolean).map(Number)), [waitSig]);
  const busyAgentSig = workers
    .filter((a) => {
      const st = stateAt(recordOf(a));
      return (
        turning(st ?? a) ||
        !!st?.background ||
        !!st?.asks?.length ||
        !!st?.waits?.length ||
        !!st?.queue?.length ||
        !!st?.tasks?.length
      );
    })
    .map((a) => agentMemberKey(a.member))
    .sort()
    .join(",");
  const busyAgents = useMemo(() => new Set(busyAgentSig ? busyAgentSig.split(",") : []), [busyAgentSig]);
  const replyStates = useMemo(
    () => replyStatesOf(log.msgs, sent, listenerMe, self.name, busyAgents),
    [log.msgs, sent, listenerMe, self.name, busyAgents],
  );
  const activeActions = replyStates.active;
  const withdraw = (n: number) => api.takeBack(id, String(n));
  const latest = useRef({ who, call, quoting, quoteChoice, editingMsg, quoted, fold, old, jump, pending, withdraw, onSent, sentDone, edited });
  latest.current = { who, call, quoting, quoteChoice, editingMsg, quoted, fold, old, jump, pending, withdraw, onSent, sentDone, edited };
  const fx = useMemo(() => {
    const l = () => latest.current;
    return {
      who: ((a) => l().who(a)) as Who,
      call: (nick: string) => l().call(nick),
      fill: (words: string) => {
        composer.current?.focus();
        composer.current?.insert(words);
      },
      quoting: (m: Msg) => l().quoting(m),
      quoteChoice: (m: Msg) => l().quoteChoice(m),
      editing: (m: Msg) => l().editingMsg(m),
      quoted: (n: number) => l().quoted(n),
      fold: (m: Msg) => l().fold(m),
      old: (m: Msg) => l().old(m),
      jump: (n: number) => l().jump(n),
      pending: (x: Sent, bare: boolean) => l().pending(x, bare),
      withdraw: (n: number) => l().withdraw(n),
      onSent: (x: Sent) => l().onSent(x),
      sentDone: (x: Sent, restored?: boolean) => l().sentDone(x, restored),
      edited: (n: number, words: string) => l().edited(n, words),
      unquote: () => (setQuote(null), setEditing(false)),
    };
  }, []);
  // What is answered or changed, over the composer: made again as its message or a name in it is.
  const quoteRow = useMemo(
    () => (quote ? { n: quote.n, ...quoteNodes(quoteOf(quote), id), ...(editing ? { edit: true } : {}) } : undefined),
    [quote, editing, id, agents, self, terminals, list, workspaces, s],
  );
  // The hand only where the channel may be an empty one: with an agent in it, what it asks for and
  // works out was done at each channel opened, nothing of it seen.
  const mayDeal = useEver(!sent.length && !agents.length && !farAgents.length);
  if (!s) {
    const farId = farNode(id);
    const updating = !!(farId && nodeIn(farId, apps, nodeRows).updating);
    // A node's channel: gone once the node's rows were read without it (never while updating).
    const gone = !updating && (isFar(id) ? nodeRowsRead() && !row : lost && list !== undefined && !row);
    return (
      <div className="relative h-full">
        {(updating || gone) && (
          <p className="g-fade m-0 pt-24 text-center text-sm text-ink-3">
            {t(updating ? "status.connectingUpdate" : "chat.gone")}
          </p>
        )}
      </div>
    );
  }
  const emptyHand = !hold && !sent.length && !agents.length && !farAgents.length && (log.loaded ? !log.msgs.length : justMade(id));
  return (
    <Nicks.Provider value={nicks}>
     <StageHost.Provider value={id}>
     <ChannelWork key={id} channel={isFar(id) ? "" : id}>
     <Picking.Provider value={pickValue}>
     <SeqRefs.Provider value={seqs}>
     <Gallery shots={() => shotsOf(log.msgs.flatMap((m) => saidOf(m, id)), (session, f) => api.fileURL(session, f.ref, false, f.mtime), shownAs)}>
      <div ref={paneRef} data-chat-pane="" className="relative h-full" onDragOver={dragOver} onDragLeave={dragLeave} onDrop={drop}>
        {may && draggingProc && (
          <div
            aria-hidden
            className={cn(
              "pointer-events-none absolute inset-2.5 z-42 flex items-end justify-end rounded-xl border-2 border-dashed p-4 transition-colors",
              procDropOver ? "border-ink/45 bg-fill/35" : "border-ink/20 bg-fill/12",
            )}
          >
            <div className="glass thick float rounded-lg px-3 py-1.5 text-xs font-medium text-ink">
              {t("procs.dropToChat", { name: draggingProc.name })}
            </div>
          </div>
        )}
       {/* A forward pressed opens as a page over all of it (forwardcard.tsx). */}
        {(mayDeal || emptyHand) && <Hand channel={id} show={emptyHand} bottom={stackH} />}
        {overlays}
        <div ref={chatWrapRef} className="relative h-full data-[tl-open]:opacity-0 data-[tl-open]:[content-visibility:hidden]">
        <Scroll key={hold ? "hold" : "whole"} scroller={scroller} tail={grew} older={() => log.older()} ahead={log.behind ? () => log.ahead(NEAR) : undefined} latest={log.behind ? toLatest : undefined} draw={changed} snapshot={log.snapshot} busy={agents.some((a, i) => inTurn(a, states[i])) || farAgents.some((a, i) => inTurn(a, farStates[i]))} onFollow={setAtEnd} bottom={stackH + trimRoom} quiet={asking} top={padTop} aside={<LogBack channel={id} />}>
          <div data-column className="chat-scope relative isolate mx-auto flex max-w-(--chat-w) flex-col gap-5 px-4 [--depart-gap:1.25rem] sm:px-6 phone:px-3.5">
            {/* What is picked: a plate under each run of it (pickplates.tsx). */}
            {picked && <PickPlates picked={picked} />}
            {!hold && (
              <LazyRows owner={log} channel={id} rows={groups} same={sameRow} sig={rowSig} estimate={preparedHeight} writing={writes} leaving={goes}>
                {(g) => (
                 <>
                  {g.mark !== undefined && <TimeMark at={g.mark} />}
                  <GroupView g={g} channel={id} agents={rowAgents} who={fx.who} record={record} call={fx.call} onFill={fx.fill} onQuoteChoice={may ? fx.quoteChoice : undefined} onSent={may ? fx.onSent : undefined} onSentDone={may ? fx.sentDone : undefined} may={may} quote={may ? fx.quoting : undefined} edit={may ? fx.editing : undefined} quoted={fx.quoted} fold={fx.fold} old={fx.old} olds={olds} jump={fx.jump} wrote={log.wrote} born={log.born} hidden={hidden} before={before} pending={fx.pending} waits={may ? waits : undefined} activeActions={activeActions} answeredTargets={replyStates.answered} answeredSigs={replyStates.sigs} withdraw={fx.withdraw} />
                  {/* In the gap under it, over nothing: coming late, it moves nothing (docs/前端设计规范.md). */}
                  {marks && marks.has(g.key) && <ReadMarks readers={marks.get(g.key)!} agents={agents} />}
                 </>
                )}
              </LazyRows>
            )}
            {!hold && log.loaded && compacting && (
              <Row className="-mt-1">
                <Compaction since={compactSince.current} />
              </Row>
            )}
            {/* One being added (joining.tsx): 正在邀请, till its 已加入 line is here. */}
            {!hold && (
              <Row>
                <JoiningRows channel={id} msgs={log.msgs} lastTime={lastSentTime} />
              </Row>
            )}
          </div>
        </Scroll>
        {!hold && log.loaded && entryUnread.at !== undefined && entryUnread.unread !== undefined && (
          <EntryJump
            id={id}
            entry={entryUnread}
            restored={log.restored}
            msgs={log.msgs}
            groups={groups}
            mine={(m) => m.author.kind === "person" && mine(m.author)}
            scroller={scroller}
            jump={jump}
            nameOf={nameOf}
            preview={(m) => plain(fromSatori(quoteText(m), (member) => nickBy(nicks, member)))}
          />
        )}
        </div>
        <TimelineLayer
          id={id}
          logEnd={log.end}
          top={padTop}
          bottom={stackH + 16}
          chatWrap={chatWrapRef}
          onPick={pickTimelineSeq}
          onClose={closeTimeline}
        />
        {/* On a phone over the sheet (z-40), which comes up from behind it (panel.ts). */}
        <div ref={foot} data-chat-composer-stack="" data-read-back={(trimRoom > 0 && !atEnd) || undefined} {...{ [PULL]: "" }} data-asking={asking || undefined} className={cn("phone-dock-inset absolute inset-x-0 bottom-0 px-2.5 sm:px-5", phone ? "z-41" : "z-10")}>
          <div aria-hidden className="pointer-events-none absolute inset-x-0 bottom-0 h-[calc(44px+var(--phone-dock-bottom))] bg-[linear-gradient(to_bottom,transparent,var(--ground,var(--paper))_14px)]" />
          {/* data-pick-host: its rows give way to 选择文字's bar while words are picked (chat/picktext.tsx). */}
          <div data-pick-host className="chat-scope relative mx-auto max-w-(--chat-w)">
            <ShellRuns s={s} />
            {agents.map((a) => {
              const needs = confirms.filter((c) => c.session === a.session && c.kind !== "ask");
              return (
                <AgentConfirms
                  key={a.session}
                  a={a}
                  place={`${id}:${a.session}`}
                  cwd={stateAt(a.session)?.cwd ?? s.cwd}
                  confirms={needs}
                  off={!may}
                />
              );
            })}
            <AskQueue agents={agents} states={agents.map((a) => stateAt(a.session))} asks={asks} cwd={s.cwd} off={!may} />
            {!may ? (
              <NotJoined />
            ) : s.gone ? (
              <FolderGone s={s} />
            ) : picked ? (
              <PickBar n={picked.size} scroller={scroller.current} at={endsAt} step={stepEnd} version={picked} copy={copyPicked} done={stopPicking} />
            ) : (
              <ChannelComposer
                composer={composer}
                s={s}
                solo={soloState}
                agents={agents}
                listeners={listeners}
                people={peopleRows}
                quote={quoteRow}
                unquote={fx.unquote}
                onEdit={fx.edited}
                onSent={fx.onSent}
                onSentDone={fx.sentDone}
                modelOpen={modelOpen}
                setModelOpen={setModelOpen}
                modeOpen={modeOpen}
                setModeOpen={setModeOpen}
              />
            )}
            <div data-pick-slot />
          </div>
        </div>
      </div>
     </Gallery>
     </SeqRefs.Provider>
     </Picking.Provider>
     </ChannelWork>
     </StageHost.Provider>
    </Nicks.Provider>
  );
}

/** The channel's composer, wired to the sole agent's /mode, /model, /usage, Shift+Tab and Esc when
 *  the channel has exactly one agent. Drawn as what it is given changes, not with each piece of a
 *  message: what the page gives it stays the same objects till then. */
const ChannelComposer = memo(function ChannelComposer({ composer, s, solo: sole, agents, listeners, people, quote, unquote, onEdit, onSent, onSentDone, modelOpen, setModelOpen, modeOpen, setModeOpen }: { composer: React.RefObject<ComposerHandle | null>; s: LiveSession; solo?: LiveSession; agents: AgentRow[]; listeners?: AgentRow[]; people: AgentRow[]; quote?: { n: number; who: ReactNode; text: ReactNode; edit?: boolean }; unquote: () => void; onEdit: (n: number, words: string) => Promise<void>; onSent: (x: Sent) => void; onSentDone: (x: Sent, restored?: boolean) => void; modelOpen: boolean; setModelOpen: (o: boolean) => void; modeOpen: boolean; setModeOpen: (o: boolean) => void }) {
  // The sole agent's own commands, keys and model, mode and effort: one of the channel's people's,
  // a guest's too, from what it is shown of the agent (docs/access.md "成员"; its modes no bypass).
  const solo = sole;
  useLang();
  const mode = useMode(solo ?? s);
  return (
    <Composer
      ref={composer}
      s={s}
      solo={solo}
      turn={!!solo && turning(solo) && solo.status !== "starting"}
      nicks={agents}
      listeners={listeners}
      people={people}
      quote={quote}
      unquote={unquote}
      onEdit={onEdit}
      onSent={onSent}
      onSentDone={onSentDone}
      cycleMode={solo ? mode.cycle : () => {}}
      openModel={() => solo && setModelOpen(true)}
      openMode={() => solo && setModeOpen(true)}
      openUsage={() => openUsage(usageAt(solo ?? s))}
      openContext={() => false}
      tools={
        solo ? (
          <span aria-hidden className="invisible flex w-0 overflow-hidden">
            <ModeKey mode={mode} open={modeOpen} onOpenChange={setModeOpen} />
            <ModelKey s={solo} at={isFar(s.id) ? { channel: s.id } : undefined} open={modelOpen} onOpenChange={setModelOpen} />
          </span>
        ) : undefined
      }
    />
  );
});

/** Who said a person's words, and whether it is the one looking: only those are on the right
 *  (the user, 2026-11-13); another login, an app, a Bot or another session's ir on the left, under its own face. */
export type Who = (a: Extract<Msg["author"], { kind: "person" }>) => { who: Extract<Source, { kind: "you" | "letter" }>; mine: boolean };
export function personWho(self: Parameters<typeof sourceOf>[2], terminals: Parameters<typeof sourceOf>[3], list: Session[], workspaces: { id: number; name: string }[], of?: Parameters<typeof sourceOf>[6]): Who {
  return (m) => {
    const src = withDevice(sourceOf(m.name, m.id, self, terminals, list, workspaces, of), m.device);
    const p = personPattern(m.id);
    // A letter (from another session's ir, or a plugin/peer) is never yours. A person of another
    // Iridium's: their face as it gave it (lib.ts msgOf), as a login's here is drawn.
    if (src.kind === "letter") return { who: src.channel ? { ...src, ...(m.avatar ? { avatar: m.avatar } : {}), ...(p && !src.pattern ? { pattern: p } : {}) } : src, mine: false };
    // By the login's id.
    const mine = !!self.id && m.id === self.id;
    if (src.kind === "you") return { who: p && !src.pattern ? { ...src, pattern: p } : src, mine };
    const known = terminals.find((x) => x.id === m.id);
    return { who: yours(known ? { ...known, name: m.name || known.name, ...(m.device ? { device: m.device } : {}) } : { id: m.id, name: m.name, device: m.device ?? "none" }), mine };
  };
}

/** Whether a person is the one looking, by the who of now. Kept with the log: made out here, for one
 *  made in a draw holds all that draw had. */
const mineBy = (now: RefObject<Who>) => (a: Person) => now.current(a).mine;

/** Where a session's usage is asked for (route.ts UsageAt): another Iridium's, by the session
 *  (asked of it, as its quota is); this one's, everyone's here. */
export const usageAt = (st: { id: string; node?: string }): UsageAt => (st.node ? { session: st.id } : {});

/** An agent's usage after its model's name, a strip of its own as small as a phone's (the user,
 *  2026-11-13): its context's ring, its quota's bars; each pressed, its popover. One of a node's
 *  (who.ts CAN_NODE) the same, by its state as its node gave it (st, its id "<node>/<session>"):
 *  its record's window read through its node, its usage opening this node's usage at that node. */
export function AgentBars({ a, st, can = CAN_ALL }: { a: AgentRow; st?: LiveSession; can?: Can }) {
  // Membership can arrive before state. A session hosted for us still
  // has a local record ID, unlike an agent of another node's channel.
  const id = st?.id ?? recordOf(a);
  const at = usageAt({ id, node: st?.node || a.node });
  return (
    <span className="flex shrink-0 items-center">
      <ContextRing session={id} summary={st?.context} tokens={st?.tokens} compact />
      <QuotaBars agent={a.agent} machine={st?.computer} session={id} usageAt={at} live={st?.live ?? false} using={st ? [st.model, st.pick, modelView(st).name] : []} compact usage={can.usage} />
    </span>
  );
}

/** Who has read up to here: small faces at the right, under what they last read. */
/** Whether the read marks are drawn under the messages (kumo, 2026-11-16: not shown). How far
 *  each member has read is still kept: what names a person is cleared by it. */
export const SHOW_READS: boolean = false;

export function ReadMarks({ readers, agents }: { readers: Reader[]; agents: AgentRow[] }) {
  const nameOf = (r: Reader) => pairOf(r.member)?.name || r.nick || r.name || r.member;
  const names = readers.map(nameOf).join(t("channel.event.sep"));
  // Each its own face (an agent's, a login's avatar), as beside what it says.
  const face = (r: Reader, size: number) => <MemberFace member={r.member} name={nameOf(r)} agent={r.agent ?? agents.find((x) => x.member === r.member)?.agent} size={size} />;
  return (
    <Popover.Root>
      <Popover.Trigger
        render={
          <button type="button" aria-label={t("channel.readBy", { names })} className="g-fade absolute top-full right-0 flex h-5 items-center gap-1 rounded-sm text-xs text-ink-4 hover:text-ink-3">
            <span>{t("channel.read")}</span>
            {readers.slice(0, 8).map((r) => (
              <span key={r.member} className="grid">
                {face(r, 18)}
              </span>
            ))}
          </button>
        }
      />
      <PopSurface align="end" className="no-bar max-h-[min(calc(360px*var(--s)),var(--available-height))] min-w-44 overflow-y-auto p-1.5">
        <div className="truncate px-2.5 pt-1 pb-0.5 text-xs text-ink-3">{t("channel.read")}</div>
        {readers.map((r) => (
          <div key={r.member} className="flex h-8 items-center gap-2.5 px-2.5 text-base pointer-coarse:h-9">
            {face(r, 20)}
            <span className="min-w-0 flex-1 truncate">{nameOf(r)}</span>
          </div>
        ))}
      </PopSurface>
    </Popover.Root>
  );
}

/** Something of one agent's above the composer (its queue, its asks), under its logo and nick,
 *  pressed its record (上下文, recordopen.ts). off: shown, not to be answered (the one looking is
 *  not of the channel's people). */
export function Of({ a, children, off }: { a: AgentRow; children: ReactNode; off?: boolean }) {
  // A guest sees no agent's own session (docs/access.md "成员"): its name, not a key to it.
  const full = useHostAccess();
  // Its record fetched ahead, the window whole as it opens.
  const ahead = useAhead(full ? () => void recordAhead(a.session) : undefined, [a.session, full]);
  const head = (
    <>
      <ChannelFace id={a.session} agent={a.agent} size={14} logo={12} />
      <span className="max-w-40 truncate">{a.nick}</span>
    </>
  );
  return (
    <div inert={off} className={cn(off && "opacity-60")}>
      {full ? (
        <button type="button" onClick={() => showRecord(a.session, a.nick)} {...ahead} className="g-press relative z-10 flex h-6 max-w-full items-center gap-1.5 rounded-md px-2 text-xs text-ink-2 hover:text-ink">
          {head}
        </button>
      ) : (
        <span className="relative z-10 flex h-6 max-w-full items-center gap-1.5 px-2 text-xs text-ink-2">{head}</span>
      )}
      {children}
    </div>
  );
}

function AgentConfirms({ a, place, cwd, confirms, off }: { a: AgentRow; place: string; cwd: string; confirms: Need[]; off: boolean }) {
  const shown = useHeldConfirms(confirms, place);
  const secretHere = useSecret()?.at === a.session;
  if (!shown.length && !secretHere) return null;
  return (
    <Of a={a} off={off}>
      <Asks session={a.session} place={place} asks={[]} cwd={cwd} confirms={confirms} />
    </Of>
  );
}

/** The channel's agents' asks as one queue (docs/channels.md "提问"): the oldest open, the rest one
 *  line, 还有 N 个, pressed open too. Each under its agent. */
const SEEN = new Map<string, Map<string, number>>();

export function AskQueue({ agents, states, asks, cwd, off }: { agents: AgentRow[]; states: (LiveSession | undefined)[]; asks: Map<string, Ask[]>; cwd: string; off: boolean }) {
  const [all, setAll] = useState(false);
  const key = agents.map((a) => a.session).join(",");
  let seen = SEEN.get(key);
  if (!seen) SEEN.set(key, (seen = new Map()));
  const queue = askQueue(agents.map((a) => ({ session: a.session, asks: asks.get(a.session) ?? [] })), seen);
  if (!queue.length) return null;
  const shown = all ? queue : queue.slice(0, 1);
  return (
    <>
      {shown.map((q) => {
        const a = agents.find((x) => x.session === q.session)!;
        const i = agents.indexOf(a);
        return (
          <Of key={`${q.session}:${q.ask.requestId}`} a={a} off={off}>
            <Asks session={q.session} asks={[q.ask]} cwd={states[i]?.cwd ?? cwd} />
          </Of>
        );
      })}
      {queue.length > 1 && !all && (
        <button type="button" onClick={() => setAll(true)} className="g-press relative z-10 mb-1 flex h-7 items-center rounded-md px-2 text-xs text-ink-3 hover:text-ink-2 pointer-coarse:h-9">
          {t("ask.more", { n: queue.length - 1 })}
        </button>
      )}
    </>
  );
}

/** A message as the block an agent's words are drawn from (said.tsx Assistant, which makes the
 *  members they name links): kept per message, so one drawn is not drawn again. */
const blocks = new WeakMap<Msg, Block>();
/** A message as its pictures are drawn (gallery-lib.ts), its files served as GroupView serves them:
 *  by the channel, so group-scoped and guest members can read every file shown in it. None for
 *  Iridium's lines and a crash. */
function saidOf(m: Msg, channel: string): Said[] {
  if (!m.files.length || m.kind === "error" || isEvent(m)) return [];
  if (m.author.kind === "person") return [{ words: "", files: m.files, session: channel, person: true }];
  return [{ words: fromSatori(msgWords(m).words), files: m.files, session: channel, person: false }];
}

/** Keep Satori mentions intact until Assistant renders them with the channel's members. */
function blockFor(m: Msg): Block {
  const had = blocks.get(m);
  if (had) return had;
  const words = msgWords(m).words;
  const b: Block = { at: String(m.n), kind: "assistant", text: words, ...(m.files.length ? { files: m.files } : {}), ...(m.time ? { time: m.time } : {}) };
  blocks.set(m, b);
  return b;
}

/** One speaker's rows (rows.ts Group): a person's bubbles, the first under its face and name, a
 *  bubble of what was sent from here not yet its message among them (pending); an agent's words
 *  under its head, each with its work's line; Iridium's lines. Each message by its number
 *  (data-seq, where a quote goes: jump), folding by hand or of itself (old; fold: words between
 *  agents). wrote: the messages this page saw written, drawn so to their end and never folded of
 *  themselves. hidden: those whose count of what was done before them is the line of the one
 *  before (rows.ts doneBefore). */
export type QuotedPreview = { who: string; text: string; author?: Author; plainNicks?: boolean; n?: number };
type GroupProps = { born?: Set<number>; fold?: (m: Msg) => boolean; old?: (m: Msg) => boolean; olds?: ReadonlySet<number>; jump?: (n: number) => void; g: Group<Sent>; channel: string; agents: AgentRow[]; who: Who; record: (session: string, name?: string) => void; call: (nick: string) => void; onFill?: (words: string) => void; onQuoteChoice?: (m: Msg) => void; onSent?: (x: Sent) => void; onSentDone?: (x: Sent) => void; may: boolean; quote?: (m: Msg) => void; edit?: (m: Msg) => void; quoted: (n: number) => QuotedPreview | undefined; bars?: (session: string) => ReactNode; wrote?: ReadonlySet<number>; hidden?: ReadonlySet<number>; before?: ReadonlyMap<number, Before>; pending?: (x: Sent, bare: boolean) => ReactNode; waits?: ReadonlySet<number>; activeActions?: ReadonlySet<number>; answeredTargets?: ReadonlyMap<number, ReadonlySet<string>>; answeredSigs?: ReadonlyMap<number, string>; withdraw?: (n: number) => Promise<unknown> };

/** Whether a group draws the same: its rows the same messages (the log keeps a message not changed
 *  the same object), the sets it reads saying the same of its messages, the rest the same values.
 *  One with a bubble is drawn again each time: a bubble is changed where it is (failed, sent again). */
function sameGroup(a: GroupProps, b: GroupProps): boolean {
  if (b.g.lines.some((l) => l.sent)) return false;
  for (const k of Object.keys(b) as (keyof GroupProps)[]) {
    if (k === "g" || k === "hidden" || k === "before" || k === "olds" || k === "waits" || k === "activeActions" || k === "answeredTargets" || k === "answeredSigs" || a[k] === b[k]) continue;
    return false;
  }
  if (a.g !== b.g) {
    if (a.g.key !== b.g.key || a.g.author !== b.g.author || a.g.lines.length !== b.g.lines.length || a.g.bare !== b.g.bare) return false;
    for (let i = 0; i < b.g.lines.length; i++) {
      const x = a.g.lines[i]!, y = b.g.lines[i]!;
      if (x.key !== y.key || x.m !== y.m || x.sent !== y.sent) return false;
    }
  }
  if (!a.olds !== !b.olds) return false;
  for (const l of b.g.lines) if (l.m && (a.hidden?.has(l.m.n) !== b.hidden?.has(l.m.n) || !sameBefore(a.before?.get(l.m.n), b.before?.get(l.m.n)) || a.olds?.has(l.m.n) !== b.olds?.has(l.m.n) || !!a.waits?.has(l.m.n) !== !!b.waits?.has(l.m.n) || !!a.activeActions?.has(l.m.n) !== !!b.activeActions?.has(l.m.n) || (a.answeredSigs?.get(l.m.n) ?? "") !== (b.answeredSigs?.get(l.m.n) ?? ""))) return false;
  return true;
}

const sameBefore = (a?: Before, b?: Before) => a === b || (!!a && !!b && a.from === b.from && a.to === b.to && a.after === b.after);

/** Whether a group is still written on, or at work: its height is on the move. */
const writes = (g: Group<Sent>) => g.lines.some((l) => !!(l.m?.writing || l.m?.work?.running));
/** Whether a group is all going: bubbles leaving alone (log.ts leave), its whole row fades. */
const goes = (g: Group<Sent>) => g.lines.length > 0 && g.lines.every((l) => !!l.sent?.leaving);

/** Whether a group is what it was when its row's height was taken (lazyrows.tsx): its rows the
 *  same ones, under the same head and time. */
const sameRow = (a: Group<Sent>, b: Group<Sent>) => a.key === b.key && a.author === b.author && a.bare === b.bare && a.mark === b.mark && a.lines.length === b.lines.length && a.lines.every((x, i) => x.key === b.lines[i]!.key && x.m === b.lines[i]!.m && x.sent === b.lines[i]!.sent);

function MessageBars({ a, remote, can }: { a: AgentRow; remote: string | null; can: Can }) {
  const st = useSession(remote ?? a.session);
  // Status and queue updates leave the meter subtree untouched.
  return useMemo(
    () => remote && !st ? null : <AgentBars a={a} st={st} can={remote ? can : CAN_ALL} />,
    [a, remote, can, st?.id, st?.node, st?.agent, st?.computer, st?.live, st?.model, st?.pick, st?.models, st?.context, st?.tokens],
  );
}

const arriving = new WeakSet<Sent>();

export const GroupView = memo(function GroupView({ g, channel, agents, who, record, call, onFill, onQuoteChoice, onSent, onSentDone, may, quote, edit, quoted, bars, fold, old, jump, wrote, born, hidden, before, pending, waits, activeActions, answeredTargets, answeredSigs, withdraw }: GroupProps) {
  const a = g.author;
  const size = useChatFace();
  // Its harness and folder alone, of its row of the list: not drawn again as it works. An agent of
  // another Iridium's (who.ts) has none here: its session is there.
  const chNode = a?.kind === "agent" ? farNode(channel) : undefined;
  const here = a?.kind === "agent" ? localSession({ member: agentID(a), node: a.node, ...(chNode ? { via: chNode } : {}) }) : undefined;
  const far = a?.kind === "agent" && here === undefined;
  const now = !far && a?.kind === "agent" ? agents.find((x) => x.session === a.session) : undefined;
  // Another Iridium's, as its channel's members have it: its name there, what calls it.
  const nicks = useContext(Nicks);
  const listed = far ? nicks?.people.find((x) => x.member === agentID(a)) : undefined;
  const listedAgent = useRowField(now ? undefined : here, (r) => r?.agent);
  const listedCwd = useRowField(now ? undefined : here, (r) => r?.cwd);
  // Another Iridium's: its state as its node gives it (chats.ts nodeStateAhead, asked with the
  // channel's first screen), carried as this one's are.
  const remote = chNode && a?.kind === "agent" ? recordID(a.session, chNode) : null;
  const grant = useApps().data?.apps.find((app) => far && app.id === chNode)?.linkGrant;
  const runningNode = useCarriedPick<LiveSession, LiveSession["node"] | undefined>(remote ? "session:" + remote : null, (st) => st?.node);
  const remoteAgent = useCarriedPick<LiveSession, LiveSession["agent"] | undefined>(remote ? "session:" + remote : null, (st) => st?.agent);
  const color = useAgentColor(a?.kind === "agent" ? { session: a.session, member: agentID(a), node: a.node, ...(chNode ? { via: chNode } : {}) } : undefined);
  const agentNode = useNode(a?.kind === "agent" ? (now ?? { member: agentID(a), node: runningNode || a.runningNode || a.node }) : undefined);
  const msgs = g.lines.flatMap((l) => (l.m ? [l.m] : []));
  // The channel's events (and a line of no one's), drawn by their kind, whoever did them.
  if (g.events || a?.kind === "none") return <EventLines msgs={msgs} channel={channel} may={may} />;
  if (!a || a.kind === "person")
    return (
      <Run className="flex flex-col gap-1.5">
        {g.lines.map((l, i) => {
          const sent = l.sent;
          const leaving = sent?.leaving && !goes(g);
          return (
            <div key={l.key} data-parts="" aria-hidden={leaving || undefined} className={leaving ? "g-depart [--depart-gap:0.375rem]" : undefined}
              ref={sent ? (el) => { if (el && arriving.delete(sent)) fly(el); } : undefined}>
              {l.m && l.m.author.kind === "person" ? (
                <PersonLine m={l.m} a={l.m.author} bare={i > 0 || !!g.bare} channel={channel} who={who} call={call} may={may} quote={quote} edit={edit} quoted={quoted} old={old} jump={jump} waits={!!waits?.has(l.m.n)} withdraw={withdraw} />
              ) : sent ? pending?.(sent, i > 0 || !!g.bare) : null}
            </div>
          );
        })}
      </Run>
    );
  if (a.kind === "script") return <ScriptGroup msgs={msgs} bare={g.bare} channel={channel} quote={quote} quoted={quoted} old={old} jump={jump} />;
  // Another Iridium's: its row as its message says it, drawn by the same face, card and line as
  // this one's, what may be done with it here what its node gives (who.ts canOf, CAN_NODE).
  const row: AgentRow | undefined = now ?? (far ? { ...farAgentRow({ member: agentID(a), session: a.session, nick: listed?.nick || a.nick, agent: a.agent ?? remoteAgent ?? ("" as AgentRow["agent"]), avatar: a.avatar, node: runningNode || a.runningNode || a.node, on: [] }, undefined, chNode), call: listed?.call || a.nick || agentID(a), name: a.name } : undefined);
  const can = far && grant && !grant.bash ? CAN_NODE_SHUT : canOf({ member: agentID(a), node: a.node, ...(chNode ? { via: chNode } : {}) });
  // One no longer in the channel, or an outsider writing via ir: its harness as the list has it.
  const agent = now?.agent ?? listedAgent;
  // Where its asks are answered: its session's, here; another Iridium's, the channel's.
  // Files in a channel's messages are always served through the channel.
  const work = workRuns(msgs);
  const own = far ? channel : a.session;
  const active = msgs.some((m) => m.writing || m.work?.running);
  return (
    <MsgRow>
      {g.bare ? (
        // Its run going on past an event's line: under no head again, where its words were.
        <span className="msg-gap shrink-0" style={{ width: size }} />
      ) : row ? (
        <AgentFace channel={channel} active={active} a={row} can={can} call={may ? call : undefined} record={record} may={may} size={size} />
      ) : (
        <span className="grid shrink-0 place-items-center rounded-face g-disc" style={{ width: size, height: size }}>
          {agent ? <ChannelFace id={a.session} agent={agent} size={size} logo={chatLogoSize(size)} /> : <ChannelFace id={a.session} agent={"claude"} size={size} none={<span />} />}
        </span>
      )}
      <Run className="msg-col flex min-w-0 flex-1 flex-col gap-1.5">
        <div data-lead="" className={cn("msg-head relative flex min-h-(--text-xs--line-height) min-w-0 items-center gap-1.5", g.bare && "hidden")}>
          {/* Its colour, its session's tag, a stroke over its name (colors.tsx Marked): agents of one model told apart (kumo, 2026-12-08). */}
          <Marked color={color} className="chat-sender-name max-w-[40%] shrink-0 font-medium text-ink-2">{row?.nick || a.nick}</Marked>
          {/* Clear of the stroke, which reaches past the name. */}
          <NodeChip node={agentNode} compact className={color && "ml-1"} />
          <span className="min-w-0 truncate text-xs text-ink-4">{/* What it runs as now; that not known just now (its kind's name alone: its state between
              two turns, a limit hit), what its message says it ran as, not the bare kind: the
              line shortened and the row jumped (kumo, 2026-11-25). */}
            {now?.name && !(a.name && a.name !== now.name && now.name === agentName(now.agent)) ? now.name : a.name}</span>
          {now && bars ? bars(now.session) : row && (now || (remote && can.lamp)) && <MessageBars a={row} remote={remote} can={can} />}
          <When time={msgs[0]?.time} n={msgs[0]?.n} lead />
        </div>
        {msgs.map((m) => {
          const seen = !!wrote?.has(m.n);
          return (
            <AgentLine
              key={m.n}
              m={m}
              channel={channel}
              // Another Iridium's agent: its record read there ("<node>/<session>"), its line opened
              // as this one's; nothing else of it here, its turn not stopped (can, CAN_NODE).
              session={far ? recordID(m.src?.session ?? a.session, chNode) : (m.src?.session ?? a.session)}
              own={own}
              author={agentID(a)}
              name={row?.nick || a.nick || a.name}
              cwd={listedCwd ?? ""}
              agents={agents}
              can={can}
              may={may}
              first={m === msgs[0]}
              bare={!!g.bare}
              seen={seen}
              born={born}
              hidden={!!hidden?.has(m.n)}
              before={before?.get(m.n)}
              work={work.get(m.n)}
              auto={!seen && ((fold?.(m) ?? false) || (old?.(m) ?? false))}
              q={m.quote !== undefined ? quoted(m.quote) : undefined}
              jump={jump}
              quote={quote}
              active={!!activeActions?.has(m.n)}
              answered={answeredTargets?.get(m.n)}
              answeredSig={answeredSigs?.get(m.n) ?? ""}
              onFill={onFill}
              onQuoteChoice={onQuoteChoice}
              onSent={onSent}
              onSentDone={onSentDone}
            />
          );
        })}
      </Run>
    </MsgRow>
  );
}, sameGroup);

/** A node's agent's keys, its grant giving no shell there: its record is not opened. */
const CAN_NODE_SHUT: Can = { ...CAN_NODE, open: false, record: false };

/** How a message this page saw written is drawn: still being written, and whole. */
const WRITING: AsDraft = { live: true };
const WRITTEN: AsDraft = { live: false };

type LineProps = {
  m: Msg; channel: string; session: string; own: string; author: string; name: string; cwd: string; agents: AgentRow[]; can: Can; may: boolean;
  first: boolean; bare: boolean; seen: boolean; born?: Set<number>; hidden: boolean; before?: Before; work?: Work; auto: boolean; q?: QuotedPreview;
  jump?: (n: number) => void; quote?: (m: Msg) => void; active: boolean; answered?: ReadonlySet<string>; answeredSig?: string;
  onFill?: (words: string) => void; onQuoteChoice?: (m: Msg) => void; onSent?: (x: Sent) => void; onSentDone?: (x: Sent) => void;
};
const sameWords = (a: unknown, b: unknown) => a === b || (!!a && !!b && JSON.stringify(a) === JSON.stringify(b));
/** Whether a message draws the same: what it is given is, what GroupView works out anew (its quote,
 *  its span of work) by what it says. */
const sameLine = (a: LineProps, b: LineProps) =>
  (Object.keys(b) as (keyof LineProps)[]).every((k) => (k === "answered" ? true : k === "q" || k === "work" || k === "before" ? sameWords(a[k], b[k]) : a[k] === b[k]));

/** One message of an agent's in its group: its words, its work's line, its keys. Drawn again for its
 *  own change, not for the one being written under it: an agent at work says a dozen in a row. */
const AgentLine = memo(function AgentLine({ m, channel, session, own, author, name, cwd, agents, can, may, first, bare, seen, born, hidden, before, work, auto, q, jump, quote, active, answered, onFill, onQuoteChoice, onSent, onSentDone }: LineProps) {
  const w = msgWords(m);
  const said = !!w.words.trim() || m.files.length > 0 || w.forwards.length > 0;
  const line = (props: { work?: Work; did?: Did; span?: { from: number; to: number; after?: number }; part?: string }) => <WorkLine channel={channel} n={m.n} session={session} may={may} esc={agents.length === 1} can={can} writing={!!m.writing} {...props} />;
  return (
    <RunLine
      time={m.time}
      n={m.n}
      data-seq={m.n}
      // Its own time and number beside it, over it; the first's are on the head (When lead).
      data-lead={first && !bare ? "" : undefined}
      className="group/line relative"
      // Come by an event: in as a bubble sent from here comes (kumo, 2026-11-24), its
      // head with it where it is the first of its sender's run.
      ref={(el) => void (el && born?.delete(m.n) && pushIn(first ? (el.closest<HTMLElement>("[data-row]") ?? el) : el))}
    >
      {/* An ask: its card while open, a line once over, who answered it there. */}
      {m.kind === "ask" && <AskLine session={own} m={m} cwd={cwd} off={!may || !can.ask} />}
      {/* What an older message says was done before it, where the one before has no line of its own for it. */}
      {/* No work of its own (said before messages carried it, or a twin where it was called): its steps from its record, by the span it says, as before. */}
      {!m.work && !hidden && (m.did || (m.src?.from !== undefined && !!m.src.to)) && line({ ...(m.did ? { did: m.did } : {}), ...(m.src?.from !== undefined && m.src.to ? { span: { from: m.src.from, to: m.src.to } } : {}) })}
      {/* Work of its own: what it did before its words (its first thought), on a line over them (rows.ts wordsBefore). */}
      {m.work && before && line({ span: before, part: "before" })}
      {/* Its process ended badly: the channel's message of it, said as such (the line under
          the conversation it was is gone: kumo, 2026-11-25). */}
      {said && m.kind === "error" && <Crash error={w.words} at="said" />}
      {m.quote !== undefined && (
        <div className="mb-1">
          <Quoted n={m.quote} q={q} channel={channel} jump={jump} />
        </div>
      )}
      {said && m.kind !== "error" && m.kind !== "ask" && (
        <Foldable scope={channel} id={`m${m.n}`} auto={auto} lines={linesOf(w.words)}>
          {(wrap) => (
            <Copyable copy={withForwards(w.words, w.forwards)} who={name} parts quote={quote && (() => quote(m))} act={m.kind === "error" || m.kind === "ask" ? undefined : { channel, seq: m.n, may }}>
              {wrap(
                <>
                  <Assistant b={blockFor(m)} session={channel} draft={seen ? (m.writing ? WRITING : WRITTEN) : undefined} />
                  <Forwards fs={w.forwards} />
                </>,
              )}
            </Copyable>
          )}
        </Foldable>
      )}
      {work && line({ work })}
      {(m.wait || m.buttons?.length) && (
        <ReplyActions
          channel={channel}
          author={author}
          seq={m.n}
          onFill={onFill}
          onQuote={onQuoteChoice ? () => onQuoteChoice(m) : undefined}
          onSent={onSent}
          onSentDone={onSentDone}
          wait={m.wait}
          buttons={m.buttons}
          active={active}
          answered={answered}
          may={may}
          agents={agents}
        />
      )}
    </RunLine>
  );
}, sameLine);

/** An agent's words of another Iridium carried as a login's (lib.ts far): its line what its message
 *  says, its turn stopped through Iridium's button (a far line's stop), nothing else of it here. */
const FAR_LINE: Can = { ...CAN_NONE, stop: true };

/** A person's message: a bubble, or a letter (another session's ir, a plugin, a peer); bare: under
 *  the head of the one before it from the same sender. */
/** waits: it waits in its agents' queues still, none has taken it: yours may be taken back (withdraw). */
function PersonLine({ m, a, bare, channel, who, call, may, quote, edit, quoted, old, jump, waits, withdraw }: { m: Msg; a: Extract<Msg["author"], { kind: "person" }>; bare: boolean; channel: string; who: Who; call: (nick: string) => void; may: boolean; quote?: (m: Msg) => void; edit?: (m: Msg) => void; quoted: (n: number) => QuotedPreview | undefined; old?: (m: Msg) => boolean; jump?: (n: number) => void; waits?: boolean; withdraw?: (n: number) => Promise<unknown> }) {
  const was = who(a);
  // Of another Iridium (its ID's node, who.ts): its node's badge on its face.
  const node = a.node;
  const by = node ? { ...was, who: { ...was.who, node } } : was;
  const w = msgWords(m);
  // Its files; those its forwards' messages carry are drawn in the forward, not under it.
  const inside = w.forwards.length ? fwdFileRefs(w.forwards) : undefined;
  const body = [
    ...m.files.filter((f) => !inside?.has(f.ref)).map((f) => <Attached key={f.ref} session={channel} f={f} />),
    ...(w.procs.length ? [<ProcCards key="procs" procs={w.procs} />] : []),
    ...(w.forwards.length ? [<Forwards key="forwards" fs={w.forwards} right={by.mine} at={{ session: channel, files: m.files }} />] : []),
  ];
  const over = m.choice !== undefined ? <Chosen n={m.choice} q={quoted(m.choice)} channel={channel} jump={jump} /> : m.quote !== undefined ? <Quoted n={m.quote} q={quoted(m.quote)} channel={channel} jump={jump} /> : undefined;
  const isChoice = m.choice !== undefined;
  // An agent's words of another Iridium (docs/link.md): drawn as an agent's, written as they come.
  const far = !!m.far && !by.mine;
  const wrote = useRef(false);
  if (m.writing) wrote.current = true;
  // Its key to take it back made once it has waited, kept to fade out as it is taken.
  const waited = useEver(!!waits && by.mine);
  const said = !!w.words.trim();
  // Its ask, carried here: its card while open, a line once over, as an agent's own here.
  const asks = far && !!(m.ask || m.asked);
  const flow = asks ? <AskLine session={channel} m={m} cwd="" off={!may} far={{ mine: !!m.askFor && who({ kind: "person", id: m.askFor, name: "" }).mine }} /> : far ? (said ? <Assistant b={blockFor(m)} session={channel} draft={wrote.current ? { live: !!m.writing } : undefined} /> : null) : undefined;
  const foot = far && (m.work || m.writing) ? <WorkLine channel={channel} n={m.n} session={`far:${channel}:${m.n}`} work={m.work} writing={m.writing} may={may} can={FAR_LINE} away={node && node !== farNode(channel) ? { node, path: "" } : undefined} stop={() => api.button(`far:${channel}:${m.n}:stop`)} /> : undefined;
  return (
    <div data-seq={m.n} data-parts="">
      <Foldable scope={channel} id={`m${m.n}`} auto={old?.(m) ?? false} lines={linesOf(w.words)}>
        {(wrap) => (
          <Copyable copy={withForwards(w.words, w.forwards)} who={by.who.name} parts quote={quote && (() => quote(m))} edit={edit && by.mine && w.words.trim() ? () => edit(m) : undefined} act={{ channel, seq: m.n, may, botTask: by.mine && m.kind === "user", side: by.mine ? "right" : "left" }}>
            {by.who.kind === "letter" ? (
              <Letter
                src={by.who}
                text={w.words}
                time={m.time}
                n={m.n}
                onJump={(sid) => showRecord(sid)}
                bare={bare}
                words={wrap(
                  <>
                    <NickWords text={w.words} n={m.n} />
                    {m.edited && <EditedMark />}
                  </>,
                )}
                flow={flow === undefined || flow === null ? flow : wrap(flow)}
                foot={foot}
                quote={over}
                choice={isChoice}
                menu={by.who.channel ? (at, close) => <PersonMenu name={a.name} call={may ? call : undefined} at={at} close={close} /> : undefined}
                card={by.who.channel ? <PersonCard user={a.id} name={a.name} avatar={by.who.avatar} call={may ? call : undefined} /> : undefined}
              >
                {body}
              </Letter>
            ) : (
              <YouBubble
                text={w.words}
                who={by.who}
                left={!by.mine}
                time={m.time}
                n={m.n}
                bare={bare}
                words={wrap(
                  <>
                    <NickWords text={w.words} n={m.n} />
                    {m.edited && <EditedMark />}
                  </>,
                )}
                flow={flow === undefined || flow === null ? flow : wrap(flow)}
                foot={foot}
                quote={over}
                choice={isChoice}
                withdraw={waited && withdraw ? { on: !!waits, press: () => withdraw(m.n) } : undefined}
                menu={by.mine ? undefined : (at, close) => <PersonMenu name={a.name} call={may ? call : undefined} at={at} close={close} />}
                card={<PersonCard user={a.id} name={a.name} avatar={by.who.avatar} call={may && !by.mine ? call : undefined} />}
              >
                {body}
              </YouBubble>
            )}
          </Copyable>
        )}
      </Foldable>
      {by.mine && m.kind === "user" && <BotBadge seq={m.n} />}
    </div>
  );
}

/** A command's messages (docs/channels.md "命令"): its name over what it printed, Iridium's face
 *  (kumo, 2026-11-24: no face of its own), as an agent's words are drawn. Iridium is no member of
 *  a channel and says nothing there (kumo, 2026-12-07): the command's name, not Iridium's. */
const scriptName = (m?: Msg) => (m?.author.kind === "script" ? m.author.name : "");

function ScriptGroup({ msgs, bare, channel, quote, quoted, old, jump }: { msgs: Msg[]; bare?: boolean; channel: string; quote?: (m: Msg) => void; quoted: (n: number) => QuotedPreview | undefined; old?: (m: Msg) => boolean; jump?: (n: number) => void }) {
  const size = useChatFace();
  // Its face pressed: the command's card (script.tsx), for one who sees the channel's commands.
  const name = scriptName(msgs[0]);
  const script = useScripts(channel)?.find((x) => x.name === name);
  const known = !!script;
  // Its card (paged: its menu's 运行 and 编辑 open it on theirs) and its menu, one open at a time
  // (facepop.ts; kumo, 2026-12-08: both were open at once).
  // Its runs fetched ahead, idle and as its face is pointed at or pressed: its card whole as it opens.
  const qc = useQueryClient();
  const seen = useAhead(known ? () => runsAhead(qc, channel, name) : undefined, [known, channel, name]);
  const pop = useFacePop<ScriptPage>({ open: { k: "card", name }, ahead: seen });
  return (
    <MsgRow>
      {bare ? (
        <span className="msg-gap shrink-0" style={{ width: size }} />
      ) : known ? (
        <>
          <button type="button" aria-label={name} {...pop.keys} className="g-press shrink-0 cursor-pointer rounded-full select-none [-webkit-touch-callout:none]">
            <ServerFace size={size} script />
          </button>
          {pop.cardEver && <ScriptPop channel={channel} anchor={pop.face} page={pop.card} done={() => pop.cardChange(false)} still />}
          {pop.menuEver && <ScriptMenu channel={channel} name={name} at={pop.menuAt} close={pop.closeMenu} open={pop.setCard} />}
        </>
      ) : (
        <ServerFace size={size} script />
      )}
      <Run className="msg-col flex min-w-0 flex-1 flex-col gap-1.5">
        <div data-lead="" className={cn("msg-head relative flex min-h-(--text-xs--line-height) min-w-0 items-center gap-1.5", bare && "hidden")}>
          {/* Its colour a stroke over its name, as an agent's (colors.tsx). */}
          <Marked color={script?.color} className="chat-sender-name font-medium text-ink-2">
            {scriptName(msgs[0])}
          </Marked>
          <When time={msgs[0]?.time} n={msgs[0]?.n} lead />
        </div>
        {msgs.map((m) => {
          const w = msgWords(m);
          return (
            <RunLine key={m.n} time={m.time} n={m.n} data-seq={m.n} data-lead={m === msgs[0] && !bare ? "" : undefined} className="group/line relative">
              {m.quote !== undefined && (
                <div className="mb-1">
                  <Quoted n={m.quote} q={quoted(m.quote)} channel={channel} jump={jump} />
                </div>
              )}
              <Foldable scope={channel} id={`m${m.n}`} auto={old?.(m) ?? false} lines={linesOf(w.words)}>
                {(wrap) => (
                  <Copyable copy={withForwards(w.words, w.forwards)} who={scriptName(m)} parts quote={quote && (() => quote(m))} act={{ channel, seq: m.n, may: !!quote }}>
                    {wrap(
                      <>
                        <Assistant b={blockFor(m)} session={channel} plainNicks />
                        <Forwards fs={w.forwards} />
                      </>,
                    )}
                  </Copyable>
                )}
              </Foldable>
            </RunLine>
          );
        })}
      </Run>
    </MsgRow>
  );
}

/** The message one answers, over the words that answer it and touching them, as chat apps put
 *  it: in a person's bubble at its top, over an agent's words (kumo, 2026-11-26: a grey block
 *  under them, in a run of several, was not told from the next one's). One line, as the composer
 *  shows it (said.tsx QuoteLine), who said it and its words; the number alone when the page has not got it; taken back,
 *  the number and so (docs/channels.md "撤回"). Pressed, the message itself (jump). */
function quoteNodes(q: QuotedPreview, channel: string): { who: ReactNode; text: ReactNode } {
  return {
    who: <QuoteWho name={q.who} author={q.author} channel={channel} />,
    text: <NickWords text={q.text} n={q.n} plainNicks={q.plainNicks} line />,
  };
}

function QuoteWho({ name, author, channel, inline }: { name: string; author?: Author; channel: string; inline?: boolean }) {
  const color = useAgentColor(author?.kind === "agent" ? { session: author.session, member: agentID(author), node: author.node } : undefined);
  const scripts = useScripts(author?.kind === "script" ? channel : "");
  const tag = author?.kind === "script" ? scripts?.find((x) => x.name === author.name)?.color : color;
  return <Marked color={tag} inline={inline}>{name}</Marked>;
}

function Quoted({ n, q, channel, jump }: { n: number; q?: QuotedPreview; channel: string; jump?: (n: number) => void }) {
  const gone = useRecalled(channel, n);
  const shown = !gone && q ? quoteNodes(q, channel) : undefined;
  const body = gone ? <QuoteLine words={t("channel.quoteGone", { n })} /> : shown ? <QuoteLine who={shown.who} words={shown.text} /> : <QuoteLine words={`#${n}`} />;
  const cls = cn(QUOTE_LINE, "max-w-[min(calc(560px*var(--s)),100%)]");
  if (!jump || gone) return <div className={cls}>{body}</div>;
  return (
    <button type="button" onClick={() => jump(n)} className={cn(cls, "g-press cursor-pointer hover:text-ink-2")}>
      {body}
    </button>
  );
}

function Chosen({ n, q, channel, jump }: { n: number; q?: QuotedPreview; channel: string; jump?: (n: number) => void }) {
  const gone = useRecalled(channel, n);
  let body: ReactNode;
  if (gone) {
    body = <ChoiceLine>{t("channel.quoteGone", { n })}</ChoiceLine>;
  } else if (q) {
    const [before, after = ""] = t("reply.choice", { who: "\u0000", n }).split("\u0000");
    body = (
      <ChoiceLine>
        {before}
        <span className="font-medium text-ink-2">
          <QuoteWho name={q.who} author={q.author} channel={channel} inline />
        </span>
        {after}
      </ChoiceLine>
    );
  } else {
    body = <ChoiceLine>{t("reply.choiceSeq", { n })}</ChoiceLine>;
  }
  const cls = cn(QUOTE_LINE, "max-w-[min(calc(560px*var(--s)),100%)]");
  if (!jump || gone) return <div data-choice-of={n} className={cls}>{body}</div>;
  return (
    <button type="button" data-choice-of={n} onClick={() => jump(n)} className={cn(cls, "g-press cursor-pointer hover:text-ink-2")}>
      {body}
    </button>
  );
}

const EVENT_KEYS = ["join", "joinBy", "leave", "leaveSelf", "rename", "recv", "on", "wake", "approvers", "everyone", "added", "removed", "undelivered", "undeliveredWhy", "stopped", "silent", "silentWhy", "silentStopped", "silentQuota", "silentQuotaAt", "silentQuotaGrace", "silentQuotaGraceAt", "silentQuotaLimit", "silentQuotaLimitAt", "silentQuotaLimitTier", "silentQuotaLimitTierAt", "by", "sep", "profile", "profileChannel", "profileNoBy", "profileChannelNoBy"] as const;
const SCRIPT_KEYS = { add: "scriptAdd", remove: "scriptRemove", enabled: "scriptEnabled", disabled: "scriptDisabled", changed: "scriptChanged", renamed: "scriptRenamed" } as const;
const WHAT_KEYS = ["name", "nick", "persona", "avatar"] as const;

/** The time said over a run (rows.ts grouped: a while since the row before, a day changed, the
 *  channel's first): today's by its clock, yesterday's so, older by its date as a message's own
 *  time says it (dayOf), not by a weekday alone (kumo, 2026-11-26; otae, 2026-11-30: "周六 13:28"
 *  said no date). One line, its height the same whatever it says. */
function TimeMark({ at }: { at: number }) {
  useLang();
  const day = markDay(at);
  return <div className="mb-3 flex h-4 items-center justify-center text-xs leading-4 text-ink-4 tabular-nums">{`${day} ${clock(at)}`}</div>;
}

/** The kinds of Iridium's lines that, one after another, are said as one: "A, B joined". */
const MERGED = new Set(["join", "leave"]);
/** Who did event m, by name ("" no one): its author's, else what a line before 0.2.118 said. */
function actorName(m: Msg): string {
  const a = m.author;
  const name = a.kind === "agent" ? a.nick || a.name : a.kind === "person" || a.kind === "script" ? a.name : "";
  return m.event ? eventBy(m.event, name) : name;
}
/** Who did event m, by full member ID ("" no one). */
function actorID(m: Msg): string {
  const a = m.author;
  return a.kind === "agent" ? agentID(a) : a.kind === "person" ? a.id : "";
}

/** An event's line in the page's words (key), who did it in its {by} drawn as ActorLink. */
function byWords(m: Msg, key: "channel.event.resumed" | "channel.event.recall", vars: Record<string, string | number> = {}) {
  const [before, after = ""] = t(key, { ...vars, by: "\u0000" }).split("\u0000");
  return (
    <>
      {before}
      <ActorLink a={m.author} name={actorName(m)} />
      {after}
    </>
  );
}

/** How many events in a row are shown before the rest are folded under one. */
const EVENTS_SHOWN = 3;

/** Iridium's lines one after another: those of one kind (joined, removed) as one line; more than
 *  EVENTS_SHOWN, the first under one line that says how many, opened as it is pressed (kumo,
 *  2026-11-26). */
function EventLines({ msgs, channel, may }: { msgs: Msg[]; channel: string; may?: boolean }) {
  const [open, setOpen] = useState(false);
  const runs: Msg[][] = [];
  for (const m of msgs) {
    const r = runs.at(-1), k = m.event?.type;
    if (r && k && MERGED.has(k) && r[0]!.event?.type === k && m.event?.nick && actorName(r[0]!) === actorName(m) && eventSelf(r[0]!.event!, actorName(r[0]!), actorID(r[0]!)) === eventSelf(m.event!, actorName(m), actorID(m))) r.push(m);
    else runs.push([m]);
  }
  const line = (r: Msg[]) => (r[0]!.event?.type === "stopped" && r[0]!.event.count ? <PausedLine key={r[0]!.n} m={r[0]!} channel={channel} may={may} /> : r[0]!.event?.type === "resumed" ? <Line key={r[0]!.n}>{byWords(r[0]!, "channel.event.resumed", { seq: r[0]!.event.seq ?? "" })}</Line> : <EventLine key={r[0]!.n} m={r[0]!} also={r.slice(1)} channel={channel} />);
  if (runs.length <= EVENTS_SHOWN) return <div className="flex flex-col gap-0.5">{runs.map(line)}</div>;
  const hid = runs.slice(0, runs.length - (EVENTS_SHOWN - 1));
  // Opened: its height not glided (docs/动画.md 4: the conversation's scroll keeps what is seen).
  return (
    <div className="flex flex-col gap-0.5">
      {open ? (
        hid.map(line)
      ) : (
        <button type="button" onClick={() => setOpen(true)} className="g-press py-1 text-xs leading-4 text-ink-4 hover:text-ink-3">
          {t("channel.eventsMore", { n: hid.length })}
        </button>
      )}
      {runs.slice(hid.length).map(line)}
    </div>
  );
}

/** Agents passing a message on paused (relay Stopped: MaxIdle turns in a row of words alone; a
 *  line before 2026-12-24 may be of turns of any kind), and 继续 for one of its people: the count begins
 *  anew and the message is passed on, once (one gone on with already: the key goes). */
function PausedLine({ m, channel, may }: { m: Msg; channel: string; may?: boolean }) {
  useLang();
  const [state, setState] = useState<"" | "going" | "done">("");
  const e = m.event!;
  const words = t(e.reason === "idle" ? "channel.event.pausedIdle" : "channel.event.paused", { n: e.count ?? 0, seq: e.seq ?? "" });
  const go = () => {
    setState("going");
    api.goOn(channel, e.seq ?? 0).then(
      () => setState("done"),
      (err) => {
        const already = faultOf(err) === "already_gone_on";
        setState(already ? "done" : "");
        if (!already) toast(errText(err), { error: true });
      },
    );
  };
  const key = may && state !== "done" && (
    <button type="button" disabled={state === "going"} onClick={go} className="g-press shrink-0 rounded-sm px-1 font-medium text-ink-2 hover:text-ink disabled:opacity-50">
      {t("channel.goOn")}
    </button>
  );
  return <Line tail={key || undefined}>{words}</Line>;
}

/** A line of Iridium's own: what happened to the channel (who joined, left, was renamed, what one
 *  receives, its people), in the page's words, the agent in it as its nick is drawn elsewhere;
 *  one with no event (an older line), its own text. also: more of the same kind after it, their
 *  agents named with its own. */
function EventLine({ m, also = [], channel }: { m: Msg; also?: Msg[]; channel: string }) {
  useLang();
  const d = useApps().data;
  const { whole, onWhole } = useRecvLabel(channel);
  const words = { ...Object.fromEntries(EVENT_KEYS.map((k) => [k, t(`channel.event.${k}`)])), script: Object.fromEntries(Object.entries(SCRIPT_KEYS).map(([k, v]) => [k, t(`channel.event.${v}`)])), what: Object.fromEntries(WHAT_KEYS.map((k) => [k, t(`channel.what.${k}`)])), whatSep: t("channel.what.sep"), cause: faultText, resetTime: (ms: number) => { const d = dayOf(ms); return d ? `${d} ${clock(ms)}` : clock(ms); }, tiers: { basic: t("quota.tierBasic"), admin: t("quota.tierAdmin"), all: t("quota.tierAll") }, reasons: { 余额不足: t("channel.reason.balance"), 认证失败: t("channel.reason.auth"), 请求太频繁: t("channel.reason.rate") } } as unknown as EventWords;
  // A message taken back: who did it (docs/channels.md "撤回").
  if (m.event?.type === "recall") return <Line>{byWords(m, "channel.event.recall")}</Line>;
  const parts = m.event && eventParts(m.event, words, actorName(m), actorID(m));
  if (!parts) return <Line>{m.text}</Line>;
  const apps = appsNamed(d?.apps ?? []);
  return (
    <Line>
      {parts.map((p, i) => (typeof p === "string" ? p : "by" in p ? <ActorLink key={i} a={m.author} name={p.by} /> : "nick" in p ? [{ nick: p.nick, member: m.event?.member }, ...also.map((x) => ({ nick: x.event?.nick ?? "", member: x.event?.member }))].map((item, j) => (j ? [t("channel.event.sep"), <NickLink key={`${i}.${j}`} nick={item.nick} member={item.member} />] : <NickLink key={i} nick={item.nick} member={item.member} />)) : "recv" in p ? whole(p.recv) : "on" in p ? onWhole(p.on) : "approvers" in p ? (p.approvers.length ? whole(p.approvers) : t("channel.approveDefault")) : p.people.map((x) => personName(x, apps, d?.logins ?? [])).join(t("channel.event.sep"))))}
    </Line>
  );
}
