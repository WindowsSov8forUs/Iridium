// The terminals (docs/term.md): the list of them, and the one window that draws them, a tab each
// (tty/window.tsx, loaded as it is first wanted: xterm.js is in it alone). One function opens it
// from every key (docs/前端设计规范.md "入口可以有几处，实现只有一个"): a computer's list in its
// detail, an ir sh step's card, the file browser's key beside 在此新建 (a shell in the folder
// shown), the home's capsule. What it draws is here before it opens: the list (kept fresh by the
// stream's count "terms") and the window's code.
import { faultOf } from "../faults";
import { useEffect, useSyncExternalStore } from "react";
import { api, queryClient } from "../api/client";
import { useQuery } from "../api/query";
import type { App, Me, Session, Term, Workspace } from "../api/types.gen";
import { t } from "../i18n";
import { isFar, NODE_TYPE } from "../node";
import { atNode, placeFromKey } from "../places";
import { useCarried } from "../store";
import { errText, toast } from "../toast";

const NONE: Term[] = [];
// A daemon from before terminals answers no list: none.
export const termsQ = {
  queryKey: ["terms"],
  queryFn: () =>
    api.terms().then(
      (l) => {
        // The local list does not include Link terminals. Their sockets
        // report exits and closeTab removes them from the same cache.
        const linked = queryClient.getQueryData<Term[]>(["terms"])?.filter((x) => x.id.includes("/") && !x.ended);
        const here = Array.isArray(l) ? l : NONE;
        return linked?.length ? [...here, ...linked] : here;
      },
      // A failed refresh is not evidence that all the terminals have gone.
      () => queryClient.getQueryData<Term[]>(["terms"]) ?? NONE,
    ),
  staleTime: 30_000,
};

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
let code: Promise<typeof import("./window")> | undefined;
export const loadTermWindow = () => (code ??= import("./window").catch((e) => ((code = undefined), Promise.reject(e))));

/** What a key that opens a terminal fetches as it is pointed at or pressed. */
export const termAhead = () => void Promise.all([loadTermWindow(), queryClient.prefetchQuery(termsQ)]).catch(() => {});

// The window owns its selection. A shell can disappear from the server list
// before its socket delivers the last output and exit status.
let shown: Term | null = null;
let opening = false;
let asked = 0;
const heard = new Set<() => void>();
const tell = () => heard.forEach((f) => f());
const hear = (f: () => void) => (heard.add(f), () => void heard.delete(f));

/** A running terminal opened directly stays in the row even when unpinned. */
let from: string | null = null;
export const tabFrom = () => from;
export const useTabFrom = () => useSyncExternalStore(hear, tabFrom);

export const isTab = (x: Term, opened: string | null, selected?: string) => x.ended ? x.id === selected : !!x.pinned || x.id === opened;
export const byStart = (a: Term, b: Term) => a.started - b.started || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);

/** When a tab disappears, prefer its right neighbour, then the one to its left. */
export function currentTab(tabs: Term[], id: string | null, previous?: Term): Term | undefined {
  if (!id) return tabs.find((x) => x.id === previous?.id);
  return tabs.find((x) => x.id === id) ?? tabs.find((x) => !previous || byStart(x, previous) > 0) ?? tabs.at(-1);
}

/** The exit frame follows all of the terminal's bytes. Never put a shell
 * back into the server list or bring a background terminal to the front. */
export function termExited(x: Term, exit?: number, signal?: string): void {
  const ended = { ...x, pinned: false, ended: Date.now(), exit, signal };
  if (shown?.id === x.id && shown.started === x.started) {
    shown = ended;
    tell();
  }
  queryClient.setQueryData<Term[]>(["terms"], (list) =>
    list?.flatMap((v) => {
      if (v.id !== x.id || v.started !== x.started) return [v];
      return x.line || x.session ? [ended] : [];
    }),
  );
}

/** Dismiss a specific tab, even if its program already left the server. */
function dismiss(x: Term): void {
  if (from === x.id) from = null;
  if (shown?.id === x.id && shown.started === x.started) {
    const tabs = (queryClient.getQueryData<Term[]>(["terms"]) ?? []).filter((v) => v.id !== x.id && isTab(v, from)).sort(byStart);
    const next = currentTab(tabs, x.id, x);
    if (next) pickTerm(next);
    else hideTerm();
  } else tell();
}

/** Closing a tab deletes its terminal. Closing the window leaves all terminals running. */
export async function closeTab(x: Term): Promise<void> {
  // A human shell's final screen exists only in this window.
  if (!x.ended || x.line || x.session) {
    try {
      await api.termStop(x.id);
    } catch (e) {
      if (!(faultOf(e) === "no_such_terminal")) {
        toast(t("tty.untabFailed"), { error: true, description: errText(e) });
        return;
      }
    }
  }
  dismiss(x);
  queryClient.setQueryData<Term[]>(["terms"], (l) => l?.filter((v) => v.id !== x.id || v.started !== x.started));
}

/** Opens terminal id in the window, once its code and the list are here, a tab while the window is
 *  open even if not pinned. One not there any more (it ended ten minutes ago) is said so, and
 *  nothing opens. */
export async function showTerm(id: string, source: "step" | "row" = "step"): Promise<void> {
  const n = ++asked;
  try {
    const [, list] = await Promise.all([loadTermWindow(), queryClient.fetchQuery({ ...termsQ, staleTime: 0 })]);
    if (n !== asked) return;
    const x = list.find((v) => v.id === id && (source === "step" || !v.ended));
    if (!x) return void toast(t("tty.gone"));
    from = id;
    pickTerm(x);
  } catch (e) {
    toast(t("tty.failed"), { error: true, description: errText(e) });
  }
}

/** Show an existing tab without reopening its terminal. */
export function pickTerm(x: Term): void {
  asked++;
  opening = false;
  shown = x;
  tell();
}

/** Puts the window away; the terminal runs on. */
export function hideTerm(): void {
  asked++;
  if (!shown && !opening) return;
  opening = false;
  shown = null;
  from = null;
  tell();
}

/** The terminal the window shows, null with none. */
export const useShownTerm = () => useSyncExternalStore(hear, () => shown?.id ?? null);
export const useSelectedTerm = () => useSyncExternalStore(hear, () => shown);
export const useTermOpening = () => useSyncExternalStore(hear, () => opening);
export const useTermOpen = () => useSyncExternalStore(hear, () => !!shown || opening);

/** Shell access comes from this node, the Link grant, or a Lite Bash connection. */
export function mayShell(a: App, me?: Me | null): boolean {
  if (a.host) return !!me?.shell;
  if (a.type === NODE_TYPE) return !!me?.login && a.online && !!a.linkGrant?.bash;
  const m = a.computer;
  return !!m?.shell && a.online && m.os !== "windows" && !!me?.login && (a.owner?.id === me.login || !!a.users?.includes(me.login));
}

/** A new shell at computer ("": Iridium's own), opened in the window (its tab picked), in folder
 *  cwd (none: the home there). A terminal is of its computer and who opened it, never of a channel. */
export async function openShell(computer: string, cwd?: string): Promise<void> {
  const n = ++asked;
  if (!shown && !opening) {
    opening = true;
    tell();
  }
  try {
    await loadTermWindow();
    // A usual window's size till the page says its own, as it draws.
    // The list asked again with it: the window's other tabs as they are now.
    const [made] = await Promise.all([api.termNew({ ...(computer ? { computer } : {}), ...(cwd ? { cwd } : {}), cols: 100, rows: 30 }), queryClient.fetchQuery({ ...termsQ, staleTime: 0 }).catch(() => {})]);
    queryClient.setQueryData<Term[]>(["terms"], (l) => [...(l ?? []).filter((x) => x.id !== made.id), made]);
    if (n !== asked) return;
    pickTerm(made);
  } catch (e) {
    if (n === asked && opening) {
      opening = false;
      tell();
    }
    toast(t("tty.failed"), { error: true, description: errText(e) });
  }
}

/** Latest running pinned human shell at computer from the local terms cache, if already known. */
export function cachedTermAt(computer: string): Term | undefined {
  const list = queryClient.getQueryData<Term[]>(["terms"]);
  return list
    ?.filter((x) => !x.ended && !x.line && !x.session && (x.computer ?? "") === computer && x.pinned)
    .sort((a, b) => b.started - a.started)[0];
}

/** The home's terminal key: the window on the latest person's shell still running at computer
 *  ("": Iridium's own) that is in the window's row (pinned); none, a new shell there (kumo, 2026-12-07: a
 *  new one at each press piled up). The row's + makes another. */
export async function openTermAt(computer: string): Promise<void> {
  const cached = cachedTermAt(computer);
  if (cached) {
    pickTerm(cached);
    void Promise.all([loadTermWindow(), queryClient.invalidateQueries({ queryKey: ["terms"] })]).catch(() => {});
    return;
  }
  const n = ++asked;
  if (!opening) {
    opening = true;
    tell();
  }
  try {
    const [, list] = await Promise.all([loadTermWindow(), queryClient.fetchQuery({ ...termsQ, staleTime: 0 })]);
    if (n !== asked) return;
    const last = list.filter((x) => !x.ended && !x.line && !x.session && (x.computer ?? "") === computer && x.pinned).sort((a, b) => b.started - a.started)[0];
    if (last) return pickTerm(last);
  } catch {
    /* said as the new one does not open, if it does not */
  }
  if (n !== asked) return;
  return openShell(computer);
}

/** Opens the latest running pinned human shell across any machine, or starts a new one at
 *  fallbackComputer ("": main node) and optional fallbackCwd if none is running. */
export async function openAnyTerm(fallbackComputer: string, fallbackCwd?: string): Promise<void> {
  const cached = queryClient
    .getQueryData<Term[]>(["terms"])
    ?.filter((x) => !x.ended && !x.line && !x.session && x.pinned)
    .sort((a, b) => b.started - a.started)[0];
  if (cached) {
    pickTerm(cached);
    void Promise.all([loadTermWindow(), queryClient.invalidateQueries({ queryKey: ["terms"] })]).catch(() => {});
    return;
  }
  const n = ++asked;
  if (!opening) {
    opening = true;
    tell();
  }
  try {
    const [, list] = await Promise.all([loadTermWindow(), queryClient.fetchQuery({ ...termsQ, staleTime: 0 })]);
    if (n !== asked) return;
    const last = list.filter((x) => !x.ended && !x.line && !x.session && x.pinned).sort((a, b) => b.started - a.started)[0];
    if (last) return pickTerm(last);
  } catch {
    /* said as the new one does not open, if it does not */
  }
  if (n !== asked) return;
  return openShell(fallbackComputer, fallbackCwd);
}

/** Resolves the computer and bound folder of the current channel's group for opening a new
 *  terminal from the channel top bar when no shell is running yet (kumo #266). */
export function channelTermTarget({
  id,
  targets,
  list,
  guilds,
  farChannels,
  farGuilds,
}: {
  id: string;
  targets: readonly App[];
  list?: readonly Session[];
  guilds?: readonly Workspace[];
  farChannels?: readonly Session[];
  farGuilds?: readonly Workspace[];
}): { computer: string; cwd?: string } {
  const defaultComputer = targets.find((a) => a.host) ? "" : (targets[0]?.id ?? "");
  const canHost = targets.some((a) => a.host);
  const canTarget = (appId: string) => targets.some((a) => a.id === appId);
  const far = isFar(id);
  const row = far ? farChannels?.find((c) => c.id === id) : list?.find((c) => c.id === id);
  const wid = row?.workspace ?? 0;
  if (!row || !wid) return { computer: defaultComputer };
  if (row.node) {
    if (!canTarget(row.node)) return { computer: defaultComputer };
    const g = farGuilds?.find((x) => x.node === row.node && x.id === wid);
    if (!g || g.gone) return { computer: row.node };
    const parsed = placeFromKey(g.path);
    const mId = g.computer || parsed.machine;
    const folder = g.folder || parsed.path;
    if (mId) {
      return { computer: atNode(mId, row.node), ...(folder ? { cwd: folder } : {}) };
    }
    return { computer: row.node, ...(folder ? { cwd: folder } : {}) };
  }
  const g = guilds?.find((x) => x.id === wid);
  if (!g || g.gone) return { computer: defaultComputer };
  const parsed = placeFromKey(g.path);
  const mId = g.computer || parsed.machine;
  const folder = g.folder || parsed.path;
  if (mId) {
    if (!canTarget(mId)) return { computer: defaultComputer };
    return { computer: mId, ...(folder ? { cwd: folder } : {}) };
  }
  if (folder && canHost) {
    return { computer: "", cwd: folder };
  }
  return { computer: defaultComputer };
}

/** A terminal's name: a command line by its line; a shell as Shell and the four hex digits of its
 *  id (stripping any remote node prefix), which tell two shells apart (kumo, 2026-12-05, #266). */
export function termName(x: Term): string {
  const local = x.id.slice(x.id.lastIndexOf("/") + 1);
  return x.line || t("tty.shell") + " " + local.replace(/^t-/, "");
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
