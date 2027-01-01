// The conversations the page holds (docs/api.md "消息页", Rhodium architecture §7.7): each session's
// blocks as fetched, paged back as you scroll up, the drafts after them. Those seen lately stay in memory, up to KEPT_BLOCKS blocks in all, so
// going back to one draws it at once and fetches only what came since. Also what is fetched ahead:
// a row the mouse rests on, a session whose turn ends off screen, and those the page
// warms of its own (src/warm.ts picks them): each one's newest page, held apart till it is visited.
import { api, queryClient, type First } from "./api/client";
import type { AgentQuota, Block, Quota, DraftEvent, MessagePage, NewMember, Session, SessionState } from "./api/types.gen";
import { anyUnsentChannel, channelLog, heldLog } from "./chat/channel/log";
import { webpagesQ } from "./chat/channel/webpages";
import { overheard } from "./chat/channel/overhear";
import { thumbSide } from "./chat/picdims";
import { seedSpans, waitWork } from "./chat/spans";
import { getCarried, setCarried } from "./store";
import { farNode, isFar } from "./node";
import type { Copy } from "./device/chats";
import { recordID, who } from "./who";

/** Whether what came at at (ms) is of just now: a page that opens right after a first screen (or
 *  a read ahead of its turn) asks for none of it again. */
export const fresh = (at: number) => Date.now() - at < 3_000;

/** A message of yours sent from this page, till the channel's log has it (channel/log.ts): input,
 *  its id, chosen here (its message and the agent's record have it by that id); text, as typed; files, upload refs with their
 *  names; content, the words as Satori elements where a forward was pasted in them (fwdclip.ts); from, where the log ended as it was sent. failed: why it did not go. mid: sent into a turn already on. seq: its
 *  number in its channel, once the server said it. queued: the server keeps it for the turn's end (a command) or the quota (a clock by
 *  its bubble); waited: seen in the session's queue; gone: answered, and nothing of it will come
 *  in the transcript (a command the agent ran itself); at: when it was answered. to: the agent's
 *  session a command said in a channel went to ("@nick /compact"), no message of the channel.
 *  leaving: its bubble goes, fading where it stood (motion.css g-depart). */
export type Sent = { key: string; made?: number; text: string; content?: string; files: { ref: string; name: string; type: string; size?: number; url?: string; w?: number; h?: number }[]; from: number; input?: string; failed?: string; queued?: boolean; waited?: boolean; left?: number; gone?: boolean; at?: number; mid?: boolean; seq?: number; quote?: number; choice?: number; place?: number; to?: string; leaving?: boolean; members?: NewMember[]; prepare?: () => Promise<void> };

/** Where a block's transcript line begins: its at up to the dot. */
export const lineOf = (b: { at: string }) => parseInt(b.at);

/** How long one answered as queued may be missing from the session's queue before it counts as
 *  gone from it: its state comes on another stream than the answer. */
export const QUEUE_LAG = 3000;
/** How long one that left the queue is shown as going with nothing of it in the transcript,
 *  before it counts as taken back (on another page). */
const QUEUE_GONE = 20_000;

/** sent, set against the session's queue (what the server keeps for the turn's end or the quota):
 *  one in it waits (queued); one that left it goes on as any sent, a command dropped, for its
 *  words never come in the transcript; one of the queue not sent from this page (another device,
 *  a page loaded since) is added, so that it shows here too. Those gone are left out. */
export function waiting(sent: Sent[], queue: { id: string; text: string }[], end: number, now = Date.now(), has?: (input: string) => boolean): Sent[] {
  const ids = new Set(queue.map((q) => q.id));
  const out: Sent[] = [];
  for (const x of sent) {
    if (x.gone && x.failed === undefined) continue;
    if (x.input && ids.has(x.input)) {
      x.queued = x.waited = true;
      ids.delete(x.input);
    } else if (x.queued && (x.waited || (x.at !== undefined && now - x.at > QUEUE_LAG))) {
      x.queued = false;
      x.left = now;
      if (x.text.trim().startsWith("/")) continue;
    } else if (x.waited && x.left !== undefined && now - x.left > QUEUE_GONE) continue; // taken back elsewhere: nothing of it comes
    out.push(x);
  }
  // Not one the transcript has already: a state kept from before (the chat left and come back to)
  // may still name what went since.
  for (const q of queue) if (ids.has(q.id) && !has?.(q.id)) out.push({ key: q.id, text: q.text, files: [], from: end, input: q.id, queued: true, waited: true, mid: true });
  return out.length === sent.length && out.every((x, i) => x === sent[i]) ? sent : out;
}

/** Whether a command sent from a channel's composer (Sent.to: no message of the channel comes of
 *  it, so its bubble never becomes one) is done with, its bubble to go: answered as not kept (run
 *  at once, or /clear), or kept for its agent's turn's end and since gone from that queue (taken,
 *  or taken back elsewhere); one never seen there, once the queue's state has had QUEUE_LAG to
 *  come. inQueue: its agent's queue has it now (marked waited). Failed or not answered: not done. */
export function commandDone(x: Sent, inQueue: boolean, now = Date.now()): boolean {
  if (!x.to || x.failed !== undefined || x.at === undefined) return false;
  if (inQueue) return (x.waited = true), false;
  if (!x.queued) return true;
  return !!x.waited || now - x.at > QUEUE_LAG;
}

type Get = (id: string, q: { before?: number; after?: number }) => Promise<MessagePage>;

/** A draft: what the agent writes ahead of its transcript, message n of process proc. whole: no
 *  more text comes to it. */
export type Draft = { proc: number; n: number; text: string; whole: boolean; tool?: { id: string; name: string } };

/** How many letters a draft and a block must share at the head to be taken as one. */
const HEAD = 32;

/** Whether draft d and a block are the same words, never empty: the same; or one begins with the
 *  other's first HEAD letters, the shorter having that many (a few, as "Let me", begin too many
 *  blocks); or, d sealed, the block ends with it (the page joined it partway). */
const same = (d: Draft, block: string) => {
  if (d.tool) return false; // a call's input, not words
  const a = d.text.trim(),
    b = block.trim();
  if (!a || !b) return false;
  if (a === b) return true;
  if (a.length >= HEAD && b.startsWith(a.slice(0, HEAD))) return true;
  if (b.length >= HEAD && a.startsWith(b.slice(0, HEAD))) return true;
  return d.whole && a.length >= HEAD && b.endsWith(a);
};

/** What the agent is thinking now (a draft event of thinking): stretch n of process proc, begun at
 *  at (ms); text, what it told of it so far (Claude tells none). */
export type Thought = { proc: number; n: number; at: number; text: string };

export class Messages {
  blocks: Block[] = [];
  drafts: Draft[] = [];
  /** What the agent thinks now, if it does: it goes as it writes, calls a tool, or its turn ends. */
  thought: Thought | null = null;
  start = 0;
  end = 0;
  more = false;
  /** Whether the newest page has come. */
  loaded = false;
  proc = -1;
  /** Bumped at each change, for a view to draw again. */
  version = 0;
  /** When it was last read to its end (ms). */
  came = 0;
  /** The last draft the transcript has: a piece of it that comes late (the stream batches drafts,
   *  the transcript may be read first) is not a new draft. */
  private gone = { proc: -1, n: -1 };
  /** Whether the page before the newest is asked for ahead as it comes: not for a chat warmed
   *  that may never be opened; once it is, scrolling up asks (older). */
  back = true;
  /** The page before the one shown, asked for ahead, so scrolling up does not wait on it. */
  private ahead: { before: number; page: Promise<MessagePage> } | null = null;
  private prefetch() {
    if (!this.more || this.ahead?.before === this.start) return;
    const page = this.get(this.id, { before: this.start });
    page.catch(() => {});
    this.ahead = { before: this.start, page };
  }
  /** What the agent said that the transcript brought, in this turn, with no draft for it yet (its
   *  pieces were still on the way, or too few to tell): the draft with the same words goes once it
   *  has them. */
  private loose: string[] = [];
  /** The tool calls the transcript brought in this turn: a call's draft that comes later goes. */
  private looseCalls = new Set<string>();
  /** The draft each block was as this page saw it written, by the block's place: the page draws
   *  the block where the draft was, as the same thing, not the draft gone and the block come
   *  (kumo, 2026-11-23: the last thing said was drawn again whole as its turn ended). */
  private wasDraft = new Map<string, string>();
  private became(at: string, d: { proc: number; n: number }) {
    if (this.wasDraft.size > 500) this.wasDraft.clear();
    this.wasDraft.set(at, `${d.proc}.${d.n}`);
  }
  /** The key of the draft the block at at was (proc.n), if this page saw it written. */
  draftOf(at: string): string | undefined {
    return this.wasDraft.get(at);
  }
  private forget(d: { proc: number; n: number }) {
    if (d.proc !== this.gone.proc) this.gone = { proc: d.proc, n: -1 };
    this.gone.n = Math.max(this.gone.n, d.n);
  }

  constructor(
    readonly id: string,
    private readonly get: Get = (id, q) => api.messages(id, q),
  ) {}

  /** Brings the blocks written since; the newest page at first. A turn may write many pages
   *  between two states: read on until a page brings nothing new. */
  async newer(): Promise<void> {
    if (!this.loaded) {
      const p = await this.get(this.id, {});
      if (this.loaded) return this.newer(); // another came first
      return this.take(p);
    }
    for (;;) {
      const from = this.end;
      const p = await this.get(this.id, { after: from });
      if (p.end <= this.end) return void (this.came = Date.now());
      // Two fetches may ask from the same place: each block goes in once.
      const added = p.blocks.filter((b) => lineOf(b) >= this.end);
      this.blocks = [...this.blocks, ...added];
      this.end = p.end;
      this.took(added, true);
    }
  }

  /** The newest page put in from this device's copy (device/chats.ts), not yet the server's: the
   *  server's newest, as it comes (take), is what stays. */
  restored = false;

  /** The newest page, read here or elsewhere (the first screen's): nothing if one came already;
   *  over this device's copy, the server's where they differ. */
  take(p: MessagePage) {
    if (this.restored) return this.retake(p);
    if (this.loaded) return;
    Object.assign(this, { blocks: p.blocks, start: p.start, end: p.end, more: p.more, loaded: true, came: Date.now() });
    this.took(p.blocks, false);
    if (this.back) this.prefetch();
  }

  /** The server's newest page over this device's copy: where they meet the same, only what is new
   *  goes on; a block there changed or gone (compacted, rewritten), the server's whole. */
  private retake(p: MessagePage) {
    this.restored = false;
    const key = (b: Block) => JSON.stringify(b);
    const theirs = new Map(p.blocks.map((b) => [b.at, key(b)]));
    const mine = new Map(this.blocks.map((b) => [b.at, key(b)]));
    const agree =
      p.end >= this.end &&
      p.start <= this.end &&
      this.blocks.every((b) => lineOf(b) < p.start || theirs.get(b.at) === mine.get(b.at)) &&
      p.blocks.every((b) => lineOf(b) >= this.end || mine.get(b.at) === theirs.get(b.at));
    this.came = Date.now();
    if (agree) {
      const added = p.blocks.filter((b) => lineOf(b) >= this.end);
      if (!added.length) return;
      this.blocks = [...this.blocks, ...added];
      this.end = p.end;
      return this.took(added, true);
    }
    Object.assign(this, { blocks: p.blocks, start: p.start, end: p.end, more: p.more });
    this.took(p.blocks, false);
    if (this.back) this.prefetch();
  }

  /** New blocks: each thing the agent said takes the place of the draft it is, by its words, and of
   *  the drafts before it, which the transcript went past (their blocks were missed, or never come).
   *  One no draft is: new (live), it takes the first draft if that is sealed, by place (one joined
   *  partway has words that tell nothing), else waits in loose for its own. The first page (not
   *  live): only the turn now, after the last thing you said, and none is taken by place (what it
   *  brought may be from before the drafts seen). */
  private took(added: Block[], live: boolean) {
    const from = live ? 0 : added.findLastIndex((b) => b.kind === "user") + 1;
    for (const b of added.slice(from)) {
      // A call: its draft, by its id, and the drafts before it, which the transcript went past.
      if (b.kind === "tool" && b.id) {
        const i = this.drafts.findIndex((d) => d.tool?.id === b.id);
        if (i >= 0) this.drafts.splice(0, i + 1).forEach((d) => this.forget(d));
        else if (live) this.looseCalls.add(b.id);
        continue;
      }
      if (b.kind !== "assistant") continue;
      const text = (b.text ?? "").trim();
      if (!text) continue;
      const i = this.drafts.findIndex((d) => same(d, text));
      if (i >= 0) {
        this.became(b.at, this.drafts[i]!);
        this.drafts.splice(0, i + 1).forEach((d) => this.forget(d));
      } else if (live && this.drafts[0]?.whole && !this.drafts[0].tool) {
        this.became(b.at, this.drafts[0]);
        this.forget(this.drafts.shift()!);
      } else this.loose.push(text);
    }
    this.version++;
  }

  /** The blocks the session's state carries (SessionState.tail, with the files they name), when
   *  they reach back to what is shown: those after it go on, those already shown are replaced (a
   *  tool's result came). Says whether it could; else the page asks for them. */
  fromTail(t: { start: number; end: number; blocks: Block[] | null } | undefined): boolean {
    if (!t?.blocks || !this.loaded || this.end < t.start || this.end > t.end) return false;
    if (t.end <= this.end) return true;
    const byAt = new Map(t.blocks.map((b) => [b.at, b]));
    this.blocks = this.blocks.map((b) => byAt.get(b.at) ?? b);
    const added = t.blocks.filter((b) => lineOf(b) >= this.end);
    if (added.length) this.unthink(); // its record went on: what it thought is there, or over
    this.blocks = [...this.blocks, ...added];
    this.end = t.end;
    this.took(added, true);
    return true;
  }

  /** The page before the blocks shown, asked for ahead if it was; then the one before that is asked
   *  for. Says whether it brought any. first: what is to be there before the page is shown (its
   *  channel's log as far back), waited for with the page in hand and not yet among the blocks:
   *  a draw meanwhile shows nothing of it. */
  async older(first?: (p: MessagePage) => Promise<unknown>): Promise<boolean> {
    if (!this.more) return false;
    const start = this.start;
    this.prefetch();
    const ahead = this.ahead!;
    let p: MessagePage;
    try {
      p = await ahead.page;
    } finally {
      if (this.ahead === ahead) this.ahead = null;
    }
    if (this.start !== start) return true;
    await first?.(p)?.catch(() => {});
    if (this.start !== start) return true;
    this.blocks = [...p.blocks.filter((b) => lineOf(b) < start), ...this.blocks];
    this.start = Math.min(start, p.start);
    this.more = p.more;
    this.version++;
    this.prefetch();
    return p.blocks.length > 0;
  }

  /** A draft event (docs/api.md): the same proc and n join; another n seals the one before; done
   *  seals its own; another proc drops them all. */
  wrote(d: DraftEvent) {
    if (d.thinking) {
      const t = this.thought;
      if (t && t.proc === d.proc && t.n === d.n) t.text += d.text;
      else if (!t || d.proc !== t.proc || d.n > t.n) this.thought = { proc: d.proc, n: d.n, at: d.at ?? Date.now(), text: d.text };
      this.version++;
      return;
    }
    this.unthink(); // it writes now
    if (d.proc === this.gone.proc && d.n <= this.gone.n) return;
    if (d.proc !== this.proc) {
      this.drafts = [];
      this.proc = d.proc;
    }
    const last = this.drafts.at(-1);
    if (last && last.n === d.n) last.text += d.text;
    else {
      if (last) this.seal(last);
      // Sealed with none of its pieces seen (the stream opened since): late ones are not a draft.
      // A call the transcript has already: none either.
      if ((d.done && !d.text && !d.tool) || (d.tool && this.looseCalls.has(d.tool.id))) this.forget(d);
      else this.drafts.push({ proc: d.proc, n: d.n, text: d.text, whole: false, ...(d.tool && { tool: { id: d.tool.id, name: d.tool.name } }) });
    }
    if (last && last.n === d.n && d.tool && !last.tool) last.tool = { id: d.tool.id, name: d.tool.name };
    const it = this.drafts.at(-1);
    if (it?.n === d.n) {
      if (d.done) this.seal(it);
      else this.settle(it);
    }
    this.version++;
  }

  /** Draft d is whole: it goes now if it has no words (the transcript keeps none for it) or the
   *  transcript brought them already. */
  private seal(d: Draft) {
    d.whole = true;
    if (d.tool) return; // its block takes it, by its id
    if (d.text.trim()) this.settle(d);
    else this.drop(d);
  }

  /** Draft d goes if the transcript brought its words already (loose). */
  private settle(d: Draft) {
    const i = this.loose.findIndex((l) => same(d, l));
    if (i < 0) return;
    this.loose.splice(i, 1);
    this.drop(d);
  }

  private drop(d: Draft) {
    this.drafts = this.drafts.filter((x) => x !== d);
    this.forget(d);
  }

  /** It thinks no more (it writes, it calls a tool, its turn is over). */
  unthink() {
    if (!this.thought) return;
    this.thought = null;
    this.version++;
  }

  /** The session's process is another now: the drafts of the one before go. */
  procIs(proc: number) {
    if (proc === this.proc) return;
    this.unthink();
    if (this.drafts.length) this.version++;
    this.drafts = [];
    this.loose = [];
    this.looseCalls.clear();
    this.proc = proc;
  }

  /** Where the drafts are now: given to dropDrafts later, those that came since stay. */
  mark(): { proc: number; n: number } {
    return { proc: this.proc, n: this.drafts.at(-1)?.n ?? (this.gone.proc === this.proc ? this.gone.n : -1) };
  }

  /** The stream opened again, or the turn ended: drafts go, the transcript has them. upTo: only
   *  those up to a mark (the turn that ended; the next one may have begun to write). */
  dropDrafts(upTo?: { proc: number; n: number }) {
    if (!upTo) this.unthink();
    const old = upTo ? this.drafts.filter((d) => d.proc === upTo.proc && d.n <= upTo.n) : this.drafts;
    const rest = this.drafts.filter((d) => !old.includes(d));
    // What waits for a draft is the turn's that ended, unless the next one wrote some already.
    if (!rest.length) {
      this.loose = [];
      this.looseCalls.clear();
    }
    if (!old.length) return;
    old.forEach((d) => this.forget(d));
    this.drafts = rest;
    this.version++;
  }
}

/** How many blocks the chats seen lately hold in all, at most (Rhodium #415). */
export const KEPT_BLOCKS = 4000;

/** A session's chat as kept: its conversation, its scroll place as it was left. */
/** place.from, n: the first turn drawn (its key) and how many from the end, when not all are
 *  (chat/chat.tsx: a long conversation is drawn from its end, the turns before as they are gone
 *  up to). */
export type Chat = { log: Messages; place: { top: number | null; from?: string; n?: number }; coming?: Promise<void> };
const newChat = (id: string, get?: Get): Chat => ({ log: new Messages(id, get), place: { top: null } });

const kept = new Map<string, Chat>();
/** The one chat fetched ahead last, till its visit takes it: apart from those seen lately. */
let early: { id: string; it: Chat; stop: AbortController } | undefined;

function keepChat(id: string, it: Chat) {
  kept.delete(id);
  kept.set(id, it);
  let all = 0;
  for (const c of kept.values()) all += c.log.blocks.length;
  for (const [k, c] of kept) {
    if (all <= KEPT_BLOCKS || c === it) break;
    all -= c.log.blocks.length;
    kept.delete(k);
    whole.delete(k);
  }
}

/** The chat of session id, as last seen if kept; kept now, the least lately seen going once the
 *  blocks are over KEPT_BLOCKS, never this one. */
export function chatOf(id: string): Chat {
  let it = kept.get(id);
  if (!it && early?.id === id) {
    it = early.it;
    early = undefined;
  }
  const w = !it ? warm.get(id) : undefined;
  if (w) {
    it = w.it;
    warm.delete(id);
    w.mine = true;
    it.log.back = true;
  }
  it ??= newChat(id);
  keepChat(id, it);
  return it;
}

export const peekChat = (id: string) => kept.get(id) ?? (early?.id === id ? early.it : undefined) ?? warm.get(id)?.it;
export const keptChats = () => [...kept.values()];
/** The chats kept and those warmed (all whose copies this device may write). */
export const heldChats = () => [...kept.values(), ...[...warm.values()].map((w) => w.it)];

/** Whether the browser asks to save data: then nothing is fetched ahead. */
export const mayPrefetch = (nav: Navigator = navigator) => !(nav as Navigator & { connection?: { saveData?: boolean } }).connection?.saveData;

/** Passive prefetching pauses while the tab is hidden. */
export const mayWarm = () => mayPrefetch() && (typeof document === "undefined" || !document.hidden);

/** Session id's state, asked for ahead of the stream, which carries it only once its chat is open
 *  and the stream opened again for it: the chat is drawn whole at once, its composer, keys and
 *  conversation, not its top bar alone and the rest after. Never over what the stream brought
 *  meanwhile. Says whether the session is there. One ask at a time per session; low: warming, or
 *  only freshening one held from before. */
const asking = new Map<string, Promise<boolean>>();
export function stateAhead(id: string, low = false): Promise<boolean> {
  let p = asking.get(id);
  if (p) return p;
  const key = `session:${id}`;
  // Its first screen is on its way: the state comes with it.
  const f = firsts.get(id);
  if (f) return f.then(() => !!getCarried(key));
  const was = getCarried<SessionState>(key);
  // A node's channel has no state of Iridium's own here (its row is noderows.ts's).
  if (isFar(id)) return Promise.resolve(!!was);
  p = api
    .session(id, { priority: low || was ? "low" : "high" } as RequestInit)
    .then(
      (st) => (getCarried(key) === was && setCarried(key, st), true),
      () => !!getCarried(key),
    )
    .finally(() => asking.delete(id));
  asking.set(id, p);
  return p;
}

/** An agent of a node's channel, by its id there ("<node>/<session>", who.ts recordID): its state
 *  as its node gives it to this one (what a guest of its channel sees: its model, effort, lamp,
 *  context; GET internal/sessions/{id}), carried as this one's are ("session:<id>"), so that what
 *  draws one of this one's draws it (docs/link.md "谁"). Asked ahead: with its channel's first
 *  screen, as its face is pointed at; again a moment after it says something (nodeStateSoon).
 *  again: though it came just now. Says whether it is here. */
const nodeAsking = new Map<string, Promise<boolean>>();
const nodeCame = new Map<string, number>();
export function nodeStateAhead(id: string, again = false): Promise<boolean> {
  const key = `session:${id}`;
  const was = nodeAsking.get(id);
  if (was) return was;
  const before = getCarried(key);
  if (!again && fresh(nodeCame.get(id) ?? 0)) return Promise.resolve(!!getCarried(key));
  const p = api
    .session(id, { priority: "low" } as RequestInit)
    .then(
      (st) => {
        // A permission change can have arrived while this read was in flight.
        if (nodeAsking.get(id) === p && getCarried(key) === before) {
          nodeCame.set(id, Date.now());
          setCarried(key, st);
        }
        return !!getCarried(key);
      },
      () => !!getCarried(key),
    )
    .finally(() => {
      if (nodeAsking.get(id) === p) nodeAsking.delete(id);
    });
  nodeAsking.set(id, p);
  return p;
}
/** A read started before a confirmed write must not win the refresh. */
export function refreshNodeState(id: string) {
  nodeAsking.delete(id);
  nodeCame.delete(id);
  return nodeStateAhead(id, true);
}

/** Shared channels fetch the agent on demand. A quiet turn may send no more
 *  messages, so show the confirmed removal even without a new state event. */
export async function revokeTurnPermission(id: string) {
  const key = `session:${id}`;
  const before = getCarried<SessionState>(key);
  const { turnHolders, turnRevoked } = await api.revokeTurnPermission(id);
  if (!isFar(id) || !before) return;
  // Keep the proxied avatars. If another update intervened or a holder joined,
  // get the current snapshot from that node instead of overwriting it.
  const remaining = before.turnHolders?.filter((h) => turnHolders.some((next) => next.who === h.who && next.role === h.role)) ?? [];
  if (getCarried(key) !== before || remaining.length !== turnHolders.length) {
    // A read started before the confirmation cannot tell us who joined.
    await refreshNodeState(id);
    return;
  }
  setCarried(key, { ...before, turnHolders: remaining, turnRevoked });
}

/** A node's agent said something (its words, its work): its state asked again a moment after,
 *  once for all it says meanwhile, so that its lamp goes out as its turn ends. */
const nodeSoon = new Map<string, ReturnType<typeof setTimeout>>();
export function nodeStateSoon(id: string): void {
  if (nodeSoon.has(id)) return;
  nodeSoon.set(
    id,
    setTimeout(() => {
      nodeSoon.delete(id);
      void nodeStateAhead(id, true);
    }, 1_500),
  );
}
/** The quota of the account a session another Iridium runs is under, asked of that one
 *  (meters.tsx QuotaBars): one it runs for this one, or an agent of its channel (nodeStateAhead). */
export const sessionQuotaQ = (session: string, _model?: string) => ({
  queryKey: ["quota", "session", session] as const,
  queryFn: () => api.sessionQuota(session),
  select: (q: AgentQuota | null): Quota => ({ agents: q ? [q] : [] }),
  staleTime: 30_000,
});

/** A node's channel's agents (its members, who.ts), their states and quotas asked ahead. */
const nodeAgentsAhead = (members: { member: string; node?: string }[], chNode?: string) =>
  Promise.all(
    members.flatMap((m) => {
      const w = who(m);
      if (w.kind !== "agent" || !w.node || !w.session) return [];
      const id = recordID(w.session, chNode || w.node);
      return [nodeStateAhead(id), queryClient.prefetchQuery(sessionQuotaQ(id)).catch(() => {})];
    }),
  ).then(() => {});

/** Fetches session id's newest page ahead of its visit, as the mouse rests on its row,
 *  unless kept already or coming. One at a time: the one before, still coming, stops. pressed: the
 *  row is pressed, or the turn ended; it is not stopped till it came. background: keep low fetch
 *  priority and prefetch gating even when press is true (e.g. turnEnded). */
let pressed: Promise<void> | undefined;
export function ahead(id: string, press = false, background = false): void {
  const low = !press || background;
  if (low && !mayPrefetch()) return;
  overheard(id);
  if (!pressed && !kept.has(id) && early?.id !== id && !warm.has(id)) {
    behind();
    // The one read ahead before is let go: its page is not whole any more.
    if (early && !kept.has(early.id)) whole.delete(early.id);
    const stop = new AbortController();
    let signal: AbortSignal | undefined = stop.signal;
    const prio = low ? ({ priority: "low" } as RequestInit) : undefined;
    const it = newChat(id, (sid, q) => api.messages(sid, q, { signal, ...prio } as RequestInit));
    early = { id, it, stop };
    // Its first screen whole (its state too), not the record alone.
    it.coming = firstScreen(id, it, { signal, ...prio } as RequestInit).finally(() => ((it.coming = undefined), (signal = undefined)));
  }
  if (!getCarried(`session:${id}`)) void stateAhead(id);
  if (!background && !isFar(id) && mayPrefetch()) void queryClient.prefetchQuery(webpagesQ(id, { priority: "low" } as RequestInit));
  if (pressed) return;
  if (press && early?.id === id && early.it.coming) pressed = early.it.coming.then(() => void (pressed = undefined));
}

/** When id's chat read ahead has come (its first screen), if it is the one being read; else now. */
export function aheadDone(id: string): Promise<unknown> {
  return early?.id === id && early.it.coming ? early.it.coming : Promise.resolve();
}

/** The mouse left the row: what is still coming stops and goes; what came stays. */
export function behind(): void {
  if (!early?.it.coming || pressed) return;
  early.stop.abort();
  early = undefined;
}

/** A turn ended (running to idle or waiting) for a session whose chat is not open:
 *  its blocks since are fetched now; one not kept as ahead brings it. */
export function turnEnded(id: string, open: string | null): void {
  if (id === open || !mayWarm()) return;
  const it = peekChat(id);
  if (!it) return void (early?.it.coming || ahead(id, true, true));
  since(it);
}

/** Brings what chat it held has missed since, unless that is coming already: a turn ended off
 *  screen, or the page turns to it (motion.ts pageTurn), which draws it with them, not without and
 *  then jumping. */
export function since(it: Chat, visit = false): void {
  if (visit) overheard(it.log.id);
  if (it.coming) return;
  const ch = heldLog(it.log.id);
  if (!ch && !it.log.loaded) return;
  if (visit && !isWhole(it.log.id)) return void firstScreen(it.log.id, it);
  it.coming = Promise.all([it.log.loaded ? it.log.newer() : undefined, ch?.newer(true)])
    .then(() => {})
    .catch(() => {})
    .finally(() => (it.coming = undefined));
}

/** The channels whose first screen came: their pages draw at once, and ask only for what came
 *  since. Gone with the chat as it is let go. */
const whole = new Set<string>();
/** Whether channel id's page has all of its first screen: its channel's log (or its record for a
 *  transcript-only session). */
export const isWhole = (id: string) => !!heldLog(id) || (whole.has(id) && !!peekChat(id)?.log.loaded);

/** Seeds a brand-new empty channel just created on this page so ChannelPage and pageTurn render
 *  its Hand and composer whole on frame 0 without waiting on IndexedDB or GET /sessions/{id}/first. */
export function seedMadeChannel(id: string, row?: { cwd?: string; computer?: string; workspace?: number }): void {
  chatOf(id);
  channelLog(id).log.take({ data: [], start: 0, end: 0, more: false });
  whole.add(id);
  if (!isFar(id) && !getCarried(`session:${id}`)) {
    const now = Date.now();
    setCarried(`session:${id}`, {
      id,
      agent: "" as SessionState["agent"],
      cwd: row?.cwd ?? "",
      ...(row?.computer ? { computer: row.computer } : {}),
      ...(row?.workspace ? { workspace: row.workspace } : {}),
      channel: true,
      status: "idle",
      hosted: false,
      live: false,
      updatedAt: now,
      createdAt: now,
      asks: [],
      tasks: [],
      queue: [],
      end: 0,
      proc: -1,
    } as SessionState);
  }
}
const firsts = new Map<string, Promise<void>>();
/** First-screen requests still live after a cached copy has been drawn. */
const firstLive = new Map<string, Promise<void>>();
export const firstPending = (id: string): Promise<void> | undefined => firstLive.get(id) ?? firsts.get(id);
/** When each state the first screens brought came (ms). */
const stateCame = new Map<string, number>();
export const freshState = (id: string) => fresh(stateCame.get(id) ?? 0);

/** Channel id's first screen, in one answer (GET …/first), put where the page reads each part:
 *  its state, members, reads, newest log and agents' states.
 *  record: true fetches the raw transcript alone (TranscriptView). Never rejects. */
export function firstScreen(id: string, it: Chat = chatOf(id), init?: RequestInit, record = false): Promise<void> {
  if (record) {
    const log = it.log;
    return api
      .first(id, { record: true }, init)
      .then((f) => {
        const key = `session:${id}`;
        if (!getCarried(key)) setCarried(key, f.session);
        if (f.page) log.take(f.page);
      })
      .catch(() => {});
  }
  let p = firsts.get(id);
  if (p) return p;
  const key = `session:${id}`;
  const was = getCarried<SessionState>(key);
  const log = it.log;
  // Neither a cold IndexedDB open nor a slow /first should hold up the
  // other. Once the server wins, a late device read must have no effects.
  let cached: Copy | undefined;
  let settled = false;
  const device = fromDevice(id, it, (copy) => {
    if (settled || init?.signal?.aborted) return false;
    cached = copy;
    return true;
  });
  const refresh = async () => {
    if (isFar(id)) {
      await refreshLinked(id, init);
    } else {
      const since = heldLog(id)?.mark() ?? 0;
      const f = await api.first(id, {}, init);
      if (init?.signal?.aborted) return;
      const current = getCarried<SessionState>(key);
      if (current === was || (cached?.session && current === cached.session)) setCarried(key, f.session);
      putFirst(id, f, log, since, cached);
    }
    if (init?.signal?.aborted) return;
    settled = true;
    whole.add(id);
    copyLater(id);
  };
  const net = refresh()
    .catch(async () => {
      if (init?.signal?.aborted) return;
      // A broken database must not block fallback reads when the server failed.
      await Promise.race([device, new Promise((resolve) => setTimeout(resolve, 300))]);
      if (!init?.signal?.aborted) whole.add(id);
    })
    .finally(() => {
      if (firstLive.get(id) === net) firstLive.delete(id);
    });
  firstLive.set(id, net);
  const local = device.then((hit) => {
    if (!hit || init?.signal?.aborted) return net;
    whole.add(id);
  });
  p = Promise.race([net, local]).finally(() => {
    settled = true;
    firsts.delete(id);
    if (it.coming === p) it.coming = undefined;
  });
  firsts.set(id, p);
  it.coming ??= p;
  return p;
}

/** A linked node serves messages, members and reads separately. */
function refreshLinked(id: string, init?: RequestInit) {
  const chLog = channelLog(id).log;
  const since = chLog.mark();
  return Promise.all([
    (chLog.loaded && !chLog.restored
      ? chLog.newer(true)
      : (() => {
          const msgsP = api.channelMessages(id, {});
          const workP = api.channelWork(id, {}, init).catch(() => null);
          return msgsP.then(async (pg) => {
            if (init?.signal?.aborted) return;
            const got = await waitWork(workP);
            if (init?.signal?.aborted) return;
            if (got.ok && got.value?.length) seedSpans(got.value);
            chLog.takeLatest(pg, since);
            if (!got.ok) {
              void workP.then((w) => {
                if (!init?.signal?.aborted && w?.length) seedSpans(w);
              });
            }
          });
        })()
    ).catch(() => {}),
    // Its agents' states and quotas with them: their faces' lamps, the bars after their names,
    // drawn with the rest.
    api.members(id).then(
      (m) => {
        if (init?.signal?.aborted) return;
        queryClient.setQueryData(["members", id], m);
        return nodeAgentsAhead(m.members, farNode(id));
      },
      () => {},
    ),
    api.reads(id).then(
      (r) => {
        if (init?.signal?.aborted || getCarried(`reads:${id}`)) return;
        setCarried(`reads:${id}`, r);
      },
      () => {},
    ),
  ]);
}

/** Warm only the thumbnails shown in chat. Original files and animated GIFs can be
 *  arbitrarily large. Opening the chat still loads them normally. */
const PICTURES_AHEAD = 6;
// Twelve 1024px square RGBA thumbnails, the largest, are about 48 MiB. Count recent completions
// too: a fast decode can leave its pixels in WebKit long after the promise settles.
const RECENT_PICTURES = 12;
const picturesAsked = new Set<string>();
const decoding = new Set<string>();
const decodedAt: number[] = [];
function picturesAhead(id: string, it: Chat) {
  if (typeof Image === "undefined") return;
  const now = performance.now();
  while (decodedAt.length && now - decodedAt[0]! >= 5000) decodedAt.shift();
  let left = Math.min(PICTURES_AHEAD, RECENT_PICTURES - decoding.size - decodedAt.length);
  const msgs = heldLog(id)?.msgs ?? it.log.blocks;
  for (let i = msgs.length - 1; i >= 0 && left > 0; i--) {
    const m = msgs[i]!;
    const session = "author" in m && m.author.kind === "agent" && !m.input ? m.author.session : id;
    for (const f of m.files ?? []) {
      if (f.kind !== "image" || !f.thumb || f.mime.split(";")[0] === "image/gif") continue;
      const url = api.thumbURL(session, f.ref, thumbSide(f.w, f.h), f.mtime);
      if (picturesAsked.has(url) || decoding.has(url)) continue;
      decoding.add(url);
      const img = new Image();
      (img as HTMLImageElement & { fetchPriority?: string }).fetchPriority = "low";
      img.src = url;
      void img.decode().then(
        () => {
          decoding.delete(url);
          decodedAt.push(performance.now());
          if (picturesAsked.size >= 500) picturesAsked.delete(picturesAsked.values().next().value!);
          picturesAsked.add(url);
        },
        () => decoding.delete(url),
      );
      if (--left === 0) return;
    }
  }
}

/** Session id's first screen came from the server: this device's copy written when idle, so a
 *  start draws it at once, opened or only warmed (kumo, 2026-11-23: a chat seen and the app quit
 *  in half a minute had none). */
const copyLater = (id: string) => void import("./device/chats").then((m) => m.saveSoon(id)).catch(() => {});
async function fromDevice(id: string, it: Chat, accept: (copy: Copy) => boolean): Promise<boolean> {
  if (typeof indexedDB === "undefined") return false;
  try {
    const m = await import("./device/chats");
    return await m.restore(id, it, accept);
  } catch {
    return false;
  }
}

/** Puts a first screen's parts in. */
function putFirst(id: string, f: First, log: Messages, since: number, cached?: Copy): void {
  if (f.page) log.take(f.page);
  if (f.members) queryClient.setQueryData(["members", id], f.members);
  for (const [x, st] of Object.entries(f.sessions ?? {})) {
    const current = getCarried(`session:${x}`);
    if (!current || current === cached?.sessions?.[x]) setCarried(`session:${x}`, st);
    stateCame.set(x, Date.now());
  }
  if (!f.log) return;
  if (f.work?.length) seedSpans(f.work);
  channelLog(id).log.takeLatest(f.log, since);
  const reads = getCarried(`reads:${id}`);
  if (f.reads && (!reads || reads === cached?.reads)) setCarried(`reads:${id}`, f.reads);
}

/** Watches the list for turns that end: tells turnEnded for visible rows and chats already cached in memory. */
export function watchTurns(list: Session[], was: Map<string, string>, open: string | null, visible: ReadonlySet<string>) {
  for (const s of list) {
    const before = was.get(s.id);
    was.set(s.id, s.status);
    if ((before === "running" || before === "compacting") && (s.status === "idle" || s.status === "waiting") && (visible.has(s.id) || kept.has(s.id) || !!heldLog(s.id))) turnEnded(s.id, open);
  }
}

/** Whether a message you sent failed and waits to be tried again, in any chat kept: one loading the
 *  page again would lose (src/upgrade.ts). */
export const anyUnsent = anyUnsentChannel;

/** A chat the page warms of its own (src/warm.ts): seen, the session's updatedAt as its page was
 *  last asked for (a later one: more to fetch); mine, visited (kept now): its fetches are no longer
 *  low and stop with nothing. */
type Warm = { it: Chat; stop: AbortController; seen: number; mine: boolean };
const warm = new Map<string, Warm>();
/** The sessions to warm, first first, with their updatedAt. */
let wanted: [string, number][] = [];
let pumping = false;

/** The chats warmed now, first first (for tests). */
export const warmed = () => [...warm.keys()];

/** Stop warming rows hidden by a fold immediately, before the next idle pick. (Channels whose
 *  log already landed stay whole via heldLog in channel/log.ts.) */
export function coolExcept(want: ReadonlySet<string> | ReadonlyMap<string, number>): void {
  for (const [id, w] of warm) {
    if (want.has(id)) continue;
    w.stop.abort();
    warm.delete(id);
    if (!kept.has(id)) whole.delete(id);
  }
}

/** Warm the newest pages or their changes one at a time at low priority. */
export function warmTo(want: Map<string, number>): void {
  wanted = [...want];
  coolExcept(want);
  for (const [id] of wanted) {
    if (warm.has(id) || kept.has(id) || early?.id === id) continue;
    const w = { stop: new AbortController(), seen: -1, mine: false } as Warm;
    w.it = newChat(id, (sid, q) => api.messages(sid, q, w.mine ? undefined : ({ signal: w.stop.signal, priority: "low" } as RequestInit)));
    w.it.log.back = false;
    warm.set(id, w);
  }
  void pump();
}

async function pump() {
  if (pumping) return;
  pumping = true;
  try {
    for (;;) {
      if (!mayWarm()) return;
      const next = wanted.find(([id, at]) => {
        const w = warm.get(id);
        return w && !w.it.coming && at > w.seen;
      });
      if (!next) return;
      const [id, at] = next;
      const w = warm.get(id)!;
      w.seen = at;
      const it = w.it;
      // Never drawn: its first screen whole (state, members, its channel's side), from this
      // device's copy at once if there is one, so a press draws it as it is, nothing waited for
      // (kumo, 2026-11-23); held: what came since.
      if (!isWhole(id)) await firstScreen(id, it, { signal: w.stop.signal, priority: "low" } as RequestInit);
      else {
        const ch = heldLog(id);
        it.coming = (ch ? ch.newer(true) : it.log.newer())
          .catch(() => {})
          .finally(() => (it.coming = undefined));
        await it.coming;
      }
      if (w.stop.signal.aborted || !mayWarm()) continue;
      // Its state too, so opening it draws the composer and its keys at once.
      if (!getCarried(`session:${id}`)) await stateAhead(id, true);
      if (!w.stop.signal.aborted && mayWarm()) picturesAhead(id, it);
    }
  } finally {
    pumping = false;
  }
}
