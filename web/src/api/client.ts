// The one module that talks to the daemon (docs/api.md, docs/gate.md). Every path the page uses is
// here, typed by internal/api's generated types.
import { QueryClient } from "@tanstack/react-query";
import { blockOf, type SatoriMessage } from "../satori";
import type {
  ComputerAgentConfig,
  ComputerAgentState,
  DshWorkspace,
  DirListing,
  ExternalSession,
  AgentInfo,
  AllowRule,
  ApplyUpdate,
  CardAnswer,
  CompleteUpload,
  NeedAnswer,
  NeedReply,
  Needs,
  FolderReply,
  Folders,
  Invite,
  Me,
  MessagePage,
  NewFolder,
  NewInvite,
  NewSession,
  NewUpload,
  Role,
  RolePatch,
  NewRole,
  HostPersona,
  SendReply,
  SessionPatch,
  SessionState,
  SetDevice,
  SetMode,
  SetModel,
  SetPreset,
  Presets,
  Settings,
  SettingsPatch,
  AppAgents,
  AppToken,
  Token,
  NewApp,
  GuestState,
  SetGuest,
  MachineGrant,
  SetOwner,
  Computer,
  Apps,
  UpdateState,
  PublicState,
  StartPublic,
  PublicAnswer,
  Upload,
  Workspace,
  FolderPatch,
  GuildPatch,
} from "./types.gen";
import type { AuthenticatorCode, AuthenticatorSetup, BindPasskey, Device, Devices, PasskeyCeremony, Passkeys, PasskeyDevice, ShellOutput, ShellRun, ShellStarted } from "./types.gen";
import type { Agent, Quota, QuotaRefresh, SecretInfo, Secrets, SetSecret, Usage } from "./types.gen";
import type { JoinCode, NewServerLink, ServerLink } from "./types.gen";
import type { AgentChoices, Block, ChannelMembers, ChannelReads, Injection, ReadsDone, MemberPatch, NewMember } from "./types.gen";
import type { Favorites, FavoritesPatch, MemberCard, Memory, Profile as Card, ProfilePatch, Self } from "./types.gen";
import type { NewScript, Script, ScriptPatch, ScriptRun } from "./types.gen";
import type { Approvals, GitHubBinding, GitHubDevice, GitHubDeviceState, GitHubList, GitHubPull, SetGitHub } from "./types.gen";

/** A user as Satori says it: an agent's name and nick are what it is called by, what it runs as
 *  (the model) in _data.runs (docs/satori.md). */
export type SatoriUser = { id: string; name?: string; nick?: string; is_bot?: boolean; _data?: { runs?: string } };
/** A message of a channel's log (Satori's message.list): id its number there. */
export type ChannelMessage = { id: string; content: string; created_at?: number; user?: SatoriUser; _data?: { kind?: string; ask?: unknown; card?: string; event?: unknown; session?: string; block?: string; from?: number; to?: number; input?: string; device?: Device; script?: string; reactions?: ReactionSum[]; writing?: boolean; far?: boolean; for?: string; answer?: AskAnswer; asked?: Asked; edited?: number } };
/** How an ask was answered (channel.Answer): who, the option's id, what was chosen in words. */
export type AskAnswer = { by?: string; name?: string; option?: string; label?: string; at: number };
/** What an ask asked, kept past its close (channel.Asked). */
export type Asked = { kind?: string; tool?: string; summary?: string };
/** One emoji on a message (docs/channels.md "表情"): who put it on, in that order. */
export type ReactionSum = { emoji: string; count: number; users: { id: string; name?: string }[]; me?: boolean };
/** Told what the page reads of a channel's log and of a session's record (chat/reactions.ts:
 *  each message's reactions, which block is which message). */
export const seenLog = new Set<(channel: string, ms: ChannelMessage[]) => void>();
export const seenBlocks = new Set<(session: string, ms: (SatoriMessage & { _data?: { seq?: number; reactions?: ReactionSum[] } })[]) => void>();
/** A page of a channel's log: start and end, the numbers of its first and last; more, earlier ones. */
export type ChannelPage = { data: ChannelMessage[]; start: number; end: number; more: boolean };

/** The gate's GET /_ir/api/session (docs/gate.md). */
export type GateSession = { authenticated: boolean; name?: string; local?: boolean; setup?: boolean };
/** What PUT /v1/internal/me/profile and /v1/internal/apps/{id}/profile answer: the app's or login's name and avatar. */
export type Profile = { id: string; name: string; kind: string; avatar?: string };

/** The answers shown. A failed one is not retried: the next state or the clock asks again. */
export const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 5_000, refetchOnWindowFocus: false } } });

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
  const next = `/_ir/login?next=${encodeURIComponent(location.pathname + location.search + location.hash)}`;
  // What this device kept of the login is let go first (device/forget.ts).
  void import("../device/forget").then((m) => m.forget()).finally(() => location.assign(next));
}

/** Who the page speaks as in Satori (docs/satori.md): ir_web and one of its logins, or the host's
 *  page as local/local. Set once /me answers; until then Iridium's own routes go without them. */
const who = { platform: "", user: "" };
export function speakAs(platform: string, user: string) {
  who.platform = platform;
  who.user = user;
}
export const speaker = () => ({ ...who });

/** fetch, saying the request is the page's own (and, to /v1, which login speaks). Tests replace
 *  globalThis.fetch. */
export async function request(url: string, init: RequestInit = {}): Promise<Response> {
  const headers = new Headers(init.headers);
  headers.set("x-requested-with", "XMLHttpRequest");
  if (url.startsWith("/v1/") && who.platform) {
    headers.set("satori-platform", who.platform);
    headers.set("satori-user-id", who.user);
  }
  const r = await fetch(url, { ...init, headers });
  if (r.status !== 401 || typeof window === "undefined" || url.startsWith("/_ir/")) return r;
  // The cookie lasts minutes: one more by this device's key (devicekey.ts), and again.
  const { renewCookie } = await import("../devicekey");
  if (await renewCookie()) {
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

const enc = encodeURIComponent;

/** Text as a Satori message's content: its markup characters escaped (protocol/elements.md). */
export const escapeSatori = (t: string) => t.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");

let whoAsked: Promise<void> | undefined;
/** Satori's standard methods need the login: from /me, once. */
function whoKnown(): Promise<void> {
  if (who.platform) return Promise.resolve();
  // One that failed is asked again by the next call: kept, a page loaded as the daemon restarted
  // could send and read nothing till it was loaded again.
  return (whoAsked ??= get<Me>("/v1/internal/me").then(
    (m) => speakAs(m.app, m.login || m.app),
    (e) => {
      whoAsked = undefined;
      throw e;
    },
  ));
}
const S = (id: string) => `/v1/internal/sessions/${enc(id)}`;

/** A Satori method (docs/satori.md), as the page's login: POST /v1/<method>. */
export async function sat<T>(method: string, body: unknown = {}, again = false): Promise<T> {
  await whoKnown();
  return again ? writeAgain<T>("POST", `/v1/${method}`, body) : write<T>("POST", `/v1/${method}`, body);
}

/** A folder's channel (docs/satori.md): folder:<its path as grouped>. */
export const folderChannel = (path: string) => `folder:${path}`;

/** p as channel.update takes it for session id: the name and the place out from under its launcher
 *  in data, the rest Iridium's own in _data. */
function channelPatch(id: string, p: SessionPatch) {
  const { name, detach, byAgent: _, ...rest } = p;
  const data = { ...(name !== undefined ? { name } : {}), ...(detach ? { parent_id: null } : {}) };
  return { channel_id: id, ...(Object.keys(data).length ? { data } : {}), ...(Object.keys(rest).length ? { _data: rest } : {}) };
}

/** A session's first screen (GET …/first, docs/api.md): its state, its record's newest page and
 *  its channel's members; with another agent in the channel, how far each has read, the log as
 *  far back as the record's page, the others' states, and the work under their words (where in
 *  whose record, the blocks there). A part the server could not give is absent. */
export type First = { session: SessionState; page?: MessagePage; members?: ChannelMembers; reads?: ChannelReads; log?: ChannelPage; sessions?: Record<string, SessionState>; work?: { session: string; block?: string; from?: number; to?: number; brief?: boolean; blocks: Block[] }[] };
type RawPage<T> = { data: T[]; _data?: { start: number; end: number; more: boolean } };

export const api = {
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
  messages: async (id: string, q: { before?: number; after?: number } = {}, init?: RequestInit): Promise<MessagePage> => {
    await whoKnown();
    const next = q.before ?? q.after;
    const r = await request("/v1/internal/block.list", {
      method: "POST",
      cache: "no-store",
      ...init,
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ channel_id: id, ...(next !== undefined && { next: String(next), direction: q.after !== undefined ? "after" : "before" }) }),
    });
    if (!r.ok) return fail(r);
    const p = (await r.json()) as { data: SatoriMessage[]; _data?: { start: number; end: number; more: boolean } };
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
    const p = (await r.json()) as { data: ChannelMessage[]; _data?: { start: number; end: number; more: boolean } };
    for (const fn of seenLog) fn(id, p.data);
    return { data: p.data, start: p._data?.start ?? 0, end: p._data?.end ?? 0, more: p._data?.more ?? false };
  },

  // --- a channel's members (docs/channels.md) ---
  members: (id: string) => get<ChannelMembers>(`/v1/internal/channels/${enc(id)}/members`),
  addMember: (id: string, m: NewMember) => write<ChannelMembers>("POST", `/v1/internal/channels/${enc(id)}/members`, m, { signal: AbortSignal.timeout(SEND_WAIT) }),
  patchMember: (id: string, member: string, p: MemberPatch) => write<ChannelMembers>("PATCH", `/v1/internal/channels/${enc(id)}/members/${enc(member)}`, p),
  /** archive: its session archived in the same step (the list never has it out and not yet archived). */
  /** An agent the channel took out and archived, back: out of the archive, in the channel again. */
  restoreMember: (id: string, member: string) => write<ChannelMembers>("POST", `/v1/internal/channels/${enc(id)}/archived/${enc(member)}`),
  removeMember: (id: string, member: string, archive = false) => write<ChannelMembers>("DELETE", `/v1/internal/channels/${enc(id)}/members/${enc(member)}${archive ? "?archive=1" : ""}`),
  // --- the scripts of a channel's IR (docs/channels.md "脚本") ---
  scripts: (id: string) => get<Script[]>(`/v1/internal/channels/${enc(id)}/scripts`),
  addScript: (id: string, x: NewScript) => write<Script>("POST", `/v1/internal/channels/${enc(id)}/scripts`, x),
  patchScript: (id: string, name: string, p: ScriptPatch) => write<Script>("PATCH", `/v1/internal/channels/${enc(id)}/scripts/${enc(name)}`, p),
  removeScript: (id: string, name: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/channels/${enc(id)}/scripts/${enc(name)}`),
  /** Its latest runs, the newest first. */
  scriptRuns: (id: string, name: string) => get<ScriptRun[]>(`/v1/internal/channels/${enc(id)}/scripts/${enc(name)}/runs`),
  /** Runs it now, by hand, and waits for it (a minute at most). */
  runScript: (id: string, name: string, text?: string) => write<ScriptRun>("POST", `/v1/internal/channels/${enc(id)}/scripts/${enc(name)}/run`, text ? { text } : {}, { signal: AbortSignal.timeout(SEND_WAIT) }),
  // --- roles (docs/channels.md "角色"): cards kept to start sessions as ---
  roles: () => get<Role[]>("/v1/internal/roles"),
  patchRole: (id: string, p: RolePatch) => write<Role>("PATCH", `/v1/internal/roles/${enc(id)}`, p),
  /** A role made from what is given (设置 · 角色's +): its name and agent at least. */
  newRole: (p: Omit<NewRole, "id" | "session">) => write<Role>("POST", "/v1/internal/roles", p),
  /** The roles of the Iridium computer id runs of its own, faces as data: URLs (docs/exec.md
   *  iridium.roles); none for one that runs none. */
  /** The personas the agents' hosts give, to take as a persona (docs/exec.md agent.personas). */
  personas: () => get<HostPersona[]>("/v1/internal/personas"),
  deleteRole: (id: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/roles/${enc(id)}`),
  // --- cards (docs/next/group.md "资料卡"): a member's, a channel's, the one looking's own ---
  /** who: an agent's "agent:<session>", a person's login or app id. */
  memberCard: (who: string) => get<MemberCard>(`/v1/internal/members/${enc(who)}`),
  /** An agent's card changed; channel: where it is said. */
  patchMemberCard: (who: string, p: ProfilePatch, channel?: string) => write<Card>("PATCH", `/v1/internal/members/${enc(who)}${channel ? `?channel=${enc(channel)}` : ""}`, p),
  channelProfile: (id: string) => get<Card>(`/v1/internal/channels/${enc(id)}/profile`),
  patchChannel: (id: string, p: ProfilePatch) => write<Card>("PATCH", `/v1/internal/channels/${enc(id)}`, p),
  self: () => get<Self>("/v1/internal/self"),
  /** The channels this login favoured, in its order; put: the whole list. */
  favorites: () => get<Favorites>("/v1/internal/favorites"),
  putFavorites: (channels: string[]) => write<Favorites>("PUT", "/v1/internal/favorites", { channels }),
  patchFavorites: (p: FavoritesPatch) => write<Favorites>("PATCH", "/v1/internal/favorites", p),
  /** What a session's agent chose to remember; forget: one of them gone. */
  memory: (session: string) => get<Memory[]>(`/v1/internal/memory?session=${enc(session)}`),
  forget: (session: string, id: number) => write<unknown>("DELETE", `/v1/internal/memory/${id}?session=${enc(session)}`),
  /** 存为角色: the session's card and what it runs kept as a role, the session its from then on
   *  (更新角色: patchRole {session}); 移出角色: the session is no role's. */
  roleOf: (session: string) => write<Role>("POST", "/v1/internal/roles", { session }),
  roleLeave: (session: string) => write<unknown>("DELETE", `${S(session)}/role`),
  /** How far each member has read the channel; read: this login has read it up to message seq. */
  reads: (id: string) => get<ChannelReads>(`/v1/internal/channels/${enc(id)}/reads`),
  read: (id: string, seq: number) => write<ChannelReads>("POST", `/v1/internal/channels/${enc(id)}/read`, { seq }),
  /** 全部已读: every channel the caller sees read to its end (POST /v1/internal/reads). */
  readAll: () => write<ReadsDone>("POST", "/v1/internal/reads", {}),
  /** Go on where agents passing message seq on were paused (已暂停): the count begins anew. */
  goOn: (id: string, seq: number) => write<{ ok: boolean }>("POST", `/v1/internal/channels/${enc(id)}/continue`, { seq }),
  /** A channel's people set ("*" everyone, "<app>/*", "<app>/<login>"); the caller stays one. */
  setPeople: (id: string, people: string[]) => write<ChannelMembers>("PUT", `/v1/internal/channels/${enc(id)}/people`, { people }),
  /** The channel of the caller and the login whose Satori user id user is ("local": the host's):
   *  the same two, the same one (docs/channels.md "私聊"). */
  dm: (user: string) => write<{ channel: string }>("POST", "/v1/internal/dm", { user }),
  /** What the channel gave session id's agent, the newest first. */
  injections: (id: string) => get<Injection[]>(`${S(id)}/injections`),
  /** What a new agent of a kind may start with, where a channel runs or at a machine. probe: on
   *  intent (one about to be added there), the agent there is asked if nothing is known; else only
   *  what is known (docs/channels.md "别的电脑的 agent"). */
  agentChoices: (agent: string, at: { channel?: string; machine?: string }, probe?: boolean) =>
    get<AgentChoices>(`/v1/internal/agents/${encodeURIComponent(agent)}/choices?${new URLSearchParams([...(Object.entries(at).filter(([, v]) => v) as [string, string][]), ...(probe ? [["probe", "1"] as [string, string]] : [])])}`),
  /** A block's whole text: internal/block.get, untruncated. */
  block: async (id: string, at: string): Promise<{ text: string }> => ({ text: blockOf(await sat<SatoriMessage>("internal/block.get", { channel_id: id, message_id: at })).text ?? "" }),
  /** A session started: Satori's channel.create, its group guild_id, its launcher data.parent_id. */
  create: async (s: NewSession): Promise<{ id: string }> => {
    const { workspace, caller, ...start } = s;
    const ch = await sat<{ id: string }>("channel.create", { ...(workspace ? { guild_id: String(workspace) } : {}), ...(caller ? { data: { parent_id: caller } } : {}), _data: start });
    return { id: ch.id };
  },
  /** A message: it joins a running turn (queued in the reply: a command).
   *  attachments: upload refs. input: its id, chosen here (a UUID): the transcript's block has it
   *  as it comes, before the answer; lost on the way, the send goes again under it, never twice.
   *  content: the words as Satori's elements already (a forward pasted in them, chat/fwdclip.ts
   *  sendForm), in place of text escaped. */
  send: async (id: string, text: string, attachments?: string[], input?: string, quote?: number, content?: string): Promise<SendReply> => {
    // Satori's message.create (docs/satori.md), as every app sends; Iridium's _data says which uploads go
    // with it, and answers what the send did.
    await whoKnown();
    const body = {
      channel_id: id,
      content: (quote ? `<quote id="${quote}"/>` : "") + (content ?? escapeSatori(text)),
      _data: { ...(attachments?.length ? { attachments } : {}), ...(input ? { id: input } : {}) },
    };
    for (let tries = 1; ; tries++) {
      try {
        const sent = await write<{ _data?: SendReply }[]>("POST", "/v1/message.create", body, { signal: AbortSignal.timeout(SEND_WAIT) });
        return sent[0]?._data ?? { input: input ?? "" };
      } catch (e) {
        const lost = e instanceof TypeError || noAnswer(e) || (e instanceof ApiError && (e.status === 502 || e.status === 503));
        if (!input || !lost || tries === 3) throw e;
        await new Promise((r) => setTimeout(r, 1000));
      }
    }
  },
  interrupt: (id: string) => write<{ ok: boolean }>("POST", `${S(id)}/interrupt`),
  stop: (id: string) => write<{ ok: boolean }>("POST", `${S(id)}/stop`),
  /** Stops one background task of the session's agent alone (Task.stop). */
  stopTask: (id: string, task: string) => write<{ ok: boolean }>("POST", `${S(id)}/tasks/${enc(task)}/stop`),
  /** The session's public read-only link (docs/api.md "公开链接"): its state; made anew (its URL only
   *  in this answer); revoked. */
  /** A command line at the session's machine, in cwd ("": its folder) (docs/api.md "命令"). */
  shell: (id: string, line: string, cwd?: string) => write<ShellStarted>("POST", `${S(id)}/shell`, { line, ...(cwd ? { cwd } : {}) } satisfies ShellRun),
  shellRead: (run: string, from: number) => get<ShellOutput>(`/v1/internal/shell/${enc(run)}?from=${from}`),
  shellStop: (run: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/shell/${enc(run)}`),
  /** One of session id's asks answered by its card (docs/api.md "卡片"): an option, a choice per question, own words. */
  answer: (_id: string, a: CardAnswer) => sat<object>("internal/button", { id: a.card, option: a.option, choices: a.choices, words: a.words, message: a.message }),
  /** A button attached to a session's page pressed (its id "att:<session>:<from>:<id>"). */
  button: (id: string) => sat<object>("internal/button", { id }),
  /** Satori's meta (advanced/meta.md): the page asks it only for its status, a 401 taking it to the login. */
  meta: () => request("/v1/meta", { method: "POST" }),
  agents: () => get<AgentInfo[]>("/v1/internal/agents"),

  // --- workspaces, folders, the session overlay ---
  /** The folder groups: Satori's guild.list, each guild's own in its _data (Loose has none). */
  workspaces: async (): Promise<Workspace[]> => {
    await whoKnown();
    const out: Workspace[] = [];
    let next: string | undefined;
    do {
      const r = await request("/v1/guild.list", { method: "POST", cache: "no-store", headers: { "content-type": "application/json" }, body: JSON.stringify(next ? { next } : {}) });
      if (!r.ok) return fail(r);
      const l = (await r.json()) as { data: { _data?: Workspace }[]; next?: string };
      for (const g of l.data) if (g._data) out.push(g._data);
      next = l.next;
    } while (next);
    return out;
  },
  /** A folder group renamed, moved among the groups (position, 0 first), or taken apart at its
   *  folder (split: its subfolders groups of their own). */
  patchGuild: (id: number, p: GuildPatch) => writeAgain<{ ok: boolean }>("PATCH", `/v1/internal/guilds/${id}`, p),
  /** A folder marked: its colour tag ("" off), pinned, where it was dragged (reorder.ts): channel.update of its channel. */
  markFolder: (path: string, p: FolderPatch) => sat<object>("channel.update", { channel_id: folderChannel(path), _data: p }, true),
  /** machine: another machine's executor; its paths '/'-separated. */
  folders: (path: string, machine?: string) => get<Folders>(`/v1/internal/folders?path=${enc(path)}${machine ? `&machine=${enc(machine)}` : ""}`),
  mkdir: (f: NewFolder) => write<FolderReply>("POST", "/v1/internal/folders", f),
  /** dsh's workspaces at another machine (DSH Desktop's), else its sessions' folders: '/'-separated. */
  dshWorkspaces: (machine: string) => get<DshWorkspace[]>(`/v1/internal/computers/${enc(machine)}/dsh/workspaces`),
  /** Per-computer agent settings (sync new sessions toggle, host manual path fallback). */
  putAgentConfig: (computer: string, agent: string, p: ComputerAgentConfig) => write<ComputerAgentState>("PUT", `/v1/internal/computers/${enc(computer)}/${enc(agent)}/config`, p),
  /** On-demand search of unsynced sessions held by external host apps (DSH Desktop). */
  searchExternal: (q: string, limit = 30, signal?: AbortSignal) => get<ExternalSession[]>(`/v1/internal/external/sessions?${new URLSearchParams({ q, limit: String(limit) })}`, { signal }),
  /** Adopt an unsynced external session into Iridium's list. */
  adoptExternal: (s: ExternalSession) => write<{ id: string; ok: boolean }>("POST", "/v1/internal/external/adopt", s),
  /** A session renamed, archived, pinned, tagged, put, moved or taken out from under its launcher: Satori's channel.update. */
  patch: (id: string, p: SessionPatch) => sat<object>("channel.update", channelPatch(id, p), true),

  // --- file browser ---
  /** One level of a folder at a computer; an empty path asks for the login's starting folder. */
  browseFiles: (path: string, machine: string, signal: AbortSignal) => get<DirListing>(`/v1/internal/web/files?${new URLSearchParams({ path, machine })}`, { signal }),
  /** A file's content URL for the file browser; v (mtime-size) busts the browser cache on rewrite. */
  browseFileURL: (path: string, machine: string, download = false, v?: string) => {
    const q = new URLSearchParams({ path, machine });
    if (download) q.set("download", "1");
    if (v) q.set("v", v);
    return `/v1/internal/web/files/content?${q}`;
  },

  // --- files in messages, uploads ---
  // v: the file's version (its mtime): a file written again at its path is another address, not
  // the picture the browser has of it (the user, 2026-11-09: a shot redone showed the old one).
  fileURL: (id: string, ref: string, download = false, v?: number) => {
    const q = [download ? "download" : "", v ? `v=${v}` : ""].filter(Boolean).join("&");
    return `${S(id)}/files/${enc(ref)}${q ? `?${q}` : ""}`;
  },
  thumbURL: (id: string, ref: string, size = 1024, v?: number) => `${S(id)}/files/${enc(ref)}/thumb?size=${size}${v ? `&v=${v}` : ""}`,
  /** Picture n of the tool result at (Result.images), as the model was given it. */
  imageURL: (id: string, at: string, n: number) => `${S(id)}/image?at=${enc(at)}&n=${n}`,
  upload: (id: string, u: NewUpload) => write<Upload>("POST", `${S(id)}/uploads`, u),
  uploadAt: (up: string) => get<Upload>(`/v1/internal/uploads/${enc(up)}`),
  uploadChunk: (up: string, offset: number, chunk: Blob, signal?: AbortSignal) =>
    write<Upload>("PUT", `/v1/internal/uploads/${enc(up)}?offset=${offset}`, chunk, { headers: { "content-type": "application/octet-stream" }, signal }),
  uploadDone: (up: string, sha256: string) => write<Upload>("POST", `/v1/internal/uploads/${enc(up)}/complete`, { sha256 } satisfies CompleteUpload),
  uploadCancel: (up: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/uploads/${enc(up)}`),

  // --- the queue, the session's settings ---
  /** A message waiting in the queue changed or taken back: Satori's message.update, message.delete. */
  unqueue: (id: string, input: string) => sat<object>("message.delete", { channel_id: id, message_id: input }),
  mode: (id: string, mode: string) => writeAgain<{ ok: boolean }>("PUT", `${S(id)}/mode`, { mode } satisfies SetMode),
  model: (id: string, model: string) => writeAgain<{ ok: boolean }>("PUT", `${S(id)}/model`, { model } satisfies SetModel),
  effort: (id: string, effort: string) => writeAgain<{ ok: boolean }>("PUT", `${S(id)}/effort`, { effort }),
  preset: (id: string, preset: string) => writeAgain<{ ok: boolean }>("PUT", `${S(id)}/preset`, { preset } satisfies SetPreset),
  presets: (id: string) => get<Presets>(`${S(id)}/presets`),
  rules: (id: string) => get<AllowRule[]>(`${S(id)}/rules`),
  clearRules: (id: string) => write<{ ok: boolean }>("DELETE", `${S(id)}/rules`),

  // --- settings, update ---
  settings: () => get<Settings>("/v1/internal/settings"),
  putSettings: (p: SettingsPatch) => writeAgain<Settings>("PUT", "/v1/internal/settings", p),
  update: () => get<UpdateState>("/v1/internal/update"),
  publicState: () => get<PublicState>("/v1/internal/public"),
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
  apps: () => get<Apps>("/v1/internal/apps"),
  /** POST /v1/internal/invites: a login's, or a guest's entering folder groups (docs/api.md "身份"). */
  invite: (name: string, guest = false, guilds: number[] = []) =>
    write<Invite>("POST", "/v1/internal/invites", { ...(name ? { name } : {}), ...(guest ? { guest, guilds } : {}) } satisfies NewInvite),
  /** PUT …/logins/{login}/guest: the login in 访客模式 entering folder groups, or not; its warnings back. */
  setGuest: (login: string, guest: boolean, guilds: number[] = [], channels: string[] = []) => write<GuestState>("PUT", `/v1/internal/apps/ir_web/logins/${enc(login)}/guest`, { guest, ...(guest ? { guilds, channels } : {}) } satisfies SetGuest),
  /** POST /v1/internal/apps: an app made by hand (a Bot by Satori), its TOKEN once. */
  makeApp: (name: string) => write<Token>("POST", "/v1/internal/apps", { name } satisfies NewApp),
  /** POST /v1/internal/computers/code: a code by which one computer joins as the caller's own. */
  joinCode: () => write<JoinCode>("POST", "/v1/internal/computers/code"),
  leaveJoined: (host: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/joined/${enc(host)}`),
  /** POST /v1/internal/serverlinks: a Link out to another Iridium; no TOKEN given, it pairs there. */
  newLink: (p: NewServerLink) => write<ServerLink>("POST", "/v1/internal/serverlinks", p),
  /** POST …/serverlinks/{id}/pair: a pairing that ended asked of the other Iridium again. */
  pairLink: (id: string) => write<{ ok: boolean }>("POST", `/v1/internal/serverlinks/${enc(id)}/pair`),
  removeLink: (id: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/serverlinks/${enc(id)}`),
  /** POST /v1/internal/apps/{id}/token: a new TOKEN, once; the old one void. */
  renewAppToken: (id: string) => write<AppToken>("POST", `/v1/internal/apps/${enc(id)}/token`),
  revoke: (id: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/apps/${enc(id)}`),
  /** PUT or DELETE /v1/internal/apps/{app}/logins/{login}/avatar: the face of another app's login
   *  (ir_web's: profile). */
  loginFace: (app: string, login: string, image: Blob | null) =>
    image ? write<{ ok: boolean }>("PUT", `/v1/internal/apps/${enc(app)}/logins/${enc(login)}/avatar`, image) : write<{ ok: boolean }>("DELETE", `/v1/internal/apps/${enc(app)}/logins/${enc(login)}/avatar`),
  /** DELETE /v1/internal/apps/{app}/logins/{login}: another app's login asks again as it next speaks. */
  removeLogin: (app: string, login: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/apps/${enc(app)}/logins/${enc(login)}`),
  /** PUT /v1/internal/apps/{id}/agents: the agents an app carries turned off there. */
  appAgents: (id: string, off: string[]) => write<AppAgents>("PUT", `/v1/internal/apps/${enc(id)}/agents`, { off } satisfies AppAgents),
  /** Command lines on or off, more folders, at computer id: anything more is confirmed at its terminal (403 declined). */
  grantMachine: (id: string, g: MachineGrant) => write<Computer>("POST", `/v1/internal/computers/${enc(id)}/grant`, g satisfies MachineGrant),
  /** PUT /v1/internal/apps/{id}/owner: computer id is the caller's (or o.login's), or nobody's (o.clear). */
  setOwner: (id: string, o: SetOwner) => write<{ ok: boolean }>("PUT", `/v1/internal/apps/${enc(id)}/owner`, o satisfies SetOwner),
  /** A login of 网页's passkeys, one per device (docs/web.md "通行密钥"). */
  passkeys: (login: string) => get<Passkeys>(`/v1/internal/apps/ir_web/logins/${enc(login)}/passkeys`),
  /** Binding a passkey on this device: navigator.credentials.create's options, then its answer. */
  passkeyOptions: (login: string) => write<PasskeyCeremony>("POST", `/v1/internal/apps/ir_web/logins/${enc(login)}/passkeys/options`),
  bindPasskey: (login: string, b: BindPasskey) => write<{ ok: boolean }>("POST", `/v1/internal/apps/ir_web/logins/${enc(login)}/passkeys`, b),
  /** A login's devices' logins (设备登录), the links issued for it, its authenticator. */
  devices: (login: string) => get<Devices>(`/v1/internal/apps/ir_web/logins/${enc(login)}/devices`),
  /** 锁定: that device's login ends now. */
  lockDevice: (login: string, id: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/apps/ir_web/logins/${enc(login)}/devices/${enc(id)}`),
  /** A device's renewal, locked by wrong codes, open again (a non-guest). */
  unlockDevice: (login: string, id: string) => write<{ ok: boolean }>("POST", `/v1/internal/apps/ir_web/logins/${enc(login)}/devices/${enc(id)}/unlock`),
  /** 签发 for a login there: a one-time link that logs in one more device of it. */
  issue: (login: string) => write<Invite>("POST", "/v1/internal/invites", { login } satisfies NewInvite),
  /** The authenticator: a new secret shown once, bound with a code from it, removed. */
  beginAuthenticator: (login: string) => write<AuthenticatorSetup>("POST", `/v1/internal/apps/ir_web/logins/${enc(login)}/authenticator`),
  confirmAuthenticator: (login: string, code: string) => write<{ ok: boolean }>("PUT", `/v1/internal/apps/ir_web/logins/${enc(login)}/authenticator`, { code } satisfies AuthenticatorCode),
  removeAuthenticator: (login: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/apps/ir_web/logins/${enc(login)}/authenticator`),
  /** What a passkey is on: a device, or "" by the browser it is used in. */
  passkeyDevice: (login: string, id: string, device: Device | "") =>
    write<{ ok: boolean }>("PUT", `/v1/internal/apps/ir_web/logins/${enc(login)}/passkeys/${enc(id)}/device`, { device: device as Device } satisfies PasskeyDevice),
  removePasskey: (login: string, id: string) => write<{ ok: boolean }>("DELETE", `/v1/internal/apps/ir_web/logins/${enc(login)}/passkeys/${enc(id)}`),

  /** GET /v1/internal/usage: the last days' tokens by day, app, agent and model; terminal: one app only; by hour: the last 24 hours'; by weekhour: by weekday and hour; machine: only the sessions at that computer (an executor's app ID). */
  usage: (days: number, terminal?: string, by?: "hour" | "weekhour", machine?: string) => get<Usage>(`/v1/internal/usage?days=${days}${terminal ? `&app=${enc(terminal)}` : ""}${by ? `&by=${by}` : ""}${machine ? `&machine=${enc(machine)}` : ""}`),
  /** GET /v1/internal/quota: each agent's account as last read, its quota windows or its balance. */
  quota: () => get<Quota>("/v1/internal/quota"),
  /** POST /v1/internal/quota/refresh: agent's quota at machine ("" this computer) read now, at most 20 s; the answer is all of it, as quota. */
  quotaRefresh: (agent: Agent, machine = "") => write<Quota>("POST", "/v1/internal/quota/refresh", { agent, ...(machine ? { machine } : {}) } satisfies QuotaRefresh),
  confirms: () => get<Needs>("/v1/internal/needs"),
  /** extra: a secret-set's value, a secret-use's "this session". */
  answerConfirm: (id: string, allow: boolean, extra?: Omit<NeedAnswer, "allow">) => write<NeedReply>("POST", `/v1/internal/needs/${enc(id)}`, { allow, ...extra } satisfies NeedAnswer),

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
};

/** Whether an error is the route not being there (an older daemon, a part turned off): the page
 *  then shows what it can without it. */
export const missing = (e: unknown) => e instanceof ApiError && (e.status === 404 || e.status === 405 || e.status === 501);
/** The thing asked about is not there (422 with a no_such_ code; 404 from an Iridium before 0.2). */
export const notThere = (e: unknown) => e instanceof ApiError && (e.status === 422 || e.status === 404);
