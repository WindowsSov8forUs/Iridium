// 应用设置 (#console): the desktop app's one page (kumo, 2026-12-22): this computer's use and its
// parts, whom it is given to (roster.tsx), and every setting of the app (options.tsx). Wide, laid out
// as the web page's settings are (setnav.tsx; kumo, 2026-12-23): a list of pages at the side, a top
// bar, the page under it; narrow or tall (ui.tsx PHONE), the pages one over another. Its foot is the
// web page's own (sidebar.tsx Foot), with this computer in it; it and the [Ir] at the head go back to
// the Iridium shown before (kumo, 2026-12-24).
import { Popover } from "@base-ui/react/popover";
import { Activity, Bell, BellOff, Boxes, ChevronLeft, ChevronRight, CircleArrowUp, FolderPlus, Globe, Keyboard, Laptop, Link2, LoaderCircle, Monitor, Palette, RefreshCw, ScreenShare, ShieldCheck, Smartphone } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { NavGroup, NavRow, SettingsBar, UNDER_BAR } from "../setnav";
import { IconKey, IrMark, PopSurface, Switch, TerminalIcon, Tip, cn, usePhone } from "../ui";
import { WinKeyPair } from "../winkey";
import { ask, clipboardKeys, whenReady } from "./bridge";
import { Granted, Line, OPTIONS, WordKey, restartToUpdate, updateDo, updateWord, type Option, type OptionCtx } from "./options";
import { GiveKey, Places, granted, type Grant } from "./roster";
import { ServerCorner } from "./sideface";
import { defaultPrefs, emptyConsoleState, heldBy, memText, missing, withMod, type ConsoleMods, type ConsolePeer, type ConsoleState, type ModKey, type Right, type Roster } from "./state";
import { Lamp, Telemetry, type LampTone } from "./telemetry";
import { useWords, w } from "./words";

const MODS: { k: ModKey; name: string; icon: (n: number) => ReactNode }[] = [
  { k: "shell", name: "终端与文件", icon: (n) => <TerminalIcon size={n} strokeWidth={1.8} /> },
  { k: "icu", name: "Computer Use", icon: (n) => <Monitor size={n} strokeWidth={1.8} /> },
  { k: "agent", name: "Link", icon: (n) => <Link2 size={n} strokeWidth={1.8} /> },
  { k: "web", name: "网页服务", icon: (n) => <Globe size={n} strokeWidth={1.8} /> },
];

type ModPage = `mod:${ModKey}`;
type Page = "home" | ModPage | "proc" | "upd" | "look" | "note" | "keys";
type Route = Page | "srvs";
type Nav = { k: Page; name: string; icon: (n: number) => ReactNode };
const NAV: { name: string; pages: Nav[] }[] = [
  {
    name: "计算节点",
    pages: [
      { k: "home", name: "概览", icon: (n) => <Activity size={n} strokeWidth={1.8} /> },
      ...MODS.map((m): Nav => ({ ...m, k: `mod:${m.k}` })),
      { k: "proc", name: "托管服务", icon: (n) => <Boxes size={n} strokeWidth={1.8} /> },
    ],
  },
  {
    name: "应用",
    pages: [
      { k: "upd", name: "更新", icon: (n) => <RefreshCw size={n} strokeWidth={1.8} /> },
      { k: "look", name: "外观", icon: (n) => <Palette size={n} strokeWidth={1.8} /> },
      { k: "note", name: "通知与菜单栏", icon: (n) => <Bell size={n} strokeWidth={1.8} /> },
      { k: "keys", name: "快捷键", icon: (n) => <Keyboard size={n} strokeWidth={1.8} /> },
    ],
  },
];
const PAGES = NAV.flatMap((g) => g.pages);
/** A phone gives no use of itself, and has no keys to press together: the app's own pages alone. */
const navOf = (phoneApp: boolean) => (phoneApp ? NAV.slice(1).map((g) => ({ ...g, pages: g.pages.filter((p) => p.k !== "keys") })) : NAV);
const pageOf = (r: Route) => PAGES.find((n) => n.k === r);
const isPage = (r: Route): r is Page => r !== "srvs";
const titleOf = (r: Route, mac: boolean) => w(r === "srvs" ? "权限配置" : r === "note" && !mac ? "通知" : pageOf(r)!.name);

const LinkTag = () => <span className="ml-1.5 inline-block rounded-[6px] px-1.5 align-[1px] text-[11px] leading-[18px] font-normal text-ink-3 shadow-[inset_0_0_0_1px_var(--edge)]">{w("Agent 驱动")}</span>;

type App = OptionCtx & {
  roster: Roster;
  rosterError: string;
  shortcutError: boolean;
  /** The card asked for. */
  card: string;
  go: (r: Route, card?: string) => void;
  mod: (k: ModKey, on: boolean) => void;
  shell: (p: Partial<ConsoleMods["shell"]>) => void;
  give: (url: string, on: boolean) => void;
  grant: Grant;
};

const sendMod = (mod: ModKey, p: object) => ask("ir:console:mod:" + JSON.stringify({ mod, ...p }));

function modState(m: ConsoleMods, k: ModKey, st: ConsoleState): [LampTone, string] {
  if (!m[k].on) return ["off", w("关")];
  if (k === "web") {
    if (m.web.running === false) return ["off", w("本机服务未运行")];
    return ["on", m.web.publicUrl ? w("公网") : (m.web.addr?.split(":").at(-1) ?? "")];
  }
  if (st.runtimeUp === false) return ["off", w("ir 未运行")];
  if (k === "shell") return ["on", m.shell.allRoots ? w("全部文件夹") : w("{n} 个文件夹", { n: m.shell.roots.length })];
  const lacks = missing(m.icu);
  if (k === "icu") return lacks ? ["need", w("缺 {n} 项授权", { n: lacks })] : m.icu.captures?.length ? ["on", w("捕捉中 ({n})", { n: m.icu.captures.length })] : m.icu.activeWindow ? ["on", w("运行中")] : ["sleep", w("休眠")];
  return ["on", w("{n} 台", { n: st.peers.filter((p) => p.given && p.online).length })];
}

/** What a page of the list is at now, at its row's end. */
function navEnd(a: App, k: Page): ReactNode {
  if (k === "upd") return <UpdateLamp a={a} />;
  if (k === "proc") return (a.roster.node.procs ?? []).filter((p) => p.state === "running").length || null;
  if (k === "note")
    return (
      a.st.notices === "off" && (
        <>
          <Lamp tone="need" />
          {w("未授权")}
        </>
      )
    );
  const mod = MODS.find((m) => k === `mod:${m.k}`)?.k;
  if (!mod) return null;
  const { icu } = a.st.mod;
  if (mod !== "icu" || !icu.on || a.st.runtimeUp === false) return modState(a.st.mod, mod, a.st)[1];
  const lacks = missing(icu);
  return (
    !!lacks && (
      <>
        <Lamp tone="need" />
        {w("缺 {n} 项", { n: lacks })}
      </>
    )
  );
}

/** A part's switch: held on by another, lit and still. */
function ModSwitch({ a, k }: { a: App; k: ModKey }) {
  const held = heldBy(a.st.mod, k);
  const name = w(MODS.find((m) => m.k === k)!.name);
  const key = <Switch label={name} on={a.st.mod[k].on} disabled={!!held} onChange={(on) => a.mod(k, on)} />;
  return held ? (
    <Tip label={w("随 {name} 开启", { name: held })}>
      <span className="relative inline-flex">{key}</span>
    </Tip>
  ) : (
    <span className="relative inline-flex">{key}</span>
  );
}

function Mods({ a }: { a: App }) {
  return (
    <section className="grid grid-cols-4 rounded-[18px] p-1.5 shadow-(--shadow-rest) @max-[600px]:grid-cols-2">
      {MODS.map((m) => {
        const on = a.st.mod[m.k].on;
        const [tone, text] = modState(a.st.mod, m.k, a.st);
        return (
          <div key={m.k} className={cn("relative flex min-w-0 flex-col rounded-[13px] px-3 py-2.5 transition-colors duration-(--dur-1)", on ? "text-ink" : "text-ink-3")}>
            <button type="button" aria-label={titleOf(`mod:${m.k}`, a.mac)} onClick={() => a.go(`mod:${m.k}`)} className="g-press absolute inset-0 rounded-[13px] hover:g-picked" />
            <span className="pointer-events-none relative flex h-5 items-center justify-between *:data-key:pointer-events-auto">
              {m.icon(18)}
              <span data-key="" className="inline-flex">
                <ModSwitch a={a} k={m.k} />
              </span>
            </span>
            <span className="pointer-events-none relative mt-2 truncate text-[13.5px] leading-5 font-medium">
              {w(m.name)}
              {m.k === "agent" && <LinkTag />}
            </span>
            <span className="pointer-events-none relative flex h-[18px] items-center gap-1.5 text-xs whitespace-nowrap text-ink-3 tabular-nums">
              <Lamp tone={tone} />
              <span className="truncate">{text}</span>
            </span>
          </div>
        );
      })}
    </section>
  );
}

const alert = (text: string) => (text ? <p role="alert" className="m-0 px-2.5 pb-1 text-xs text-err">{w(text)}</p> : null);

const PlaceList = ({ a }: { a: App }) => <Places st={a.st} roster={a.roster} grant={a.grant} give={a.give} open={a.card} error={alert(a.rosterError)} />;

function Section({ title, end, children }: { title: string; end?: ReactNode; children: ReactNode }) {
  return (
    <section>
      <div className="flex h-9 items-center justify-between pr-1 pl-2.5">
        <h2 className="m-0 text-[13px] font-semibold">{title}</h2>
        {end}
      </div>
      {children}
    </section>
  );
}

/** This computer's name at every server of the rail. */
function NameField({ a }: { a: App }) {
  const name = a.st.peers.find((p) => p.computer)?.computer ?? a.st.host;
  const [draft, setDraft] = useState<string | null>(null);
  const save = () => {
    if (draft !== null && draft.trim() !== name) {
      a.patchPeers({ computer: draft.trim() || a.st.host, nameNote: "" });
      ask("ir:console:every:" + JSON.stringify({ computer: draft.trim() }));
    }
    setDraft(null);
  };
  return (
    <input
      aria-label={w("电脑名称")}
      value={draft ?? name}
      placeholder={a.st.host}
      maxLength={40}
      onChange={(e) => setDraft(e.target.value)}
      onKeyDown={(e) => {
        clipboardKeys(e, setDraft);
        if (e.key === "Enter") e.currentTarget.blur();
        if (e.key === "Escape") (e.stopPropagation(), setDraft(null));
      }}
      onBlur={save}
      autoCapitalize="none"
      autoCorrect="off"
      spellCheck={false}
      className="g-field no-ring h-8 w-44 rounded-md px-2 text-right text-[13px] text-ink select-text"
    />
  );
}

const AccessMark = ({ size = 17 }: { size?: number }) => (
  <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
    <circle cx="12" cy="12" r="9.5" />
    <circle cx="12" cy="7.6" r="1.15" fill="currentColor" stroke="none" />
    <path d="M7.6 10.7c1.45.45 2.9.68 4.4.68s2.95-.23 4.4-.68M12 11.4v2.9M9.6 17.7 12 14.3l2.4 3.4" />
  </svg>
);

/** A right macOS gives (internal/desktop/rights_darwin.go), by the name its own settings have: 授权
 *  opens them with the bar to drag from; given, they are opened. */
function RightRow({ x }: { x: Right }) {
  const ask1 = () => ask("ir:console:right:" + x.key);
  return (
    <Line label={<><span className="grid w-5 shrink-0 text-ink-2">{x.key === "screen" ? <ScreenShare size={17} strokeWidth={1.7} /> : <AccessMark />}</span>{x.name}</>}>
      <Granted ok={x.ok} run={ask1} />
    </Line>
  );
}

function ModPage({ a, k }: { a: App; k: ModKey }) {
  const { mod, peers } = a.st;
  const held = heldBy(mod, k);
  const note = peers.find((p) => p.nameNote)?.nameNote;
  return (
    <>
      <section>
        <Line label={k === "agent" ? <span className="flex items-center"><Link2 size={24} strokeWidth={2} className="mr-2" />Link<LinkTag /></span> : titleOf(`mod:${k}`, a.mac)}>
          {held && <span>{w("随 {name} 开启", { name: held })}</span>}
          <ModSwitch a={a} k={k} />
        </Line>
        {k === "shell" && (
          <>
            <Line label={w("允许执行命令")}>
              <Switch label={w("允许执行命令")} on={mod.shell.exec || !!held} disabled={!!held} onChange={(exec) => a.shell({ exec })} />
            </Line>
            <Line label={w("开放全部文件夹")}>
              <Switch label={w("开放全部文件夹")} on={mod.shell.allRoots || held === "Link"} disabled={held === "Link" || (mod.shell.allRoots && mod.shell.roots.length === 0)} onChange={(allRoots) => a.shell({ allRoots, roots: [] })} />
            </Line>
            {held !== "Link" && (
              <>
                {mod.shell.roots.map((r) => (
                  <Line key={r} label={<span className="truncate font-mono text-[12.5px]">{r}</span>}>
                    <WordKey
                      label={w("移除")}
                      sure={w("确认移除")}
                      run={() => {
                        const roots = mod.shell.roots.filter((x) => x !== r);
                        a.shell(roots.length ? { roots } : { roots, allRoots: true });
                      }}
                    />
                  </Line>
                ))}
                <Line label={<><FolderPlus size={15} />{w(mod.shell.allRoots ? "仅开放指定文件夹" : "添加文件夹")}</>} onClick={() => ask("ir:console:pickfolder")} />
              </>
            )}
            {peers.length > 0 && (
              <>
                <Line label={w("以后都允许")}>
                  <Switch
                    label={w("以后都允许")}
                    on={peers.every((p) => p.alwaysAllow)}
                    onChange={(alwaysAllow) => {
                      // Turned on, the app asks at this computer first.
                      if (!alwaysAllow) a.patchPeers({ alwaysAllow });
                      ask("ir:console:every:" + JSON.stringify({ alwaysAllow }));
                    }}
                  />
                </Line>
                <Line label={w("电脑名称")} sub={note} bad>
                  <NameField a={a} />
                </Line>
              </>
            )}
          </>
        )}
        {k === "icu" && (
          <>
            <Line label={w("当前状态")}>
              <span className="max-w-60 truncate">{mod.icu.on ? mod.icu.activeWindow || w("休眠") : w("已关闭")}</span>
            </Line>
          </>
        )}
        {k === "web" && mod.web.on && (
          <>
            <Line label={w("地址")}>
              <span className="font-mono text-[12.5px] select-text">{mod.web.addr}</span>
            </Line>
            <Line label={w("公网")} onClick={() => ask("ir:console:public")}>
              <span className="max-w-60 truncate">{mod.web.publicUrl?.replace(/^https?:\/\//, "") || w("关")}</span>
              <ChevronRight size={14} className="text-ink-4" />
            </Line>
          </>
        )}
      </section>
      {k === "icu" && (mod.icu.on || !!mod.icu.captures?.length) && (
        <CapturesSection captures={mod.icu.captures ?? []} />
      )}
      {k === "icu" && !!mod.icu.rights?.length && (
        <Section title={w("系统授权")}>
          {mod.icu.rights.map((x) => (
            <RightRow key={x.key} x={x} />
          ))}
        </Section>
      )}
      {k !== "web" && mod[k].on && (
        <Section title={w("权限配置")} end={<GiveKey peers={peers} give={a.give} />}>
          <PlaceList a={a} />
        </Section>
      )}
    </>
  );
}

function captureKindText(kind: string): string {
  if (kind === "stream") return w("实时预览");
  if (kind === "script") return w("脚本");
  if (kind === "record") return w("录屏");
  return kind;
}

function captureTierText(tier?: string): string {
  if (tier === "mini") return w("小窗");
  if (tier === "large") return w("大图");
  if (tier === "high") return w("高帧");
  return "";
}

function captureHead(c: NonNullable<ConsoleMods["icu"]["captures"]>[number]): string {
  const parts: string[] = [];
  if (c.by?.name) parts.push(c.by.name);
  if (c.by?.node) parts.push(c.by.node);
  if (c.by?.channel) parts.push(c.by.channel);
  return parts.join(" · ") || captureKindText(c.kind);
}

function captureSub(c: NonNullable<ConsoleMods["icu"]["captures"]>[number]): string {
  const parts: string[] = [captureKindText(c.kind)];
  if (c.target) parts.push(c.target);
  const tier = captureTierText(c.tier);
  if (tier) parts.push(tier);
  return parts.join(" · ");
}

function CapturesSection({ captures }: { captures: NonNullable<ConsoleMods["icu"]["captures"]> }) {
  return (
    <Section
      title={w("当前捕捉")}
      end={
        captures.length > 0 ? (
          <WordKey label={w("全部断开")} run={() => ask("ir:console:cu-stop:" + JSON.stringify({ all: true }))} />
        ) : undefined
      }
    >
      {captures.length === 0 ? (
        <p className="m-0 px-2.5 py-2.5 text-[13px] text-ink-3">{w("当前无活跃捕捉")}</p>
      ) : (
        captures.map((cap) => (
          <Line
            key={cap.id}
            label={<><Lamp tone="on" /><span className="truncate">{captureHead(cap)}</span></>}
            sub={captureSub(cap)}
          >
            <WordKey label={w("断开")} run={() => ask("ir:console:cu-stop:" + JSON.stringify({ id: cap.id }))} />
          </Line>
        ))
      )}
    </Section>
  );
}

function Procs({ a }: { a: App }) {
  const procs = a.roster.node.procs ?? [];
  return (
    <section>
      {alert(a.rosterError)}
      {procs.length === 0 && <p className="m-0 px-2.5 py-3 text-[13px] text-ink-3">{w("无托管服务")}</p>}
      {procs.map((p) => {
        const on = p.state === "running" || p.state === "starting";
        const tell = (to: boolean) => ask("ir:console:proc:" + JSON.stringify({ id: p.id, on: to }));
        return (
          <Line key={p.id} label={<><Lamp tone={on ? "on" : "off"} />{p.name}</>}>
            {!!p.port && <span>:{p.port}</span>}
            <span>{on ? `${p.cpu.toFixed(1)}%` : ""}</span>
            <span className="min-w-14 text-right">{on ? memText(p.mem) : w("已停止")}</span>
            {on ? <WordKey key="stop" label={w("停止")} sure={w("确认停止")} run={() => tell(false)} /> : <WordKey key="start" label={w("启动")} run={() => tell(true)} />}
          </Line>
        );
      })}
    </section>
  );
}

function Options({ a, list }: { a: App; list: Option[] }) {
  const shown = list.filter((o) => o.shown?.(a) ?? true);
  return (
    <>
      {shown.map((o) => (
        <Line key={o.name} label={w(o.name)} sub={o.sub?.(a)}>
          {o.control(a)}
        </Line>
      ))}
      {a.shortcutError && shown.some((o) => o.page === "keys") && alert("快捷键已被占用或无法注册")}
    </>
  );
}

function Body({ a, r, phone }: { a: App; r: Route; phone: boolean }) {
  if (r === "home" && a.st.os === "android") return <PhoneRows a={a} />;
  if (r === "home")
    return (
      <>
        <Telemetry st={a.st} />
        <Mods a={a} />
        {phone ? (
          <PhoneRows a={a} />
        ) : (
          <Section title={w("权限配置")} end={<GiveKey peers={a.st.peers} give={a.give} />}>
            <PlaceList a={a} />
          </Section>
        )}
      </>
    );
  if (r === "srvs") return <PlaceList a={a} />;
  if (r === "proc") return <Procs a={a} />;
  if (r.startsWith("mod:")) return <ModPage key={r} a={a} k={r.slice(4) as ModKey} />;
  return (
    <section>
      <Options a={a} list={OPTIONS.filter((o) => o.page === r)} />
    </section>
  );
}

/** The pages as rows under the tall layout's first page, each with what it is at now. */
function PhoneRows({ a }: { a: App }) {
  const given = a.st.peers.filter((p) => p.given);
  const running = (a.roster.node.procs ?? []).filter((p) => p.state === "running").length;
  const { theme, dnd, update } = a.prefs;
  const peek: Partial<Record<Page, string>> = {
    upd: updateWord(update),
    look: w(theme === "light" ? "浅色" : theme === "dark" ? "深色" : "跟随系统"),
    note: dnd ? w("勿扰") : "",
    proc: running ? w("{n} 个运行中", { n: running }) : "",
  };
  const phoneApp = a.st.os === "android";
  return (
    <section>
      {!phoneApp && <Line label={<><ShieldCheck size={17} strokeWidth={1.9} className="mr-1 text-ink-2" />{w("权限配置")}</>} onClick={() => a.go("srvs")}>
        <span className="flex">
          {given.slice(0, 4).map((p, i) => (
            <span key={p.url} className={cn("grid rounded-full shadow-[0_0_0_1.5px_var(--paper)]", i > 0 && "-ml-1.5")}>
              <ServerCorner srv={{ title: p.name, ...(p.face ? { face: p.face } : {}) }} size={20} />
            </span>
          ))}
        </span>
        <span>{given.length || w("未开放")}</span>
        <ChevronRight size={14} className="text-ink-4" />
      </Line>}
      {navOf(phoneApp).flatMap((g) => g.pages).filter(({ k }) => k !== "home" && !k.startsWith("mod:")).map(({ k, icon }) => (
        <Line key={k} label={<><span className="mr-1 text-ink-2">{icon(17)}</span>{titleOf(k, a.mac)}</>} onClick={() => a.go(k)}>
          {k === "upd" && <UpdateLamp a={a} />}
          <span>{peek[k]}</span>
          <ChevronRight size={14} className="text-ink-4" />
        </Line>
      ))}
    </section>
  );
}

const UpdateLamp = ({ a }: { a: App }) => (a.prefs.update.available ? <Lamp tone="need" /> : a.prefs.update.error ? <Lamp tone="err" /> : null);

/** 更新 by this computer's name, as the sidebar's by me (updatekey.tsx): there only once a newer
 *  version is found, or on its way. */
function UpdateKey({ a }: { a: App }) {
  const u = a.prefs.update;
  const look = "g-pop flex h-7 shrink-0 items-center gap-1.5 rounded-full bg-ink px-3 text-sm font-medium whitespace-nowrap text-on-ink tabular-nums";
  if (u.updating || (!u.available && typeof u.pct === "number"))
    return (
      <span className={cn(look, "opacity-60")} aria-label={updateWord(u)}>
        {u.updating ? <LoaderCircle size={13} className="animate-spin" /> : <CircleArrowUp size={14} />}
        {typeof u.pct === "number" ? `${u.pct}%` : ""}
      </span>
    );
  if (u.available)
    return (
      <Popover.Root>
        <Popover.Trigger aria-label={w("更新")} className={cn("g-press", look)}>
          <CircleArrowUp size={14} />
          {u.available}
        </Popover.Trigger>
        <PopSurface side="top" align="end" className="w-60 p-1.5 text-sm">
          {[["当前版本", a.st.version], ["新版本", u.available]].map(([k, v]) => (
            <div key={k} className="flex h-9 items-center justify-between px-2">
              <span>{w(k!)}</span>
              <span className="text-ink-3 tabular-nums">{v}</span>
            </div>
          ))}
          <button type="button" onClick={restartToUpdate} className="g-press h-9 w-full rounded-md font-medium hover:g-picked-in">
            {updateDo(a.st)}
          </button>
        </PopSurface>
      </Popover.Root>
    );
  return null;
}

export type SettingsProps = {
  st: ConsoleState | null;
  setSt: (f: (st: ConsoleState) => ConsoleState) => void;
  roster: Roster;
  setRoster: (f: (r: Roster) => Roster) => void;
  rosterError: string;
  shortcutError: boolean;
  clearErrors: () => void;
  /** Asked for by the app: "update", or a server's address (its card). seq: once more. */
  focus: string;
  focusSeq: number;
  chrome: { keys: string; inset: number } | null;
  full: boolean;
};

export function SettingsPage({ st: told, setSt, roster, setRoster, rosterError, shortcutError, clearErrors, focus, focusSeq, chrome, full }: SettingsProps) {
  useWords();
  const phone = usePhone();
  const [nav, setNav] = useState<{ stack: Route[]; dir: "" | "in" | "back" }>({ stack: ["home"], dir: "" });
  const [card, setCard] = useState("");

  useEffect(() => whenReady(() => ask("ir:console:hello")), []);

  const st = told ?? emptyConsoleState();
  const prefs = st.prefs ?? defaultPrefs();
  const mac = st.os === "darwin";
  const phoneApp = st.os === "android";
  // The phone app unfolded has no overview: its first page.
  const real = (x: Route) => (x === "home" && phoneApp && !phone ? "upd" : x);
  const r = real(nav.stack.at(-1)!);
  const base = real([...nav.stack].reverse().find(isPage) ?? "home") as Page;
  const under = nav.stack.length > 1 || (phone && r !== "home");

  const pick = (to: Page) => {
    setCard("");
    setNav({ stack: [to], dir: "" });
  };
  // A page of the list, come to from another, is no step within it.
  const go = (to: Route, at = "") => {
    if (!phone && isPage(to)) return pick(to);
    setCard(at);
    setNav((x) => (x.stack.at(-1) === to ? x : { stack: [...x.stack, to], dir: "in" }));
  };
  const back = () => {
    setCard("");
    setNav((x) => ({ stack: x.stack.length > 1 ? x.stack.slice(0, -1) : ["home"], dir: "back" }));
  };

  /** Out of the settings, to the Iridium shown before them, as it was left (phone.go back). */
  const leave = () => ask("ir:back");

  const [seen, setSeen] = useState(0);
  if (focusSeq !== seen) {
    setSeen(focusSeq);
    setCard(focus === "update" ? "" : focus);
    setNav({ stack: focus === "update" ? ["upd"] : ["home", "srvs"], dir: "" });
  }

  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if (e.key === "Escape" && !e.defaultPrevented && under && !document.querySelector("[data-popup-open]")) back();
    };
    addEventListener("keydown", key);
    return () => removeEventListener("keydown", key);
  });

  const a: App = {
    st,
    prefs,
    mac,
    roster,
    rosterError,
    shortcutError,
    card,
    go,
    patch: (p) => setSt((x) => ({ ...x, prefs: { ...(x.prefs ?? defaultPrefs()), ...p } })),
    patchPeers: (p: Partial<ConsolePeer>) => setSt((x) => ({ ...x, peers: x.peers.map((y) => ({ ...y, ...p })) })),
    clearShortcutError: clearErrors,
    mod: (k, on) => {
      setSt((x) => ({ ...x, mod: withMod(x.mod, k, on) }));
      sendMod(k, { on });
    },
    shell: (p) => {
      setSt((x) => ({ ...x, mod: { ...x.mod, shell: { ...x.mod.shell, ...p } } }));
      sendMod("shell", p);
    },
    give: (url, given) => {
      setSt((x) => ({ ...x, peers: x.peers.map((y) => (y.url === url ? { ...y, given, ...(given ? {} : { standby: false }) } : y)) }));
      ask("ir:console:give:" + JSON.stringify({ url, on: given }));
    },
    grant: (url, pc, rows) => {
      clearErrors();
      setRoster((x) => granted(x, url, pc, rows));
      ask("ir:console:grant:" + JSON.stringify({ url, pc, rows }));
    },
  };

  const keys = chrome?.keys ?? "right";
  const winKeys = (keys === "right" || keys === "close") && (
    <WinKeyPair mac={mac} full={full} closeOnly={keys === "close"} ask={(v) => ask("ir:win:" + v)} labels={{ min: w("最小化"), max: w("最大化"), restore: w("还原"), full: w("全屏"), unfull: w("退出全屏"), close: w("关闭") }} />
  );
  const inset = !!chrome?.inset && <span aria-hidden className="shrink-0" style={{ width: chrome.inset }} />;
  const dnd = (
    <IconKey label={w("勿扰模式")} aria-pressed={prefs.dnd} onClick={() => (a.patch({ dnd: !prefs.dnd }), ask("ir:dnd:" + (prefs.dnd ? "off" : "on")))} className={prefs.dnd ? "g-picked text-ink" : undefined}>
      {prefs.dnd ? <BellOff size={16} /> : <Bell size={16} />}
    </IconKey>
  );
  const plus = r === "srvs" && <GiveKey key={focusSeq} peers={st.peers} give={a.give} open={st.peers.some((p) => p.url === card && !p.given)} />;
  const title = titleOf(r, mac);
  const foot = (
    <div className="flex h-14 shrink-0 items-center gap-1.5 px-2">
      <button type="button" aria-label={w("返回")} onClick={leave} className="g-press flex h-11 min-w-0 flex-1 items-center gap-2.5 rounded-full pr-3.5 pl-2.5 text-left hover:g-picked">
        {phoneApp ? <Smartphone size={20} strokeWidth={1.7} className="shrink-0 text-ink-2" /> : <Laptop size={20} strokeWidth={1.7} className="shrink-0 text-ink-2" />}
        <span className="min-w-0 flex-1 truncate text-md">{st.host || "Iridium"}</span>
        <ChevronLeft size={17} aria-hidden className="shrink-0 text-ink-3" />
      </button>
      <UpdateKey a={a} />
    </div>
  );
  const page = (
    <div className={cn("@container no-bar min-h-0 flex-1 overflow-y-auto", !phone && UNDER_BAR)} key={nav.stack.join()}>
      <div className={cn("flex w-full flex-col", nav.dir && "g-slide", phone ? "gap-4 px-3 pb-7" : "gap-6")} data-dir={nav.dir === "back" ? "back" : undefined}>
        <Body a={a} r={r} phone={phone} />
      </div>
    </div>
  );

  if (phone)
    return (
      <div className="flex h-full flex-col bg-paper text-ink select-none">
        <header data-app-drag className="relative flex h-12 shrink-0 items-center gap-0.5 pr-2 pl-3">
          {inset}
          {under ? (
            <button type="button" aria-label={w("返回")} onClick={back} className="g-press relative z-1 -ml-1.5 flex h-9 items-center gap-0.5 rounded-md pr-2 text-sm text-ink-2 hover:g-picked hover:text-ink">
              <ChevronLeft size={19} />
              {!winKeys && (nav.stack.length > 2 ? titleOf(nav.stack.at(-2)!, mac) : w("应用设置"))}
            </button>
          ) : (
            <>
              {phoneApp && (
                <IconKey label={w("返回")} onClick={leave} className="-ml-1.5">
                  <ChevronLeft size={19} />
                </IconKey>
              )}
              <h1 className="m-0 px-2 text-sm font-semibold">{w("应用设置")}</h1>
            </>
          )}
          {/* Among the window's own keys no room is left for it in the middle. */}
          {under && <h1 className={cn("pointer-events-none m-0 truncate text-[15px] font-semibold", !winKeys && "absolute inset-x-28 text-center")}>{title}</h1>}
          <span className="flex-1" />
          {plus}
          {!under && dnd}
          {winKeys}
        </header>
        {page}
        {foot}
      </div>
    );

  return (
    <div className="flex h-full bg-paper text-ink select-none">
      <aside className="flex w-[292px] shrink-0 flex-col bg-rail shadow-[0.5px_0_0_var(--edge)] [--row-bg:var(--rail)] max-[860px]:w-56">
        <header data-app-drag className="flex h-12 shrink-0 items-center gap-0.5 px-2">
          {inset}
          <Tip label={w("返回")} side="bottom">
            <button type="button" aria-label={w("返回")} onClick={leave} className="g-press flex h-9 min-w-0 items-center gap-2 rounded-md px-2 hover:g-picked">
              <IrMark size={18} className="text-ink" />
              <span className="truncate text-base font-semibold tracking-[-0.01em]">Iridium</span>
            </button>
          </Tip>
          <span className="flex-1" />
          {dnd}
        </header>
        <nav className="no-bar flex min-h-0 flex-1 flex-col overflow-y-auto px-2 pt-1.5 pb-4">
          {navOf(phoneApp).map((g, i) => (
            <NavGroup key={g.name} first={!i} title={w(g.name)}>
              {g.pages.map(({ k, icon }) => (
                <NavRow
                  key={k}
                  icon={<span className="text-ink-2 transition-colors group-hover:text-ink">{icon(16)}</span>}
                  label={titleOf(k, mac)}
                  aria={titleOf(k, mac)}
                  end={<span className="flex shrink-0 items-center gap-1.5 pr-0.5 text-xs text-ink-3 tabular-nums">{navEnd(a, k)}</span>}
                  selected={base === k}
                  onClick={() => pick(k)}
                />
              ))}
            </NavGroup>
          ))}
        </nav>
        {foot}
      </aside>
      <main className="relative flex min-w-0 flex-1 flex-col">
        {page}
        <SettingsBar mark={pageOf(base)!.icon(18)} root={w("应用设置")} part={titleOf(base, mac)} back={under ? back : undefined} backLabel={w("返回")} title={title}>
          {plus}
          {winKeys}
        </SettingsBar>
      </main>
    </div>
  );
}
