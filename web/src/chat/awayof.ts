// Work done away from the channel's folder (the user, 2026-11-18), pure for tests: an agent of a
// channel that runs in another folder, at another computer, or on another linked node than the
// channel's does its work there; what it says is said in the channel. Which place that is, if any.
import type { Place } from "../places";

/** Where something is: a session's or a channel's row of the list has cwd, computer, and node.
 *  machine is kept for compatibility with legacy Place fixtures. */
export type At = { cwd?: string; computer?: string; node?: string; machine?: string };

/** Remote execution location: a local folder, another computer on this node, or another linked node. */
export type AwayPlace = Place & { node?: string };

/** A path as it is compared: '/'-separated, no slash at its end (the root alone keeps its own). */
const norm = (p: string) => p.replaceAll("\\", "/").replace(/(.)\/+$/, "$1");

/** The place at works in when that is not home, the channel's folder; undefined when it is, or
 *  when either is not known (a row not listed yet: nothing is drawn as away until it is). */
export function awayOf(home: At | undefined, at: At | undefined): AwayPlace | undefined {
  if (!home || !at) return undefined;
  const homeNode = home.node ?? "";
  const atNode = at.node ?? "";
  const homeComp = home.computer ?? home.machine ?? "";
  const atComp = at.computer ?? at.machine ?? "";
  if (atNode !== homeNode) {
    return {
      ...(atNode ? { node: atNode } : {}),
      ...(atComp ? { machine: atComp } : {}),
      path: at.cwd ?? "",
    };
  }
  if (!home.cwd || !at.cwd) {
    if (atComp !== homeComp && atComp) return { machine: atComp, path: at.cwd ?? "" };
    return undefined;
  }
  if (homeComp === atComp && norm(home.cwd) === norm(at.cwd)) return undefined;
  return atComp ? { machine: atComp, path: at.cwd } : { path: at.cwd };
}

/** A path's last folder, as the place is named: "/" and a drive alone stay whole. */
export function folderName(path: string): string {
  const p = norm(path);
  return p.slice(p.lastIndexOf("/") + 1) || p;
}
