// A place (a folder at this machine or at another, docs/channels.md "元素"): pressed where it is named (a
// card in a chat, the chat's 在哪干活), it is shown in the list: its group opened and scrolled to, as
// a listed group holds it (sidebar.tsx); else the file browser opens there (app.tsx), 在此新建 in it. Nothing is kept.

import { NODE_TYPE } from "./node";

/** machine: its ID, none for this machine; path: '/'-separated, as the page writes paths. */
export type Place = { machine?: string; path: string };
/** Folder-picker mode for the file browser: locks to the target computer/node when lockMachine is
 *  set, replaces 在此新建 with a confirm button, and invokes onPick with the chosen folder. */
export type BrowsePick = {
  lockMachine?: boolean;
  label?: string;
  onPick: (picked: { machine: string; path: string }) => void | Promise<void>;
};
/** A place the file browser opens at. within: the folder it does not leave (a group's, for a
 *  subfolder made in it), its computer kept; workspace: the group a channel made there goes in;
 *  pick: select an existing or newly created folder instead of creating a channel. */
export type BrowseAt = Place & { within?: string; workspace?: number; pick?: BrowsePick };

const opens = new Set<(p: Place) => void>();
const creates = new Set<(p: BrowseAt) => void>();

/** The place shown in the list, or the "+" opened there when no listed group holds it. */
export function openPlace(p: Place): void {
  if (opens.size) opens.forEach((f) => f(p));
  else createAt(p);
}

/** The top "+" opened at the place's machine, in its folder (the file browser; within, kept in it). */
export function createAt(p: BrowseAt): void {
  creates.forEach((f) => f(p));
}

/** The list's: shows a place (openPlace). Returns what stops it. */
export function onOpenPlace(fn: (p: Place) => void): () => void {
  opens.add(fn);
  return () => void opens.delete(fn);
}

/** The top "+"'s: opens at a place (createAt). Returns what stops it. */
export function onCreateAt(fn: (p: BrowseAt) => void): () => void {
  creates.add(fn);
  return () => void creates.delete(fn);
}

// ---- writing a place: "/@ir/<computer>@<node>/<path>", a node's host "host@<node>" (internal/place,
// the same cases) ----

export const PLACE_PREFIX = "/@ir/";

/** How a place's computer part names its node's host. */
export const HOST = "host";

/** This Iridium's own name (GET internal/apps ownName): the node a place here is written at. */
let own = "";
/** The other Iridiums linked here (their app IDs): a place there is its host's. */
let nodes = new Set<string>();
export const setOwnNode = (name: string | undefined) => void (name && (own = name));
export const ownNode = () => own;
/** What a place is written by, as the apps are read (data.ts useApps, api.apps): this Iridium's
 *  own name, the other Iridiums linked here. */
export function knowApps(a: { ownName?: string; apps?: { id: string; type?: string }[] } | null | undefined): void {
  if (!a) return;
  setOwnNode(a.ownName);
  if (a.apps) nodes = new Set(a.apps.filter((x) => x.type === NODE_TYPE).map((x) => x.id));
}

/** The prefix of computer at node: "<computer>@<node>", its host (none) "host@<node>"; node: this
 *  one's unless given. */
export const atNode = (computer?: string, node = own) => `${computer || HOST}@${node}`;

/** A place's prefix cut into its computer and its node: computer none for the node's host, node
 *  none for this one. None if it is not whole. */
export function cutAt(prefix: string): { computer?: string; node?: string } | null {
  const i = prefix.indexOf("@");
  const computer = prefix.slice(0, i).trim();
  const node = prefix.slice(i + 1).trim();
  if (i < 0 || !computer || !node) return null;
  return {
    ...(computer.toLowerCase() !== HOST && { computer }),
    ...(node.toLowerCase() !== own.toLowerCase() && { node }),
  };
}

/** s begins with a Windows drive: a single ASCII letter, a colon, then a slash, a backslash or
 *  nothing (C:\x, c:/x, C:). */
export const isDrive = (s: string) => /^[A-Za-z]:([/\\]|$)/.test(s);

/** Path p written at prefix at ("<computer>@<node>") as "/@ir/<at>[/<path>]". */
export function joinPlace(at: string, raw: string): string {
  const p = raw.replaceAll("\\", "/");
  if (!p) return PLACE_PREFIX + at;
  if (isDrive(p)) return `${PLACE_PREFIX}${at}/${p[0]!.toUpperCase()}/${p.slice(2).replace(/^\//, "")}`;
  if (p.startsWith("/")) return PLACE_PREFIX + at + p;
  if (p === "~" || p.startsWith("~/") || p === "." || p.startsWith("./")) return `${PLACE_PREFIX}${at}/${p}`;
  return `${PLACE_PREFIX}${at}/./${p}`;
}

/** "/@ir/<name>[/<path>]" cut into a place's prefix and the path there; none if it has no "/@ir/" prefix. */
export function splitPlace(s: string): { name: string; path: string } | null {
  if (!s.startsWith(PLACE_PREFIX)) return null;
  const rest = s.slice(PLACE_PREFIX.length);
  if (!rest) return null;
  const i = rest.indexOf("/");
  const name = i < 0 ? rest : rest.slice(0, i);
  if (!name || /[\\:]/.test(name) || name.startsWith("~")) return null;
  if (i < 0) return { name, path: "" };
  const tail = rest.slice(i + 1);
  if (tail === "~" || tail.startsWith("~/") || tail === "." || tail.startsWith("./")) return { name, path: tail };
  return { name, path: `/${tail}` };
}

/** p written out whole: prefixOf's prefix for its app ("" the host's: "host@Kumo-2"; "pc@Kumo-2",
 *  "host@otae"), else its ID; the host's, when prefixOf has none, this node's (atNode). */
export function formatPlace(p: Place, prefixOf: (id: string) => string | undefined): string {
  return joinPlace(prefixOf(p.machine ?? "") || p.machine || atNode(), p.path);
}

/** A path at computer (its app ID; none: this node's host) as an argument is written, whole, either
 *  side by its ID (docs/node.md "名字"): "/@ir/<ID>@<this node>/<path>" at a computer, "/@ir/host@<this
 *  node>/<path>" at the host, "/@ir/host@<ID>/<path>" at another Iridium (nodeArg). */
export const placeArg = (computer: string | undefined, path: string) => (computer && nodes.has(computer) ? nodeArg(computer, path) : joinPlace(atNode(computer), path));

/** A path at another Iridium (its app ID here) as an argument is written: its host's. */
export const nodeArg = (node: string, path: string) => joinPlace(atNode("", node), path);

/** A path an answer wrote as a place ("/@ir/<computer>@<node>/<path>"), the path there alone. */
export const placePath = (path: string) => splitPlace(path)?.path ?? path;

/** p as stored (a group's path): "<app ID>:<path with />", the host's its path alone. */
export const placeKey = (p: Place) => (p.machine ? `${p.machine}:${p.path.replaceAll("\\", "/")}` : p.path);

/** The place stored as k. A Windows path here (C:/x) is a path: a drive's letter is no app's ID. */
export function placeFromKey(k: string): Place {
  if (k.startsWith("/") || k.startsWith("~") || isDrive(k)) return { path: k };
  const i = k.indexOf(":");
  return i > 0 ? { machine: k.slice(0, i), path: k.slice(i + 1) } : { path: k };
}
