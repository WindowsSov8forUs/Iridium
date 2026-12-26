// A channel's people as its members' list and the new session's page edit them
// (docs/channels.md), pure for tests: member strings, by ID (docs/node.md "身份"): "*" everyone,
// "<app>/*" all of a node's people, "<app>/<login>" one login, app its node; a Bot by its ID alone
// ("<node>/bot:<id>": neither "*" nor "<node>/*" brings it in).
import type { ChannelMembers } from "../../api/types.gen";
import { isFar } from "../../node";
import { isBotID, isBotLogin, who } from "../../who";

export const EVERYONE = "*";
export const appAll = (app: string) => `${app}/*`;
export const loginOf = (app: string, login: string) => `${app}/${login}`;
/** p names app's logins (one, or all); a Bot is no app's. */
const ofApp = (p: string, app: string) => p.startsWith(`${app}/`) && !isBotID(p);
/** The app a login's or an app's all's entry is of, as its IDs begin (who.ts appPrefix): what is before its last "/". */
const appPart = (p: string) => p.slice(0, Math.max(0, p.lastIndexOf("/")));

/** Whether the people are everyone: none named, or "*" among them. */
export const everyone = (people: string[]) => !people.length || people.includes(EVERYONE);

/** A channel's people as its members say them: those that are no agent's (who.ts: a node's agent
 *  neither). On a far channel, far (from farPeopleOf) carries the node's raw people entries;
 *  falling back to apps/logins when absent. */
export const peopleOf = (m?: Partial<Pick<ChannelMembers, "channel" | "members" | "apps" | "logins">>, far?: string[]): string[] => {
  if (far !== undefined) return far;
  if (m?.channel && isFar(m.channel)) {
    const apps = m.apps ?? [];
    const whole = new Set(apps.filter((a) => a.whole).map((a) => a.id));
    return [...apps.filter((a) => a.whole).map((a) => a.member), ...(m.logins ?? []).filter((l) => !whole.has(l.app)).map((l) => l.member)];
  }
  return (m?.members ?? []).filter((x) => !x.session && who(x).kind !== "agent").map((x) => x.member);
};

/** A member brought in by its own name alone (a guest: docs/access.md "成员", its name among a
 *  channel's people gives it the channel; everyone or its app's all do not). None: no such one. */
export type Apart = (member: string) => boolean;
const none: Apart = () => false;

/** Whether login of app is among people: named, or its app's all are (one apart: named). */
export const hasLogin = (people: string[], app: string, login: string, apart: Apart = none) => people.includes(loginOf(app, login)) || (!apart(loginOf(app, login)) && (everyone(people) || people.includes(appAll(app))));
/** Whether all of app's logins are among people. */
export const hasApp = (people: string[], app: string) => everyone(people) || people.includes(appAll(app));

/** How many people these are, as the members' key counts them: each of logins (app: as its IDs
 *  begin, who.ts appPrefix) among them once (an app's all: its logins; everyone: all of logins); an entry that names
 *  none of logins (the host, an app with no login) is one. */
export function peopleCount(people: string[], logins: { app: string; id: string }[]): number {
  const named = logins.filter((l) => hasLogin(people, l.app, l.id)).length;
  if (everyone(people)) return named;
  const other = people.filter((p) => {
    const app = appPart(p), login = p.slice(app.length + 1);
    return !logins.some((l) => l.app === app && (login === "*" || l.id === login));
  });
  return named + other.length;
}

/** people with me kept among them (unless everyone is, or me's app's all are). */
export function keepMe(people: string[], me?: string): string[] {
  if (!me || everyone(people) || people.includes(me) || people.includes(appAll(appPart(me)))) return people;
  return [...people, me];
}

/** An app's all turned on or off: on, its single logins go (they are among its all); off, none of
 *  the app's stay but me. */
export function setApp(people: string[], app: string, on: boolean, me?: string, apart: Apart = none): string[] {
  // On, the names of those apart stay: its all does not bring them in.
  const rest = people.filter((p) => p !== EVERYONE && p !== appAll(app) && (!ofApp(p, app) || (on && apart(p))));
  return keepMe(on ? [...rest, appAll(app)] : rest, me);
}

/** A login turned on or off. logins: its app's logins, by id: turned off while its app's all are
 *  in, the others are named one by one. me is never turned off. */
export function setLogin(people: string[], app: string, login: string, on: boolean, logins: string[], me?: string): string[] {
  const it = loginOf(app, login);
  if (!on && it === me) return people;
  let next = people.filter((p) => p !== EVERYONE && p !== it);
  if (on) next = next.includes(appAll(app)) ? next : [...next, it];
  else if (next.includes(appAll(app))) next = [...next.filter((p) => p !== appAll(app)), ...logins.filter((l) => l !== login).map((l) => loginOf(app, l))];
  return keepMe(next, me);
}

/** people with everyone spelled out: each listed app's all. */
const spelled = (people: string[], apps: string[]) => (everyone(people) ? apps.map(appAll) : people);
/** people as few as they say: an app whose logins are all named, its all; every listed app's
 *  all, everyone. */
function gathered(people: string[], apps: string[], loginsOf: (app: string) => string[], apart: Apart = none): string[] {
  let out = people;
  // Those apart are never gathered into an all: their names stay as they are.
  for (const a of apps) {
    const ls = loginsOf(a).filter((l) => !apart(loginOf(a, l)));
    if (ls.length && !out.includes(appAll(a)) && ls.every((l) => out.includes(loginOf(a, l)))) out = [...out.filter((p) => !ofApp(p, a) || apart(p)), appAll(a)];
  }
  return apps.length && apps.every((a) => out.includes(appAll(a))) && !out.some(apart) ? [EVERYONE] : out;
}

/** A login's chip pressed (the new session's people, lit or not): everyone is each app's all
 *  first, and all lit is everyone again. apps: those listed; loginsOf: an app's logins, by id. */
export const pressLogin = (people: string[], apps: string[], loginsOf: (app: string) => string[], app: string, login: string, me?: string, apart: Apart = none) => {
  // One apart: its own name in or out, the rest as they are.
  const it = loginOf(app, login);
  if (apart(it)) return people.includes(it) ? people.filter((p) => p !== it) : [...spelled(people, apps), it];
  return gathered(setLogin(spelled(people, apps), app, login, !hasLogin(people, app, login, apart), loginsOf(app).filter((l) => !apart(loginOf(app, l))), me), apps, loginsOf, apart);
};

/** An app's 全选 pressed: all its logins in, or (all in already) none but me. */
export const pressApp = (people: string[], apps: string[], loginsOf: (app: string) => string[], app: string, me?: string, apart: Apart = none) =>
  gathered(setApp(spelled(people, apps), app, !hasApp(people, app), me, apart), apps, loginsOf, apart);

/** A seat's login (internal/link/seat.go): an agent of another Iridium in one channel, no row of
 *  what that Iridium shares. */
export const isSeat = (login: string) => /^.+~[a-z0-9]{6}(~all|~u[0-9a-f]{8})?$/.test(login);

const AGENT_KINDS = new Set(["claude", "codex", "pi", "dsh", "agy", "opencode"]);

/** Whether login id of a Link app ("iridium") represents a peer person rather than a shared agent
 *  kind, a peer agent session ("agent:*"), a channel script ("script:*"), or a legacy seat. */
export const isLinkPerson = (login: string) =>
  !!login && !login.startsWith("agent:") && !login.startsWith("script:") && !isBotLogin(login) && !AGENT_KINDS.has(login) && !isSeat(login);
