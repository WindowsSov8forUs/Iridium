// A person's card in a channel (the user, 2026-11-13: people, apps and agents are peers): their
// face pressed opens it, as an agent's does (members.tsx Card). Their face and name, what they may
// do here, their bound accounts (kumo, 2026-12-23); and 提及, "@name" in the composer.
import { Menu } from "@base-ui/react/menu";
import { useQueryClient } from "@tanstack/react-query";
import { AtSign, Bot, ChevronLeft, ChevronRight, Folder, SquareTerminal, Users } from "lucide-react";
import { useEffect, useMemo, useRef, type CSSProperties, type ReactNode } from "react";
import { api } from "../../api/client";
import { t } from "../../i18n";
import { isComputer, useApps, useMe } from "../../data";
import { TypeBot, type Agent, type ChannelMembers, type MemberAccess } from "../../api/types.gen";
import { useShownGroups } from "../../guest";
import { accessQ } from "../../machineroster";
import { ALL } from "../../memberparts";
import { AccessRights } from "../../members";
import { useAhead } from "../../prefetch";
import { agentName, Avatar, cn, usePointAnchor, ROOM_SIDE, MenuPortal } from "../../ui";
import { appPrefix, isAgent, isBotID, oneID, pairOf, personPattern, useBinds, who } from "../../who";
import { ITEM, POPUP } from "./invite";
import { AgentCard } from "./members";
import { farAgentRow, userOf, type AgentRow } from "./lib";
import { lendActs } from "./menu";
import { namesOf, type Named } from "./nick";
import { Paged, PageOf, usePages } from "./pages";
import { EditCard, editsSelf, ProfileCard, selfNameError, useCard, useSaveMe, type CardKey } from "./profilecard";
import { hasApp, hasLogin, isLinkPerson, peopleOf } from "./setup";
import { farNode, NODE_TYPE } from "../../node";
import { NodeChip, stripNodePrefix, useNode, useNodeByID } from "../../nodebadge";

/** user: their Satori user id (a login's); app: the app they came by. The one card (profilecard.tsx): their
 *  face, name, what they may do here, their accounts bound on other Iridiums. One's own, and a bot's one manages: its name and face changed in place. */
export function PersonCard({ user, name, avatar, app, call }: { user: string; name: string; avatar?: string; app?: string; call?: (name: string) => void }) {
  const qc = useQueryClient();
  const me = useMe().data;
  const appsData = useApps().data;
  const card = useCard(user);
  const node = useNode(user);
  const saveMe = useSaveMe();
  const w = who(user);
  const id = oneID(user);
  const isBotUser = isBotID(user);
  const localBot = isBotUser && !w.node ? (appsData?.apps ?? []).find((a) => a.id === w.login) : undefined;
  const botEditable = !!localBot && !!me && (me.admin || localBot.owner?.id === me.login);
  const self = !!me && id === me.id && editsSelf(me);
  const saveBot = async (p: { name?: string; avatar?: Blob }) => {
    await api.profile(p, localBot!.id);
    void qc.invalidateQueries({ queryKey: ["apps"] });
    void qc.invalidateQueries({ queryKey: ["card"] });
    void qc.invalidateQueries({ queryKey: ["members"] });
  };
  const keys: CardKey[] = [];
  if (call) keys.push({ icon: <AtSign size={14} />, label: t("channel.call"), solid: true, run: () => call(name) });
  const currentName = botEditable ? localBot.name : self ? me.name : name;
  const faceSrc = botEditable ? (localBot.avatar ?? avatar ?? card?.avatar) : self ? (me.avatar ?? avatar ?? card?.avatar) : (avatar ?? card?.avatar);
  const access = card?.access;
  const shown = {
    who: id,
    face: <Avatar src={faceSrc} name={currentName} size={56} type={isBotUser ? "bot" : undefined} pattern={personPattern(user)} />,
    name: stripNodePrefix(currentName, node),
    node,
    sub: node
      ? isBotUser
        ? t("bot.node")
        : undefined
      : localBot
        ? [localBot.online ? t("bot.online") : t("bot.offline"), localBot.owner ? t("actors.creator", { name: localBot.owner.name }) : t("bot.noOwner")].join(" ")
        : app,
    more: (
      <>
        {access && <AccessPart user={id} name={currentName} access={access} />}
        <BoundPart user={id} />
      </>
    ),
    keys,
  };
  return (
    <Paged force>
      {botEditable || self ? <EditCard {...shown} max={botEditable ? 32 : 12} save={botEditable ? saveBot : saveMe} explain={selfNameError} /> : <ProfileCard {...shown} />}
    </Paged>
  );
}

/** A part of a person's card, under a line: its title, a key at the title's right, its lines. */
function CardPart({ title, end, children }: { title: string; end?: ReactNode; children: ReactNode }) {
  return (
    <div className="mt-2.5 flex flex-col px-2">
      <div className="h-px bg-edge" />
      <div className="mt-2.5 mb-0.5 flex h-5 items-center justify-between gap-3 text-xs text-ink-3">
        <span className="min-w-0 truncate">{title}</span>
        {end}
      </div>
      {children}
    </div>
  );
}

/** The card's second page: the rights, by its ID (pages.tsx). */
const RIGHTS = "rights";

/** What they may do on this Iridium, a line each (kumo, 2026-12-23): the agents they start, the
 *  groups they see (those seen here too), its terminal and files, what they manage; no 身份 word.
 *  修改, for one who may: their rights pushed in, in the card. */
function AccessPart({ user, name, access }: { user: string; name: string; access: MemberAccess }) {
  const qc = useQueryClient();
  const pages = usePages();
  const own = useApps().data?.ownName || "Iridium";
  const groups = useShownGroups();
  const ahead = useAhead(access.manage ? () => void qc.prefetchQuery(accessQ(access.machine)) : undefined, [qc, access.manage, access.machine]);
  const kinds = access.harness ?? [];
  const given = access.guilds ?? [];
  const names = groups.filter((g) => given.includes(g.id)).map((g) => g.name);
  const sep = t("msg.sep");
  const lines: { icon: ReactNode; label: string; value: string }[] = [
    { icon: <Bot size={16} />, label: "Agent", value: kinds.includes(ALL) ? t("members.all") : kinds.map((k) => agentName(k as Agent)).join(sep) },
    { icon: <Folder size={16} />, label: t("members.groups"), value: access.all ? t("members.all") : names.length ? names.join(sep) : given.length ? t("members.groupCount", { n: given.length }) : "" },
    { icon: <SquareTerminal size={16} />, label: t("role.local"), value: access.bash ? t("access.hostUse") : "" },
    ...(access.admin ? [{ icon: <Users size={16} />, label: t("access.manage"), value: t(access.machine === "host" ? "access.manages" : "access.managesLink") }] : []),
  ];
  return (
    <CardPart
      title={t("access.on", { node: own })}
      end={
        access.manage && (
          <button type="button" {...ahead} onClick={() => pages?.push({ id: RIGHTS, title: name })} className="g-press -mr-1.5 flex h-6 shrink-0 items-center gap-0.5 rounded-md pr-0.5 pl-1.5 text-ink-2 hover:g-picked hover:text-ink pointer-coarse:h-9">
            {t("access.edit")}
            <ChevronRight size={13} />
          </button>
        )
      }
    >
      {lines.map((l) => (
        <div key={l.label} className="flex min-h-8 items-center gap-2.5 py-1 text-sm">
          <span className="shrink-0 text-ink-3">{l.icon}</span>
          <span className="shrink-0">{l.label}</span>
          <span className={cn("min-w-0 flex-1 text-right text-xs leading-5 [overflow-wrap:anywhere]", l.value ? "text-ink-3" : "text-ink-4")}>{l.value || t("manage.none")}</span>
        </div>
      ))}
      {pages && access.manage && (
        <PageOf pages={pages} id={RIGHTS} title={name} bare>
          <PersonAccessEditor user={user} name={name} access={access} onClose={pages.pop} />
        </PageOf>
      )}
    </CardPart>
  );
}
/** Their accounts bound on other Iridiums (docs/link.md "账号绑定"), a line each: the Iridium's
 *  NodeChip, the account's name there. Apart from their name, whose chip says they are of another
 *  Iridium (kumo, 2026-12-23). */
function BoundPart({ user }: { user: string }) {
  const binds = useBinds().filter((b) => b.state === "bound" && b.here === user);
  const nodeOf = useNodeByID();
  if (!binds.length) return null;
  return (
    <CardPart title={t("members.boundAccounts")}>
      {binds.map((b) => {
        const node = nodeOf(b.peer);
        return (
          <div key={b.there} className="flex min-h-8 items-center justify-between gap-3">
            <NodeChip node={node} />
            <span className={cn("min-w-0 truncate text-xs", node.online ? "text-ink-3" : "text-ink-4")}>{b.thereName}</span>
          </div>
        );
      })}
    </CardPart>
  );
}

/** The person's rights, pushed in inside the card: the same row and keys as on the members page. */
function PersonAccessEditor({ user, name, access, onClose }: { user: string; name: string; access: MemberAccess; onClose: () => void }) {
  return (
    <div className="flex max-h-[min(70dvh,480px)] flex-col p-2">
      <div className="flex shrink-0 items-center gap-1 pb-1">
        <button type="button" onClick={onClose} className="g-press flex h-7 items-center gap-0.5 rounded-md pr-2 pl-1 text-xs text-ink-3 hover:g-picked-in hover:text-ink pointer-coarse:h-9">
          <ChevronLeft size={14} />
          {t("nav.back")}
        </button>
        <span className="min-w-0 flex-1 truncate pr-2 text-right text-xs text-ink-3">{name}</span>
      </div>
      <div className="no-bar min-h-0 overflow-y-auto px-1.5 pb-1">
        <AccessRights machine={access.machine} who={user} />
      </div>
    </div>
  );
}

/** What may be done to a person from a menu (their face's, the members' list): 提及, as their
 *  card has it. One implementation for every menu that has them. */
export function usePersonActs(name: string, call?: (name: string) => void) {
  // After a frame: the menu shuts first, and what opens is not shut with it.
  const later = (f: () => void) => () => requestAnimationFrame(f);
  return [
    call && { icon: <AtSign size={15} />, label: t("channel.call"), run: later(() => call(name)) },
  ].filter((x) => !!x);
}

/** usePersonActs as a menu's items. */
export function PersonItems({ name, call }: { name: string; call?: (name: string) => void }) {
  const items = usePersonActs(name, call);
  return (
    <>
      {items.map((x, i) => (
        <Menu.Item key={x.label} onClick={x.run} style={{ "--i": i } as CSSProperties} className={ITEM}>
          <span className="text-ink-2">{x.icon}</span>
          <span className="flex-1">{x.label}</span>
        </Menu.Item>
      ))}
    </>
  );
}

/** A person's face's menu, the right button or a finger held down (kumo, 2026-11-16: an agent's
 *  face has one, a person's had none): 提及, as their card has it. */
export function PersonMenu({ name, call, at, close }: { name: string; call?: (name: string) => void; at: { x: number; y: number } | null; close: () => void }) {
  const anchor = usePointAnchor(at);
  const items = usePersonActs(name, call);
  if (!items.length) return null;
  return (
    <Menu.Root open={at !== null} onOpenChange={(o) => !o && close()}>
      <MenuPortal>
        <Menu.Positioner anchor={anchor} {...ROOM_SIDE} align="start" collisionPadding={8} className="z-50">
          <Menu.Popup finalFocus={false} className={cn(POPUP, "no-bar max-h-(--available-height) min-w-52 overflow-y-auto p-1.5")}>
            <div className="g-stagger flex flex-col">
              <PersonItems name={name} call={call} />
            </div>
          </Menu.Popup>
        </Menu.Positioner>
      </MenuPortal>
    </Menu.Root>
  );
}

/** A member of a channel's people and apps as a row: an agent (who.ts) an agent's, one of a
 *  node's as this one's are (its session there: AgentFace, AgentCard, what may be done with it
 *  done there), its kind where said; anyone else a person's row. */
function rowOf({ member, agent, nick, call, name, avatar, node }: { member: string; agent?: AgentRow["agent"]; nick: string; call?: string; name: string; avatar?: string; node?: string }): AgentRow {
  const w = who(member);
  const row: AgentRow = { session: "", member, agent: agent ?? ("" as AgentRow["agent"]), nick, name, status: "idle", on: [], ...(avatar ? { avatar } : {}), ...(node ? { node } : {}) };
  return w.kind === "agent" ? { ...row, session: w.session!, call: call || member } : { ...row, person: true };
}

/** A channel's people and Bots as an @ names them (peers of its agents): each login among its
 *  people, each node whose all are, each by its ID (who.ts loginID; a node's all "<node>/*"); no computer (not
 *  invited, the owner, 2026-11-14). A login of this page's own app has no app named beside it
 *  (kumo, 2026-12-07: Ir-Web on every row). A node's agents among them are agents' rows (rowOf;
 *  kumo, 2026-12-08: Kaede was a person). */
export function usePeople(members?: ChannelMembers): AgentRow[] {
  const apps = useApps().data;
  return useMemo(() => {
    if (!members) return [];
    // A node's channel (api.ts farMembers): its members and logins as its node gave them.
    const out: AgentRow[] = [];
    const chNode = farNode(members.channel);
    if (chNode) {
      const seenMembers = new Set<string>();
      for (const m of members.members) {
        seenMembers.add(m.member);
        out.push(
          isAgent(m.member)
            ? farAgentRow(m, undefined, chNode)
            : rowOf({ member: m.member, agent: m.agent, nick: m.name || m.member, call: m.nick, name: "", avatar: m.avatar, node: m.node }),
        );
      }
      const links = new Set((members.apps ?? []).filter((a) => a.type === NODE_TYPE).map((a) => a.id));
      for (const l of members.logins ?? []) {
        if (seenMembers.has(l.member) || (links.has(l.app) && !isLinkPerson(l.id))) continue;
        seenMembers.add(l.member);
        out.push(rowOf({ member: l.member, nick: l.name || l.member, name: "", avatar: l.avatar, node: l.node }));
      }
    } else {
      const ps = peopleOf(members);
      for (const a of apps?.apps ?? []) {
        if (isComputer(a) || a.type === TypeBot) continue;
        // All of this page's logins are no one to name: each of them is here (kumo, 2026-12-08:
        // never Ir-Web).
        const app = appPrefix(a);
        if (hasApp(ps, app) && !a.web) out.push(rowOf({ member: `${app}/*`, nick: a.name, name: t("channel.app"), avatar: a.avatar }));
        const link = a.type === NODE_TYPE;
        for (const l of (apps?.logins ?? []).filter((x) => x.app === a.id)) {
          // Under a Link app, apps.logins also carries peer agent sessions (agent:*), scripts, and
          // shared agent kinds; peer agents belong in a channel only via members.members.
          if (link && !isLinkPerson(l.id)) continue;
          const member = `${app}/${l.id}`;
          // Of another Iridium (its app's login): its node's badge says so, not its app's name.
          const node = who(member).node;
          if (hasLogin(ps, app, l.id)) out.push(rowOf({ member, nick: l.name, name: a.web || node ? "" : a.name, avatar: l.avatar, node }));
        }
      }
    }
    // The Bots in it, this Iridium's and another's: members by their own IDs, none of everyone.
    for (const b of members.bots ?? []) if (!out.some((r) => r.member === b.member)) out.push(rowOf({ member: b.member, nick: b.name, name: "", avatar: b.avatar, node: b.node }));
    // A bound pair's two logins are one row (docs/link.md "账号绑定"): its name and face, no node.
    const seen = new Set<string>();
    return out.flatMap((r) => {
      const pair = pairOf(r.member);
      if (!pair) return [r];
      if (seen.has(pair.here)) return [];
      seen.add(pair.here);
      const { node: _node, ...rest } = r;
      return [{ ...rest, nick: pair.name, name: "", ...(pair.avatar ? { avatar: pair.avatar } : {}) }];
    });
  }, [apps, members]);
}

/** A channel's members as its words name them (nick.tsx Nicks) and as its composer's @ lists
 *  them: named, for the words (the one looking among them: others name it); others, the people
 *  and apps but the one looking, for the @ list. Pressed in the words, a member's card: the one
 *  its face opens. call: "@name" into the composer; record: as an agent's face takes it. */
export function useNamed({ channel, agents, members, may, call, record }: { channel: string; agents: AgentRow[]; members?: ChannelMembers; may: boolean; call: (name: string) => void; record?: (session: string, name?: string) => void }): { named: Named; others: AgentRow[] } {
  const people = usePeople(members);
  const me = members?.me;
  // As they are now, for a card opened later.
  const fns = useRef({ call, record });
  fns.current = { call, record };
  // Lent to the member's menu opened from the bar's list (menu.ts): the same @, the same way
  // to a session's record, as the faces here have.
  useEffect(() => lendActs(channel, { call: may ? (n) => fns.current.call(n) : undefined, record: record && ((x, n) => fns.current.record?.(x, n)) }), [channel, may, !record]);
  const named = useMemo<Named>(
    () => ({
      agents,
      people,
      channel,
      may,
      names: namesOf(agents, people),
      card: (m, done) => {
        const name = (n: string) => (done(), fns.current.call(n));
        if (m.person) return <PersonCard user={userOf(m.member)} name={m.nick} avatar={m.avatar} app={m.name} call={may ? name : undefined} />;
        return <AgentCard channel={channel} a={m} call={may ? name : undefined} record={fns.current.record && ((x, n) => fns.current.record?.(x, n))} may={may} done={done} />;
      },
    }),
    [channel, agents, people, may, !!record],
  );
  // An app's all is no one to @ (kumo, 2026-12-04): Iridium marks logins, so its row would put
  // the very "@name" its login's does, twice in the list. Its logins are there. Agents already
  // present in the channel's agent rows are excluded so they are never listed twice without model.
  const others = useMemo(() => {
    const agentIds = new Set(agents.map((a) => a.member));
    return people.filter((p) => (!me || oneID(p.member) !== oneID(me)) && !p.member.endsWith("/*") && !agentIds.has(p.member));
  }, [agents, people, me]);
  return { named, others };
}
