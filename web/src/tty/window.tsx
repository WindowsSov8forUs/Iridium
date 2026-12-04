// A terminal in a window over the page (docs/term.md; kumo, 2026-12-04: a page of its own for one
// terminal by its ID, of the kind of the settings, the usage and a session's record): the file
// browser's window (file-window.tsx), as tall. Its head: what runs in it, where, how it stands,
// the key that ends it. Its body: xterm.js drawing the program's bytes as they come over the
// terminal's socket, what is typed going back the same way. A person's shell takes the window's
// size; an agent's command line keeps its own (it is read at that size) and scrolls sideways.
// Escape is the program's key here, not the window's: the window shuts by its key or a press
// outside, and the terminal runs on. Loaded as it is first wanted (tty/open.ts): xterm.js is in
// this part alone.
import { Dialog } from "@base-ui/react/dialog";
import { FitAddon } from "@xterm/addon-fit";
import { Terminal, type ITheme } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { Square, SquareTerminal, X } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { api } from "../api/client";
import type { Term } from "../api/types.gen";
import { useMachines } from "../data";
import { FileWindow } from "../file-window";
import { t, useLang } from "../i18n";
import { errText, toast } from "../toast";
import { cn, IconKey, PHONE, SureKey, useMedia } from "../ui";
import { hideTerm, termState, useShownTerm, useTerms } from "./open";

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
      <FileWindow className={phone ? "h-[min(640px,86dvh)]" : "h-[min(720px,90dvh)]"}>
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
          <span className={cn("min-w-0 truncate", x.line && "font-mono text-[13px] font-normal")}>{x.line || t("tty.shell")}</span>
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

/** The terminal drawn: xterm.js on the terminal's socket, for as long as the window shows it. */
function TermView({ x, onDown }: { x: Term; onDown: (down: boolean) => void }) {
  const box = useRef<HTMLDivElement>(null);
  // A person's shell is as large as its window; a command line keeps the size it was opened at.
  const own = !x.line;
  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const term = new Terminal({ cols: x.cols, rows: x.rows, fontFamily: MONO, fontSize: 13, lineHeight: 1.25, cursorBlink: true, scrollback: 10000, macOptionIsMeta: true, theme: theme() });
    const fit = new FitAddon();
    term.loadAddon(fit);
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
    const size = () => {
      if (!own || over || !el.clientWidth) return;
      try {
        fit.fit();
      } catch {
        /* not laid out yet */
      }
    };
    const heard = [
      term.onData((d) => up() && ws!.send(enc.encode(d))),
      term.onBinary((d) => up() && ws!.send(Uint8Array.from(d, (c) => c.charCodeAt(0)))),
      term.onResize(() => own && sized()),
    ];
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
    const ro = new ResizeObserver(size);
    ro.observe(el);
    const mo = new MutationObserver(() => (term.options.theme = theme()));
    mo.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
    term.focus();
    return () => {
      gone = true;
      clearTimeout(again);
      ro.disconnect();
      mo.disconnect();
      heard.forEach((h) => h.dispose());
      ws?.close();
      term.dispose();
    };
  }, [x.id]); // eslint-disable-line react-hooks/exhaustive-deps
  return (
    <div className={cn("relative min-h-0 flex-1 px-3 pb-3", !own && "overflow-auto")}>
      <div ref={box} className={own ? "h-full w-full" : "h-max min-h-full w-max min-w-full"} />
    </div>
  );
}
