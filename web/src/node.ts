// Where a thing is (docs/node.md "目标"): this Iridium, or a node, another Iridium linked here. A
// node is its app here (type iridium): its agents and users are that app's logins
// ("<app>/<login>"), its channels and groups here "<app>/<ID>", a session it runs for this one
// carries its app's ID (Session.node). The one place that reads it (nodeOf): when the server marks
// what it brings from a node (Satori's _data.node), only this changes.
import type { App, NodeRows } from "./api/types.gen";

/** The app type a node is here (docs/link.md: a Link is the other's Satori app). */
export const NODE_TYPE = "iridium";

/** A node as a face's badge and a card show it: its app's ID, name and face (none: its name's
 *  first letter, ui.tsx PeerFace), and whether it is connected now. */
/** old: its connection refused as of another version (App.old: "peer" it is older, "here" this one is). */
export type NodeInfo = { id: string; name: string; face?: string; online: boolean; updating?: boolean; old?: string };

/** What may say where it is: an ID (an identity's "<node>/…", a resource's "<node>/<id>"), or a row with its node
 *  (a session, a channel's member, a Satori user, channel or guild) or with its ID. */
export type Placed = string | { node?: string | null; _data?: { node?: string } | null; member?: string; id?: string | number; local?: boolean; via?: string } | null | undefined;

/** What says which node an ID with no word of its own is of: the apps here (an ID "<app>/…" whose
 *  app is a node's), or one node (in a node's channel, "<it>/…" is its: the ids in its words). */
export type Nodes = readonly Pick<App, "id" | "type">[] | string;

/** The node x is on, by its app's ID; undefined: this Iridium. A row's own word first (_data.node,
 *  node), else its ID "<app>/…" whose app is a node (its channels and groups) by at. An
 *  identity's ID ("<node>/<login>", "<node>/agent:<session>") says its node by its form alone:
 *  who.ts (nodebadge.tsx useNode). */
export function nodeOf(x: Placed, at?: Nodes): string | undefined {
  if (!x) return undefined;
  if (typeof x === "object") return x._data?.node || x.node || nodeOf(x.member ?? (typeof x.id === "string" ? x.id : undefined), at);
  const i = x.indexOf("/");
  if (i <= 0 || !at) return undefined;
  const app = x.slice(0, i);
  return (typeof at === "string" ? at === app : at.some((a) => a.id === app && a.type === NODE_TYPE)) ? app : undefined;
}

/** Node id as the apps (and live carried noderows, when present) have it; one not among them
 *  (gone, not listed yet): its ID as its name, no face, not connected. */
export function nodeIn(
  id: string,
  apps?: readonly Pick<App, "id" | "name" | "avatar" | "online" | "updating" | "old">[],
  rows?: Pick<NodeRows, "nodes">,
): NodeInfo {
  const a = apps?.find((x) => x.id === id);
  const st = rows?.nodes?.[id];
  const online = st !== undefined ? st === "online" : !!a?.online;
  const updating = st !== undefined ? st === "updating" : !a?.online && !!a?.updating;
  return { id, name: a?.name || id, face: a?.avatar || undefined, online, updating, old: a?.old || undefined };
}

/** A channel or group of a node, by its ID here ("<node>/<ID>", docs/node.md "目标"); this
 *  Iridium's own channels have no slash in theirs. */
export const isFar = (id: string | null | undefined) => !!id && id.indexOf("/") > 0;

/** The node a channel or group is of, by its ID here; none for this Iridium's own. */
export const farNode = (id: string | null | undefined) => (id && isFar(id) ? id.slice(0, id.indexOf("/")) : undefined);

/** A node's badge across, on a face size across. */
export const badgeSize = (face: number) => Math.max(8, Math.round(face * 0.45));
