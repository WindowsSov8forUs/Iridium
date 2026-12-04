// A channel at the top of the chat (the user, 2026-11-13): who is looking at it now and its
// members (what each receives, each agent's context as a ring) at the bar's right, each a key of
// its own; 邀请 among the members: agents (invite.tsx) and people, an app a submenu of its
// logins. An agent's row opens the menu its face has (members.tsx MemberItems: one
// implementation). The face is the title's key (chat.tsx): its card, 编辑资料 in it; on a phone in ⋯.
import { Menu } from "@base-ui/react/menu";
import { useQueryClient } from "@tanstack/react-query";
import { useQuery } from "../../api/query";
import { Archive, Check, PencilLine, Plus, Users } from "lucide-react";
import { useEffect, useRef, useState, type CSSProperties, type ReactNode } from "react";
import { api } from "../../api/client";
import type { Agent, ChannelMember, ChannelMembers, Login, Script, Viewer } from "../../api/types.gen";
import { agentsQ, isComputer, useApps, useMachines, useMe, useManages } from "../../data";
import { t, useLang } from "../../i18n";
import { useMachine } from "../../machines";
import { prefetchRoles } from "../../roles";
import { useCarried, useList, useSession } from "../../store";
import { errText, toast } from "../../toast";
import { change } from "../../pending";
import { agentName, Avatar, cn, ServerFace, Tip, MenuPortal } from "../../ui";
import { openEdit } from "./editing";
import { Face, MemberFace } from "./face";
import { ContextMark } from "../meters";
import { mayAct, useMembers } from "./gate";
import { AddAgents, ITEM, POPUP, type Wake } from "./invite";
import { Deeper, PageOf, Paged, usePaged, usePages } from "./pages";
import { onAskAdd, onPressAdd, takeAdd } from "./adding";
import { intendChoices, prefetchChoices } from "./pick";
import { ahead as prefetchAhead, useAhead } from "../../prefetch";
import { memberError } from "./key";
import type { AgentRow } from "./lib";
import { MemberAsks, MemberItems, type Ask } from "./members";
import { ScriptFace, ScriptPop, scriptState, useScripts, type ScriptPage } from "./script";
import { onOf, ruleLine } from "./scripts";
import { triggerWords, useRecvName } from "./recv";
import { WorkKey } from "./workkey";
import { actsOf } from "./menu";
import { appAll, hasApp, hasLogin, loginOf, peopleOf, pressApp, pressLogin } from "./setup";
import { PersonItems, usePersonActs } from "./person";
import { userOf } from "./lib";

const SUB = "no-bar max-h-[min(480px,50dvh,var(--available-height))] min-w-60 max-w-[calc(100vw-16px)] overflow-y-auto p-1.5";
const HEAD = "truncate px-2.5 pt-2 pb-0.5 text-xs text-ink-3 select-none first:pt-1";

/** bare: no mark at the row's end (the + panel's rows: kumo, 2026-11-25). */
function Sub({ icon, label, lead, now, i, bare, children }: { icon: ReactNode; label: string; lead?: ReactNode; now?: string; i: number; bare?: boolean; children: ReactNode }) {
  return (
    <Deeper
      row={
        <>
          <span className="text-ink-2">{icon}</span>
          {lead}
          <span className="min-w-0 flex-1 truncate">{label}</span>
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
function PersonSub({ member, name, face, call, mine }: { member: string; name: string; face: ReactNode; call?: (name: string) => void; mine?: boolean }) {
  const user = userOf(member);
  const acts = usePersonActs(user, name, call, !mine);
  if (!acts.length)
    return (
      <div className="flex h-8 items-center gap-2.5 px-2.5 text-base pointer-coarse:h-9">
        <span className="grid">{face}</span>
        <span className="min-w-0 flex-1 truncate">{name}</span>
      </div>
    );
  return (
    <Sub icon={face} label={name} i={0}>
      <PersonItems user={user} name={name} call={call} dm={!mine} />
    </Sub>
  );
}

/** The apps brought into a channel, other than ir_web and the host (every new channel's), each
 *  with its logins there: all its approved ones where it came in whole (app/*), else those
 *  named. An app in whole with no login yet: itself, a row. */
function useAppGroups(members?: ChannelMembers) {
  const d = useApps().data;
  const people = peopleOf(members);
  const out: { app: string; name: string; rows: { member: string; name: string; avatar?: string }[] }[] = [];
  for (const a of d?.apps ?? []) {
    if (a.web || a.host || isComputer(a)) continue;
    const whole = hasApp(people, a.id);
    const logins = (d?.logins ?? []).filter((l) => l.app === a.id && (l.approvedAt || 0) > 0 && (whole || hasLogin(people, a.id, l.id)));
    const rows = logins.map((l) => ({ member: `${a.id}/${l.id}`, name: l.name, avatar: l.avatar }));
    if (whole && !rows.length) rows.push({ member: `${a.id}/*`, name: a.name, avatar: a.avatar });
    if (rows.length) out.push({ app: a.id, name: a.name, rows });
  }
  return out;
}

const check = (on: boolean) => <span className="grid size-3.5 place-items-center text-ink">{on && <Check size={14} />}</span>;

/** The bar's right (the user, 2026-11-13): who is looking now, their faces, pressed their names;
 *  the members, a key with the faces and the count of who is looking, opening the list of them. */
export function TopRight({ id }: { id: string }) {
  useLang();
  const qc = useQueryClient();
  const list = useList();
  // The first screen can arrive before the sidebar's list.
  const row = useSession(id) ?? list?.find((x) => x.id === id);
  const here = useMachine(row?.machine);
  const local = (useQuery(agentsQ).data ?? []).filter((a) => !a.missing).map((a) => a.agent);
  const kinds = row?.machine ? (here?.online ? here.agents.map((a) => a.agent as Agent) : []) : local;
  const machines = useMachines(!!row?.machine);
  const members = useMembers(id);
  // The other computers' kinds too, where they would run (invite.tsx); its agents' own model
  // menus too (members.tsx MemberItems: at their machine, none: here).
  // A guest adds no agent and no one, and sets no agent's model (docs/api.md "身份"):
  // nothing of that asked ahead, no + (hidden, not greyed).
  const full = useManages();
  const ahead = () => {
    if (!full) return;
    prefetchRoles();
    prefetchChoices(qc, kinds, { channel: id });
    for (const m of members?.members ?? []) if (m.session && m.agent) prefetchChoices(qc, [m.agent as Agent], { machine: list?.find((x) => x.id === m.session)?.machine || undefined });
    for (const m of machines) if (m.online && m.id !== row?.machine) prefetchChoices(qc, m.agents.map((a) => a.agent as Agent), { machine: m.id });
  };
  // Again as a computer comes (kumo, 2026-12-01: its agents' models are asked of it the first time,
  // a while; asked once the page is idle, they are there as the + opens).
  // About to add one (the + pointed at or pressed): the kinds of the computer the panel opens on
  // asked of their agents there if not known (a probe; never for a page merely open).
  const intend = () => intendChoices(qc, kinds, { channel: id });
  const plusAhead = { onPointerEnter: () => (ahead(), intend()), onPointerDown: () => (ahead(), intend()), onFocus: () => (ahead(), intend()) };
  const keyAhead = useAhead(ahead, [id, kinds.join(" "), members?.members.length, machines.map((m) => (m.online ? `${m.id}:${m.agents.map((a) => a.agent).join(",")}` : "")).join(" ")]);
  // Who is looking, the one looking counted in from the first draw (kumo, 2026-11-26): as the page
  // comes back its own viewing is not told yet, the key not the bare icon meanwhile. Not the
  // host's own page: it is no one looking (server viewing).
  const told = useCarried<Viewer[]>(`viewers:${id}`) ?? [];
  const meRow = useMe().data;
  const mine = members?.me;
  const viewers = mine && meRow && !meRow.host && !mine.startsWith("local/") && !told.some((v) => v.member === mine) ? [{ member: mine, name: meRow.name, pages: 1, since: Date.now() }, ...told] : told;
  // What an agent's menu asks with from the list (清空, 移出, 注入记录): the cards the face's
  // menu asks with, under the members' key.
  const key = useRef<HTMLButtonElement>(null);
  const [asked, setAsked] = useState<Ask | null>(null);
  // A script's card, or a new one, out of the members' key (script.tsx): its pages in one popover.
  const [script, setScript] = useState<ScriptPage | null>(null);
  // The + open by itself on a channel just made with no agent (create.tsx), once it may be
  // pressed (its members known).
  const may = mayAct(members) && full;
  const [adding, setAdding] = useState(false);
  // In the phone's layout no + of its own (kumo + Neon, 2026-11-26): the members' list has it at
  // its first row's end, pushing 邀请 as its next page; opened by itself, the list opens on it.
  const phone = usePaged();
  const [listOpen, setListOpen] = useState(false);
  const [inviteFirst, setInviteFirst] = useState(false);
  useEffect(() => {
    const take = () => may && takeAdd(id) && (ahead(), intend(), phone ? (setInviteFirst(true), setListOpen(true)) : setAdding(true));
    take();
    return onAskAdd(take);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id, may, phone]);
  // ⋯'s 添加 Agent on a phone: the computer's + panel, under the members' key.
  useEffect(() => onPressAdd((at) => at === id && may && (ahead(), setAdding(true))));
  // Asked for as the bar is drawn: the list and each card open whole (a non-guest's).
  useScripts(id);
  return (
    <span className="g-fade flex shrink-0 items-center gap-0.5">
      {/* Who works, a key left of the members' (kumo + Neon, 2026-11-26). */}
      <WorkKey id={id} />
      {/* Each kind's models asked for once idle and as the key is pointed at, pressed or opened,
          for 邀请's menus to pop at once (pick.tsx). */}
      <Menu.Root open={listOpen} onOpenChange={(open) => (setListOpen(open), open ? ahead() : setInviteFirst(false))}>
        <Tip label={t("channel.ready")} side="bottom">
          <Menu.Trigger
            render={
              <button ref={key} type="button" aria-label={t("channel.ready")} {...keyAhead} className="g-press flex h-8 items-center gap-1 rounded-md px-2 text-ink-2 hover:g-picked hover:text-ink data-popup-open:g-picked pointer-coarse:h-10">
                {/* Who is looking, their faces in place of the icon and how many they are: one key,
                    not two side by side; the members' count said nothing (kumo, 2026-11-25). The
                    names at the menu's head. */}
                {viewers.length ? (
                  <span className="flex items-center">
                    {viewers.slice(0, 3).map((v, i) => (
                      <span key={v.member} className="grid rounded-full ring-2 ring-paper" style={{ marginLeft: i ? -5 : 0, zIndex: 3 - i }}>
                        <MemberFace member={v.member} name={v.name} size={18} />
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
            <Menu.Popup finalFocus={false} className={cn(POPUP, SUB, "w-[min(344px,calc(100vw-16px))]")}>
              <Paged>
                <div className="g-stagger flex flex-col">
                  <MemberList id={id} intend={intend} viewers={viewers} ask={setAsked} script={(p) => requestAnimationFrame(() => setScript(p))} inviteFirst={inviteFirst} done={() => setListOpen(false)} />
                </div>
              </Paged>
            </Menu.Popup>
          </Menu.Positioner>
        </MenuPortal>
      </Menu.Root>
      {/* 邀请, a key of its own (kumo, 2026-11-25): what it opens is the agents to add and the people. */}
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
              <Menu.Popup finalFocus={false} className={cn(POPUP, SUB, "w-[min(344px,calc(100vw-16px))]")}>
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
  // A guest: the members to see and @, nothing to change, no scripts (docs/api.md "身份").
  const full = useManages();
  const scripts = useScripts(id) ?? [];
  const members = useMembers(id);
  const speaks = mayAct(members);
  const may = speaks && full;
  const agents = (members?.members ?? []).filter((m) => m.session);
  const groups = useAppGroups(members);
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
  // 返回 at its head: as the computer's + opens it, its computers' row at the top (kumo, 2026-11-26).
  const pages = usePages();
  const inviteId = `invite:${id}`;
  const plus = !!pages && may;
  const invite = () => pages && !pages.stack.some((p) => p.id === inviteId) && pages.push({ id: inviteId, title: t("channel.invite") });
  useEffect(() => {
    if (plus && inviteFirst) invite();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [plus, inviteFirst]);
  const first = agents.length > 0 ? t("channel.agents") : groups[0]?.name ?? (viewers.length > 0 ? t("channel.viewing") : "");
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
  return (
    <>
      {plus && !first && head("")}
      {plus && pages && (
        <PageOf pages={pages} id={inviteId} title={t("channel.invite")} bare>
          <InviteBody id={id} done={done} />
        </PageOf>
      )}
      {/* No agents, no head for them (kumo, 2026-11-25). */}
      {agents.length > 0 && head(t("channel.agents"))}
      {agents.map((m) => {
        const row = list?.find((x) => x.id === m.session);
        const agent = m.agent ?? row?.agent ?? "claude";
        const a: AgentRow = { session: m.session!, member: m.member, agent, nick: m.nick ?? "", name: m.name ?? agentName(agent), status: m.status ?? row?.status ?? "idle", on: onOf(m.on) };
        return (
          <Sub key={m.member} icon={<Face id={m.session!} agent={agent} size={16} />} lead={<ContextMark session={m.session!} />} label={m.nick || agentName(agent)} i={0}>
            <MemberItems channel={id} a={a} may={may} call={lent.call} record={full ? lent.record : undefined} ask={(kind) => ask({ kind, a })} />
          </Sub>
        );
      })}
      {/* Each app brought in, by its name, its logins under it (kumo, 2026-11-30): all of them
          where it came in whole, else those named. ir_web's and the host's are every new
          channel's: not listed. */}
      {groups.map((g) => (
        <div key={g.app} className="contents">
          {head(g.name)}
          {g.rows.map((r) => (
            <PersonSub key={r.member} member={r.member} name={r.name} face={<Avatar src={r.avatar} name={r.name} size={16} />} call={speaks ? lent.call : undefined} />
          ))}
        </div>
      ))}
      {/* Who is looking under the agents (kumo, 2026-11-27): one coming or going moves no row
          above. Each opens as an agent does (kumo, 2026-11-30). */}
      {viewers.length > 0 && (
        <>
          {head(t("channel.viewing"))}
          {viewers.map((v) => (
            <PersonSub key={v.member} member={v.member} name={v.name ?? ""} face={<MemberFace member={v.member} name={v.name} size={16} />} call={speaks ? lent.call : undefined} mine={v.member === members?.me} />
          ))}
        </>
      )}
      {/* Its subagents at work are in the work key's panel (workkey.tsx; kumo + Neon, 2026-11-26). */}
      {/* The channel's commands (docs/channels.md "命令"), if it has any: a row each, pressed its
          card. What wakes an agent is not listed here (kumo, 2026-11-24): it is the agent's own,
          in its 唤醒 and its 编辑资料. */}
      {full && <Commands id={id} scripts={scripts} script={script} />}
      {/* Its agents taken out and archived (kumo, 2026-11-27), at the foot: one pressed back at work here. */}
      {may && (members?.archived?.length ?? 0) > 0 && (
        <Sub icon={<Archive size={15} />} label={t("channel.archived")} now={String(members!.archived!.length)} i={0}>
          {members!.archived!.map((m) => (
            <Menu.Item key={m.member} onClick={() => void bringBack(m)} className={ITEM}>
              <Face id={m.session!} agent={m.agent ?? "claude"} size={16} />
              <span className="min-w-0 flex-1 truncate">{m.nick || agentName(m.agent ?? "claude")}</span>
              <span className="shrink-0 text-xs text-ink-3">{t("channel.bringBack")}</span>
            </Menu.Item>
          ))}
        </Sub>
      )}
      {/* No 人 / 所有人 here (kumo, 2026-11-16), no 邀请 (kumo, 2026-11-25): the + beside the key. */}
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

/** What the + beside the members' key opens (kumo, 2026-11-25): the agents to add (invite.tsx),
 *  then the people (an app a submenu of its logins). */
function Invite({ id, done }: { id: string; done: () => void }) {
  return (
    <Paged>
      <div className="g-stagger flex flex-col">
        <InviteBody id={id} done={done} />
      </div>
    </Paged>
  );
}

/** 邀请's rows: in the +'s own panel (Invite), or a page of the members' list on a phone. */
function InviteBody({ id, done }: { id: string; done: () => void }) {
  const qc = useQueryClient();
  const members = useMembers(id);
  const d = useApps().data;
  const set = (ms: ChannelMembers) => void qc.setQueryData<ChannelMembers>(["members", id], ms);
  const run = (f: () => Promise<ChannelMembers>) => void f().then(set, (e) => toast(memberError(e), { error: true }));
  const people = peopleOf(members);
  // No computers: they are not invited (the owner, 2026-11-14).
  const apps = (d?.apps ?? []).filter((a) => !isComputer(a));
  const ids = apps.map((a) => a.id);
  const loginsOf = (app: string) => (d?.logins ?? []).filter((l) => l.app === app);
  const idsOf = (app: string) => loginsOf(app).map((l) => l.id);
  const setPeople = (p: string[]) => run(() => api.setPeople(id, p));
  // A guest (docs/api.md "身份"): in by the folder groups it is given, and the channels
  // given by themselves, which the people follow (its own name in them; 全部 does not bring it in,
  // nor is it gathered into 全部). Its row is that: checked while it enters this channel, a press
  // naming it among the people or taking its name out (the server gives or takes the channel
  // with it); one in by this channel's group is in by the group, not pressed here. None where it
  // may not be given (an agent's own session).
  const guests = new Set((d?.logins ?? []).filter((l) => l.guest).map((l) => loginOf(l.app, l.id)));
  const apart = (m: string) => guests.has(m);
  const row = useList()?.find((x) => x.id === id);
  const grantable = !!row?.grantable;
  const byGroup = (l: Login) => !!row?.workspace && !!l.guilds?.includes(row.workspace);
  const enters = (l: Login) => !!l.channels?.includes(id) || byGroup(l);
  const entry = (l: Login) => {
    const me = loginOf(l.app, l.id);
    run(() => api.setPeople(id, enters(l) ? people.filter((p) => p !== me) : [...people, me]).finally(() => void qc.invalidateQueries({ queryKey: ["apps"] })));
  };
  const shown = (app: string) => loginsOf(app).filter((l) => !apart(loginOf(app, l.id)) || grantable);
  const isIn = (app: string, l: Login) => (apart(loginOf(app, l.id)) ? enters(l) : hasLogin(people, app, l.id, apart));
  // What wakes the one added (kumo, 2026-11-25): the channel's first agent, only the one adding
  // it; one added after, only its @. As the panel opens; a press changes it.
  const [picked, setWake] = useState<Wake | null>(null);
  const wake: Wake = picked ?? ((members?.members ?? []).some((m) => m.session) ? "at" : "self");
  const loginRows = (app: string) => (
    <>
      <Menu.Item closeOnClick={false} disabled={members?.me === appAll(app)} onClick={() => setPeople(pressApp(people, ids, idsOf, app, members?.me, apart))} className={ITEM}>
        {check(hasApp(people, app))}
        <span className="flex-1 font-medium">{t("channel.everyone")}</span>
      </Menu.Item>
      {shown(app).map((l) => (
        <Menu.Item key={l.id} closeOnClick={false} disabled={members?.me === loginOf(app, l.id) || (apart(loginOf(app, l.id)) && byGroup(l))} onClick={() => (apart(loginOf(app, l.id)) ? entry(l) : setPeople(pressLogin(people, ids, idsOf, app, l.id, members?.me, apart)))} className={ITEM}>
          {check(isIn(app, l))}
          <Avatar src={l.avatar} name={l.name} size={16} />
          <span className="min-w-0 flex-1 truncate">{l.name}</span>
        </Menu.Item>
      ))}
    </>
  );
  // In the phone's layout no menu beside a row (kumo, 2026-11-25): pressed, what it would open is
  // the panel's next page, pushed in (Paged), 返回 at its head.
  return (
    <AddAgents
      id={id}
      wake={wake}
      setWake={setWake}
      done={done}
      apps={
        apps.length > 0 ? (
          <>
            {apps.map((a) => {
            // Ir-Web's logins are Iridium's own, through a browser: named and faced as it (kumo, 2026-12-03).
            const name = a.web ? "Iridium" : a.name;
            const now = hasApp(people, a.id) ? t("channel.everyone") : String(shown(a.id).filter((l) => isIn(a.id, l)).length || "");
            const icon = a.web ? <ServerFace size={16} /> : <Avatar src={a.avatar} name={a.name} size={16} type={a.type} host={!!a.host} />;
            return (
              <Sub key={a.id} icon={icon} label={name} now={now} i={0} bare>
                {loginRows(a.id)}
              </Sub>
            );
          })}
          </>
        ) : undefined
      }
    />
  );
}

/** ⋯'s part: on a phone, where the title's logo opens the list, 编辑资料 (out of ⋯: chat.tsx
 *  EditAt; elsewhere the face's card turns into it). from: the place of its item among the menu's, for the stagger. */
export default function ChannelMenu({ id, from = 0, face }: { id: string; from?: number; face?: boolean }) {
  useLang();
  const members = useMembers(id);
  const full = useManages();
  const may = mayAct(members) && full;
  if (!may || !face) return null;
  return (
    <Menu.Item onClick={() => requestAnimationFrame(() => openEdit({ channel: id }))} style={{ "--i": from } as CSSProperties} className={ITEM}>
      <span className="text-ink-2">
        <PencilLine size={15} />
      </span>
      {t("profile.edit")}
    </Menu.Item>
  );
}
