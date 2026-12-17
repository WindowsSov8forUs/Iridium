// Adding agents to a channel (docs/channels.md "邀请"; kumo, 2026-11-25), under the + beside the
// members' key at the bar's right (top.tsx). At its top the computers, one picked (AddAgents);
// under them the templates (roles: face and name, a press adds one as that role) and the kinds
// of agent, each row naming the model a press of it uses ("Claude · Opus 5.5": never "default",
// the user, 2026-11-16) and opening the model and effort menu the chat's own model key has. A
// kind's row pressed adds it with that model; a model picked there adds it with that one (kumo,
// 2026-11-15: no filled 添加 key). On a phone (no hover) a press opens the menu, a row there adds.
// The agent joins the channel as a session of its own, ready. The same kind may be added again.
// Beside Iridium's own at the top, each Iridium linked (FarRows): what it shares here, added as
// one of this Iridium's agents is (docs/link.md "无转发").
import { Tall } from "../../create";
import { Menu } from "@base-ui/react/menu";
import { useQueryClient } from "@tanstack/react-query";
import { useQuery } from "../../api/query";
import { Folder, LoaderCircle, Mail, Plus } from "lucide-react";
import { useContext, useEffect, useRef, useState, type CSSProperties, type ReactNode } from "react";
import { api } from "../../api/client";
import type { Agent, AgentChoices, App, ChannelMembers, Login, NewMember, Role, Trigger } from "../../api/types.gen";
import { agentsAt, canUseAll, useApps, useHostAccess, useMachines, useMe } from "../../data";
import { namePoolQ } from "../../namepoolopen";
import { FileBrowserHandle } from "../../filebrowser-trigger";
import { t, useLang } from "../../i18n";
import { MachineFace, type Machine } from "../../machines";
import { isDecor, picked, roleCalled, RoleFace, RoleLine, roleStart, useRoles, type RoleAs, type RoleNow } from "../../roles";
import { useList, useSession } from "../../store";
import { errText, toast } from "../../toast";
import { agentName, Avatar, cn, Logo, MenuPortal, tilde, useLongPress, MENU_ITEM } from "../../ui";
import { joining } from "./joining";
import { addingAt, pressAdd, setInviteDir, setReopenTab, takeReopenTab, useInviteDir } from "./adding";
import { nodeArg } from "../../places";
import { farNode, isFar, nodeIn } from "../../node";
import { isAgent } from "../../who";
import { availableAgents, farKind, sharedKinds } from "../../agentkinds";
import { useMembers } from "./gate";
import { memberError } from "./key";
import { Deeper, POPUP, usePages } from "./pages";
import { choicesQ, draftDefault, draftEffort, draftName, HERE, pickedEffort, intendChoices, type At } from "../choices";
import { ahead } from "../../prefetch";
import { PagedRow } from "../../pagedrow";
import { CARD_POP, ProfileCard } from "./profilecard";
import { DraftModels, type Draft } from "./pick";
import { ahead as figAhead } from "../../splash/engine";
import { panelGone, point, unpoint, type Fig } from "../../splash/figure";
import { dropPicks } from "./picks";
import { GenericFolders, genericHeld } from "./generics";

/** A row pointed at or come to by the keys: the splash draws what it would add (splash/). */
const pointing = (f: Fig) => ({ onPointerEnter: () => point(f), onFocus: () => point(f) });

/** A row's menu beside it, opened by pointing at it as before, and by a finger held on the row
 *  or the right button too (kumo, 2026-11-25: on a wide touch screen, an unfolded phone, there is
 *  no pointing, and a press adds at once: there was no way to the models). The press that ends a
 *  hold adds nothing. */
function useHeld() {
  const [open, setOpen] = useState(false);
  const set = setOpen;
  const lp = useLongPress(() => set(true), { suppressTouchClick: true });
  // Whether its menu was out as the row was pressed: then a press adds; with none out, a press
  // brings it out, not adding at once (kumo, 2026-11-25: on an unfolded phone, wide but a finger,
  // a tap added with no way to its models). A mouse's pointing brings it out before it presses.
  const was = useRef(false);
  const press = (add: () => void) => () => (was.current ? add() : set(true));
  return { open, set, press, keys: { ...lp, onPointerDown: (e: React.PointerEvent) => ((was.current = open), lp.onPointerDown?.(e)), onContextMenu: (e: React.MouseEvent) => void (lp.onContextMenu(e) || (e.preventDefault(), set(true))) } };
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
 *  is at another: in Iridium's scratch folder, ~/Iridium, the server's default (kumo, 2026-12-03;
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
      (e) => (toast(memberError(e), { error: true, description: errText(e) }), null),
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
  /** An agent another Iridium runs (docs/link.md "无转发"): login, what app shares here, with the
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
export type AddTab = { id: string; face: ReactNode; name: string; body: ReactNode };

/** The agents to add, inside a menu (kumo, 2026-11-25): one row of keys at its top (no bar; paged
 *  by keys at its ends, kumo 2026-12-01: PagedRow), Iridium's own first, then the caller's tabs
 *  (kumo, 2026-12-05: the Bots as one, then each Iridium linked by its name, what it offers right
 *  under it: never a key over them all, which made a third level). Under Iridium's: the templates
 *  (roles) and the kinds of agent Iridium's computer has (kumo, 2026-12-04: an agent runs there
 *  alone). A template whose kind it lacks is drawn faint and not pressed. */
export function AddAgents({ id, wake, setWake, done, tabs = [] }: { id: string; wake: Wake; setWake: (w: Wake) => void; done?: () => void; tabs?: AddTab[] }) {
  useLang();
  const row = useList()?.find((x) => x.id === id);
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
  const generics = all.filter((r) => isDecor(r) || !r.agent);
  const pool = usePoolFor(farNode(id), isFar(id), generics);
  const { busy, add: rawAdd } = useAdd(id, wake, done);
  const add: typeof rawAdd = (agent, model, effort, preset, as, m, attach, who, cwd, generic) =>
    rawAdd(agent, model, effort, preset, as, m, attach, who, cwd ?? localDir?.place, generic);
  // The server holds the limit (agents an agent started don't count); its 409 says agent 已满.
  const off = busy !== null;
  // Iridium's key pointed at or pressed: one is about to be added, its kinds' models asked of its
  // agents if not known (a probe; kumo, 2026-12-01: on intent alone). Asked as its rows ask (Kind).
  const intend = () => intendChoices(qc, kinds, own ? HERE : { channel: id });
  // A channel whose folder is at another computer: one added runs at Iridium's, its scratch folder.
  const to = m && own ? m : undefined;
  // The panel gone: the splash is the channel's own again. The templates' faces asked for as it
  // is drawn: one pointed at is there to be drawn.
  useEffect(() => () => panelGone(), []);
  useEffect(() => roles.forEach((r) => r.avatar && figAhead({ key: r.id, src: r.avatar })), [roles]);
  return (
    <>
      {tabs.length > 0 && (
        // As wide as the menu is without it: the row pages (PagedRow), it does not widen the menu.
        // Room round the keys for a picked one's hairline and shadow, which a scroller clips (kumo,
        // 2026-11-30): padded, and as much taken back outside.
        <PagedRow className="-mx-1 -mt-1 w-0 min-w-[calc(100%+0.5rem)]" row="gap-1 px-1 pt-1 pb-2" picked={picked} labels={{ back: t("row.back"), on: t("row.on") }}>
          {host && (
            <button type="button" aria-pressed={!tab} onClick={() => setPicked("")} className={CHIP} {...ahead(intend)}>
              <MachineFace m={host} size={14} />
              <span className="max-w-32 truncate">{t("term.local")}</span>
            </button>
          )}
          {tabs.map((x) => (
            <button key={x.id} type="button" aria-pressed={tab?.id === x.id} onClick={() => setPicked(x.id)} className={CHIP}>
              {x.face}
              <span className="max-w-32 truncate">{x.name}</span>
            </button>
          ))}
        </PagedRow>
      )}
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
                add={(effort) => void add(r.agent, "", "", "", roleStart(r, { effort }), to, "", r.name)}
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
    </>
  );
}

/** One template's row: its face and name alone (kumo, 2026-11-25: a template, no model to pick
 *  as it is added; its model and effort are changed on the member afterwards). Pressed, it adds
 *  one as the role; pointed at, its card beside it (RolePreview), 添加 there too. In the phone's
 *  layout (Paged): pressed, its card is the panel's next page, added from there. */
function RoleRow({ role, at, i, off, busy, add, wake, setWake }: { role: Role; at: At; i: number; off: boolean; busy: boolean; add: (effort: string) => void } & Waking) {
  const pages = usePages();
  const held = useHeld();
  const asked = useQuery(choicesQ(role.agent, at)).data;
  // The role's own level, else the one last picked for its model.
  const effort = draftEffort(asked, role.model ?? "", role.effort || pickedEffort(asked, role.model ?? ""));
  const shown = effort ? picked(role, { effort }) : role;
  const addRole = () => add(effort);
  const style = { "--i": i } as CSSProperties;
  const cls = cn(ITEM, "data-disabled:opacity-40");
  const of: Fig = { key: `role:${role.id}:${role.avatar ?? ""}`, src: role.avatar || undefined, agent: role.agent };
  const fig = pointing(of);
  const row = (
    <>
      {busy ? <LoaderCircle size={16} className="animate-spin text-ink-3" /> : <RoleFace role={role} size={16} />}
      <span className="min-w-0 flex-1 truncate">{roleCalled(role)}</span>
    </>
  );
  if (pages)
    return (
      <Deeper row={row} title={roleCalled(role)} i={i} popup="">
        {/* Its card inside the panel's padding, its corners round as the panel's rows. */}
        <Points fig={of} />
        <div className="overflow-hidden rounded-md">
          <RolePreview role={shown} at={at} off={off} busy={busy} add={() => (addRole(), pages.pop())} wake={wake} setWake={setWake} />
        </div>
      </Deeper>
    );
  return (
    <Menu.SubmenuRoot open={held.open} onOpenChange={held.set}>
      <Menu.SubmenuTrigger disabled={off} onClick={held.press(addRole)} style={style} className={cls} {...fig} {...held.keys}>
        {row}
      </Menu.SubmenuTrigger>
      <MenuPortal>
        <Menu.Positioner className="z-50" sideOffset={4} collisionPadding={8}>
          <Menu.Popup className={cn(POPUP, CARD_POP)}>
            <RolePreview role={shown} at={at} off={off} busy={busy} add={addRole} wake={wake} setWake={setWake} />
          </Menu.Popup>
        </Menu.Positioner>
      </MenuPortal>
    </Menu.SubmenuRoot>
  );
}

/** A template as its card shows it, to be seen, not changed (kumo, 2026-11-25): its face, name,
 *  what it runs as, its persona; 添加 under them. */
export function RolePreview({ role, at, off, busy, add, wake, setWake }: { role: RoleNow; at: At; off: boolean; busy: boolean; add: () => void } & Partial<Waking>) {
  return (
    <ProfileCard
      face={<RoleFace role={role} size={56} />}
      name={roleCalled(role)}
      sub={<RoleLine role={role} at={at} />}
      more={role.persona ? <p className="m-0 line-clamp-6 pt-2 text-sm leading-5 whitespace-pre-wrap text-ink-2 [overflow-wrap:anywhere]">{role.persona}</p> : undefined}
      keys={[...(wake && setWake ? [{ key: "wake", icon: <Mail size={15} />, label: wakeLabel(wake), run: () => setWake(nextWake(wake)) }] : []), { icon: busy ? <LoaderCircle size={15} className="animate-spin" /> : <Plus size={15} />, label: t("role.add"), run: add, disabled: off, solid: true }]}
    />
  );
}

/** An Iridium linked, its tab in the + panel (kumo, 2026-12-05): its roles (asked of it, as
 *  Iridium's own tab has them: RoleRow) and then the kinds of agent it shares here, as Iridium's
 *  own are, each with that Iridium's models and efforts beside it (Kind, asked of it: choicesQ
 *  with app and login). A role whose kind it does not share is drawn faint and not pressed. One
 *  added runs there and is a member here as an agent of this Iridium is, any number of times, each
 *  by its own name. Not connected, or too old to run them for this one (App.far): its state at the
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
  const row = useList()?.find((x) => x.id === channel);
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
      : (session && !session.computer && !session.node && session.cwd) || "~/Iridium";
  const rawDir = override?.display ?? defaultDir;
  const locationText = rawDir ? `${hostName}:${tilde(rawDir)}` : hostName;
  const fullLocation = rawDir ? `${hostName}:${rawDir}` : hostName;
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

export function FarRows({ id, app, logins, wake, setWake, done }: { id: string; app: App; logins: Login[]; done?: () => void } & Waking) {
  const ch = isFar(id) ? id : undefined;
  const kinds = sharedKinds(app, logins);
  const all = useRoles(app.id, ch);
  const roles = all.filter((r) => !isDecor(r) && r.agent);
  const generics = all.filter((r) => isDecor(r) || !r.agent);
  const pool = usePoolFor(app.id, false, generics);
  const farDir = useInviteDir(id, app.id);
  const { busy, add, addFar: rawAddFar } = useAdd(id, wake, done);
  const addFar: typeof rawAddFar = (appId, login, who, model, effort, preset, attach, as, cwd, generic) =>
    rawAddFar(appId, login, who, model, effort, preset, attach, as, cwd ?? farDir?.place, generic);
  const off = !app.far || busy !== null;
  useEffect(() => roles.forEach((r) => r.avatar && figAhead({ key: r.id, src: r.avatar })), [roles]);
  return (
    <>
      {!app.far && <div className="truncate px-2.5 pt-1 pb-0.5 text-xs text-ink-3 select-none">{app.online ? t("far.old") : t("status.offline")}</div>}
      <AgentLocationRow channel={id} app={app} done={done} />
      {roles.map((r, i) => (
        <RoleRow
          key={r.id}
          role={r}
          at={farAt(app.id, r.agent, ch)}
          i={i}
          off={off || !kinds.some((l) => l.id === r.agent)}
          busy={busy === `far:${app.id}/role:${r.id}`}
          add={(effort) => void addFar(app.id, r.agent, r.name, "", "", "", "", roleStart(r, { effort }))}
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
  return useQuery({ ...namePoolQ(node), enabled: (own || canUseAll(me)) && generics.some((g) => g.agentName) }).data;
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

/** One kind's row: its name and the model a press of it uses. Its models open beside it, with no
 *  mark of it at the row's end (kumo, 2026-11-25); in the phone's layout (Paged), pressed, they are
 *  the panel's next page. Its models not known (KindShape): while they are asked for (the first
 *  time its agent is started and asked, kumo 2026-12-01), a press waits for them and opens them as
 *  they come, never adding it as it is; known to be none (an agent that cannot say them), the name
 *  alone and a press adds it as it is. m: added at Iridium's computer (useAdd). */
export function Kind({ id, k, m, far, i, off, busy, add, generics = [], held: gHeld = () => false, wake, setWake }: { id: string; k: Agent; m?: Machine; far?: Far; i: number; off: boolean; busy: boolean; add: ReturnType<typeof useAdd>["add"] } & Generics & Waking) {
  const pages = usePages();
  const held = useHeld();
  const qc = useQueryClient();
  // Who asks its models: one who sees the channel (HERE: a channel at another computer's folder);
  // another Iridium's, that Iridium (far; through id when id is another node's channel).
  const at = far ? farAt(far.app.id, far.login.id, isFar(id) ? id : undefined) : m ? HERE : { channel: id };
  const [p, setP] = useState<{ model: string } & Draft>({ model: "" });
  const q = useQuery({ ...choicesQ(k, at), enabled: !far || !!far.app.far });
  const asked = q.data;
  const shape = kindShape(asked, q.isFetching);
  // The generic card put on it (GenericChips), sent as its role.
  const [g, setG] = useState<Role>();
  const putG = (x: Role) => setG((cur) => (cur?.id === x.id ? undefined : x));
  // Pressed while its models were being asked for: they open as they come (or, none, it is added).
  const [wanted, setWanted] = useState(false);
  const { send } = draftDefault(asked);
  // The level set in its menu, else the one last picked for the model (each model its own).
  const level = (model: string) => p.effort ?? pickedEffort(asked, model);
  const effort = level(p.model || send);
  // Its name: a kind's, or a role another Iridium shares; with the model a press of it uses.
  const base = far && !farKind(far.login) ? far.login.name : agentName(k);
  const named = far && !farKind(far.login) ? (draftDefault(asked).def ? `${base} · ${draftDefault(asked).def!.name}` : base) : draftName(k, asked);
  const put = (model: string, eff: string, preset?: string, attach?: string, gen = g) =>
    far
      ? void far.add(far.app.id, far.login.id, gen?.agentName || gen?.name || base, model, eff, preset, attach, undefined, undefined, gen)
      : void add(k, model, eff, preset, undefined, m, attach, gen?.agentName || gen?.name || undefined, undefined, gen);
  const plain = () => put(p.model || send, draftEffort(asked, p.model || send, effort), p.preset, p.attach);
  useEffect(() => {
    if (!wanted || shape === "asking") return;
    setWanted(false);
    if (shape === "models") {
      if (!pages) held.set(true);
    } else if (!off) plain();
  }, [wanted, shape]);
  const row = (
    <>
      {busy || wanted ? <LoaderCircle size={16} className="animate-spin text-ink-3" /> : far ? farFace(far.login, 16) : <Logo agent={k} size={16} />}
      <span className="min-w-0 flex-1 truncate">{named}</span>
    </>
  );
  const style = { "--i": i } as CSSProperties;
  const cls = cn(ITEM, "data-disabled:opacity-40");
  const pick = (x: Draft) => {
    if (x.model !== undefined) {
      put(x.model, draftEffort(asked, x.model, x.effort ?? level(x.model)), p.preset, p.attach);
      return;
    }
    setP({ ...p, ...x });
  };
  const of: Fig = far ? { key: `far:${far.app.id}/${far.login.id}`, src: far.login.avatar || undefined, agent: farKind(far.login) } : { key: `kind:${k}`, agent: k };
  // Pointed at or pressed: another Iridium's models asked of it if not known yet (the panel asked
  // them as it opened: top.tsx).
  const ask = () => far && void qc.prefetchQuery(choicesQ(k, at));
  const fig = far ? { onPointerEnter: () => (point(of), ask()), onFocus: () => (point(of), ask()), onPointerDown: ask } : pointing(of);
  if (pages && shape !== "plain")
    return (
      <Deeper row={row} title={base} i={i} popup="" disabled={off} opened={wanted && shape === "models"} wait={shape === "asking" ? () => setWanted(true) : undefined}>
        <Points fig={of} />
        <KindPage k={k} at={at} add={(model, eff, preset, attach, gen) => (put(model || send, draftEffort(asked, model || send, eff), preset, attach, gen), pages.pop())} off={off} generics={generics} held={gHeld} wake={wake} setWake={setWake} />
      </Deeper>
    );
  if (shape === "plain")
    return (
      <Menu.Item closeOnClick={false} disabled={off} onClick={plain} style={style} className={cls} {...fig}>
        {row}
      </Menu.Item>
    );
  if (shape === "asking")
    return (
      <Menu.Item closeOnClick={false} disabled={off} onClick={() => setWanted(true)} style={style} className={cls} {...fig}>
        {row}
      </Menu.Item>
    );
  return (
    <Menu.SubmenuRoot open={held.open} onOpenChange={held.set}>
      <Menu.SubmenuTrigger disabled={off} onClick={held.press(plain)} style={style} className={cls} {...fig} {...held.keys}>
        {row}
      </Menu.SubmenuTrigger>
      <MenuPortal>
        <Menu.Positioner className="z-50" sideOffset={4} collisionPadding={8}>
          <Menu.Popup className={cn(POPUP, "flex max-h-[min(calc(560px*var(--s)),var(--available-height))] w-[min(calc(300px*var(--s)),calc(100vw-16px))] flex-col p-1.5")}>
            <DraftModels agent={k} at={at} model={p.model} effort={effort} preset={p.preset} attach={p.attach ?? ""} set={pick} />
            <GenericRow generics={generics} on={g?.id} held={gHeld} put={putG} />
            <AddFoot add={plain} off={off} wake={wake} setWake={setWake} />
          </Menu.Popup>
        </Menu.Positioner>
      </MenuPortal>
    </Menu.SubmenuRoot>
  );
}

/** What a kind's row is (Kind): its models known, a menu of them (models); being asked for, with
 *  none known yet, a row whose press waits for them (asking); none, the name alone, a press
 *  adding it as it is (plain). */
export function kindShape(asked: AgentChoices | undefined, fetching: boolean): "models" | "asking" | "plain" {
  if (asked?.models.length) return "models";
  return fetching ? "asking" : "plain";
}

/** A kind's models as the panel's page (the phone's layout: no menu beside the row): one picked
 *  adds it with that one (add), the effort set first. */
function KindPage({ k, at, add, off, generics = [], held = () => false, wake, setWake }: { k: Agent; at: At; add: (model: string, effort: string, preset?: string, attach?: string, generic?: Role) => void; off: boolean } & Generics & Waking) {
  const asked = useQuery(choicesQ(k, at)).data;
  const [p, setP] = useState<{ model: string } & Draft>({ model: "" });
  const [g, setG] = useState<Role>();
  const level = (model: string) => p.effort ?? pickedEffort(asked, model);
  const effort = level(p.model);
  const pick = (x: Draft) => {
    if (x.model !== undefined) {
      add(x.model, x.effort ?? level(x.model), p.preset, p.attach, g);
      return;
    }
    setP({ ...p, ...x });
  };
  return (
    <>
      <DraftModels agent={k} at={at} model={p.model} effort={effort} preset={p.preset} attach={p.attach ?? ""} set={pick} />
      <GenericRow generics={generics} on={g?.id} held={held} put={(x) => setG((cur) => (cur?.id === x.id ? undefined : x))} />
      <AddFoot add={() => add(p.model, effort, p.preset, p.attach, g)} off={off} wake={wake} setWake={setWake} />
    </>
  );
}

type Waking = { wake: Wake; setWake: (w: Wake) => void };
/** The generic role cards a kind's row may put on (GenericChips); held: one whose reserved name is held. */
type Generics = { generics?: readonly Role[]; held?: (g: Role) => boolean };

/** Under a kind's models: the generic role cards by their folders, a chip each (GenericFolders), the one
 *  put on sent as its role with the kind, model and effort; a row that scrolls sideways. */
function GenericRow({ generics, on, held, put }: { generics: readonly Role[]; on?: string; held: (g: Role) => boolean; put: (g: Role) => void }) {
  if (!generics.length) return null;
  return (
    <>
      <div role="separator" className="mx-2.5 my-1 shrink-0 border-t border-(--edge)" />
      <div data-kind-generics="" className="no-bar flex shrink-0 items-center gap-1.5 overflow-x-auto px-1 py-1">
        <GenericFolders generics={generics} on={on} held={held} put={put} />
      </div>
    </>
  );
}
const nextWake = (w: Wake) => WAKES[(WAKES.indexOf(w) + 1) % WAKES.length]!;
/** "唤醒：仅 @ 时" (kumo, 2026-11-25: a colon after 唤醒). */
const wakeLabel = (w: Wake) => t("wake.label", { w: t(`wake.${w}`) });

/** Under a kind's models (kumo, 2026-11-25): what wakes the one added, a press going on to the
 *  next, and at the right 添加, solid, with the model it would use as it is. */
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
          <span className="truncate">{t("role.add")}</span>
        </Menu.Item>
      </div>
    </>
  );
}
