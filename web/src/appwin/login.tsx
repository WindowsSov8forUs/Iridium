// The app's own page (docs/app.md "应用页面"; kumo, 2026-11-22):
//  - who (first launch with no servers): connect to an existing server, or open this computer's own Iridium.
//  - add (the rail's +): connect to a server by address or invite link, plus unauthenticated servers.
// Desktop App Settings have moved into the web Settings surface (web/src/appsettings.tsx).
import {
  ArrowRight,
  ChevronLeft,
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
import { cn, MENU_ITEM, IconKey, IrMark, SureKey, Tip, usePointAnchor, MenuPortal } from "../ui";
import { ask, clipboardKeys, followTheme, onAnswer, whenReady } from "./bridge";
import { useWords, w } from "./words";
import { Fold, useFolding } from "./fold";
import { WinKeyPair } from "../winkey";
import { busyAfter, ranOut, waitFor, type Stage } from "./busy";

type Server = {
  url: string;
  host: string;
  loggedIn: boolean;
  title?: string; // its name in the app, given on its page
  face?: string; // the Iridium's own (GET /v1/internal/face), a data: URL; none: not set
  local?: boolean;
  status?: string; // this computer's own: 运行中, 启动中…
};
type State = {
  os?: string; // the app's system: darwin, windows, linux
  servers: Server[];
  hideLocal?: boolean; // 此电脑 hidden in the rail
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
type Part = "who" | "add";

function partOf(v: string): Part | null {
  if (v === "who" || v === "add") return v;
  return null;
}

const FADE = 160; // ms, out then in

export function Login() {
  useWords();
  const [st, setSt] = useState<State | null>(null);
  const [part, setPart] = useState<Part | null>(partOf(location.hash.replace(/^#/, "")));
  const [full, setFull] = useState(false); // the window maximised or full screen
  const [busy, setBusy] = useState(""); // a server being logged in to; "+" one typed; "local"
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
        setPart((p) => p ?? (s.servers.length === 0 ? "who" : "add"));
      }
      const server = typeof d.server === "string" ? d.server : undefined;
      if (typeof d.number === "string" || typeof d.allow === "string" || typeof d.code === "string") {
        const text =
          typeof d.number === "string"
            ? w("在浏览器中选择 {n}", { n: d.number })
            : typeof d.allow === "string"
              ? w("在浏览器中允许")
              : w("在浏览器中核对代码 {code} 后允许", { code: String(d.code) });
        setNote({ text, server });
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
  const login = (to: string, key: string) => {
    if (!to || busy === "+" || busy === "local" || busy === to) return;
    setBusy(key);
    setStage("asked");
    setNote(null);
    if (!ask("ir:login:" + to)) (setBusy(""), setNote({ text: w("无法连接应用"), error: true }));
  };

  return (
    <div className="h-full bg-paper text-ink select-none [&_*:focus-visible]:outline-none">
      <header
        data-app-drag
        className="fixed inset-x-0 top-0 z-10 flex h-12 items-center gap-1.5 bg-paper pr-2 pl-4 text-sm font-semibold tracking-tight"
      >
        {part === "who" && <IrMark size={15} className="text-ink" />}
        <span className="flex-1">{part === "who" ? "Iridium" : part === "add" ? w("添加服务器") : ""}</span>
        {st && <UpdateKey st={st} />}
        <WinKeyPair
          mac={st?.os === "darwin"}
          full={full}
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
      </header>
      <main
        className={cn(
          "no-bar flex h-full flex-col items-center overflow-y-auto",
          part === "who" && "justify-center",
          part === "add" && "w-full",
        )}
      >
        {st && part && (
          <Swap id={part}>
            {part === "add" ? (
              <AddPage
                st={st}
                busy={busy}
                note={note}
                login={login}
                back={st.servers.length === 0 ? () => go("who") : undefined}
              />
            ) : (
              <div className="flex w-[min(calc(420px*var(--s)),calc(100vw-24px))] flex-col py-16">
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
    const t = setTimeout(() => (setShown({ id, children }), setOut(false)), FADE);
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
    <div className="flex flex-col items-center gap-6 py-4 text-center">
      <div className="g-picked grid size-16 place-items-center rounded-2xl text-ink">
        <IrMark size={30} />
      </div>
      <h1 className="m-0 text-[20px] font-semibold tracking-tight text-ink">Iridium</h1>
      <Choice
        no={{ children: w("连接已有服务器"), onClick: more, disabled: entering }}
        go={{ children: w("打开本机"), onClick: enter, busy: entering }}
      />
      <Fold state={note && !note.server ? "in" : "out"}>
        <p className={cn("m-0 text-center text-xs", note?.error ? "text-err" : "text-ink-3")}>{note?.text}</p>
      </Fold>
    </div>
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

function Face({ s, size = 36 }: { s: Server; size?: number }) {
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
    <img src={s.face} alt="" draggable={false} className="shrink-0 rounded-full object-cover" style={{ width: size, height: size }} />
  );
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

/** Unauthenticated servers list under AddPage. */
function UnauthServers({
  st,
  busy,
  note,
  login,
}: {
  st: State;
  busy: string;
  note: Note | null;
  login: (to: string, key: string) => void;
}) {
  const menu = useServerMenu();
  const mineOf = (url: string) => (note?.server === url ? note : null);
  const items = st.servers.filter((s) => !s.local && !s.loggedIn);
  const rows = useFolding(items, (s) => s.url);
  if (rows.length === 0) return null;
  return (
    <>
      <Heading>{w("未登录")}</Heading>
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
                    <Lamp color={s.loggedIn ? DOT.on : DOT.none} />
                    {s.loggedIn ? s.host : w("未登录")}
                  </>
                )
              }
              onClick={naming ? undefined : () => (s.loggedIn ? ask("ir:open:" + s.url) : login(s.url, s.url))}
              end={
                busy === s.url ? (
                  <LoaderCircle size={16} className="mr-1.5 animate-spin text-ink-3" />
                ) : (
                  <span className="opacity-0 transition-opacity duration-(--dur-1) group-hover:opacity-100 focus-within:opacity-100">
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
          <p className={cn("m-0 px-4 pt-2 text-center text-xs", note?.error ? "text-err" : "text-ink-3")}>{note?.text}</p>
        </Fold>
        <div className="mt-6 flex flex-col">
          <UnauthServers st={st} busy={busy} note={note} login={login} />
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
