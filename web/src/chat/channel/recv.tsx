// The senders a channel's subscriptions may name (docs/channels.md "订阅事件"), each with its name
// and face, and an agent's subscriptions in a few words. The entries, by ID (docs/node.md "身份"):
// "*" every person, a node's people ("<node>/*"), a bot's logins ("<node>/<app>/*"; an app of one
// login is the app alone, docs/前端设计规范.md "一个登录的应用合成一行"), a login, another agent.
import { UsersRound } from "lucide-react";
import type { ReactNode } from "react";
import type { App, ChannelApp, ChannelLogin, Trigger } from "../../api/types.gen";
import { useApps } from "../../data";
import { t } from "../../i18n";
import { NODE_TYPE } from "../../node";
import { agentName, Avatar, PeerFace } from "../../ui";
import { Face, MemberFace } from "./face";
import { useMembers } from "./gate";
import { personName } from "./lib";
import { usePeople } from "./person";
import { localSession, loginID, who } from "../../who";
import { isFar } from "../../node";
import { ANY_AGENT, EVENTS, recvWhole, triggerLine, type CronWords, type RecvWords, type TriggerWords } from "./scripts";

export type RecvOption = { entry: string; label: string; face: ReactNode };
export type RecvApp = { id: string; name: string; face: ReactNode; node?: boolean; direct?: string; all?: string; logins: RecvOption[] };
export type RecvGroups = { main: RecvOption[]; apps: RecvApp[] };

export type RecvLogin = { entry: string; name: string; avatar?: string; node?: string };
export type RecvAppEntry = { id: string; name: string; node?: boolean; avatar?: string; type?: string; direct?: string; all?: string; logins: RecvLogin[] };
export type RecvSplit = { webLogins: RecvLogin[]; apps: RecvAppEntry[] };

/** Splits a channel's people, the apps and logins among them as its Iridium gives them with its
 *  members (ChannelMembers.apps, logins: this Iridium's channel and another's alike), into web
 *  logins (rows of 唤醒 as they are; "<node>/*" itself is dropped as it duplicates 全体成员) and the
 *  other apps, each a row of its own after the people and agents (kumo, 2026-12-08: no Satori
 *  page): ticked by a press when at most one login of it is in the channel, else its logins
 *  unfolded under it; a Link (another Iridium) is one row, all of it. Pure, for tests. */
export function splitRecvPeople(apps: ChannelApp[], logins: ChannelLogin[]): RecvSplit {
  const webLogins: RecvLogin[] = [];
  const outApps: RecvAppEntry[] = [];
  for (const a of apps) {
    const appLogins = logins.filter((l) => l.app === a.id).map((l) => ({ entry: l.member, name: l.name, avatar: l.avatar, node: l.node }));
    if (a.web) {
      webLogins.push(...appLogins);
      continue;
    }
    const app = { id: a.id, name: a.name, avatar: a.avatar, type: a.type };
    // Another Iridium (a Link, docs/node.md): one row, its name, all who speak from it
    // ("<node>/*": its people's words come as "<node>/<login>"; kumo, 2026-12-08).
    if (a.type === NODE_TYPE) outApps.push({ ...app, node: true, direct: a.member, logins: [] });
    else if (appLogins.length <= 1) outApps.push({ ...app, direct: a.whole ? a.member : appLogins[0]!.entry, logins: [] });
    else outApps.push({ ...app, all: a.whole ? a.member : undefined, logins: appLogins });
  }
  return { webLogins, apps: outApps };
}

export const recvWords = (): RecvWords => ({ at: t("channel.recvAt"), all: t("channel.recvEveryone"), sep: t("channel.what.sep"), n: t("channel.recvCount") });

/** What a receive set of channel may name, split into main (everyone, web logins, other agents)
 *  and apps (the Bots and Links, after them in WakeList). skip: the agent whose set it is (its
 *  member). */
export function useRecvGroups(channel: string, skip?: string): RecvGroups {
  const members = useMembers(channel);
  const split = splitRecvPeople(members?.apps ?? [], members?.logins ?? []);
  const loginFace = (l: RecvLogin) => <MemberFace member={l.entry} name={l.name} avatar={l.avatar} node={l.node} size={16} />;
  const main: RecvOption[] = [{ entry: "*", label: t("channel.recvEveryone"), face: <UsersRound size={16} className="shrink-0 text-ink-2" /> }];
  for (const l of split.webLogins) main.push({ entry: l.entry, label: l.name, face: loginFace(l) });
  for (const m of members?.members ?? []) {
    if (m.member === skip || who(m).kind !== "agent") continue;
    // One whose session is this Iridium's by its session's face, one of another's as its row
    // says it (who.ts). Its name: what it goes by in a row of this Iridium's channel (name there
    // is what it runs as), a node's channel's row's name (api.ts farMembers).
    const here = localSession(m);
    const agent = m.agent ?? "claude";
    main.push({
      entry: m.member,
      label: `@${m.shown || m.nick || (m.session ? agentName(agent) : m.name || m.member)}`,
      face:
        here !== undefined ? (
          <span className="grid size-4 shrink-0 place-items-center rounded-face g-disc">
            <Face id={here} agent={agent} size={16} logo={10} />
          </span>
        ) : (
          <MemberFace member={m.member} name={m.name} avatar={m.avatar} agent={m.agent} node={m.node} size={16} />
        ),
    });
  }
  const apps: RecvApp[] = split.apps.map((a) => ({
    id: a.id,
    name: a.name,
    node: a.node,
    // A Link's face as a node's badge draws it (its own, else its name's letter: nodebadge.tsx).
    face: a.node ? <PeerFace src={a.avatar} size={16} id={a.id} name={a.name} /> : <Avatar src={a.avatar} name={a.name} size={16} type={a.type} />,
    direct: a.direct,
    all: a.all,
    logins: a.logins.map((l) => ({ entry: l.entry, label: l.name, face: loginFace(l) })),
  }));
  return { main, apps };
}

/** What a receive set of channel may name: every person, its people, its agents but skip (the
 *  member id of the agent whose set it is). */
export function useRecvOptions(channel: string, skip?: string): RecvOption[] {
  const members = useMembers(channel);
  const people = usePeople(members);
  const d = useApps().data;
  const logins = d?.logins ?? [];
  const apps = d?.apps ?? [];
  const webIds = new Set(apps.filter((a) => a.web).map((a) => a.id));
  const out: RecvOption[] = [{ entry: "*", label: t("channel.recvEveryone"), face: <UsersRound size={16} className="shrink-0 text-ink-2" /> }];
  for (const p of people) {
    // Its app, as its IDs begin (who.ts appPrefix): what is before its login ("<node>", "<node>/<app>").
    const app = p.member.slice(0, p.member.lastIndexOf("/"));
    if (p.member.endsWith("/*") && webIds.has(app)) continue;
    // A login of an app listed whole that has no other: the app's row is it.
    if (!p.member.endsWith("/*") && people.some((x) => x.member === `${app}/*`) && logins.filter((l) => loginID(l, apps) === `${app}/${l.id}`).length <= 1) continue;
    out.push({ entry: p.member, label: p.nick, face: <MemberFace member={p.member} name={p.nick} size={16} /> });
  }
  for (const m of members?.members ?? []) {
    if (!m.session || m.member === skip) continue;
    const agent = m.agent ?? "claude";
    out.push({
      entry: m.member,
      label: `@${m.shown || m.nick || agentName(agent)}`,
      face: (
        <span className="grid size-4 shrink-0 place-items-center rounded-face g-disc">
          <Face id={m.session} agent={agent} size={16} logo={10} />
        </span>
      ),
    });
  }
  return out;
}

/** Apps as a channel's lines name them: all of this node's people ("<node>/*") are every member
 *  it has, 全体成员, never the app's own name (Ir-Web: kumo, 2026-12-08); the host's, Iridium. */
export const appsNamed = <A extends App>(apps: A[]): A[] => apps.map((a) => (a.web ? { ...a, name: t("channel.recvEveryone") } : a.host ? { ...a, name: "Iridium" } : a));

/** An entry of channel's receive sets by name: an agent "@nick", an app, a login. */
export function useRecvName(channel: string): (entry: string) => string {
  const members = useMembers(channel);
  const d = useApps().data;
  const apps = appsNamed(d?.apps ?? []);
  return (entry) => {
    if (entry === "*") return t("channel.recvEveryone");
    if (entry === ANY_AGENT) return t("on.anyAgentName");
    // A node's channel: as its members are named (api.ts farMembers), its people as its node
    // names them with its members.
    if (isFar(channel)) {
      const m = members?.members.find((x) => x.member === entry);
      if (m) return who(m).kind === "agent" ? `@${m.name || entry}` : m.name || entry;
      return members?.logins.find((l) => l.member === entry)?.name ?? members?.apps.find((a) => a.member === entry)?.name ?? entry;
    }
    const session = localSession(entry);
    if (session !== undefined) {
      const m = members?.members.find((x) => x.member === entry);
      return `@${m?.shown || m?.nick || (m?.agent ? agentName(m.agent) : session.slice(0, 8))}`;
    }
    return personName(entry, apps, d?.logins ?? []);
  };
}

/** A receive set whole (an older event's line); an agent's subscriptions whole, a sentence each
 *  (a line of the channel: who changed them, to what). */
export function useRecvLabel(channel: string): { whole: (r: string[]) => string; onWhole: (on: Trigger[]) => string } {
  const name = useRecvName(channel);
  const w = recvWords();
  const tw = triggerWords();
  return { whole: (r) => recvWhole(r, name, w), onWhole: (on) => [t("on.at"), ...on.map((x) => triggerLine(x, name, tw))].join(t("on.sep")) };
}

/** The words a subscription is said in, in the page's language. */
export function triggerWords(): TriggerWords {
  return {
    said: t("on.said"),
    saidWords: t("on.saidWords"),
    words: t("on.words"),
    any: t("on.any"),
    anyAgent: t("on.anyAgent"),
    quote: t("on.quote"),
    or: t("on.or"),
    command: t("on.command"),
    cron: t("on.cron"),
    event: t("on.event"),
    events: Object.fromEntries(EVENTS.map((e) => [e, t(`on.ev.${e}`)])),
    then: t("on.then"),
    sep: t("channel.what.sep"),
    recv: { all: t("channel.recvEveryone") },
    when: cronWords(),
  };
}
export const cronWords = (): CronWords => ({ minute: t("cron.minute"), everyMin: t("cron.everyMin"), hourly: t("cron.hourly"), everyHour: t("cron.everyHour"), daily: t("cron.daily"), weekdays: t("cron.weekdays"), weekly: t("cron.weekly"), monthly: t("cron.monthly"), days: t("cron.days").split(","), sep: t("channel.what.sep") });
