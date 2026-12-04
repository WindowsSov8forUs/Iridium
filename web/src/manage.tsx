// 管理 (kumo, 2026-11-27): one window over the page, drawn as the usage is (usage.tsx). No parts
// along its top (kumo: too many): one list at the left in groups, 成员 (web logins, unused
// invites), 应用 and Agent; the one chosen at the right. What belongs to one of them is in its
// detail: an agent's roles under it, a person's computers under them (kumo, 2026-12-02: a computer
// is a person's; no group of its own), Iridium's own computer and those of nobody under Iridium,
// the credentials and the idle stop under Iridium's computer. A computer pressed there is the
// right half, the row it is under lit still, its way back to that row. A page of the right half
// (通行密钥, GitHub, a role, 凭据) keeps the list where it is; a
// narrow window shows one half at a time, the chosen one sliding in with its way back. 新建 is one
// key at the foot's right: a menu of what may be made, which comes as a row at the top of its group
// till it is made. Changed is saved at once.
import { Dialog } from "@base-ui/react/dialog";
import { useQueryClient } from "@tanstack/react-query";
import { ChevronLeft, FolderOpen, Link2, PencilLine, Plus, RefreshCw, Server, X, Trash2 } from "lucide-react";
import { useEffect, useLayoutEffect, useState, type ReactNode } from "react";
import { api } from "./api/client";
import type { Agent, App, Computer, ExecAgent, Joined, Login, Need, PendingInvite, Role, ServerLink, ServerLinkOffer } from "./api/types.gen";
import { AddComputer, joinCodeAhead, clock, nameError, ofWeb, OpenFolder, PasskeyList, passkeysQ, Rename, usePasskeys, revoke, setOwner, systems, useFacePick, useGrant } from "./apps";
import { MainKey, SecondKey } from "./card";
import { ConfirmCard, ConfirmIcon, confirmName, confirmTitle } from "./confirms";
import { isPair } from "./confirmname";
import { SecretsPane, secretsQ } from "./credentials";
import { isComputer, manages as managesApps, useAgents, useApps, useMe, useSettings, useUpdate } from "./data";
import { CacheRows } from "./device/page";
import { AuthenticatorFold, AuthenticatorState, DevicesCount, DevicesFold, devicesQ } from "./devices";
import { AddItemRow, Disc, ItemRow } from "./itemrow";
import { ahead as cacheAhead } from "./device/state";
import { CacheTotal } from "./device/total";
import { LangSwitch, ThemeSwitch, type ThemePref } from "./me";
import { InstallItem, SignOut, UpdateItem } from "./system";
import { GitHubFold, GitHubWho, githubQ } from "./github";
import { t, useLang } from "./i18n";
import { modeName } from "./modes";
import { Pills } from "./pills";
import { PublicField, usePublic } from "./publicaccess";
import { RoleFace, RoleLine, useRoles } from "./roles";
import { NewRoleFold, placeOf, RoleFold } from "./rolespage";
import { Field, SureFoot, Unfold } from "./rows";
import { MachineQuota } from "./chat/meters";
import { ahead, useAhead } from "./prefetch";
import { quotaAt, useQuota, useRefreshAt } from "./quota";
import { type ManageTab } from "./route";
import { showSecret, useSecret } from "./secrets";
import { useConfirms } from "./store";
import { errText, toast } from "./toast";
import { agentName, ago, Avatar, AvatarKey, cn, CopyKey, FaceChangeOver, IconKey, Logo, ServerFace, SureKey, Switch, Tip } from "./ui";
import { useQuery } from "./api/query";
import { BotWarning, FolderPicker, GuestField, GuestLines, NOTHING, sendable, useGuest, type Given } from "./guest";
import { Row as ListRow } from "./sidebar";

/** Where a secret made here (an invite's link) shows. */
const HERE = "manage";
/** Two halves from this width of the window on (the usage's). */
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

/** What is chosen: a row of the list ("l:" a login, "i:" an invite, "p:" an app, "k:" a Link out
 *  to another Iridium, "c:" a computer, "a:" an agent), or a row being made (NEW_*). What is under one unfolds in its detail. */
const NEW_INVITE = "new:invite";
const NEW_COMPUTER = "new:computer";
const NEW_APP = "new:app";
const IR = "ir";

export function ManagePage({ tab, theme, setTheme }: { tab: ManageTab; theme: ThemePref; setTheme: (v: ThemePref) => void }) {
  useLang();
  const [root, wide] = useWide();
  const q = useApps();
  const data = q.data;
  const me = useMe().data;
  const manages = managesApps(me);
  const infos = (useAgents().data ?? []).filter((x) => !x.missing);
  const roles = useRoles();
  const now = useUpdate().data?.current;
  const version = now ? `${t("settings.version")} ${now}` : "";
  const needs = useConfirms();
  const all = useComputers();
  // A guest's: its own alone (kumo, 2026-12-02: a guest has computers of its own too).
  const computers = manages ? all : all.filter((a) => !a.host && !!me?.login && a.owner?.id === me.login);
  const host = computers.find((a) => a.host);
  const ownedBy = (id: string) => computers.filter((a) => !a.host && a.owner?.id === id);
  const unowned = computers.filter((a) => !a.host && !a.owner);
  // A guest's 管理 (docs/api.md "身份"; kumo, 2026-11-30): Iridium's settings and its own
  // login (its passkeys, its GitHub), nothing of anyone else's.
  const logins = (data?.logins ?? []).filter((l) => ofWeb(l) && (manages || l.id === me?.login));
  // The Links out to other Iridiums (docs/link.md): each a row of its own; the other Iridium as
  // an app here is that row, not one more.
  const links = manages ? (data?.links ?? []) : [];
  const apps = manages ? (data?.apps ?? []).filter((a) => !isComputer(a) && !a.web && !a.host && !links.some((l) => l.app === a.id)) : [];
  const invites = manages ? (data?.invites ?? []) : [];
  const appLogins = (id: string) => (data?.logins ?? []).filter((l) => l.app === id);
  // The row a part of the old routes (#/settings/apps …, a need's) stands for.
  const firstOf = (x: ManageTab): string => {
    const mine = logins.find((l) => l.id === me?.login) ?? logins[0];
    // 公网访问 is in Iridium's (#/manage/public), a non-guest's only.
    if (x === "ir" || (x === "public" && manages)) return IR;
    // A guest's: its own login, any part asked for.
    if (!manages) return mine ? `l:${mine.id}` : IR;
    if (x === "apps" && (links[0] || apps[0])) return links[0] ? `k:${links[0].id}` : `p:${apps[0].id}`;
    // 电脑 (kumo, 2026-12-02): one's own, in one's own detail; 凭据 under Iridium's computer as before.
    if (x === "secrets" && host) return `c:${host.id}`;
    if (x === "computers") return me?.login && mine?.id === me.login ? `l:${mine.id}` : IR;
    if ((x === "agents" || x === "roles" || !mine) && infos[0]) return `a:${infos[0].agent}`;
    return mine ? `l:${mine.id}` : "";
  };
  // Nothing chosen yet: the row the route stands for, worked out as the data comes (an old route's
  // part opens its row on a narrow window too, till the way back is taken).
  const [sel, setSel] = useState("");
  const [asked, setAsked] = useState(tab !== "accounts" && tab !== "ir");
  const [was, setWas] = useState(tab);
  if (tab !== was) (setWas(tab), setSel(""), setAsked(true));
  const at = sel || (wide || asked ? firstOf(tab) : "");
  // Iridium's 凭据 asked for from outside (the route's, 新建's): unfolded there, a new one being added.
  const [want, setWant] = useState(tab === "secrets" ? "show:0" : "");
  if (tab !== was && tab === "secrets") setWant(`show:${Date.now()}`);
  const [k, id] = at.startsWith("new:") || at === IR ? [at, ""] : [at.slice(0, 1), at.slice(2)];
  const login = k === "l" ? logins.find((l) => l.id === id) : undefined;
  const invite = k === "i" ? invites.find((i) => i.id === id) : undefined;
  const app = k === "p" ? apps.find((a) => a.id === id) : undefined;
  const link = k === "k" ? links.find((l) => l.id === id) : undefined;
  const computer = k === "c" ? computers.find((a) => a.id === id) : undefined;
  const agent = k === "a" && manages ? infos.find((x) => x.agent === id)?.agent : undefined;
  const need = k === "q" ? needs.find((c) => c.id === id) : undefined;
  // One removed or answered (here or elsewhere): back to none chosen.
  if (sel && data && !sel.startsWith("new:") && sel !== IR && !login && !invite && !app && !link && !computer && !agent && !need) setSel("");
  // A computer, and one being added, are under the row they were opened from: their owner's (one's
  // own), else Iridium's. That row stays lit; the way back goes to it.
  const ownRow = me?.login && logins.some((l) => l.id === me.login) ? `l:${me.login}` : IR;
  const up = computer ? (computer.host || !computer.owner ? IR : `l:${computer.owner.id}`) : at === NEW_COMPUTER ? ownRow : "";
  const lit = up || at;
  // Which way the right half slides in on a narrow window: back, as the way back was taken.
  const [back, setBack] = useState(false);
  const choose = (x: string) => (setBack(false), setSel(x));
  // 添加电脑: its page alone; pairing is always open (kumo, 2026-12-02).
  const addComputer = () => choose(NEW_COMPUTER);
  // Each group ends in a line of its own to make one (kumo, 2026-11-27: no key floating over the
  // window): pressed, it is the row being made, its form at the right.
  const list = (
    <>
      {/* This page and the Iridium it talks to (kumo, 2026-11-27): 外观, 语言, 缓存, 更新; on a
          phone the only settings there are. Oneself is among the members. */}
      {/* What waits for a person, a list of its own at the top (kumo, 2026-11-27: not cards over
          the detail); the avatar at the sidebar's foot has a dot while any does. */}
      {needs.length > 0 && (
        <Group title={t("manage.requests")}>
          {needs.map((c) => (
            <Row key={c.id} id={`q:${c.id}`} face={<NeedFace c={c} size={FACE} />} name={confirmTitle(c)} line={isPair(c) && c.code ? t("confirm.pairCode", { code: c.code }) : confirmName(c)} on={lit === `q:${c.id}`} onClick={() => choose(`q:${c.id}`)} />
          ))}
        </Group>
      )}
      <Group title="Iridium" hide>
        <Row id={IR} face={<ServerFace size={FACE} />} name="Iridium" line={version} on={lit === IR} onClick={() => choose(IR)} />
      </Group>
      {logins.length + invites.length > 0 && (
        <Group title={t("manage.members")}>
          {logins.map((l) => (
            <Row key={l.id} id={`l:${l.id}`} face={<Avatar src={l.avatar} name={l.name} size={FACE} />} name={l.name} line={<><Seen online={l.online} at={l.lastSeenAt || l.createdAt || 0} />{l.guest && <span>{t("guest.tag")}</span>}{!l.approvedAt && <span>{t("apps.pending")}</span>}</>} on={lit === `l:${l.id}`} onClick={() => choose(`l:${l.id}`)} />
          ))}
          {invites.map((i) => (
            <Row key={i.id} id={`i:${i.id}`} face={<Pending size={FACE} />} name={i.setup ? t("term.setup") : i.name || t("manage.unusedInvite")} faint line={i.expiresAt ? t("term.until", { time: clock(i.expiresAt) }) : ""} on={lit === `i:${i.id}`} onClick={() => choose(`i:${i.id}`)} />
          ))}
          {manages && me?.public && <AddRow id={NEW_INVITE} label={t("manage.invite")} on={at === NEW_INVITE} onClick={() => choose(NEW_INVITE)} />}
        </Group>
      )}
      {manages && (
        <Group title={t("manage.apps")}>
          {links.map((l) => (
            <Row key={l.id} id={`k:${l.id}`} face={<Avatar src={peerOf(l, data?.apps)?.avatar} name={l.name} size={FACE} />} name={l.name} line={<LinkState l={l} />} on={lit === `k:${l.id}`} onClick={() => choose(`k:${l.id}`)} />
          ))}
          {apps.map((a) => {
            const n = appLogins(a.id).length;
            return <Row key={a.id} id={`p:${a.id}`} face={<Avatar src={a.avatar} name={a.name} size={FACE} />} name={a.name} line={n > 1 ? t("apps.loginCount", { n }) : <Seen online={a.online} at={a.lastSeenAt || a.createdAt || 0} />} on={lit === `p:${a.id}`} onClick={() => choose(`p:${a.id}`)} />;
          })}
          {/* An app made by hand (kumo, 2026-12-02): a Bot connecting by Satori, its TOKEN filled
              in there. */}
          <AddRow id={NEW_APP} label={t("manage.new")} on={at === NEW_APP} onClick={() => choose(NEW_APP)} />
        </Group>
      )}
      {manages && (
        <Group title={t("manage.agents")}>
          {infos.map((x) => {
            const n = roles.filter((r) => r.agent === x.agent).length;
            return <Row key={x.agent} id={`a:${x.agent}`} face={<AgentFace a={x.agent} size={FACE} />} name={agentName(x.agent)} line={n ? t("manage.roleCount", { n }) : t("role.none")} on={lit === `a:${x.agent}`} onClick={() => choose(`a:${x.agent}`)} />;
          })}
        </Group>
      )}
    </>
  );

  const detail =
    at === IR ? (
      <IrDetail theme={theme} setTheme={setTheme} publicOpen={tab === "public"} host={host} unowned={unowned} joined={manages ? (data?.joined ?? []) : []} open={(id) => choose(`c:${id}`)} add={me?.host && !me.login ? addComputer : undefined} />
    ) : at === NEW_APP ? (
      <NewApp done={(made) => choose(made ?? "")} />
    ) : at === NEW_INVITE ? (
      <NewInvite done={(made) => setSel(made ? `i:${made}` : "")} />
    ) : at === NEW_COMPUTER ? (
      <div className="-mx-3">
        <AddComputer onBack={() => (setBack(true), setSel(ownRow))} />
      </div>
    ) : login ? (
      <LoginDetail key={login.id} l={login} computers={ownedBy(login.id)} open={(id) => choose(`c:${id}`)} add={login.id === me?.login ? addComputer : undefined} />
    ) : invite ? (
      <InviteDetail key={invite.id} i={invite} gone={() => setSel("")} />
    ) : app ? (
      <AppDetail key={app.id} a={app} logins={appLogins(app.id)} />
    ) : link ? (
      <LinkDetail key={link.id} l={link} peer={peerOf(link, data?.apps)} />
    ) : computer ? (
      <ComputerDetail key={computer.id} a={computer} want={computer.host ? want : ""} />
    ) : agent ? (
      <AgentDetail key={agent} a={agent} computers={computers} />
    ) : need ? (
      <NeedDetail key={need.id} c={need} />
    ) : null;

  return (
    <div ref={root} className="relative flex min-h-0 flex-1 flex-col">
      {/* No title at its top left (kumo, 2026-11-27). Wide: no band of its own over the halves
          (kumo, 2026-11-27: the top needless), the close key at the right of the right half's
          head (Head leaves it room). */}
      <Dialog.Title className="sr-only">{t("manage.title")}</Dialog.Title>
      {wide ? (
        <Dialog.Close render={<IconKey label={t("nav.close")} className="absolute top-[22px] right-3 z-10" />}>
          <X size={17} />
        </Dialog.Close>
      ) : (
        <header className="flex h-12 shrink-0 items-center gap-1 px-3 pointer-coarse:h-13">
          <span className="flex-1" />
          <Dialog.Close render={<IconKey label={t("nav.close")} className="-mr-1" />}>
            <X size={17} />
          </Dialog.Close>
        </header>
      )}
      {wide ? (
        <div className="grid min-h-0 flex-1 grid-cols-[16rem_minmax(0,1fr)] gap-2">
          <div className="no-bar flex min-h-0 flex-col overflow-y-auto border-r border-rail-edge bg-rail px-2 pt-3 pb-4">{list}</div>
          <div data-wide="" className="group/detail no-bar flex min-h-0 flex-col overflow-y-auto pt-3 pr-5 pb-6 pl-2">{detail}</div>
        </div>
      ) : at ? (
        <div key={at} className="g-slide flex min-h-0 flex-1 flex-col" data-dir={back ? "back" : undefined}>
          <div className="flex h-9 shrink-0 items-center px-1.5">
            <IconKey label={t("nav.back")} onClick={() => (up ? (setBack(true), setSel(up)) : (setSel(""), setAsked(false)))} className="size-8">
              <ChevronLeft size={17} />
            </IconKey>
          </div>
          <div className="no-bar flex min-h-0 flex-1 flex-col overflow-y-auto px-4 pb-6">{detail}</div>
        </div>
      ) : (
        <div className="no-bar min-h-0 flex-1 overflow-y-auto px-3 pb-6" data-dir="back">
          {list}
        </div>
      )}
    </div>
  );
}

/** A group of the list, its name small and faint over it (成列的对象 get a title; hide: named
 *  for a reader alone, Iridium's one row). Its rows a tree's, as the sidebar's are. */
function Group({ title, hide, children }: { title: string; hide?: boolean; children: ReactNode }) {
  return (
    <section className="flex flex-col pt-3">
      {!hide && <span className="pb-1 text-[11px] leading-4 text-ink-4">{title}</span>}
      <div role="tree" aria-label={title} className="flex flex-col">
        {children}
      </div>
    </section>
  );
}

/** A group's last line: a plus and what it makes, faint till it is the row being made. */
function AddRow({ id, label, on, onClick }: { id: string; label: string; on: boolean; onClick: () => void }) {
  return <Row id={id} face={<Draft size={FACE} />} name={label} faint={!on} on={on} onClick={onClick} />;
}

/** A row's face here: as tall as its two lines, as a session's in the sidebar. */
const FACE = 36;

/** A row being made: a plus in a faint circle. */
function Draft({ size = 24 }: { size?: number }) {
  return (
    <span className="grid place-items-center rounded-full g-disc text-ink-3" style={{ width: size, height: size }}>
      <Plus size={Math.round(size * 0.55)} />
    </span>
  );
}

function AgentFace({ a, size }: { a: Agent; size: number }) {
  return (
    <span className="grid place-items-center rounded-full g-disc" style={{ width: size, height: size }}>
      <Logo agent={a} size={Math.round(size / 2)} />
    </span>
  );
}

/** A row of a list here: the sidebar's session row (sidebar.tsx Row; kumo, 2026-12-02), its face,
 *  its name, one faint line under it (its state); chosen, raised as the sidebar's open row, and
 *  the one under the pointer beside it a card of its own. line undefined: one line (a group's +). */
function Row({ id, face, name, line, on, onClick, faint }: { id: string; face: ReactNode; name: ReactNode; line?: ReactNode; on: boolean; onClick: () => void; faint?: boolean }) {
  return <ListRow depth={0} bare flip={`manage:${id}`} face icon={face} label={<span className={cn("min-w-0 truncate", faint && "text-ink-3")}>{name}</span>} sub={line === undefined ? undefined : <Line>{line}</Line>} selected={on} onClick={onClick} />;
}

/** A row's faint line: its parts spaced, never "·"; its height kept with nothing in it. */
function Line({ children }: { children: ReactNode }) {
  return <span className="inline-flex max-w-full items-center gap-1.5 align-top tabular-nums">{children}</span>;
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

/** The right half's head: the face and the name large, its figures on the same line at the right,
 *  its keys after them. */
function Head({ face, name, figures, keys }: { face: ReactNode; name: ReactNode; figures?: ReactNode; keys?: ReactNode }) {
  return (
    <div className="flex min-h-16 items-center gap-3 border-b border-edge pb-3 group-data-[wide]/detail:pr-10">
      <span className="grid shrink-0 place-items-center">{face}</span>
      <span className="min-w-0 flex-1 truncate text-2xl font-semibold">{name}</span>
      {figures && <span className="flex shrink-0 items-center gap-3 text-xs text-ink-3 tabular-nums">{figures}</span>}
      {keys}
    </div>
  );
}

/** One of a list in a detail (an app's login, an agent's computer or role): the sidebar's row as
 *  the list's (Row), its chevron at the left as a folder's there; pressed, what it holds unfolds
 *  under it. onClick none: nothing under it, the chevron's column empty. line undefined: one line
 *  (the + of a list). */
function FoldRow({ id, face, name, line, open, onClick }: { id: string; face: ReactNode; name: ReactNode; line?: ReactNode; open?: boolean; onClick?: () => void }) {
  return <ListRow depth={0} bare={!onClick} flip={`fold:${id}`} chevron={onClick ? (open ? "open" : "closed") : undefined} face icon={face} label={<span className="min-w-0 truncate">{name}</span>} sub={line === undefined ? undefined : <Line>{line}</Line>} onClick={onClick} />;
}

/** A block of fields, a hairline above it. */
function Block({ title, children }: { title?: string; children: ReactNode }) {
  return (
    <section className="flex flex-col border-b border-edge py-2 last:border-b-0">
      {title && <span className="pt-1 text-[11px] leading-4 text-ink-4">{title}</span>}
      {children}
    </section>
  );
}

/** A need's face: its icon on a round ground. */
function NeedFace({ c, size }: { c: Need; size: number }) {
  return (
    <span className="g-disc grid shrink-0 place-items-center rounded-full text-ink-2" style={{ width: size, height: size }}>
      <ConfirmIcon c={c} size={Math.round(size * 0.55)} />
    </span>
  );
}

/** A request chosen: an app asking to join drawn as the window draws the rest; another kind, its
 *  card as the chat has it. */
function NeedDetail({ c }: { c: Need }) {
  if (c.kind === "app_join") return <PairDetail c={c} />;
  return (
    <div className="@container pt-2 sm:pr-10">
      <ConfirmCard c={c} at="terminals" />
    </div>
  );
}

/** An app or a computer asking to join: its code to check against the one it shows, the agents
 *  it brings (one turned off is off there from the start); 拒绝 or 允许 at the foot. The TOKEN goes
 *  to it, never here. */
function PairDetail({ c }: { c: Need }) {
  const m = c.pair;
  const carried = m?.agents?.map((a) => a.agent) ?? [];
  const [off, setOff] = useState<string[]>([]);
  const [busy, setBusy] = useState<"" | "allow" | "deny">("");
  const answer = async (allow: boolean) => {
    setBusy(allow ? "allow" : "deny");
    try {
      const r = await api.answerConfirm(c.id, allow, allow && off.length ? { agentsOff: off } : undefined);
      if (r.state === "failed") toast(t("err.confirm"), { error: true, description: r.error });
      else toast(allow ? t("confirm.pairDone", { name: r.name ?? c.name ?? "" }) : t("toast.denied"));
    } catch (e) {
      toast(t("err.confirm"), { error: true, description: errText(e) });
    } finally {
      setBusy("");
    }
  };
  const flip = (list: string[], set: (v: string[]) => void, a: string) => set(list.includes(a) ? list.filter((x) => x !== a) : [...list, a]);
  return (
    <div className="flex flex-col">
      <Head
        face={<NeedFace c={c} size={40} />}
        name={c.name}
        figures={
          <>
            <span>{m?.os ? (systems[m.os] ?? m.os) : m?.program || m?.type || t("term.channel")}</span>
            {c.expiresAt ? <span>{t("term.until", { time: clock(c.expiresAt) })}</span> : null}
          </>
        }
      />
      <Block>
        <Field label={t("manage.pairCode")}>
          <span className="font-mono text-2xl font-semibold tracking-[0.3em] text-ink tabular-nums">{c.code}</span>
        </Field>
        {m?.login && <Field label={t("manage.logins")}>{m.login.name || m.login.id}</Field>}
        {/* What another Iridium offers (docs/link.md): its logins, approved with it. */}
        {!!m?.logins?.length && (
          <Field label={t("manage.logins")}>
            <span className="min-w-0 truncate">{m.logins.map((l) => l.name || l.id).join("  ")}</span>
          </Field>
        )}
        {!m?.os && <BotWarning here={!!m?.hostHome} className="pb-2" />}
      </Block>
      {carried.length > 0 && (
        <Block title={t("manage.carried")}>
          <AgentLines>
            {carried.map((a) => (
              <AgentLine key={a} a={a} on={!off.includes(a)} onChange={() => flip(off, setOff, a)} />
            ))}
          </AgentLines>
        </Block>
      )}
      <div className="flex justify-end gap-2 pt-3">
        <SecondKey disabled={!!busy} onClick={() => void answer(false)}>
          {t("ask.deny")}
        </SecondKey>
        <MainKey busy={busy === "allow"} disabled={!!busy} onClick={() => void answer(true)}>
          {t("confirm.allow")}
        </MainKey>
      </div>
    </div>
  );
}

/** An agent's row making a new role for it, among its roles. */
const NEW_ROLE_HERE = "\u0000new";

// --- Ir ---

/** This page's and its Iridium's: how it looks, its language, what this device keeps, the update,
 *  installing it, signing out. */
function IrDetail({ theme, setTheme, publicOpen, host, unowned, joined, open: openComputer, add }: { theme: ThemePref; setTheme: (v: ThemePref) => void; publicOpen?: boolean; host?: App; unowned: App[]; joined: Joined[]; open: (id: string) => void; add?: () => void }) {
  const lang = useLang();
  const me = useMe().data;
  const irFace = useFacePick((b) => api.serverFace(b), t("apps.serverFace"));
  const [cache, setCache] = useState(false);
  // 添加电脑's line has a join code in it: asked for ahead of that page.
  const codeAhead = useAhead(add ? joinCodeAhead : undefined, []);
  return (
    <div className="flex flex-col">
      {/* Iridium's face: the picture set for it, else its mark; for one who manages, the key to
          change it, as 电脑 › Iridium's (one implementation: api.serverFace; otae-c, 2026-11-30). */}
      <Head
        face={
          managesApps(me) ? (
            <Tip label={t("apps.serverFace")}>
              <button type="button" aria-label={t("apps.serverFace")} onClick={irFace.open} className="group g-press grid shrink-0 rounded-full">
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
        <Field label={t("me.theme")}>
          <ThemeSwitch theme={theme} setTheme={setTheme} />
        </Field>
        <Field label={t("me.lang")}>
          <LangSwitch lang={lang} />
        </Field>
        <Field label={t("cache.title")} onClick={() => (cacheAhead(), setCache(!cache))} open={cache}>
          <CacheTotal />
        </Field>
        <Unfold open={cache}>
          <CacheRows />
        </Unfold>
        {managesApps(me) && <PublicField key={String(publicOpen)} open={publicOpen} />}
        <InstallItem />
        <UpdateItem manages={managesApps(me)} shown />
        {me && !me.host && <SignOut />}
      </Block>
      {/* Its own computer (kumo, 2026-12-02), its credentials and settings in its detail; the
          host's window, with no login of its own, adds one here. */}
      {(host || add) && (
        <Block title={t("manage.computers")}>
          <ComputerRows computers={host ? [host] : []} open={openComputer} />
          {add && <AddItemRow id="computer-add:ir" label={t("manage.addComputer")} onClick={add} extra={codeAhead} />}
        </Block>
      )}
      <JoinedRows list={joined} />
      {/* Those of nobody (paired before computers were a person's): 归属 and removal in their detail. */}
      {unowned.length > 0 && (
        <Block title={t("manage.unowned")}>
          <ComputerRows computers={unowned} open={openComputer} />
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
 *  its mark and name, faint when off; its switch at the right, or the state as words. */
function AgentLine({ a, on, onChange }: { a: string; on: boolean; onChange?: (on: boolean) => void }) {
  return (
    <span className="flex h-9 items-center gap-2 pointer-coarse:h-11">
      <span className={cn("grid transition-[opacity,filter] duration-(--dur-2)", !on && "opacity-35 grayscale")}>
        <Logo agent={a as Agent} size={15} />
      </span>
      <span className={cn("min-w-0 flex-1 truncate transition-colors duration-(--dur-2)", on ? "text-ink" : "text-ink-3")}>{agentName(a as Agent)}</span>
      {onChange ? <Switch label={agentName(a as Agent)} on={on} onChange={onChange} /> : <span className={cn("text-xs", on ? "text-ink-2" : "text-ink-4")}>{on ? t("manage.on") : t("manage.off")}</span>}
    </span>
  );
}

/** The agents, one a line, with no name over them: their marks say what they are. */
function AgentLines({ children }: { children: ReactNode }) {
  return <div className="flex flex-col py-1 text-sm">{children}</div>;
}

/** A name in the head, its pencil after it renaming it in place. */
function Name({ id, name, fixed }: { id: string; name: string; fixed?: boolean }) {
  const [renaming, setRenaming] = useState(false);
  if (renaming) return <Rename id={id} name={name} done={() => setRenaming(false)} />;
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
      <Head face={<Pending />} name={t("manage.newInvite")} />
      <Block>
        <Field label={t("term.name")}>
          <input autoFocus value={name} maxLength={12} onChange={(e) => setName(e.target.value)} aria-label={t("term.name")} className="no-ring h-9 w-full min-w-0 rounded-md bg-fill px-2.5 text-sm placeholder:text-ink-3" />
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
        face={<Pending />}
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
      <code data-secret className="no-bar block overflow-x-auto rounded-md bg-fill px-3 py-2 font-mono text-xs leading-5 whitespace-nowrap text-ink select-all">
        {inv.url}
      </code>
    </Block>
  );
}

export function LoginDetail({ l, computers = [], open: openComputer = () => {}, add }: { l: Login; computers?: App[]; open?: (id: string) => void; add?: () => void }) {
  const qc = useQueryClient();
  const me = useMe().data;
  // Not a guest: anyone's, all of it. A guest sees its own alone (ManagePage): no 访客模式 to
  // change, nothing removed, its name and face its profile's (PUT me/profile).
  const full = managesApps(me);
  const gh = useQuery(githubQ).data?.bindings.find((b) => b.member === l.id);
  // 添加电脑's line has a join code in it: asked for ahead of that page.
  const codeAhead = useAhead(add ? joinCodeAhead : undefined, []);
  const [open, setOpen] = useState<"" | "passkeys" | "github" | "devices" | "auth">("");
  const flip = (x: "passkeys" | "github" | "devices" | "auth") => setOpen((o) => (o === x ? "" : x));
  useQuery({ ...passkeysQ(l.id), enabled: !!me?.public }); // asked ahead: it unfolds whole
  useQuery({ ...devicesQ(l.id), enabled: !!me?.public });
  const face = useFacePick((b) => api.profile({ avatar: b }, full ? l.id : undefined).then(() => qc.invalidateQueries({ queryKey: ["apps"] })));
  const mine = l.id === me?.login;
  // 访客模式, and a guest's folder groups: changed at once, what the server says of it under it.
  const gst = useGuest(l);
  return (
    <div className="flex flex-1 flex-col">
      <Head
        face={<AvatarKey label={t("term.avatar")} onClick={face.open} src={l.avatar} name={l.name} size={40} />}
        name={<Name id={l.id} name={l.name} fixed={!full} />}
        figures={
          <>
            {!l.approvedAt && <span>{t("apps.pending")}</span>}
            <span className="flex items-center gap-1.5"><Seen online={l.online} at={l.lastSeenAt || l.createdAt || 0} /></span>
          </>
        }
      />
      {face.crop}
      {face.input}
      {full && (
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
            <Field label={t("manage.passkeys")} onClick={() => flip("passkeys")} open={open === "passkeys"}>
              {l.passkeys ? t("manage.count", { n: l.passkeys }) : <span className="text-ink-3">{t("manage.none")}</span>}
            </Field>
            <Unfold open={open === "passkeys"}>
              <PasskeysFold login={l} />
            </Unfold>
            <Field label={t("devices.title")} onClick={() => flip("devices")} open={open === "devices"}>
              <DevicesCount login={l} />
            </Field>
            <Unfold open={open === "devices"}>
              <DevicesFold login={l} />
            </Unfold>
            <Field label={t("auth.title")} onClick={() => flip("auth")} open={open === "auth"}>
              <AuthenticatorState login={l} />
            </Field>
            <Unfold open={open === "auth"}>
              <AuthenticatorFold login={l} />
            </Unfold>
          </>
        )}
        {(gh || mine) && (
          <>
          <Field label="GitHub" onClick={() => flip("github")} open={open === "github"}>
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
          <ComputerRows computers={computers} open={openComputer} />
          {add && <AddItemRow id={`computer-add:${l.id}`} label={t("manage.addComputer")} onClick={add} extra={codeAhead} />}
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


/** A new app made by hand (kumo, 2026-12-02): its name, 创建; made, its row chosen, its address and
 *  TOKEN shown there once (AppToken). */
/** What 新建 of the Links makes: a Bot (an app made here by a name, its TOKEN for the Bot's
 *  adapter), or a Link out to another Iridium (its address, and the agents of this one offered
 *  there: it pairs there by a code, no TOKEN copied). done: the row made ("p:…", "k:…"). */
function NewApp({ done }: { done: (row?: string) => void }) {
  const qc = useQueryClient();
  const [kind, setKind] = useState<"bot" | "iridium">("bot");
  const [name, setName] = useState("");
  const [url, setUrl] = useState("");
  const [offered, setOffered] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const roles = useRoles();
  const kinds = (useAgents().data ?? []).filter((x) => !x.missing).map((x) => x.agent);
  // What may be offered: each kept role, then each kind of agent here; by its key ("r:", "a:").
  const offers: { key: string; face: ReactNode; name: string; offer: ServerLinkOffer }[] = [
    ...roles.map((r) => ({ key: `r:${r.id}`, face: <RoleFace role={r} size={20} />, name: r.name, offer: { login: loginName(r.name), role: r.id } })),
    ...kinds.map((a) => ({ key: `a:${a}`, face: <Logo agent={a} size={15} />, name: agentName(a), offer: { login: a, agent: a } })),
  ];
  const chosen = offers.filter((o) => offered.includes(o.key));
  // Its face, picked (and cropped) before it is made: given to it as it is made.
  const [face, setFace] = useState<{ blob: Blob; url: string } | null>(null);
  const pick = useFacePick(async (b) => setFace((old) => (old && URL.revokeObjectURL(old.url), { blob: b, url: URL.createObjectURL(b) })));
  const ready = kind === "bot" ? !!name.trim() : !!url.trim() && chosen.length > 0;
  const make = async () => {
    if (!ready) return;
    setBusy(true);
    try {
      if (kind === "iridium") {
        const l = await api.newLink({ url: address(url), offered: chosen.map((o) => o.offer) });
        await qc.invalidateQueries({ queryKey: ["apps"] });
        return done(`k:${l.id}`);
      }
      // A face still being cropped: as it is framed (not lost for want of 完成).
      const avatar = (await pick.finish()) ?? face?.blob;
      const tok = await api.makeApp(name.trim());
      if (avatar) await api.profile({ avatar }, tok.app.id).catch((e) => toast(t("term.avatar"), { error: true, description: errText(e) }));
      showSecret({ token: tok, at: HERE });
      await qc.invalidateQueries({ queryKey: ["apps"] });
      done(`p:${tok.app.id}`);
    } catch (e) {
      toast(t("manage.create"), { error: true, description: kind === "bot" ? nameError(e) : errText(e) });
      setBusy(false);
    }
  };
  const flip = (key: string) => setOffered((v) => (v.includes(key) ? v.filter((x) => x !== key) : [...v, key]));
  return (
    <form
      className="flex flex-col"
      onSubmit={(e) => {
        e.preventDefault();
        void make();
      }}
    >
      <Head
        face={kind === "bot" ? <AvatarKey label={t("term.avatar")} onClick={pick.open} src={face?.url} name={name.trim() || "?"} size={40} /> : <Avatar name={hostOf(url) || "?"} size={40} />}
        name={t("manage.new")}
        keys={
          <Pills
            label={t("manage.kind")}
            value={kind}
            onChange={setKind}
            options={[
              { value: "bot", label: "Bot" },
              { value: "iridium", label: "Iridium" },
            ]}
          />
        }
      />
      {pick.crop}
      {pick.input}
      <Block>
        <Unfold open={kind === "bot"}>
          <Field label={t("term.name")}>
            <input autoFocus value={name} maxLength={32} onChange={(e) => setName(e.target.value)} aria-label={t("term.name")} className="no-ring h-9 w-full min-w-0 rounded-md bg-fill px-2.5 text-sm" />
          </Field>
        </Unfold>
        <Unfold open={kind === "iridium"}>
          <Field label={t("manage.endpoint")}>
            <input value={url} onChange={(e) => setUrl(e.target.value)} aria-label={t("manage.endpoint")} placeholder="https://" inputMode="url" autoCapitalize="none" autoCorrect="off" spellCheck={false} className="no-ring h-9 w-full min-w-0 rounded-md bg-fill px-2.5 text-sm" />
          </Field>
          <span className="block px-2 pt-2 text-[11px] leading-4 text-ink-4">{t("manage.agents")}</span>
          <div className="flex flex-col px-2 text-sm">
            {offers.map((o) => {
              const on = offered.includes(o.key);
              return (
                <span key={o.key} className="flex h-9 items-center gap-2 pointer-coarse:h-11">
                  <span className={cn("grid w-5 shrink-0 place-items-center transition-[opacity,filter] duration-(--dur-2)", !on && "opacity-35 grayscale")}>{o.face}</span>
                  <span className={cn("min-w-0 flex-1 truncate transition-colors duration-(--dur-2)", on ? "text-ink" : "text-ink-3")}>{o.name}</span>
                  <Switch label={o.name} on={on} onChange={() => flip(o.key)} />
                </span>
              );
            })}
          </div>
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
/** A role's name as a login's ID at the other Iridium: no "/", at most 64 characters. */
const loginName = (name: string) => name.replaceAll("/", " ").trim().slice(0, 64);

/** The other Iridium of a Link as an app here, once there is one. */
const peerOf = (l: ServerLink, apps?: App[]) => (l.app ? apps?.find((a) => a.id === l.app) : undefined);

/** How a Link stands, in a word: connected, its pairing (the code both sides show while a person
 *  there is to allow it), or cut off. */
function LinkState({ l }: { l: ServerLink }) {
  if (l.pairing === "pending") return <>{t("confirm.pairCode", { code: l.code ?? "" })}</>;
  if (l.pairing) return <>{t(l.pairing === "denied" ? "github.denied" : l.pairing === "expired" ? "github.expired" : l.pairing === "refused" ? "link.refused" : "top.connecting")}</>;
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
function LinkDetail({ l, peer }: { l: ServerLink; peer?: App }) {
  const qc = useQueryClient();
  const roles = useRoles();
  const again = () =>
    void api.pairLink(l.id).then(
      () => qc.invalidateQueries({ queryKey: ["apps"] }),
      (e) => toast(t("public.retry"), { error: true, description: errText(e) }),
    );
  const remove = () =>
    void api.removeLink(l.id).then(
      () => qc.invalidateQueries({ queryKey: ["apps"] }),
      (e) => toast(t("apps.delete"), { error: true, description: errText(e) }),
    );
  const ended = !!l.pairing && l.pairing !== "pending" && l.pairing !== "asking";
  // The code last shown, drawn still while its line folds away.
  const [code, setCode] = useState(l.code ?? "");
  if (l.code && l.code !== code) setCode(l.code);
  return (
    <div className="flex flex-1 flex-col">
      <Head
        face={<Avatar src={peer?.avatar} name={l.name} size={40} />}
        name={l.name}
        figures={
          <span className="flex items-center gap-1.5">
            <LinkState l={l} />
          </span>
        }
      />
      <Block>
        <Field label={t("manage.endpoint")}>
          <span className="min-w-0 truncate select-all">{l.url}</span>
        </Field>
        <Unfold open={l.pairing === "pending"}>
          <Field label={t("manage.pairCode")}>
            <span className="font-mono text-2xl font-semibold tracking-[0.3em] text-ink tabular-nums">{code}</span>
          </Field>
        </Unfold>
        <Unfold open={ended}>
          <Field label={t("manage.pairing")}>
            <LinkState l={l} />
            <IconKey label={t("public.retry")} onClick={again} className="size-8">
              <RefreshCw size={15} />
            </IconKey>
          </Field>
        </Unfold>
        <Unfold open={!!l.error && !l.connected}>
          <p className="m-0 px-2 text-xs break-words text-ink-3">{l.error}</p>
        </Unfold>
      </Block>
      <Block title={t("manage.agents")}>
        {l.offered.map((o) => {
          const role = o.role ? roles.find((r) => r.id === o.role || r.name === o.role) : undefined;
          return (
            <ItemRow
              key={o.login}
              id={`${l.id}/${o.login}`}
              face={role ? <RoleFace role={role} size={FACE} /> : <AgentFace a={(o.agent || "claude") as Agent} size={FACE} />}
              name={<span className="truncate">{o.login}</span>}
              line={o.state === "ok" ? t("link.offered") : o.state === "pending" ? t("apps.pending") : (o.state ?? "")}
            />
          );
        })}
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
      <code data-secret={secret ? "" : undefined} className="no-bar block overflow-x-auto rounded-md bg-fill px-3 py-2 font-mono text-xs leading-5 whitespace-nowrap text-ink select-all">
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
  const face = useFacePick((b) => api.profile({ avatar: b }, a.id).then(() => qc.invalidateQueries({ queryKey: ["apps"] })));
  return (
    <div className="flex flex-1 flex-col">
      <Head
        face={<AvatarKey label={t("term.avatar")} onClick={face.open} src={a.avatar} name={a.name} size={40} />}
        name={<Name id={a.id} name={a.name} />}
        figures={
          <span className="flex items-center gap-1.5">
            <Seen online={a.online} at={a.lastSeenAt || a.createdAt || 0} />
          </span>
        }
      />
      {face.crop}
      {face.input}
      {a.hostHome && (
        <Block>
          <BotWarning here className="pb-2" />
        </Block>
      )}
      <AppToken a={a} />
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
      <SureFoot label={t("apps.delete")} sure={t("term.revokeSure")} run={() => void revoke(qc, a.id, a.name)} />
    </div>
  );
}

/** A login of an app (not ir_web's) among several in its app's detail, a row as the identity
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
          <SureKey label={t("apps.removeLogin")} sure={t("term.revokeSure")} run={() => void revoke(qc, `${a.id}/${l.id}`, l.name)} className="size-8">
            <Trash2 size={15} />
          </SureKey>
        }
      />
      {face.crop}
      {face.input}
    </>
  );
}

// --- 电脑 ---

/** The computers, the host first, those on one machine next to each other. */
function useComputers(): App[] {
  const apps = useApps().data?.apps ?? [];
  const host = apps.filter((a) => a.host);
  const tops = apps.filter((a) => !a.host && isComputer(a) && !a.computer?.under);
  return [...host, ...tops.flatMap((c) => [c, ...apps.filter((a) => a.computer?.under === c.id)])];
}

const osName = (m?: Computer) => (m?.os ? (systems[m.os] ?? m.os) : "");

/** Computers as rows of a detail (a person's, Iridium's): face, name, online or last seen and the
 *  system, no version (docs/前端设计规范.md "电脑列表"); pressed, its detail. */
function ComputerRows({ computers, open }: { computers: App[]; open: (id: string) => void }) {
  return computers.map((a) => <ComputerRow key={a.id} a={a} open={open} />);
}

/** A computer's row: pointed at or pressed, its quota read again for its detail (useRefreshAt). */
function ComputerRow({ a, open }: { a: App; open: (id: string) => void }) {
  const refresh = useRefreshAt(a.host ? "" : a.id, a.computer?.agents);
  return (
    <ItemRow
      id={`computer:${a.id}`}
      face={<ComputerFace a={a} size={FACE} />}
      name={<span className="truncate">{a.host ? "Iridium" : a.name}</span>}
      line={
        <>
          {!a.host && <Seen online={a.online} at={Math.max(a.computer?.seenAt ?? 0, a.lastSeenAt ?? 0) || a.createdAt || 0} />}
          <span>{osName(a.computer)}</span>
        </>
      }
      onClick={() => open(a.id)}
      extra={ahead(refresh)}
    />
  );
}

function ComputerFace({ a, size }: { a: App; size: number }) {
  return a.host ? <ServerFace size={size} /> : <Avatar src={a.avatar} name={a.name} size={size} />;
}

/** want: asked from outside (the route's 凭据, 新建's credential), as "<what>:<count>": 凭据
 *  unfolded, a new one being added too. */
function ComputerDetail({ a, want = "" }: { a: App; want?: string }) {
  const qc = useQueryClient();
  const me = useMe().data;
  const owner = useApps().data?.logins.find((l) => ofWeb(l) && l.id === a.owner?.id);
  const gh = useQuery(githubQ).data?.bindings.find((b) => b.member === "local");
  const grant = useGrant(a);
  const [folders, setFolders] = useState(false);
  // A credential waiting on a person: 凭据 open, its card there (the needs above leave it out).
  const asks = useConfirms().some((c) => c.kind.startsWith("secret_"));
  const [sub, setSub] = useState<"" | "github" | "secrets">(want || (a.host && asks) ? "secrets" : "");
  const [adding, setAdding] = useState(want.startsWith("new"));
  const [wanted, setWanted] = useState(want);
  if (want !== wanted) (setWanted(want), want && (setSub("secrets"), setAdding(want.startsWith("new"))));
  const flip = (x: "github" | "secrets") => setSub((o) => (o === x ? "" : x));
  const face = useFacePick((b) => api.profile({ avatar: b }, a.id).then(() => qc.invalidateQueries({ queryKey: ["apps"] })));
  const hostFace = useFacePick((b) => api.serverFace(b), t("apps.serverFace"));
  const s = useSettings().data;
  const secrets = useQuery({ ...secretsQ, enabled: !!a.host && !!me?.host }).data?.secrets;
  const idle = s?.idleReap ?? "1h";
  const setIdle = (v: string) =>
    void api.putSettings({ idleReap: v }).then(
      (got) => qc.setQueryData(["settings"], got),
      (e) => toast(t("manage.idle"), { error: true, description: errText(e) }),
    );
  const m = a.computer;
  const may = !a.host && !!m?.grant && a.online;
  // Its accounts' quota (kumo, 2026-12-04): what was read there, read again as it opens.
  const machine = a.host ? "" : a.id;
  const quota = quotaAt(useQuota(), machine).length > 0;
  const refresh = useRefreshAt(machine, m?.agents);
  useEffect(() => void refresh(), [machine]); // eslint-disable-line react-hooks/exhaustive-deps
  return (
    <div className="flex flex-1 flex-col">
      <Head
        face={
          a.host ? (
            <Tip label={t("apps.serverFace")}>
              <button type="button" aria-label={t("apps.serverFace")} onClick={hostFace.open} className="group g-press grid shrink-0 rounded-full">
                <ServerFace size={40} over={<FaceChangeOver size={40} />} />
              </button>
            </Tip>
          ) : (
            <AvatarKey label={t("term.avatar")} onClick={face.open} src={a.avatar} name={a.name} size={40} />
          )
        }
        name={a.host ? "Iridium" : <Name id={a.id} name={a.name} />}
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
              <AgentLine key={x.agent} a={x.agent} on={!x.off} />
            ))}
          </AgentLines>
        )}
        {!a.host && m && (
          <Field label={t("apps.shell")}>
            {may ? <Switch label={t("apps.shell")} on={!!m.shell} onChange={(on) => void grant({ shell: on })} /> : <span className={m.shell ? "" : "text-ink-3"}>{m.shell ? t("manage.on") : t("manage.off")}</span>}
          </Field>
        )}
        {!a.host && m && (
          <Field label={t("manage.folders")}>
            <span className="min-w-0 truncate">{m.roots?.length ? m.roots.join("、") : t("grant.allFolders")}</span>
            {may && (
              <IconKey label={t("grant.addFolder")} onClick={() => setFolders(true)} className="size-7">
                <FolderOpen size={14} />
              </IconKey>
            )}
          </Field>
        )}
        {folders && m && <OpenFolder a={a} m={m} grant={grant} done={() => setFolders(false)} />}
      </Block>
      {/* Read there for the first time as it opens: slides open, pushing nothing at once. */}
      <div className={cn("grid transition-[grid-template-rows,opacity] duration-(--dur-3) ease-(--ease-out)", quota ? "grid-rows-[1fr] border-b border-edge" : "grid-rows-[0fr] opacity-0")}>
        <div className="min-h-0 overflow-hidden">
          <section className="flex flex-col py-2">
            <span className="pt-1 text-[11px] leading-4 text-ink-4">{t("quota.title")}</span>
            <MachineQuota machine={machine} className="px-2 pt-2 pb-1" />
          </section>
        </div>
      </div>
      <Block>
        {!a.host && m && (
          <Field label={t("manage.owner")}>
            <span className="min-w-0 truncate">{a.owner ? (owner?.name ?? a.owner.name) : <span className="text-ink-3">{t("manage.none")}</span>}</span>
            {me?.web && me.login && (
              <SecondKey onClick={() => void setOwner(qc, a.id, a.owner?.id === me.login ? { clear: true } : {})}>{a.owner?.id === me.login ? t("apps.notMine") : t("apps.mine")}</SecondKey>
            )}
          </Field>
        )}
        {a.host && me?.host && s && (
          <Field label={t("manage.idle")}>
            <Pills label={t("manage.idle")} value={idle} onChange={setIdle} options={[...new Set([...IDLE, idle])].map((v) => ({ value: v, label: idleName(v) }))} />
          </Field>
        )}
        {a.host && me?.host && (
          <>
            <Field label={t("manage.secrets")} onClick={() => flip("secrets")} open={sub === "secrets"}>
              {secrets?.length ? t("manage.count", { n: secrets.length }) : <span className="text-ink-3">{t("manage.none")}</span>}
            </Field>
            <Unfold open={sub === "secrets"}>
              <div className="flex flex-col gap-2">
                <SecretsPane adding={adding} done={() => setAdding(false)} />
                {!adding && (
                  <button type="button" onClick={() => setAdding(true)} className="g-press flex min-h-10 items-center gap-2 rounded-md px-2 text-left text-sm text-ink-2 hover:g-picked">
                    <Plus size={15} className="text-ink-3" />
                    {t("manage.newSecret")}
                  </button>
                )}
              </div>
            </Unfold>
          </>
        )}
        {a.host && (gh || me?.host) && (
          <>
            <Field label="GitHub" onClick={() => flip("github")} open={sub === "github"}>
              {gh ? (
                <GitHubWho login={gh.login} avatar={gh.avatar} />
              ) : (
                <span className="text-ink-3">{t("manage.unbound")}</span>
              )}
            </Field>
            <Unfold open={sub === "github"}>
              <GitHubFold member="local" mine={!!me?.host} />
            </Unfold>
          </>
        )}
      </Block>
      {!a.host && (
        <SureFoot label={t("apps.deleteComputer")} sure={t("term.revokeSure")} run={() => void revoke(qc, a.id, a.name)} />
      )}
    </div>
  );
}

// --- Agent ---

/** How long an idle agent is kept before it is stopped ("0" never). */
const IDLE = ["0", "30m", "1h", "4h"] as const;
const idleName = (v: string) => (v === "0" ? t("manage.off") : v === "30m" ? t("manage.minutes", { n: 30 }) : v.endsWith("h") ? t("manage.hours", { n: Number(v.slice(0, -1)) }) : v);

function AgentDetail({ a, computers }: { a: Agent; computers: App[] }) {
  const [role, setRole] = useState("");
  const [comp, setComp] = useState("");
  const roles = useRoles().filter((r) => r.agent === a);
  const me = useMe().data;
  const info = useAgents().data?.find((x) => x.agent === a);
  const s = useSettings().data;
  const qc = useQueryClient();
  const host = computers.find((c) => c.host)?.computer?.agents.find((x) => x.agent === a);
  const there = computers.filter((c) => c.computer?.agents.some((x) => x.agent === a));
  const mode = s?.modes?.[a] ?? "";
  const setMode = (v: string) =>
    void api.putSettings({ modes: { [a]: v } }).then(
      (got) => qc.setQueryData(["settings"], got),
      (e) => toast(t("manage.approval"), { error: true, description: errText(e) }),
    );
  return (
    <div className="flex flex-col">
      <Head
        face={
          <span className="grid size-10 place-items-center rounded-full g-disc">
            <Logo agent={a} size={20} />
          </span>
        }
        name={agentName(a)}
        figures={host?.version ? <span>{host.version}</span> : undefined}
      />
      {me?.host && s && info && info.modes.length > 1 && (
        <Block>
          <Field label={t("manage.approval")}>
            <span className="no-bar -my-1 min-w-0 overflow-x-auto overflow-y-hidden py-1 [&_button]:whitespace-nowrap">
              <Pills label={t("manage.approval")} value={mode} onChange={setMode} options={[{ value: "", label: t("manage.default") }, ...info.modes.map((m) => ({ value: m, label: modeName({ id: m }) }))]} />
            </span>
          </Field>
        </Block>
      )}
      {there.length > 0 && (
        <Block title={t("manage.computers")}>
          {there.map((c) => {
            const x = c.computer!.agents.find((y) => y.agent === a)!;
            const foldable = x.sync !== undefined || !!x.pathNeeded;
            const line = (
              <>
                {!c.host && <Seen online={c.online} at={Math.max(c.computer?.seenAt ?? 0, c.lastSeenAt ?? 0)} />}
                {x.version && <span>{x.version}</span>}
                <span>{osName(c.computer)}</span>
                <span className={cn("w-4 shrink-0 text-right", x.off ? "text-ink-4" : "text-ink-2")}>{x.off ? t("manage.off") : t("manage.on")}</span>
              </>
            );
            if (!foldable) return <FoldRow key={c.id} id={c.id} face={<ComputerFace a={c} size={FACE} />} name={<span className={cn(!c.host && !c.online && "text-ink-3")}>{c.host ? "Iridium" : c.name}</span>} line={line} />;
            return (
              <div key={c.id} className="flex flex-col">
                <FoldRow
                  id={c.id}
                  face={<ComputerFace a={c} size={FACE} />}
                  name={<span className={cn(!c.host && !c.online && "text-ink-3")}>{c.host ? "Iridium" : c.name}</span>}
                  line={line}
                  open={comp === c.id}
                  onClick={() => setComp(comp === c.id ? "" : c.id)}
                />
                <Unfold open={comp === c.id}>
                  <AgentComputerFold computer={c} agent={a} info={x} />
                </Unfold>
              </div>
            );
          })}
        </Block>
      )}
      <Block title={t("manage.roles")}>
          {roles.map((r) => (
            <div key={r.id} className="flex flex-col">
              <FoldRow id={r.id} face={<RoleFace role={r} size={FACE} />} name={r.name} line={<RoleLine role={r} at={placeOf(r)} className="truncate" />} open={role === r.id} onClick={() => setRole(role === r.id ? "" : r.id)} />
              <Unfold open={role === r.id}>
                <RoleFold role={r} gone={() => setRole("")} />
              </Unfold>
            </div>
          ))}
        <div className="flex flex-col">
          <FoldRow id={NEW_ROLE_HERE} face={<Draft size={FACE} />} name={<span className="text-ink-3">{t("role.new")}</span>} open={role === NEW_ROLE_HERE} onClick={() => setRole(role === NEW_ROLE_HERE ? "" : NEW_ROLE_HERE)} />
          <Unfold open={role === NEW_ROLE_HERE}>
            <NewRoleFold key={String(role === NEW_ROLE_HERE)} agent={a} made={(r: Role) => setRole(r.id)} />
          </Unfold>
        </div>
      </Block>
    </div>
  );
}

/** Per-computer agent settings unfolded under a computer row in AgentDetail: "sync new sessions"
 *  toggle (bidirectional with the host app) and, only when the local host app is neither connected
 *  nor auto-discovered, the manual install path fallback. */
function AgentComputerFold({ computer, agent, info }: { computer: App; agent: Agent; info: ExecAgent }) {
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
      const got = await api.putAgentConfig(computer.id, agent, { sync: next });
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
      const got = await api.putAgentConfig(computer.id, agent, { path: pathVal.trim() });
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
    <div className="flex flex-col pl-9 pr-1">
      {info.sync !== undefined && (
        <Field label={t("manage.syncNew")}>
          <Switch on={syncOn} disabled={savingSync} onChange={(v) => void toggleSync(v)} label={t("manage.syncNew")} />
        </Field>
      )}
      {info.pathNeeded && (
        <div className="flex flex-col gap-1.5 py-2 sm:flex-row sm:items-center sm:gap-3">
          <label htmlFor={`path-${computer.id}-${agent}`} className="shrink-0 text-sm whitespace-nowrap">
            {t("manage.desktopPath")}
          </label>
          <div className="flex min-w-0 flex-1 items-center gap-1.5 sm:justify-end">
            <input
              id={`path-${computer.id}-${agent}`}
              type="text"
              value={pathVal}
              disabled={savingPath}
              placeholder={t("manage.desktopPathPlaceholder")}
              onChange={(e) => setPathVal(e.target.value)}
              onKeyDown={(e) => e.key === "Enter" && void savePath()}
              className="h-8 min-w-0 flex-1 rounded-md bg-fill px-2.5 font-mono text-xs text-ink placeholder:text-ink-3 sm:max-w-[310px]"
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
    </div>
  );
}

