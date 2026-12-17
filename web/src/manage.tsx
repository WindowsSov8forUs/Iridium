// Settings keeps the same navigation order on the wide sidebar and the
// narrow rail. Each machine is a top-level destination with its own key.
import { Dialog } from "@base-ui/react/dialog";
import { useQueryClient } from "@tanstack/react-query";
import {
  ArrowLeftRight,
  ArrowRight,
  ArrowUpRight,
  BookOpen,
  Bot,
  ChevronLeft,
  ChevronRight,
  Cpu,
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
} from "lucide-react";
import { createContext, lazy, Suspense, useContext, useEffect, useLayoutEffect, useState, type ReactNode } from "react";
import { agentsAhead } from "./agentsopen";
import { WinKeys } from "./appkey";
import { AppDownloadPage, AppServerDetail, AppSettingsPage } from "./appsettings";
import { accessQ, HostRoster, isPersonLogin, LinkRoster, linkAccessQ, MachineRoster, TIER_KEY } from "./machineroster";
import { ask, onAppSettingsOpen, previewLook, takeAppSettingsTarget, tellFrame, tellRailTint, tellTint, useApp } from "./irapp";
import { setFrame, useFrame } from "./frame";
import { install, useInstall } from "./install";
import { api, write } from "./api/client";
import type { Agent, AgentQuota, App, Computer, ExecAgent, Joined, Login, MachineGrant, Need, PendingInvite, SecretInfo, ServerLink } from "./api/types.gen";
import { AddComputer, ComputerFolders, joinCodeAhead, clock, ofWeb, PasskeyList, passkeysQ, Rename, usePasskeys, revoke, systems, useFacePick, useGrant } from "./apps";
import { MainKey, SecondKey } from "./card";
import { ConfirmCard } from "./confirms";
import { AgentOfferRows, useAgentAbout, useOffers } from "./offers";
import { deleteSecret, SecretsPane, secretLine, useMasterOf } from "./credentials";
import { adminBash, canUseAll, isComputer, manages as managesApps, NO_ME, secretsQ, useAgents, useApps, useMe, useSettings, useUpdate } from "./data";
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
import { onRolesOpen, roleShown, showRole, useRoleShown } from "./rolesopen";
import { RoleBoard } from "./roleboard";
import { secretNow, showSecret, useSecret } from "./secrets";
import { SecretHere } from "./secret";
import { useConfirms, useList } from "./store";
import { errText, nameError, toast } from "./toast";
import { agentName, ago, Avatar, AvatarKey, cn, CopyKey, FaceChangeOver, fine, IconKey, IrMark, Logo, PeerFace, PHONE, ServerFace, SureKey, Switch, Tip, useMedia, useSure } from "./ui";
import { useQuery } from "./api/query";
import { AccessFields, AccessPopover, BindPicker, type BindTo, canEditAccess, grantOfTier, GroupChip, GroupMark, LinkGroupPicker, LoginAccess, tierLabel, useShownGroups } from "./guest";
import { ComputerFace } from "./machines";
import { CacheTotal } from "./device/total";
import { CacheRows } from "./device/page";
import { ahead as cacheAhead } from "./device/state";
import { DeviceKey } from "./profile";
import { LangSwitch, ThemeSwitch, type ThemePref } from "./me";
import { FaceShapeRows, SizeRows } from "./looks";
import { FlavorSettings } from "./flavor-settings";
import { setQuickQuote, useQuickQuote } from "./quickquote";
import { sidebarMode, type SidebarMode } from "./sidebarmode";
import { oldText } from "./nodebadge";
import { waveTint } from "./wavehue";
import { loginID, personPattern, useBinds } from "./who";

/** Where a secret made here (an invite's link) shows. */
const HERE = "manage";

/** The pages of the list (kumo, 2026-12-08: Apple's Settings' order and levels, our own parts):
 *  you; 外观, 风味装饰, 缓存, 安装为应用 (kumo, 2026-12-08: nothing described as "this browser"); for one who manages, Iridium, 请求, 轻量 Bash 连接, 凭据; then 成员, Bot, Link.
 *  What a page lists, opened, is a page of its own: "l:" a login, "i:" an invite, "p:" an app,
 *  "k:" a Link out to another Iridium, "c:" a computer, or a form making one (NEW_*). */
type Top = "me" | "looks" | "fun" | "cache" | "app" | "ir" | "roles" | "agents" | "managed" | "requests" | "machines" | "computers" | "secrets" | "members" | "apps" | "guide";
const AgentsBoardLazy = lazy(() => import("./agentsboard").then((m) => ({ default: m.AgentsBoard })));
const NEW_INVITE = "new:invite";
const NEW_COMPUTER = "new:computer";
const NEW_APP = "new:app";
const NEW_LINK = "new:link";

// A desktop shortcut points at a server. Resolve it against the local
// node's current Links once the roster arrives, including pending Links.
function desktopPath(intent: ReturnType<typeof takeAppSettingsTarget>): string[] | null {
  if (intent?.tab === "app") return intent.server ? ["app", "d:" + encodeURIComponent(intent.server)] : ["app"];
  if (intent?.tab === "links" && intent.server) return [NEW_LINK, intent.server];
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
  const bash = !!me?.bash;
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
  const tops: string[] = ["me", "looks", "fun", "cache", "guide", "app"];
  if (manages || bash || !!installHow) tops.push("ir");
  if (seesRoles) tops.push("roles");
  if (bash) tops.push("agents");
  if (me) tops.push("managed");
  if (bash || manages) {
    tops.push("apps");
    if (needs.length || held) tops.push("requests");
  }
  if (seesSecrets) tops.push("secrets");
  if (me) tops.push("computers");
  if (manages) tops.push("members");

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
  const linkRows: { key: string; peerId: string; name: string; avatar?: string; dir: LinkDir; tip?: string; prefetch?: () => void }[] = [];
  for (const l of links) {
    const p = peerOf(l, allApps);
    const { dir, tip } = linkDir(l, p);
    linkRows.push({
      key: "k:" + l.id,
      peerId: p?.id || l.app || l.id,
      name: p?.name || l.name,
      avatar: p?.avatar,
      dir,
      tip,
      prefetch: l.app && !l.pairing ? () => void qc.prefetchQuery(linkAccessQ(l.id)) : undefined,
    });
  }
  for (const a of incomingPeers) {
    const { dir, tip } = linkDir(undefined, a);
    linkRows.push({ key: "p:" + a.id, peerId: a.id, name: a.name, avatar: a.avatar, dir, tip });
  }

  tops.push(...linkRows.map((m) => m.key));
  if (bash) tops.push(NEW_LINK);
  const pathOf = (x?: SettingsTab): string[] => {
    if (x === "machines" || x === "computers") return me ? ["computers"] : ["me"];
    if (x === "links") return linkRows[0] ? [linkRows[0].key] : bash ? [NEW_LINK] : [];
    return x && tops.includes(x) ? [x] : [];
  };
  const [path, setPath] = useState<string[] | null>(() => desktopPath(takeAppSettingsTarget()));
  const [was, setWas] = useState(tab);
  if (tab !== was) (setWas(tab), setPath(null));
  useEffect(
    () =>
      onAppSettingsOpen((intent) => {
        // Consume the pending target so a remount does not replay it.
        takeAppSettingsTarget();
        setBack(false);
        const target = desktopPath(intent);
        if (target) setPath(target);
        else if (intent.tab) setPath([intent.tab]);
        setWas(intent.tab as SettingsTab);
      }),
    [],
  );
  useEffect(
    () =>
      onRolesOpen(() => {
        setBack(false);
        setPath(["roles"]);
      }),
    [],
  );
  const target = path?.[0] === NEW_LINK ? path[1] : undefined;
  const peer = target && me?.local ? appState?.servers.find((s) => !s.local && s.loggedIn && s.url === target) : undefined;
  const existing = peer && links.find((l) => l.url === peer.url);
  const asked = target ? (existing ? ["k:" + existing.id] : [NEW_LINK]) : path ?? pathOf(tab);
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
  // A credential's page stays while the credentials are still being read.
  if (path?.length && id && data && !login && !invite && !app && !link && !computer && !desktopServer && !secret && !guideTopic && !(k === "s" && !secrets)) {
    if (path.length > 1) {
      setPath(path.slice(0, -1));
    } else if (!wide) {
      setPath([]);
    } else {
      // Never fall back to "me" after deleting a top-level Link (avoids landing on SignOut).
      const nextLink = linkRows.find((r) => r.key !== NEW_LINK && r.key !== cur)?.key;
      const fallback = k === "k" || k === "p" ? (nextLink ?? "looks") : "looks";
      setPath([fallback]);
    }
  } else if (path?.length && me && !tops.includes(path[0])) setPath([]);

  const [back, setBack] = useState(false);
  const pick = (x: string) => {
    if (x === "roles" || cur === "roles") showRole("");
    setBack(false);
    setPath([x]);
  };
  const open = (x: string) => (setBack(false), setPath([...at, x]));
  const made = (x?: string) => (setBack(false), setPath(x ? [...at.slice(0, -1), x] : at.slice(0, -1)));
  const goBack = () => (setBack(true), setPath(at.slice(0, -1)));
  const sessions = useList();
  const installedKinds = kinds.filter((x) => !x.missing);
  const remoteComputers = computers.filter((a) => !a.host);
  const runningAgents = (() => {
    const seen = new Set<string>();
    let running = 0;
    const isBusy = (st?: string) => st === "running" || st === "starting" || st === "compacting";
    for (const s of sessions ?? []) {
      if (s.archived) continue;
      if (s.agents?.length) {
        for (const a of s.agents) {
          if (seen.has(a.session)) continue;
          seen.add(a.session);
          if (isBusy(a.status)) running++;
        }
      } else if (s.agent && !seen.has(s.id)) {
        seen.add(s.id);
        if (isBusy(s.status)) running++;
      }
    }
    return running;
  })();
  const n = (v: number) => (v ? String(v) : undefined);

  const row = (x: string, iconEl: ReactNode, label: string, end?: ReactNode, more?: () => void) => {
    const selected = lit === x;
    return (
      <NavRow
        key={x}
        flip={`settings:${x}`}
        icon={iconEl}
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

  const icon = (I: LucideIcon, key: Top | typeof NEW_LINK) => (
    <I size={15} strokeWidth={1.75} className={cn("shrink-0 transition-colors", lit === key ? "g-tint-accent" : "text-ink-2 group-hover:text-ink")} />
  );

  const showLinks = linkRows.length > 0 || bash;
  const hasFooterMe = wide && fullPage && !!onClose && !appState;
  const hasHeaderGuide = (wide && fullPage) || !wide;

  // Shared navigation tree: single-line rows aligned with the session sidebar's ListRow rhythm,
  // standard Lucide monochrome icons synced to the universal tint on selection, and flat non-collapsible groups.
  const list = (
    <div className="flex flex-col pb-4">
      {!hasFooterMe && (
        <Group first>
          <button
            type="button"
            role="treeitem"
            data-flip="settings:me"
            aria-selected={lit === "me"}
            aria-label={me?.name || t("nav.me")}
            onClick={() => pick("me")}
            className={cn(
              "group relative mb-0.5 flex h-9 w-full cursor-default items-center gap-2 rounded-md px-2 text-left transition-colors select-none pointer-coarse:h-11",
              lit === "me" ? "g-picked-row [--row-bg:var(--picked)]" : "hover:g-picked-row hover:[--row-bg:var(--picked)]",
            )}
          >
            <Avatar src={me?.avatar} name={me?.name ?? ""} size={22} pattern={me?.id} />
            <span className="min-w-0 flex-1 truncate text-base leading-5 font-medium text-ink pointer-coarse:text-md">{me?.name}</span>
          </button>
        </Group>
      )}
      {(manages || bash || hasAll || seesRoles || !!installHow || !!me) && (
        <Group first={hasFooterMe} title={t("settings.group.node")}>
          {(manages || bash || !!installHow) &&
            row(
              "ir",
              <IrMark size={15} className={cn("shrink-0 transition-colors", lit === "ir" ? "g-tint-accent" : "text-ink-2 group-hover:text-ink")} />,
              "Iridium",
              bash && update?.available ? <span className="size-1.5 rounded-full bg-err" aria-label={t("settings.updateReady")} /> : undefined,
              seesPublic(me) ? () => void qc.prefetchQuery(publicQ) : undefined,
            )}
          {seesRoles && row("roles", icon(VenetianMask, "roles"), t("settings.roles"), n(roles.length), rolesBoardAhead)}
          {bash && row("agents", icon(Cpu, "agents"), "Harness", n(installedKinds.length))}
          {me &&
            row(
              "managed",
              icon(Bot, "managed"),
              t("managed.title"),
              runningAgents > 0 ? (
                <>
                  <span className="size-1.5 rounded-full bg-run" aria-hidden />
                  <span>{runningAgents}</span>
                </>
              ) : undefined,
              agentsAhead,
            )}
          {/* 成员 and Bot up beside Agents (kumo #31: "成员 Bot 往上放 agents 页面"). */}
          {manages && row("members", icon(Users, "members"), t("manage.members"), n(logins.length), () => links.forEach((l) => l.app && !l.pairing && void qc.prefetchQuery(linkAccessQ(l.id))))}
          {(manages || bash) && row("apps", icon(Plug, "apps"), t("settings.apps"), n(apps.length), () => adminBash(me) && botWorkAhead(me!.id))}
        </Group>
      )}
      <Group title={t("settings.group.prefs")}>
        {row("looks", icon(Palette, "looks"), t("settings.looks"))}
        {row("fun", icon(Leaf, "fun"), t("me.fun"))}
        {row("cache", icon(HardDrive, "cache"), t("storage.page"), <CacheTotal />, () => (cacheAhead(), adminBash(me) && void qc.prefetchQuery(storageQ)))}
        {row(
          "app",
          icon(MonitorSmartphone, "app"),
          t("app.settings"),
          appState?.update ? <span className="size-1.5 rounded-full bg-err" aria-label={t("settings.updateReady")} /> : undefined,
        )}
      </Group>
      {(seesSecrets || !!me || (manages && (needs.length > 0 || held))) && (
        <Group title={t("settings.group.device")}>
          {(needs.length > 0 || held) &&
            row(
              "requests",
              icon(Inbox, "requests"),
              t("manage.requests"),
              needs.length > 0 && <span className="grid h-4 min-w-4 place-items-center rounded-full bg-need px-1 text-[10.5px] font-medium text-on-ink">{needs.length}</span>,
            )}
          {seesSecrets && row("secrets", icon(KeyRound, "secrets"), t("manage.secrets"), n(secrets?.length ?? 0))}
          {me && row("computers", icon(Monitor, "computers"), t("manage.computers"), n(remoteComputers.length), joinCodeAhead)}
        </Group>
      )}
      {showLinks && (
        <Group
          title="Link"
          extra={
            <span className="flex items-center gap-0.5">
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
          }
        >
          {linkRows.map((m) =>
            row(
              m.key,
              m.tip ? (
                <Tip label={m.tip}>
                  <span className="inline-flex shrink-0" aria-label={m.tip}>
                    <LinkPeerIcon id={m.peerId} avatar={m.avatar} name={m.name} dir={m.dir} selected={lit === m.key} />
                  </span>
                </Tip>
              ) : (
                <LinkPeerIcon id={m.peerId} avatar={m.avatar} name={m.name} dir={m.dir} selected={lit === m.key} />
              ),
              m.name,
              undefined,
              m.prefetch,
            ),
          )}
        </Group>
      )}
      {!hasHeaderGuide && <Group>{row("guide", icon(BookOpen, "guide"), t("guide.title"))}</Group>}
    </div>
  );

  const guideAccess = {
    me: !!me,
    ir: manages || bash || !!installHow,
    roles: seesRoles,
    computers: !!me,
    createLink: bash,
    secrets: seesSecrets,
    members: manages,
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
    ) : cur === "app" ? (
      appState ? (
        <AppSettingsPage app={appState} openServer={(url) => open("d:" + encodeURIComponent(url))} Head={Head} Block={Block} />
      ) : (
        <AppDownloadPage Head={Head} Block={Block} />
      )
    ) : cur === "ir" ? (
      <IrPage host={computers.find((a) => a.host)} />
    ) : cur === "roles" ? (
      <RolesPage />
    ) : cur === "agents" ? (
      <AgentsPage computers={all} />
    ) : cur === "managed" ? (
      <ManagedAgentsPage close={onClose} />
    ) : cur === "requests" ? (
      <RequestsList needs={needs} />
    ) : cur === "secrets" ? (
      <SecretsList />
    ) : cur === "members" ? (
      <MembersList logins={logins} invites={invites} invite={!!me?.public} links={links} apps={allApps} appLogins={appLogins} />
    ) : cur === "apps" ? (
      <AppsList apps={apps} appLogins={appLogins} />
    ) : cur === NEW_APP ? (
      <NewApp done={(x) => made(x || undefined)} />
    ) : cur === NEW_LINK ? (
      !target || (data && peer) ? <NewLinkPage key={target} target={peer?.url} done={made} /> : null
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
      <AppServerDetail key={desktopServer.url} s={desktopServer} gone={() => made()} Head={Head} Block={Block} />
    ) : null;

  useEffect(() => void (cur !== "requests" && secretNow()?.at === NEED_HERE && showSecret(null)), [cur]);
  useEffect(() => void (cur !== "roles" && roleShown() && showRole("")), [cur]);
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
  const fullBleed = cur === "roles";
  const fullHeight = cur === "managed" || fullBleed;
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
  return (
    <div ref={root} className="settings-scope relative flex min-h-0 flex-1 flex-col bg-paper">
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
          <div ref={waveTint} data-tint-surface="" className="grid min-h-0 flex-1 grid-cols-[212px_minmax(0,1fr)]">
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

/** A uniform single-line settings sidebar row aligned with sidebar.tsx ListRow: coaxial 20px icon/avatar
 *  column, rounded-md lifted white card on selection/hover (g-picked-row), and optional compact trailing state. */
function NavRow({
  flip,
  icon,
  label,
  end,
  selected,
  onClick,
  aria,
  extra,
}: {
  flip: string;
  icon: ReactNode;
  label: string;
  end?: ReactNode;
  selected: boolean;
  onClick: () => void;
  aria: string;
  extra?: Record<string, unknown>;
}) {
  return (
    <div
      data-flip={flip}
      role="treeitem"
      aria-selected={selected}
      aria-label={aria}
      tabIndex={0}
      onClick={onClick}
      onKeyDown={(e) => {
        if (e.target !== e.currentTarget) return;
        if (e.key === "Enter" || e.key === " ") (e.preventDefault(), onClick());
      }}
      className={cn(
        "group relative flex h-7.5 cursor-default items-center gap-2 rounded-md px-2 text-ink transition-colors select-none pointer-coarse:h-10",
        selected ? "g-picked-row [--row-bg:var(--picked)]" : "hover:g-picked-row hover:[--row-bg:var(--picked)]",
      )}
      {...extra}
    >
      <span className="grid size-5 shrink-0 place-items-center">{icon}</span>
      <span className="min-w-0 flex-1 truncate text-base leading-5 text-ink pointer-coarse:text-md">{label}</span>
      {end}
    </div>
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
function LinkPeerIcon({ id, avatar, name, dir, selected }: { id: string; avatar?: string; name: string; dir: LinkDir; selected: boolean }) {
  return (
    <span className="relative inline-flex shrink-0">
      <span className={cn("inline-flex", dir === "none" && "opacity-45 grayscale-50")}>
        <PeerFace src={avatar} id={id} name={name} size={18} />
      </span>
      {dir !== "both" && (
        <span
          className={cn(
            "absolute -right-[2px] -bottom-[2px] grid size-[10.5px] place-items-center rounded-full ring-[1.5px] ring-(--row-bg) transition-colors",
            dir === "out"
              ? selected
                ? "bg-(--wave-deep) text-(--wave-on)"
                : "bg-ink text-on-ink"
              : dir === "in"
                ? cn("bg-disc shadow-[inset_0_0_0_0.5px_var(--disc-edge)]", selected ? "g-tint-accent" : "text-ink-2")
                : "bg-disc text-ink-4 shadow-[inset_0_0_0_0.5px_var(--disc-edge)]",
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

/** 外观: what this page looks like, kept on this device (the small panel's order). */
function LooksPage({ theme, setTheme }: { theme: ThemePref; setTheme: (v: ThemePref) => void }) {
  const app = useApp();
  const tint = useTint();
  const railTint = useRailTint();
  const lang = useLang();
  const quick = useQuickQuote();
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
      </Block>
    </div>
  );
}

/** 角色 (roleboard.tsx; kumo: "能平铺就平铺"): one block a node, stacked: this
 *  Iridium's first (its + card), then each linked Iridium sharing roles here, its title marked 只读
 *  where they are not changed here. A card pressed: its node's board whole (its editor), sliding in;
 *  back, the blocks as they were. */
function RolesPage() {
  const me = useMe().data;
  const allApps = useApps().data?.apps ?? [];
  const peers = rolePeers(allApps);
  const shown = useRoleShown();
  // The node of the card opened ("" this one; a role opened from elsewhere is this one's).
  const [node, setNode] = useState("");
  const [was, setWas] = useState(shown);
  const [dir, setDir] = useState<"" | "fwd" | "back">("");
  if (!!shown !== !!was) {
    setDir(shown ? "fwd" : "back");
    if (!shown) setNode("");
  }
  if (shown !== was) setWas(shown);
  const peer = peers.find((p) => p.id === node);
  const readOnlyOf = (p?: App) => (p ? !p.linkGrant?.admin : !me?.admin);
  const offered = (p: App) => [...new Set(p.shares ?? [])] as Agent[];
  if (shown)
    return (
      <div key={"one:" + node} className={cn("flex min-h-0 flex-1 flex-col", dir && "g-slide")}>
        <RoleBoard
          node={peer?.id}
          readOnly={readOnlyOf(peer)}
          offeredAgents={peer ? offered(peer) : undefined}
          header={() => <Head bleed name={t("settings.roles")} />}
        />
      </div>
    );
  return (
    <div key="all" data-dir={dir === "back" ? "back" : undefined} className={cn("flex min-h-0 flex-1 flex-col", dir && "g-slide")}>
      <Head bleed name={t("settings.roles")} />
      <div className="no-bar min-h-0 flex-1 overflow-y-auto pb-6">
        <RoleBoard flat={{ title: <NodeTitle face={<ServerFace size={18} />} name={t("role.local")} />, onOpen: () => setNode(""), create: !readOnlyOf() }} readOnly={readOnlyOf()} />
        {peers.map((p) => (
          <div key={p.id} className="pt-4">
            <RoleBoard
              node={p.id}
              readOnly={readOnlyOf(p)}
              offeredAgents={offered(p)}
              flat={{
                title: <NodeTitle face={<Avatar src={p.avatar} name={p.name} size={18} />} name={p.name} mark={readOnlyOf(p) && <span className="g-tag rounded-sm px-1 text-[11px] font-normal text-ink-3">{t("role.readOnly")}</span>} />,
                onOpen: () => setNode(p.id),
                create: false,
              }}
            />
          </div>
        ))}
      </div>
    </div>
  );
}

/** How long an idle agent is kept before it is stopped ("0" never). */
const IDLE = ["0", "30m", "1h", "4h"] as const;
const idleName = (v: string) => (v === "0" ? t("manage.off") : v === "30m" ? t("manage.minutes", { n: 30 }) : v.endsWith("h") ? t("manage.hours", { n: Number(v.slice(0, -1)) }) : v);

/** Harness: the idle stop on top, one for every kind (this machine's own way in),
 *  then a block a kind: its head (mark, name, plan, 运行中 N, version), a faint line (where it came
 *  from, its path, its account), its 审批, syncing new sessions, its keys at its foot. */
function AgentsPage({ computers }: { computers: App[] }) {
  const qc = useQueryClient();
  const me = useMe().data;
  const bash = adminBash(me);
  const s = useSettings().data;
  const kinds = useAgents().data ?? [];
  const host = computers.find((a) => a.host)?.computer?.agents;
  const programs = usePrograms(bash);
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
      {me?.bash && s && (
        <Block>
          <Field label={t("manage.idle")}>
            <Pills wrap label={t("manage.idle")} value={idle} onChange={setIdle} options={[...new Set([...IDLE, idle])].map((v) => ({ value: v, label: idleName(v) }))} />
          </Field>
        </Block>
      )}
      {kinds.map((x) => (
        <AgentKind
          key={x.agent}
          program={programs?.find((p) => p.agent === x.agent)}
          a={x.agent}
          missing={x.missing}
          modes={x.modes}
          at={host?.find((y) => y.agent === x.agent)}
          read={quota?.agents.find((q) => q.agent === x.agent && (q.plan || q.planType || q.account))}
        />
      ))}
    </div>
  );
}

/** A kind of agent on the Harness page: its head and line, then what is set of it here, its keys. */
function AgentKind({ a, missing, modes, at, program, read }: { program?: Program; a: Agent; missing?: boolean; modes: string[]; at?: ExecAgent; read?: AgentQuota }) {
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

/** 缓存: what this device keeps of this Iridium, each kind let go on its own, how long, how much. */
function CachePage() {
  const me = useMe().data;
  return (
    <div className="flex flex-col">
      <Head name={t("storage.page")} />
      <Block title={t("cache.title")}>
        <div className="flex flex-col px-2">
          <CacheRows />
        </div>
      </Block>
      {/* The server's own under this device's, one page (kumo #208: 存储和维护与缓存合并). */}
      {adminBash(me) && <StorageRows Block={Block} />}
    </div>
  );
}

/** Agent 管理 embedded directly in Settings (agentsboard.tsx), sharing the unified Settings Head. */
function ManagedAgentsPage({ close }: { close?: () => void }) {
  const me = useMe().data;
  if (!me) return null;
  return (
    <Suspense fallback={<div className="flex min-h-0 flex-1 flex-col"><Head name={t("managed.title")} /><p className="py-10 text-center text-sm text-ink-3">{t("msg.loading")}</p></div>}>
      <AgentsBoardLazy
        embedded
        me={me}
        close={() => close?.()}
        header={(multiBtn) => <Head name={t("managed.title")} keys={multiBtn} />}
      />
    </Suspense>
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

/** The Iridium this page talks to: its face (pressed, changed), its version and the update, Beta
 *  更新 (betas offered too), 公网访问 (unfolding inline for direct local/LAN admins), and
 *  添加到主屏幕 on mobile browsers when installable. */
function IrPage({ host }: { host?: App }) {
  const me = useMe().data;
  // Its name as a node (docs/node.md "名字": host@<name>, its name at other Iridiums), a manager's
  // to change; none known yet, Iridium.
  const own = useApps().data?.ownName;
  const irFace = useFacePick((b) => api.serverFace(b), t("apps.serverFace"));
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
      <Block>
        {me?.bash && (
          <>
            <div className="flex flex-col px-2">
              <UpdateItem manages shown />
            </div>
            <BetaSwitch />
          </>
        )}
        <InstallField />
      </Block>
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

/** Bot: the Satori apps, each opening its page, then the line making one (kumo, 2026-12-02: a Bot
 *  connecting by Satori, its TOKEN filled in there). */
function AppsList({ apps, appLogins }: { apps: App[]; appLogins: (id: string) => Login[] }) {
  const me = useMe().data;
  const manages = managesApps(me);
  const warm = adminBash(me) ? () => botWorkAhead(me!.id) : undefined;
  useAhead(warm, [me?.id]);
  const nav = useContext(Nav);
  return (
    <div className="flex flex-col">
      <Head name={t("settings.apps")} />
      <Block>
        {apps.map((a) => {
          const n = appLogins(a.id).length;
          return <ItemRow key={a.id} extra={warm ? ahead(warm) : undefined} id={`p:${a.id}`} face={<Avatar src={a.avatar} name={a.name} size={FACE} />} name={<span className="truncate">{a.name}</span>} line={n > 1 ? t("apps.loginCount", { n }) : <Seen online={a.online} at={a.lastSeenAt || a.createdAt || 0} />} end={<ChevronRight size={15} className="shrink-0 text-ink-4" />} onClick={() => nav.open(`p:${a.id}`)} />;
        })}
        {manages && <AddItemRow id="app-new" label={t("manage.new")} onClick={() => nav.open(NEW_APP)} />}
      </Block>
    </div>
  );
}

/** 成员 (kumo: "能平铺就平铺", no switcher): one block a node, stacked, its face and
 *  name its title: this Iridium's members first (its invites after them, 邀请 at its foot), then
 *  each outgoing Link's roster, as its page's 允许谁用 (the same roster). */
function MembersList({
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
  const paired = links.filter((l) => !l.pairing && !!l.app);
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
        name={t("manage.members")}
        keys={<ConceptHint title={t("concept.accessAsk")} body={t("concept.accessDesc")} onOpenGuide={() => nav.guide?.("access")} />}
      />
      <Block title={<NodeTitle face={<ServerFace size={16} />} name={t("role.local")} />} note={logins.length}>
        <HostRoster open={(id) => nav.open(`l:${id}`)} extra={pending} add={invite && <AddItemRow id="invite-new" label={t("manage.invite")} onClick={() => nav.open(NEW_INVITE)} />} />
      </Block>
      {paired.map((l) => {
        const peer = peerOf(l, apps);
        const name = peer?.name || l.name;
        return (
          <Block key={l.id} title={<NodeTitle face={<Avatar src={peer?.avatar} name={name} size={16} />} name={t("link.dirOut", { name })} />}>
            <LinkRoster link={l} peerName={name} candidates={l.app ? appLogins(l.app) : []} />
          </Block>
        );
      })}
    </div>
  );
}

/** A node's block's title: its face and its name (成员, 角色). */
function NodeTitle({ face, name, mark }: { face: ReactNode; name: ReactNode; mark?: ReactNode }) {
  return (
    <>
      <span className="face-o grid shrink-0 place-items-center">{face}</span>
      <span className="min-w-0 truncate">{name}</span>
      {mark}
    </>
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
  const [grant, setGrant] = useState<MachineGrant>(() => (adminBash(me) ? grantOfTier("admin_bash") : grantOfTier("user")));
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
  const removable = full && !mine && !l.master && (!l.admin || adminBash(me));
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

/** A desktop server shortcut supplies a fixed one-way destination. */
type NewLinkProps = { target?: string; done: (row?: string) => void };

function NewLinkPage({ target, done }: NewLinkProps) {
  const nav = useContext(Nav);
  return (
    <div className="flex flex-col">
      <Head
        name={target ? t("app.oneWayLink") : t("link.add")}
        keys={<ConceptHint title={t("concept.linkAsk")} body={t("concept.linkDesc")} onOpenGuide={() => nav.guide?.("link")} />}
      />
      <NewLink target={target} done={done} />
    </div>
  );
}

function NewLink({ target, done }: NewLinkProps) {
  const qc = useQueryClient();
  const [input, setInput] = useState("");
  const url = target ?? input;
  const [busy, setBusy] = useState(false);
  const { chosen, rows: offerRows } = useOffers(undefined, undefined, useAgentAbout());
  const desktop = !!useApp();
  const [mode, setMode] = useState<"one" | "two">(target || desktop ? "one" : "two");
  const [all, setAll] = useState(false);
  const [groups, setGroups] = useState<number[]>([]);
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
      });
      await qc.invalidateQueries({ queryKey: ["apps"] });
      done(`k:${l.id}`);
    } catch (e) {
      toast(t("manage.create"), { error: true, description: errText(e) });
      setBusy(false);
    }
  };
  const modes: { value: "two" | "one"; label: string; desc: string; icon: LucideIcon; recommended?: boolean }[] = [
    { value: "two", label: t("link.twoWay"), desc: t("link.twoWayDesc"), icon: ArrowLeftRight, recommended: !desktop },
    { value: "one", label: t("link.oneWay"), desc: t("link.oneWayDesc"), icon: ArrowRight, recommended: desktop },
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
          {target ? (
            <span className="min-w-0 text-right text-sm break-all">{target}</span>
          ) : (
            <input autoFocus={fine()} value={url} onChange={(e) => setInput(e.target.value)} aria-label={t("manage.endpoint")} placeholder="https://" inputMode="url" autoCapitalize="none" autoCorrect="off" spellCheck={false} className={FIELD_BOX} />
          )}
        </Field>
        {target ? (
          <p className="m-0 px-2.5 text-sm leading-5 text-ink-2">{t("app.linkScope")}</p>
        ) : (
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
        )}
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
  if (l.pairing === "pending" && (l.confirm || !l.code)) return <>{t("apps.pending")}</>;
  if (l.pairing === "pending") return <>{t("confirm.pairCode", { code: l.code ?? "" })}</>;
  if (l.pairing === "refused" && l.refusal === "name_taken") return <span className="truncate text-err">{t("link.takenThere", { name: l.as ?? "" })}</span>;
  if (l.pairing === "refused" && l.refusal === "bad_name") return <span className="truncate text-err">{t("link.badThere", { name: l.as ?? "" })}</span>;
  if (l.pairing) return <>{t(l.pairing === "denied" ? "github.denied" : l.pairing === "expired" ? "github.expired" : l.pairing === "refused" ? "link.refused" : "top.connecting")}</>;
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

/** A Link's page, its parts apart by their titles and room alone: 连接 (address,
 *  the pairing while it lasts, 同步更新), 我的账号, 本机 → <peer> (启用共享 at its title; the agents
 *  offered as cards, the groups as chips), 允许谁用 (the roster), 本机 ← <peer> (what it shares here,
 *  read-only), then 删除 Link. */
export function LinkDetail({ l, peer, peerLogins = [] }: { l?: ServerLink; peer?: App; peerLogins?: Login[] }) {
  const nav = useContext(Nav);
  const me = useMe().data;
  const bash = adminBash(me);
  const qc = useQueryClient();
  const logins = useApps().data?.logins ?? [];
  const source = useUpdate().data?.source;
  const about = useAgentAbout();
  const groupCount = useShownGroups().length;
  const [as, setAs] = useState(l?.as ?? "");
  const [latest, setLatest] = useState<{ source: ServerLink; value: ServerLink }>();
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
  const patch = (p: Parameters<typeof api.patchLink>[1]) =>
    l &&
    void api.patchLink(l.id, p).then(
      (value) => {
        setLatest({ source: l, value });
        return qc.invalidateQueries({ queryKey: ["apps"] });
      },
      (e) => toast(t("guest.failed"), { error: true, description: errText(e) }),
    );
  const offers = useOffers(scope, l && bash ? (offered) => patch({ offered }) : undefined, about);
  const offered = (scope?.offered ?? []).map((o) => o.agent).filter((a): a is Agent => !!a);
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

  return (
    <div className="flex flex-1 flex-col">
      <Head
        avatar={
          peer ? (
            me?.admin ? (
              <AvatarKey label={t("term.avatar")} onClick={face.open} src={peer.avatar} name={peer.name} size={40} />
            ) : (
              <Avatar src={peer.avatar} name={peer.name} size={40} />
            )
          ) : undefined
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

      {(l || (peer && bash && !!source)) && (
        <Block title={t("link.connection")}>
          {l && (
            <Field label={t("manage.endpoint")}>
              {l.url ? (
                <>
                  <span className="min-w-0 truncate select-all">{l.url}</span>
                  <CopyKey text={l.url} />
                </>
              ) : (
                <span className="text-ink-3">{t("link.dialsIn")}</span>
              )}
            </Field>
          )}
          {l?.confirm ? (
            <Field label={t("link.confirm")}>
              <a href={l.confirm} target="_blank" rel="noopener noreferrer" className="truncate text-sm underline">
                {hostOf(l.confirm)}
              </a>
              <CopyKey text={l.confirm} />
            </Field>
          ) : (
            l?.code && (
              <Field label={t("manage.pairCode")}>
                <span className="font-mono text-xl">{l.code}</span>
              </Field>
            )
          )}
          {l?.pairing === "pending" && (
            <p className="m-0 px-2 pb-1.5 text-xs leading-5 text-ink-3">{t("link.pendingGuide")}</p>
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

      {peer && <MyAccount peer={peer.id} peerName={peerName} people={peerLogins} {...(l?.url ? { url: l.url } : {})} />}

      {l && scope && shared && (
        <>
          <Block
            title={<LinkWay text={t("link.dirOut", { name: peerName })} mark={t("link.sharing")} />}
            end={bash ? <Switch label={t("machines.on")} on={on} onChange={(v) => patch({ on: v })} /> : <span className="text-[11px] text-ink-3">{on ? t("manage.on") : t("manage.off")}</span>}
          >
            {/* Off: what it would share stays, faint. */}
            <div inert={!on || undefined} className={cn("flex flex-col transition-opacity duration-(--dur-2)", !on && "opacity-45")}>
              <PartLabel label="Agent" note={`${offered.length} / ${offers.of}`} />
              {bash ? offers.rows : <AgentOfferRows agents={offered} about={about} />}
              <PartLabel label={t("link.groups")} note={scope.all ? t("link.groupsAll") : `${scope.groups?.length ?? 0} / ${groupCount}`} />
              <LinkGroupPicker all={!!scope.all} picked={scope.groups ?? []} declined={scope.declined ?? []} {...(bash ? { onChange: (next: { all: boolean; groups: number[] }) => patch({ all: next.all, groups: next.groups }), onTake: (declined: number[]) => patch({ declined }) } : {})} />
            </div>
          </Block>
          <Block title={t("link.whoUses")}>
            <div inert={!on || undefined} className={cn("flex flex-col transition-opacity duration-(--dur-2)", !on && "opacity-45")}>
              <LinkRoster link={scope} peerName={peerName} candidates={peerLogins} />
            </div>
          </Block>
        </>
      )}

      {peer && received && (
        <Block title={<LinkWay text={t("link.dirIn", { name: peer.name })} mark={t("link.sharedHere")} />}>
          <PartLabel label="Agent" />
          <AgentOfferRows agents={(received.offered ?? []) as Agent[]} />
          <PartLabel label={t("link.groups")} />
          <div className="flex flex-wrap gap-1 px-2.5 py-1">
            {received.all ? (
              <GroupChip name={t("link.groupsAll")} on />
            ) : received.folders?.length ? (
              received.folders.map((g) => <GroupChip key={g.id} face={<GroupMark w={{ name: g.name, ...(g.avatar ? { avatar: g.avatar } : {}), ...(g.color ? { color: g.color } : {}) }} />} name={g.name} on />)
            ) : (
              <span className="flex h-7 items-center text-xs text-ink-3">{t("link.groupsNone")}</span>
            )}
          </div>
          <PartLabel label={t("link.localUsers")} />
          {received.users.length > 0 ? (
            received.users.map((r) => (
              <Field key={r.who} label={localLabel(r.who)}>
                <span className="truncate text-ink-3">{tierLabel(r)}</span>
              </Field>
            ))
          ) : (
            <div className="px-2.5 py-2 text-sm text-ink-3">{t("manage.none")}</div>
          )}
        </Block>
      )}

      {l ? (
        bash && <SureFoot label={t("apps.delete")} sure={t("term.revokeSure")} run={removeOutgoing} />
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
function MyAccount({ peer, peerName, people, url }: { peer: string; peerName: string; people: Login[]; url?: string }) {
  const me = useMe().data;
  const own = useApps().data?.ownName ?? "";
  const binds = useBinds().filter((x) => x.here === me?.id && x.peer === peer);
  const b = binds.find((x) => x.state === "bound");
  const sent = binds.find((x) => x.state === "sent");
  const sure = useSure(() => b && void api.dropBind(b.there).catch((e) => toast(t("guest.failed"), { error: true, description: errText(e) })));
  if (!me) return null;
  if (!b) {
    if (!me.web || !me.login) return null;
    const there = url ? url.replace(/\/+$/, "") + (sent ? "/#/settings/requests" : "/#/settings") : "";
    const out = there && (
      <a href={there} target="_blank" rel="noopener noreferrer" aria-label={peerName} className={cn(KEY, "grid size-7 place-items-center px-0 text-ink-3 hover:text-ink")}>
        <ArrowUpRight size={14} aria-hidden />
      </a>
    );
    const pick: BindTo[] = people.filter((l) => isPersonLogin(peer, l.id)).map((l) => ({ there: peer + "/" + l.id, name: l.name, ...(l.avatar ? { avatar: l.avatar } : {}), node: peerName }));
    return (
      <Block title={t("bind.account")}>
        <ItemRow
          id={`bind:none:${peer}`}
          face={<Avatar src={me.avatar} name={me.name} size={FACE} pattern={me.id} />}
          name={<span className="truncate">{me.name}</span>}
          line={<span className="truncate">{sent ? t("bind.waiting", { node: sent.peerName || peerName }) : pick.length ? t("bind.none", { node: peerName }) : t("bind.there", { node: peerName })}</span>}
          end={
            sent || !pick.length ? (
              out
            ) : (
              <BindPicker people={pick}>
                {(props) => (
                  <button type="button" {...props} className={cn(KEY, "data-popup-open:g-picked")}>
                    {t("bind.start")}
                  </button>
                )}
              </BindPicker>
            )
          }
        />
      </Block>
    );
  }
  const sides = [
    { value: me.node, label: own || me.node },
    { value: b.peer, label: b.peerName },
  ];
  const set = (looks: { nameNode?: string; faceNode?: string }) => void api.bindLooks({ there: b.there, ...looks }).catch((e) => toast(t("guest.failed"), { error: true, description: errText(e) }));
  return (
    <Block title={t("bind.account")}>
      <ItemRow
        id={`bind:${b.there}`}
        face={<Avatar src={b.avatar} name={b.name} size={FACE} pattern={b.here} />}
        name={<span className="truncate">{b.name}</span>}
        line={<span className="truncate">{t("bind.with", { node: b.peerName, name: b.thereName })}</span>}
        end={
          <button type="button" onClick={sure.press} onBlur={sure.disarm} className={cn(KEY, "text-err", sure.armed && "g-picked")}>
            {sure.armed ? t("bind.unbindSure") : t("bind.unbind")}
          </button>
        }
      />
      <Field label={t("bind.name")}>
        <Pills label={t("bind.name")} value={b.nameNode || me.node} onChange={(nameNode) => set({ nameNode })} options={sides} />
      </Field>
      <Field label={t("bind.face")}>
        <Pills label={t("bind.face")} value={b.faceNode || me.node} onChange={(faceNode) => set({ faceNode })} options={sides} />
      </Field>
    </Block>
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
        avatar={me?.admin ? <AvatarKey label={t("term.avatar")} onClick={face.open} src={a.avatar} name={a.name} size={40} /> : <Avatar src={a.avatar} name={a.name} size={40} />}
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
          {(!l.bash || adminBash(me)) ? <SureKey label={t("apps.removeLogin")} sure={t("term.revokeSure")} run={() => void revoke(qc, `${a.id}/${l.id}`, l.name)} className="size-8">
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
      name={<span className="truncate">{a.host ? "Iridium" : a.name}</span>}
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
          ) : may ? (
            <AvatarKey label={t("term.avatar")} onClick={face.open} src={a.avatar} name={a.name} size={40} icon={Monitor} />
          ) : (
            <Avatar src={a.avatar} name={a.name} size={40} icon={Monitor} />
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


