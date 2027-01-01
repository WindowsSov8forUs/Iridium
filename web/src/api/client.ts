// The one module that talks to the daemon (docs/api.md, docs/gate.md). Every path the page uses is
// here, typed by internal/api's generated types.
import { QueryClient } from "@tanstack/react-query";
import { blockOf, type SatoriMessage } from "../satori";
import { atURL } from "../at";
import { knowApps, ownNode, placeArg, placePath } from "../places";
import type {
  CUHostInfo,
  CUInput,
  CUInputResult,
  PhoneInput,
  ClearAgentsReply,
  ClearAgentsRequest,
  ClearServicesReply,
  ManagedProc,
  Pending,
  ProcDetectReply,
  ProcLogs,
  ProcPatch,
  ProcSpec,
  ProcStdin,
  ProcsSnapshot,
  WebPage,
  WebPageList,
  WebPagePatch,
  WebPageUpsert,
  ComputerAgentConfig,
  ComputerAgentState,
  DirListing,
  EditInvite,
  ExternalSession,
  AgentInfo,
  ManagedAgent,
  ArchiveAgents,
  ArchiveChannels,
  AllowRule,
  ApplyUpdate,
  CardAnswer,
  CompleteUpload,
  ConfirmLink,
  LinkAccessAsk,
  LinkConfirmation,
  LinkOfferAsk,
  Login,
  NewLinkAccessAsk,
  NewLinkOfferAsk,
  NeedAnswer,
  PeerGrant,
  NeedReply,
  Needs,
  FolderReply,
  Guilds,
  Folders,
  Invite,
  Me,
  MessagePage,
  NewFolder,
  NewInvite,
  NewSession,
  NewUpload,
  KindUse, Template, TemplatePatch, NewTemplate, Appearance, AppearancePatch, NewAppearance,
  HostPersona,
  SendReply,
  SessionPatch,
  ChannelPatch,
  SessionState,
  TurnHolder,
  SetDevice,
  SetMode,
  SetModel,
  SetPreset,
  SetPublic,
  OwnName,
  Presets,
  Settings,
  SettingsPatch,
  SyncSet,
  AppToken,
  NewApp,
  App,
  AppColor,
  Color,
  MachineAccess,
  MachineGrant,
  MachineMember,
  SetMaster,
  ComputerGrant,
  SetOwner,
  LocalLogin,
  LocalLoginReply,
  Computer,
  Apps,
  Home,
  UpdateState,
  PublicState,
  StartPublic,
  PublicAnswer,
  Upload,
  Workspace,
  FolderPatch,
  GuildPatch,
  NewGuild,
  ActorList,
} from "./types.gen";
import type { BindPasskey, Device, DeviceRenewed, Devices, PasskeyCeremony, Passkeys, PasskeyDevice, ShellOutput, ShellRun, ShellStarted } from "./types.gen";
import type { Agent, AgentQuota, AttachedPhones, NewPhone, Phone, PhonePatch, Phones, Quota, QuotaRefresh, SecretInfo, Secrets, SetSecret, Usage } from "./types.gen";
import type { Bind, BindGitHub, BindLooks, JoinCode, JoinCodeAsk, NeedState, NewBind, NewServerLink, ServerLink, ServerLinkPatch } from "./types.gen";
import { farNode, isFar } from "../node";
import { isAgent, selfNode } from "../who";
import type { NewTerm, Release, Term, TermPin, TermScreen } from "./types.gen";
import type { AgentChoices, Block, ChannelMembers, ChannelReads,
  ChannelTimeline, Injection, ReadsDone, MemberPatch, NewMember } from "./types.gen";
import type { PackImport, PackList } from "./types.gen";
import type { Favorites, FavoritesPatch, MemberCard, Profile as Card, ProfilePatch, Recall, RecallHit, Self } from "./types.gen";
import type { NewScript, Script, ScriptPatch, ScriptRun } from "./types.gen";
import type { Approvals, GitHubBinding, GitHubDevice, GitHubDeviceState, GitHubList, GitHubPull, SetGitHub } from "./types.gen";

/** A user as Satori says it: an agent's name is the one it chose ("" none yet), what it runs as
 *  (the model) in _data.runs (docs/satori.md); its name in a channel is the message's member.nick. */
/** _data.node: the node (another Iridium linked here) one of there is on (docs/link.md "对外接口"). */
/** A Satori user: _data.node, another Iridium's (docs/link.md), its node's app ID here; an
 *  agent's _data.agent, its kind; who it is, who.ts. */
export type SatoriUser = { id: string; name?: string; nick?: string; avatar?: string; is_bot?: boolean; _data?: { runs?: string; node?: string; agent?: string } };
/** One target (person or agent) of a message's wait/handoff footer (<iridium:next> / <at ... wait="..."/>). */
export type WaitWho = { id?: string; name: string; kind?: "person" | "agent" | string; avatar?: string; color?: string; woken?: boolean; text?: string };
/** Wait/handoff footer attached to an agent's reply. */
export type WaitNote = { text: string; targets?: WaitWho[]; working?: boolean };
/** Quick-action button attached below an agent's reply (<button type="send|secret">). */
export type ReplyButton = { type: "send" | "secret" | string; label: string; text?: string; name?: string; note?: string };
/** A message of a channel's log (Satori's message.list): id its number there. */
export type ChannelMessage = { id: string; content: string; created_at?: number; user?: SatoriUser; member?: { nick?: string }; _data?: { kind?: string; ask?: unknown; card?: string; event?: unknown; session?: string; block?: string; from?: number; to?: number; input?: string; device?: Device; script?: string; reactions?: ReactionSum[]; writing?: boolean; far?: boolean; for?: string; answer?: AskAnswer; asked?: Asked; edited?: number; quote?: number; choice?: number; wait?: WaitNote; buttons?: ReplyButton[]; marked?: boolean; links?: string[]; chosen?: string } };
/** How an ask was answered (channel.Answer): who, the option's id, what was chosen in words. */
export type AskAnswer = { by?: string; name?: string; option?: string; label?: string; at: number };
/** What an ask asked, kept past its close (channel.Asked). */
export type Asked = { kind?: string; tool?: string; summary?: string };
/** One emoji on a message (docs/channels.md "表情"): who put it on, in that order. */
export type ReactionSum = { emoji: string; count: number; users: { id: string; name?: string; _data?: { node?: string } }[]; me?: boolean };
/** Told what the page reads of a channel's log and of a session's record (chat/reactions.ts:
 *  each message's reactions, which block is which message). */
export const seenLog = new Set<(channel: string, ms: ChannelMessage[]) => void>();
export const seenBlocks = new Set<(session: string, ms: (SatoriMessage & { _data?: { seq?: number; reactions?: ReactionSum[] } })[]) => void>();
/** A page of a channel's log: start and end, the numbers of its first and last; more, earlier ones. */
/** later: messages newer than the page's are left (asked after or around one). */
export type ChannelPage = { data: ChannelMessage[]; start: number; end: number; more: boolean; later?: boolean };
/** What message.list's _data narrows a log by (internal/satori/filter.go): any of by, any of has, all
 *  of is. */
export type LogAsk = { q?: string; by?: string[]; has?: string[]; is?: string[] };

/** The gate's GET /_ir/api/session (docs/gate.md). */
export type GateSession = { authenticated: boolean; name?: string; local?: boolean; setup?: boolean };
/** What PUT /v1/internal/me/profile and /v1/internal/apps/{id}/profile answer: the app's or login's name and avatar. */
export type Profile = { id: string; name: string; kind: string; avatar?: string };

/** The answers shown. A failed one is not retried: the next state or the clock asks again. */
const QUERIES = { retry: false, staleTime: 5_000, refetchOnWindowFocus: false } as const;
export const queryClient = new QueryClient({ defaultOptions: { queries: QUERIES } });

// A linked Iridium's answers (docs/link.md "管对方的设置") are a client of their own, by its node ID:
// no answer of one is ever read as another's. What a query asks, it asks of its client's server
// (apiOf(client)).
/** A query's first copy is this Iridium's, as this device kept it (data.ts keptQuery): a linked
 *  one's starts from none of it (what is kept of that one is put in by server.tsx). */
class FarClient extends QueryClient {
  constructor() {
    super({ defaultOptions: { queries: { ...QUERIES, gcTime: Infinity } } });
  }
  override defaultQueryOptions = ((o: Parameters<QueryClient["defaultQueryOptions"]>[0]) => {
    const { initialData: _d, initialDataUpdatedAt: _u, ...rest } = super.defaultQueryOptions(o);
    return rest;
  }) as QueryClient["defaultQueryOptions"];
}
const clients = new Map<string, QueryClient>([["", queryClient]]);
const servers = new WeakMap<QueryClient, string>([[queryClient, ""]]);
/** The answers of server node ("" this one). */
export function clientAt(node: string): QueryClient {
  let c = clients.get(node);
  if (!c) {
    clients.set(node, (c = new FarClient()));
    servers.set(c, node);
  }
  return c;
}
/** Whose answers client has: a linked Iridium's node ID, "" this one. */
export const serverOf = (client?: QueryClient) => (client && servers.get(client)) || "";

/** How many writes are out, as a send with files going up a slow link: what loading the page again
 *  would cut off (src/upgrade.ts). */
export const posting = { count: 0 };

/** An answer other than 2xx: its status and the server's {error}. */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
    readonly body?: unknown,
  ) {
    super(message);
  }
}

let toLogin = false;
/** Behind the gate a device's login that ran out (no key renews it) answers 401: go to the login,
 *  back here after. */
function login() {
  if (toLogin) return;
  toLogin = true;
  const at = location;
  const next = `/_ir/login?next=${encodeURIComponent(at.pathname + at.search + at.hash)}`;
  // What this device kept of the login is let go first (device/forget.ts).
  void import("../device/forget").then((m) => m.forget()).finally(() => location.assign(next));
}

/** Who the page speaks as in Satori (docs/satori.md): this node's app (its node's ID) and one of
 *  its logins (this machine's own page as the owner's). Set once /me answers; until then Iridium's own routes go without them. */
const who = { platform: "", user: "" };
const isWhoAmI = (url: string) => url === "/v1/internal/me" || url.startsWith("/v1/internal/me?");

export function speakAs(platform: string, user: string) {
  who.platform = platform;
  who.user = user;
}
/** The one looking's ID whole, as /me says it (Me.id: "<node>/<login>"); "" till it has, or with no login. */
let meID = "";
/** Current viewer's member ID ("<node>/<login>" or "<app>/*"), matching server memberOf. */
let meMemberID = "";
/** Who the page is, as /me says it: whom it speaks as, and its ID. */
export function knowMe(me: Pick<Me, "id" | "app" | "login">) {
  speakAs(me.app, me.login || me.app);
  meID = me.login ? me.id : "";
  meMemberID = me.login ? me.id : me.app ? `${me.app}/*` : "";
}
export const currentMemberID = () => meMemberID;

/** Invitations use a real channel for authorization. Only the catalog cache
 *  is shared between channels of the same node and login: this Iridium's, one ("") for them all. */
export function catalogScope(channel?: string) {
  const node = farNode(channel);
  return node ? `via:${node}:${meMemberID}` : "";
}
export const speaker = () => ({ ...who });

/** fetch, saying the request is the page's own (and, to /v1, which login speaks). Tests replace
 *  globalThis.fetch. */
export async function request(url: string, init: RequestInit = {}): Promise<Response> {
  const headers = new Headers(init.headers);
  headers.set("x-requested-with", "XMLHttpRequest");
  // Who this page is asked as no one in particular: the login it spoke as last (kept from before,
  // ME_KEY) may be another now (its local login gone: this machine's own way in, the host), and
  // asked as that, every request was refused, who it is too, and the page stayed no one, its 设置
  // empty (otae-c #551).
  if (url.startsWith("/v1/") && who.platform && !isWhoAmI(url)) {
    headers.set("satori-platform", who.platform);
    headers.set("satori-user-id", who.user);
  }
  const r = await fetch(url, { ...init, headers });
  if (r.status !== 401 || typeof window === "undefined" || url.startsWith("/_ir/")) return r;
  // The cookie lasts minutes: one more by this device's key (devicekey.ts), and again.
  const { renewCookieState } = await import("../devicekey");
  const state = await renewCookieState();
  if (state === "transient") return r;
  if (state === "ok") {
    const again = await fetch(url, { ...init, headers });
    if (again.status !== 401) return again;
  }
  login();
  return r;
}

async function fail(r: Response): Promise<never> {
  let body: unknown;
  let msg = `${r.status}`;
  try {
    body = await r.json();
    const e = body as { message?: unknown; code?: unknown } | null;
    if (e && typeof e === "object") msg = String(e.message || e.code || msg);
  } catch {}
  throw new ApiError(r.status, msg, body);
}

/** GETs a path; an answer other than 2xx throws an ApiError. init: as for one fetched ahead, its low
 *  priority or its signal. */
export async function get<T>(url: string, init?: RequestInit): Promise<T> {
  const r = await request(url, { cache: "no-store", ...init });
  if (!r.ok) return fail(r);
  return (await r.json()) as T;
}

/** Sends a write. Its JSON body, if any; the answer's JSON. A network error throws a TypeError, a
 *  refusal an ApiError. */
export async function write<T>(method: string, url: string, body?: unknown, init: RequestInit = {}): Promise<T> {
  posting.count++;
  try {
    const json = body !== undefined && !(body instanceof FormData) && !(body instanceof Blob);
    const r = await request(url, {
      method,
      ...init,
      headers: { ...(json ? { "content-type": "application/json" } : {}), ...(init.headers as Record<string, string>) },
      body: body === undefined ? undefined : json ? JSON.stringify(body) : (body as BodyInit),
    });
    if (!r.ok) return fail(r);
    const text = await r.text();
    return (text ? JSON.parse(text) : {}) as T;
  } finally {
    posting.count--;
  }
}

/** A write that may go again as it was: on a network error or a 502/503 (the daemon restarting),
 *  up to three times a second apart. Only for writes that do the same twice (pin, mode, settings). */
export async function writeAgain<T>(method: string, url: string, body?: unknown): Promise<T> {
  for (let tries = 1; ; tries++) {
    try {
      return await write<T>(method, url, body);
    } catch (e) {
      const again = e instanceof TypeError || (e instanceof ApiError && (e.status === 502 || e.status === 503));
      if (!again || tries === 3) throw e;
      await new Promise((r) => setTimeout(r, 1000));
    }
  }
}

/** How long a send waits for its answer: past the daemon's own minute for one (an agent started at
 *  another machine), so only a link gone dead runs it out. */
const SEND_WAIT = 65_000;
/** A request that ran out of time (AbortSignal.timeout). */
export const noAnswer = (e: unknown) => e instanceof DOMException && e.name === "TimeoutError";

/** A send may have reached the server. A retry must keep its input ID. */
export const lostSendReply = (e: unknown) => e instanceof TypeError || noAnswer(e) || (e instanceof ApiError && (e.status === 502 || e.status === 503));

const enc = encodeURIComponent;
const noChannelWork = new Set<string>();

/** Clears cached /work 404 markers after a node reconnects so upgraded peers resume batching. */
export function clearNoChannelWork(node?: string) {
  if (!node) {
    noChannelWork.clear();
    return;
  }
  for (const k of noChannelWork) {
    if (k.endsWith(`:${node}`)) noChannelWork.delete(k);
  }
}

/** Text as a Satori message's content: its markup characters escaped (protocol/elements.md). */
export const escapeSatori = (t: string) => t.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");

let whoAsked: Promise<void> | undefined;
/** Satori's standard methods need the login: from /me, once. */
function whoKnown(): Promise<void> {
  if (who.platform) return Promise.resolve();
  // One that failed is asked again by the next call: kept, a page loaded as the daemon restarted
  // could send and read nothing till it was loaded again.
  return (whoAsked ??= get<Me>("/v1/internal/me").then(
    (m) => knowMe(m),
    (e) => {
      whoAsked = undefined;
      throw e;
    },
  ));
}
const S = (id: string) => `/v1/internal/sessions/${enc(id)}`;

/** A node's channel's members (docs/node.md "目标"): Satori's guild.member.list of it, every page,
 *  each a member by its user's ID as the server gives it ("<node>/<login>", "<node>/agent:…", this
 *  one's own logins as they are here), its node said; none a session of this Iridium's. What wakes
 *  each agent beside, whether the one looking is of its people, and the apps and logins among
 *  its people, as the node has them (GET …/members done there, its senders as here:
 *  docs/link.md "谁"); an older node that does not answer it, none. */
/** Raw non-agent channel_members entries ("*", "<node>/<bot>/*", …) from a server ChannelMembers response. */
export const rawPeople = (ms?: readonly { member: string; session?: string }[]) => (ms ?? []).filter((m) => !m.session && !isAgent(m.member)).map((m) => m.member);

/** Raw non-agent channel_members entries ("*", "<node>/<bot>/*", …) fetched from a far channel's
 *  node, kept beside farMembers' merged ChannelMembers without adding extra fields to the object. */
const farPeople = new WeakMap<ChannelMembers, string[]>();
export const farPeopleOf = (m?: ChannelMembers) => (m ? farPeople.get(m) : undefined);
export const setFarPeople = (m: ChannelMembers, people: string[]) => (farPeople.set(m, people), m);

async function farMembers(id: string): Promise<ChannelMembers> {
  const there = get<ChannelMembers>(`/v1/internal/channels/${enc(id)}/members`).catch(() => undefined);
  const raw: ChannelMembers["members"] = [];
  let next: string | undefined;
  do {
    const l = await sat<{ data?: { user?: SatoriUser; nick?: string; avatar?: string }[]; next?: string }>("guild.member.list", { ...(next ? { next } : {}), _data: { channel_id: id } });
    for (const m of l.data ?? []) {
      const u = m.user;
      if (!u?.id) continue;
      const avatar = m.avatar || u.avatar;
      raw.push({ member: u.id, name: m.nick || u.nick || u.name || u._data?.runs || u.id, ...(m.nick ? { nick: m.nick } : {}), ...(avatar ? { avatar } : {}), ...(u._data?.node ? { node: u._data.node } : {}), ...(u._data?.agent ? { agent: u._data.agent as Agent } : {}) });
    }
    next = l.next || undefined;
  } while (next);
  const full = await there;
  const keep = full?.logins ? new Set([...full.members.map((m) => m.member), ...full.logins.map((l) => l.member)]) : undefined;
  const members = keep ? raw.filter((m) => keep.has(m.member)) : raw;
  for (const m of members) {
    const x = full?.members.find((y) => y.member === m.member);
    // The member ID routes the record. The session can run on a different node.
    if (x && isAgent(m.member)) {
      if (x.node) m.node = x.node;
      if (x.agentName) m.agentName = x.agentName;
    }
    if (x?.color) m.color = x.color;
    if (x?.on?.length) m.on = x.on;
    if (x?.approvers?.length) m.approvers = x.approvers;
    if (x?.ownership) m.ownership = x.ownership;
    // An agent that has chosen no name: what its node shows it as (its model's), else what it runs as.
    if (!m.nick && x?.shown && isAgent(m.member)) m.name = x.shown;
  }
  // The one looking: its login's ID whole (Me.id), the same there; an app with no login, all of
  // its logins ("<app>/*").
  const me = meID || (who.user && who.user === who.platform ? `${who.platform}/*` : "");
  const out: ChannelMembers = { channel: id, members, joined: full?.joined ?? true, ...(me ? { me } : {}), apps: full?.apps ?? [], logins: full?.logins ?? [], ...(full?.bots ? { bots: full.bots } : {}) };
  if (full) farPeople.set(out, rawPeople(full.members));
  return out;
}

/** A Satori method (docs/satori.md), as the page's login: POST /v1/<method>. */
export async function sat<T>(method: string, body: unknown = {}, again = false): Promise<T> {
  await whoKnown();
  return again ? writeAgain<T>("POST", `/v1/${method}`, body) : write<T>("POST", `/v1/${method}`, body);
}

/** A folder's channel (docs/satori.md): folder:<its path as grouped>. */
export const folderChannel = (path: string) => `folder:${path}`;

/** p as channel.update takes it for channel id: the name in data, the rest Iridium's own in
 *  _data. */
function channelPatch(id: string, p: SessionPatch) {
  const { name, detach: _d, byAgent: _b, ...rest } = p;
  return { channel_id: id, ...(name !== undefined ? { data: { name } } : {}), ...(Object.keys(rest).length ? { _data: rest } : {}) };
}

/** p as PATCH internal/sessions/{id} takes it: its fields alone. */
function sessionPatch(p: SessionPatch): SessionPatch {
  const { name, cwd, pinned, archived, workspace, color, order, detach } = p;
  return Object.fromEntries(Object.entries({ name, cwd, pinned, archived, workspace, color, order, detach }).filter(([, v]) => v !== undefined)) as SessionPatch;
}

/** A session's first screen (GET …/first, docs/api.md): its state, its record's newest page and
 *  its channel's members; with another agent in the channel, how far each has read, the log as
 *  far back as the record's page, the others' states, and the work under their words (where in
 *  whose record, the blocks there). A part the server could not give is absent. */
export type First = { session: SessionState; page?: MessagePage; members?: ChannelMembers; reads?: ChannelReads; log?: ChannelPage; sessions?: Record<string, SessionState>; work?: { session: string; block?: string; from?: number; to?: number; brief?: boolean; blocks: Block[] }[] };
type RawPage<T> = { data: T[]; _data?: { start: number; end: number; more: boolean } };

/** This Iridium's own name known (places.ts ownNode), read from the apps the first time it is not:
 *  the host's places are written by it. */
async function knowOwnNode(): Promise<void> {
  if (!ownNode()) knowApps(await get<Apps>("/v1/internal/apps"));
}

const later = new Map<string, ReturnType<typeof setTimeout>>();
/** A change made at server node: no stream tells of a linked one's, so what is shown of it is asked
 *  again (what differs alone is drawn again). */
function changed<T>(node: string, v: T): T {
  if (!node) return v;
  clearTimeout(later.get(node));
  later.set(node, setTimeout(() => void clientAt(node).invalidateQueries({ refetchType: "active" }), 150));
  return v;
}

/** The routes above as asked of server node ("" this one). */
const askOf = (node: string) => {
  const url = (u: string) => atURL(u, node);
  return {
    request: (u: string, init?: RequestInit) => request(url(u), init),
    get: <T>(u: string, init?: RequestInit) => get<T>(url(u), init),
    write: async <T>(method: string, u: string, body?: unknown, init?: RequestInit) => changed(node, await write<T>(method, url(u), body, init)),
    writeAgain: async <T>(method: string, u: string, body?: unknown) => changed(node, await writeAgain<T>(method, url(u), body)),
    sat: <T>(method: string, body?: unknown, again?: boolean) => (url(`/v1/${method}`), sat<T>(method, body, again)),
    /** Where a login of its people is: its app is that node (Me.node; docs/node.md "身份"). */
    personAt: (login: string) => `/v1/internal/apps/${enc(node || selfNode())}/logins/${enc(login)}`,
  };
};

/** What the page asks of server node: each route of it, by one name, whichever the server. */
function makeApi(node: string) {
  const { request, get, write, writeAgain, sat, personAt } = askOf(node);
  const self = {
  node,
  /** A route with no name here (the storage's, the programs'), asked of it. */
  get,
  write,
  // --- served (docs/api.md) ---
  session: (id: string, init?: RequestInit) => get<SessionState>(S(id), init),
  /** record: true asks for the session's raw transcript alone (TranscriptView). */
  first: async (id: string, q: { record?: boolean } = {}, init?: RequestInit): Promise<First> => {
    const args = q.record ? "?record=1" : "";
    const f = await get<{ session: SessionState; page?: RawPage<SatoriMessage>; members?: ChannelMembers; reads?: ChannelReads; log?: RawPage<ChannelMessage>; sessions?: Record<string, SessionState>; work?: { session: string; block?: string; from?: number; to?: number; brief?: boolean; blocks?: Block[]; data?: SatoriMessage[] }[] }>(`${S(id)}/first${args}`, init);
    const at = (p: RawPage<unknown>) => ({ start: p._data?.start ?? 0, end: p._data?.end ?? 0, more: p._data?.more ?? false });
    if (f.page) for (const fn of seenBlocks) fn(id, f.page.data);
    if (f.log) for (const fn of seenLog) fn(id, f.log.data);
    return {
      session: f.session,
      ...(f.page ? { page: { blocks: f.page.data.map(blockOf), ...at(f.page) } } : {}),
      ...(f.members ? { members: f.members } : {}),
      ...(f.reads ? { reads: f.reads } : {}),
      ...(f.log ? { log: { data: f.log.data, ...at(f.log) } } : {}),
      ...(f.sessions ? { sessions: f.sessions } : {}),
      ...(f.work ? { work: f.work.map(({ data, blocks, ...w }) => ({ ...w, blocks: blocks ?? (data ?? []).map(blockOf) })) } : {}),
    };
  },
  /** A page of session id's transcript: the newest, the one before line before, or what came after
   *  line after. internal/block.list (docs/satori.md "记录"), a message per block; _data says
   *  where the page is. */
  messages: async (id: string, q: { before?: number; after?: number; brief?: boolean } = {}, init?: RequestInit): Promise<MessagePage> => {
    await whoKnown();
    const next = q.before ?? q.after;
    const r = await request("/v1/internal/block.list", {
      method: "POST",
      cache: "no-store",
      ...init,
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ channel_id: id, ...(next !== undefined && { next: String(next), direction: q.after !== undefined ? "after" : "before" }), ...(q.brief && { _data: { brief: true } }) }),
    });
    if (!r.ok) return fail(r);
    const p = (await r.json()) as { data: SatoriMessage[]; _data?: Partial<MessagePage> };
    if (p._data?.brief) return { blocks: p._data.blocks ?? [], brief: true, start: p._data.start ?? 0, end: p._data.end ?? 0, more: !!p._data.more };
    for (const fn of seenBlocks) fn(id, p.data);
    return { blocks: p.data.map(blockOf), start: p._data?.start ?? 0, end: p._data?.end ?? 0, more: p._data?.more ?? false };
  },
  /** A page of channel id's log, what was said there (Satori's message.list): the newest, the one
   *  before number before, what came after number after, or that around number around (it and
   *  those before it, it and those after). */
  channelMessages: async (id: string, q: { before?: number; after?: number; around?: number; limit?: number } = {}): Promise<ChannelPage> => {
    await whoKnown();
    const next = q.before ?? q.after ?? q.around;
    const r = await request("/v1/message.list", {
      method: "POST",
      cache: "no-store",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ channel_id: id, ...(q.limit ? { limit: q.limit } : {}), ...(next !== undefined && { next: String(next), direction: q.around !== undefined ? "around" : q.after !== undefined ? "after" : "before" }) }),
    });
    if (!r.ok) return fail(r);
    const p = (await r.json()) as { data: ChannelMessage[]; next?: string; _data?: { start: number; end: number; more: boolean } };
    for (const fn of seenLog) fn(id, p.data);
    const later = (q.after !== undefined || q.around !== undefined) && !!p.next;
    return { data: p.data, start: p._data?.start ?? 0, end: p._data?.end ?? 0, more: p._data?.more ?? false, ...(later ? { later } : {}) };
  },
  /** The newest of channel id's messages ask leaves, before number before; with none, how many there
   *  are in all. An Iridium from before these filters says no count: what it gave is the log whole. */
  channelRecords: async (id: string, ask: LogAsk, q: { before?: number; limit: number; signal?: AbortSignal }): Promise<ChannelPage & { count?: number }> => {
    await whoKnown();
    const r = await request("/v1/message.list", {
      method: "POST",
      cache: "no-store",
      headers: { "content-type": "application/json" },
      ...(q.signal ? { signal: q.signal } : {}),
      body: JSON.stringify({ channel_id: id, limit: q.limit, ...(q.before !== undefined ? { next: String(q.before), direction: "before" } : {}), _data: { ...ask, brief: true, ...(q.before === undefined ? { count: true } : {}) } }),
    });
    if (!r.ok) return fail(r);
    const p = (await r.json()) as { data: ChannelMessage[]; _data?: { start: number; end: number; more: boolean; count?: number } };
    if (!p._data || (q.before === undefined && p._data.count === undefined)) throw new ApiError(422, "peer_old", { code: "peer_old" });
    for (const fn of seenLog) fn(id, p.data);
    return { data: p.data, start: p._data.start, end: p._data.end, more: p._data.more, ...(p._data.count !== undefined ? { count: p._data.count } : {}) };
  },
  /** Message n marked by the one looking (书签), or the mark taken off. */
  mark: (id: string, n: number, on: boolean) => write<object>(on ? "PUT" : "DELETE", `/v1/internal/channels/${enc(id)}/marks/${n}`),
  /** Brief work step spans for a page of channel id's messages; null if the peer lacks /work (404). */
  channelWork: async (id: string, q: { before?: number; after?: number; limit?: number; ask?: LogAsk } = {}, init?: RequestInit): Promise<NonNullable<First["work"]> | null> => {
    const wk = `${node}:${farNode(id) ?? ""}`;
    if (noChannelWork.has(wk)) return null;
    const qs = new URLSearchParams();
    if (q.before !== undefined) qs.set("before", String(q.before));
    if (q.after !== undefined) qs.set("after", String(q.after));
    if (q.limit !== undefined && q.limit > 0) qs.set("limit", String(q.limit));
    for (const [k, v] of Object.entries(q.ask ?? {})) for (const x of [v].flat()) qs.append(k, x);
    const tail = qs.toString();
    const timeout = AbortSignal.timeout(10_000);
    const signal = init?.signal ? AbortSignal.any([init.signal, timeout]) : timeout;
    try {
      const r = await get<{ work?: { session: string; block?: string; from?: number; to?: number; brief?: boolean; blocks?: Block[]; data?: SatoriMessage[] }[] }>(`/v1/internal/channels/${enc(id)}/work${tail ? `?${tail}` : ""}`, { ...init, signal });
      return (r.work ?? []).map(({ data, blocks, ...w }) => ({ ...w, blocks: blocks ?? (data ?? []).map(blockOf) }));
    } catch (e) {
      if (missing(e)) {
        noChannelWork.add(wk);
        return null;
      }
      throw e;
    }
  },

  // --- a channel's members (docs/channels.md) ---
  // A node's channel (docs/node.md "目标"): Satori's guild.member.list, which goes to the node.
  members: (id: string) => (isFar(id) ? farMembers(id) : get<ChannelMembers>(`/v1/internal/channels/${enc(id)}/members`)),
  addMember: (id: string, m: NewMember) => write<ChannelMembers>("POST", `/v1/internal/channels/${enc(id)}/members`, m, { signal: AbortSignal.timeout(SEND_WAIT) }),
  patchMember: (id: string, member: string, p: MemberPatch) => write<ChannelMembers>("PATCH", `/v1/internal/channels/${enc(id)}/members/${enc(member)}`, p),
  /** archive: its session archived in the same step (the list never has it out and not yet archived). */
  /** An agent the channel took out and archived, back: out of the archive, in the channel again. */
  restoreMember: (id: string, member: string) => write<ChannelMembers>("POST", `/v1/internal/channels/${enc(id)}/archived/${enc(member)}`),
  removeMember: (id: string, member: string, archive = false, expectedRev?: number) => write<ChannelMembers>("DELETE", `/v1/internal/channels/${enc(id)}/members/${enc(member)}${archive ? `?archive=1${expectedRev ? `&expectedRev=${expectedRev}` : ""}` : ""}`),
  // --- the scripts of a channel's IR (docs/channels.md "脚本") ---
  scripts: (id: string) => get<Script[]>(`/v1/internal/channels/${enc(id)}/scripts`),
  addScript: (id: string, x: NewScript) => write<Script>("POST", `/v1/internal/channels/${enc(id)}/scripts`, x),
  patchScript: (id: string, name: string, p: ScriptPatch) => write<Script>("PATCH", `/v1/internal/channels/${enc(id)}/scripts/${enc(name)}`, p),
  removeScript: (id: string, name: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/channels/${enc(id)}/scripts/${enc(name)}`),
  /** Its latest runs, the newest first. */
  scriptRuns: (id: string, name: string) => get<ScriptRun[]>(`/v1/internal/channels/${enc(id)}/scripts/${enc(name)}/runs`),
  /** Runs it now, by hand, and waits for it (a minute at most). */
  runScript: (id: string, name: string, text?: string) => write<ScriptRun>("POST", `/v1/internal/channels/${enc(id)}/scripts/${enc(name)}/run`, text ? { text } : {}, { signal: AbortSignal.timeout(SEND_WAIT) }),
  templates: (node?: string, channel?:string) => {
    const q = new URLSearchParams();
    if (node) q.set("node",node);
    if (channel) q.set("channel",channel);
    return get<Template[]>(`/v1/internal/templates${q.size ? "?" + q : ""}`);
  },
  newTemplate: (body:NewTemplate,node?:string) => write<Template>("POST", `/v1/internal/templates${node ? `?node=${enc(node)}` : ""}`, body),
  patchTemplate: (id:string,body:TemplatePatch,node?:string) => write<Template>("PATCH", `/v1/internal/templates/${enc(id)}${node ? `?node=${enc(node)}` : ""}`,body),
  deleteTemplate: (id:string,node?:string) => write<{ok:boolean}>("DELETE", `/v1/internal/templates/${enc(id)}${node ? `?node=${enc(node)}` : ""}`),
  appearances: (node?: string, channel?:string) => {
    const q = new URLSearchParams();
    if (node) q.set("node",node);
    if (channel) q.set("channel",channel);
    return get<Appearance[]>(`/v1/internal/appearances${q.size ? "?" + q : ""}`);
  },
  newAppearance: (body:NewAppearance,node?:string) => write<Appearance>("POST", `/v1/internal/appearances${node ? `?node=${enc(node)}` : ""}`, body),
  patchAppearance: (id:string,body:AppearancePatch,node?:string) => write<Appearance>("PATCH", `/v1/internal/appearances/${enc(id)}${node ? `?node=${enc(node)}` : ""}`,body),
  deleteAppearance: (id:string,node?:string) => write<{ok:boolean}>("DELETE", `/v1/internal/appearances/${enc(id)}${node ? `?node=${enc(node)}` : ""}`),
  /** When the caller last started each linked node's agent kind ("<node>/<agent>" -> ms).
   *  channel: another node's channel ("<node>/<ch>"): as that node keeps them. */
  farKindsUsed: (channel?: string) => get<Record<string, number>>(`/v1/internal/model-uses?used=kinds${channel ? `&channel=${enc(channel)}` : ""}`),
  /** Recent model launches (local and linked nodes) with exact model/effort/preset/attach/cards/avatar.
   *  channel: another node's channel ("<node>/<ch>"): as that node keeps them.
   *  scope: "me" (default, caller only) or "all" (merged across users within caller's access). */
  recentKindsUsed: (channel?: string, scope?: "me" | "all") => {
    const q = new URLSearchParams({ used: "recent" });
    if (channel) q.set("channel", channel);
    if (scope === "all") q.set("scope", "all");
    return get<KindUse[]>(`/v1/internal/model-uses?${q.toString()}`);
  },
  /** Hide a recent launch configuration from the caller's history and empty-channel hand. */
  deleteKindUse: (p: { channel?: string; node?: string; agent?: Agent; model?: string; template?: string; templateNode?: string; appearance?: string; appearanceNode?: string }) => {
    const q = new URLSearchParams();
    if (p.channel) q.set("channel", p.channel);
    if (p.node) q.set("node", p.node);
    if (p.agent) q.set("agent", p.agent);
    if (p.model) q.set("model", p.model);
    if (p.template) q.set("template", p.template);
    if (p.templateNode) q.set("templateNode", p.templateNode);
    if (p.appearance) q.set("appearance", p.appearance);
    if (p.appearanceNode) q.set("appearanceNode", p.appearanceNode);
    return write<{ ok: boolean }>("DELETE", `/v1/internal/model-uses?${q.toString()}`);
  },
  putModelAvatar: (agent: Agent, model: string, avatar: string, node?: string) =>
    write<{ ok: boolean }>("PUT", `/v1/internal/agents/${enc(agent)}/avatar?model=${enc(model)}${node ? `&node=${enc(node)}` : ""}`, { avatar }),
  deleteModelAvatar: (agent: Agent, model: string, node?: string) =>
    write<{ ok: boolean }>("DELETE", `/v1/internal/agents/${enc(agent)}/avatar?model=${enc(model)}${node ? `&node=${enc(node)}` : ""}`),
  /** The personas the agents' hosts give, to take as a persona (docs/exec.md agent.personas). */
  personas: () => get<HostPersona[]>("/v1/internal/personas"),
  // --- cards (docs/channels.md "资料"): a member's, a channel's, the one looking's own ---
  /** who: an ID whole (who.ts): an agent's "<node>/agent:<session>", a person's "<node>/<login>", an app's, its ID (bare; lib.ts userOf). */
  memberCard: (who: string) => get<MemberCard>(`/v1/internal/members/${enc(who)}`),
  /** An agent's card changed; channel: where it is said. */
  patchMemberCard: (who: string, p: Omit<ProfilePatch, "name">, channel?: string) => write<Card>("PATCH", `/v1/internal/members/${enc(who)}${channel ? `?channel=${enc(channel)}` : ""}`, p),
  channelProfile: (id: string) => get<Card>(`/v1/internal/channels/${enc(id)}/profile`),
  patchChannel: (id: string, p: ChannelPatch) => write<Card>("PATCH", `/v1/internal/channels/${enc(id)}`, p),
  self: () => get<Self>("/v1/internal/self"),
  // --- appearance packs (docs/packs.md); the packs and who has which on are the carried "packs" ---
  packs: () => get<PackList>("/v1/internal/packs"),
  importPack: (id: string, zip: Blob) => write<PackImport>("PUT", "/v1/internal/packs/" + enc(id), zip),
  deletePack: (id: string) => write<{ ok: boolean }>("DELETE", "/v1/internal/packs/" + enc(id)),
  showPacks: () => write<{ ok: boolean }>("POST", "/v1/internal/packs/folder"),
  /** One's own packs, the topmost first. */
  wearPacks: (packs: string[]) => write<object>("PATCH", "/v1/internal/self", { packs } satisfies ProfilePatch),
  /** The channels this login favoured, in its order; put: the whole list. */
  favorites: () => get<Favorites>("/v1/internal/favorites"),
  putFavorites: (channels: string[]) => write<Favorites>("PUT", "/v1/internal/favorites", { channels }),
  patchFavorites: (p: FavoritesPatch) => write<Favorites>("PATCH", "/v1/internal/favorites", p),
  /** How far each member has read the channel; read: this login has read it up to message seq. */
  // A node's channel: none told here (how far each has read is the node's).
  reads: (id: string) => (isFar(id) ? Promise.resolve<ChannelReads>({ channel: id, end: 0, readers: [] }) : get<ChannelReads>(`/v1/internal/channels/${enc(id)}/reads`)),
  channelTimeline: (id: string, init?: RequestInit) => get<ChannelTimeline>(`/v1/internal/channels/${enc(id)}/timeline?tz=${new Date().getTimezoneOffset()}`, init),
  read: (id: string, seq: number) => write<ChannelReads>("POST", `/v1/internal/channels/${enc(id)}/read`, { seq }),
  /** 全部已读: every channel the caller sees read to its end (POST /v1/internal/reads). */
  readAll: () => write<ReadsDone>("POST", "/v1/internal/reads", {}),
  /** Go on where agents passing message seq on were paused (已暂停): the count begins anew. */
  goOn: (id: string, seq: number) => write<{ ok: boolean }>("POST", `/v1/internal/channels/${enc(id)}/continue`, { seq }),
  /** One more of the channel's people, by its whole ID. */
  addPerson: (id: string, who: string) => write<ChannelMembers>("PUT", `/v1/internal/channels/${enc(id)}/people/${enc(who)}`),
  setPeople: (id: string, people: string[]) => write<ChannelMembers>("PUT", `/v1/internal/channels/${enc(id)}/people`, { people }),
  /** What the channel gave session id's agent, the newest first. */
  injections: (id: string) => get<Injection[]>(`${S(id)}/injections`),
  /** What a new agent of a kind may start with (channel: asked by one who sees that channel).
   *  probe: on intent (one about to be added), the agent is asked if nothing is known; else only
   *  what is known. node: another Iridium's (agent: the login it shares), asked of it. */
  agentChoices: (agent: string, at: { channel?: string; node?: string }, probe?: boolean) =>
    get<AgentChoices>(`/v1/internal/agents/${encodeURIComponent(agent)}/choices?${new URLSearchParams([...(Object.entries(at).filter(([, v]) => v) as [string, string][]), ...(probe ? [["probe", "1"] as [string, string]] : [])])}`),
  /** The block at this position. A clipped tool's whole input comes back
   *  as its text. A paired result may still need its own block.get. */
  block: async (id: string, at: string): Promise<Block> => {
    const b = blockOf(await sat<SatoriMessage>("internal/block.get", { channel_id: id, message_id: at }));
    if (b.kind === "tool" && b.length && b.text) b.input = b.text;
    return b;
  },
  /** A channel made (with an agent started in it, or members): Satori's channel.create, its group
   *  guild_id, its name data.name, its agent's launcher data.parent_id. */
  create: async (s: NewSession & { name?: string }): Promise<{ id: string }> => {
    const { workspace, caller, name, ...start } = s;
    const data = { ...(caller ? { parent_id: caller } : {}), ...(name ? { name } : {}) };
    const ch = await sat<{ id: string }>("channel.create", { ...(workspace ? { guild_id: String(workspace) } : {}), ...(Object.keys(data).length ? { data } : {}), _data: start });
    return { id: ch.id };
  },
  /** A command (/compact) to one agent of channel ch, member its member ("<node>/agent:<session>"):
   *  "@nick /compact" said there, its alone (docs/channels.md "叫起谁"). */
  command: (ch: string, member: string, command: string, input?: string, choice?: number): Promise<SendReply> =>
    self.send(ch, command, undefined, input, undefined, `<at id="${escapeSatori(member)}"/> ${escapeSatori(command)}`, undefined, choice),
  /** Takes back what was said in channel ch while it waits for its agents (Satori's message.delete):
   *  a message by its number (recalled for everyone), a command by the id its send gave. */
  takeBack: (ch: string, id: string) => sat<object>("message.delete", { channel_id: ch, message_id: id }),
  /** A message: it joins a running turn (queued in the reply: a command).
   *  attachments: upload refs. input: its id, chosen here (a UUID): the transcript's block has it
   *  as it comes, before the answer; lost on the way, the send goes again under it, never twice.
   *  content: the words as Satori's elements already (a forward pasted in them, chat/fwdclip.ts
   *  sendForm), in place of text escaped.
   *  members: agents brought into the channel before the words are said (docs/satori.md
   *  "_data.members"; the empty channel's cards, chat/channel/hand.tsx). */
  send: async (id: string, text: string, attachments?: string[], input?: string, quote?: number, content?: string, members?: NewMember[], choice?: number): Promise<SendReply> => {
    // Satori's message.create (docs/satori.md), as every app sends; Iridium's _data says which uploads go
    // with it, and answers what the send did.
    await whoKnown();
    const body = {
      channel_id: id,
      content: (choice ? `<choice of="${choice}"/>` : quote ? `<quote id="${quote}"/>` : "") + (content ?? escapeSatori(text)),
      _data: { ...(attachments?.length ? { attachments } : {}), ...(input ? { id: input } : {}), ...(choice ? { choice } : {}), ...(members?.length ? { members: { agents: members } } : {}) },
    };
    for (let tries = 1; ; tries++) {
      try {
        const sent = await write<{ _data?: SendReply }[]>("POST", "/v1/message.create", body, { signal: AbortSignal.timeout(SEND_WAIT) });
        return sent[0]?._data ?? { input: input ?? "" };
      } catch (e) {
        if (!input || !lostSendReply(e) || tries === 3) throw e;
        await new Promise((r) => setTimeout(r, 1000));
      }
    }
  },
  interrupt: (id: string) => write<{ ok: boolean }>("POST", `${S(id)}/interrupt`),
  /** Look at once whether the folder of a session or channel is there (docs/channels.md "路径不存在"). */
  recheck: (id: string) => write<{ gone: boolean }>("POST", `${S(id)}/recheck`),
  stop: (id: string) => write<{ ok: boolean }>("POST", `${S(id)}/stop`),
  /** Revokes only the caller's own permission from the running turn without stopping it. */
  revokeTurnPermission: (id: string) => write<{ ok: boolean; changed: boolean; turnHolders: TurnHolder[]; turnRevoked: boolean }>("DELETE", `${S(id)}/turn/permission`),
  /** Stops one background task of the session's agent alone (Task.stop). */
  stopTask: (id: string, task: string) => write<{ ok: boolean }>("POST", `${S(id)}/tasks/${enc(task)}/stop`),
  /** A command line at the session's machine, in cwd ("": its folder) (docs/api.md "命令"). */
  shell: (id: string, line: string, cwd?: string) => write<ShellStarted>("POST", `${S(id)}/shell`, { line, ...(cwd ? { cwd } : {}) } satisfies ShellRun),
  shellRead: (run: string, from: number) => get<ShellOutput>(`/v1/internal/shell/${enc(run)}?from=${from}`),
  shellStop: (run: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/shell/${enc(run)}`),
  /** The terminals at the computers this login may run command lines at (docs/term.md). */
  terms: () => get<Term[]>("/v1/internal/terms"),
  /** A shell opened at a computer ("": Iridium's own), for the terminal's window. Optional channel
   *  lets the target node resolve that channel's bound group folder on its own side (kumo #266). */
  termNew: (p: NewTerm, channel?: string) => write<Term>("POST", `/v1/internal/terms${channel ? `?channel=${enc(channel)}` : ""}`, p),
  /** A terminal's program ended. */
  termStop: (id: string) => write<TermScreen>("DELETE", `/v1/internal/terms/${enc(id)}`),
  /** A terminal shown to people or not (a tab in the window; docs/term.md): unpinned as its tab is closed. */
  termPin: (id: string, pin: boolean) => write<Term>("POST", `/v1/internal/terms/${enc(id)}/pin`, { pin } satisfies TermPin),
  /** One of session id's asks answered by its card (docs/api.md "卡片"): an option, a choice per question, own words. */
  /** id: a node's channel ("<node>/<id>"), where it is one of its agents' (answered there: docs/link.md "谁"). */
  answer: (id: string, a: CardAnswer) => sat<object>("internal/button", { id: a.card, option: a.option, choices: a.choices, words: a.words, message: a.message, ...(isFar(id) ? { channel_id: id } : {}) }),
  /** A button attached to a session's page pressed (its id "att:<session>:<from>:<id>"). */
  /** channel: a node's channel ("<node>/<id>"; id then as there): pressed there. */
  button: (id: string, channel?: string) => sat<object>("internal/button", { id, ...(channel && isFar(channel) ? { channel_id: channel } : {}) }),
  /** Satori's meta (advanced/meta.md): the page asks it only for its status, a 401 taking it to the login. */
  meta: () => request("/v1/meta", { method: "POST" }),
  /** channel: another Iridium's ("<node>/<id>"): the kinds it has, to add one there. */
  managedAgents: () => get<ManagedAgent[]>("/v1/internal/agents/managed"),
  archiveAgents: (sessions: string[], archived: boolean) => write<{ ok: boolean; channels?: string[] }>("POST", "/v1/internal/agents/archive", { sessions, archived } satisfies ArchiveAgents),
  archiveChannels: (channels: string[], archived: boolean) => write<{ ok: boolean }>("POST", "/v1/internal/channels/archive", { channels, archived } satisfies ArchiveChannels),
  agents: (channel?: string) => get<AgentInfo[]>(`/v1/internal/agents${channel ? `?channel=${enc(channel)}` : ""}`),
  /** What each release changed, built in (docs/changelog.md), the latest first. */
  changelog: () => get<Release[]>("/v1/internal/changelog"),
  /** GET /v1/internal/home: the home page's sums, every caller's (a guest's too). */
  home: () => get<Home>(`/v1/internal/home?offset=${-new Date().getTimezoneOffset() * 60 || 0}`),

  // --- workspaces, folders, the session overlay ---
  /** GET /v1/internal/guilds: the folder groups as the stream carries them. */
  guilds: () => get<Guilds>("/v1/internal/guilds"),
  /** This Iridium's folder groups: Satori's guild.list, each guild's own in its _data (Loose has none). */
  workspaces: async (): Promise<Workspace[]> => {
    if (node) return (await get<Guilds>("/v1/internal/guilds")).guilds;
    await whoKnown();
    const out: Workspace[] = [];
    let next: string | undefined;
    do {
      const r = await request("/v1/guild.list", { method: "POST", cache: "no-store", headers: { "content-type": "application/json" }, body: JSON.stringify(next ? { next } : {}) });
      if (!r.ok) return fail(r);
      const l = (await r.json()) as { data: { _data?: Workspace }[]; next?: string };
      // A node's (_data.node, docs/node.md "目标") are not this one's groups: noderows.ts has them.
      for (const g of l.data) if (g._data && !g._data.node) out.push(g._data);
      next = l.next;
    } while (next);
    return out;
  },
  /** A folder group renamed, moved among the groups (position, 0 first), or taken apart at its
   *  folder (split: its subfolders groups of their own). */
  /** A group another Iridium shares with this one (its ID there), shared no more: that one takes it
   *  out of its Link's share (docs/link.md "不接受此共享"). */
  declineGuild: (node: string, id: number) => write<{ ok: boolean }>("POST", `/v1/internal/nodes/${encodeURIComponent(node)}/guilds/${id}/decline`),
  deleteGuild: (id: number) => write<{ ok: boolean }>("DELETE", `/v1/internal/guilds/${id}`),
  patchGuild: (id: number, p: GuildPatch) => writeAgain<{ ok: boolean }>("PATCH", `/v1/internal/guilds/${id}`, p),
  actors: (node?: string) => get<ActorList>(node ? `/v1/internal/actors?node=${enc(node)}` : "/v1/internal/actors"),
  guildAvatar: (id: number, image: Blob | null) => write<{ ok: boolean }>(image ? "PUT" : "DELETE", "/v1/internal/guilds/" + id + "/avatar", image ?? undefined),
  setGuildOrder: (keys: string[]) => writeAgain<{ ok: boolean }>("PUT", "/v1/internal/guilds/order", { keys }),
  /** A folder group made by hand: its folder a place (api.place), there now; answers the group. */
  newGuild: (g: NewGuild) => write<Workspace>("POST", "/v1/internal/guilds", g),
  /** A folder marked: its colour tag ("" off), pinned, where it was dragged (reorder.ts): channel.update of its channel. */
  markFolder: (path: string, p: FolderPatch) => sat<object>("channel.update", { channel_id: folderChannel(path), _data: p }, true),
  /** machine: a computer (its ID; none: the host); its paths '/'-separated. Asked and answered as
   *  places ("/@ir/<computer>@<node>/<path>", docs/node.md "名字"); given back as paths there. */
  folders: async (path: string, machine?: string) => {
    await knowOwnNode();
    const f = await get<Folders>(`/v1/internal/folders?path=${enc(placeArg(machine, path))}`);
    return { ...f, path: placePath(f.path), ...(f.parent ? { parent: placePath(f.parent) } : {}) };
  },
  mkdir: async (f: NewFolder, machine?: string) => {
    await knowOwnNode();
    const r = await write<FolderReply>("POST", "/v1/internal/folders", { ...f, path: placeArg(machine, f.path) });
    return { path: placePath(r.path) };
  },
  /** Per-computer agent settings (sync new sessions toggle, host manual path fallback). */
  putAgentConfig: (agent: string, p: ComputerAgentConfig) => write<ComputerAgentState>("PUT", `/v1/internal/computers/local/${enc(agent)}/config`, p),
  /** On-demand search of unsynced sessions held by external host apps (DSH Desktop). */
  /** The words said in every channel the login sees (POST internal/recall, all: what an agent's
   *  recall finds): the latest first; before, the page after the last's key. A read: not one of
   *  the writes counted out (posting). */
  recall: async (q: string, limit: number, before = 0, signal?: AbortSignal): Promise<RecallHit[]> => {
    const r = await request("/v1/internal/recall", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ q, all: true, limit, ...(before ? { before } : {}) } satisfies Recall), signal });
    if (!r.ok) return fail(r);
    return (await r.json()) as RecallHit[];
  },
  searchExternal: (q: string, limit = 30, signal?: AbortSignal) => get<ExternalSession[]>(`/v1/internal/external/sessions?${new URLSearchParams({ q, limit: String(limit) })}`, { signal }),
  /** Adopt an unsynced external session into Iridium's list. */
  adoptExternal: (s: ExternalSession) => write<{ id: string; ok: boolean }>("POST", "/v1/internal/external/adopt", s),
  /** A channel renamed, archived, pinned, tagged, put or moved: Satori's channel.update. A
   *  session (channel false), its row: PATCH internal/sessions/{id}, out from under its launcher
   *  too. */
  patch: (id: string, p: SessionPatch, channel: boolean) => (channel ? sat<object>("channel.update", channelPatch(id, p), true) : writeAgain<object>("PATCH", S(id), sessionPatch(p))),

  // --- file browser ---
  /** One level of a folder at a computer; an empty path asks for the login's starting folder. */
  browseFiles: async (path: string, machine: string, signal: AbortSignal) => {
    await knowOwnNode();
    const l = await get<DirListing>(`/v1/internal/web/files?${new URLSearchParams({ path: placeArg(machine, path) })}`, { signal });
    return { ...l, path: placePath(l.path) };
  },
  /** A file's content URL for the file browser; v (mtime-size) busts the browser cache on rewrite. */
  browseFileURL: (path: string, machine: string, download = false, v?: string, preview?: "media" | "document") => {
    const q = new URLSearchParams({ path: placeArg(machine, path) });
    if (download) q.set("download", "1");
    else if (preview) q.set("preview", preview);
    if (v) q.set("v", v);
    return `/v1/internal/web/files/content?${q}`;
  },

  // --- files in messages, uploads ---
  // v: the file's version (its mtime): a file written again at its path is another address, not
  // the picture the browser has of it (the user, 2026-11-09: a shot redone showed the old one).
  // id: the session or channel whose messages' files are read there (a node's channel,
  // <node>/<ID>, with a file ref <node>/<id>: the server reads it through the link).
  fileURL: (id: string, ref: string, download = false, v?: number, preview?: "media" | "document") => {
    const q = [download ? "download" : preview ? `preview=${preview}` : "", v ? `v=${v}` : ""].filter(Boolean).join("&");
    return `${S(id)}/files/${enc(ref)}${q ? `?${q}` : ""}`;
  },
  thumbURL: (id: string, ref: string, size = 1024, v?: number) => `${S(id)}/files/${enc(ref)}/thumb?size=${size}${v ? `&v=${v}` : ""}`,
  /** Picture n of the tool result at (Result.images), as the model was given it; size: its longest
   *  side at most so many px. */
  imageURL: (id: string, at: string, n: number, size?: number) => `${S(id)}/image?at=${enc(at)}&n=${n}${size ? `&size=${size}` : ""}`,
  upload: (id: string, u: NewUpload) => write<Upload>("POST", `${S(id)}/uploads`, u),
  uploadAt: (up: string) => get<Upload>(`/v1/internal/uploads/${enc(up)}`),
  uploadChunk: (up: string, offset: number, chunk: Blob, signal?: AbortSignal) =>
    write<Upload>("PUT", `/v1/internal/uploads/${enc(up)}?offset=${offset}`, chunk, { headers: { "content-type": "application/octet-stream" }, signal }),
  uploadDone: (up: string, sha256: string) => write<Upload>("POST", `/v1/internal/uploads/${enc(up)}/complete`, { sha256 } satisfies CompleteUpload),
  uploadCancel: (up: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/uploads/${enc(up)}`),

  // --- the session's settings ---
  mode: (id: string, mode: string) => writeAgain<{ ok: boolean }>("PUT", `${S(id)}/mode`, { mode } satisfies SetMode),
  model: (id: string, model: string) => writeAgain<{ ok: boolean; modelWait?: string }>("PUT", `${S(id)}/model`, { model } satisfies SetModel),
  effort: (id: string, effort: string) => writeAgain<{ ok: boolean }>("PUT", `${S(id)}/effort`, { effort }),
  preset: (id: string, preset: string) => writeAgain<{ ok: boolean }>("PUT", `${S(id)}/preset`, { preset } satisfies SetPreset),
  presets: (id: string) => get<Presets>(`${S(id)}/presets`),
  rules: (id: string) => get<AllowRule[]>(`${S(id)}/rules`),
  clearRules: (id: string) => write<{ ok: boolean }>("DELETE", `${S(id)}/rules`),

  // --- settings, update ---
  settings: () => get<Settings>("/v1/internal/settings"),
  putSettings: (p: SettingsPatch) => writeAgain<Settings>("PUT", "/v1/internal/settings", p),
  setSync: (app: string, on: boolean) => write<Settings>("PUT", `/v1/internal/apps/${enc(app)}/sync`, { on } satisfies SyncSet),
  update: () => get<UpdateState>("/v1/internal/update"),
  publicState: () => get<PublicState>("/v1/internal/public"),
  setOwnName: (name: string) => write<OwnName>("PUT", "/v1/internal/name", { name } satisfies OwnName),
  publicSet: (b: SetPublic) => write<PublicState>("PUT", "/v1/internal/public", b),
  publicStart: (b: StartPublic) => write<PublicState>("POST", "/v1/internal/public/flow", b),
  publicAnswer: (b: PublicAnswer) => write<PublicState>("POST", "/v1/internal/public/flow/answer", b),
  publicRetry: () => write<PublicState>("POST", "/v1/internal/public/flow/retry"),
  publicOff: () => write<PublicState>("DELETE", "/v1/internal/public"),
  checkUpdate: () => write<UpdateState>("POST", "/v1/internal/update/check"),
  applyUpdate: (force = false) => write<UpdateState>("POST", "/v1/internal/update", force ? ({ force } satisfies ApplyUpdate) : undefined),

  // --- this terminal (GET /v1/internal/me), the gate's session, profile and logout ---
  me: () => get<Me>("/v1/internal/me"),
  gateSession: () => get<GateSession>("/_ir/api/session"),
  /** PUT /v1/internal/me/profile, or another app's or login's (internal/gate): multipart name, avatar, removeAvatar. */
  profile: (p: { name?: string; avatar?: Blob; removeAvatar?: boolean }, of?: string) => {
    const f = new FormData();
    if (p.name !== undefined) f.set("name", p.name);
    if (p.avatar) f.set("avatar", p.avatar, "avatar.png");
    if (p.removeAvatar) f.set("removeAvatar", "1");
    return write<Profile>("PUT", of ? `/v1/internal/apps/${enc(of)}/profile` : "/v1/internal/me/profile", f);
  },
  /** PUT or DELETE /v1/internal/face: this Iridium's own face, where it is one among others (the
   *  desktop app's list); inside, Iridium keeps its mark. */
  serverFace: (image: Blob | null) =>
    image ? write<object>("PUT", "/v1/internal/face", image) : write<object>("DELETE", "/v1/internal/face"),
  /** PUT /v1/internal/me/device, or another app's or login's: the device it runs on. */
  device: (device: SetDevice["device"], of?: string) => write<SetDevice>("PUT", of ? `/v1/internal/apps/${enc(of)}/device` : "/v1/internal/me/device", { device } satisfies SetDevice),
  logout: () => write<{ ok: boolean }>("POST", "/_ir/api/logout"),

  // --- the apps and their logins (docs/api.md "应用"), the confirmations agents ask for ---
  /** channel: another Iridium's channel ("<node>/<ch>"): that node's public apps & logins for its + panel. */
  apps: async (channel?: string) => {
    const a = await get<Apps>(`/v1/internal/apps${channel ? `?channel=${enc(channel)}` : ""}`);
    if (!channel && !node) knowApps(a);
    return a;
  },
  /** A path at computer (its ID; none: the host) as an argument is written (places.ts placeArg),
   *  this Iridium's own name known first. */
  place: async (computer: string | undefined, path: string) => (await knowOwnNode(), placeArg(computer, path)),
  invite: (name: string, grant: MachineGrant & { peers?: PeerGrant[] }) =>
    write<Invite>("POST", "/v1/internal/invites", { ...(name ? { name } : {}), ...grant } satisfies NewInvite),
  access: (machine: string) => get<MachineAccess>(`/v1/internal/machines/${enc(machine)}/access`),
  setAccess: (machine: string, who: string, grant: MachineGrant) =>
    write<MachineMember>("PUT", `/v1/internal/machines/${enc(machine)}/access/${enc(who)}`, grant),
  /** DELETE /v1/internal/computers/nodes/{node}: the caller's computers take its word no more. */
  dropComputerNode: (node: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/computers/nodes/${enc(node)}`),
  revokeAccess: (machine: string, who: string) =>
    write<{ ok: boolean }>("DELETE", `/v1/internal/machines/${enc(machine)}/access/${enc(who)}`),
  /** POST /v1/internal/binds: the caller asks there, a person of a linked node, to be it there
   *  (docs/link.md "账号绑定"). */
  askBind: (there: string) => write<unknown>("POST", "/v1/internal/binds", { there } satisfies NewBind),
  /** DELETE /v1/internal/binds: the caller's pair with there unbound (or its ask taken back). */
  dropBind: (there: string) => write<unknown>("DELETE", `/v1/internal/binds?there=${enc(there)}`),
  /** PUT /v1/internal/binds/looks: whose name and face the caller's pair shows. */
  /** The GitHub accounts of this login's pair with there, or of its ask. */
  bindGitHubs: (there: string) => get<BindGitHub>(`/v1/internal/binds/github?there=${enc(there)}`),
  bindLooks: (looks: BindLooks) => write<Bind>("PUT", "/v1/internal/binds/looks", looks),
  setMaster: (machine: string, who: string) =>
    write<{ ok: boolean }>("PUT", `/v1/internal/machines/${enc(machine)}/master`, { who } satisfies SetMaster),
  /** POST /v1/internal/apps: a new Bot, a login of this node, no TOKEN yet. */
  makeBot: (name: string, with_: { color?: Color; appearance?: string } = {}) => write<App>("POST", "/v1/internal/apps", { name, ...with_ } satisfies NewApp),
  /** A Bot's colour over its name ("" none). */
  appColor: (id: string, color: Color | "") => write<App>("PUT", `/v1/internal/apps/${enc(id)}/color`, { color } satisfies AppColor),
  /** POST /v1/internal/computers/code: a code by which one computer joins as the caller's own. */
  joinCode: (body?: JoinCodeAsk) => write<JoinCode>("POST", "/v1/internal/computers/code", body),
  leaveJoined: (host: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/joined/${enc(host)}`),
  /** POST /v1/internal/serverlinks: a Link out to another Iridium; no TOKEN given, it pairs there. */
  newLink: (p: NewServerLink) => write<ServerLink>("POST", "/v1/internal/serverlinks", p),
  /** POST …/serverlinks/{id}/pair: a pairing that ended asked of the other Iridium again, by the
   *  name as (none: the one it asked by). */
  pairLink: (id: string, as?: string) => write<{ ok: boolean }>("POST", `/v1/internal/serverlinks/${enc(id)}/pair`, as ? { as } : {}),
  removeLink: (id: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/serverlinks/${enc(id)}`),
  /** PATCH …/serverlinks/{id}: toggle a Link on/off or update declined groups. */
  patchLink: (id: string, p: ServerLinkPatch) => write<ServerLink>("PATCH", `/v1/internal/serverlinks/${enc(id)}`, p),
  /** GET /v1/internal/nodes/{node}/logins: list person logins of a linked peer. */
  nodeLogins: (node: string) => get<Login[]>(`/v1/internal/nodes/${enc(node)}/logins`),
  askLinkAccess: (node: string, p: NewLinkAccessAsk) => write<LinkAccessAsk>("POST", `/v1/internal/nodes/${enc(node)}/ask-access`, p),
  dropLinkAccess: (node: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/nodes/${enc(node)}/ask-access`),
  offerReverseLink: (node: string, p: NewLinkOfferAsk = {}) => write<LinkOfferAsk>("POST", `/v1/internal/nodes/${enc(node)}/offer-link`, p),
  dropReverseLink: (node: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/nodes/${enc(node)}/offer-link`),
  /** GET /v1/internal/link/confirm?code: review a private Link v2 request as the receiving login. */
  linkConfirm: (code: string) => get<LinkConfirmation>(`/v1/internal/link/confirm?code=${enc(code)}`),
  /** POST /v1/internal/link/confirm: confirm a private Link v2 request (back: null declines return share). */
  confirmLink: (p: ConfirmLink) => write<{ ok: boolean }>("POST", "/v1/internal/link/confirm", p),
  /** POST /v1/internal/apps/{id}/token: a Bot's first TOKEN or a new one, once; the old one void. */
  botToken: (id: string) => write<AppToken>("POST", `/v1/internal/apps/${enc(id)}/token`),
  /** DELETE /v1/internal/apps/{id}/token: its TOKEN void, its program disconnected; the Bot stays. */
  dropBotToken: (id: string) => write<App>("DELETE", `/v1/internal/apps/${enc(id)}/token`),
  revoke: (id: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/apps/${enc(id)}`),
  /** PUT /v1/internal/apps/{id}/agents: the agents an app carries turned off there. */
  /** Command lines on or off, more folders, at computer id: anything more is confirmed at its terminal (403 declined). */
  grantMachine: (id: string, g: ComputerGrant) => write<Computer>("POST", `/v1/internal/computers/${enc(id)}/grant`, g satisfies ComputerGrant),
  /** PUT /v1/internal/apps/{id}/owner: computer id is the caller's (or o.login's), or nobody's (o.clear). */
  setOwner: (id: string, o: SetOwner) => write<{ ok: boolean }>("PUT", `/v1/internal/apps/${enc(id)}/owner`, o satisfies SetOwner),
  /** POST /v1/internal/me/welcome: mark first-run onboarding completed for this login. */
  finishWelcome: () => write<{ ok: boolean }>("POST", "/v1/internal/me/welcome"),
  /** POST /v1/internal/local/login: this machine's own page logs in as a person (docs/node.md "本机"): login, else name (a new one so named); its cookie set. */
  localLogin: (l: LocalLogin) => write<LocalLoginReply>("POST", "/v1/internal/local/login", l satisfies LocalLogin),
  /** DELETE /v1/internal/local/login: this machine's own page logs out (its device's login removed). */
  localLogout: () => write<{ ok: boolean }>("DELETE", "/v1/internal/local/login"),
  /** A login of 网页's passkeys, one per device (docs/web.md "通行密钥"). */
  passkeys: async (login: string) => get<Passkeys>(`${personAt(login)}/passkeys`),
  /** One-time browser passkey enrollment link on the public origin (used from desktop WebView or local HTTP). */
  passkeyLink: async (login: string) => write<{ url: string }>("POST", `${personAt(login)}/passkeys/link`),
  /** Binding a passkey on this device: navigator.credentials.create's options, then its answer. */
  passkeyOptions: async (login: string) => write<PasskeyCeremony>("POST", `${personAt(login)}/passkeys/options`),
  bindPasskey: async (login: string, b: BindPasskey) => write<{ ok: boolean }>("POST", `${personAt(login)}/passkeys`, b),
  /** A login's devices' logins (设备登录) and the links issued for it. */
  devices: async (login: string) => get<Devices>(`${personAt(login)}/devices`),
  /** 锁定: that device's login ends now. */
  lockDevice: async (login: string, id: string) => write<{ ok: boolean }>("DELETE", `${personAt(login)}/devices/${enc(id)}`),
  /** 续签 (admin): extends that device's login to a full 180 days from now. */
  renewDevice: async (login: string, id: string) => write<DeviceRenewed>("POST", `${personAt(login)}/devices/${enc(id)}/renew`),
  /** 签发 for a login there: a one-time link that logs in one more device of it. */
  setInvite: (id: string, grant: EditInvite) => write<MachineGrant>("PATCH", `/v1/internal/invites/${enc(id)}`, grant),
  cancelPeerGrant: (node: string, login: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/peer-grants/${enc(node)}/${enc(login)}`),
  issue: (login: string) => write<Invite>("POST", "/v1/internal/invites", { login } satisfies NewInvite),
  /** What a passkey is on: a device, or "" by the browser it is used in. */
  passkeyDevice: async (login: string, id: string, device: Device | "") =>
    write<{ ok: boolean }>("PUT", `${personAt(login)}/passkeys/${enc(id)}/device`, { device: device as Device } satisfies PasskeyDevice),
  removePasskey: async (login: string, id: string) => write<{ ok: boolean }>("DELETE", `${personAt(login)}/passkeys/${enc(id)}`),

  /** GET /v1/internal/usage: the last days' tokens by day, app, agent and model; terminal: one app only; by hour: the last 24 hours'; its days and hours by this computer's clock (offset; otae #1260); by weekhour: by weekday and hour; node: only the turns run at that Iridium (its ID); session: where that session runs (another Iridium's, asked of it); peer: this node's usage at that linked Iridium; scope used: this node's own wherever it ran. */
  usage: (days: number, terminal?: string, by?: "hour" | "weekhour" | "channel", node?: string, session?: string, scope?: "agents" | "used", peer?: string) => get<Usage>(`/v1/internal/usage?days=${days}&offset=${-new Date().getTimezoneOffset() * 60 || 0}${terminal ? `&app=${enc(terminal)}` : ""}${by ? `&by=${by}` : ""}${node ? `&node=${enc(node)}` : ""}${session ? `&session=${enc(session)}` : ""}${peer ? `&peer=${enc(peer)}` : ""}${scope === "used" ? "&scope=used" : ""}`),
  /** GET /v1/internal/quota: each agent's account as last read, its quota windows or its balance. */
  quota: (scope: "agents" | "used" = "agents", offset = -new Date().getTimezoneOffset() * 60 || 0) =>
    get<Quota>(scope === "used" ? `/v1/internal/quota?scope=used&offset=${offset}` : "/v1/internal/quota"),
  /** GET /v1/internal/sessions/{id}/quota: the account session id's agent runs under where it runs (another Iridium's, asked of it); refresh: read now first. */
  sessionQuota: (id: string, refresh = false) => get<AgentQuota | null>(`/v1/internal/sessions/${encodeURIComponent(id)}/quota${refresh ? "?refresh=1" : ""}`),
  /** POST /v1/internal/quota/refresh: agent's quota read now, at most 20 s; the answer is all of it, as quota. */
  quotaRefresh: (agent: Agent) => write<Quota>("POST", "/v1/internal/quota/refresh", { agent } satisfies QuotaRefresh),
  confirms: () => get<Needs>("/v1/internal/needs"),
  /** extra: a secret-set's value, a secret-use's "this session". */
  answerConfirm: (id: string, allow: boolean, extra?: Omit<NeedAnswer, "allow">) => write<NeedReply>("POST", `/v1/internal/needs/${enc(id)}`, { allow, ...extra } satisfies NeedAnswer),
  waitNeed: (id: string, wait = 25, signal?: AbortSignal) => get<NeedState>(`/v1/internal/needs/${enc(id)}?wait=${wait}`, { signal }),

  // --- the credentials (docs/api.md "凭据"): never a value back ---
  secrets: () => get<Secrets>("/v1/internal/secrets"),
  putSecret: (name: string, s: SetSecret) => write<SecretInfo>("PUT", `/v1/internal/secrets/${enc(name)}`, s),
  deleteSecret: (name: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/secrets/${enc(name)}`),

  // --- GitHub (docs/api.md "GitHub"): a login's account; never its token back ---
  github: () => get<GitHubList>("/v1/internal/github"),
  /** What waits on the one looking's yes or no (api.Approval): the steps its sessions ask. */
  approvals: () => get<Approvals>("/v1/internal/approvals"),
  /** A pull request as the one looking's own bound GitHub account sees it; null: none bound. */
  githubPull: async (owner: string, repo: string, n: number): Promise<GitHubPull | null> => {
    const r = await request(`/v1/internal/github/pull/${enc(owner)}/${enc(repo)}/${n}`, { cache: "no-store" });
    if (r.status === 204) return null;
    if (!r.ok) return fail(r);
    return (await r.json()) as GitHubPull;
  },
  bindGitHub: (token: string) => write<GitHubBinding>("PUT", "/v1/internal/github", { token } satisfies SetGitHub),
  /** GitHub's device flow: a code to type at GitHub, then asked again till it is allowed. */
  githubDevice: () => write<GitHubDevice>("POST", "/v1/internal/github/device"),
  githubDeviceState: (id: string) => write<GitHubDeviceState>("POST", `/v1/internal/github/device/${enc(id)}`),
  unbindGitHub: (member?: string) => write<{ ok: boolean }>("DELETE", member ? `/v1/internal/github/${enc(member)}` : "/v1/internal/github"),

  // --- ICU live screen preview & interactive control ---
  cuHosts: () => get<CUHostInfo[]>("/v1/internal/cu/hosts"),
  cuInput: (body: CUInput) => write<CUInputResult>("POST", "/v1/internal/cu/input", body),
  phoneInput: (body: PhoneInput) => write<CUInputResult>("POST", "/v1/internal/phones/input", body),
  phoneStreamURL: (opts: { phone: string; video?: boolean }) => {
    const p = new URLSearchParams({ phone: opts.phone });
    if (opts.video) p.set("video", "1");
    return `/v1/internal/phones/stream?${p.toString()}`;
  },
  cuStreamURL: (opts: { computer?: string; channel?: string; window?: number; display?: number; tier?: "mini" | "large" | "high"; video?: boolean | "vp8" }) => {
    const p = new URLSearchParams();
    if (opts.computer) p.set("computer", opts.computer);
    if (opts.channel) p.set("channel", opts.channel);
    if (opts.window) p.set("window", String(opts.window));
    if (opts.display) p.set("display", String(opts.display));
    if (opts.tier) p.set("tier", opts.tier);
    if (opts.video === "vp8") p.set("video", "vp8");
    else if (opts.video) p.set("video", "1");
    const qs = p.toString();
    return qs ? `/v1/internal/cu/stream?${qs}` : "/v1/internal/cu/stream";
  },

  // --- Managed processes (prochost) ---
  procs: (history = false) => get<ProcsSnapshot>(history ? "/v1/internal/procs?history=1" : "/v1/internal/procs"),
  createProc: (body: ProcSpec) => write<ManagedProc | Pending>("POST", "/v1/internal/procs", body),
  patchProc: (id: string, body: ProcPatch) => write<ManagedProc | Pending>("PATCH", `/v1/internal/procs/${enc(id)}`, body),
  startProc: (id: string) => write<ManagedProc>("POST", `/v1/internal/procs/${enc(id)}/start`),
  stopProc: (id: string) => write<ManagedProc>("POST", `/v1/internal/procs/${enc(id)}/stop`),
  restartProc: (id: string) => write<ManagedProc>("POST", `/v1/internal/procs/${enc(id)}/restart`),
  procStdin: (id: string, text: string) => write<{ ok: boolean }>("POST", `/v1/internal/procs/${enc(id)}/stdin`, { text } satisfies ProcStdin),
  detectProcs: (cwd: string) => write<ProcDetectReply>("POST", "/v1/internal/procs/detect", { cwd }),
  procLogsStreamURL: (id: string, tail = 200) => `/v1/internal/procs/${enc(id)}/logs/stream?tail=${tail}`,
  procLogs: (id: string, opts?: { tail?: number; stream?: "all" | "out" | "err" }) => {
    const p = new URLSearchParams();
    if (opts?.tail) p.set("tail", String(opts.tail));
    if (opts?.stream) p.set("stream", opts.stream);
    const qs = p.toString();
    return get<ProcLogs>(qs ? `/v1/internal/procs/${enc(id)}/logs?${qs}` : `/v1/internal/procs/${enc(id)}/logs`);
  },
  deleteProc: (id: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/procs/${enc(id)}`),
  stopIdleAgents: () => write<ClearAgentsReply>("POST", "/v1/internal/procs/clear-agents", {} satisfies ClearAgentsRequest),
  clearTempServices: () => write<ClearServicesReply>("POST", "/v1/internal/procs/clear-services"),

  // --- Interactive web pages (static file/dir & proxied local service) ---
  webpages: (opts?: { channel?: string; guild?: string }, init?: RequestInit) => {
    const p = new URLSearchParams();
    if (opts?.channel) p.set("channel", opts.channel);
    if (opts?.guild) p.set("guild", opts.guild);
    const qs = p.toString();
    return get<WebPageList>(qs ? `/v1/internal/webpages?${qs}` : "/v1/internal/webpages", init);
  },
  upsertWebPage: (body: WebPageUpsert) => write<WebPage>("POST", "/v1/internal/webpages", body),
  patchWebPage: (id: string, body: WebPagePatch) => write<WebPage>("PATCH", `/v1/internal/webpages/${enc(id)}`, body),
  deleteWebPage: (id: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/webpages/${enc(id)}`),
  phones: () => get<Phones>("/v1/internal/phones"),
  phonesAttached: (machine: string, adb?: string) => {
    const p = new URLSearchParams({ machine });
    if (adb?.trim()) p.set("adb", adb.trim());
    return get<AttachedPhones>(`/v1/internal/phones/attached?${p.toString()}`);
  },
  createPhone: (body: NewPhone) => write<Phone>("POST", "/v1/internal/phones", body),
  patchPhone: (id: string, body: PhonePatch) => write<Phone>("PATCH", `/v1/internal/phones/${enc(id)}`, body),
  deletePhone: (id: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/phones/${enc(id)}`),
  };
  return self;
}
export type Api = ReturnType<typeof makeApi>;
/** This Iridium's. */
export const api: Api = makeApi("");
const apis = new Map<string, Api>([["", api]]);
/** Server node's ("" this one). */
export function apiAt(node: string): Api {
  let a = apis.get(node);
  if (!a) apis.set(node, (a = makeApi(node)));
  return a;
}
/** The one a query's client is of: what a queryFn asks (queryFn: ({ client }) => apiOf(client)…). */
export const apiOf = (client: QueryClient) => apiAt(serverOf(client));

/** Whether an error is the route not being there (an older daemon, a part turned off): the page
 *  then shows what it can without it. */
export const missing = (e: unknown) => e instanceof ApiError && (e.status === 404 || e.status === 405 || e.status === 501);
