// Other machines' executors (docs/前端设计规范.md "列表"): a Bot each, its agents offered for new sessions,
// its sessions out of their group marked with its owner's face on the agent's logo (OwnerBadge;
// kumo, 2026-12-08, the cloud before) and its face after the name (2026-11-10). Its face is its Bot's avatar, or by its system: a Windows window, a laptop for
// a Mac, a monitor for Linux.
import { Laptop, Monitor } from "lucide-react";
import { useEffect, useState } from "react";
import { useServer } from "./at";
import type { App, AppOwner, Computer } from "./api/types.gen";
import { t } from "./i18n";
import { useApps, useMachines, wasOnline } from "./data";
import { remotePath } from "./tree";
import type { NodeInfo } from "./node";
import { Avatar, cn, IrMark, PeerFace, ServerFace } from "./ui";
import { personPattern, selfNode } from "./who";

/** An app's computer (GET /v1/internal/apps, its computer) as the page goes by it: its app's ID
 *  (empty for Iridium), name and avatar with it, the agents turned off there left out (data.ts useMachines). */
/** A computer with its app's ID, name, face, whether it is connected (App.online) and whose it is
 *  (App.owner). */
export type Machine = Computer & { id: string; name: string; avatar?: string; online: boolean; owner?: AppOwner };

/** The machine a session or a folder group runs at: by ID, as the carried "machines" lists them. */
export const useMachine = (id?: string) => {
  const ms = useMachines();
  return id ? ms.find((m) => m.id === id) : undefined;
};

/** A path at a machine as the folder picker and groups write it: "<machine>:<path>", '/'-separated. */
export const atMachine = (m: Machine, path: string) => `${m.id}:${path}`;

/** A machine's home, '/'-separated as the page writes its paths. */
export const homeAt = (m: Machine) => (m.sep === "\\" ? m.home.replaceAll("\\", "/") : m.home);

/** A split place path at machine m as the page writes it ('/'-separated, Windows "/C/..." as "C:/..."). */
export function pathAtMachine(m: Pick<Machine, "sep">, raw: string): string {
  if (m.sep !== "\\") return raw;
  const p = raw.replaceAll("\\", "/");
  return /^\/[A-Za-z](\/|$)/.test(p) ? (p.length === 2 ? `${p[1]}:/` : `${p[1]}:${p.slice(2)}`) : p;
}

/** A home or filesystem root in the sidebar or a directory menu. The file
 *  browser also gets atRoot from the machine that serves the listing. */
export function isRootFolder(path: string, machine?: Machine): boolean {
  const dir = (machine ? pathAtMachine(machine, path) : path).replace(/\/+$/, "");
  if (!dir || dir === "~" || /^[a-z]:$/i.test(dir) || /^\/\/[^/]+\/[^/]+$/.test(dir)) return true;
  if (!machine?.home) return false;
  const home = homeAt(machine).replace(/\/+$/, "");
  return machine.sep === "\\" ? dir.toLowerCase() === home.toLowerCase() : dir === home;
}

/** "<machine>:<path>" split: the machine and the page's path there; undefined for this machine's. */
export function pageAt(path: string, ms: Machine[]): { m: Machine; path: string } | undefined {
  const m = ms.find((x) => path.startsWith(`${x.id}:`));
  return m && { m, path: path.slice(m.id.length + 1) };
}

/** A remote folder group's path ("<machine>:<path>", '/'-separated) as the machine and its own
 *  path there; undefined for this machine's. */
export function remoteOf(path: string, ms: Machine[]): { m: Machine; cwd: string } | undefined {
  const m = ms.find((x) => path.startsWith(`${x.id}:`));
  if (!m) return undefined;
  const p = path.slice(m.id.length + 1);
  return { m, cwd: m.sep === "\\" ? p.replaceAll("/", "\\") : p };
}

/** Whose agents a folder offers (docs/前端设计规范.md "列表", 2026-11-10): this machine's for one
 *  here; at another, that machine's alone, in its own path there; none ("gone") for one at a machine
 *  no more there (its Bot gone). */
export function agentsAt(path: string, ms: Machine[]): "here" | "gone" | { m: Machine; cwd: string } {
  return remoteOf(path, ms) ?? (remotePath(path) && !path.startsWith("~") ? "gone" : "here");
}

function WindowsMark({ size }: { size: number }) {
  return (
    <svg viewBox="0 0 16 16" width={size} height={size} aria-hidden>
      <path fill="currentColor" d="M1 2.6 6.7 1.8v5.6H1zm6.6-.9L15 .7v6.7H7.6zM1 8.3h5.7v5.6L1 13.1zm6.6 0H15V15l-7.4-1z" />
    </svg>
  );
}

/** Desktop App computer (internal/desktop/joins.go): reports program "ir-app …". */
export const isDesktopAppComputer = (a: App) => !a.host && /^ir-app\b/i.test(a.computer?.program ?? "");

/** Lite script computer (connect.sh / connect.ps1): reports program "ir-script …". */
export const isLiteScriptComputer = (a: App) => !a.host && /^ir-script\b/i.test(a.computer?.program ?? "");

export const isNoFSRoots = (roots?: string[]) => roots?.length === 1 && /(^|[\\/])no-fs$/.test(roots[0] ?? "");

/** Desktop App computer connected in 0-privilege keepalive standby (no shell, no CU, no-fs sentinel root, Link off). */
export const isStandbyComputer = (a: App) =>
  !a.host &&
  !!a.online &&
  !isLiteScriptComputer(a) &&
  !!a.computer &&
  !a.computer.shell &&
  !a.computer.cu &&
  isNoFSRoots(a.computer.roots) &&
  !a.computer.link;

export type ComputerModLocks = {
  shellModOff: boolean;
  cuModOff: boolean;
  canToggleFiles: boolean;
  linkKnown: boolean;
  linkOn: boolean;
  shellHeldBy: string;
  cuHeldBy: string;
};

/** Shared module interlock & capability rules for Account direct-connect cards and ComputerDetail. */
export function computerModLocks(
  m: Computer | undefined,
  opts?: { isThis?: boolean; curSrv?: { modShell?: boolean; modCU?: boolean; agent?: boolean }; cuOn?: boolean; linkOn?: boolean },
): ComputerModLocks {
  const isThis = !!opts?.isThis;
  const shellModOff = (isThis && opts?.curSrv?.modShell === false) || !!m?.shellModOff;
  const cuModOff = (isThis && opts?.curSrv?.modCU === false) || !!m?.cuModOff;
  const canToggleFiles = !!m?.grantFiles;
  const linkKnown = isThis || m?.link !== undefined;
  const linkLive = isThis ? !!opts?.curSrv?.agent : !!m?.link;
  const linkOn = opts?.linkOn ?? linkLive;
  const cuOn = !cuModOff && (opts?.cuOn ?? !!m?.cu);
  // Match Desktop App's heldBy rules (web/src/appwin/state.ts): Link holds CU & Shell/Files; CU holds Shell/Files.
  const shellHeldBy = linkOn ? "Link" : cuOn ? "Computer Use" : "";
  const cuHeldBy = linkOn ? "Link" : "";
  return { shellModOff, cuModOff, canToggleFiles, linkKnown, linkOn, shellHeldBy, cuHeldBy };
}

export function ComputerFace({ a, size }: { a: App; size: number }) {
  if (a.host) return <ServerFace size={size} />;
  const lite = isLiteScriptComputer(a);
  const standby = isStandbyComputer(a);
  return (
    <span className="relative inline-flex shrink-0">
      <span className={cn("inline-flex shrink-0 rounded-full transition-[opacity,filter] duration-(--dur-2)", !a.online && "opacity-50 grayscale")}>
        <Avatar src={a.avatar} name={a.name} size={size} icon={Monitor} />
      </span>
      {lite ? (
        <span
          data-badge="script"
          className="absolute -right-[2px] -bottom-[2px] grid size-3.5 place-items-center rounded-full bg-ink text-on-ink ring-2 ring-paper"
          aria-hidden
        >
          <svg viewBox="0 0 12 12" width="8.5" height="8.5" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
            <path d="M2.2 3.8 5 6 2.2 8.2" />
            <path d="M6.2 8.4h3.4" />
          </svg>
        </span>
      ) : standby ? (
        <span
          data-badge="standby"
          className="absolute -right-[2px] -bottom-[2px] grid size-3.5 place-items-center rounded-full bg-paper ring-2 ring-paper"
          aria-hidden
        >
          <span className="size-2 rounded-full border-[1.5px] border-ink-3" />
        </span>
      ) : null}
    </span>
  );
}

/** A node as a place in the switcher: its own avatar and name. */
export function NodePlace({ node }: { node: NodeInfo }) {
  return (
    <span className="flex min-w-0 items-center gap-2">
      <span data-node={node.id} className={cn("inline-flex shrink-0", !node.online && "opacity-50 grayscale")}>
        <PeerFace src={node.face} size={20} id={node.id} name={node.name} />
      </span>
      <span className="truncate">{node.name}</span>
    </span>
  );
}

/** A machine's face: its avatar, else its system's mark. */
export function MachineFace({ m, size, className }: { m: Machine; size: number; className?: string }) {
  if (!m.id) return <IrMark size={size} className={cn("text-ink", className)} />;
  if (m.avatar) return <img src={m.avatar} alt="" draggable={false} className={cn("shrink-0 rounded-full object-cover", className)} style={{ width: size, height: size }} />;
  const inner = Math.round(size * 0.66);
  return (
    <span className={cn("grid shrink-0 place-items-center rounded-full g-disc text-ink-2", className)} style={{ width: size, height: size }}>
      {m.os === "windows" ? <WindowsMark size={inner} /> : m.os === "darwin" ? <Laptop size={inner} strokeWidth={2.5} /> : <Monitor size={inner} strokeWidth={2.5} />}
    </span>
  );
}

/** Whose computer m is: its owner's name and face (a person of this node, as the apps list has
 *  it); none for one nobody owns. */
export function useOwner(m?: Machine): { id: string; name: string; avatar?: string } | undefined {
  const logins = useApps().data?.logins;
  const self = useServer() || selfNode();
  const o = m?.owner;
  if (!o) return undefined;
  const l = logins?.find((x) => x.app === self && x.id === o.id);
  const id = self ? `${self}/${o.id}` : o.id;
  return { id, name: l?.name ?? o.name, avatar: l?.avatar };
}

/** At another computer (kumo, 2026-12-08: in place of the cloud): its owner's face over a mark's
 *  lower right corner (a folder's, a face's), ringed in the colour under it, as a node's badge is
 *  (nodebadge.tsx); one nobody owns, its own face; one no more known, a blank disc. size: the
 *  badge's own; off: its computer not connected, greyed (as a node's badge). Its parent is
 *  positioned. */
export function OwnerBadge({ m, person, size, label, off }: { m?: Machine; person?: { id: string; name: string; avatar?: string }; size: number; label?: string; off?: boolean }) {
  // person: whose it is given as is (收藏, 已隐藏: mine alone, kumo #428), not a computer's owner.
  const owner = useOwner(m) ?? person;
  const out = -Math.round(size / 4);
  return (
    <span role="img" aria-label={label ?? m?.name} data-owner={owner?.name} data-off={off || undefined} className={cn("face-o absolute grid rounded-full transition-[opacity,filter] duration-(--dur-2)", off && "opacity-50 grayscale")} style={{ right: out, bottom: out, boxShadow: "0 0 0 1.5px var(--row-bg, var(--paper))" }}>
      {owner ? <Avatar src={owner.avatar} name={owner.name} size={size} pattern={personPattern(owner.id)} /> : m ? <MachineFace m={m} size={size} /> : <span className="g-disc rounded-full" style={{ width: size, height: size }} />}
    </span>
  );
}

/** A path as the page shows it: at another machine ("<machine>:<path>"), with ~ for its home,
 *  its machine, and the path as that machine writes it; this machine's as given. */
export function shownPath(path: string, ms: Machine[]): { m?: Machine; label: string; real: string } {
  const r = remoteOf(path, ms);
  if (!r) return { label: path, real: path };
  const p = path.slice(r.m.id.length + 1);
  const home = homeAt(r.m);
  return { m: r.m, label: p === home || p.startsWith(home + "/") ? "~" + p.slice(home.length) : p, real: r.cwd };
}

/** on, once it has stayed so for ms: a connection gone for a moment (a proxy's cut, a Mac waking)
 *  is not shown as gone. now: on at once (a computer gone as the page opened, wasOnline). */
export function useLate(on: boolean, ms = AWAY_AFTER, now = false): boolean {
  const [late, setLate] = useState(false);
  useEffect(() => {
    if (!on) return setLate(false);
    const t = setTimeout(() => setLate(true), ms);
    return () => clearTimeout(t);
  }, [on, ms]);
  return on && (late || now);
}

/** Computer id not connected (off), said so (useLate): at once if it was gone as the page opened
 *  (never seen connected since), else once it has stayed gone. */
export const useAway = (id: string | undefined, off: boolean) => useLate(off, AWAY_AFTER, !!id && !wasOnline(id));

/** How long a machine is gone before the page says so. */
export const AWAY_AFTER = 10_000;
/** A round trip above it is slow (the server's SlowRTT). */
const SLOW_MS = 300;

/** A machine's connection: on, slow (or gone a moment), away. */
export function useLink(m: Machine): "on" | "slow" | "away" {
  const away = useAway(m.id, !m.online);
  return away ? "away" : !m.online || (m.latency ?? 0) > SLOW_MS ? "slow" : "on";
}

export const LINK_COLOR = { on: "var(--plus)", slow: "var(--need)", away: "var(--err)", updating: "var(--ink-4)" };

/** A machine's link as the head shows the daemon's: a lamp, the round trip or 断开. */
export function MachineLink({ m }: { m: Machine }) {
  const link = useLink(m);
  const said = link === "away" ? t("status.offline") : m.online && m.latency ? t("machine.latency", { ms: m.latency }) : t("machine.reconnecting");
  return (
    <span className="flex shrink-0 items-center gap-1.5 text-xs font-normal text-ink-3 tabular-nums">
      <span role="img" aria-label={said} className="size-1.5 rounded-full" style={{ background: LINK_COLOR[link] }} />
      {link === "away" ? t("top.offlineShort") : m.online && m.latency ? `${m.latency} ms` : ""}
    </span>
  );
}
