// What the page asks for besides the carried states: this terminal, the agents, the settings, the
// other terminals, the home folder. Each a query; a route an older daemon lacks leaves its part
// empty rather than failing the page. The workspaces and the update are carried on the stream,
// asked for once at first.
import { useQueryClient } from "@tanstack/react-query";
import { useQuery } from "./api/query";
import { useEffect, useMemo, useRef } from "react";
import { api, ApiError, knowMe, missing } from "./api/client";
import { type AgentInfo, type App, type Apps, type LastSaid, type Me, type Session, type Settings, SourceIridium, type UpdateState, type Workspace } from "./api/types.gen";
import type { Machine } from "./machines";
import { sourceOf, type Who } from "./chat/refs";
import { t } from "./i18n";
import { useCarried, useList, useUpdateState } from "./store";
import { setHome } from "./ui";
import { useGuilds } from "./guilds";
import { opened } from "./stream";
import { scratchNamed } from "./tree";
import { isFar } from "./node";
import { knowApps } from "./places";
import { appPrefix, loginID } from "./who";

/** null on a 404: the route is not there. */
const orNone =
  <T,>(f: () => Promise<T>) =>
  async (): Promise<T | null> => {
    try {
      return await f();
    } catch (e) {
      if (missing(e)) return null;
      throw e;
    }
  };

/** The workspaces (folder groups), in their order: as the stream carries them, else as asked for. */
export function useWorkspaces(): { data: Workspace[] | null | undefined } {
  const carried = useGuilds()?.guilds;
  const q = useQuery({ queryKey: ["workspaces"], queryFn: orNone(api.workspaces), staleTime: Infinity, enabled: carried === undefined });
  // The scratch folders' groups named 临时 (· the computer) wherever groups are named (tree.ts).
  const raw = carried ?? q.data;
  const machines = useMachines();
  const scratch = t("nav.scratch");
  const data = useMemo(() => raw && scratchNamed(raw, scratch, machines), [raw, scratch, machines]);
  return { data };
}
export const agentsQ = { queryKey: ["agents"], staleTime: 3_600_000, ...keptQuery("agents", orNone(() => api.agents())) };
/** The kinds of agent to add to channel id: this Iridium's (agentsQ), or, a node's channel, that
 *  node's (docs/link.md "对方 agent 的操作"). */
export const agentsAt = (id: string) => (isFar(id) ? { queryKey: ["agents", id], staleTime: 60_000, queryFn: () => api.agents(id) } : agentsQ);
/** The credentials (GET secrets): names, notes, never values; this machine's own way in alone
 *  (docs/api.md "身份"). The settings' 凭据 (credentials.tsx), its count and the composer's 存为凭据
 *  (chat/savesecret.tsx) read it; asked ahead with the settings (app.tsx loadPanels). */
export const secretsQ = { queryKey: ["secrets"], queryFn: api.secrets, staleTime: 30_000 };
/** One folder's listing (machine: "" this one); prefetched before it is shown (the popover
 *  opening, a row hovered), so the picker opens and steps at its full height instead of a spinner
 *  springing open into the list. "~": the home folder (useHome). */
export const foldersQ = (path: string, machine?: string) => ({ queryKey: ["folders", machine ?? "", path], queryFn: () => api.folders(path, machine), retry: false, staleTime: 10_000 });
/** One's own card: 编辑资料 of one's own card. */
export const selfQ = { queryKey: ["self"], queryFn: () => api.self(), retry: false };
export const useAgents = () => useQuery(agentsQ);
export const useAgent = (a: string) => useAgents().data?.find((x: AgentInfo) => x.agent === a);
/** Iridium's settings: a non-guest's (docs/api.md "身份"); none asked for a guest. */
export const useSettings = () => useQuery({ queryKey: ["settings"], staleTime: 60_000, enabled: manages(useMe().data), ...keptQuery("settings", orNone(api.settings)) });
/** The update: as the stream carries it, else as asked for. */
/** A version as the home shows it: no v, no build, no count past the tag; a beta as it is
 *  (v0.2.121-dev.4+g1a2b: 0.2.121; b.1a2b3c4). */
export const versionShown = (v: string) => v.replace(/^v/, "").replace(/\+.*$/, "").replace(/-dev(\.\d+)*$/, "");

export function useUpdate(): { data: UpdateState | null | undefined } {
  const carried = useUpdateState();
  const q = useQuery({ queryKey: ["update"], queryFn: orNone(api.update), staleTime: 3_600_000, enabled: carried === undefined });
  return { data: carried ?? q.data };
}
/** The home folder, as the folder picker resolves ~: a non-guest's (folders are theirs alone). */
export const useHome = () => useQuery({ ...foldersQ("~"), enabled: manages(useMe().data), select: (f) => (setHome(f.path), f.path) });

/** No one: while /v1/internal/me has not answered, or it refused. It manages nothing and is drawn
 *  as a blank face; this machine's own way in is the person it logged in as (Me.local), told by /me. */
export const NO_ME: Me = { id: "", name: "", app: "", node: "", public: false, usedToday: 0 };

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
    localStorage.setItem(key, JSON.stringify(v));
  } catch {
    // A full or closed store: not kept.
  }
  return v;
}
/** A query kept in this browser too (kumo, 2026-11-27: 管理 and the usage drew empty, then filled
 *  as their answers came): drawn at once from the copy the page before kept, asked afresh at once
 *  all the same, the answer kept again. name: its place in the store. */
export function keptQuery<T>(name: string, fn: () => Promise<T>) {
  const key = `ir:q1:${name}`;
  return {
    queryFn: async () => keep(key, await fn()),
    initialData: () => kept<T>(key),
    initialDataUpdatedAt: 0,
  };
}
// 3: Me.guest (2026-12-02, in place of Me.non-guest); one kept before has none, and a guest's page
// would draw as one not a guest's till the answer came. 5: no owner (2026-12-07): this machine's
// own page is a person by its local login, else no one ("local", no login), who logs in first.
// 6: Me.node (2026-12-10), its people's IDs "<node>/<login>": one kept before has none.
const ME_KEY = "ir:me6";
// who3: no Who.owner (2026-12-07). who4: the IDs whole (docs/node.md "身份", 2026-12-10).
const WHO_KEY = "ir:who4";

/** Who this page is: GET /v1/internal/me, else the gate's session (a person of this node), else no one. */
export const useMe = () =>
  useQuery({
    queryKey: ["me"],
    staleTime: 300_000,
    initialData: () => {
      const me = kept<Me>(ME_KEY);
      if (me) knowMe(me);
      return me;
    },
    initialDataUpdatedAt: 0,
    queryFn: async (): Promise<Me> => {
      // Refused or not there: what the gate says, else no one. The network or the daemon a moment
      // away (no answer, a 5xx) is neither: asked again, not taken for five minutes as no one.
      const away = (e: unknown) => !(e instanceof ApiError) || e.status >= 500;
      const soft = <T,>(e: unknown): T | null => {
        if (away(e)) throw e;
        return null;
      };
      const me = await orNone(api.me)().catch((e) => soft<Me>(e));
      if (me) {
        knowMe(me);
        return keep(ME_KEY, me);
      }
      const s = await orNone(api.gateSession)().catch((e) => soft<Awaited<ReturnType<typeof api.gateSession>>>(e));
      if (s && !s.local) return { ...NO_ME, name: s.name ?? "", web: true, guest: true, public: true };
      return NO_ME;
    },
  });

/** Not a guest (docs/api.md "身份"): this machine's own way in (Me.local, logged in or not), or a
 *  person of this node not in 访客模式; it manages and makes. A guest is shown only what it may do: its channels, speaking there, its own
 *  computers (kumo, 2026-11-30: hidden, not greyed). Not known yet: a guest. */
export const manages = (me?: Me | null) => !!me && (!!me.local || !!me.web) && !me.guest;
/** manages(), of the one looking. */
export const useManages = () => manages(useMe().data);

/** 访客模式 changed while the page is open (docs/api.md "身份"; kumo, 2026-12-02: a login made a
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
    if (counted.current !== undefined && counted.current !== changed) void qc.invalidateQueries({ queryKey: ["me"] });
    counted.current = changed;
  }, [changed, qc]);
  useEffect(() => {
    const again = () => void qc.invalidateQueries({ queryKey: ["me"] });
    opened.add(again);
    return () => void opened.delete(again);
  }, [qc]);
  const me = useMe().data;
  // Who it is and whether a guest: either changed, everything asked as the other is asked again
  // (one kept from before and refused as another: otae-c #551).
  const full = me ? `${manages(me)}:${me.app}/${me.login ?? ""}` : undefined;
  const was = useRef(full);
  useEffect(() => {
    if (full === undefined) return;
    if (was.current !== undefined && was.current !== full) void qc.invalidateQueries({ predicate: (q) => q.queryKey[0] !== "me" });
    was.current = full;
  }, [full, qc]);
}

/** The last count of app changes acted on (useApps). */
let terminalsSeen: number | undefined;

/** The apps (the host and this node's own among them) with their computers, the logins and the unused invites
 *  (GET /v1/internal/apps): what a message's source shows (avatar), the computers new sessions may start at
 *  (machines.tsx) and the settings' apps page. Every caller gets the public part; one that manages,
 *  all (full). */
export function useApps() {
  const me = useMe().data;
  const may = !!me;
  // The stream's count of terminal changes (a Bot's avatar came, one renamed): each new one fetches
  // them again (the user, 2026-11-08: a Bot's avatar did not show till a reload).
  const changed = useCarried<number>("terminals");
  const qc = useQueryClient();
  useEffect(() => {
    if (changed === undefined || changed === terminalsSeen) return;
    const first = terminalsSeen === undefined;
    terminalsSeen = changed; // once for all the hook's users
    if (!first) void qc.invalidateQueries({ queryKey: ["apps"] });
  }, [changed, qc]);
  const q = useQuery({ queryKey: ["apps"], staleTime: 60_000, enabled: may, ...keptQuery("apps", orNone(() => api.apps())) });
  // This Iridium's own name and the others linked here, as kept too: places are written by them
  // (places.ts).
  knowApps(q.data);
  return q;
}

/** The apps and logins at channel id: another Iridium's channel ("<node>/<ch>") asks that node
 *  for its public apps & logins (GET internal/apps?channel=<node>/<ch>, for its + panel). */
export const appsAt = (id: string) => ({ queryKey: ["apps", id], staleTime: 60_000, queryFn: orNone(() => api.apps(id)) });

/** The apps and logins for channel id's + panel: this Iridium's, or, for a node's channel, that
 *  node's (appsAt). */
export function useAppsAt(id: string) {
  const far = isFar(id);
  const local = useApps();
  const remote = useQuery({ ...appsAt(id), enabled: far && manages(useMe().data) });
  return far ? remote : local;
}

/** A computer (k_glossary "电脑"): the host, or an app that paired as one or has said its system.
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

/** Everyone a message may come from, each by its ID (docs/node.md "身份"): the apps (a bot
 *  "<self>/<app>", another Iridium its node's ID) and the host, and the logins (web: a person's
 *  words, a bot's login's too, as in a channel). */
/** None: the same one each time. */
const NO_WHO: Who[] = [];

export function useWhoList(): Who[] {
  const d = useApps().data;
  // Not come yet: the one kept from the page before.
  const was = useMemo(() => kept<Who[]>(WHO_KEY) ?? NO_WHO, []);
  // The same list while the apps are the same: what is drawn from it is not drawn again each time.
  const now = useMemo(() => (d ? [...d.apps.filter((a) => !a.web).map((a) => ({ id: appPrefix(a), name: a.name, avatar: a.avatar, device: a.device, host: a.host, type: a.type })), ...d.logins.map((l) => ({ id: loginID(l, d.apps), name: l.name, avatar: l.avatar, device: l.device, web: true }))] : undefined), [d]);
  useEffect(() => void (now && keep(WHO_KEY, now)), [now]);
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
    return yours(l) ? t("jump.you") : `${l.from}: `;
  };
  return (l?: LastSaid, of?: Pick<Session, "subagent" | "parent" | "workflow">) => l && `${l.role === "user" ? by(l, of) : ""}${l.text}`;
}

export type { Me, Settings, UpdateState, Workspace };
