// The model page invites directly or drills into optional template and appearance subpages.
import { SingleCardChoice, type Selection } from "./cardchoices";
import { faultText } from "../../faults";
import { Tall } from "../../create";
import { Menu } from "@base-ui/react/menu";
import { useQueryClient } from "@tanstack/react-query";
import { useQuery } from "../../api/query";
import { ChevronRight, FileText, Folder, LoaderCircle, Mail, Palette, Plus } from "lucide-react";
import { useContext, useEffect, useState, type CSSProperties, type ReactNode } from "react";
import { api } from "../../api/client";
import type { Agent, AgentChoices, App, Appearance, ChannelMembers, Login, NewMember, Template, Trigger } from "../../api/types.gen";
import { findCard, recentKindsQ, useChannelAppearances, useChannelTemplates, type ScopedCard } from "../../libraries";
import { NodeBadge } from "../../nodebadge";
import { agentsAt, canUseAll, useApps, useHostAccess, useMachines, useMe } from "../../data";
import { FileBrowserHandle } from "../../filebrowser-trigger";
import { t, useLang } from "../../i18n";
import { MachineFace, type Machine } from "../../machines";
import { rowIn, useCarried, useList, useSession } from "../../store";
import { errText, toast } from "../../toast";
import { agentName, Avatar, cn, Logo, MenuPortal, tilde, useLongPress, MENU_ITEM } from "../../ui";
import { joining } from "./joining";
import { type PickedDir, addingAt, HISTORY_TAB, pressAdd, rememberedInviteTab, rememberInviteTab, setInviteDir, setReopenTab, takeReopenTab, useInviteDir } from "./adding";
import { nodeArg } from "../../places";
import { farNode, isFar, nodeIn } from "../../node";
import { isAgent } from "../../who";
import { availableAgents, farKind, sharedKinds } from "../../agentkinds";
import { useMembers } from "./gate";
import { Deeper, POPUP, usePages } from "./pages";
import {
  autoIntendChoices,
  choicesQ,
  draftDefault,
  draftEffort,
  HERE,
  notePickedModel,
  pickedEffort,
  intendChoices,
  useRememberedModel,
  type At,
} from "../choices";
import { ahead } from "../../prefetch";
import { PagedRow } from "../../pagedrow";
import { DraftModels, type Draft } from "./pick";
import { levelName } from "../effort";
import { CardRunsLine, modelView, pickedKey, presetName } from "../meters";
import { panelGone, point, unpoint, type Fig } from "../../splash/figure";
import { dropPicks } from "./picks";

/** A row pointed at or come to by the keys: the splash draws what it would add (splash/). */
const pointing = (f: Fig) => ({ onPointerEnter: () => point(f), onFocus: () => point(f) });

/** Open the model picker on click, hover or long press. */
function InviteRow({ title, row, fig, i, off, bareHead, children }: { title: string; bareHead?: boolean; row: ReactNode; fig: Fig; i: number; off: boolean; children: ReactNode }) {
  const pages = usePages();
  const [open, setOpen] = useState(false);
  const lp = useLongPress(() => setOpen(true), { suppressTouchClick: true });
  if (pages)
    return (
      <Deeper row={row} title={title} bareHead={bareHead} i={i} popup="" disabled={off} bounded>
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
          <Menu.Popup
            className={cn(
              POPUP,
              "flex max-h-[min(calc(560px*var(--s)),var(--available-height))] w-[min(calc(300px*var(--s)),calc(100vw-16px))] flex-col p-1.5",
            )}
          >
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
const CHIP =
  "g-press flex h-7 shrink-0 items-center gap-1.5 rounded-md px-2 text-sm text-ink-2 outline-none select-none hover:g-picked disabled:opacity-40 disabled:grayscale aria-pressed:g-picked aria-pressed:text-ink pointer-coarse:h-9";

export const ITEM = MENU_ITEM;
export { POPUP };

/** What wakes one added beside its @ (kumo, 2026-11-25): only the one adding it (self: the
 *  channel's first agent's at first), only an @ (at: one added after it), or every member's
 *  words (all). A press goes on to the next. */
export type Wake = "self" | "at" | "all";
export const WAKES: Wake[] = ["self", "at", "all"];
export const wakeOn = (w: Wake, me?: string): Trigger[] =>
  w === "all" ? [{ message: { from: ["*"] } }] : w === "self" && me ? [{ message: { from: [me] } }] : [];

export function useAdd(id: string, wake?: Wake, done?: () => void) {
  const qc = useQueryClient();
  const me = useMembers(id)?.me;
  const [busy, setBusy] = useState<string | null>(null);
  // Added: the panel goes at once, its menus with it (kumo, 2026-11-25: it stayed over the
  // channel); the conversation says 正在邀请 till its 已加入 line is there (joining.tsx).
  const put = (name: string, key: string, body: NewMember, after?: () => void) => {
    setBusy(key);
    const before = new Set((qc.getQueryData<ChannelMembers>(["members", id])?.members ?? []).map((m) => m.member));
    const p = api.addMember(id, { ...body, ...(wake && (wake !== "self" || me) ? { on: wakeOn(wake, me) } : {}), greet: true }).then(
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
    joining(
      id,
      name,
      p.finally(() => setBusy(null)),
    );
    done?.();
    return p;
  };
  return { busy, put };
}

export type AddTab = { id: string; face: ReactNode; name: string; body: ReactNode; intend?: () => void };

/** One tab per node (plus optional History tab at the left), listing its available harnesses. */
export function AddAgents({
  id,
  wake,
  setWake,
  done,
  history,
  tabs = [],
  footer,
}: {
  id: string;
  wake: Wake;
  setWake: (w: Wake) => void;
  done?: () => void;
  history?: AddTab;
  tabs?: AddTab[];
  footer?: ReactNode;
}) {
  useLang();
  const row = rowIn(useList(), id);
  const own = (useSession(id) ?? row)?.computer ?? "";
  const machines = useMachines(true);
  const qc = useQueryClient();
  // Priority: reopening after picking a directory -> channel created at a node -> last tab the
  // user visited/added from (history, local, or a peer node) -> local host.
  const [picked, setPicked] = useState(() => {
    const reopen = takeReopenTab(id);
    if (reopen !== undefined) return reopen;
    const atNode = addingAt(id)?.node;
    if (atNode) return atNode;
    const remembered = rememberedInviteTab();
    if (remembered !== undefined) return remembered;
    return "";
  });
  const selectTab = (next: string) => {
    setPicked(next);
    rememberInviteTab(next);
  };
  const localDir = useInviteDir(id, "");
  // The tab picked; one gone since (its link taken away), falls back to Iridium's own.
  const onHistory = !!history && picked === HISTORY_TAB;
  const tab = onHistory ? history : tabs.find((x) => x.id === picked);
  const m = machines.find((x) => x.id === (tab ? "" : picked));
  const host = machines.find((x) => !x.id);
  const waking = { wake, setWake };
  // A node's channel: the kinds that node offers, added there as a guest of it
  // adds them (docs/link.md "对方 agent 的操作").
  const info = useQuery(agentsAt(id)).data;
  const { kinds } = availableAgents(info);
  const showLocal = !!host && (kinds.length > 0 || tabs.length === 0);
  const activeTab = tab ?? (!showLocal ? (tabs[0] ?? history) : undefined);
  const { busy, put } = useAdd(id, wake, done);
  // The server holds the limit (agents an agent started don't count); its 409 says agent 已满.
  const off = busy !== null;
  // Iridium's key pointed at or pressed: one is about to be added, its kinds' models asked of its
  // agents if not known (a probe; kumo, 2026-12-01: on intent alone). Asked as its rows ask (Kind).
  // A channel whose folder is at another computer: one added runs at Iridium's, its scratch folder.
  const to = m && own ? m : undefined;
  const localAt: At = to ? HERE : { channel: id };
  const intend = () => intendChoices(qc, kinds, localAt);
  useEffect(() => {
    if (activeTab) activeTab.intend?.();
    else for (const k of kinds) autoIntendChoices(qc, k, localAt);
  }, [qc, activeTab?.id, kinds.join(" "), localAt.channel]);
  useEffect(() => () => panelGone(), []);
  const showTabs = !!history || tabs.length > 0;
  return (
    <>
      {showTabs ? (
        // As wide as the menu is without it: the row pages (PagedRow), it does not widen the menu.
        // Room round the keys for a picked one's hairline and shadow, which a scroller clips (kumo,
        // 2026-11-30): padded, and as much taken back outside.
        <div className="flex items-start gap-1">
          <PagedRow className="-ml-1 -mt-1 min-w-0 flex-1" row="gap-1 px-1 pt-1 pb-2" picked={activeTab?.id ?? ""} labels={{ back: t("row.back"), on: t("row.on") }}>
            {history && (
              <button
                key={history.id}
                type="button"
                data-invite-tab="history"
                aria-pressed={activeTab?.id === history.id}
                onClick={() => selectTab(history.id)}
                className={CHIP}
                {...(history.intend ? ahead(history.intend) : {})}
              >
                {history.face}
                <span className="max-w-32 truncate">{history.name}</span>
              </button>
            )}
            {showLocal && (
              <button type="button" data-invite-tab="local" aria-pressed={!activeTab} onClick={() => selectTab("")} className={CHIP} {...ahead(intend)}>
                <MachineFace m={host} size={14} />
                <span className="max-w-32 truncate">{t("term.local")}</span>
              </button>
            )}
            {tabs.map((x) => (
              <button
                key={x.id}
                type="button"
                data-invite-tab={x.id}
                aria-pressed={activeTab?.id === x.id}
                onClick={() => selectTab(x.id)}
                className={CHIP}
                {...(x.intend ? ahead(x.intend) : {})}
              >
                {x.face}
                <span className="max-w-32 truncate">{x.name}</span>
              </button>
            ))}
          </PagedRow>
        </div>
      ) : null}
      {/* Glide to the active tab's height (kumo, 2026-12-03), allowing room for raised rows' shadows. */}
      <Tall className="-mx-1.5 px-1.5">
        {activeTab ? (
          <div key={activeTab.id} className="g-stagger flex min-w-0 flex-col">
            {activeTab.body}
          </div>
        ) : (
          <div className="flex min-w-0 flex-col">
            <AgentLocationRow channel={id} done={done} />
            {kinds.map((k, i) => (
              <Kind key={k} id={id} k={k} m={to} i={i} off={off} busy={busy === (to ? `${to.id}/${k}` : k)} put={put} cwd={localDir?.place} {...waking} />
            ))}
          </div>
        )}
      </Tall>
      {footer}
    </>
  );
}
/** Left-aligned host/path bar shown when adding an agent (local tab or a linked node's tab):
 *  subtle read-only look at rest, clickable to open the file browser and change where the added
 *  agent will run (kumo, 2026-12-13). */
export function AgentLocationRow({
  channel,
  app,
  done,
  card,
}: {
  channel: string;
  app?: App;
  done?: () => void;
  card?: { dir?: PickedDir; set: (dir: PickedDir) => void };
}) {
  useLang();
  const appsData = useApps().data;
  const allGroups = canUseAll(useMe().data);
  const full = useHostAccess();
  const filesHandle = useContext(FileBrowserHandle);
  const row = rowIn(useList(), channel);
  const session = useSession(channel) ?? row;
  const nodeId = app?.id ?? "";
  const menuDir = useInviteDir(channel, nodeId);
  const override = card ? card.dir : menuDir;
  const farChannel = isFar(channel);
  const localHost = appsData?.ownName || appsData?.apps?.find((a) => a.host)?.name || t("group.here");
  const hostName = app ? app.name : farChannel ? nodeIn(farNode(channel)!, appsData?.apps).name : localHost;
  const defaultDir = app
    ? addingAt(channel)?.node === app.id
      ? addingAt(channel)!.cwd
      : ""
    : farChannel
      ? (session?.cwd ?? "")
      : (session && !session.computer && !session.node && session.cwd) || "";
  const rawDir = override?.display ?? defaultDir;
  const fallback = app || farChannel ? hostName : `${hostName} ${t("space.defaultFolder")}`;
  const locationText = rawDir ? `${hostName}:${tilde(rawDir)}` : card ? hostName : fallback;
  const fullLocation = rawDir ? `${hostName}:${rawDir}` : fallback;
  const canPick = allGroups && !!filesHandle && (app ? app.online && !!app.far && (app.linkGrant?.bash ?? full) : full && !farChannel);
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
          if (card) {
            card.set({ display: nextPath, place });
            return;
          }
          setInviteDir(channel, nodeId, { display: nextPath, place });
          setReopenTab(channel, nodeId);
          requestAnimationFrame(() => pressAdd(channel));
        },
      },
    });
  };
  if (!canPick) {
    return (
      <div
        data-invite-dir=""
        title={fullLocation}
        className={cn(
          "flex min-w-0 max-w-full items-center text-left text-ink-3 select-none",
          card ? "-mx-1 gap-1 px-1 py-0.5 text-[11px] leading-4" : "gap-1.5 px-2.5 py-1 text-xs",
        )}
      >
        <Folder size={card ? 11 : 13} className="shrink-0" aria-hidden />
        <span dir="auto" className="min-w-0 flex-1 truncate">
          {locationText}
        </span>
      </div>
    );
  }
  return (
    <button
      type="button"
      data-invite-dir=""
      aria-label={`${t("group.cwd")} · ${locationText}`}
      title={`${t("group.cwd")} · ${fullLocation}`}
      onPointerDown={card ? (e) => e.stopPropagation() : undefined}
      onClick={(e) => {
        if (card) e.stopPropagation();
        openPicker();
      }}
      className={cn(
        "g-press flex min-w-0 max-w-full items-center rounded-md text-left text-ink-3 outline-none hover:g-picked hover:text-ink",
        card
          ? "-mx-1 gap-1 px-1 py-0.5 text-[11px] leading-4"
          : "min-h-7 gap-1.5 px-2.5 py-1 text-xs pointer-coarse:min-h-9",
      )}
    >
      <Folder size={card ? 11 : 13} className="shrink-0" aria-hidden />
      <span dir="auto" className="min-w-0 flex-1 truncate">
        {locationText}
      </span>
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
  const kinds = sharedKinds(app, logins);
  useEffect(() => {
    intendFarChoices(qc, id, app, logins);
  }, [qc, id, app.id, !!app.far, kinds.map((l) => l.id).join(" ")]);
  const farDir = useInviteDir(id, app.id);
  const { busy, put } = useAdd(id, wake, done);
  const off = !app.far || busy !== null;
  return (
    <>
      {!app.far && (
        <div className="truncate px-2.5 pt-1 pb-0.5 text-xs text-ink-3 select-none">
          {faultText(app.why) ?? t(app.online ? "code.node_sessions_down" : "code.node_offline")}
        </div>
      )}
      <AgentLocationRow channel={id} app={app} done={done} />
      {kinds.map((l, i) => (
        <Kind
          key={l.id}
          id={id}
          k={l.id}
          far={{ app, login: l }}
          i={i}
          off={off}
          busy={busy === `far:${app.id}/${l.id}`}
          put={put}
          cwd={farDir?.place}
          wake={wake}
          setWake={setWake}
        />
      ))}
    </>
  );
}
export const farAt = (app: string, login: string, channel?: string): At => ({ ...(channel ? { channel } : {}), node: app, login });
type Far = { app: App; login: Login };
function farFace(l: Login, size: number) {
  const kind = farKind(l);
  return !kind ? <Avatar src={l.avatar} name={l.name} size={size} /> : <Logo agent={kind} size={size} />;
}

export type InviteSubpage = "" | "template" | "appearance";

/** A harness is identified by name alone. Its model belongs to the draft. */
export function Kind({
  id,
  k,
  m,
  far,
  i,
  off,
  busy,
  put,
  cwd,
  ...options
}: { id: string; k: Agent; m?: Machine; far?: Far; i: number; off: boolean; busy: boolean; put: ReturnType<typeof useAdd>["put"]; cwd?: string } & Waking) {
  const pages = usePages();
  const [subpage, setSubpage] = useState<InviteSubpage>("");
  const at = far ? farAt(far.app.id, far.login.id, isFar(id) ? id : undefined) : m ? HERE : { channel: id };
  const { data: asked, isFetching } = useQuery({ ...choicesQ(k, at), enabled: !far || !!far.app.far });
  const base = far && !farKind(far.login) ? far.login.name : agentName(k);
  const of: Fig = far
    ? { key: `far:${far.app.id}/${far.login.id}`, src: far.login.avatar || undefined, agent: farKind(far.login) }
    : { key: `kind:${k}`, agent: k };
  const row = (
    <>
      {busy ? <LoaderCircle size={16} className="animate-spin text-ink-3" /> : far ? farFace(far.login, 16) : <Logo agent={k} size={16} />}
      <span className="min-w-0 flex-1 truncate">{base}</span>
    </>
  );
  const submit = (draft: Draft, cards: Selection) => {
    const prior = addingAt(id);
    const folder = cwd ?? (far && prior?.node === far.app.id ? nodeArg(far.app.id, prior.cwd) : undefined);
    rememberInviteTab(far ? far.app.id : "");
    void put(base, far ? `far:${far.app.id}/${far.login.id}` : k, {
      agent: k,
      ...draft,
      ...cards,
      ...(far ? { node: far.app.id } : {}),
      ...(folder ? { cwd: folder } : {}),
    });
    pages?.pop();
  };
  return (
    <InviteRow row={row} title={base} fig={of} i={i} off={off} bareHead={!!subpage}>
      <KindConfirm
        subpage={subpage}
        setSubpage={setSubpage}
        k={k}
        at={at}
        asked={asked}
        remember={!far || !!farKind(far.login)}
        harnessName={base}
        harnessFace={far ? farFace(far.login, 13) : <Logo agent={k} size={13} />}
        add={submit}
        channel={id}
        off={off || busy || (isFetching && !asked?.models.length)}
        {...options}
      />
    </InviteRow>
  );
}

function CardEntryButton({
  kind,
  item,
  onClick,
}: {
  kind: "template" | "appearance";
  item?: ScopedCard<Template | Appearance>;
  onClick: () => void;
}) {
  const template = kind === "template";
  const Icon = template ? FileText : Palette;
  const fallback = t(template ? "role.roles" : "role.decors");
  const label = item?.name ?? fallback;
  return (
    <button
      type="button"
      data-invite-card={kind}
      aria-label={item ? `${fallback}: ${label}` : fallback}
      title={label}
      onClick={onClick}
      className={cn(
        "g-press flex h-9 min-w-0 cursor-pointer items-center gap-2 rounded-lg border px-2 text-left text-[13px] outline-none select-none transition-colors hover:g-picked-in focus-visible:ring-2 focus-visible:ring-ink/30 pointer-coarse:h-10",
        item ? "border-ink/20 g-picked-in text-ink" : "border-(--edge) text-ink-2 hover:border-ink/20 hover:text-ink",
      )}
    >
      <span className="relative grid size-6 shrink-0 place-items-center">
        <span
          className={cn(
            "grid size-full place-items-center overflow-hidden rounded-face",
            item ? "bg-paper shadow-[0_0_0_1px_var(--edge)]" : "border border-dashed border-ink/20 text-ink-3",
          )}
        >
          {item?.avatar ? (
            <img src={item.avatar} alt="" draggable={false} className="size-full object-cover" />
          ) : (
            <Icon size={13} className={item ? "text-ink" : "text-ink-3"} />
          )}
        </span>
        {item?.origin.info && <NodeBadge node={item.origin.info} size={10} />}
      </span>
      <span dir="auto" className={cn("min-w-0 flex-1 truncate", item && "font-medium")}>
        {label}
      </span>
      <ChevronRight size={13} className="shrink-0 text-ink-3" />
    </button>
  );
}

export function KindConfirm({
  subpage,
  setSubpage,
  k,
  at,
  channel,
  asked,
  remember,
  harnessName,
  harnessFace,
  initialDraft,
  initialCards,
  add,
  off,
  wake,
  setWake,
}: {
  subpage: InviteSubpage;
  setSubpage: (subpage: InviteSubpage) => void;
  k: Agent;
  at: At;
  channel: string;
  asked?: AgentChoices;
  remember: boolean;
  harnessName?: string;
  harnessFace?: ReactNode;
  initialDraft?: Draft;
  initialCards?: Selection;
  add: (draft: Draft, cards: Selection) => void;
  off: boolean;
} & Waking) {
  const lang = useLang();
  // Keep the current subpage visible through the exit animation. Reset when the panel unmounts.
  useEffect(() => () => setSubpage(""), [setSubpage]);
  const [cards, setCards] = useState<Selection>(() => initialCards ?? {});
  const templates = useChannelTemplates(channel);
  const appearances = useChannelAppearances(channel);
  const via = isFar(channel) ? channel : undefined;
  const farHost = farNode(channel);
  const modelUsesRev = useCarried<number>("modeluses") ?? 0;
  const { data: recentUses } = useQuery({ ...recentKindsQ(via, modelUsesRev, "me"), enabled: !!subpage });
  const pickedTemplate = findCard(templates, cards.template, cards.templateNode);
  const pickedAppearance = findCard(appearances, cards.appearance, cards.appearanceNode);
  const last = useRememberedModel(k, at);
  const [p, setP] = useState<Draft>(() => initialDraft ?? {});
  const preferred = initialDraft?.model || (remember && p.model !== "" ? last : "");
  const model = p.model ?? draftDefault(asked, preferred).send;
  const effort = p.effort === undefined ? pickedEffort(asked, model) : draftEffort(asked, model, p.effort);
  const pick = (next: Draft) => setP((cur) => ({ ...cur, ...(next.model !== undefined && { effort: undefined }), ...next }));
  const confirm = () => {
    if (remember && p.model !== undefined) notePickedModel(k, at, model, asked);
    add(
      { ...(model ? { model } : {}), ...(effort ? { effort } : {}), ...(p.preset ? { preset: p.preset } : {}), ...(p.attach ? { attach: p.attach } : {}) },
      cards,
    );
  };
  let subpageBody: ReactNode = null;
  if (subpage) {
    const isTpl = subpage === "template";
    const cardSource = (node?: string) => (farHost ? (node ? `${farHost}/${node}` : farHost) : (node ?? ""));
    const recentCardUsed = (item: ScopedCard<Template | Appearance>) => {
      let latest = item.used ?? 0;
      for (const u of recentUses ?? []) {
        if (u.hidden) continue;
        const id = isTpl ? u.template : u.appearance;
        const node = isTpl ? u.templateNode : u.appearanceNode;
        if (id === item.id && cardSource(node) === item.origin.source && u.used > latest) latest = u.used;
      }
      return latest;
    };
    const known = asked?.models.length ? asked.models : undefined;
    const effective = model || preferred || "";
    const v = modelView({ agent: k, models: known, efforts: asked?.efforts, pick: effective, model: effective, effort, ran: asked?.ran });
    const presets = asked?.presets?.presets ?? [];
    const activePresetId = p.preset || asked?.presets?.default || presets[0]?.id || "";
    const activePreset = presets.length > 1 ? presets.find((x) => x.id === activePresetId) : undefined;
    const presetText = activePreset ? presetName(activePreset.id, activePreset) : "";
    const modelLabel = v.name || harnessName || agentName(k);
    const effortText = v.level ? levelName(v.level) : v.levels.length ? t("effort.default") : "";
    const attachKey = pickedKey(asked?.attached, lang, p.attach ?? "", activePresetId);
    const summaryFace = harnessFace ?? <Logo agent={k} size={13} />;
    const summaryTitle = [modelLabel, presetText, effortText, attachKey?.name].filter(Boolean).join(" ");
    const summary = (
      <div
        data-invite-summary=""
        title={summaryTitle}
        className="flex shrink-0 items-center justify-between gap-2 px-2.5 pb-1 text-xs select-none"
      >
        <CardRunsLine
          lead={<span className="grid size-4 shrink-0 place-items-center">{summaryFace}</span>}
          text={modelLabel}
          more={presetText || undefined}
          mark={!effortText ? attachKey : undefined}
          className="min-w-0 font-medium text-ink-2"
        />
        {effortText && (
          <CardRunsLine
            text={effortText}
            mark={attachKey}
            className="shrink-0 whitespace-nowrap text-ink-3"
          />
        )}
      </div>
    );
    subpageBody = (
      <SingleCardChoice
        kind={subpage}
        items={isTpl ? templates : appearances}
        selected={isTpl ? cards.template : cards.appearance}
        source={isTpl ? cards.templateNode : cards.appearanceNode}
        usedAt={recentCardUsed}
        summary={summary}
        onBack={() => setSubpage("")}
        pick={(id, node) => {
          setCards(isTpl ? { ...cards, template: id, templateNode: node } : { ...cards, appearance: id, appearanceNode: node });
          setSubpage("");
        }}
      />
    );
  }
  return (
    <div className="flex max-h-[min(28rem,62dvh)] min-h-0 flex-col" data-invite-step={subpage || "model"}>
      {subpageBody ?? (
        <>
          <div className="flex min-h-0 flex-col overflow-hidden">
            <DraftModels agent={k} at={at} model={model} preferred={preferred} effort={effort} preset={p.preset} attach={p.attach ?? ""} set={pick} />
          </div>
          <div role="separator" className="mx-2.5 my-1 shrink-0 border-t border-(--edge)" />
          <div className="grid shrink-0 grid-cols-2 gap-1.5 px-1">
            <CardEntryButton kind="template" item={pickedTemplate} onClick={() => setSubpage("template")} />
            <CardEntryButton kind="appearance" item={pickedAppearance} onClick={() => setSubpage("appearance")} />
          </div>
        </>
      )}
      <AddFoot add={confirm} off={off} wake={wake} setWake={setWake} />
    </div>
  );
}
type Waking = { wake: Wake; setWake: (w: Wake) => void };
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
          <span key={wake} className="g-fade truncate">
            {wakeLabel(wake)}
          </span>
        </Menu.Item>
        <Menu.Item
          closeOnClick={false}
          disabled={off}
          onClick={add}
          className={cn(
            ITEM,
            "w-24 shrink-0 justify-center bg-ink px-3.5 text-paper data-disabled:opacity-40 data-highlighted:bg-ink/85 data-popup-open:bg-ink",
          )}
        >
          <Plus size={15} />
          <span className="truncate">{t("channel.invite")}</span>
        </Menu.Item>
      </div>
    </>
  );
}
