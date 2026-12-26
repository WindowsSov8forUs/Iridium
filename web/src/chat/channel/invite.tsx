// Invite agents from this node or a linked one. Each row opens a draft.
// Only the Invite button submits the selected role, model and settings.
import { faultText } from "../../faults";
import { Tall } from "../../create";
import { Menu } from "@base-ui/react/menu";
import { useQueryClient } from "@tanstack/react-query";
import { useQuery } from "../../api/query";
import { Folder, LoaderCircle, Mail, Plus } from "lucide-react";
import { useContext, useEffect, useState, type CSSProperties, type ReactNode } from "react";
import { api } from "../../api/client";
import type { Agent, AgentChoices, App, ChannelMembers, Login, NewMember, Role, Trigger } from "../../api/types.gen";
import { agentsAt, canUseAll, readsNames, useApps, useHostAccess, useMachines, useMe } from "../../data";
import { namePoolQ } from "../../namepoolopen";
import { FileBrowserHandle } from "../../filebrowser-trigger";
import { t, useLang } from "../../i18n";
import { MachineFace, type Machine } from "../../machines";
import { isDecor, picked, roleCalled, RoleFace, RoleLine, roleStart, useRoles, type RoleAs, type RoleNow } from "../../roles";
import { rowIn, useList, useSession } from "../../store";
import { errText, toast } from "../../toast";
import { agentName, Avatar, cn, Logo, MenuPortal, tilde, useLongPress, MENU_ITEM } from "../../ui";
import { joining } from "./joining";
import { addingAt, pressAdd, setInviteDir, setReopenTab, takeReopenTab, useInviteDir } from "./adding";
import { nodeArg } from "../../places";
import { farNode, isFar, nodeIn } from "../../node";
import { isAgent } from "../../who";
import { availableAgents, farKind, sharedKinds } from "../../agentkinds";
import { useMembers } from "./gate";
import { Deeper, POPUP, usePages } from "./pages";
import { autoIntendChoices, choicesQ, draftDefault, draftEffort, HERE, notePickedModel, pickedEffort, intendChoices, useRememberedModel, type At } from "../choices";
import { ahead } from "../../prefetch";
import { PagedRow } from "../../pagedrow";
import { ProfileCard } from "./profilecard";
import { DraftModels, type Draft } from "./pick";
import { ahead as figAhead } from "../../splash/engine";
import { panelGone, point, unpoint, type Fig } from "../../splash/figure";
import { dropPicks } from "./picks";
import { CardPickTrigger, CardPickView, genericHeld } from "./generics";

/** A row pointed at or come to by the keys: the splash draws what it would add (splash/). */
const pointing = (f: Fig) => ({ onPointerEnter: () => point(f), onFocus: () => point(f) });

/** Roles and harnesses open the same confirmation surface on click, hover or long press. */
function InviteRow({ title, row, fig, i, off, children }: { title: string; row: ReactNode; fig: Fig; i: number; off: boolean; children: ReactNode }) {
  const pages = usePages();
  const [open, setOpen] = useState(false);
  const lp = useLongPress(() => setOpen(true), { suppressTouchClick: true });
  if (pages)
    return (
      <Deeper row={row} title={title} i={i} popup="" disabled={off} bounded>
        <Points fig={fig} />
        {children}
      </Deeper>
    );
  return (
    <Menu.SubmenuRoot open={open} onOpenChange={setOpen}>
      <Menu.SubmenuTrigger
        disabled={off}
        onClick={(e) => {
          e.preventBaseUIHandler();
          setOpen(true);
        }}
        style={{ "--i": i } as CSSProperties}
        className={cn(ITEM, "data-disabled:opacity-40")}
        {...pointing(fig)}
        {...lp}
        onContextMenu={(e) => {
          if (lp.onContextMenu(e)) return;
          e.preventDefault();
          setOpen(true);
        }}
      >
        {row}
      </Menu.SubmenuTrigger>
      <MenuPortal>
        <Menu.Positioner className="z-50" sideOffset={4} collisionPadding={8}>
          <Menu.Popup className={cn(POPUP, "flex max-h-[min(calc(560px*var(--s)),var(--available-height))] w-[min(calc(300px*var(--s)),calc(100vw-16px))] flex-col p-1.5")}>
            {children}
          </Menu.Popup>
        </Menu.Positioner>
      </MenuPortal>
    </Menu.SubmenuRoot>
  );
}

/** In a page of the panel (the portrait layout, where nothing is pointed at): while the page is
 *  there the splash draws what it is of. */
function Points({ fig }: { fig: Fig }) {
  useEffect(() => (point(fig), () => unpoint(fig.key)), [fig.key]);
  return null;
}

/** A computer's key at the top (or 应用's): the one picked drawn picked. */
const CHIP = "g-press flex h-7 shrink-0 items-center gap-1.5 rounded-md px-2 text-sm text-ink-2 outline-none select-none hover:g-picked disabled:opacity-40 disabled:grayscale aria-pressed:g-picked aria-pressed:text-ink pointer-coarse:h-9";

export const ITEM = MENU_ITEM;
export { POPUP };

/** What wakes one added beside its @ (kumo, 2026-11-25): only the one adding it (self: the
 *  channel's first agent's at first), only an @ (at: one added after it), or every member's
 *  words (all). A press goes on to the next. */
export type Wake = "self" | "at" | "all";
export const WAKES: Wake[] = ["self", "at", "all"];
export const wakeOn = (w: Wake, me?: string): Trigger[] => (w === "all" ? [{ message: { from: ["*"] } }] : w === "self" && me ? [{ message: { from: [me] } }] : []);

/** Adds an agent to channel id and keeps the members it answers with; it says hello as it
 *  joins (greet; kumo, 2026-11-16). as: as a role (what
 *  roleStart gives; busy is then "role:<id>"). m: Iridium's computer, for a channel whose folder
 *  is at another: in Iridium's configured scratch folder (kumo, 2026-12-03;
 *  busy: "/<agent>"); nothing said for it: the old "machine" field went with 0.3, and a body that
 *  has it is refused (400). wake: what wakes it beside its @ (Wake; none given, only its @). attach:
 *  the key it starts with pressed (a button's id, pick.tsx). */
export function useAdd(id: string, wake?: Wake, done?: () => void) {
  const qc = useQueryClient();
  const me = useMembers(id)?.me;
  const [busy, setBusy] = useState<string | null>(null);
  // Added: the panel goes at once, its menus with it (kumo, 2026-11-25: it stayed over the
  // channel); the conversation says 正在邀请 till its 已加入 line is there (joining.tsx).
  const put = (name: string, key: string, body: NewMember, after?: () => void) => {
    setBusy(key);
    const before = new Set((qc.getQueryData<ChannelMembers>(["members", id])?.members ?? []).map((m) => m.member));
    const p = api.addMember(id, { ...body, ...(wake ? { on: wakeOn(wake, me) } : {}), greet: true }).then(
      // In: the empty channel's cards picked let go (picks.ts), the hand going with it.
      // On a far channel, refresh farMembers so merged avatars/metadata stay intact.
      (ms) => {
        if (isFar(id)) void qc.invalidateQueries({ queryKey: ["members", id] });
        else qc.setQueryData<ChannelMembers>(["members", id], ms);
        dropPicks(id);
        after?.();
        return ms.members.find((m) => (m.session || isAgent(m.member)) && !before.has(m.member))?.member ?? "";
      },
      (e) => (toast(errText(e), { error: true }), null),
    );
    joining(id, name, p.finally(() => setBusy(null)));
    done?.();
    return p;
  };
  /** who: the name said while it joins (a role's; a kind's own by default). cwd: optional place override.
   *  generic: a generic role card's id, put on the kind (its role, with the kind, model and effort). */
  const add = (agent: Agent, model: string, effort: string, preset = "", as?: RoleAs, m?: Machine, attach = "", who?: string, cwd?: string, generic?: Pick<Role, "id" | "kind"> | string) => {
    const extra = generic ? (typeof generic !== "string" && isDecor(generic) ? { decor: generic.id } : { role: typeof generic === "string" ? generic : generic.id }) : {};
    return put(who ?? agentName(agent), as ? `role:${as.role}` : m ? `${m.id}/${agent}` : agent, {
      ...(as ?? { agent, ...(model ? { model } : {}), ...(effort ? { effort } : {}), ...(preset ? { preset } : {}), ...extra }),
      ...(attach ? { attach } : {}),
      ...(cwd ? { cwd } : {}),
    });
  };
  /** An agent another Iridium runs (docs/link.md "会话接口"): login, what app shares here, with the
   *  model and effort picked of that Iridium's (Kind); its name its own to choose, as a local
   *  one's (docs/channels.md "称呼"); who: the name said while it joins (add's). as: as a role of
   *  that Iridium's, of that kind (what roleStart gives; busy is then "far:<app>/role:<id>"). generic:
   *  a decor card or generic role card put on the kind (add's). */
  // A channel made at a node's folder (addingAt): its agents from there go in that folder unless overridden.
  const addFar = (app: string, login: string, who: string, model = "", effort = "", preset = "", attach = "", as?: RoleAs, cwd?: string, generic?: Pick<Role, "id" | "kind"> | string) => {
    const at = addingAt(id);
    const place = cwd ?? (at?.node === app ? nodeArg(app, at.cwd) : undefined);
    const extra = generic ? (typeof generic !== "string" && isDecor(generic) ? { decor: generic.id } : { role: typeof generic === "string" ? generic : generic.id }) : {};
    const pick = as ?? { ...(model ? { model } : {}), ...(effort ? { effort } : {}), ...(preset ? { preset } : {}), ...extra };
    return put(who, as ? `far:${app}/role:${as.role}` : `far:${app}/${login}`, { node: app, agent: login as Agent, ...(place ? { cwd: place } : {}), ...pick, ...(attach ? { attach } : {}) }, () => {
      void qc.invalidateQueries({ queryKey: ["apps"] });
      void qc.invalidateQueries({ queryKey: ["roles"] });
    });
  };
  return { busy, add, addFar };
}

/** A tab beside Iridium's own (AddAgents): its key at the top (face, name) and what it shows. */
export type AddTab = { id: string; face: ReactNode; name: string; body: ReactNode; intend?: () => void };

/** One tab per node. Show its roles above the available harnesses. */
export function AddAgents({ id, wake, setWake, done, tabs = [], footer }: { id: string; wake: Wake; setWake: (w: Wake) => void; done?: () => void; tabs?: AddTab[]; footer?: ReactNode }) {
  useLang();
  const row = rowIn(useList(), id);
  const own = (useSession(id) ?? row)?.computer ?? "";
  const machines = useMachines(true);
  const qc = useQueryClient();
  // A channel made at a node's folder opens on that node's tab (addingAt), or the tab reopened
  // right after picking a directory in the file browser.
  const [picked, setPicked] = useState(() => takeReopenTab(id) ?? addingAt(id)?.node ?? "");
  const localDir = useInviteDir(id, "");
  // The tab picked; one gone since (its link taken away), Iridium's own.
  const tab = tabs.find((x) => x.id === picked);
  const m = machines.find((x) => x.id === (tab ? "" : picked));
  const host = machines.find((x) => !x.id);
  const waking = { wake, setWake };
  // A node's channel: what that node has, its kinds and its roles, added there as a guest of it
  // adds them (docs/link.md "对方 agent 的操作").
  const info = useQuery(agentsAt(id)).data;
  const { kinds } = availableAgents(info);
  // The bound role cards a row each; the generic ones (no agent) put on a kind in its model menu (Kind).
  const all = useRoles(farNode(id));
  const roles = all.filter((r) => !isDecor(r) && r.agent);
  const shown = roles;
  const decors = all.filter(isDecor);
  const generics = all.filter((r) => isDecor(r) || !r.agent);
  const pool = usePoolFor(farNode(id), isFar(id), generics);
  const { busy, add: rawAdd } = useAdd(id, wake, done);
  const add: typeof rawAdd = (agent, model, effort, preset, as, m, attach, who, cwd, generic) =>
    rawAdd(agent, model, effort, preset, as, m, attach, who, cwd ?? localDir?.place, generic);
  // The server holds the limit (agents an agent started don't count); its 409 says agent 已满.
  const off = busy !== null;
  // Iridium's key pointed at or pressed: one is about to be added, its kinds' models asked of its
  // agents if not known (a probe; kumo, 2026-12-01: on intent alone). Asked as its rows ask (Kind).
  // A channel whose folder is at another computer: one added runs at Iridium's, its scratch folder.
  const to = m && own ? m : undefined;
  const localAt: At = to ? HERE : { channel: id };
  const intend = () => intendChoices(qc, kinds, localAt);
  useEffect(() => {
    if (tab) tab.intend?.();
    else for (const k of kinds) autoIntendChoices(qc, k, localAt);
  }, [qc, tab?.id, kinds.join(" "), localAt.channel]);
  // The panel gone: the splash is the channel's own again. The templates' faces asked for as it
  // is drawn: one pointed at is there to be drawn.
  useEffect(() => () => panelGone(), []);
  useEffect(() => roles.forEach((r) => r.avatar && figAhead({ key: r.id, src: r.avatar })), [roles]);
  return (
    <>
      {tabs.length > 0 ? (
        // As wide as the menu is without it: the row pages (PagedRow), it does not widen the menu.
        // Room round the keys for a picked one's hairline and shadow, which a scroller clips (kumo,
        // 2026-11-30): padded, and as much taken back outside.
        <div className="flex items-start gap-1">
          <PagedRow className="-ml-1 -mt-1 min-w-0 flex-1" row="gap-1 px-1 pt-1 pb-2" picked={picked} labels={{ back: t("row.back"), on: t("row.on") }}>
            {host && (
              <button type="button" aria-pressed={!tab} onClick={() => setPicked("")} className={CHIP} {...ahead(intend)}>
                <MachineFace m={host} size={14} />
                <span className="max-w-32 truncate">{t("term.local")}</span>
              </button>
            )}
            {tabs.map((x) => (
              <button key={x.id} type="button" aria-pressed={tab?.id === x.id} onClick={() => setPicked(x.id)} className={CHIP} {...(x.intend ? ahead(x.intend) : {})}>
                {x.face}
                <span className="max-w-32 truncate">{x.name}</span>
              </button>
            ))}
          </PagedRow>
        </div>
      ) : null}
      {/* The tab picked: its own rows, or Iridium's roles with the kinds right under them. The panel as tall as what it shows,
          gliding as another tab is picked (kumo, 2026-12-03: it may change; three faces, then a
          gap, then the kinds). Its clip a little wider than its rows: a raised row's shadow at
          its edges kept. */}
      <Tall className="-mx-1.5 px-1.5">
        {tab ? (
          <div key={tab.id} className="g-stagger flex min-w-0 flex-col">
            {tab.body}
          </div>
        ) : (
          <div className="flex min-w-0 flex-col">
            <AgentLocationRow channel={id} done={done} />
            {shown.map((r, i) => (
              <RoleRow
                key={r.id}
                role={r}
                at={to ? HERE : { channel: id }}
                i={i}
                off={off || !kinds.includes(r.agent)}
                busy={busy === `role:${r.id}`}
                decors={decors}
                held={(g) => genericHeld(g, pool)}
                add={(as, who) => void add(r.agent, "", "", "", as, to, "", who ?? r.name)}
                {...waking}
              />
            ))}
            {shown.length > 0 && <div role="separator" className="mx-2.5 my-1 border-t border-(--edge)" />}
            {kinds.map((k, i) => (
              <Kind key={k} id={id} k={k} m={to} i={shown.length + i} off={off} busy={busy === (to ? `${to.id}/${k}` : k)} add={add} generics={generics} held={(g) => genericHeld(g, pool)} {...waking} />
            ))}
          </div>
        )}
      </Tall>
      {footer}
    </>
  );
}

/** A role opens its editable confirmation page. */
function RoleRow({
  role,
  at,
  i,
  off,
  busy,
  decors = [],
  held: dHeld = () => false,
  add,
  wake,
  setWake,
}: {
  role: Role;
  at: At;
  i: number;
  off: boolean;
  busy: boolean;
  decors?: readonly Role[];
  held?: (r: Role) => boolean;
  add: (as: RoleAs, who?: string) => void;
} & Waking) {
  const pages = usePages();
  const of: Fig = { key: `role:${role.id}:${role.avatar ?? ""}`, src: role.avatar || undefined, agent: role.agent };
  const row = (
    <>
      {busy ? <LoaderCircle size={16} className="animate-spin text-ink-3" /> : <RoleFace role={role} size={16} />}
      <span className="min-w-0 flex-1 truncate">{roleCalled(role)}</span>
    </>
  );
  return (
    <InviteRow row={row} title={roleCalled(role)} fig={of} i={i} off={off}>
      <RoleConfirm role={role} at={at} decors={decors} held={dHeld} off={off} busy={busy} add={(as, who) => { add(as, who); pages?.pop(); }} wake={wake} setWake={setWake} />
    </InviteRow>
  );
}

/** Confirmation view for inviting an existing role (kumo #157, #170): top decor card picker button
 *  (in-box Recommended + Refresh + Folders view), compact role summary, model & thinking effort
 *  selector (reusing DraftModels), and bottom Wake + Invite footer. */
export function RoleConfirm({
  role,
  at,
  decors = [],
  held = () => false,
  off,
  busy,
  add,
  wake,
  setWake,
}: {
  role: Role;
  at: At;
  decors?: readonly Role[];
  held?: (r: Role) => boolean;
  off: boolean;
  busy: boolean;
  add: (as: RoleAs, who?: string) => void;
} & Waking) {
  const qc = useQueryClient();
  const { data: asked, isFetched, isFetching } = useQuery(choicesQ(role.agent, at));
  const needsProbe = isFetched && !isFetching && (!asked?.models.length || (!!asked.stale && !asked.refreshing));
  useEffect(() => {
    if (role.agent && needsProbe) autoIntendChoices(qc, role.agent, at);
  }, [qc, role.agent, at.channel, at.node, at.login, needsProbe]);
  const [draft, setDraft] = useState<Draft>({});
  const [decor, setDecor] = useState<Role | undefined>(undefined);
  const [pickingCard, setPickingCard] = useState(false);

  const activeModel = draft.model !== undefined ? draft.model : (role.model ?? "");
  const activeEffort = draftEffort(
    asked,
    activeModel,
    draft.effort ?? (draft.model && draft.model !== (role.model ?? "") ? pickedEffort(asked, activeModel) : role.effort || pickedEffort(asked, activeModel)),
  );
  const activePreset = draft.preset !== undefined ? draft.preset : (role.preset ?? "");
  const activeAttach = draft.attach !== undefined ? draft.attach : (role.attach ?? "");
  const shown = picked(role, { model: activeModel || undefined, effort: activeEffort || undefined, preset: activePreset || undefined, attach: activeAttach || undefined });
  const faceRole = decor ? { ...role, avatar: decor.avatar || role.avatar, color: decor.color || role.color } : role;
  const shownTitle = decor?.agentName?.trim() || roleCalled(role);

  if (pickingCard) {
    return (
      <CardPickView
        cards={decors}
        current={decor}
        held={held}
        title={t("invite.pickDecor")}
        onPick={setDecor}
        onBack={() => setPickingCard(false)}
      />
    );
  }

  const confirm = () =>
    add(
      roleStart(role, {
        model: draft.model,
        effort: activeEffort,
        preset: draft.preset,
        attach: draft.attach,
        decor: decor?.id,
      }),
      decor?.agentName?.trim() || role.name,
    );

  return (
    <div data-role-confirm={role.id} className="flex min-h-0 flex-1 flex-col">
      <CardPickTrigger
        cards={decors}
        current={decor}
        label={t("invite.pickDecor")}
        kind="decor"
        onOpen={() => setPickingCard(true)}
        onClear={() => setDecor(undefined)}
      />
      <div className="flex shrink-0 items-center gap-2.5 px-2.5 py-1.5">
        <RoleFace role={faceRole} size={36} />
        <div className="min-w-0 flex-1">
          <div dir="auto" className="truncate text-sm font-semibold text-ink">{shownTitle}</div>
          <div className="truncate text-xs text-ink-3">
            <RoleLine role={shown} at={at} />
          </div>
        </div>
      </div>
      {role.persona && (
        <p className="m-0 line-clamp-2 shrink-0 px-2.5 pb-1.5 text-xs leading-4 whitespace-pre-wrap text-ink-3 [overflow-wrap:anywhere]">
          {role.persona}
        </p>
      )}
      {asked?.models.length ? (
        <>
          <div role="separator" className="mx-2.5 my-1 shrink-0 border-t border-(--edge)" />
          <div className="flex min-h-0 flex-1 flex-col">
            <DraftModels
              agent={role.agent}
              at={at}
              model={activeModel}
              preferred={draft.model === "" ? undefined : role.model}
              effort={activeEffort}
              preset={activePreset}
              attach={activeAttach}
              set={(next) =>
                setDraft((cur) => ({
                  ...cur,
                  ...next,
                  ...(next.model !== undefined && next.effort === undefined ? { effort: undefined } : {}),
                }))
              }
            />
          </div>
        </>
      ) : null}
      <AddFoot add={confirm} off={off || busy} wake={wake} setWake={setWake} />
    </div>
  );
}

/** A template as its card shows it, to be seen, not changed (kumo, 2026-11-25): its face, name,
 *  what it runs as, its persona and the invitation action. */
export function RolePreview({ role, at, off, busy, add, wake, setWake }: { role: RoleNow; at: At; off: boolean; busy: boolean; add: () => void } & Partial<Waking>) {
  return (
    <ProfileCard
      face={<RoleFace role={role} size={56} />}
      name={roleCalled(role)}
      sub={<RoleLine role={role} at={at} />}
      more={role.persona ? <p className="m-0 line-clamp-6 pt-2 text-sm leading-5 whitespace-pre-wrap text-ink-2 [overflow-wrap:anywhere]">{role.persona}</p> : undefined}
      keys={[...(wake && setWake ? [{ key: "wake", icon: <Mail size={15} />, label: wakeLabel(wake), run: () => setWake(nextWake(wake)) }] : []), { icon: busy ? <LoaderCircle size={15} className="animate-spin" /> : <Plus size={15} />, label: t("channel.invite"), run: add, disabled: off, solid: true }]}
    />
  );
}

/** An Iridium linked, its tab in the + panel (kumo, 2026-12-05): its roles (asked of it, as
 *  Iridium's own tab has them: RoleRow) and then the kinds of agent it shares here, as Iridium's
 *  own are, each with that Iridium's models and efforts beside it (Kind, asked of it: choicesQ
 *  with app and login). A role whose kind it does not share is drawn faint and not pressed. One
 *  added runs there and is a member here as an agent of this Iridium is, any number of times, each
 *  by its own name. Not to be had now (App.far): why (App.why) at the
 *  head, its rows faint. */
/** Left-aligned host/path bar shown when adding an agent (local tab or a linked node's tab):
 *  subtle read-only look at rest, clickable to open the file browser and change where the added
 *  agent will run (kumo, 2026-12-13). */
export function AgentLocationRow({ channel, app, done }: { channel: string; app?: App; done?: () => void }) {
  useLang();
  const appsData = useApps().data;
  const allGroups = canUseAll(useMe().data);
  const full = useHostAccess();
  const filesHandle = useContext(FileBrowserHandle);
  const row = rowIn(useList(), channel);
  const session = useSession(channel) ?? row;
  const nodeId = app?.id ?? "";
  const override = useInviteDir(channel, nodeId);
  const farChannel = isFar(channel);
  const localHost = appsData?.ownName || appsData?.apps?.find((a) => a.host)?.name || t("group.here");
  const hostName = app
    ? app.name
    : farChannel
      ? nodeIn(farNode(channel)!, appsData?.apps).name
      : localHost;
  const defaultDir = app
    ? (addingAt(channel)?.node === app.id ? addingAt(channel)!.cwd : "")
    : farChannel
      ? (session?.cwd ?? "")
      : (session && !session.computer && !session.node && session.cwd) || "";
  const rawDir = override?.display ?? defaultDir;
  const fallback = app || farChannel ? hostName : `${hostName} ${t("space.defaultFolder")}`;
  const locationText = rawDir ? `${hostName}:${tilde(rawDir)}` : fallback;
  const fullLocation = rawDir ? `${hostName}:${rawDir}` : fallback;
  const canPick =
    allGroups &&
    !!filesHandle &&
    (app ? app.online && !!app.far && (app.linkGrant?.bash ?? full) : full && !farChannel);
  const openPicker = () => {
    if (!canPick || !filesHandle) return;
    done?.();
    filesHandle.openWithPayload({
      machine: nodeId,
      path: rawDir,
      pick: {
        lockMachine: true,
        label: t("browse.chooseFolder"),
        onPick: async ({ path: nextPath }) => {
          const place = app ? nodeArg(app.id, nextPath) : await api.place(undefined, nextPath);
          setInviteDir(channel, nodeId, { display: nextPath, place });
          setReopenTab(channel, nodeId);
          requestAnimationFrame(() => pressAdd(channel));
        },
      },
    });
  };
  if (!canPick) {
    return (
      <div data-invite-dir="" title={fullLocation} className="flex min-w-0 items-center gap-1.5 px-2.5 py-1 text-left text-xs text-ink-3 select-none">
        <Folder size={13} className="shrink-0" aria-hidden />
        <span dir="auto" className="min-w-0 flex-1 truncate">{locationText}</span>
      </div>
    );
  }
  return (
    <button
      type="button"
      data-invite-dir=""
      aria-label={`${t("group.cwd")} · ${locationText}`}
      title={`${t("group.cwd")} · ${fullLocation}`}
      onClick={openPicker}
      className="g-press flex min-h-7 min-w-0 items-center gap-1.5 rounded-md px-2.5 py-1 text-left text-xs text-ink-3 outline-none hover:g-picked hover:text-ink pointer-coarse:min-h-9"
    >
      <Folder size={13} className="shrink-0" aria-hidden />
      <span dir="auto" className="min-w-0 flex-1 truncate">{locationText}</span>
    </button>
  );
}

export function intendFarChoices(qc: ReturnType<typeof useQueryClient>, id: string, app: App, logins: Login[], force = false) {
  if (!app.far) return;
  const ch = isFar(id) ? id : undefined;
  for (const l of sharedKinds(app, logins)) {
    const at = farAt(app.id, l.id, ch);
    if (force) intendChoices(qc, [l.id], at);
    else autoIntendChoices(qc, l.id, at);
  }
}

export function FarRows({ id, app, logins, wake, setWake, done }: { id: string; app: App; logins: Login[]; done?: () => void } & Waking) {
  const qc = useQueryClient();
  const ch = isFar(id) ? id : undefined;
  const kinds = sharedKinds(app, logins);
  useEffect(() => {
    intendFarChoices(qc, id, app, logins);
  }, [qc, id, app.id, !!app.far, kinds.map((l) => l.id).join(" ")]);
  const all = useRoles(app.id, ch);
  const localDecors = useRoles().filter(isDecor);
  const roles = all.filter((r) => !isDecor(r) && r.agent);
  const remoteExtras = all.filter((r) => isDecor(r) || !r.agent);
  const seenExtra = new Set(remoteExtras.map((r) => r.id));
  const generics = [...remoteExtras, ...localDecors.filter((d) => !seenExtra.has(d.id))];
  const decors = generics.filter(isDecor);
  const pool = usePoolFor(app.id, false, generics);
  const farDir = useInviteDir(id, app.id);
  const { busy, add, addFar: rawAddFar } = useAdd(id, wake, done);
  const addFar: typeof rawAddFar = (appId, login, who, model, effort, preset, attach, as, cwd, generic) =>
    rawAddFar(appId, login, who, model, effort, preset, attach, as, cwd ?? farDir?.place, generic);
  const off = !app.far || busy !== null;
  useEffect(() => roles.forEach((r) => r.avatar && figAhead({ key: r.id, src: r.avatar })), [roles]);
  return (
    <>
      {!app.far && <div className="truncate px-2.5 pt-1 pb-0.5 text-xs text-ink-3 select-none">{faultText(app.why) ?? t(app.online ? "code.node_sessions_down" : "code.node_offline")}</div>}
      <AgentLocationRow channel={id} app={app} done={done} />
      {roles.map((r, i) => (
        <RoleRow
          key={r.id}
          role={r}
          at={farAt(app.id, r.agent, ch)}
          i={i}
          off={off || !kinds.some((l) => l.id === r.agent)}
          busy={busy === `far:${app.id}/role:${r.id}`}
          decors={decors}
          held={(g) => genericHeld(g, pool)}
          add={(as, who) => void addFar(app.id, r.agent, who ?? r.name, "", "", "", "", as)}
          wake={wake}
          setWake={setWake}
        />
      ))}
      {roles.length > 0 && kinds.length > 0 && <div role="separator" className="mx-2.5 my-1 border-t border-(--edge)" />}
      {kinds.map((l, i) => (
        <Kind key={l.id} id={id} k={l.id} far={{ app, login: l, add: addFar }} i={roles.length + i} off={off} busy={busy === `far:${app.id}/${l.id}`} add={add} generics={generics} held={(g) => genericHeld(g, pool)} wake={wake} setWake={setWake} />
      ))}
    </>
  );
}

/** The name pool of node (none: this Iridium's), read while a generic card there has a reserved
 *  name (its chip 已占用 while an agent holds it), by one who may read it (own: the channel's own
 *  node, read as the hand reads it). */
function usePoolFor(node: string | undefined, own: boolean, generics: readonly Role[]) {
  const me = useMe().data;
  return useQuery({ ...namePoolQ(node), enabled: (node ? own || canUseAll(me) : readsNames(me)) && generics.some((g) => g.agentName) }).data;
}

/** Where a shared login's models are asked: of its Iridium (choicesQ), through channel when the
 *  + panel is open on another node's channel. */
export const farAt = (app: string, login: string, channel?: string): At => ({ ...(channel ? { channel } : {}), node: app, login });

/** Another Iridium's shared login as a row of the panel (Kind's far): what it adds with, its
 *  name and face. A kind: its mark; a role: its face. */
type Far = { app: App; login: Login; add: ReturnType<typeof useAdd>["addFar"] };
function farFace(l: Login, size: number) {
  const kind = farKind(l);
  return !kind ? <Avatar src={l.avatar} name={l.name} size={size} /> : <Logo agent={kind} size={size} />;
}

/** A harness is identified by name alone. Its model belongs to the draft. */
export function Kind({ id, k, m, far, i, off, busy, add, ...options }: { id: string; k: Agent; m?: Machine; far?: Far; i: number; off: boolean; busy: boolean; add: ReturnType<typeof useAdd>["add"] } & Generics & Waking) {
  const pages = usePages();
  const at = far ? farAt(far.app.id, far.login.id, isFar(id) ? id : undefined) : m ? HERE : { channel: id };
  const { data: asked, isFetching } = useQuery({ ...choicesQ(k, at), enabled: !far || !!far.app.far });
  const base = far && !farKind(far.login) ? far.login.name : agentName(k);
  const of: Fig = far ? { key: `far:${far.app.id}/${far.login.id}`, src: far.login.avatar || undefined, agent: farKind(far.login) } : { key: `kind:${k}`, agent: k };
  const row = (
    <>
      {busy ? <LoaderCircle size={16} className="animate-spin text-ink-3" /> : far ? farFace(far.login, 16) : <Logo agent={k} size={16} />}
      <span className="min-w-0 flex-1 truncate">{base}</span>
    </>
  );
  const put = (model: string, effort: string, preset?: string, attach?: string, gen?: Role) => {
    const name = gen?.agentName || gen?.name;
    if (far) void far.add(far.app.id, far.login.id, name || base, model, effort, preset, attach, undefined, undefined, gen);
    else void add(k, model, effort, preset, undefined, m, attach, name || undefined, undefined, gen);
    pages?.pop();
  };
  return (
    <InviteRow row={row} title={base} fig={of} i={i} off={off}>
      <KindConfirm
        k={k}
        at={at}
        asked={asked}
        remember={!far || !!farKind(far.login)}
        add={put}
        off={off || busy || (isFetching && !asked?.models.length)}
        {...options}
      />
    </InviteRow>
  );
}

/** The same draft drives the desktop submenu and the phone's next page. */
function KindConfirm({
  k, at, asked, remember, add, off, generics = [], held = () => false, wake, setWake,
}: {
  k: Agent;
  at: At;
  asked?: AgentChoices;
  remember: boolean;
  add: (model: string, effort: string, preset?: string, attach?: string, generic?: Role) => void;
  off: boolean;
} & Generics & Waking) {
  const last = useRememberedModel(k, at);
  const [p, setP] = useState<Draft>({});
  const [g, setG] = useState<Role>();
  const [pickingCard, setPickingCard] = useState(false);
  const preferred = remember && p.model !== "" ? last : "";
  const model = p.model ?? draftDefault(asked, preferred).send;
  const effort = p.effort === undefined ? pickedEffort(asked, model) : draftEffort(asked, model, p.effort);
  const pick = (next: Draft) => setP((cur) => ({ ...cur, ...(next.model !== undefined && { effort: undefined }), ...next }));
  const confirm = () => {
    if (remember && p.model !== undefined) notePickedModel(k, at, model, asked);
    add(model, effort, p.preset, p.attach, g);
  };
  if (pickingCard)
    return <CardPickView cards={generics} current={g} held={held} title={t("invite.pickCard")} onPick={setG} onBack={() => setPickingCard(false)} />;
  return (
    <>
      <CardPickTrigger cards={generics} current={g} label={t("invite.pickCard")} kind="card" onOpen={() => setPickingCard(true)} onClear={() => setG(undefined)} />
      <DraftModels agent={k} at={at} model={model} preferred={preferred} effort={effort} preset={p.preset} attach={p.attach ?? ""} set={pick} />
      <AddFoot add={confirm} off={off} wake={wake} setWake={setWake} />
    </>
  );
}

type Waking = { wake: Wake; setWake: (w: Wake) => void };
/** The generic role cards a kind's row may put on (CardPickView); held: one whose reserved name is held. */
type Generics = { generics?: readonly Role[]; held?: (g: Role) => boolean };
const nextWake = (w: Wake) => WAKES[(WAKES.indexOf(w) + 1) % WAKES.length]!;
/** "唤醒：仅 @ 时" (kumo, 2026-11-25: a colon after 唤醒). */
const wakeLabel = (w: Wake) => t("wake.label", { w: t(`wake.${w}`) });

/** Wake settings and the only action that sends an invitation. */
function AddFoot({ add, off, wake, setWake }: { add: () => void; off: boolean } & Waking) {
  return (
    <>
      <div role="separator" className="mx-2.5 my-1 shrink-0 border-t border-(--edge)" />
      <div className="flex shrink-0 gap-1">
        <Menu.Item closeOnClick={false} onClick={() => setWake(nextWake(wake))} aria-label={wakeLabel(wake)} className={cn(ITEM, "min-w-0 flex-1")}>
          <Mail size={15} className="shrink-0 text-ink-2" />
          <span key={wake} className="g-fade truncate">{wakeLabel(wake)}</span>
        </Menu.Item>
        <Menu.Item closeOnClick={false} disabled={off} onClick={add} className={cn(ITEM, "min-w-0 shrink-0 justify-center bg-ink px-3.5 text-paper data-disabled:opacity-40 data-highlighted:bg-ink/85 data-popup-open:bg-ink")}>
          <Plus size={15} />
          <span className="truncate">{t("channel.invite")}</span>
        </Menu.Item>
      </div>
    </>
  );
}
