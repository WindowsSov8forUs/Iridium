// The app's own page (docs/app.md "应用页面"; kumo, 2026-11-22), a small upright window, an
// ordinary one. One part shown at a time; the one leaving fades out, then the one coming fades in.
//  - who (the first start): a face, a name, 开始: this computer's own Iridium.
//  - 设置 (the rail's gear; Neon-ir #266, otae-c 2026-12-07): 此电脑 and 授权操作 (each Iridium logged
//    in to) at the left, the one chosen at the right; narrow, one at a time.
//  - 此电脑: 外观 and 🎮, 语言, 缩放 (the app's, every Iridium's page the same), 本机服务, 服务器栏显示
//    此电脑, 公网访问, 更新.
//  - one Iridium's: 授权操作, 名字 (this computer's there), 命令行, 自动允许请求, 文件夹, 移除服务器.
// A part is drawn once its state is there, never before.
import {
  ArrowRight,
  CircleArrowUp,
  ChevronLeft,
  ChevronRight,
  Copy,
  PencilLine,
  EyeOff,
  FolderPlus,
  Globe,
  LoaderCircle,
  Minus,
  Monitor,
  Moon,
  Pause,
  Play,
  Plus,
  Sun,
  Ticket,
  Trash2,
  UserRound,
} from "lucide-react";
import { Menu } from "@base-ui/react/menu";
import { type ReactNode, useEffect, useRef, useState } from "react";
import { Crop } from "../profile";
import { cn, MENU_ITEM, FaceChangeOver, IconKey, IrMark, SureKey, Switch, Tip, useMedia, usePointAnchor, MenuPortal } from "../ui";
import { Segmented } from "../me";
import { ask, clipboardKeys, followTheme, onAnswer, whenReady } from "./bridge";
import { useWords, w } from "./words";
import { Fold, useFolding } from "./fold";
import { WinKeyPair } from "../winkey";
import { busyAfter, ranOut, waitFor, type Stage } from "./busy";

type Link = { up: boolean; rtt?: number; since: string };
type Server = {
  url: string;
  host: string;
  loggedIn: boolean;
  name?: string;
  title?: string; // its name in the app, given on its page
  avatar?: string; // who one is there: their face
  face?: string; // the Iridium's own (GET /v1/internal/face), a data: URL; none: not set
  local?: boolean;
  status?: string; // this computer's own: 运行中, 启动中…
  joined?: boolean;
  shell?: boolean;
  roots?: string[];
  link?: Link;
  said?: string;
  computer?: string; // this computer's name there (what it pairs by): its own, else the host name
  nameNote?: string; // a rename there refused: 已被占用, 不能用
  alwaysAllow?: boolean; // 自动允许请求: what it asks for here allowed, not asked
};
type Me = { name?: string; avatar?: string };
type State = {
  os?: string; // the app's system: darwin, windows, linux
  servers: Server[];
  current?: string; // the Iridium the window in front shows
  me?: Me;
  sysName?: string;
  server?: boolean;
  public?: boolean;
  publicAddress?: string;
  hideLocal?: boolean; // 此电脑 hidden here (the tray's 此电脑 › 隐藏)
  hostName?: string; // this computer's host name: a name at an Iridium that has none of its own
  update?: string; // the app's update ready, for a restart (selfupdate.go); "": none
  updatePct?: number; // it downloading: how far
  updateError?: string; // its download, or putting it in place, failed
  updating?: boolean; // its restart pressed: being put in place
  notice?: string; // what a look for an update came to: 已是最新
  beta?: boolean; // this computer's Iridium's Beta 更新 (config update.beta), the app's own update with it
  theme?: string; // the app's: dark, light, auto ("" none chosen: auto)
  fun?: boolean; // 风味装饰, the app's
  lang?: string; // the pages' language, the app's; "": each its own
  zoom?: number; // the pages' zoom
  version?: string; // the app's
};
/** The app's own update, left of the close key: nothing, 下载中 37%, 重启以更新到 v…, or 更新失败
 *  (pressed: looked for again). */
function UpdateKey({ st }: { st: State }) {
  const key = "g-press flex h-7 items-center gap-1 rounded-md px-2 text-xs font-medium text-ink-2 hover:g-picked hover:text-ink";
  if (st.updating) return <span className="flex items-center gap-1 px-2 text-xs font-medium text-ink-3 tabular-nums"><LoaderCircle size={13} aria-hidden className="animate-spin" />{typeof st.updatePct === "number" ? w("更新中 {n}%", { n: st.updatePct }) : w("更新中")}</span>;
  if (st.update)
    return (
      <button type="button" className={key} onClick={() => ask("ir:update:restart")}>
        <CircleArrowUp size={13} aria-hidden />
        {w("重启以更新到 {v}", { v: st.update })}
      </button>
    );
  if (typeof st.updatePct === "number")
    return <span className="px-2 text-xs font-medium text-ink-3 tabular-nums">{w("下载中 {n}%", { n: st.updatePct })}</span>;
  if (st.updateError)
    return (
      <Tip label={st.updateError} side="bottom">
        <button type="button" className={cn(key, "text-ink-3")} onClick={() => ask("ir:update")}>
          {w("更新失败")}
        </button>
      </Tip>
    );
  return null;
}

type Note = { text: string; error?: boolean; server?: string };
/** local: 设置 (the list; wide, 此电脑 beside it); here: 此电脑's page alone (narrow). */
type Part = "who" | "add" | "local" | "here" | { server: string };

/** The part the app asks for (internal/desktop/mainwin.go showHome): who, add, local,
 *  grant:<address>; null: none said. */
function partOf(v: string): Part | null {
  if (v === "who" || v === "add" || v === "local") return v;
  if (v.startsWith("grant:")) return { server: v.slice(6) };
  return null;
}

const FADE = 160; // ms, out then in

export function Login() {
  useWords();
  const [st, setSt] = useState<State | null>(null);
  const [part, setPart] = useState<Part | null>(
    partOf(location.hash.replace(/^#/, "")),
  );
  const [full, setFull] = useState(false); // the window maximised or full screen
  const [me, setMe] = useState<Me>({});
  const [busy, setBusy] = useState(""); // a server being logged in to; "+" one typed; "local"
  // How far the wait is (busy.ts): it ends by its time if nothing answers it.
  const [stage, setStage] = useState<Stage>("asked");
  const [note, setNote] = useState<Note | null>(null);

  useEffect(() => {
    const stop = onAnswer((d) => {
      followTheme(d);
      if (typeof d.max === "boolean") setFull(d.max);
      if (typeof d.view === "string") {
        const p = partOf(d.view);
        if (p) (setNote(null), setPart(p));
      }
      // The app's 外观, 🎮, 语言 changed elsewhere (another Iridium's page; gui.go setLook).
      if (!Array.isArray(d.servers)) {
        const look: Partial<State> = {};
        if (typeof d.theme === "string") look.theme = d.theme;
        if (typeof d.fun === "boolean") look.fun = d.fun;
        if (typeof d.lang === "string") look.lang = d.lang;
        if (Object.keys(look).length) setSt((s) => s && { ...s, ...look });
      }
      if (Array.isArray(d.servers)) {
        const s = d as unknown as State;
        setSt(s);
        // A server removed while its login waited: its wait gone with it (gui.go stopLogin).
        // Kept, it held every later 连接 back with nothing shown (StarFreedomX, 2026-11-23).
        // Logged in by now (its "done" lost, or come another way): the wait over too, its code
        // with it (busy.ts).
        setBusy((b) => busyAfter(b, s.servers));
        setNote((n) => {
          const of = n?.server ? s.servers.find((x) => x.url === n.server) : undefined;
          return n?.server && (!of || of.loggedIn) ? null : n;
        });
        if (s.me) setMe((m) => ({ ...s.me, ...m }));
        setPart((p) => p ?? (s.servers.length === 0 ? "who" : "add"));
      }
      const server = typeof d.server === "string" ? d.server : undefined;
      // The number to pick in the browser (number matching); none to pick (allow: its browser on
      // this network, one key); an Iridium from before: its code.
      if (typeof d.number === "string" || typeof d.allow === "string" || typeof d.code === "string") {
        const text = typeof d.number === "string" ? w("在浏览器中选择 {n}", { n: d.number }) : typeof d.allow === "string" ? w("在浏览器中允许") : w("在浏览器中核对代码 {code} 后允许", { code: String(d.code) });
        setNote({ text, server });
        // An address typed is in the list now: its wait is its row's, the field put away. One
        // the app began (an Iridium's window at its login page, gui.go needlogin) spins its row too.
        if (server) setBusy((b) => (b === "+" || b === "" ? server : b));
        setStage("code");
      }
      // Logged in (gui.go "done"): the wait over, its spinner and its code gone (kumo,
      // 2026-11-22: it spun on, and the next 添加服务器 spun before anything was typed).
      if (typeof d.done === "string") (setBusy(""), setNote(null));
      if (typeof d.error === "string")
        (setBusy(""), setNote({ text: d.error, error: true, server }));
    });
    whenReady(() => ask("ir:hello"));
    return stop;
  }, []);

  // A wait nothing answers ends by its time (busy.ts), said where its code would be.
  useEffect(() => {
    if (!busy) return;
    const t = setTimeout(() => {
      setBusy("");
      setNote({ text: ranOut(stage), error: true, server: busy === "+" || busy === "local" ? undefined : busy });
    }, waitFor(busy, stage));
    return () => clearTimeout(t);
  }, [busy, stage]);

  const go = (p: Part) => (setNote(null), setPart(p));
  // 本机与授权 in two columns when there is room (820 points and more), else one at a time.
  const wide = useMedia("(min-width: 820px)");
  const granted = st?.servers.filter((s) => !s.local && s.loggedIn) ?? [];
  // The Iridium shown at the right: the one asked for (#grant:), else the first.
  const asked = part && typeof part === "object" ? part.server : undefined;
  const chosen = granted.some((s) => s.url === asked) ? asked : granted[0]?.url;
  const login = (to: string, key: string) => {
    // A login waiting in the browser gives way to a new one (login.go: one at a time); an
    // address still being checked, or the same one again, does not.
    if (!to || busy === "+" || busy === "local" || busy === to) return;
    setBusy(key);
    setStage("asked");
    setNote(null);
    if (!ask("ir:login:" + to))
      (setBusy(""), setNote({ text: w("无法连接应用"), error: true }));
  };
  const keepMe = (m: Me) => (setMe(m), ask("ir:me:" + JSON.stringify(m)));

  return (
    <div className="h-full bg-paper text-ink select-none [&_*:focus-visible]:outline-none">
      {/* The window's top bar, as an Iridium's page's (no title bar on any system: kumo,
          2026-11-22): the part's name at the left (the mark too on the first page, which has no
          rail beside it), the window's keys at the right, the window dragged by it. */}
      <header
        data-app-drag
        className="fixed inset-x-0 top-0 z-10 flex h-12 items-center gap-1.5 bg-paper pr-2 pl-4 text-sm font-semibold tracking-tight"
      >
        {part === "who" && <IrMark size={15} className="text-ink" />}
        <span className="flex-1">
          {part === "who"
            ? "Iridium"
            : part === "add"
              ? w("添加服务器")
              : part
                ? w("设置")
                : ""}
        </span>
        {st && <UpdateKey st={st} />}
        <WinKeyPair
          mac={st?.os === "darwin"}
          full={full}
          ask={(v) => ask("ir:win:" + v)}
        />
      </header>
      <main
        className={cn(
          "no-bar flex h-full flex-col items-center overflow-y-auto",
          part === "who" && "justify-center",
          part === "add" && "w-full",
        )}
      >
        {st && part && (
          <Swap id={wide && part !== "who" && part !== "add" ? "local" : typeof part === "object" ? "s:" + part.server : part}>
            {part === "add" ? (
              <AddPage
                st={st}
                busy={busy}
                note={note}
                login={login}
                back={st.servers.length === 0 ? () => go("who") : undefined}
              />
            ) : wide && part !== "who" ? (
              // 设置, wide (Neon-ir #266, otae-c 2026-12-07): 此电脑 and 授权操作 at the left, the one
              // chosen there at the right, whole.
              <div className="grid w-[min(calc(920px*var(--s)),calc(100vw-48px))] grid-cols-[calc(260px*var(--s))_minmax(0,1fr)] gap-8 pt-16 pb-6">
                <Nav st={st} shown={typeof part === "object" && chosen ? chosen : "here"} open={go} />
                <div className="flex min-w-0 flex-col">
                  {typeof part === "object" && chosen ? (
                    <ServerPage s={st.servers.find((s) => s.url === chosen)} host={st.hostName} />
                  ) : (
                    <HerePage st={st} note={note} />
                  )}
                </div>
              </div>
            ) : (
              <div
                className={cn(
                  "flex w-[min(calc(420px*var(--s)),calc(100vw-24px))] flex-col",
                  part === "who" ? "py-16" : "pt-16 pb-6",
                )}
              >
                {part === "who" ? (
                  <Who
                    me={me}
                    setMe={setMe}
                    keepMe={keepMe}
                    sysName={st.sysName ?? ""}
                    entering={
                      busy === "local" ||
                      st.servers.some((s) => s.local && s.status === "启动中")
                    }
                    note={note}
                    enter={() => {
                      setBusy("local");
                      setStage("asked");
                      setNote(null);
                      ask(
                        "ir:enter:" +
                          JSON.stringify({
                            ...me,
                            name: me.name?.trim() || st.sysName,
                          }),
                      );
                    }}
                    more={() => (
                      keepMe({ ...me, name: me.name?.trim() ?? "" }),
                      go("add")
                    )}
                  />
                ) : part === "local" ? (
                  <Nav st={st} open={go} />
                ) : part === "here" ? (
                  <HerePage st={st} note={note} back={() => go("local")} />
                ) : (
                  <ServerPage
                    s={st.servers.find((s) => s.url === part.server)}
                    back={() => go("local")}
                    host={st.hostName}
                  />
                )}
              </div>
            )}
          </Swap>
        )}
      </main>
    </div>
  );
}

/** The part shown: when id changes, the old one fades out, then the new one fades in. */
function Swap({ id, children }: { id: string; children: ReactNode }) {
  const [shown, setShown] = useState({ id, children });
  const [out, setOut] = useState(false);
  useEffect(() => {
    if (id === shown.id) return setShown({ id, children });
    setOut(true);
    const t = setTimeout(
      () => (setShown({ id, children }), setOut(false)),
      FADE,
    );
    return () => clearTimeout(t);
  }, [id, children]);
  return (
    <div
      key={shown.id}
      className={cn(
        "flex w-full flex-col items-center transition-opacity ease-(--ease-out)",
        out ? "opacity-0" : "g-fade opacity-100",
      )}
      style={{ transitionDuration: `${FADE}ms` }}
    >
      {shown.children}
    </div>
  );
}

function Who({
  me,
  setMe,
  keepMe,
  sysName,
  entering,
  note,
  enter,
  more,
}: {
  me: Me;
  setMe: (m: Me) => void;
  keepMe: (m: Me) => void;
  sysName: string;
  entering: boolean;
  note: Note | null;
  enter: () => void;
  more: () => void;
}) {
  const [picture, setPicture] = useState<string | null>(null);
  const file = useRef<HTMLInputElement>(null);
  const drop = () =>
    setPicture((old) => (old && URL.revokeObjectURL(old), null));
  return (
    <>
      <div className="flex flex-col items-center gap-4 pb-6">
        <button
          type="button"
          aria-label={w("头像")}
          onClick={() => file.current?.click()}
          className="group g-press relative grid size-22 place-items-center overflow-hidden rounded-full g-disc text-ink-3"
        >
          {me.avatar ? (
            <img
              src={me.avatar}
              alt=""
              draggable={false}
              className="size-full object-cover"
            />
          ) : (
            <UserRound size={44} strokeWidth={1.5} />
          )}
          <FaceChangeOver size={88} />
        </button>
        <input
          ref={file}
          type="file"
          accept="image/*"
          hidden
          onChange={(e) => {
            const f = e.target.files?.[0];
            if (f)
              setPicture(
                (old) => (
                  old && URL.revokeObjectURL(old),
                  URL.createObjectURL(f)
                ),
              );
            e.target.value = "";
          }}
        />
        <Fold state={picture ? "in" : "out"}>
          {picture && (
            <Crop
              src={picture}
              onCancel={drop}
              onDone={(blob) => {
                const r = new FileReader();
                r.onload = () => (
                  keepMe({ ...me, avatar: String(r.result) }),
                  drop()
                );
                r.readAsDataURL(blob);
              }}
            />
          )}
        </Fold>
        <form
          className="flex w-full flex-col gap-2"
          onSubmit={(e) => (e.preventDefault(), !entering && enter())}
        >
          <input
            value={me.name ?? ""}
            onChange={(e) => setMe({ ...me, name: e.target.value })}
            onBlur={() => keepMe(me)}
            onKeyDown={(e) =>
              clipboardKeys(e, (v) => setMe({ ...me, name: v }))
            }
            placeholder={sysName || w("名字")}
            aria-label={w("名字")}
            spellCheck={false}
            autoComplete="name"
            className="h-10 rounded-lg g-field px-3 text-center text-sm outline-none select-text placeholder:text-ink-3"
          />
          <button
            type="submit"
            disabled={entering}
            className="g-press flex h-10 items-center justify-center gap-2 rounded-lg bg-ink text-sm font-medium text-paper disabled:opacity-80"
          >
            {entering && <LoaderCircle size={15} className="animate-spin" />}
            {w("开始")}
          </button>
        </form>
        <Fold state={note && !note.server ? "in" : "out"}>
          <p
            className={cn(
              "m-0 text-center text-xs",
              note?.error ? "text-err" : "text-ink-3",
            )}
          >
            {note?.text}
          </p>
        </Fold>
      </div>
      <Row
        icon={<Plus size={16} />}
        title={w("添加服务器")}
        onClick={more}
        end={<ChevronRight size={16} className="text-ink-3" />}
      />
    </>
  );
}

/** A row of the app's lists: a face or an icon, a name, a second line, what is at its right. The
 *  rows are all of one height (docs/前端设计规范.md "行高一致"). */
function Row({
  icon,
  title,
  sub,
  end,
  onClick,
  onContextMenu,
  tone,
  active,
}: {
  icon: ReactNode;
  title: ReactNode;
  sub?: ReactNode;
  end?: ReactNode;
  onClick?: () => void;
  onContextMenu?: (e: React.MouseEvent) => void;
  tone?: string;
  active?: boolean; // the one shown beside the list
}) {
  const body = (
    <>
      <span className="grid size-9 shrink-0 place-items-center">{icon}</span>
      <span className="flex min-w-0 flex-1 flex-col">
        <span className={cn("truncate text-sm font-medium", tone)}>
          {title}
        </span>
        {sub !== undefined && (
          <span className="truncate text-xs text-ink-3">{sub}</span>
        )}
      </span>
    </>
  );
  return (
    <div
      onContextMenu={onContextMenu}
      className={cn(
        "group flex min-h-13 items-center gap-1 rounded-md pr-2",
        onClick && "hover:g-picked",
        active && "g-picked-in",
      )}
    >
      {onClick ? (
        <button
          type="button"
          onClick={onClick}
          className="g-press flex min-w-0 flex-1 items-center gap-3 py-2 pl-2 text-left"
        >
          {body}
        </button>
      ) : (
        <span className="flex min-w-0 flex-1 items-center gap-3 py-2 pl-2">
          {body}
        </span>
      )}
      {end && <span className="flex shrink-0 items-center gap-2">{end}</span>}
    </div>
  );
}

const DOT = {
  on: "var(--plus)",
  slow: "var(--need)",
  away: "var(--err)",
  none: "var(--ink-4)",
};

/** Why the join's name was refused there (已被占用, 不能用), if it was: it asks no more till the
 *  name is changed. "": not refused. */
const nameRefused = (s: Server) => (s.joined && /^名字(已被占用|不能用)/.exec(s.said ?? "")?.[1]) || "";

/** A join's link as its row says it: a lamp and its words. */
function linkOf(s: Server): { dot: string; text: string } {
  if (!s.joined) return { dot: DOT.none, text: w("未授权") };
  if (nameRefused(s) && !s.link?.up) return { dot: DOT.away, text: w("名字" + nameRefused(s)) };
  const l = s.link;
  if (l?.up)
    return { dot: DOT.on, text: l.rtt ? w("已连接 {n} ms", { n: l.rtt }) : w("已连接") };
  // No record of it yet (just granted, the runtime starting), or one without a time: 连接中.
  const since = l ? Date.parse(l.since) : NaN;
  const mins = since > 0 ? Math.floor((Date.now() - since) / 60000) : 0;
  if (mins < 1) return { dot: DOT.slow, text: w("连接中") };
  return {
    dot: DOT.away,
    text:
      mins < 60 ? w("断开 {n} 分钟", { n: mins }) : w("断开 {n} 小时", { n: Math.floor(mins / 60) }),
  };
}

function Lamp({ color }: { color: string }) {
  return (
    <span
      className="mr-1.5 inline-block size-1.5 rounded-full align-middle"
      style={{ background: color }}
    />
  );
}

function Face({ s, size = 36 }: { s: Server; size?: number }) {
  // The Iridium's own face (GET /v1/internal/face, set in its 应用管理), not who one is there (kumo,
  // 2026-11-23: as a game's server list, the server's picture, the name one's own): round; none
  // set, Iridium's mark in the circle. No mark on a face set here: every one is an Iridium.
  // None set: its name's first letter in a grey circle, as the app's rail draws it.
  if (!s.face)
    return (
      <span
        className="grid shrink-0 place-items-center rounded-full g-disc font-semibold text-ink-2"
        style={{ width: size, height: size, fontSize: size * 0.4 }}
      >
        {[...(s.title || s.host)][0]?.toUpperCase()}
      </span>
    );
  return (
    <img
      src={s.face}
      alt=""
      draggable={false}
      className="shrink-0 rounded-full object-cover"
      style={{ width: size, height: size }}
    />
  );
}

/** Who one is on an Iridium (its page told the app): its face and name, in that Iridium's own page
 *  of the picker. */
function Account({ s }: { s: Server }) {
  if (!s.loggedIn || !s.name) return null;
  return (
    <span className="flex min-w-0 items-center gap-1.5">
      {s.avatar ? (
        <img
          src={s.avatar}
          alt=""
          draggable={false}
          className="size-4 shrink-0 rounded-full object-cover"
        />
      ) : null}
      <span className="truncate">{s.name}</span>
    </span>
  );
}

/** The picker's list: 此电脑, each Iridium, 添加服务器. */
function Servers({
  mode,
  st,
  busy,
  note,
  login,
  back,
}: {
  /** add: 添加服务器 (the rail's +): the field, and those not logged in to, to log in;
   *  local: 本机与授权's 此电脑 (the rail's foot). Those logged in to are the rail's. */
  mode: "add" | "local";
  st: State;
  busy: string;
  note: Note | null;
  login: (to: string, key: string) => void;
  back?: () => void;
}) {
  const local = st.servers.find((s) => s.local);
  const remote =
    mode === "add"
      ? st.servers.filter((s) => !s.local && (!s.loggedIn || busy === s.url))
      : [];
  const rows = useFolding(remote, (s) => s.url);
  const on = !!local && st.server !== false;
  const mineOf = (url?: string) =>
    note && url && note.server === url ? note : null;
  const localNote = mineOf(local?.url);
  const menu = useServerMenu();

  return (
    <>
      {back && (
        <button
          type="button"
          onClick={back}
          className="g-press mb-2 flex items-center gap-1 self-start rounded-md px-1 py-1 text-sm text-ink-2 hover:text-ink"
        >
          <ChevronLeft size={16} />
          {w("返回")}
        </button>
      )}

      {mode === "local" && <Heading>{w("此电脑")}</Heading>}
      <Fold state={mode === "local" ? "in" : "out"}>
        {/* 此电脑 (kumo, 2026-11-22): one row. Its lamp and state, the public address after it; at
          its right two keys, no switches: 公网访问 (lit when on) and run or stop. Stopping, and
          closing the public address, are pressed twice (docs/前端设计规范.md "确认在原处"). */}
        <Row
          icon={
            <span className="grid size-9 place-items-center rounded-full g-disc text-ink-2">
              <Monitor size={16} />
            </span>
          }
          title={w("此电脑")}
          sub={
            localNote ? (
              <span className={localNote.error ? "text-err" : undefined}>
                {w(localNote.text)}
              </span>
            ) : (
              <>
                <Lamp
                  color={
                    !on
                      ? DOT.none
                      : (local?.status ?? "运行中") === "运行中"
                        ? DOT.on
                        : DOT.slow
                  }
                />
                {w(on ? (local?.status ?? "运行中") : "已停止")}
                {on && st.public && st.publicAddress
                    ? " · " + st.publicAddress.replace(/^https?:\/\//, "")
                    : ""}
              </>
            )
          }
          onClick={local && on ? () => ask("ir:open:" + local.url) : undefined}
          end={
            <>
              {/* 公网访问 (docs/public.md "桌面应用"): lit when on; pressed, this computer's page
                  at 管理 › Iridium with it unfolded, where it is turned on or off. */}
              {on && (
                <IconKey
                  label={w("公网访问")}
                  onClick={() => ask("ir:public:show")}
                  className={st.public ? "text-plus hover:text-plus" : "text-ink-4"}
                >
                  <Globe size={16} />
                </IconKey>
              )}
              {on ? (
                <SureKey
                  label={w("停止")}
                  sure={w("确认停止")}
                  run={() => ask("ir:server:off")}
                >
                  <Pause size={15} />
                </SureKey>
              ) : (
                <IconKey label={w("启动")} onClick={() => ask("ir:server:on")}>
                  <Play size={15} />
                </IconKey>
              )}
            </>
          }
        />
        {/* In the rail or not (Config.HideLocal; the tray's 此电脑 › 隐藏): nothing of it stops. */}
        <Fold state={local ? "in" : "out"}>
          <Row
            icon={
              <span className="grid size-9 place-items-center text-ink-2">
                <EyeOff size={16} />
              </span>
            }
            title={<span className="font-normal">{w("在左侧栏显示此电脑")}</span>}
            end={
              <Switch
                label={w("在左侧栏显示此电脑")}
                on={!st.hideLocal}
                onChange={(v) => ask("ir:hidelocal:" + (v ? "off" : "on"))}
              />
            }
          />
        </Fold>
      </Fold>
      {mode === "add" && rows.length > 0 && <Heading>{w("未登录")}</Heading>}
      {rows.map(({ item: s, key, state }) => {
        const mine = mineOf(s.url);
        const naming = menu.renaming === s.url;
        return (
          <Fold key={key} state={state}>
            <Row
              icon={<Face s={s} />}
              title={
                naming ? (
                  <TitleField s={s} done={menu.stopRenaming} />
                ) : (
                  s.title || s.host
                )
              }
              onContextMenu={menu.open(s)}
              sub={
                mine ? (
                  <span className={mine.error ? "text-err" : undefined}>
                    {w(mine.text)}
                  </span>
                ) : (
                  <>
                    <Lamp color={s.loggedIn ? DOT.on : DOT.none} />
                    {s.loggedIn ? s.host : w("未登录")}
                  </>
                )
              }
              onClick={
                naming
                  ? undefined
                  : () =>
                      s.loggedIn ? ask("ir:open:" + s.url) : login(s.url, s.url)
              }
              end={
                busy === s.url ? (
                  <LoaderCircle
                    size={16}
                    className="mr-1.5 animate-spin text-ink-3"
                  />
                ) : (
                  <>
                    {/* 移除: there as the row is pointed at (the app's window is a computer's). */}
                    <span className="opacity-0 transition-opacity duration-(--dur-1) group-hover:opacity-100 focus-within:opacity-100">
                      <SureKey
                        label={w("移除")}
                        sure={w("确认移除")}
                        run={() => ask("ir:remove:" + s.url)}
                        className="size-7"
                      >
                        <Trash2 size={14} />
                      </SureKey>
                    </span>
                  </>
                )
              }
            />
          </Fold>
        );
      })}

      {menu.menu((url) => [
        {
          icon: <Trash2 size={15} />,
          label: w("移除"),
          sure: w("确认移除"),
          run: () => ask("ir:remove:" + url),
        },
      ])}
    </>
  );
}

/** 添加服务器 (the rail's +; otae-c, 霓虹, 2026-11-26): Iridium's mark, still, over a field for
 *  an address or an invite link (no code band: it is the game's alone, kumo, 2026-12-07), in the middle of the page; what came of it under the field; those
 *  in the list not logged in to under that, to log in. */
function AddPage({
  st,
  busy,
  note,
  login,
  back,
}: {
  st: State;
  busy: string;
  note: Note | null;
  login: (to: string, key: string) => void;
  back?: () => void;
}) {
  return (
    <div className="flex min-h-full w-full flex-col items-center px-6 pt-12 pb-8">
      <div className="flex h-[clamp(120px,30vh,260px)] w-full shrink-0 items-end justify-center pb-10">
        <IrMark size={44} className="text-ink" />
      </div>
      <div className="flex w-full max-w-115 flex-col">
        <AddField st={st} busy={busy} login={login} />
        <Fold state={note && !note.server ? "in" : "out"}>
          <p
            className={cn(
              "m-0 px-4 pt-2 text-center text-xs",
              note?.error ? "text-err" : "text-ink-3",
            )}
          >
            {note?.text}
          </p>
        </Fold>
        <div className="mt-6 flex flex-col">
          <Servers mode="add" st={st} busy={busy} note={note} login={login} />
        </div>
        {back && (
          <button
            type="button"
            onClick={back}
            className="g-press mt-4 flex items-center gap-1 self-center rounded-md px-2 py-1 text-sm text-ink-3 hover:text-ink"
          >
            <ChevronLeft size={16} />
            {w("返回")}
          </button>
        )}
      </div>
    </div>
  );
}

/** The field of 添加服务器: one card 48 points high, as the composer's. Its mark says what is in
 *  it (an invite link, an address); its key at the right connects, as Enter does; a paste is
 *  handled as it lands. No field waits with the focus in it (kumo, 2026-11-22). Empty, with 此电脑
 *  hidden, its key brings 此电脑 back. */
function AddField({
  st,
  busy,
  login,
}: {
  st: State;
  busy: string;
  login: (to: string, key: string) => void;
}) {
  const [address, setAddress] = useState("");
  useEffect(() => {
    if (busy === "") setAddress("");
  }, [busy]);
  const v = address.trim();
  const invite = /\/_ir\/join/.test(v);
  const go = (to: string) => to && login(to, "+");
  return (
    <form
      className="flex h-12 items-center gap-2 rounded-xl border border-edge bg-paper pr-1.5 pl-3.5 shadow-[0_1px_3px_rgb(0_0_0/0.05)] transition-[border-color] focus-within:border-ink-4"
      onSubmit={(e) => (e.preventDefault(), go(v))}
    >
      <span className="grid size-5 shrink-0 place-items-center text-ink-3">
        {invite ? <Ticket size={16} /> : <Globe size={16} />}
      </span>
      <input
        value={address}
        onChange={(e) => setAddress(e.target.value)}
        onPaste={(e) => {
          const p = e.clipboardData.getData("text").trim();
          if (!p) return;
          e.preventDefault();
          setAddress(p);
          go(p);
        }}
        onKeyDown={(e) => {
          clipboardKeys(e, (x) => (setAddress(x), x.trim() && go(x.trim())));
          if (e.key === "Escape") setAddress("");
        }}
        placeholder={w("服务器地址或邀请链接")}
        aria-label={w("服务器地址或邀请链接")}
        spellCheck={false}
        autoCapitalize="off"
        autoComplete="url"
        className="h-full min-w-0 flex-1 bg-transparent text-sm outline-none select-text placeholder:text-ink-3"
      />
      {/* Pressed, the field keeps the focus: it would go, and the key with it. */}
      {busy === "+" ? (
        <span className="grid size-9 shrink-0 place-items-center">
          <LoaderCircle size={16} className="animate-spin text-ink-3" />
        </span>
      ) : !v && st.hideLocal ? (
        <IconKey
          label={w("添加此电脑")}
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => ask("ir:hidelocal:off")}
          className="size-9 rounded-lg"
        >
          <Monitor size={16} />
        </IconKey>
      ) : (
        <button
          type="submit"
          aria-label={w("连接")}
          disabled={!v}
          onMouseDown={(e) => e.preventDefault()}
          className="g-press grid size-9 shrink-0 place-items-center rounded-lg bg-ink text-paper transition-opacity disabled:opacity-25"
        >
          <ArrowRight size={16} />
        </button>
      )}
    </form>
  );
}

/** The name an Iridium goes by in this app (its windows' titles, the task bar's, the tray's; kumo,
 *  2026-11-23): pressed, a field. The app's alone, so any Iridium's, of any version; its page's own
 *  top left (appkey.tsx AppName) sets the same. Empty: its address. */
function Retitle({ s }: { s: Server }) {
  const [editing, setEditing] = useState(false);
  if (editing) return <TitleField s={s} done={() => setEditing(false)} />;
  return (
    <button
      type="button"
      aria-label={w("编辑名称")}
      onClick={() => setEditing(true)}
      className="-mx-1 max-w-full truncate rounded-sm px-1 text-left hover:g-picked"
    >
      {s.title || s.host}
    </button>
  );
}

/** The field an Iridium's name here is typed in: Enter or leaving keeps it, Esc does not. */
function TitleField({ s, done }: { s: Server; done: () => void }) {
  return (
    <NameField
      value={s.title ?? ""}
      hint={s.host}
      max={40}
      label={w("编辑名称")}
      done={done}
      keep={(t) => ask("ir:title:" + JSON.stringify({ url: s.url, title: t }))}
    />
  );
}

/** A name typed in place: Enter or leaving keeps it (keep, when changed), Esc does not. */
function NameField({
  value,
  hint,
  max,
  label,
  done,
  keep,
  className,
}: {
  value: string;
  hint?: string;
  max: number;
  label: string;
  done: () => void;
  keep: (v: string) => void;
  className?: string;
}) {
  const [v, setV] = useState(value);
  const ended = useRef(false);
  const end = (kept: boolean) => {
    if (ended.current) return;
    ended.current = true;
    done();
    const t = v.trim();
    if (kept && t !== value) keep(t);
  };
  return (
    <input
      autoFocus
      value={v}
      maxLength={max}
      placeholder={hint}
      aria-label={label}
      spellCheck={false}
      onFocus={(e) => e.currentTarget.select()}
      onChange={(e) => setV(e.target.value)}
      onBlur={() => end(true)}
      onClick={(e) => e.stopPropagation()}
      onKeyDown={(e) => {
        if (e.nativeEvent.isComposing || e.keyCode === 229) return;
        if (e.key === "Enter") end(true);
        else if (e.key === "Escape") end(false);
        else clipboardKeys(e, setV);
      }}
      className={cn(
        "h-7 w-full min-w-0 rounded-md g-field px-1.5 text-sm font-medium outline-none select-text placeholder:text-ink-3",
        className,
      )}
    />
  );
}

/** This computer's name at s (what it pairs by there; kumo, 2026-12-06): pressed, typed in
 *  place; the host name when it has none of its own. */
function ComputerName({ s, host }: { s: Server; host?: string }) {
  const [editing, setEditing] = useState(false);
  const name = s.computer || host || "";
  if (editing)
    return (
      <NameField
        value={name}
        hint={host}
        max={12}
        label={w("编辑名字")}
        done={() => setEditing(false)}
        keep={(v) => ask("ir:computer:" + JSON.stringify({ url: s.url, name: v }))}
        className="w-32 text-right"
      />
    );
  return (
    <button
      type="button"
      aria-label={w("编辑名字")}
      onClick={() => setEditing(true)}
      className="-mx-1 max-w-32 truncate rounded-sm px-1 text-sm text-ink-2 hover:g-picked"
    >
      {name}
    </button>
  );
}

type MenuEntry = {
  icon: ReactNode;
  label: string;
  run: () => void;
  sure?: string;
};

/** A row's menu at the pointer, on a right click (kumo, 2026-11-23): what one changes of an
 *  Iridium here; 编辑名称 first. One at a time, for the lists of the picker. */
function useServerMenu() {
  const [at, setAt] = useState<{ url: string; x: number; y: number } | null>(
    null,
  );
  const [renaming, setRenaming] = useState<string | null>(null);
  const [armed, setArmed] = useState<string>();
  const anchor = usePointAnchor(at && { x: at.x, y: at.y });
  return {
    renaming,
    stopRenaming: () => setRenaming(null),
    open: (s: Server) => (e: React.MouseEvent) => {
      e.preventDefault();
      setArmed(undefined);
      setAt({ url: s.url, x: e.clientX, y: e.clientY });
    },
    menu: (items: (s: string) => MenuEntry[]) => (
      <Menu.Root open={at !== null} onOpenChange={(o) => !o && setAt(null)}>
        <MenuPortal>
          <Menu.Positioner
            anchor={anchor}
            side="bottom"
            align="start"
            sideOffset={4}
            collisionPadding={8}
            className="z-50"
          >
            <Menu.Popup
              finalFocus={false}
              className="g-unfold glass thick float min-w-40 rounded-lg p-1.5 text-ink outline-none"
            >
              {at &&
                ([] as MenuEntry[])
                  .concat(
                    {
                      icon: <PencilLine size={15} />,
                      label: w("编辑名称"),
                      run: () => setRenaming(at.url),
                    },
                    items(at.url),
                  )
                  .map((it) => {
                    const asks = !!it.sure && armed !== it.label;
                    const red = !!it.sure && armed === it.label;
                    return (
                      <Menu.Item
                        key={it.label}
                        closeOnClick={!asks}
                        onClick={asks ? () => setArmed(it.label) : it.run}
                        className={cn(
                          MENU_ITEM,
                          red && "text-err",
                        )}
                      >
                        <span className={red ? "text-err" : "text-ink-2"}>
                          {it.icon}
                        </span>
                        {red ? it.sure : it.label}
                      </Menu.Item>
                    );
                  })}
            </Menu.Popup>
          </Menu.Positioner>
        </MenuPortal>
      </Menu.Root>
    ),
  };
}

/** A list's title in a popover, as the web app's (create.tsx). */
function Heading({
  children,
  className,
}: {
  children: ReactNode;
  className?: string;
}) {
  return (
    <p className={cn("m-0 px-2.5 pt-1.5 pb-1 text-xs text-ink-3", className)}>
      {children}
    </p>
  );
}

/** 设置's left (Neon-ir #266, otae-c 2026-12-07): 此电脑, then 授权操作 (each Iridium logged in to,
 *  its link). shown: the one beside it (wide); none: one at a time. */
function Nav({ st, shown, open }: { st: State; shown?: string; open: (p: Part) => void }) {
  const rows = useFolding(
    st.servers.filter((s) => !s.local && s.loggedIn),
    (s) => s.url,
  );
  const menu = useServerMenu();
  const local = st.servers.find((s) => s.local);
  const on = !!local && st.server !== false;
  const status = on ? (local?.status ?? "运行中") : "已停止";
  return (
    <div className="flex min-h-[calc(100vh-88px)] min-w-0 flex-col">
      <Row
        active={shown === "here"}
        onClick={() => open("here")}
        icon={<IrMark size={36} ground="var(--ink)" round />}
        title={w("此电脑")}
        sub={
          <>
            <Lamp color={!on ? DOT.none : status === "运行中" ? DOT.on : DOT.slow} />
            {w(status)}
          </>
        }
        end={shown === undefined ? <ChevronRight size={16} className="text-ink-3" /> : undefined}
      />
      <Fold state={rows.length ? "in" : "out"}>
        <Heading className="mt-3">{w("授权操作")}</Heading>
        {rows.map(({ item: s, key, state }) => {
          const l = linkOf(s);
          return (
            <Fold key={key} state={state}>
              <Row
                active={shown === s.url}
                onClick={() => open({ server: s.url })}
                icon={<Face s={s} />}
                title={menu.renaming === s.url ? <TitleField s={s} done={menu.stopRenaming} /> : s.title || s.host}
                onContextMenu={menu.open(s)}
                sub={
                  <>
                    <Lamp color={l.dot} />
                    {l.text}
                  </>
                }
                end={shown === undefined ? <ChevronRight size={16} className="text-ink-3" /> : undefined}
              />
            </Fold>
          );
        })}
      </Fold>
      {menu.menu(() => [])}
    </div>
  );
}

/** A row of a page of 设置: its name (and a line under it) at the left, what changes it at the
 *  right; all of one height (docs/前端设计规范.md "行高一致"). */
function SetRow({ label, sub, children }: { label: ReactNode; sub?: ReactNode; children?: ReactNode }) {
  return (
    <div className="flex min-h-13 items-center gap-3 px-2.5">
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="truncate text-sm">{label}</span>
        {sub !== undefined && <span className="truncate text-xs text-ink-3">{sub}</span>}
      </span>
      {children !== undefined && <span className="flex shrink-0 items-center gap-2">{children}</span>}
    </div>
  );
}

/** A key in words, pressed twice where it ends something (docs/前端设计规范.md "确认在原处"). */
function WordKey({ label, sure, run, danger }: { label: string; sure?: string; run: () => void; danger?: boolean }) {
  const [armed, setArmed] = useState(false);
  useEffect(() => {
    if (!armed) return;
    const t = setTimeout(() => setArmed(false), 4000);
    return () => clearTimeout(t);
  }, [armed]);
  return (
    <button
      type="button"
      onClick={() => (sure && !armed ? setArmed(true) : (setArmed(false), run()))}
      onBlur={() => setArmed(false)}
      className={cn(
        "g-press h-7 rounded-md px-2.5 text-sm",
        danger || armed ? "text-err hover:g-picked" : "bg-fill text-ink-2 hover:text-ink",
      )}
    >
      {armed ? sure : label}
    </button>
  );
}

/** The page's head: a face or a mark, a name, a line under it. */
function PageHead({ icon, title, sub, back }: { icon?: ReactNode; title: ReactNode; sub?: ReactNode; back?: () => void }) {
  return (
    <>
      {back && (
        <button
          type="button"
          onClick={back}
          className="g-press mb-2 flex items-center gap-1 self-start rounded-md px-1 py-1 text-sm text-ink-2 hover:text-ink"
        >
          <ChevronLeft size={16} />
          {w("返回")}
        </button>
      )}
      <div className="mb-2 flex min-h-13 items-center gap-3 px-2.5">
        {icon}
        <span className="flex min-w-0 flex-1 flex-col">
          <span className="truncate text-base font-semibold">{title}</span>
          {sub && <span className="truncate text-xs text-ink-3">{sub}</span>}
        </span>
      </div>
    </>
  );
}

/** 此电脑 (Neon-ir #266): the app's own settings (外观 and 🎮, 语言: every Iridium's page in it the
 *  same; 缩放), this computer's Iridium (本机服务, in the rail or not, 公网访问), Beta 更新 (this
 *  computer's Iridium's, which the app's own update follows; kumo #595) and 更新. */
function HerePage({ st, note, back }: { st: State; note: Note | null; back?: () => void }) {
  const local = st.servers.find((s) => s.local);
  const on = !!local && st.server !== false;
  const status = on ? (local?.status ?? "运行中") : "已停止";
  const theme = st.theme === "dark" || st.theme === "light" ? st.theme : "auto";
  const lang = st.lang === "zh" || st.lang === "en" ? st.lang : navigator.language.toLowerCase().startsWith("zh") ? "zh" : "en";
  const address = st.publicAddress?.replace(/^https?:\/\//, "");
  // 检查更新 pressed: 检查中 till the app answers (its state again: 已是最新, or what it found).
  const [looking, setLooking] = useState(false);
  useEffect(() => setLooking(false), [st]);
  const mine = note && local && note.server === local.url ? note : null;
  return (
    <>
      <PageHead title={w("此电脑")} sub={st.hostName} back={back} />
      <SetRow label={w("外观")}>
        <Segmented
          label={w("外观")}
          value={theme}
          onChange={(v) => ask("ir:theme:" + v)}
          items={[
            { v: "light", label: w("浅色"), icon: <Sun size={15} /> },
            { v: "dark", label: w("深色"), icon: <Moon size={15} /> },
            { v: "auto", label: w("跟随系统"), icon: <Monitor size={15} /> },
          ]}
        />
      </SetRow>
      {/* A row of its own with a switch, as the pages' settings have it (kumo, 2ab1faa6). */}
      <SetRow label={w("风味装饰")}>
        <Switch on={!!st.fun} onChange={(v) => ask("ir:fun:" + (v ? "1" : "0"))} label={w("风味装饰")} />
      </SetRow>
      <SetRow label={w("语言")}>
        <Segmented
          label={w("语言")}
          value={lang}
          onChange={(v) => ask("ir:lang:" + v)}
          items={[
            { v: "zh", label: w("中文"), icon: <span className="text-[13px]">中</span> },
            { v: "en", label: "English", icon: <span className="text-xs font-medium">EN</span> },
          ]}
        />
      </SetRow>
      <SetRow label={w("本机服务")} sub={mine ? <span className={mine.error ? "text-err" : undefined}>{w(mine.text)}</span> : undefined}>
        <span className="text-sm text-ink-2">
          <Lamp color={!on ? DOT.none : status === "运行中" ? DOT.on : DOT.slow} />
          {w(status)}
        </span>
        {on ? <WordKey label={w("停止")} sure={w("确认停止")} run={() => ask("ir:server:off")} /> : <WordKey label={w("启动")} run={() => ask("ir:server:on")} />}
      </SetRow>
      {local && (
        <SetRow label={w("服务器栏显示此电脑")}>
          <Switch label={w("服务器栏显示此电脑")} on={!st.hideLocal} onChange={(v) => ask("ir:hidelocal:" + (v ? "off" : "on"))} />
        </SetRow>
      )}
      {/* 公网访问 (docs/public.md "桌面应用"): its address, copied as pressed; turned on or off by
          ir public; its details on this computer's page. */}
      {on && (
        <SetRow label={w("公网访问")}>
          {st.public && address ? (
            <>
              <span className="max-w-48 truncate font-mono text-xs text-ink-2">{address}</span>
              <IconKey label={w("复制地址")} onClick={() => ask("ir:copy:" + st.publicAddress)}>
                <Copy size={14} />
              </IconKey>
            </>
          ) : (
            <span className="text-sm text-ink-3">{w("未开启")}</span>
          )}
          <IconKey label={w("详情")} onClick={() => ask("ir:public:show")}>
            <Globe size={15} />
          </IconKey>
        </SetRow>
      )}
      <SetRow label={w("缩放")}>
        <IconKey label={w("缩小")} onClick={() => ask("ir:zoom:out")}>
          <Minus size={15} />
        </IconKey>
        <button type="button" aria-label={w("实际大小")} onClick={() => ask("ir:zoom:reset")} className="g-press w-11 rounded-md text-center text-sm text-ink-2 tabular-nums hover:text-ink">
          {Math.round((st.zoom ?? 1) * 100)}%
        </button>
        <IconKey label={w("放大")} onClick={() => ask("ir:zoom:in")}>
          <Plus size={15} />
        </IconKey>
      </SetRow>
      {/* Turned, the app looks for its update again at once (检查中 till it answers). */}
      <SetRow label={w("Beta 更新")}>
        <Switch label={w("Beta 更新")} on={!!st.beta} onChange={(v) => (setLooking(true), ask("ir:beta:" + (v ? "on" : "off")))} />
      </SetRow>
      {/* 检查更新 a key that looks so (otae-c #1113: 已是最新 was pressed to look, and nobody knew). */}
      <SetRow label={w("更新")} sub={st.version && <span className="tabular-nums">Iridium App {st.version}</span>}>
        {st.updating ? (
          <span className="flex items-center gap-1.5 text-sm text-ink-3 tabular-nums">
            <LoaderCircle size={14} aria-hidden className="animate-spin" />
            {typeof st.updatePct === "number" ? w("更新中 {n}%", { n: st.updatePct }) : w("更新中")}
          </span>
        ) : st.update ? (
          <WordKey label={w("重启以更新到 {v}", { v: st.update })} run={() => ask("ir:update:restart")} />
        ) : typeof st.updatePct === "number" ? (
          <span className="text-sm text-ink-3 tabular-nums">{w("下载中 {n}%", { n: st.updatePct })}</span>
        ) : st.updateError ? (
          <Tip label={st.updateError}>
            <button type="button" className="g-press text-sm text-err" onClick={() => ask("ir:update")}>
              {w("更新失败")}
            </button>
          </Tip>
        ) : looking ? (
          <span className="flex items-center gap-1.5 text-sm text-ink-3">
            <LoaderCircle size={14} aria-hidden className="animate-spin" />
            {w("检查中")}
          </span>
        ) : st.notice === "已是最新" ? (
          <span className="text-sm text-ink-3">{w("已是最新")}</span>
        ) : (
          <WordKey label={w("检查更新")} run={() => (setLooking(true), ask("ir:update"))} />
        )}
      </SetRow>
    </>
  );
}

/** One Iridium's page of 设置 (Neon-ir #266): 授权操作, then what it may do here (名字, 命令行,
 *  自动允许请求, 文件夹); 移除服务器 at its foot. */
function ServerPage({
  s,
  back,
  host,
}: {
  s?: Server;
  back?: () => void; // none: beside the list (wide), no 返回
  host?: string; // this computer's host name
}) {
  if (!s) return null;
  const terms = (t: object) => ask("ir:terms:" + JSON.stringify({ url: s.url, ...t }));
  const roots = s.roots ?? [];
  const l = linkOf(s);
  return (
    <>
      <PageHead
        icon={<Face s={s} size={40} />}
        title={<Retitle s={s} />}
        sub={
          <>
            <Lamp color={l.dot} />
            {s.host} · {l.text}
          </>
        }
        back={back}
      />
      {s.loggedIn && s.name && (
        <SetRow label={w("登录身份")}>
          <span className="max-w-40 text-sm text-ink-2">
            <Account s={s} />
          </span>
        </SetRow>
      )}
      <SetRow label={w("授权操作")} sub={w("允许在这台电脑上操作")}>
        <Switch label={w("授权操作")} on={!!s.joined} onChange={(v) => terms({ joined: v })} />
      </SetRow>
      <Fold state={s.joined ? "in" : "out"}>
        <SetRow
          label={w("名字")}
          sub={s.nameNote || nameRefused(s) ? <span className="text-err">{w(s.nameNote || nameRefused(s))}</span> : w("这台电脑在那边的名字")}
        >
          <ComputerName s={s} host={host} />
        </SetRow>
        <SetRow label={w("命令行")} sub={w("执行命令、打开终端")}>
          <Switch label={w("命令行")} on={!!s.shell} onChange={(v) => terms({ shell: v })} />
        </SetRow>
        <SetRow label={w("自动允许请求")} sub={w("不再逐个确认")}>
          <Switch label={w("自动允许请求")} on={!!s.alwaysAllow} onChange={(v) => terms({ alwaysAllow: v })} />
        </SetRow>
        <Heading className="mt-3">{w("文件夹")}</Heading>
        {roots.length === 0 && <SetRow label={<span className="text-ink-2">{w("全部文件夹")}</span>} />}
        {roots.map((r) => (
          <SetRow key={r} label={<span className="font-mono text-xs text-ink-2">{r}</span>}>
            <SureKey
              label={w("移除")}
              sure={w("确认移除")}
              run={() => (roots.length > 1 ? terms({ roots: roots.filter((x) => x !== r) }) : terms({ all: true }))}
              className="size-7"
            >
              <Trash2 size={14} />
            </SureKey>
          </SetRow>
        ))}
        <button
          type="button"
          onClick={() => ask("ir:pickroot:" + s.url)}
          className="g-press flex min-h-11 items-center gap-1.5 self-start rounded-md px-2.5 text-sm text-ink-2 hover:text-ink"
        >
          <FolderPlus size={15} />
          {w("添加文件夹")}
        </button>
      </Fold>
      <div className="mt-8 flex justify-end">
        <WordKey label={w("移除服务器")} sure={w("确认移除")} danger run={() => ask("ir:remove:" + s.url)} />
      </div>
    </>
  );
}
