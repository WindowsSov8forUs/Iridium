// The terminals (docs/term.md): the list of them, and the one window that draws one
// (tty/window.tsx, loaded as it is first wanted: xterm.js is in it alone). One function opens it
// from every key (docs/前端设计规范.md "入口可以有几处，实现只有一个"): a computer's list in its
// detail, an ir sh step's card. What it draws is here before it opens: the list (kept fresh by the
// stream's count "terms") and the window's code.
import { useEffect, useSyncExternalStore } from "react";
import { api, queryClient } from "../api/client";
import { useQuery } from "../api/query";
import type { App, Me, Term } from "../api/types.gen";
import { t } from "../i18n";
import { useCarried } from "../store";
import { errText, toast } from "../toast";

const NONE: Term[] = [];
// A daemon from before terminals answers no list: none.
export const termsQ = { queryKey: ["terms"], queryFn: () => api.terms().then((l) => (Array.isArray(l) ? l : NONE), () => NONE), staleTime: 30_000 };

/** The count of terminal changes last acted on, once for all the hook's users. */
let seen: number | undefined;

/** The terminals this login may use, as the stream says they changed. */
export function useTerms(): Term[] {
  const changed = useCarried<number>("terms");
  useEffect(() => {
    if (changed === undefined || changed === seen) return;
    const first = seen === undefined;
    seen = changed;
    if (!first) void queryClient.invalidateQueries({ queryKey: ["terms"] });
  }, [changed]);
  return useQuery({ ...termsQ, placeholderData: NONE }).data ?? NONE;
}

/** The window's code, fetched once. */
let code: Promise<unknown> | undefined;
export const loadTermWindow = () => (code ??= import("./window").catch((e) => ((code = undefined), Promise.reject(e))));

/** What a key that opens a terminal fetches as it is pointed at or pressed. */
export const termAhead = () => void Promise.all([loadTermWindow(), queryClient.prefetchQuery(termsQ)]).catch(() => {});

/** What a menu that lists terminals fetches while idle: the list alone, not the window's code. */
export const termsAhead = () => void queryClient.prefetchQuery(termsQ).catch(() => {});

let shown: string | null = null;
let asked = 0;
const heard = new Set<() => void>();
const tell = () => heard.forEach((f) => f());
const hear = (f: () => void) => (heard.add(f), () => void heard.delete(f));

/** Opens terminal id in the window, once its code and the list are here. One not there any more
 *  (it ended ten minutes ago) is said so, and nothing opens. */
export function showTerm(id: string): void {
  const n = ++asked;
  void Promise.all([loadTermWindow(), queryClient.fetchQuery({ ...termsQ, staleTime: 0 })]).then(
    ([, list]) => {
      if (n !== asked) return;
      if (!list.some((x) => x.id === id)) return void toast(t("tty.gone"));
      shown = id;
      tell();
    },
    (e) => toast(t("tty.failed"), { error: true, description: errText(e) }),
  );
}

/** Puts the window away; the terminal runs on. */
export function hideTerm(): void {
  asked++;
  if (!shown) return;
  shown = null;
  tell();
}

/** The terminal the window shows, null with none. */
export const useShownTerm = () => useSyncExternalStore(hear, () => shown);

/** Whether who looks (me) may open a shell at app a's computer: Iridium's own, one who manages;
 *  another, its owner (or the host), while it is connected with command lines on. Not Windows:
 *  no terminal opens there (docs/term.md). */
export function mayShell(a: App, me?: Me | null): boolean {
  if (a.host) return !!me && (!!me.host || (!!me.web && !me.guest));
  const m = a.computer;
  return !!m?.shell && a.online && m.os !== "windows" && (!!me?.host || (!!me?.login && a.owner?.id === me.login));
}

/** A new shell at computer ("": Iridium's own), opened in the window. from: the channel whose
 *  menu opened it (its agents are told of it while it runs) and the folder it starts in. */
export async function openShell(computer: string, from?: { channel?: string; cwd?: string }): Promise<void> {
  try {
    await loadTermWindow();
    // A usual window's size till the page says its own, as it draws.
    const made = await api.termNew({ ...(computer ? { computer } : {}), ...(from?.channel ? { channel: from.channel } : {}), ...(from?.cwd ? { cwd: from.cwd } : {}), cols: 100, rows: 30 });
    queryClient.setQueryData<Term[]>(["terms"], (l) => [...(l ?? []).filter((x) => x.id !== made.id), made]);
    shown = made.id;
    asked++;
    tell();
  } catch (e) {
    toast(t("tty.failed"), { error: true, description: errText(e) });
  }
}

/** A terminal's name: a command line by its line; a shell as Shell and the four hex digits of its
 *  id, which tell two shells apart (kumo, 2026-12-05). */
export function termName(x: Term): string {
  return x.line || t("tty.shell") + " " + x.id.replace(/^t-/, "");
}

/** How a terminal stands, in a word. */
export function termState(x: Term): string {
  if (!x.ended) return t("tty.running");
  if (x.signal) return t("tty.signal", { signal: x.signal });
  if (x.exit === undefined || x.exit === null) return t("tty.ended");
  return t("tty.code", { code: String(x.exit) });
}

/** The terminal an ir sh step names: the one its command reads or types into, or the one its
 *  answer says still runs. */
export function termNamed(command?: string, answer?: string): string | undefined {
  return /(?:^|[\s;&|(])ir sh (t-[0-9a-f]{4})(?:\s|$)/.exec(command ?? "")?.[1] ?? /\[still running: (t-[0-9a-f]{4})\./.exec(answer ?? "")?.[1];
}
