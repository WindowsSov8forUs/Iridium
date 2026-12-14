// A channel at the top of the chat (the user, 2026-11-13): who is looking at it now and its
// members (what each receives, each agent's context as a ring) at the bar's right, each a key of
// its own; 邀请 among the members: agents (invite.tsx) and people, an app a submenu of its
// logins. An agent's row opens the menu its face has (members.tsx MemberItems: one
// implementation). The face is the title's key (chat.tsx): its card, 编辑资料 in it; on a phone in ⋯.
import { Menu } from "@base-ui/react/menu";
import { useQueryClient } from "@tanstack/react-query";
import { useQuery } from "../../api/query";
import { Archive, Check, Plus, Users, UsersRound } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { api, farPeopleOf, rawPeople, setFarPeople } from "../../api/client";
import type { Agent, ChannelMember, ChannelMembers, Login, Script, Viewer } from "../../api/types.gen";
import { agentsAt, appsAt, isComputer, useApps, useAppsAt, useMe, useHostAccess } from "../../data";
import { t, useLang } from "../../i18n";
import { prefetchRoles } from "../../roles";
import { useCarried, useList, useSession } from "../../store";
import { HERE } from "../choices";
import { isAway } from "../../stream";
import { errText, toast } from "../../toast";
import { change } from "../../pending";
import { agentName, Avatar, cn, PeerFace, Tip, MenuPortal } from "../../ui";
import { Marked, useAgentColor } from "../../colors";
import { Face, MemberFace, MemberPic } from "./face";
import { appPrefix, appPrefixAt, isAgent, localSession, personPattern, recordOf } from "../../who";
import { nodeStateAhead } from "../../chats";
import { ContextMark } from "../meters";
import { mayAct, useMembers, useStates } from "./gate";
import { memberError } from "./key";
import { AddAgents, farAt, FarRows, farShared, ITEM, POPUP, type Wake } from "./invite";
import { Deeper, PageOf, Paged, SUB, usePaged, usePages } from "./pages";
import { onAskAdd, onPressAdd, takeAdd } from "./adding";
import { intendChoices, prefetchChoices } from "./pick";
import { ahead as prefetchAhead, useAhead } from "../../prefetch";
import { agentRow, farAgentRow, type AgentRow } from "./lib";
import { MemberAsks, MemberItems, type Ask } from "./members";
import { ScriptFace, ScriptPop, scriptState, useScripts, type ScriptPage } from "./script";
import { ruleLine } from "./scripts";
import { triggerWords, useRecvName } from "./recv";
import { WorkKey } from "./workkey";
import { actsOf } from "./menu";
import { appAll, hasApp, hasLogin, isSeat, loginOf, peopleOf, pressApp, pressLogin } from "./setup";
import { farNode, isFar, NODE_TYPE, type Placed } from "../../node";
import { useNodeName } from "../../nodebadge";
import { PersonItems, usePersonActs } from "./person";

const HEAD = "truncate px-2.5 pt-2 pb-0.5 text-xs text-ink-3 select-none first:pt-1";

/** bare: no mark at the row's end (the + panel's rows: kumo, 2026-11-25). */
function Sub({ icon, label, name, lead, now, i, bare, children }: { icon: ReactNode; label: string; name?: ReactNode; lead?: ReactNode; now?: string; i: number; bare?: boolean; children: ReactNode }) {
  return (
    <Deeper
      row={
        <>
          <span className="text-ink-2">{icon}</span>
          {lead}
          {/* name: the label as drawn (an agent's under its colour's stroke). */}
          {name ? <span className="flex min-w-0 flex-1">{name}</span> : <span className="min-w-0 flex-1 truncate">{label}</span>}
          {now && <span className="max-w-36 truncate text-xs text-ink-3">{now}</span>}
        </>
      }
      title={label}
      i={i}
      bare={bare}
      popup={cn(POPUP, SUB)}
    >
      <div className="g-stagger flex flex-col">{children}</div>
    </Deeper>
  );
}

/** A person in the members' list (a login brought in, one looking): pressed or pointed at, what
 *  may be done to them (person.tsx PersonItems), as an agent's row opens its own. Nothing to do
 *  (oneself with no @): a plain row. */
function PersonSub({ of, name, face, call }: { of?: Placed; name: string; face: ReactNode; call?: (name: string) => void }) {
  const label = useNodeName(of, name);
  const acts = usePersonActs(name, call);
  if (!acts.length)
    return (
      <div className="flex h-8 items-center gap-2.5 px-2.5 text-base pointer-coarse:h-9">
        <span className="grid">{face}</span>
        <span className="min-w-0 flex-1 truncate">{label}</span>
      </div>
    );
  return (
    <Sub icon={face} label={label} i={0}>
      <PersonItems name={name} call={call} />
    </Sub>
  );
}

/** Who was brought into a channel by name (kumo, 2026-12-05: not all that may read it): a Bot
 *  named whole (app/*) with its approved logins, or its logins named; of another Iridium, only
 *  its agents seated here (docs/link.md "座位"), which go among the agents. Everyone ("*", or
 *  none named) lists nobody. */
function useAppGroups(members?: ChannelMembers) {
  const d = useApps().data;
  const people = peopleOf(members);
  const out: { app: string; name: string; rows: { member: string; name: string; avatar?: string }[] }[] = [];
  for (const a of d?.apps ?? []) {
    if (a.web || a.host || isComputer(a)) continue;
    // Its entries by what its logins' IDs begin with (who.ts appPrefix: a node's ID, a bot's "<self>/<app>").
    const id = appPrefix(a);
    const whole = people.includes(appAll(id));
    const logins = (d?.logins ?? []).filter((l) => l.app === a.id && (l.approvedAt || 0) > 0);
    // Another Iridium's (a node): its agents here are members as any agent is; its logins named
    // (its users, its agents speaking as themselves, docs/link.md "重新设计") listed as any app's,
    // never all of it.
    const node = a.type === NODE_TYPE;
    const rows = logins.filter((l) => (node ? !isSeat(l.id) && people.includes(loginOf(id, l.id)) : whole || people.includes(loginOf(id, l.id)))).map((l) => ({ member: loginOf(id, l.id), name: l.name, avatar: l.avatar }));
    if (node) {
      if (rows.length) out.push({ app: a.id, name: a.name, rows });
      continue;
    }
    if (whole && !rows.length) rows.push({ member: appAll(id), name: a.name, avatar: a.avatar });
    if (rows.length) out.push({ app: a.id, name: a.name, rows });
  }
  return { groups: out };
}

/** The bar's right (the user, 2026-11-13): who is looking now, their faces, pressed their names;
 *  the members, a key with the faces and the count of who is looking, opening the list of them. */
export function TopRight({ id }: { id: string }) {
  useLang();
  const qc = useQueryClient();
  // A node's channel: the kinds that node has (docs/link.md "对方 agent 的操作").
  const kinds = (useQuery(agentsAt(id)).data ?? []).filter((a) => !a.missing).map((a) => a.agent);
  const members = useMembers(id);
  // Its agents' own model menus too (members.tsx MemberItems). A guest of the channel adds
  // agents of this Iridium and sets theirs as a member does (docs/api.md "身份"); no Bot, no
  // Iridium linked: those not asked ahead for it.
  const full = useHostAccess();
  const apps = useAppsAt(id).data;
  // A node's channel: what is added is that node's — its roles, kinds, Bots and linked Iridiums
  // (docs/link.md "对方 agent 的操作": 远端和本地一样).
  const far = isFar(id);
  const ahead = () => {
    prefetchRoles(farNode(id));
    if (far) void qc.prefetchQuery(agentsAt(id));
    prefetchChoices(qc, kinds, { channel: id });
    for (const m of members?.members ?? []) if (isAgent(m.member) && m.agent) prefetchChoices(qc, [m.agent as Agent], far ? { channel: id } : HERE);
    if (!full || members?.limited) return;
    if (far) void qc.prefetchQuery(appsAt(id));
    const ch = far ? id : undefined;
    // What each Iridium linked shares here, its roles and models asked of it (InviteBody's tabs).
    for (const a of apps?.apps ?? [])
      if (a.type === "iridium" && a.far) {
        prefetchRoles(a.id, ch);
        for (const l of farShared(a, apps?.logins ?? [])) {
          prefetchChoices(qc, ["link" as Agent], farAt(a.id, l.id, ch));
          // Its face too (kumo, 2026-12-06: four blank faces on a slow network): fetched ahead,
          // kept by this device (public/sw.js), drawn at once as the tab opens.
          if (l.avatar) new Image().src = l.avatar;
        }
      }
  };
  // Again as a computer comes (kumo, 2026-12-01: its agents' models are asked of it the first time,
  // a while; asked once the page is idle, they are there as the + opens).
  // About to add one (the + pointed at or pressed): the kinds of the computer the panel opens on
  // asked of their agents there if not known (a probe; never for a page merely open).
  const intend = () => void intendChoices(qc, kinds, { channel: id });
  const plusAhead = { onPointerEnter: () => (ahead(), intend()), onPointerDown: () => (ahead(), intend()), onFocus: () => (ahead(), intend()) };
  const keyAhead = useAhead(ahead, [id, kinds.join(" "), members?.members.length, apps?.logins?.length]);
  // Who is looking, the one looking counted in from the first draw (kumo, 2026-11-26): as the page
  // comes back or switches channels its own viewing is not told by the stream yet, the key not the
  // bare icon meanwhile. The owner's too, this machine's own page as well (docs/node.md "所有者").
  const told = useCarried<Viewer[]>(`viewers:${id}`) ?? [];
  const meRow = useMe().data;
  const mine = members?.me ?? (far ? undefined : meRow?.id || undefined);
  const viewers = mine && meRow && !isAway() && !told.some((v) => v.member === mine) ? [{ member: mine, name: meRow.name, pages: 1, since: Date.now() }, ...told] : told;
  // What an agent's menu asks with from the list (清空, 移出, 注入记录): the cards the face's
  // menu asks with, under the members' key.
  const key = useRef<HTMLButtonElement>(null);
  const [asked, setAsked] = useState<Ask | null>(null);
  // A script's card, or a new one, out of the members' key (script.tsx): its pages in one popover.
  const [script, setScript] = useState<ScriptPage | null>(null);
  // The + open by itself on a channel just made with no agent (create.tsx), once it may be
  // pressed (its members known). A guest too, of a channel it is in; a node's channel's too.
  const may = mayAct(members) && !members?.limited;
  const [adding, setAdding] = useState(false);
  // In the phone's layout no + of its own (kumo + Neon, 2026-11-26): the members' list has it at
  // its first row's end, pushing 邀请 as its next page; opened by itself, the list opens on it.
  const phone = usePaged();
  const [listOpen, setListOpen] = useState(false);
  const [inviteFirst, setInviteFirst] = useState(false);
  // TopRight stays mounted inside the persistent top bar across channel switches: clear open
  // popovers synchronously when switching to another channel.
  const [forId, setForId] = useState(id);
  if (forId !== id) {
    setForId(id);
    if (asked) setAsked(null);
    if (script) setScript(null);
    if (adding) setAdding(false);
    if (listOpen) setListOpen(false);
    if (inviteFirst) setInviteFirst(false);
  }
  useEffect(() => {
    const take = () => may && takeAdd(id) && (ahead(), intend(), phone ? (setInviteFirst(true), setListOpen(true)) : setAdding(true));
    take();
    return onAskAdd(take);
  }, [id, may, phone]);
  // ⋯'s 添加 Agent on a phone: the computer's + panel, under the members' key.
  useEffect(() => onPressAdd((at) => at === id && may && (ahead(), setAdding(true))));
  // Asked for as the bar is drawn: the list and each card open whole (a non-guest's).
  useScripts(id);
  return (
    <span className={cn("flex shrink-0 items-center", phone ? "gap-0" : "gap-0.5")}>
      {/* Who works, a key left of the members' (kumo + Neon, 2026-11-26). */}
      <WorkKey id={id} members={members} />
      {/* Each kind's models asked for once idle and as the key is pointed at, pressed or opened,
          for 邀请's menus to pop at once (pick.tsx). */}
      <Menu.Root open={listOpen} onOpenChange={(open) => (setListOpen(open), open ? ahead() : setInviteFirst(false))}>
        <Tip label={t("channel.ready")} side="bottom">
          <Menu.Trigger
            render={
              <button
                ref={key}
                type="button"
                aria-label={t("channel.ready")}
                {...keyAhead}
                className={cn(
                  "g-press flex h-8 items-center rounded-md text-ink-2 hover:g-picked hover:text-ink data-popup-open:g-picked pointer-coarse:h-10",
                  phone ? "gap-0.5 px-1" : "gap-1 px-2",
                )}
              >
                {/* Who is looking, their faces in place of the icon and how many they are: one key,
                    not two side by side; the members' count said nothing (kumo, 2026-11-25). The
                    names at the menu's head. */}
                {viewers.length ? (
                  <span className="flex items-center">
                    {viewers.slice(0, 3).map((v, i) => (
                      <span
                        key={v.member}
                        className={cn("grid rounded-face ring-paper", phone ? "ring-[1.5px]" : "ring-2")}
                        style={{ marginLeft: i ? (phone ? -7 : -5) : 0, zIndex: 3 - i }}
                      >
                        <MemberFace member={v.member} name={v.name} size={phone ? 17 : 18} />
                      </span>
                    ))}
                  </span>
                ) : (
                  <Users size={16} />
                )}
                {viewers.length > 0 && <span className="text-xs tabular-nums">{viewers.length}</span>}
              </button>
            }
          />
        </Tip>
        <MenuPortal>
          <Menu.Positioner side="bottom" align="end" sideOffset={6} collisionPadding={8} className="z-50">
            <Menu.Popup finalFocus={false} className={cn(POPUP, SUB, "w-[min(calc(344px*var(--s)),calc(100vw-16px))]")}>
              <Paged>
                <div className="g-stagger flex flex-col">
                  <MemberList id={id} intend={intend} viewers={viewers} ask={setAsked} script={(p) => requestAnimationFrame(() => setScript(p))} inviteFirst={inviteFirst} done={() => setListOpen(false)} />
                </div>
              </Paged>
            </Menu.Popup>
          </Menu.Positioner>
        </MenuPortal>
      </Menu.Root>
      {/* 邀请, a key of its own (kumo, 2026-11-25): what it opens is the agents to add, the Iridiums
          linked and the Bots (kumo, 2026-12-05: the panel back, not a page). */}
      {may && (
        <Menu.Root open={adding} onOpenChange={(open) => (setAdding(open), open && ahead())}>
          {!phone && (
            <Tip label={t("channel.invite")} side="bottom">
              <Menu.Trigger
                render={
                  <button type="button" aria-label={t("channel.invite")} {...plusAhead} className="g-press grid size-8 place-items-center rounded-md text-ink-2 hover:g-picked hover:text-ink data-popup-open:g-picked pointer-coarse:size-10">
                    <Plus size={16} />
                  </button>
                }
              />
            </Tip>
          )}
          <MenuPortal>
            <Menu.Positioner anchor={phone ? key : undefined} side="bottom" align="end" sideOffset={6} collisionPadding={8} className="z-50">
              <Menu.Popup finalFocus={false} className={cn(POPUP, SUB, "w-[min(calc(344px*var(--s)),calc(100vw-16px))]")}>
                <Invite id={id} done={() => setAdding(false)} />
              </Menu.Popup>
            </Menu.Positioner>
          </MenuPortal>
        </Menu.Root>
      )}
      <MemberAsks channel={id} anchor={key} asked={asked} done={() => setAsked(null)} />
      <ScriptPop channel={id} anchor={key} page={script} done={() => setScript(null)} align="end" />
    </span>
  );
}

/** The members: each agent a submenu, the menu its face has (members.tsx MemberItems; what it
 *  asks with, ask, drawn by the bar); the commands of its IR,
 *  each pressed its card (script), and 新建脚本; who is looking under the agents; then 邀请. */
function MemberList({ id, intend, viewers, ask, script, inviteFirst, done }: { id: string; intend: () => void; viewers: Viewer[]; ask: (a: Ask) => void; script: (p: ScriptPage) => void; inviteFirst?: boolean; done: () => void }) {
  const list = useList();
  // A guest: its agents as a member has them; no record, no scripts (docs/api.md "身份").
  const full = useHostAccess();
  const scripts = useScripts(id) ?? [];
  const members = useMembers(id);
  const speaks = mayAct(members);
  const may = speaks && !members?.limited;
  const agents = (members?.members ?? []).filter((m) => m.session);
  // Each one's light as the page's header has it (lib.ts agentRow): its carried state first.
  const states = useStates(agents.map((m) => m.session!));
  const { groups } = useAppGroups(members);
  // What the channel's page lends: its composer's @, its way to a session's record.
  const lent = actsOf(id);
  const qc = useQueryClient();
  const bringBack = async (m: ChannelMember) => {
    try {
      const ms = await change(m.session!, { archived: false }, () => api.restoreMember(id, m.member));
      qc.setQueryData<ChannelMembers>(["members", id], ms);
    } catch (e) {
      toast(t("err.action"), { error: true, description: errText(e) });
    }
  };
  // The phone's +: at the first row's end, 邀请 its next page (kumo + Neon, 2026-11-26), with no
  // 返回 at its head: as the computer's + opens it, its row of tabs at the top (kumo, 2026-11-26).
  const pages = usePages();
  const inviteId = `invite:${id}`;
  const plus = !!pages && may;
  const invite = () => pages && !pages.stack.some((p) => p.id === inviteId) && pages.push({ id: inviteId, title: t("channel.invite") });
  useEffect(() => {
    if (plus && inviteFirst) invite();
  }, [plus, inviteFirst]);
  const first = agents.length > 0 ? t("channel.agents") : isFar(id) ? ((members?.members ?? []).some((m) => isAgent(m.member)) ? t("channel.agents") : (members?.members.length ?? 0) > 0 ? t("channel.members") : "") : groups[0]?.name ?? (viewers.length > 0 ? t("channel.viewing") : "");
  const head = (label: string) =>
    plus && label === first ? (
      <div className="flex items-center">
        <div className={cn(HEAD, "min-w-0 flex-1 pt-1")}>{label}</div>
        <button type="button" aria-label={t("channel.invite")} onClick={invite} {...prefetchAhead(intend)} className="g-press grid size-8 shrink-0 place-items-center rounded-md text-ink-2 hover:g-picked hover:text-ink">
          <Plus size={15} />
        </button>
      </div>
    ) : (
      <div className={HEAD}>{label}</div>
    );
  // A node's channel: its members as it has them (FarMembers), the rest as here.
  const far = isFar(id);
  return (
    <>
      {plus && !first && head("")}
      {plus && pages && (
        <PageOf pages={pages} id={inviteId} title={t("channel.invite")} bare>
          <InviteBody id={id} done={done} />
        </PageOf>
      )}
      {far ? (
        <FarMembers id={id} members={members} may={may} call={speaks ? lent.call : undefined} record={full && !members?.limited ? lent.record : undefined} ask={ask} head={head} />
      ) : (
        <>
      {/* No agents, no head for them (kumo, 2026-11-25). */}
      {agents.length > 0 && head(t("channel.agents"))}
      {agents.map((m, i) => {
        const a = agentRow(m.session!, m, states[i], list?.find((x) => x.id === m.session));
        return <AgentSub key={m.member} id={id} a={a} may={may} call={lent.call} record={full && !members?.limited ? lent.record : undefined} ask={ask} />;
      })}
      {/* Each app brought in, by its name, its logins under it (kumo, 2026-11-30): all of them
          where it came in whole, else those named. This node's people and the host's are every new
          channel's: not listed. */}
      {groups.map((g) => (
        <div key={g.app} className="contents">
          {head(g.name)}
          {g.rows.map((r) => (
            <PersonSub
              key={r.member}
              of={r.member}
              name={r.name}
              face={<Avatar src={r.avatar} name={r.name} size={16} pattern={personPattern(r.member)} />}
              call={speaks ? lent.call : undefined}
            />
          ))}
        </div>
      ))}
      {/* Who is looking under the agents (kumo, 2026-11-27): one coming or going moves no row
          above. Each opens as an agent does (kumo, 2026-11-30). */}
      {viewers.length > 0 && (
        <>
          {head(t("channel.viewing"))}
          {viewers.map((v) => (
            <PersonSub key={v.member} of={v.member} name={v.name ?? ""} face={<MemberFace member={v.member} name={v.name} size={16} />} call={speaks ? lent.call : undefined} />
          ))}
        </>
      )}
        </>
      )}
      {/* Its subagents at work are in the work key's panel (workkey.tsx; kumo + Neon, 2026-11-26). */}
      {/* The channel's commands (docs/channels.md "命令"), if it has any: a row each, pressed its
          card. What wakes an agent is not listed here (kumo, 2026-11-24): it is the agent's own,
          in its 唤醒 and its 编辑资料. */}
      {full && !members?.limited && <Commands id={id} scripts={scripts} script={script} />}
      {/* Its agents taken out and archived (kumo, 2026-11-27), at the foot: one pressed back at work here. */}
      {may && (members?.archived?.length ?? 0) > 0 && (
        <Sub icon={<Archive size={15} />} label={t("channel.archived")} now={String(members!.archived!.length)} i={0}>
          {members!.archived!.map((m) => (
            <Menu.Item key={m.member} onClick={() => void bringBack(m)} className={ITEM}>
              {far ? <MemberPic member={m.member} name={m.shown || m.nick || m.name || ""} avatar={m.avatar} agent={m.agent} node={m.node} size={16} /> : <Face id={m.session!} agent={m.agent ?? "claude"} src={m.avatar} size={16} />}
              <span className="min-w-0 flex-1 truncate">{m.shown || m.nick || agentName(m.agent ?? "claude")}</span>
              <span className="shrink-0 text-xs text-ink-3">{t("channel.bringBack")}</span>
            </Menu.Item>
          ))}
        </Sub>
      )}
      {/* No 人 / 所有人 here (kumo, 2026-11-16), no 邀请 (kumo, 2026-11-25): the + beside the key. */}
    </>
  );
}

/** An agent's row among the members: its face, its context's ring, its name; pressed or pointed
 *  at, the menu its face has (members.tsx MemberItems). One of a node's (who.ts) by the same row:
 *  its picture and its node's badge, its context as its node gives it (chats.ts nodeStateAhead),
 *  its menu what may be done with it here (提及). */
function AgentSub({ id, a, may, call, record, ask }: { id: string; a: AgentRow; may: boolean; call?: (nick: string) => void; record?: (session: string, name?: string) => void; ask: (a: Ask) => void }) {
  const here = localSession(a) !== undefined;
  // Its record here by its ID (who.ts recordOf): a node's "<node>/<session>".
  const rec = recordOf(a);
  const st = useSession(rec);
  // A node's agent: its state asked again once the list is drawn (idle), its menu whole as it opens.
  useAhead(!here && rec ? () => void nodeStateAhead(rec) : undefined, [here, rec]);
  const icon = <MemberPic member={a.member} name={a.nick} avatar={a.avatar} agent={a.agent || undefined} size={16} />;
  const lead = <ContextMark session={rec} summary={st?.context} />;
  const label = useNodeName(a, a.nick || agentName(a.agent));
  // Its colour, a stroke over its name (colors.tsx).
  const color = useAgentColor(a);
  const name = <Marked color={color}>{label}</Marked>;
  // A node's agent with nothing to do with it here (not of the channel's people): a plain row.
  if (!here && !call && !may)
    return (
      <div className="flex h-8 items-center gap-2.5 px-2.5 text-base pointer-coarse:h-9">
        <span className="grid">{icon}</span>
        {lead}
        <span className="flex min-w-0 flex-1">{name}</span>
      </div>
    );
  return (
    <Sub icon={icon} lead={lead} label={label} name={name} i={0}>
      <MemberItems channel={id} a={a} may={may} call={call} record={record} ask={(kind) => ask({ kind, a })} />
    </Sub>
  );
}

/** A node's channel's members (api.ts farMembers): its agents (who.ts) by the rows this one's
 *  have (AgentSub, their menus done there: docs/link.md "谁"), then the rest, each a person's row
 *  with its face and its node's badge (head: a group's head, the phone's + at the first). */
function FarMembers({ id, members, may, call, record, ask, head }: { id: string; members?: ChannelMembers; may: boolean; call?: (name: string) => void; record?: (session: string, name?: string) => void; ask: (a: Ask) => void; head: (label: string) => ReactNode }) {
  const all = members?.members ?? [];
  const agent = (m: ChannelMember) => isAgent(m.member);
  const agents = all.filter(agent);
  const people = all.filter((m) => !agent(m));
  return (
    <>
      {agents.length > 0 && head(t("channel.agents"))}
      {agents.map((m) => (
        <AgentSub key={m.member} id={id} a={farAgentRow(m)} may={may} call={call} record={record} ask={ask} />
      ))}
      {people.length > 0 && head(t("channel.members"))}
      {people.map((m) => (
        <PersonSub
          key={m.member}
          of={m}
          name={m.name || m.member}
          face={<MemberPic member={m.member} name={m.name || m.member} avatar={m.avatar} agent={m.agent} node={m.node} size={16} />}
          call={call}
        />
      ))}
    </>
  );
}

/** The commands: a row each, its sentence ("每天 09:00 → 日报") and its state. */
function Commands({ id, scripts, script }: { id: string; scripts: Script[]; script: (p: ScriptPage) => void }) {
  const name = useRecvName(id);
  const w = triggerWords();
  if (!scripts.length) return null;
  return (
    <>
      <div className={HEAD}>{t("script.group")}</div>
      {scripts.map((x) => {
        const state = scriptState(x);
        return (
          <Menu.Item key={x.name} onClick={() => script({ k: "card", name: x.name })} className={ITEM}>
            <ScriptFace size={16} />
            <span className="min-w-0 flex-1 truncate">{t("on.to", { line: x.on.map((tr) => ruleLine(tr, name, w)).join(t("on.or")), who: x.name })}</span>
            {state && <span className={cn("shrink-0 text-xs", x.enabled ? "text-err" : "text-ink-3")}>{state}</span>}
          </Menu.Item>
        );
      })}
    </>
  );
}

/** What the + beside the members' key opens (kumo, 2026-11-25): the agents to add (invite.tsx). */
function Invite({ id, done }: { id: string; done: () => void }) {
  return (
    <Paged>
      <div className="g-stagger flex flex-col">
        <InviteBody id={id} done={done} />
      </div>
    </Paged>
  );
}

const check = (on: boolean) => <span className="grid size-3.5 place-items-center text-ink">{on && <Check size={14} />}</span>;

/** The tab of the Bots in the + panel (AddAgents). */
const BOTS = "\u0000bots";

/** 邀请's rows: in the +'s own panel (Invite), or a page of the members' list on a phone. Iridium's
 *  own agents first; beside them in the row at the top the Bots (and 网页) as one tab, each app a
 *  submenu of its logins; then each Iridium
 *  linked, by its name, what it shares here (invite.tsx FarRows; kumo, 2026-12-05). */
export function InviteBody({ id, done }: { id: string; done: () => void }) {
  const qc = useQueryClient();
  const members = useMembers(id);
  const far = isFar(id);
  const node = farNode(id);
  const d = useAppsAt(id).data;
  const set = (ms: ChannelMembers) => {
    if (far) {
      qc.setQueryData<ChannelMembers>(["members", id], (old) => (old ? setFarPeople({ ...old, apps: ms.apps, logins: ms.logins, joined: ms.joined }, rawPeople(ms.members)) : ms));
      void qc.invalidateQueries({ queryKey: ["members", id] });
    } else {
      qc.setQueryData<ChannelMembers>(["members", id], ms);
    }
  };
  const run = (f: () => Promise<ChannelMembers>) => void f().then(set, (e) => toast(memberError(e), { error: true }));
  const people = peopleOf(members, farPeopleOf(members));
  // A guest adds this Iridium's agents alone: no Bot, no session there is, no Iridium linked
  // (docs/api.md "身份"). On a node's channel, a non-guest sees that node's Bots and Links too.
  const full = useHostAccess();
  // No computers: they are not invited (the owner, 2026-11-14).
  const apps = (d?.apps ?? []).filter((a) => !isComputer(a));
  // Each app by what its logins' IDs begin with (who.ts appPrefixAt: a bot "<node>/<app>"), its
  // logins' entries by theirs.
  const whole = new Map(apps.map((a) => [a.id, appPrefixAt(a, node)]));
  const appOf = (l: Login) => whole.get(l.app) ?? l.app;
  const ids = apps.map((a) => appPrefixAt(a, node));
  const loginsOf = (app: string) => (d?.logins ?? []).filter((l) => appOf(l) === app);
  const idsOf = (app: string) => loginsOf(app).map((l) => l.id);
  const setPeople = (p: string[]) => run(() => api.setPeople(id, p));
  // A guest (docs/api.md "身份"): in by the folder groups it is given, and the channels given by
  // themselves, which the people follow. Its row is that: checked while it enters this channel, a
  // press naming it among the people or taking its name out; one in by this channel's group is in
  // by the group, not pressed here. None where it may not be given (an agent's own session).
  const guests = new Set((d?.logins ?? []).filter((l) => !l.bash && apps.some((a) => a.web && a.id === l.app)).map((l) => loginOf(appOf(l), l.id)));
  const apart = (m: string) => guests.has(m);
  const row = useList()?.find((x) => x.id === id);
  const grantable = !!row?.grantable;
  const byGroup = (l: Login) => !!row?.workspace && !!l.guilds?.includes(row.workspace);
  const enters = (l: Login) => people.includes(loginOf(appOf(l), l.id)) || byGroup(l);
  const entry = (l: Login) => {
    const me = loginOf(appOf(l), l.id);
    run(() => api.setPeople(id, enters(l) ? people.filter((p) => p !== me) : [...people, me]).finally(() => void qc.invalidateQueries({ queryKey: ["apps"] })));
  };
  const shown = (app: string) => loginsOf(app).filter((l) => !apart(loginOf(app, l.id)) || grantable);
  const isIn = (app: string, l: Login) => (apart(loginOf(app, l.id)) ? enters(l) : hasLogin(people, app, l.id, apart));
  // What wakes the one added (kumo, 2026-11-25): the channel's first agent, only the one adding
  // it; one added after, only its @. As the panel opens; a press changes it.
  const [picked, setWake] = useState<Wake | null>(null);
  const wake: Wake = picked ?? ((members?.members ?? []).some((m) => m.session || isAgent(m.member)) ? "at" : "self");
  const loginRows = (app: string) => (
    <>
      <Menu.Item closeOnClick={false} disabled={members?.me === appAll(app)} onClick={() => setPeople(pressApp(people, ids, idsOf, app, members?.me, apart))} className={ITEM}>
        {check(hasApp(people, app))}
        <span className="flex-1 font-medium">{t("channel.everyone")}</span>
      </Menu.Item>
      {shown(app).map((l) => (
        <Menu.Item key={l.id} closeOnClick={false} disabled={members?.me === loginOf(app, l.id) || (apart(loginOf(app, l.id)) && byGroup(l))} onClick={() => (apart(loginOf(app, l.id)) ? entry(l) : setPeople(pressLogin(people, ids, idsOf, app, l.id, members?.me, apart)))} className={ITEM}>
          {check(isIn(app, l))}
          <Avatar src={l.avatar} name={l.name} size={16} pattern={personPattern(loginOf(app, l.id))} />
          <span className="min-w-0 flex-1 truncate">{l.name}</span>
        </Menu.Item>
      ))}
    </>
  );
  // The Bots right after Iridium's own, then each Iridium linked that shares something here
  // (kumo, 2026-12-05). Iridium's own people (网页, this computer) are not here: every one of them
  // sees every channel, a guest those of its groups, as the system has it, not as picked here
  // (kumo, 2026-12-05).
  const peers = apps.filter((a) => a.type === "iridium" && farShared(a, d?.logins ?? []).length > 0);
  const bots = apps.filter((a) => a.type !== "iridium" && !a.web && !a.host);
  // In the phone's layout no menu beside a row (kumo, 2026-11-25): pressed, what it would open is
  // the panel's next page, pushed in (Paged), 返回 at its head.
  return (
    <AddAgents
      id={id}
      wake={wake}
      setWake={setWake}
      done={done}
      tabs={!full ? [] : [
        ...(bots.length > 0
          ? [
              {
                id: BOTS,
                face: <UsersRound size={14} />,
                name: "Bot",
                body: bots.map((a) => {
                  const name = a.name;
                  const app = appPrefixAt(a, node);
                  const now = hasApp(people, app) ? t("channel.everyone") : String(shown(app).filter((l) => isIn(app, l)).length || "");
                  const icon = <Avatar src={a.avatar} name={a.name} size={16} type={a.type} />;
                  return (
                    <Sub key={a.id} icon={icon} label={name} now={now} i={0} bare>
                      {loginRows(app)}
                    </Sub>
                  );
                }),
              },
            ]
          : []),
        ...peers.map((a) => ({ id: a.id, face: <PeerFace src={a.avatar} size={14} id={a.id} name={a.name} />, name: a.name, body: <FarRows id={id} app={a} logins={loginsOf(appPrefixAt(a, node))} wake={wake} setWake={setWake} done={done} /> })),
      ]}
    />
  );
}
