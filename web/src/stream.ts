// The page's one event stream: Satori's /v1/events (docs/satori.md), as every app's. It names what it
// carries (WATCH: the list, the quota, and the open session with its context) and gets each whole
// at once (STATE), then whole again as it changes. Opening another session says so on the same
// stream; one dropped comes back, and its first states bring the page up to date. Drafts, the
// agent's words as it writes them, go to the open chat alone.
import { api, type SatoriUser } from "./api/client";
import { MaxWatch, type DraftEvent, type NodeRows, type Session, type Side, type StateEvent } from "./api/types.gen";
import { fromServer, fromServerNodeRows, fromServerSide } from "./pending";
import { getCarried, setCarried, sharedRows, type Link } from "./store";

/** Told each draft event. */
export const drafts = new Set<(d: DraftEvent) => void>();
/** A Satori event (op EVENT) as far as the page reads one: a message said in a channel, changed
 *  (message-updated: the whole of it again), taken back (what it was from in _data), an emoji put
 *  on one or taken off (user, emoji). An agent's message is told as it begins to be written
 *  (_data.writing) and again as it grows and as its work goes on (docs/next/ui.md). */
export type SatoriEvent = { type: string; channel?: { id: string }; guild?: { id: string; name?: string }; message?: { id: string; content: string; created_at?: number; updated_at?: number; user?: SatoriUser; _data?: { kind?: string; ask?: unknown; card?: string; event?: unknown; session?: string; block?: string; from?: number; to?: number; input?: string; writing?: boolean } }; user?: { id: string; name?: string; _data?: { node?: string } }; emoji?: { id: string; name?: string }; _data?: { kind?: string } };
/** Told each Satori event: what was said in the channels this login sees (chat/channel). */
export const events = new Set<(e: SatoriEvent) => void>();
/** Told each time the stream opens, which it may have been down: drafts go, new blocks are fetched. */
export const opened = new Set<() => void>();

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
// "faces" ahead of "list": the rows' faces are known as the rows are first drawn. "side": this
// Iridium's 待办 as the server works it out (sidebar.tsx InboxKey).
const ALWAYS = ["faces", "list", "guilds", "noderows", "update", "needs", "terminals", "channels", "avatars", "cards", "voice", "ats", "unread", "roles", "scripts", "favorites", "public", "terms", "side"];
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
export const keysFor = (s: string | null, more: string[] = []) => [...new Set([...ALWAYS, ...(s ? [`session:${s}`, `context:${s}`, ...(away ? [] : [`viewers:${s}`]), `reads:${s}`] : []), ...more])].slice(0, MAX_KEYS);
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

function onState(e: StateEvent, raw: string) {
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
  setCarried(
    e.key,
    e.ignored
      ? null
      : e.key === "list" && Array.isArray(e.value)
      ? fromServer(sharedRows(e.value as Session[]))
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

function connect() {
  clearTimeout(retry);
  clearTimeout(late);
  pingAt = null;
  if (ws) {
    ws.onclose = null;
    ws.close();
  }
  const sock = new WebSocket(streamURL());
  ws = sock;
  since = performance.now();
  synced = false;
  sock.onopen = () => {
    if (ws !== sock) return;
    // _live: an agent's message as it is written, its work in it (docs/next/ui.md).
    sock.send(JSON.stringify({ op: OP.identify, body: { _watch: keysFor(session, extra), _live: true } }));
  };
  sock.onmessage = (m) => {
    if (ws !== sock) return;
    const raw = m.data as string;
    const sig = JSON.parse(raw) as { op: number; body?: { type?: string; data?: unknown } };
    if (!synced && sig.op === OP.state && (sig.body?.data as { key?: string } | undefined)?.key === "list") {
      synced = true;
      carry = performance.now() - readyAt;
      behind = pingAt !== null;
    }
    // Something came: the link carries; a PONG behind it is given its time again.
    if (pingAt !== null && sig.op !== OP.pong) arm(sock);
    if (sig.op === OP.event && sig.body) events.forEach((f) => f(sig.body as SatoriEvent));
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
      opened.forEach((f) => f());
      ping();
    } else if (sig.op === OP.state && sig.body) {
      if (sig.body.type === "state") onState(sig.body.data as StateEvent, raw);
      else if (sig.body.type === "draft") drafts.forEach((f) => f(sig.body!.data as DraftEvent));
    }
  };
  sock.onclose = () => {
    if (ws !== sock) return;
    clearTimeout(late);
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
    void api.meta().then(starting, () => link({ starting: undefined }));
    retry = setTimeout(connect, 3000);
  };
}

/** Whether r is the daemon's answer while it starts (server.Front), the stream still down. */
async function starting(r: Response) {
  const b = r.status === 503 ? ((await r.json().catch(() => null)) as { code?: string } | null) : null;
  if (getCarried<Link>("link")?.live === false) link({ starting: b?.code === "starting" || undefined });
}

/** Says on the open stream what it carries now; opens one if there is none. */
function watch() {
  if (ws?.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ op: OP.watch, body: { keys: keysFor(session, extra) } }));
  else if (!ws || ws.readyState === WebSocket.CLOSED) connect();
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
