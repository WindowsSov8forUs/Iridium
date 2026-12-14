// Who an id is (docs/node.md "身份"; kumo, 2026-12-10): the one place the page reads an
// identity's ID (a Satori user's, a channel member's, an <at id/>, a sender's) for what it names,
// by its form alone, the same for this Iridium's and another's, as the server does
// (internal/ident): its first segment its node; after it "agent:<session>" an agent,
// "script:<name>" a channel's command, "<app>/<login>" a bot's login, else a person
// ("<node>/<login>"). Never from a row's word (_data.node) nor from the apps. Which node is this
// one: index.html's <meta name="ir-node">. Channels, groups, sessions, files and apps (ChannelApp.id,
// Login.app: bare) are not identities (node.ts).
import { SystemID } from "./api/types.gen";
import { NODE_TYPE, type Placed } from "./node";

/** What an id names: an agent (a session at its Iridium), a person (a login of a node), a bot's
 *  login (app; all of a node's people "<node>/*" or of a bot's logins "<node>/<app>/*", login
 *  "*"), a command of a channel (script), or Iridium itself (system). */
export type WhoKind = "agent" | "person" | "app" | "script" | "system";

/** Who an id is. id: as it is; node: the node it is of where that is another Iridium, none for
 *  this one's; session: an agent's, at its own Iridium; app, login: a person's (its node, its
 *  login) or a bot's login's; script: a command's name. */
export type Who = { kind: WhoKind; id: string; node?: string; session?: string; app?: string; login?: string; script?: string };

/** What begins the part after the node of an agent's ID, and of a command's. */
const AGENT = "agent:";
const SCRIPT = "script:";

// This Iridium's node ID: the page is told it in index.html (<meta name="ir-node">; internal/webui,
// devserve, vite's dev server alike), before it draws, never once /me answers.
const self = document.querySelector<HTMLMetaElement>('meta[name="ir-node"]')?.content ?? "";
/** This Iridium's node ID. */
export const selfNode = () => self;

/** The id x names: x itself, or a row's (a channel's member, a Satori user). */
const idOf = (x: Placed) => (typeof x === "string" ? x : (x?.member ?? (typeof x?.id === "string" ? x.id : "")) || "");

/** Who x is: an id, or a row with its id (a Satori user, a channel's member). */
export function who(x: Placed): Who {
  const id = idOf(x);
  return { ...read(id), id };
}

function read(id: string): Omit<Who, "id"> {
  if (!id || id === SystemID || id === "iridium") return { kind: "system" };
  const i = id.indexOf("/");
  // A word: "local" (this machine's way in as no one), "*" (every person).
  if (i <= 0) return { kind: "person", login: id };
  const node = id.slice(0, i);
  const rest = id.slice(i + 1);
  const far = node === self ? {} : { node };
  if (rest.startsWith(AGENT)) return { kind: "agent", session: rest.slice(AGENT.length), ...far };
  if (rest.startsWith(SCRIPT)) return { kind: "script", script: rest.slice(SCRIPT.length), ...far };
  const j = rest.indexOf("/");
  // A bot's login ("<node>/<app>/<login>"; all of them, "<node>/<app>/*").
  if (j >= 0) return { kind: "app", app: rest.slice(0, j), login: rest.slice(j + 1), ...far };
  // All of a node's people ("<node>/*").
  if (rest === "*") return { kind: "app", app: node, login: "*", ...far };
  return { kind: "person", app: node, login: rest, ...far };
}

/** id is an agent's, of any node. */
export const isAgent = (id: string) => read(id).kind === "agent";

/** Default avatar pattern seed for a person ("<node>/<login>", local or linked node);
 *  undefined for bots, apps, agents, scripts, system, or unqualified placeholders. */
export function personPattern(x: Placed): string | undefined {
  const w = who(x);
  return w.kind === "person" && w.app && w.login ? w.id : undefined;
}

/** The session of this Iridium's that x names: an agent's of this node (one a node runs for this
 *  one too: its ID is this one's); none for anyone else, an agent of another node's among them
 *  ("<node>/agent:<session>": its session is there, no route here takes it by its session). */
export function localSession(x: Placed): string | undefined {
  const w = who(x);
  return w.kind === "agent" && !w.node ? w.session : undefined;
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
  return w.node ? CAN_NODE : CAN_ALL;
};

/** Where an agent's record and state are read here, of its session (as its own Iridium has it)
 *  and node: the session's id, a node's "<node>/<session>" (block.list and block.get go there;
 *  its state is carried as "session:<node>/<session>": chats.ts nodeStateAhead). */
export const recordID = (session: string, node?: string) => (node ? `${node}/${session}` : session);

/** Where the agent a row names (a channel's agent, by its member's ID) has its record and state
 *  here (recordID): this Iridium's by its session, a node's by "<node>/<session>". A row that
 *  names no agent: its session as it says. */
export const recordOf = (a: { member: string; session?: string }) => {
  const w = who(a.member);
  return w.kind === "agent" ? recordID(w.session!, w.node) : (a.session ?? "");
};

/** An agent's ID, of its session and node (none: this one): "<node>/agent:<session>". */
export const agentID = (a: { session: string; node?: string }) => `${a.node || self}/${AGENT}${a.session}`;

/** The ID of the agent whose record is rec (recordID): a session of this one's
 *  "<self>/agent:<session>", a node's "<node>/agent:<session>". */
export const agentOfRecord = (rec: string) => {
  const i = rec.lastIndexOf("/");
  return agentID(i < 0 ? { session: rec } : { session: rec.slice(i + 1), node: rec.slice(0, i) });
};

/** A channel's command of this Iridium's as an author: "<self>/script:<name>". */
export const scriptID = (name: string) => `${self}/${SCRIPT}${name}`;

/** All the people of a node (none: this one): "<node>/*". */
export const peopleID = (node = self) => `${node}/*`;

/** An app as the apps list has it (GET internal/apps: its ID, bare; not an identity). */
type ListedApp = { id: string; type?: string; web?: boolean; host?: boolean };

/** What the IDs of an app's logins begin with, before "/<login>" (Block.fromTerminal; "<it>/*"
 *  all of them): node's own people's (web) and another Iridium's (a node) their node's ID,
 *  the host's "local"; a bot's "<node>/<app>" (node defaults to this Iridium). */
export const appPrefixAt = (a: ListedApp, node = self) => (a.web || a.host || a.type === NODE_TYPE || a.id === node ? a.id : `${node}/${a.id}`);
/** appPrefixAt at this Iridium (safe to pass to Array.map without taking the index). */
export const appPrefix = (a: ListedApp) => appPrefixAt(a);

/** A login of the apps list (its app bare) as an ID: a person "<node>/<login>", a bot's login
 *  "<self>/<app>/<login>". apps: the list, which says which app is a node. */
export const loginID = (l: { app: string; id: string }, apps: readonly ListedApp[] = []) => {
  const a = apps.find((x) => x.id === l.app);
  return `${a ? appPrefix(a) : l.app === self ? self : `${self}/${l.app}`}/${l.id}`;
};
