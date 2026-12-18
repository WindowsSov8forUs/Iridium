// The desktop app's key at the top bar's right (irapp.ts): in the app only. Pressed, the app's own
// window comes (internal/desktop/picker.go, web/src/appwin): 服务器 and 授权操作; the app's own, so
// this page cannot press its switches. Pressed again, that window goes.
import { MonitorSmartphone } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { api } from "./api/client";
import { useMe } from "./data";
import { t } from "./i18n";
import { ask, useApp, useChrome, useWinMax } from "./irapp";
import { go, over, route } from "./route";
import { IconKey } from "./ui";
import { WinKeyPair } from "./winkey";

export function AppKey() {
  const app = useApp();
  if (!app || app.rail) return null;
  return (
    <IconKey
      label={t("app.title")}
      tipSide="bottom"
      onClick={() => ask("home")}
    >
      <MonitorSmartphone size={16} />
    </IconKey>
  );
}

/** Who this page is, told to the app. Once in the page. In a Mac window's top strip the key was
 *  tried and taken back (kumo, 2026-11-22: pressed twice there, the window went full screen). */
export function AppTell() {
  const inApp = !!useApp();
  useTellMe(inApp);
  useGiveJoinCode();
  useClosePage(inApp);
  return null;
}

/** ⌘W, Ctrl+W in the app (internal/desktop/chrome.go closePage; kumo, 2026-11-22): the page in
 *  front shut, the window only from the first page. The settings' dialog shuts as by Esc; a chat
 *  goes back to nothing open; with nothing open, the window closes. */
function useClosePage(inApp: boolean) {
  useEffect(() => {
    if (!inApp) return;
    const w = window as unknown as { __irClosePage?: () => void };
    w.__irClosePage = () => {
      const r = route();
      if (over(r)) {
        const at = document.activeElement ?? document.body;
        at.dispatchEvent(
          new KeyboardEvent("keydown", {
            key: "Escape",
            code: "Escape",
            bubbles: true,
          }),
        );
      } else if (r.name !== "home") go({ name: "home" });
      else ask("win", "close");
    };
    return () => void delete w.__irClosePage;
  }, [inApp]);
}

/** The window's keys at the top bar's right end, in the app only (winkey.tsx; kumo, 2026-11-22): no
 *  title bar on a Mac or on Windows. As the app says (internal/desktop/chrome.go winChrome, kumo
 *  #185): the three, close alone, or none (a Mac's own); none here, the place is still marked as
 *  keys given (data-win-keys), so the app adds none of its own above the page (chrome.go
 *  chromeJS). */
export function WinKeys({ className }: { className?: string }) {
  const app = useApp();
  const full = useWinMax();
  const chrome = useChrome();
  // Only an app that has no title bar and takes the keys (it says its system, os): one from before
  // keeps its own frame, and would take a press for nothing.
  if (!app?.os) return null;
  const keys = chrome?.keys ?? "right";
  if (keys !== "right" && keys !== "close") return <span data-win-keys="" hidden />;
  return (
    <WinKeyPair
      mac={app.os === "darwin"}
      full={full}
      closeOnly={keys === "close"}
      ask={(v) => ask("win", v)}
      labels={{
        min: t("app.min"),
        max: t("app.max"),
        restore: t("app.restore"),
        full: t("app.full"),
        unfull: t("app.unfull"),
        close: t("app.close"),
      }}
      className={className}
    />
  );
}

/** What starts a top bar at the window's left edge in the app (kumo #185): the room the window's
 *  own keys and the rail's key take over it (a Mac's own, the hidden rail's). Nothing in a browser
 *  or an app of before. */
export function AppLead() {
  const inset = useChrome()?.inset ?? 0;
  return inset > 0 ? <span aria-hidden className="shrink-0" style={{ width: inset }} /> : null;
}

/** The name at the sidebar's top left: Iridium, or in the app the name this Iridium goes by in it
 *  (its windows' titles, the task bar's; kumo, 2026-11-22: one person, several Iridiums, a window
 *  each). Pressed, home (kumo, 2026-11-26); in the app, a right click makes it a field, the app's
 *  alone: the Iridium knows nothing of it. */
export function AppName() {
  const app = useApp();
  const [editing, setEditing] = useState(false);
  const done = useRef(false);
  // An app from before (no os in its hello) takes no name: the mark's name, as in a browser.
  const named = !!app?.os;
  const name = (named && app.title) || "Iridium";
  if (named && editing) {
    const end = (v?: string) => {
      if (done.current) return;
      done.current = true;
      setEditing(false);
      if (v !== undefined && v.trim() !== (app.title ?? ""))
        ask("title", v.trim() === "Iridium" ? "" : v.trim());
    };
    return (
      <input
        autoFocus
        aria-label={t("app.rename")}
        defaultValue={app.title ?? ""}
        placeholder="Iridium"
        maxLength={40}
        onFocus={(e) => e.currentTarget.select()}
        onKeyDown={(e) => {
          e.stopPropagation();
          if (e.nativeEvent.isComposing || e.keyCode === 229) return;
          if (e.key === "Enter") end(e.currentTarget.value);
          else if (e.key === "Escape") end();
        }}
        onBlur={(e) => end(e.currentTarget.value)}
        className="no-ring h-7 w-full min-w-0 rounded-sm g-field px-1.5 text-base font-semibold tracking-[-0.01em] placeholder:text-ink-4"
      />
    );
  }
  return (
    <button
      type="button"
      onClick={() => go({ name: "home" })}
      onContextMenu={
        named
          ? (e) => {
              e.preventDefault();
              done.current = false;
              setEditing(true);
            }
          : undefined
      }
      // Pointed at, a box with as much room either side of the word, its left margin taken back
      // so the word stays put, a little air left before the link's dot; as high as the strip's
      // keys, centred with the mark (kumo, 2026-12-08: it hugged the word and touched "134ms").
      className="-ml-2 -mr-0.5 flex h-7 min-w-0 items-center rounded-md px-2 text-left text-base font-semibold tracking-[-0.01em] hover:g-picked"
    >
      <span className="min-w-0 truncate">{name}</span>
    </button>
  );
}

/** When the app was last given a join code: not again at once (the join takes a moment). */
let gave = 0;

/** In the app, logged in: this computer's join to this Iridium, on with nothing to come in by,
 *  is given a join code of this login's, and comes in as its computer with nobody asked (kumo,
 *  2026-12-04). The join is turned on in the app alone (irapp.ts AppServer.wants). */
function useGiveJoinCode() {
  const app = useApp();
  const me = useMe().data;
  const wants = !!me && !!app?.servers.find((s) => s.current)?.wants;
  useEffect(() => {
    if (!wants || Date.now() - gave < 30_000) return;
    gave = Date.now();
    api.joinCode().then(
      (c) => ask("joincode", c.code),
      () => {},
    );
  }, [wants, app]);
}

/** In the app, who this page is (name, face) told to it, for its own page's list of Iridiums. */
function useTellMe(inApp: boolean) {
  const me = useMe().data;
  const name = me?.name ?? "";
  const avatar = me?.avatar ?? "";
  useEffect(() => {
    if (!inApp || !name) return;
    let gone = false;
    const tell = (face: string) =>
      !gone && ask("me", JSON.stringify({ name, avatar: face }));
    if (!avatar) return void tell("");
    fetch(avatar)
      .then((r) => (r.ok ? r.blob() : Promise.reject()))
      .then(
        (b) =>
          new Promise<string>((done) => {
            const f = new FileReader();
            f.onload = () => done(String(f.result));
            f.readAsDataURL(b);
          }),
      )
      .then(tell, () => tell(""));
    return () => void (gone = true);
  }, [inApp, name, avatar]);
}
