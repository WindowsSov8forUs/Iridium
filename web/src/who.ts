// Who an id is (docs/node.md "身份"; kumo, 2026-12-10): the one place the page reads an
// identity's ID (a Satori user's, a channel member's, an <at id/>, a sender's) for what it names,
// by its form alone, the same for this Iridium's and another's, as the server does
// (internal/ident): its first segment its node; after it "agent:<session>" an agent,
// "script:<name>" a channel's command, "bot:<id>" a Bot, else a person
// ("<node>/<login>"). Never from a row's word (_data.node) nor from the apps. Which node is this
// one: index.html's <meta name="ir-node">. Channels, groups, sessions, files and apps (ChannelApp.id,
// Login.app: bare) are not identities (node.ts).
import { SystemID, type Bind, type Binds } from "./api/types.gen";
import { NODE_TYPE, type Placed } from "./node";
import { getCarried, onCarried, useCarried } from "./store";

/** What an id names: an agent (a session at its Iridium), a person (a login of a node), a Bot (a
 *  login of a node too), all of a node's people (app, "<node>/*": login "*"), a command of a
 *  channel (script), or Iridium itself (system). */
export type WhoKind = "agent" | "person" | "bot" | "app" | "script" | "system";

/** Who an id is. id: as it is; node: the node it is of where that is another Iridium, none for
 *  this one's; session: an agent's, at its own Iridium; app, login: a person's (its node, its
 *  login); a Bot's login "bot:<id>", its row's id among the apps; script: a command's name. */
export type Who = { kind: WhoKind; id: string; node?: string; session?: string; app?: string; login?: string; script?: string };

/** What begins the part after the node of an agent's ID, of a command's, and of a Bot's. */
const AGENT = "agent:";
const SCRIPT = "script:";
const BOT = "bot:";

// This Iridium's node ID: the page is told it in index.html (<meta name="ir-node">; internal/webui,
// devserve, vite's dev server alike), before it draws, never once /me answers.
const self = document.querySelector<HTMLMetaElement>('meta[name="ir-node"]')?.content ?? "";
/** This Iridium's node ID. */
export const selfNode = () => self;

/** The id x names: x itself, or a row's (a channel's member, a Satori user). */
const idOf = (x: Placed) => (typeof x === "string" ? x : (x?.member ?? (typeof x?.id === "string" ? x.id : "")) || "");

// The bound sets (docs/link.md "账号绑定"; carried "binds"): a login of this Iridium and the logins
// of linked ones bound to it (directly or through doubly-attested topology), one person: everywhere
// by the login here (oneID), the name and face the set chose, no node's badge.
let pairs = new Map<string, Bind>();
let groupOthers = new Map<string, readonly string[]>();
const NO_OTHERS: readonly string[] = [];
const readPairs = () => {
  const m = new Map<string, Bind>();
  const sets = new Map<string, string[]>();
  for (const b of getCarried<Binds>("binds")?.binds ?? []) {
    if (b.state !== "bound") continue;
    if (!m.has(b.here)) m.set(b.here, b);
    m.set(b.there, b);
    const list = sets.get(b.here) ?? [b.here];
    if (!list.includes(b.there)) list.push(b.there);
    sets.set(b.here, list);
  }
  const others = new Map<string, readonly string[]>();
  for (const list of sets.values()) {
    for (const id of list) {
      others.set(
        id,
        list.filter((x) => x !== id),
      );
    }
  }
  pairs = m;
  groupOthers = others;
};
onCarried((key) => void (key === "binds" && readPairs()));
readPairs();

/** The bound pair x (an id, a row) is one of. */
export const pairOf = (x: Placed): Bind | undefined => pairs.get(idOf(x));
/** All other logins in the bound set id is one of; empty where unbound. */
export const othersOf = (id: string): readonly string[] => groupOthers.get(id) ?? NO_OTHERS;
/** The first other login of the bound set id is one of; none, not one. */
export const otherOf = (id: string): string | undefined => othersOf(id)[0];
/** The ID the person id is one by here: a bound set's login here, else id itself. */
export const oneID = (id: string) => pairs.get(id)?.here ?? id;
/** The carried pairs (bound ones, and one's own asked one), drawn again as they change. */
export const useBinds = () => useCarried<Binds>("binds", true)?.binds ?? NO_BINDS;
const NO_BINDS: Bind[] = [];

/** Who x is: an id, or a row with its id (a Satori user, a channel's member). A login of a bound
 *  pair's other node is the login here (its kind, app and login; no node), its id as it is. at: the server it is
 *  read at, this one unless given (another's settings, at.ts). */
export function who(x: Placed, at = self): Who {
  const id = idOf(x);
  return { ...read(oneID(id), at), id };
}

function read(id: string, at = self): Omit<Who, "id"> {
  if (!id || id === SystemID || id === "iridium") return { kind: "system" };
  const i = id.indexOf("/");
  // A word: "local" (this machine's way in as no one), "*" (every person).
  if (i <= 0) return { kind: "person", login: id };
  const node = id.slice(0, i);
  const rest = id.slice(i + 1);
  const far = node === at ? {} : { node };
  if (rest.startsWith(AGENT)) return { kind: "agent", session: rest.slice(AGENT.length), ...far };
  if (rest.startsWith(SCRIPT)) return { kind: "script", script: rest.slice(SCRIPT.length), ...far };
  if (isBotLogin(rest)) return { kind: "bot", login: rest, ...far };
  // All of a node's people ("<node>/*").
  if (rest === "*") return { kind: "app", app: node, login: "*", ...far };
  return { kind: "person", app: node, login: rest, ...far };
}

/** id is an agent's, of any node. */
export const isAgent = (id: string) => read(id).kind === "agent";

/** login (the part after the node) is a Bot's. */
export const isBotLogin = (login: string) => login.startsWith(BOT);
/** id is a Bot's, of any node. */
export const isBotID = (id: string) => read(id).kind === "bot";

/** Default avatar pattern seed for a person ("<node>/<login>", local or linked node);
 *  undefined for Bots, apps, agents, scripts, system, or unqualified placeholders. */
export function personPattern(x: Placed): string | undefined {
  const w = who(x);
  return w.kind === "person" && w.app && w.login ? oneID(w.id) : undefined;
}

// Far sessions mounted on this node (registered by local channels' member lists).
// Their member ID is <running-node>/agent:<session>, while state and record keys stay bare <session>.
const mountedByMember = new Map<string, string>();
const mountedBySession = new Map<string, string>();
export function noteMounted(members: readonly { member: string; session?: string }[]) {
  for (const m of members) {
    const w = who(m.member);
    if (w.kind === "agent" && w.node && m.session && w.session === m.session) {
      mountedByMember.set(w.id, m.session);
      mountedBySession.set(m.session, w.id);
    }
  }
}
export function resetMounted() {
  mountedByMember.clear();
  mountedBySession.clear();
}

/** The bare session ID that x names on this Iridium: undefined whenever x carries via (another
 *  node's channel always routes through its host node); otherwise either a local agent
 *  (<self>/agent:<session>) or a mounted far agent held by a local channel here (marked local or
 *  registered via noteMounted). */
export function localSession(x: Placed, at = self): string | undefined {
  if (at === self && typeof x === "object" && x !== null && x.via) return undefined;
  const w = who(x, at);
  if (w.kind !== "agent") return undefined;
  if (!w.node) return w.session;
  if (at === self && typeof x === "object" && x !== null && x.local) return w.session;
  return at === self ? mountedByMember.get(w.id) : undefined;
}

/** What may be done here with an agent (kumo, 2026-12-08: a node's agent is drawn by the same code
 *  as one of this Iridium's, these off): its record opened, its turn stopped, its model and mode
 *  set, its profile edited or kept as a role, its asks answered, its work's line opened (its steps
 *  read from its record), its lamp, context and quota (its state read), its usage opened. */
export type Can = { record: boolean; stop: boolean; model: boolean; edit: boolean; ask: boolean; open: boolean; lamp: boolean; usage: boolean };
/** All of it: a session of this Iridium's. */
export const CAN_ALL: Can = { record: true, stop: true, model: true, edit: true, ask: true, open: true, lamp: true, usage: true };
/** None of it. */
export const CAN_NONE: Can = { record: false, stop: false, model: false, edit: false, ask: false, open: false, lamp: false, usage: false };
/** An agent of a node's (its session there), what its node gives one of this Iridium's people of
 *  it, by "<node>/<session>" (recordID; docs/link.md "谁"; kumo, 2026-12-08: 远端和本地一样): its
 *  work's line opened and its record's window (上下文), read from its record; its state read (its
 *  lamp, context ring, quota bars: chats.ts nodeStateAhead); what one of its channel's people
 *  does to it there, done there as this one's login: its turn
 *  stopped, its model and effort set, its asks of one's own turns answered, its profile edited
 *  (edit.tsx, by recordID: its card, what wakes it, its memories, kept as a role); its usage
 *  opens this node's usage at that linked Iridium (PeerUsage). */
export const CAN_NODE: Can = { ...CAN_NONE, open: true, lamp: true, record: true, stop: true, model: true, edit: true, ask: true, usage: true };
/** What may be done here with the agent x names: all of it where its session is this Iridium's
 *  (localSession), a node's agent's line opened (CAN_NODE), none else. */
export const canOf = (x: Placed): Can => {
  const w = who(x);
  if (w.kind !== "agent") return CAN_NONE;
  return localSession(x) ? CAN_ALL : CAN_NODE;
};

/** Where an agent's record and state are read here, of its session (as its own Iridium has it)
 *  and node: the session's id, a node's "<node>/<session>" (block.list and block.get go there;
 *  its state is carried as "session:<node>/<session>": chats.ts nodeStateAhead). */
export const recordID = (session: string, node?: string) => (node ? `${node}/${session}` : session);

/** Where the agent a row names (a channel's agent, by its member's ID) has its record and state
 *  here (recordID): this Iridium's by its session, a node's by "<node>/<session>". A row that
 *  names no agent: its session as it says. */
export const recordOf = (a: { member: string; session?: string; local?: boolean; via?: string }) => {
  const local = localSession(a);
  if (local) return local;
  const w = who(a.member);
  return w.kind === "agent" ? recordID(w.session!, a.via || w.node) : (a.session ?? "");
};

/** An agent's ID, of its session and node (none: this one): "<node>/agent:<session>". */
export const agentID = (a: { session: string; node?: string }) => `${a.node || self}/${AGENT}${a.session}`;

/** The ID of the agent whose record is rec (recordID): a session of this one's
 *  "<self>/agent:<session>", a node's "<node>/agent:<session>". An agent's ID: itself. */
export const agentOfRecord = (rec: string) => {
  if (isAgent(rec)) return rec;
  const i = rec.lastIndexOf("/");
  if (i < 0) return mountedBySession.get(rec) ?? agentID({ session: rec });
  return agentID({ session: rec.slice(i + 1), node: rec.slice(0, i) });
};

/** A channel's command of this Iridium's as an author: "<self>/script:<name>". */
export const scriptID = (name: string) => `${self}/${SCRIPT}${name}`;

/** All the people of a node (none: this one): "<node>/*". */
export const peopleID = (node = self) => `${node}/*`;

/** An app as the apps list has it (GET internal/apps: its ID, bare; not an identity). */
type ListedApp = { id: string; type?: string; web?: boolean; host?: boolean };

/** An app of the apps list as an ID: node's own people's (web) and another Iridium's (a node) their
 *  node's ID, what their logins' IDs begin with ("<it>/*" all of them); the host's "local"; a Bot's
 *  its own, "<node>/bot:<id>" (node defaults to this Iridium). */
export const appPrefixAt = (a: ListedApp, node = self) => (a.web || a.host || a.type === NODE_TYPE || a.id === node ? a.id : `${node}/${a.id}`);
/** appPrefixAt at this Iridium (safe to pass to Array.map without taking the index). */
export const appPrefix = (a: ListedApp) => appPrefixAt(a);

/** A login of node's apps list as an ID: a person "<its node>/<login>", a Bot (its app itself)
 *  "<node>/bot:<id>". */
export const loginID = (l: { app: string; id: string }, node = self) => `${l.app === l.id ? node : l.app}/${l.id}`;
