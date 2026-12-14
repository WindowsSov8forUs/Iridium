// The folder groups and the folders' marks, as the stream carries them in one state, "guilds"
// (api.Guilds: the groups in the order they were dragged to, the folders' colour, pin and the key
// each was dragged to). The list reads them as it always did: the groups (Workspace[]), where the
// rows were put (Places) and the folders' colours, each made once per state.
import { useSyncExternalStore } from "react";
import { api, ApiError, queryClient, sat } from "./api/client";
import type { Color, FolderPatch, Guilds, Workspace, NewGuild } from "./api/types.gen";
import { t } from "./i18n";
import { type Place } from "./places";
import { getCarried, setCarried, useCarried } from "./store";
import { madeByHand } from "./tree";
import { errText, toast } from "./toast";

/** Where the rows of the list were put by hand: the groups' rows by key (w<id>) in their order,
 *  the folders' keys by path (as grouped), the folders pinned. */
export type Places = { groups: string[]; order: Record<string, number>; pinned: string[] };
/** The folders' colour tags, by path. */
export type FolderColors = Record<string, Color>;

export const NO_GUILDS: Guilds = { guilds: [], folders: [] };

const placesMade = new WeakMap<Guilds, Places>();
const colorsMade = new WeakMap<Guilds, FolderColors>();

export function placesOf(g: Guilds): Places {
  let p = placesMade.get(g);
  if (!p) {
    const base = g.order?.length ? g.order : g.guilds.map((w) => `w${w.id}`);
    const groups = [...base, ...g.guilds.map((w) => `w${w.id}`).filter((k) => !base.includes(k))];
    p = { groups, order: {}, pinned: [] };
    for (const f of g.folders) {
      if (f.order) p.order[f.path] = f.order;
      if (f.pinned) p.pinned.push(f.path);
    }
    placesMade.set(g, p);
  }
  return p;
}

export function colorsOf(g: Guilds): FolderColors {
  let c = colorsMade.get(g);
  if (!c) {
    c = {};
    for (const f of g.folders) if (f.color) c[f.path] = f.color;
    colorsMade.set(g, c);
  }
  return c;
}

/** g with the folder of path marked as p says (order 0, color "" take theirs off). */
export function withMark(g: Guilds, path: string, p: FolderPatch): Guilds {
  const was = g.folders.find((f) => f.path === path) ?? { path };
  const f = { ...was, ...(p.order !== undefined ? { order: p.order } : {}), ...(p.pinned !== undefined ? { pinned: p.pinned } : {}), ...(p.color !== undefined ? { color: p.color } : {}) };
  const folders = g.folders.filter((x) => x.path !== path);
  return { ...g, folders: f.order || f.pinned || f.color ? [...folders, f] : folders };
}

/** g with its groups in the order of keys (w<id>); those not in it after them. */
export function withGroupOrder(g: Guilds, keys: string[]): Guilds {
  const rank = (w: Workspace) => {
    const i = keys.indexOf(`w${w.id}`);
    return i < 0 ? keys.length : i;
  };
  return { ...g, order: keys, guilds: [...g.guilds].sort((a, b) => rank(a) - rank(b)) };
}

/** The carried "guilds", if the stream has it. */
export const useGuilds = () => useCarried<Guilds>("guilds");

// ---- a group made by hand (POST internal/guilds) ----

/** The group just made from this page, to be named in its row at once (sidebar.tsx WsRow): its id,
 *  none when there is none to name. */
let fresh: number | null = null;
const freshFns = new Set<() => void>();
const tellFresh = (id: number | null) => ((fresh = id), freshFns.forEach((f) => f()));
const onFresh = (f: () => void) => (freshFns.add(f), () => void freshFns.delete(f));
/** The group to be named now (makeGroup), none once its row has taken it (freshTaken). */
export const useFresh = () => useSyncExternalStore(onFresh, () => fresh);
export const freshTaken = () => tellFresh(null);

/** Why a group was not made, in the page's words: its folder not there, its computer not connected,
 *  not its owner's (kumo, 2026-12-08); else the server's. */
export function groupWhy(e: unknown): string {
  if (e instanceof ApiError) {
    const code = (e.body as { code?: unknown } | null | undefined)?.code;
    if (e.status === 422 || code === "no_such_path") return t("row.gone");
    if (code === "offline") return t("group.offline");
    if (e.status === 409) return t("group.conflict");
    if (e.status === 403) return t("group.ownerOnly");
  }
  return errText(e);
}

/** Publish the changed group without dropping folder marks or a concurrent stream update. */
function showGroup(g: Workspace) {
  madeByHand.add(g.id);
  const was = getCarried<Guilds>("guilds") ?? { ...NO_GUILDS, guilds: queryClient.getQueryData<Workspace[]>(["workspaces"]) ?? [] };
  const guilds = was.guilds.some((x) => x.id === g.id)
    ? was.guilds.map((x) => x.id === g.id ? g : x)
    : [...was.guilds, g];
  setCarried("guilds", { ...was, guilds });
}

export async function createGroup(request: NewGuild) {
  const g = await api.newGuild(request);
  showGroup(g);
  return g;
}

/** Path normalization and versioned avatar URLs belong to the server. */
export async function refreshGroup(id: number) {
  const g = await sat<{ _data: Workspace }>("guild.get", { guild_id: String(id) });
  showGroup(g._data);
}

/** A group made from the file browser takes the folder name, selected for editing. */
export async function makeGroup(p: Place): Promise<Workspace | null> {
  try {
    const g = await createGroup({ path: await api.place(p.machine, p.path) });
    tellFresh(g.id);
    return g;
  } catch (e) {
    toast(t("group.notMade"), { error: true, description: groupWhy(e) });
    return null;
  }
}
