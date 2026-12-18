// Settings keeps the same navigation order on the wide sidebar and the
// narrow rail. Each machine is a top-level destination with its own key.
import { Dialog } from "@base-ui/react/dialog";
import { useQueryClient } from "@tanstack/react-query";
import {
  ArrowLeftRight,
  ArrowRight,
  ArrowUpRight,
  BookOpen,
  Check,
  ChevronLeft,
  ChevronRight,
  Copy,
  Cpu,
  Database,
  HardDrive,
  Inbox,
  KeyRound,
  Leaf,
  Link2,
  Monitor,
  MonitorSmartphone,
  Palette,
  PencilLine,
  Plug,
  Plus,
  RefreshCw,
  Server,
  Trash2,
  type LucideIcon,
  Users,
  VenetianMask,
  X,
} from "lucide-react";
import { createContext, Fragment, useContext, useEffect, useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import { WinKeys } from "./appkey";
import { AppDownloadPage, AppLocalServerField, AppServerDetail, AppSettingsPage, AppVisualFields } from "./appsettings";
import { accessQ, HostRoster, isPersonLogin, linkAccessQ, MachineRoster, TIER_KEY } from "./machineroster";
import { ask, onAppSettingsOpen, previewLook, takeAppSettingsTarget, tellFrame, tellRailTint, tellTint, useApp } from "./irapp";
import { setFrame, useFrame } from "./frame";
import { install, useInstall } from "./install";
import { api, write } from "./api/client";
import type { Agent, AgentQuota, App, Computer, ExecAgent, Joined, Login, MachineGrant, MachineMember, Need, PendingInvite, SecretInfo, ServerLink } from "./api/types.gen";
import { AddComputer, ComputerFolders, joinCodeAhead, clock, ofWeb, PasskeyList, passkeysQ, Rename, usePasskeys, revoke, systems, useFacePick, useGrant } from "./apps";
import { MainKey, SecondKey } from "./card";
import { ConfirmCard } from "./confirms";
import { useAgentAbout, useOffers } from "./offers";
import { deleteSecret, SecretsPane, secretLine, useMasterOf } from "./credentials";
import { adminBash, canUseAll, isComputer, isMaster, manages as managesApps, NO_ME, secretsQ, useAgents, useApps, useHostAccess, useMe, useSettings, useUpdate } from "./data";
import { modeName } from "./modes";
import { Pills } from "./pills";
import { setTint, type Tint, useTint } from "./tint";
import { setRailTint, useRailTint } from "./railtint";
import { ColorDots } from "./colors";
import { mayShell } from "./tty/open";
import { TermRows } from "./tty/rows";
import { AuthenticatorFold, AuthenticatorState, DevicesCount, DevicesFold, devicesQ } from "./devices";
import { AddItemRow, Disc, ItemRow, Seen } from "./itemrow";
import { BetaSwitch, SyncSwitch, SignOut, UpdateItem } from "./system";
import { GitHubFold, GitHubWho, githubQ } from "./github";
import { ConceptHint, GuidePage, GuideTopicPage } from "./guide";
import type { GuideTopicId } from "./guidetopics";
import { t, useLang } from "./i18n";
import { PublicAccessView, publicQ, seesPublic, usePublic } from "./publicaccess";
import { Block, Field, KEY, PartLabel, SureFoot, Unfold } from "./rows";
import { ProgramRow, programNewer, programSource, usePrograms } from "./programrow";
import type { Program } from "./programs";
import { planName, useQuota } from "./quota";
import { StorageRows, storageQ } from "./storage";
import { BotSettings, botWorkAhead } from "./botwork";
import { ahead, useAhead } from "./prefetch";
import { openHome, type SettingsTab } from "./route";
import { rolePeers, rolesBoardAhead, useRoles } from "./roles";
import { onRolesOpen, roleShown, showRole } from "./rolesopen";
import { RoleBoard } from "./roleboard";
import { secretNow, showSecret, useSecret } from "./secrets";
import { SecretHere } from "./secret";
import { useConfirms } from "./store";
import { errText, nameError, toast } from "./toast";
import { AGENTS, agentName, ago, Avatar, AvatarKey, cn, CopyKey, FaceChangeOver, fine, IconKey, Logo, PeerFace, PHONE, ServerFace, SureKey, Switch, Tip, useLongPress, useMedia, useSure } from "./ui";
import { useQuery } from "./api/query";
import { AccessFields, AccessPopover, BindPicker, type BindTo, canEditAccess, grantOfTier, LinkGroupPicker, LinkGroupStrip, LoginAccess, tierLabel, useShownGroups } from "./guest";
import { actorsQ, PeerActors } from "./actors";
import { ActorMembers, FoldCard, KindChip, LinkMembers, LocalMembers, rowOf, Summary } from "./members";
import { ComputerFace } from "./machines";
import { CacheTotal } from "./device/total";
import { CacheRows } from "./device/page";
import { ahead as cacheAhead } from "./device/state";
import { DeviceKey } from "./profile";
import { LangSwitch, ThemeSwitch, type ThemePref } from "./me";
import { FaceShapeRows, SizeRows } from "./looks";
import { FlavorSettings } from "./flavor-settings";
import { setQuickQuote, useQuickQuote } from "./quickquote";
import { setCUScreenAuto, useCUScreenAuto } from "./chat/channel/custream";
import { sidebarMode, type SidebarMode } from "./sidebarmode";
import { oldText } from "./nodebadge";
import { waveTint } from "./wavehue";
import { orderByLink, placeLink, saveLinkOrder } from "./linkorder";
import { useMoves } from "./motion";
import { dropTarget, endDrag, listDrop, startDrag, touchDrag, useDragged, useOver, type Edge, type Over } from "./reorder";
import { loginID, personPattern, useBinds } from "./who";

/** Where a secret made here (an invite's link) shows. */
const HERE = "manage";

/** The pages of the list (kumo, 2026-12-08: Apple's Settings' order and levels, our own parts):
 *  you; 外观, 风味装饰, 缓存, 安装为应用 (kumo, 2026-12-08: nothing described as "this browser"); for one who manages, Iridium, 请求, 轻量 Bash 连接, 凭据; then 成员, Bot, Link.
 *  What a page lists, opened, is a page of its own: "l:" a login, "i:" an invite, "p:" an app,
 *  "k:" a Link out to another Iridium, "c:" a computer, or a form making one (NEW_*). */
const NEW_INVITE = "new:invite";
const NEW_COMPUTER = "new:computer";
const NEW_APP = "new:app";
const NEW_LINK = "new:link";

// The rail can open a specific server’s grants in App Settings.
function desktopPath(intent: ReturnType<typeof takeAppSettingsTarget>): string[] | null {
  if (intent?.tab === "app") return intent.server ? ["app", "d:" + encodeURIComponent(intent.server)] : ["app"];
  return null;
}
/** Two halves from this width of the window on: the list a sidebar at the left, the page chosen at
 *  the right (macOS); narrower, the list alone, a page pushed over it (iOS). */
const WIDE = 640;

function useWide() {
  const phone = useMedia(PHONE);
  const [el, setEl] = useState<HTMLDivElement | null>(null);
  const [measured, setMeasured] = useState<boolean | undefined>(undefined);
  useLayoutEffect(() => {
    if (!el) return;
    const read = () => setMeasured(el.clientWidth > 0 ? el.clientWidth >= WIDE : undefined);
    read();
    const ro = new ResizeObserver(read);
    ro.observe(el);
    return () => ro.disconnect();
  }, [el]);
  return [setEl, measured ?? !phone] as const;
}

/** How a page opens another (a list's item, a form) and goes back: its back key in its head (Head);
 *  none on a page the desktop sidebar shows at its first level. */
const Nav = createContext<{ open: (x: string) => void; jump?: (x: string) => void; guide?: (topic?: GuideTopicId) => void; back?: () => void; close?: () => void; compact?: boolean; appDrag?: boolean }>({ open: () => {} });

/** tab: the page the route asks for (none: 你 on desktop, overview list on mobile). fullPage:
 *  mounted directly in the desktop app shell (sidebar + paper pane). On mobile, Settings lives
 *  inside the shared bottom FileWindow and flips between the overview list and subpages in place
 *  while the conversation stays live behind it. */
export function SettingsWindow({
  tab,
  theme,
  setTheme,
  onClose,
  fullPage = false,
}: {
  tab?: SettingsTab;
  theme: ThemePref;
  setTheme: (v: ThemePref) => void;
  onClose?: () => void;
  fullPage?: boolean;
}) {
  useLang();
  const [root, wide] = useWide();
  const q = useApps();
  const data = q.data;
  const me = useMe().data;
  const appState = useApp();
  const manages = managesApps(me);
  const bash = adminBash(me);
  const needs = useConfirms();
  const update = useUpdate().data;
  const all = useComputers();
  // A guest's: its own (kumo, 2026-12-02: a guest has computers of its own too) and those shared
  // with it.
  const computers = all.filter((a) => (a.host ? manages || bash : manages || (!!me?.login && (a.owner?.id === me.login || !!a.users?.includes(me.login)))));
  const ownedBy = (id: string) => computers.filter((a) => !a.host && a.owner?.id === id);
  // One's own login (你); the others' are among the members, one who manages.
  const own = (data?.logins ?? []).find((l) => ofWeb(l) && l.id === me?.login);
  const logins = manages ? (data?.logins ?? []).filter(ofWeb) : [];
  // The Links out to other Iridiums (docs/link.md): each a row of its own; the other Iridium as
  // an app here is that row, not one more.
  const qc = useQueryClient();
  const links = manages ? (data?.links ?? []) : [];
  const allApps = data?.apps ?? [];
  // Incoming Iridium peers not already paired with an outgoing Link on this node.
  const incomingPeers = allApps.filter((a) => a.type === "iridium" && !links.some((l) => l.app === a.id) && (a.received || manages || (bash && a.linkGrant === undefined)));
  const apps = manages || bash ? allApps.filter((a) => !isComputer(a) && !a.web && !a.host && a.type !== "iridium") : [];
  const invites = manages ? (data?.invites ?? []) : [];
  const appLogins = (id: string) => (data?.logins ?? []).filter((l) => l.app === id);
  // 凭据: every login of this node in person (its own and those shared with it; docs/access.md).
  const seesSecrets = bash || !!me?.web;
  const secrets = useQuery({ ...secretsQ, enabled: seesSecrets }).data?.secrets;
  const roles = useRoles();
  const kinds = useAgents().data ?? [];
  const held = useSecret()?.at === NEED_HERE;
  const installHow = useInstall();

  const hasAll = canUseAll(me);
  const seesRoles = hasAll || (me?.guilds?.length ?? 0) > 0;
  const linkOrder = useSettings().data?.linkOrder;
  const rolePeerList = seesRoles ? orderByLink(rolePeers(allApps), linkOrder, (p) => p.id) : [];
  const pairedLinks = orderByLink(
    links.filter((l) => !l.pairing && !!l.app),
    linkOrder,
    (l) => l.app || l.id,
  );
  const hasLocalDesktopServer = !!(appState && (appState.hasLocal || appState.servers.some((s) => s.local)));
  const seesIr = manages || bash || hasLocalDesktopServer;
  const seesMembersGroup = manages || bash;
  const firstHarnessKey = (kinds.find((x) => !x.missing) ?? kinds[0]) ? "h:" + (kinds.find((x) => !x.missing) ?? kinds[0])!.agent : "";

  const tops: string[] = ["me", "looks", "fun", "cache", "guide", "app"];
  if (seesIr) tops.push("ir");
  if (bash) tops.push("storage");
  if (seesRoles) {
    tops.push("r:local", ...rolePeerList.map((p) => "r:" + p.id));
  }
  if (bash) tops.push(...kinds.map((x) => "h:" + x.agent));
  if (manages) {
    tops.push("m:local", ...pairedLinks.map((l) => "m:" + l.id));
  }
  if (bash || manages) {
    tops.push("m:bot");
    if (needs.length || held) tops.push("requests");
  }
  if (seesSecrets) tops.push("secrets");
  if (me) tops.push("computers");

  // Merge outgoing and incoming Links for the same peer node into a single entry showing the peer's
  // circular PeerFace avatar, name, and a bottom-right corner badge for one-way links.
  const linkDir = (l?: ServerLink, p?: App): { dir: LinkDir; tip?: string } => {
    const name = p?.name || l?.name || "";
    const outOn = !!l && !l.pairing && l.on !== false;
    const inOn = !!p?.received?.on || (!l && !!p && p.received === undefined);
    if (outOn && inOn) return { dir: "both", tip: t("link.dirBoth", { name }) };
    if (outOn) return { dir: "out", tip: t("link.dirOut", { name }) };
    if (inOn) return { dir: "in", tip: t("link.dirIn", { name }) };
    return { dir: "none" };
  };
  const rawLinkRows: { key: string; peerId: string; name: string; avatar?: string; online?: boolean; dir: LinkDir; tip?: string; prefetch?: () => void }[] = [];
  for (const l of links) {
    const p = peerOf(l, allApps);
    const { dir, tip } = linkDir(l, p);
    rawLinkRows.push({
      key: "k:" + l.id,
      peerId: p?.id || l.app || l.id,
      name: p?.name || l.name,
      avatar: p?.avatar,
      online: l.on !== false && (!!l.connected || !!p?.online),
      dir,
      tip,
      prefetch:
        (l.app && !l.pairing) || (p && p.online && manages)
          ? () => {
              if (l.app && !l.pairing) void qc.prefetchQuery(linkAccessQ(l.id));
              if (p && p.online && manages) void qc.prefetchQuery(actorsQ(p.id));
            }
          : undefined,
    });
  }
  for (const a of incomingPeers) {
    const { dir, tip } = linkDir(undefined, a);
    rawLinkRows.push({
      key: "p:" + a.id,
      peerId: a.id,
      name: a.name,
      avatar: a.avatar,
      online: !!a.online,
      dir,
      tip,
      prefetch: a.online && manages ? () => void qc.prefetchQuery(actorsQ(a.id)) : undefined,
    });
  }
  const linkRows = orderByLink(rawLinkRows, linkOrder, (r) => r.peerId);
  const linkListRef = useRef<HTMLDivElement>(null);
  const linkMoves = useMoves(linkListRef);
  const linkRowOrder = linkRows.map((r) => r.peerId).join(",");
  const canReorderLinks = bash && linkRows.length > 1;
  const reorderLink = (fromId: string, toId: string, edge: Edge) => {
    if (!canReorderLinks || fromId === toId) return;
    const shown = linkRows.map((r) => r.peerId);
    const next = placeLink(linkOrder ?? [], shown, fromId, toId, edge);
    linkMoves(next.join(","));
    void saveLinkOrder(qc, next);
  };
  linkMoves(linkRowOrder);

  tops.push(...linkRows.map((m) => m.key));
  if (bash) tops.push(NEW_LINK);
  const resolveTarget = (x: string): string => {
    if (x === "roles") return seesRoles ? "r:local" : "";
    if (x === "members") return manages ? "m:local" : bash ? "m:bot" : "";
    if (x === "apps") return bash || manages ? "m:bot" : "";
    if (x === "agents") return bash && firstHarnessKey ? firstHarnessKey : "";
    if (x === "machines" || x === "computers") return me ? "computers" : "me";
    if (x === "links") return linkRows[0]?.key ?? (bash ? NEW_LINK : "");
    return x;
  };
  const pathOf = (x?: SettingsTab): string[] => {
    if (!x) return [];
    const r = resolveTarget(x);
    return r && tops.includes(r) ? [r] : [];
  };
  const [path, setPath] = useState<string[] | null>(() => desktopPath(takeAppSettingsTarget()));
  const [was, setWas] = useState(tab);
  if (tab !== was) (setWas(tab), setPath(null));
  const [fold, setFold] = useState<{ harness: boolean; roles: boolean; members: boolean; link: boolean; looks: boolean }>({
    harness: tab === "agents",
    roles: tab === "roles",
    members: true,
    link: true,
    looks: true,
  });
  const toggleFold = (g: keyof typeof fold) => setFold((f) => ({ ...f, [g]: !f[g] }));
  const ensureFoldFor = (x: string) => {
    if (x.startsWith("h:")) setFold((f) => (f.harness ? f : { ...f, harness: true }));
    else if (x.startsWith("r:")) setFold((f) => (f.roles ? f : { ...f, roles: true }));
    else if (x.startsWith("m:")) setFold((f) => (f.members ? f : { ...f, members: true }));
    else if (x.startsWith("k:") || x.startsWith("p:") || x === NEW_LINK) setFold((f) => (f.link ? f : { ...f, link: true }));
    else if (x === "looks" || x === "fun") setFold((f) => (f.looks ? f : { ...f, looks: true }));
  };
  useEffect(
    () =>
      onAppSettingsOpen((intent) => {
        // Consume the pending target so a remount does not replay it.
        takeAppSettingsTarget();
        setBack(false);
        const target = desktopPath(intent);
        if (target) {
          ensureFoldFor(target[0] ?? "");
          setPath(target);
        } else if (intent.tab) {
          const r = resolveTarget(intent.tab);
          if (r) {
            ensureFoldFor(r);
            setPath([r]);
          }
        }
        setWas(intent.tab as SettingsTab);
      }),
    [],
  );
  useEffect(
    () =>
      onRolesOpen(() => {
        setBack(false);
        setFold((f) => (f.roles ? f : { ...f, roles: true }));
        setPath(["r:local"]);
      }),
    [],
  );
  const asked = path ?? pathOf(tab);
  // Desktop shows a default page beside the sidebar; mobile starts at the overview list inside
  // the bottom panel and pushes/flips into the selected page in place.
  const at = wide ? (asked.length ? asked : ["me"]) : asked;
  const cur = at[at.length - 1] ?? "";
  const lit = at[0] ?? "";
  const [k, id] = /^[a-z]:/.test(cur) ? [cur.slice(0, 1), cur.slice(2)] : [cur, ""];
  const login = k === "l" ? logins.find((l) => l.id === id) : undefined;
  const invite = k === "i" ? invites.find((i) => i.id === id) : undefined;
  const app = k === "p" ? data?.apps?.find((a) => a.id === id) : undefined;
  const link = k === "k" ? links.find((l) => l.id === id) : undefined;
  const computer = k === "c" ? computers.find((a) => a.id === id) : undefined;
  const secret = k === "s" ? secrets?.find((x) => x.name === id) : undefined;
  const guideTopic = k === "g" ? id : "";
  const desktopServer = k === "d" && appState ? appState.servers.find((s) => s.url === decodeURIComponent(id)) : undefined;
  const harnessKind = k === "h" ? kinds.find((x) => x.agent === id) : undefined;
  const roleNode = k === "r" ? (id === "local" ? "local" : rolePeerList.find((p) => p.id === id)) : undefined;
  const memberScope =
    k === "m"
      ? id === "local"
        ? manages
          ? "local"
          : undefined
        : id === "bot"
          ? bash || manages
            ? "bot"
            : undefined
          : manages
            ? pairedLinks.find((l) => l.id === id)
            : undefined
      : undefined;
  // A credential's page stays while the credentials are still being read.
  if (
    path?.length &&
    id &&
    data &&
    !login &&
    !invite &&
    !app &&
    !link &&
    !computer &&
    !desktopServer &&
    !secret &&
    !guideTopic &&
    !harnessKind &&
    !roleNode &&
    !memberScope &&
    !(k === "s" && !secrets) &&
    !(k === "h" && !kinds.length)
  ) {
    if (path.length > 1) {
      setPath(path.slice(0, -1));
    } else if (!wide) {
      setPath([]);
    } else {
      // Never fall back to "me" after deleting a top-level Link (avoids landing on SignOut).
      const nextLink = linkRows.find((r) => r.key !== NEW_LINK && r.key !== cur)?.key;
      const fallback = k === "k" || k === "p" ? (nextLink ?? "looks") : k === "m" ? (manages ? "m:local" : "looks") : "looks";
      setPath([fallback]);
    }
  } else if (path?.length && me && !tops.includes(path[0])) setPath([]);

  const [back, setBack] = useState(false);
  const pick = (raw: string) => {
    const x = resolveTarget(raw);
    if (!x) return;
    if (x.startsWith("r:") || cur.startsWith("r:")) showRole("");
    ensureFoldFor(x);
    setBack(false);
    setPath([x]);
  };
  const open = (x: string) => (setBack(false), setPath([...at, x]));
  const made = (x?: string) => (setBack(false), setPath(x ? [...at.slice(0, -1), x] : at.slice(0, -1)));
  const goBack = () => (setBack(true), setPath(at.slice(0, -1)));
  const installedKinds = kinds.filter((x) => !x.missing);
  const remoteComputers = computers.filter((a) => !a.host);
  const n = (v: number) => (v ? String(v) : undefined);

  const row = (
    x: string,
    iconEl: ReactNode,
    label: string,
    end?: ReactNode,
    more?: () => void,
    opts?: { child?: boolean; faint?: boolean },
  ) => {
    const selected = lit === x;
    return (
      <NavRow
        key={x}
        flip={`settings:${x}`}
        icon={iconEl}
        label={label}
        aria={label}
        child={opts?.child}
        faint={opts?.faint}
        end={
          end && (
            <span className="flex shrink-0 items-center gap-1 pr-0.5 text-xs text-ink-3 tabular-nums">
              {end}
            </span>
          )
        }
        selected={selected}
        onClick={() => pick(x)}
        extra={more ? ahead(more) : undefined}
      />
    );
  };

  /** Pure expand/collapse group row aligned with main sidebar groups (kumo #772: no mixed "view all" page). */
  const foldRow = (
    key: keyof typeof fold,
    iconEl: ReactNode,
    label: string,
    hasActiveChild: boolean,
    opts?: { end?: ReactNode; extraBtn?: ReactNode; more?: () => void },
  ) => {
    const open = fold[key];
    return (
      <NavRow
        flip={`settings:group:${key}`}
        icon={iconEl}
        label={label}
        aria={label}
        selected={!open && hasActiveChild}
        expanded={open}
        onClick={() => toggleFold(key)}
        extraBtn={opts?.extraBtn}
        end={
          opts?.end && (
            <span className="flex shrink-0 items-center gap-1 pr-0.5 text-xs text-ink-3 tabular-nums">
              {opts.end}
            </span>
          )
        }
        extra={opts?.more ? ahead(opts.more) : undefined}
      />
    );
  };

  const icon = (I: LucideIcon, active: boolean, size = 16) => (
    <I size={size} strokeWidth={1.75} className={cn("shrink-0 transition-colors", active ? "g-tint-accent" : "text-ink-2 group-hover:text-ink")} />
  );

  const showLinks = linkRows.length > 0 || bash;
  const hasFooterMe = wide && fullPage && !!onClose && !appState;
  const hasHeaderGuide = (wide && fullPage) || !wide;
  const hasWorkGroup = bash || seesRoles;
  const hasCollabGroup = seesMembersGroup || showLinks || !!me;
  const hasNodeGroup = seesIr || seesSecrets || bash;
  const ownName = data?.ownName;

  // Shared navigation tree: 4 balanced groups (工作台, 协作与互联, 节点, 本设备) aligned with
  // the main sidebar's Group (15px) -> Channel (14px, 18px indent) hierarchy; expandable rows
  // only fold/unfold their focused child pages (kumo #747, #749, #769, #772).
  const list = (
    <div className="flex flex-col pb-4">
      {(!hasFooterMe || needs.length > 0 || held) && (
        <Group first>
          {!hasFooterMe && (
            <button
              type="button"
              role="treeitem"
              data-flip="settings:me"
              aria-selected={lit === "me"}
              aria-label={me?.name || t("nav.me")}
              onClick={() => pick("me")}
              className={cn(
                "group relative mb-0.5 flex h-9.5 w-full cursor-default items-center gap-2 rounded-md px-2 text-left transition-colors select-none pointer-coarse:h-11",
                lit === "me" ? "g-picked-row [--row-bg:var(--picked)]" : "hover:g-picked-row hover:[--row-bg:var(--picked)]",
              )}
            >
              <Avatar src={me?.avatar} name={me?.name ?? ""} size={24} pattern={me?.id} />
              <span className="min-w-0 flex-1 truncate text-md leading-5 font-medium text-ink">{me?.name}</span>
            </button>
          )}
          {(needs.length > 0 || held) &&
            row(
              "requests",
              icon(Inbox, lit === "requests"),
              t("manage.requests"),
              needs.length > 0 && <span className="grid h-4 min-w-4 place-items-center rounded-full bg-need px-1 text-[10.5px] font-medium text-on-ink">{needs.length}</span>,
            )}
        </Group>
      )}
      {hasWorkGroup && (
        <Group first={hasFooterMe && needs.length === 0 && !held} title={t("settings.group.work")}>
          {bash && (
            <div role="group" aria-label="Harness">
              {foldRow("harness", icon(Cpu, !fold.harness && lit.startsWith("h:")), "Harness", lit.startsWith("h:"), {
                end: n(installedKinds.length),
              })}
              <NavFold open={fold.harness}>
                {kinds.map((x) =>
                  row(
                    `h:${x.agent}`,
                    <span className={cn("grid place-items-center", x.missing && "opacity-50 grayscale")}>
                      <Logo agent={x.agent} size={15} />
                    </span>,
                    agentName(x.agent),
                    x.missing ? t("home.notInstalled") : undefined,
                    undefined,
                    { child: true, faint: !!x.missing },
                  ),
                )}
              </NavFold>
            </div>
          )}
          {seesRoles && (
            <div role="group" aria-label={t("settings.roles")}>
              {foldRow("roles", icon(VenetianMask, !fold.roles && lit.startsWith("r:")), t("settings.roles"), lit.startsWith("r:"), {
                end: n(roles.length),
                more: rolesBoardAhead,
              })}
              <NavFold open={fold.roles}>
                {row("r:local", <ServerFace size={16} />, ownName || t("settings.local"), n(roles.length), rolesBoardAhead, { child: true })}
                {rolePeerList.map((p) =>
                  row(
                    `r:${p.id}`,
                    <span className={cn("inline-flex shrink-0 rounded-full transition-[opacity,filter] duration-(--dur-2)", !p.online && "opacity-50 grayscale")}>
                      <PeerFace src={p.avatar} id={p.id} name={p.name} size={16} />
                    </span>,
                    p.name,
                    !p.linkGrant?.admin ? <span className="g-tag rounded-sm px-1 text-[10.5px] text-ink-3">{t("role.readOnly")}</span> : undefined,
                    rolesBoardAhead,
                    { child: true, faint: !p.online },
                  ),
                )}
              </NavFold>
            </div>
          )}
        </Group>
      )}
      {hasCollabGroup && (
        <Group title={t("settings.group.collab")}>
          {seesMembersGroup && (
            <div role="group" aria-label={t("settings.membersAndBots")}>
              {foldRow("members", icon(Users, !fold.members && lit.startsWith("m:")), t("settings.membersAndBots"), lit.startsWith("m:"), {
                more: () => {
                  links.forEach((l) => l.app && !l.pairing && void qc.prefetchQuery(linkAccessQ(l.id)));
                  if (manages) void qc.prefetchQuery(accessQ("host"));
                  if (adminBash(me)) botWorkAhead(me!.id);
                  if (manages) void qc.prefetchQuery(actorsQ());
                },
              })}
              <NavFold open={fold.members}>
                {manages && row("m:local", <ServerFace size={16} />, t("settings.local"), n(logins.length), () => void qc.prefetchQuery(accessQ("host")), { child: true })}
                {row(
                  "m:bot",
                  icon(Plug, lit === "m:bot", 14),
                  t("settings.botAndScripts"),
                  n(apps.length),
                  () => {
                    if (adminBash(me)) botWorkAhead(me!.id);
                    if (manages) void Promise.all([qc.prefetchQuery(actorsQ()), qc.prefetchQuery(accessQ("host"))]);
                  },
                  { child: true },
                )}
                {manages &&
                  pairedLinks.map((l) => {
                    const p = peerOf(l, allApps);
                    const name = p?.name || l.name;
                    const on = l.on !== false && (!!l.connected || !!p?.online);
                    return row(
                      `m:${l.id}`,
                      <span className={cn("inline-flex shrink-0 rounded-full transition-[opacity,filter] duration-(--dur-2)", !on && "opacity-50 grayscale")}>
                        <PeerFace src={p?.avatar} id={p?.id || l.app || l.id} name={name} size={16} />
                      </span>,
                      name,
                      on ? <span className="size-1.5 rounded-full bg-run" aria-hidden /> : undefined,
                      () => void qc.prefetchQuery(linkAccessQ(l.id)),
                      { child: true, faint: !on },
                    );
                  })}
              </NavFold>
            </div>
          )}
          {showLinks && (
            <section aria-label="Link">
              {foldRow("link", icon(Link2, !fold.link && (lit.startsWith("k:") || lit.startsWith("p:") || lit === NEW_LINK)), "Link", lit.startsWith("k:") || lit.startsWith("p:") || lit === NEW_LINK, {
                end: n(linkRows.length),
                extraBtn: (
                  <span className="flex items-center gap-0.5" onClick={(e) => e.stopPropagation()}>
                    {bash && (
                      <Tip label={t("link.add")}>
                        <button
                          type="button"
                          aria-label={t("link.add")}
                          onClick={() => pick(NEW_LINK)}
                          className={cn(
                            "g-press grid size-5.5 place-items-center rounded-md transition-colors hover:g-picked-in",
                            lit === NEW_LINK ? "g-picked-in g-tint-accent" : "text-ink-3 hover:text-ink",
                          )}
                        >
                          <Plus size={13} strokeWidth={2} />
                        </button>
                      </Tip>
                    )}
                    <ConceptHint compact title={t("concept.linkAsk")} body={t("concept.linkDesc")} onOpenGuide={() => openGuideTopic("link")} />
                  </span>
                ),
              })}
              <NavFold open={fold.link}>
                <div ref={linkListRef} className="relative flex flex-col" {...(canReorderLinks ? listDrop() : undefined)}>
                  {canReorderLinks && <LinkDropLine list={linkListRef} />}
                  {linkRows.map((m) => (
                    <DraggableLinkRow
                      key={m.key}
                      rowKey={m.key}
                      peerId={m.peerId}
                      name={m.name}
                      selected={lit === m.key}
                      faint={!m.online || m.dir === "none"}
                      movable={canReorderLinks}
                      icon={
                        m.tip ? (
                          <Tip label={m.tip}>
                            <span className="inline-flex shrink-0" aria-label={m.tip}>
                              <LinkPeerIcon id={m.peerId} avatar={m.avatar} name={m.name} dir={m.dir} online={!!m.online} selected={lit === m.key} />
                            </span>
                          </Tip>
                        ) : (
                          <LinkPeerIcon id={m.peerId} avatar={m.avatar} name={m.name} dir={m.dir} online={!!m.online} selected={lit === m.key} />
                        )
                      }
                      end={m.online ? <span className="size-1.5 rounded-full bg-run" aria-hidden /> : undefined}
                      prefetch={m.prefetch}
                      onSelect={() => pick(m.key)}
                      onReorder={reorderLink}
                    />
                  ))}
                </div>
              </NavFold>
            </section>
          )}
          {me && row("computers", icon(Monitor, lit === "computers"), t("manage.computers"), n(remoteComputers.length), joinCodeAhead)}
        </Group>
      )}
      {hasNodeGroup && (
        <Group title={t("settings.group.node")}>
          {seesIr &&
            row(
              "ir",
              <ServerFace size={16} />,
              ownName || "Iridium",
              bash && update?.available ? <span className="size-1.5 rounded-full bg-err" aria-label={t("settings.updateReady")} /> : undefined,
              seesPublic(me) ? () => void qc.prefetchQuery(publicQ) : undefined,
            )}
          {seesSecrets && row("secrets", icon(KeyRound, lit === "secrets"), t("manage.secrets"), n(secrets?.length ?? 0))}
          {bash && row("storage", icon(Database, lit === "storage"), t("settings.serverStorage"), undefined, () => void qc.prefetchQuery(storageQ))}
        </Group>
      )}
      <Group title={t("settings.group.device")}>
        <div role="group" aria-label={t("settings.looksAndFlavor")}>
          {foldRow("looks", icon(Palette, !fold.looks && (lit === "looks" || lit === "fun")), t("settings.looksAndFlavor"), lit === "looks" || lit === "fun")}
          <NavFold open={fold.looks}>
            {row("looks", icon(Palette, lit === "looks", 14), t("settings.looks"), undefined, undefined, { child: true })}
            {row("fun", icon(Leaf, lit === "fun", 14), t("me.fun"), undefined, undefined, { child: true })}
          </NavFold>
        </div>
        {row(
          "app",
          icon(MonitorSmartphone, lit === "app"),
          t("app.settings"),
          appState?.update ? <span className="size-1.5 rounded-full bg-err" aria-label={t("settings.updateReady")} /> : undefined,
        )}
        {row("cache", icon(HardDrive, lit === "cache"), t("settings.localCache"), <CacheTotal />, cacheAhead)}
      </Group>
      {!hasHeaderGuide && <Group>{row("guide", icon(BookOpen, lit === "guide"), t("guide.title"))}</Group>}
    </div>
  );

  const guideAccess = {
    me: !!me,
    ir: seesIr,
    roles: seesRoles,
    computers: !!me,
    createLink: bash,
    secrets: seesSecrets,
    members: manages,
    storage: bash,
  };
  const openGuideTopic = (id: GuideTopicId) => {
    setBack(false);
    setPath(["guide", "g:" + id]);
  };

  const page =
    cur === "me" ? (
      <MeDetail own={own} />
    ) : cur === "computers" ? (
      <ComputersPage own={own ? ownedBy(own.id) : []} shared={computers.filter((a) => !a.host && a.owner?.id !== own?.id)} canAdd={!!own} />
    ) : cur === "guide" ? (
      <GuidePage Head={Head} onOpen={open} onJump={pick} access={guideAccess} />
    ) : cur === "looks" ? (
      <LooksPage theme={theme} setTheme={setTheme} />
    ) : cur === "fun" ? (
      <FlavorSettings Head={Head} />
    ) : cur === "cache" ? (
      <CachePage />
    ) : cur === "storage" ? (
      <ServerStoragePage />
    ) : cur === "app" ? (
      appState ? (
        <AppSettingsPage app={appState} openServer={(url) => open("d:" + encodeURIComponent(url))} Head={Head} Block={Block} />
      ) : (
        <AppDownloadPage Head={Head} Block={Block} pwa={installHow ? <Block><InstallField /></Block> : undefined} />
      )
    ) : cur === "ir" ? (
      <IrPage host={computers.find((a) => a.host)} />
    ) : harnessKind ? (
      <HarnessPage key={harnessKind.agent} kind={harnessKind} computers={all} />
    ) : roleNode ? (
      <RolesNodePage key={roleNode === "local" ? "local" : roleNode.id} peer={roleNode === "local" ? undefined : roleNode} ownName={ownName} links={links} />
    ) : cur === "requests" ? (
      <RequestsList needs={needs} />
    ) : cur === "secrets" ? (
      <SecretsList />
    ) : memberScope === "local" ? (
      <LocalMembersPage logins={logins} invites={invites} invite={!!me?.public} links={links} apps={allApps} appLogins={appLogins} />
    ) : memberScope === "bot" ? (
      <AppsList apps={apps} />
    ) : memberScope ? (
      <LinkMembersPage key={memberScope.id} l={memberScope} peer={peerOf(memberScope, allApps)} peerLogins={memberScope.app ? appLogins(memberScope.app) : []} />
    ) : cur === NEW_APP ? (
      <NewApp done={(x) => made(x || undefined)} />
    ) : cur === NEW_LINK ? (
      <NewLinkPage done={made} />
    ) : cur === NEW_INVITE ? (
      <NewInvite done={(x) => made(x ? `i:${x}` : undefined)} />
    ) : cur === NEW_COMPUTER ? (
      <AddComputerPage />
    ) : login ? (
      <LoginDetail key={login.id} l={login} computers={ownedBy(login.id)} add={login.id === me?.login} />
    ) : invite ? (
      <InviteDetail key={invite.id} i={invite} gone={() => made()} />
    ) : app ? (
      app.type === "iridium" ? (
        <LinkDetail key={"p:" + app.id} peer={app} peerLogins={appLogins(app.id)} />
      ) : (
        <AppDetail key={app.id} a={app} logins={appLogins(app.id)} />
      )
    ) : link ? (
      <LinkDetail key={link.id} l={link} peer={peerOf(link, data?.apps)} peerLogins={link.app ? appLogins(link.app) : []} />
    ) : computer ? (
      <ComputerDetail key={computer.id} a={computer} />
    ) : secret ? (
      <SecretDetail key={secret.name} s={secret} />
    ) : guideTopic ? (
      <GuideTopicPage key={guideTopic} id={guideTopic} Head={Head} onTopic={openGuideTopic} onJump={pick} access={guideAccess} />
    ) : desktopServer && appState ? (
      <AppServerDetail key={desktopServer.url} app={appState} s={desktopServer} gone={() => made()} Head={Head} Block={Block} />
    ) : null;

  useEffect(() => void (cur !== "requests" && secretNow()?.at === NEED_HERE && showSecret(null)), [cur]);
  useEffect(() => void (k !== "r" && roleShown() && showRole("")), [k]);
  useEffect(() => () => void (secretNow()?.at === NEED_HERE && showSecret(null)), []);

  const canBack = wide ? at.length > 1 : at.length > 0;
  const appHead = !!(wide && fullPage && appState?.os);
  const nav = {
    open,
    jump: pick,
    guide: (topic?: GuideTopicId) => (topic ? openGuideTopic(topic) : pick("guide")),
    back: canBack ? goBack : undefined,
    compact: !wide,
    appDrag: appHead,
  };
  const fullBleed = k === "r";
  const fullHeight = fullBleed;
  const pane = (
    <div key={at.join(" ")} className={cn("flex min-h-0 flex-1 flex-col", (at.length > (wide ? 1 : 0) || back) && "g-slide")} data-dir={back ? "back" : undefined}>
      <Nav.Provider value={nav}>
        <div
          className={cn(
            "no-bar flex min-h-0 flex-1 flex-col",
            fullHeight ? "overflow-hidden" : "overflow-y-auto",
            !fullBleed && (wide ? (fullHeight ? "px-6 pb-4" : "px-6 pb-10") : fullHeight ? "px-4 pb-2" : "px-4 pb-6"),
          )}
        >
          <div className={cn("flex w-full flex-1 flex-col", fullHeight && "min-h-0", fullBleed && "@container")}>{page}</div>
        </div>
      </Nav.Provider>
    </div>
  );
  // min-w-0: the full page is a flex row's item (app.tsx's settings-backdrop); without it a page's
  // widest unbreakable line (a Link's address, a row of group chips) set the whole window's width
  // and cut its right side off.
  return (
    <div ref={root} className="settings-scope relative flex min-h-0 min-w-0 flex-1 flex-col bg-paper">
      {fullPage ? <h1 className="sr-only">{t("nav.me")}</h1> : <Dialog.Title className="sr-only">{t("nav.me")}</Dialog.Title>}
      {wide ? (
        fullPage ? (
          <div ref={waveTint} data-tint-surface="" data-settings-desktop="" className="flex min-h-0 flex-1 bg-paper">
            <aside className="relative flex w-[max(220px,var(--sidebar-w,292px))] shrink-0 flex-col border-r border-rail-edge bg-rail select-none [--row-bg:var(--rail)]">
              <div data-app-drag className="flex h-12 shrink-0 items-center gap-1.5 px-2.5">
                {onClose && (
                  <IconKey label={t("nav.back")} onClick={onClose} className="size-8 shrink-0">
                    <ChevronLeft size={17} />
                  </IconKey>
                )}
                <span className="min-w-0 flex-1 truncate text-sm font-semibold text-ink">{t("nav.me")}</span>
                <IconKey
                  label={t("guide.title")}
                  onClick={() => pick("guide")}
                  className={cn("size-7.5 shrink-0", lit === "guide" ? "g-picked-in g-tint-accent" : "text-ink-2 hover:text-ink")}
                >
                  <BookOpen size={15} strokeWidth={1.75} />
                </IconKey>
              </div>
              <div className="no-bar flex min-h-0 flex-1 flex-col overflow-y-auto px-2 pt-0.5">{list}</div>
              {onClose && (
                <div className="flex h-14 shrink-0 items-center px-2 pointer-coarse:h-16">
                  <div className="relative flex w-full min-w-0">
                    <button
                      type="button"
                      aria-label={appState ? t("nav.home") : undefined}
                      onClick={appState ? openHome : () => pick("me")}
                      className={cn(
                        "g-press flex h-11 w-full min-w-0 items-center gap-2.5 rounded-full pr-11 pl-1.5 text-left pointer-coarse:h-12 pointer-coarse:pl-2",
                        !appState && lit === "me" ? "g-picked" : "hover:g-picked",
                      )}
                    >
                      <Avatar src={me?.avatar} name={me?.name ?? ""} size={32} pattern={me?.id} />
                      <span className="min-w-0 flex-1 truncate text-md text-ink">{me?.name}</span>
                    </button>
                    {appState ? (
                      <ChevronLeft size={17} aria-hidden className="pointer-events-none absolute top-1/2 right-3.5 -translate-y-1/2 text-ink-3" />
                    ) : (
                      <IconKey
                        label={t("nav.back")}
                        onClick={onClose}
                        data-settings-return=""
                        className="absolute top-1/2 right-1.5 size-8 -translate-y-1/2 text-ink-3 hover:text-ink pointer-coarse:size-9"
                      >
                        <ChevronLeft size={17} />
                      </IconKey>
                    )}
                  </div>
                </div>
              )}
            </aside>
            <div className="relative flex min-h-0 min-w-0 flex-1 flex-col bg-paper">
              {pane}
            </div>
          </div>
        ) : (
          <div ref={waveTint} data-tint-surface="" className="grid min-h-0 flex-1 grid-cols-[256px_minmax(0,1fr)]">
            <div className="no-bar flex min-h-0 flex-col overflow-y-auto border-r border-rail-edge bg-rail px-2 pt-3 [--row-bg:var(--rail)]">{list}</div>
            {pane}
          </div>
        )
      ) : at.length === 0 ? (
        <div
          key="list"
          ref={waveTint}
          data-tint-surface=""
          data-settings-mobile=""
          data-dir={back ? "back" : undefined}
          className={cn("flex min-h-0 flex-1 flex-col bg-paper", back && "g-slide")}
        >
          <div className="page-head sticky top-0 z-10 flex min-h-12 shrink-0 items-center gap-2 px-4 pr-12 pointer-coarse:min-h-13 pointer-coarse:pr-13">
            <span className="min-w-0 flex-1 text-base font-semibold text-ink">{t("nav.me")}</span>
            <IconKey
              label={t("guide.title")}
              onClick={() => pick("guide")}
              className="size-8 shrink-0 text-ink-2 hover:text-ink pointer-coarse:size-9"
            >
              <BookOpen size={16} strokeWidth={1.75} />
            </IconKey>
          </div>
          <div className="no-bar min-h-0 flex-1 overflow-y-auto px-2 pb-4">{list}</div>
        </div>
      ) : (
        <div ref={waveTint} data-tint-surface="" data-settings-mobile="" className="flex min-h-0 flex-1 flex-col bg-paper">
          {pane}
        </div>
      )}
    </div>
  );
}

type LinkDir = "both" | "out" | "in" | "none";

/** A single-line settings sidebar row aligned with sidebar.tsx: top-level rows match WsRow
 *  (30px height, 15px text-md, 18px icon), child rows match channel rows (18px STEP indent, 14px
 *  text-base, 16px icon), and expandable parent rows carry a smoothly rotating chevron. */
function NavRow({
  flip,
  icon,
  label,
  end,
  selected,
  expanded,
  child,
  faint,
  extraBtn,
  onClick,
  aria,
  extra,
}: {
  flip: string;
  icon: ReactNode;
  label: string;
  end?: ReactNode;
  selected: boolean;
  expanded?: boolean;
  child?: boolean;
  faint?: boolean;
  extraBtn?: ReactNode;
  onClick: () => void;
  aria: string;
  extra?: Record<string, unknown>;
}) {
  return (
    <div
      data-flip={flip}
      role="treeitem"
      aria-selected={selected}
      aria-expanded={expanded}
      aria-label={aria}
      tabIndex={0}
      onClick={onClick}
      onKeyDown={(e) => {
        if (e.target !== e.currentTarget) return;
        if (e.key === "Enter" || e.key === " ") (e.preventDefault(), onClick());
      }}
      className={cn(
        "group relative flex h-7.5 cursor-default items-center gap-2 rounded-md pr-1.5 text-ink transition-colors select-none pointer-coarse:h-10",
        child ? "pl-[26px]" : "pl-2",
        selected ? "g-picked-row [--row-bg:var(--picked)]" : "hover:g-picked-row hover:[--row-bg:var(--picked)]",
        faint && "opacity-55",
      )}
      {...extra}
    >
      <span className={cn("grid shrink-0 place-items-center", child ? "size-4" : "size-4.5")}>{icon}</span>
      <span className={cn("min-w-0 flex-1 truncate text-ink", child ? "text-base leading-5" : "text-md leading-[23px]")}>{label}</span>
      {end}
      {extraBtn}
      {expanded !== undefined && (
        <ChevronRight
          size={13}
          strokeWidth={2}
          aria-hidden
          className={cn("shrink-0 text-ink-4 transition-transform duration-(--dur-2) ease-(--ease-out) group-hover:text-ink-2", expanded && "rotate-90")}
        />
      )}
    </div>
  );
}

/** Smooth height fold for child channel rows under an expandable Settings group. */
function NavFold({ open, children }: { open: boolean; children: ReactNode }) {
  return (
    <div
      aria-hidden={!open || undefined}
      inert={!open || undefined}
      className={cn("grid transition-[grid-template-rows,opacity] duration-(--dur-2) ease-(--ease-out)", open ? "grid-rows-[1fr] opacity-100" : "grid-rows-[0fr] opacity-0")}
    >
      <div className="-mx-1 min-h-0 overflow-hidden px-1">
        <div className={cn("flex flex-col", open && "pb-1.5")}>{children}</div>
      </div>
    </div>
  );
}

const LINK_DRAG_LANE = "settings-links";

/** Drag-to-reorder child row under Settings › Link (mouse drag + touch long-press drag). */
function DraggableLinkRow({
  rowKey,
  peerId,
  name,
  icon,
  end,
  selected,
  faint,
  movable,
  prefetch,
  onSelect,
  onReorder,
}: {
  rowKey: string;
  peerId: string;
  name: string;
  icon: ReactNode;
  end?: ReactNode;
  selected: boolean;
  faint?: boolean;
  movable: boolean;
  prefetch?: () => void;
  onSelect: () => void;
  onReorder: (fromId: string, toId: string, edge: Edge) => void;
}) {
  const dragging = useDragged("link", peerId);
  const lp = useLongPress(() => {}, {
    onHeldMove: movable ? (el, from, pid) => touchDrag({ kind: "link", id: peerId, lane: LINK_DRAG_LANE }, el, from, pid) : undefined,
  });
  const pref = prefetch ? ahead(prefetch) : undefined;
  const target = movable ? dropTarget("link", peerId, LINK_DRAG_LANE, (d, edge) => onReorder(d.id, peerId, edge)) : undefined;
  const extra: Record<string, unknown> = {
    ...(pref ?? {}),
    ...(movable ? lp : {}),
    ...(target ?? {}),
    onPointerDown: (e: React.PointerEvent<HTMLElement>) => {
      pref?.onPointerDown?.();
      if (movable) lp.onPointerDown(e);
    },
    ...(movable
      ? {
          draggable: true,
          onDragStart: (e: React.DragEvent<HTMLElement>) => {
            e.dataTransfer.effectAllowed = "move";
            e.dataTransfer.setData("text/plain", peerId);
            startDrag({ kind: "link", id: peerId, lane: LINK_DRAG_LANE }, e.currentTarget);
          },
          onDragEnd: endDrag,
        }
      : {}),
  };
  return (
    <NavRow
      flip={`settings:${rowKey}`}
      icon={icon}
      label={name}
      aria={name}
      selected={selected}
      child
      faint={faint || dragging}
      end={end && <span className="flex shrink-0 items-center gap-1 pr-0.5 text-xs text-ink-3 tabular-nums">{end}</span>}
      onClick={onSelect}
      extra={extra}
    />
  );
}

/** Insertion indicator gliding across the Settings › Link list during drag-to-reorder. */
function LinkDropLine({ list }: { list: RefObject<HTMLDivElement | null> }) {
  const over = useOver();
  const [at, setAt] = useState({ x: 0, y: 0, w: 0, glide: false, on: false });
  const was = useRef<Over | null>(null);
  useLayoutEffect(() => {
    const root = list.current;
    const el = over && root?.querySelector<HTMLElement>(`[data-place="${CSS.escape(over.line)}"]`);
    if (el && root) {
      const pad = parseFloat(getComputedStyle(el).paddingLeft) || 0;
      const line = { x: el.offsetLeft + pad, y: el.offsetTop + (over.edge === "bottom" ? el.offsetHeight : 0) - 1, w: el.offsetWidth - pad, on: true };
      setAt((a) => ({ ...line, glide: was.current !== null && a.on }));
    } else if (over) setAt((a) => (a.on ? { ...a, on: false } : a));
    was.current = over;
  }, [over, list]);
  return (
    <div
      aria-hidden
      className={cn("pointer-events-none absolute top-0 left-0 z-10 h-0.5 rounded-full bg-ink-2 duration-(--dur-2) ease-(--ease-out) motion-reduce:transition-none", at.glide ? "transition-[transform,width,opacity]" : "transition-opacity")}
      style={{ transform: `translate(${at.x}px, ${at.y}px)`, width: at.w, opacity: over && at.on ? 1 : 0 }}
    />
  );
}

/** Custom crisp diagonal SVG glyph for one-way Link corner badges (outbound ↗, inbound ↙, paused –). */
function OneWayBadgeSvg({ dir }: { dir: Exclude<LinkDir, "both"> }) {
  if (dir === "out") {
    return (
      <svg viewBox="0 0 12 12" width="7.5" height="7.5" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
        <path d="M3.2 8.8 8.8 3.2" />
        <path d="M4.3 3.2h4.5v4.5" />
      </svg>
    );
  }
  if (dir === "in") {
    return (
      <svg viewBox="0 0 12 12" width="7.5" height="7.5" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
        <path d="M8.8 3.2 3.2 8.8" />
        <path d="M7.7 8.8H3.2V4.3" />
      </svg>
    );
  }
  return (
    <svg viewBox="0 0 12 12" width="7.5" height="7.5" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" aria-hidden>
      <path d="M3.2 6h5.6" />
    </svg>
  );
}

/** Link peer avatar (18px round PeerFace) with a 10.5px bottom-right corner badge for one-way or
 *  paused Links; two-way Links stay clean without a corner badge. */
function LinkPeerIcon({ id, avatar, name, dir, online, selected }: { id: string; avatar?: string; name: string; dir: LinkDir; online: boolean; selected: boolean }) {
  const off = !online || dir === "none";
  return (
    <span className="relative inline-flex shrink-0">
      <span className={cn("inline-flex rounded-full transition-[opacity,filter] duration-(--dur-2)", off && "opacity-50 grayscale")}>
        <PeerFace src={avatar} id={id} name={name} size={18} />
      </span>
      {dir !== "both" && (
        <span
          className={cn(
            "absolute -right-[2px] -bottom-[2px] grid size-[10.5px] place-items-center rounded-full ring-[1.5px] ring-(--row-bg) transition-colors",
            off
              ? "bg-disc text-ink-4 shadow-[inset_0_0_0_0.5px_var(--disc-edge)]"
              : dir === "out"
                ? selected
                  ? "bg-(--wave-deep) text-(--wave-on)"
                  : "bg-ink text-on-ink"
                : cn("bg-disc shadow-[inset_0_0_0_0.5px_var(--disc-edge)]", selected ? "g-tint-accent" : "text-ink-2"),
          )}
        >
          <OneWayBadgeSvg dir={dir} />
        </span>
      )}
    </span>
  );
}

/** A group in the settings sidebar: separated purely by whitespace rhythm (no hairline dividers),
 *  with a quiet non-collapsible micro title. */
function Group({ first, title, extra, children }: { first?: boolean; title?: string; extra?: ReactNode; children: ReactNode }) {
  return (
    <section aria-label={title} className={cn("flex flex-col", !first && "mt-3")}>
      {title && (
        <div className="mb-0.5 flex h-5.5 items-center justify-between pr-1 pl-2">
          <span className="text-[11px] leading-4 font-medium tracking-[0.02em] text-ink-3">{title}</span>
          {extra}
        </div>
      )}
      {children}
    </section>
  );
}

/** 颜色's own two before the colours (kumo #551: in the row, not above it): 黑白, half ink half
 *  paper; 流动, the soft hues it drifts through (wavehue.ts). */
const TINT_LEAD = [
  { key: "ink" as const, label: "looks.tintInk" as const, paint: { fill: "linear-gradient(135deg, #1b1b1b 50%, #fdfdfd 50%)", ink: "white", halo: true } },
  { key: "wave" as const, label: "looks.tintWave" as const, paint: { fill: "conic-gradient(oklch(0.76 0.08 200), oklch(0.76 0.08 238), oklch(0.76 0.08 285), oklch(0.76 0.08 335), oklch(0.76 0.08 50), oklch(0.76 0.08 200))", ink: "white" } },
];

/** 颜色 (tint.ts) or 侧栏 (railtint.ts): 黑白, 流动, or a colour chosen as a tag's is, one row of dots
 *  (ColorDots: its own two first, then the presets and the wheel); pressing the chosen colour again
 *  goes back to 黑白. preview: the wheel's colour as it is turned (the rail's, kumo #544). */
function TintPicker({ value, set, preview }: { value: Tint; set: (v: Tint) => void; preview?: (c: string) => void }) {
  const fixed = value !== "ink" && value !== "wave" ? value : undefined;
  return <ColorDots value={fixed} onChange={(c) => set(c || "ink")} {...(preview ? { onPreview: preview } : {})} lead={TINT_LEAD.map((d) => ({ ...d, label: t(d.label), on: value === d.key, pick: () => set(d.key) }))} />;
}

/** 头像框 (frame.ts, kumo #507): the rail's rim round the Iridium shown, the theme's (white by day,
 *  black at night) till a colour is chosen as a tag's is; the chosen one pressed again, the theme's. */
function FramePicker() {
  const frame = useFrame();
  return <ColorDots value={frame || undefined} onChange={(c) => (setFrame(c || ""), tellFrame(c || ""))} onPreview={(c) => previewLook("frame", c)} />;
}

/** 界面外观: what this page looks like on this device, including desktop zoom and rail layout. */
function LooksPage({ theme, setTheme }: { theme: ThemePref; setTheme: (v: ThemePref) => void }) {
  const app = useApp();
  const tint = useTint();
  const railTint = useRailTint();
  const lang = useLang();
  const quick = useQuickQuote();
  const full = useHostAccess();
  const cuAuto = useCUScreenAuto();
  return (
    <div className="flex flex-col">
      <Head name={t("settings.looks")} />
      <Block>
        <Field label={t("settings.theme")}>
          <ThemeSwitch theme={theme} setTheme={setTheme} />
        </Field>
        <Field label={t("looks.tint")}>
          <TintPicker value={tint} set={(v) => (setTint(v), tellTint(v))} />
        </Field>
        {/* The rail is the app's: 侧栏 and 头像框 there alone (kumo #564: the rail's colour apart from
            颜色, every look of before to be had again). */}
        {app?.os && (
          <Field label={t("looks.rail")}>
            <TintPicker value={railTint} set={(v) => (setRailTint(v), tellRailTint(v))} preview={(c) => previewLook("rail", c)} />
          </Field>
        )}
        {app?.os && (
          <Field label={t("looks.frame")}>
            <FramePicker />
          </Field>
        )}
        <Field label={t("me.lang")}>
          <LangSwitch lang={lang} />
        </Field>
        {app && <AppVisualFields app={app} />}
        <SizeRows Row={Field} />
        <FaceShapeRows Row={Field} />
        <Field label={t("nav.sidebar")}>
          <Pills
            label={t("nav.sidebar")}
            value={sidebarMode.use()}
            onChange={(v) => sidebarMode.set(v as SidebarMode)}
            options={[
              { value: "groups", label: t("menu.viewGroups") },
              { value: "recent", label: t("menu.viewRecent") },
            ]}
          />
        </Field>
        {/* A double click beside a message's words, a swipe on a phone: its 引用 (quickquote.ts). */}
        <Field label={t("me.quickQuote")}>
          <Switch on={quick} onChange={setQuickQuote} label={t("me.quickQuote")} />
        </Field>
        {full && (
          <Field label={t("cu.autoShow")}>
            <Switch on={cuAuto} onChange={setCUScreenAuto} label={t("cu.autoShow")} />
          </Field>
        )}
      </Block>
    </div>
  );
}

/** 角色卡 (one node per page under the expandable 角色卡 sidebar group, kumo #747 & #772). */
function RolesNodePage({ peer, ownName, links }: { peer?: App; ownName?: string; links: ServerLink[] }) {
  const me = useMe().data;
  const nav = useContext(Nav);
  const readOnly = peer ? !peer.linkGrant?.admin : !me?.admin;
  const offered = peer ? ([...new Set(peer.shares ?? [])] as Agent[]) : undefined;
  const peerLink = peer ? links.find((l) => l.app === peer.id) : undefined;
  const linkKey = peer ? (peerLink ? `k:${peerLink.id}` : `p:${peer.id}`) : "";
  return (
    <RoleBoard
      node={peer?.id}
      readOnly={readOnly}
      offeredAgents={offered}
      header={() => (
        <Head
          bleed
          avatar={
            peer ? (
              <span className={cn("inline-flex shrink-0 rounded-full transition-[opacity,filter] duration-(--dur-2)", !peer.online && "opacity-50 grayscale")}>
                <PeerFace src={peer.avatar} id={peer.id} name={peer.name} size={28} />
              </span>
            ) : (
              <ServerFace size={28} />
            )
          }
          name={peer ? peer.name : ownName || t("settings.local")}
          figures={readOnly ? <span className="g-tag rounded-sm px-1 text-[11px] font-normal text-ink-3">{t("role.readOnly")}</span> : undefined}
          keys={
            peer && nav.jump ? (
              <button type="button" onClick={() => nav.jump?.(linkKey)} className={cn(KEY, "h-7 px-2 text-xs text-ink-2 hover:text-ink")}>
                {t("link.settings")}
              </button>
            ) : undefined
          }
        />
      )}
    />
  );
}

/** How long an idle agent is kept before it is stopped ("0" never). */
const IDLE = ["0", "30m", "1h", "4h"] as const;
const idleName = (v: string) => (v === "0" ? t("manage.off") : v === "30m" ? t("manage.minutes", { n: 30 }) : v.endsWith("h") ? t("manage.hours", { n: Number(v.slice(0, -1)) }) : v);

/** Single Harness page under the expandable Harness sidebar group (kumo #747): version, source,
 *  approval mode, sync/path config, package actions, and a jump to Members & Bots for access. */
function HarnessPage({ kind, computers }: { kind: { agent: Agent; missing?: boolean; modes: string[] }; computers: App[] }) {
  const me = useMe().data;
  const bash = adminBash(me);
  const manages = managesApps(me);
  const nav = useContext(Nav);
  const host = computers.find((a) => a.host)?.computer?.agents;
  const programs = usePrograms(bash);
  const quota = useQuota();
  const program = programs?.find((p) => p.agent === kind.agent);
  const at = host?.find((y) => y.agent === kind.agent);
  const read = quota?.agents.find((q) => q.agent === kind.agent && (q.plan || q.planType || q.account));
  const installed = kind.agent !== "dsh" && program?.source ? !!program.path : !kind.missing;
  const version = kind.agent !== "dsh" && program?.source ? program.version || "" : at?.version || program?.version || "";
  const plan = planName(read);
  return (
    <div className="flex flex-col">
      <Head
        avatar={
          <span className={cn("grid shrink-0 place-items-center", !installed && "opacity-50 grayscale")}>
            <Logo agent={kind.agent} size={28} />
          </span>
        }
        name={agentName(kind.agent)}
        figures={
          <>
            {plan && <span className="g-tag rounded-sm px-1.5 text-[11px] leading-4.5 text-ink-2">{plan}</span>}
            {!!program?.busy && (
              <span className="flex items-center gap-1 text-xs text-need">
                <span className="size-1.5 rounded-full bg-need" aria-hidden />
                {t("pkg.busy", { n: program.busy })}
              </span>
            )}
            <span className="font-mono text-xs text-ink-2 tabular-nums">{installed ? version || t("home.installed") : t("home.notInstalled")}</span>
          </>
        }
      />
      <AgentKind program={program} a={kind.agent} missing={kind.missing} modes={kind.modes} at={at} read={read} hideTitle />
      {(manages || bash) && nav.jump && (
        <Block>
          <Field label={t("harness.usageAccess")} onClick={() => nav.jump?.(manages ? "m:local" : "m:bot")}>
            <span className="truncate text-ink-3">{t("harness.inMembers")}</span>
          </Field>
        </Block>
      )}
    </div>
  );
}

/** A kind of agent on its Harness page: source/path/account line, approval mode, host sync, package keys. */
function AgentKind({ a, missing, modes, at, program, read, hideTitle }: { program?: Program; a: Agent; missing?: boolean; modes: string[]; at?: ExecAgent; read?: AgentQuota; hideTitle?: boolean }) {
  const qc = useQueryClient();
  const me = useMe().data;
  const bash = adminBash(me);
  const s = useSettings().data;
  const mode = s?.modes?.[a] ?? "";
  const setMode = (v: string) =>
    void api.putSettings({ modes: { [a]: v } }).then(
      (got) => qc.setQueryData(["settings"], got),
      (e) => toast(t("manage.approval"), { error: true, description: errText(e) }),
    );
  const installed = a !== "dsh" && program?.source ? !!program.path : !missing;
  const version = a !== "dsh" && program?.source ? program.version || "" : at?.version || program?.version || "";
  const plan = planName(read);
  const newer = program ? programNewer(program) : "";
  return (
    <Block>
      {!hideTitle && (
        <div className={cn("flex min-h-10 min-w-0 items-center gap-2 px-2.5", !installed && "text-ink-3")}>
          <span className={cn("grid shrink-0", !installed && "opacity-50 grayscale")}>
            <Logo agent={a} size={18} />
          </span>
          <span className="min-w-0 truncate text-[15px] font-semibold">{agentName(a)}</span>
          {plan && <span className="g-tag shrink-0 rounded-sm px-1.5 text-[11px] leading-4.5 text-ink-2">{plan}</span>}
          {!!program?.busy && (
            <span className="flex shrink-0 items-center gap-1 text-xs text-need">
              <span className="size-1.5 rounded-full bg-need" aria-hidden />
              {t("pkg.busy", { n: program.busy })}
            </span>
          )}
          <span className="ml-auto shrink-0 font-mono text-xs text-ink-2 tabular-nums">{installed ? version || t("home.installed") : t("home.notInstalled")}</span>
        </div>
      )}
      {installed && (program?.path || read?.account || newer || !!program?.idle) && (
        <div className="no-bar flex min-w-0 items-center gap-3 overflow-x-auto px-2.5 pb-1 text-xs whitespace-nowrap text-ink-3">
          {program?.source && <span>{programSource(program)}</span>}
          {a === "dsh" && program?.source && <span>{t("pkg.standalone")}</span>}
          {program?.path && <span className="font-mono select-text">{program.path}</span>}
          {read?.account && <span>{read.account}</span>}
          {!!program?.idle && <span>{t("pkg.idle", { n: program.idle })}</span>}
          {newer && <span className="text-ink-2">{t("pkg.available")} {newer}</span>}
        </div>
      )}
      {installed && me?.bash && s && modes.length > 1 && (
        <Field label={t("manage.approval")}>
          {/* Its choices wrap onto a second line where they do not fit, none cut off (kumo, 2026-12-08). */}
          <Pills wrap label={t("manage.approval")} value={mode} onChange={setMode} options={[{ value: "", label: t("manage.default") }, ...modes.map((m) => ({ value: m, label: modeName({ id: m }) }))]} />
        </Field>
      )}
      {installed && at && (at.sync !== undefined || !!at.pathNeeded) && <AgentComputerFold agent={a} info={at} />}
      {bash && program && <ProgramRow row={program} />}
    </Block>
  );
}

/** A kind's settings at Iridium's computer, under it on the Agent page: "sync new sessions" toggle
 *  (bidirectional with the host app) and, only when the local host app is neither connected nor
 *  auto-discovered, the manual install path fallback. */
function AgentComputerFold({ agent, info }: { agent: Agent; info: ExecAgent }) {
  const qc = useQueryClient();
  const [syncOn, setSyncOn] = useState(!!info.sync);
  const [savingSync, setSavingSync] = useState(false);
  const [pathVal, setPathVal] = useState(info.path ?? "");
  const [savingPath, setSavingPath] = useState(false);

  // Follow live updates from the host app (e.g. toggled on Desktop).
  const [seenSync, setSeenSync] = useState(info.sync);
  if (info.sync !== seenSync) {
    setSeenSync(info.sync);
    setSyncOn(!!info.sync);
  }
  const [seenPath, setSeenPath] = useState(info.path);
  if (info.path !== seenPath) {
    setSeenPath(info.path);
    setPathVal(info.path ?? "");
  }

  const toggleSync = async (next: boolean) => {
    setSyncOn(next);
    setSavingSync(true);
    try {
      const got = await api.putAgentConfig(agent, { sync: next });
      if (got.sync !== undefined) setSyncOn(got.sync);
      void qc.invalidateQueries({ queryKey: ["apps"] });
    } catch (e) {
      setSyncOn(!next);
      toast(t("err.config"), { error: true, description: errText(e) });
    } finally {
      setSavingSync(false);
    }
  };

  const dirty = pathVal.trim() !== (info.path ?? "").trim();
  const savePath = async () => {
    if (!dirty || savingPath) return;
    setSavingPath(true);
    try {
      const got = await api.putAgentConfig(agent, { path: pathVal.trim() });
      setPathVal(got.path ?? "");
      void qc.invalidateQueries({ queryKey: ["apps"] });
      toast(t("manage.saved"));
    } catch (e) {
      toast(t("err.config"), { error: true, description: errText(e) });
    } finally {
      setSavingPath(false);
    }
  };

  return (
    <>
      {info.sync !== undefined && (
        <Field label={t("manage.syncNew")}>
          <Switch on={syncOn} disabled={savingSync} onChange={(v) => void toggleSync(v)} label={t("manage.syncNew")} />
        </Field>
      )}
      {info.pathNeeded && (
        <div className="flex flex-col gap-1.5 px-2 py-2 sm:flex-row sm:items-center sm:gap-3">
          <label htmlFor={`path-${agent}`} className="shrink-0 text-sm whitespace-nowrap">
            {t("manage.desktopPath")}
          </label>
          <div className="flex min-w-0 flex-1 items-center gap-1.5 sm:justify-end">
            <input
              id={`path-${agent}`}
              type="text"
              value={pathVal}
              disabled={savingPath}
              placeholder={t("manage.desktopPathPlaceholder")}
              onChange={(e) => setPathVal(e.target.value)}
              onKeyDown={(e) => e.key === "Enter" && void savePath()}
              className="h-8 min-w-0 flex-1 rounded-md g-field px-2.5 font-mono text-xs text-ink placeholder:text-ink-3 sm:max-w-77.5"
            />
            {dirty && (
              <button
                type="button"
                disabled={savingPath}
                onClick={() => void savePath()}
                className="g-press h-8 shrink-0 rounded-md bg-ink px-2.5 text-xs font-medium text-paper disabled:opacity-50"
              >
                {t("manage.save")}
              </button>
            )}
          </div>
        </div>
      )}
    </>
  );
}

/** 本地缓存 (client-side only, under 本设备; kumo #749: separated from server-side storage). */
function CachePage() {
  return (
    <div className="flex flex-col">
      <Head name={t("settings.localCache")} />
      <Block>
        <div className="flex flex-col px-2">
          <CacheRows />
        </div>
      </Block>
    </div>
  );
}

/** 服务端存储 (server-side disk, DB maintenance and archive purge, under 节点; kumo #749). */
function ServerStoragePage() {
  return (
    <div className="flex flex-col">
      <Head name={t("settings.serverStorage")} />
      <StorageRows Block={Block} />
    </div>
  );
}

/** 添加到主屏幕 (install.ts), mobile browsers only: triggers the browser's prompt directly on
 *  Android, or shows the Share menu hint on iOS. Desktop browsers never offer PWA install. */
function InstallField() {
  const how = useInstall();
  if (!how) return null;
  if (how === "key") {
    return <Field label={t("settings.install")} onClick={() => void install()}>{null}</Field>;
  }
  return (
    <Field label={t("settings.install")}>
      <span className="text-xs text-ink-3">{t("settings.installIos")}</span>
    </Field>
  );
}

/** The Iridium this page talks to (server-side node settings under 节点): face, node name,
 *  embedded desktop daemon start/stop (moved from AppSettingsPage), global idle reap (moved from
 *  Harness), server update/Beta, host computer info, and public access. */
function IrPage({ host }: { host?: App }) {
  const qc = useQueryClient();
  const me = useMe().data;
  const appState = useApp();
  const s = useSettings().data;
  const own = useApps().data?.ownName;
  const irFace = useFacePick((b) => api.serverFace(b), t("apps.serverFace"));
  const hasLocalDesktopServer = !!(appState && (appState.hasLocal || appState.servers.some((x) => x.local)));
  const idle = s?.idleReap ?? "1h";
  const setIdle = (v: string) =>
    void api.putSettings({ idleReap: v }).then(
      (got) => qc.setQueryData(["settings"], got),
      (e) => toast(t("manage.idle"), { error: true, description: errText(e) }),
    );
  return (
    <div className="flex flex-col">
      <Head
        avatar={
          me?.admin ? (
            <Tip label={t("apps.serverFace")}>
              <button type="button" aria-label={t("apps.serverFace")} onClick={irFace.open} className="face-o group g-press grid shrink-0 rounded-full">
                <ServerFace size={40} over={<FaceChangeOver size={40} />} />
              </button>
            </Tip>
          ) : (
            <ServerFace size={40} />
          )
        }
        name={own ? <Name id="" name={own} fixed={!me?.admin} save={(n) => api.setOwnName(n)} /> : "Iridium"}
      />
      {irFace.crop}
      {irFace.input}
      {(hasLocalDesktopServer || !!me?.bash) && (
        <Block>
          {hasLocalDesktopServer && appState && <AppLocalServerField app={appState} />}
          {me?.bash && s && (
            <Field label={t("manage.idle")}>
              <Pills wrap label={t("manage.idle")} value={idle} onChange={setIdle} options={[...new Set([...IDLE, idle])].map((v) => ({ value: v, label: idleName(v) }))} />
            </Field>
          )}
          {me?.bash && (
            <>
              <div className="flex flex-col px-2">
                <UpdateItem manages shown />
              </div>
              <BetaSwitch />
            </>
          )}
        </Block>
      )}
      {host && (
        <Block title={t("computers.thisHost")}>
          <ComputerRow a={host} />
        </Block>
      )}
      {/* Its own block, shown whole (kumo #274); the tunnel's part folded (#305). */}
      {seesPublic(me) && (
        <Block title={t("public.title")}>
          <PublicAccessView />
        </Block>
      )}
    </div>
  );
}

/** A row's face here: as tall as its two lines, as a session's in the sidebar. */
const FACE = 36;

/** A page's head: its back key where there is a way back (Nav) and its name large (with its
 *  rename key where it is renamed here), its figures and keys after it; no face at its right (kumo,
 *  2026-12-08). It stays at the pane's top, the page scrolling under it, its foot fading the page
 *  out (kumo, 2026-12-08: no line; styles.css .page-head). avatar: a face changed here (a key:
 *  pressed, a picture chosen), a line of its own under the head, scrolled with the page. */
function Head({ name, figures, keys, avatar, bleed }: { name: ReactNode; figures?: ReactNode; keys?: ReactNode; avatar?: ReactNode; bleed?: boolean }) {
  const nav = useContext(Nav);
  return (
    <div
      {...(nav.appDrag ? { "data-app-drag": "" } : undefined)}
      className={cn(
        "page-head sticky top-0 z-10 flex items-center gap-2.5",
        nav.compact
          ? cn("min-h-12 px-4 pr-12 pt-2 pb-2 pointer-coarse:min-h-13 pointer-coarse:pr-13", !bleed && "-mx-4")
          : cn("min-h-14 px-6 pt-3 pb-2.5", !bleed && "-mx-6"),
      )}
    >
      {nav.back && (
        <IconKey label={t("nav.back")} onClick={nav.back} className="-ml-1.5 size-8 shrink-0">
          <ChevronLeft size={17} />
        </IconKey>
      )}
      {avatar && <span className="grid shrink-0 place-items-center">{avatar}</span>}
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <div className="flex min-w-0 items-center gap-2">
          <span
            className={cn(
              "min-w-0 flex-1 leading-tight font-semibold break-words",
              nav.compact ? "text-base" : "text-[18px]",
            )}
          >
            {name}
          </span>
          {keys}
        </div>
        {figures && <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-ink-3 tabular-nums">{figures}</div>}
      </div>
      {nav.appDrag && <WinKeys className="-mr-4 self-start" />}
    </div>
  );
}

// --- the rows' details ---

/** 你: one's own login as a member's detail draws it (its face and name changed there, its
 *  devices, passkeys, authenticator, GitHub); script connections live under Settings › Lite Bash. */
function MeDetail({ own }: { own?: Login }) {
  const got = useMe().data;
  const me = got ?? NO_ME;
  return (
    <div className="flex flex-col">
      {own ? <LoginDetail key={own.id} l={own} /> : <Head name={me.name} />}
      {/* Keep SignOut out of the bottom-right foot danger zone so rapid clicks never hit it by accident. */}
      {got && (!got.local || !!got.login) && (
        <div className="flex justify-start pt-4">
          <SignOut local={got.local} />
        </div>
      )}
    </div>
  );
}

/** The script connections visible to this login. The host lives under Iridium. */
function ComputersPage({ own, shared, canAdd }: { own: App[]; shared: App[]; canAdd: boolean }) {
  const nav = useContext(Nav);
  return (
    <div className="flex flex-col">
      <Head
        name={t("manage.computers")}
        keys={<ConceptHint compact={nav.compact} title={t("concept.computerAsk")} body={t("concept.computerDesc")} onOpenGuide={() => nav.guide?.("computer")} />}
      />
      <Block title={t("computers.mine")}>
        {own.length > 0 ? (
          <ComputerRows computers={own} />
        ) : (
          <p className="m-0 px-2.5 py-2 text-xs leading-5 text-ink-3">{t("computers.empty")}</p>
        )}
        {canAdd && <AddComputerRow id="computer-add:me" />}
      </Block>
      {shared.length > 0 && (
        <Block title={t("computers.shared")}>
          <ComputerRows computers={shared} />
        </Block>
      )}
    </div>
  );
}

/** 请求: what waits on a person, each its card as the chat and the sidebar's 需要你 draw it (kumo,
 *  2026-12-08: one family, an app asking to join too: icon, title, what it waits on, 拒绝 and 允许,
 *  its details folded the same way). */
function RequestsList({ needs }: { needs: Need[] }) {
  return (
    <div className="flex flex-col">
      <Head name={t("manage.requests")} />
      <SecretHere at={NEED_HERE} />
      <div className="@container flex flex-col gap-2 pb-2">
        {needs.map((c) => (
          <ConfirmCard key={c.id} c={c} at={NEED_HERE} />
        ))}
      </div>
    </div>
  );
}

/** Where a request allowed here shows the link it gives (an invite's): at the top of 请求's page,
 *  which stays, the last request answered, till it is left (SettingsWindow). */
const NEED_HERE = "settings:requests";


/** Lite Bash: a line opening its page (pairing is always open, kumo 2026-12-02), its join code asked
 *  for as it is pointed at. */
function AddComputerRow({ id }: { id: string }) {
  const nav = useContext(Nav);
  const codeAhead = useAhead(joinCodeAhead, []);
  return <AddItemRow id={id} label={t("manage.addComputer")} onClick={() => nav.open(NEW_COMPUTER)} extra={codeAhead} />;
}

/** Lite Bash's page: options and all OS connect commands on one page. */
function AddComputerPage() {
  const nav = useContext(Nav);
  return (
    <div className="flex flex-col">
      <Head
        name={t("manage.addComputer")}
        keys={<ConceptHint compact={nav.compact} title={t("concept.computerAsk")} body={t("concept.computerDesc")} onOpenGuide={() => nav.guide?.("computer")} />}
      />
      <AddComputer />
    </div>
  );
}

/** 凭据 (docs/api.md "身份": this machine's own way in alone): what waits on top, then each, a
 *  line making a new one. */
function SecretsList() {
  const [adding, setAdding] = useState(false);
  const nav = useContext(Nav);
  return (
    <div className="flex flex-col">
      <Head
        name={t("manage.secrets")}
        keys={<ConceptHint title={t("concept.secretsAsk")} body={t("concept.secretsDesc")} onOpenGuide={() => nav.guide?.("secrets")} />}
      />
      <div className="flex flex-col gap-2 py-2">
        <SecretsPane adding={adding} done={() => setAdding(false)} open={(name) => nav.open(`s:${name}`)} />
        {!adding && (
          <button type="button" onClick={() => setAdding(true)} className="g-press flex min-h-10 items-center gap-2 rounded-md px-2 text-left text-sm text-ink-2 hover:g-picked">
            <Plus size={15} className="text-ink-3" />
            {t("manage.newSecret")}
          </button>
        )}
      </div>
    </div>
  );
}

/** A credential's page: its Master's face and its name, what it is for, who may use it (the one
 *  roster, secret:<NAME>), 删除 at its foot for whom SecretInfo.manage lets (its Master, a roster admin, the host's own way in). */
function SecretDetail({ s }: { s: SecretInfo }) {
  const qc = useQueryClient();
  const master = useMasterOf(s.master);
  return (
    <div className="flex flex-1 flex-col">
      <Head
        avatar={master ? <Avatar src={master.avatar} name={master.name} size={40} pattern={personPattern(s.master)} /> : undefined}
        name={<span className="font-mono">{s.name}</span>}
        figures={
          <>
            {master && <span>{t("access.owner")} {master.name}</span>}
            <span>{s.lastUse ? ago(s.lastUse.at) : t("secrets.unused")}</span>
          </>
        }
      />
      <Block>
        {s.note && (
          <Field label={t("secrets.note")}>
            <span className="truncate">{s.note}</span>
          </Field>
        )}
        <Field label={t("secrets.where")}>
          <span className="truncate">{secretLine({ ...s, note: "" })}</span>
        </Field>
      </Block>
      <Block title={t("link.whoUses")}>
        <MachineRoster machine={`secret:${s.name}`} manage={!!s.manage} />
      </Block>
      {s.manage && <SureFoot label={t("secrets.delete")} sure={t("secrets.deleteSure")} run={() => void deleteSecret(qc, s.name)} />}
    </div>
  );
}

/** Bot 和脚本 (child page under 成员与 Bot, kumo #769 & #774). */
function AppsList({ apps }: { apps: App[] }) {
  const me = useMe().data;
  const manages = managesApps(me);
  const warm = adminBash(me) ? () => botWorkAhead(me!.id) : undefined;
  useAhead(warm, [me?.id]);
  const nav = useContext(Nav);
  return (
    <div className="flex flex-col">
      <Head
        name={t("settings.botAndScripts")}
        keys={
          manages && (
            <IconKey label={t("manage.new")} onClick={() => nav.open(NEW_APP)} className="size-8">
              <Plus size={16} />
            </IconKey>
          )
        }
      />
      <Block title="Bot" note={apps.length}>
        <ActorMembers part="bots" apps={apps} openApp={(id) => nav.open(`p:${id}`)} />
      </Block>
      {manages && (
        <Block title={t("actors.scriptsAndCrons")}>
          <ActorMembers part="scripts" apps={apps} openApp={(id) => nav.open(`p:${id}`)} />
        </Block>
      )}
    </div>
  );
}

/** 本机成员 (child page under 成员与 Bot, kumo #739, #772, #774): account bindings at the top,
 *  followed by this Iridium's local members and pending invites. */
function LocalMembersPage({
  logins,
  invites,
  invite,
  links,
  apps,
  appLogins,
}: {
  logins: Login[];
  invites: PendingInvite[];
  invite: boolean;
  links: ServerLink[];
  apps: App[];
  appLogins: (id: string) => Login[];
}) {
  const nav = useContext(Nav);
  const linkOrder = useSettings().data?.linkOrder;
  const rawBoundPeers: { peer: App; url?: string }[] = [];
  const seenPeer = new Set<string>();
  for (const l of links) {
    const p = peerOf(l, apps);
    if (p && !l.pairing && !seenPeer.has(p.id)) {
      seenPeer.add(p.id);
      rawBoundPeers.push({ peer: p, url: l.url });
    }
  }
  for (const a of apps) {
    if (a.type === "iridium" && !seenPeer.has(a.id)) {
      seenPeer.add(a.id);
      rawBoundPeers.push({ peer: a });
    }
  }
  const boundPeers = orderByLink(rawBoundPeers, linkOrder, (x) => x.peer.id);
  const pending = invites.map((i) => ({
    key: `i:${i.id}`,
    node: (
      <ItemRow
        id={`i:${i.id}`}
        face={<Pending size={FACE} />}
        name={<span className="truncate text-ink-3">{i.setup ? t("term.setup") : i.name || t("manage.unusedInvite")}</span>}
        line={i.expiresAt ? t("term.until", { time: clock(i.expiresAt) }) : ""}
        end={<ChevronRight size={15} className="shrink-0 text-ink-4" />}
        onClick={() => nav.open(`i:${i.id}`)}
      />
    ),
  }));
  return (
    <div className="flex flex-col">
      <Head
        avatar={<ServerFace size={28} />}
        name={t("settings.local")}
        figures={<span>{logins.length}</span>}
        keys={<ConceptHint title={t("concept.accessAsk")} body={t("concept.accessDesc")} onOpenGuide={() => nav.guide?.("access")} />}
      />
      <MyAccounts peers={boundPeers.map(({ peer, url }) => ({ peer, people: appLogins(peer.id), ...(url ? { url } : {}) }))} />
      <Block title={t("manage.members")} note={logins.length}>
        <LocalMembers logins={logins} open={(id) => nav.open(`l:${id}`)} />
        {pending.map((p) => (
          <Fragment key={p.key}>{p.node}</Fragment>
        ))}
        {invite && <AddItemRow id="invite-new" label={t("manage.invite")} onClick={() => nav.open(NEW_INVITE)} />}
      </Block>
    </div>
  );
}

/** One Link peer's member & sharing scope page under 成员与 Bot (kumo #772 & #774). */
export function LinkMembersPage({ l, peer, peerLogins }: { l: ServerLink; peer?: App; peerLogins: Login[] }) {
  const nav = useContext(Nav);
  const me = useMe().data;
  const manage = isMaster(me) || !!me?.admin;
  const qc = useQueryClient();
  const [latest, setLatest] = useState<{ source: ServerLink; value: ServerLink }>();
  const pending = useRef(0);
  const scope = latest?.source === l ? latest.value : l;
  const peerName = peer?.name || l.name;
  const patch = (p: Parameters<typeof api.patchLink>[1]) => {
    const prev = latest;
    const optimistic: ServerLink = { ...scope, ...p } as ServerLink;
    setLatest({ source: l, value: optimistic });
    pending.current += 1;
    void api.patchLink(l.id, p).then(
      (value) => {
        pending.current -= 1;
        if (pending.current === 0) {
          setLatest({ source: l, value });
          return qc.invalidateQueries({ queryKey: ["apps"] });
        }
      },
      (e) => {
        pending.current -= 1;
        if (pending.current === 0) setLatest(prev);
        toast(t("guest.failed"), { error: true, description: errText(e) });
      },
    );
  };
  const on = scope.on !== false;
  const connected = on && (!!l.connected || !!peer?.online);
  return (
    <div className="flex flex-col">
      <Head
        avatar={
          <span className={cn("inline-flex shrink-0 rounded-full transition-[opacity,filter] duration-(--dur-2)", !connected && "opacity-50 grayscale")}>
            <PeerFace src={peer?.avatar} id={peer?.id || l.app || l.id} name={peerName} size={28} />
          </span>
        }
        name={peerName}
        figures={
          <span className="flex items-center gap-1.5">
            <LinkState l={l} peer={peer} />
          </span>
        }
        keys={
          nav.jump && (
            <button type="button" onClick={() => nav.jump?.(`k:${l.id}`)} className={cn(KEY, "h-7 px-2 text-xs text-ink-2 hover:text-ink")}>
              {t("link.settings")}
            </button>
          )
        }
      />
      <div inert={!on || undefined} className={cn("flex flex-col px-3 transition-opacity duration-(--dur-2)", !on && "opacity-45")}>
        <LinkMembers
          l={scope}
          peerName={peerName}
          peerFace={
            <span className={cn("inline-flex shrink-0 rounded-full transition-[opacity,filter] duration-(--dur-2)", !connected && "opacity-50 grayscale")}>
              <PeerFace src={peer?.avatar} id={peer?.id || l.app || l.id} name={peerName} size={32} />
            </span>
          }
          peerLogins={peerLogins}
          {...(manage ? { patch } : {})}
        />
      </div>
    </div>
  );
}


/** Explicit CLI joins are managed here even after the desktop app switches to Link. */
function JoinedRows({ list }: { list: Joined[] }) {
  const qc = useQueryClient();
  const waiting = list.some((j) => !j.connected);
  useEffect(() => {
    if (!waiting) return;
    const id = setInterval(() => void qc.invalidateQueries({ queryKey: ["apps"] }), 4000);
    return () => clearInterval(id);
  }, [waiting, qc]);
  if (!list.length) return null;
  const leave = async (host: string) => {
    try {
      await api.leaveJoined(host);
      await qc.invalidateQueries({ queryKey: ["apps"] });
    } catch (e) {
      toast(t("manage.leave"), { error: true, description: errText(e) });
    }
  };
  return (
    <Block title={t("manage.joined")}>
      {list.map((j) => (
        <ItemRow
          key={j.url}
          id={`joined:${j.host}`}
          face={
            <Disc>
              <Server size={18} />
            </Disc>
          }
          name={<span className="truncate">{j.host}</span>}
          line={<JoinedState j={j} />}
          end={
            <SureKey label={t("manage.leave")} sure={t("manage.leaveSure")} run={() => void leave(j.host)}>
              <Trash2 size={14} />
            </SureKey>
          }
        />
      ))}
    </Block>
  );
}

/** How a join stands, in a word: connected; the code a person there checks and allows; else what
 *  the join last said, its first clause. */
function JoinedState({ j }: { j: Joined }) {
  if (j.connected)
    return (
      <>
        <span className="size-1.5 shrink-0 rounded-full bg-run" aria-hidden />
        {t("link.connected")}
      </>
    );
  const said = (j.status ?? "").split("：")[0];
  const code = /^配对码 (\S+)/.exec(said)?.[1];
  return <>{code ? t("confirm.pairCode", { code }) : said || t("top.connecting")}</>;
}

// --- agents as lines ---

/** An agent as a line of its own (kumo, 2026-11-27: side by side there was no room for more):
 *  its mark and name. */
function AgentLine({ a }: { a: string }) {
  return (
    <span className="flex h-9 items-center gap-2 pointer-coarse:h-11">
      <span className="grid">
        <Logo agent={a as Agent} size={15} />
      </span>
      <span className="min-w-0 flex-1 truncate text-ink">{agentName(a as Agent)}</span>
    </span>
  );
}

/** The agents, one a line, with no name over them: their marks say what they are. */
function AgentLines({ children }: { children: ReactNode }) {
  return <div className="flex flex-col py-1 text-sm">{children}</div>;
}

/** A name in the head, its pencil after it renaming it in place. self: one's own (its profile's). */
function Name({ id, name, fixed, self, save }: { id: string; name: string; fixed?: boolean; self?: boolean; save?: (name: string) => Promise<unknown> }) {
  const [renaming, setRenaming] = useState(false);
  if (renaming) return <Rename id={id} name={name} self={self} save={save} done={() => setRenaming(false)} />;
  return (
    <span className="group flex min-w-0 items-center gap-1.5">
      <span className="break-words">{name}</span>
      {!fixed && (
        <IconKey label={t("term.renameIt")} onClick={() => setRenaming(true)} className="size-7 text-base opacity-0 group-hover:opacity-100 focus-visible:opacity-100 pointer-coarse:opacity-100">
          <PencilLine size={14} />
        </IconKey>
      )}
    </span>
  );
}

// --- 成员 ---

/** An invite's face: a link's mark in a faint circle. */
function Pending({ size = 24 }: { size?: number }) {
  return (
    <span className="grid place-items-center rounded-full g-disc text-ink-3" style={{ width: size, height: size }}>
      <Link2 size={Math.round(size / 2)} />
    </span>
  );
}

export function NewInvite({ done }: { done: (id?: string) => void }) {
  const qc = useQueryClient();
  const [name, setName] = useState("");
  const me = useMe().data;
  const [grant, setGrant] = useState<MachineGrant>(() => (isMaster(me) || !!me?.admin ? grantOfTier("admin") : grantOfTier("user")));
  const [busy, setBusy] = useState(false);
  const ok = !!grant.admin || !!grant.bash || !!grant.all || !!grant.guilds?.length || (!me?.admin && !me?.bash && !me?.guilds?.length);
  const make = async () => {
    if (!ok) return;
    setBusy(true);
    try {
      const inv = await api.invite(name.trim(), grant);
      showSecret({ invite: inv, at: HERE });
      await qc.invalidateQueries({ queryKey: ["apps"] });
      done(inv.id);
    } catch (e) {
      toast(t("err.invite"), { error: true, description: nameError(e) });
      setBusy(false);
    }
  };
  return (
    <form
      className="flex flex-col"
      onSubmit={(e) => {
        e.preventDefault();
        void make();
      }}
    >
      <Head name={t("manage.newInvite")} />
      <Block>
        <Field label={t("term.name")}>
          <input autoFocus={fine()} value={name} maxLength={12} onChange={(e) => setName(e.target.value)} aria-label={t("term.name")} className="no-ring h-9 w-full min-w-0 rounded-md g-field px-2.5 text-sm placeholder:text-ink-3" />
        </Field>
        <AccessFields value={grant} set={setGrant} />
      </Block>
      <div className="flex justify-end gap-2 pt-3">
        <SecondKey onClick={() => done()}>{t("me.cancel")}</SecondKey>
        <MainKey type="submit" busy={busy} disabled={!ok}>
          {t("manage.makeLink")}
        </MainKey>
      </div>
    </form>
  );
}

function InviteDetail({ i, gone }: { i: PendingInvite; gone: () => void }) {
  const qc = useQueryClient();
  const name = i.setup ? t("term.setup") : i.name || t("manage.unusedInvite");
  return (
    <div className="flex flex-1 flex-col">
      <Head
        name={name}
        figures={i.expiresAt ? <span>{t("term.until", { time: clock(i.expiresAt) })}</span> : undefined}
      />
      <InviteLink id={i.id} />
      <SureFoot label={t("term.revoke")} sure={t("term.revokeSure")} run={() => void revoke(qc, i.id, name).then(gone)} />
    </div>
  );
}

/** An invite's link, as the window draws a line: its copy key at the right of its name, the link
 *  on one line under it (sideways when long). Shown only where it was just
 *  made (the server keeps no link): after that, the state alone. */
function InviteLink({ id }: { id: string }) {
  const secret = useSecret();
  const inv = secret && "invite" in secret && secret.at === HERE && secret.invite.id === id ? secret.invite : null;
  if (!inv)
    return (
      <Block>
        <Field label={t("manage.link")}>
          <span className="text-ink-3">{t("manage.linkHidden")}</span>
        </Field>
      </Block>
    );
  return (
    <Block>
      <Field label={t("manage.link")}>
        <CopyKey text={inv.url} />
      </Field>
      <code data-secret className="no-bar block overflow-x-auto shadow-[inset_1px_0_0_var(--edge)] px-3 py-2 font-mono text-xs leading-5 whitespace-nowrap text-ink select-all">
        {inv.url}
      </code>
    </Block>
  );
}

/** add: one's own, Lite Bash at the foot of its computers. */
export function LoginDetail({ l, computers = [], add }: { l: Login; computers?: App[]; add?: boolean }) {
  const qc = useQueryClient();
  const me = useMe().data;
  // Not a guest: anyone's, all of it. A guest sees its own alone (ManagePage): no 访客模式 to
  // change, nothing removed, its name and face its profile's (PUT me/profile).
  const full = managesApps(me);
  const bindings = useQuery(githubQ).data?.bindings ?? [];
  const member = `${l.app}/${l.id}`;
  // One of a bound pair is shown by the pair's look; its profile edits its own (docs/link.md "账号绑定").
  const ownName = l.ownName ?? l.name;
  const ownAvatar = l.ownName !== undefined ? l.ownAvatar : l.avatar;
  const gh = bindings.find((b) => b.member === member);
  // Lite Bash's line has a join code in it: asked for ahead of that page.
  const [open, setOpen] = useState<"" | "passkeys" | "github" | "devices" | "auth">("");
  const flip = (x: "passkeys" | "github" | "devices" | "auth") => () => setOpen((o) => (o === x ? "" : x));
  const is = (x: "passkeys" | "github" | "devices" | "auth") => open === x;
  useQuery({ ...passkeysQ(l.id), enabled: !!me?.public }); // asked ahead: it unfolds whole
  useQuery({ ...devicesQ(l.id), enabled: !!me?.public || !!me?.local });
  const mine = l.id === me?.login;
  const face = useFacePick((b) => api.profile({ avatar: b }, full ? l.id : undefined).then(() => Promise.all([qc.invalidateQueries({ queryKey: ["apps"] }), mine && qc.invalidateQueries({ queryKey: ["me"] })])));
  const editable = canEditAccess(me, member, l);
  const removable = full && !mine && !l.master;
  return (
    <div className="flex flex-1 flex-col">
      <Head
        avatar={
          mine ? (
            // One's own: on its corner the device this page runs on, its messages' badge (profile.tsx).
            <span className="relative grid">
              <AvatarKey label={t("term.avatar")} onClick={face.open} src={ownAvatar} name={ownName} size={40} pattern={personPattern(me?.id) ?? personPattern(member)} />
              <DeviceKey />
            </span>
          ) : (
            <AvatarKey label={t("term.avatar")} onClick={face.open} src={ownAvatar} name={ownName} size={40} pattern={personPattern(member)} />
          )
        }
        name={<Name id={l.id} name={ownName} fixed={!full && !mine} self={mine && !full} />}
        figures={
          <>
            {!l.approvedAt && <span>{t("apps.pending")}</span>}
            <span className="flex items-center gap-1.5"><Seen online={l.online} at={l.lastSeenAt || l.createdAt || 0} /></span>
          </>
        }
      />
      {face.crop}
      {face.input}
      {editable && (
        <Block>
          <LoginAccess login={l} />
        </Block>
      )}
      <Block>
        <Field label={t("machines.login")}>
          <span className="min-w-0 truncate font-mono text-xs text-ink-2 select-all">{member}</span>
          <CopyKey text={member} />
        </Field>
        {me?.public && (
          <>
            <Field label={t("manage.passkeys")} onClick={flip("passkeys")} open={is("passkeys")}>
              {l.passkeys ? t("manage.count", { n: l.passkeys }) : <span className="text-ink-3">{t("manage.none")}</span>}
            </Field>
            <Unfold open={open === "passkeys"}>
              <PasskeysFold login={l} />
            </Unfold>
          </>
        )}
        {/* Its devices: a browser's, and this machine's own window's and ir's (本机登录). */}
        {(me?.public || me?.local) && (
          <>
            <Field label={t("devices.title")} onClick={flip("devices")} open={is("devices")}>
              <DevicesCount login={l} />
            </Field>
            <Unfold open={open === "devices"}>
              <DevicesFold login={l} />
            </Unfold>
          </>
        )}
        {me?.public && (
          <>
            <Field label={t("auth.title")} onClick={flip("auth")} open={is("auth")}>
              <AuthenticatorState login={l} />
            </Field>
            <Unfold open={open === "auth"}>
              <AuthenticatorFold login={l} />
            </Unfold>
          </>
        )}
        {(mine || (full && gh)) && (
          <>
            <Field label="GitHub" onClick={flip("github")} open={is("github")}>
              {gh ? <GitHubWho login={gh.login} avatar={gh.avatar} /> : <span className="text-ink-3">{t("manage.unbound")}</span>}
            </Field>
            <Unfold open={open === "github"}>
              <GitHubFold member={member} mine={mine} />
            </Unfold>
          </>
        )}
      </Block>
      {mine &&
        me?.bash &&
        !full &&
        bindings
          .filter((b) => b.member !== member)
          .map((b) => (
            <Block key={b.member} title={b.name}>
              <GitHubFold member={b.member} mine={false} />
            </Block>
          ))}
      {/* Its computers (kumo, 2026-12-02), each opening its detail; one's own ends in Lite Bash. */}
      {(computers.length > 0 || add) && (
        <Block title={t("manage.computers")}>
          <ComputerRows computers={computers} />
          {add && <AddComputerRow id={`computer-add:${l.id}`} />}
        </Block>
      )}
      {/* Its removal at its foot, never one's own (kumo, 2026-12-03: a trash key by the name was
          odd, and offered for oneself). */}
      {removable && <SureFoot label={t("apps.removeLogin")} sure={t("term.revokeSure")} run={() => void revoke(qc, l.id, l.name)} />}
    </div>
  );
}

/** A login's passkeys under their line: a new device's link first, then each one. */
function PasskeysFold({ login }: { login: Login }) {
  const { add } = usePasskeys(login);
  const mayBind = useQuery(devicesQ(login.id)).data?.mayBind;
  return (
    <div className="flex flex-col">
      <PasskeyList login={login} />
      {mayBind && <AddItemRow id={`passkey-add:${login.id}`} label={t("passkey.add")} onClick={() => void add()} />}
    </div>
  );
}


/** 新建 of Satori: a Satori Bot, an app made here by a name, its TOKEN for the Bot's adapter
 *  (kumo, 2026-12-02); made, its row chosen, its address and TOKEN shown there once (AppToken).
 *  done: the row made ("p:…"). */
function NewApp({ done }: { done: (row?: string) => void }) {
  const qc = useQueryClient();
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  // Its face, picked (and cropped) before it is made: given to it as it is made.
  const [face, setFace] = useState<{ blob: Blob; url: string } | null>(null);
  const pick = useFacePick(async (b) => setFace((old) => (old && URL.revokeObjectURL(old.url), { blob: b, url: URL.createObjectURL(b) })));
  const ready = !!name.trim();
  const make = async () => {
    if (!ready) return;
    setBusy(true);
    try {
      // A face still being cropped: as it is framed (not lost for want of 完成).
      const avatar = (await pick.finish()) ?? face?.blob;
      const tok = await api.makeApp(name.trim());
      if (avatar) await api.profile({ avatar }, tok.app.id).catch((e) => toast(t("term.avatar"), { error: true, description: errText(e) }));
      showSecret({ token: tok, at: HERE });
      await qc.invalidateQueries({ queryKey: ["apps"] });
      done(`p:${tok.app.id}`);
    } catch (e) {
      toast(t("manage.create"), { error: true, description: nameError(e) });
      setBusy(false);
    }
  };
  return (
    <form
      className="flex flex-col"
      onSubmit={(e) => {
        e.preventDefault();
        void make();
      }}
    >
      <Head avatar={<AvatarKey label={t("term.avatar")} onClick={pick.open} src={face?.url} name={name.trim() || "?"} size={40} />} name="Satori Bot" />
      {pick.crop}
      {pick.input}
      <Block>
        <Field label={t("term.name")}>
          <input autoFocus={fine()} value={name} maxLength={32} onChange={(e) => setName(e.target.value)} aria-label={t("term.name")} className="no-ring h-9 w-full min-w-0 rounded-md g-field px-2.5 text-sm" />
        </Field>
      </Block>
      <div className="flex justify-end gap-2 pt-3">
        <SecondKey onClick={() => done()}>{t("me.cancel")}</SecondKey>
        <MainKey type="submit" busy={busy} disabled={!ready}>
          {t("manage.create")}
        </MainKey>
      </div>
    </form>
  );
}

/** A box typed in on a field's line (新建's address and name). */
const FIELD_BOX = "no-ring h-9 w-full min-w-0 rounded-md g-field px-2.5 text-sm placeholder:text-ink-3";

type NewLinkProps = { done: (row?: string) => void };

function NewLinkPage({ done }: NewLinkProps) {
  const nav = useContext(Nav);
  return (
    <div className="flex flex-col">
      <Head
        name={t("link.add")}
        keys={<ConceptHint title={t("concept.linkAsk")} body={t("concept.linkDesc")} onOpenGuide={() => nav.guide?.("link")} />}
      />
      <NewLink done={done} />
    </div>
  );
}

function NewLink({ done }: NewLinkProps) {
  const qc = useQueryClient();
  const me = useMe().data;
  const canAdmin = isMaster(me) || !!me?.admin;
  const [url, setUrl] = useState("");
  const [busy, setBusy] = useState(false);
  const { chosen, rows: offerRows } = useOffers(undefined, undefined, useAgentAbout());
  const [mode, setMode] = useState<"one" | "two">("one");
  const [all, setAll] = useState(false);
  const [groups, setGroups] = useState<number[]>([]);
  const [initUsers, setInitUsers] = useState<MachineMember[]>([]);
  const [whoInput, setWhoInput] = useState("");
  const [roleInput, setRoleInput] = useState<"admin" | "user">(() => (canAdmin ? "admin" : "user"));
  const addInitUser = () => {
    const who = whoInput.trim();
    if (!who) return;
    const isAdmin = canAdmin && roleInput === "admin";
    const entry: MachineMember = { who, admin: isAdmin, bash: isAdmin, all: true };
    setInitUsers((prev) => [...prev.filter((u) => u.who !== who), entry]);
    setWhoInput("");
  };
  const ready = !!hostOf(url);
  const make = async () => {
    if (!ready || busy) return;
    setBusy(true);
    try {
      const l = await api.newLink({
        v: 2,
        url: address(url),
        offered: chosen,
        all,
        groups: all ? [] : groups,
        ...(mode === "two" ? { back: {} } : {}),
        ...(initUsers.length ? { users: initUsers } : {}),
      });
      await qc.invalidateQueries({ queryKey: ["apps"] });
      done(`k:${l.id}`);
    } catch (e) {
      toast(t("manage.create"), { error: true, description: errText(e) });
      setBusy(false);
    }
  };
  const modes: { value: "two" | "one"; label: string; desc: string; icon: LucideIcon; recommended?: boolean }[] = [
    { value: "one", label: t("link.oneWay"), desc: t("link.oneWayDesc"), icon: ArrowRight, recommended: true },
    { value: "two", label: t("link.twoWay"), desc: t("link.twoWayDesc"), icon: ArrowLeftRight },
  ];
  return (
    <form
      className="flex flex-col"
      onSubmit={(e) => {
        e.preventDefault();
        void make();
      }}
    >
      <Block title={t("link.connection")}>
        <Field label={t("manage.endpoint")}>
          <input autoFocus={fine()} value={url} onChange={(e) => setUrl(e.target.value)} aria-label={t("manage.endpoint")} placeholder="https://" inputMode="url" autoCapitalize="none" autoCorrect="off" spellCheck={false} className={FIELD_BOX} />
        </Field>
        <div className="flex flex-col gap-2 px-2 py-2">
          <span className="text-xs font-medium text-ink-2">{t("link.mode")}</span>
          <div role="radiogroup" aria-label={t("link.mode")} className="grid grid-cols-1 gap-2 sm:grid-cols-2">
            {modes.map((m) => {
              const Icon = m.icon;
              const on = mode === m.value;
              return (
                <button
                  key={m.value}
                  type="button"
                  role="radio"
                  aria-checked={on}
                  aria-label={m.label}
                  onClick={() => setMode(m.value)}
                  className={cn(
                    "g-press flex flex-col gap-1.5 rounded-xl border p-3 text-left transition-colors",
                    on ? "g-picked border-transparent" : "border-transparent hover:g-picked",
                  )}
                >
                  <div className="flex items-center gap-1.5">
                    <Icon size={14} aria-hidden className={on ? "text-ink" : "text-ink-3"} />
                    <span className={cn("text-sm font-medium", on ? "text-ink" : "text-ink-2")}>{m.label}</span>
                    {m.recommended && (
                      <span className="g-tag ml-auto rounded-sm px-1.5 text-[11px] leading-4.5 font-medium text-ink-2">
                        {t("link.recommended")}
                      </span>
                    )}
                  </div>
                  <p className="m-0 text-xs leading-5 text-ink-3">{m.desc}</p>
                </button>
              );
            })}
          </div>
        </div>
      </Block>
      <Block title={t("manage.shared")}>
        <PartLabel label="Agent" />
        {offerRows}
        <PartLabel label={t("link.groups")} />
        <LinkGroupPicker
          all={all}
          picked={groups}
          onChange={(next) => {
            setAll(next.all);
            setGroups(next.groups);
          }}
        />
      </Block>
      <Block title={t("link.initUsers")} note={t("groups.optional")}>
        {initUsers.map((u) => (
          <div key={u.who} className="flex min-h-9 items-center gap-2 px-2.5 text-sm">
            <span className="min-w-0 flex-1 truncate text-ink">{u.who}</span>
            <span className="shrink-0 text-xs text-ink-3">{tierLabel(u)}</span>
            <IconKey label={t("grant.takeOff")} onClick={() => setInitUsers((prev) => prev.filter((x) => x.who !== u.who))} className="size-7">
              <X size={14} />
            </IconKey>
          </div>
        ))}
        <div className="flex flex-wrap items-center gap-2 px-2.5 py-1">
          <input
            value={whoInput}
            onChange={(e) => setWhoInput(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && whoInput.trim()) {
                e.preventDefault();
                addInitUser();
              }
            }}
            placeholder={t("link.initUserHint")}
            aria-label={t("link.initUsers")}
            autoCapitalize="none"
            autoCorrect="off"
            spellCheck={false}
            className={cn(FIELD_BOX, "flex-1")}
          />
          {canAdmin && (
            <Pills
              label={t("access.tier")}
              value={roleInput}
              onChange={setRoleInput}
              options={[
                { value: "admin", label: t("access.admin") },
                { value: "user", label: t("access.user") },
              ]}
            />
          )}
          <SecondKey disabled={!whoInput.trim()} onClick={addInitUser}>
            <Plus size={14} />
          </SecondKey>
        </div>
      </Block>
      <div className="flex justify-end gap-2 pt-3">
        <SecondKey onClick={() => done()}>{t("me.cancel")}</SecondKey>
        <MainKey type="submit" busy={busy} disabled={!ready}>
          {t("manage.create")}
        </MainKey>
      </div>
    </form>
  );
}

/** This Iridium's name at the other, shown only on name collision retry. */
function AsBox({ value, set, hint }: { value: string; set: (v: string) => void; hint?: string }) {
  return <input value={value} maxLength={12} onChange={(e) => set(e.target.value)} placeholder={hint} aria-label={t("link.as")} autoCapitalize="none" autoCorrect="off" spellCheck={false} className={FIELD_BOX} />;
}

const address = (v: string) => (/^https?:\/\//i.test(v.trim()) ? v.trim() : `https://${v.trim()}`);
const hostOf = (v: string) => {
  try {
    return v.trim() ? new URL(address(v)).hostname : "";
  } catch {
    return "";
  }
};
const peerOf = (l: ServerLink, apps?: App[]) => (l.app ? apps?.find((a) => a.id === l.app) : undefined);

function LinkState({ l, peer }: { l: ServerLink; peer?: App }) {
  if (l.pairing === "pending" && (l.confirm || !l.code)) {
    return (
      <>
        <span className="size-1.5 shrink-0 g-breathe rounded-full bg-need" aria-hidden />
        {t("apps.pending")}
      </>
    );
  }
  if (l.pairing === "pending") {
    return (
      <>
        <span className="size-1.5 shrink-0 g-breathe rounded-full bg-need" aria-hidden />
        {t("confirm.pairCode", { code: l.code ?? "" })}
      </>
    );
  }
  if (l.pairing === "refused" && l.refusal === "name_taken") return <span className="truncate text-err">{t("link.takenThere", { name: l.as ?? "" })}</span>;
  if (l.pairing === "refused" && l.refusal === "bad_name") return <span className="truncate text-err">{t("link.badThere", { name: l.as ?? "" })}</span>;
  if (l.pairing) {
    const failed = l.pairing === "denied" || l.pairing === "expired" || l.pairing === "refused";
    return (
      <>
        <span className={cn("size-1.5 shrink-0 rounded-full", failed ? "bg-err" : "g-breathe bg-ink-4")} aria-hidden />
        {t(l.pairing === "denied" ? "github.denied" : l.pairing === "expired" ? "github.expired" : l.pairing === "refused" ? "link.refused" : "top.connecting")}
      </>
    );
  }
  if (l.on === false) return <>{t("manage.off")}</>;
  if (l.taken && l.takenOwn) return <span className="truncate text-err">{t("link.takenOwn", { name: l.name })}</span>;
  if (l.taken) return <span className="truncate text-err">{t("link.takenHere", { name: l.name })}</span>;
  if (peer?.old) return <span className="truncate text-err">{oldText(peer.old)}</span>;
  if (!l.connected) return <>{t(l.error ? "status.offline" : "top.connecting")}</>;
  return (
    <>
      <span className="size-1.5 shrink-0 rounded-full bg-run" aria-hidden />
      {t("link.connected")}
    </>
  );
}

function CopyConfirmKey({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <MainKey onClick={() => void navigator.clipboard.writeText(text).then(() => (setCopied(true), setTimeout(() => setCopied(false), 1800)))}>
      {copied ? <Check size={14} aria-hidden /> : <Copy size={14} aria-hidden />}
      <span>{copied ? t("msg.copied") : t("link.copyConfirm")}</span>
    </MainKey>
  );
}

/** Streamlined Link page (kumo #749): connection state & controls, outbound sharing summary
 *  (linking to 成员与 Bot › <peer> for permission/default config), inbound summary (linking to
 *  角色卡 › <peer> when roles are shared), read-only peer actors, and Delete Link. */
export function LinkDetail({ l, peer }: { l?: ServerLink; peer?: App; peerLogins?: Login[] }) {
  const nav = useContext(Nav);
  const me = useMe().data;
  const bash = adminBash(me);
  const manages = managesApps(me);
  const qc = useQueryClient();
  const appsData = useApps().data;
  const logins = appsData?.logins ?? [];
  const allApps = appsData?.apps ?? [];
  const source = useUpdate().data?.source;
  const shownGroups = useShownGroups();
  const [as, setAs] = useState(l?.as ?? "");
  const [latest, setLatest] = useState<{ source: ServerLink; value: ServerLink }>();
  const pendingPatch = useRef(0);
  const scope = l ? (latest?.source === l ? latest.value : l) : undefined;
  const peerName = peer?.name || l?.name || "";
  const face = useFacePick((b) => (peer ? api.profile({ avatar: b }, peer.id).then(() => qc.invalidateQueries({ queryKey: ["apps"] })) : Promise.resolve()));
  const again = () =>
    l &&
    void api.pairLink(l.id, as.trim() && as.trim() !== l.as ? as.trim() : undefined).then(
      () => qc.invalidateQueries({ queryKey: ["apps"] }),
      (e) => toast(t("public.retry"), { error: true, description: errText(e) }),
    );
  const removeOutgoing = () =>
    l &&
    void api.removeLink(l.id).then(
      () => qc.invalidateQueries({ queryKey: ["apps"] }),
      (e) => toast(t("apps.delete"), { error: true, description: errText(e) }),
    );
  const patch = (p: Parameters<typeof api.patchLink>[1]) => {
    if (!l || !scope) return;
    const prev = latest;
    setLatest({ source: l, value: { ...scope, ...p } as ServerLink });
    pendingPatch.current += 1;
    void api.patchLink(l.id, p).then(
      (value) => {
        pendingPatch.current -= 1;
        if (pendingPatch.current === 0) {
          setLatest({ source: l, value });
          return qc.invalidateQueries({ queryKey: ["apps"] });
        }
      },
      (e) => {
        pendingPatch.current -= 1;
        if (pendingPatch.current === 0) setLatest(prev);
        toast(t("guest.failed"), { error: true, description: errText(e) });
      },
    );
  };
  const offered = (scope?.offered ?? []).map((o) => o.agent).filter((a): a is Agent => !!a);
  const outFolders = shownGroups.filter((g) => (scope?.groups ?? []).includes(g.id));
  const peerHasRoles = !!peer && rolePeers(allApps).some((p) => p.id === peer.id);
  useEffect(() => {
    if (l?.confirm) ask("confirm-link", l.id);
  }, [l?.confirm, l?.id]);
  const ended = !!l?.pairing && l.pairing !== "pending" && l.pairing !== "asking";
  const nameConflict = l?.pairing === "refused" && (l.refusal === "name_taken" || l.refusal === "bad_name");
  const received = peer?.received;
  const people = logins.filter(ofWeb);
  const localLabel = (id: string) => {
    if (!me) return id;
    if (id === me.node + "/*") return t("link.localEveryone");
    return people.find((x) => me.node + "/" + x.id === id)?.name ?? id;
  };
  const shared = !!scope && !l?.pairing;
  const on = !!scope?.on;
  const connected = l ? on && (!!l.connected || !!peer?.online) : !!peer?.online;

  return (
    <div className="flex flex-1 flex-col">
      <Head
        avatar={
          peer ? (
            <span className={cn("inline-flex shrink-0 rounded-full transition-[opacity,filter] duration-(--dur-2)", !connected && "opacity-50 grayscale")}>
              {me?.admin ? (
                <AvatarKey label={t("term.avatar")} onClick={face.open} src={peer.avatar} name={peer.name} size={40} />
              ) : (
                <Avatar src={peer.avatar} name={peer.name} size={40} />
              )}
            </span>
          ) : (
            <Pending size={40} />
          )
        }
        name={peer ? <Name id={peer.id} name={peer.name} fixed={!me?.admin} /> : l?.name ?? ""}
        figures={
          <>
            {l ? (
              <span className="flex items-center gap-1.5"><LinkState l={l} peer={peer} /></span>
            ) : peer ? (
              <span className="flex items-center gap-1.5"><PeerSeen a={peer} /></span>
            ) : null}
            {peer?.version && <span>{peer.version}</span>}
          </>
        }
        keys={<ConceptHint title={t("concept.linkAsk")} body={t("concept.linkDesc")} onOpenGuide={nav.guide ? () => nav.guide?.("link") : undefined} />}
      />
      {face.crop}
      {face.input}

      {l?.pairing === "pending" && (l.confirm || l.code) && (
        <Block title={t("link.confirm")}>
          {l.confirm ? (
            <>
              <p className="m-0 px-2.5 pb-2 text-xs leading-5 text-ink-3">{t("link.pendingConfirmGuide")}</p>
              <code className="no-bar mx-2.5 block overflow-x-auto px-3 py-1.5 font-mono text-xs leading-5 whitespace-nowrap text-ink-2 shadow-[inset_2px_0_0_var(--edge)] select-all">
                {l.confirm}
              </code>
              <div className="flex flex-wrap items-center gap-2 px-2.5 pt-3 pb-1">
                <CopyConfirmKey text={l.confirm} />
                <a href={l.confirm} target="_blank" rel="noopener noreferrer" className={cn(KEY, "g-tag text-ink-2 hover:text-ink")}>
                  <span>{t("link.openConfirm")}</span>
                  <ArrowUpRight size={14} aria-hidden />
                </a>
              </div>
            </>
          ) : (
            l.code && (
              <>
                <p className="m-0 px-2.5 pb-2 text-xs leading-5 text-ink-3">{t("link.pendingGuide")}</p>
                <div className="flex items-center gap-3 px-2.5 py-1">
                  <span className="font-mono text-2xl font-semibold tracking-[0.2em] text-ink tabular-nums select-all">{l.code}</span>
                  <CopyKey text={l.code} />
                </div>
              </>
            )
          )}
        </Block>
      )}

      {(l || (peer && bash && !!source)) && (
        <Block title={t("link.connection")}>
          {l && (
            <Field label={t("manage.endpoint")}>
              {l.url ? (
                <>
                  <span className="min-w-0 truncate font-mono text-xs text-ink-2 select-all">{l.url}</span>
                  <CopyKey text={l.url} />
                </>
              ) : (
                <span className="text-ink-3">{t("link.dialsIn")}</span>
              )}
            </Field>
          )}
          {l?.pairing === "pending" && scope && (
            <>
              <Field label="Agent">
                <span className={cn("truncate text-sm", offered.length ? "text-ink" : "text-ink-3")}>
                  {offered.length ? offered.map(agentName).join("、") : t("manage.none")}
                </span>
              </Field>
              <Field label={t("link.groups")}>
                <span className={cn("truncate text-sm", scope.all || scope.groups?.length ? "text-ink" : "text-ink-3")}>
                  {scope.all ? t("link.groupsAll") : scope.groups?.length ? t("manage.count", { n: scope.groups.length }) : t("link.groupsNone")}
                </span>
              </Field>
            </>
          )}
          {l && (
            <Unfold open={ended}>
              <Field label={t("manage.pairing")}>
                <LinkState l={l} peer={peer} />
                {bash && (
                  <IconKey label={t("public.retry")} onClick={again} className="size-8">
                    <RefreshCw size={15} />
                  </IconKey>
                )}
              </Field>
              {bash && nameConflict && (
                <Field label={t("link.as")}>
                  <AsBox value={as} set={setAs} hint={l.as} />
                </Field>
              )}
              {l.pairing === "refused" && !nameConflict && l.error && <p className="m-0 px-2 text-xs break-words text-err">{l.error}</p>}
            </Unfold>
          )}
          {peer && bash && !!source && <SyncSwitch app={peer.id} />}
        </Block>
      )}

      {l && scope && shared && (
        <Block
          title={<LinkWay text={t("link.dirOut", { name: peerName })} mark={t("link.sharing")} />}
          end={bash ? <Switch label={t("machines.on")} on={on} onChange={(v) => patch({ on: v })} /> : <span className="text-[11px] text-ink-3">{on ? t("manage.on") : t("manage.off")}</span>}
        >
          {/* Off: what it would share stays, faint. Full permission & default config live in 成员与 Bot. */}
          {/* What it shares is set on its 全部账号 card (成员与 Bot): here, one line of it. */}
          <div inert={!on || undefined} className={cn("flex flex-col transition-opacity duration-(--dur-2)", !on && "opacity-45")}>
            <Field label={t("settings.membersAndBots")} {...(manages && nav.jump ? { onClick: () => nav.jump?.(`m:${l.id}`) } : {})}>
              <Summary row={{ admin: false, all: !!scope.all, guilds: outFolders.map((g) => g.id), harness: offered, shareLink: false }} kinds={AGENTS} groups={shownGroups.length} />
            </Field>
          </div>
        </Block>
      )}

      {peer && received && (
        <Block title={<LinkWay text={t("link.dirIn", { name: peer.name })} mark={t("link.sharedHere")} />}>
          <div className={cn("flex flex-col transition-[opacity,filter] duration-(--dur-2)", !connected && "opacity-55 grayscale")}>
            <PartLabel label="Harness" />
            <div className="flex flex-wrap gap-1.5 px-2.5 pb-1">
              {(received.offered ?? []).length ? (received.offered ?? []).map((k) => <KindChip key={k} kind={k} on />) : <span className="text-sm text-ink-3">{t("manage.none")}</span>}
            </div>
            <PartLabel label={t("link.groups")} />
            <LinkGroupStrip all={received.all} folders={received.folders} />
            {peerHasRoles && nav.jump && (
              <Field label={t("link.sharedRoles")} onClick={() => nav.jump?.(`r:${peer.id}`)}>
                <span className="truncate text-ink-3">{t("link.viewRoles")}</span>
              </Field>
            )}
            <PartLabel label={t("link.localUsers")} />
            {received.users.length > 0 ? (
              received.users.map((r) => (
                <Field key={r.who} label={localLabel(r.who)}>
                  <Summary row={{ ...rowOf(r)!, harness: r.harness ?? (received.offered ?? []), all: !!(r.all || (r.harness == null && r.admin)) }} kinds={(received.offered ?? []) as string[]} groups={received.folders?.length ?? 0} lead={r.admin ? t("members.manage") : undefined} />
                </Field>
              ))
            ) : (
              <div className="px-2.5 py-2 text-sm text-ink-3">{t("manage.none")}</div>
            )}
          </div>
        </Block>
      )}

      {peer && !l?.pairing && me?.admin && <PeerActors node={peer.id} enabled={peer.online} />}

      {l ? (
        bash && (
          <div className={cn(l.pairing && "mt-2 shadow-[inset_0_1px_0_var(--edge)]")}>
            <SureFoot label={t("apps.delete")} sure={t("term.revokeSure")} run={removeOutgoing} />
          </div>
        )
      ) : (
        peer && me?.admin && <SureFoot label={t("apps.delete")} sure={t("term.revokeSure")} run={() => void revoke(qc, peer.id, peer.name)} />
      )}
    </div>
  );
}

/** A Link part's title: its way (本机 → otae), what it is faint after it. */
function LinkWay({ text, mark }: { text: string; mark: string }) {
  return (
    <>
      <span className="min-w-0 truncate">{text}</span>
      <span className="shrink-0 font-normal text-ink-4">{mark}</span>
    </>
  );
}

/** 我的账号 (docs/link.md "账号绑定"): this login's pair with a login of the peer, once bound: its
 *  row (解绑 at its right, pressed twice), whose name and whose face it shows (one setting, the
 *  same on both nodes; the only place to choose). Not bound, there all the same (kumo #460: else no
 *  one knows it can): 未绑定 and 绑定, the peer's people to pick from in place (BindPicker), for a
 *  person signed in here on the web (as the roster's 这是我); none of them known here, where to
 *  (在 {peer} 的 Link 页绑定, ↗ its settings where its address is known); asked, 待 {peer} 确认. */
/** 我的账号 (docs/link.md "账号绑定"; kumo #739, #858): one card, one's own, a line for each other
 *  Iridium: bound (whom, 已绑定 N, 解绑, whose name and face are shown), waiting, or 绑定. */
function MyAccounts({ peers }: { peers: { peer: App; url?: string; people: Login[] }[] }) {
  const me = useMe().data;
  const binds = useBinds().filter((x) => x.here === me?.id);
  if (!me || !peers.length || (!me.web && !binds.length)) return null;
  const bound = peers.filter(({ peer }) => binds.some((b) => b.peer === peer.id && b.state === "bound"));
  return (
    <Block title={t("bind.account")}>
      <FoldCard
        head={
          <>
            <Avatar src={me.avatar} name={me.name} size={32} pattern={me.id} />
            <span className="flex min-w-0 flex-1 flex-col">
              <span className="truncate text-sm leading-5">{me.name}</span>
              <span className="no-bar flex h-[18px] items-center gap-2 overflow-x-auto text-[11.5px] whitespace-nowrap text-ink-3">
                <span>{bound.length > 0 ? t("bind.boundTo", { names: bound.map(({ peer }) => peer.name).join(" ") }) : t("bind.unbound")}</span>
              </span>
            </span>
          </>
        }
      >
        {peers.map(({ peer, url, people }) => (
          <PeerBindLine key={peer.id} peer={peer} people={people} {...(url ? { url } : {})} />
        ))}
      </FoldCard>
    </Block>
  );
}

/** 我的账号's line for one other Iridium. */
function PeerBindLine({ peer, people, url }: { peer: App; people: Login[]; url?: string }) {
  const me = useMe().data;
  const own = useApps().data?.ownName ?? "";
  const binds = useBinds().filter((x) => x.here === me?.id && x.peer === peer.id);
  const b = binds.find((x) => x.state === "bound");
  const sent = binds.find((x) => x.state === "sent");
  const sure = useSure(() => b && void api.dropBind(b.there).catch((e) => toast(t("guest.failed"), { error: true, description: errText(e) })));
  if (!me) return null;
  const head = (end: ReactNode) => (
    <div className="flex h-10 items-center gap-2.5">
      <span className={cn("inline-flex shrink-0 rounded-full transition-[opacity,filter] duration-(--dur-2)", !peer.online && "opacity-50 grayscale")}>
        <PeerFace src={peer.avatar} id={peer.id} name={peer.name} size={22} />
      </span>
      <span className={cn("min-w-0 flex-1 truncate text-sm", !peer.online && "text-ink-3")}>{peer.name}</span>
      {end}
    </div>
  );
  if (!b) {
    if (!me.web || !me.login) return null;
    const there = url ? url.replace(/\/+$/, "") + (sent ? "/#/settings/requests" : "/#/settings") : "";
    const out = there && (
      <a href={there} target="_blank" rel="noopener noreferrer" aria-label={peer.name} className={cn(KEY, "grid size-7 place-items-center px-0 text-ink-3 hover:text-ink")}>
        <ArrowUpRight size={14} aria-hidden />
      </a>
    );
    const pick: BindTo[] = people.filter((l) => isPersonLogin(peer.id, l.id)).map((l) => ({ there: peer.id + "/" + l.id, name: l.name, ...(l.avatar ? { avatar: l.avatar } : {}), node: peer.name }));
    return head(
      <>
        <span className="truncate text-xs text-ink-3">{sent ? t("bind.waiting", { node: sent.peerName || peer.name }) : pick.length ? t("bind.unbound") : t("bind.thereShort")}</span>
        {sent || !pick.length ? (
          out
        ) : (
          <BindPicker people={pick}>
            {(props) => (
              <button type="button" {...props} className={cn(KEY, "data-popup-open:g-picked")}>
                {t("bind.start")}
              </button>
            )}
          </BindPicker>
        )}
      </>,
    );
  }
  const sides = [
    { value: me.node, label: own || me.node },
    { value: b.peer, label: b.peerName },
  ];
  const set = (looks: { nameNode?: string; faceNode?: string }) => void api.bindLooks({ there: b.there, ...looks }).catch((e) => toast(t("guest.failed"), { error: true, description: errText(e) }));
  return (
    <>
      {head(
        <>
          <span className="truncate text-xs text-ink-2">{b.thereName}</span>
          <button type="button" onClick={sure.press} onBlur={sure.disarm} className={cn(KEY, "text-err", sure.armed && "g-picked")}>
            {sure.armed ? t("bind.unbindSure") : t("bind.unbind")}
          </button>
        </>,
      )}
      <div className="flex h-8 items-center gap-2.5 pl-8">
        <span className="min-w-0 flex-1 truncate text-xs text-ink-2">{t("bind.name")}</span>
        <Pills label={t("bind.name")} value={b.nameNode || me.node} onChange={(nameNode) => set({ nameNode })} options={sides} />
      </div>
      <div className="flex h-8 items-center gap-2.5 pl-8">
        <span className="min-w-0 flex-1 truncate text-xs text-ink-2">{t("bind.face")}</span>
        <Pills label={t("bind.face")} value={b.faceNode || me.node} onChange={(faceNode) => set({ faceNode })} options={sides} />
      </div>
    </>
  );
}

/** One line to copy: its name and copy key, the text under it on one line (sideways when long),
 *  as an invite's link is drawn. */
function CopyLine({ label, text, secret, keys }: { label: string; text: string; secret?: boolean; keys?: ReactNode }) {
  return (
    <>
      <Field label={label}>
        <span className="flex-1" />
        <CopyKey text={text} />
        {keys}
      </Field>
      <code data-secret={secret ? "" : undefined} className="no-bar block overflow-x-auto shadow-[inset_1px_0_0_var(--edge)] px-3 py-2 font-mono text-xs leading-5 whitespace-nowrap text-ink select-all">
        {text}
      </code>
    </>
  );
}

/** An app's address and TOKEN (kumo, 2026-12-02: a Bot fills them in its Satori adapter): the
 *  address always, the public origin when there is one, else this page's; the TOKEN only as it was
 *  just made or renewed, once (the server keeps none to show); 重新生成 as a SureKey. */
function AppToken({ a }: { a: App }) {
  const secret = useSecret();
  const origin = usePublic()?.origin || location.origin;
  const tok = secret && "token" in secret && secret.at === HERE && secret.token.app.id === a.id ? secret.token.token : "";
  const renew = () =>
    void api.renewAppToken(a.id).then(
      (r) => showSecret({ token: { app: a, token: r.token }, at: HERE }),
      (e) => toast(t("manage.renewToken"), { error: true, description: errText(e) }),
    );
  const key = (
    <SureKey label={t("manage.renewToken")} sure={t("manage.renewSure")} run={renew} className="size-8">
      <RefreshCw size={15} />
    </SureKey>
  );
  return (
    <Block>
      <CopyLine label={t("manage.endpoint")} text={origin} />
      {tok ? (
        <>
          <CopyLine label={t("manage.token")} text={tok} secret keys={key} />
          <p className="m-0 pt-1 text-xs text-ink-3">{t("manage.once")}</p>
        </>
      ) : (
        <Field label={t("manage.token")}>
          <span className="flex-1 text-right text-ink-3">{t("manage.linkHidden")}</span>
          {key}
        </Field>
      )}
    </Block>
  );
}

export function AppDetail({ a, logins }: { a: App; logins: Login[] }) {
  const me = useMe().data;
  const qc = useQueryClient();
  const face = useFacePick((b) => api.profile({ avatar: b }, a.id).then(() => qc.invalidateQueries({ queryKey: ["apps"] })));
  const [saving, setSaving] = useState(false);
  const external = !a.host && !a.web && !isComputer(a) && a.type !== "iridium";
  const toggleManaged = async (on: boolean) => {
    setSaving(true);
    try {
      await write("PUT", "/v1/internal/apps/" + encodeURIComponent(a.id) + "/managed-logins", { on });
      await qc.invalidateQueries({ queryKey: ["apps"] });
    } catch (error) {
      toast(errText(error), { error: true });
    } finally {
      setSaving(false);
    }
  };
  return (
    <div className="flex flex-1 flex-col">
      <Head
        avatar={
          <span className={cn("inline-flex shrink-0 rounded-full transition-[opacity,filter] duration-(--dur-2)", !a.online && "opacity-50 grayscale")}>
            {me?.admin ? <AvatarKey label={t("term.avatar")} onClick={face.open} src={a.avatar} name={a.name} size={40} /> : <Avatar src={a.avatar} name={a.name} size={40} />}
          </span>
        }
        name={<Name id={a.id} name={a.name} fixed={!me?.admin} />}
        figures={a.type === "iridium" ? undefined : <PeerSeen a={a} />}
      />
      {face.crop}
      {face.input}
      {me?.admin && <AppToken a={a} />}
      {me?.admin && external && <Block>
        <Field label={t("apps.managedLogins")}>
          <Switch label={t("apps.managedLogins")} on={!!a.managedLogins} disabled={saving} onChange={(on) => void toggleManaged(on)} />
        </Field>
        <p className="m-0 px-2.5 text-xs text-ink-3">{t("apps.managedLoginTrust")}</p>
      </Block>}
      {me && adminBash(me) && a.type !== "iridium" && <BotSettings app={a.id} who={me.id} />}
      {/* One login: the app is one bot, its face and name the head's (kumo, 2026-12-02). Several
          (an app that brought them): each a row, its face changed by pressing it, removed by its
          trash key. */}
      {me?.admin && (logins.length > 1 || external && logins.some((l) => l.approvedAt)) && (
        <Block title={t("manage.logins")}>
          {logins.map((l) => (
            <AppLoginRow key={l.id} a={a} l={l} />
          ))}
        </Block>
      )}
      {/* An Iridium that is an app here is a Link; a Bot is an app (kumo, 2026-12-08). */}
      {me?.admin && <SureFoot label={t(a.type === "iridium" ? "apps.delete" : "apps.deleteApp")} sure={t("term.revokeSure")} run={() => void revoke(qc, a.id, a.name)} />}
    </div>
  );
}

/** When an app was last seen; another Iridium's refused as of another version, that (App.old). */
function PeerSeen({ a }: { a: App }) {
  if (a.old) return <span className="truncate text-err">{oldText(a.old)}</span>;
  return <Seen online={a.online} at={a.lastSeenAt || a.createdAt || 0} />;
}

/** Another Iridium's release, as its link's hello said (App.version). */

function AppLoginRow({ a, l }: { a: App; l: Login }) {
  const qc = useQueryClient();
  const me = useMe().data;
  const member = loginID(l, [a]);
  const external = a.type !== "iridium" && !isComputer(a);
  const editable = external && !!l.approvedAt && canEditAccess(me, member, l);
  const face = useFacePick((b) => api.loginFace(a.id, l.id, b).then(() => qc.invalidateQueries({ queryKey: ["apps"] })));
  return (
    <>
      <ItemRow
        id={`${a.id}/${l.id}`}
        face={<AvatarKey label={t("term.avatar")} onClick={face.open} src={l.avatar} name={l.name} size={FACE} pattern={personPattern(loginID(l, [a]))} />}
        name={<span className="truncate">{l.name}</span>}
        line={<Seen online={l.online} at={l.lastSeenAt || l.createdAt || 0} />}
        end={external && <>
          {!!l.approvedAt && <AccessPopover machine="host" who={member} value={l} tiers={editable} disabled={!editable}>
            {({ triggerProps }) => <button type="button" {...triggerProps} className={TIER_KEY}>{tierLabel(l) || t("access.none")}</button>}
          </AccessPopover>}
          {(isMaster(me) || !!me?.admin) ? <SureKey label={t("apps.removeLogin")} sure={t("term.revokeSure")} run={() => void revoke(qc, `${a.id}/${l.id}`, l.name)} className="size-8">
            <Trash2 size={15} />
          </SureKey> : <span className="size-8 shrink-0" aria-hidden />}
        </>}
      />
      {face.crop}
      {face.input}
    </>
  );
}

// --- 电脑 ---

/** The computers, the host first: each pairing one of its own (docs/node.md "名字"). */
function useComputers(): App[] {
  const apps = useApps().data?.apps ?? [];
  return [...apps.filter((a) => a.host), ...apps.filter((a) => !a.host && isComputer(a))];
}

const osName = (m?: Computer) => (m?.os ? (systems[m.os] ?? m.os) : "");

/** Computers as rows of a detail (a person's, Iridium's): face, name, online or last seen and the
 *  system, no version (docs/前端设计规范.md "电脑列表"); pressed, its detail. */
function ComputerRows({ computers, owners }: { computers: App[]; owners?: boolean }) {
  return computers.map((a) => <ComputerRow key={a.id} a={a} owner={owners} />);
}

/** A computer's row; pressed, its page. owner: whose it is in its line (电脑's list, everyone's). */
function ComputerRow({ a, owner }: { a: App; owner?: boolean }) {
  const nav = useContext(Nav);
  const qc = useQueryClient();
  return (
    <ItemRow
      id={`computer:${a.id}`}
      face={<ComputerFace a={a} size={FACE} />}
      name={<span className={cn("truncate", !a.host && !a.online && "text-ink-3")}>{a.host ? "Iridium" : a.name}</span>}
      line={
        <>
          {!a.host && <Seen online={a.online} at={Math.max(a.computer?.seenAt ?? 0, a.lastSeenAt ?? 0) || a.createdAt || 0} />}
          
          <span>{osName(a.computer)}</span>
          {owner && a.owner && <span>{a.owner.name}</span>}
          {!!a.users?.length && <span>{t("share.count", { n: a.users.length })}</span>}
        </>
      }
      end={<ChevronRight size={15} className="shrink-0 text-ink-4" />}
      onClick={() => nav.open(`c:${a.id}`)}
      extra={a.host ? undefined : ahead(() => void qc.prefetchQuery(accessQ(a.id)))}
    />
  );
}

export function ComputerDetail({ a }: { a: App }) {
  const qc = useQueryClient();
  const nav = useContext(Nav);
  const me = useMe().data;
  const { joined } = useApps().data ?? {};
  const grant = useGrant(a);
  const [folders, setFolders] = useState(false);
  // Command lines as asked, till what the computer says comes back (a yes there takes a while).
  const [shellAsked, setShellAsked] = useState<boolean | null>(null);
  const face = useFacePick((b) => api.profile({ avatar: b }, a.id).then(() => qc.invalidateQueries({ queryKey: ["apps"] })));
  const hostFace = useFacePick((b) => api.serverFace(b), t("apps.serverFace"));
  const m = a.computer;
  // Personal computers are strictly locked to their single owner.
  const owns = !!me?.login && a.owner?.id === me.login;
  const may = !a.host && owns;
  const roots = m?.roots?.length ? m.roots.join("、") : t("grant.allFolders");
  const setShell = async (on: boolean) => {
    setShellAsked(on);
    await grant({ shell: on });
    setShellAsked(null);
  };
  return (
    <div className="flex flex-1 flex-col">
      <Head
        avatar={
          a.host ? (
            <Tip label={t("apps.serverFace")}>
              <button type="button" aria-label={t("apps.serverFace")} onClick={hostFace.open} className="face-o group g-press grid shrink-0 rounded-full">
                <ServerFace size={40} over={<FaceChangeOver size={40} />} />
              </button>
            </Tip>
          ) : (
            <span className={cn("inline-flex shrink-0 rounded-full transition-[opacity,filter] duration-(--dur-2)", !a.online && "opacity-50 grayscale")}>
              {may ? (
                <AvatarKey label={t("term.avatar")} onClick={face.open} src={a.avatar} name={a.name} size={40} icon={Monitor} />
              ) : (
                <Avatar src={a.avatar} name={a.name} size={40} icon={Monitor} />
              )}
            </span>
          )
        }
        name={a.host ? "Iridium" : <Name id={a.id} name={a.name} fixed={!may} />}
        figures={
          <>
            {a.id === me?.app && !a.host && <span>{t("term.this")}</span>}
            {!a.host && (
              <span className="flex items-center gap-1.5">
                <Seen online={a.online} at={Math.max(m?.seenAt ?? 0, a.lastSeenAt ?? 0) || a.createdAt || 0} />
              </span>
            )}
            {m?.latency ? <span>{m.latency} ms</span> : null}
            <span>{osName(m)}</span>
            {m?.stale && <span>{t("computer.stale", { v: m.stale })}</span>}
          </>
        }
      />
      {face.crop}
      {hostFace.crop}
      {face.input}
      {hostFace.input}
      <Block>
        {m && m.agents.length > 0 && (
          <AgentLines>
            {m.agents.map((x) => (
              <AgentLine key={x.agent} a={x.agent} />
            ))}
          </AgentLines>
        )}
        {!a.host && m && owns && (
          <>
            <Field label={t("apps.shell")}>
              <Switch label={t("apps.shell")} on={shellAsked ?? !!m.shell} onChange={(on) => void setShell(on)} />
            </Field>
            <Field label={t("manage.folders")} onClick={() => setFolders((o) => !o)} open={folders}>
              <span className="min-w-0 truncate">{roots}</span>
            </Field>
            <Unfold open={folders}>
              <ComputerFolders a={a} m={m} grant={grant} />
            </Unfold>
          </>
        )}
      </Block>
      <TermRows computer={a.id} may={mayShell(a, me)} />
      {/* Who may use it: the one roster (machineroster.tsx), this Iridium's or the computer's own. */}
      {(a.host ? !!me?.admin : !!m) && (
        <Block title={t("link.whoUses")}>
          {a.host ? <HostRoster open={(id) => nav.open(`l:${id}`)} /> : <MachineRoster machine={a.id} manage={owns} />}
        </Block>
      )}
      {a.host && <JoinedRows list={joined ?? []} />}
      {may && (
        <SureFoot label={t("apps.deleteComputer")} sure={t("term.revokeSure")} run={() => void revoke(qc, a.id, a.name)} />
      )}
    </div>
  );
}

// --- Agent ---


