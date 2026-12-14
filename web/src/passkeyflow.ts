import { useEffect, useRef, useState } from "react";
import { api } from "./api/client";
import { t } from "./i18n";
import { ask, inApp } from "./irapp";
import { bindPasskeyHere } from "./passkeybind";
import { errText } from "./toast";

interface BrowserBinding {
  before: Set<string>;
  url: string;
}

/** Whether passkey binding should hand off to the public origin URL (desktop WebView or local HTTP). */
export function needsBrowserBind(publicOrigin?: string): boolean {
  if (inApp()) return true;
  if (publicOrigin) {
    try {
      return new URL(publicOrigin).origin !== location.origin;
    } catch {
      return false;
    }
  }
  return location.protocol !== "https:" && location.hostname !== "localhost" && location.hostname !== "127.0.0.1";
}

/** Binds a passkey directly in a public HTTPS browser, or via a one-time public-origin link from
 *  the desktop WebView or a local/LAN HTTP page, polling until a new credential appears. */
export function usePasskeyFlow(
  login: string,
  onBound: () => void,
  opts?: { onError?: (message: string) => void; publicOrigin?: string },
) {
  const [handoff, setHandoff] = useState<BrowserBinding | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const visit = useRef(0);
  const callbacks = useRef({ onBound, onError: opts?.onError });
  callbacks.current = { onBound, onError: opts?.onError };
  useEffect(
    () => () => {
      ++visit.current;
    },
    [login],
  );

  function failed(message: string) {
    setError(message);
    callbacks.current.onError?.(message);
  }

  useEffect(() => {
    if (!handoff) return;
    let active = true;
    let timer: number;
    const poll = async () => {
      try {
        const { passkeys } = await api.passkeys(login);
        if (active && passkeys.some((key) => !handoff.before.has(key.id))) {
          setHandoff(null);
          if (inApp()) ask("bound");
          callbacks.current.onBound();
          return;
        }
      } catch {
        // The daemon may restart while the browser is open.
      }
      if (active) timer = window.setTimeout(poll, 850);
    };
    const opened = (e: Event) => {
      if ((e as CustomEvent).detail?.bindOpen !== false) return;
      active = false;
      setHandoff(null);
      failed(t("passkey.openFailed"));
    };
    if (inApp()) {
      window.addEventListener("ir-app", opened);
      ask("bind-browser", handoff.url);
    } else {
      window.open(handoff.url, "_blank", "noopener,noreferrer");
    }
    if (active) void poll();
    return () => {
      active = false;
      clearTimeout(timer);
      if (inApp()) window.removeEventListener("ir-app", opened);
    };
  }, [login, handoff]);

  async function bind() {
    if (busy || !login) return;
    const current = visit.current;
    setBusy(true);
    setError("");
    try {
      if (needsBrowserBind(opts?.publicOrigin)) {
        const before = handoff?.before ?? new Set((await api.passkeys(login)).passkeys.map((key) => key.id));
        const { url } = await api.passkeyLink(login);
        if (current === visit.current) setHandoff({ before, url });
      } else {
        await bindPasskeyHere(login);
        if (current === visit.current) callbacks.current.onBound();
      }
    } catch (e) {
      if (current === visit.current) failed(errText(e));
    } finally {
      if (current === visit.current) setBusy(false);
    }
  }
  return { bind, busy, waiting: !!handoff, link: handoff?.url ?? "", error };
}
