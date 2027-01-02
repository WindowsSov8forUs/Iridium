// The app's own page (docs/app.md "应用页面"; kumo, 2026-11-22):
//  - who (first launch with no servers): connect to an existing server, or open this computer's own Iridium.
//  - add (the rail's +): connect to a server by address or invite link, plus unauthenticated servers.
// Desktop App Settings have moved into the web Settings surface (web/src/appsettings.tsx).
import {
  ArrowRight,
  CircleArrowUp,
  Globe,
  LoaderCircle,
  Monitor,
  PencilLine,
  Ticket,
  Trash2,
} from "lucide-react";
import { Menu } from "@base-ui/react/menu";
import { type ReactNode, useEffect, useState } from "react";
import { Choice } from "../choice";
import { PlanetHead, PlanetPage, PlanetWords } from "../planet";
import { cn, MENU_ITEM, IconKey, IrMark, SureKey, Tip, usePointAnchor, MenuPortal } from "../ui";
import { ask, clipboardKeys, followTheme, onAnswer, whenReady } from "./bridge";
import { appLang, useWords, w } from "./words";
import { Fold, useFolding } from "./fold";
import { WinKeyPair } from "../winkey";
import { ServerPage } from "./connect";
import { Face, type Server } from "./serverface";
import { busyAfter, ranOut, waitFor, type Stage } from "./busy";

type State = {
  os?: string; // the app's system: darwin, windows, linux, android
  current?: string; // the server used last
  servers: Server[];
  server?: boolean; // this computer's local web server on
  serverError?: string; // e.g. "database-newer"
  beta?: boolean; // app Beta updates switch
  update?: string; // the app's update ready, for a restart (selfupdate.go); "": none
  updatePct?: number; // it downloading: how far
  updateError?: string; // its download, or putting it in place, failed
  updating?: boolean; // its restart pressed: being put in place
  theme?: string; // dark, light, auto
  lang?: string; // zh, en, ""
};

/** The app's own update, left of the close key: nothing, 下载中 37%, 重启以更新到 v…, or 更新失败. */
function UpdateKey({ st }: { st: State }) {
  const key = "g-press flex h-7 items-center gap-1 rounded-md px-2 text-xs font-medium text-ink-2 hover:g-picked hover:text-ink";
  if (st.updating)
    return (
      <span className="flex items-center gap-1 px-2 text-xs font-medium text-ink-3 tabular-nums">
        <LoaderCircle size={13} aria-hidden className="animate-spin" />
        {typeof st.updatePct === "number" ? w("更新中 {n}%", { n: st.updatePct }) : w("更新中")}
      </span>
    );
  if (st.update)
    return (
      <button type="button" className={key} onClick={() => ask("ir:update:restart")}>
        <CircleArrowUp size={13} aria-hidden />
        {w(st.os === "android" ? "下载 {v}" : "重启以更新到 {v}", { v: st.update })}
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

export type Note = {
  text: string;
  error?: boolean;
  server?: string;
  /** A login waiting on its page in the browser. */
  browser?: boolean;
};
type Part = "who" | "add";

function partOf(v: string): Part | null {
  if (v === "who" || v === "add") return v;
  return null;
}

const FADE = 160; // ms, out then in

export function Login({ initialView }: { initialView?: Part }) {
  useWords();
  const [st, setSt] = useState<State | null>(null);
  const [part, setPart] = useState<Part | null>(initialView ?? partOf(location.hash.replace(/^#/, "")));
  const [full, setFull] = useState(false); // the window maximised or full screen
  // Where the window's keys go and the room its own take at the top bar's left end
  // (internal/desktop/chrome.go pageChrome); null: an app of before (the keys at the right).
  const [chrome, setChrome] = useState<{ keys: string; inset: number } | null>(null);
  const [busy, setBusy] = useState(""); // a server being logged in to; "+" one typed; "local"
  const [stage, setStage] = useState<Stage>("asked");
  const [note, setNote] = useState<Note | null>(null);
  const [picked, setPicked] = useState(""); // a server with no login here, on its own page

  useEffect(() => {
    const stop = onAnswer((d) => {
      followTheme(d);
      if (typeof d.max === "boolean") setFull(d.max);
      const ch = d.chrome as { keys?: unknown; inset?: unknown } | undefined;
      if (ch && typeof ch === "object")
        setChrome({
          keys: typeof ch.keys === "string" ? ch.keys : "right",
          inset: typeof ch.inset === "number" ? ch.inset : 0,
        });
      if (typeof d.view === "string") {
        const p = partOf(d.view);
        if (p) (setNote(null), setPart(p), setPicked(""));
      }
      if (!Array.isArray(d.servers)) {
        const look: Partial<State> = {};
        if (typeof d.theme === "string") look.theme = d.theme;
        if (typeof d.lang === "string") look.lang = d.lang;
        if (Object.keys(look).length) setSt((s) => s && { ...s, ...look });
      }
      if (Array.isArray(d.servers)) {
        const s = d as unknown as State;
        setSt(s);
        setBusy((b) => busyAfter(b, s.servers));
        setNote((n) => {
          const of = n?.server ? s.servers.find((x) => x.url === n.server) : undefined;
          return n?.server && (!of || of.loggedIn) ? null : n;
        });
        setPart((p) => p ?? (s.servers.length === 0 || s.serverError === "database-newer" ? "who" : "add"));
      }
      if (typeof d.pick === "string") (setBusy(""), setNote(null), setPart("add"), setPicked(d.pick));
      const server = typeof d.server === "string" ? d.server : undefined;
      if (typeof d.number === "string" || typeof d.allow === "string" || typeof d.code === "string") {
        const text =
          typeof d.number === "string"
            ? w("在浏览器中选择 {n}", { n: d.number })
            : typeof d.allow === "string"
              ? w("在浏览器中允许")
              : w("在浏览器中核对代码 {code} 后允许", { code: String(d.code) });
        setNote({ text, server, browser: true });
        if (server) setBusy((b) => (b === "+" || b === "" ? server : b));
        setStage("code");
      }
      if (typeof d.done === "string") (setBusy(""), setNote(null));
      if (typeof d.error === "string") (setBusy(""), setNote({ text: d.error, error: true, server }));
    });
    whenReady(() => ask("ir:hello"));
    return stop;
  }, []);

  useEffect(() => {
    if (!busy) return;
    const t = setTimeout(() => {
      setBusy("");
      setNote({ text: ranOut(stage), error: true, server: busy === "+" || busy === "local" ? undefined : busy });
    }, waitFor(busy, stage));
    return () => clearTimeout(t);
  }, [busy, stage]);

  const go = (p: Part) => (setNote(null), setPart(p));
  const go2 = (cmd: "login" | "reach") => (to: string, key: string) => {
    if (!to || busy === "+" || busy === "local" || busy === to) return;
    setBusy(key);
    setStage("asked");
    setNote(null);
    if (!ask(`ir:${cmd}:${to}`)) (setBusy(""), setNote({ text: w("无法连接应用"), error: true }));
  };

  const login = go2("login");
  // A login waiting on the browser has the page to itself, with the way back there.
  const at = note?.browser ? note.server : picked;
  const server = st?.servers.find((s) => s.url === at && !s.loggedIn);

  // The window's keys at the top bar's right end, as the app has them (keys: right, close alone,
  // "" none: a Mac's own, at its top left).
  const winKeys = () => {
    const keys = chrome?.keys ?? "right";
    if (keys !== "right" && keys !== "close") return null;
    return (
      <WinKeyPair
        mac={st?.os === "darwin"}
        full={full}
        closeOnly={keys === "close"}
        ask={(v) => ask("ir:win:" + v)}
        labels={{
          min: w("最小化"),
          max: w("最大化"),
          restore: w("还原"),
          full: w("全屏"),
          unfull: w("退出全屏"),
          close: w("关闭"),
        }}
      />
    );
  };

  return (
    <div className="h-full bg-paper text-ink select-none [&_*:focus-visible]:outline-none">
      <PlanetPage
        zh={appLang() === "zh"}
        bar={(dots) => (
          <header data-app-drag className="fixed inset-x-0 top-0 z-10 flex h-12 items-center gap-2 pr-2 pl-4 text-[15px] font-semibold tracking-tight">
            {!!chrome?.inset && <span aria-hidden className="shrink-0" style={{ width: chrome.inset }} />}
            <IrMark size={20} className="text-ink" />
            <span className="flex-1">Iridium</span>
            {dots}
            {st && <UpdateKey st={st} />}
            {winKeys()}
          </header>
        )}
      >
        {st && part && (
          <Swap id={part === "add" && server ? server.url : part}>
            {part === "add" && server ? (
              <ServerPage
                s={server}
                phone={st.os === "android"}
                me={st.servers.find((s) => s.name)?.name ?? ""}
                note={note}
                busy={busy === server.url}
                login={() => login(server.url, server.url)}
                back={() => (setNote(null), setPicked(""))}
              />
            ) : part === "add" ? (
              <AddPage st={st} busy={busy} note={note} reach={go2("reach")} pick={(u) => (setNote(null), setPicked(u))} back={backOf(st, () => go("who"))} />
            ) : st.serverError === "database-newer" ? (
              <DatabaseNewer beta={st.beta} more={() => go("add")} />
            ) : (
              <FirstLaunch
                entering={busy === "local" || st.servers.some((s) => s.local && s.status === "启动中")}
                note={note}
                enter={() => {
                  setBusy("local");
                  setStage("asked");
                  setNote(null);
                  ask("ir:enter-local");
                }}
                more={() => go("add")}
              />
            )}
          </Swap>
        )}
      </PlanetPage>
    </div>
  );
}

/** 返回 on 添加服务器: to the first page while there is no server; on a phone, to the server used last
 *  (its first page is this one). */
function backOf(st: State, who: () => void): (() => void) | undefined {
  if (st.os !== "android") return st.servers.length === 0 ? who : undefined;
  const mine = st.servers.filter((s) => s.loggedIn);
  const to = mine.find((s) => s.url === st.current) ?? mine[0];
  return to && (() => ask("ir:open:" + to.url));
}

/** The part shown: when id changes, the old one fades out, then the new one fades in. */
function Swap({ id, children }: { id: string; children: ReactNode }) {
  const [shown, setShown] = useState({ id, children });
  const [out, setOut] = useState(false);
  useEffect(() => {
    if (id === shown.id) return setShown({ id, children });
    setOut(true);
    const t = setTimeout(() => (setShown({ id, children }), setOut(false)), FADE);
    return () => clearTimeout(t);
  }, [id, children]);
  return (
    <div
      key={shown.id}
      className={cn(
        "w-full transition-opacity ease-(--ease-out)",
        out ? "opacity-0" : "g-fade opacity-100",
      )}
      style={{ transitionDuration: `${FADE}ms` }}
    >
      {shown.children}
    </div>
  );
}

/** Local database was upgraded by a newer version: point to Updates without restarting the server. */
function DatabaseNewer({ beta, more }: { beta?: boolean; more: () => void }) {
  return (
    <>
      <PlanetHead
        title={w("本机数据已由更新的版本升级，请更新应用")}
        line={beta ? undefined : w("若数据来自测试版，请打开 Beta 更新")}
      />
      <Choice go={{ children: w("检查更新"), onClick: () => ask("ir:open-updates") }} />
      <PlanetWords onClick={more}>{w("连接已有服务器")}</PlanetWords>
    </>
  );
}

/** First launch with no servers configured: connect to an existing server or open this computer. */
function FirstLaunch({
  entering,
  note,
  enter,
  more,
}: {
  entering: boolean;
  note: Note | null;
  enter: () => void;
  more: () => void;
}) {
  return (
    <>
      <PlanetHead title={w("开始使用 Iridium")} />
      <Choice go={{ children: w("打开本机"), onClick: enter, busy: entering }} />
      <PlanetWords onClick={more} disabled={entering}>
        {w("连接已有服务器")}
      </PlanetWords>
      <Fold state={note && !note.server ? "in" : "out"}>
        <p className={cn("m-0 pt-2.5 text-xs", note?.error ? "text-err" : "text-ink-3")}>{note?.text}</p>
      </Fold>
    </>
  );
}

function Heading({ children, className }: { children: ReactNode; className?: string }) {
  return <h2 className={cn("m-0 px-2.5 pt-2 pb-1 text-xs font-medium text-ink-3", className)}>{children}</h2>;
}

function Row({
  icon,
  title,
  sub,
  end,
  onClick,
  onContextMenu,
  tone,
}: {
  icon: ReactNode;
  title: ReactNode;
  sub?: ReactNode;
  end?: ReactNode;
  onClick?: () => void;
  onContextMenu?: (e: React.MouseEvent) => void;
  tone?: string;
}) {
  const body = (
    <>
      <span className="grid size-9 shrink-0 place-items-center">{icon}</span>
      <span className="flex min-w-0 flex-1 flex-col">
        <span className={cn("truncate text-sm font-medium", tone)}>{title}</span>
        {sub !== undefined && <span className="truncate text-xs text-ink-3">{sub}</span>}
      </span>
    </>
  );
  return (
    <div onContextMenu={onContextMenu} className={cn("group flex min-h-13 items-center gap-1 rounded-md pr-2", onClick && "hover:g-picked")}>
      {onClick ? (
        <button type="button" onClick={onClick} className="g-press flex min-w-0 flex-1 items-center gap-3 py-2 pl-2 text-left">
          {body}
        </button>
      ) : (
        <span className="flex min-w-0 flex-1 items-center gap-3 py-2 pl-2">{body}</span>
      )}
      {end && <span className="flex shrink-0 items-center gap-2">{end}</span>}
    </div>
  );
}

const DOT = {
  on: "var(--plus)",
  none: "var(--ink-4)",
};

function Lamp({ color }: { color: string }) {
  return <span className="mr-1.5 inline-block size-1.5 rounded-full align-middle" style={{ background: color }} />;
}

function TitleField({ s, done }: { s: Server; done: () => void }) {
  const [text, setText] = useState(s.title ?? "");
  const save = () => {
    ask("ir:title:" + JSON.stringify({ url: s.url, title: text.trim() }));
    done();
  };
  return (
    <input
      autoFocus
      value={text}
      onChange={(e) => setText(e.target.value)}
      onKeyDown={(e) => {
        clipboardKeys(e, setText);
        if (e.key === "Enter") save();
        else if (e.key === "Escape") done();
      }}
      onBlur={save}
      placeholder={s.host}
      maxLength={40}
      className="no-ring h-7 w-full min-w-0 rounded-sm g-field px-1.5 text-sm font-medium select-text"
    />
  );
}

type MenuAction = { icon: ReactNode; label: string; sure?: string; run: () => void };

function useServerMenu() {
  const [at, setAt] = useState<{ url: string; x: number; y: number } | null>(null);
  const [renaming, setRenaming] = useState("");
  const anchor = usePointAnchor(at ? { x: at.x, y: at.y } : null);
  const open = (s: Server) => (e: React.MouseEvent) => {
    e.preventDefault();
    setAt({ url: s.url, x: e.clientX, y: e.clientY });
  };
  const menu = (extra: (url: string) => MenuAction[]) => (
    <Menu.Root open={!!at} onOpenChange={(o) => !o && setAt(null)}>
      <MenuPortal>
        <Menu.Positioner anchor={anchor} side="bottom" align="start" sideOffset={2} className="z-50">
          <Menu.Popup className="g-unfold glass thick float min-w-40 rounded-lg p-1.5 text-ink outline-none">
            {at && (
              <>
                <Menu.Item
                  className={MENU_ITEM}
                  onClick={() => {
                    const u = at.url;
                    setAt(null);
                    setRenaming(u);
                  }}
                >
                  <PencilLine size={15} className="text-ink-3" />
                  <span>{w("编辑名称")}</span>
                </Menu.Item>
                {extra(at.url).map((item) => (
                  <Menu.Item
                    key={item.label}
                    className={cn(MENU_ITEM, item.sure && "text-err")}
                    onClick={() => {
                      setAt(null);
                      item.run();
                    }}
                  >
                    <span className={item.sure ? "text-err" : "text-ink-3"}>{item.icon}</span>
                    <span>{item.label}</span>
                  </Menu.Item>
                ))}
              </>
            )}
          </Menu.Popup>
        </Menu.Positioner>
      </MenuPortal>
    </Menu.Root>
  );
  return { open, menu, renaming, stopRenaming: () => setRenaming("") };
}

/** The servers under AddPage: those not logged in to; on a phone, which has no rail to press them in,
 *  all of them. */
function Servers({
  st,
  busy,
  note,
  pick,
}: {
  st: State;
  busy: string;
  note: Note | null;
  pick: (url: string) => void;
}) {
  const menu = useServerMenu();
  const mineOf = (url: string) => (note?.server === url ? note : null);
  const phone = st.os === "android";
  const items = st.servers.filter((s) => !s.local && (phone || !s.loggedIn));
  const rows = useFolding(items, (s) => s.url);
  if (rows.length === 0) return null;
  return (
    <>
      <Heading>{w(phone ? "服务器" : "未登录")}</Heading>
      {rows.map(({ item: s, key, state }) => {
        const mine = mineOf(s.url);
        const naming = menu.renaming === s.url;
        return (
          <Fold key={key} state={state}>
            <Row
              icon={<Face s={s} />}
              title={naming ? <TitleField s={s} done={menu.stopRenaming} /> : s.title || s.host}
              onContextMenu={menu.open(s)}
              sub={
                mine ? (
                  <span className={mine.error ? "text-err" : undefined}>{w(mine.text)}</span>
                ) : (
                  <>
                    <Lamp color={s.loggedIn || s.ask?.state === "allowed" ? DOT.on : DOT.none} />
                    {s.loggedIn ? s.host : w(!s.ask ? "未登录" : s.ask.state === "allowed" ? "已连接" : s.ask.state === "denied" ? "已拒绝" : "申请中")}
                  </>
                )
              }
              onClick={naming ? undefined : () => (s.loggedIn ? ask("ir:open:" + s.url) : pick(s.url))}
              end={
                busy === s.url ? (
                  <LoaderCircle size={16} className="mr-1.5 animate-spin text-ink-3" />
                ) : (
                  <span className={cn(!phone && "opacity-0 transition-opacity duration-(--dur-1) group-hover:opacity-100 focus-within:opacity-100")}>
                    <SureKey label={w("移除")} sure={w("确认移除")} run={() => ask("ir:remove:" + s.url)} className="size-7">
                      <Trash2 size={14} />
                    </SureKey>
                  </span>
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

/** 添加服务器 (the rail's +). */
function AddPage({
  st,
  busy,
  note,
  reach,
  pick,
  back,
}: {
  st: State;
  busy: string;
  note: Note | null;
  reach: (to: string, key: string) => void;
  pick: (url: string) => void;
  back?: () => void;
}) {
  return (
    <>
      <PlanetHead title={w("添加服务器")} />
      <AddField st={st} busy={busy} login={reach} />
      <Fold state={note && !note.server ? "in" : "out"}>
        <p className={cn("m-0 pt-2.5 text-xs", note?.error ? "text-err" : "text-ink-3")}>{note?.text}</p>
      </Fold>
      <div className="-mx-2.5 mt-5 flex flex-col">
        <Servers st={st} busy={busy} note={note} pick={pick} />
      </div>
      {back && (
        <PlanetWords onClick={back}>{w("返回")}</PlanetWords>
      )}
    </>
  );
}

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
      className="flex h-11.5 items-center gap-2 rounded-[14px] pr-1.5 pl-3.5 shadow-[inset_0_0_0_1px_var(--edge)] transition-shadow focus-within:shadow-[inset_0_0_0_1px_color-mix(in_oklch,var(--ink)_40%,transparent)]"
      onSubmit={(e) => (e.preventDefault(), go(v))}
    >
      <span className="grid size-5 shrink-0 place-items-center text-ink-3">{invite ? <Ticket size={16} /> : <Globe size={16} />}</span>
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
      {busy === "+" ? (
        <span className="grid size-9 shrink-0 place-items-center">
          <LoaderCircle size={16} className="animate-spin text-ink-3" />
        </span>
      ) : !v && !st.server && st.os !== "android" ? (
        <IconKey
          label={w("添加此电脑")}
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => ask("ir:server:on")}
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
          className={cn(
            "g-press grid size-9 shrink-0 place-items-center rounded-lg transition-opacity",
            v ? "g-picked text-ink" : "text-ink-3 opacity-45",
          )}
        >
          <ArrowRight size={16} />
        </button>
      )}
    </form>
  );
}
