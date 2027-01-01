// What the page asks for besides the carried states: this terminal, the agents, the settings, the
// other terminals, the home folder. Each a query; a route an older daemon lacks leaves its part
// empty rather than failing the page. The workspaces and the update are carried on the stream,
// asked for once at first.
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { refreshQuery, useQuery, useShared } from "./api/query";
import { useEffect, useMemo, useRef } from "react";
import { api, type Api, ApiError, apiOf, catalogScope, knowMe, missing, serverOf } from "./api/client";
import { carriedAt, useFar, useServer } from "./at";
import { type AgentInfo, type App, type Apps, type LastSaid, type Me, type Session, type Settings, SourceIridium, TypeBot, type UpdateState, type Workspace } from "./api/types.gen";
import type { Machine } from "./machines";
import { sourceOf, type Who } from "./chat/refs";
import { t } from "./i18n";
import { confRows, confShelf } from "./device/store";
import { setCarried, useCarried, useList, useUpdateState } from "./store";
import { setHome } from "./ui";
import { useGuilds } from "./guilds";
import { notifyNodeOpened, opened } from "./stream";
import { scratchNamed } from "./tree";
import { isFar, farNode, NODE_TYPE } from "./node";
import { knowApps } from "./places";
import { appPrefixAt, isBotLogin, loginID } from "./who";

/** null on a 404: the route is not there. */
const orNone =
  <T,>(f: (api: Api) => Promise<T>) =>
  async (at: Api = api): Promise<T | null> => {
    try {
      return await f(at);
    } catch (e) {
      if (missing(e)) return null;
      throw e;
    }
  };

/** A query's fetch, of the server its client is of (server.tsx). */
const asked =
  <T,>(f: (api: Api) => Promise<T>) =>
  ({ client }: { client: QueryClient }) => f(apiOf(client));

/** The workspaces (folder groups), in their order: as the stream carries them, else as asked for. */
const workspacesQ = { queryKey: ["workspaces"], queryFn: asked((api) => api.workspaces()), staleTime: Infinity };
export function useWorkspaces(): { data: Workspace[] | null | undefined } {
  const carried = useGuilds()?.guilds;
  const q = useShared<Workspace[]>({ ...workspacesQ, enabled: carried === undefined });
  // The scratch folders' groups named 临时 (· the computer) wherever groups are named (tree.ts).
  const raw = carried ?? q.data;
  const machines = useMachines();
  const scratch = t("nav.scratch");
  const data = useMemo(() => raw && scratchNamed(raw, scratch, machines), [raw, scratch, machines]);
  return { data };
}
export const agentsQ = { queryKey: ["agents"], staleTime: 3_600_000, ...keptQuery("agents", orNone((api) => api.agents())) };
/** The kinds of agent to add to channel id: this Iridium's (agentsQ), or, a node's channel, that
 *  node's (docs/link.md "对方 agent 的操作"). */
export const agentsAt = (id: string) => (isFar(id) ? { queryKey: ["agents", catalogScope(id)], staleTime: 60_000, ...keptQuery(`agents:${catalogScope(id)}`, (api) => api.agents(id)) } : agentsQ);
/** The credentials (GET secrets): names, notes, never values; this machine's own way in alone
 *  (docs/access.md "成员"). The settings' 凭据 (credentials.tsx), its count and the composer's 存为凭据
 *  (chat/savesecret.tsx) read it; asked ahead with the settings (app.tsx loadPanels). */
export const secretsQ = { queryKey: ["secrets"], queryFn: asked((api) => api.secrets()), staleTime: 30_000 };
/** Hosts reachable for live ICU screen preview (probed by the server; empty when unsupported). */
export const cuHostsQ = { queryKey: ["cuHosts"] as const, queryFn: async () => (await orNone(() => api.cuHosts())()) ?? [], staleTime: 15_000 };
/** One folder's listing (machine: "" this one); prefetched before it is shown (the popover
 *  opening, a row hovered), so the picker opens and steps at its full height instead of a spinner
 *  springing open into the list. "~": the home folder (useHome). */
export const foldersQ = (path: string, machine?: string) => ({ queryKey: ["folders", machine ?? "", path], queryFn: () => api.folders(path, machine), retry: false, staleTime: 10_000 });
/** One's own card: 编辑资料 of one's own card. */
export const selfQ = { queryKey: ["self"], queryFn: () => api.self(), retry: false };
export const useAgents = () => useQuery(agentsQ);
export const useAgent = (a: string) => useAgents().data?.find((x: AgentInfo) => x.agent === a);
/** Iridium's settings: a non-guest's (docs/access.md "成员"); none asked for a guest. */
export const settingsQ = { queryKey: ["settings"], staleTime: 60_000, ...keptQuery("settings", orNone((api) => api.settings())) };
export const useSettings = () => useQuery({ ...settingsQ, enabled: canUseHost(useMe().data) });
/** The update: as the stream carries it, else as asked for. */
/** A version as the home shows it: no v, no build, no count past the tag; a beta as it is
 *  (v0.2.121-dev.4+g1a2b: 0.2.121; b.1a2b3c4). */
export const versionShown = (v: string) => v.replace(/^v/, "").replace(/\+.*$/, "").replace(/-dev(\.\d+)*$/, "");

export const updateQ = { queryKey: ["update"], queryFn: asked(orNone((api) => api.update())), staleTime: 3_600_000 };
export function useUpdate(): { data: UpdateState | null | undefined; isPending: boolean } {
  const carried = useUpdateState();
  const q = useQuery({ ...updateQ, enabled: carried === undefined });
  return { data: carried ?? q.data, isPending: carried === undefined && q.isPending };
}
/** The home folder, as the folder picker resolves ~: a non-guest's (folders are theirs alone). */
export const useHome = () => useQuery({ ...foldersQ("~"), enabled: canUseHost(useMe().data), select: (f) => (setHome(f.path), f.path) });

/** No one: while /v1/internal/me has not answered, or it refused. It manages nothing and is drawn
 *  as a blank face; this machine's own way in is the person it logged in as (Me.local), told by /me. */
export const NO_ME: Me = { id: "", name: "", app: "", node: "", public: false, usedToday: 0, bash: false, admin: false };

/** What this browser kept from the page before, for its first draw: who this is, whose faces the
 *  messages have. A channel is drawn from this device's copy at once as the page loads; without
 *  these it was drawn as the host's, everyone's words on the left under a letter, till the two
 *  answered (kumo, 2026-11-25). No more than names and faces; asked for afresh at once. */
function kept<T>(key: string): T | undefined {
  try {
    const v = localStorage.getItem(key);
    return v ? (JSON.parse(v) as T) : undefined;
  } catch {
    return undefined;
  }
}
function keep<T>(key: string, v: T): T {
  try {
    const raw = JSON.stringify(v);
    if (localStorage.getItem(key) !== raw) localStorage.setItem(key, raw);
  } catch {
    // A full or closed store: not kept.
  }
  return v;
}
// The queries kept in this browser (keptQuery): in the device's database, a row each ("conf",
// key "q:<name>"), all read into answers before the first frame (main.tsx loadQueries) so a
// query's first draw has its copy; a row written only when its answer changed. Not localStorage
// (2026-12-18): the macOS WebKit never checkpoints a localStorage WAL while the app is open, and
// these, some hundreds of KB asked again every few seconds, stayed on disk whole each time.
const Q = "q:";
/** Where they were kept before 2026-12-18: moved into the database once, and let go. */
const LEGACY_Q = "ir:q1:";
/** Each query's answer as last kept, JSON, by name. */
const answers = new Map<string, string>();
type QueryShelf = { all(): Promise<[string, string][]>; put(name: string, raw: string): Promise<void> };
let queries: QueryShelf = { all: () => confRows(Q), put: (name, raw) => confShelf(Q + name).put(raw) };
/** The shelf used from now on, nothing read from it yet (tests). */
export function setQueryShelf(s: QueryShelf) {
  queries = s;
  answers.clear();
}

const LEGACY_WHO_KEYS = ["ir:who1", "ir:who2", "ir:who3"] as const;
export function dropLegacyWhoKeys() {
  if (typeof localStorage === "undefined") return;
  for (const k of LEGACY_WHO_KEYS) {
    try {
      localStorage.removeItem(k);
    } catch {}
  }
}
dropLegacyWhoKeys();

/** Reads what is kept (main.tsx, before the first frame), an older build's copies moved in; an
 *  answer kept here meanwhile is left. */
export async function loadQueries() {
  dropLegacyWhoKeys();
  const legacy: [string, string][] = [];
  try {
    for (let i = localStorage.length - 1; i >= 0; i--) {
      const k = localStorage.key(i);
      if (!k?.startsWith(LEGACY_Q)) continue;
      const v = localStorage.getItem(k);
      localStorage.removeItem(k);
      if (v !== null) legacy.push([k.slice(LEGACY_Q.length), v]);
    }
  } catch {}
  const from = queries;
  const rows = await from.all().catch(() => []);
  if (from !== queries) return;
  for (const [name, raw] of rows) if (!answers.has(name)) answers.set(name, raw);
  for (const [name, raw] of legacy) if (!answers.has(name)) (answers.set(name, raw), void from.put(name, raw).catch(() => {}));
}

/** A query kept in this browser too (kumo, 2026-11-27: 管理 and the usage drew empty, then filled
 *  as their answers came): drawn at once from the copy the page before kept, asked afresh at once
 *  all the same, the answer kept again (when it changed). name: its place in the store. */
export function keepQuery<T>(name: string, v: T): T {
  let raw: string | undefined;
  try {
    raw = JSON.stringify(v);
  } catch {
    return v;
  }
  if (raw === undefined || answers.get(name) === raw) return v;
  answers.set(name, raw);
  void queries.put(name, raw).catch(() => {});
  return v;
}
export function keptQuery<T>(name: string, fn: (api: Api) => Promise<T>) {
  return {
    // A linked Iridium's, in its settings (server.tsx), is kept there, never as this one's.
    queryFn: async ({ client }: { client: QueryClient }) => {
      const v = await fn(apiOf(client));
      return serverOf(client) ? v : keepQuery(name, v);
    },
    initialData: (): T | undefined => {
      const raw = answers.get(name);
      if (raw === undefined) return undefined;
      try {
        return JSON.parse(raw) as T;
      } catch {
        return undefined;
      }
    },
    initialDataUpdatedAt: 0,
  };
}
// Host management and machine access are now independent.
const ME_KEY = "ir:me7";
// who3: no Who.owner (2026-12-07). who4: the IDs whole (docs/node.md "身份", 2026-12-10).
const WHO_KEY = "ir:who4";

/** Who this page is: GET /v1/internal/me, else the gate's session (a person of this node), else no one. */
export const meQ = {
  queryKey: ["me"],
  staleTime: 300_000,
  initialData: () => {
    const me = kept<Me>(ME_KEY);
    if (me) knowMe(me);
    return me;
  },
  initialDataUpdatedAt: 0,
  queryFn: async ({ client }: { client: QueryClient }): Promise<Me> => {
    // On a linked Iridium's settings page: what this login is there, by its name and face here.
    if (serverOf(client)) {
      const [me, here] = await Promise.all([apiOf(client).me(), api.me()]);
      return { ...me, name: here.name, avatar: here.avatar };
    }
    // Refused or not there: what the gate says, else no one. The network or the daemon a moment
    // away (no answer, a 5xx) is neither: asked again, not taken for five minutes as no one.
    const away = (e: unknown) => !(e instanceof ApiError) || e.status >= 500;
    const soft = <T,>(e: unknown): T | null => {
      if (away(e)) throw e;
      return null;
    };
    const me = await orNone(() => api.me())().catch((e) => soft<Me>(e));
    if (me) {
      knowMe(me);
      return keep(ME_KEY, me);
    }
    const s = await orNone(() => api.gateSession())().catch((e) => soft<Awaited<ReturnType<typeof api.gateSession>>>(e));
    if (s && !s.local) return { ...NO_ME, name: s.name ?? "", web: true, public: true };
    return NO_ME;
  },
};
export const useMe = () => useShared<Me>(meQ);
/** useMe with how the asking goes. */
export const useMeQuery = () => useQuery(meQ);

/** What the server's adminBash lets through (routes_apps.go): an admin alone. A member given a
 *  Harness has the host's shell and files (canUseHost), not what manages this Iridium. */
export const adminBash = (me?: Me | null) => !!(me?.admin && me?.bash);
export const isMaster = (me?: Me | null) => !!(me?.master || me?.local);
export const manages = (me?: Me | null) => !!me?.admin;
/** m is a computer of my own: its groups' names, colours and pictures are mine to change. */
export const ownsComputer = (me?: Pick<Me, "login"> | null, m?: Pick<Machine, "owner"> | null) => !!me?.login && m?.owner?.id === me.login;
export const canUseHost = (me?: Me | null) => !!(me?.admin || me?.bash);
export const canUseAll = (me?: Partial<Pick<Me, "all" | "admin" | "bash" | "master">> | null) => !!(me?.all || me?.admin || me?.bash || me?.master);
export const useHostAccess = () => canUseHost(useMe().data);
export function useCUAccess(): boolean {
  const host = useHostAccess();
  const hasPc = useMachines().length > 0;
  const phones = useQuery({ ...phonesEntryQ, enabled: !host && hasPc }).data;
  return host || (hasPc && !!phones?.phones.some((p) => p.use));
}
export const useAllAccess = () => canUseAll(useMe().data);

/** 访客模式 changed while the page is open (docs/access.md "成员"; kumo, 2026-12-02: a login made a
 *  guest and not again 16 s later drew as a guest's till reloaded, its "me" kept five minutes):
 *  who this is is asked again as the stream's count of app changes moves (such a change moves
 *  it) and as the stream opens again; once it says otherwise, everything asked for as the other
 *  is asked again. The stream sends its states again itself (the server begins its WATCH again). */
export function useGuestFollow() {
  const qc = useQueryClient();
  const changed = useCarried<number>("terminals");
  const counted = useRef(changed);
  useEffect(() => {
    if (changed === undefined) return;
    if (counted.current !== undefined && counted.current !== changed) void refreshQuery(qc, ["me"]);
    counted.current = changed;
  }, [changed, qc]);
  useEffect(() => {
    const again = (node?: string) => {
      if (node) return;
      void refreshQuery(qc, ["me"]);
    };
    opened.add(again);
    return () => void opened.delete(again);
  }, [qc]);
  const me = useMe().data;
  const binds = useCarried<{ binds?: { here: string; state: string; name: string; avatar?: string }[] }>("binds")?.binds;
  const bindStamp = useMemo(() => {
    if (!me?.id || !binds) return undefined;
    const mine = binds.filter((b) => b.state === "bound" && b.here === me.id);
    const first = mine[0];
    return `${mine.length}:${first?.name ?? ""}:${first?.avatar ?? ""}`;
  }, [binds, me?.id]);
  const wasBind = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (bindStamp === undefined || !me?.id || !binds) return;
    const first = binds.find((b) => b.state === "bound" && b.here === me.id);
    if (first) {
      if (me.name !== first.name || (me.avatar ?? "") !== (first.avatar ?? "")) {
        qc.setQueryData<Me>(["me"], (cur) => cur && { ...cur, name: first.name, avatar: first.avatar });
        qc.setQueryData<Apps>(["apps"], (cur) =>
          cur && {
            ...cur,
            logins: (cur.logins ?? []).map((l) => (l.app === me.node && l.id === me.login ? { ...l, name: first.name, avatar: first.avatar } : l)),
          },
        );
      }
    } else if (wasBind.current && !wasBind.current.startsWith("0:")) {
      qc.setQueryData<Me>(["me"], (cur) => cur && { ...cur, name: cur.ownName || cur.name, avatar: cur.ownAvatar });
      qc.setQueryData<Apps>(["apps"], (cur) =>
        cur && {
          ...cur,
          logins: (cur.logins ?? []).map((l) => (l.app === me.node && l.id === me.login ? { ...l, name: l.ownName || l.name, avatar: l.ownAvatar } : l)),
        },
      );
    }
    wasBind.current = bindStamp;
  }, [bindStamp, binds, me?.avatar, me?.id, me?.login, me?.name, me?.node, qc]);
  // Who it is and whether a guest: either changed, everything asked as the other is asked again
  // (one kept from before and refused as another: otae-c #551).
  const full = me ? `${me.admin}:${me.bash}:${me.all}:${me.master}:${me.guilds}:${me.harness}:${me.app}/${me.login ?? ""}` : undefined;
  const was = useRef(full);
  useEffect(() => {
    if (full === undefined) return;
    if (was.current !== undefined && was.current !== full) void qc.invalidateQueries({ predicate: (q) => q.queryKey[0] !== "me" });
    else if (was.current === undefined && me?.login) void qc.invalidateQueries({ queryKey: ["favorites"] });
    was.current = full;
  }, [full, me?.login, qc]);
}

export const appsQ = { queryKey: ["apps"], staleTime: 60_000, ...keptQuery("apps", orNone((api) => api.apps())) };
export const isTransientPhoneListError = (e: unknown): boolean => {
  if (e instanceof ApiError) return e.status >= 502 && e.status <= 504;
  if ((e as { name?: unknown } | null)?.name === "AbortError") return false;
  return true;
};
export const phonesQ = {
  queryKey: ["phones"] as const,
  queryFn: asked((api) => api.phones()),
  staleTime: 10_000,
  meta: { inside: true },
  retry: (failureCount: number, err: unknown) => failureCount < 5 && isTransientPhoneListError(err),
  retryDelay: (attemptIndex: number) => [1000, 2000, 3000, 5000, 6000][attemptIndex] ?? 6000,
};
export const phonesEntryQ = { ...phonesQ, staleTime: 5 * 60_000, refetchOnWindowFocus: false };
export const phonesAhead = (qc: QueryClient) => void qc.prefetchQuery(phonesQ);
const appsOff = { ...appsQ, enabled: false };
/** A linked Iridium's folder groups and what waits on a person there, as its stream would carry
 *  them (store.ts useCarried in its settings). */
export const farGuildsQ = {
  queryKey: ["guilds"],
  staleTime: 10_000,
  queryFn: async ({ client }: { client: QueryClient }) => tellFar(client, "guilds", await apiOf(client).guilds()),
};
export const farNeedsQ = {
  queryKey: ["needs"],
  staleTime: 10_000,
  queryFn: async ({ client }: { client: QueryClient }) => tellFar(client, "needs", await apiOf(client).confirms()),
};
const tellFar = <T,>(client: QueryClient, key: string, v: T): T => (setCarried(carriedAt(serverOf(client), key), v), v);
/** The last count of app changes acted on (useApps). */
let terminalsSeen: number | undefined;
/** Last known online state of each linked node (iridium app), to fire opened(node) on offline->online. */
const lastNodeOnline = new Map<string, boolean>();
/** Last seen peer Link Harness grants on each ["apps"] cache entry, so peer Harness changes refresh ["agents"]. */
const lastPeerHarness = new WeakMap<object, string>();

/** The apps (the host and this node's own among them) with their computers, the logins and the unused invites
 *  (GET /v1/internal/apps): what a message's source shows (avatar), the computers new sessions may start at
 *  (machines.tsx) and the settings' apps page. Every caller gets the public part; one that manages,
 *  all (full). */
export function useApps() {
  const may = !!useMe().data;
  return useAppsFollowed(useShared<Apps | null>(may ? appsQ : appsOff));
}
/** useApps with how the asking goes. */
export function useAppsQuery() {
  const may = !!useMe().data;
  return useAppsFollowed(useQuery(may ? appsQ : appsOff));
}
function useAppsFollowed<Q extends { data: Apps | null | undefined }>(q: Q): Q {
  const far = useFar();
  // The stream's count of terminal changes (a Bot's avatar came, one renamed): each new one fetches
  // them again (the user, 2026-11-08: a Bot's avatar did not show till a reload).
  const changed = useCarried<number>("terminals");
  const qc = useQueryClient();
  useEffect(() => {
    if (changed === undefined || changed === terminalsSeen) return;
    const first = terminalsSeen === undefined;
    terminalsSeen = changed; // once for all the hook's users
    if (first) return;
    void refreshQuery(qc, ["apps"]);
    // The rosters with them: a login that joined has its row there, else its card shows no rights.
    void refreshQuery(qc, ["machineAccess"]);
    void refreshQuery(qc, ["phones"]);
  }, [changed, qc]);
  // Notify opened(node) once when a linked node transitions from offline to online, and refresh
  // ["agents"] when a peer's Link Harness grant for this caller changes.
  useEffect(() => {
    if (far || !q.data?.apps) return;
    for (const a of q.data.apps) {
      if (a.type !== NODE_TYPE) continue;
      const was = lastNodeOnline.get(a.id);
      lastNodeOnline.set(a.id, a.online);
      if (was === false && a.online) notifyNodeOpened(a.id);
    }
    const entry = qc.getQueryCache().find({ queryKey: ["apps"], exact: true });
    if (entry) {
      const next = q.data.apps.filter((a) => a.linkGrant).map((a) => `${a.id}:${a.linkGrant?.harness}`).join("|");
      const was = lastPeerHarness.get(entry);
      lastPeerHarness.set(entry, next);
      if (was !== undefined && was !== next) {
        void qc.invalidateQueries({ queryKey: ["agents"] });
      }
    }
  }, [q.data, far, qc]);
  // This Iridium's own name and the others linked here, as kept too: places are written by them
  // (places.ts).
  if (!far) knowApps(q.data);
  return q;
}

/** The apps and logins at channel id: another Iridium's channel ("<node>/<ch>") asks that node
 *  for its public apps & logins (GET internal/apps?channel=<node>/<ch>, for its + panel). */
export const appsAt = (id: string) => ({ queryKey: ["apps", catalogScope(id)], staleTime: 60_000, ...keptQuery(`apps:${catalogScope(id)}`, orNone((api) => api.apps(id))) });

/** The apps and logins for channel id's + panel: this Iridium's, or, for a node's channel, that
 *  node's (appsAt). */
export function useAppsAt(id: string) {
  const far = isFar(id);
  const local = useApps();
  const host = canUseHost(useMe().data);
  const grant = local.data?.apps.find((a) => a.id === farNode(id))?.linkGrant;
  const enabled = far && (grant === undefined ? host : !!grant.bash);
  const remote = useQuery({ ...appsAt(id), enabled });
  return far ? { data: enabled ? remote.data : undefined, isLoading: remote.isLoading } : { ...local, isLoading: false };
}

/** A computer (docs/node.md "四样东西"): the host, or an app that paired as one or has said its system.
 *  Not among a channel's people: it is not invited (the owner, 2026-11-14). */
export const isComputer = (a: Pick<App, "host" | "computer" | "type">) => !!a.host || !!a.computer || a.type === "computer";

const NO_MACHINES: Machine[] = [];
const machinesOf = new WeakMap<Apps, { all: Machine[]; paired: Machine[] }>();
/** The computers seen connected since the page opened (machines.tsx useLate's now). */
const seenOnline = new Set<string>();
/** Computer id has been seen connected since the page opened: one gone since may be gone a moment;
 *  one never seen so was gone as the page opened. */
export const wasOnline = (id: string) => seenOnline.has(id);
/** The apps' computers as the page's machines (machines.tsx): connected or not. Set includeHost to
 *  include Iridium. */
export function useMachines(includeHost = false): Machine[] {
  const d = useApps().data;
  if (!d) return NO_MACHINES;
  let ms = machinesOf.get(d);
  if (!ms) {
    const all = d.apps
      .filter((a) => a.computer)
      .map((a) => ({ ...a.computer!, id: a.host ? "" : a.id, name: a.name, avatar: a.avatar, online: a.online, owner: a.owner }))
      .sort((a, b) => a.name.toLowerCase().localeCompare(b.name.toLowerCase()));
    ms = { all, paired: all.filter((m) => m.id) };
    machinesOf.set(d, ms);
    for (const m of all) if (m.online) seenOnline.add(m.id);
  }
  return includeHost ? ms.all : ms.paired;
}

/** Everyone a message may come from, each by its ID (docs/node.md "身份"): the apps (another
 *  Iridium its node's ID) and the host, and the logins (web: a person's words, a Bot's too, as in a
 *  channel). */
/** None: the same one each time. */
const NO_WHO: Who[] = [];

export function useWhoList(): Who[] {
  const d = useApps().data;
  const server = useServer();
  // Not come yet: the one kept from the page before.
  const was = useMemo(() => (server ? undefined : kept<Who[]>(WHO_KEY)) ?? NO_WHO, [server]);
  // The same list while the apps are the same: what is drawn from it is not drawn again each time.
  // A Bot is its login: its mark a robot, no device; its colour its app's.
  const now = useMemo(() => {
    if (!d) return undefined;
    const color = new Map(d.apps.flatMap((a) => (a.color ? [[a.id, a.color] as const] : [])));
    const tint = (app?: string) => (app && color.get(app) ? { color: color.get(app) } : {});
    return [
      ...d.apps.filter((a) => !a.web && a.type !== TypeBot).map((a) => ({ id: appPrefixAt(a, server || undefined), name: a.name, avatar: a.avatar, device: a.device, host: a.host, type: a.type })),
      ...d.logins.map((l) => ({ id: loginID(l, server || undefined), name: l.name, avatar: l.avatar, ...(isBotLogin(l.id) ? { type: TypeBot } : { device: l.device, web: true }), ...tint(l.app) })),
    ];
  }, [d, server]);
  useEffect(() => void (now && !server && keep(WHO_KEY, now)), [now, server]);
  return now ?? was;
}

/** The last thing said, on one line: yours after 你：, another's after its name. Yours: this
 *  login's; one none tagged (but in a subagent) is the machine's, no one's. An agent's (a subagent's prompt, another session's
 *  ir) goes by that session's name, as the chat's letter does (sourceOf). of: the session it is in. */
export function useSaidLine() {
  const terminals = useWhoList();
  const sessions = useList() ?? [];
  const me = useMe().data ?? NO_ME;
  // By the sender's ID where the transcript has it: a name is unique only among the apps, or among
  // this node's people. Yours: this login's; the machine's own words (no tag, the node's row, old
  // rows' "local", 主机, 本机) no one's (kumo, 2026-11-16: every login's was 你).
  const mine = (x: Who) => !!me.id && x.id === me.id;
  const yours = (l: LastSaid) => {
    const e = l.fromTerminal && terminals.find((x) => x.id === l.fromTerminal);
    if (e) return !e.host && mine(e);
    if (!!me.id && l.fromTerminal === me.id) return true;
    if (!l.from || l.fromTerminal === "local" || l.from === "Iridium" || l.from === "主机" || l.from === "本机") return false;
    return !l.fromTerminal && terminals.some((x) => x.name === l.from && mine(x));
  };
  const by = (l: LastSaid, of?: Pick<Session, "subagent" | "parent" | "workflow">) => {
    // Iridium's own (a relay under its tag, else its own line).
    if (l.fromTerminal === SourceIridium) return `${l.from || "Iridium"}: `;
    if ((!l.from && of?.subagent) || /^(?:ir|session):/.test(l.from ?? "")) {
      const src = sourceOf(l.from, undefined, me, terminals, sessions, [], of);
      return src.kind === "letter" && src.name ? `${src.name}: ` : "";
    }
    return yours(l) ? t("jump.you") : l.from ? `${l.from}: ` : "";
  };
  return (l?: LastSaid, of?: Pick<Session, "subagent" | "parent" | "workflow">) => {
    const text = l?.text.trim();
    return text ? `${l!.role === "user" ? by(l!, of) : ""}${text}` : undefined;
  };
}

export type { Me, Settings, UpdateState, Workspace };
