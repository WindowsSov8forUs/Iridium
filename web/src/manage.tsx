// 设置 (kumo, 2026-12-07: the settings and 管理 one window; 2026-12-08: Apple's Settings' order and
// levels, our own parts): one window over the page, drawn as the usage is (usage.tsx). A list of
// lines (our sidebar's rows, line icons in ink): oneself (face, name, class) first; 外观, 缓存,
// 安装为应用; for one who manages, Iridium, 请求 while one waits, 电脑, 凭据; then 成员, Bot,
// Link. A line opens its page, titled, its back key at the left of its head; what a page lists
// opens a page of its own (成员 › a login, Bot › an app, Link › another Iridium, 电脑 › one), its
// forms too. Wide (macOS): the list a sidebar at the left, the page at the right; narrow (iOS):
// the list alone, a page pushed over it. A guest's: oneself, 外观, 缓存, 安装为应用. No agent's
// settings, no roles, no quota (kumo, 2026-12-08). Changed is saved at once.
import { Dialog } from "@base-ui/react/dialog";
import { useQueryClient } from "@tanstack/react-query";
import { Bot, ChevronLeft, Cpu, HardDrive, IdCard, Inbox, KeyRound, Link2, Monitor, MonitorDown, Network, Palette, PencilLine, Plus, RefreshCw, Server, Share2, SquarePlus, Trash2, Users, type LucideIcon } from "lucide-react";
import { createContext, useContext, useEffect, useLayoutEffect, useState, type ReactNode } from "react";
import { useWindowBack } from "./file-window";
import { install, useInstall } from "./install";
import { api } from "./api/client";
import type { Agent, App, Computer, ExecAgent, Joined, Login, Need, PendingInvite, ServerLink } from "./api/types.gen";
import { AddComputer, ComputerFolders, joinCodeAhead, clock, ofWeb, PasskeyList, passkeysQ, Rename, usePasskeys, revoke, setComputerUsers, setOwner, systems, useFacePick, useGrant } from "./apps";
import { MainKey, SecondKey } from "./card";
import { ConfirmCard } from "./confirms";
import { useLinkName, useOffers } from "./offers";
import { SecretsPane } from "./credentials";
import { isSeat } from "./chat/channel/setup";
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
import { PublicLine, usePublic } from "./publicaccess";
import { Field, SureFoot, Unfold } from "./rows";
import { ahead, useAhead } from "./prefetch";
import { back as stepBack, type SettingsTab } from "./route";
import { rolesBoardAhead, useRoles } from "./roles";
import { openRoles } from "./rolesopen";
import { RolesPreview } from "./roleboard";
import { secretNow, showSecret, useSecret } from "./secrets";
import { SecretHere } from "./secret";
import { useConfirms } from "./store";
import { errText, nameError, toast } from "./toast";
import { agentName, AGENTS, ago, Avatar, AvatarKey, cn, CopyKey, FaceChangeOver, fine, IconKey, Logo, PeerFace, ServerFace, SureKey, Switch, Tip } from "./ui";
import { useQuery } from "./api/query";
import { FolderPicker, GrantPicker, GroupPicker, GuestField, GuestLines, NOTHING, sendable, useGuest, type Given } from "./guest";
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

/** Where a secret made here (an invite's link) shows. */
const HERE = "manage";

/** The pages of the list (kumo, 2026-12-08: Apple's Settings' order and levels, our own parts):
 *  you; 外观, 缓存, 安装为应用 (kumo, 2026-12-08: nothing described as "this browser"); for one who manages, Iridium, 请求, 电脑, 凭据; then 成员, Bot, Link.
 *  What a page lists, opened, is a page of its own: "l:" a login, "i:" an invite, "p:" an app,
 *  "k:" a Link out to another Iridium, "c:" a computer, or a form making one (NEW_*). */
type Top = "me" | "looks" | "cache" | "ir" | "roles" | "agents" | "requests" | "computers" | "secrets" | "members" | "apps" | "links";
const NEW_INVITE = "new:invite";
const NEW_COMPUTER = "new:computer";
const NEW_APP = "new:app";
const NEW_LINK = "new:link";
/** Two halves from this width of the window on: the list a sidebar at the left, the page chosen at
 *  the right (macOS); narrower, the list alone, a page pushed over it (iOS). */
const WIDE = 640;

function useWide() {
  const [el, setEl] = useState<HTMLDivElement | null>(null);
  const [wide, setWide] = useState(false);
  useLayoutEffect(() => {
    if (!el) return;
    setWide(el.clientWidth >= WIDE);
    const ro = new ResizeObserver(() => setWide(el.clientWidth >= WIDE));
    ro.observe(el);
    return () => ro.disconnect();
  }, [el]);
  return [setEl, wide] as const;
}

/** How a page opens another (a list's item, a form) and goes back: its back key in its head (Head);
 *  none on a page the sidebar shows at its first level. */
const Nav = createContext<{ open: (x: string) => void; back?: () => void }>({ open: () => {} });

/** tab: the page the route asks for (none: the list; on a wide window, 你). */
export function SettingsWindow({ tab, theme, setTheme }: { tab?: SettingsTab; theme: ThemePref; setTheme: (v: ThemePref) => void }) {
  useLang();
  const [root, wide] = useWide();
  const q = useApps();
  const data = q.data;
  const me = useMe().data;
  const manages = managesApps(me);
  const needs = useConfirms();
  const update = useUpdate().data;
  const all = useComputers();
  // A guest's: its own (kumo, 2026-12-02: a guest has computers of its own too) and those shared
  // with it.
  const computers = manages ? all : all.filter((a) => !a.host && !!me?.login && (a.owner?.id === me.login || !!a.users?.includes(me.login)));
  const ownedBy = (id: string) => computers.filter((a) => !a.host && a.owner?.id === id);
  const unowned = computers.filter((a) => !a.host && !a.owner);
  // One's own login (你); the others' are among the members, one who manages.
  const own = (data?.logins ?? []).find((l) => ofWeb(l) && l.id === me?.login);
  const logins = manages ? (data?.logins ?? []).filter(ofWeb) : [];
  // The Links out to other Iridiums (docs/link.md): each a row of its own; the other Iridium as
  // an app here is that row, not one more.
  const links = manages ? (data?.links ?? []) : [];
  const others = manages ? (data?.apps ?? []).filter((a) => !isComputer(a) && !a.web && !a.host && !links.some((l) => l.app === a.id)) : [];
  // Link is the Iridiums alone, Bot the Satori apps (kumo, 2026-12-05: not one group of both). An
  // Iridium that is an app here with no Link of this one's (it linked here before there were
  // Links both ways, or the Link was taken away) is among the Links.
  const peers = others.filter((a) => a.type === "iridium");
  const apps = others.filter((a) => a.type !== "iridium");
  const invites = manages ? (data?.invites ?? []) : [];
  const appLogins = (id: string) => (data?.logins ?? []).filter((l) => l.app === id);
  // The credentials: this machine's own way in alone (docs/api.md "身份": GET secrets).
  const local = manages && !!me?.local;
  const secrets = useQuery({ ...secretsQ, enabled: local }).data?.secrets;
  const roles = useRoles();
  // Every kind the agents list has, installed or not (the Agent page).
  const kinds = useAgents().data ?? [];
  // A link the last request answered here gave (an invite's): 请求 stays, its page showing it, till
  // the page is left (kumo, 2026-12-08); leaving lets the link go.
  const held = useSecret()?.at === NEED_HERE;
  const tops: Top[] = ["me", "looks", "cache", ...(manages ? ([...["ir", "roles", "computers", "agents"], ...(needs.length || held ? ["requests"] : []), ...(local ? ["secrets"] : []), "members", "apps", "links"] as Top[]) : [])];
  // The page a route's tab stands for (the agents and the roles are not here, kumo 2026-12-08: the
  // list); one not there, the list.
  const pathOf = (x?: SettingsTab): string[] => {
    const top = x ?? "";
    return top && tops.includes(top as Top) ? [top] : [];
  };
  // path: the page the list's line opened, then what was opened from it; none chosen by hand yet,
  // what the route asks for (a wide window, 你 at least).
  const [path, setPath] = useState<string[] | null>(null);
  const [was, setWas] = useState(tab);
  if (tab !== was) (setWas(tab), setPath(null));
  const asked = path ?? pathOf(tab);
  // Nothing asked for: the list's first line's page (oneself's), on a phone too (kumo, 2026-12-08:
  // the list a rail beside the page, nothing pushed over it).
  const at = asked.length ? asked : ["me"];
  const cur = at[at.length - 1] ?? "";
  const lit = at[0] ?? "";
  const [k, id] = /^[a-z]:/.test(cur) ? [cur.slice(0, 1), cur.slice(2)] : [cur, ""];
  const login = k === "l" ? logins.find((l) => l.id === id) : undefined;
  const invite = k === "i" ? invites.find((i) => i.id === id) : undefined;
  const app = k === "p" ? others.find((a) => a.id === id) : undefined;
  const link = k === "k" ? links.find((l) => l.id === id) : undefined;
  const computer = k === "c" ? computers.find((a) => a.id === id) : undefined;
  // One removed (here or elsewhere): back to the page it was opened from; a page gone (the last
  // request answered), back to the list.
  if (path?.length && id && data && !login && !invite && !app && !link && !computer) setPath(path.slice(0, -1));
  else if (path?.length && me && !tops.includes(path[0] as Top)) setPath([]);
  // Which way a page slides in: back, as the way back was taken.
  const [back, setBack] = useState(false);
  const pick = (x: Top) => (setBack(false), setPath([x]));
  const open = (x: string) => (setBack(false), setPath([...at, x]));
  const made = (x?: string) => (setBack(false), setPath(x ? [...at.slice(0, -1), x] : at.slice(0, -1)));
  const goBack = () => (setBack(true), setPath(at.slice(0, -1)));
  const n = (v: number) => (v ? String(v) : "");

  // A line of the list: our sidebar's row, its line icon, its name; at the right a quiet value and,
  // in the phone's layout, a chevron. Pointed at, its page's data asked for (more).
  const row = (x: Top, icon: ReactNode, label: string, value?: ReactNode, more?: () => void, mark?: boolean) =>
    !wide ? (
      <RailKey key={x} label={label} icon={icon} on={lit === x} onClick={() => pick(x)} extra={more ? ahead(more) : undefined} mark={mark} />
    ) : (
    <ListRow
      key={x}
      depth={0}
      bare
      flip={`settings:${x}`}
      icon={icon}
      label={<span className="min-w-0 truncate">{label}</span>}
      end={value && <span className="flex shrink-0 items-center gap-1.5 pr-1 text-xs text-ink-3 tabular-nums">{value}</span>}
      selected={lit === x}
      onClick={() => pick(x)}
      extra={more ? ahead(more) : undefined}
    />
  );
  // Each line's icon in its own soft colour, the same in the list and on the rail (kumo,
  // 2026-12-08: still our line icons, no tiles).
  const icon = (I: LucideIcon, x: Exclude<Top, "me">) => <I size={16} className="shrink-0" style={{ color: TONES[x] }} />;
  // Oneself first, then, for one who manages, Iridium, 角色, 电脑, Agent (kumo, 2026-12-08), then
  // the rest.
  const list = (
    <div className="flex flex-col pb-4">
      <Group first>
        {/* Oneself: face and name alone, no class written (kumo, 2026-12-08); on the rail its face, its
            name under it. */}
        {!wide ? (
          <RailKey bare label={me?.name ?? ""} tip={me?.name ?? ""} icon={<Avatar src={me?.avatar} name={me?.name ?? ""} size={32} pattern={me?.id} />} on={lit === "me"} onClick={() => pick("me")} />
        ) : (
        <ListRow
          depth={0}
          bare
          flip="settings:me"
          face
          icon={<Avatar src={me?.avatar} name={me?.name ?? ""} size={FACE} pattern={me?.id} />}
          label={<span className="min-w-0 truncate">{me?.name}</span>}
          selected={lit === "me"}
          onClick={() => pick("me")}
        />
        )}
      </Group>
      {manages && (
        <Group>
          {row("ir", icon(Server, "ir"), "Iridium", update?.available ? <span className="size-1.5 rounded-full bg-err" aria-label={t("settings.updateReady")} /> : undefined, undefined, !!update?.available)}
          {row("roles", icon(IdCard, "roles"), t("role.title"), n(roles.length), rolesBoardAhead)}
          {row("computers", icon(Monitor, "computers"), t("manage.computers"), n(computers.length), joinCodeAhead)}
          {row("agents", icon(Cpu, "agents"), "Agent", n(kinds.filter((x) => !x.missing).length))}
        </Group>
      )}
      <Group>
        {row("looks", icon(Palette, "looks"), t("settings.looks"))}
        {row("cache", icon(HardDrive, "cache"), t("cache.title"), <CacheTotal />, cacheAhead)}
        <InstallRow rail={!wide} />
      </Group>
      {manages && (needs.length > 0 || held || local) && (
        <Group>
          {/* While something waits on a person: its count on the red the me key's dot is (kumo, 2026-11-27). */}
          {(needs.length > 0 || held) && row("requests", icon(Inbox, "requests"), t("manage.requests"), needs.length > 0 && <span className="grid h-4.5 min-w-4.5 place-items-center rounded-full bg-need px-1 text-[11px] font-medium text-on-ink">{needs.length}</span>, undefined, needs.length > 0)}
          {local && row("secrets", icon(KeyRound, "secrets"), t("manage.secrets"), n(secrets?.length ?? 0))}
        </Group>
      )}
      {manages && (
        <Group>
          {row("members", icon(Users, "members"), t("manage.members"), n(logins.length))}
          {row("apps", icon(Bot, "apps"), t("settings.apps"), n(apps.length))}
          {row("links", icon(Network, "links"), "Link", n(links.length + peers.length))}
        </Group>
      )}
    </div>
  );

  const page =
    cur === "me" ? (
      <MeDetail own={own} computers={own && !manages ? computers : []} add={!!own && !manages} />
    ) : cur === "looks" ? (
      <LooksPage theme={theme} setTheme={setTheme} />
    ) : cur === "cache" ? (
      <CachePage />
    ) : cur === "ir" ? (
      <IrPage />
    ) : cur === "roles" ? (
      <RolesPage />
    ) : cur === "agents" ? (
      <AgentsPage computers={all} />
    ) : cur === "requests" ? (
      <RequestsList needs={needs} />
    ) : cur === "computers" ? (
      <ComputersList computers={computers.filter((a) => a.host || !!a.owner)} unowned={unowned} joined={data?.joined ?? []} />
    ) : cur === "secrets" ? (
      <SecretsList />
    ) : cur === "members" ? (
      <MembersList logins={logins} invites={invites} invite={!!me?.public} />
    ) : cur === "apps" ? (
      <AppsList apps={apps} appLogins={appLogins} />
    ) : cur === "links" ? (
      <LinksList links={links} peers={peers} apps={data?.apps} />
    ) : cur === NEW_APP ? (
      <NewApp done={(x) => made(x || undefined)} />
    ) : cur === NEW_LINK ? (
      <NewLink done={(x) => made(x || undefined)} />
    ) : cur === NEW_INVITE ? (
      <NewInvite done={(x) => made(x ? `i:${x}` : undefined)} />
    ) : cur === NEW_COMPUTER ? (
      <AddComputerPage />
    ) : login ? (
      <LoginDetail key={login.id} l={login} computers={ownedBy(login.id)} add={login.id === me?.login} />
    ) : invite ? (
      <InviteDetail key={invite.id} i={invite} gone={() => made()} />
    ) : app ? (
      <AppDetail key={app.id} a={app} logins={appLogins(app.id)} />
    ) : link ? (
      <LinkDetail key={link.id} l={link} peer={peerOf(link, data?.apps)} theirs={link.app ? appLogins(link.app).filter((x) => !isSeat(x.id) && (peerOf(link, data?.apps)?.shares?.includes(x.id) ?? true)) : []} />
    ) : computer ? (
      <ComputerDetail key={computer.id} a={computer} />
    ) : null;

  // 请求's page left (another page, the window shut): the link it held goes, and 请求 with it.
  useEffect(() => void (cur !== "requests" && secretNow()?.at === NEED_HERE && showSecret(null)), [cur]);
  useEffect(() => () => void (secretNow()?.at === NEED_HERE && showSecret(null)), []);
  // A press beside the window shuts it too; in the phone's layout the blank over the window is a
  // way back while a page is pushed (file-window.tsx).
  useWindowBack(at.length > 1 ? goBack : undefined);
  // The back key in a page's head: below the list's level alone.
  const nav = { open, back: at.length > 1 ? goBack : undefined };
  const pane = (
    <div key={at.join(" ")} className={cn("flex min-h-0 flex-1 flex-col", (at.length > 1 || back) && "g-slide")} data-dir={back ? "back" : undefined}>
      <Nav.Provider value={nav}>
        <div className="no-bar flex min-h-0 flex-1 flex-col overflow-y-auto px-4 pb-6">
          <div className="mx-auto flex w-full max-w-150 flex-1 flex-col">{page}</div>
        </div>
      </Nav.Provider>
    </div>
  );
  return (
    <div ref={root} className="settings-scope relative flex min-h-0 flex-1 flex-col">
      {/* No title at its top left (kumo, 2026-11-27); no close key and no row of keys over it
          (kumo, 2026-12-06: a press beside it shuts it). One size up (styles.css .settings-scope). */}
      <Dialog.Title className="sr-only">{t("nav.me")}</Dialog.Title>
      {/* The list at the left, the page at the right (macOS); a narrow window's list a rail, each
          key an icon over its name (kumo, 2026-12-08). */}
      <div className={cn("grid min-h-0 flex-1", wide ? "grid-cols-[calc(176px*var(--s))_minmax(0,1fr)]" : "grid-cols-[calc(66px*var(--s))_minmax(0,1fr)]")}>
        <div className={cn("no-bar flex min-h-0 flex-col overflow-y-auto border-r border-rail-edge bg-rail pt-3", wide ? "px-2" : "px-1")}>{list}</div>
        {pane}
      </div>
    </div>
  );
}

/** The lines' icons' colours: calm, apart from each other, as readable on paper as on the dark
 *  theme's (OKLCH at a middle lightness, little chroma; Iridium's a greyed slate-blue). */
const tone = (h: number, c = 0.12) => `oklch(0.66 ${c} ${h})`;
const TONES: Record<Exclude<Top, "me">, string> = {
  ir: tone(255, 0.06),
  roles: tone(10),
  computers: tone(230),
  agents: tone(295),
  looks: tone(75),
  cache: tone(190),
  requests: tone(35, 0.15),
  secrets: tone(115, 0.09),
  members: tone(150),
  apps: tone(275),
  links: tone(210),
};

/** A line of the list as a narrow window's rail draws it: its icon (oneself's face) over its name,
 *  centred (kumo, 2026-12-08; bare: oneself's face alone, no name under it, kumo, 2026-12-08), a long name on two short lines a step smaller, a person's on one,
 *  cut with an ellipsis; tip: more than the name says (the browser's menu), in its tip and for a reader;
 *  chosen, raised as the sidebar's chosen row; mark: a red dot (a request waiting, a newer release). */
function RailKey({ label, tip, icon, on, onClick, extra, mark, bare }: { label: string; tip?: string; icon: ReactNode; on: boolean; onClick?: () => void; extra?: Record<string, unknown>; mark?: boolean; bare?: boolean }) {
  const key = (
    <button type="button" aria-label={tip ?? label} aria-current={on || undefined} onClick={onClick} {...extra} className={cn("g-press my-px flex w-full flex-col items-center gap-1 rounded-md py-1.5", on ? "g-picked" : "hover:g-picked")}>
      <span className="relative grid min-h-5 place-items-center">
        {icon}
        {mark && <span className="absolute -top-0.5 -right-1.5 size-2 rounded-full bg-err shadow-[0_0_0_1.5px_var(--rail)]" aria-hidden />}
      </span>
      {!bare && <span className={cn("w-full text-center leading-[1.2]", label.length > 12 ? "text-[calc(8.5px*var(--s))]" : "text-[calc(9.5px*var(--s))]", on ? "text-ink" : "text-ink-2", tip === label ? "truncate px-1" : "line-clamp-2 text-balance break-words")}>{label}</span>}
    </button>
  );
  return tip ? (
    <Tip label={tip} side="right">
      {key}
    </Tip>
  ) : (
    key
  );
}

/** A group of the list's lines: apart from the next by its room alone (no heading, no line);
 *  first: the list's top, no room over it. */
function Group({ first, children }: { first?: boolean; children: ReactNode }) {
  return <section className={cn("flex flex-col", !first && "pt-4")}>{children}</section>;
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
          <Switch on={fun} onChange={setFun} label={t("me.fun")} />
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

/** 角色 (kumo, 2026-12-08): the roles' cards, small, a kind's overlapped as the roles' page lays
 *  them; 管理角色 at the head's right (kumo, 2026-12-08: not at the page's foot, scrolled to) and a
 *  card pressed shut the settings and open the roles' own page (at that role), where they are
 *  made and changed. */
function RolesPage() {
  const to = (id = "") => (stepBack(), openRoles(id));
  return (
    <div className="flex flex-1 flex-col">
      <Head
        name={t("role.title")}
        keys={
          <button type="button" onClick={() => to()} {...ahead(rolesBoardAhead)} className="g-press -mr-2 flex h-8 shrink-0 items-center rounded-md px-2 text-sm text-ink-3 hover:text-ink pointer-coarse:h-10">
            {t("role.manage")}
          </button>
        }
      />
      <RolesPreview open={to} more={ahead(rolesBoardAhead)} />
    </div>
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
      <Head name="Agent" />
      {me?.local && s && (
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
      {me?.local && s && modes.length > 1 && (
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

/** 安装为应用 (install.ts), a line of the list where the page may be installed, doing it at once:
 *  the browser's own prompt; where the browser keeps it in its own menu (iOS, Safari on a Mac),
 *  that menu's name at its right, nothing to press. */
function InstallRow({ rail }: { rail?: boolean }) {
  const how = useInstall();
  if (!how) return null;
  const phone = matchMedia("(pointer: coarse)").matches;
  const label = t(how === "key" ? (phone ? "settings.install" : "settings.installApp") : how === "ios" ? "settings.install" : "settings.installDock");
  const glyph = phone ? <SquarePlus size={16} className="shrink-0 text-ink-2" /> : <MonitorDown size={16} className="shrink-0 text-ink-2" />;
  // On the rail: its key, the browser's menu's name in its tip where it is kept there.
  if (rail) return <RailKey label={label} tip={how === "key" ? undefined : `${label} · ${t(how === "ios" ? "settings.installIos" : "settings.installMac")}`} icon={glyph} on={false} onClick={how === "key" ? () => void install() : undefined} />;
  return (
    <ListRow
      depth={0}
      bare
      flip="settings:install"
      icon={glyph}
      label={<span className="min-w-0 truncate">{label}</span>}
      end={how !== "key" && <span className="shrink-0 pr-1 text-xs text-ink-3">{t(how === "ios" ? "settings.installIos" : "settings.installMac")}</span>}
      onClick={how === "key" ? () => void install() : undefined}
    />
  );
}

/** The Iridium this page talks to: its face (pressed, changed), its version and the update, Beta
 *  更新 (betas offered too), 公网访问 read only (ir public turns it on or off). */
function IrPage() {
  const irFace = useFacePick((b) => api.serverFace(b), t("apps.serverFace"));
  return (
    <div className="flex flex-col">
      <Head
        avatar={
          <Tip label={t("apps.serverFace")}>
            <button type="button" aria-label={t("apps.serverFace")} onClick={irFace.open} className="face-o group g-press grid shrink-0 rounded-full">
              <ServerFace size={40} over={<FaceChangeOver size={40} />} />
            </button>
          </Tip>
        }
        name="Iridium"
      />
      {irFace.crop}
      {irFace.input}
      <Block>
        <div className="flex flex-col px-2">
          <UpdateItem manages shown />
        </div>
        <BetaSwitch />
        <Field label={t("public.title")}>
          <PublicLine />
        </Field>
      </Block>
    </div>
  );
}

/** A row's face here: as tall as its two lines, as a session's in the sidebar. */
const FACE = 36;

function AgentFace({ a, size }: { a: Agent; size: number }) {
  return (
    <span className="grid place-items-center rounded-full g-disc" style={{ width: size, height: size }}>
      <Logo agent={a} size={Math.round(size / 2)} />
    </span>
  );
}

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
function Head({ name, figures, keys, avatar }: { name: ReactNode; figures?: ReactNode; keys?: ReactNode; avatar?: ReactNode }) {
  const nav = useContext(Nav);
  return (
    <>
      <div className="page-head sticky top-0 z-10 -mx-4 flex min-h-17 items-center gap-3 px-4 pt-1 pb-3">
        {nav.back && (
          <IconKey label={t("nav.back")} onClick={nav.back} className="-ml-1.5 size-8 shrink-0">
            <ChevronLeft size={17} />
          </IconKey>
        )}
        <span className="min-w-0 flex-1 truncate text-[length:calc(24px*var(--s))] leading-tight font-semibold">{name}</span>
        {figures && <span className="flex shrink-0 items-center gap-3 text-xs text-ink-3 tabular-nums">{figures}</span>}
        {keys}
      </div>
      {avatar && (
        <div className="flex min-h-14 items-center gap-3 px-2">
          <span className="min-w-0 flex-1 truncate text-sm">{t("settings.avatar")}</span>
          <span className="grid shrink-0 place-items-center">{avatar}</span>
        </div>
      )}
    </>
  );
}

/** A block of fields: apart from the next by its room alone, no line between (kumo, 2026-12-05). */
function Block({ title, children }: { title?: string; children: ReactNode }) {
  return (
    <section className="flex flex-col py-2">
      {title && <span className="pt-1 text-[length:calc(11px*var(--s))] leading-4 text-ink-4">{title}</span>}
      {children}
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
    <div className="flex flex-1 flex-col">
      {own ? <LoginDetail key={own.id} l={own} computers={computers} add={add} /> : <Head name={me.name} />}
      {/* 退出登录 at its foot, as an account's sign out is (kumo, 2026-12-08). */}
      {got && (!got.local || !!got.login) && (
        <div className="mt-auto flex flex-col pt-6">
          <SignOut local={got.local} row />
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

/** 电脑: Iridium's own and each person's (kumo, 2026-12-02), 添加电脑, the Iridiums this one is a
 *  computer of, and those of nobody (paired before computers were a person's: 归属 and removal in
 *  their detail). Each opens its page. */
function ComputersList({ computers, unowned, joined }: { computers: App[]; unowned: App[]; joined: Joined[] }) {
  return (
    <div className="flex flex-col">
      <Head name={t("manage.computers")} />
      <Block>
        <ComputerRows computers={computers} owners />
        <AddComputerRow id="computer-add" />
      </Block>
      <JoinedRows list={joined} />
      {unowned.length > 0 && (
        <Block title={t("manage.unowned")}>
          <ComputerRows computers={unowned} />
        </Block>
      )}
    </div>
  );
}

/** 添加电脑: a line opening its page (pairing is always open, kumo 2026-12-02), its join code asked
 *  for as it is pointed at. */
function AddComputerRow({ id }: { id: string }) {
  const nav = useContext(Nav);
  const codeAhead = useAhead(joinCodeAhead, []);
  return <AddItemRow id={id} label={t("manage.addComputer")} onClick={() => nav.open(NEW_COMPUTER)} extra={codeAhead} />;
}

/** 添加电脑's page: the system, and the lines to run there. */
function AddComputerPage() {
  return (
    <div className="flex flex-col">
      <Head name={t("manage.addComputer")} />
      <div className="-mx-2">
        <AddComputer />
      </div>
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

/** Link: the other Iridiums linked here, each opening its page, then the line making one. */
function LinksList({ links, peers, apps }: { links: ServerLink[]; peers: App[]; apps?: App[] }) {
  const nav = useContext(Nav);
  return (
    <div className="flex flex-col">
      <Head name="Link" />
      <Block>
        {links.map((l) => (
          <ItemRow key={l.id} id={`k:${l.id}`} face={<PeerFace src={peerOf(l, apps)?.avatar} size={FACE} id={l.app || l.id} name={l.name} />} name={<span className="truncate">{l.name}</span>} line={<LinkState l={l} peer={peerOf(l, apps)} />} onClick={() => nav.open(`k:${l.id}`)} />
        ))}
        {peers.map((a) => (
          <ItemRow key={a.id} id={`p:${a.id}`} face={<PeerFace src={a.avatar} size={FACE} id={a.id} name={a.name} />} name={<span className="truncate">{a.name}</span>} line={<PeerSeen a={a} />} onClick={() => nav.open(`p:${a.id}`)} />
        ))}
        <AddItemRow id="link-new" label={t("manage.new")} onClick={() => nav.open(NEW_LINK)} />
      </Block>
    </div>
  );
}

/** Bot: the Satori apps, each opening its page, then the line making one (kumo, 2026-12-02: a Bot
 *  connecting by Satori, its TOKEN filled in there). */
function AppsList({ apps, appLogins }: { apps: App[]; appLogins: (id: string) => Login[] }) {
  const nav = useContext(Nav);
  return (
    <div className="flex flex-col">
      <Head name={t("settings.apps")} />
      <Block>
        {apps.map((a) => {
          const n = appLogins(a.id).length;
          return <ItemRow key={a.id} id={`p:${a.id}`} face={<Avatar src={a.avatar} name={a.name} size={FACE} />} name={<span className="truncate">{a.name}</span>} line={n > 1 ? t("apps.loginCount", { n }) : <Seen online={a.online} at={a.lastSeenAt || a.createdAt || 0} />} onClick={() => nav.open(`p:${a.id}`)} />;
        })}
        <AddItemRow id="app-new" label={t("manage.new")} onClick={() => nav.open(NEW_APP)} />
      </Block>
    </div>
  );
}

/** 成员: the web logins and the invites not used yet, each opening its page, then 邀请 (where there
 *  is a public address). */
function MembersList({ logins, invites, invite }: { logins: Login[]; invites: PendingInvite[]; invite: boolean }) {
  const nav = useContext(Nav);
  return (
    <div className="flex flex-col">
      <Head name={t("manage.members")} />
      <Block>
        {logins.map((l) => (
          <ItemRow key={l.id} id={`l:${l.id}`} face={<Avatar src={l.avatar} name={l.name} size={FACE} />} name={<span className="truncate">{l.name}</span>} line={<><Seen online={l.online} at={l.lastSeenAt || l.createdAt || 0} />{l.guest && <span>{t("guest.tag")}</span>}{!l.approvedAt && <span>{t("apps.pending")}</span>}</>} onClick={() => nav.open(`l:${l.id}`)} />
        ))}
        {invites.map((i) => (
          <ItemRow key={i.id} id={`i:${i.id}`} face={<Pending size={FACE} />} name={<span className="truncate text-ink-3">{i.setup ? t("term.setup") : i.name || t("manage.unusedInvite")}</span>} line={i.expiresAt ? t("term.until", { time: clock(i.expiresAt) }) : ""} onClick={() => nav.open(`i:${i.id}`)} />
        ))}
        {invite && <AddItemRow id="invite-new" label={t("manage.invite")} onClick={() => nav.open(NEW_INVITE)} />}
      </Block>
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
      <span className="truncate">{name}</span>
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

/** A new invite: its name, 访客模式 (off at first, as an invite with none said was before
 *  2026-11-30: kumo's choice to confirm), a guest's folder groups; not made while a guest has none. */
export function NewInvite({ done }: { done: (id?: string) => void }) {
  const qc = useQueryClient();
  const [name, setName] = useState("");
  const [guest, setGuest] = useState(false);
  const [given, setGiven] = useState<Given>(NOTHING);
  const [busy, setBusy] = useState(false);
  const ok = sendable(guest, given);
  const make = async () => {
    if (!ok) return;
    setBusy(true);
    try {
      const inv = await api.invite(name.trim(), guest, given.guilds);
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
        <GuestField on={guest} onChange={setGuest} />
        <Unfold open={guest} bleed>
          <FolderPicker given={given} set={setGiven} />
        </Unfold>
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
  const gh = useQuery(githubQ).data?.bindings.find((b) => b.member === l.id);
  // 添加电脑's line has a join code in it: asked for ahead of that page.
  const [open, setOpen] = useState<"" | "passkeys" | "github" | "devices" | "auth">("");
  const flip = (x: "passkeys" | "github" | "devices" | "auth") => () => setOpen((o) => (o === x ? "" : x));
  const is = (x: "passkeys" | "github" | "devices" | "auth") => open === x;
  useQuery({ ...passkeysQ(l.id), enabled: !!me?.public }); // asked ahead: it unfolds whole
  useQuery({ ...devicesQ(l.id), enabled: !!me?.public || !!me?.local });
  const mine = l.id === me?.login;
  const face = useFacePick((b) => api.profile({ avatar: b }, full ? l.id : undefined).then(() => Promise.all([qc.invalidateQueries({ queryKey: ["apps"] }), mine && qc.invalidateQueries({ queryKey: ["me"] })])));
  // 访客模式, and a guest's folder groups: changed at once, what the server says of it under it.
  // Not one's own (kumo, 2026-12-07: making oneself a guest is never meant).
  const gst = useGuest(l);
  return (
    <div className="flex flex-1 flex-col">
      <Head
        avatar={
          mine ? (
            // One's own: on its corner the device this page runs on, its messages' badge (profile.tsx).
            <span className="relative grid">
              <AvatarKey label={t("term.avatar")} onClick={face.open} src={l.avatar} name={l.name} size={40} pattern={me?.id} />
              <DeviceKey />
            </span>
          ) : (
            <AvatarKey label={t("term.avatar")} onClick={face.open} src={l.avatar} name={l.name} size={40} />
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
      {full && !mine && (
        <Block>
          <GuestField on={gst.now.guest} onChange={(on) => on !== gst.now.guest && void gst.put({ guest: on, ...NOTHING })} />
          <GuestLines note={{ error: gst.note.error }} />
          <Unfold open={gst.now.guest} bleed>
            <FolderPicker given={gst.now} set={(g) => void gst.put({ guest: true, ...g })} />
          </Unfold>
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
        {(gh || mine) && (
          <>
          <Field label="GitHub" onClick={flip("github")} open={is("github")}>
            {gh ? (
              <GitHubWho login={gh.login} avatar={gh.avatar} />
            ) : (
              <span className="text-ink-3">{t("manage.unbound")}</span>
            )}
          </Field>
          <Unfold open={open === "github"}>
            <GitHubFold member={l.id} mine={mine} />
          </Unfold>
          </>
        )}
      </Block>
      {/* Its computers (kumo, 2026-12-02), each opening its detail; one's own ends in 添加电脑. */}
      {(computers.length > 0 || add) && (
        <Block title={t("manage.computers")}>
          <ComputerRows computers={computers} />
          {add && <AddComputerRow id={`computer-add:${l.id}`} />}
        </Block>
      )}
      {/* Its removal at its foot, never one's own (kumo, 2026-12-03: a trash key by the name was
          odd, and offered for oneself). */}
      {full && !mine && (
        <SureFoot label={t("apps.removeLogin")} sure={t("term.revokeSure")} run={() => void revoke(qc, l.id, l.name)} />
      )}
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
function NewLink({ done }: { done: (row?: string) => void }) {
  const qc = useQueryClient();
  const [url, setUrl] = useState("");
  const [busy, setBusy] = useState(false);
  const { chosen, groups, rows: offerRows, picker } = useOffers();
  // What that Iridium is called here; none, its own name once paired.
  const named = useLinkName(t("link.ownName"), FIELD_BOX);
  // What this one asks by there; none, its own name (taken there: changed on its page, 重试).
  const [as, setAs] = useState("");
  const own = useApps().data?.ownName ?? "";
  const ready = !!hostOf(url);
  const make = async () => {
    if (!ready) return;
    setBusy(true);
    try {
      const l = await api.newLink({ url: address(url), offered: chosen, groups, ...(named.name ? { name: named.name } : {}), ...(as.trim() ? { as: as.trim() } : {}) });
      await qc.invalidateQueries({ queryKey: ["apps"] });
      done(`k:${l.id}`);
    } catch (e) {
      if (!named.refused(e)) toast(t("manage.create"), { error: true, description: errText(e) });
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
      <Head name={t("manage.new")} />
      <Block>
        <Field label={t("manage.endpoint")}>
          <input autoFocus={fine()} value={url} onChange={(e) => setUrl(e.target.value)} aria-label={t("manage.endpoint")} placeholder="https://" inputMode="url" autoCapitalize="none" autoCorrect="off" spellCheck={false} className={FIELD_BOX} />
        </Field>
        <Field label={t("term.name")}>{named.input}</Field>
        <div className="px-2">{named.said}</div>
        <Field label={t("link.as")}>
          <AsBox value={as} set={setAs} hint={own} />
        </Field>
      </Block>
      <Block title={t("manage.shared")}>
        <div className="px-2">{offerRows}</div>
        {picker}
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

/** This Iridium's name at the other, typed (none: hint, what it asks by then). */
function AsBox({ value, set, hint }: { value: string; set: (v: string) => void; hint?: string }) {
  return <input value={value} maxLength={12} onChange={(e) => set(e.target.value)} placeholder={hint} aria-label={t("link.as")} autoCapitalize="none" autoCorrect="off" spellCheck={false} className={FIELD_BOX} />;
}

/** An address as typed, with its scheme: https unless it says. */
const address = (v: string) => (/^https?:\/\//i.test(v.trim()) ? v.trim() : `https://${v.trim()}`);
/** The host of an address being typed ("" none yet). */
const hostOf = (v: string) => {
  try {
    return v.trim() ? new URL(address(v)).hostname : "";
  } catch {
    return "";
  }
};
/** The other Iridium of a Link as an app here, once there is one. */
const peerOf = (l: ServerLink, apps?: App[]) => (l.app ? apps?.find((a) => a.id === l.app) : undefined);

/** How a Link stands, in a word: connected, its pairing (the code both sides show while a person
 *  there is to allow it), refused as of another version (its app's old: docs/link.md "版本"), or
 *  cut off. */
function LinkState({ l, peer }: { l: ServerLink; peer?: App }) {
  if (l.pairing === "pending") return <>{t("confirm.pairCode", { code: l.code ?? "" })}</>;
  // Its name refused there, or the other's here another app's: said as it is, never taken over.
  if (l.pairing === "refused" && l.refusal === "name_taken") return <span className="truncate text-err">{t("link.takenThere", { name: l.as ?? "" })}</span>;
  if (l.pairing === "refused" && l.refusal === "bad_name") return <span className="truncate text-err">{t("link.badThere", { name: l.as ?? "" })}</span>;
  if (l.pairing) return <>{t(l.pairing === "denied" ? "github.denied" : l.pairing === "expired" ? "github.expired" : l.pairing === "refused" ? "link.refused" : "top.connecting")}</>;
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

/** A Link out to another Iridium: its address; while it pairs, the code to read to who allows it
 *  there, and once that ended without a TOKEN, 重试; the agents offered there, each as its login
 *  stands there; its removal at the foot (the channels kept here stay). */
export function LinkDetail({ l, peer, theirs }: { l: ServerLink; peer?: App; theirs: Login[] }) {
  const qc = useQueryClient();
  // The name it asks by there, changed before it asks again (taken there, say).
  const [as, setAs] = useState(l.as ?? "");
  const again = () =>
    void api.pairLink(l.id, as.trim() && as.trim() !== l.as ? as.trim() : undefined).then(
      () => qc.invalidateQueries({ queryKey: ["apps"] }),
      (e) => toast(t("public.retry"), { error: true, description: errText(e) }),
    );
  const remove = () =>
    void api.removeLink(l.id).then(
      () => qc.invalidateQueries({ queryKey: ["apps"] }),
      (e) => toast(t("apps.delete"), { error: true, description: errText(e) }),
    );
  const ended = !!l.pairing && l.pairing !== "pending" && l.pairing !== "asking";
  const [shared, setShared] = useState(false);
  // The folder groups shared there (docs/link.md "共享"), changed at once: drawn as picked, put
  // back if refused; changed elsewhere (another page), taken as the list says.
  const said = (l.groups ?? []).join(",");
  const [seen, setSeen] = useState(said);
  const [groups, setGroups] = useState<number[]>(l.groups ?? []);
  if (said !== seen) (setSeen(said), setGroups(l.groups ?? []));
  const putGroups = (gs: number[]) => {
    const before = groups;
    setGroups(gs);
    void api.patchLink(l.id, { groups: gs }).then(
      (v) => (setGroups(v.groups ?? gs), void qc.invalidateQueries({ queryKey: ["apps"] })),
      (e) => (setGroups(before), toast(t("guest.failed"), { error: true, description: errText(e) })),
    );
  };
  const offered = l.offered ?? [];
  // A kind of agent shared by its name, not its login's letters.
  const kinds = new Map<Agent, typeof offered>();
  for (const o of offered) {
    const a = (o.agent || "claude") as Agent;
    kinds.set(a, [...(kinds.get(a) ?? []), o]);
  }
  // The code last shown, drawn still while its line folds away.
  const [code, setCode] = useState(l.code ?? "");
  if (l.code && l.code !== code) setCode(l.code);
  return (
    <div className="flex flex-1 flex-col">
      {/* Its name here is its app's, this side's to choose (docs/link.md "名字"): renamed as any
          app is, once it is one. */}
      <Head
        name={peer ? <Name id={peer.id} name={peer.name} /> : l.name}
        figures={
          <span className="flex items-center gap-1.5">
            <LinkState l={l} peer={peer} />
          </span>
        }
      />
      <Block>
        {/* None: it has no address of its own and dials in (docs/link.md "连接"). */}
        <Field label={t("manage.endpoint")}>
          {l.url ? <span className="min-w-0 truncate select-all">{l.url}</span> : <span className="text-ink-3">{t("link.dialsIn")}</span>}
        </Field>
        {peer?.version && <PeerVersion a={peer} />}
        {peer && <SyncSwitch app={peer.id} />}
        <Unfold open={l.pairing === "pending"}>
          <Field label={t("manage.pairCode")}>
            <span className="font-mono text-2xl font-semibold tracking-[0.3em] text-ink tabular-nums">{code}</span>
          </Field>
        </Unfold>
        <Unfold open={ended}>
          <Field label={t("manage.pairing")}>
            <LinkState l={l} peer={peer} />
            <IconKey label={t("public.retry")} onClick={again} className="size-8">
              <RefreshCw size={15} />
            </IconKey>
          </Field>
          <Field label={t("link.as")}>
            <AsBox value={as} set={setAs} hint={l.as} />
          </Field>
          {l.pairing === "refused" && l.refusal !== "name_taken" && l.refusal !== "bad_name" && l.error && <p className="m-0 px-2 text-xs break-words text-err">{l.error}</p>}
        </Unfold>
      </Block>
      {/* Under its name, what it shares here (kumo, 2026-12-05: a page headed by the other Iridium
          lists what is the other's): its logins as an app here, a kind of agent by its mark. */}
      {theirs.length > 0 && (
        <Block title={t("manage.agents")}>
          {theirs.map((x) => {
            const kind = !x.avatar && AGENTS.includes(x.name as Agent) ? (x.name as Agent) : undefined;
            return <ItemRow key={x.id} id={`${l.id}/their/${x.id}`} face={kind ? <AgentFace a={kind} size={FACE} /> : <Avatar src={x.avatar} name={x.name} size={FACE} />} name={<span className="truncate">{kind ? agentName(kind) : x.name}</span>} line={x.approvedAt ? undefined : t("apps.pending")} />;
          })}
        </Block>
      )}
      {/* What this Iridium shares there, folded away under 共享: the kinds of agent (never a role:
          kumo, 2026-12-06), each as its login stands there; under them the folder groups (none
          at first). */}
      <Block>
        {/* Its own key, after a folder's of the sidebar in this alone (kumo, 2026-12-05): a small
            mark and the word, shut or open by the mark (its dots filled, the word in full ink);
            no chevron, no line under it. */}
        <button type="button" aria-expanded={shared} onClick={() => setShared(!shared)} className="no-ring flex h-8 items-center gap-2 self-start rounded-md px-2 text-sm pointer-coarse:h-10">
          <Share2 size={14} className={cn("transition-colors duration-(--dur-2)", shared ? "fill-current text-ink" : "text-ink-3")} />
          <span className={cn("transition-colors duration-(--dur-2)", shared ? "text-ink" : "text-ink-3")}>{t("manage.shared")}</span>
        </button>
        <Unfold open={shared}>
          {[...kinds].map(([agent, os]) => {
            // One row a kind (docs/node.md: what is offered is kinds of agent): logins of before
            // under other names (a role's, kumo 2026-12-07: Claude twice, Fable with Claude's
            // mark) folded into their kind's. Said only when not yet usable there.
            const pending = os.some((o) => o.state === "pending");
            const other = os.find((o) => o.state && o.state !== "ok" && o.state !== "pending")?.state;
            return <ItemRow key={agent} id={`${l.id}/${agent}`} face={<AgentFace a={agent} size={FACE} />} name={<span className="truncate">{agentName(agent)}</span>} line={pending ? t("apps.pending") : other} />;
          })}
          <GroupPicker picked={groups} set={putGroups} />
        </Unfold>
      </Block>
      <SureFoot label={t("apps.delete")} sure={t("term.revokeSure")} run={remove} />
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
  const qc = useQueryClient();
  // Another Iridium's: its release, and 同步更新 where there is an update source.
  const source = useUpdate().data?.source;
  const face = useFacePick((b) => api.profile({ avatar: b }, a.id).then(() => qc.invalidateQueries({ queryKey: ["apps"] })));
  return (
    <div className="flex flex-1 flex-col">
      <Head
        avatar={<AvatarKey label={t("term.avatar")} onClick={face.open} src={a.avatar} name={a.name} size={40} />}
        name={<Name id={a.id} name={a.name} />}
        figures={
          <span className="flex items-center gap-1.5">
            <PeerSeen a={a} />
          </span>
        }
      />
      {face.crop}
      {face.input}
      <AppToken a={a} />
      {a.type === "iridium" && (a.version || source) && (
        <Block>
          {a.version && <PeerVersion a={a} />}
          <SyncSwitch app={a.id} />
        </Block>
      )}
      {/* One login: the app is one bot, its face and name the head's (kumo, 2026-12-02). Several
          (an app that brought them): each a row, its face changed by pressing it, removed by its
          trash key. */}
      {logins.length > 1 && (
        <Block title={t("manage.logins")}>
          {logins.map((l) => (
            <AppLoginRow key={l.id} a={a} l={l} />
          ))}
        </Block>
      )}
      {/* An Iridium that is an app here is a Link; a Bot is an app (kumo, 2026-12-08). */}
      <SureFoot label={t(a.type === "iridium" ? "apps.delete" : "apps.deleteApp")} sure={t("term.revokeSure")} run={() => void revoke(qc, a.id, a.name)} />
    </div>
  );
}

/** When an app was last seen; another Iridium's refused as of another version, that (App.old). */
function PeerSeen({ a }: { a: App }) {
  if (a.old) return <span className="truncate text-err">{oldText(a.old)}</span>;
  return <Seen online={a.online} at={a.lastSeenAt || a.createdAt || 0} />;
}

/** Another Iridium's release, as its link's hello said (App.version). */
function PeerVersion({ a }: { a: App }) {
  return (
    <Field label={t("settings.version")}>
      <span className="min-w-0 truncate select-all tabular-nums">{a.version}</span>
    </Field>
  );
}

/** A login of an app (not this node's people) among several in its app's detail, a row as the identity
 *  page's (ItemRow): its face, changed as any face is (useFacePick, PUT …/logins/{login}/avatar);
 *  its removal (by "<app>/<login>": its bare id named an app of that name, or none) at the right. */
function AppLoginRow({ a, l }: { a: App; l: Login }) {
  const qc = useQueryClient();
  const face = useFacePick((b) => api.loginFace(a.id, l.id, b).then(() => qc.invalidateQueries({ queryKey: ["apps"] })));
  return (
    <>
      <ItemRow
        id={`${a.id}/${l.id}`}
        face={<AvatarKey label={t("term.avatar")} onClick={face.open} src={l.avatar} name={l.name} size={FACE} />}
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
  const logins = useApps().data?.logins;
  const owner = logins?.find((l) => ofWeb(l) && l.id === a.owner?.id);
  const grant = useGrant(a);
  const [folders, setFolders] = useState(false);
  // Command lines as asked, till what the computer says comes back (a yes there takes a while).
  const [shellAsked, setShellAsked] = useState<boolean | null>(null);
  const face = useFacePick((b) => api.profile({ avatar: b }, a.id).then(() => qc.invalidateQueries({ queryKey: ["apps"] })));
  const hostFace = useFacePick((b) => api.serverFace(b), t("apps.serverFace"));
  const m = a.computer;
  // Who may change it: its owner, or who manages (the routes' own test, owncomputer.go), whether
  // it is connected now or not (kumo, 2026-12-08: one's own computer drawn as text when it was
  // away, nothing to press); away, a press says so.
  const may = !a.host && (managesApps(me) || (!!me?.login && a.owner?.id === me.login));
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
            {/* Its executor older than this Iridium (api.Computer.stale): it follows as what runs
                there ends; one before v0.2.91 with no terminal never does. */}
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
        {!a.host && m && (
          <Field label={t("apps.shell")}>
            {may ? <Switch label={t("apps.shell")} on={shellAsked ?? !!m.shell} onChange={(on) => void setShell(on)} /> : <span className={m.shell ? "" : "text-ink-3"}>{m.shell ? t("manage.on") : t("manage.off")}</span>}
          </Field>
        )}
        {!a.host && m && may && (
          <>
            <Field label={t("manage.folders")} onClick={() => setFolders((o) => !o)} open={folders}>
              <span className="min-w-0 truncate">{roots}</span>
            </Field>
            <Unfold open={folders}>
              <ComputerFolders a={a} m={m} grant={grant} />
            </Unfold>
          </>
        )}
        {!a.host && m && !may && (
          <Field label={t("manage.folders")}>
            <span className="min-w-0 truncate">{roots}</span>
          </Field>
        )}
      </Block>
      {/* Its terminals (docs/term.md): a shell opened where command lines run, by who may. */}
      <TermRows computer={a.id} may={mayShell(a, me)} />
      <Block>
        {!a.host && m && (
          <Field label={t("manage.owner")}>
            <span className="min-w-0 truncate">{a.owner ? (owner?.name ?? a.owner.name) : <span className="text-ink-3">{t("manage.none")}</span>}</span>
            {me?.login && may && (
              <SecondKey onClick={() => void setOwner(qc, a.id, a.owner?.id === me.login ? { clear: true } : {})}>{a.owner?.id === me.login ? t("apps.notMine") : t("apps.mine")}</SecondKey>
            )}
          </Field>
        )}
        {!a.host && m && a.owner && <ComputerUsers a={a} logins={logins ?? []} may={may} />}
      </Block>
      {may && (
        <SureFoot label={t("apps.deleteComputer")} sure={t("term.revokeSure")} run={() => void revoke(qc, a.id, a.name)} />
      )}
    </div>
  );
}

/** 共享给 (kumo #4728): the logins of ir_web a computer is shared with besides its owner. Its owner
 *  and who manages pick them as a guest's grants are picked (guest.tsx GrantPicker), among the
 *  logins they see (one shared with that they do not see stays); anyone else reads the names. */
function ComputerUsers({ a, logins, may }: { a: App; logins: Login[]; may: boolean }) {
  const qc = useQueryClient();
  const users = a.users ?? [];
  const options = logins.filter((l) => ofWeb(l) && l.id !== a.owner?.id).map((l) => ({ id: l.id, name: l.name, face: <Avatar src={l.avatar} name={l.name} size={18} /> }));
  if (may) return <GrantPicker label={t("share.with")} none={t("share.none")} options={options} picked={users} set={(ids) => void setComputerUsers(qc, a.id, ids)} />;
  const names = options.filter((o) => users.includes(o.id)).map((o) => o.name);
  return (
    <Field label={t("share.with")}>
      <span className={cn("min-w-0 truncate", !names.length && "text-ink-3")}>{names.length ? names.join("  ") : t("manage.none")}</span>
    </Field>
  );
}

// --- Agent ---


