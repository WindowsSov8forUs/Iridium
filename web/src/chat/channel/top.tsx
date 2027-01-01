// A channel at the top of the chat (the user, 2026-11-13): who is looking at it now and its
// members (what each receives, each agent's context as a ring) at the bar's right, each a key of
// its own. The + invites agents. Bot manages the apps and logins that can see the channel.
// An agent's row opens the menu its face has (members.tsx MemberItems: one
// implementation). The face is the title's key (chat.tsx): its card, 编辑资料 in it; on a phone in ⋯.
import { Menu } from "@base-ui/react/menu";
import { useQueryClient } from "@tanstack/react-query";
import { useQuery } from "../../api/query";
import { Archive, Bot, Check, ChevronDown, History, Plus, TextSearch, Users } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { api, farPeopleOf, rawPeople, setFarPeople } from "../../api/client";
import { TypeBot, type Agent, type AgentChoices, type App, type ChannelBot, type ChannelMember, type ChannelMembers, type Guilds, type NodeRows, type Script, type Session, type Viewer } from "../../api/types.gen";
import { agentsAt, appsAt, useApps, useAppsAt, useMe, useHostAccess } from "../../data";
import { t, useLang } from "../../i18n";
import { prefetchChannelCards, recentKindsQ } from "../../libraries";
import { getCarried, rowIn, useCarried, useList, useSession } from "../../store";
import type { SessionState as LiveSession } from "../../api/types.gen";
import { choicesQ, HERE, type At } from "../choices";
import { isAway } from "../../stream";
import { errText, toast } from "../../toast";
import { change } from "../../pending";
import { agentName, Avatar, cn, IconKey, PeerFace, TerminalIcon, Tip, MenuPortal } from "../../ui";
import { useAgentColor } from "../../agentcolor";
import { Marked } from "../../marked";
import { Face, MemberFace, MemberPic } from "./face";
import { appPrefixAt, isAgent, localSession, oneID, pairOf, recordOf } from "../../who";
import { nodeStateAhead, sessionQuotaQ } from "../../chats";
import { ContextMark } from "../meters";
import { mayAct, useMembers, useStates } from "./gate";
import { availableAgents, invitePeers, sharedKinds } from "../../agentkinds";
import { AddAgents, farAt, FarRows, intendFarChoices, ITEM, POPUP, type Wake } from "./invite";
import { HistoryRows } from "./invitehistory";
import { Deeper, PageOf, Paged, SUB, usePaged, usePages } from "./pages";
import { HISTORY_TAB, inviteBotOpen, inviteHistoryScope, onAskAdd, onPressAdd, setInviteBotOpen, takeAdd } from "./adding";
import { intendChoices } from "./pick";
import { ahead as prefetchAhead, lately, useAhead } from "../../prefetch";
import { agentRow, farAgentRow, type AgentRow } from "./lib";
import { prefetchSaveCards } from "./savecards";
import { MemberAsks, MemberItems, type Ask } from "./members";
import { ScriptFace, ScriptPop, scriptState, useScripts, type ScriptPage } from "./script";
import { ruleLine } from "./scripts";
import { triggerWords, useRecvName } from "./recv";
import { useChannelWork, WorkFaces, WorkGroups, WorkKey } from "./workkey";
import { CUScreenKey } from "./cuscreen";
import { barLog, barTerm, usePortraitBar } from "../../topbar";
import { hideLog, logAhead, showLog, useLog } from "./chatlog";
import { channelTermTarget, mayShell, openAnyTerm, termAhead } from "../../tty/open";
import { StageKey } from "./stage";
import { actsOf } from "./menu";
import { peopleOf } from "./setup";
import { farNode, isFar, nodeIn, type Placed } from "../../node";
import { NodeChip, NodeChipOf, stripNodePrefix, useNode } from "../../nodebadge";
import { PersonCard, PersonItems, usePersonActs } from "./person";

const HEAD = "truncate px-2.5 pt-2 pb-0.5 text-xs text-ink-3 select-none first:pt-1";

/** A row's name and its node's chip right after it (kumo, 2026-12-22); the room left is after both. */
function RowName({ chip, children }: { chip?: ReactNode; children: ReactNode }) {
  return (
    <span className="flex min-w-0 flex-1 items-center gap-2.5">
      {typeof children === "string" ? <span className="min-w-0 truncate">{children}</span> : children}
      {chip}
    </span>
  );
}

/** bare: no mark at the row's end (the + panel's rows: kumo, 2026-11-25). */
function Sub({ icon, label, name, lead, now, chip, i, bare, children }: { icon: ReactNode; label: string; name?: ReactNode; lead?: ReactNode; now?: string; chip?: ReactNode; i: number; bare?: boolean; children: ReactNode }) {
  return (
    <Deeper
      row={
        <>
          <span className="text-ink-2">{icon}</span>
          {lead}
          {/* name: the label as drawn (an agent's under its colour's stroke). */}
          <RowName chip={chip}>{name ?? label}</RowName>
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

/** A person in the members' list (one looking): pressed or pointed at, what
 *  may be done to them (person.tsx PersonItems), as an agent's row opens its own. Nothing to do
 *  (oneself with no @): a plain row. */
function PersonSub({ of, name, face, call }: { of?: Placed; name: string; face: ReactNode; call?: (name: string) => void }) {
  const node = useNode(of);
  const shown = stripNodePrefix(name, node);
  const acts = usePersonActs(name, call);
  if (!acts.length)
    return (
      <div className="flex h-8 items-center gap-2.5 px-2.5 text-base pointer-coarse:h-9">
        <span className="grid">{face}</span>
        <RowName chip={<NodeChip node={node} compact />}>{shown}</RowName>
      </div>
    );
  return (
    <Sub icon={face} label={shown} chip={<NodeChip node={node} compact />} i={0}>
      <PersonItems name={name} call={call} />
    </Sub>
  );
}

/** Viewers, a bound pair's two logins one (the first told), by its name and face. */
function oneViewers(vs: Viewer[]): Viewer[] {
  const seen = new Set<string>();
  const out: Viewer[] = [];
  for (const v of vs) {
    const one = oneID(v.member);
    if (seen.has(one)) continue;
    seen.add(one);
    const p = pairOf(v.member);
    out.push(p ? { ...v, name: p.name, ...(p.avatar ? { avatar: p.avatar } : {}) } : v);
  }
  return out;
}

/** The linked logins' faces fetched ahead already (TopRight). */
const facesAsked = new Set<string>();

/** The bar's right (the user, 2026-11-13): who is looking now, their faces, pressed their names;
 *  the members, a key with the faces and the count of who is looking, opening the list of them. */
export function TopRight({ id }: { id: string }) {
  useLang();
  const qc = useQueryClient();
  // A node's channel: the kinds that node has (docs/link.md "对方 agent 的操作").
  const info = useQuery(agentsAt(id)).data;
  const members = useMembers(id);
  // The channel host's offers and this login's local quota access are independent.
  const full = useHostAccess();
  const apps = useAppsAt(id).data;
  // A node's channel: what is added is that node's — its libraries, kinds, Bots and linked Iridiums
  // (docs/link.md "对方 agent 的操作": 远端和本地一样).
  const far = isFar(id);
  const { kinds, peers, noAgents } = availableAgents(info, apps, full, far);
  // open: the page merely open (prefetch.ts lately); else its keys pointed at or pressed.
  const ahead = (open = false) => {
    const ask = (q: { queryKey: readonly unknown[] }) => {
      if (!open || !lately(qc, q.queryKey)) void qc.prefetchQuery(q);
    };
    // None known yet: asked again at each look (choices.ts).
    const choices = (kind: Agent, at: At) => {
      const q = choicesQ(kind, at);
      if (qc.getQueryData<AgentChoices>(q.queryKey)?.models.length === 0) void qc.prefetchQuery(q);
      else ask(q);
    };
    prefetchChannelCards(id, qc, open);
    if (far ? full : !members?.limited) ask(recentKindsQ(far ? id : undefined, undefined, full ? inviteHistoryScope() : "me"));
    if (far) ask(agentsAt(id));
    for (const k of kinds) choices(k, { channel: id });
    for (const m of members?.members ?? []) if (isAgent(m.member) && m.agent) choices(m.agent as Agent, far ? { channel: id } : HERE);
    if (members?.limited) return;
    if (full) {
      for (const m of members?.members ?? []) {
        const sid = m.session ?? "";
        if (isAgent(m.member) && sid) ask(sessionQuotaQ(sid, getCarried<LiveSession>(`session:${sid}`)?.model));
      }
      if (far) ask(appsAt(id));
    }
    const ch = far ? id : undefined;
    // What each Iridium linked shares here, its models asked of it (InviteBody's tabs).
    for (const a of peers)
      if (a.far) {
        for (const l of sharedKinds(a, apps?.logins ?? [])) {
          choices("link" as Agent, farAt(a.id, l.id, ch));
          // Its face too (kumo, 2026-12-06: four blank faces on a slow network): fetched ahead,
          // kept by this device (public/sw.js), drawn at once as the tab opens.
          if (l.avatar && !facesAsked.has(l.avatar)) (facesAsked.add(l.avatar), (new Image().src = l.avatar));
        }
      }
  };
  // Again as a computer comes (kumo, 2026-12-01: its agents' models are asked of it the first time,
  // a while; asked once the page is idle, they are there as the + opens).
  // About to add one (the + pointed at or pressed): the kinds of the computer the panel opens on
  // asked of their agents there if not known (a probe; never for a page merely open).
  const intend = () => void intendChoices(qc, kinds, { channel: id });
  const plusAhead = { onPointerEnter: () => (ahead(), intend()), onPointerDown: () => (ahead(), intend()), onFocus: () => (ahead(), intend()) };
  useAhead(() => ahead(true), [id, kinds.join(" "), members?.members.length, apps?.logins?.length]);
  const keyAhead = prefetchAhead(() => ahead());
  // Who is looking, the one looking counted in from the first draw (kumo, 2026-11-26): as the page
  // comes back or switches channels its own viewing is not told by the stream yet, the key not the
  // bare icon meanwhile. The owner's too, this machine's own page as well (docs/node.md "所有者").
  // A bound pair's two logins are one viewer (docs/link.md "账号绑定"), by the one here.
  const told = oneViewers(useCarried<Viewer[]>(`viewers:${id}`) ?? []);
  const meRow = useMe().data;
  const mine = members?.me ?? (far ? undefined : meRow?.id || undefined);
  const viewers: Viewer[] = mine && meRow && !isAway() && !told.some((v) => oneID(v.member) === oneID(mine)) ? [{ member: mine, name: meRow.name, pages: 1, since: Date.now() }, ...told] : told;
  const joinedBots = [...(members?.bots ?? [])].sort((a, b) => (b.createdAt ?? 0) - (a.createdAt ?? 0) || a.member.localeCompare(b.member));
  const onlineBots = joinedBots.filter((b) => b.online);
  const stackItems = [
    ...viewers.map((v) => ({ member: v.member, name: v.name ?? "", avatar: v.avatar })),
    ...onlineBots.map((b) => ({ member: b.member, name: b.name, avatar: b.avatar })),
  ].slice(0, 3);
  const readyCount = viewers.length + onlineBots.length;
  // What an agent's menu asks with from the list (清空, 移出, 注入记录): the cards the face's
  // menu asks with, under the members' key.
  const key = useRef<HTMLButtonElement>(null);
  const [asked, setAsked] = useState<Ask | null>(null);
  // A script's card, or a new one, out of the members' key (script.tsx): its pages in one popover.
  const [script, setScript] = useState<ScriptPage | null>(null);
  // The + open by itself on a channel just made with no agent (create.tsx), once it may be
  // pressed (its members known). A guest too, of a channel it is in; a node's channel's too.
  const may = mayAct(members) && !members?.limited;
  const canInvite = may && !noAgents;
  const [adding, setAdding] = useState(false);
  // In the phone's layout no + of its own (kumo + Neon, 2026-11-26): the members' list has it at
  // its first row's end, pushing 邀请 as its next page; opened by itself, the list opens on it.
  const phone = usePaged();
  const bar = usePortraitBar();
  const logKey = barLog.use();
  const logOpen = useLog((l) => !!l?.open && l.channel === id);
  const termKey = barTerm.use();
  const shellTargets = (apps?.apps ?? []).filter((a) => mayShell(a, meRow));
  const showPlusKey = !phone || bar.invite;
  const mergeWorkOnPhone = phone && !bar.splitFaces;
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
    const take = () => canInvite && takeAdd(id) && (ahead(), intend(), !showPlusKey ? (setInviteFirst(true), setListOpen(true)) : setAdding(true));
    take();
    return onAskAdd(take);
  }, [id, canInvite, showPlusKey]);
  // ⋯'s 添加 Agent on a phone: the computer's + panel, under the members' key.
  useEffect(() => onPressAdd((at) => at === id && canInvite && (ahead(), intend(), setAdding(true))));
  // Asked for as the bar is drawn: the list and each card open whole (a non-guest's).
  useScripts(id);
  // Phone 3A merge: single right-side Activity/Members capsule shows live working agents when active
  // (falling back to viewers when idle), opening a combined popup with Working above Members.
  const phoneWork = useChannelWork(id, members, mergeWorkOnPhone && listOpen);
  const showPhoneWork = mergeWorkOnPhone && phoneWork.on;
  const maxViewers = phone ? 2 : 3;
  return (
    <span className={cn("flex shrink-0 items-center", phone ? "gap-0" : "gap-0.5")}>
      {/* Independent channel pages key (shown only when pages exist) side-by-side with Desktop key. */}
      <StageKey id={id} />
      {logKey && (
        <IconKey label={t("log.title")} tipSide="bottom" data-log-key={id} {...prefetchAhead(() => logAhead(id))} aria-expanded={logOpen} onClick={() => (logOpen ? hideLog() : showLog(id))} className={cn("aria-expanded:g-picked", phone && "h-9 w-8 pointer-coarse:h-9 pointer-coarse:w-8")}>
          <TextSearch size={16} />
        </IconKey>
      )}
      {termKey && shellTargets.length > 0 && (
        <IconKey
          data-top-term=""
          label={t("tty.title")}
          tipSide="bottom"
          {...prefetchAhead(termAhead)}
          onClick={() => {
            const nr = getCarried<NodeRows>("noderows") ?? qc.getQueryData<NodeRows>(["noderows"]);
            const target = channelTermTarget({
              id,
              targets: shellTargets,
              list: getCarried<Session[]>("list"),
              guilds: getCarried<Guilds>("guilds")?.guilds,
              farChannels: nr?.channels,
              farGuilds: nr?.guilds,
            });
            void openAnyTerm(target.computer, target.cwd);
          }}
          className={phone ? "h-9 w-8 pointer-coarse:h-9 pointer-coarse:w-8" : undefined}
        >
          <TerminalIcon size={16} />
        </IconKey>
      )}
      <CUScreenKey id={id} hideIdleOnPhone={!bar.cu} />
      {(!phone || bar.splitFaces) && <WorkKey id={id} members={members} />}
      {/* Each kind's models asked for once idle and as the key is pointed at, pressed or opened,
          for 邀请's menus to pop at once (pick.tsx). */}
      <Menu.Root open={listOpen} onOpenChange={(open) => (setListOpen(open), open ? ahead() : setInviteFirst(false))}>
        <Menu.Trigger
          render={
            <button
              ref={key}
              type="button"
              aria-label={showPhoneWork ? `${phoneWork.label} ${phoneWork.ws.length}` : t("channel.ready")}
              {...keyAhead}
              className={cn(
                "g-press relative flex items-center rounded-md text-ink-2 hover:g-picked hover:text-ink data-popup-open:g-picked",
                phone ? "h-9 gap-0.5 px-1" : "h-8 gap-1 px-2 pointer-coarse:h-10",
              )}
            >
              {showPhoneWork ? (
                <WorkFaces work={phoneWork} phone />
              ) : (
                <>
                  {/* Real viewers first, then online joined Bots; offline Bots excluded from count. */}
                  {stackItems.length ? (
                    <span className="flex items-center">
                      {stackItems.slice(0, maxViewers).map((v, i) => (
                        <span
                          key={v.member}
                          className={cn("grid rounded-face ring-paper", phone ? "ring-[1.5px]" : "ring-2")}
                          style={{ marginLeft: i ? (phone ? -7 : -5) : 0, zIndex: 3 - i }}
                        >
                          <MemberFace member={v.member} name={v.name} avatar={v.avatar} size={phone ? 17 : 18} />
                        </span>
                      ))}
                    </span>
                  ) : (
                    <Users size={16} />
                  )}
                  {readyCount > 0 && <span className="text-xs tabular-nums">{readyCount}</span>}
                </>
              )}
            </button>
          }
        />
        <MenuPortal>
          <Menu.Positioner side="bottom" align="end" sideOffset={6} collisionPadding={8} className="z-50">
            {/* On a phone as wide as the work key's panel, whose rows it has. */}
            <Menu.Popup finalFocus={false} className={cn(POPUP, SUB, phone ? "w-[min(calc(400px*var(--s)),calc(100vw-16px))]" : "w-[min(calc(344px*var(--s)),calc(100vw-16px))]")}>
              <Paged>
                <div className="g-stagger flex flex-col">
                  {showPhoneWork && (
                    <>
                      <div className={HEAD}>{`${t("stage.working")} · ${phoneWork.ws.length}`}</div>
                      <WorkGroups work={phoneWork} />
                      <div className="my-1.5 border-t border-edge" />
                    </>
                  )}
                  <MemberList id={id} intend={intend} canInvite={!noAgents} viewers={viewers} joinedBots={joinedBots} ask={setAsked} script={(p) => requestAnimationFrame(() => setScript(p))} inviteFirst={inviteFirst} done={() => setListOpen(false)} />
                </div>
              </Paged>
            </Menu.Popup>
          </Menu.Positioner>
        </MenuPortal>
      </Menu.Root>
      {canInvite && (
        <Menu.Root open={adding} onOpenChange={(open) => (setAdding(open), open && ahead())}>
          {showPlusKey && (
            <Tip label={t("channel.invite")} side="bottom">
              <Menu.Trigger
                render={
                  <button
                    type="button"
                    aria-label={t("channel.invite")}
                    {...plusAhead}
                    className={cn(
                      "g-press grid shrink-0 place-items-center rounded-md text-ink-2 hover:g-picked hover:text-ink data-popup-open:g-picked",
                      phone ? "h-9 w-8" : "size-8 pointer-coarse:size-10",
                    )}
                  >
                    <Plus size={16} />
                  </button>
                }
              />
            </Tip>
          )}
          <MenuPortal>
            <Menu.Positioner anchor={showPlusKey ? undefined : key} side="bottom" align="end" sideOffset={6} collisionPadding={8} className="z-50">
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
 *  asks with, ask, drawn by the bar); no people, nor a Bot's logins (kumo, 2026-12-15: one is
 *  called by typing @); who is looking under the agents; the commands of its IR, each pressed its
 *  card (script); then 邀请. */
function MemberList({ id, intend, canInvite = true, viewers, joinedBots, ask, script, inviteFirst, done }: { id: string; intend: () => void; canInvite?: boolean; viewers: Viewer[]; joinedBots: ChannelBot[]; ask: (a: Ask) => void; script: (p: ScriptPage) => void; inviteFirst?: boolean; done: () => void }) {
  const list = useList();
  // A guest: its agents as a member has them; no record, no scripts (docs/access.md "成员").
  const full = useHostAccess();
  const scripts = useScripts(id) ?? [];
  const members = useMembers(id);
  const speaks = mayAct(members);
  const may = speaks && !members?.limited;
  const agents = (members?.members ?? []).filter((m) => m.session);
  // Each one's light as the page's header has it (lib.ts agentRow): its carried state first.
  const states = useStates(agents.map((m) => m.session!));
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
  const plus = !!pages && may && canInvite;
  const openPage = (id: string, title: string) => {
    if (pages && !pages.stack.some((p) => p.id === id)) pages.push({ id, title });
  };
  const invite = () => openPage(inviteId, t("channel.invite"));
  useEffect(() => {
    if (plus && inviteFirst) invite();
  }, [plus, inviteFirst]);
  const viewing = viewers.length > 0 ? t("channel.viewing") : "";
  const first = agents.length > 0 || (isFar(id) && (members?.members ?? []).some((m) => isAgent(m.member))) ? t("channel.agents") : viewing || (joinedBots.length > 0 ? "Bot" : "");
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
  // A node's channel: its agents as it has them (FarMembers).
  const far = isFar(id);
  const botRow = (b: ChannelBot, i: number) => (
    <Deeper
      key={b.member}
      title={b.name}
      i={i}
      popup={cn(POPUP, "overflow-hidden p-0 w-[min(calc(320px*var(--s)),calc(100vw-16px))]")}
      row={
        <span className={cn("flex min-w-0 flex-1 items-center gap-2.5", !b.online && "opacity-50 grayscale")}>
          <MemberFace member={b.member} name={b.name} avatar={b.avatar} node={b.node} size={16} />
          <RowName chip={<NodeChipOf of={b.node ? { member: b.member, node: b.node } : b.member} compact />}>{b.name}</RowName>
          <span className="shrink-0 text-xs text-ink-3">{b.online ? t("bot.online") : t("bot.offline")}</span>
        </span>
      }
    >
      <PersonCard user={b.member} name={b.name} avatar={b.avatar} call={speaks ? lent.call : undefined} />
    </Deeper>
  );
  return (
    <>
      {plus && !first && head("")}
      {plus && pages && (
        <PageOf pages={pages} id={inviteId} title={t("channel.invite")} bare>
          <InviteBody id={id} done={done} />
        </PageOf>
      )}
      {far ? (
        <FarMembers id={id} members={members} may={may} call={speaks ? lent.call : undefined} record={full && !members?.limited ? lent.record : undefined} ask={ask} head={head} done={done} />
      ) : (
        <>
      {/* No agents, no head for them (kumo, 2026-11-25). */}
      {agents.length > 0 && head(t("channel.agents"))}
      {agents.map((m, i) => {
        const a = agentRow(m.session!, m, states[i], rowIn(list, m.session));
        return <AgentSub key={m.member} id={id} a={a} may={may} call={lent.call} record={full && !members?.limited ? lent.record : undefined} ask={ask} done={done} />;
      })}
        </>
      )}
      {/* Who is looking under the agents (kumo, 2026-11-27): one coming or going moves no row
          above. Each opens as an agent does (kumo, 2026-11-30). */}
      {viewers.length > 0 && (
        <>
          {head(t("channel.viewing"))}
          {viewers.map((v) => (
            <PersonSub key={v.member} of={v.member} name={v.name ?? ""} face={<MemberFace member={v.member} name={v.name} avatar={v.avatar} size={16} />} call={speaks ? lent.call : undefined} />
          ))}
        </>
      )}
      {joinedBots.length > 0 && (
        <>
          {head("Bot")}
          {joinedBots.slice(0, 3).map((b, i) => botRow(b, i))}
          {joinedBots.length > 3 && (
            <Deeper
              title={t("bot.all")}
              i={3}
              popup={cn(POPUP, SUB)}
              row={
                <>
                  <Bot size={15} className="shrink-0 text-ink-2" />
                  <span className="min-w-0 flex-1 truncate">{t("bot.all")}</span>
                </>
              }
            >
              <div className="g-stagger flex max-h-[min(calc(320px*var(--s)),55vh)] flex-col overflow-y-auto">
                {joinedBots.map((b, i) => botRow(b, i))}
              </div>
            </Deeper>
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
function AgentSub({ id, a, may, call, record, ask, done }: { id: string; a: AgentRow; may: boolean; call?: (nick: string) => void; record?: (session: string, name?: string) => void; ask: (a: Ask) => void; done?: () => void }) {
  const qc = useQueryClient();
  const full = useHostAccess();
  const here = localSession(a) !== undefined;
  // Its record here by its ID (who.ts recordOf): a node's "<node>/<session>".
  const rec = recordOf(a);
  const st = useSession(rec);
  // A node's agent: its state asked again once the list is drawn (idle), its menu whole as it opens.
  useAhead(
    rec
      ? () => {
          if (!here) void nodeStateAhead(rec);
          if (full) void qc.prefetchQuery(sessionQuotaQ(rec, st?.model));
          if (full && may) prefetchSaveCards(qc, rec, id);
        }
      : undefined,
    [here, full, may, id, rec, st?.model, qc],
  );
  const icon = <MemberPic member={a.member} name={a.nick} avatar={a.avatar} agent={a.agent || undefined} size={16} />;
  const lead = <ContextMark session={rec} summary={st?.context} />;
  const label = a.nick || agentName(a.agent);
  const node = useNode(a);
  // Its colour, a stroke over its name (colors.tsx).
  const color = useAgentColor(a);
  const name = <Marked color={color}>{label}</Marked>;
  // A node's agent with nothing to do with it here (not of the channel's people): a plain row.
  if (!here && !call && !may)
    return (
      <div className="flex h-8 items-center gap-2.5 px-2.5 text-base pointer-coarse:h-9">
        <span className="grid">{icon}</span>
        {lead}
        <RowName chip={<NodeChip node={node} compact />}>{name}</RowName>
      </div>
    );
  return (
    <Sub icon={icon} lead={lead} label={label} name={name} chip={<NodeChip node={node} compact />} i={0}>
      <MemberItems channel={id} a={a} may={may} call={call} record={record} ask={(kind) => ask({ kind, a })} done={done} />
    </Sub>
  );
}

/** A node's channel's agents (api.ts farMembers; who.ts) by the rows this one's have (AgentSub,
 *  their menus done there: docs/link.md "谁"); its people not listed (kumo, 2026-12-15: one is
 *  called by typing @). head: a group's head, the phone's + at the first. */
function FarMembers({ id, members, may, call, record, ask, head, done }: { id: string; members?: ChannelMembers; may: boolean; call?: (name: string) => void; record?: (session: string, name?: string) => void; ask: (a: Ask) => void; head: (label: string) => ReactNode; done?: () => void }) {
  const agents = (members?.members ?? []).filter((m) => isAgent(m.member));
  return (
    <>
      {agents.length > 0 && head(t("channel.agents"))}
      {agents.map((m) => (
        <AgentSub key={m.member} id={id} a={farAgentRow(m)} may={may} call={call} record={record} ask={ask} done={done} />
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

type BotEntry = { id: string; name: string; avatar?: string; online: boolean; hasOwner: boolean; group: string };

/** node's Bots (none: this Iridium's), newest first, each by its ID. */
const botEntriesOf = (apps: App[], node: string | undefined, group: string): BotEntry[] =>
  apps
    .filter((a) => a.type === TypeBot)
    .sort((a, b) => (b.createdAt ?? 0) - (a.createdAt ?? 0) || a.id.localeCompare(b.id))
    .map((a) => ({ id: appPrefixAt(a, node), name: a.name, avatar: a.avatar, online: a.online, hasOwner: !!a.owner, group }));

/** Collapsible Bot section at the foot of the + panel (visible across node tabs): collapsed by
 *  default, remembers its last expanded/collapsed state, sorted newest→oldest, capped at 5 inline
 *  before "全部 Bot ›". */
export function BotList({ id }: { id: string }) {
  const qc = useQueryClient();
  const [open, setOpen] = useState(inviteBotOpen);
  const members = useMembers(id);
  const far = isFar(id);
  const node = farNode(id);
  const d = useAppsAt(id).data;
  const localData = useApps().data;
  const set = (ms: ChannelMembers) => {
    if (far) {
      qc.setQueryData<ChannelMembers>(["members", id], (old) => (old ? setFarPeople({ ...old, apps: ms.apps, logins: ms.logins, bots: ms.bots, joined: ms.joined }, rawPeople(ms.members)) : ms));
      void qc.invalidateQueries({ queryKey: ["members", id] });
    } else {
      qc.setQueryData<ChannelMembers>(["members", id], ms);
    }
  };
  const run = (f: () => Promise<ChannelMembers>) => void f().then(set, (e) => toast(errText(e), { error: true }));
  const people = peopleOf(members, farPeopleOf(members));
  const hostLabel = far ? nodeIn(node!, localData?.apps).name : t("bot.local");
  const remoteBots = botEntriesOf(d?.apps ?? [], node, hostLabel);
  const localBots = far ? botEntriesOf(localData?.apps ?? [], undefined, t("bot.local")) : [];
  const entries = [...remoteBots, ...localBots];
  if (!entries.length) return null;

  const isJoined = (e: BotEntry) => (members?.bots ?? []).some((b) => b.member === e.id);
  const toggleOpen = () => {
    const next = !open;
    setOpen(next);
    setInviteBotOpen(next);
  };

  // Everyone else stays as they are, "*" too: it brings no Bot in.
  const toggle = (e: BotEntry) => {
    setInviteBotOpen(true);
    run(() => api.setPeople(id, isJoined(e) ? people.filter((p) => p !== e.id) : [...people, e.id]));
  };

  const renderRow = (e: BotEntry) => {
    const joined = isJoined(e);
    const faded = !e.hasOwner || !e.online;
    const status = !e.hasOwner ? t("bot.noOwner") : e.online ? t("bot.online") : t("bot.offline");
    return (
      <Menu.Item key={e.id} closeOnClick={false} disabled={!e.hasOwner} onClick={() => toggle(e)} className={ITEM}>
        {check(joined)}
        <span className={cn("flex min-w-0 flex-1 items-center gap-2", faded && "opacity-50 grayscale")}>
          <Avatar src={e.avatar} name={e.name} size={16} type="bot" />
          <span className="min-w-0 flex-1 truncate">{e.name}</span>
          <span className="shrink-0 text-xs text-ink-3">{status}</span>
        </span>
      </Menu.Item>
    );
  };

  const renderGrouped = (list: BotEntry[]) => {
    const groups = new Set(list.map((e) => e.group));
    if (groups.size <= 1) return list.map(renderRow);
    const seen = new Set<string>();
    return list.flatMap((e) => {
      const head = !seen.has(e.group) ? [<div key={`h:${e.group}`} className={HEAD}>{e.group}</div>] : [];
      seen.add(e.group);
      return [...head, renderRow(e)];
    });
  };

  return (
    <div className="mt-1 border-t border-(--edge) pt-1">
      <button
        type="button"
        data-bot-toggle=""
        aria-expanded={open}
        onClick={toggleOpen}
        className="g-press flex h-7 w-full cursor-pointer items-center gap-1.5 rounded-md px-2 text-xs text-ink-2 outline-none select-none hover:g-picked hover:text-ink pointer-coarse:h-9"
      >
        <Bot size={13} className="shrink-0 text-ink-3" />
        <span className="font-medium">Bot</span>
        <span className="text-[11px] tabular-nums text-ink-3">{entries.length}</span>
        <ChevronDown size={13} className={cn("ml-auto shrink-0 text-ink-3 transition-transform duration-(--dur-2)", !open && "-rotate-90")} />
      </button>
      {open && (
        <div className="mt-0.5 flex flex-col">
          {renderGrouped(entries.slice(0, 5))}
          {entries.length > 5 && (
            <Deeper
              title={t("bot.all")}
              i={0}
              popup={cn(POPUP, SUB)}
              row={
                <>
                  <Bot size={15} className="shrink-0 text-ink-2" />
                  <span className="min-w-0 flex-1 truncate">{t("bot.all")}</span>
                </>
              }
            >
              <div className="g-stagger flex max-h-[min(calc(320px*var(--s)),55vh)] flex-col overflow-y-auto">
                {renderGrouped(entries)}
              </div>
            </Deeper>
          )}
        </div>
      )}
    </div>
  );
}

/** Invite agents from this channel's node or an Iridium linked to it. */
export function InviteBody({ id, done }: { id: string; done: () => void }) {
  const qc = useQueryClient();
  const members = useMembers(id);
  const full = useHostAccess();
  const far = isFar(id);
  const d = useAppsAt(id).data;
  const info = useQuery(agentsAt(id)).data;
  const { kinds } = availableAgents(info);
  // What wakes the one added (kumo, 2026-11-25): the channel's first agent, only the one adding
  // it; one added after, only its @. As the panel opens; a press changes it.
  const [picked, setWake] = useState<Wake | null>(null);
  const wake: Wake = picked ?? ((members?.members ?? []).some((m) => m.session || isAgent(m.member)) ? "at" : "self");
  const peers = invitePeers(d, full, far);
  const showHistory = far ? full : !members?.limited;
  const historyTab = showHistory
    ? {
        id: HISTORY_TAB,
        face: <History size={14} className="shrink-0" />,
        name: t("invite.history"),
        intend: () => void qc.prefetchQuery(recentKindsQ(far ? id : undefined, undefined, full ? inviteHistoryScope() : "me")),
        body: <HistoryRows id={id} kinds={kinds} peers={peers} logins={d?.logins ?? []} apps={d ?? undefined} wake={wake} setWake={setWake} done={done} />,
      }
    : undefined;
  return (
    <AddAgents
      id={id}
      wake={wake}
      setWake={setWake}
      done={done}
      history={historyTab}
      tabs={peers.map((a) => {
        const logins = (d?.logins ?? []).filter((l) => l.app === a.id);
        return {
          id: a.id,
          face: <PeerFace src={a.avatar} size={14} id={a.id} name={a.name} />,
          name: a.name,
          intend: () => intendFarChoices(qc, id, a, logins, true),
          body: <FarRows id={id} app={a} logins={logins} wake={wake} setWake={setWake} done={done} />,
        };
      })}
      footer={full && !members?.limited ? <BotList id={id} /> : undefined}
    />
  );
}
