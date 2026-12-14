// The terminals in a window over the page (docs/term.md; kumo, 2026-12-04: a page of its own for
// one terminal by its ID, of the kind of the settings, the usage and a session's record): the file
// browser's window (file-window.tsx), as tall. Its head (kumo, 2026-12-07): a row of tabs as a
// browser's, every pinned terminal (a person's shell, an agent's ir sh --pin; kumo, 2026-12-09) and
// the one it was opened on, the one shown marked; the +
// after them opens a shell where the one shown is; at the right how the one shown stands and the
// key that ends it. Its body: xterm.js drawing the program's bytes as they come over the
// terminal's socket, what is typed going back the same way; each terminal once shown kept drawn
// (hidden) while its tab is, so going back to it is at once. A person's shell takes the window's
// size; an agent's command line keeps its own (it is read at that size) and scrolls sideways.
// Under a finger (kumo, 2026-12-05): a drag scrolls it, no scrollbar is drawn, and a row of the
// keys a phone's keyboard has not (Esc, Tab, Ctrl, the arrows) stands under it.
// Escape is the program's key here, not the window's: the window shuts by a press
// outside (no close key: kumo, 2026-12-06), and the terminal runs on. Loaded as it is first wanted (tty/open.ts): xterm.js is in
// this part alone.
import { Dialog } from "@base-ui/react/dialog";
import { Terminal, type ITheme } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { ArrowDown, ArrowLeft, ArrowRight, ArrowUp, LoaderCircle, Plus, Square, X } from "lucide-react";
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { api } from "../api/client";
import type { Term } from "../api/types.gen";
import { useApps, useMachines, useMe } from "../data";
import { FileWindow } from "../file-window";
import { t, useLang } from "../i18n";
import { reduced, useGlide } from "../motion";
import { useLeaving } from "../moves";
import { errText, toast } from "../toast";
import { cn, fine, IconKey, PHONE, SureKey, useMedia } from "../ui";
import { byStart, closeTab, currentTab, forgetTerm, hideTerm, isTab, mayShell, openShell, pickTerm, termExited, termName, termState, useSelectedTerm, useTabFrom, useTermOpening, useTerms } from "./open";

const stop = (e: { stopPropagation: () => void }) => e.stopPropagation();

/** The window, shut till a terminal is shown; what it showed kept as it shuts. */
export default function TermWindow() {
  const selected = useSelectedTerm();
  const opening = useTermOpening();
  const id = selected?.id ?? null;
  const terms = useTerms();
  const from = useTabFrom();
  const phone = useMedia(PHONE);
  const [down, setDown] = useState<Set<string>>(() => new Set());
  const onDown = useCallback((id: string, offline: boolean) => {
    setDown((prev) => {
      if (prev.has(id) === offline) return prev;
      const next = new Set(prev);
      if (offline) next.add(id);
      else next.delete(id);
      return next;
    });
  }, []);
  const tabs = terms.filter((x) => x.id !== id && isTab(x, from));
  if (selected) {
    const listed = terms.find((x) => x.id === id && x.started === selected.started);
    // Keep the mounted terminal until its socket reports an exit or disconnect.
    const active = selected.ended ? selected : listed ?? (!down.has(selected.id) ? selected : undefined);
    if (active && isTab(active, from, selected.id)) tabs.push(active);
  }
  tabs.sort(byStart);
  const at = currentTab(tabs, id, selected ?? undefined);
  const lastAtRef = useRef<Term | undefined>(undefined);
  if (at) lastAtRef.current = at;
  else if (!tabs.length) lastAtRef.current = undefined;
  const open = (!!id && !!at) || opening;
  // On PHONE, keep the live xterm view mounted while hidden so hopping Terminal <-> Usage <-> Files
  // shows the exact screen buffer on frame 0 without reconnecting or flashing blank.
  const pageAt = at ?? (phone && lastAtRef.current ? tabs.find((t) => t.id === lastAtRef.current!.id) ?? tabs[0] : undefined);
  useLayoutEffect(() => {
    if (!id || id === at?.id) return;
    if (at) pickTerm(at);
    else hideTerm();
  }, [id, at]);
  return (
    <Dialog.Root
      open={open}
      onOpenChange={(o, d) => {
        if (o) return;
        // Escape goes to the program (vi, a prompt), never shuts its window.
        if (d.reason === "escape-key") return d.cancel();
        hideTerm();
      }}
    >
      {/* By the small viewport: a phone browser's bar sliding in or out does not resize it. */}
      <FileWindow keepMounted={phone && !!pageAt} className="[--win-vh:100svh]">
        {/* Presses in it are its own: not the page's under it in React's tree. */}
        <div className="contents" onClick={stop} onDoubleClick={stop} onContextMenu={stop} onPointerDown={stop} onMouseDown={stop} onTouchStart={stop}>
          {pageAt ? (
            <TermPage tabs={tabs} x={pageAt} active={!!id && !!at} phone={phone} down={down.has(pageAt.id)} onDown={onDown} />
          ) : (
            <div className="flex min-h-0 flex-1 flex-col">
              <Dialog.Title className="sr-only">{t("tty.title")}</Dialog.Title>
              <div role="status" className="m-auto flex items-center gap-2 text-sm text-ink-3">
                <LoaderCircle size={15} className="animate-spin" aria-hidden />
                <span>{t("msg.loading")}</span>
              </div>
            </div>
          )}
        </div>
      </FileWindow>
    </Dialog.Root>
  );
}

/** Its body: the row of tabs with the head of the one shown, the terminals. */
function TermPage({ tabs, x, active, phone, down, onDown }: { tabs: Term[]; x: Term; active: boolean; phone: boolean; down: boolean; onDown: (id: string, down: boolean) => void }) {
  useLang();
  const me = useMe().data;
  const app = useApps().data?.apps.find((a) => (x.computer ? a.id === x.computer && !a.host : a.host));
  const may = !!app && mayShell(app, me);
  // The terminals drawn: each once shown, while its tab is there.
  const [kept, setKept] = useState<string[]>([x.id]);
  const ready = useRef(new Set<string>());
  const drawn = kept.map((id) => tabs.find((v) => v.id === id)).filter((v): v is Term => !!v);
  if (drawn.length !== kept.length || !kept.includes(x.id)) {
    const ids = drawn.map((v) => v.id);
    if (!ids.includes(x.id)) ids.push(x.id);
    setKept(ids);
  }
  // One whose tab went is drawn anew if it comes back.
  for (const id of kept) if (!drawn.some((v) => v.id === id)) ready.current.delete(id);
  // The one seen: the one picked once it has drawn (or a moment after), the one before till then,
  // so that no blank comes between.
  const [face, setFace] = useState(x.id);
  const picked = useRef(x.id);
  picked.current = x.id;
  useEffect(() => {
    if (face === x.id) return;
    if (ready.current.has(x.id)) return setFace(x.id);
    const t = setTimeout(() => setFace(x.id), 400);
    return () => clearTimeout(t);
  }, [x.id, face]);
  const drew = useCallback((id: string) => {
    ready.current.add(id);
    if (id === picked.current) setFace(id);
  }, []);
  const seen = drawn.some((v) => v.id === face) ? face : x.id;
  const end = () =>
    void api.termStop(x.id).then(
      () => forgetTerm(x),
      (e) => toast(t("tty.stop"), { error: true, description: errText(e) }),
    );
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <header className={cn("flex h-12 shrink-0 items-center gap-1 pr-12 pointer-coarse:h-13 pointer-coarse:pr-13", phone ? "pl-1" : "pl-2")}>
        <Dialog.Title className="sr-only">{termName(x)}</Dialog.Title>
        <TermTabs tabs={tabs} at={x.id} phone={phone} />
        <IconKey label={t("tty.new")} disabled={!may} onClick={() => void openShell(x.computer ?? "", x.cwd || undefined)} className="size-7 pointer-coarse:size-8">
          <Plus size={14} />
        </IconKey>
        <span className="min-w-1 flex-1" />
        {/* On a phone's narrow row, only what the dot does not say (ended, cut off). */}
        {(!phone || x.ended || down) && <span className="shrink-0 px-1 text-xs whitespace-nowrap text-ink-3 tabular-nums">{down && !x.ended ? t("tty.offline") : termState(x)}</span>}
        {!x.ended && (
          <SureKey label={t("tty.stop")} sure={t("tty.stopSure")} run={end}>
            <Square size={13} fill="currentColor" />
          </SureKey>
        )}
      </header>
      <div className="relative min-h-0 flex-1">
        {drawn.map((v) => (
          <div key={v.id} aria-hidden={!active || v.id !== seen || undefined} className={cn("absolute inset-0 flex flex-col", v.id !== seen && "pointer-events-none invisible")}>
            <TermView x={v} on={active && v.id === seen} onDown={onDown} onDrew={drew} />
          </div>
        ))}
      </div>
    </div>
  );
}

/** The row of tabs, a terminal each: its name, a dot (green while it runs), its computer's name
 *  when not Iridium's own; the one shown on paper. Too many: the row scrolls sideways, no bar. A
 *  tab that comes fades in, one that goes fades where it stood, the others glide over. */
function TermTabs({ tabs, at, phone }: { tabs: Term[]; at: string; phone: boolean }) {
  const ms = useMachines(true);
  const row = useRef<HTMLDivElement>(null);
  useGlide(row);
  // In the row's order (by when each was opened), one going kept where it stood.
  const went = useLeaving(tabs, (v) => v.id);
  const list = tabs.map((item) => ({ item, leaving: false }));
  went.forEach((w, i) => {
    if (!w.leaving) return;
    const before = went.slice(0, i).findLast((o) => !o.leaving);
    list.splice(before ? list.findIndex((o) => o.item.id === before.item.id) + 1 : 0, 0, w);
  });
  // An end with more past it fades out.
  const [ends, setEnds] = useState({ back: false, on: false });
  const edges = useCallback(() => {
    const r = row.current;
    if (!r) return;
    const back = r.scrollLeft > 1;
    const on = r.scrollLeft < r.scrollWidth - r.clientWidth - 1;
    setEnds((e) => (e.back === back && e.on === on ? e : { back, on }));
  }, []);
  useLayoutEffect(() => {
    const r = row.current;
    if (!r) return;
    edges();
    const ro = new ResizeObserver(edges);
    ro.observe(r);
    for (const c of r.children) ro.observe(c);
    return () => ro.disconnect();
  }, [edges, list.length]);
  const fade = (side: string, on: boolean) => (on ? `linear-gradient(to ${side}, transparent, #000 calc(24px*var(--s)))` : "linear-gradient(#000,#000)");
  // The one shown brought into view: at once as the window opens, gliding after.
  const first = useRef(true);
  useLayoutEffect(() => {
    const r = row.current;
    const el = r?.querySelector<HTMLElement>(`[data-tab="${at}"]`);
    if (!r || !el) return;
    let to = r.scrollLeft;
    if (el.offsetLeft < to) to = el.offsetLeft;
    else if (el.offsetLeft + el.offsetWidth > to + r.clientWidth) to = el.offsetLeft + el.offsetWidth - r.clientWidth;
    if (Math.abs(to - r.scrollLeft) >= 1) r.scrollTo({ left: to, behavior: first.current || reduced() ? "instant" : "smooth" });
    first.current = false;
  }, [at, tabs.length]);
  return (
    <div
      ref={row}
      role="tablist"
      aria-label={t("tty.title")}
      onWheel={(e) => {
        // A mouse's wheel goes along the row.
        if (row.current && Math.abs(e.deltaY) > Math.abs(e.deltaX)) row.current.scrollLeft += e.deltaY;
      }}
      onScroll={edges}
      style={{ maskImage: `${fade("right", ends.back)}, ${fade("left", ends.on)}`, maskComposite: "intersect" }}
      className="no-bar relative flex min-w-0 shrink items-center overflow-x-auto overflow-y-hidden px-1 py-1"
    >
      {list.map(({ item: v, leaving }) => {
        const on = v.id === at && !leaving;
        const where = v.computer ? (ms.find((c) => c.id === v.computer)?.name ?? "") : "";
        return (
          <div key={v.id} data-tab={leaving ? undefined : v.id} inert={leaving} aria-hidden={leaving || undefined} className={leaving ? "g-depart-x" : "shrink-0 pr-0.5"}>
            <div className={cn("group flex items-center rounded-md transition-colors duration-(--dur-1)", phone ? "h-8 max-w-44" : "h-8 max-w-64 pointer-coarse:h-9", on ? "g-picked text-ink" : "text-ink-3 hover:g-picked hover:text-ink-2")}>
              <button
                type="button"
                role="tab"
                aria-selected={on}
                title={termName(v) + (where ? " · " + where : "")}
                onClick={() => pickTerm(v)}
                onAuxClick={(e) => e.button === 1 && closeTab(v)}
                className={cn("no-ring flex h-full min-w-0 items-center gap-1.5 rounded-md outline-none focus-visible:ring-1 focus-visible:ring-ink-4", phone ? "pl-2" : "pl-2.5")}
              >
                <i aria-hidden className={cn("size-1.5 shrink-0 rounded-full transition-colors duration-(--dur-2)", v.ended ? "bg-ink-4" : "bg-run")} />
                <span className={cn("min-w-0 truncate text-[length:calc(13px*var(--s))]", v.line && "font-mono text-[length:calc(12px*var(--s))]")}>{termName(v)}</span>
                {where && <span className={cn("min-w-0 shrink-[2] truncate text-xs text-ink-3", phone ? "max-w-16" : "max-w-28")}>{where}</span>}
              </button>
              <button
                type="button"
                aria-label={t("tty.untab")}
                title={t("tty.untab")}
                onClick={() => closeTab(v)}
                className={cn("no-ring mx-0.5 grid size-5 shrink-0 place-items-center rounded text-ink-3 outline-none hover:g-picked hover:text-ink pointer-coarse:size-6", !on && "text-ink-4 group-hover:text-ink-3")}
              >
                <X size={12} />
              </button>
            </div>
          </div>
        );
      })}
    </div>
  );
}

const MONO = 'ui-monospace, "SF Mono", SFMono-Regular, Menlo, Consolas, "Liberation Mono", "Noto Sans Mono CJK SC", monospace';

/** A colour of the page (a custom property's value now) as #rrggbb, which xterm.js takes. */
function pageColor(name: string, fallback: string): string {
  try {
    const c = document.createElement("canvas");
    c.width = c.height = 1;
    const g = c.getContext("2d", { willReadFrequently: true });
    if (!g) return fallback;
    g.fillStyle = fallback;
    g.fillStyle = getComputedStyle(document.documentElement).getPropertyValue(name).trim() || fallback;
    g.fillRect(0, 0, 1, 1);
    const [r, gr, b] = g.getImageData(0, 0, 1, 1).data;
    return "#" + [r, gr, b].map((v) => v!.toString(16).padStart(2, "0")).join("");
  } catch {
    return fallback;
  }
}

// The sixteen colours programs name, for a light paper and for a dark one: each readable on it.
const LIGHT = { black: "#1f2328", red: "#cf222e", green: "#116329", yellow: "#7d5a00", blue: "#0969da", magenta: "#8250df", cyan: "#1b7c83", white: "#6e7781", brightBlack: "#57606a", brightRed: "#a40e26", brightGreen: "#1a7f37", brightYellow: "#633c01", brightBlue: "#218bff", brightMagenta: "#a475f9", brightCyan: "#3192aa", brightWhite: "#8c959f" };
const DARK = { black: "#484f58", red: "#ff7b72", green: "#3fb950", yellow: "#d29922", blue: "#58a6ff", magenta: "#bc8cff", cyan: "#39c5cf", white: "#b1bac4", brightBlack: "#6e7681", brightRed: "#ffa198", brightGreen: "#56d364", brightYellow: "#e3b341", brightBlue: "#79c0ff", brightMagenta: "#d2a8ff", brightCyan: "#56d4dd", brightWhite: "#f0f6fc" };

/** The terminal's colours from the page's own, as its theme is now. */
function theme(): ITheme {
  const dark = document.documentElement.dataset.theme === "dark";
  const paper = pageColor("--paper", dark ? "#1c1c1c" : "#fdfdfd");
  const ink = pageColor("--ink", dark ? "#eeeeee" : "#222222");
  return { ...(dark ? DARK : LIGHT), background: paper, foreground: ink, cursor: ink, cursorAccent: paper, selectionBackground: dark ? "#3a5f8f" : "#b6d6ff", // No scrollbar drawn (kumo, 2026-12-08: scroll areas show none); the wheel and a finger scroll.
    scrollbarSliderBackground: "#00000000", scrollbarSliderHoverBackground: "#00000000", scrollbarSliderActiveBackground: "#00000000" };
}

/** What a program asks its terminal (where the cursor is, what it is, a colour) is answered by
 *  the server, which reads the same bytes (internal/term/screen.go): the page says nothing, so
 *  that two pages on one terminal, or one drawing what was written before it came, answer nothing
 *  twice or late. */
function mute(term: Terminal) {
  const p = term.parser;
  const yes = () => true;
  p.registerCsiHandler({ final: "n" }, yes);
  p.registerCsiHandler({ prefix: "?", final: "n" }, yes);
  p.registerCsiHandler({ final: "c" }, yes);
  p.registerCsiHandler({ prefix: ">", final: "c" }, yes);
  p.registerCsiHandler({ prefix: "=", final: "c" }, yes);
  p.registerCsiHandler({ intermediates: "$", final: "p" }, yes);
  p.registerCsiHandler({ prefix: "?", intermediates: "$", final: "p" }, yes);
  p.registerCsiHandler({ prefix: ">", final: "q" }, yes);
  // The window's size and place asked for (14, 16, 18…); the rest of CSI t is left as it is.
  p.registerCsiHandler({ final: "t" }, (ps) => typeof ps[0] === "number" && ps[0] >= 11 && ps[0] <= 21);
  for (const n of [4, 10, 11, 12]) p.registerOscHandler(n, (d) => d.includes("?"));
  p.registerDcsHandler({ intermediates: "$", final: "q" }, yes);
  p.registerDcsHandler({ intermediates: "+", final: "q" }, yes);
}

/** What a key of the row under the terminal types: its bytes, or by the cursor keys' mode. */
type Typed = string | ((app: boolean) => string);
const ARROW = (c: string): Typed => (app) => "\x1b" + (app ? "O" : "[") + c;

/** A character as typed with Ctrl held: its control code; one that has none, as it is. */
function withCtrl(d: string): string {
  if (d.length !== 1) return d;
  if (d === " ") return "\x00";
  if (d === "?") return "\x7f";
  const c = d.toUpperCase().charCodeAt(0);
  return c >= 64 && c <= 95 ? String.fromCharCode(c - 64) : d;
}

/** A key of the row: pressed, it types (held, again and again where it repeats) and takes no
 *  focus from the terminal, so a phone's keyboard stays up. */
function RowKey({ label, on, off, down, repeat, children }: { label: string; on?: boolean; off: boolean; down: () => void; repeat?: boolean; children: ReactNode }) {
  const held = useRef<{ wait?: ReturnType<typeof setTimeout>; tick?: ReturnType<typeof setInterval> }>({});
  const up = () => {
    clearTimeout(held.current.wait);
    clearInterval(held.current.tick);
    held.current = {};
  };
  useEffect(() => up, []);
  return (
    <button
      type="button"
      aria-label={label}
      aria-pressed={on}
      disabled={off}
      onMouseDown={(e) => e.preventDefault()}
      onPointerDown={(e) => {
        e.preventDefault();
        up();
        down();
        if (repeat) held.current.wait = setTimeout(() => (held.current.tick = setInterval(down, 70)), 350);
      }}
      onPointerUp={up}
      onPointerLeave={up}
      onPointerCancel={up}
      onContextMenu={(e) => e.preventDefault()}
      className={cn("g-press no-ring grid h-9 min-w-0 flex-1 touch-none place-items-center rounded-md text-[length:calc(13px*var(--s))] text-ink-2 select-none disabled:opacity-40", on && "g-picked text-ink")}
    >
      {children}
    </button>
  );
}

/** The terminal drawn: xterm.js on the terminal's socket, for as long as the window keeps it. on:
 *  it is the one seen (typed to). onDrew: once, as it has first drawn what it was sent. */
function TermView({ x, on, onDown, onDrew }: { x: Term; on: boolean; onDown: (id: string, down: boolean) => void; onDrew: (id: string) => void }) {
  useLang();
  const box = useRef<HTMLDivElement>(null);
  // A person's shell is as large as its window; a command line keeps the size it was opened at.
  const own = !x.line;
  const touch = useMedia("(pointer: coarse)");
  // The row's keys type through this; Ctrl held for the next character typed.
  const type = useRef<(k: Typed) => void>(() => {});
  const [ctrl, setCtrl] = useState(false);
  const ctrlNow = useRef(false);
  ctrlNow.current = ctrl;
  const live = useRef<Terminal | null>(null);
  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const term = new Terminal({ cols: x.cols, rows: x.rows, fontFamily: MONO, fontSize: 13, lineHeight: 1.25, cursorBlink: true, scrollback: 10000, macOptionIsMeta: true, theme: theme() });
    term.open(el);
    mute(term);
    live.current = term;
    let ws: WebSocket | null = null;
    let at = 0; // where the next byte to come is, in all the program wrote
    let over = false; // the program ended
    let gone = false; // the window put it away
    let again: ReturnType<typeof setTimeout> | undefined;
    const enc = new TextEncoder();
    // Drawn: what came first written and painted, or a moment after hello with nothing to come.
    let told = false;
    let wait: ReturnType<typeof setTimeout> | undefined;
    const drew = () => {
      if (told || gone) return;
      told = true;
      requestAnimationFrame(() => requestAnimationFrame(() => !gone && onDrew(x.id)));
    };
    const up = () => ws?.readyState === WebSocket.OPEN;
    const say = (m: object) => up() && ws!.send(JSON.stringify(m));
    const sized = () => say({ t: "resize", cols: term.cols, rows: term.rows });
    const screen = el.querySelector<HTMLElement>(".xterm-screen");
    /** A cell's size: xterm.js makes its screen as wide and tall as its cells are. */
    const cell = () => {
      const w = parseFloat(screen?.style.width ?? "") / term.cols;
      const h = parseFloat(screen?.style.height ?? "") / term.rows;
      return w > 0 && h > 0 ? { w, h } : null;
    };
    // As many columns and rows as its box holds, by the box's own size (not the window's as it
    // unfolds); the scrollbar's room kept only where one is drawn (a mouse).
    const size = () => {
      if (!own || over || gone) return;
      const c = cell();
      const css = getComputedStyle(el);
      const w = parseFloat(css.width);
      const h = parseFloat(css.height);
      if (!c || !(w > 0) || !(h > 0)) return;
      const cols = Math.max(2, Math.floor((w - (fine() ? 14 : 0)) / c.w));
      const rows = Math.max(1, Math.floor(h / c.h));
      if (cols !== term.cols || rows !== term.rows) term.resize(cols, rows);
    };
    // Its box changing size (a phone's keyboard coming up, the window dragged): once it rests.
    let resting: ReturnType<typeof setTimeout> | undefined;
    const later = () => (clearTimeout(resting), (resting = setTimeout(size, 60)));
    type.current = (k) => {
      if (over) return;
      term.input(typeof k === "string" ? k : k(term.modes.applicationCursorKeysMode), true);
    };
    const heard = [
      term.onData((d) => {
        if (ctrlNow.current) (setCtrl(false), (d = withCtrl(d)));
        if (up()) ws!.send(enc.encode(d));
      }),
      term.onBinary((d) => up() && ws!.send(Uint8Array.from(d, (c) => c.charCodeAt(0)))),
      term.onResize(() => own && sized()),
    ];

    // A finger's drag scrolls it, line by line as far as the finger went, and on a while once let
    // go: what was written before, or in a program that has the whole screen (less, vim) what a
    // wheel is to it. Across, a command line's own scrolling (the browser's).
    let from: { y: number; x: number; at: number } | null = null;
    let owed = 0; // the part of a line dragged and not yet scrolled
    let speed = 0; // px a ms, as the finger left
    let glide = 0;
    let dragged = false;
    const scroll = (dy: number, x: number, y: number) => {
      const c = cell();
      if (!c) return;
      owed += dy / c.h;
      const lines = Math.trunc(owed);
      if (!lines) return;
      owed -= lines;
      if (term.buffer.active.type !== "alternate") return term.scrollLines(lines);
      // A program that reads the mouse (vim with its mouse on, tmux): the wheel, where the finger
      // is, as xterm.js tells it (heard on its own element: its scroller under it keeps a wheel
      // to itself). One that does not (less, man): an arrow key a line, as a wheel is there.
      if (term.modes.mouseTrackingMode !== "none") for (let i = 0; i < Math.abs(lines); i++) term.element?.dispatchEvent(new WheelEvent("wheel", { deltaY: Math.sign(lines), deltaMode: WheelEvent.DOM_DELTA_LINE, clientX: x, clientY: y, bubbles: true, cancelable: true }));
      else if (up()) ws!.send(enc.encode(("\x1b" + (term.modes.applicationCursorKeysMode ? "O" : "[") + (lines < 0 ? "A" : "B")).repeat(Math.abs(lines))));
    };
    const touchStart = (e: TouchEvent) => {
      cancelAnimationFrame(glide);
      const t = e.touches[0];
      from = e.touches.length === 1 && t ? { y: t.clientY, x: t.clientX, at: e.timeStamp } : null;
      owed = speed = 0;
      dragged = false;
    };
    const touchMove = (e: TouchEvent) => {
      const t = e.touches[0];
      if (!from || !t) return;
      const dy = from.y - t.clientY;
      const dx = from.x - t.clientX;
      if (!dragged && Math.abs(dy) < 6) return;
      // Across more than along, in a command line wider than its window: the browser's.
      if (!dragged && !own && Math.abs(dx) > Math.abs(dy)) return void (from = null);
      dragged = true;
      if (e.cancelable) e.preventDefault();
      const dt = Math.max(1, e.timeStamp - from.at);
      speed = 0.7 * (dy / dt) + 0.3 * speed;
      scroll(dy, t.clientX, t.clientY);
      from = { y: t.clientY, x: t.clientX, at: e.timeStamp };
    };
    const touchEnd = (e: TouchEvent) => {
      const was = from;
      from = null;
      if (!was || !dragged || e.timeStamp - was.at > 80 || Math.abs(speed) < 0.2) return;
      let last = performance.now();
      const step = (now: number) => {
        const dt = Math.min(40, now - last);
        last = now;
        scroll(speed * dt, was.x, was.y);
        speed *= Math.pow(0.996, dt);
        if (Math.abs(speed) > 0.03) glide = requestAnimationFrame(step);
      };
      glide = requestAnimationFrame(step);
    };
    el.addEventListener("touchstart", touchStart, { passive: true });
    el.addEventListener("touchmove", touchMove, { passive: false });
    el.addEventListener("touchend", touchEnd, { passive: true });
    el.addEventListener("touchcancel", touchEnd, { passive: true });

    const connect = () => {
      const sock = new WebSocket(`${location.protocol === "https:" ? "wss:" : "ws:"}//${location.host}/v1/internal/terms/${encodeURIComponent(x.id)}/ws?from=${at}`);
      sock.binaryType = "arraybuffer";
      ws = sock;
      sock.onmessage = (e) => {
        if (gone || sock !== ws) return;
        if (typeof e.data !== "string") {
          const b = new Uint8Array(e.data as ArrayBuffer);
          at += b.length;
          return term.write(b, drew);
        }
        let m: { t?: string; cols?: number; rows?: number; at?: number; exit?: number; signal?: string };
        try {
          m = JSON.parse(e.data);
        } catch {
          return;
        }
        switch (m.t) {
          case "hello":
            onDown(x.id, false);
            clearTimeout(wait);
            wait = setTimeout(drew, 150);
            // Its bytes do not go on from what is drawn: drawn anew from where they start.
            if (m.at !== at) (term.reset(), (at = m.at ?? 0));
            if (own) (size(), sized());
            else if (m.cols && m.rows) term.resize(m.cols, m.rows);
            break;
          case "size":
            if (m.cols && m.rows && (m.cols !== term.cols || m.rows !== term.rows)) term.resize(m.cols, m.rows);
            break;
          case "cut":
            term.reset();
            at = m.at ?? at;
            break;
          case "exit":
            over = true;
            term.options.disableStdin = true;
            // Nothing is typed into it any more: no cursor waits there.
            term.write("\x1b[?25l");
            termExited(x, m.exit, m.signal);
            sock.close();
            break;
        }
      };
      sock.onclose = () => {
        if (gone || over || sock !== ws) return;
        onDown(x.id, true);
        again = setTimeout(connect, 1500);
      };
    };
    connect();
    const ro = new ResizeObserver(later);
    ro.observe(el);
    const mo = new MutationObserver(() => (term.options.theme = theme()));
    mo.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
    if (on) term.focus();
    return () => {
      gone = true;
      onDown(x.id, false);
      live.current = null;
      clearTimeout(again);
      clearTimeout(wait);
      clearTimeout(resting);
      cancelAnimationFrame(glide);
      type.current = () => {};
      el.removeEventListener("touchstart", touchStart);
      el.removeEventListener("touchmove", touchMove);
      el.removeEventListener("touchend", touchEnd);
      el.removeEventListener("touchcancel", touchEnd);
      ro.disconnect();
      mo.disconnect();
      heard.forEach((h) => h.dispose());
      ws?.close();
      term.dispose();
    };
  }, [x.id]);
  // Seen again (its tab pressed): typed to.
  useEffect(() => {
    if (on) live.current?.focus();
  }, [on]);
  const key = (k: Typed) => () => type.current(k);
  return (
    <>
      {/* Its box by the window's edges, not by what is in it: what it holds never sizes it.
          xterm.js paints its scroller black under the page's paper, which showed as a hairline
          round it where the window's width is no whole pixel: none. No scrollbar under a finger. */}
      <div className={cn("relative min-h-0 flex-1", own ? "overflow-hidden" : "no-bar mx-3 mb-3 overflow-auto")}>
        <div ref={box} className={cn("[&_.xterm-viewport]:bg-transparent! pointer-coarse:[&_.scrollbar]:hidden!", own ? "absolute inset-x-3 top-0 bottom-3 touch-none" : "h-max min-h-full w-max min-w-full touch-pan-x")} />
      </div>
      {touch && (
        <div className="flex shrink-0 gap-1 px-3 pb-3">
          <RowKey label="Esc" off={!!x.ended} down={key("\x1b")}>Esc</RowKey>
          <RowKey label="Tab" off={!!x.ended} down={key("\t")}>Tab</RowKey>
          <RowKey label="Ctrl" off={!!x.ended} on={ctrl} down={() => setCtrl((v) => !v)}>Ctrl</RowKey>
          <RowKey label={t("tty.left")} off={!!x.ended} repeat down={key(ARROW("D"))}><ArrowLeft size={16} /></RowKey>
          <RowKey label={t("tty.down")} off={!!x.ended} repeat down={key(ARROW("B"))}><ArrowDown size={16} /></RowKey>
          <RowKey label={t("tty.up")} off={!!x.ended} repeat down={key(ARROW("A"))}><ArrowUp size={16} /></RowKey>
          <RowKey label={t("tty.right")} off={!!x.ended} repeat down={key(ARROW("C"))}><ArrowRight size={16} /></RowKey>
        </div>
      )}
    </>
  );
}
