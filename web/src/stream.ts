// The page's one event stream: Satori's /v1/events (docs/satori.md), as every app's. It names what it
// carries (WATCH: the list, the quota, and the open session with its context) and gets each whole
// at once (STATE), then whole again as it changes; the list, hundreds of kilobytes of which a row
// or two change at a time, by those rows (RowsChange). Opening another session says so on the same
// stream; one dropped comes back, and its first states bring the page up to date. Drafts, the
// agent's words as it writes them, go to the open chat alone.
import { api, clearNoChannelWork, type ReplyButton, type SatoriUser, type WaitNote } from "./api/client";
import { MaxWatch, type DraftEvent, type NodeRows, type RowsChange, type Session, type Side, type StateEvent } from "./api/types.gen";
import { whenStill } from "./inhand";
import { isFar } from "./node";
import { fromServer, fromServerNodeRows, fromServerSide } from "./pending";
import { getCarried, setCarried, sharedRows, type Link, type LiveLamps } from "./store";

/** Told each draft event. */
export const drafts = new Set<(d: DraftEvent) => void>();
/** A Satori event (op EVENT) as far as the page reads one: a message said in a channel, changed
 *  (message-updated: the whole of it again), taken back (what it was from in _data), an emoji put
 *  on one or taken off (user, emoji). An agent's message is told as it begins to be written
 *  (_data.writing) and again as it grows and as its work goes on (docs/satori.md "边写边发与工作行"). */
export type SatoriEvent = { type: string; channel?: { id: string }; guild?: { id: string; name?: string }; message?: { id: string; content: string; created_at?: number; updated_at?: number; user?: SatoriUser; member?: { nick?: string }; _data?: { kind?: string; ask?: unknown; card?: string; event?: unknown; session?: string; block?: string; from?: number; to?: number; input?: string; writing?: boolean; quote?: number; choice?: number; wait?: WaitNote; buttons?: ReplyButton[] } }; user?: { id: string; name?: string; _data?: { node?: string } }; emoji?: { id: string; name?: string }; _data?: { kind?: string } };
/** Told each Satori event: what was said in the channels this login sees (chat/channel). */
export const events = new Set<(e: SatoriEvent) => void>();
/** Told each time the stream opens (node undefined) or a linked node comes back online (node ID):
 *  drafts go, new blocks and views are fetched. */
export const opened = new Set<(node?: string) => void>();
/** A small thing read and not come (a face, a line's steps) is asked for again by itself: as the
 *  stream opens again, and this long after each failure in turn. */
export const AGAIN_AFTER = [2_000, 10_000, 60_000];
/** Notifies opened listeners that linked node id transitioned back to online. */
export const notifyNodeOpened = (node: string) => { clearNoChannelWork(node); opened.forEach((f) => f(node)); };

let ws: WebSocket | null = null;
let session: string | null = null;
let retry: ReturnType<typeof setTimeout> | undefined;
let soon: ReturnType<typeof setTimeout> | undefined;
let started = false;
/** When the stream last began opening, or the browser trying it again. */
let since = 0;
/** When the PING waiting for its PONG went (null: none), and what gives up on it. */
let pingAt: number | null = null;
let late: ReturnType<typeof setTimeout> | undefined;
/** The stream's first states (the list above all, megabytes with a few thousand rows) not all
 *  come yet: a PONG waits behind them, and a slow link takes longer than WAIT to carry them
 *  (otae-c, 2026-12-06: a stream opened again every 8 s, its list never whole, the sidebar left
 *  as the device had it). readyAt: when READY came; carry: how long the list took then. */
let synced = false;
let readyAt = 0;
let carry = 0;
/** The first list came as a PING waited: its PONG came behind the list, its round trip is the
 *  list's, not the link's. */
let behind = false;
/** Draws the stream as down if it is not back soon. */
let dark: ReturnType<typeof setTimeout> | undefined;

const link = (l: Partial<Link>) => setCarried("link", { ...(getCarried<Link>("link") ?? { live: null, rtt: null }), ...l });

// The states every page carries. A key the daemon does not carry for this terminal (confirms and
// colors, but for panels) is said to be ignored as the stream opens; the rest goes on.
// "faces" ahead of the list: the rows' faces are known as the rows are first drawn. The list in two,
// "live" and "archived" (the server's session.LiveKey): the archived, most of it, are not sent
// again at each change of the others; carried here as "list", whole. "side": this
// Iridium's 待办 as the server works it out (sidebar.tsx InboxKey).
const ALWAYS = ["faces", "live", "archived", "guilds", "noderows", "update", "needs", "terminals", "channels", "avatars", "cards", "voice", "ats", "unread", "templates", "appearances", "modeluses", "scripts", "favorites", "packs", "public", "terms", "side", "binds"];
/** How many states a stream carries at most, the server's (api.MaxWatch): 40 here once, a
 *  channel of many agents had some of their states never carried. */
export const MAX_KEYS = MaxWatch;
/** More states the open chat asks for, in the order it wants them: a channel's other agents
 *  (also). */
let extra: string[] = [];
/** Reconnects and access changes resend whole states. Compare the original frames only
 *  for shared keys: a chat can get newer state outside the stream (chats.ts stateAhead). */
const lastRaw = new Map<string, string>();
/** The keys the daemon said it does not carry, and why ("unknown", "forbidden"). */
export const ignored = new Map<string, string>();
/** The states asked for: every page's, the open chat's own, then more (a channel's other
 *  agents') as far as there is room; those of the open chat never cut for more. */
export const keysFor = (s: string | null, more: string[] = []) => {
  const own = s ? [`session:${s}`, `context:${s}`, ...(away ? [] : [`viewers:${s}`]), `reads:${s}`, `cu:${s}`] : [];
  if (s && !isFar(s)) own.push(`webpages:${s}`);
  return [...new Set([...ALWAYS, ...own, ...more])].slice(0, MAX_KEYS);
};
/** How long a page nobody touched still counts as someone looking (kumo, 2026-12-05: a page left
 *  open a quarter of an hour is no one looking; whoever watches "viewers:<channel>" is looking at
 *  it, so the page stops watching it till it is touched again). */
export const AWAY_AFTER = 15 * 60_000;
let away = false;
/** Whether the user has gone idle (AWAY_AFTER without interaction). */
export const isAway = () => away;
/** Whether the stream carries key now. */
export const carries = (key: string) => keysFor(session, extra).includes(key);
/** Satori's event stream, at this page's own address. */
export const streamURL = () => `${location.protocol === "https:" ? "wss:" : "ws:"}//${location.host}/v1/events`;
/** Satori's signals (protocol/events.md), and Iridium's own WATCH and STATE. */
const OP = { event: 0, ping: 1, pong: 2, identify: 3, ready: 4, meta: 5, watch: 6, state: 7 } as const;
/** How often the stream says it is there and the round trip is measured (Satori: a PING every 10
 *  seconds); how long its PONG may take. */
export const EVERY = 10_000;
export const WAIT = 8_000;
/** How long a PONG may take before the first list has come (FIRST), and after: WAIT, or longer
 *  where the link took longer to carry the list (a later one may be on its way as a PING goes). */
export const FIRST = 60_000;
export const pongWait = (isSynced: boolean, took: number) => (isSynced ? Math.max(WAIT, took * 1.5 + 2_000) : FIRST);

// Only sessions heard on the current watch can override a channel's list lamp. The
// session:* cache also holds prefetched states and states of chats left long ago.
function updateLamp(e: StateEvent) {
  const id = e.key.slice(8);
  const state = e.ignored ? undefined : (e.value as Session | null);
  const live = getCarried<LiveLamps>("liveLamps");
  const was = live?.get(id);
  if (state && state.id === id && carries(e.key)) {
    if (was && was.status === state.status && was.workChannel === state.workChannel && was.offline === state.offline && was.needs === state.needs && was.background === state.background) return;
    const { status, workChannel, offline, needs, background } = state;
    setCarried("liveLamps", new Map(live).set(id, { status, workChannel, offline, needs, background }));
  } else if (was) {
    const next = new Map(live);
    next.delete(id);
    setCarried("liveLamps", next);
  }
}

/** The list's two parts as the server has them now: the sessions not archived, those archived. */
const parts: { live?: Session[] | null; archived?: Session[] | null } = {};

/** was made what the server has now: the rows gone and changed taken out, those changed put in at
 *  their places. */
function changed(was: Session[], { set = [], gone = [] }: RowsChange): Session[] {
  const out = new Set([...gone, ...set.map((s) => s.row.id)]);
  const rows = was.filter((r) => !out.has(r.id));
  for (const { at, row } of set) rows.splice(at, 0, row);
  return rows;
}

function onState(e: StateEvent, raw: string) {
  if (e.key.startsWith("session:")) updateLamp(e);
  if (ALWAYS.includes(e.key)) {
    if (lastRaw.get(e.key) === raw && getCarried(e.key) !== undefined) return;
    lastRaw.set(e.key, raw);
  }
  if (e.ignored) ignored.set(e.key, e.ignored);
  else ignored.delete(e.key);
  // How far a channel is read, which the daemon holds only once someone read it since it began:
  // none said does not take away what the page asked for itself (chats.ts firstScreen).
  if (!e.ignored && e.value == null && e.key.startsWith("reads:") && getCarried(e.key)) return;
  // The list and remote node rows: changes made here and not in them yet drawn over them (pending.ts).
  // List rows that are as they were stay the objects they were (store.ts sharedRows).
  if (e.key === "live" || e.key === "archived") {
    parts[e.key] = e.rows ? changed(parts[e.key] ?? [], e.rows) : e.ignored || !Array.isArray(e.value) ? null : (e.value as Session[]);
    const { live, archived } = parts;
    if (live) {
      const rows = sharedRows(archived?.length ? [...live, ...archived] : live);
      // Kept as shared: at the next change the rows that did not are told by reference alone.
      parts.live = rows.slice(0, live.length);
      if (archived) parts.archived = rows.slice(live.length);
      setCarried("list", fromServer(rows));
    } else if (live === null) setCarried("list", null);
    return;
  }
  setCarried(
    e.key,
    e.ignored
      ? null
      : e.key === "noderows" && e.value && typeof e.value === "object"
      ? fromServerNodeRows(e.value as NodeRows)
      : e.key === "side" && e.value && typeof e.value === "object"
      ? fromServerSide(e.value as Side)
      : e.value,
  );
}

/** A PING on the open stream, one at a time; its PONG is the round trip, the top bar's dot. None
 *  back within WAIT (a tunnel or a laptop's sleep that dropped it without a word): the stream is
 *  taken as down and opened again. */
function ping() {
  const sock = ws;
  if (!sock || sock.readyState !== WebSocket.OPEN || pingAt !== null) return;
  pingAt = performance.now();
  behind = false;
  sock.send(JSON.stringify({ op: OP.ping }));
  arm(sock);
}

/** Gives the PONG on sock its time again: from now, as anything else that came shows the link
 *  carries; none by then, the stream is taken as down and opened again. */
function arm(sock: WebSocket) {
  clearTimeout(late);
  late = setTimeout(() => {
    if (ws !== sock) return;
    link({ live: false, rtt: null });
    connect();
  }, pongWait(synced, carry));
}

/** The daemon went for an update and this page loads again once it is back (upgrade.ts): the stream
 *  stays shut till then. Opened again it brought every state and refetched all the page shows, in
 *  the very second the curtain's animation had left (kumo, 2026-12-22). */
let resting = false;
export function rest(on: boolean) {
  if (resting === on) return;
  resting = on;
  if (!on) return void (started && connect());
  clearTimeout(retry);
  clearTimeout(late);
  clearTimeout(dark);
  pingAt = null;
  const sock = ws;
  ws = null;
  if (!sock) return;
  sock.onclose = null;
  sock.close();
}

function connect() {
  if (resting) return;
  clearTimeout(retry);
  clearTimeout(late);
  pingAt = null;
  if (ws) {
    ws.onclose = null;
    ws.close();
  }
  setCarried("liveLamps", null);
  const sock = new WebSocket(streamURL());
  ws = sock;
  since = performance.now();
  synced = false;
  sock.onopen = () => {
    if (ws !== sock) return;
    // _live: an agent's message as it is written, its work in it (docs/satori.md "边写边发与工作行"). _rows: the
    // list whole once, then by the rows that changed.
    sock.send(JSON.stringify({ op: OP.identify, body: { _watch: keysFor(session, extra), _live: true, _rows: true } }));
  };
  sock.onmessage = (m) => {
    if (ws !== sock) return;
    const raw = m.data as string;
    const sig = JSON.parse(raw) as { op: number; body?: { type?: string; data?: unknown } };
    if (!synced && sig.op === OP.state && (sig.body?.data as { key?: string } | undefined)?.key === "live") {
      synced = true;
      carry = performance.now() - readyAt;
      behind = pingAt !== null;
    }
    // Something came: the link carries; a PONG behind it is given its time again.
    if (pingAt !== null && sig.op !== OP.pong) arm(sock);
    // What came is drawn once the phone's panel in hand or on its way is still: its frames come first.
    const then = (f: () => void) => whenStill(() => void (ws === sock && f()));
    if (sig.op === OP.event && sig.body) then(() => events.forEach((f) => f(sig.body as SatoriEvent)));
    else if (sig.op === OP.pong && pingAt !== null) {
      const rtt = Math.round(performance.now() - pingAt);
      pingAt = null;
      clearTimeout(late);
      if (behind) ping(); // measured afresh, nothing in front of it now
      else link({ rtt });
    } else if (sig.op === OP.ready) {
      readyAt = performance.now();
      clearTimeout(dark);
      link({ live: true, starting: undefined });
      clearNoChannelWork();
      opened.forEach((f) => f());
      ping();
    } else if (sig.op === OP.state && sig.body) {
      if (sig.body.type === "state") then(() => onState(sig.body!.data as StateEvent, raw));
      else if (sig.body.type === "draft") then(() => drafts.forEach((f) => f(sig.body!.data as DraftEvent)));
    }
  };
  sock.onclose = () => {
    if (ws !== sock) return;
    clearTimeout(late);
    setCarried("liveLamps", null);
    pingAt = null;
    // A stream lives no longer than the cookie it opened with (minutes: devicekey.ts): one that
    // was up a while comes back at once, with the next cookie, not drawn as down unless it stays so.
    const long = performance.now() - since > 60_000;
    since = performance.now();
    if (long) {
      clearTimeout(dark);
      dark = setTimeout(() => link({ live: false, rtt: null }), 2000);
      retry = setTimeout(connect, 0);
      return;
    }
    link({ live: false, rtt: null }); // back, it is measured afresh
    // A browser does not say why an upgrade failed: one request finds a login that ran out (401),
    // or the daemon starting (503 "starting": an update, drawn as such, not as down).
    void api.meta().then((r) => starting(sock, r), () => starting(sock));
    retry = setTimeout(connect, 3000);
  };
}

/** Whether r is the daemon's answer while it starts (server.Front), the stream still down. */
async function starting(sock: WebSocket, r?: Response) {
  const b = r?.status === 503 ? ((await r.json().catch(() => null)) as { code?: string } | null) : null;
  if (ws !== sock || getCarried<Link>("link")?.live !== false) return;
  const updating = b?.code === "starting";
  link({ starting: updating || undefined });
  // Front asks us to retry after one second. Keep the ordinary fallback
  // for an offline server, a slow probe or a failed login.
  if (updating && performance.now() - since < 2000) {
    clearTimeout(retry);
    retry = setTimeout(connect, 1000);
  }
}

/** Says on the open stream what it carries now; opens one if there is none. */
function watch() {
  if (ws?.readyState === WebSocket.OPEN) {
    const keys = keysFor(session, extra);
    const live = getCarried<LiveLamps>("liveLamps");
    if (live) setCarried("liveLamps", new Map([...live].filter(([id]) => keys.includes(`session:${id}`))));
    ws.send(JSON.stringify({ op: OP.watch, body: { keys } }));
  } else if (!ws || ws.readyState === WebSocket.CLOSED) connect();
}

/** Follows session (null: none open) on the stream, opening it the first time. Switching quickly,
 *  as Alt+↓ held, opens one stream for the last. */
export function follow(s: string | null) {
  if (started && s === session) return;
  session = s;
  clearTimeout(soon);
  if (!started) {
    started = true;
    connect();
    return;
  }
  soon = setTimeout(watch, 60);
}

/** The open chat's other states (a channel's agents: their sessions, then their contexts), as far
 *  as the stream has room; [] once the chat is left. */
export function also(keys: string[]) {
  const all = [...new Set(keys)];
  if (all.join(" ") === extra.join(" ")) return;
  extra = all;
  if (!started) return;
  clearTimeout(soon);
  soon = setTimeout(watch, 60);
}

/** One beat: a PING on the open stream (hidden too: it keeps the stream); a stream still opening
 *  long after it began is opened again. */
export function beat() {
  if (!started) return;
  if (ws?.readyState === WebSocket.OPEN) ping();
  else if (ws?.readyState === WebSocket.CONNECTING && performance.now() - since > WAIT) connect();
}

// Touched (a press, a key, a wheel, back in front): looking again, for AWAY_AFTER more.
let awayTimer: ReturnType<typeof setTimeout> | undefined;
function touched() {
  clearTimeout(awayTimer);
  awayTimer = setTimeout(() => ((away = true), started && watch()), AWAY_AFTER);
  if (away) (away = false), started && watch();
}
for (const ev of ["pointerdown", "keydown", "wheel", "touchstart"]) addEventListener(ev, touched, { passive: true, capture: true });
document.addEventListener("visibilitychange", () => document.visibilityState === "visible" && touched());
touched();

// A beat every EVERY; back in front, at once.
setInterval(beat, EVERY);
document.addEventListener("visibilitychange", () => document.visibilityState === "visible" && beat());
