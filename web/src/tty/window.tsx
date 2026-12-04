// A terminal in a window over the page (docs/term.md; kumo, 2026-12-04: a page of its own for one
// terminal by its ID, of the kind of the settings, the usage and a session's record): the file
// browser's window (file-window.tsx), as tall. Its head: what runs in it, where, how it stands,
// the key that ends it. Its body: xterm.js drawing the program's bytes as they come over the
// terminal's socket, what is typed going back the same way. A person's shell takes the window's
// size; an agent's command line keeps its own (it is read at that size) and scrolls sideways.
// Under a finger (kumo, 2026-12-05): a drag scrolls it, no scrollbar is drawn, and a row of the
// keys a phone's keyboard has not (Esc, Tab, Ctrl, the arrows) stands under it.
// Escape is the program's key here, not the window's: the window shuts by its key or a press
// outside, and the terminal runs on. Loaded as it is first wanted (tty/open.ts): xterm.js is in
// this part alone.
import { Dialog } from "@base-ui/react/dialog";
import { Terminal, type ITheme } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { ArrowDown, ArrowLeft, ArrowRight, ArrowUp, Square, SquareTerminal, X } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { api } from "../api/client";
import type { Term } from "../api/types.gen";
import { useMachines } from "../data";
import { FileWindow } from "../file-window";
import { t, useLang } from "../i18n";
import { errText, toast } from "../toast";
import { cn, fine, IconKey, PHONE, SureKey, useMedia } from "../ui";
import { hideTerm, termName, termState, useShownTerm, useTerms } from "./open";

const stop = (e: { stopPropagation: () => void }) => e.stopPropagation();

/** The window, shut till a terminal is shown; what it showed kept as it shuts. */
export default function TermWindow() {
  const id = useShownTerm();
  const terms = useTerms();
  const now = id ? terms.find((x) => x.id === id) : undefined;
  const last = useRef(now);
  if (now) last.current = now;
  const phone = useMedia(PHONE);
  const at = last.current;
  return (
    <Dialog.Root
      open={!!id}
      onOpenChange={(o, d) => {
        if (o) return;
        // Escape goes to the program (vi, a prompt), never shuts its window.
        if (d.reason === "escape-key") return d.cancel();
        hideTerm();
      }}
    >
      {/* A phone's by the small viewport: a browser's bar sliding in or out does not resize it. */}
      <FileWindow className={phone ? "h-[min(640px,86svh)]" : "h-[min(720px,90dvh)]"}>
        {/* Presses in it are its own: not the page's under it in React's tree. */}
        <div className="contents" onClick={stop} onDoubleClick={stop} onContextMenu={stop} onPointerDown={stop} onMouseDown={stop} onTouchStart={stop}>
          {at && <TermPage key={at.id} x={at} />}
        </div>
      </FileWindow>
    </Dialog.Root>
  );
}

/** Its body: the head, the terminal. */
function TermPage({ x }: { x: Term }) {
  useLang();
  const ms = useMachines(true);
  const m = ms.find((c) => c.id === x.computer);
  const [down, setDown] = useState(false);
  const end = () => void api.termStop(x.id).catch((e) => toast(t("tty.stop"), { error: true, description: errText(e) }));
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <header className="flex h-12 shrink-0 items-center gap-1 px-3 pointer-coarse:h-13">
        <Dialog.Title className="flex min-w-0 flex-1 items-center gap-2 px-1 text-sm font-medium text-ink-2">
          <SquareTerminal size={17} aria-hidden className="shrink-0" />
          <span className={cn("min-w-0 truncate", x.line && "font-mono text-[13px] font-normal")}>{termName(x)}</span>
        </Dialog.Title>
        <span className="flex shrink-0 items-center gap-3 px-2 text-xs text-ink-3 tabular-nums">
          <span>{x.computer === "local" ? "Iridium" : (m?.name ?? "")}</span>
          <span>{down && !x.ended ? t("tty.offline") : termState(x)}</span>
        </span>
        {!x.ended && (
          <SureKey label={t("tty.stop")} sure={t("tty.stopSure")} run={end}>
            <Square size={13} fill="currentColor" />
          </SureKey>
        )}
        <Dialog.Close render={<IconKey label={t("nav.close")} className="-mr-1" />}>
          <X size={17} />
        </Dialog.Close>
      </header>
      <TermView x={x} onDown={setDown} />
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
  return { ...(dark ? DARK : LIGHT), background: paper, foreground: ink, cursor: ink, cursorAccent: paper, selectionBackground: dark ? "#3a5f8f" : "#b6d6ff", scrollbarSliderBackground: pageColor("--ink-4", "#888888") + "66" };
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
      className={cn("g-press no-ring grid h-9 min-w-0 flex-1 touch-none place-items-center rounded-md text-[13px] text-ink-2 select-none disabled:opacity-40", on && "g-picked text-ink")}
    >
      {children}
    </button>
  );
}

/** The terminal drawn: xterm.js on the terminal's socket, for as long as the window shows it. */
function TermView({ x, onDown }: { x: Term; onDown: (down: boolean) => void }) {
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
  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const term = new Terminal({ cols: x.cols, rows: x.rows, fontFamily: MONO, fontSize: 13, lineHeight: 1.25, cursorBlink: true, scrollback: 10000, macOptionIsMeta: true, theme: theme() });
    term.open(el);
    mute(term);
    let ws: WebSocket | null = null;
    let at = 0; // where the next byte to come is, in all the program wrote
    let over = false; // the program ended
    let gone = false; // the window put it away
    let again: ReturnType<typeof setTimeout> | undefined;
    const enc = new TextEncoder();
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
        if (sock !== ws) return;
        if (typeof e.data !== "string") {
          const b = new Uint8Array(e.data as ArrayBuffer);
          at += b.length;
          return term.write(b);
        }
        let m: { t?: string; cols?: number; rows?: number; at?: number };
        try {
          m = JSON.parse(e.data);
        } catch {
          return;
        }
        switch (m.t) {
          case "hello":
            onDown(false);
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
            break;
        }
      };
      sock.onclose = () => {
        if (gone || over || sock !== ws) return;
        onDown(true);
        again = setTimeout(connect, 1500);
      };
    };
    connect();
    const ro = new ResizeObserver(later);
    ro.observe(el);
    const mo = new MutationObserver(() => (term.options.theme = theme()));
    mo.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
    term.focus();
    return () => {
      gone = true;
      clearTimeout(again);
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
  }, [x.id]); // eslint-disable-line react-hooks/exhaustive-deps
  const key = (k: Typed) => () => type.current(k);
  return (
    <>
      {/* Its box by the window's edges, not by what is in it: what it holds never sizes it.
          xterm.js paints its scroller black under the page's paper, which showed as a hairline
          round it where the window's width is no whole pixel: none. No scrollbar under a finger. */}
      <div className={cn("relative min-h-0 flex-1", own ? "overflow-hidden" : "mx-3 mb-3 overflow-auto")}>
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
