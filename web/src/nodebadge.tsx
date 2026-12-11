// What is not on this Iridium carries its node's face at its own face's lower right (kumo,
// 2026-12-08, docs/node.md "目标"): an agent or a person of another Iridium linked here, a session
// that Iridium runs, its channels and groups. No "Link" in words: pointed at, the node's name; a
// card, a line 节点：<name>. The node's face, none given its name's first letter on a disc of its
// colour (PeerFace; kumo, 2026-12-08: not Iridium's mark); not connected, greyed. One badge (NodeBadge), one lookup (useNode: a row's node, node.ts nodeOf;
// an ID's, who.ts).
import type { ReactNode } from "react";
import { useApps } from "./data";
import { t } from "./i18n";
import { badgeSize, nodeIn, nodeOf, type NodeInfo, type Placed } from "./node";
import { useListRow, useSession } from "./store";
import { cn, PeerFace, Tip } from "./ui";
import { localSession, who } from "./who";

/** The node x is on: a row's own word (node.ts nodeOf), else its ID's node (who.ts), an agent's of
 *  this Iridium by its session's row (a session a node runs for this one); undefined: this
 *  Iridium. */
export function useNode(x: Placed): NodeInfo | undefined {
  const apps = useApps().data?.apps;
  const agent = localSession(x);
  const st = useSession(agent ?? null);
  const row = useListRow(agent);
  const id = nodeOf(x) || who(x).node || st?.node || row?.node;
  return id ? nodeIn(id, apps) : undefined;
}

/** The node's face on a face's lower right, ringed in the colour under it; pointed at, its name.
 *  size: the badge's own (node.ts badgeSize of the face's). Its parent is positioned. */
export function NodeBadge({ node, size }: { node: NodeInfo; size: number }) {
  const out = -Math.round(size / 4);
  return (
    <Tip label={node.name}>
      <span
        role="img"
        aria-label={node.name}
        data-node={node.id}
        className={cn("absolute grid rounded-full transition-[opacity,filter] duration-(--dur-2)", !node.online && "opacity-50 grayscale")}
        style={{ right: out, bottom: out, boxShadow: "0 0 0 1.5px var(--row-bg, var(--paper))" }}
      >
        <PeerFace src={node.face} size={size} id={node.id} name={node.name} />
      </span>
    </Tip>
  );
}

/** face, size across, with the badge of the node of is on; as it is for this Iridium's. */
export function WithNode({ of, size, className, children }: { of: Placed; size: number; className?: string; children: ReactNode }) {
  const node = useNode(of);
  if (!node) return <>{children}</>;
  return (
    <span className={cn("relative inline-grid shrink-0", className)}>
      {children}
      <NodeBadge node={node} size={badgeSize(size)} />
    </span>
  );
}

/** The badge alone, of the node of is on, for a face's own positioned box (size: the face's);
 *  nothing for this Iridium's. */
export function NodeOn({ of, size }: { of: Placed; size: number }) {
  const node = useNode(of);
  return node ? <NodeBadge node={node} size={badgeSize(size)} /> : null;
}

/** A card's line saying the node: 节点：otae, and · 对方版本过旧 while it is refused as of another
 *  version (docs/link.md "版本"). Nothing for this Iridium's. */
export function NodeLine({ node }: { node?: NodeInfo }) {
  if (!node) return null;
  return (
    <span className="mt-1 truncate text-xs leading-5 text-ink-3">
      {t("node.field", { name: node.name })}
      {node.old && <span className="text-err">{` · ${oldText(node.old)}`}</span>}
    </span>
  );
}

/** A node's connection refused as of another version (NodeInfo.old), in a word. */
export const oldText = (old: string) => t(old === "here" ? "link.oldHere" : "link.oldPeer");

/** A group's mark (its folder) with its node's badge, of a group of another Iridium's. */
export function NodeGroupMark({ node, children }: { node?: NodeInfo; children: ReactNode }) {
  if (!node) return <>{children}</>;
  return (
    <span className="relative grid">
      {children}
      <NodeBadge node={node} size={9} />
    </span>
  );
}

/** After a group's name: 已断开 while its node is not connected, or its computer (off). */
export function NodeGroupState({ node, off }: { node?: NodeInfo; off?: boolean }) {
  if (!off && (!node || node.online)) return null;
  return <span className="g-fade ml-2 shrink-0 text-xs font-normal text-ink-3">{t("status.offline")}</span>;
}
