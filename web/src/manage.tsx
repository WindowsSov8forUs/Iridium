// Settings keeps the same navigation order on the wide sidebar and the
// narrow rail. Each machine is a top-level destination with its own key.
import { Dialog } from "@base-ui/react/dialog";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import {
  ArrowUp,
  ArrowUpRight,
  BookOpen,
  Bot,
  Check,
  ChevronLeft,
  ChevronRight,
  Clock,
  Copy,
  Cpu,
  Database,
  FileCode2,
  HardDrive,
  Inbox,
  KeyRound,
  Shirt,
  Link2,
  Monitor,
  MonitorSmartphone,
  Palette,
  PencilLine,
  RefreshCw,
  Server,
  ShieldCheck,
  Trash2,
  type LucideIcon,
  UserPlus,
  Users,
  VenetianMask,
  Paperclip,
} from "lucide-react";
import { createContext, Fragment, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { AppDownloadPage } from "./appsettings";
import { accessQ, HostRoster, isPersonLogin, linkAccessQ, MachineMembers, membersAhead, peerLoginsQ, rosterAhead } from "./machineroster";
import { ask, needsAppUpgrade, tellTint, useApp } from "./irapp";
import { install, useInstall } from "./install";
import { useApi } from "./api/useapi";
import { TypeBot, type ActorInfo, type ActorList, type Agent, type AgentQuota, type App, type Apps, type Bind, type Binds, type Computer, type ExecAgent, type Joined, type LinkDirectPatch, type LinkDirectSettings, type Login, type Me, type Need, type PeerGrant, type PendingInvite, type Phone, type QuotaLimit, type SecretInfo, type Settings, type ServerLink, type Color, type Appearance } from "./api/types.gen";
import { QuotaLimitSlider } from "./chat/effort";
import { AddComputer, ComputerFolders, joinCodeAhead, clock, ofWeb, PasskeyList, passkeysQ, Rename, usePasskeys, revoke, systems, useFacePick, useGrant } from "./apps";
import { MainKey, SecondKey } from "./card";
import { ConfirmCard, ConnectCard, useHeldConfirms } from "./confirms";
import { deleteSecret, SecretsPane, secretLine, useMasterOf } from "./credentials";
import { adminBash, isMaster, manages as managesApps, NO_ME, phonesAhead, useAgents, useApps, useCUAccess, useMe, useSettings, useUpdate } from "./data";
import { modeName } from "./modes";
import { Pills } from "./pills";
import { setTint, type Tint, useTint } from "./tint";
import { ColorDots, Marked } from "./colors";
import { mayShell } from "./tty/open";
import { TermRows } from "./tty/rows";
import { DevicesCount, DevicesFold, devicesQ } from "./devices";
import { AddItemRow, Disc, ItemRow, Seen } from "./itemrow";
import { AddPhonePage, PhoneDetail, PhonesBlock, useManageablePhoneComputers, usePhonesList } from "./phones";
import { BetaSwitch, SyncSwitch, SignOut, UpdateItem } from "./system";
import { bindGitHubsQ, GitHubChoice, GitHubFold, githubsDiffer, GitHubWho, githubQ, useOwn } from "./github";
import { GuidePage, GuideTopicPage } from "./guide";
import type { GuideTopicId } from "./guidetopics";
import { t, useLang } from "./i18n";
import { PublicAccessView, publicQ, seesPublic, usePublic } from "./publicaccess";
import { MemberGrant } from "./linkgrant";
import { Block, Field, KEY, PartLabel, SureFoot, Unfold } from "./rows";
import { SEG_ON } from "./segmented";
import { ProgramRow, programNewer, programSource, useAddonCheck, usePrograms } from "./programrow";
import type { Program } from "./programs";
import { planName, useQuota, windowName } from "./quota";
import { StorageRows, storageAhead } from "./storage";
import { ahead, useAhead } from "./prefetch";
import { go, openHome, type SettingsTab } from "./route";
import { rolePeers, rolesAheadAt, useAppearances } from "./libraries";
import { Choose } from "./choose";
import { onRolesOpen, roleShown, showRole } from "./rolesopen";
import { RoleBoard } from "./roleboard";
import { ReserveBlock } from "./reserve";
import { secretNow, showSecret, useSecret } from "./secrets";
import { SecretHere } from "./secret";
import { useComputers, useSettingsSight } from "./settingssight";
import { getCarried, setCarried, useApplied, useConfirms } from "./store";
import { errText, failed, nameError, toast } from "./toast";
import { writeText } from "./clipboard";
import { AGENTS, Avatar, AvatarKey, Bars, CopyKey, FaceChangeOver, IconKey, Logo, PHONE, PeerFace, ServerFace, SureKey, Switch, TerminalIcon, Tip, agentName, ago, cn, fine, useMedia, usePhone, useSure } from "./ui";
import { useQuery } from "./api/query";
import { BindPicker, type BindTo, canEditAccess, ChannelPicker, GroupChip, useShownGroups } from "./guest";
import { actorsQ } from "./actors";
import { AccessRights, FoldCard, grantOfRow, inviteRow, keepInviteRow, KindChip, LinkMembers, LocalMembers, Rights, RunPill, useLinkPeople, type Row } from "./members";
import { ComputerFace, LINK_COLOR, computerModLocks, isDesktopAppComputer, isLiteScriptComputer, isNoFSRoots, isStandbyComputer } from "./machines";
import { LinkTag, ModBar } from "./modbar";
import { CacheTotal } from "./device/total";
import { CacheRows } from "./device/page";
import { ahead as cacheAhead } from "./device/state";
import { DeviceKey } from "./profile";
import { LangSwitch, ThemeSwitch, type ThemePref } from "./me";
import { FaceShapeRows, SizeRows } from "./looks";
import { FlavorSettings } from "./flavor-settings";
import { packsAhead } from "./packshelf";
import { MyScene, useGround } from "./packs";
import { setMenuKey, useMenuKey } from "./menukey";
import { barCU, barInvite, barLink, barLog, barSplitFaces, barTerm, barTimeline } from "./topbar";
import { setQuickQuote, useQuickQuote } from "./quickquote";
import { setCUScreenAuto, useCUScreenAuto } from "./chat/channel/custream";
import { sidebarMode, type SidebarMode } from "./sidebarmode";
import { setSidebarOverview } from "./sidebarzoom";
import { oldText } from "./nodebadge";
import { waveLeaf } from "./wavehue";
import { orderByLink, placeLink, saveLinkOrder } from "./linkorder";
import { useServer } from "./at";
import { InvitePeerRights, LocalNodeHead, peerMembersAhead } from "./peermembers";
import { useMoves } from "./motion";
import { listDrop, type Edge } from "./reorder";
import { DropLine, useRowDrag } from "./rowdrag";
import { appPrefix, loginID, personPattern, useBinds } from "./who";
import { NavGroup, NavRow, SettingsBar, UNDER_BAR } from "./setnav";
import { cell, settingsSlot } from "./sideshut";

/** Where a secret made here (an invite's link) shows. */
const HERE = "manage";
/** Where a Bot's new TOKEN shows (BotJoin). */
const BOT_HERE = "settings:bot";

/** The pages of the list (kumo, 2026-12-08: Apple's Settings' order and levels, our own parts):
 *  you; 外观, 风味装饰, 缓存, 安装为应用 (kumo, 2026-12-08: nothing described as "this browser"); for one who manages, Iridium, 请求, 轻量 Bash 连接, 凭据; then 成员, Bot, Link.
 *  What a page lists, opened, is a page of its own: "l:" a login, "i:" an invite, "p:" a linked
 *  Iridium, "j:" what a program connects as a Bot with, "k:" a Link out to another Iridium, "c:" a
 *  computer, or a form making one (NEW_*). */
const NEW_INVITE = "new:invite";
const NEW_COMPUTER = "new:computer";
const NEW_PHONE = "new:phone";
const NEW_BOT = "new:bot";
const NEW_LINK = "new:link";
/** The parts of the list by name and mark; 你 and the server are their faces. */
const parts = (): Record<string, [LucideIcon, string]> => ({
  requests: [Inbox, t("manage.requests")],
  harness: [Cpu, "Harness"],
  roles: [VenetianMask, t("settings.roles")],
  scripts: [FileCode2, t("settings.scripts")],
  members: [Users, t("settings.members")],
  bots: [Bot, t("settings.bots")],
  links: [Link2, "Link"],
  computers: [Monitor, t("manage.computers")],
  secrets: [KeyRound, t("manage.secrets")],
  storage: [Database, t("settings.serverStorage")],
  looks: [Palette, t("settings.looks")],
  fun: [Shirt, t("packs.title")],
  app: [MonitorSmartphone, t("app.settings")],
  cache: [HardDrive, t("settings.localCache")],
  guide: [BookOpen, t("guide.title")],
});
/** Settings always stay on this server; cross-node member rights are edited inside member cards. */

/** Two halves from this width of the window on: the list a sidebar at the left, the page chosen at
 *  the right (macOS); narrower, the list alone, a page pushed over it (iOS). */
const WIDE = 640;

function useWide() {
  const phone = useMedia(PHONE);
  // Only where the pane is not as the screen says: most often it is, and nothing is drawn twice.
  const [other, setOther] = useState<boolean>();
  const root = useCallback(
    (el: HTMLDivElement | null) => {
      if (!el) return;
      const read = () => {
        const wide = el.clientWidth > 0 ? el.clientWidth >= WIDE : !phone;
        setOther(wide === !phone ? undefined : wide);
      };
      read();
      const ro = new ResizeObserver(read);
      ro.observe(el);
      return () => ro.disconnect();
    },
    [phone],
  );
  return [root, other ?? !phone] as const;
}

/** How a page opens another (a list's item, a form) and goes back: its back key in its head (Head);
 *  none on a page the desktop sidebar shows at its first level. bar: where in the
 *  settings' top bar (setnav.tsx) a page's name goes, none of its own head but its face. */
const Nav = createContext<{ open: (x: string) => void; jump?: (x: string) => void; back?: () => void; close?: () => void; compact?: boolean; bar?: BarAt }>({ open: () => {} });
/** The bar is drawn after the page: as it comes the page's head alone is told (BarHead), the page
 *  not drawn again for it. */
const barAt = () => cell<HTMLElement | null>(null);
type BarAt = ReturnType<typeof barAt>;

/** The settings' list, in the sidebar under its head (sideshut.ts); beside the page without one. */
function InSide({ children }: { children: ReactNode }) {
  const slot = settingsSlot.use();
  if (!slot) return <aside className="relative w-73 shrink-0">{children}</aside>;
  return createPortal(children, slot);
}

/** tab: the page the route asks for (none: 你 on desktop, overview list on mobile). fullPage:
 *  over the main pane of the page (app.tsx SettingsSurface), its list in the sidebar; lead, end:
 *  what of the page's own is in its bar. On mobile, Settings lives
 *  inside the shared bottom FileWindow and flips between the overview list and subpages in place
 *  while the conversation stays live behind it. */
export function SettingsView({
  tab,
  theme,
  setTheme,
  onClose,
  fullPage = false,
  lead,
  end,
}: {
  tab?: SettingsTab;
  theme: ThemePref;
  setTheme: (v: ThemePref) => void;
  onClose?: () => void;
  fullPage?: boolean;
  lead?: ReactNode;
  end?: ReactNode;
}) {
  useLang();
  const server = useServer();
  const [root, wide] = useWide();
  const q = useApps();
  const data = q.data;
  const me = useMe().data;
  const appState = useApp();
  const sight = useSettingsSight();
  const sideGround = useGround("side");
  const paneGround = useGround("settings");
  const { computers, remoteComputers, logins, secrets, roles, manages, bash, seesSecrets, seesRoles } = sight;
  const needs = useConfirms();
  const requestNeeds = useHeldConfirms(needs, NEED_HERE);
  const update = useUpdate().data;
  const all = useComputers();
  const ownedBy = (id: string) => computers.filter((a) => !a.host && a.owner?.id === id);
  // One's own login (你); the others' are among the members, one who manages.
  const own = (data?.logins ?? []).find((l) => ofWeb(l, server) && l.id === me?.login);
  // The Links out to other Iridiums (docs/link.md): each a row of its own; the other Iridium as
  // an app here is that row, not one more.
  const qc = useQueryClient();
  const links = manages ? (data?.links ?? []) : [];
  const allApps = data?.apps ?? [];
  // Incoming Iridium peers not already paired with an outgoing Link on this node.
  const incomingPeers = allApps.filter((a) => a.type === "iridium" && !links.some((l) => l.app === a.id) && (a.received || manages || (bash && a.linkGrant === undefined)));
  const bots = manages || bash ? allApps.filter((a) => a.type === TypeBot) : [];
  const invites = manages ? (data?.invites ?? []) : [];
  const appLogins = (id: string) => (data?.logins ?? []).filter((l) => l.app === id);
  const kinds = useAgents().data ?? [];
  const held = useSecret()?.at === NEED_HERE;
  const installHow = useInstall();
  const actorsData = useQuery({ ...actorsQ(), enabled: manages }).data;
  const scriptsCount = (actorsData?.scripts?.length ?? 0) + (actorsData?.crons?.length ?? 0);

  const linkOrder = useSettings().data?.linkOrder;
  const rolePeerList = seesRoles ? orderByLink(rolePeers(allApps), linkOrder, (p) => p.id) : [];
  const pairedLinks = orderByLink(
    links.filter((l) => !l.pairing && !!l.app),
    linkOrder,
    (l) => l.app || l.id,
  );
  const rawBoundPeers: { peer: App; url?: string }[] = [];
  const seenBound = new Set<string>();
  for (const l of data?.links ?? []) {
    const p = peerOf(l, allApps);
    if (p && !l.pairing && !seenBound.has(p.id)) {
      seenBound.add(p.id);
      rawBoundPeers.push({ peer: p, url: l.url });
    }
  }
  for (const a of allApps) {
    if (a.type === "iridium" && !seenBound.has(a.id)) {
      seenBound.add(a.id);
      rawBoundPeers.push({ peer: a });
    }
  }
  const boundPeers = orderByLink(rawBoundPeers, linkOrder, (x) => x.peer.id).map(({ peer, url }) => ({
    peer,
    people: appLogins(peer.id),
    ...(url ? { url } : {}),
  }));

  const seesIr = manages || bash;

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
  const rawLinkRows: LinkRowEntry[] = [];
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
      link: l,
      peer: p,
      prefetch: l.app && !l.pairing ? () => void qc.prefetchQuery(linkAccessQ(l.id)) : undefined,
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
      peer: a,
    });
  }
  const linkRows = orderByLink(rawLinkRows, linkOrder, (r) => r.peerId);
  const curAppSrv = appState?.servers.find((s) => s.current);
  const curAppName = curAppSrv && !curAppSrv.local ? (curAppSrv.computer || appState?.name || "") : "";
  const isDesktopEntry = (a: App) => isDesktopAppComputer(a) || (!!curAppName && a.name === curAppName);
  const desktopComputers = remoteComputers.filter(isDesktopEntry);
  const liteComputers = remoteComputers.filter((a) => !isDesktopEntry(a));
  const canReorderLinks = bash && linkRows.length > 1;
  const showLinks = linkRows.length > 0 || manages;
  const canManageHarness = !!(me?.master || me?.local);

  const tops: string[] = ["me", "looks", "fun", "cache", "guide"];
  if (!appState || needsAppUpgrade()) tops.push("app");
  if (seesIr) tops.push("ir");
  if (canManageHarness) tops.push("harness");
  if (manages) tops.push("storage");
  if (seesRoles) tops.push("roles");
  if (manages) tops.push("scripts");
  if (manages) tops.push("members");
  if (bash || manages) {
    tops.push("bots");
    if (requestNeeds.length || held) tops.push("requests");
  }
  if (showLinks) tops.push("links");
  if (me) tops.push("computers");
  if (seesSecrets) tops.push("secrets");

  const resolvePath = (x: string): string[] => {
    if (x === "agents" || x === "harness") return canManageHarness ? ["harness"] : [];
    if (x.startsWith("h:")) return canManageHarness ? ["harness"] : [];
    if (x === "roles") return seesRoles ? ["roles"] : [];
    if (x.startsWith("r:")) return seesRoles ? ["roles"] : [];
    if (x === "scripts") return manages ? ["scripts"] : [];
    if (x === "members") return manages ? ["members"] : bash ? ["bots"] : [];
    if (x === "m:local") return manages ? ["members"] : [];
    if (x === "m:bot" || x === "apps" || x === "bots") return bash || manages ? ["bots"] : [];
    if (x.startsWith("m:")) return manages ? ["members"] : [];
    if (x === "links" || x.startsWith("k:")) return showLinks ? ["links"] : [];
    if (x.startsWith("p:")) {
      const targetApp = allApps.find((a) => a.id === x.slice(2));
      if (targetApp?.type === "iridium") return showLinks ? ["links"] : [];
      return bash || manages ? ["bots"] : [];
    }
    if (x === NEW_LINK) return manages ? ["links", NEW_LINK] : [];
    if (x === NEW_BOT) return manages ? ["bots", NEW_BOT] : [];
    if (x === "machines" || x === "computers") return me ? ["computers"] : ["me"];
    if (x === NEW_COMPUTER) return me ? ["computers", NEW_COMPUTER] : [];
    if (x === NEW_PHONE) return me ? ["computers", NEW_PHONE] : [];
    if (x.startsWith("o:")) return me ? ["computers", x] : [];
    if (x.startsWith("c:")) {
      const target = computers.find((c) => c.id === x.slice(2));
      const root = target && isDesktopEntry(target) ? "me" : "computers";
      return me ? [root, x] : [];
    }
    return tops.includes(x) ? [x] : [];
  };
  const pathOf = (x?: SettingsTab): string[] => (x ? resolvePath(x) : []);
  const [path, setPath] = useState<string[] | null>(null);
  const [focusLink, setFocusLink] = useState("");
  const [focusBot, setFocusBot] = useState("");
  const [focusRole, setFocusRole] = useState(() => (roleShown() ? "r:local" : ""));
  const [focusHarness, setFocusHarness] = useState("");
  const [roleReset, setRoleReset] = useState(0);
  const [was, setWas] = useState(tab);
  if (tab !== was) {
    setWas(tab);
    setPath(null);
    setFocusLink("");
    setFocusBot("");
    setFocusRole(roleShown() ? "r:local" : "");
    setFocusHarness("");
  }
  useEffect(
    () =>
      onRolesOpen(() => {
        setBack(false);
        setFocusRole("r:local");
        setPath(["roles"]);
      }),
    [],
  );
  const asked = path ?? pathOf(tab);
  // Desktop shows a default page beside the sidebar; mobile starts at the overview list inside
  // the bottom panel and pushes/flips into the selected page in place.
  const at = wide ? (asked.length ? asked : ["me"]) : asked;
  const cur = at[at.length - 1] ?? "";
  const phoneTabActive = at.includes("computers") || cur === NEW_PHONE || cur.startsWith("o:") || cur.startsWith("c:");
  const phoneChoices = useManageablePhoneComputers(computers, me, data?.ownName || "Iridium", !!me && phoneTabActive);
  const phonesList = usePhonesList(!!me && phoneTabActive);
  const phones = phonesList.phones;
  const lit = at[0] ?? "";
  const [k, id] = /^[a-z]:/.test(cur) ? [cur.slice(0, 1), cur.slice(2)] : [cur, ""];
  const login = k === "l" ? logins.find((l) => l.id === id) : undefined;
  const invite = k === "i" ? invites.find((i) => i.id === id) : undefined;
  const peer = k === "p" ? allApps.find((a) => a.id === id) : undefined;
  const bot = k === "j" ? bots.find((a) => a.id === id) : undefined;
  const link = k === "k" ? links.find((l) => l.id === id) : undefined;
  const computer = k === "c" ? computers.find((a) => a.id === id) : undefined;
  const secret = k === "s" ? secrets?.find((x) => x.name === id) : undefined;
  const phone = k === "o" ? phones.find((x) => x.id === id) : undefined;
  const guideTopic = k === "g" ? id : "";
  // A credential's page stays while the credentials are still being read.
  if (
    path?.length &&
    id &&
    data &&
    !login &&
    !invite &&
    !peer &&
    !bot &&
    !link &&
    !computer &&
    !secret &&
    !phone &&
    !guideTopic &&
    !(k === "s" && !secrets) &&
    !(k === "o" && !phonesList.loaded)
  ) {
    if (path.length > 1) {
      setPath(path.slice(0, -1));
    } else if (!wide) {
      setPath([]);
    } else {
      setPath(["looks"]);
    }
  } else if (path?.length && me && !tops.includes(path[0])) setPath([]);

  const [back, setBack] = useState(false);
  const pick = (raw: string) => {
    if (raw === "roles" || raw.startsWith("r:") || cur.startsWith("r:")) showRole("");
    const next = resolvePath(raw);
    if (!next.length) return;
    setFocusLink("");
    setFocusBot("");
    setFocusHarness("");
    if (raw.startsWith("k:")) setFocusLink(raw);
    else if (raw.startsWith("r:")) setFocusRole(raw);
    else if (raw === "roles") {
      setFocusRole("");
      setRoleReset((n) => n + 1);
    } else if (raw.startsWith("h:")) setFocusHarness(raw.slice(2));
    else if (raw.startsWith("p:")) {
      const targetApp = allApps.find((a) => a.id === raw.slice(2));
      if (targetApp?.type === "iridium") setFocusLink(raw);
      else setFocusBot(raw.slice(2));
    } else {
      setFocusRole("");
    }
    setBack(false);
    setPath(next);
  };
  // Back from a Bot's 接入, its card is open in the list.
  const open = (x: string) => (setBack(false), x.startsWith("j:") && setFocusBot(x.slice(2)), setPath([...at, x]));
  const made = (x?: string) => {
    setBack(false);
    if (x?.startsWith("o:")) {
      setPath(["computers", x]);
      return;
    }
    if (x?.startsWith("k:")) {
      setFocusLink(x);
      setPath(["links"]);
    } else if (x?.startsWith("p:")) {
      setFocusBot(x.slice(2));
      setPath(["bots"]);
    } else {
      setPath(x ? [...at.slice(0, -1), x] : at.slice(0, -1));
    }
  };
  const goBack = () => (setBack(true), setPath(at.slice(0, -1)));
  const installedKinds = kinds.filter((x) => !x.missing);
  const n = (v: number) => (v ? String(v) : undefined);

  const icon = (I: LucideIcon, active: boolean, size = 16) => (
    <I {...(active ? waveLeaf : {})} size={size} strokeWidth={1.75} className={cn("shrink-0", active ? "g-tint-accent" : "text-ink-2 transition-colors group-hover:text-ink")} />
  );
  const PARTS = parts();
  const row = (x: string, end?: ReactNode, more?: () => void) => {
    const selected = lit === x;
    const [mark, label] = PARTS[x]!;
    return (
      <NavRow
        key={x}
        flip={`settings:${x}`}
        icon={icon(mark, selected)}
        label={label}
        aria={label}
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

  const hasWorkGroup = canManageHarness || seesRoles || manages;
  const hasCollabGroup = manages || bash || showLinks || !!me;
  const hasNodeGroup = seesIr || seesSecrets || manages;
  const ownName = data?.ownName;
  const meRole = isMaster(me) ? "Master" : me?.admin ? "Member" : "Restricted";

  // Apple Settings order (kumo #241): prominent signed-in account card at top (default page),
  // followed by guide/requests, Work, Collab, Node (server/secrets/storage), and Device.
  const list = (
    <div className="flex flex-col pb-4">
      <NavGroup first>
        <button
          type="button"
          role="treeitem"
          data-flip="settings:me"
          aria-selected={lit === "me"}
          aria-label={me?.name || t("nav.me")}
          onClick={() => pick("me")}
          className={cn(
            "group relative mb-1.5 flex min-h-[56px] w-full min-w-0 cursor-default items-center gap-3 rounded-xl px-2.5 py-2 text-left transition-colors select-none",
            lit === "me" ? "g-picked-row [--row-bg:var(--picked)]" : "hover:g-picked-row hover:[--row-bg:var(--picked)]",
          )}
        >
          <Avatar src={me?.avatar} name={me?.name ?? ""} size={38} pattern={me?.id} />
          <span className="flex min-w-0 flex-1 flex-col">
            <span className="truncate text-[15px] leading-5 font-semibold text-ink">{me?.name}</span>
            <span className="truncate text-xs leading-4 text-ink-3">{meRole}</span>
          </span>
        </button>
        {row("guide")}
        {(bash || manages) &&
          (requestNeeds.length > 0 || held) &&
          row(
            "requests",
            needs.length > 0 && <span className="grid h-4 min-w-4 place-items-center rounded-full bg-need px-1 text-[10.5px] font-medium text-on-ink">{needs.length}</span>,
          )}
      </NavGroup>
      {hasWorkGroup && (
        <NavGroup title={t("settings.group.work")}>
          {canManageHarness && row("harness", n(installedKinds.length))}
          {seesRoles && row("roles", n(roles.length), () => rolesAheadAt(qc))}
          {manages && row("scripts", n(scriptsCount), () => void qc.prefetchQuery(actorsQ()))}
        </NavGroup>
      )}
      {hasCollabGroup && (
        <NavGroup title={t("settings.group.collab")}>
          {manages &&
            row(
              "members",
              n(1 + pairedLinks.length),
              () => {
                membersAhead(qc);
                peerMembersAhead(qc);
              },
            )}
          {(manages || bash) && row("bots", n(bots.length))}
          {showLinks &&
            row(
              "links",
              n(linkRows.length),
              () => linkRows.forEach((m) => m.prefetch?.()),
            )}
          {me && row("computers", n(liteComputers.length), () => (joinCodeAhead(qc), phonesAhead(qc)))}
        </NavGroup>
      )}
      {hasNodeGroup && (
        <NavGroup title={t("settings.group.node")}>
          {seesIr && (
            <NavRow
              flip="settings:ir"
              icon={<ServerFace here size={18} />}
              label={ownName || t("settings.local")}
              aria={ownName || t("settings.local")}
              selected={lit === "ir"}
              end={manages && !!update?.available ? <span className="size-1.5 shrink-0 rounded-full bg-err" aria-label={t("settings.updateReady")} /> : undefined}
              onClick={() => pick("ir")}
              extra={seesPublic(me) ? ahead(() => void qc.prefetchQuery(publicQ)) : undefined}
            />
          )}
          {seesSecrets && row("secrets", n(secrets?.length ?? 0))}
          {manages && row("storage", undefined, () => storageAhead(qc))}
        </NavGroup>
      )}
      <NavGroup title={t("settings.group.device")}>
        {row("looks")}
        {row("fun", undefined, () => packsAhead(qc))}
        {!appState && row("app")}
        {row("cache", <CacheTotal />, cacheAhead)}
      </NavGroup>
    </div>
  );

  const guideAccess = {
    me: !!me,
    ir: seesIr,
    roles: seesRoles,
    computers: !!me,
    createLink: manages,
    secrets: seesSecrets,
    members: manages,
    storage: manages,
  };
  const openGuideTopic = (id: GuideTopicId) => {
    setBack(false);
    setPath(["guide", "g:" + id]);
  };

  const ownId = own?.id || me?.login;
  const ownDesktopComputers = ownId ? desktopComputers.filter((a) => a.owner?.id === ownId) : [];
  const sharedDesktopComputers = desktopComputers.filter((a) => a.owner?.id !== ownId);
  const ownLiteComputers = ownId ? liteComputers.filter((a) => a.owner?.id === ownId) : [];
  const sharedLiteComputers = liteComputers.filter((a) => a.owner?.id !== ownId);

  const page =
    cur === "me" ? (
      <MeDetail own={own} boundPeers={boundPeers} ownComputers={ownDesktopComputers} sharedComputers={sharedDesktopComputers} />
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
      <AppDownloadPage Head={Head} Block={Block} app={appState} pwa={!appState && installHow && <Block><InstallField /></Block>} />
    ) : cur === "ir" ? (
      <IrPage host={computers.find((a) => a.host)} />
    ) : cur === "harness" ? (
      <HarnessOverviewPage kinds={kinds} computers={all} focusKey={focusHarness} />
    ) : cur === "roles" ? (
      <RolesOverviewPage key={roleReset} ownName={ownName} rolesCount={roles.length} peers={rolePeerList} focusKey={focusRole} />
    ) : cur === "scripts" ? (
      <ScriptsPage />
    ) : cur === "requests" ? (
      <RequestsList needs={needs} shown={requestNeeds} />
    ) : cur === "secrets" ? (
      <SecretsList />
    ) : cur === "members" ? (
      <MembersOverviewPage
        logins={logins}
        invites={invites}
        invite={!!me?.public}
        pairedLinks={pairedLinks}
        apps={allApps}
        appLogins={appLogins}
      />
    ) : cur === "bots" ? (
      <BotsPage bots={bots} focusBot={focusBot} />
    ) : cur === "links" ? (
      <LinksPage
        linkRows={linkRows}
        linkOrder={linkOrder}
        canReorder={canReorderLinks}
        focusKey={focusLink}
      />
    ) : cur === "computers" ? (
      <ComputersPage
        own={ownLiteComputers}
        shared={sharedLiteComputers}
        canAdd={!!me}
        phones={phonesList.phones}
        phonesLoaded={phonesList.loaded}
        phonesLoading={phonesList.loading}
        phonesError={phonesList.error}
        onPhonesRetry={phonesList.onRetry}
        canAddPhone={phoneChoices.length > 0}
      />
    ) : cur === NEW_BOT ? (
      <NewBot done={(id) => made(`p:${id}`)} />
    ) : cur === NEW_LINK ? (
      <NewLink done={made} />
    ) : cur === NEW_INVITE ? (
      <NewInvite done={(x) => made(x ? `i:${x}` : undefined)} />
    ) : cur === NEW_COMPUTER ? (
      <AddComputerPage />
    ) : cur === NEW_PHONE ? (
      <AddPhonePage Head={Head} choices={phoneChoices} onCreated={(pid) => made(`o:${pid}`)} />
    ) : login ? (
      <LoginDetail key={login.id} l={login} computers={ownedBy(login.id)} add={login.id === me?.login} />
    ) : invite ? (
      <InviteDetail key={invite.id} i={invite} gone={() => made()} />
    ) : peer ? (
      <LinkDetail key={"p:" + peer.id} peer={peer} peerLogins={appLogins(peer.id)} />
    ) : bot ? (
      <BotJoin key={bot.id} a={bot} />
    ) : link ? (
      <LinkDetail key={link.id} l={link} peer={peerOf(link, data?.apps)} peerLogins={link.app ? appLogins(link.app) : []} />
    ) : computer ? (
      <ComputerDetail key={computer.id} a={computer} phones={phones.filter((p) => p.machine === computer.id)} />
    ) : secret ? (
      <SecretDetail key={secret.name} s={secret} />
    ) : phone ? (
      <PhoneDetail key={phone.id} p={phone} nodeName={data?.ownName} Head={Head} Name={Name} onDeleted={() => made()} />
    ) : guideTopic ? (
      <GuideTopicPage key={guideTopic} id={guideTopic} Head={Head} onTopic={openGuideTopic} onJump={pick} access={guideAccess} />
    ) : null;

  useEffect(() => void (cur !== "requests" && secretNow()?.at === NEED_HERE && showSecret(null)), [cur]);
  useEffect(() => void (k !== "roles" && roleShown() && showRole("")), [k]);
  useEffect(() => () => void (secretNow()?.at === NEED_HERE && showSecret(null)), []);
  // A Bot's TOKEN shows on its 接入 alone, till that is left.
  useEffect(() => void (k !== "j" && secretNow()?.at === BOT_HERE && showSecret(null)), [k]);

  const part = PARTS[lit];
  const partMark = lit === "me" ? <Avatar src={me?.avatar} name={me?.name ?? ""} size={18} pattern={me?.id} /> : lit === "ir" ? <ServerFace size={18} /> : part && icon(part[0], false, 17);
  const partName = lit === "me" ? t("manage.accounts") : lit === "ir" ? t("app.servers") : part?.[1];
  const canBack = wide ? at.length > 1 : at.length > 0;
  const [bar] = useState(barAt);
  const nav = {
    open,
    jump: pick,
    back: canBack ? goBack : undefined,
    compact: !wide,
    ...(fullPage ? { bar } : {}),
  };
  const fullBleed = k === "r";
  const fullHeight = fullBleed;
  const pane = (
    <div key={at.join(" ")} className={cn("flex min-h-0 flex-1 flex-col", (at.length > (wide ? 1 : 0) || back) && "g-slide")} data-dir={back ? "back" : undefined}>
      <Nav.Provider value={nav}>
        <div
          className={cn(
            "no-bar flex min-h-0 flex-1 flex-col",
            fullHeight ? "overflow-x-clip" : "win-reach win-foot overflow-y-auto",
            fullPage
              ? UNDER_BAR
              : !fullBleed && (wide ? (fullHeight ? "px-6 pb-4" : "px-6 pb-10") : fullHeight ? "px-4 pb-2" : "px-4 pb-6"),
          )}
        >
          <div className={cn("flex w-full flex-1 flex-col", fullHeight && "min-h-0", fullBleed && "@container")}>{page}</div>
        </div>
      </Nav.Provider>
    </div>
  );
  // min-w-0: the full page is a flex row's item (app.tsx SettingsSurface); without it a page's
  // widest unbreakable line (a Link's address, a row of group chips) set the whole window's width
  // and cut its right side off.
  return (
    <div ref={root} className="settings-scope relative flex min-h-0 min-w-0 flex-1 flex-col bg-paper">
      {!fullPage && <Dialog.Title className="sr-only">{t("nav.me")}</Dialog.Title>}
      {wide ? (
        fullPage ? (
          <div data-tint-surface="" data-settings-desktop="" className="flex min-h-0 flex-1 bg-paper">
            <InSide>
              <div data-settings-list="" data-tint-surface="" style={sideGround.style} className={cn("settings-backdrop absolute inset-0 isolate z-10 flex flex-col bg-rail select-none [--row-bg:var(--rail)]", sideGround.className)}>
              <MyScene at="side" />
              <div className="no-bar flex min-h-0 flex-1 flex-col overflow-y-auto px-2 pt-1.5">{list}</div>
              {/* Never remove this bottom-left avatar/return bar (kumo #1420; restored twice after 3da031ee and 1642130c).
                  In desktop app clicking returns home; in browser clicking the avatar opens account and the chevron closes Settings. */}
              {onClose && (
                <div data-settings-footer="" className="flex h-14 shrink-0 items-center px-2 pointer-coarse:h-16">
                  <div className="relative flex w-full min-w-0">
                    <button
                      type="button"
                      {...(appState ? { "aria-label": t("nav.home"), "data-settings-return": "" } : { "aria-label": me?.name || t("nav.me") })}
                      onClick={appState ? openHome : () => pick("me")}
                      className="g-press flex h-11 w-full min-w-0 items-center gap-2.5 rounded-full pr-11 pl-1.5 text-left hover:g-picked pointer-coarse:h-12 pointer-coarse:pl-2"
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
              </div>
            </InSide>
            <div style={paneGround.style} className={cn("relative isolate flex min-h-0 min-w-0 flex-1 flex-col bg-paper", paneGround.className)}>
              <MyScene at="settings" />
              {pane}
              <SettingsBar lead={lead} mark={partMark} root={t("nav.me")} part={partName} back={canBack ? goBack : undefined} backLabel={t("nav.back")} titleRef={bar.set}>
                {end}
              </SettingsBar>
            </div>
          </div>
        ) : (
          <div data-tint-surface="" className="grid min-h-0 flex-1 grid-cols-[256px_minmax(0,1fr)]">
            <div className="no-bar flex min-h-0 flex-col overflow-y-auto border-r border-rail-edge bg-rail px-2 pt-3 [--row-bg:var(--rail)]">{list}</div>
            {pane}
          </div>
        )
      ) : at.length === 0 ? (
        <div
          key="list"
          data-tint-surface=""
          data-settings-mobile=""
          data-dir={back ? "back" : undefined}
          className={cn("flex min-h-0 flex-1 flex-col bg-paper", back && "g-slide")}
        >
          <div className="page-head sticky top-0 z-10 flex min-h-12 shrink-0 items-center gap-2 px-4 pr-12 pointer-coarse:min-h-13 pointer-coarse:pr-13">
            <span className="min-w-0 flex-1 text-base font-semibold text-ink">{t("nav.me")}</span>
          </div>
          <div className="win-reach win-foot no-bar min-h-0 flex-1 overflow-y-auto px-2 pb-4">{list}</div>
        </div>
      ) : (
        <div data-tint-surface="" data-settings-mobile="" className="flex min-h-0 flex-1 flex-col bg-paper">
          {pane}
        </div>
      )}
    </div>
  );
}

type LinkDir = "both" | "out" | "in" | "none";

type LinkRowEntry = {
  key: string;
  peerId: string;
  name: string;
  avatar?: string;
  online?: boolean;
  dir: LinkDir;
  tip?: string;
  link?: ServerLink;
  peer?: App;
  prefetch?: () => void;
};

/** Settings always stay on this server (top server switcher removed, kumo #114). */
export function SettingsWindow(props: Parameters<typeof SettingsView>[0]) {
  return <SettingsView {...props} />;
}

const LINK_DRAG_LANE = "settings-links";

/** Custom crisp diagonal SVG glyph for one-way Link corner badges (outbound ↗, inbound ↙, paused –). */
function OneWayBadgeSvg({ dir }: { dir: Exclude<LinkDir, "both"> }) {
  if (dir === "out") {
    return (
      <svg viewBox="0 0 12 12" width="8.5" height="8.5" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
        <path d="M3.2 8.8 8.8 3.2" />
        <path d="M4.3 3.2h4.5v4.5" />
      </svg>
    );
  }
  if (dir === "in") {
    return (
      <svg viewBox="0 0 12 12" width="8.5" height="8.5" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
        <path d="M8.8 3.2 3.2 8.8" />
        <path d="M7.7 8.8H3.2V4.3" />
      </svg>
    );
  }
  return (
    <svg viewBox="0 0 12 12" width="8.5" height="8.5" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" aria-hidden>
      <path d="M3.2 6h5.6" />
    </svg>
  );
}

/** Link peer avatar (36px round PeerFace) with a bottom-right corner badge for one-way or paused
 *  Links; two-way Links stay clean without a corner badge. */
function LinkPeerAvatar({ id, avatar, name, dir, online, size = FACE }: { id: string; avatar?: string; name: string; dir: LinkDir; online: boolean; size?: number }) {
  const off = !online || dir === "none";
  return (
    <span className="relative inline-flex shrink-0">
      <span className={cn("inline-flex rounded-full transition-[opacity,filter] duration-(--dur-2)", off && "opacity-50 grayscale")}>
        <PeerFace src={avatar} id={id} name={name} size={size} />
      </span>
      {dir !== "both" && (
        <span
          className={cn(
            "absolute -right-[2px] -bottom-[2px] grid size-3.5 place-items-center rounded-full ring-2 ring-paper transition-colors",
            off
              ? "bg-disc text-ink-4 shadow-[inset_0_0_0_0.5px_var(--disc-edge)]"
              : dir === "out"
                ? "bg-ink text-on-ink"
                : "bg-disc text-ink-2 shadow-[inset_0_0_0_0.5px_var(--disc-edge)]",
          )}
        >
          <OneWayBadgeSvg dir={dir} />
        </span>
      )}
    </span>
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

/** 界面外观: what this page looks like on this device. */
function LooksPage({ theme, setTheme }: { theme: ThemePref; setTheme: (v: ThemePref) => void }) {
  const tint = useTint();
  const lang = useLang();
  const quick = useQuickQuote();
  const phone = usePhone();
  const pull = useMenuKey();
  const full = useCUAccess();
  const cuAuto = useCUScreenAuto();
  const me = useMe().data;
  const apps = useApps().data?.apps;
  const shell = apps ? apps.some((a) => mayShell(a, me)) : !!me?.shell;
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
        <Field label={t("me.lang")}>
          <LangSwitch lang={lang} />
        </Field>
        <SizeRows Row={Field} />
        <FaceShapeRows Row={Field} />
        <Field label={t("nav.sidebar")}>
          <Pills
            label={t("nav.sidebar")}
            value={sidebarMode.use()}
            onChange={(v) => {
              setSidebarOverview(false);
              sidebarMode.set(v as SidebarMode);
            }}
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
        {/* The composer's left key on a phone (menukey.tsx): the layout that has it alone. */}
        {phone && (
          <Field label={t("me.menuKey")}>
            <Pills
              label={t("me.menuKey")}
              value={pull ? "menu" : "files"}
              onChange={(v) => setMenuKey(v === "menu")}
              options={[
                { value: "files", label: t("composer.attach"), icon: <Paperclip size={15} /> },
                { value: "menu", label: t("nav.sidebar"), icon: <Bars size={15} /> },
              ]}
            />
          </Field>
        )}
        {full && (
          <Field label={t("cu.autoShow")}>
            <Switch on={cuAuto} onChange={setCUScreenAuto} label={t("cu.autoShow")} />
          </Field>
        )}
      </Block>
      <TopBarBlock cu={full} shell={shell} />
    </div>
  );
}

/** 顶栏: the keys it may have besides (topbar.ts), all off at first; but for 聊天记录 and 终端,
 *  the phone's layout's alone. cu/shell: whether 小电脑 / 终端 is theirs to use. */
function TopBarBlock({ cu, shell }: { cu: boolean; shell: boolean }) {
  const phone = usePhone();
  return (
    <Block title={t("looks.bar")}>
      <BarRow label={t("log.title")} of={barLog} />
      {shell && <BarRow label={t("tty.title")} of={barTerm} />}
      {phone && (
        <>
          <BarRow label={t("looks.barLink")} of={barLink} />
          {cu && <BarRow label={t("looks.barCU")} of={barCU} />}
          <BarRow label={t("timeline.open")} of={barTimeline} />
          <BarRow label={t("looks.barSplitFaces")} of={barSplitFaces} />
          <BarRow label={t("looks.barInvite")} of={barInvite} />
        </>
      )}
    </Block>
  );
}
function BarRow({ label, of }: { label: string; of: typeof barLog }) {
  return (
    <Field label={label}>
      <Switch on={of.use()} onChange={of.set} label={label} />
    </Field>
  );
}

/** 模板与外观页：本机与各互联节点默认折叠，点击原地展开（kumo #1437、#1440），不再跳二级页。 */
function RolesOverviewPage({ ownName, rolesCount, peers, focusKey = "" }: { ownName?: string; rolesCount: number; peers: App[]; focusKey?: string }) {
  const qc = useQueryClient();
  const me = useMe().data;
  const [openKey, setOpenKey] = useState(focusKey);
  const [wasFocus, setWasFocus] = useState(focusKey);
  if (focusKey !== wasFocus) {
    setWasFocus(focusKey);
    setOpenKey(focusKey);
  }
  const toggleNode = (key: string, next: boolean) => {
    if (next) {
      if (openKey !== key) showRole("");
      setOpenKey(key);
    } else if (openKey === key) {
      showRole("");
      setOpenKey("");
    }
  };
  return (
    <div className="flex flex-col">
      <Head name={t("settings.roles")} />
      <Block>
        <div className="flex flex-col gap-1">
          <FoldCard
            who="r:local"
            open={openKey === "r:local"}
            onOpenChange={(next) => toggleNode("r:local", next)}
            bodyClass="px-0 pb-3"
            extra={{ "data-flip": "item:r:local", ...ahead(() => rolesAheadAt(qc)) }}
            head={
              <>
                <ServerFace size={FACE} />
                <div className="flex min-w-0 flex-1 flex-col">
                  <span className="truncate text-md font-medium text-ink">{ownName || t("settings.local")}</span>
                  <span className="truncate text-xs text-ink-3">{t("manage.count", { n: rolesCount })}</span>
                </div>
              </>
            }
          >
            <div className="@container flex min-h-0 flex-col">
              <RoleBoard readOnly={!me?.admin} active={openKey === "r:local"} />
            </div>
          </FoldCard>
          {peers.map((p) => {
            const key = `r:${p.id}`;
            const readOnly = !p.linkGrant?.admin;
            return (
              <FoldCard
                key={p.id}
                who={key}
                open={openKey === key}
                onOpenChange={(next) => toggleNode(key, next)}
                faint={!p.online}
                bodyClass="px-0 pb-3"
                extra={{ "data-flip": `item:${key}`, ...ahead(() => rolesAheadAt(qc)) }}
                head={
                  <>
                    <span className={cn("inline-flex shrink-0 rounded-full transition-[opacity,filter] duration-(--dur-2)", !p.online && "opacity-50 grayscale")}>
                      <PeerFace src={p.avatar} id={p.id} name={p.name} size={FACE} />
                    </span>
                    <div className="flex min-w-0 flex-1 flex-col">
                      <span className={cn("truncate text-md font-medium", p.online ? "text-ink" : "text-ink-3")}>{p.name}</span>
                      <span className="truncate text-xs text-ink-3">
                        <PeerSeen a={p} />
                      </span>
                    </div>
                    {readOnly && <span className="g-tag shrink-0 rounded-sm px-1.5 text-[11px] text-ink-3">{t("role.readOnly")}</span>}
                  </>
                }
              >
                <div className="@container flex min-h-0 flex-col">
                  <RoleBoard node={p.id} readOnly={readOnly} active={openKey === key} />
                </div>
              </FoldCard>
            );
          })}
        </div>
      </Block>
    </div>
  );
}

/** How long an idle agent is kept before it is stopped ("0" never). */
const IDLE = ["0", "30m", "1h", "4h"] as const;
const idleName = (v: string) => (v === "0" ? t("manage.off") : v === "30m" ? t("manage.minutes", { n: 30 }) : v.endsWith("h") ? t("manage.hours", { n: Number(v.slice(0, -1)) }) : v);

/** Harness 页：空闲停止与各 Harness 折叠卡，默认全折叠、点击原地展开（kumo #1435–#1440）。 */
function HarnessOverviewPage({ kinds, computers, focusKey = "" }: { kinds: { agent: Agent; missing?: boolean; modes: string[] }[]; computers: App[]; focusKey?: string }) {
  const api = useApi();
  const qc = useQueryClient();
  const me = useMe().data;
  const master = !!(me?.master || me?.local);
  const manages = managesApps(me);
  const nav = useContext(Nav);
  const s = useSettings().data;
  const host = computers.find((a) => a.host)?.computer?.agents;
  const programs = usePrograms(master);
  useAddonCheck(programs);
  const quota = useQuota();
  const idle = s?.idleReap ?? "1h";
  const setIdle = (v: string) =>
    void api.putSettings({ idleReap: v }).then(
      (got) => qc.setQueryData(["settings"], got),
      (e) => toast(t("manage.idle"), { error: true, description: errText(e) }),
    );
  return (
    <div className="flex flex-col">
      <Head name="Harness" />
      {master && s && (
        <Block>
          <Field label={t("manage.idle")}>
            <Pills wrap label={t("manage.idle")} value={idle} onChange={setIdle} options={[...new Set([...IDLE, idle])].map((v) => ({ value: v, label: idleName(v) }))} />
          </Field>
        </Block>
      )}
      <Block>
        <div className="flex flex-col gap-1">
          {kinds.map((kind) => {
            const program = programs?.find((p) => p.agent === kind.agent);
            const at = host?.find((y) => y.agent === kind.agent);
            const read = quota?.agents.find((q) => q.agent === kind.agent && (q.plan || q.planType || q.account));
            const installed = kind.agent !== "dsh" && program?.source ? !!program.path : !kind.missing;
            const version = kind.agent !== "dsh" && program?.source ? program.version || "" : at?.version || program?.version || "";
            const plan = planName(read);
            const addonNewer = !!program?.addons?.some((a) => a.newer);
            return (
              <FoldCard
                key={`${kind.agent}:${focusKey === kind.agent}`}
                who={`h:${kind.agent}`}
                defaultOpen={focusKey === kind.agent}
                faint={!installed}
                bodyClass="pr-3 pb-3 pl-3 sm:pl-[52px]"
                extra={{ "data-flip": `item:h:${kind.agent}` }}
                head={
                  <>
                    <span className={cn("grid size-9 shrink-0 place-items-center rounded-full g-disc", !installed && "opacity-50 grayscale")}>
                      <Logo agent={kind.agent} size={20} />
                    </span>
                    <div className="flex min-w-0 flex-1 flex-col">
                      <span className="flex min-w-0 items-center gap-1.5">
                        <span className={cn("min-w-0 truncate text-md font-medium", installed ? "text-ink" : "text-ink-3")}>{agentName(kind.agent)}</span>
                        {addonNewer && (
                          <span
                            aria-label={`${t("pkg.usageAddon")} ${t("pkg.available")}`}
                            className="g-tag ml-auto inline-flex shrink-0 items-center gap-1 rounded-sm px-1.5 text-[11px] leading-4.5 text-ink-2"
                          >
                            <ArrowUp aria-hidden size={11} strokeWidth={2.4} className="shrink-0 text-[oklch(0.58_0.12_255)] dark:text-[oklch(0.74_0.1_255)]" />
                            {t("pkg.usageAddon")}
                          </span>
                        )}
                      </span>
                      <span className="flex min-w-0 flex-wrap items-center gap-x-2 text-xs text-ink-3">
                        {plan && <span>{plan}</span>}
                        {!!program?.busy && <span className="text-need">{t("pkg.busy", { n: program.busy })}</span>}
                        <span className="font-mono tabular-nums">{installed ? version || t("home.installed") : t("home.notInstalled")}</span>
                      </span>
                    </div>
                  </>
                }
              >
                <AgentKind program={program} a={kind.agent} missing={kind.missing} modes={kind.modes} at={at} read={read} quotas={quota?.agents.filter((q) => q.agent === kind.agent && !q.node) ?? []} hideTitle />
                {manages && nav.jump && (
                  <div className="mt-1">
                    <Field label={t("harness.usageAccess")} onClick={() => nav.jump?.("m:local")}>
                      <span className="truncate text-ink-3">{t("harness.inMembers")}</span>
                    </Field>
                  </div>
                )}
              </FoldCard>
            );
          })}
        </div>
      </Block>
    </div>
  );
}

/** A kind of agent on its Harness page: source/path/account line, approval mode, host sync, package keys. */
function AgentKind({ a, missing, modes, at, program, read, quotas = [], hideTitle }: { program?: Program; a: Agent; missing?: boolean; modes: string[]; at?: ExecAgent; read?: AgentQuota; quotas?: AgentQuota[]; hideTitle?: boolean }) {
  const api = useApi();
  const qc = useQueryClient();
  const me = useMe().data;
  const master = !!(me?.master || me?.local);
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
      {installed && master && s && modes.length > 1 && (
        <Field label={t("manage.approval")}>
          {/* Its choices wrap onto a second line where they do not fit, none cut off (kumo, 2026-12-08). */}
          <Pills wrap label={t("manage.approval")} value={mode} onChange={setMode} options={[{ value: "", label: t("manage.default") }, ...modes.map((m) => ({ value: m, label: modeName({ id: m }) }))]} />
        </Field>
      )}
      {installed && master && s && <AgentQuotaLimits agent={a} quotas={quotas} rules={s.quotaLimits ?? []} />}
      {installed && at && (at.sync !== undefined || !!at.pathNeeded) && <AgentComputerFold agent={a} info={at} />}
      {master && program && <ProgramRow row={program} />}
    </Block>
  );
}

const GRACE_STEPS = [0, 3, 5, 10, 15] as const;
type LimitTier = "basic" | "admin" | "all";
type LimitWindowOpt = { key: string; provider: string; account: string; group: string; model: string; label: string; linearProgress?: number };

const limitRuleKey = (r: { agent: string; provider?: string; account?: string; group: string; model?: string }) =>
  `${r.agent}\u0000${r.provider ?? ""}\u0000${r.account ?? ""}\u0000${r.group}\u0000${r.model ?? ""}`;

/** Master-only inline quota limit controls inside Settings / Harness (kumo #77, #86, #104, #110, #114):
 *  pure paper, zero outer boxes or dividers, reusing Field + bare Pills + shared QuotaLimitSlider.
 *  Hidden when the agent has no quota windows (e.g. balance-only dsh). */
function AgentQuotaLimits({ agent, quotas, rules }: { agent: Agent; quotas: AgentQuota[]; rules: QuotaLimit[] }) {
  const api = useApi();
  const qc = useQueryClient();
  useLang();

  // Build available weekly/monthly windows from live quota + any saved rules (no synthetic fallback).
  const winOpts: LimitWindowOpt[] = [];
  const seen = new Set<string>();
  for (const q of quotas) {
    for (const w of q.windows ?? []) {
      if (w.group === "session") continue;
      const key = limitRuleKey({ agent, provider: q.provider, account: q.account, group: w.group, model: w.model });
      if (seen.has(key)) continue;
      seen.add(key);
      winOpts.push({
        key,
        provider: q.provider ?? "",
        account: q.account ?? "",
        group: w.group,
        model: w.model ?? "",
        label: windowName(agent, w, q.provider),
        linearProgress: w.linearProgress,
      });
    }
  }
  for (const r of rules) {
    if (r.agent !== agent || r.group === "session") continue;
    const key = limitRuleKey(r);
    if (seen.has(key)) continue;
    seen.add(key);
    winOpts.push({
      key,
      provider: r.provider ?? "",
      account: r.account ?? "",
      group: r.group,
      model: r.model ?? "",
      label: windowName(agent, { group: r.group, model: r.model, percent: 0 }, r.provider),
    });
  }

  const [winKey, setWinKey] = useState(() => winOpts[0]?.key ?? "");
  const [tier, setTier] = useState<LimitTier>("basic");
  const [liveCap, setLiveCap] = useState<number | undefined | null>(null);
  const reqSeq = useRef(0);

  if (!winOpts.length) return null;
  const activeWin = winOpts.find((o) => o.key === winKey) ?? winOpts[0]!;

  // Match exact account rule first, then account-agnostic fallback for the same window.
  const findRule = (list: QuotaLimit[]) =>
    list.find((r) => limitRuleKey(r) === activeWin.key) ??
    list.find(
      (r) =>
        r.agent === agent &&
        (r.provider ?? "") === activeWin.provider &&
        !r.account &&
        r.group === activeWin.group &&
        (r.model ?? "") === activeWin.model,
    );
  const existing = findRule(rules);

  const mode = (existing?.mode === "step" || existing?.mode === "linear" ? existing.mode : "off") as "off" | "step" | "linear";
  const caps = existing?.caps ?? {};
  const overdraft = existing?.overdraftPercent ?? 0;
  const storedCap = caps[tier];
  const shownCap = liveCap === null ? storedCap : liveCap;

  // Atomic single-rule upsert with synchronous optimistic cache + seq guard so rapid consecutive edits never clobber each other.
  const saveRule = (nextRule: QuotaLimit, onDone?: () => void) => {
    const key = limitRuleKey(nextRule);
    const seq = ++reqSeq.current;
    qc.setQueryData<Settings>(["settings"], (cur) => {
      if (!cur) return cur;
      const list = cur.quotaLimits ?? [];
      const idx = list.findIndex((r) => limitRuleKey(r) === key);
      const next = idx >= 0 ? list.map((r, i) => (i === idx ? nextRule : r)) : [...list, nextRule];
      return { ...cur, quotaLimits: next };
    });
    void api
      .putSettings({ quotaLimit: nextRule })
      .then(
        (got) => {
          if (reqSeq.current === seq) qc.setQueryData(["settings"], got);
          void qc.invalidateQueries({ queryKey: ["quota"] });
          void qc.invalidateQueries({ queryKey: ["home"] });
        },
        (e) => {
          void qc.invalidateQueries({ queryKey: ["settings"] });
          toast(t("quota.limit"), { error: true, description: errText(e) });
        },
      )
      .finally(() => {
        if (reqSeq.current === seq) onDone?.();
      });
  };

  const baseRule = (): QuotaLimit => {
    const latest = findRule(qc.getQueryData<Settings>(["settings"])?.quotaLimits ?? rules);
    const m = (latest?.mode === "step" || latest?.mode === "linear" ? latest.mode : "off") as "off" | "step" | "linear";
    return {
      agent,
      provider: activeWin.provider || undefined,
      account: activeWin.account || undefined,
      group: activeWin.group,
      model: activeWin.model || undefined,
      mode: m,
      overdraftPercent: latest?.overdraftPercent ?? 0,
      caps: { ...(latest?.caps ?? {}) },
    };
  };

  const setMode = (nextMode: "off" | "step" | "linear") => {
    setLiveCap(null);
    saveRule({ ...baseRule(), mode: nextMode });
  };

  const commitCap = (cap: number | undefined) => {
    setLiveCap(cap);
    const base = baseRule();
    const nextCaps = { ...base.caps };
    if (cap === undefined) delete nextCaps[tier];
    else nextCaps[tier] = cap;
    saveRule({ ...base, caps: nextCaps }, () => setLiveCap(null));
  };

  const setGrace = (v: string) => {
    saveRule({ ...baseRule(), overdraftPercent: Number(v) });
  };

  const linearNow =
    mode === "linear" && shownCap !== undefined && activeWin.linearProgress !== undefined
      ? Math.round(shownCap * activeWin.linearProgress)
      : undefined;

  return (
    <>
      <Field label={t("quota.limit")}>
        <Pills
          label={t("quota.limit")}
          value={mode}
          onChange={setMode}
          options={[
            { value: "off", label: t("quota.limitOff") },
            { value: "step", label: t("quota.limitStep") },
            { value: "linear", label: t("quota.limitLinear") },
          ]}
        />
      </Field>
      {winOpts.length > 1 && (
        <div className="px-2.5 pb-1">
          <Pills
            wrap
            label={t("quota.title")}
            value={activeWin.key}
            onChange={(k) => (setLiveCap(null), setWinKey(k))}
            options={winOpts.map((o) => ({ value: o.key, label: o.label }))}
          />
        </div>
      )}
      {mode !== "off" && (
        <>
          <div className="px-2.5 pt-1 pb-1.5">
            <div className="mb-1.5 flex items-center justify-between gap-2">
              <Pills
                label={t("quota.limit")}
                value={tier}
                onChange={(v) => (setLiveCap(null), setTier(v))}
                options={[
                  { value: "basic", label: t("quota.tierBasic") },
                  { value: "admin", label: t("quota.tierAdmin") },
                  { value: "all", label: t("quota.tierAll") },
                ]}
              />
              <span className="flex shrink-0 items-baseline gap-1.5 tabular-nums">
                {linearNow !== undefined && <span className="text-xs text-ink-3">{t("quota.limitNow", { n: linearNow })}</span>}
                <span className={cn("text-sm font-medium", shownCap === undefined ? "text-ink-3" : "text-ink")}>
                  {shownCap === undefined ? t("quota.unlimited") : `${shownCap}%`}
                </span>
              </span>
            </div>
            <QuotaLimitSlider
              value={shownCap}
              onChange={(v) => setLiveCap(v)}
              onCommit={commitCap}
              ariaLabel={`${activeWin.label} ${t("quota.limit")}`}
            />
          </div>
          <Field label={t("quota.grace")}>
            <Pills
              wrap
              label={t("quota.grace")}
              value={String(overdraft)}
              onChange={setGrace}
              options={GRACE_STEPS.map((n) => ({
                value: String(n),
                label: n === 0 ? t("quota.graceNone") : `${n}%`,
              }))}
            />
          </Field>
        </>
      )}
    </>
  );
}

/** A kind's settings at Iridium's computer, under it on the Agent page: "sync new sessions" toggle
 *  (bidirectional with the host app) and, only when the local host app is neither connected nor
 *  auto-discovered, the manual install path fallback. */
function AgentComputerFold({ agent, info }: { agent: Agent; info: ExecAgent }) {
  const api = useApi();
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
 *  global idle reap, server update/Beta, host computer info, and public access. */
function IrPage({ host }: { host?: App }) {
  const api = useApi();
  const me = useMe().data;
  const s = useSettings().data;
  const own = useApps().data?.ownName;
  const irFace = useFacePick((b) => api.serverFace(b), t("apps.serverFace"));
  return (
    <div className="flex flex-col">
      <Head
        avatar={(size) =>
          me?.admin ? (
            <Tip label={t("apps.serverFace")}>
              <button type="button" aria-label={t("apps.serverFace")} onClick={irFace.open} className="face-o group g-press grid shrink-0 rounded-full">
                <ServerFace size={size} over={<FaceChangeOver size={size} />} />
              </button>
            </Tip>
          ) : (
            <ServerFace size={size} />
          )
        }
        title={t("app.servers")}
        name={own ? <Name id="" name={own} fixed={!me?.admin} save={(n) => api.setOwnName(n)} /> : "Iridium"}
      />
      {irFace.crop}
      {irFace.input}
      {!!me?.bash && (
        <Block>
          <div className="flex flex-col px-2.5">
            <UpdateItem manages shown />
          </div>
          <BetaSwitch />
        </Block>
      )}
      {!!me?.bash && s?.reserve && <ReserveBlock r={s.reserve} />}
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

type HeadOf = { name: ReactNode; title?: string; figures?: ReactNode; avatar?: (size: number) => ReactNode; bleed?: boolean };

/** A page's name and figures; its keys are in the page, a new one's a row at the list's foot
 *  (itemrow.tsx AddItemRow), none at the top right (kumo, 2026-12-23). On a computer they are in
 *  the settings' bar (setnav.tsx; kumo, 2026-12-23), and in the page only one's face: avatar at
 *  size, its name (renamed there: name an element, title its words for the bar) and its figures.
 *  On a phone a head of its own: its back key and all of these, kept at the pane's top, the page
 *  scrolling under it, its foot fading the page out (kumo, 2026-12-08: no line; styles.css
 *  .page-head). */
function Head({ name, title, figures, avatar, bleed }: HeadOf) {
  const nav = useContext(Nav);
  if (nav.bar) return <BarHead bar={nav.bar} {...{ name, title, figures, avatar }} />;
  return (
    <div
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
      {avatar && <span className="grid shrink-0 place-items-center">{avatar(40)}</span>}
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className={cn("min-w-0 leading-tight font-semibold break-words", nav.compact ? "text-base" : "text-[18px]")}>{name}</span>
        {figures && <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-ink-3 tabular-nums">{figures}</div>}
      </div>
    </div>
  );
}

function BarHead({ bar, name, title, figures, avatar }: HeadOf & { bar: BarAt }) {
  const inTitle = bar.useNow();
  const plain = !avatar && typeof name === "string";
  return (
    <>
      {inTitle &&
        createPortal(
          <>
            <span className="min-w-0 truncate">{title ?? name}</span>
            {plain && figures && <span className="flex shrink-0 items-center gap-x-3 text-xs font-normal text-ink-3 tabular-nums">{figures}</span>}
          </>,
          inTitle,
        )}
      {!plain && (
        <div className="flex items-center gap-4 px-2.5 pt-1 pb-3">
          {avatar && <span className="grid shrink-0 place-items-center">{avatar(56)}</span>}
          <div className="flex min-w-0 flex-1 flex-col gap-1">
            <span className="min-w-0 text-[20px] leading-tight font-semibold break-words">{name}</span>
            {figures && <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-ink-3 tabular-nums">{figures}</div>}
          </div>
        </div>
      )}
    </>
  );
}

// --- the rows' details ---

/** 你: one's own account page (top Apple Settings item, kumo #241, #243): profile, desktop
 *  direct-connect computers (auto-detecting the current desktop app device, highlighting off
 *  capabilities / missing OS permissions, toggling in place via useGrant), bound accounts, sign out. */
function MeDetail({
  own,
  boundPeers,
  ownComputers,
  sharedComputers,
}: {
  own?: Login;
  boundPeers: { peer: App; url?: string; people: Login[] }[];
  ownComputers: App[];
  sharedComputers: App[];
}) {
  const got = useMe().data;
  const me = got ?? NO_ME;
  const devicesBlock = <DesktopComputersBlock ownComputers={ownComputers} sharedComputers={sharedComputers} />;
  return (
    <div className="flex flex-col">
      {own ? (
        <LoginDetail key={own.id} l={own} top={devicesBlock} />
      ) : (
        <>
          <Head name={me.name} title={t("manage.accounts")} />
          {devicesBlock}
        </>
      )}
      <MyAccounts peers={boundPeers} />
      {/* Keep SignOut out of the bottom-right foot danger zone so rapid clicks never hit it by accident. */}
      {got && (!got.local || !!got.login) && (
        <div className="flex justify-start pt-4">
          <SignOut local={got.local} />
        </div>
      )}
    </div>
  );
}

/** Connected desktop devices on the Account page (kumo #36, #241, #317, #319): placed at the top
 *  under the profile head, reusing the shared ModBar component (web/src/modbar.tsx) for 终端与文件,
 *  Computer Use, and Link (Agent 驱动). Widening goes through useGrant / desktop native confirmation;
 *  remote devices' Link tile is strictly read-only (never touches server-to-server Link switches). */
function DesktopComputersBlock({
  ownComputers,
  sharedComputers,
}: {
  ownComputers: App[];
  sharedComputers: App[];
}) {
  const appState = useApp();
  const curSrv = appState?.servers.find((s) => s.current);
  const selfName = curSrv?.computer || appState?.name || "";
  const [joinBusy, setJoinBusy] = useState(false);

  const isThisDevice = (a: App) => !!appState && !!curSrv && !curSrv.local && !!selfName && a.name === selfName;
  const ordered = [...ownComputers].sort((a, b) => Number(isThisDevice(b)) - Number(isThisDevice(a)));
  const hasThisEntry = ordered.some(isThisDevice);
  const showCurrentUnjoined = !!appState && !!curSrv && !curSrv.local && !hasThisEntry;
  const showCurrentLocal = !!appState && !!curSrv?.local;

  if (!showCurrentUnjoined && !showCurrentLocal && ordered.length === 0 && sharedComputers.length === 0) {
    return null;
  }

  return (
    <>
      {(showCurrentUnjoined || showCurrentLocal || ordered.length > 0) && (
        <Block title={t("computers.devices")}>
          {showCurrentLocal && (
            <div className="flex items-center gap-3 px-2.5 py-2">
              <ServerFace here size={FACE} />
              <div className="flex min-w-0 flex-1 flex-col">
                <span className="flex min-w-0 items-center gap-1.5">
                  <span className="truncate text-md font-medium text-ink">{appState?.name || t("computers.thisHost")}</span>
                  <span className="g-tag shrink-0 rounded-sm px-1.5 text-[11px] leading-4.5 text-ink-2">{t("link.desktopHere")}</span>
                </span>
                <span className="truncate text-xs text-ink-3">{t("computers.localRunning")}</span>
              </div>
            </div>
          )}
          {showCurrentUnjoined && curSrv && (
            <div className="flex items-center gap-3 px-2.5 py-2">
              <Avatar name={selfName} size={FACE} icon={Monitor} />
              <div className="flex min-w-0 flex-1 flex-col">
                <span className="flex min-w-0 items-center gap-1.5">
                  <span className="truncate text-md font-medium text-ink">{selfName}</span>
                  <span className="g-tag shrink-0 rounded-sm px-1.5 text-[11px] leading-4.5 text-ink-2">{t("link.desktopHere")}</span>
                </span>
                <span className="truncate text-xs text-ink-3">
                  {curSrv.standby ? t("link.standby") : t("computers.notJoined")}
                </span>
              </div>
              <MainKey
                busy={joinBusy}
                onClick={() => {
                  setJoinBusy(true);
                  ask("join-server", curSrv.url);
                  setTimeout(() => setJoinBusy(false), 1200);
                }}
              >
                {t("link.desktopJoin")}
              </MainKey>
            </div>
          )}
          <div className="flex flex-col gap-3">
            {ordered.map((a) => (
              <DirectComputerCard
                key={a.id}
                a={a}
                isThis={isThisDevice(a)}
                curSrv={isThisDevice(a) ? curSrv : undefined}
                rights={isThisDevice(a) ? appState?.rights : undefined}
              />
            ))}
          </div>
        </Block>
      )}
      {sharedComputers.length > 0 && (
        <Block title={t("computers.shared")}>
          <ComputerRows computers={sharedComputers} />
        </Block>
      )}
    </>
  );
}

function DirectComputerCard({
  a,
  isThis,
  curSrv,
  rights,
}: {
  a: App;
  isThis: boolean;
  curSrv?: { modShell?: boolean; modCU?: boolean; agent?: boolean; modAgent?: boolean };
  rights?: { key: string; name: string; ok: boolean }[];
}) {
  const nav = useContext(Nav);
  const qc = useQueryClient();
  const grant = useGrant(a);
  const m = a.computer;
  const standby = isStandbyComputer(a);
  const filesOn = !!m && !isNoFSRoots(m.roots);
  const [shellOpen, setShellOpen] = useState(false);
  const [shellAsked, setShellAsked] = useState<boolean | null>(null);
  const [cmdAsked, setCmdAsked] = useState<boolean | null>(null);
  const [cuAsked, setCUAsked] = useState<boolean | null>(null);
  const [linkAsked, setLinkAsked] = useState<boolean | null>(null);
  const missingRights = (rights ?? []).filter((r) => !r.ok);
  const { shellModOff, cuModOff, canToggleFiles, linkKnown, linkOn: linkTileOn, shellHeldBy, cuHeldBy } = computerModLocks(m, {
    isThis,
    curSrv,
    cuOn: cuAsked ?? undefined,
    linkOn: isThis ? (linkAsked ?? undefined) : undefined,
  });

  const shellTileOn = !shellModOff && (shellAsked ?? (filesOn || !!m?.shell));
  const cuTileOn = !cuModOff && (cuAsked ?? !!m?.cu);

  const shellTone: "on" | "need" | "off" = shellModOff ? "need" : shellTileOn ? "on" : "off";
  const shellText = shellModOff
    ? t("computers.modAppOff")
    : !shellTileOn
      ? t("computers.modOffState")
      : m?.roots?.length && !isNoFSRoots(m.roots)
        ? t("computers.foldersCount", { n: m.roots.length })
        : m?.shell
          ? t("grant.allFolders")
          : t("computers.filesOnly");

  const cuTone: "on" | "need" | "off" = cuModOff || (isThis && missingRights.length > 0) ? "need" : cuTileOn ? "on" : "off";
  const cuText = cuModOff
    ? t("computers.modAppOff")
    : isThis && missingRights.length > 0
      ? t("computers.rightsMissingCount", { n: missingRights.length })
      : cuTileOn
        ? t("computers.modOn")
        : t("computers.modOffState");

  const linkTone: "on" | "off" = linkTileOn ? "on" : "off";
  const linkText = !linkKnown ? t("computers.oldUnknown") : linkTileOn ? t("link.connected") : t("computers.modOffState");

  const toggleShellTile = async (on: boolean) => {
    if (shellModOff) {
      if (isThis) ask("console");
      return;
    }
    if (!canToggleFiles) return;
    if (!on && shellHeldBy) return;
    setShellAsked(on);
    // Toggle via Files: true/false so saved folder restrictions are preserved intact (CapGrantFiles).
    await grant({ files: on });
    setShellAsked(null);
  };

  const toggleCmd = async (on: boolean) => {
    if (!on && shellHeldBy) return;
    setCmdAsked(on);
    await grant({ shell: on });
    setCmdAsked(null);
  };

  const toggleCUTile = async (on: boolean) => {
    if (cuModOff) {
      if (isThis) ask("console");
      return;
    }
    if (!on && cuHeldBy) return;
    setCUAsked(on);
    await grant({ cu: on });
    setCUAsked(null);
  };

  const toggleLinkTile = (on: boolean) => {
    // Only the current Desktop App device can toggle its own Link; remote devices stay read-only.
    if (!isThis) return;
    setLinkAsked(on);
    ask("set", JSON.stringify({ link: on }));
    setTimeout(() => setLinkAsked(null), 1500);
  };

  return (
    <div data-direct-computer={a.id} className="@container flex flex-col gap-1.5">
      <ItemRow
        id={`computer:${a.id}`}
        face={<ComputerFace a={a} size={FACE} />}
        name={
          <span className="flex min-w-0 items-center gap-1.5">
            <span className={cn("truncate", !a.online && "text-ink-3")}>{a.name}</span>
            {isThis && <span className="g-tag shrink-0 rounded-sm px-1.5 text-[11px] leading-4.5 text-ink-2">{t("link.desktopHere")}</span>}
          </span>
        }
        line={
          <>
            {standby ? <span>{t("link.standby")}</span> : <Seen online={a.online} at={Math.max(m?.seenAt ?? 0, a.lastSeenAt ?? 0) || a.createdAt || 0} />}
            <span>{osName(m)}</span>
            {!!a.users?.length && <span>{t("share.count", { n: a.users.length })}</span>}
          </>
        }
        end={<ChevronRight size={15} className="shrink-0 text-ink-4" />}
        onClick={() => nav.open(`c:${a.id}`)}
        extra={ahead(() => rosterAhead(qc, a.id))}
      />
      {a.online && m && (
        <div className="flex flex-col gap-1.5 px-1">
          <ModBar
            cols={3}
            className="bg-paper"
            items={[
              {
                key: "shell",
                label: t("computers.shellMod"),
                icon: <TerminalIcon size={18} strokeWidth={1.8} />,
                on: shellTileOn,
                tone: shellTone,
                status: shellText,
                disabled: (!!shellHeldBy && shellTileOn) || (shellModOff && !isThis) || (!shellModOff && !canToggleFiles),
                tip: shellModOff && !isThis
                  ? t("computers.modOffRemote")
                  : shellHeldBy && shellTileOn
                    ? t("computers.heldBy", { name: shellHeldBy })
                    : !shellModOff && !canToggleFiles
                      ? t("computers.upgradeNeeded")
                      : undefined,
                onClick: () => (isThis && shellModOff ? ask("console") : filesOn && !shellModOff ? setShellOpen((o) => !o) : nav.open(`c:${a.id}`)),
                onToggle: (on) => void toggleShellTile(on),
              },
              {
                key: "cu",
                label: t("computers.cuMod"),
                icon: <Monitor size={18} strokeWidth={1.8} />,
                on: cuTileOn,
                tone: cuTone,
                status: cuText,
                disabled: (!!cuHeldBy && cuTileOn) || (cuModOff && !isThis),
                tip: cuModOff && !isThis
                  ? t("computers.modOffRemote")
                  : cuHeldBy && cuTileOn
                    ? t("computers.heldBy", { name: cuHeldBy })
                    : undefined,
                onClick: () => (isThis && cuModOff ? ask("console") : isThis && missingRights.length > 0 ? ask("right", missingRights[0]!.key) : nav.open(`c:${a.id}`)),
                onToggle: (on) => void toggleCUTile(on),
              },
              {
                key: "link",
                label: "Link",
                badge: <LinkTag label={t("computers.agentTag")} />,
                icon: <Link2 size={18} strokeWidth={1.8} />,
                on: linkTileOn,
                tone: linkTone,
                status: linkText,
                disabled: !isThis,
                tip: !isThis && !linkKnown ? t("computers.upgradeNeeded") : undefined,
                onClick: () => (linkTileOn && a.node ? nav.jump?.(`p:${a.node}`) : isThis ? ask("console") : nav.jump?.("links")),
                onToggle: toggleLinkTile,
              },
            ]}
          />

          {isThis && missingRights.length > 0 && (
            <div className="flex flex-col px-1.5">
              {missingRights.map((r) => (
                <Field key={r.key} label={r.name}>
                  <span className="flex items-center gap-2">
                    <span className="text-xs text-need">{t("computers.rightMissing")}</span>
                    <button type="button" onClick={() => ask("right", r.key)} className={cn(KEY, "h-7 px-2.5 text-xs")}>
                      {t("computers.grantRight")}
                    </button>
                  </span>
                </Field>
              ))}
            </div>
          )}

          {!shellModOff && (
            <Unfold open={shellOpen && filesOn}>
              <div className="flex flex-col px-1.5">
                <Field label={t("apps.shell")}>
                  {(() => {
                    const cmdOn = cmdAsked ?? !!m.shell;
                    const cmdLocked = !!shellHeldBy && cmdOn;
                    const sw = <Switch label={t("apps.shell")} on={cmdOn} disabled={cmdLocked} onChange={(on) => void toggleCmd(on)} />;
                    return cmdLocked ? <Tip label={t("computers.heldBy", { name: shellHeldBy })}><span className="inline-flex">{sw}</span></Tip> : sw;
                  })()}
                </Field>
                {filesOn && <ComputerFolders a={a} m={m} grant={grant} />}
              </div>
            </Unfold>
          )}
        </div>
      )}
    </div>
  );
}

/** The Lite Bash script connections and attached phones visible to this login (restored from 63309a85). */
function ComputersPage({
  own,
  shared,
  canAdd,
  phones,
  phonesLoaded,
  phonesLoading,
  phonesError,
  onPhonesRetry,
  canAddPhone,
}: {
  own: App[];
  shared: App[];
  canAdd: boolean;
  phones: Phone[];
  phonesLoaded: boolean;
  phonesLoading: boolean;
  phonesError: string;
  onPhonesRetry: () => void;
  canAddPhone: boolean;
}) {
  const nav = useContext(Nav);
  return (
    <div className="flex flex-col">
      <Head name={t("manage.computers")} />
      <Block title={t("computers.mine")}>
        {own.length > 0 ? (
          <ComputerRows computers={own} />
        ) : (
          <p className="m-0 px-2.5 py-2 text-xs leading-5 text-ink-3">{t("computers.empty")}</p>
        )}
        {canAdd && <AddComputerRow id="computer-add" />}
      </Block>
      {shared.length > 0 && (
        <Block title={t("computers.shared")}>
          <ComputerRows computers={shared} />
        </Block>
      )}
      <PhonesBlock phones={phones} loaded={phonesLoaded} loading={phonesLoading} error={phonesError} onRetry={onPhonesRetry} canAdd={canAddPhone} open={(id) => nav.open(`o:${id}`)} add={() => nav.open(NEW_PHONE)} />
    </div>
  );
}

function AddComputerPage() {
  return (
    <div className="flex flex-col">
      <Head name={t("manage.addComputer")} />
      <AddComputer />
    </div>
  );
}

/** 请求: what waits on a person, each its card as the chat and the sidebar's 需要你 draw it (kumo,
 *  2026-12-08: one family, an app asking to join too: icon, title, what it waits on, 拒绝 and 允许,
 *  its details folded the same way). */
function RequestsList({ needs, shown }: { needs: Need[]; shown: Need[] }) {
  const liveIds = new Set(needs.map((c) => c.id));
  return (
    <div className="flex flex-col">
      <Head name={t("manage.requests")} />
      <SecretHere at={NEED_HERE} />
      <div className="@container flex flex-col gap-2 pb-2">
        {shown.map((c) => (
          <ConfirmCard key={c.id} c={c} at={NEED_HERE} live={liveIds.has(c.id)} />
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
  const qc = useQueryClient();
  const codeAhead = useAhead(() => joinCodeAhead(qc), [qc]);
  return <AddItemRow id={id} label={t("manage.addComputer")} onClick={() => nav.open(NEW_COMPUTER)} extra={codeAhead} />;
}

/** 凭据 (docs/access.md "成员": this machine's own way in alone): what waits on top, then each, a
 *  line making a new one. */
function SecretsList() {
  const nav = useContext(Nav);
  return (
    <div className="flex flex-col">
      <Head name={t("manage.secrets")} />
      <div className="flex flex-col gap-2 py-2">
        <SecretsPane open={(name) => nav.open(`s:${name}`)} />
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
        title={s.name}
        avatar={master ? (size) => <Avatar src={master.avatar} name={master.name} size={size} pattern={personPattern(s.master)} /> : undefined}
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
        <MachineMembers machine={`secret:${s.name}`} manage={!!s.manage} />
      </Block>
      {s.manage && <SureFoot label={t("secrets.delete")} sure={t("secrets.deleteSure")} run={() => void deleteSecret(qc, s.name)} />}
    </div>
  );
}

/** 脚本与定时（工作台单页列表，kumo #995, #1006, #1008）：无静态权限，展示频道、cron、创建者与实时运行持有人。 */
function ScriptsPage() {
  const { data } = useQuery<ActorList | null>({ ...actorsQ(), refetchInterval: 4_000 });
  const scripts = data?.scripts ?? [];
  const crons = data?.crons ?? [];
  return (
    <div className="flex flex-col">
      <Head name={t("settings.scripts")} />
      {scripts.length === 0 && crons.length === 0 ? (
        <Block>
          <p className="m-0 px-2.5 py-2 text-xs text-ink-3">{t("manage.none")}</p>
        </Block>
      ) : (
        <>
          {scripts.length > 0 && (
            <Block title={t("actors.scripts")} note={scripts.length}>
              {scripts.map((a) => (
                <ScriptActorRow key={a.who} a={a} kind="script" />
              ))}
            </Block>
          )}
          {crons.length > 0 && (
            <Block title={t("actors.crons")} note={crons.length}>
              {crons.map((a) => (
                <ScriptActorRow key={a.who} a={a} kind="cron" />
              ))}
            </Block>
          )}
        </>
      )}
    </div>
  );
}

function ScriptActorRow({ a, kind }: { a: ActorInfo; kind: "script" | "cron" }) {
  const off = !a.enabled && !a.runAs;
  return (
    <ItemRow
      id={`actor:${a.who}`}
      faded={off}
      face={
        <span className={cn("inline-flex shrink-0", off && "opacity-50 grayscale")}>
          <Disc>{kind === "script" ? <FileCode2 size={16} /> : <Clock size={16} />}</Disc>
        </span>
      }
      name={<span className={cn("truncate", off && "text-ink-3")}>{a.name}</span>}
      line={
        <>
          {a.channel && <span>#{a.channel}</span>}
          {a.cron && <span className="font-mono">{a.cron}</span>}
          {a.owner && <span>{t("actors.creator", { name: a.owner.name })}</span>}
          {!a.enabled && <span>{t("actors.disabled")}</span>}
        </>
      }
      end={<RunPill holder={a.runAs} />}
    />
  );
}

/** 成员页：本机默认展开（kumo，2026-12-23），已配对的出站 Link 对端收起，点击原地展开（kumo #1435–#1440），不再跳二级页。 */
function MembersOverviewPage({
  logins,
  invites,
  invite,
  pairedLinks,
  apps,
  appLogins,
}: {
  logins: Login[];
  invites: PendingInvite[];
  invite: boolean;
  pairedLinks: ServerLink[];
  apps: App[];
  appLogins: (id: string) => Login[];
}) {
  const me = useMe().data;
  const manage = isMaster(me) || !!me?.admin;
  const nav = useContext(Nav);
  const qc = useQueryClient();
  useEffect(() => {
    peerMembersAhead(qc);
  }, [qc, apps]);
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
      <Head name={t("settings.members")} />
      <Block>
        <div className="flex flex-col gap-1">
          <FoldCard
            who="m:local"
            defaultOpen
            bodyClass="pr-3 pb-3 pl-3 sm:pl-[52px]"
            extra={{
              "data-flip": "item:m:local",
              ...ahead(() => {
                void qc.prefetchQuery(accessQ("host"));
                peerMembersAhead(qc);
              }),
            }}
            head={
              <>
                <ServerFace size={FACE} />
                <div className="flex min-w-0 flex-1 flex-col">
                  <span className="truncate text-md font-medium text-ink">{t("settings.local")}</span>
                  <span className="truncate text-xs text-ink-3">{t("manage.count", { n: logins.length })}</span>
                </div>
              </>
            }
          >
            <LocalMembers logins={logins} onRemove={(l) => void revoke(qc, l.id, l.name)} own={(l) => <LoginRows l={l} />} />
            {pending.map((p) => (
              <Fragment key={p.key}>{p.node}</Fragment>
            ))}
            {invite && <AddItemRow id="invite-add" label={t("manage.newInvite")} compact onClick={() => nav.open(NEW_INVITE)} />}
          </FoldCard>
          <ApplyCard />
          {pairedLinks.map((l) => (
            <LinkMemberFoldCard
              key={`m:${l.id}`}
              l={l}
              peer={peerOf(l, apps)}
              peerLogins={l.app ? appLogins(l.app) : []}
              manage={manage}
            />
          ))}
        </div>
      </Block>
    </div>
  );
}

/** 允许申请 (kumo, 2026-12-24; config public.apply), off at first: who applies for an account or a
 *  connection is told of nowhere but in this card's count, and can only be deleted; on, each is a
 *  request (请求) as any other, answered there or here. */
function ApplyCard() {
  const api = useApi();
  const qc = useQueryClient();
  const s = useSettings().data;
  const bash = !!useMe().data?.bash;
  const { list, closed } = useApplied();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  if (open && !list.length) setOpen(false);
  // One answered is drawn on, as it was, while it folds away (Unfold).
  const seen = useRef(new Map<string, { c: Need; closed: boolean }>());
  for (const c of list) seen.current.set(c.id, { c, closed });
  const cards = [...seen.current.values()].sort((a, b) => a.c.createdAt - b.c.createdAt);
  if (s?.apply === undefined) return null; // another Iridium's, of a version without it
  const set = (apply: boolean) => {
    setBusy(true);
    void api.putSettings({ apply }).then(
      (got) => (setBusy(false), qc.setQueryData(["settings"], got), void qc.invalidateQueries({ queryKey: ["needs"] })),
      (e) => (setBusy(false), toast(t("apply.allow"), { error: true, description: errText(e) })),
    );
  };
  return (
    <FoldCard
      who="apply"
      open={open && list.length > 0}
      onOpenChange={(o) => setOpen(o && list.length > 0)}
      bare={!list.length}
      bodyClass="pr-3 pb-3 pl-3 sm:pl-[52px]"
      aside={<Switch label={t("apply.allow")} on={s.apply} disabled={busy || !bash} onChange={set} />}
      head={
        <>
          <Disc>
            <UserPlus size={18} />
          </Disc>
          <div className="flex min-w-0 flex-1 flex-col">
            <span className="truncate text-md font-medium text-ink">{t("apply.allow")}</span>
            <span className="truncate text-xs text-ink-3">{list.length ? t("apply.count", { n: list.length }) : t("apply.none")}</span>
          </div>
        </>
      }
    >
      <div className="@container flex flex-col">
        {cards.map((x) => (
          <Unfold key={x.c.id} open={list.includes(x.c)}>
            <ConnectCard {...x} />
          </Unfold>
        ))}
      </div>
    </FoldCard>
  );
}

/** Remote peer member card in Settings › Members: makes the access direction explicit
 *  ("Members from <peer> · Access here") and counts the same merged person list shown when unfolded. */
function LinkMemberFoldCard({
  l,
  peer: p,
  peerLogins,
  manage,
}: {
  l: ServerLink;
  peer?: App;
  peerLogins: Login[];
  manage: boolean;
}) {
  const qc = useQueryClient();
  const name = p?.name || l.name;
  const on = l.on !== false;
  const connected = on && (!!l.connected || !!p?.online);
  const key = `m:${l.id}`;
  const { people } = useLinkPeople(l, peerLogins, connected);
  return (
    <FoldCard
      who={key}
      faint={!connected}
      bodyClass="pr-3 pb-3 pl-3 sm:pl-[52px]"
      extra={{
        "data-flip": `item:${key}`,
        ...ahead(() => {
          void qc.prefetchQuery(linkAccessQ(l.id));
          if (l.app) void qc.prefetchQuery(peerLoginsQ(l.app));
        }),
      }}
      head={
        <>
          <span className={cn("inline-flex shrink-0 rounded-full transition-[opacity,filter] duration-(--dur-2)", !connected && "opacity-50 grayscale")}>
            <PeerFace src={p?.avatar} id={p?.id || l.app || l.id} name={name} size={FACE} />
          </span>
          <div className="flex min-w-0 flex-1 flex-col">
            <span className="flex min-w-0 items-center gap-1.5">
              <span className={cn("truncate text-md font-medium", connected ? "text-ink" : "text-ink-3")}>{t("members.fromPeer", { name })}</span>
              <span className="g-tag shrink-0 rounded-full px-1.5 py-px text-[10.5px] leading-4 text-ink-3">{t("members.accessLocal")}</span>
            </span>
            <span className="truncate text-xs text-ink-3">{t("manage.count", { n: people.length })}</span>
          </div>
          {connected && <span className="size-1.5 shrink-0 rounded-full bg-run" aria-hidden />}
        </>
      }
    >
      <div inert={!on || undefined} className={cn("flex flex-col transition-opacity duration-(--dur-2)", !on && "opacity-45")}>
        <LinkMembers l={l} peerLogins={peerLogins} manage={manage} />
      </div>
    </FoldCard>
  );
}

/** Bot: each a card, folded (kumo, 2026-12-19), the newest first; under them, a new one's row. */
function BotsPage({ bots, focusBot }: { bots: App[]; focusBot?: string }) {
  const me = useMe().data;
  const nav = useContext(Nav);
  const sorted = [...bots].sort((a, b) => (b.createdAt ?? 0) - (a.createdAt ?? 0) || a.id.localeCompare(b.id));
  return (
    <div className="flex flex-col">
      <Head name={t("settings.bots")} />
      <Block>
        {sorted.length === 0 ? (
          <p className="m-0 px-2.5 py-2 text-xs text-ink-3">{t("manage.none")}</p>
        ) : (
          <div className="flex flex-col gap-1">
            {sorted.map((a) => (
              <BotCard key={a.id} a={a} defaultOpen={focusBot === a.id} />
            ))}
          </div>
        )}
        {managesApps(me) && <AddItemRow id="bot-add" label={t("bot.newTitle")} onClick={() => nav.open(NEW_BOT)} />}
      </Block>
    </div>
  );
}

/** A Bot's face, grey while no program is connected as it. */
const BotFace = ({ a, size }: { a: App; size: number }) => (
  <span className={cn("inline-flex shrink-0 rounded-full transition-[opacity,filter] duration-(--dur-2)", !a.online && "opacity-50 grayscale")}>
    <Avatar src={a.avatar} name={a.name} size={size} type="bot" />
  </span>
);

function BotCard({ a, defaultOpen }: { a: App; defaultOpen?: boolean }) {
  const nav = useContext(Nav);
  const api = useApi();
  const me = useMe().data;
  const qc = useQueryClient();
  const canEdit = !!me && (me.admin || a.owner?.id === me.login);
  const face = useFacePick((b) => api.profile({ avatar: b }, a.id).then(() => qc.invalidateQueries({ queryKey: ["apps"] })));
  const [allChannels, setAllChannels] = useState(false);
  // Its colour as picked, before the list says it again.
  const [color, setColor] = useState<Color | "">(a.color ?? "");
  const paint = (c: Color | "") => {
    const was = color;
    setColor(c);
    api.appColor(a.id, c).then(
      () => qc.invalidateQueries({ queryKey: ["apps"] }),
      (e) => (setColor(was), toast(t("bot.colour"), { error: true, description: errText(e) })),
    );
  };
  const sure = useSure(() => void revoke(qc, a.id, a.name));
  // 接入: what a program connects as it with. None yet: its first TOKEN is made as the page opens.
  const token = useBotToken(a);
  const join = async () => {
    if (a.hasToken || (await token.make())) nav.open(`j:${a.id}`);
  };
  const channels = a.channels ?? [];
  const into = async (ids: string[]) => {
    try {
      for (const id of ids) await api.addPerson(id, appPrefix(a));
    } catch (e) {
      toast(t("bot.channels"), { error: true, description: errText(e) });
    }
    void qc.invalidateQueries({ queryKey: ["apps"] });
  };
  const shownChannels = allChannels ? channels : channels.slice(0, 4);
  const owner = (useApps().data?.logins ?? []).find((l) => l.id === a.owner?.id);
  return (
    <>
      {face.crop}
      {face.input}
      <FoldCard
        who={a.id}
        ariaLabel={a.name}
        defaultOpen={!!defaultOpen}
        bodyClass="pr-3 pb-3 pl-3 sm:pl-[52px]"
        head={
          <span className="flex min-h-[36px] min-w-0 flex-1 items-center gap-2.5">
            <BotFace a={a} size={FACE} />
            <span className="flex min-w-0 flex-1 flex-col">
              <span className={cn("flex min-w-0 text-sm leading-5", !a.online && "text-ink-3")}>
                <Marked color={a.color || undefined}>{a.name}</Marked>
              </span>
              <span className="no-bar flex h-[18px] items-center gap-2 overflow-x-auto text-[11.5px] whitespace-nowrap text-ink-3">
                <span>{a.online ? t("bot.online") : t("bot.offline")}</span>
                <span>{a.owner ? t("actors.creator", { name: a.owner.name }) : t("bot.noOwner")}</span>
              </span>
            </span>
            {a.runAs ? <RunPill holder={a.runAs} /> : a.online ? <span className="size-1.5 shrink-0 rounded-full bg-run" aria-hidden /> : null}
          </span>
        }
      >
        {canEdit && (
          <div className="flex items-center gap-2.5 px-2 py-1.5">
            <AvatarKey label={t("term.avatar")} onClick={face.open} src={a.avatar} name={a.name} size={32} type="bot" />
            <Name id={a.id} name={a.name} />
          </div>
        )}
        {canEdit && (
          <Field label={t("bot.colour")}>
            <ColorDots value={color || undefined} onChange={paint} />
          </Field>
        )}
        <Field label={t("actors.creatorLabel")}>
          {a.owner ? (
            <span className="flex items-center gap-1.5 text-sm">
              <Avatar src={owner?.avatar} name={a.owner.name} size={18} pattern={owner && personPattern(loginID(owner))} />
              <span>{a.owner.name}</span>
            </span>
          ) : (
            <span className="text-sm text-ink-3">{t("bot.noOwner")}</span>
          )}
        </Field>
        {a.runAs && (
          <Field label={t("actors.runAccess")}>
            <RunPill holder={a.runAs} showChannel />
          </Field>
        )}
        {canEdit && (
          <Field label={t("bot.join")} onClick={() => void join()}>
            {a.hasToken ? t("bot.joinSet") : t("bot.joinUnset")}
          </Field>
        )}
        {canEdit && !channels.length && <ChannelPicker label={t("bot.channels")} picked={[]} set={(ids) => void into(ids)} />}
        {channels.length > 0 && (
          <Field label={t("bot.channels")}>
            <div className="flex min-w-0 flex-wrap items-center gap-1">
              {shownChannels.map((ch) => (
                <button
                  key={ch.id}
                  type="button"
                  onClick={() => go({ name: "chat", id: ch.id })}
                  className="g-press flex h-6 max-w-44 items-center gap-1 rounded-md px-2 text-xs text-ink-2 hover:g-picked hover:text-ink"
                >
                  <span className="truncate">{ch.name || ch.id}</span>
                </button>
              ))}
              {!allChannels && channels.length > 4 && (
                <button type="button" onClick={() => setAllChannels(true)} className="g-press h-6 rounded-md px-2 text-xs text-ink-3 hover:g-picked hover:text-ink">
                  {t("bot.moreChannels", { n: channels.length - 4 })}
                </button>
              )}
            </div>
          </Field>
        )}
        {canEdit && (
          <div className="mt-2 flex justify-end border-t border-edge pt-2">
            <button type="button" onClick={sure.press} onBlur={sure.disarm} className={cn("g-press h-7 rounded-md px-2.5 text-xs text-err hover:bg-err/10", sure.armed && "g-picked font-medium")}>
              {sure.armed ? t("bot.deleteSure") : t("bot.delete")}
            </button>
          </div>
        )}
      </FoldCard>
    </>
  );
}

/** A Bot's TOKEN: tok, one just made, shown once; make: its first or a new one (the old one void). */
function useBotToken(a: App) {
  const api = useApi();
  const qc = useQueryClient();
  const secret = useSecret();
  return {
    tok: secret && "token" in secret && secret.bot === a.id ? secret.token : "",
    make: async () => {
      try {
        const r = await api.botToken(a.id);
        showSecret({ bot: a.id, token: r.token, at: BOT_HERE });
        void qc.invalidateQueries({ queryKey: ["apps"] });
        return true;
      } catch (e) {
        toast(t("bot.join"), { error: true, description: errText(e) });
        return false;
      }
    },
  };
}

/** 接入 (kumo, 2026-12-24): the address and TOKEN a program connects as Bot a with, the TOKEN only as
 *  it was just made, once (the server keeps none to show); 取消接入: the TOKEN void, the Bot stays. */
function BotJoin({ a }: { a: App }) {
  const api = useApi();
  const qc = useQueryClient();
  const nav = useContext(Nav);
  const origin = usePublic()?.origin || location.origin;
  const { tok, make } = useBotToken(a);
  const drop = async () => {
    try {
      await api.dropBotToken(a.id);
      await qc.invalidateQueries({ queryKey: ["apps"] });
      nav.back?.();
    } catch (e) {
      toast(t("bot.unjoin"), { error: true, description: errText(e) });
    }
  };
  const again = (
    <SureKey label={t("manage.renewToken")} sure={t("manage.renewSure")} run={() => void make()} className="size-8">
      <RefreshCw size={15} />
    </SureKey>
  );
  return (
    <div className="flex flex-1 flex-col">
      <Head avatar={(size) => <BotFace a={a} size={size} />} title={t("bot.join")} name={a.name} figures={<BotState a={a} />} />
      <Block>
        <CopyLine label={t("manage.endpoint")} text={origin} />
        {tok ? (
          <CopyLine label={t("manage.token")} text={tok} note={t("manage.once")} secret keys={again} />
        ) : (
          <Field label={t("manage.token")}>
            <span className="text-ink-3">{t("manage.linkHidden")}</span>
            {again}
          </Field>
        )}
      </Block>
      <SureFoot label={t("bot.unjoin")} sure={t("bot.unjoinSure")} run={() => void drop()} />
    </div>
  );
}

const BotState = ({ a }: { a: App }) =>
  a.online ? (
    <span className="flex items-center gap-1.5">
      <span className="size-1.5 shrink-0 rounded-full bg-run" aria-hidden />
      {t("bot.online")}
    </span>
  ) : (
    <span>{t("bot.offline")}</span>
  );

/** Connections from this computer to other Iridium servers. */
function JoinedRows({ list }: { list: Joined[] }) {
  const api = useApi();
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
  const api = useApi();
  const qc = useQueryClient();
  const [name, setName] = useState("");
  const [row, setRow] = useState<Row>(inviteRow);
  const [peers, setPeers] = useState<PeerGrant[]>([]);
  const [busy, setBusy] = useState(false);
  const make = async () => {
    setBusy(true);
    try {
      const inv = await api.invite(name.trim(), { ...grantOfRow(row), ...(peers.length ? { peers } : {}) });
      keepInviteRow(row);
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
      </Block>
      <InviteRights row={row} put={(p) => setRow((was) => ({ ...was, ...p }))} peers={peers} setPeers={setPeers} />
      <div className="flex justify-end gap-2 pt-3">
        <SecondKey onClick={() => done()}>{t("me.cancel")}</SecondKey>
        <MainKey type="submit" busy={busy}>
          {t("manage.makeLink")}
        </MainKey>
      </div>
    </form>
  );
}

function InviteRights({ row, put, peers, setPeers }: { row: Row; put: (p: Partial<Row>) => void; peers: PeerGrant[]; setPeers: (next: PeerGrant[]) => void }) {
  const qc = useQueryClient();
  const groups = useShownGroups();
  useEffect(() => {
    peerMembersAhead(qc);
  }, [qc]);
  return (
    <Block>
      <div className="px-2.5 pb-1">
        <LocalNodeHead />
        <Rights kind="person" row={row} put={put} kinds={AGENTS} groups={groups} groupIds={groups.map((g) => g.id)} />
        <InvitePeerRights peers={peers} setPeers={setPeers} />
      </div>
    </Block>
  );
}

/** An invite not taken yet: its link, and what its login gets, changed at once as a member's is. */
export function InviteDetail({ i, gone }: { i: PendingInvite; gone: () => void }) {
  const api = useApi();
  const qc = useQueryClient();
  const name = i.setup ? t("term.setup") : i.name || t("manage.unusedInvite");
  // What was pressed, till the server has the last of it.
  const [draft, setDraft] = useState<{ row: Row; peers?: PeerGrant[] } | null>(null);
  const mutationKey = ["invite", i.id];
  const save = useMutation({
    mutationKey,
    scope: { id: "invite:" + i.id },
    mutationFn: (d: { row: Row; peers?: PeerGrant[] }) => api.setInvite(i.id, { ...grantOfRow(d.row), ...(d.peers !== undefined ? { peers: d.peers } : {}) }),
    onError: (e) => toast(t("guest.failed"), { error: true, description: errText(e) }),
    onSettled: async () => {
      if (qc.isMutating({ mutationKey }) > 1) return;
      await qc.invalidateQueries({ queryKey: ["apps"] });
      if (qc.isMutating({ mutationKey }) <= 1) setDraft(null);
    },
  });
  const g = i.grant;
  const row = draft?.row ?? (g && { admin: !!g.admin, all: !!g.all, guilds: g.guilds ?? [], harness: g.harness ?? [], shareLink: false });
  const peers = draft?.peers ?? i.peers ?? [];
  return (
    <div className="flex flex-1 flex-col">
      <Head
        name={name}
        figures={i.expiresAt ? <span>{t("term.until", { time: clock(i.expiresAt) })}</span> : undefined}
      />
      <InviteLink id={i.id} />
      {row && (
        <InviteRights
          row={row}
          peers={peers}
          put={(p) => {
            const next = { row: { ...row, ...p }, ...(draft?.peers !== undefined ? { peers: draft.peers } : {}) };
            setDraft(next);
            save.mutate(next);
          }}
          setPeers={(nextPeers) => {
            const next = { row, peers: nextPeers };
            setDraft(next);
            save.mutate(next);
          }}
        />
      )}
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

/** How a login gets in, each line unfolding under it: its passkeys, its devices, its GitHub. On its
 *  own page, and on one's own card in 成员 (kumo, 2026-12-22, #275). */
function LoginRows({ l }: { l: Login }) {
  const me = useMe().data;
  const full = managesApps(me);
  const member = `${l.app}/${l.id}`;
  const gh = useQuery(githubQ).data?.bindings?.find((b) => b.member === member);
  const mine = useOwn() === member;
  const [open, setOpen] = useState<"" | "passkeys" | "github" | "devices">("");
  const flip = (x: "passkeys" | "github" | "devices") => () => setOpen((o) => (o === x ? "" : x));
  const is = (x: "passkeys" | "github" | "devices") => open === x;
  useQuery({ ...passkeysQ(l.id), enabled: !!me?.public }); // asked ahead: it unfolds whole
  useQuery({ ...devicesQ(l.id), enabled: !!me?.public || !!me?.local });
  return (
    <>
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
    </>
  );
}

/** add: one's own, Lite Bash at the foot of its computers. */
export function LoginDetail({ l, computers = [], add, top }: { l: Login; computers?: App[]; add?: boolean; top?: ReactNode }) {
  const api = useApi();
  const qc = useQueryClient();
  const me = useMe().data;
  // Not a guest: anyone's, all of it. A guest sees its own alone (ManagePage): no 访客模式 to
  // change, nothing removed, its name and face its profile's (PUT me/profile).
  const full = managesApps(me);
  const bindings = useQuery(githubQ).data?.bindings ?? [];
  const member = `${l.app}/${l.id}`;
  // A bound account is one person across its set: show its effective name and face in the head so
  // the page matches the rest of the UI; editing either here updates this node's and adopts it.
  const mine = l.id === me?.login;
  const shownName = mine ? (me?.name || l.name) : l.name;
  const shownAvatar = mine ? (me?.avatar ?? l.avatar) : l.avatar;
  const face = useFacePick((b) =>
    api.profile({ avatar: b }, full ? l.id : undefined).then((next) => {
      if (mine) qc.setQueryData<Me>(["me"], (cur) => cur && { ...cur, avatar: next.avatar });
      return Promise.all([
        qc.invalidateQueries({ queryKey: ["apps"] }),
        qc.invalidateQueries({ queryKey: ["card"] }),
        mine && qc.invalidateQueries({ queryKey: ["me"] }),
      ]);
    }),
  );
  const editable = canEditAccess(me, member, l);
  const removable = full && !mine && !l.master;
  return (
    <div className="flex flex-1 flex-col">
      <Head
        avatar={(size) =>
          mine ? (
            // One's own: on its corner the device this page runs on, its messages' badge (profile.tsx).
            <span className="relative grid">
              <AvatarKey label={t("term.avatar")} onClick={face.open} src={shownAvatar} name={shownName} size={size} pattern={personPattern(me?.id) ?? personPattern(member)} />
              <DeviceKey />
            </span>
          ) : (
            <AvatarKey label={t("term.avatar")} onClick={face.open} src={shownAvatar} name={shownName} size={size} pattern={personPattern(member)} />
          )
        }
        title={mine ? t("manage.accounts") : shownName}
        name={<Name id={l.id} name={shownName} fixed={!full && !mine} self={mine && !full} />}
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
          <div className="px-2.5 pb-1">
            <AccessRights machine="host" who={member} />
          </div>
        </Block>
      )}
      {top}
      <Block>
        <Field label={t("machines.login")}>
          <span className="min-w-0 truncate font-mono text-xs text-ink-2 select-all">{member}</span>
          <CopyKey text={member} />
        </Field>
        <LoginRows l={l} />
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


/** 新建 Bot (kumo, 2026-12-24): a login of this node made as 申请账号 is, its face, name and colour,
 *  whose creator is the one here; what a program connects as it with comes after, on its 接入.
 *  done: the Bot made. */
function NewBot({ done }: { done: (id: string) => void }) {
  const api = useApi();
  const qc = useQueryClient();
  const me = useMe().data;
  const [name, setName] = useState("");
  const [color, setColor] = useState<Color | "">("");
  const [busy, setBusy] = useState(false);
  // Its face, picked (and cropped) before it is made: given to it as it is made.
  const [face, setFace] = useState<{ blob: Blob; url: string } | null>(null);
  const pick = useFacePick(async (b) => setFace((old) => (old && URL.revokeObjectURL(old.url), { blob: b, url: URL.createObjectURL(b) })));
  // An appearance supplies the picture. The Bot has its own colour.
  const appearances = useAppearances();
  const [appearance, setAppearance] = useState<Appearance | null>(null);
  const take = (id: string) => {
    const d = appearances.find((r) => r.id === id) ?? null;
    setAppearance(d);
  };
  const ready = !!name.trim();
  const make = async () => {
    if (!ready) return;
    setBusy(true);
    try {
      // A face still being cropped: as it is framed (not lost for want of 完成).
      const avatar = (await pick.finish()) ?? face?.blob;
      const bot = await api.makeBot(name.trim(), { ...(color ? { color } : {}), ...(appearance ? { appearance: appearance.id } : {}) });
      if (avatar) await api.profile({ avatar }, bot.id).catch((e) => toast(t("term.avatar"), { error: true, description: errText(e) }));
      await qc.invalidateQueries({ queryKey: ["apps"] });
      done(bot.id);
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
      <Head name={t("bot.newTitle")} />
      {pick.crop}
      {pick.input}
      <div className="flex w-full flex-col sm:max-w-90">
        <div className="px-2.5 pt-2 pb-5">
          <AvatarKey label={t("term.avatar")} onClick={pick.open} src={face?.url ?? appearance?.avatar} name={name.trim() || "?"} size={76} type="bot" />
        </div>
        <div className="px-2.5 pb-3">
          <input autoFocus={fine()} value={name} maxLength={32} placeholder={t("term.name")} aria-label={t("term.name")} onChange={(e) => setName(e.target.value)} className="no-ring g-field h-11.5 w-full min-w-0 rounded-[14px] px-3.5 text-base placeholder:text-ink-3" />
        </div>
        <Field label={t("bot.colour")}>
          <ColorDots value={color || undefined} onChange={setColor} />
        </Field>
        {appearances.length > 0 && (
          <Field label={t("bot.appearance")}>
            <Choose
              value={appearance?.id ?? ""}
              label={t("bot.appearance")}
              onChange={take}
              options={[{ value: "", label: t("manage.none") }, ...appearances.map((d) => ({ value: d.id, label: d.name, ...(d.folder ? { group: d.folder } : {}) }))]}
            />
          </Field>
        )}
        {me && (
          <Field label={t("actors.creatorLabel")}>
            <span className="flex items-center gap-1.5">
              <Avatar src={me.avatar} name={me.name} size={18} pattern={me.id} />
              <span>{me.name}</span>
            </span>
          </Field>
        )}
        <div className="px-2.5 pt-5">
          <button type="submit" disabled={!ready || busy} className="g-press g-picked h-11.5 w-full rounded-[14px] text-[15px] font-semibold disabled:opacity-45">
            {t("manage.create")}
          </button>
        </div>
      </div>
    </form>
  );
}

/** A box typed in on a field's line (新建's address and name). */
const FIELD_BOX = "no-ring h-9 w-full min-w-0 rounded-md g-field px-2.5 text-sm placeholder:text-ink-3";

type NewLinkProps = { done: (row?: string) => void };

function NewLink({ done }: NewLinkProps) {
  const api = useApi();
  const qc = useQueryClient();
  const [url, setUrl] = useState("");
  const [busy, setBusy] = useState(false);
  const [way, setWay] = useState<"use" | "share" | "both">("use");
  const [member, setMember] = useState(false);
  const ready = !!hostOf(url);
  const make = async () => {
    if (!ready || busy) return;
    setBusy(true);
    try {
      const l = await api.newLink({
        v: 2,
        url: address(url),
        ...(way === "share" ? {} : { back: way === "use" ? { only: true } : {} }),
        ...(way !== "use" && member ? { member } : {}),
      });
      await qc.invalidateQueries({ queryKey: ["apps"] });
      done(`k:${l.id}`);
    } catch (e) {
      toast(t("manage.create"), { error: true, description: errText(e) });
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
      <Head name={t("link.add")} />
      <Block title={t("link.connection")}>
        <Field label={t("manage.endpoint")}>
          <input autoFocus={fine()} value={url} onChange={(e) => setUrl(e.target.value)} aria-label={t("manage.endpoint")} placeholder="https://" inputMode="url" autoCapitalize="none" autoCorrect="off" spellCheck={false} className={FIELD_BOX} />
        </Field>
        <div role="radiogroup" aria-label={t("link.mode")} className="mx-2.5 my-1 grid grid-cols-3 gap-0.5 rounded-lg bg-fill p-0.5">
          {(["use", "share", "both"] as const).map((w) => (
            <button
              key={w}
              type="button"
              role="radio"
              aria-checked={way === w}
              onClick={() => setWay(w)}
              className={cn("g-press h-8 rounded-md text-sm pointer-coarse:h-10", way === w ? SEG_ON : "text-ink-2 hover:text-ink")}
            >
              {t(`link.way.${w}`)}
            </button>
          ))}
        </div>
        <Unfold open={way !== "use"}>
          <MemberGrant on={member} onChange={setMember} />
        </Unfold>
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
  if (!l.connected && l.updating) {
    return (
      <>
        <span className="size-1.5 shrink-0 rounded-full" style={{ background: LINK_COLOR.updating }} aria-hidden />
        {t("top.updating")}
      </>
    );
  }
  if (!l.connected) return <>{t(l.error ? "status.offline" : "top.connecting")}</>;
  return (
    <>
      <span className="size-1.5 shrink-0 rounded-full bg-run" aria-hidden />
      {linkPathText(l.path, l.latency) || t("link.connected")}
    </>
  );
}

function linkPathText(path?: string, latency?: number): string {
  if (path === "direct") return latency && latency > 0 ? t("link.directMs", { ms: latency }) : t("link.direct");
  if (path === "public") return latency && latency > 0 ? t("link.publicMs", { ms: latency }) : t("link.public");
  return "";
}

/** Shared display label for a LAN network: human-readable network name on top, with CIDR and NIC tucked as muted secondary metadata. */
function DirectNetLabel({ name, addrs, iface, fallback }: { name?: string; addrs?: string[]; iface?: string; fallback?: string }) {
  const addrText = addrs?.filter(Boolean).join(" ") || "";
  const secondary = [addrText, iface].filter(Boolean).join(" · ");
  if (name) {
    return (
      <span className="flex min-w-0 flex-col">
        <span className="truncate text-sm text-ink">{name}</span>
        {secondary && <span className="truncate text-[11px] text-ink-3 tabular-nums">{secondary}</span>}
      </span>
    );
  }
  const primary = addrText || fallback || "";
  return (
    <span className="no-bar flex min-w-0 items-baseline gap-2 overflow-x-auto whitespace-nowrap">
      {primary && <span className="text-sm tabular-nums">{primary}</span>}
      {iface && <span className="text-xs text-ink-3">{iface}</span>}
    </span>
  );
}

function LinkDirectBlock({ ld }: { ld: LinkDirectSettings }) {
  const api = useApi();
  const qc = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [open, setOpen] = useState(false);
  const save = (patch: LinkDirectPatch) => {
    setBusy(true);
    void api.putSettings({ linkDirect: patch }).then(
      (got) => (setBusy(false), qc.setQueryData(["settings"], got)),
      (e) => (setBusy(false), toast(t("link.directTitle"), { error: true, description: errText(e) })),
    );
  };
  const current = ld.on && !ld.anynet ? (ld.current ?? []) : [];
  const allowedCount = current.filter((n) => n.auto || ld.nets.some((x) => x.gw === n.gw)).length;
  const summary = !ld.on
    ? t("link.directOff")
    : ld.anynet
      ? t("link.directAuto")
      : allowedCount > 0
        ? t("link.directAllowed", { n: allowedCount })
        : t("link.directNone");
  const expandable = current.length > 0;
  return (
    <div className="mt-2">
      <Block>
        <div className="flex min-h-11 items-center gap-2 px-2.5 py-1.5 pointer-coarse:min-h-12">
          {expandable ? (
            <button
              type="button"
              aria-expanded={open}
              onClick={() => setOpen((v) => !v)}
              className="flex min-w-0 flex-1 items-center gap-2 text-left outline-none"
            >
              <span className="flex min-w-0 flex-1 flex-col">
                <span className="truncate text-sm font-medium text-ink">{t("link.directTitle")}</span>
                <span className="truncate text-xs text-ink-3">{summary}</span>
              </span>
            </button>
          ) : (
            <span className="flex min-w-0 flex-1 flex-col">
              <span className="truncate text-sm font-medium text-ink">{t("link.directTitle")}</span>
              <span className="truncate text-xs text-ink-3">{summary}</span>
            </span>
          )}
          <Switch on={ld.on} disabled={busy} onChange={(on) => save({ on })} label={t("link.directTitle")} />
          {expandable && (
            <button
              type="button"
              aria-label={t("link.allowNet")}
              aria-expanded={open}
              onClick={() => setOpen((v) => !v)}
              className="g-press grid size-6 shrink-0 place-items-center rounded-md text-ink-4 hover:g-picked hover:text-ink"
            >
              <ChevronRight size={14} className={cn("transition-transform duration-(--dur-2)", open && "rotate-z-90")} aria-hidden />
            </button>
          )}
        </div>
        <Unfold open={open && expandable}>
          <div className="border-t border-edge/70 pt-1 pb-1.5">
            <PartLabel label={t("link.allowNet")} />
            {current.map((n) => {
              const trusted = ld.nets.some((x) => x.gw === n.gw);
              // Display name comes strictly from the live snapshot (never old ld.nets[].name).
              const netLabel = n.name || n.addrs?.filter(Boolean).join(" ") || n.gw;
              return (
                <div key={n.gw} className="flex min-h-10 min-w-0 items-center justify-between gap-3 px-2.5 py-1 pointer-coarse:min-h-11">
                  <DirectNetLabel name={n.name} addrs={n.addrs} iface={n.if} fallback={n.gw} />
                  {n.auto ? (
                    <span className="shrink-0 text-xs text-ink-3">{t("link.privateNet")}</span>
                  ) : (
                    <span className="shrink-0">
                      <Switch
                        on={trusted}
                        disabled={busy}
                        label={`${t("link.allowNet")} ${netLabel}`}
                        onChange={(on) => {
                          const rest = ld.nets.filter((x) => x.gw !== n.gw);
                          save({ nets: on ? [...rest, { gw: n.gw, ...(n.name ? { name: n.name } : {}) }] : rest });
                        }}
                      />
                    </span>
                  )}
                </div>
              );
            })}
          </div>
        </Unfold>
      </Block>
    </div>
  );
}

function CopyConfirmKey({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <MainKey onClick={() => void writeText(text).then(() => (setCopied(true), setTimeout(() => setCopied(false), 1800)), failed)}>
      {copied ? <Check size={14} aria-hidden /> : <Copy size={14} aria-hidden />}
      <span>{copied ? t("msg.copied") : t("link.copyConfirm")}</span>
    </MainKey>
  );
}

/** 服务器 Link 列表页（kumo #243）：仅服务器间 Link 与局域网直连。 */
function LinksPage({
  linkRows,
  linkOrder,
  canReorder,
  focusKey,
}: {
  linkRows: LinkRowEntry[];
  linkOrder?: string[];
  canReorder: boolean;
  focusKey?: string;
}) {
  const nav = useContext(Nav);
  const qc = useQueryClient();
  const me = useMe().data;
  const bash = adminBash(me);
  const ld = useSettings().data?.linkDirect;
  const listRef = useRef<HTMLDivElement>(null);
  const moves = useMoves(listRef);
  moves(linkRows.map((r) => r.peerId).join(","));
  const reorderLink = (fromId: string, toId: string, edge: Edge) => {
    if (!canReorder || fromId === toId) return;
    const shown = linkRows.map((r) => r.peerId);
    const next = placeLink(linkOrder ?? [], shown, fromId, toId, edge);
    moves(next.join(","));
    void saveLinkOrder(qc, next);
  };
  return (
    <div className="flex flex-col">
      <Head name="Link" />
      <section aria-label="Link">
        {linkRows.length === 0 ? (
          <Block>
            <p className="m-0 px-2.5 py-2 text-xs text-ink-3">{t("manage.none")}</p>
          </Block>
        ) : (
          <Block>
            <div ref={listRef} className="relative flex flex-col gap-1 py-1" {...(canReorder ? listDrop() : undefined)}>
              {canReorder && <DropLine list={listRef} />}
              {linkRows.map((m) => (
                <LinkFoldCard key={m.key} entry={m} movable={canReorder} onReorder={reorderLink} autoOpen={focusKey === m.key || !!m.link?.pairing} />
              ))}
            </div>
          </Block>
        )}
        {bash && <AddItemRow id="link-add" label={t("link.add")} onClick={() => nav.open(NEW_LINK)} />}
      </section>
      {bash && ld && <LinkDirectBlock ld={ld} />}
    </div>
  );
}

function LinkFoldCard({
  entry,
  movable,
  onReorder,
  autoOpen,
}: {
  entry: LinkRowEntry;
  movable: boolean;
  onReorder: (fromId: string, toId: string, edge: Edge) => void;
  autoOpen?: boolean;
}) {
  const api = useApi();
  const me = useMe().data;
  const bash = adminBash(me);
  const qc = useQueryClient();
  const source = useUpdate().data?.source;
  const l = entry.link;
  const peer = entry.peer;

  const [open, setOpen] = useState(!!autoOpen);
  const [wasAuto, setWasAuto] = useState(!!autoOpen);
  if (!!autoOpen !== wasAuto) {
    setWasAuto(!!autoOpen);
    if (autoOpen) setOpen(true);
  }

  const [as, setAs] = useState(l?.as ?? "");
  const peerName = peer?.name || l?.name || entry.name;

  useEffect(() => {
    if (l?.confirm) ask("confirm-link", l.id);
  }, [l?.confirm, l?.id]);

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
  const sureDel = useSure(() => {
    if (l) removeOutgoing();
    else if (peer) void revoke(qc, peer.id, peer.name);
  });

  // Permission request drawer state (kumo #954, #987, #990).
  const [asking, setAsking] = useState(false);
  const [askAdmin, setAskAdmin] = useState(false);
  const [askKinds, setAskKinds] = useState<Agent[]>([]);
  const [askNote, setAskNote] = useState("");
  const [askBusy, setAskBusy] = useState(false);
  const sendAsk = async () => {
    if (!peer || askBusy) return;
    setAskBusy(true);
    try {
      await api.askLinkAccess(peer.id, {
        ...(askAdmin ? { admin: true } : {}),
        ...(askKinds.length ? { harness: askKinds } : {}),
        ...(askNote.trim() ? { note: askNote.trim() } : {}),
      });
      setAsking(false);
      setAskNote("");
      await qc.invalidateQueries({ queryKey: ["apps"] });
    } catch (e) {
      toast(t("link.askAccess"), { error: true, description: errText(e) });
    } finally {
      setAskBusy(false);
    }
  };
  const withdrawAsk = async () => {
    if (!peer || askBusy) return;
    setAskBusy(true);
    try {
      await api.dropLinkAccess(peer.id);
      await qc.invalidateQueries({ queryKey: ["apps"] });
    } catch (e) {
      toast(t("link.askWithdraw"), { error: true, description: errText(e) });
    } finally {
      setAskBusy(false);
    }
  };

  // Reverse outbound Link offer for inbound-only connections.
  const [offerBusy, setOfferBusy] = useState(false);
  const [offerMember, setOfferMember] = useState(false);
  const sendOffer = async () => {
    if (!peer || offerBusy) return;
    setOfferBusy(true);
    try {
      await api.offerReverseLink(peer.id, offerMember ? { member: true } : {});
      await qc.invalidateQueries({ queryKey: ["apps"] });
    } catch (e) {
      toast(t("link.offerBack"), { error: true, description: errText(e) });
    } finally {
      setOfferBusy(false);
    }
  };
  const withdrawOffer = async () => {
    if (!peer || offerBusy) return;
    setOfferBusy(true);
    try {
      await api.dropReverseLink(peer.id);
      await qc.invalidateQueries({ queryKey: ["apps"] });
    } catch (e) {
      toast(t("link.askWithdraw"), { error: true, description: errText(e) });
    } finally {
      setOfferBusy(false);
    }
  };

  const { dragging, extra: drag } = useRowDrag("link", entry.peerId, LINK_DRAG_LANE, movable, onReorder);
  const pref = entry.prefetch ? ahead(entry.prefetch) : undefined;
  const dragExtra: Record<string, unknown> = {
    "data-flip": `settings:${entry.key}`,
    ...(pref ?? {}),
    ...drag,
    onPointerDown: (e: React.PointerEvent<HTMLElement>) => {
      pref?.onPointerDown?.();
      drag.onPointerDown?.(e);
    },
  };

  const ended = !!l?.pairing && l.pairing !== "pending" && l.pairing !== "asking";
  const nameConflict = l?.pairing === "refused" && (l.refusal === "name_taken" || l.refusal === "bad_name");
  const activePath = entry.online ? (l?.path || peer?.path) : undefined;
  const activeLatency = activePath ? (l?.path === activePath ? l?.latency : peer?.latency) : undefined;
  const activeVia = activePath === "direct" ? (l?.path === "direct" ? l.via : peer?.path === "direct" ? peer.via : undefined) : undefined;
  const routeText = linkPathText(activePath, activeLatency);
  const viaTip = activeVia ? [activeVia.addr, activeVia.if].filter(Boolean).join(" · ") : "";
  const isInboundUnshared = !l && !!peer;
  const askKindChoices = (peer?.received?.offered?.length ? peer.received.offered : AGENTS) as Agent[];
  const avatarNode = (
    <LinkPeerAvatar id={entry.peerId} avatar={entry.avatar} name={peerName} dir={entry.dir} online={!!entry.online} size={FACE} />
  );

  return (
    <FoldCard
      who={entry.key}
      ariaLabel={peerName}
      open={open}
      onOpenChange={setOpen}
      faint={dragging}
      bodyClass="pr-3 pb-3 pl-3 sm:pl-[52px]"
      extra={dragExtra}
      head={
        <>
          {entry.tip ? (
            <Tip label={entry.tip}>
              <span className="inline-flex shrink-0" aria-label={entry.tip}>
                {avatarNode}
              </span>
            </Tip>
          ) : (
            avatarNode
          )}
          <span className="flex min-w-0 flex-1 flex-col">
            <span className={cn("truncate text-sm leading-5", !entry.online && "text-ink-3")}>{peerName}</span>
            <span className="no-bar flex h-[18px] items-center gap-2 overflow-x-auto text-[11.5px] whitespace-nowrap text-ink-3">
              {l ? (
                <span className="flex items-center gap-1.5"><LinkState l={l} peer={peer} /></span>
              ) : peer ? (
                <span className="flex items-center gap-1.5"><PeerSeen a={peer} /></span>
              ) : null}
              {peer?.version && <span>{peer.version}</span>}
            </span>
          </span>
          {entry.online && <span className="size-1.5 shrink-0 rounded-full bg-run" aria-hidden />}
        </>
      }
    >
      {l?.pairing === "pending" && (l.confirm || l.code) && (
        <div className="mb-2 rounded-lg bg-paper/60 p-2.5 shadow-[inset_0_0_0_1px_var(--edge)]">
          {l.confirm ? (
            <>
              <p className="m-0 pb-2 text-xs leading-5 text-ink-3">{t("link.pendingConfirmGuide")}</p>
              <code className="no-bar block overflow-x-auto px-3 py-1.5 font-mono text-xs leading-5 whitespace-nowrap text-ink-2 shadow-[inset_2px_0_0_var(--edge)] select-all">
                {l.confirm}
              </code>
              <div className="flex flex-wrap items-center gap-2 pt-2.5">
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
                <p className="m-0 pb-2 text-xs leading-5 text-ink-3">{t("link.pendingGuide")}</p>
                <div className="flex items-center gap-3 py-1">
                  <span className="font-mono text-2xl font-semibold tracking-[0.2em] text-ink tabular-nums select-all">{l.code}</span>
                  <CopyKey text={l.code} />
                </div>
              </>
            )
          )}
        </div>
      )}

      <Field label={t("manage.endpoint")}>
        {l?.url ? (
          <>
            <span className="min-w-0 truncate font-mono text-xs text-ink-2 select-all">{l.url}</span>
            <CopyKey text={l.url} />
          </>
        ) : (
          <span className="text-ink-3">{t("link.dialsIn")}</span>
        )}
      </Field>

      <Field label={t("link.route")}>
        {routeText && viaTip ? (
          <Tip label={viaTip}>
            <span className="g-tag inline-flex items-center rounded-full px-2 py-0.5 text-xs text-ink-2 tabular-nums">{routeText}</span>
          </Tip>
        ) : routeText ? (
          <span className="text-sm text-ink-2 tabular-nums">{routeText}</span>
        ) : null}
      </Field>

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

      {isInboundUnshared && (
        <>
        <Field label={t("link.way.share")}>
          {peer?.pendingOffer ? (
            <>
              <span className="text-xs text-need">{t("link.offerPending")}</span>
              {bash && (
                <button type="button" disabled={offerBusy} onClick={() => void withdrawOffer()} className={cn(KEY, "h-7 px-2.5 text-xs")}>
                  {t("link.askWithdraw")}
                </button>
              )}
            </>
          ) : bash ? (
            <button type="button" disabled={offerBusy} onClick={() => void sendOffer()} className={cn(KEY, "h-7 px-2.5 text-xs")}>
              {t("link.offerBack")}
            </button>
          ) : (
            <span className="text-xs text-ink-3">{t("link.notOpened")}</span>
          )}
        </Field>
          {bash && !peer?.pendingOffer && <MemberGrant on={offerMember} onChange={setOfferMember} />}
        </>
      )}

      {peer && bash && !!source && <SyncSwitch app={peer.id} />}

      {peer && !l?.pairing && !peer.pendingAsk && (
        <Unfold open={asking}>
          <div className="my-1.5 flex flex-col gap-2 rounded-lg bg-paper/60 p-2.5 shadow-[inset_0_0_0_1px_var(--edge)]">
            <div className="flex flex-wrap gap-1.5">
              {!peer.linkGrant?.admin && (
                <GroupChip on={askAdmin} onClick={() => setAskAdmin((v) => !v)} face={<ShieldCheck size={13} />} name={t("link.askAdmin")} />
              )}
              {askKindChoices.map((k) => (
                <KindChip
                  key={k}
                  kind={k}
                  on={askKinds.includes(k)}
                  onClick={() => setAskKinds((prev) => (prev.includes(k) ? prev.filter((x) => x !== k) : [...prev, k]))}
                />
              ))}
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <input
                value={askNote}
                maxLength={120}
                onChange={(e) => setAskNote(e.target.value)}
                placeholder={t("link.askNote")}
                aria-label={t("link.askNote")}
                className={cn(FIELD_BOX, "h-8 flex-1 text-xs")}
              />
              <MainKey busy={askBusy} disabled={!askAdmin && askKinds.length === 0 && !askNote.trim()} onClick={() => void sendAsk()}>
                {t("link.askSend")}
              </MainKey>
            </div>
          </div>
        </Unfold>
      )}

      {(peer || (l && bash)) && (
        <div className="mt-2 flex flex-wrap items-center justify-between gap-2 border-t border-edge pt-2.5">
          <div>
            {peer && !l?.pairing && (
              peer.pendingAsk ? (
                <span className="flex items-center gap-2 text-xs text-need">
                  <span>{t("link.askPending")}</span>
                  <button type="button" disabled={askBusy} onClick={() => void withdrawAsk()} className={cn(KEY, "h-7 px-2.5 text-xs")}>
                    {t("link.askWithdraw")}
                  </button>
                </span>
              ) : (
                <button type="button" onClick={() => setAsking((v) => !v)} className={cn(KEY, "h-7 px-2.5 text-xs", asking && "g-picked")}>
                  {asking ? t("link.askFold") : t("link.askAccess")}
                </button>
              )
            )}
          </div>
          {((l && bash) || (!l && peer && me?.admin)) && (
            <button type="button" onClick={sureDel.press} onBlur={sureDel.disarm} className={cn("g-press ml-auto h-7 rounded-md px-2.5 text-xs text-err hover:bg-err/10", sureDel.armed && "g-picked font-medium")}>
              {sureDel.armed ? t("term.revokeSure") : t("apps.delete")}
            </button>
          )}
        </div>
      )}
    </FoldCard>
  );
}

/** Standalone LinkDetail component preserved for direct embed/test rendering. */
export function LinkDetail({ l, peer }: { l?: ServerLink; peer?: App; peerLogins?: Login[] }) {
  const api = useApi();
  const me = useMe().data;
  const bash = adminBash(me);
  const qc = useQueryClient();
  const source = useUpdate().data?.source;
  const [as, setAs] = useState(l?.as ?? "");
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
  useEffect(() => {
    if (l?.confirm) ask("confirm-link", l.id);
  }, [l?.confirm, l?.id]);
  const ended = !!l?.pairing && l.pairing !== "pending" && l.pairing !== "asking";
  const nameConflict = l?.pairing === "refused" && (l.refusal === "name_taken" || l.refusal === "bad_name");
  const connected = l ? l.on !== false && (!!l.connected || !!peer?.online) : !!peer?.online;

  return (
    <div className="flex flex-1 flex-col">
      <Head
        avatar={(size) =>
          peer ? (
            <span className={cn("inline-flex shrink-0 rounded-full transition-[opacity,filter] duration-(--dur-2)", !connected && "opacity-50 grayscale")}>
              {me?.admin ? (
                <AvatarKey label={t("term.avatar")} onClick={face.open} src={peer.avatar} name={peer.name} size={size} />
              ) : (
                <Avatar src={peer.avatar} name={peer.name} size={size} />
              )}
            </span>
          ) : (
            <Pending size={size} />
          )
        }
        title={peer?.name ?? l?.name}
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

/** 我的账号 (docs/link.md "账号绑定"): this login's pair with a login of the peer, once bound: its
 *  row (解绑 at its right, pressed twice), whose name and whose face it shows (one setting, the
 *  same on both nodes; the only place to choose). Not bound, there all the same (kumo #460: else no
 *  one knows it can): 未绑定 and 绑定, the peer's people to pick from in place (BindPicker), for a
 *  person signed in here on the web (as the roster's 这是我); none of them known here, where to
 *  (在 {peer} 的 Link 页绑定, ↗ its settings where its address is known); asked, 待 {peer} 确认. */
/** 我的账号 (docs/link.md "账号绑定"; kumo #739, #858): one card, one's own, a line for each other
 *  Iridium: bound (whom, 已绑定 N, 解绑, whose name and face are shown), waiting, or 绑定. */
function MyAccounts({ peers }: { peers: { peer: App; url?: string; people: Login[] }[] }) {
  const api = useApi();
  const qc = useQueryClient();
  const me = useMe().data;
  const own = useApps().data?.ownName ?? "";
  const [open, setOpen] = useState(false);
  const binds = useBinds().filter((x) => x.here === me?.id);
  if (!me || !peers.length || (!me.web && !binds.length)) return null;
  const boundRows = binds.filter((b) => b.state === "bound");
  const first = boundRows[0];
  const bound = peers.filter(({ peer }) => boundRows.some((b) => b.peer === peer.id));
  const sides: { value: string; label: string }[] = [{ value: me.node, label: own || me.node }];
  for (const { peer } of bound) {
    if (!sides.some((s) => s.value === peer.id)) sides.push({ value: peer.id, label: peer.name });
  }
  for (const b of boundRows) {
    if (!sides.some((s) => s.value === b.peer)) sides.push({ value: b.peer, label: b.peerName });
  }
  const prefetchPeers = () => {
    for (const { peer } of peers) {
      if (peer.online && !boundRows.some((b) => b.peer === peer.id)) void qc.prefetchQuery(peerLoginsQ(peer.id));
    }
  };
  const setLooks = (looks: { nameNode?: string; faceNode?: string }) => {
    if (!first) return;
    const prevCarried = getCarried<Binds>("binds");
    const prevMe = qc.getQueryData<Me>(["me"]);
    const prevApps = qc.getQueryData<Apps>(["apps"]);
    const nextNameNode = looks.nameNode ?? first.nameNode ?? me.node;
    const nextFaceNode = looks.faceNode ?? first.faceNode ?? me.node;
    const nextName = nextNameNode === me.node ? first.hereName : (boundRows.find((r) => r.peer === nextNameNode)?.thereName ?? first.name);
    const nextAvatar = nextFaceNode === me.node ? first.hereAvatar : boundRows.find((r) => r.peer === nextFaceNode)?.thereAvatar;
    const applyLooks = (nameNode: string, faceNode: string, name: string, avatar: string | undefined) => {
      const curCarried = getCarried<Binds>("binds");
      if (curCarried?.binds) {
        setCarried("binds", {
          binds: curCarried.binds.map((x): Bind =>
            x.here === me.id && x.state === "bound" ? { ...x, nameNode, faceNode, name, avatar } : x,
          ),
        });
      }
      qc.setQueryData<Me>(["me"], (cur) => cur && { ...cur, name, avatar });
      qc.setQueryData<Apps>(["apps"], (cur) =>
        cur && {
          ...cur,
          logins: (cur.logins ?? []).map((l) => (l.app === me.node && l.id === me.login ? { ...l, name, avatar } : l)),
        },
      );
    };
    applyLooks(nextNameNode, nextFaceNode, nextName, nextAvatar);
    void api.bindLooks(looks).then(
      (got) => {
        if (got?.name) applyLooks(got.nameNode ?? nextNameNode, got.faceNode ?? nextFaceNode, got.name, got.avatar);
      },
      (e) => {
        if (prevCarried) setCarried("binds", prevCarried);
        if (prevMe) qc.setQueryData(["me"], prevMe);
        if (prevApps) qc.setQueryData(["apps"], prevApps);
        toast(t("guest.failed"), { error: true, description: errText(e) });
      },
    );
  };
  return (
    <Block title={t("bind.account")}>
      <FoldCard
        open={open}
        onOpenChange={setOpen}
        extra={ahead(prefetchPeers)}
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
          <PeerBindLine key={peer.id} peer={peer} people={people} open={open} {...(url ? { url } : {})} />
        ))}
        {first && (
          <div className="flex flex-col pt-1">
            <div className="flex min-h-8 items-center gap-2.5 pl-8">
              <span className="shrink-0 text-xs text-ink-2">{t("bind.name")}</span>
              <span className="ml-auto">
                <Pills wrap label={t("bind.name")} value={first.nameNode || me.node} onChange={(nameNode) => setLooks({ nameNode })} options={sides} />
              </span>
            </div>
            <div className="flex min-h-8 items-center gap-2.5 pl-8">
              <span className="shrink-0 text-xs text-ink-2">{t("bind.face")}</span>
              <span className="ml-auto">
                <Pills wrap label={t("bind.face")} value={first.faceNode || me.node} onChange={(faceNode) => setLooks({ faceNode })} options={sides} />
              </span>
            </div>
          </div>
        )}
      </FoldCard>
    </Block>
  );
}

/** 我的账号's line for one other Iridium. */
function PeerBindLine({ peer, people, url, open }: { peer: App; people: Login[]; url?: string; open: boolean }) {
  const api = useApi();
  const qc = useQueryClient();
  const me = useMe().data;
  const binds = useBinds().filter((x) => x.here === me?.id && x.peer === peer.id);
  const b = binds.find((x) => x.state === "bound");
  const sent = binds.find((x) => x.state === "sent");
  const livePeople = useQuery({ ...peerLoginsQ(peer.id), enabled: open && !b && !!peer.online }).data;
  const gits = useQuery({ ...bindGitHubsQ(b?.there ?? ""), enabled: !!b && !b.via && !!peer.online }).data;
  const sure = useSure(() => {
    if (!b || b.via || !me) return;
    const prevCarried = getCarried<Binds>("binds");
    const prevMe = qc.getQueryData<Me>(["me"]);
    const prevApps = qc.getQueryData<Apps>(["apps"]);
    const kept = (prevCarried?.binds ?? []).filter((x) => !(x.here === me.id && (x.there === b.there || x.via === peer.name)));
    if (prevCarried?.binds) setCarried("binds", { binds: kept });
    const leftBound = kept.filter((x) => x.here === me.id && x.state === "bound");
    const nextName = leftBound.some((x) => x.peer === b.nameNode) ? b.name : (me.ownName || b.hereName || me.name);
    const nextAvatar = leftBound.some((x) => x.peer === b.faceNode) ? b.avatar : (me.ownAvatar ?? b.hereAvatar);
    qc.setQueryData<Me>(["me"], (cur) => cur && { ...cur, name: nextName, avatar: nextAvatar });
    qc.setQueryData<Apps>(["apps"], (cur) =>
      cur && {
        ...cur,
        logins: (cur.logins ?? []).map((l) => (l.app === me.node && l.id === me.login ? { ...l, name: nextName, avatar: nextAvatar } : l)),
      },
    );
    void api.dropBind(b.there).catch((e) => {
      if (prevCarried) setCarried("binds", prevCarried);
      if (prevMe) qc.setQueryData(["me"], prevMe);
      if (prevApps) qc.setQueryData(["apps"], prevApps);
      toast(t("guest.failed"), { error: true, description: errText(e) });
    });
  });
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
    const merged = new Map<string, Login>();
    for (const l of people) if (isPersonLogin(peer.id, l.id)) merged.set(l.id, l);
    for (const l of livePeople ?? []) if (isPersonLogin(peer.id, l.id)) merged.set(l.id, l);
    const pick: BindTo[] = [...merged.values()].map((l) => ({ there: peer.id + "/" + l.id, name: l.name, ...(l.avatar ? { avatar: l.avatar } : {}), node: peer.name }));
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
  if (b.via) {
    return head(
      <span className="flex shrink-0 items-center gap-2">
        <span className="truncate text-xs text-ink-2">{b.thereName}</span>
        <span className="shrink-0 text-xs text-ink-3">{t("bind.via", { node: b.via })}</span>
      </span>,
    );
  }
  const setGitHub = (githubNode: string) => void api.bindLooks({ there: b.there, githubNode }).catch((e) => toast(t("guest.failed"), { error: true, description: errText(e) }));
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
      <Unfold open={githubsDiffer(gits)}>
        <div className="flex min-h-8 pl-8">
          <GitHubChoice gits={gits} here={me.node} there={b.peer} value={b.githubNode ?? ""} onChange={setGitHub} />
        </div>
      </Unfold>
    </>
  );
}

/** One line to copy: its name and copy key, the text under it on one line (sideways when long),
 *  as an invite's link is drawn. */
function CopyLine({ label, text, note, secret, keys }: { label: string; text: string; note?: string; secret?: boolean; keys?: ReactNode }) {
  return (
    <>
      <Field label={label}>
        {note && <span className="text-xs text-ink-3">{note}</span>}
        <CopyKey text={text} />
        {keys}
      </Field>
      <code data-secret={secret ? "" : undefined} className="no-bar mx-2.5 mb-2 block overflow-x-auto shadow-[inset_1px_0_0_var(--edge)] px-3 py-2 font-mono text-xs leading-5 whitespace-nowrap text-ink select-all">
        {text}
      </code>
    </>
  );
}

/** When an app was last seen; another Iridium's refused as of another version, that (App.old). */
function PeerSeen({ a }: { a: App }) {
  if (a.old) return <span className="truncate text-err">{oldText(a.old)}</span>;
  if (a.type === "iridium" && a.online && a.path) {
    return (
      <>
        <span className="size-1.5 shrink-0 rounded-full bg-run" aria-hidden />
        {linkPathText(a.path, a.latency)}
      </>
    );
  }
  return <Seen online={a.online} at={a.lastSeenAt || a.createdAt || 0} />;
}

// --- 电脑 ---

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
  const standby = isStandbyComputer(a);
  return (
    <ItemRow
      id={`computer:${a.id}`}
      face={<ComputerFace a={a} size={FACE} />}
      name={<span className={cn("truncate", !a.host && !a.online && "text-ink-3")}>{a.host ? "Iridium" : a.name}</span>}
      line={
        <>
          {!a.host && (standby ? <span>{t("link.standby")}</span> : <Seen online={a.online} at={Math.max(a.computer?.seenAt ?? 0, a.lastSeenAt ?? 0) || a.createdAt || 0} />)}

          <span>{osName(a.computer)}</span>
          {owner && a.owner && <span>{a.owner.name}</span>}
          {!!a.users?.length && <span>{t("share.count", { n: a.users.length })}</span>}
        </>
      }
      end={<ChevronRight size={15} className="shrink-0 text-ink-4" />}
      onClick={() => nav.open(`c:${a.id}`)}
      extra={a.host ? undefined : ahead(() => rosterAhead(qc, a.id))}
    />
  );
}

/** head: its face and name over it; roster: who may use it under it (those of a machine picked at the
 *  settings' top are its 成员). */
export function ComputerDetail({ a, head = true, roster: listed = true, phones = [] }: { a: App; head?: boolean; roster?: boolean; phones?: Phone[] }) {
  const api = useApi();
  const qc = useQueryClient();
  const nav = useContext(Nav);
  const me = useMe().data;
  const { joined } = useApps().data ?? {};
  const grant = useGrant(a);
  const [folders, setFolders] = useState(false);
  // Command lines / CU as asked, till what the computer says comes back (a yes there takes a while).
  const [shellAsked, setShellAsked] = useState<boolean | null>(null);
  const [cuAsked, setCUAsked] = useState<boolean | null>(null);
  const face = useFacePick((b) => api.profile({ avatar: b }, a.id).then(() => qc.invalidateQueries({ queryKey: ["apps"] })));
  const hostFace = useFacePick((b) => api.serverFace(b), t("apps.serverFace"));
  const m = a.computer;
  const owns = !!me?.login && a.owner?.id === me.login;
  const roster = useQuery({ ...accessQ(a.id), enabled: !a.host && !!m }).data;
  // Roster editing follows backend rosterRole/canManageAccess: owner or granted 管理 (out.master is populated iff either).
  const canManage = owns || !!roster?.master;
  const may = !a.host && owns;
  const filesOff = isNoFSRoots(m?.roots);
  const roots = m?.shellModOff
    ? t("computers.modAppOff")
    : filesOff
      ? t("computers.modOffState")
      : m?.roots?.length
        ? m.roots.join("、")
        : t("grant.allFolders");
  const setShell = async (on: boolean) => {
    setShellAsked(on);
    await grant({ shell: on });
    setShellAsked(null);
  };
  const setCU = async (on: boolean) => {
    setCUAsked(on);
    await grant({ cu: on });
    setCUAsked(null);
  };
  return (
    <div className="flex flex-1 flex-col">
      {head && (
        <Head
          avatar={(size) =>
            a.host ? (
              <Tip label={t("apps.serverFace")}>
                <button type="button" aria-label={t("apps.serverFace")} onClick={hostFace.open} className="face-o group g-press grid shrink-0 rounded-full">
                  <ServerFace size={size} over={<FaceChangeOver size={size} />} />
                </button>
              </Tip>
            ) : (
              <span className={cn("inline-flex shrink-0 rounded-full transition-[opacity,filter] duration-(--dur-2)", !a.online && "opacity-50 grayscale")}>
                {may ? (
                  <AvatarKey label={t("term.avatar")} onClick={face.open} src={a.avatar} name={a.name} size={size} icon={Monitor} />
                ) : (
                  <Avatar src={a.avatar} name={a.name} size={size} icon={Monitor} />
                )}
              </span>
            )
          }
          title={a.host ? "Iridium" : a.name}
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
      )}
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
            {(() => {
              const { shellModOff, cuModOff, shellHeldBy, cuHeldBy } = computerModLocks(m);
              const cmdOn = shellAsked ?? !!m.shell;
              const cmdLocked = (!!shellHeldBy && cmdOn) || (shellModOff && !cmdOn);
              const cmdTip = shellModOff && !cmdOn ? t("computers.modOffRemote") : shellHeldBy && cmdOn ? t("computers.heldBy", { name: shellHeldBy }) : "";
              const cuOn = cuAsked ?? !!m.cu;
              const cuLocked = (!!cuHeldBy && cuOn) || (cuModOff && !cuOn);
              const cuTip = cuModOff && !cuOn ? t("computers.modOffRemote") : cuHeldBy && cuOn ? t("computers.heldBy", { name: cuHeldBy }) : "";
              const shellSw = <Switch label={t("apps.shell")} on={cmdOn} disabled={cmdLocked} onChange={(on) => void setShell(on)} />;
              const cuSw = <Switch label={t("computers.cuMod")} on={cuOn} disabled={cuLocked} onChange={(on) => void setCU(on)} />;
              const canEditFolders = !filesOff && !shellModOff;
              return (
                <>
                  <Field label={t("apps.shell")}>
                    {cmdTip ? <Tip label={cmdTip}><span className="inline-flex">{shellSw}</span></Tip> : shellSw}
                  </Field>
                  {!isLiteScriptComputer(a) && (
                    <Field label={t("computers.cuMod")}>
                      {cuTip ? <Tip label={cuTip}><span className="inline-flex">{cuSw}</span></Tip> : cuSw}
                    </Field>
                  )}
                  <Field
                    label={t("manage.folders")}
                    onClick={canEditFolders ? () => setFolders((o) => !o) : undefined}
                    open={canEditFolders ? folders : undefined}
                  >
                    <span className="min-w-0 truncate">{roots}</span>
                  </Field>
                  {canEditFolders && (
                    <Unfold open={folders}>
                      <ComputerFolders a={a} m={m} grant={grant} />
                    </Unfold>
                  )}
                </>
              );
            })()}
          </>
        )}
      </Block>
      <TermRows computer={a.id} may={mayShell(a, me)} />
      {phones.length > 0 && (
        <PhonesBlock phones={phones} loaded loading={false} error="" onRetry={() => {}} canAdd={false} open={(id) => nav.open(`o:${id}`)} add={() => nav.open(NEW_PHONE)} />
      )}
      {/* Who may use it: the one roster (machineroster.tsx), this Iridium's or the computer's own. */}
      {listed && (a.host ? !!me?.admin : !!m) && (
        <Block title={t("link.whoUses")}>
          {a.host ? <HostRoster open={(id) => nav.open(`l:${id}`)} /> : <MachineMembers machine={a.id} manage={canManage} />}
          {!a.host && m && <p className="m-0 px-2.5 pt-1 text-[11.5px] text-ink-3">{t("computers.rosterHint")}</p>}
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


