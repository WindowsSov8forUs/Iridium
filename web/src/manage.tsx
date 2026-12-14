// Settings keeps the same navigation order on the wide sidebar and the
// narrow rail. Each machine is a top-level destination with its own key.
import { Dialog } from "@base-ui/react/dialog";
import { useQueryClient } from "@tanstack/react-query";
import {
  ArrowLeft,
  ArrowLeftRight,
  ArrowRight,
  Bot,
  ChevronLeft,
  ChevronRight,
  Crown,
  Cpu,
  HardDrive,
  IdCard,
  Inbox,
  KeyRound,
  Link2,
  MonitorSmartphone,
  Palette,
  PencilLine,
  Plus,
  RefreshCw,
  Server,
  Sparkles,
  Trash2,
  Users,
  type LucideIcon,
} from "lucide-react";
import { createContext, lazy, Suspense, useContext, useEffect, useLayoutEffect, useState, type ReactNode } from "react";
import { agentsAhead } from "./agentsopen";
import { namePoolAhead } from "./namepoolopen";
import { WinKeys } from "./appkey";
import { AppServerDetail, AppSettingsPage } from "./appsettings";
import { linkGrantSummary, LinkRoster, linkAccessQ, MachineRoster } from "./machineroster";
import { ask, onAppSettingsOpen, takeAppSettingsTarget, tellFun, useApp } from "./irapp";
import { install, useInstall } from "./install";
import { api } from "./api/client";
import type { Agent, App, Computer, ExecAgent, Joined, Login, MachineGrant, Need, PendingInvite, ServerLink } from "./api/types.gen";
import { AddComputer, ComputerFolders, joinCodeAhead, clock, ofWeb, PasskeyList, passkeysQ, Rename, usePasskeys, revoke, systems, useFacePick, useGrant } from "./apps";
import { MainKey, SecondKey } from "./card";
import { ConfirmCard } from "./confirms";
import { AgentOfferRows, useOffers } from "./offers";
import { SecretsPane } from "./credentials";
import { isComputer, manages as managesApps, NO_ME, secretsQ, useAgents, useApps, useMe, useSettings, useUpdate } from "./data";
import { modeName } from "./modes";
import { Pills } from "./pills";
import { mayShell } from "./tty/open";
import { TermRows } from "./tty/rows";
import { AuthenticatorFold, AuthenticatorState, DevicesCount, DevicesFold, devicesQ } from "./devices";
import { AddItemRow, Disc, ItemRow } from "./itemrow";
import { BetaSwitch, SyncSwitch, SignOut, UpdateItem } from "./system";
import { GitHubFold, GitHubWho, githubQ } from "./github";
import { t, useLang } from "./i18n";
import { PublicAccessView, PublicLine, publicQ, usePublic } from "./publicaccess";
import { Field, SureFoot, Unfold } from "./rows";
import { ahead, useAhead } from "./prefetch";
import type { SettingsTab } from "./route";
import { rolesBoardAhead, useRoles } from "./roles";
import { onRolesOpen, roleShown, showRole } from "./rolesopen";
import { RoleBoard } from "./roleboard";
import { secretNow, showSecret, useSecret } from "./secrets";
import { SecretHere } from "./secret";
import { useConfirms } from "./store";
import { errText, nameError, toast } from "./toast";
import { agentName, ago, Avatar, AvatarKey, cn, CopyKey, FaceChangeOver, fine, IconKey, Logo, PHONE, ServerFace, SureKey, Switch, Tip, useMedia } from "./ui";
import { useQuery } from "./api/query";
import { AccessFields, LinkGroupPicker, LoginAccess } from "./guest";
import { Row as ListRow } from "./sidebar";
import { CacheTotal } from "./device/total";
import { CacheRows } from "./device/page";
import { ahead as cacheAhead } from "./device/state";
import { DeviceKey } from "./profile";
import { LangSwitch, ThemeSwitch, type ThemePref } from "./me";
import { FaceShapeRows, SizeRows } from "./looks";
import { setFun, useFun } from "./fun";
import { setQuickQuote, useQuickQuote } from "./quickquote";
import { oldText } from "./nodebadge";
import { loginID, personPattern } from "./who";

/** Where a secret made here (an invite's link) shows. */
const HERE = "manage";

/** The pages of the list (kumo, 2026-12-08: Apple's Settings' order and levels, our own parts):
 *  you; 外观, 缓存, 安装为应用 (kumo, 2026-12-08: nothing described as "this browser"); for one who manages, Iridium, 请求, 电脑, 凭据; then 成员, Bot, Link.
 *  What a page lists, opened, is a page of its own: "l:" a login, "i:" an invite, "p:" an app,
 *  "k:" a Link out to another Iridium, "c:" a computer, or a form making one (NEW_*). */
type Top = "me" | "looks" | "cache" | "app" | "ir" | "roles" | "names" | "agents" | "managed" | "requests" | "machines" | "secrets" | "members" | "apps";
const AgentsBoardLazy = lazy(() => import("./agentsboard").then((m) => ({ default: m.AgentsBoard })));
const NamePoolBoardLazy = lazy(() => import("./namepool").then((m) => ({ default: m.NamePoolBoard })));
const NEW_INVITE = "new:invite";
const NEW_COMPUTER = "new:computer";
const NEW_APP = "new:app";
const NEW_LINK = "new:link";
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
const Nav = createContext<{ open: (x: string) => void; back?: () => void; close?: () => void; compact?: boolean }>({ open: () => {} });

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
  const [folded, setFolded] = useState<Record<string, boolean>>({});
  const toggleGroup = (key: string) => setFolded((prev) => ({ ...prev, [key]: !prev[key] }));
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
  const secrets = useQuery({ ...secretsQ, enabled: bash }).data?.secrets;
  const roles = useRoles();
  const kinds = useAgents().data ?? [];
  const held = useSecret()?.at === NEED_HERE;
  const installHow = useInstall();

  const tops: string[] = ["me", "looks", "cache"];
  if (appState) tops.push("app");
  if (manages || bash || !!installHow) tops.push("ir");
  if (me) tops.push("managed");
  if (bash || manages) {
    tops.push("apps");
    if (needs.length || held) tops.push("requests");
  }
  if (bash) tops.push("roles", "names", "agents", "secrets");
  if (manages) tops.push("members");

  // Merge outgoing and incoming Links for the same peer node into a single entry with a directional
  // arrow icon showing the capability flow relative to this machine (→ out, ← in, ↔ both).
  const linkDir = (l?: ServerLink, p?: App): { icon: LucideIcon; tip?: string } => {
    const name = p?.name || l?.name || "";
    const outOn = !!l && !l.pairing && l.on !== false;
    const inOn = !!p?.received?.on || (!l && !!p && p.received === undefined);
    if (outOn && inOn) return { icon: ArrowLeftRight, tip: t("link.dirBoth", { name }) };
    if (outOn) return { icon: ArrowRight, tip: t("link.dirOut", { name }) };
    if (inOn) return { icon: ArrowLeft, tip: t("link.dirIn", { name }) };
    return { icon: Link2 };
  };
  const linkRows: { key: string; name: string; icon: LucideIcon; tip?: string; prefetch?: () => void }[] = [];
  for (const l of links) {
    const p = peerOf(l, allApps);
    const dir = linkDir(l, p);
    linkRows.push({
      key: "k:" + l.id,
      name: p?.name || l.name,
      icon: dir.icon,
      tip: dir.tip,
      prefetch: l.app && !l.pairing ? () => void qc.prefetchQuery(linkAccessQ(l.id)) : undefined,
    });
  }
  for (const a of incomingPeers) {
    const dir = linkDir(undefined, a);
    linkRows.push({ key: "p:" + a.id, name: a.name, icon: dir.icon, tip: dir.tip });
  }
  if (manages) linkRows.push({ key: NEW_LINK, name: t("link.add"), icon: Plus });

  tops.push(...linkRows.map((m) => m.key));
  const pathOf = (x?: SettingsTab): string[] => {
    if (x === "machines" || x === "computers") return ["me"];
    if (x === "links") return linkRows[0] ? [linkRows[0].key] : [];
    return x && tops.includes(x) ? [x] : [];
  };
  const [path, setPath] = useState<string[] | null>(() => {
    const intent = takeAppSettingsTarget();
    if (intent?.tab === "app" && appState) {
      return intent.server ? ["app", "d:" + encodeURIComponent(intent.server)] : ["app"];
    }
    return null;
  });
  const [was, setWas] = useState(tab);
  if (tab !== was) (setWas(tab), setPath(null));
  useEffect(
    () =>
      onAppSettingsOpen((intent) => {
        // Consume the pending target so a remount does not replay it.
        takeAppSettingsTarget();
        setBack(false);
        if (intent.tab === "app") {
          setPath(intent.server ? ["app", "d:" + encodeURIComponent(intent.server)] : ["app"]);
        } else if (intent.tab) {
          setPath([intent.tab]);
        }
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
  const desktopServer = k === "d" && appState ? appState.servers.find((s) => s.url === decodeURIComponent(id)) : undefined;
  if (path?.length && id && data && !login && !invite && !app && !link && !computer && !desktopServer) {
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
  const n = (v: number) => (v ? String(v) : "");

  const row = (x: string, iconEl: ReactNode, item: string | { name: string; sub?: string }, value?: ReactNode, more?: () => void) => {
    const label = typeof item === "string" ? item : item.name;
    const sub = typeof item === "string" ? undefined : item.sub;
    const selected = lit === x;
    const props = { icon: iconEl, onClick: () => pick(x), extra: more ? ahead(more) : undefined };
    const aria = sub ? label + " · " + sub : label;
    return (
      <ListRow
        key={x}
        depth={0}
        bare
        flip={`settings:${x}`}
        {...props}
        aria={aria}
        label={<span className="min-w-0 truncate">{label}</span>}
        sub={sub}
        end={
          value && (
            <span className="flex shrink-0 items-center gap-1.5 pr-1 text-xs text-ink-3 tabular-nums">
              {value}
            </span>
          )
        }
        selected={selected}
      />
    );
  };

  const icon = (I: LucideIcon, x: Exclude<Top, "me">) => <I size={15} className="shrink-0" style={{ color: TONES[x] }} />;

  // Shared navigation tree: desktop left sidebar and mobile bottom-popping Sheet render the exact
  // same collapsible groups and rows as the session sidebar.
  const list = (
    <div className="flex flex-col pb-4">
      <Group first>
        <ListRow
          depth={0}
          bare
          flip="settings:me"
          face
          icon={<Avatar src={me?.avatar} name={me?.name ?? ""} size={32} pattern={me?.id} />}
          label={<span className="min-w-0 truncate font-medium">{me?.name}</span>}
          selected={lit === "me"}
          onClick={() => pick("me")}
        />
      </Group>
      {(manages || bash || !!installHow || !!me) && (
        <Group>
          {(manages || bash || !!installHow) &&
            row(
              "ir",
              icon(Server, "ir"),
              "Iridium",
              bash && update?.available ? <span className="size-1.5 rounded-full bg-err" aria-label={t("settings.updateReady")} /> : undefined,
              me?.local && me?.admin ? () => void qc.prefetchQuery(publicQ) : undefined,
            )}
          {bash && row("roles", icon(IdCard, "roles"), t("role.title"), n(roles.length), rolesBoardAhead)}
          {bash && row("names", icon(Sparkles, "names"), t("names.title"), undefined, namePoolAhead)}
          {bash && row("agents", icon(Cpu, "agents"), "Harness", n(kinds.filter((x) => !x.missing).length))}
          {me && row("managed", icon(Bot, "managed"), t("managed.title"), undefined, agentsAhead)}
        </Group>
      )}
      <Group>
        {row("looks", icon(Palette, "looks"), t("settings.looks"))}
        {row("cache", icon(HardDrive, "cache"), t("cache.title"), <CacheTotal />, cacheAhead)}
        {appState &&
          row(
            "app",
            icon(MonitorSmartphone, "app"),
            t("app.settings"),
            appState.update ? <span className="size-1.5 rounded-full bg-err" aria-label={t("settings.updateReady")} /> : undefined,
          )}
      </Group>
      {(bash || (manages && (needs.length > 0 || held))) && (
        <Group>
          {(needs.length > 0 || held) &&
            row(
              "requests",
              icon(Inbox, "requests"),
              t("manage.requests"),
              needs.length > 0 && <span className="grid h-4 min-w-4 place-items-center rounded-full bg-need px-1 text-[10.5px] font-medium text-on-ink">{needs.length}</span>,
            )}
          {bash && row("secrets", icon(KeyRound, "secrets"), t("manage.secrets"), n(secrets?.length ?? 0))}
        </Group>
      )}
      {(manages || bash) && (
        <Group>
          {manages && row("members", icon(Users, "members"), t("manage.members"), n(logins.length))}
          {row("apps", icon(Bot, "apps"), t("settings.apps"), n(apps.length))}
        </Group>
      )}
      {linkRows.length > 0 && (
        <Group title="Link" open={!folded.links} onToggle={() => toggleGroup("links")}>
          {linkRows.map((m) =>
            row(
              m.key,
              m.tip ? (
                <Tip label={m.tip}>
                  <span className="inline-flex shrink-0" aria-label={m.tip}>
                    {icon(m.icon, "machines")}
                  </span>
                </Tip>
              ) : (
                icon(m.icon, "machines")
              ),
              m,
              undefined,
              m.prefetch,
            ),
          )}
        </Group>
      )}
    </div>
  );

  const page =
    cur === "me" ? (
      <MeDetail own={own} computers={own ? ownedBy(own.id) : []} add={!!own} />
    ) : cur === "looks" ? (
      <LooksPage theme={theme} setTheme={setTheme} />
    ) : cur === "cache" ? (
      <CachePage />
    ) : cur === "app" && appState ? (
      <AppSettingsPage app={appState} openServer={(url) => open("d:" + encodeURIComponent(url))} Head={Head} Block={Block} />
    ) : cur === "ir" ? (
      <IrPage />
    ) : cur === "roles" ? (
      <RolesPage />
    ) : cur === "names" ? (
      <NamePoolPage close={onClose} />
    ) : cur === "agents" ? (
      <AgentsPage computers={all} />
    ) : cur === "managed" ? (
      <ManagedAgentsPage close={onClose} />
    ) : cur === "requests" ? (
      <RequestsList needs={needs} />
    ) : cur === "secrets" ? (
      <SecretsList />
    ) : cur === "members" ? (
      <MembersList logins={logins} invites={invites} invite={!!me?.public} />
    ) : cur === "apps" ? (
      <AppsList apps={apps} appLogins={appLogins} />
    ) : cur === NEW_APP ? (
      <NewApp done={(x) => made(x || undefined)} />
    ) : cur === NEW_LINK ? (
      <NewLinkPage done={(x) => made(x || undefined)} />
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
        <LinkDetail key={"p:" + app.id} peer={app} />
      ) : (
        <AppDetail key={app.id} a={app} logins={appLogins(app.id)} />
      )
    ) : link ? (
      <LinkDetail key={link.id} l={link} peer={peerOf(link, data?.apps)} peerLogins={link.app ? appLogins(link.app) : []} />
    ) : computer ? (
      <ComputerDetail key={computer.id} a={computer} />
    ) : desktopServer && appState ? (
      <AppServerDetail key={desktopServer.url} app={appState} s={desktopServer} gone={() => made()} Head={Head} Block={Block} />
    ) : null;

  useEffect(() => void (cur !== "requests" && secretNow()?.at === NEED_HERE && showSecret(null)), [cur]);
  useEffect(() => void (cur !== "roles" && roleShown() && showRole("")), [cur]);
  useEffect(() => () => void (secretNow()?.at === NEED_HERE && showSecret(null)), []);
  const canBack = wide ? at.length > 1 : at.length > 0;
  const nav = {
    open,
    back: canBack ? goBack : undefined,
    compact: !wide,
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
          <div className={cn("flex w-full flex-1 flex-col", fullHeight && "min-h-0", fullBleed ? "@container" : cn("mx-auto", wide ? "max-w-[680px]" : "max-w-150"))}>{page}</div>
        </div>
      </Nav.Provider>
    </div>
  );
  return (
    <div ref={root} className="settings-scope relative flex min-h-0 flex-1 flex-col bg-paper">
      {fullPage ? <h1 className="sr-only">{t("nav.me")}</h1> : <Dialog.Title className="sr-only">{t("nav.me")}</Dialog.Title>}
      {wide ? (
        fullPage ? (
          <div data-settings-desktop="" className="flex min-h-0 flex-1 bg-paper">
            <aside className="relative flex w-[max(220px,var(--sidebar-w,292px))] shrink-0 flex-col border-r border-rail-edge bg-rail select-none [--row-bg:var(--rail)]">
              <div data-app-drag className="flex h-12 shrink-0 items-center gap-1.5 px-2.5">
                {onClose && (
                  <IconKey label={t("nav.back")} onClick={onClose} className="size-8 shrink-0">
                    <ChevronLeft size={17} />
                  </IconKey>
                )}
                <span className="min-w-0 truncate text-sm font-semibold text-ink">{t("nav.me")}</span>
              </div>
              <div className="no-bar flex min-h-0 flex-1 flex-col overflow-y-auto px-2 pt-1">{list}</div>
              {onClose && (
                <div className="flex h-14 shrink-0 items-center px-2 pointer-coarse:h-16">
                  <div className="relative flex w-full min-w-0">
                    <button
                      type="button"
                      onClick={() => pick("me")}
                      className={cn(
                        "g-press flex h-11 w-full min-w-0 items-center gap-2.5 rounded-full pr-11 pl-1.5 text-left pointer-coarse:h-12 pointer-coarse:pl-2",
                        lit === "me" ? "g-picked" : "hover:g-picked",
                      )}
                    >
                      <Avatar src={me?.avatar} name={me?.name ?? ""} size={32} pattern={me?.id} />
                      <span className="min-w-0 flex-1 truncate text-md text-ink">{me?.name}</span>
                    </button>
                    <IconKey
                      label={t("nav.back")}
                      onClick={onClose}
                      data-settings-return=""
                      className="absolute top-1/2 right-1.5 size-8 -translate-y-1/2 text-ink-3 hover:text-ink pointer-coarse:size-9"
                    >
                      <ChevronLeft size={17} />
                    </IconKey>
                  </div>
                </div>
              )}
            </aside>
            <div className="relative flex min-h-0 min-w-0 flex-1 flex-col bg-paper">
              {appState?.os && (
                <div data-app-drag className="flex h-12 shrink-0 items-center justify-end pr-2">
                  <WinKeys />
                </div>
              )}
              {pane}
            </div>
          </div>
        ) : (
          <div className="grid min-h-0 flex-1 grid-cols-[204px_minmax(0,1fr)]">
            <div className="no-bar flex min-h-0 flex-col overflow-y-auto border-r border-rail-edge bg-rail px-2 pt-3 [--row-bg:var(--rail)]">{list}</div>
            {pane}
          </div>
        )
      ) : at.length === 0 ? (
        <div
          key="list"
          data-settings-mobile=""
          data-dir={back ? "back" : undefined}
          className={cn("flex min-h-0 flex-1 flex-col bg-paper", back && "g-slide")}
        >
          <div className="page-head sticky top-0 z-10 flex min-h-12 shrink-0 items-center px-4 pr-12 pointer-coarse:min-h-13 pointer-coarse:pr-13">
            <span className="text-base font-semibold text-ink">{t("nav.me")}</span>
          </div>
          <div className="no-bar min-h-0 flex-1 overflow-y-auto px-2 pb-4">{list}</div>
        </div>
      ) : (
        <div data-settings-mobile="" className="flex min-h-0 flex-1 flex-col bg-paper">
          {pane}
        </div>
      )}
    </div>
  );
}

/** The lines' icons' colours: calm, apart from each other, as readable on paper as on the dark
 *  theme's (OKLCH at a middle lightness, little chroma; Iridium's a greyed slate-blue). */
const tone = (h: number, c = 0.12) => `oklch(0.66 ${c} ${h})`;
const TONES: Record<Exclude<Top, "me">, string> = {
  ir: tone(255, 0.06),
  roles: tone(10),
  names: tone(45),
  machines: tone(230),
  agents: tone(295),
  managed: tone(275),
  looks: tone(75),
  cache: tone(190),
  app: tone(220, 0.11),
  requests: tone(35, 0.15),
  secrets: tone(115, 0.09),
  members: tone(150),
  apps: tone(275),
};

/** A group in the settings sidebar: matches the session sidebar's collapsible groups when titled,
 *  or uses a quiet hairline separator between untitled blocks. */
function Group({ first, title, open = true, onToggle, children }: { first?: boolean; title?: string; open?: boolean; onToggle?: () => void; children: ReactNode }) {
  return (
    <section aria-label={title} className="flex flex-col">
      {!first && <div aria-hidden className="mx-2 my-1.5 h-px bg-edge opacity-70" />}
      {title &&
        (onToggle ? (
          <button
            type="button"
            onClick={onToggle}
            aria-expanded={open}
            className="g-press mb-0.5 flex h-6 items-center gap-1 rounded-md px-2 text-left text-[11px] font-medium text-ink-3 hover:text-ink-2"
          >
            <ChevronRight size={11} className={cn("shrink-0 text-ink-4 transition-transform duration-(--dur-2) ease-(--ease-out)", open && "rotate-90")} />
            <span className="min-w-0 truncate">{title}</span>
          </button>
        ) : (
          <span className="mb-1 px-2 text-[11px] font-medium leading-4 text-ink-4">{title}</span>
        ))}
      {open && children}
    </section>
  );
}

/** 外观: what this page looks like, kept on this device (the small panel's order). */
function LooksPage({ theme, setTheme }: { theme: ThemePref; setTheme: (v: ThemePref) => void }) {
  const lang = useLang();
  const fun = useFun();
  const quick = useQuickQuote();
  return (
    <div className="flex flex-col">
      <Head name={t("settings.looks")} />
      <Block>
        <Field label={t("settings.theme")}>
          <ThemeSwitch theme={theme} setTheme={setTheme} />
        </Field>
        <Field label={t("me.fun")}>
          <Switch on={fun} onChange={(v) => (setFun(v), tellFun(v))} label={t("me.fun")} />
        </Field>
        <Field label={t("me.lang")}>
          <LangSwitch lang={lang} />
        </Field>
        <SizeRows Row={Field} />
        <FaceShapeRows Row={Field} />
        {/* A double click beside a message's words, a swipe on a phone: its 引用 (quickquote.ts). */}
        <Field label={t("me.quickQuote")}>
          <Switch on={quick} onChange={setQuickQuote} label={t("me.quickQuote")} />
        </Field>
      </Block>
    </div>
  );
}

/** Unified Roles tab inside Settings (roleboard.tsx): card strip, creation, and in-place editor. */
function RolesPage() {
  return (
    <RoleBoard
      header={(count) => (
        <Head
          bleed
          name={
            <h2 className="m-0 flex items-baseline gap-2.5 text-inherit leading-inherit font-inherit">
              {t("role.title")}
              {count > 0 && <span className="text-sm font-normal text-ink-3 tabular-nums">{count}</span>}
            </h2>
          }
        />
      )}
    />
  );
}

/** How long an idle agent is kept before it is stopped ("0" never). */
const IDLE = ["0", "30m", "1h", "4h"] as const;
const idleName = (v: string) => (v === "0" ? t("manage.off") : v === "30m" ? t("manage.minutes", { n: 30 }) : v.endsWith("h") ? t("manage.hours", { n: Number(v.slice(0, -1)) }) : v);

/** Agent (kumo, 2026-12-08: back, what can be set today, no quota): the idle stop, one for every
 *  kind (this machine's own way in), then a block a kind: its mark, its name, its version or
 *  未安装, and under it what is set of it here: the approval a new session starts in (this
 *  machine's own way in), at Iridium's computer syncing new sessions and its install folder. A kind
 *  with nothing to set is its line alone. */
function AgentsPage({ computers }: { computers: App[] }) {
  const qc = useQueryClient();
  const me = useMe().data;
  const s = useSettings().data;
  const kinds = useAgents().data ?? [];
  const host = computers.find((a) => a.host)?.computer?.agents;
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
        <AgentKind key={x.agent} a={x.agent} missing={x.missing} modes={x.modes} at={host?.find((y) => y.agent === x.agent)} />
      ))}
    </div>
  );
}

/** A kind of agent on the Agent page: its line, then what is set of it here. */
function AgentKind({ a, missing, modes, at }: { a: Agent; missing?: boolean; modes: string[]; at?: ExecAgent }) {
  const qc = useQueryClient();
  const me = useMe().data;
  const s = useSettings().data;
  const mode = s?.modes?.[a] ?? "";
  const setMode = (v: string) =>
    void api.putSettings({ modes: { [a]: v } }).then(
      (got) => qc.setQueryData(["settings"], got),
      (e) => toast(t("manage.approval"), { error: true, description: errText(e) }),
    );
  return (
    <Block>
      <div className="flex min-h-11 min-w-0 items-center gap-2 px-2 text-sm font-medium">
        <Logo agent={a} size={16} className="shrink-0" />
        <span className="min-w-0 flex-1 truncate">{agentName(a)}</span>
        <span className="shrink-0 text-xs font-normal text-ink-3 tabular-nums">{missing ? t("home.notInstalled") : at?.version || t("home.installed")}</span>
      </div>
      {me?.bash && s && modes.length > 1 && (
        <Field label={t("manage.approval")}>
          {/* Its choices wrap onto a second line where they do not fit, none cut off (kumo, 2026-12-08). */}
          <Pills wrap label={t("manage.approval")} value={mode} onChange={setMode} options={[{ value: "", label: t("manage.default") }, ...modes.map((m) => ({ value: m, label: modeName({ id: m }) }))]} />
        </Field>
      )}
      {at && (at.sync !== undefined || !!at.pathNeeded) && <AgentComputerFold agent={a} info={at} />}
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
  return (
    <div className="flex flex-col">
      <Head name={t("cache.title")} />
      <Block>
        <div className="flex flex-col px-2">
          <CacheRows />
        </div>
      </Block>
    </div>
  );
}

function NamePoolPage({ close }: { close?: () => void }) {
  return (
    <div className="flex flex-col">
      <Head name={t("names.title")} />
      <Suspense fallback={<p className="py-10 text-center text-sm text-ink-3">{t("msg.loading")}</p>}>
        <NamePoolBoardLazy close={close} />
      </Suspense>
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

/** 安装为应用 (install.ts), merged into the Iridium settings page: triggers the browser's install
 *  prompt directly when supported, or shows the browser's Add-to-Home-Screen / Dock hint. */
function InstallField() {
  const how = useInstall();
  if (!how) return null;
  const phone = typeof matchMedia !== "undefined" && matchMedia("(pointer: coarse)").matches;
  const label = t(how === "key" ? (phone ? "settings.install" : "settings.installApp") : how === "ios" ? "settings.install" : "settings.installDock");
  if (how === "key") {
    return <Field label={label} onClick={() => void install()}>{null}</Field>;
  }
  return (
    <Field label={label}>
      <span className="text-xs text-ink-3">{t(how === "ios" ? "settings.installIos" : "settings.installMac")}</span>
    </Field>
  );
}

/** The Iridium this page talks to: its face (pressed, changed), its version and the update, Beta
 *  更新 (betas offered too), 公网访问 (unfolding inline for direct local/LAN admins), and
 *  添加到主屏幕 / 安装为应用 when installable. */
function IrPage() {
  const me = useMe().data;
  const [pubOpen, setPubOpen] = useState(false);
  const irFace = useFacePick((b) => api.serverFace(b), t("apps.serverFace"));
  return (
    <div className="flex flex-col">
      <Head
        avatar={
          me?.bash ? (
            <Tip label={t("apps.serverFace")}>
              <button type="button" aria-label={t("apps.serverFace")} onClick={irFace.open} className="face-o group g-press grid shrink-0 rounded-full">
                <ServerFace size={40} over={<FaceChangeOver size={40} />} />
              </button>
            </Tip>
          ) : (
            <ServerFace size={40} />
          )
        }
        name="Iridium"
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
        {me?.local && me?.admin && (
          <>
            <Field label={t("public.title")} onClick={() => setPubOpen((v) => !v)} open={pubOpen}>
              <PublicLine copy={false} />
            </Field>
            <Unfold open={pubOpen} bleed>
              <PublicAccessView />
            </Unfold>
          </>
        )}
        <InstallField />
      </Block>
    </div>
  );
}

/** A row's face here: as tall as its two lines, as a session's in the sidebar. */
const FACE = 36;

/** Online, or when last seen. */
function Seen({ online, at }: { online: boolean; at: number }) {
  return online ? (
    <>
      <span className="size-1.5 shrink-0 rounded-full bg-run" aria-hidden />
      {t("term.online")}
    </>
  ) : (
    <>{at ? ago(at) : ""}</>
  );
}

/** A page's head: its back key where there is a way back (Nav) and its name large (with its
 *  rename key where it is renamed here), its figures and keys after it; no face at its right (kumo,
 *  2026-12-08). It stays at the pane's top, the page scrolling under it, its foot fading the page
 *  out (kumo, 2026-12-08: no line; styles.css .page-head). avatar: a face changed here (a key:
 *  pressed, a picture chosen), a line of its own under the head, scrolled with the page. */
function Head({ name, figures, keys, avatar, bleed }: { name: ReactNode; figures?: ReactNode; keys?: ReactNode; avatar?: ReactNode; bleed?: boolean }) {
  const nav = useContext(Nav);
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
      {avatar && <span className="grid shrink-0 place-items-center">{avatar}</span>}
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <div className="flex min-w-0 items-center gap-2">
          <span className={cn("min-w-0 flex-1 leading-tight font-semibold break-words", nav.compact ? "text-base" : "text-[18px]")}>{name}</span>
          {keys}
        </div>
        {figures && <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-ink-3 tabular-nums">{figures}</div>}
      </div>
    </div>
  );
}

/** A block of fields in a crisp pure-paper hairline container (no-grey compliant). */
function Block({ title, children }: { title?: string; children: ReactNode }) {
  return (
    <section className="flex flex-col py-2">
      {title && <span className="px-2 pb-1.5 text-[11px] font-medium leading-4 text-ink-3">{title}</span>}
      <div className="settings-group flex flex-col px-1 py-0.5">{children}</div>
    </section>
  );
}

// --- the rows' details ---

/** 你: one's own login as a member's detail draws it (its face and name changed there, its
 *  devices, passkeys, authenticator, GitHub; a guest's, its computers and 添加电脑 too); none
 *  known yet, its face and name. */
function MeDetail({ own, computers, add }: { own?: Login; computers: App[]; add: boolean }) {
  const got = useMe().data;
  const me = got ?? NO_ME;
  return (
    <div className="flex flex-col">
      {own ? <LoginDetail key={own.id} l={own} computers={computers} add={add} /> : <Head name={me.name} />}
      {/* Keep SignOut out of the bottom-right foot danger zone so rapid clicks never hit it by accident. */}
      {got && (!got.local || !!got.login) && (
        <div className="flex justify-start pt-4">
          <SignOut local={got.local} />
        </div>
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


/** 添加电脑: a line opening its page (pairing is always open, kumo 2026-12-02), its join code asked
 *  for as it is pointed at. */
function AddComputerRow({ id }: { id: string }) {
  const nav = useContext(Nav);
  const codeAhead = useAhead(joinCodeAhead, []);
  return <AddItemRow id={id} label={t("manage.addComputer")} onClick={() => nav.open(NEW_COMPUTER)} extra={codeAhead} />;
}

/** 添加电脑's page: options and all OS connect commands on one page. */
function AddComputerPage() {
  return (
    <div className="flex flex-col">
      <Head name={t("manage.addComputer")} />
      <AddComputer />
    </div>
  );
}

/** 凭据 (docs/api.md "身份": this machine's own way in alone): what waits on top, then each, a
 *  line making a new one. */
function SecretsList() {
  const [adding, setAdding] = useState(false);
  return (
    <div className="flex flex-col">
      <Head name={t("manage.secrets")} />
      <div className="flex flex-col gap-2 py-2">
        <SecretsPane adding={adding} done={() => setAdding(false)} />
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

/** Bot: the Satori apps, each opening its page, then the line making one (kumo, 2026-12-02: a Bot
 *  connecting by Satori, its TOKEN filled in there). */
function AppsList({ apps, appLogins }: { apps: App[]; appLogins: (id: string) => Login[] }) {
  const bash = useMe().data?.bash;
  const nav = useContext(Nav);
  return (
    <div className="flex flex-col">
      <Head name={t("settings.apps")} />
      <Block>
        {apps.map((a) => {
          const n = appLogins(a.id).length;
          return <ItemRow key={a.id} id={`p:${a.id}`} face={<Avatar src={a.avatar} name={a.name} size={FACE} />} name={<span className="truncate">{a.name}</span>} line={n > 1 ? t("apps.loginCount", { n }) : <Seen online={a.online} at={a.lastSeenAt || a.createdAt || 0} />} onClick={() => nav.open(`p:${a.id}`)} />;
        })}
        {bash && <AddItemRow id="app-new" label={t("manage.new")} onClick={() => nav.open(NEW_APP)} />}
      </Block>
    </div>
  );
}

/** 成员: the web logins and the invites not used yet, each opening its page, then 邀请 (where there
 *  is a public address). */
function MembersList({ logins, invites, invite }: { logins: Login[]; invites: PendingInvite[]; invite: boolean }) {
  const nav = useContext(Nav);
  const me = useMe().data;
  return (
    <div className="flex flex-col">
      <Head name={t("manage.members")} />
      <Block>
        {logins.map((l) => (
          <ItemRow
            key={l.id}
            id={`l:${l.id}`}
            face={<Avatar src={l.avatar} name={l.name} size={FACE} pattern={personPattern(`${l.app}/${l.id}`)} />}
            name={<span className="truncate">{l.name}</span>}
            line={
              <>
                <Seen online={l.online} at={l.lastSeenAt || l.createdAt || 0} />
                {l.master ? <span>{t("access.owner")}</span> : l.admin ? <span>{t("access.admin")}</span> : !l.bash && <span>{t("guest.tag")}</span>}
                {!l.approvedAt && <span>{t("apps.pending")}</span>}
              </>
            }
            onClick={() => nav.open(`l:${l.id}`)}
          />
        ))}
        {invites.map((i) => (
          <ItemRow key={i.id} id={`i:${i.id}`} face={<Pending size={FACE} />} name={<span className="truncate text-ink-3">{i.setup ? t("term.setup") : i.name || t("manage.unusedInvite")}</span>} line={i.expiresAt ? t("term.until", { time: clock(i.expiresAt) }) : ""} onClick={() => nav.open(`i:${i.id}`)} />
        ))}
        {invite && <AddItemRow id="invite-new" label={t("manage.invite")} onClick={() => nav.open(NEW_INVITE)} />}
      </Block>
      {me?.admin && (
        <Block>
          <MachineRoster machine="host" />
        </Block>
      )}
    </div>
  );
}

/** This computer as a computer of other Iridiums (kumo, 2026-12-04): each it is joined to, how
 *  its join stands, and its removal. It is joined by that Iridium's own line (添加电脑 there),
 *  run here: no adding on this page. None joined: no block. The list comes with the apps; while
 *  one is not connected yet (its code to be allowed there), it is read again every few seconds. */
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
function Name({ id, name, fixed, self }: { id: string; name: string; fixed?: boolean; self?: boolean }) {
  const [renaming, setRenaming] = useState(false);
  if (renaming) return <Rename id={id} name={name} self={self} done={() => setRenaming(false)} />;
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
  const [grant, setGrant] = useState<MachineGrant>(() => ({ bash: !!me?.bash }));
  const [busy, setBusy] = useState(false);
  const ok = !!grant.admin || !!grant.bash || !!grant.guilds?.length || (!me?.bash && !me?.guilds?.length);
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

/** add: one's own, 添加电脑 at the foot of its computers. */
export function LoginDetail({ l, computers = [], add }: { l: Login; computers?: App[]; add?: boolean }) {
  const qc = useQueryClient();
  const me = useMe().data;
  // Not a guest: anyone's, all of it. A guest sees its own alone (ManagePage): no 访客模式 to
  // change, nothing removed, its name and face its profile's (PUT me/profile).
  const full = managesApps(me);
  const bindings = useQuery(githubQ).data?.bindings ?? [];
  const member = `${l.app}/${l.id}`;
  const gh = bindings.find((b) => b.member === member);
  // 添加电脑's line has a join code in it: asked for ahead of that page.
  const [open, setOpen] = useState<"" | "passkeys" | "github" | "devices" | "auth">("");
  const flip = (x: "passkeys" | "github" | "devices" | "auth") => () => setOpen((o) => (o === x ? "" : x));
  const is = (x: "passkeys" | "github" | "devices" | "auth") => open === x;
  useQuery({ ...passkeysQ(l.id), enabled: !!me?.public }); // asked ahead: it unfolds whole
  useQuery({ ...devicesQ(l.id), enabled: !!me?.public || !!me?.local });
  const mine = l.id === me?.login;
  const face = useFacePick((b) => api.profile({ avatar: b }, full ? l.id : undefined).then(() => Promise.all([qc.invalidateQueries({ queryKey: ["apps"] }), mine && qc.invalidateQueries({ queryKey: ["me"] })])));
  const editable = full && !mine && !l.master && (!l.admin || me?.master);
  const designate = async () => {
    try {
      await api.setMaster("host", `${l.app}/${l.id}`);
      await Promise.all(["apps", "me"].map((key) => qc.invalidateQueries({ queryKey: [key] })));
    } catch (error) {
      toast(t("err.action"), { error: true, description: errText(error) });
    }
  };
  return (
    <div className="flex flex-1 flex-col">
      <Head
        avatar={
          mine ? (
            // One's own: on its corner the device this page runs on, its messages' badge (profile.tsx).
            <span className="relative grid">
              <AvatarKey label={t("term.avatar")} onClick={face.open} src={l.avatar} name={l.name} size={40} pattern={personPattern(me?.id) ?? personPattern(member)} />
              <DeviceKey />
            </span>
          ) : (
            <AvatarKey label={t("term.avatar")} onClick={face.open} src={l.avatar} name={l.name} size={40} pattern={personPattern(member)} />
          )
        }
        name={<Name id={l.id} name={l.name} fixed={!full && !mine} self={mine && !full} />}
        figures={
          <>
            {!l.approvedAt && <span>{t("apps.pending")}</span>}
            <span className="flex items-center gap-1.5"><Seen online={l.online} at={l.lastSeenAt || l.createdAt || 0} /></span>
          </>
        }
      />
      {face.crop}
      {face.input}
      {(editable || (me?.local && !l.master)) && (
        <Block>
          {me?.local && !l.master && (
            <Field label={t("access.master")}>
              <SureKey label={t("access.master")} sure={t("access.confirm")} run={() => void designate()} className="size-9">
                <Crown size={17} />
              </SureKey>
            </Field>
          )}
          {editable && <LoginAccess login={l} />}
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
        {(mine || (me?.bash && gh)) && (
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
      {/* Its computers (kumo, 2026-12-02), each opening its detail; one's own ends in 添加电脑. */}
      {(computers.length > 0 || add) && (
        <Block title={t("manage.computers")}>
          <ComputerRows computers={computers} />
          {add && <AddComputerRow id={`computer-add:${l.id}`} />}
        </Block>
      )}
      {/* Its removal at its foot, never one's own (kumo, 2026-12-03: a trash key by the name was
          odd, and offered for oneself). */}
      {editable && <SureFoot label={t("apps.removeLogin")} sure={t("term.revokeSure")} run={() => void revoke(qc, l.id, l.name)} />}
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

/** 新建 of Link: a Link to another Iridium: its address, and the kinds of agent of this one
 *  offered there (none: linked all the same, kumo, 2026-12-05). It pairs there by a code, no
 *  TOKEN copied; who allows it there picks what that Iridium offers here in turn, and both are
 *  linked. done: the row made ("k:…"). */
function NewLinkPage({ done }: { done: (row?: string) => void }) {
  return (
    <div className="flex flex-col">
      <Head name={t("link.add")} />
      <NewLink done={done} />
    </div>
  );
}

function NewLink({ done }: { done: (row?: string) => void }) {
  const qc = useQueryClient();
  const [url, setUrl] = useState("");
  const [busy, setBusy] = useState(false);
  const { chosen, rows: offerRows } = useOffers();
  const [mode, setMode] = useState<"one" | "two">("one");
  const [all, setAll] = useState(false);
  const [groups, setGroups] = useState<number[]>([]);
  const ready = !!hostOf(url);
  const make = async () => {
    if (!ready) return;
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
        <Field label={t("link.mode")}>
          <Pills
            label={t("link.mode")}
            value={mode}
            onChange={setMode}
            options={[
              { value: "one", label: t("link.oneWay") },
              { value: "two", label: t("link.twoWay") },
            ]}
          />
        </Field>
        <p className="m-0 px-2 pb-1.5 text-xs leading-5 text-ink-3">
          {t(mode === "two" ? "link.twoWayDesc" : "link.oneWayDesc")}
        </p>
      </Block>
      <Block title={t("manage.shared")}>
        <div className="px-2 pt-1 text-xs text-ink-3">{t("manage.agents")}</div>
        <div className="px-2">{offerRows}</div>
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

/** Single-page Link view for a peer node: top block configures what this Iridium shares with the
 *  peer (including direct provider-side link:<id> roster), bottom block summarizes what the peer
 *  shares with this Iridium as read-only plus sync-update toggle. */
export function LinkDetail({ l, peer, peerLogins = [] }: { l?: ServerLink; peer?: App; peerLogins?: Login[] }) {
  const me = useMe().data;
  const bash = me?.bash;
  const qc = useQueryClient();
  const logins = useApps().data?.logins ?? [];
  const source = useUpdate().data?.source;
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
  const { rows: offerRows } = useOffers(scope, l ? (offered) => patch({ offered }) : undefined);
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
      />
      {face.crop}
      {face.input}

      {(l || (peer && bash && !!source)) && (
        <Block title={t("link.connection")}>
          {l && (
            <Field label={t("manage.endpoint")}>
              {l.url ? <span className="min-w-0 truncate select-all">{l.url}</span> : <span className="text-ink-3">{t("link.dialsIn")}</span>}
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
          {l && (
            <Unfold open={ended}>
              <Field label={t("manage.pairing")}>
                <LinkState l={l} peer={peer} />
                <IconKey label={t("public.retry")} onClick={again} className="size-8">
                  <RefreshCw size={15} />
                </IconKey>
              </Field>
              {nameConflict && (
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

      {l && scope && !l.pairing && (
        <>
          <Block title={t("link.sharingTo", { name: peerName })}>
            <Field label={t("machines.on")}>
              <Switch label={t("machines.on")} on={scope.on} onChange={(on) => patch({ on })} />
            </Field>
            <Unfold open={scope.on}>
              <div className="px-2 pt-1 text-xs text-ink-3">{t("manage.agents")}</div>
              <div className="px-2">{offerRows}</div>
              <LinkGroupPicker
                all={!!scope.all}
                picked={scope.groups ?? []}
                onChange={(next) => patch({ all: next.all, groups: next.groups })}
              />
            </Unfold>
          </Block>
          {scope.on && (
            <Block title={t("link.whoUses")}>
              <LinkRoster link={scope} peerName={peerName} candidates={peerLogins} headless />
            </Block>
          )}
        </>
      )}

      {peer && received && (
        <>
          <Block title={t("link.sharedFrom", { name: peer.name })}>
            <div className="px-2 pt-1 text-xs text-ink-3">{t("manage.agents")}</div>
            <div className="px-2">
              <AgentOfferRows agents={(received.offered ?? []) as Agent[]} />
            </div>
            <Field label={t("link.groups")}>
              {received.all ? (
                <span>{t("link.groupsAll")}</span>
              ) : received.folders?.length ? (
                <span className="truncate">{received.folders.map((g) => g.name).join(" · ")}</span>
              ) : (
                <span className="text-ink-3">{t("link.groupsNone")}</span>
              )}
            </Field>
          </Block>
          <Block title={t("link.localUsers")}>
            {received.users.length > 0 ? (
              received.users.map((r) => (
                <Field key={r.who} label={localLabel(r.who)}>
                  <span className="truncate text-ink-3">{linkGrantSummary(r)}</span>
                </Field>
              ))
            ) : (
              <div className="px-2 py-2 text-sm text-ink-3">{t("manage.none")}</div>
            )}
          </Block>
        </>
      )}

      {l ? (
        <SureFoot label={t("apps.delete")} sure={t("term.revokeSure")} run={removeOutgoing} />
      ) : (
        peer && me?.admin && <SureFoot label={t("apps.delete")} sure={t("term.revokeSure")} run={() => void revoke(qc, peer.id, peer.name)} />
      )}
    </div>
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
  return (
    <div className="flex flex-1 flex-col">
      <Head
        avatar={me?.admin ? <AvatarKey label={t("term.avatar")} onClick={face.open} src={a.avatar} name={a.name} size={40} /> : <Avatar src={a.avatar} name={a.name} size={40} />}
        name={<Name id={a.id} name={a.name} fixed={!me?.admin} />}
        figures={a.type === "iridium" ? undefined : <PeerSeen a={a} />}
      />
      {face.crop}
      {face.input}
      {me?.bash && <AppToken a={a} />}
      {/* One login: the app is one bot, its face and name the head's (kumo, 2026-12-02). Several
          (an app that brought them): each a row, its face changed by pressing it, removed by its
          trash key. */}
      {me?.admin && logins.length > 1 && (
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
  const face = useFacePick((b) => api.loginFace(a.id, l.id, b).then(() => qc.invalidateQueries({ queryKey: ["apps"] })));
  return (
    <>
      <ItemRow
        id={`${a.id}/${l.id}`}
        face={<AvatarKey label={t("term.avatar")} onClick={face.open} src={l.avatar} name={l.name} size={FACE} pattern={personPattern(loginID(l, [a]))} />}
        name={<span className="truncate">{l.name}</span>}
        line={<Seen online={l.online} at={l.lastSeenAt || l.createdAt || 0} />}
        end={
          // A linked Iridium's logins go with its link (kumo, 2026-12-08): none removed alone.
          a.type !== "iridium" && (
            <SureKey label={t("apps.removeLogin")} sure={t("term.revokeSure")} run={() => void revoke(qc, `${a.id}/${l.id}`, l.name)} className="size-8">
              <Trash2 size={15} />
            </SureKey>
          )
        }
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
      onClick={() => nav.open(`c:${a.id}`)}
    />
  );
}

function ComputerFace({ a, size }: { a: App; size: number }) {
  return a.host ? <ServerFace size={size} /> : <Avatar src={a.avatar} name={a.name} size={size} />;
}

export function ComputerDetail({ a }: { a: App }) {
  const qc = useQueryClient();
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
            <AvatarKey label={t("term.avatar")} onClick={face.open} src={a.avatar} name={a.name} size={40} />
          ) : (
            <Avatar src={a.avatar} name={a.name} size={40} />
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
      {a.host && (
        <Block>
          {me?.admin && <MachineRoster machine="host" />}
          <JoinedRows list={joined ?? []} />
        </Block>
      )}
      {may && (
        <SureFoot label={t("apps.deleteComputer")} sure={t("term.revokeSure")} run={() => void revoke(qc, a.id, a.name)} />
      )}
    </div>
  );
}

// --- Agent ---


