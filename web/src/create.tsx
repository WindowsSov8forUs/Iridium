// Making a channel (kumo, 2026-11-25): no popover to line agents up in. The "+" of a group's or a
// folder's row makes a channel there with no agent yet and opens it, the + beside its members'
// key open on it (chat/channel/top.tsx): its agents are added there. The row's menu, or the "+"
// at the right button: 新建子文件夹, the file browser kept in the row's folder. A folder no
// listed group holds: the file browser too; a channel is made in the folder it shows by its
// 在此新建 (filebrowser.tsx).
import { cloneElement, useEffect, useLayoutEffect, useRef, useState, type MouseEvent, type ReactElement, type ReactNode } from "react";
import type { Agent, Session, Workspace } from "./api/types.gen";
import { making } from "./pending";
import { api, queryClient, sat } from "./api/client";
import { seedMadeChannel } from "./chats";
import { makingNode, nodeRowsQ, seedNodeChannel } from "./noderows";
import { getCarried } from "./store";
import { askAdd, keepList, madeHere, type AddAt } from "./chat/channel/adding";
import { useMachines } from "./data";
import { t } from "./i18n";
import { agentsAt, pageAt, type Machine } from "./machines";
import { type BrowseAt } from "./places";
import { errText, toast } from "./toast";
import { cn } from "./ui";


/** Its children's height, glided to as it changes (a folder of more or fewer folders): the popover
 *  grows and shrinks instead of jumping (the user, 2026-11-06). */
const GLIDE = "height var(--dur-3) var(--ease-out), opacity var(--dur-2) var(--ease-out), transform var(--dur-2) var(--ease-out)";

export function Tall({ children, className }: { children: ReactNode; className?: string }) {
  const inner = useRef<HTMLDivElement>(null);
  const [h, setH] = useState<number | undefined>(undefined);
  useLayoutEffect(() => {
    const el = inner.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setH(el.offsetHeight));
    ro.observe(el);
    setH(el.offsetHeight);
    return () => ro.disconnect();
  }, []);
  return (
    // Its glide said on itself: a menu's rows rising one after another (motion.css g-stagger) set
    // the transition of its children, and this one's height jumped there (kumo, 2026-12-03).
    <div className={cn("overflow-hidden", className)} style={{ height: h, transition: GLIDE }}>
      <div ref={inner}>{children}</div>
    </div>
  );
}

/** A channel made in cwd (at machine: a path there; none: here) with no agent yet: its id (the
 *  channel shows its hand of cards, chat/channel/hand.tsx; at: made at a node's folder, the +
 *  beside its members' key asked to open on that node's tab, its agents added in that folder
 *  there); null (and said) when it was not made. */
export async function newChannelAt(cwd: string, machine?: string, workspace?: number, at?: AddAt): Promise<string | null> {
  try {
    // Every new chat is a channel: no agent of its own, its agents members of it. No folder: the
    // host's scratch folder.
    const { id } = await api.create({ agent: "" as Agent, cwd: cwd || machine ? await api.place(machine, cwd) : "", ...(workspace ? { workspace } : {}) });
    keepList(id);
    seedMadeChannel(id, { cwd, computer: machine, workspace });
    if (at) askAdd(id, at);
    else madeHere(id);
    return id;
  } catch (e) {
    toast(t("err.newSession"), { error: true, description: errText(e) });
    return null;
  }
}

/** A channel made in group guild of node (another Iridium's, noderows.ts) with no agent yet, as
 *  its guest makes one there: in the group's folder, its id "<node>/<id>" (docs/link.md "对方 agent
 *  的操作"); seeds the returned row immediately and refreshes node rows in the background so
 *  opening does not block on every linked node. null (and said): not made. */
export async function newChannelThere(node: string, guild: number): Promise<string | null> {
  try {
    const ch = await sat<{ id: string; _data?: Session }>("channel.create", { guild_id: `${node}/${guild}` });
    keepList(ch.id);
    seedMadeChannel(ch.id);
    madeHere(ch.id);
    const now = Date.now();
    const row: Session = ch._data
      ? { ...ch._data, id: ch._data.id || ch.id, node, workspace: ch._data.workspace || guild }
      : ({ id: ch.id, agent: "" as Agent, cwd: "", workspace: guild, node, channel: true, status: "idle", hosted: false, live: false, updatedAt: now, createdAt: now } as Session);
    seedNodeChannel(row);
    if (getCarried("noderows") === undefined) void queryClient.fetchQuery({ ...nodeRowsQ, staleTime: 0 }).catch(() => {});
    return ch.id;
  } catch (e) {
    toast(t("err.newSession"), { error: true, description: errText(e) });
    return null;
  }
}

/** Where a folder as the list writes it ("<machine>:<path>" at another) is: the path there and
 *  its machine; null (and said) when its machine is gone or not connected. */
function whereOf(path: string, ms: Machine[]): { cwd: string; machine?: string } | null {
  if (!path) return { cwd: "" };
  const r = agentsAt(path, ms);
  if (r === "gone") return toast(t("new.gone"), { error: true }), null;
  if (r === "here") return { cwd: path };
  if (!r.m.online) return toast(t("new.offline", { name: r.m.name }), { error: true }), null;
  return { cwd: r.cwd, machine: r.m.id };
}

/** A channel made in a folder of the list (newChannelAt), in its group. */
export async function newChannel(path: string, ms: Machine[], workspace?: number): Promise<string | null> {
  const at = whereOf(path, ms);
  return at && newChannelAt(at.cwd, at.machine, workspace);
}

/** What a group's or a folder's "+" does (NewHere), for its card too (groupcard.tsx): here, a
 *  channel made in its folder (or remote node's group) and opened (opened); browse, the file
 *  browser opened in its folder and kept in it (sub). */
export function useNewHere(w: Pick<Workspace, "id" | "path" | "node">, opened: (id: string) => void, sub?: (at: BrowseAt) => void) {
  const machines = useMachines();
  const [busy, setBusy] = useState(false);
  const here = async () => {
    if (busy) return;
    if (w.node) {
      setBusy(true);
      try {
        const now = Date.now();
        const row = { agent: "" as Agent, cwd: "", workspace: w.id || undefined, node: w.node, channel: true, status: "idle", hosted: false, live: false, updatedAt: now, createdAt: now } as Omit<Session, "id">;
        const id = await makingNode(row, () => newChannelThere(w.node!, w.id));
        if (id) opened(id);
      } finally {
        setBusy(false);
      }
      return;
    }
    const at = whereOf(w.path, machines);
    if (!at) return;
    setBusy(true);
    try {
      // Its row at the top of the folder at once (pending.ts making; kumo, 2026-11-26: the "+"
      // pressed, nothing till the server had made it, a second or more), opened once made.
      const now = Date.now();
      const row = { agent: "" as Agent, cwd: at.cwd, computer: at.machine, workspace: w.id || undefined, channel: true, status: "idle", hosted: false, live: false, updatedAt: now, createdAt: now } as Omit<Session, "id">;
      const id = await making(row, () => newChannelAt(at.cwd, at.machine, w.id));
      if (id) opened(id);
    } finally {
      setBusy(false);
    }
  };
  /** Where browse opens. */
  const place = (): BrowseAt => {
    const there = pageAt(w.path, machines);
    const path = there ? there.path : w.path;
    return { machine: there?.m.id, path, within: path, workspace: w.id };
  };
  const browse = () => void (!w.node && w.path && whereOf(w.path, machines) && sub?.(place()));
  return { busy, here, browse, place };
}

/** The "+" of a group's or a folder's row. Pressed: a channel there, opened (opened). At the right
 *  button, or open set by the row's menu: 新建子文件夹, the file browser opened in the row's
 *  folder and kept in it (sub; kumo, 2026-11-25): a folder there gone into or made, 在此新建. */
export function NewHere({ w, trigger, open, setOpen, opened, sub }: { w: Pick<Workspace, "id" | "name" | "path" | "node">; trigger: ReactElement; open: boolean; setOpen: (o: boolean) => void; opened: (id: string) => void; sub?: (at: BrowseAt) => void }) {
  const { busy, here, browse } = useNewHere(w, opened, sub);
  // The row's menu asks by open: answered at once, nothing of this key's stays open.
  useEffect(() => {
    if (!open) return;
    setOpen(false);
    browse();
  }, [open]);
  return cloneElement(trigger as ReactElement<{ onClick?: (e: MouseEvent) => void; onContextMenu?: (e: MouseEvent) => void; "aria-busy"?: boolean }>, {
    onClick: (e: MouseEvent) => (e.stopPropagation(), void here()),
    "aria-busy": busy || undefined,
    onContextMenu: (e: MouseEvent) => (e.preventDefault(), e.stopPropagation(), browse()),
  });
}
