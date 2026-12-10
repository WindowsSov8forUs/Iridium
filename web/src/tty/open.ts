// The terminals (docs/term.md): the list of them, and the one window that draws them, a tab each
// (tty/window.tsx, loaded as it is first wanted: xterm.js is in it alone). One function opens it
// from every key (docs/前端设计规范.md "入口可以有几处，实现只有一个"): a computer's list in its
// detail, an ir sh step's card, the file browser's key beside 在此新建 (a shell in the folder
// shown), the home's capsule. What it draws is here before it opens: the list (kept fresh by the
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

let shown: string | null = null;
let asked = 0;
const heard = new Set<() => void>();
const tell = () => heard.forEach((f) => f());
const hear = (f: () => void) => (heard.add(f), () => void heard.delete(f));

/** The terminal the window was opened on from a key (an ir sh step's, a computer's list), a tab
 *  though not pinned, till the window shuts or its tab is closed. */
let from: string | null = null;
export const tabFrom = () => from;
export const useTabFrom = () => useSyncExternalStore(hear, tabFrom);

/** Whether terminal x is a tab of the window (kumo, 2026-12-09), the one rule: pinned (a person's
 *  shell; an agent's ir sh --pin), or the one the window was opened on. An agent's other command
 *  lines are not shown. */
export const isTab = (x: Term, opened: string | null) => !!x.pinned || x.id === opened;

/** A tab closed by its ×: unpinned (for everyone: it runs on, and goes ten minutes after its end),
 *  or no more the one opened on. */
export function closeTab(x: Term): void {
  if (x.id === from) {
    from = null;
    tell();
  }
  if (!x.pinned) return;
  queryClient.setQueryData<Term[]>(["terms"], (l) => l?.map((v) => (v.id === x.id ? { ...v, pinned: false } : v)));
  api.termPin(x.id, false).catch((e) => {
    toast(t("tty.untabFailed"), { error: true, description: errText(e) });
    void queryClient.invalidateQueries({ queryKey: ["terms"] });
  });
}

/** Opens terminal id in the window, once its code and the list are here, a tab while the window is
 *  open even if not pinned. One not there any more (it ended ten minutes ago) is said so, and
 *  nothing opens. */
export function showTerm(id: string): void {
  const n = ++asked;
  void Promise.all([loadTermWindow(), queryClient.fetchQuery({ ...termsQ, staleTime: 0 })]).then(
    ([, list]) => {
      if (n !== asked) return;
      if (!list.some((x) => x.id === id)) return void toast(t("tty.gone"));
      shown = from = id;
      tell();
    },
    (e) => toast(t("tty.failed"), { error: true, description: errText(e) }),
  );
}

/** Shows terminal id, one of the window's tabs, at once. */
export function pickTerm(id: string): void {
  asked++;
  shown = id;
  tell();
}

/** Puts the window away; the terminal runs on. */
export function hideTerm(): void {
  asked++;
  if (!shown) return;
  shown = from = null;
  tell();
}

/** The terminal the window shows, null with none. */
export const useShownTerm = () => useSyncExternalStore(hear, () => shown);

/** Whether who looks (me) may open a shell at app a's computer: Iridium's own, as the server says
 *  it (Me.shell: its own rule, not one drawn after it here); another, its owner or a shared login (or this machine's
 *  own way in), while it is connected with command lines on. Not Windows: no terminal opens there
 *  (docs/term.md). */
export function mayShell(a: App, me?: Me | null): boolean {
  if (a.host) return !!me?.shell;
  const m = a.computer;
  const login = me?.login;
  const allowed = !!me?.local || (!!login && (a.owner?.id === login || (me?.web && a.users?.includes(login))));
  return !!m?.shell && a.online && m.os !== "windows" && !!allowed;
}

/** A new shell at computer ("": Iridium's own), opened in the window (its tab picked), in folder
 *  cwd (none: the home there). A terminal is of its computer and who opened it, never of a channel. */
export async function openShell(computer: string, cwd?: string): Promise<void> {
  try {
    await loadTermWindow();
    // A usual window's size till the page says its own, as it draws.
    // The list asked again with it: the window's other tabs as they are now.
    const [made] = await Promise.all([api.termNew({ ...(computer ? { computer } : {}), ...(cwd ? { cwd } : {}), cols: 100, rows: 30 }), queryClient.fetchQuery({ ...termsQ, staleTime: 0 }).catch(() => {})]);
    queryClient.setQueryData<Term[]>(["terms"], (l) => [...(l ?? []).filter((x) => x.id !== made.id), made]);
    shown = made.id;
    asked++;
    tell();
  } catch (e) {
    toast(t("tty.failed"), { error: true, description: errText(e) });
  }
}

/** The home's terminal key: the window on the latest person's shell still running at computer
 *  ("": Iridium's own) that is in the window's row (pinned); none, a new shell there (kumo, 2026-12-07: a
 *  new one at each press piled up). The row's + makes another. */
export async function openTermAt(computer: string): Promise<void> {
  const n = ++asked;
  try {
    const [, list] = await Promise.all([loadTermWindow(), queryClient.fetchQuery({ ...termsQ, staleTime: 0 })]);
    if (n !== asked) return;
    const last = list.filter((x) => !x.ended && !x.line && !x.session && (x.computer ?? "") === computer && x.pinned).sort((a, b) => b.started - a.started)[0];
    if (last) return pickTerm(last.id);
  } catch {
    /* said as the new one does not open, if it does not */
  }
  return openShell(computer);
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
