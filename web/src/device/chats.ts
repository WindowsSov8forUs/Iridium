// The chats this device keeps (docs/web.md "本机缓存"): of each session visited, the newest page
// of its record as its first screen draws it (the older pages are not kept: scrolling up asks for
// them), its state and members, and with other agents in its channel the channel's newest
// messages and their states. Opening it draws this at once; the
// server's first screen takes its place as it comes (chats.ts take, log.ts take). Written as a
// turn ends, as the page goes to the background, and when idle; never at each piece. Let go as
// the session is archived or deleted, unused for the days kept, past the size (store.ts sweep),
// and all of it as the login ends. A copy of another format is dropped, never moved on.
import { queryClient } from "../api/client";
import type { Block, ChannelMembers, ChannelReads, Session, SessionState } from "../api/types.gen";
import { heldChats, lineOf, peekChat, type Chat } from "../chats";
import type { Msg } from "../chat/channel/lib";
import { channelLog, heldLog, keptChannelIds, onChannelLog } from "../chat/channel/log";
import { collectSpans, onSpans, restoreSpans, spansMark, type KeptSpan } from "../chat/spans";
import { putReactions, reactionsIn } from "../chat/reactions";
import type { ReactionSum } from "../api/client";
import { farNode, isFar } from "../node";
import { byIdOf, getCarried, rowIn, onCarried, setCarried } from "../store";
import { recordID, who } from "../who";
import { listFromDevice, nodeRowsFromDevice } from "./first";
import { asked, db, done, drop, entries, getConf } from "./store";
import { clearTimelineMem } from "./timelines";

/** The copy's format: one that is not this is dropped whole (5: minimal brief step spans kept
 *  with each channel's copy so reload draws tool rows from cache without storing heavy outputs). */
export const FORMAT = 5;
/** As much of the record as its newest page (internal/transcript PageMessages, PageBlocks). */
const PAGE_MESSAGES = 20;
const PAGE_BLOCKS = 200;
/** As many of the channel's newest messages. */
const CHANNEL_MESSAGES = 50;

export type Copy = {
  key: string;
  v: number;
  at: number;
  session?: SessionState;
  page?: { blocks: Block[]; start: number; end: number; more: boolean };
  members?: ChannelMembers;
  reads?: ChannelReads;
  chan?: { msgs: Msg[]; more: boolean };
  /** The reactions on its messages, by number (chat/reactions.ts): drawn with them. */
  reactions?: [number, ReactionSum[]][];
  sessions?: Record<string, SessionState>;
  spans?: KeptSpan[];
};

const keyOf = (id: string) => `chat:${id}`;

/** The newest page of blocks, as the server makes one: back to PAGE_MESSAGES things said or
 *  PAGE_BLOCKS blocks, begun at a line's first block. */
export function newestPage(blocks: Block[], start: number, more: boolean): NonNullable<Copy["page"]> {
  let i = blocks.length;
  let said = 0;
  while (i > 0 && blocks.length - i < PAGE_BLOCKS && said < PAGE_MESSAGES) {
    const b = blocks[--i]!;
    if (b.kind === "user" || (b.kind === "assistant" && b.text?.trim())) said++;
  }
  while (i > 0 && i < blocks.length && lineOf(blocks[i]!) === lineOf(blocks[i - 1]!)) i++;
  const kept = blocks.slice(i);
  const end = kept.length ? lineOf(kept.at(-1)!) + 1 : start;
  return { blocks: kept, start: i > 0 && kept.length ? lineOf(kept[0]!) : start, end, more: i > 0 || more };
}

/** What this device keeps of channel id now; null if nothing worth it (its page not come, or the
 *  copy put in not yet checked against the server's). */
export function copyOf(id: string, it?: Chat, now = Date.now()): Copy | null {
  const ch = heldLog(id);
  const log = it?.log;
  const hasCh = !!ch && ch.loaded && !ch.restored;
  const hasRec = !!log && log.loaded && !log.restored && log.blocks.length > 0;
  if (!hasCh && !hasRec) return null;
  const c: Copy = { key: keyOf(id), v: FORMAT, at: now };
  if (hasRec && !hasCh) {
    const page = newestPage(log!.blocks, log!.start, log!.more);
    page.end = log!.end;
    c.page = page;
  }
  const st = getCarried<SessionState>(`session:${id}`);
  if (st) c.session = st;
  const members = queryClient.getQueryData<ChannelMembers>(["members", id]);
  if (members) c.members = members;
  if (hasCh) {
    const msgs = ch!.msgs.slice(-CHANNEL_MESSAGES);
    c.chan = { msgs, more: ch!.more || ch!.msgs.length > msgs.length };
    const rs = reactionsIn(id);
    if (rs.length) c.reactions = rs;
    const sp = collectSpans(msgs);
    if (sp.length) c.spans = sp;
    const reads = getCarried<ChannelReads>(`reads:${id}`);
    if (reads) c.reads = reads;
    const sessions: Record<string, SessionState> = {};
    const chNode = farNode(id);
    for (const m of members?.members ?? []) {
      const w = !m.session && m.node ? who(m) : undefined;
      const rec = m.session || (w?.kind === "agent" && w.node && w.session ? recordID(w.session, chNode || w.node) : undefined);
      if (!rec || rec === id) continue;
      const s = getCarried<SessionState>(`session:${rec}`);
      if (s) sessions[rec] = s;
    }
    c.sessions = sessions;
  }
  return c;
}

/** Puts this device's copy of channel id's chat into memory, if there is one and chats are kept:
 *  says whether it did. */
export async function restore(id: string, it: Chat, accept: (copy: Copy) => boolean): Promise<boolean> {
  const conf = await getConf();
  if (!conf.chats) return false;
  const d = await db();
  if (!d) return false;
  const c = await asked(d.transaction("chats").objectStore("chats").get(keyOf(id)) as IDBRequest<Copy | undefined>).catch(() => undefined);
  if (!c) return false;
  if (c.v !== FORMAT) {
    void drop([c.key]);
    return false;
  }
  if (!accept(c)) return false;
  // Step spans of past messages are immutable transcript slices: restore them even when newer
  // messages arrived in the channel since c.at.
  if (c.spans?.length) restoreSpans(c.spans);
  // Always draw the cached copy on frame 0 even if newer messages arrived since c.at: firstScreen
  // refreshes in the background and ChannelLog.take (bump late, scroll/scroll.tsx) / Messages.retake merge
  // server updates in place without blanking the pane or jumping the scroll position.
  const key = `session:${id}`;
  if (c.session && !getCarried(key)) setCarried(key, c.session);
  if (c.page && !it.log.loaded) {
    it.log.take(c.page);
    it.log.restored = true;
    it.log.came = 0;
  }
  if (c.members && !queryClient.getQueryData(["members", id])) queryClient.setQueryData(["members", id], c.members);
  if (c.chan) {
    if (c.reactions) putReactions(id, c.reactions);
    channelLog(id).log.restore(c.chan.msgs, c.chan.more);
    if (c.reads && !getCarried(`reads:${id}`)) setCarried(`reads:${id}`, c.reads);
    for (const [x, st] of Object.entries(c.sessions ?? {})) if (!getCarried(`session:${x}`)) setCarried(`session:${x}`, st);
  }
  void used(c.key);
  return true;
}

/** Marks key used now (opened). */
async function used(key: string) {
  const d = await db();
  if (!d) return;
  const t = d.transaction("entries", "readwrite");
  const s = t.objectStore("entries");
  const q = s.get(key);
  q.onsuccess = () => q.result && s.put({ ...q.result, used: Date.now() });
  await done(t).catch(() => {});
}

/** The version of each chat as last written, by session: one unchanged is not written again. */
const written = new Map<string, string>();
const versionOf = (id: string, it?: Chat) => {
  const ch = heldLog(id);
  return `${it?.log.version ?? 0}.${ch?.version ?? 0}.${ch ? spansMark(ch.msgs.slice(-CHANNEL_MESSAGES)) : ""}`;
};

/** Writes the copies of these chats (those kept in memory, by default) that changed. */
export async function save(ids?: string[]) {
  const conf = await getConf();
  if (!conf.chats) return;
  const d = await db();
  if (!d) return;
  const now = Date.now();
  const copies: Copy[] = [];
  const allIds = ids ?? [...new Set([...keptChannelIds(), ...heldChats().map((c) => c.log.id)])];
  for (const id of allIds) {
    const it = peekChat(id);
    const v = versionOf(id, it);
    if (written.get(id) === v) continue;
    const c = copyOf(id, it, now);
    if (!c) continue;
    copies.push(c);
    written.set(id, v);
  }
  if (!copies.length) return;
  const t = d.transaction(["chats", "entries"], "readwrite");
  for (const c of copies) {
    let size = 0;
    try {
      size = JSON.stringify(c).length * 2;
    } catch {
      continue;
    }
    t.objectStore("chats").put(c);
    t.objectStore("entries").put({ key: c.key, cat: "chat", size, used: now });
  }
  await done(t).catch(() => {
    for (const c of copies) written.delete(c.key.slice(5));
  });
}

/** Whether cached chat id should be dropped because its session/channel is archived or deleted.
 *  Linked node channels ("<node>/<id>") are not in the local "list": keep them unless noderows was
 *  read from the server, that node is online, and the channel is missing or archived there. */
export function shouldUnload(
  id: string,
  live: ReadonlyMap<string, Session>,
  far?: { read: boolean; onlineNodes?: ReadonlySet<string>; channels?: ReadonlyMap<string, Session> },
): boolean {
  if (!isFar(id)) {
    const s = live.get(id);
    return !s || !!s.archived;
  }
  if (!far?.read || !far.channels) return false;
  const node = farNode(id);
  if (!node || (far.onlineNodes && !far.onlineNodes.has(node))) return false;
  const s = far.channels.get(id);
  if (s?.offline) return false;
  return !s || !!s.archived;
}

/** The chats this device keeps whose sessions are archived or gone from the list: let go. */
export async function unload(list: Session[]) {
  if (!list.length) return;
  const live = byIdOf(list);
  const carriedNr = !nodeRowsFromDevice()
    ? getCarried<{ guilds: { node?: string; offline?: boolean }[]; channels: Session[] }>("noderows")
    : undefined;
  const queryNr =
    (queryClient.getQueryState(["noderows"])?.dataUpdatedAt ?? 0) > 0
      ? queryClient.getQueryData<{ guilds: { node?: string; offline?: boolean }[]; channels: Session[] }>(["noderows"])
      : undefined;
  const nr = carriedNr ?? queryNr;
  const nrRead = nr !== undefined;
  const apps = queryClient.getQueryData<{ apps?: { id: string; online?: boolean }[] }>(["apps"])?.apps;
  const onlineNodes = nr
    ? new Set(
        (apps ?? [])
          .filter((a) => a.online && !nr.guilds.some((g) => g.node === a.id && g.offline))
          .map((a) => a.id),
      )
    : undefined;
  const far = nr ? { read: nrRead, onlineNodes, channels: new Map(nr.channels.map((c) => [c.id, c])) } : undefined;
  const all = await entries();
  const gone = all.filter((e) => (e.cat === "chat" && shouldUnload(e.key.slice(5), live, far)) || (e.cat === "timeline" && shouldUnload(e.key.slice(9), live, far)));
  await drop(gone.map((e) => e.key));
  for (const e of gone) {
    if (e.cat === "chat") written.delete(e.key.slice(5));
    else if (e.cat === "timeline") clearTimelineMem(e.key.slice(9));
  }
}

const IDLE_EVERY = 30_000;

const BUSY = new Set(["running", "compacting"]);
const busy = (id: string) => BUSY.has(rowIn(getCarried<Session[]>("list"), id)?.status ?? "");

/** A few together, once things are still. */
const STILL = 800;
/** Session id's copy written when the page is idle, once it is still (its first screen just came, a
 *  message or a step in it). One already kept, being written in, is not written at each piece, each
 *  time the whole of it, but as its turn ends (watch), or IDLE_EVERY after it began to change. */
const due = new Map<string, number>();
let dueAt: ReturnType<typeof setTimeout> | undefined;
export function saveSoon(id: string) {
  if (!due.has(id)) due.set(id, Date.now());
  dueAt ??= setTimeout(look, STILL);
}
function look() {
  dueAt = undefined;
  const ids = [...due].flatMap(([id, since]) => (written.has(id) && busy(id) && Date.now() - since < IDLE_EVERY ? [] : [id]));
  for (const id of ids) due.delete(id);
  if (due.size) dueAt = setTimeout(look, STILL * 5);
  if (!ids.length) return;
  const go = () => void save(ids).catch(() => {});
  typeof requestIdleCallback === "function" ? requestIdleCallback(go, { timeout: 3_000 }) : go();
}

/** Writes as turns end, as the page goes to the background, and when idle; lets go of the
 *  archived and the deleted as the list says. */
export function watch() {
  const was = new Map<string, string>();
  let unloading = 0;
  // The rows unload last went by. Nothing it lets go of comes of a row that only changed, and it
  // reads all this device keeps to find what to.
  let swept: { live: Set<string>; far: unknown } | undefined;
  const gone = (s: Session | undefined) => !s || !!s.archived;
  const soon = (ids: string[]) => {
    const go = () => void save(ids).catch(() => {});
    if (typeof requestIdleCallback === "function") requestIdleCallback(go, { timeout: 5_000 });
    else setTimeout(go, 500);
  };
  onCarried((k) => {
    if (k !== "list" || listFromDevice()) return;
    const list = getCarried<Session[]>("list") ?? [];
    const ended: string[] = [];
    for (const s of list) {
      const before = was.get(s.id);
      was.set(s.id, s.status);
      if (before && BUSY.has(before) && !BUSY.has(s.status) && (heldLog(s.id) || peekChat(s.id))) ended.push(s.id);
    }
    if (ended.length) soon(ended);
    const far = getCarried("noderows");
    if (Date.now() - unloading > 10_000 && (!swept || swept.far !== far || [...swept.live].some((id) => gone(rowIn(list, id))))) {
      unloading = Date.now();
      swept = { live: new Set(list.flatMap((s) => (s.archived ? [] : [s.id]))), far };
      void unload(list).catch(() => {});
    }
  });
  onSpans(() => {
    for (const id of keptChannelIds()) saveSoon(id);
  });
  onChannelLog((id) => saveSoon(id));
  document.addEventListener("visibilitychange", () => {
    if (document.hidden) void save().catch(() => {});
  });
  // The app quit (a web view gone with no visibilitychange): what is held written as it goes.
  addEventListener("pagehide", () => void save().catch(() => {}));
  setInterval(() => {
    soon([...new Set([...keptChannelIds(), ...heldChats().map((c) => c.log.id)])].filter((id) => !busy(id)));
  }, IDLE_EVERY);
}
