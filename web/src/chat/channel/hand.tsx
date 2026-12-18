// The empty channel's hand of cards (kumo, 2026-12-07; docs/前端设计规范.md "空频道"): with no
// agent in it and nothing said, one line over a hand of this Iridium's roles (roles.tsx), fanned
// out (fanOf), on a strip that scrolls sideways where it does not fit (a phone's, a narrow pane's;
// a phone's sways slowly at rest, still once one is picked). A card pressed is picked: pulled straight up out of the hand
// along its own tilt, in its place and its order (nothing ever stacked anew: kumo, 2026-12-08),
// its top whole above its neighbours, drawn in its full colour, ticked; several may be; let go, it
// slides back down the same way. What was pressed stays where it was: the strip is not scrolled,
// nor the keys under it moved (kumo, 2026-12-15: "用户手点完的地方别乱动"; stayput.ts). The
// composer's send takes them (takePicks): with words, one message.create that brings them in first
// (docs/satori.md "_data.members"); with none, each invited as the + panel does (inviteOnly). The
// last card is the + panel's (its top, pressAdd) and the roles' page (its foot: the card last
// pointed at, or while any is picked the one picked last). The cards (kumo, 2026-12-07): the
// roles, the one this person used last first (Role.used, their own), then one for each kind of
// agent detected, the one they started last first, its default model, laid out only, kept
// nowhere; at most eight (five on a phone), the rest in the + panel. Fewer than three: a kind
// shown again with another model till there are three (handOf). Each says its model and the
// effort it starts at.
// A card's colour is a role's own (Role.color), else its face's: a picture's main colour, an
// agent's mark's (hues.ts BRAND), else one its key gives; only nudged apart from one alike
// (CARD_GAP; kumo, 2026-12-08). Pressed with a pointer, the composer keeps the keys: Enter sends the cards picked.
import { Dialog } from "@base-ui/react/dialog";
import { Menu } from "@base-ui/react/menu";
import { keepPicBitmap } from "../../piccache";
import { keepPreviousData, useQueryClient } from "@tanstack/react-query";
import { useQueries, useQuery } from "../../api/query";
import { Check, ChevronLeft, Folder, Palette, Pencil, Plus, RefreshCw, Server, Shuffle, Trash2 } from "lucide-react";
import { useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, type ComponentProps, type CSSProperties, type ReactNode, type RefObject } from "react";
import { api } from "../../api/client";
import type { Agent, AgentChoices, ChannelMembers, Color, KindUse, Model, NamePool, NamePoolEntry, NewMember, Role, Session } from "../../api/types.gen";
import { queryClient } from "../../api/client";
import { colorVar } from "../../colors";
import { agentsAt, canUseAll, canUseHost, manages, useApps, useAppsAt, useHostAccess, useMe } from "../../data";
import { asDataURL, shrink } from "../../facepick";
import { FileBrowserHandle } from "../../filebrowser-trigger";
import { farNode, isFar, nodeIn } from "../../node";
import { namePoolQ } from "../../namepoolopen";
import { nodeArg } from "../../places";
import { Crop } from "../../profile";
import { BRAND, CARD_GAP, cardTint, useHueNumbers } from "../../hues";
import { t, useLang } from "../../i18n";
import { effortName, isDecor, KindLine, localRoleLists, farKindsUsedQ, farRolesQ, recentKindLists, recentKindsQ, roleModel, rolesBoardAhead, RoleFace, roleTitle, useRoleCatalog } from "../../roles";
import { cardsIn, folderName, folderOf, parentOf, subfolders, within } from "../../rolefolders";
import { useStayPut } from "../../stayput";
import { openRoles } from "../../rolesopen";
import { errText, toast } from "../../toast";
import { useCarried, useList, useListRow, useSession } from "../../store";
import { MenuItems, type MenuItem } from "../../sidebar";
import { agentName, AGENTS, CardAvatar, cn, DialogPortal, fine, keep, kept, Logo, MenuPortal, PeerFace, PHONE, tilde, useLongPress, useMedia, useMenuAt, usePointAnchor } from "../../ui";
import { type At, choicesQ, draftDefault, draftEffort, HERE, knownModel, notePicked, pickedEffort } from "../choices";
import { CardEffortLine, CardRunsLine, featKeys, nextPick, pickedKey, presetName, startKeys } from "../meters";
import { addingAt, pressAdd } from "./adding";
import { DRILL_BACK, DRILL_CHIP, DRILL_ON, genericHeld } from "./generics";
import { anyOf, drawDecorCards, drawHandIdentity, handNameCandidates, hasIdentity, moreNames, nameHeld, seeded } from "./handname";
import { availableAgents } from "../../agentkinds";
import { farAt, wakeOn } from "./invite";
import { defaultFirst } from "./pick";
import { joining } from "./joining";
import { repick, setFocusPick, toggle, undeal, useDealt, useFocusPick, usePicks } from "./picks";
import { memberError } from "./key";

/** A card: what it shows, and who it brings in (a role, or a kind with its default model or, model
 *  set, with that one: its name). decor: a decoration card applied onto a picked card (appearance
 *  only: agentName, color, avatar; body.decor its id; never touches role/model/effort). generic:
 *  a generic role card put on a card from the naming panel. */
export type Card = { key: string; name: string; agent: Agent; avatar?: string; role?: Role; decor?: Role; generic?: Role; model?: string; sub?: string; node?: { id: string; name: string }; body: NewMember };

/** An online linked node's roles and shared kinds offered to the empty channel's hand (by the IDs the channel's node gives it). */
export type FarNodeHand = { id: string; name: string; roles: readonly Role[]; kinds: readonly Agent[] };

/** Extra recency and linked-node inputs for handOf. */
export type HandMore = {
  used?: ReadonlyMap<Agent, number>;
  far?: readonly FarNodeHand[];
  farKindsUsed?: Readonly<Record<string, number>>;
  recent?: readonly KindUse[];
  /** Optional model catalog lookup for resolving default/alias models on local ("") or linked nodes. */
  choices?: (k: Agent, node?: string) => AgentChoices | undefined;
};

/** What wakes card i of those brought in at once, as the + panel has it: the channel's first
 *  agent, the words of the one bringing it in; another, its @ alone. */
const onOf = (ch: string, i: number) => {
  const ms = queryClient.getQueryData<ChannelMembers>(["members", ch]);
  const first = i === 0 && !(ms?.members ?? []).some((m) => m.session);
  return wakeOn(first ? "self" : "at", ms?.me);
};

/** Cards picked, sent with no words: each invited as the + panel adds one (greeted, its
 *  正在邀请 line till it is in, joining.tsx), one after another. */
export function inviteOnly(ch: string, cards: Card[]) {
  const ons = cards.map((_, i) => onOf(ch, i));
  let chain: Promise<unknown> = Promise.resolve();
  const all: Promise<string | null>[] = [];
  cards.forEach((c, i) => {
    const p = chain.then(() =>
      api.addMember(ch, { ...c.body, on: ons[i], greet: true }).then(
        (ms) => (queryClient.setQueryData<ChannelMembers>(["members", ch], ms), void queryClient.invalidateQueries({ queryKey: ["roles"] }), ""),
        (e) => (toast(memberError(e), { error: true, description: errText(e) }), null),
      ),
    );
    chain = p;
    all.push(p);
    joining(ch, c.name, p);
  });
  void Promise.all(all).then((r) => r.every((x) => x === null) && undeal(ch));
}

/** Cards brought in by words being sent (sent: that send): each said as being invited till it is
 *  in (joining.tsx); the send refused, they go. */
export function sentWith(ch: string, cards: Card[], sent: Promise<unknown>) {
  for (const c of cards) joining(ch, c.name, sent.then(() => "", () => null));
  void sent.then(
    () => (void queryClient.invalidateQueries({ queryKey: ["members", ch] }), void queryClient.invalidateQueries({ queryKey: ["roles"] })),
    () => undeal(ch),
  );
}

/** The fewest cards a hand has, as far as the agents and their models go. */
const LEAST = 3;
/** The most a hand has on a computer (kumo, 2026-12-07) and on a phone (kumo, 2026-12-08), the +
 *  card besides; the rest in the + panel. */
export const MOST = 8;
export const MOST_PHONE = 5;

export { knownModel };

/** When me last started a session of each kind (ms): those it opened (Session.opener), no
 *  channel, no subagent. Exported for its test. */
export function kindsUsed(list: readonly Session[] | undefined, me: string | undefined): Map<Agent, number> {
  const out = new Map<Agent, number>();
  if (!me) return out;
  for (const x of list ?? []) {
    if (x.opener !== me || x.channel || x.subagent) continue;
    const at = x.createdAt || x.updatedAt;
    if (at > (out.get(x.agent) ?? 0)) out.set(x.agent, at);
  }
  return out;
}

/** The models a kind may be shown again with, the likeliest first: those it ran or was given an
 *  effort for, then as its agent lists them (its newest, strongest first); not its default, nor
 *  one a role of it runs (taken: those values). */
function othersOf(asked: AgentChoices | undefined, taken: Set<string>): Model[] {
  if (!asked) return [];
  const def = draftDefault(asked).def;
  const find = (v: string) => asked.models.find((m) => m.value === v) ?? asked.models.find((m) => m.resolved === v);
  const used = [asked.ran ?? "", ...Object.keys(asked.picked ?? {})].map((v) => (v ? find(v) : undefined));
  const out: Model[] = [];
  for (const m of [...used, ...asked.models]) {
    if (!m || m === def || !knownModel(m.value) || taken.has(m.value) || out.includes(m)) continue;
    out.push(m);
  }
  return out;
}

/** The hand: the roles, the most recently used first, then a card for each kind detected (kinds,
 *  in the kinds' order; named by name); fewer than LEAST, a kind again with another of its models
 *  (othersOf; asked: a kind's choices), each kind in turn, till there are LEAST; at most most
 *  (MOST, a phone's MOST_PHONE). Exported for its test. */
export function handOf(roles: Role[], kinds: Agent[], asked: (k: Agent) => AgentChoices | undefined, name: (k: Agent) => string, most = MOST, extra?: HandMore): Card[] {
  type Entry = { card: Card; used: number; isRole: boolean; isFar: boolean; order: number };
  const choicesFor = (k: Agent, node = "") => extra?.choices?.(k, node || undefined) ?? (!node ? asked(k) : undefined);
  const normModel = (v?: string) => {
    const s = (v ?? "").trim();
    return s === "default" ? "" : s;
  };
  const canonicalModel = (k: Agent, node: string, v?: string) => {
    const raw = normModel(v);
    const ch = choicesFor(k, node);
    if (ch) {
      if (!raw) return draftDefault(ch).def?.value ?? "";
      const m = ch.models.find((x) => x.value === raw || x.resolved === raw || x.name === raw);
      if (m) return m.value;
    }
    return raw;
  };
  const modelSlotKey = (node: string, k: Agent, v?: string) => `${node}\0${k}\0${canonicalModel(k, node, v)}`;
  const rawSlotKey = (node: string, k: Agent, v?: string) => `${node}\0${k}\0${normModel(v)}`;

  const activeRecent: KindUse[] = [];
  const hiddenRoles = new Map<string, number>();
  const hiddenModels = new Map<string, number>();
  const markHidden = (map: Map<string, number>, key: string, at: number) => {
    const prev = map.get(key);
    if (prev === undefined || at > prev) map.set(key, at);
  };
  for (const u of extra?.recent ?? []) {
    if (!u.hidden) {
      activeRecent.push(u);
      continue;
    }
    const at = u.used ?? 0;
    const node = u.node ?? "";
    if (u.role) {
      markHidden(hiddenRoles, `${node}\0${u.role}`, at);
    } else if (u.agent) {
      markHidden(hiddenModels, modelSlotKey(node, u.agent, u.model), at);
      markHidden(hiddenModels, rawSlotKey(node, u.agent, u.model), at);
    }
  }
  const isHiddenRole = (node: string, roleId: string, used: number) => {
    const at = hiddenRoles.get(`${node}\0${roleId}`);
    return at !== undefined && at >= used;
  };
  const isHiddenModel = (node: string, k: Agent, model: string, used: number) => {
    const cAt = hiddenModels.get(modelSlotKey(node, k, model));
    if (cAt !== undefined && cAt >= used) return true;
    const rAt = hiddenModels.get(rawSlotKey(node, k, model));
    return rAt !== undefined && rAt >= used;
  };

  // Resolve a fixed concrete model for (node, agent) so recommended cards never appear without a
  // model (kumo #110): prefers the most recently used known model for that (node, agent), else
  // local recent for that agent, else the catalog default or first known model.
  const fixedModelOf = (k: Agent, node: string): { value: string; name: string } | undefined => {
    const ch = extra?.choices?.(k, node || undefined) ?? (!node ? choicesFor(k) : undefined);
    const labelOf = (val: string) => {
      const m = ch?.models.find((x) => x.value === val || x.resolved === val || x.name === val);
      return m && knownModel(m.value) ? { value: m.value, name: m.name } : { value: val, name: val };
    };
    let bestVal = "";
    let bestAt = -1;
    for (const u of activeRecent) {
      if ((u.node ?? "") !== node || u.agent !== k || !u.model || !knownModel(u.model)) continue;
      const at = u.used ?? 0;
      if (at >= bestAt) {
        bestAt = at;
        bestVal = u.model;
      }
    }
    if (bestVal) return labelOf(bestVal);
    const def = draftDefault(ch).def;
    if (def && knownModel(def.value)) return { value: def.value, name: def.name };
    const first = (ch?.models ?? []).find((m) => knownModel(m.value));
    if (first) return { value: first.value, name: first.name };
    if (node) {
      for (const u of activeRecent) {
        if (u.node || u.agent !== k || !u.model || !knownModel(u.model)) continue;
        const at = u.used ?? 0;
        if (at >= bestAt) {
          bestAt = at;
          bestVal = u.model;
        }
      }
      if (bestVal) return labelOf(bestVal);
    }
    return undefined;
  };

  const entries: Entry[] = [];
  // Persona-less roles differ from a plain model only by name/avatar; prefer the role card and
  // suppress the duplicate plain model card for the same (node, agent, model) (kumo, 2026-12-14).
  const plainRoleByModel = new Map<string, Entry>();
  const registerPlainRole = (node: string, r: Role, entry: Entry) => {
    if (r.persona?.trim()) return;
    const key = modelSlotKey(node, r.agent, r.model);
    const prev = plainRoleByModel.get(key);
    if (!prev || entry.used > prev.used) plainRoleByModel.set(key, entry);
  };
  let order = 0;
  // Decor cards belong to the right-side decoration shelf, never the left-side capability fan.
  // Pure-behaviour generic role cards (no agent, with persona/label) fall back to the most recent
  // available local kind so they remain pickable in the hand.
  const fallbackKind = (() => {
    let best: Agent | undefined;
    let bestAt = -1;
    for (const u of activeRecent) {
      if (!u.node && kinds.includes(u.agent) && (u.used ?? 0) > bestAt) {
        best = u.agent;
        bestAt = u.used ?? 0;
      }
    }
    if (best) return best;
    for (const k of kinds) {
      const at = extra?.used?.get(k) ?? 0;
      if (at > bestAt) {
        best = k;
        bestAt = at;
      }
    }
    return best ?? kinds[0];
  })();
  for (const r of roles) {
    if (isDecor(r)) continue;
    if (!r.agent) {
      if ((!r.persona?.trim() && !r.name.trim()) || !fallbackKind) continue;
      const fixed = r.model && knownModel(r.model) ? undefined : fixedModelOf(fallbackKind, "");
      entries.push({
        card: {
          key: `role:${r.id}`,
          name: roleTitle(r, name),
          agent: fallbackKind,
          avatar: r.avatar,
          ...(fixed ? { model: fixed.name } : {}),
          role: r,
          body: { agent: fallbackKind, role: r.id, ...(fixed ? { model: fixed.value } : {}) },
        },
        used: r.used ?? 0,
        isRole: true,
        isFar: false,
        order: order++,
      });
      continue;
    }
    const fixed = r.model && knownModel(r.model) ? undefined : fixedModelOf(r.agent, "");
    const entry: Entry = {
      card: {
        key: `role:${r.id}`,
        name: roleTitle(r, name),
        agent: r.agent,
        avatar: r.avatar,
        ...(fixed ? { model: fixed.name } : {}),
        role: r,
        body: { role: r.id, ...(fixed ? { model: fixed.value } : {}) },
      },
      used: r.used ?? 0,
      isRole: true,
      isFar: false,
      order: order++,
    };
    entries.push(entry);
    registerPlainRole("", r, entry);
  }
  for (const n of extra?.far ?? []) {
    const shared = new Set(n.kinds);
    for (const r of n.roles) {
      if (isDecor(r)) continue;
      if (!shared.has(r.agent)) continue;
      if (isHiddenRole(n.id, r.id, r.used ?? 0)) continue;
      const fixed = r.model && knownModel(r.model) ? undefined : fixedModelOf(r.agent, n.id);
      const entry: Entry = {
        card: {
          key: `far:${n.id}:role:${r.id}`,
          name: roleTitle(r, name),
          agent: r.agent,
          avatar: r.avatar,
          ...(fixed ? { model: fixed.name } : {}),
          role: r,
          node: { id: n.id, name: n.name },
          body: { node: n.id, agent: r.agent, role: r.id, ...(fixed ? { model: fixed.value } : {}) },
        },
        used: r.used ?? 0,
        isRole: true,
        isFar: true,
        order: order++,
      };
      entries.push(entry);
      registerPlainRole(n.id, r, entry);
    }
  }
  // Restore exact recent non-role launch configs (model, effort, preset, start key, avatar) per
  // (node, agent, model) instead of collapsing them into a bare default-model agent card.
  const localKindSet = new Set(kinds);
  const farById = new Map((extra?.far ?? []).map((f) => [f.id, { node: f, shared: new Set(f.kinds) }]));
  const seenKeys = new Set<string>();
  const seenSlots = new Set<string>();
  const recentScoped = new Set<string>();
  for (const u of activeRecent) {
    const isFar = !!u.node;
    const nodeId = u.node ?? "";
    let nodeInfo: { id: string; name: string } | undefined;
    if (isFar) {
      const f = farById.get(nodeId);
      if (!f || !f.shared.has(u.agent)) continue;
      nodeInfo = { id: f.node.id, name: f.node.name };
    } else if (!localKindSet.has(u.agent)) {
      continue;
    }
    const rawModel = u.model && knownModel(u.model) ? u.model : "";
    const resolved = rawModel ? undefined : fixedModelOf(u.agent, nodeId);
    const model = rawModel || resolved?.value || "";
    const used = u.used ?? 0;
    if (isHiddenModel(nodeId, u.agent, rawModel, used)) continue;
    const plainRole = plainRoleByModel.get(modelSlotKey(nodeId, u.agent, model));
    if (plainRole) {
      plainRole.used = Math.max(plainRole.used, used);
      recentScoped.add(`${nodeId}/${u.agent}`);
      continue;
    }
    const key = isFar
      ? rawModel
        ? `far:${u.node}:kind:${u.agent}:${rawModel}`
        : `far:${u.node}:kind:${u.agent}`
      : rawModel
        ? `kind:${u.agent}:${rawModel}`
        : `kind:${u.agent}`;
    if (seenKeys.has(key)) continue;
    seenKeys.add(key);
    seenSlots.add(modelSlotKey(nodeId, u.agent, model));
    recentScoped.add(`${nodeId}/${u.agent}`);
    entries.push({
      card: {
        key,
        name: resolved?.name || model || name(u.agent),
        agent: u.agent,
        avatar: u.avatar || undefined,
        model: resolved?.name || model || undefined,
        node: nodeInfo,
        body: {
          ...(nodeInfo ? { node: nodeInfo.id } : {}),
          agent: u.agent,
          ...(model ? { model } : {}),
          ...(u.effort ? { effort: u.effort } : {}),
          ...(u.preset ? { preset: u.preset } : {}),
          ...(u.attach ? { attach: u.attach } : {}),
        },
      },
      used,
      isRole: false,
      isFar,
      order: order++,
    });
  }
  for (const k of kinds) {
    const key = `kind:${k}`;
    if (seenKeys.has(key) || (canonicalModel(k, "", "") && seenSlots.has(modelSlotKey("", k, "")))) continue;
    // If a specific recent model config was restored for this kind, keep the bare default card
    // at the unused tail so it does not compete with the restored model card.
    const used = recentScoped.has(`/${k}`) ? 0 : (extra?.used?.get(k) ?? 0);
    if (isHiddenModel("", k, "", used)) continue;
    const plainRole = plainRoleByModel.get(modelSlotKey("", k, ""));
    if (plainRole) {
      plainRole.used = Math.max(plainRole.used, used);
      continue;
    }
    const fixed = fixedModelOf(k, "");
    entries.push({
      card: {
        key,
        name: name(k),
        agent: k,
        ...(fixed ? { model: fixed.name } : {}),
        body: { agent: k, ...(fixed ? { model: fixed.value } : {}) },
      },
      used,
      isRole: false,
      isFar: false,
      order: order++,
    });
  }
  for (const n of extra?.far ?? []) {
    for (const k of n.kinds) {
      const key = `far:${n.id}:kind:${k}`;
      if (seenKeys.has(key) || (canonicalModel(k, n.id, "") && seenSlots.has(modelSlotKey(n.id, k, "")))) continue;
      const used = recentScoped.has(`${n.id}/${k}`) ? 0 : (extra?.farKindsUsed?.[`${n.id}/${k}`] ?? 0);
      if (isHiddenModel(n.id, k, "", used)) continue;
      const plainRole = plainRoleByModel.get(modelSlotKey(n.id, k, ""));
      if (plainRole) {
        plainRole.used = Math.max(plainRole.used, used);
        continue;
      }
      const fixed = fixedModelOf(k, n.id);
      entries.push({
        card: {
          key,
          name: name(k),
          agent: k,
          ...(fixed ? { model: fixed.name } : {}),
          node: { id: n.id, name: n.name },
          body: { node: n.id, agent: k, ...(fixed ? { model: fixed.value } : {}) },
        },
        used,
        isRole: false,
        isFar: true,
        order: order++,
      });
    }
  }
  // Any recently used candidate (local or Link, role or bare kind) is mixed in descending order of
  // last use first; unused candidates keep roles before bare kinds and local before Link.
  entries.sort((a, b) => {
    if (a.used > 0 || b.used > 0) {
      if (b.used !== a.used) return b.used - a.used;
    }
    if (a.isRole !== b.isRole) return a.isRole ? -1 : 1;
    if (a.isFar !== b.isFar) return a.isFar ? 1 : -1;
    return a.order - b.order;
  });
  const out: Card[] = entries.map((e) => e.card);
  const more = kinds.map((k) => {
    const taken = new Set<string>();
    for (const r of roles) {
      if (r.agent !== k) continue;
      const raw = normModel(r.model);
      if (raw) taken.add(raw);
      const canon = canonicalModel(k, "", r.model);
      if (canon) taken.add(canon);
    }
    for (const c of out) {
      if (c.node || c.role || c.agent !== k || !c.body.model) continue;
      taken.add(c.body.model);
      const canon = canonicalModel(k, "", c.body.model);
      if (canon) taken.add(canon);
    }
    return othersOf(choicesFor(k), taken).filter((m) => !isHiddenModel("", k, m.value, 0));
  });
  for (let i = 0; out.length < LEAST && more.some((m) => i < m.length); i++)
    kinds.forEach((k, n) => {
      const m = more[n]![i];
      if (m && out.length < LEAST) out.push({ key: `kind:${k}:${m.value}`, name: name(k), agent: k, model: m.name, body: { agent: k, model: m.value } });
    });
  return out.slice(0, most);
}

/** Drill-down path controlled by the bottom ribbon under the fan wheel (kumo, 2026-12-13):
 *  - recommended: default mixed recommendation hand (existing behavior);
 *  - server: all role cards of the selected server (local host "" or a linked node id);
 *  - agent: all selectable model cards of the selected agent kind on that server. */
export type HandDrill =
  | { level: "recommended" }
  | { level: "server"; node: string }
  | { level: "agent"; node: string; agent: Agent };

export type ServerChip = { id: string; name: string; avatar?: string; kinds: readonly Agent[]; roles: readonly Role[] };

/** Build the role-card deck for a selected server (all its roles sorted by recency; falls back to
 *  its available agent kinds when the server has no roles yet so the wheel is never empty). */
export function serverRoleCards(server: ServerChip, name: (k: Agent) => string): Card[] {
  const shared = new Set(server.kinds);
  const isNode = server.id !== "";
  const nodeInfo = isNode ? { id: server.id, name: server.name } : undefined;
  const roles = [...server.roles]
    .filter((r) => !isDecor(r) && (isNode ? shared.has(r.agent) : !!r.agent))
    .sort((a, b) => (b.used ?? 0) - (a.used ?? 0));
  if (roles.length > 0) {
    return roles.map((r) => ({
      key: isNode ? `far:${server.id}:role:${r.id}` : `role:${r.id}`,
      name: roleTitle(r, name),
      agent: r.agent,
      avatar: r.avatar,
      role: r,
      node: nodeInfo,
      body: isNode ? { node: server.id, agent: r.agent, role: r.id } : { role: r.id },
    }));
  }
  return server.kinds.map((k) => ({
    key: isNode ? `far:${server.id}:kind:${k}` : `kind:${k}`,
    name: name(k),
    agent: k,
    node: nodeInfo,
    body: isNode ? { node: server.id, agent: k } : { agent: k },
  }));
}

/** Build the selectable model-card deck for a chosen agent kind on a server. Each model becomes a
 *  first-class card with its own effort slider and working directory picker. */
export function agentModelCards(
  agent: Agent,
  asked: AgentChoices | undefined,
  name: (k: Agent) => string,
  nodeInfo?: { id: string; name: string },
  opts?: { preset?: string; attach?: string },
): Card[] {
  const ordered = defaultFirst(asked?.models ?? [], draftDefault(asked).def).filter((m) => knownModel(m.value));
  const extra = {
    ...(opts?.preset ? { preset: opts.preset } : {}),
    ...(opts?.attach ? { attach: opts.attach } : {}),
  };
  if (ordered.length === 0) {
    return [
      {
        key: nodeInfo ? `far:${nodeInfo.id}:kind:${agent}` : `kind:${agent}`,
        name: name(agent),
        agent,
        node: nodeInfo,
        body: { ...(nodeInfo ? { node: nodeInfo.id } : {}), agent, ...extra },
      },
    ];
  }
  return ordered.map((m) => ({
    key: nodeInfo
      ? m.default
        ? `far:${nodeInfo.id}:kind:${agent}`
        : `far:${nodeInfo.id}:kind:${agent}:${m.value}`
      : m.default
        ? `kind:${agent}`
        : `kind:${agent}:${m.value}`,
    name: m.name,
    agent,
    avatar: m.avatar || undefined,
    model: m.name,
    sub: m.group || (m.default ? t("effort.default") : ""),
    node: nodeInfo,
    body: {
      ...(nodeInfo ? { node: nodeInfo.id } : {}),
      agent,
      model: m.value,
      ...extra,
    },
  }));
}

/** The cards and drill-down server/agent metadata for the empty channel's hand: drawn as the
 *  channel's own node draws it (kumo, 2026-12-15), every read through the channel as the + panel
 *  reads there (docs/link.md "对方 agent 的操作" rule one): that node's roles and kinds, the online
 *  Iridiums it links with their roles and shared kinds, this person's recent uses as it keeps them;
 *  node IDs as it names them. */
function useHandData(phone: boolean, channel: string, at: At, drill: HandDrill, preset: string, attach: string) {
  // The channel the reads go through: another node's (its own reads answered there), else none.
  const via = isFar(channel) ? channel : undefined;
  const me = useMe().data;
  // Who is offered the linked Iridiums and the recent uses: as the + panel has its tabs there (a
  // node's channel: one with this host's use); here, a manager.
  const full = via ? canUseHost(me) : manages(me);
  const rolesVer = useCarried<number>("roles") ?? 0;
  const { roles, loading: rolesLoading } = useRoleCatalog(farNode(channel));
  const bound = roles.filter((r) => r.agent);
  const { data: info, isLoading: agentsLoading } = useQuery(agentsAt(channel));
  // The kinds detected, the one this person started last first: of this Iridium's own sessions;
  // a node's channel's come with its recent uses.
  const list = useList();
  const used = kindsUsed(via ? undefined : list, me?.id);
  const kindName = (k: Agent) => (info ?? []).find((a) => a.agent === k)?.name || agentName(k);
  // The channel's node's apps (the + panel's): the online linked Iridiums it offers, mixed in.
  const here = useApps().data;
  const { data: appsData, isLoading: appsLoading } = useAppsAt(channel);
  const ownName = via ? nodeIn(farNode(channel)!, here?.apps).name : here?.ownName || here?.apps?.find((a) => a.host)?.name || t("group.here");
  const { kinds, farNodes } = availableAgents(info, full ? appsData : undefined);
  kinds.sort((a, b) => (used.get(b) ?? 0) - (used.get(a) ?? 0));
  const farRoleResults = useQueries({
    queries: farNodes.map(({ app }) => ({ ...farRolesQ(app.id, via, rolesVer), placeholderData: keepPreviousData })),
  });
  const { data: farKindsUsed, isLoading: usedLoading } = useQuery({ ...farKindsUsedQ(rolesVer, via), enabled: full });
  const { data: recent, isLoading: recentLoading } = useQuery({ ...recentKindsQ(rolesVer, via), enabled: full });
  // Do not deal a temporary local hand while the remote catalog is arriving.
  // A warm cache renders immediately, including during background refreshes.
  const loading = !!via && (rolesLoading || agentsLoading || appsLoading || usedLoading || recentLoading || farRoleResults.some((r) => r.isLoading));
  const farHand: FarNodeHand[] = farNodes.map(({ app, kinds }, i) => ({
    id: app.id,
    name: app.name,
    roles: farRoleResults[i]?.data ?? [],
    kinds,
  }));
  const servers: ServerChip[] = [];
  if (bound.length > 0 || kinds.length > 0) {
    servers.push({ id: "", name: ownName, kinds, roles });
  }
  for (let i = 0; i < farNodes.length; i++) {
    const { app: a } = farNodes[i]!;
    const f = farHand[i]!;
    const shared = new Set(f.kinds);
    if (f.kinds.length > 0 || f.roles.some((r) => shared.has(r.agent))) {
      servers.push({ id: a.id, name: a.name, avatar: a.avatar, kinds: f.kinds, roles: f.roles });
    }
  }
  const farCount = farHand.reduce((n, f) => {
    const shared = new Set(f.kinds);
    return n + f.kinds.length + f.roles.filter((r) => shared.has(r.agent)).length;
  }, 0);
  const few = bound.length + kinds.length + farCount < LEAST;
  // One query a kind, the kinds a fixed list: as many hooks at each draw.
  const asked = AGENTS.map((k) => useQuery({ ...choicesQ(k, at), enabled: few && kinds.includes(k) }).data);
  // Also read model catalogs for (node, agent) pairs that have a persona-less role or hidden card
  // so default/alias models resolve cleanly when deduplicating or filtering in handOf.
  const catalogKeys: { node: string; agent: Agent }[] = [];
  const seenCatalog = new Set<string>();
  const addCatalog = (node: string, agent: Agent) => {
    const k = `${node}\0${agent}`;
    if (seenCatalog.has(k)) return;
    seenCatalog.add(k);
    catalogKeys.push({ node, agent });
  };
  for (const k of kinds) addCatalog("", k);
  for (const r of bound) if (!r.persona?.trim() || !r.model) addCatalog("", r.agent);
  for (const f of farHand) {
    for (const k of f.kinds) addCatalog(f.id, k);
    const shared = new Set(f.kinds);
    for (const r of f.roles) if (shared.has(r.agent) && (!r.persona?.trim() || !r.model)) addCatalog(f.id, r.agent);
  }
  for (const u of recent ?? []) if (!u.role && u.agent) addCatalog(u.node ?? "", u.agent);
  const catalogResults = useQueries({
    queries: catalogKeys.map(({ node, agent }) => ({
      ...choicesQ(agent, node ? farAt(node, agent, via) : at),
      placeholderData: keepPreviousData,
    })),
  });
  const catalogByKey = new Map<string, AgentChoices>();
  catalogKeys.forEach(({ node, agent }, i) => {
    const data = catalogResults[i]?.data;
    if (data) catalogByKey.set(`${node}\0${agent}`, data);
  });
  const drillAt: At = drill.level === "agent" && drill.node ? farAt(drill.node, drill.agent, via) : at;
  const drillChoices = useQuery({
    ...choicesQ(drill.level === "agent" ? drill.agent : "claude", drillAt),
    enabled: drill.level === "agent",
  }).data;

  const recommended = handOf(
    roles,
    kinds,
    (k) => (few ? asked[AGENTS.indexOf(k)] : undefined),
    kindName,
    phone ? MOST_PHONE : MOST,
    {
      used,
      far: farHand,
      farKindsUsed,
      recent,
      choices: (k, node) => catalogByKey.get(`${node ?? ""}\0${k}`) ?? (!node && few ? asked[AGENTS.indexOf(k)] : undefined),
    },
  );

  let cards: Card[] = recommended;
  const activeServer = drill.level === "recommended" ? undefined : servers.find((s) => s.id === drill.node);
  if (drill.level === "server" && activeServer) {
    cards = serverRoleCards(activeServer, kindName);
  } else if (drill.level === "agent") {
    const nodeInfo = drill.node && activeServer ? { id: activeServer.id, name: activeServer.name } : undefined;
    cards = agentModelCards(drill.agent, drillChoices, kindName, nodeInfo, { preset, attach });
  }

  return { cards, roles, servers, kindName, activeServer, drillChoices, loading };
}

/** Bind a non-passive wheel listener so BOTH horizontal (trackpad two-finger swipe, tilt wheel,
 *  Shift+wheel) and vertical (mouse wheel / vertical trackpad) gestures smoothly scroll el
 *  horizontally (kumo #57) without browser back/forward hijack or mid-gesture cancellation. */
function useHorizontalWheel(ref: RefObject<HTMLElement | null>, active = true, onMove?: () => void) {
  useEffect(() => {
    const el = ref.current;
    if (!el || !active) return;
    const onWheel = (e: WheelEvent) => {
      if (e.ctrlKey) return;
      const max = el.scrollWidth - el.clientWidth;
      if (max <= 0) return;
      const scale = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? Math.max(el.clientWidth, 1) : 1;
      const dx = e.deltaX * scale;
      const dy = e.deltaY * scale;
      const delta = Math.abs(dx) > 0 && Math.abs(dx) * 1.5 >= Math.abs(dy) ? dx : dy;
      if (delta === 0) return;
      e.preventDefault();
      const next = Math.max(0, Math.min(max, el.scrollLeft + delta));
      if (next !== el.scrollLeft) {
        el.scrollLeft = next;
        onMove?.();
      }
    };
    el.addEventListener("wheel", onWheel, { passive: false });
    return () => el.removeEventListener("wheel", onWheel);
  }, [ref, active, onMove]);
}

/** Wheel geometry for a card centered at cx when the viewport center is at vx along a large
 *  fan-shaped wheel of radius R: returns live tilt angle (deg) and circular-arc drop (px). */
export function wheelArc(cx: number, vx: number, radius: number, maxDeg = 12) {
  const dx = cx - vx;
  const r = Math.max(-maxDeg, Math.min(maxDeg, (dx / radius) * (180 / Math.PI)));
  const rad = (r * Math.PI) / 180;
  const y = radius * (1 - Math.cos(rad));
  return { r, y };
}

/** The fan-wheel layout of all cards (the + card last), cw wide each, in a viewport w wide
 *  (kumo, 2026-12-13): keeps at least 86% of each card uncovered (> 80% visible area even with
 *  tilt). When all cards fit in w, centers the fan; when they overflow, starts from the left
 *  (rest = 0) so the extra cards curve off the right edge and rotate upright into center as the
 *  user scrolls horizontally. Exported for its test. */
export function fanOf(all: number, w: number, cw: number) {
  const narrow = w < 520;
  const pad = narrow ? 20 : 32;
  const n = Math.max(1, all - 1);
  const minPitch = cw * 0.86;
  const maxPitch = cw * 0.94;
  const pitch = all > 1 ? Math.min(maxPitch, Math.max(minPitch, (w - 2 * pad - cw) / n)) : 0;
  const span = pitch * (all - 1) + cw;
  const overflow = span + 2 * pad > w;
  const track = Math.max(w, span + 2 * pad);
  const x0 = overflow ? pad : (track - span) / 2;
  const radius = Math.max(narrow ? 1100 : 1800, narrow ? w * 2.8 : w * 2.4);
  const maxDeg = narrow ? 11 : 12;
  const slot = (i: number, scrollLeft = 0) => {
    const x = x0 + i * pitch;
    const vx = overflow ? scrollLeft + w / 2 : track / 2;
    const { r, y } = wheelArc(x + cw / 2, vx, radius, maxDeg);
    return { x, r, y };
  };
  return { track, rest: 0, pitch, radius, maxDeg, overflow, slot };
}

/** Persisted split ratio for the two-pane hand stage (desktop and phone stored separately so
 *  resizing on a phone never disturbs desktop layout, matching sidebar.tsx's WIDTH_KEY pattern). */
export const HAND_SPLIT_KEY = ["ir.handSplit", "ir.handSplit.phone"] as const;
const DEFAULT_HAND_SPLIT = 0.5;
const HAND_SPLIT_BOUNDS = { min: 0.15, max: 0.85 } as const;

function readHandSplit(phone: boolean): number {
  const raw = kept(HAND_SPLIT_KEY[phone ? 1 : 0]);
  const v = raw ? Number(raw) : NaN;
  return Number.isFinite(v) && v >= HAND_SPLIT_BOUNDS.min && v <= HAND_SPLIT_BOUNDS.max ? v : DEFAULT_HAND_SPLIT;
}

function saveHandSplit(phone: boolean, ratio: number) {
  keep(HAND_SPLIT_KEY[phone ? 1 : 0], ratio.toFixed(4));
}

/** Split-hand layout when a card is picked and decor cards push out on the right (kumo #1, #7,
 *  #38, #40, #55, #93, #144): two completely independent horizontal scroll regions sharing the
 *  EXACT same single continuous fanOf rainbow arc centered at viewport middle (w / 2), same radius
 *  and maxDeg as fanOf, same vertical height (liftY = 0, dropY = 0). Dragging the unified divider
 *  changes leftW/rightW within [minLeftW, maxLeftW] while the rainbow arc stays fixed at w / 2. */
export function stageOf(leftCount: number, rightCount: number, w: number, cw: number, _phone = false, ratio = DEFAULT_HAND_SPLIT) {
  const narrow = w < 520;
  const minLeftW = w > 0 ? Math.min(Math.floor(w * 0.44), Math.max(Math.round(cw * 0.95), narrow ? 104 : 180)) : 0;
  const maxLeftW = Math.max(minLeftW, w - minLeftW);
  const leftW = w > 0 ? Math.max(minLeftW, Math.min(maxLeftW, Math.round(w * ratio))) : 0;
  const rightW = Math.max(0, w - leftW);
  const leftPad = narrow ? 10 : 24;
  const rightPad = narrow ? 10 : 16;
  const leftPitch = Math.round(cw * (narrow ? 0.90 : 0.92));
  const rightPitch = leftPitch;
  const liftY = 0;
  const dropY = 0;
  const leftSpan = leftCount > 0 ? (leftCount - 1) * leftPitch + cw : 0;
  const leftOverflow = leftW > 0 && leftCount > 0 && leftSpan + 2 * leftPad > leftW;
  const leftTrack = Math.max(leftW, leftSpan + 2 * leftPad);
  const rightSpan = rightCount > 0 ? (rightCount - 1) * rightPitch + cw : 0;
  const rightOverflow = rightW > 0 && rightCount > 0 && rightSpan + 2 * rightPad > rightW;
  const rightTrack = Math.max(rightW, rightSpan + 2 * rightPad);
  // Exact same continuous arc geometry as fanOf: one unbroken rainbow arc centered at w / 2.
  const radius = Math.max(narrow ? 1100 : 1800, narrow ? w * 2.8 : w * 2.4);
  const maxDeg = narrow ? 11 : 12;
  const arcCenter = w / 2;

  const leftSlot = (i: number, leftScrollLeft = 0) => {
    const x = leftPad + i * leftPitch;
    const screenCx = x - leftScrollLeft + cw / 2;
    const { r, y } = wheelArc(screenCx, arcCenter, radius, maxDeg);
    return { x, y: liftY + y, r };
  };

  const rightSlot = (j: number, rightScrollLeft = 0) => {
    const x = rightPad + j * rightPitch;
    const screenCx = leftW + (x - rightScrollLeft) + cw / 2;
    const { r, y } = wheelArc(screenCx, arcCenter, radius, maxDeg);
    return { x, y: dropY + y, r };
  };

  return {
    leftW,
    rightW,
    minLeftW,
    maxLeftW,
    leftPad,
    rightPad,
    leftPitch,
    rightPitch,
    liftY,
    dropY,
    radius,
    maxDeg,
    leftSpan,
    rightSpan,
    leftTrack,
    rightTrack,
    leftOverflow,
    rightOverflow,
    leftSlot,
    rightSlot,
  };
}

/** The room over the composer (h), and what 30vh is (top: a phone's hand starts there), at a
 *  window w wide. */
export type Room = { h: number; top: number; w: number };

/** The room the hand is laid out in, as it is now (now), or, while a touch screen's keyboard may be
 *  up (keys), never less than it was (held) at the same width: the keyboard (Android's, which
 *  shrinks the page: index.html interactive-widget=resizes-content) and the composer it brings up
 *  move the hand as a whole, never resize it (kumo, 2026-12-09). Exported for its test. */
export function steadyRoom(held: Room | null, now: Room, keys: boolean): Room {
  return keys && held && held.w === now.w && now.h < held.h ? held : now;
}

// The room last had with no keyboard up: a hand drawn while one is (a new channel opened from the
// composer) laid out in it too.
let lastRoom: Room | null = null;

/** A field the keyboard is for is focused. */
const typing = () => {
  const el = document.activeElement as HTMLElement | null;
  return !!el && (el.isContentEditable || el.tagName === "TEXTAREA" || (el.tagName === "INPUT" && !["button", "checkbox", "radio", "range", "submit"].includes((el as HTMLInputElement).type)));
};

/** The room under el (an element over the composer, 30vh tall its first child) as the hand is laid
 *  out in it (steadyRoom): its keyboard may be up on a touch screen (not fine) while a field is
 *  focused, and for a second after, till the room is back. On iOS the page is not shrunk (the
 *  keyboard covers it, the page panned up): the room is as it was anyway. */
function useSteadyRoom(el: RefObject<HTMLDivElement | null>, there: boolean): Room | null {
  const [room, setRoom] = useState<Room | null>(null);
  useLayoutEffect(() => {
    const box = el.current;
    if (!box) return;
    let held = lastRoom;
    let grace = 0;
    let timer = 0;
    const read = () => {
      const now = { h: box.clientHeight, top: (box.firstElementChild as HTMLElement | null)?.offsetHeight ?? 0, w: innerWidth };
      const keys = !fine() && (typing() || performance.now() < grace);
      held = steadyRoom(held, now, keys);
      // As it is, no field focused: the keyboard down.
      if (held === now && !typing()) (grace = 0), (lastRoom = now);
      setRoom((r) => (r && r.h === held!.h && r.top === held!.top && r.w === held!.w ? r : held));
    };
    // Focus gone, the keyboard goes down after it: held till the room is back, or a second on.
    const out = () => {
      grace = performance.now() + 1000;
      clearTimeout(timer);
      timer = window.setTimeout(read, 1050);
    };
    const ro = new ResizeObserver(read);
    ro.observe(box);
    document.addEventListener("focusin", read);
    document.addEventListener("focusout", out);
    read();
    return () => {
      ro.disconnect();
      document.removeEventListener("focusin", read);
      document.removeEventListener("focusout", out);
      clearTimeout(timer);
    };
  }, [there]);
  return room;
}

/** Resting composer clearance (one line + dock bottom inset): expanding the composer with
 *  multiline drafts, attachments, or quotes never shifts or resizes the empty-channel hand. */
const HAND_BOTTOM = "calc(var(--phone-dock-bottom) + var(--phone-dock-h))";

/** The most names shown in hand at once (another draw: HandNameBar's 换一批), and of them the most
 *  generic cards. */
const NAMES = 24;
const GENERICS = 8;
/** How many random decor cards push out on the right side of the split hand (desktop / phone). */
const DECORS_DESKTOP = 6;
const DECORS_PHONE = 4;
/** The naming/decor panel's tab of cards in no folder (未分组). */
const UNGROUPED = "\0";

type DecorStageState = {
  /** Seed for random decor card sampling (incremented on open and 换一批). */
  seed: number;
  /** "" = random draw; folder path = browse folder; UNGROUPED = decors in no folder. */
  tab: string;
};

type NamingState = {
  cardKey: string;
  targetIdx: number;
  node?: string;
  /** The draw shown under 随机 (handNameCandidates' seed, the generic cards' order). */
  seed: number;
  /** The tab: "" 随机; a folder's path; UNGROUPED. */
  tab: string;
  prefixSlots: { x: number; y: number; r: number }[];
  anchorScrollLeft: number;
};

/** A card the naming panel shows in hand: a generic role card, or a name of the pool. */
type NameItem = { key: string; generic?: Role; entry?: NamePoolEntry };

/** Overlay a decor card's appearance (agentName, color, avatar) onto picked card p without ever
 *  touching its role, agent, model, effort, preset or start key (kumo #1, #5, #11). Passing
 *  d = undefined removes the decor and restores the role's default appearance or a fresh draw. */
export function applyDecor(
  c: Card,
  p: Card,
  d: Role | undefined,
  fallback: { nick?: string; color?: Color } = {},
  fresh?: () => string | undefined,
): Card {
  const { decor: _oldDecor, avatar: _oldAvatar, ...rest } = p.body;
  const prevReserved = [p.decor?.agentName, p.generic?.agentName, c.role?.agentName]
    .map((n) => n?.trim().toLowerCase())
    .filter(Boolean);
  const keptNick = rest.nick && !prevReserved.includes(rest.nick.toLowerCase()) ? rest.nick : undefined;
  if (d) {
    const nick = d.agentName?.trim() || keptNick || fresh?.() || fallback.nick;
    const color = d.color || c.role?.color || rest.color || fallback.color;
    return {
      ...p,
      decor: d,
      name: d.agentName?.trim() || c.name,
      body: {
        ...rest,
        decor: d.id,
        ...(nick ? { nick } : {}),
        ...(color ? { color } : {}),
      },
    };
  }
  const nick = c.role?.agentName?.trim() || fallback.nick || fresh?.() || keptNick;
  const color = c.role?.color || fallback.color || rest.color;
  return {
    ...p,
    decor: undefined,
    name: c.name,
    body: {
      ...rest,
      ...(nick ? { nick } : {}),
      ...(color ? { color } : {}),
    },
  };
}

/** p, picked of the hand's card c, with generic card g put on (or decor card when g.kind === "decor"),
 *  preserving any model override chosen on p (kumo #11 / 58d69d60). */
export function wear(c: Card, p: Card, g: Role | undefined, id: { nick?: string; color?: Color }, fresh?: () => string | undefined): Card {
  if (g && isDecor(g)) {
    return applyDecor(c, p, g, id, fresh);
  }
  const { role: _, decor: _d, ...rest } = p.body;
  let body: NewMember = rest;
  if (c.role) {
    const { agent: _a, preset: _p, attach: _k, ...own } = rest;
    const r = c.role;
    body = g
      ? { ...(r.model ? { model: r.model } : {}), ...own, agent: r.agent, ...(r.preset ? { preset: r.preset } : {}), ...(r.attach ? { attach: r.attach } : {}) }
      : { ...own, ...(c.node ? { agent: r.agent } : {}), role: r.id };
  }
  if (g) body.role = g.id;
  const reserved = [p.decor?.agentName, p.generic?.agentName, c.role?.agentName].map((n) => n?.trim().toLowerCase()).filter(Boolean);
  const kept = body.nick && !reserved.includes(body.nick.toLowerCase()) ? body.nick : fresh?.();
  const nick = g ? g.agentName?.trim() || kept : (id.nick ?? body.nick);
  const color = (g ? g.color : id.color) || body.color;
  return {
    ...p,
    decor: undefined,
    generic: g,
    name: g?.agentName?.trim() || c.name,
    body: { ...body, ...(nick ? { nick } : {}), ...(color ? { color } : {}) },
  };
}

type ExitingCard = {
  key: string;
  card: Card;
  hue: number;
  transform: string;
  zIndex: number;
};

/** The hand, anchored over the resting composer height, while show; it fades as it goes. */
export function Hand({ channel, show: blank }: { channel: string; show: boolean }) {
  const lang = useLang();
  const qc = useQueryClient();
  const phone = useMedia(PHONE);
  const far = isFar(channel);
  const me = useMe().data;
  const canReadPool = canUseAll(me);
  const where: At = far ? { channel } : HERE;
  const [drill, setDrill] = useState<HandDrill>({ level: "recommended" });
  const [drillPreset, setDrillPreset] = useState("");
  const [drillAttach, setDrillAttach] = useState("");
  const [naming, setNaming] = useState<NamingState | null>(null);
  const [decorView, setDecorView] = useState<DecorStageState>(() => ({ seed: Math.floor(Math.random() * 1e6), tab: "" }));
  const [fading, setFading] = useState<ExitingCard[]>([]);
  const exitTimer = useRef(0);
  const { cards, roles, servers, kindName, activeServer, drillChoices, loading } = useHandData(phone, channel, where, drill, drillPreset, drillAttach);
  const { roles: localRoles } = useRoleCatalog(undefined);
  // All local decor cards (universal across local and linked-node channels/servers).
  const decorCards = useMemo(() => {
    const src = far ? [...localRoles, ...roles] : roles;
    const seen = new Set<string>();
    return src.filter((r) => isDecor(r) && !seen.has(r.id) && (seen.add(r.id), true));
  }, [far, localRoles, roles]);
  // If a previously selected server goes offline/disappears, gracefully return to recommended.
  if (drill.level !== "recommended" && !activeServer) {
    setDrill({ level: "recommended" });
  }
  const drillKey = drill.level === "recommended" ? "rec" : drill.level === "server" ? `srv:${drill.node}` : `agt:${drill.node}:${drill.agent}`;
  const exitNaming = useCallback(() => setNaming(null), []);
  const enterServer = (node: string) => {
    setNaming(null);
    setDrillPreset("");
    setDrillAttach("");
    setDrill({ level: "server", node });
  };
  const enterAgent = (node: string, agent: Agent) => {
    setNaming(null);
    setDrillPreset("");
    setDrillAttach("");
    setDrill({ level: "agent", node, agent });
  };
  const backToRecommended = () => {
    setNaming(null);
    setDrillPreset("");
    setDrillAttach("");
    setDrill({ level: "recommended" });
  };
  const picked = usePicks(channel);
  const focusedKey = useFocusPick(channel);
  const dealtHere = useDealt(channel);
  // None in a channel made at another Iridium's folder (addingAt): its agents are that node's,
  // added through the + on its tab, not this one's roles (2026-12-08).
  const [readyFor, setReadyFor] = useState("");
  if (blank && !loading && readyFor !== channel) setReadyFor(channel);
  const show = blank && (!loading || readyFor === channel) && !dealtHere && !addingAt(channel);
  const [there, setThere] = useState(show);
  if (show && !there) setThere(true);

  // The names held: the channel's own node's pool, and each far node's with a card in the hand or
  // drilled into or being named, read as the hand shows (a card's 已占用 right at its first draw).
  const basePoolNode = far ? farNode(channel) : undefined;
  const localPool = useQuery({ ...namePoolQ(basePoolNode), enabled: there && (far || canReadPool), placeholderData: keepPreviousData }).data;
  const activeFarPoolNode = naming?.node || (drill.level !== "recommended" && drill.node ? drill.node : undefined);
  const farPoolNodes = [...new Set([activeFarPoolNode, ...cards.map((c) => c.node?.id)])].filter((n): n is string => !!n && n !== basePoolNode);
  const farPools = useQueries({ queries: farPoolNodes.map((n) => ({ ...namePoolQ(n), enabled: there && canReadPool, placeholderData: keepPreviousData })) });
  const ownPoolFor = (node?: string): NamePool | undefined => (!node || node === basePoolNode ? localPool : (farPools[farPoolNodes.indexOf(node)]?.data as NamePool | undefined));
  // One-way Links (inbound-only peers like codex-a) have no outbound linkc route for GET /utils/names?node=…,
  // and remote pools may still be loading: fall back to the channel node's own pool when drawing/choosing names
  // so picked cards never fall through to an empty nick (kumo #216).
  const poolFor = (node?: string): NamePool | undefined => ownPoolFor(node) ?? localPool;

  // If the card being named was unpicked or vanished, leave naming cleanly.
  const sourceCardOf = useCallback((key: string) => cards.find((c) => c.key === key) ?? picked.find((p) => p.key === key), [cards, picked]);
  const namingTarget = naming ? sourceCardOf(naming.cardKey) : undefined;
  const namingPicked = naming ? picked.find((p) => p.key === naming.cardKey) : undefined;
  if (naming && (!namingTarget || !namingPicked)) {
    setNaming(null);
  }
  const stageTarget = picked.find((p) => p.key === focusedKey) ?? picked[picked.length - 1];
  const stageTargetSrc = stageTarget ? sourceCardOf(stageTarget.key) : undefined;
  // Pure derived split-stage state: whenever any card is picked (across recommended, server, or
  // detailed agent model views) and decor cards exist, the right decor pane is always shown (kumo #117).
  const inStage = !naming && picked.length > 0 && decorCards.length > 0;

  useEffect(() => {
    if (!naming) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        setNaming(null);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [naming]);

  useEffect(() => () => clearTimeout(exitTimer.current), []);

  // Each card its face's colour, a mark's its agent's (BRAND), only nudged apart from one alike.
  const hueSources = useMemo<[string, string | undefined, number | undefined][]>(() => {
    const map = new Map<string, [string, string | undefined, number | undefined]>();
    for (const c of cards) map.set(c.key, [c.key, c.avatar, BRAND[c.agent]]);
    for (const p of picked) {
      if (!map.has(p.key)) map.set(p.key, [p.key, p.decor?.avatar || p.avatar, BRAND[p.agent]]);
    }
    return [...map.values()];
  }, [cards, picked]);
  const hues = useHueNumbers(hueSources, CARD_GAP);
  // The card last pointed at or pressed: the + card's foot is it, small, to edit; while any is
  // picked, the one picked last, whatever is pointed at (kumo, 2026-12-07).
  const [pointed, setNear] = useState<Card | null>(null);
  const pickedLocal = picked.filter((c) => !c.node);
  const near = pickedLocal.length ? pickedLocal[pickedLocal.length - 1]! : pointed && !pointed.node ? pointed : null;
  // The fan's room: the pane's width, read as it changes (the cards closer as it narrows).
  const box = useRef<HTMLDivElement>(null);
  const [w, setW] = useState(0);
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setW(el.clientWidth));
    ro.observe(el);
    setW(el.clientWidth);
    return () => ro.disconnect();
  }, [there]);
  // The room it is laid out in, steady as a keyboard comes up (useSteadyRoom): the hand as tall as
  // the room had, its foot on the composer, so the keyboard and the composer push it up whole.
  const roomRef = useRef<HTMLDivElement>(null);
  const room = useSteadyRoom(roomRef, there);
  // Compact cards on phone (112x152) so at least 2 fit comfortably on a dragged split; desktop unchanged (164x212).
  const cw = phone ? 112 : 164;
  const ch = phone ? 152 : 212;
  // User-dragged split divider ratio, remembered per viewport class (kumo #144).
  const [splitRatio, setSplitRatio] = useState(() => readHandSplit(phone));
  const prevPhoneSplitRef = useRef(phone);
  useEffect(() => {
    if (prevPhoneSplitRef.current === phone) return;
    prevPhoneSplitRef.current = phone;
    setSplitRatio(readHandSplit(phone));
  }, [phone]);
  const onSplitResize = useCallback(
    (ratio: number, done: boolean) => {
      const clamped = Math.max(HAND_SPLIT_BOUNDS.min, Math.min(HAND_SPLIT_BOUNDS.max, ratio));
      setSplitRatio(clamped);
      if (done) saveHandSplit(phone, clamped);
    },
    [phone],
  );
  const n = cards.length;
  const showMore = drill.level !== "agent" && !naming;
  const totalSlots = showMore ? n + 1 : n;
  const fan = useMemo(() => fanOf(totalSlots, w, cw), [totalSlots, w, cw]);

  // Stable deck ordering (kumo #95): only picking an unpicked card inserts it cleanly after the
  // last currently-picked card (strict 1 -> 2 -> 3 order). Focusing another picked card or unpicking
  // any card NEVER swaps or shifts card order.
  const [deckOrder, setDeckOrder] = useState<{ drill: string; keys: string[] }>({ drill: drillKey, keys: [] });
  const displayFanCards = useMemo(() => {
    const byKey = new Map(cards.map((c) => [c.key, c]));
    const baseKeys = deckOrder.drill === drillKey ? deckOrder.keys : [];
    const out: Card[] = [];
    const seen = new Set<string>();
    for (const k of baseKeys) {
      const c = byKey.get(k);
      if (c && !seen.has(k)) {
        out.push(c);
        seen.add(k);
      }
    }
    for (const c of cards) {
      if (!seen.has(c.key)) {
        out.push(c);
        seen.add(c.key);
      }
    }
    return out;
  }, [cards, deckOrder, drillKey]);

  /** Insert a newly-picked card after the last currently-picked card (1 -> 2 -> 3), returning its
   *  target index so model-pick expansion anchors accurately. Never moves earlier picked cards. */
  const promotePickedCard = useCallback(
    (key: string): number => {
      const pickedNow = new Set(picked.map((p) => p.key));
      const curKeys = displayFanCards.map((c) => c.key);
      const curIdx = curKeys.indexOf(key);
      if (curIdx < 0) return 0;
      let lastPickedIdx = -1;
      for (let i = 0; i < curKeys.length; i++) {
        if (pickedNow.has(curKeys[i]!)) lastPickedIdx = i;
      }
      const insertAt = lastPickedIdx + 1;
      if (curIdx <= insertAt) {
        setDeckOrder({ drill: drillKey, keys: curKeys });
        return curIdx;
      }
      const next = curKeys.filter((k) => k !== key);
      next.splice(insertAt, 0, key);
      setDeckOrder({ drill: drillKey, keys: next });
      return insertAt;
    },
    [picked, displayFanCards, drillKey],
  );

  // Decor stage left cards: keep exact stable deck order, prepending any picked cards from other
  // drill levels so switching server/agent on the left never loses sight of picked cards.
  const stageLeftCards = useMemo(() => {
    if (!inStage) return [] as Card[];
    const inDeck = new Set(displayFanCards.map((c) => c.key));
    const extraPicked = picked.filter((p) => !inDeck.has(p.key)).map((p) => sourceCardOf(p.key) ?? p);
    return [...extraPicked, ...displayFanCards];
  }, [inStage, picked, displayFanCards, sourceCardOf]);
  const stageLeftCount = stageLeftCards.length + (showMore ? 1 : 0);
  const stageTargetPool = stageTarget ? poolFor(stageTarget.node?.id ?? basePoolNode) : localPool;
  const stageOtherTaken = useMemo(() => {
    const s = new Set<string>();
    if (!stageTarget) return s;
    for (const p of picked) {
      if (p.key !== stageTarget.key && p.body.nick) s.add(p.body.nick.trim().toLowerCase());
    }
    return s;
  }, [picked, stageTarget]);
  const decorHeld = useCallback((d: Role) => genericHeld(d, stageTargetPool, stageOtherTaken), [stageTargetPool, stageOtherTaken]);
  const stageDecorDraw = useMemo(() => {
    if (!inStage) return { items: [] as Role[], more: false };
    if (decorView.tab) {
      const ds = decorView.tab === UNGROUPED ? cardsIn(decorCards, "") : decorCards.filter((d) => within(folderOf(d), decorView.tab));
      return { items: ds, more: false };
    }
    return drawDecorCards(decorCards, decorHeld, stageTarget?.decor?.id, phone ? DECORS_PHONE : DECORS_DESKTOP, decorView.seed);
  }, [inStage, decorView, decorCards, decorHeld, stageTarget?.decor?.id, phone]);
  const stageDecors = stageDecorDraw.items;
  const stage = useMemo(
    () => (inStage ? stageOf(stageLeftCount, stageDecors.length, w, cw, phone, splitRatio) : null),
    [inStage, stageLeftCount, stageDecors.length, w, cw, phone, splitRatio],
  );

  // Naming: the free names (its own first, then the ones added, then a draw of the built-in ones).
  const namingPool = naming ? poolFor(naming.node) : undefined;
  const otherTakenNames = useMemo(() => {
    const s = new Set<string>();
    if (!naming) return s;
    for (const p of picked) {
      if (p.key !== naming.cardKey && p.body.nick) s.add(p.body.nick.trim().toLowerCase());
    }
    return s;
  }, [naming, picked]);
  // The card's own reserved name: its role's (a generic card's is said by its own card).
  const namingOwn = namingTarget?.role?.agentName;
  const namingNick = namingPicked?.body.nick;
  // Decor cards + generic role cards available in the naming panel.
  const genericsOf = (c: Card) => {
    const nodeRoles = c.node ? (servers.find((x) => x.id === c.node!.id)?.roles ?? []) : roles;
    const nodeExtras = nodeRoles.filter((r) => isDecor(r) || !r.agent);
    if (!c.node) return nodeExtras;
    const seen = new Set(nodeExtras.map((r) => r.id));
    return [...nodeExtras, ...decorCards.filter((d) => !seen.has(d.id))];
  };
  const namingGenerics = useMemo(() => (namingTarget ? genericsOf(namingTarget) : []), [namingTarget, servers, roles, decorCards]);
  const namingHeld = useCallback((g: Role) => genericHeld(g, namingPool, otherTakenNames), [namingPool, otherTakenNames]);
  // What the panel shows in hand: under 随机 a draw of the decor/generic cards with a reserved name (the
  // one on first; one held 已占用) and of the free names; under a folder (or 未分组), its cards.
  const naming_ = useMemo(() => {
    if (!naming) return { items: [] as NameItem[], more: false };
    if (naming.tab) {
      const gs = naming.tab === UNGROUPED ? cardsIn(namingGenerics, "") : namingGenerics.filter((g) => within(folderOf(g), naming.tab));
      return { items: gs.map((g): NameItem => ({ key: `gen:${g.id}`, generic: g })), more: false };
    }
    const on = namingPicked?.decor ?? namingPicked?.generic;
    const named = namingGenerics.filter(hasIdentity);
    const rest = named.filter((g) => g.id !== on?.id);
    const gs = [...(on ? [on] : []), ...seeded(rest, (g) => g.id, naming.seed)].slice(0, GENERICS);
    const room = NAMES - gs.length;
    const names = handNameCandidates(namingPool, namingOwn, otherTakenNames, on ? undefined : namingNick, room, naming.seed);
    return {
      items: [...gs.map((g): NameItem => ({ key: `gen:${g.id}`, generic: g })), ...names.map((e): NameItem => ({ key: `name:${e.name}`, entry: e }))],
      more: named.length > GENERICS || moreNames(namingPool, namingOwn, otherTakenNames, room),
    };
  }, [naming, namingGenerics, namingPicked, namingPool, namingOwn, otherTakenNames, namingNick]);
  const namingItems = naming_.items;
  const expand = naming;
  const expandCount = naming ? namingItems.length : 0;
  const prefixCards = useMemo(() => {
    if (!expand) return inStage ? stageLeftCards : displayFanCards;
    const list = picked.length > 0 && decorCards.length > 0 ? stageLeftCards : displayFanCards;
    const found = list.findIndex((c) => c.key === expand.cardKey);
    if (found >= 0) return list.slice(0, found + 1);
    const idx = picked.findIndex((p) => p.key === expand.cardKey);
    if (idx >= 0) return picked.slice(0, idx + 1).map((p) => sourceCardOf(p.key) ?? p);
    return displayFanCards.slice(0, Math.min(displayFanCards.length, expand.targetIdx + 1));
  }, [expand, inStage, stageLeftCards, displayFanCards, picked, decorCards.length, sourceCardOf]);

  // Track width expands behind the anchored card during naming or model-pick mode without shifting its x.
  const expandLayout = useMemo(() => {
    if (!expand) return null;
    const lastPrefix = expand.prefixSlots[expand.prefixSlots.length - 1] ?? { x: 24, y: 0, r: 0 };
    const pitch = fan.pitch || Math.round(cw * 0.9);
    const gap = phone ? 12 : 16;
    const startX = lastPrefix.x + pitch + gap;
    const pad = w < 520 ? 20 : 32;
    const endX = expandCount > 0 ? startX + (expandCount - 1) * pitch + cw + pad : lastPrefix.x + cw + pad;
    const track = Math.max(w, fan.track, endX);
    return { pitch, startX, track, overflow: track > w };
  }, [expand, expandCount, fan.pitch, fan.track, cw, w, phone]);

  const leftActiveTrack = expandLayout ? expandLayout.track : stage ? stage.leftTrack : fan.track;
  const leftActiveOverflow = expandLayout ? expandLayout.overflow : stage ? stage.leftOverflow : fan.overflow;

  const strip = useRef<HTMLDivElement>(null);
  const rightStrip = useRef<HTMLDivElement>(null);
  // Separate key-indexed slot maps for the left/full strip and the independent right decor strip so
  // scrolling or gliding one pane never cancels or touches transitions in the other pane.
  const slots = useRef(new Map<string, HTMLDivElement>());
  const setSlotRef = useCallback((key: string, el: HTMLDivElement | null) => {
    if (el) slots.current.set(key, el);
    else slots.current.delete(key);
  }, []);
  const rightSlots = useRef(new Map<string, HTMLDivElement>());
  const setRightSlotRef = useCallback((key: string, el: HTMLDivElement | null) => {
    if (el) rightSlots.current.set(key, el);
    else rightSlots.current.delete(key);
  }, []);
  const wheelRaf = useRef(0);
  const rightWheelRaf = useRef(0);
  const leftAnimRaf = useRef(0);
  const leftAnimRaf2 = useRef(0);
  const rightAnimRaf = useRef(0);
  const rightAnimRaf2 = useRef(0);
  const leftGlideTimer = useRef(0);
  const rightGlideTimer = useRef(0);
  const leftAnimatingRef = useRef(false);
  const rightAnimatingRef = useRef(false);
  const ignoreLeftScrollRef = useRef(false);
  const ignoreRightScrollRef = useRef(false);
  const scrollingUntil = useRef(0);
  const prevKeysRef = useRef("");
  const prevWRef = useRef(0);
  const prevLeftWRef = useRef(0);
  const prevDrillRef = useRef(drillKey);
  const prevExpandKeyRef = useRef<string | null>(null);
  const prevModeRef = useRef<"fan" | "stage" | "expand">("fan");
  const prevStageSigRef = useRef("");
  // Pure-math viewport-relative coordinates of left/full slots before a transition (zero DOM reads).
  const prevPosRef = useRef(new Map<string, { x: number; y: number; r: number }>());

  const leftOrderedKeys = useMemo(() => {
    if (naming) {
      return [...prefixCards.map((c) => c.key), ...namingItems.map((e) => e.key)];
    }
    if (inStage) {
      return showMore ? [...stageLeftCards.map((c) => c.key), "__more__"] : stageLeftCards.map((c) => c.key);
    }
    return showMore ? [...displayFanCards.map((c) => c.key), "__more__"] : displayFanCards.map((c) => c.key);
  }, [naming, inStage, prefixCards, namingItems, stageLeftCards, displayFanCards, showMore]);
  const leftKeysStr = leftOrderedKeys.join("\0");

  const clearLeftGlide = useCallback(() => {
    if (leftAnimRaf.current) {
      cancelAnimationFrame(leftAnimRaf.current);
      leftAnimRaf.current = 0;
    }
    if (leftAnimRaf2.current) {
      cancelAnimationFrame(leftAnimRaf2.current);
      leftAnimRaf2.current = 0;
    }
    if (leftGlideTimer.current) {
      clearTimeout(leftGlideTimer.current);
      leftGlideTimer.current = 0;
    }
    leftAnimatingRef.current = false;
    ignoreLeftScrollRef.current = false;
    for (const node of slots.current.values()) {
      if (node.style.transition) node.style.transition = "";
      if (node.style.opacity) node.style.opacity = "";
    }
  }, []);

  const clearRightGlide = useCallback(() => {
    if (rightAnimRaf.current) {
      cancelAnimationFrame(rightAnimRaf.current);
      rightAnimRaf.current = 0;
    }
    if (rightAnimRaf2.current) {
      cancelAnimationFrame(rightAnimRaf2.current);
      rightAnimRaf2.current = 0;
    }
    if (rightGlideTimer.current) {
      clearTimeout(rightGlideTimer.current);
      rightGlideTimer.current = 0;
    }
    rightAnimatingRef.current = false;
    ignoreRightScrollRef.current = false;
    for (const node of rightSlots.current.values()) {
      if (node.style.transition) node.style.transition = "";
      if (node.style.opacity) node.style.opacity = "";
    }
  }, []);

  const setLeftScrollProgrammatic = useCallback((left: number) => {
    const el = strip.current;
    if (!el || el.scrollLeft === left) return;
    ignoreLeftScrollRef.current = true;
    el.scrollLeft = left;
  }, []);

  const setRightScrollProgrammatic = useCallback((left: number) => {
    const el = rightStrip.current;
    if (!el || el.scrollLeft === left) return;
    ignoreRightScrollRef.current = true;
    el.scrollLeft = left;
  }, []);

  /** Record current left/full slots' viewport-relative coordinates (pure math, zero layout reads). */
  const snapshotLeftPositions = useCallback(
    (sl: number) => {
      const map = prevPosRef.current;
      map.clear();
      if (inStage && stage) {
        for (let i = 0; i < leftOrderedKeys.length; i++) {
          const p = stage.leftSlot(i, sl);
          map.set(leftOrderedKeys[i]!, { x: p.x - sl, y: p.y, r: p.r });
        }
        return;
      }
      if (!expand) {
        for (let i = 0; i < leftOrderedKeys.length; i++) {
          const p = fan.slot(i, sl);
          map.set(leftOrderedKeys[i]!, { x: p.x - sl, y: p.y, r: p.r });
        }
      }
    },
    [inStage, stage, expand, leftOrderedKeys, fan],
  );

  // Apply left/full pane GPU transforms directly to slot elements so re-renders never fight scroll.
  const syncLeftWheel = useCallback(
    (animateMoved = false) => {
      const el = strip.current;
      if (!el || !w) return;
      const sl = el.scrollLeft;
      if (animateMoved) {
        clearLeftGlide();
      }
      let animated = false;
      if (expand && expandLayout) {
        const vx = expandLayout.overflow ? sl + w / 2 : expandLayout.track / 2;
        for (let i = 0; i < prefixCards.length; i++) {
          const key = prefixCards[i]!.key;
          const node = slots.current.get(key);
          if (!node) continue;
          const p = expand.prefixSlots[i] ?? fan.slot(i, sl);
          node.style.transform = `translate3d(${p.x.toFixed(1)}px, ${p.y.toFixed(1)}px, 0) rotate(${p.r.toFixed(2)}deg)`;
        }
        const tailKeys = namingItems.map((e) => e.key);
        for (let j = 0; j < tailKeys.length; j++) {
          const key = tailKeys[j]!;
          const node = slots.current.get(key);
          if (!node) continue;
          const x = expandLayout.startX + j * expandLayout.pitch;
          const { r, y } = wheelArc(x + cw / 2, vx, fan.radius, fan.maxDeg);
          node.style.transform = `translate3d(${x.toFixed(1)}px, ${y.toFixed(1)}px, 0) rotate(${r.toFixed(2)}deg)`;
        }
        return;
      }
      if (inStage && stage) {
        for (let i = 0; i < leftOrderedKeys.length; i++) {
          const key = leftOrderedKeys[i]!;
          const node = slots.current.get(key);
          if (!node) continue;
          const p = stage.leftSlot(i, sl);
          const nextTransform = `translate3d(${p.x.toFixed(1)}px, ${p.y.toFixed(1)}px, 0) rotate(${p.r.toFixed(2)}deg)`;
          if (animateMoved && node.style.transform && node.style.transform !== nextTransform) {
            node.style.transition = "transform 300ms cubic-bezier(0.22, 1, 0.36, 1)";
            animated = true;
          }
          node.style.transform = nextTransform;
        }
        snapshotLeftPositions(sl);
        if (animated) {
          leftGlideTimer.current = window.setTimeout(clearLeftGlide, 340);
        }
        return;
      }
      for (let i = 0; i < leftOrderedKeys.length; i++) {
        const key = leftOrderedKeys[i]!;
        const node = slots.current.get(key);
        if (!node) continue;
        const p = fan.slot(i, sl);
        const nextTransform = `translate3d(${p.x.toFixed(1)}px, ${p.y.toFixed(1)}px, 0) rotate(${p.r.toFixed(2)}deg)`;
        if (animateMoved && node.style.transform && node.style.transform !== nextTransform) {
          node.style.transition = "transform var(--dur-3) var(--ease-spring)";
          animated = true;
        }
        node.style.transform = nextTransform;
      }
      snapshotLeftPositions(sl);
      if (animated) {
        leftGlideTimer.current = window.setTimeout(clearLeftGlide, 260);
      }
    },
    [fan, w, expand, expandLayout, prefixCards, namingItems, inStage, stage, leftOrderedKeys, cw, clearLeftGlide, snapshotLeftPositions],
  );

  // Apply independent right decor pane GPU transforms directly from rightStrip.scrollLeft.
  const syncRightWheel = useCallback(() => {
    const el = rightStrip.current;
    if (!el || !inStage || !stage) return;
    const rsl = el.scrollLeft;
    for (let j = 0; j < stageDecors.length; j++) {
      const key = `decor:${stageDecors[j]!.id}`;
      const node = rightSlots.current.get(key);
      if (!node) continue;
      const p = stage.rightSlot(j, rsl);
      node.style.transform = `translate3d(${p.x.toFixed(1)}px, ${p.y.toFixed(1)}px, 0) rotate(${p.r.toFixed(2)}deg)`;
    }
  }, [inStage, stage, stageDecors]);

  const onStripScroll = useCallback(() => {
    if (ignoreLeftScrollRef.current) {
      ignoreLeftScrollRef.current = false;
      return;
    }
    clearLeftGlide();
    scrollingUntil.current = performance.now() + 140;
    if (wheelRaf.current) return;
    wheelRaf.current = requestAnimationFrame(() => {
      wheelRaf.current = 0;
      syncLeftWheel(false);
    });
  }, [syncLeftWheel, clearLeftGlide]);

  const onRightStripScroll = useCallback(() => {
    if (ignoreRightScrollRef.current) {
      ignoreRightScrollRef.current = false;
      return;
    }
    clearRightGlide();
    if (rightWheelRaf.current) return;
    rightWheelRaf.current = requestAnimationFrame(() => {
      rightWheelRaf.current = 0;
      syncRightWheel();
    });
  }, [syncRightWheel, clearRightGlide]);

  useEffect(
    () => () => {
      if (wheelRaf.current) cancelAnimationFrame(wheelRaf.current);
      if (rightWheelRaf.current) cancelAnimationFrame(rightWheelRaf.current);
      clearLeftGlide();
      clearRightGlide();
    },
    [clearLeftGlide, clearRightGlide],
  );

  // Both panes accept BOTH horizontal (trackpad two-finger swipe / tilt wheel) and vertical
  // (mouse wheel / vertical trackpad) scroll independently (kumo #40, #57).
  useHorizontalWheel(strip, there, onStripScroll);
  useHorizontalWheel(rightStrip, inStage, onRightStripScroll);

  // Reset left scroll position ONLY on initial mount, viewport width change, or explicit drill-down
  // transition — never on hover/pick re-renders or behind-card pixel-locked entries.
  useLayoutEffect(() => {
    const el = strip.current;
    if (!el || !w || expand) return;
    el.scrollTo({ left: inStage ? 0 : fan.rest, behavior: "instant" });
  }, [fan.rest, w, there, drillKey]);

  // Keep wheel angles aligned synchronously after layout/card-list/drill/expand/stage updates,
  // driving pure-GPU FLIP glides on the left pane and staggered decor push-outs on the right pane
  // with zero DOM layout reads and full scroll isolation between both halves.
  const expandId = naming ? `n:${naming.cardKey}` : null;
  const curMode: "fan" | "stage" | "expand" = expand ? "expand" : inStage ? "stage" : "fan";
  const stageSig = inStage ? `${decorView.seed}:${decorView.tab}` : "";
  useLayoutEffect(() => {
    const el = strip.current;
    const rightEl = rightStrip.current;
    const prevMode = prevModeRef.current;
    const enteringExpand = expand && prevExpandKeyRef.current !== expandId;
    if (enteringExpand && el) {
      el.scrollLeft = expand.anchorScrollLeft;
    }
    const reduced = typeof window !== "undefined" && !!window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
    const enteringStage = curMode === "stage" && prevMode !== "stage";
    const leavingStage = curMode === "fan" && prevMode === "stage";
    const stayingStage = curMode === "stage" && prevMode === "stage";
    const shufflingStage = stayingStage && prevStageSigRef.current !== "" && prevStageSigRef.current !== stageSig;

    const leftKeysChanged = prevKeysRef.current !== "" && prevKeysRef.current !== leftKeysStr;
    const widthChanged = prevWRef.current !== 0 && prevWRef.current !== w;
    const curLeftW = stage?.leftW ?? 0;
    const splitResized = prevLeftWRef.current !== 0 && curLeftW !== 0 && prevLeftWRef.current !== curLeftW;
    const sameDrill = prevDrillRef.current === drillKey;
    const shouldGlideFan = leftKeysChanged && sameDrill && curMode === "fan" && prevMode === "fan" && performance.now() >= scrollingUntil.current;

    prevKeysRef.current = leftKeysStr;
    prevWRef.current = w;
    prevLeftWRef.current = curLeftW;
    prevDrillRef.current = drillKey;
    prevExpandKeyRef.current = expandId;
    prevModeRef.current = curMode;
    prevStageSigRef.current = stageSig;

    if (!el || !w) return;

    // 1. Entering split stage: double-rAF GPU FLIP glides left cards smoothly along the exact same
    //    original fan arc while right decor cards cascade out along the right half of that arc.
    if (enteringStage && stage) {
      clearLeftGlide();
      clearRightGlide();
      setLeftScrollProgrammatic(0);
      setRightScrollProgrammatic(0);
      if (reduced) {
        syncLeftWheel(false);
        syncRightWheel();
        return;
      }
      leftAnimatingRef.current = true;
      rightAnimatingRef.current = true;
      const prevMap = prevPosRef.current;
      for (let i = 0; i < leftOrderedKeys.length; i++) {
        const key = leftOrderedKeys[i]!;
        const node = slots.current.get(key);
        if (!node) continue;
        const from = prevMap.get(key) ?? stage.leftSlot(i, 0);
        node.style.transition = "none";
        node.style.transform = `translate3d(${from.x.toFixed(1)}px, ${from.y.toFixed(1)}px, 0) rotate(${from.r.toFixed(2)}deg)`;
      }
      for (let j = 0; j < stageDecors.length; j++) {
        const key = `decor:${stageDecors[j]!.id}`;
        const node = rightSlots.current.get(key);
        if (!node) continue;
        const to = stage.rightSlot(j, 0);
        node.style.transition = "none";
        node.style.opacity = "0";
        node.style.transform = `translate3d(${(to.x - 36).toFixed(1)}px, ${(to.y + 6).toFixed(1)}px, 0) rotate(${(to.r - 3).toFixed(2)}deg) scale(0.95)`;
      }
      leftAnimRaf.current = requestAnimationFrame(() => {
        leftAnimRaf.current = 0;
        leftAnimRaf2.current = requestAnimationFrame(() => {
          leftAnimRaf2.current = 0;
          ignoreLeftScrollRef.current = false;
          const sl = el.scrollLeft;
          for (let i = 0; i < leftOrderedKeys.length; i++) {
            const key = leftOrderedKeys[i]!;
            const node = slots.current.get(key);
            if (!node) continue;
            const to = stage.leftSlot(i, sl);
            node.style.transition = "transform 360ms cubic-bezier(0.22, 1, 0.36, 1)";
            node.style.transform = `translate3d(${to.x.toFixed(1)}px, ${to.y.toFixed(1)}px, 0) rotate(${to.r.toFixed(2)}deg)`;
          }
          snapshotLeftPositions(sl);
          leftGlideTimer.current = window.setTimeout(clearLeftGlide, 420);
        });
      });
      rightAnimRaf.current = requestAnimationFrame(() => {
        rightAnimRaf.current = 0;
        rightAnimRaf2.current = requestAnimationFrame(() => {
          rightAnimRaf2.current = 0;
          ignoreRightScrollRef.current = false;
          const rsl = rightEl?.scrollLeft ?? 0;
          for (let j = 0; j < stageDecors.length; j++) {
            const key = `decor:${stageDecors[j]!.id}`;
            const node = rightSlots.current.get(key);
            if (!node) continue;
            const to = stage.rightSlot(j, rsl);
            const delay = Math.min(j * 28, 140);
            node.style.transition = `transform 380ms cubic-bezier(0.22, 1, 0.36, 1) ${delay}ms, opacity 240ms ease-out ${delay}ms`;
            node.style.opacity = "1";
            node.style.transform = `translate3d(${to.x.toFixed(1)}px, ${to.y.toFixed(1)}px, 0) rotate(${to.r.toFixed(2)}deg)`;
          }
          rightGlideTimer.current = window.setTimeout(clearRightGlide, 560);
        });
      });
      return;
    }

    // 2. Staying in split stage: left card inserts and right decor shuffles animate independently
    //    and are protected from routine React re-renders overwriting in-flight GPU transitions.
    if (stayingStage && stage) {
      if (leftKeysChanged && sameDrill && !reduced && performance.now() >= scrollingUntil.current) {
        clearLeftGlide();
        leftAnimatingRef.current = true;
        const prevMap = prevPosRef.current;
        const sl = el.scrollLeft;
        for (let i = 0; i < leftOrderedKeys.length; i++) {
          const key = leftOrderedKeys[i]!;
          const node = slots.current.get(key);
          if (!node) continue;
          const prev = prevMap.get(key);
          const from = prev ? { x: prev.x + sl, y: prev.y, r: prev.r } : stage.leftSlot(i, sl);
          node.style.transition = "none";
          node.style.transform = `translate3d(${from.x.toFixed(1)}px, ${from.y.toFixed(1)}px, 0) rotate(${from.r.toFixed(2)}deg)`;
        }
        leftAnimRaf.current = requestAnimationFrame(() => {
          leftAnimRaf.current = 0;
          leftAnimRaf2.current = requestAnimationFrame(() => {
            leftAnimRaf2.current = 0;
            ignoreLeftScrollRef.current = false;
            const curSl = el.scrollLeft;
            for (let i = 0; i < leftOrderedKeys.length; i++) {
              const key = leftOrderedKeys[i]!;
              const node = slots.current.get(key);
              if (!node) continue;
              const to = stage.leftSlot(i, curSl);
              node.style.transition = "transform 340ms cubic-bezier(0.22, 1, 0.36, 1)";
              node.style.transform = `translate3d(${to.x.toFixed(1)}px, ${to.y.toFixed(1)}px, 0) rotate(${to.r.toFixed(2)}deg)`;
            }
            snapshotLeftPositions(curSl);
            leftGlideTimer.current = window.setTimeout(clearLeftGlide, 400);
          });
        });
      } else if (!sameDrill || widthChanged || splitResized || !leftAnimatingRef.current) {
        if (!sameDrill) {
          clearLeftGlide();
          setLeftScrollProgrammatic(0);
        } else if (widthChanged || splitResized) {
          clearLeftGlide();
        }
        syncLeftWheel(false);
      }

      if (shufflingStage) {
        clearRightGlide();
        setRightScrollProgrammatic(0);
        if (reduced) {
          syncRightWheel();
        } else {
          rightAnimatingRef.current = true;
          for (let j = 0; j < stageDecors.length; j++) {
            const node = rightSlots.current.get(`decor:${stageDecors[j]!.id}`);
            if (!node) continue;
            const to = stage.rightSlot(j, 0);
            node.style.transition = "none";
            node.style.opacity = "0";
            node.style.transform = `translate3d(${(to.x - 24).toFixed(1)}px, ${(to.y + 4).toFixed(1)}px, 0) rotate(${(to.r - 2).toFixed(2)}deg) scale(0.96)`;
          }
          rightAnimRaf.current = requestAnimationFrame(() => {
            rightAnimRaf.current = 0;
            rightAnimRaf2.current = requestAnimationFrame(() => {
              rightAnimRaf2.current = 0;
              ignoreRightScrollRef.current = false;
              const rsl = rightEl?.scrollLeft ?? 0;
              for (let j = 0; j < stageDecors.length; j++) {
                const node = rightSlots.current.get(`decor:${stageDecors[j]!.id}`);
                if (!node) continue;
                const to = stage.rightSlot(j, rsl);
                const delay = Math.min(j * 24, 120);
                node.style.transition = `transform 320ms cubic-bezier(0.22, 1, 0.36, 1) ${delay}ms, opacity 200ms ease-out ${delay}ms`;
                node.style.opacity = "1";
                node.style.transform = `translate3d(${to.x.toFixed(1)}px, ${to.y.toFixed(1)}px, 0) rotate(${to.r.toFixed(2)}deg)`;
              }
              rightGlideTimer.current = window.setTimeout(clearRightGlide, 480);
            });
          });
        }
      } else if (widthChanged || splitResized || !rightAnimatingRef.current) {
        if (widthChanged || splitResized) clearRightGlide();
        syncRightWheel();
      }
      return;
    }

    // 3. Exiting decor stage back to full hand: double-rAF GPU FLIP glides all left cards back into
    //    their full-fan arc positions smoothly (protected from routine re-renders).
    if (leavingStage) {
      clearLeftGlide();
      clearRightGlide();
      setLeftScrollProgrammatic(fan.rest);
      if (reduced) {
        syncLeftWheel(false);
        return;
      }
      leftAnimatingRef.current = true;
      const prevMap = prevPosRef.current;
      const sl = el.scrollLeft;
      for (let i = 0; i < leftOrderedKeys.length; i++) {
        const key = leftOrderedKeys[i]!;
        const node = slots.current.get(key);
        if (!node) continue;
        const prev = prevMap.get(key);
        const to = fan.slot(i, sl);
        node.style.transition = "none";
        if (prev) {
          node.style.transform = `translate3d(${prev.x.toFixed(1)}px, ${prev.y.toFixed(1)}px, 0) rotate(${prev.r.toFixed(2)}deg)`;
        } else {
          node.style.opacity = "0";
          node.style.transform = `translate3d(${to.x.toFixed(1)}px, ${to.y.toFixed(1)}px, 0) rotate(${to.r.toFixed(2)}deg) scale(0.96)`;
        }
      }
      leftAnimRaf.current = requestAnimationFrame(() => {
        leftAnimRaf.current = 0;
        leftAnimRaf2.current = requestAnimationFrame(() => {
          leftAnimRaf2.current = 0;
          ignoreLeftScrollRef.current = false;
          const curSl = el.scrollLeft;
          for (let i = 0; i < leftOrderedKeys.length; i++) {
            const key = leftOrderedKeys[i]!;
            const node = slots.current.get(key);
            if (!node) continue;
            const to = fan.slot(i, curSl);
            node.style.transition = "transform 340ms cubic-bezier(0.22, 1, 0.36, 1), opacity 220ms ease-out";
            node.style.opacity = "1";
            node.style.transform = `translate3d(${to.x.toFixed(1)}px, ${to.y.toFixed(1)}px, 0) rotate(${to.r.toFixed(2)}deg)`;
          }
          snapshotLeftPositions(curSl);
          leftGlideTimer.current = window.setTimeout(clearLeftGlide, 400);
        });
      });
      return;
    }

    // 4. Staying in full fan mode with a 1->2->3 insert: double-rAF GPU FLIP glides the picked card
    //    smoothly along the original arc into its left-front slot (protected from routine re-renders).
    if (shouldGlideFan && !reduced) {
      clearLeftGlide();
      leftAnimatingRef.current = true;
      const prevMap = prevPosRef.current;
      const sl = el.scrollLeft;
      for (let i = 0; i < leftOrderedKeys.length; i++) {
        const key = leftOrderedKeys[i]!;
        const node = slots.current.get(key);
        if (!node) continue;
        const prev = prevMap.get(key);
        const from = prev ? { x: prev.x + sl, y: prev.y, r: prev.r } : fan.slot(i, sl);
        node.style.transition = "none";
        node.style.transform = `translate3d(${from.x.toFixed(1)}px, ${from.y.toFixed(1)}px, 0) rotate(${from.r.toFixed(2)}deg)`;
      }
      leftAnimRaf.current = requestAnimationFrame(() => {
        leftAnimRaf.current = 0;
        leftAnimRaf2.current = requestAnimationFrame(() => {
          leftAnimRaf2.current = 0;
          ignoreLeftScrollRef.current = false;
          const curSl = el.scrollLeft;
          for (let i = 0; i < leftOrderedKeys.length; i++) {
            const key = leftOrderedKeys[i]!;
            const node = slots.current.get(key);
            if (!node) continue;
            const to = fan.slot(i, curSl);
            node.style.transition = "transform 340ms cubic-bezier(0.22, 1, 0.36, 1)";
            node.style.transform = `translate3d(${to.x.toFixed(1)}px, ${to.y.toFixed(1)}px, 0) rotate(${to.r.toFixed(2)}deg)`;
          }
          snapshotLeftPositions(curSl);
          leftGlideTimer.current = window.setTimeout(clearLeftGlide, 400);
        });
      });
      return;
    }

    if (enteringExpand || !sameDrill || widthChanged || !leftAnimatingRef.current) {
      if (enteringExpand || !sameDrill || widthChanged) clearLeftGlide();
      syncLeftWheel(false);
    }
  }, [syncLeftWheel, syncRightWheel, setLeftScrollProgrammatic, setRightScrollProgrammatic, there, drillKey, leftKeysStr, expand, expandId, curMode, stageSig, stage, stageDecors, leftOrderedKeys, fan, w, clearLeftGlide, clearRightGlide, snapshotLeftPositions]);

  const openNamingFor = (c: Card, idx: number) => {
    if (naming?.cardKey === c.key) {
      setNaming(null);
      return;
    }
    const sl = strip.current?.scrollLeft ?? 0;
    const prefixSlots = inStage && stage
      ? Array.from({ length: idx + 1 }, (_, i) => stage.leftSlot(i, sl))
      : Array.from({ length: idx + 1 }, (_, i) => fan.slot(i, sl));
    const node = c.node?.id ?? basePoolNode;
    if (node && canReadPool) void qc.prefetchQuery(namePoolQ(node));
    setNaming({
      cardKey: c.key,
      targetIdx: idx,
      node,
      seed: 0,
      tab: "",
      prefixSlots,
      anchorScrollLeft: sl,
    });
  };

  const lockCard = (as: Card): Card => {
    const nodePool = poolFor(as.node?.id ?? basePoolNode);
    const other = picked.map((p) => ({ nick: p.body.nick, color: p.body.color }));
    const drawn = drawHandIdentity(nodePool, as.role, other);
    return {
      ...as,
      body: {
        ...as.body,
        ...(drawn.nick && !as.body.nick ? { nick: drawn.nick } : {}),
        ...(drawn.color && !as.body.color ? { color: drawn.color } : {}),
      },
    };
  };

  /** The names the cards picked other than c have (lower case), and those and their colours. */
  const othersOf = (c: Card) => picked.filter((p) => p.key !== c.key).map((p) => ({ nick: p.body.nick, color: p.body.color }));
  const takenBy = (c: Card) => new Set(othersOf(c).map((o) => o.nick?.trim().toLowerCase()).filter((n): n is string => !!n));

  /** Apply or toggle off decor card d on the currently focused picked card (left-side target). */
  const pickDecorCandidate = (d: Role) => {
    if (!stageTarget || !stageTargetSrc) return;
    const pool = poolFor(stageTarget.node?.id ?? basePoolNode);
    const draw = () => drawHandIdentity(pool, stageTargetSrc.role, othersOf(stageTarget));
    if (stageTarget.decor?.id === d.id) {
      repick(channel, applyDecor(stageTargetSrc, stageTarget, undefined, draw(), () => draw().nick));
    } else {
      repick(channel, applyDecor(stageTargetSrc, stageTarget, d, {}, () => draw().nick));
    }
  };

  /** A name from the pool put on the card being named (a generic/decor card on it taken off). */
  const pickNameCandidate = (e: NamePoolEntry) => {
    if (!naming || !namingPicked || !namingTarget) return;
    repick(channel, wear(namingTarget, namingPicked, undefined, { nick: e.name }));
    setNaming(null);
  };

  /** A decor or generic role card put on the card being named. */
  const putGeneric = (g: Role) => {
    if (!naming || !namingPicked || !namingTarget) return;
    const curId = namingPicked.decor?.id ?? namingPicked.generic?.id;
    if (curId !== g.id) repick(channel, wear(namingTarget, namingPicked, g, {}, () => drawHandIdentity(namingPool, undefined, othersOf(namingTarget)).nick));
    setNaming(null);
  };

  /** ↻ on picked card c: another identity at once, nothing opened (kumo, 2026-12-15): a random
   *  available decor card first (preserving role/model), else a generic card, else a free pool name. */
  const reroll = (c: Card) => {
    const p = picked.find((x) => x.key === c.key);
    if (!p) return;
    const pool = poolFor(c.node?.id ?? basePoolNode);
    const taken = takenBy(c);
    const decorFits = decorCards.filter((d) => hasIdentity(d) && !genericHeld(d, pool, taken));
    const draw = () => drawHandIdentity(pool, undefined, [...othersOf(c), { nick: p.body.nick, color: p.body.color }]);
    if (decorFits.length > 0) {
      const next = anyOf(decorFits.filter((x) => x.id !== p.decor?.id)) ?? anyOf(decorFits);
      repick(channel, applyDecor(c, p, next, {}, () => draw().nick));
      return;
    }
    const fits = genericsOf(c).filter((g) => hasIdentity(g) && !genericHeld(g, pool, taken));
    const g = anyOf(fits.filter((x) => x.id !== p.generic?.id)) ?? anyOf(fits);
    repick(channel, g ? wear(c, p, g, {}, () => draw().nick) : wear(c, p, undefined, draw()));
  };

  /** The tab of the naming panel shown (another draw under 随机 when it is pressed again). */
  const namingTab = (tab: string) => setNaming((cur) => (cur ? { ...cur, tab, seed: tab === "" && cur.tab === "" ? cur.seed + 1 : cur.seed } : null));
  const stageTab = (tab: string) => setDecorView((cur) => ({ ...cur, tab, seed: tab === "" && cur.tab === "" ? cur.seed + 1 : cur.seed }));

  const pressCard = (as: Card, pointer: boolean, idx: number) => {
    if (!show) return;
    if (naming) {
      if (naming.cardKey === as.key) {
        setNaming(null);
      } else if (picked.some((x) => x.key === as.key)) {
        openNamingFor(as, idx);
      } else {
        setNaming(null);
      }
      return;
    }
    if (inStage) {
      const alreadyOn = picked.some((x) => x.key === as.key);
      if (alreadyOn) {
        if (picked.length > 1 && stageTarget?.key !== as.key) {
          setFocusPick(channel, as.key);
        } else {
          toggle(channel, as);
        }
      } else {
        const locked = lockCard(as);
        setNear(as.node ? null : locked);
        promotePickedCard(locked.key);
        toggle(channel, locked);
        setFocusPick(channel, locked.key);
      }
      if (pointer) keysToComposer(channel);
      return;
    }
    const alreadyOn = picked.some((x) => x.key === as.key);
    if (alreadyOn) {
      toggle(channel, as);
    } else {
      if (decorCards.length > 0 && w > 0) {
        snapshotLeftPositions(strip.current?.scrollLeft ?? 0);
        setDecorView((cur) => ({ seed: cur.seed + 1, tab: "" }));
      }
      const locked = lockCard(as);
      setNear(as.node ? null : locked);
      promotePickedCard(locked.key);
      toggle(channel, locked);
    }
    if (pointer) keysToComposer(channel);
  };

  const startRemoveAnim = (c: Card) => {
    if (naming?.cardKey === c.key) setNaming(null);
    const el = slots.current.get(c.key);
    if (!el || !el.style.transform) return;
    clearTimeout(exitTimer.current);
    setFading([
      {
        key: c.key,
        card: c,
        hue: hues.get(c.key) ?? 250,
        transform: el.style.transform,
        zIndex: Number(el.style.zIndex || 1),
      },
    ]);
    exitTimer.current = window.setTimeout(() => setFading([]), 220);
  };

  if (!there) return null;
  // Constant vertical baseline across full-fan and split-stage so clicking a card NEVER jumps
  // the hand vertically (kumo #38): depends only on viewport width and resting wheel arc.
  const edge = wheelArc(w, w / 2, fan.radius, fan.maxDeg);
  const arcLow = edge.y + (cw / 2) * Math.sin((Math.abs(edge.r) * Math.PI) / 180);
  const foot = (phone ? 12 : 20) + Math.min(Math.max(arcLow, phone ? 22 : 28), phone ? 44 : 56);
  const stripH = ch + foot + (phone ? 22 : 30);
  // React owns only static positioning on the slot; transform is updated exclusively by syncLeftWheel/syncRightWheel.
  const slotBox = (i: number): CSSProperties => ({ position: "absolute", left: 0, bottom: foot, zIndex: i + 1 });
  const hoverCard = (c: Card) => {
    if (performance.now() < scrollingUntil.current) return;
    setNear((prev) => (c.node ? (prev === null ? prev : null) : prev?.key === c.key ? prev : c));
  };
  const leftEdgeMask: CSSProperties | undefined =
    expand && leftActiveOverflow
      ? {
          WebkitMaskImage: "linear-gradient(to right, transparent 0, #000 12px, #000 calc(100% - 22px), transparent 100%)",
          maskImage: "linear-gradient(to right, transparent 0, #000 12px, #000 calc(100% - 22px), transparent 100%)",
        }
      : undefined;
  return (
    <>
    {/* The room over the resting composer, measured (its child: what 30vh is now). */}
    <div ref={roomRef} aria-hidden className="pointer-events-none invisible absolute inset-x-0 top-0" style={{ bottom: HAND_BOTTOM }}>
      <i className="absolute block h-[30vh] w-0" />
    </div>
    <div
      ref={box}
      data-hand-mode={curMode}
      inert={!show || undefined}
      onTransitionEnd={(e) => e.target === e.currentTarget && !show && setThere(false)}
      className={cn("pointer-events-none absolute inset-x-0 flex flex-col items-center justify-center transition-opacity duration-(--dur-3) ease-(--ease-out) z-1", !room && "top-0", phone ? (room ? "" : "pt-[20vh]") : "pt-[2vh]", !show && "opacity-0")}
      style={room ? { bottom: HAND_BOTTOM, height: room.h, paddingTop: phone ? Math.round(room.top * 0.65) : undefined } : { bottom: HAND_BOTTOM }}
    >
      {/* Only the I and the r in the page's ink (kumo, 2026-12-07: in every language as written). */}
      <p className={cn("m-0 px-4 text-center tracking-[0.01em] text-ink-4", phone ? "mb-2 text-[calc(19px*var(--s))]" : "mb-8 text-[calc(26px*var(--s))]")}>
        <b className="font-bold text-ink">I</b>nvite any harness, <b className="font-bold text-ink">r</b>un anywhere.
      </p>
      {/* Card strip + bottom selector share one wrapper so the split divider connects continuously
          from top of the cards straight through the bottom selector bar and drags both together (kumo #144). */}
      <div className="relative flex w-full shrink-0 flex-col items-center">
        {/* Card strip row: full-width wheel in fan/expand mode; two completely independent horizontal
            scroll panes (left capability hand + right decor hand) in split stage (kumo #38, #40). */}
        <div className="relative flex w-full shrink-0 items-end" style={{ height: stripH, marginTop: phone ? 0 : 8 }}>
          <div
            ref={strip}
            data-hand-left-strip=""
            onScroll={onStripScroll}
            className="no-bar pointer-events-auto relative z-20 h-full shrink-0 touch-pan-x overflow-x-auto overflow-y-hidden overscroll-x-contain"
            style={{ width: inStage && stage ? stage.leftW : "100%", ...leftEdgeMask }}
          >
            <div key={drillKey} className={cn("g-fade relative h-full overflow-hidden", phone && !leftActiveOverflow && !expand && !inStage && "g-drift", picked.length > 0 && "[animation-play-state:paused]")} style={{ width: leftActiveTrack, "--drift-amp": "6px" } as CSSProperties}>
              {fading.map((exiting) => (
                <div
                  key={`fade:${exiting.key}`}
                  aria-hidden
                  data-card-exiting=""
                  style={{ position: "absolute", left: 0, bottom: foot, zIndex: exiting.zIndex, transform: exiting.transform }}
                  className="pointer-events-none"
                >
                  <div
                    style={{
                      "--tint": cardTint(exiting.hue, exiting.card.body.color || exiting.card.decor?.color || exiting.card.role?.color),
                      "--pop-from": "scale(0.9) translateY(12px)",
                      animation: "g-pop-out 180ms var(--ease-out) forwards",
                    } as CSSProperties}
                    className={cn(
                      "relative flex shrink-0 flex-col overflow-hidden rounded-[16px] bg-paper text-left text-ink shadow-[0_3px_10px_rgba(0,0,0,0.12),0_0_0_0.5px_var(--edge)]",
                      CARD_BOX[phone ? 1 : 0],
                    )}
                  >
                    <span className={cn(CARD_BAND, "bg-[color-mix(in_srgb,var(--tint)_22%,var(--paper))]")} />
                    <span className={cn(FACE_RING, "grid place-items-center overflow-hidden rounded-face bg-paper text-ink", CARD_FACE[phone ? 1 : 0])}>
                      {exiting.card.avatar ? <img src={exiting.card.avatar} alt="" draggable={false} className="size-full object-cover" /> : <Logo agent={exiting.card.agent} size={phone ? 22 : 32} />}
                    </span>
                    <span className={cn("relative block shrink-0 truncate font-semibold", CARD_TITLE[phone ? 1 : 0])}>{exiting.card.name}</span>
                  </div>
                </div>
              ))}
              {prefixCards.map((c, i) => {
                const pCard = picked.find((x) => x.key === c.key);
                const isEditingName = naming?.cardKey === c.key;
                const isStageTarget = inStage && stageTarget?.key === c.key;
                const dimBefore = !!expand && !pCard && i < expand.targetIdx;
                return (
                  <div
                    key={c.key}
                    ref={(el) => setSlotRef(c.key, el)}
                    data-stage-left={inStage ? c.key : undefined}
                    data-stage-target={isStageTarget ? "" : undefined}
                    style={{ ...slotBox(i), zIndex: isEditingName ? 25 : i + 1 }}
                    className={cn("group", WHEEL_SLOT, dimBefore && "opacity-70 transition-opacity duration-(--dur-2)")}
                  >
                    <CardKey
                      c={c}
                      pickedCard={pCard}
                      naming={isEditingName}
                      channel={channel}
                      at={where}
                      hue={hues.get(c.key) ?? 250}
                      on={!!pCard}
                      phone={phone}
                      inRecommended={drill.level === "recommended"}
                      held={!!c.role?.agentName && nameHeld(ownPoolFor(c.node?.id ?? basePoolNode), c.role.agentName)}
                      near={() => hoverCard(c)}
                      press={(as, pointer) => pressCard(as, pointer, i)}
                      retune={(as) => repick(channel, as)}
                      onPickName={() => openNamingFor(c, i)}
                      onReroll={() => reroll(c)}
                      onBeforeRemove={() => startRemoveAnim(c)}
                    />
                  </div>
                );
              })}
              {naming &&
                namingItems.map((e, j) => (
                  <div key={e.key} ref={(el) => setSlotRef(e.key, el)} style={slotBox(prefixCards.length + j)} className={cn("g-fade", WHEEL_SLOT)}>
                    {e.generic ? (
                      <GenericHandCard role={e.generic} current={(namingPicked?.decor?.id ?? namingPicked?.generic?.id) === e.generic.id} held={(namingPicked?.decor?.id ?? namingPicked?.generic?.id) !== e.generic.id && namingHeld(e.generic)} phone={phone} onPick={() => putGeneric(e.generic!)} />
                    ) : (
                      <NameHandCard
                        entry={e.entry!}
                        current={!namingPicked?.decor && !namingPicked?.generic && !!namingNick && namingNick.toLowerCase() === e.entry!.name.toLowerCase()}
                        phone={phone}
                        onPick={() => pickNameCandidate(e.entry!)}
                      />
                    )}
                  </div>
                ))}
              {showMore && (
                <div ref={(el) => setSlotRef("__more__", el)} style={slotBox(prefixCards.length)} className={WHEEL_SLOT}>
                  <MoreCard phone={phone} channel={channel} near={near && !near.node && cards.some((c) => c.key === near.key) ? near : null} hue={near ? (hues.get(near.key) ?? 250) : 250} />
                </div>
              )}
            </div>
          </div>
          {inStage && stage && (
            <div
              ref={rightStrip}
              data-hand-right-strip=""
              onScroll={onRightStripScroll}
              className="no-bar pointer-events-auto relative z-10 h-full min-w-0 flex-1 touch-pan-x overflow-x-auto overflow-y-hidden overscroll-x-contain"
            >
              <div className="relative h-full overflow-hidden" style={{ width: stage.rightTrack }}>
                {stageDecors.map((d, j) => (
                  <div key={`decor:${d.id}`} ref={(el) => setRightSlotRef(`decor:${d.id}`, el)} style={slotBox(j)} className={WHEEL_SLOT}>
                    <DecorHandCard
                      role={d}
                      current={stageTarget?.decor?.id === d.id}
                      held={stageTarget?.decor?.id !== d.id && decorHeld(d)}
                      phone={phone}
                      onPick={() => pickDecorCandidate(d)}
                    />
                  </div>
                ))}
              </div>
            </div>
          )}
        </div>
        {naming ? (
          <HandNameBar
            tab={naming.tab}
            generics={namingGenerics}
            onBack={exitNaming}
            onTab={namingTab}
            onMore={naming_.more ? () => setNaming((cur) => (cur ? { ...cur, seed: cur.seed + 1 } : null)) : undefined}
          />
        ) : inStage && stage ? (
          <div data-hand-split-bars="" className="g-fade pointer-events-auto relative mt-1 flex h-11 w-full shrink-0 items-center">
            <div
              data-hand-left-bar=""
              style={{ width: stage.leftW }}
              className={cn("flex h-full shrink-0 items-center justify-center overflow-hidden", phone ? "pr-3.5 pl-1.5 pointer-coarse:pr-4" : "pr-3.5 pl-3 pointer-coarse:pr-4")}
            >
              <HandDrillBar
                compact
                drill={drill}
                servers={servers}
                activeServer={activeServer}
                kindName={kindName}
                choices={drillChoices}
                preset={drillPreset}
                attach={drillAttach}
                lang={lang}
                onRecommended={backToRecommended}
                onServer={enterServer}
                onAgent={enterAgent}
                onPrefetchAgent={(node, agent) => void qc.prefetchQuery(choicesQ(agent, node ? farAt(node, agent, where.channel) : where))}
                onPreset={setDrillPreset}
                onAttach={setDrillAttach}
              />
            </div>
            <div data-hand-right-bar="" className={cn("flex h-full min-w-0 flex-1 items-center justify-center overflow-hidden", phone ? "pr-1.5 pl-3.5 pointer-coarse:pl-4" : "pr-3 pl-3.5 pointer-coarse:pl-4")}>
              <HandDecorBar
                compact
                tab={decorView.tab}
                decors={decorCards}
                onTab={stageTab}
                onMore={stageDecorDraw.more ? () => setDecorView((cur) => ({ ...cur, seed: cur.seed + 1 })) : undefined}
              />
            </div>
          </div>
        ) : (
          <HandDrillBar
            drill={drill}
            servers={servers}
            activeServer={activeServer}
            kindName={kindName}
            choices={drillChoices}
            preset={drillPreset}
            attach={drillAttach}
            lang={lang}
            onRecommended={backToRecommended}
            onServer={enterServer}
            onAgent={enterAgent}
            onPrefetchAgent={(node, agent) => void qc.prefetchQuery(choicesQ(agent, node ? farAt(node, agent, where.channel) : where))}
            onPreset={setDrillPreset}
            onAttach={setDrillAttach}
          />
        )}
        {inStage && stage && w > 0 && (
          <StageDivider
            leftW={stage.leftW}
            minLeftW={stage.minLeftW}
            maxLeftW={stage.maxLeftW}
            totalW={w}
            top={phone ? 8 : 16}
            onResize={onSplitResize}
          />
        )}
      </div>
    </div>
    </>
  );
}

/** Continuous vertical divider uniting the split card strips and bottom selector bars (kumo #144):
 *  matches sidebar.tsx's Divider styling and interaction (pointer drag on mouse & touch, double-click
 *  reset to 50/50, arrow-key step, persisted in localStorage separately for desktop and phone). */
function StageDivider({
  leftW,
  minLeftW,
  maxLeftW,
  totalW,
  top,
  onResize,
}: {
  leftW: number;
  minLeftW: number;
  maxLeftW: number;
  totalW: number;
  top: number;
  onResize: (ratio: number, done: boolean) => void;
}) {
  const [dragging, setDragging] = useState(false);
  const from = useRef({ x: 0, w: 0 });
  const set = (nextW: number, done: boolean) => {
    if (totalW <= 0) return;
    const clampedW = Math.max(minLeftW, Math.min(maxLeftW, Math.round(nextW)));
    onResize(clampedW / totalW, done);
  };
  return (
    <div
      role="separator"
      aria-orientation="vertical"
      aria-label={t("hand.resize")}
      aria-valuemin={minLeftW}
      aria-valuemax={maxLeftW}
      aria-valuenow={leftW}
      tabIndex={0}
      data-stage-divider=""
      data-dragging={dragging ? "" : undefined}
      style={{ left: leftW, top, bottom: 4 }}
      onPointerDown={(e) => {
        if (e.pointerType === "mouse" && e.button !== 0) return;
        e.preventDefault();
        e.stopPropagation();
        e.currentTarget.setPointerCapture?.(e.pointerId);
        from.current = { x: e.clientX, w: leftW };
        setDragging(true);
      }}
      onPointerMove={(e) => {
        if (!dragging) return;
        e.preventDefault();
        set(from.current.w + e.clientX - from.current.x, false);
      }}
      onPointerUp={(e) => {
        if (!dragging) return;
        setDragging(false);
        set(from.current.w + e.clientX - from.current.x, true);
      }}
      onPointerCancel={() => setDragging(false)}
      onDoubleClick={() => onResize(DEFAULT_HAND_SPLIT, true)}
      onKeyDown={(e) => {
        if (e.key === "Home") {
          e.preventDefault();
          onResize(DEFAULT_HAND_SPLIT, true);
          return;
        }
        const by = { ArrowLeft: -16, ArrowRight: 16 }[e.key];
        if (by) {
          e.preventDefault();
          set(leftW + by, true);
        }
      }}
      className="g-fade group pointer-events-auto absolute z-30 w-5 -translate-x-1/2 cursor-col-resize touch-none outline-none pointer-coarse:w-7"
    >
      <span
        aria-hidden
        className={cn(
          "pointer-events-none absolute inset-y-0 left-1/2 -translate-x-1/2 transition-[background,width] duration-(--dur-1)",
          dragging
            ? "w-[1.5px] bg-[linear-gradient(to_bottom,transparent,var(--ink-3)_8%,var(--ink-3)_92%,transparent)]"
            : "w-px bg-[linear-gradient(to_bottom,transparent,var(--ink-4)_8%,var(--ink-4)_92%,transparent)] group-hover:bg-[linear-gradient(to_bottom,transparent,var(--ink-3)_8%,var(--ink-3)_92%,transparent)] group-focus-visible:bg-[linear-gradient(to_bottom,transparent,var(--ink-3)_8%,var(--ink-3)_92%,transparent)]",
        )}
      />
    </div>
  );
}

/** After a pointer's press on a card (computer): the keys the composer's of channel ch if they
 *  were nowhere, so Enter sends the cards picked. */
function keysToComposer(ch: string) {
  if (!fine() || (document.activeElement && document.activeElement !== document.body)) return;
  document.querySelector<HTMLElement>(`[data-keep="composer:${CSS.escape(ch)}"]`)?.focus({ preventScroll: true });
}

/** A card's live GPU-composited slot on the fan wheel (transform written via rAF in syncWheel),
 *  layout/style contained so per-card updates never reflow sibling cards. */
const WHEEL_SLOT = "will-change-transform [contain:layout_style]";
/** One frame for a hand card and a card behind it while one is named (kumo, 2026-12-15), so the
 *  name sits at one height in both (desktop, phone): the card; its band (its colour) the top 34%;
 *  the face (FACE_PX) in a paper ring over the band's lower edge; the title right under the face,
 *  the card's lines after it, none pushed down. */
const CARD_BOX = ["h-53 w-41 p-3.5", "h-38 w-28 p-2.5"] as const;
const CARD_BAND = "absolute inset-x-0 top-0 h-[34%]";
const FACE_PX = [64, 40] as const;
const CARD_FACE = ["mt-1.5 size-16 border-[2.5px]", "mt-0.5 size-10 border-2"] as const;
const FACE_RING = "relative shrink-0 border-paper shadow-[0_0_0_0.5px_var(--edge)]";
const CARD_TITLE = ["mt-2.5 text-[17px] leading-5.5", "mt-1.5 text-[13px] leading-4"] as const;
/** Smooth visual feedback transitions (color, shadow, ring) without vertical movement. */
const CARD_TRANS = "transition-[background-color,box-shadow,color] duration-(--dur-2) ease-(--ease-out)";


/** A role's card (or a kind's): face, name, what runs it, its working host/folder (clickable to
 *  open the file browser and change where this card starts), and its persona's first line, on the
 *  paper under a band of its colour. Picked: the band deepens (its colour whole, gone over to it
 *  as an animation, no gradient once there), raised a little, ticked; the rest as it was (kumo,
 *  2026-12-07). Exported for its test. */
export function CardKey({
  c,
  pickedCard,
  naming = false,
  channel,
  at,
  hue,
  on,
  phone,
  inRecommended = false,
  held = false,
  near,
  press,
  retune,
  onPickName,
  onReroll,
  onBeforeRemove,
}: {
  c: Card;
  pickedCard?: Card;
  naming?: boolean;
  channel: string;
  at: At;
  hue: number;
  on: boolean;
  phone: boolean;
  inRecommended?: boolean;
  /** Its role's reserved name is held by an agent now: 已占用, faint, not picked. */
  held?: boolean;
  near: () => void;
  press: (as: Card, pointer: boolean) => void;
  retune: (as: Card) => void;
  /** The title (the name) pressed: the naming panel. */
  onPickName?: () => void;
  /** The ↻ before the title pressed: another identity at once. */
  onReroll?: () => void;
  onBeforeRemove?: () => void;
}) {
  const lang = useLang();
  const qc = useQueryClient();
  const appsData = useApps().data;
  const allGroups = canUseAll(useMe().data);
  const full = useHostAccess();
  const filesHandle = useContext(FileBrowserHandle);
  const channelRow = useListRow(channel);
  const channelState = useSession(channel);
  const channelSession = channelRow ?? channelState;
  // Per-card working directory picked from the file browser (kumo, 2026-12-13).
  const [pickedDir, setPickedDir] = useState<{ display: string; place: string } | null>(null);
  // Per-card avatar overridden directly from the avatar disc (kumo, 2026-12-14).
  const [pickedAvatar, setPickedAvatar] = useState<string | undefined>(undefined);
  const [cropSrc, setCropSrc] = useState<string | null>(null);
  const avatarInput = useRef<HTMLInputElement>(null);
  const closeCrop = useCallback(() => {
    setCropSrc((prev) => {
      if (prev) URL.revokeObjectURL(prev);
      return null;
    });
  }, []);
  useEffect(() => () => { if (cropSrc) URL.revokeObjectURL(cropSrc); }, [cropSrc]);
  const cardAt = c.node ? farAt(c.node.id, c.agent, at.channel) : at;
  const models = useQuery(choicesQ(c.agent, cardAt)).data;
  // What runs it, a line each: the agent, its model, its effort; no "·" between (kumo,
  // 2026-12-07). A model not known (pi's "unknown/unknown"): none said.
  const def = draftDefault(models).def;
  const knownModels = (models?.models ?? []).filter((m) => knownModel(m.value));
  const fallbackEntry = (def && knownModel(def.value) ? def : undefined) ?? knownModels[0];
  const value = pickedCard?.body.model ?? c.role?.model ?? c.body.model ?? "";
  const entry = value ? models?.models.find((m) => m.value === value || m.resolved === value || m.name === value) : fallbackEntry;
  const roleResolved = c.role ? roleModel(c.role, models?.models) : "";
  const model =
    pickedCard?.body.model && entry && knownModel(entry.value)
      ? entry.name
      : pickedCard?.body.model && knownModel(pickedCard.body.model)
        ? pickedCard.model || pickedCard.body.model
        : roleResolved && knownModel(roleResolved)
          ? roleResolved
          : entry && knownModel(entry.value)
            ? entry.name
            : (c.model && knownModel(c.model) ? c.model : (fallbackEntry?.name ?? ""));
  // A decor card overlays appearance only (agentName, color, avatar), preserving the role's label
  // (职位) and runtime config. A generic role card put on it replaces label/persona as before.
  const decor = pickedCard?.decor;
  const generic = pickedCard?.generic;
  const own = generic ?? c.role;
  const label = own?.name.trim() ?? "";
  const nickNow = pickedCard?.body.nick?.trim().toLowerCase();
  const renamed = !decor && !generic && !!c.role?.agentName?.trim() && !!nickNow && nickNow !== c.role.agentName.trim().toLowerCase();
  const titled = !!(decor?.agentName?.trim() || own?.agentName?.trim()) && !renamed;
  const kindTitle = agentName(c.agent);
  const title = decor
    ? decor.agentName?.trim() || (c.role ? kindTitle : c.name)
    : generic
      ? generic.agentName?.trim() || (c.role ? kindTitle : c.name)
      : renamed
        ? kindTitle
        : !c.role && c.name !== kindTitle && (pickedCard?.body.model || c.body.model) && entry && knownModel(entry.value)
          ? entry.name
          : c.name;
  const avatar =
    pickedAvatar ||
    pickedCard?.body.avatar ||
    (decor ? decor.avatar || c.avatar || entry?.avatar : generic ? generic.avatar || entry?.avatar : c.avatar || entry?.avatar);
  // The effort it starts at: the one set on this card, else its role's, else the level last picked
  // for its model, else its last start's, else the agent's default.
  const [mine, setMine] = useState("");
  const effort = draftEffort(models, value, mine || pickedCard?.body.effort || c.role?.effort || pickedEffort(models, value) || c.body.effort || "");
  const withState = (level: string, cwdPlace?: string, nextAvatar?: string): Card => {
    const pickedModel = pickedCard?.body.model ?? c.body.model ?? (c.role?.model || fallbackEntry?.value);
    const av = nextAvatar ?? pickedAvatar ?? pickedCard?.body.avatar ?? c.body.avatar;
    const body: NewMember = {
      ...c.body,
      ...(pickedCard?.body.nick ? { nick: pickedCard.body.nick } : {}),
      ...(pickedCard?.body.color ? { color: pickedCard.body.color } : {}),
      ...(pickedCard?.body.preset ? { preset: pickedCard.body.preset } : {}),
      ...(pickedCard?.body.attach ? { attach: pickedCard.body.attach } : {}),
      ...(decor ? { decor: decor.id } : {}),
      ...(generic && c.role
        ? { ...(c.role.model ? { model: c.role.model } : {}), agent: c.role.agent, ...(c.role.preset ? { preset: c.role.preset } : {}), ...(c.role.attach ? { attach: c.role.attach } : {}) }
        : {}),
      ...(generic ? { role: generic.id } : {}),
      ...(av ? { avatar: av } : {}),
      ...(pickedModel ? { model: pickedModel } : {}),
      ...(level ? { effort: level } : {}),
      ...(cwdPlace ? { cwd: cwdPlace } : {}),
    };
    return { ...c, decor, generic, name: title, avatar: nextAvatar ?? avatar, body };
  };
  const setEffort = (level: string) => {
    setMine(level);
    notePicked(qc, c.agent, value, level, models);
    if (on) retune(withState(level, pickedDir?.place));
  };
  const farChannel = isFar(channel);
  const localHost = appsData?.ownName || appsData?.apps?.find((a) => a.host)?.name || t("group.here");
  const hostName = c.node
    ? c.node.name
    : farChannel
      ? nodeIn(farNode(channel)!, appsData?.apps).name
      : localHost;
  const defaultDir = c.node
    ? (addingAt(channel)?.node === c.node.id ? addingAt(channel)!.cwd : "")
    : farChannel
      ? (channelSession?.cwd ?? "")
      : (channelSession && !channelSession.computer && !channelSession.node && channelSession.cwd) || "~/Iridium";
  const rawDir = pickedDir?.display ?? defaultDir;
  const locationText = rawDir ? `${hostName}:${tilde(rawDir)}` : hostName;
  const fullLocation = rawDir ? `${hostName}:${rawDir}` : hostName;
  const nodeApp = c.node ? appsData?.apps?.find((a) => a.id === c.node!.id) : undefined;
  const canPickDir =
    allGroups &&
    !!filesHandle &&
    (c.node ? !!nodeApp && nodeApp.online && (nodeApp.linkGrant?.bash ?? full) : full && !farChannel);
  const openDirPicker = () => {
    if (!canPickDir || !filesHandle) return;
    filesHandle.openWithPayload({
      machine: c.node?.id ?? "",
      path: rawDir,
      pick: {
        lockMachine: true,
        label: `${c.name} · ${t("group.cwd")}`,
        onPick: async ({ path: nextPath }) => {
          const place = c.node ? nodeArg(c.node.id, nextPath) : await api.place(undefined, nextPath);
          setPickedDir({ display: nextPath, place });
          if (on) retune(withState(effort, place));
        },
      },
    });
  };
  const [menuAt, setMenuAt] = useMenuAt();
  const anchor = usePointAnchor(menuAt);
  const removeRole = async () => {
    if (!c.role) return;
    const roleId = c.role.id;
    const prev = qc.getQueriesData<Role[]>(localRoleLists);
    onBeforeRemove?.();
    if (on) toggle(channel, c);
    qc.setQueriesData<Role[]>(localRoleLists, (old) => old?.filter((r) => r.id !== roleId));
    try {
      await api.deleteRole(roleId);
    } catch (e) {
      for (const [key, data] of prev) qc.setQueryData(key, data);
      toast(t("err.action"), { error: true, description: errText(e) });
    }
  };
  const dismissCard = async () => {
    const node = c.node?.id;
    const roleId = c.role?.id;
    const modelVal = roleId ? undefined : (c.body.model || undefined);
    onBeforeRemove?.();
    if (on) toggle(channel, c);
    qc.setQueriesData<KindUse[]>(recentKindLists, (old) => {
      let maxUsed = Math.max(Date.now(), (c.role?.used ?? 0) + 1);
      for (const u of old ?? []) {
        if (u.used && u.used >= maxUsed) maxUsed = u.used + 1;
      }
      const base = (old ?? []).filter((u) => {
        if (roleId) return !(u.hidden && (u.node ?? "") === (node ?? "") && u.role === roleId);
        return !((u.node ?? "") === (node ?? "") && u.agent === c.agent && (u.model ?? "") === (modelVal ?? ""));
      });
      return [
        ...base,
        {
          ...(node ? { node } : {}),
          agent: c.agent,
          ...(modelVal ? { model: modelVal } : {}),
          ...(roleId ? { role: roleId } : {}),
          hidden: true,
          used: maxUsed,
        },
      ];
    });
    try {
      await api.deleteKindUse({ node, agent: c.agent, model: modelVal, role: roleId });
    } catch (e) {
      toast(t("err.action"), { error: true, description: errText(e) });
      void qc.invalidateQueries({ queryKey: ["roles"] });
    }
  };
  const canDismiss = full && !farChannel && inRecommended && (!!c.node || !c.role);
  const menuItems: MenuItem[] = [
    ...(canPickDir ? [{ icon: <Folder size={15} />, label: t("group.rebind"), run: openDirPicker }] : []),
    ...(full && !farChannel && !c.node && c.role
      ? [
          { icon: <Pencil size={15} />, label: t("hand.edit"), ahead: rolesBoardAhead, run: () => openRoles(c.role!.id) },
          { icon: <Trash2 size={15} />, label: t("role.delete"), sure: t("role.deleteSure"), run: () => void removeRole() },
        ]
      : []),
    ...(full && !farChannel && !c.node && !c.role
      ? [{ icon: <Plus size={15} />, label: t("role.new"), ahead: rolesBoardAhead, run: () => openRoles(`new:${c.agent}`) }]
      : []),
    ...(canDismiss ? [{ icon: <Trash2 size={15} />, label: t("hand.delete"), run: () => void dismissCard() }] : []),
  ];
  const lp = useLongPress((pt) => { if (menuItems.length > 0) setMenuAt(pt); }, { suppressTouchClick: true });
  // A role's (or model card's) dsh mode and start key (UltraCode), beside its model and effort.
  const preset = pickedCard?.body.preset ?? c.role?.preset ?? c.body.preset ?? "";
  const mode = preset ? presetName(preset, models?.presets?.presets.find((p) => p.id === preset)) : "";
  const key = pickedKey(models?.attached, lang, pickedCard?.body.attach ?? c.role?.attach ?? c.body.attach ?? "", preset || models?.presets?.default || "");
  const lockedNick = pickedCard?.body.nick?.trim() || "";
  // The name pool may still be loading, exhausted or unavailable. Keep the card's title instead of
  // rendering the action verb "Change name" as a fake nickname (kumo #216), while keeping the
  // naming trigger in its title slot and the selected model on its runsText line (58d69d60).
  const shown = on ? lockedNick || title : title;
  const nameAction = lockedNick ? `${t("hand.pickName")} · ${lockedNick}` : t("hand.pickName");
  const modelTitle = !on && !c.role && !!model && shown === model;
  const runsText = modelTitle
    ? entry?.group || c.sub || ""
    : knownModel(model)
      ? model
      : (c.sub ?? "");
  // Its own colour (picked colour, else decor colour, else Role.color), else its hue's.
  const activeColor = pickedCard?.body.color || decor?.color || c.role?.color;
  const tint = cardTint(hue, activeColor);
  const dotBg = activeColor ? colorVar(activeColor) : tint;
  return (
    // The card's press is a key over the whole of it, under its words (which let a pointer through
    // to it), so the avatar disc, ↻ and name, effort chip, and working-directory button sit cleanly above it.
    <>
    <div
      {...(menuItems.length > 0 ? lp : {})}
      onContextMenu={
        menuItems.length > 0
          ? (e) => {
              if (lp.onContextMenu(e)) return;
              e.preventDefault();
              setMenuAt({ x: e.clientX, y: e.clientY });
            }
          : undefined
      }
      onPointerEnter={(e) => e.pointerType === "mouse" && near()}
      style={{ "--tint": tint } as CSSProperties}
      className={cn(
        "relative flex shrink-0 flex-col overflow-hidden rounded-[16px] bg-paper text-left text-ink select-none has-[>[data-card-pick]:focus-visible]:ring-2 has-[>[data-card-pick]:focus-visible]:ring-ink/30 [&>:not(button)]:pointer-events-none",
        CARD_BOX[phone ? 1 : 0],
        CARD_TRANS,
        held && !on && "opacity-40",
        "shadow-[0_3px_10px_rgba(0,0,0,0.12),0_0_0_0.5px_var(--edge)]",
      )}
    >
      <button
        type="button"
        data-card-pick=""
        aria-pressed={on}
        aria-label={label ? `${shown} · ${label}` : shown}
        disabled={held && !on}
        onFocus={near}
        // A pointer's press leaves the keys where they were (the composer: Enter sends the cards),
        // and gives them to the composer if they were nowhere; a key's (Space, Enter) picks.
        onMouseDown={(e) => fine() && e.preventDefault()}
        onClick={(e) => press(withState(effort, pickedDir?.place), e.detail > 0)}
        className="absolute inset-0 rounded-[16px] outline-none"
      />
      {/* The band ends above the name: the face may cross its edge, the words never (kumo, 2026-12-08).
          Hover brightens the band softly; picking deepens it solid and shows the check badge without
          lifting, glowing, or tinting the border (kumo, 2026-12-13). */}
      <span
        aria-hidden
        className={cn(
          CARD_BAND,
          "transition-[background-color] duration-(--dur-2) ease-(--ease-out)",
          on ? "bg-(--tint)" : "bg-[color-mix(in_srgb,var(--tint)_22%,var(--paper))] group-hover:bg-[color-mix(in_srgb,var(--tint)_36%,var(--paper))]",
        )}
      />
      <span
        className={cn(
          "absolute grid place-items-center rounded-full bg-[#fff] text-[#111] shadow-sm transition-[opacity,transform] duration-(--dur-2) ease-(--ease-out)",
          phone ? "top-1.5 right-1.5 size-4.5" : "top-3 right-3 size-5.5",
          on ? "scale-100 opacity-100" : "scale-75 opacity-0",
        )}
      >
        <Check size={phone ? 10 : 13} strokeWidth={3} />
      </span>
      <CardAvatar
        data-card-avatar=""
        disabled={held && !on}
        aria-label={`${title} · ${t("hand.changeAvatar")}`}
        title={t("hand.changeAvatar")}
        onMouseDown={(e) => e.stopPropagation()}
        onClick={() => {
          if (on) avatarInput.current?.click();
          else press(withState(effort, pickedDir?.place), false);
        }}
        className={cn(
          FACE_RING,
          "g-press grid cursor-pointer place-items-center overflow-hidden rounded-face bg-paper text-ink outline-none focus-visible:ring-2 focus-visible:ring-ink/35",
          CARD_FACE[phone ? 1 : 0],
        )}
      >
        {avatar ? <img src={avatar} alt="" draggable={false} onLoad={(e) => keepPicBitmap(e.currentTarget, avatar, FACE_PX[phone ? 1 : 0])} className="size-full object-cover" /> : <Logo agent={c.agent} size={phone ? 22 : 32} />}
      </CardAvatar>
      {/* Picked, the title is the name it starts with, where a card behind it has its own (kumo,
          2026-12-15 #275): a ↻ key in its colour before it (another identity at once), the name
          the naming panel; its kind on the line under it. */}
      {on ? (
        <div data-card-title="" className={cn("relative flex min-w-0 shrink-0 items-center font-semibold", phone ? "gap-1" : "gap-1.5", CARD_TITLE[phone ? 1 : 0])}>
          <button
            type="button"
            data-card-reroll=""
            aria-label={t("hand.another")}
            title={t("hand.another")}
            onMouseDown={(e) => e.stopPropagation()}
            onClick={(e) => {
              e.stopPropagation();
              onReroll?.();
            }}
            style={{ backgroundColor: dotBg }}
            className={cn("g-press pointer-events-auto grid shrink-0 place-items-center rounded-full text-[#fff] shadow-[0_0_0_0.5px_var(--edge)] outline-none focus-visible:ring-2 focus-visible:ring-ink/35", phone ? "size-4" : "size-5")}
          >
            <RefreshCw size={phone ? 9 : 11} strokeWidth={3} aria-hidden />
          </button>
          <button
            type="button"
            data-card-name=""
            aria-pressed={naming}
            aria-label={nameAction}
            title={nameAction}
            onMouseDown={(e) => e.stopPropagation()}
            onClick={(e) => {
              e.stopPropagation();
              onPickName?.();
            }}
            className="g-press pointer-events-auto -mx-1 flex min-w-0 cursor-pointer rounded-md px-1 text-left outline-none hover:g-picked focus-visible:ring-1 focus-visible:ring-ink/30"
          >
            <span dir="auto" className="min-w-0 truncate">{shown}</span>
          </button>
        </div>
      ) : modelTitle ? (
        <span title={title} className={cn("relative block shrink-0 line-clamp-2 font-semibold break-words", phone ? "mt-1 text-[12px] leading-[1.2]" : "mt-2 text-[14.5px] leading-[1.2]")}>{title}</span>
      ) : (
        <span title={title} className={cn("relative block shrink-0 truncate font-semibold", CARD_TITLE[phone ? 1 : 0])}>{title}</span>
      )}
      {held && !on ? (
        <small data-card-held="" className={cn("relative mt-0.5 block truncate text-ink-3", phone ? "min-h-3.5 text-[10px] leading-3.5" : "min-h-4 text-[11.5px] leading-4")}>
          {t("hand.taken")}
        </small>
      ) : (
        <KindLine agent={c.agent} kind={agentName(c.agent)} label={label} titled={on || titled} logo={phone ? 10 : 11} className={cn("mt-0.5 text-ink-3", phone ? "text-[10px] leading-3.5" : "text-[11.5px] leading-4")} />
      )}
      <CardRunsLine text={runsText} more={mode} className={cn("text-ink-3", phone ? "min-h-3.5 text-[10px] leading-3.5" : "min-h-4 text-[11.5px] leading-4")} />
      <CardEffortLine level={effort} levels={entry?.efforts ?? models?.efforts} name={(l) => effortName(l, entry)} set={setEffort} mark={key} small={phone} className={cn("text-ink-3", phone ? "min-h-3.5 text-[10px] leading-3.5" : "min-h-4 text-[11.5px] leading-4")} />
      {canPickDir ? (
        <button
          type="button"
          data-card-dir=""
          aria-label={`${t("group.cwd")} · ${locationText}`}
          title={`${t("group.cwd")} · ${fullLocation}`}
          onMouseDown={(e) => e.stopPropagation()}
          onClick={(e) => {
            e.stopPropagation();
            openDirPicker();
          }}
          className={cn(
            "g-press relative mt-0.5 -mx-1 flex max-w-[calc(100%+0.5rem)] min-w-0 cursor-pointer items-center gap-1 rounded-md px-1 text-left text-ink-3 outline-none hover:g-picked hover:text-ink focus-visible:ring-1 focus-visible:ring-ink/30",
            phone ? "py-0 text-[10px] leading-3.5" : "py-0.5 text-[11px] leading-4",
          )}
        >
          <Folder size={phone ? 10 : 11} className="shrink-0" aria-hidden />
          <span dir="auto" className="min-w-0 truncate">{locationText}</span>
        </button>
      ) : (
        <small
          data-card-dir=""
          title={fullLocation}
          className={cn("relative mt-0.5 flex min-w-0 items-center gap-1 text-ink-3", phone ? "py-0 text-[10px] leading-3.5" : "py-0.5 text-[11px] leading-4")}
        >
          <Folder size={phone ? 10 : 11} className="shrink-0" aria-hidden />
          <span dir="auto" className="min-w-0 truncate">{locationText}</span>
        </small>
      )}
    </div>
    {menuItems.length > 0 && (
      <Menu.Root open={!!menuAt} onOpenChange={(open) => !open && setMenuAt(null)}>
        <MenuPortal>
          <Menu.Positioner anchor={anchor} side="bottom" align="start" sideOffset={4} collisionPadding={8} className="z-50">
            <MenuItems items={menuItems} label={c.name} />
          </Menu.Positioner>
        </MenuPortal>
      </Menu.Root>
    )}
    <input
      hidden
      ref={avatarInput}
      type="file"
      accept="image/png,image/jpeg,image/webp"
      onChange={(e) => {
        const f = e.target.files?.[0];
        e.target.value = "";
        if (!f) return;
        setCropSrc((prev) => {
          if (prev) URL.revokeObjectURL(prev);
          return URL.createObjectURL(f);
        });
      }}
    />
    <Dialog.Root open={!!cropSrc} onOpenChange={(open) => !open && closeCrop()}>
      <DialogPortal>
        <Dialog.Backdrop className="fixed inset-0 z-50 bg-paper/70 backdrop-blur-sm transition-opacity duration-(--dur-2) data-ending-style:opacity-0 data-starting-style:opacity-0" />
        <Dialog.Popup className="g-pop glass float fixed top-1/2 left-1/2 z-50 w-[min(92vw,20rem)] -translate-x-1/2 -translate-y-1/2 rounded-2xl p-4 outline-none">
          {cropSrc && (
            <Crop
              src={cropSrc}
              onCancel={closeCrop}
              onDone={(blob) =>
                void shrink(blob, 256).then(asDataURL).then(
                  (dataUrl) => {
                    setPickedAvatar(dataUrl);
                    if (on) retune(withState(effort, pickedDir?.place, dataUrl));
                    closeCrop();
                  },
                  (e) => toast(t("me.avatar"), { error: true, description: memberError(e) }),
                )
              }
            />
          )}
        </Dialog.Popup>
      </DialogPortal>
    </Dialog.Root>
    </>
  );
}

/** The last card: most of it the + panel's key (as the bar's +), washed in the green of an agent
 *  at work; its foot the roles' page: 编辑角色卡, or, once a card was pointed at or pressed, that
 *  card small (its face and name in its colour), to edit (kumo, 2026-12-07). */
function MoreCard({ phone, channel, near, hue }: { phone: boolean; channel: string; near: Card | null; hue: number }) {
  return (
    <div className={cn("relative flex shrink-0 flex-col overflow-hidden rounded-[16px] bg-paper text-ink-3 shadow-[0_3px_10px_rgba(0,0,0,0.12),0_0_0_0.5px_var(--edge)]", phone ? "h-38 w-28" : "h-53 w-41", CARD_TRANS)}>
      <button type="button" aria-label={t("hand.add")} onClick={() => pressAdd(channel)} className="g-press grid flex-1 place-items-center bg-[color-mix(in_srgb,var(--run)_16%,var(--paper))] text-[color-mix(in_srgb,var(--run)_80%,var(--ink))] outline-none transition-[background-color] duration-(--dur-2) hover:bg-[color-mix(in_srgb,var(--run)_26%,var(--paper))]">
        <Plus size={phone ? 34 : 56} strokeWidth={1.2} />
      </button>
      {/* A node's roles are its own, not edited here. */}
      {!isFar(channel) && <button type="button" aria-label={t("hand.edit")} onPointerEnter={rolesBoardAhead} onPointerDown={rolesBoardAhead} onFocus={rolesBoardAhead} onClick={() => openRoles(near?.role?.id)} className={cn("g-press relative shrink-0 border-t border-edge whitespace-nowrap outline-none hover:text-ink", phone ? "h-9 text-[10.5px]" : "h-11 text-[12px]")}>
        <span className={cn("absolute inset-0 grid place-items-center transition-opacity duration-(--dur-2)", near ? "opacity-0" : "opacity-100")}>{t("hand.edit")}</span>
        <span className={cn("absolute inset-1.5 flex items-center gap-1.5 overflow-hidden rounded-[9px] px-1.5 text-ink transition-[opacity,background-color] duration-(--dur-2)", near ? "opacity-100" : "opacity-0")} style={{ backgroundColor: `color-mix(in srgb, ${cardTint(hue, near?.role?.color)} 22%, var(--paper))` }}>
          {near && (
            <>
              <span className="grid size-5 shrink-0 place-items-center overflow-hidden rounded-face bg-paper shadow-[0_0_0_0.5px_var(--edge)]">
                {near.avatar ? <img src={near.avatar} alt="" draggable={false} onLoad={(e) => keepPicBitmap(e.currentTarget, near.avatar!, 20)} className="size-full object-cover" /> : <Logo agent={near.agent} size={11} />}
              </span>
              <span className="min-w-0 flex-1 truncate text-left text-[11.5px] font-semibold">{near.name}</span>
              <Pencil size={11} className="shrink-0 text-ink-3" />
            </>
          )}
        </span>
      </button>}
    </div>
  );
}

function nameHue(name: string): number {
  let h = 2166136261;
  for (let i = 0; i < name.length; i++) {
    h ^= name.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return (h >>> 0) % 360;
}

/** A card behind the one being named (NameHandCard, GenericHandCard): the hand card's frame
 *  (CARD_BOX, its face and title where a hand card has them, so a name taken lands in place); the
 *  one on: its band its colour whole and ticked, as a hand card picked (kumo, 2026-12-15: no
 *  outline, no 当前). */
function BehindCard({ tint, on, held = false, phone, face, title, wrapTitle = false, lines, ...key }: {
  tint: string;
  on: boolean;
  held?: boolean;
  phone: boolean;
  face: ReactNode;
  title: string;
  wrapTitle?: boolean;
  lines?: ReactNode;
} & ComponentProps<"button">) {
  return (
    <button
      type="button"
      aria-pressed={on}
      disabled={held}
      {...key}
      style={{ "--tint": tint } as CSSProperties}
      className={cn(
        "group/nc g-press relative flex shrink-0 cursor-pointer flex-col overflow-hidden rounded-[16px] bg-paper text-left text-ink outline-none select-none focus-visible:ring-2 focus-visible:ring-ink/30 disabled:cursor-default",
        CARD_BOX[phone ? 1 : 0],
        CARD_TRANS,
        held && "opacity-50",
        "shadow-[0_3px_10px_rgba(0,0,0,0.12),0_0_0_0.5px_var(--edge)]",
      )}
    >
      <span
        aria-hidden
        className={cn(
          CARD_BAND,
          "transition-[background-color] duration-(--dur-2) ease-(--ease-out)",
          on ? "bg-(--tint)" : "bg-[color-mix(in_srgb,var(--tint)_22%,var(--paper))] group-hover/nc:bg-[color-mix(in_srgb,var(--tint)_36%,var(--paper))]",
        )}
      />
      <span
        className={cn(
          "absolute grid place-items-center rounded-full bg-[#fff] text-[#111] shadow-sm transition-[opacity,transform] duration-(--dur-2) ease-(--ease-out)",
          phone ? "top-1.5 right-1.5 size-4.5" : "top-3 right-3 size-5.5",
          on ? "scale-100 opacity-100" : "scale-75 opacity-0",
        )}
      >
        <Check size={phone ? 10 : 13} strokeWidth={3} />
      </span>
      {face}
      <span
        data-behind-title=""
        dir="auto"
        title={title}
        className={cn(
          "relative block shrink-0 font-semibold",
          wrapTitle ? (phone ? "mt-1 line-clamp-2 text-[12px] leading-[1.2] break-words" : "mt-2 line-clamp-2 text-[14.5px] leading-[1.2] break-words") : cn("truncate", CARD_TITLE[phone ? 1 : 0]),
        )}
      >
        {title}
      </span>
      {lines}
    </button>
  );
}

/** A name the card being named may take: the name, its face the name's first letters on the
 *  colour its letters give. */
function NameHandCard({ entry, current, phone, onPick }: { entry: NamePoolEntry; current: boolean; phone: boolean; onPick: () => void }) {
  const monogram = Array.from(entry.name.trim()).slice(0, 2).join("");
  return (
    <BehindCard
      data-name-card={entry.name}
      onClick={onPick}
      tint={cardTint(nameHue(entry.name))}
      on={current}
      phone={phone}
      title={entry.name}
      face={
        <span className={cn(FACE_RING, "grid place-items-center overflow-hidden rounded-face bg-paper font-semibold text-ink", CARD_FACE[phone ? 1 : 0], phone ? "text-[14px]" : "text-[21px]")}>
          {monogram}
        </span>
      }
    />
  );
}

/** A decoration card pushed out to the right of the picked left card(s) (kumo #1, #7): shows
 *  its avatar (or sparkle mark), reserved name, folder, and colour band; clicking applies or
 *  removes its appearance on the currently focused picked card. */
function DecorHandCard({ role, current, held, phone, onPick }: { role: Role; current: boolean; held: boolean; phone: boolean; onPick: () => void }) {
  const own = role.agentName?.trim() ?? "";
  const folder = folderOf(role);
  const where = folder ? folder.split("/").join(" / ") : t("role.decor");
  const line = cn("relative mt-0.5 block shrink-0 truncate text-ink-3", phone ? "min-h-3.5 text-[10px] leading-3.5" : "min-h-4 text-[11.5px] leading-4");
  return (
    <BehindCard
      data-decor-card={role.id}
      onClick={onPick}
      title={own || t("role.decor")}
      tint={cardTint(nameHue(role.id), role.color)}
      on={current}
      held={held}
      phone={phone}
      face={
        role.avatar ? (
          <RoleFace role={role} size={FACE_PX[phone ? 1 : 0]} className={cn(FACE_RING, "bg-paper", CARD_FACE[phone ? 1 : 0])} />
        ) : (
          <span className={cn(FACE_RING, "grid place-items-center overflow-hidden rounded-face bg-paper text-ink-3", CARD_FACE[phone ? 1 : 0])}>
            <Palette size={phone ? 18 : 26} aria-hidden />
          </span>
        )
      }
      lines={
        <>
          <span data-decor-where="" dir="auto" className={line}>{where}</span>
          {held && <span data-decor-held="" className={line}>{t("hand.taken")}</span>}
        </>
      }
    />
  );
}

/** Right-half bottom selector bar in split decor stage (kumo #41, #42): Random draw tab,
 *  decor folder filters (with subfolder navigation), and Shuffle when more decors exist. */
function HandDecorBar({ compact, tab, decors, onTab, onMore }: { compact?: boolean; tab: string; decors: readonly Role[]; onTab: (tab: string) => void; onMore?: () => void }) {
  const top = tab && tab !== UNGROUPED ? tab.split("/")[0]! : "";
  const row = useRef<HTMLDivElement>(null);
  const stay = useStayPut(row);
  useHorizontalWheel(row);
  const tabKey = (key: string, label: string, icon?: ReactNode) => (
    <button key={key || "-"} type="button" data-stay={"dtab:" + key} data-decor-tab={key === UNGROUPED ? "-" : key} aria-pressed={tab === key} onClick={() => onTab(key)} className={tab === key ? DRILL_ON : DRILL_CHIP}>
      {icon}
      <span dir="auto" className="max-w-32 truncate">{label}</span>
    </button>
  );
  const folderIcon = <Folder size={13} className="shrink-0" aria-hidden />;
  const roots = subfolders(decors, "");
  return (
    <div
      ref={row}
      onClickCapture={stay}
      data-hand-decor-bar=""
      className={cn(
        "no-bar pointer-events-auto flex max-w-full shrink-0 items-center gap-1.5 overflow-x-auto overscroll-x-contain py-1",
        compact ? "h-full px-1" : "mt-1 h-11 px-4",
      )}
    >
      {top ? (
        <>
          <button type="button" data-stay="back" data-decor-up="" aria-label={t("hand.back")} onClick={() => onTab(parentOf(tab))} className={DRILL_BACK}>
            <ChevronLeft size={14} className="shrink-0" aria-hidden />
          </button>
          {tabKey(top, top, folderIcon)}
          {subfolders(decors, top).map((f) => tabKey(f, folderName(f), folderIcon))}
        </>
      ) : (
        <>
          {tabKey("", t("hand.random"), <Shuffle size={13} className="shrink-0" aria-hidden />)}
          {roots.map((f) => tabKey(f, f, folderIcon))}
          {roots.length > 0 && cardsIn(decors, "").length > 0 && tabKey(UNGROUPED, t("role.folderUngrouped"))}
          {!tab && onMore && (
            <button type="button" data-stay="more" data-decor-more="" onClick={onMore} className={DRILL_CHIP}>
              <RefreshCw size={12} className="shrink-0" aria-hidden />
              <span>{t("hand.moreNames")}</span>
            </button>
          )}
        </>
      )}
    </div>
  );
}

/** A generic role card the card being named may wear: its face, its reserved name (none: its
 *  label, else 通用), on the next line its folder in one line ("邦多利 / MyGO!!!!!"; none: its
 *  label under a reserved name); its colour only the band's (none: the one its id gives), no code
 *  written (kumo, 2026-12-15). One whose reserved name is held: faint, 已占用 next, not put on. */
function GenericHandCard({ role, current, held, phone, onPick }: { role: Role; current: boolean; held: boolean; phone: boolean; onPick: () => void }) {
  const own = role.agentName?.trim() ?? "";
  const label = role.name.trim();
  const folder = folderOf(role);
  const where = folder ? folder.split("/").join(" / ") : own ? label : "";
  const line = cn("relative mt-0.5 block shrink-0 truncate text-ink-3", phone ? "min-h-3.5 text-[10px] leading-3.5" : "min-h-4 text-[11.5px] leading-4");
  return (
    <BehindCard
      data-generic={role.id}
      onClick={onPick}
      title={own || label || t("role.generic")}
      tint={cardTint(nameHue(role.id), role.color)}
      on={current}
      held={held}
      phone={phone}
      face={<RoleFace role={role} size={FACE_PX[phone ? 1 : 0]} className={cn(FACE_RING, "bg-paper", CARD_FACE[phone ? 1 : 0])} />}
      lines={
        <>
          <span data-generic-where="" dir="auto" className={line}>{where}</span>
          {held && <span data-generic-held="" className={line}>{t("hand.taken")}</span>}
        </>
      }
    />
  );
}

/** Under the hand while a card is named (kumo, 2026-12-15): back (the panel closed), then tabs:
 *  随机 (a draw of the generic cards and the free names; 换一批 another), the generic cards' folders,
 *  and 未分组 (those in none) where there are folders. In a folder: back (up), the folder, its
 *  subfolders; its cards in hand. */
function HandNameBar({ tab, generics, onBack, onTab, onMore }: { tab: string; generics: readonly Role[]; onBack: () => void; onTab: (tab: string) => void; onMore?: () => void }) {
  const top = tab && tab !== UNGROUPED ? tab.split("/")[0]! : "";
  // The key pressed stays where it was (stayput.ts): a folder's tab as its own, back and up as one.
  const row = useRef<HTMLDivElement>(null);
  const stay = useStayPut(row);
  useHorizontalWheel(row);
  const tabKey = (key: string, label: string, icon?: ReactNode) => (
    <button key={key || "-"} type="button" data-stay={"tab:" + key} data-name-tab={key === UNGROUPED ? "-" : key} aria-pressed={tab === key} onClick={() => onTab(key)} className={tab === key ? DRILL_ON : DRILL_CHIP}>
      {icon}
      <span dir="auto" className="max-w-32 truncate">{label}</span>
    </button>
  );
  const folderIcon = <Folder size={13} className="shrink-0" aria-hidden />;
  const roots = subfolders(generics, "");
  return (
    <div ref={row} onClickCapture={stay} data-hand-name-bar="" className="no-bar pointer-events-auto mt-3 flex max-w-full shrink-0 items-center gap-1.5 overflow-x-auto px-4 py-1">
      {top ? (
        <>
          <button type="button" data-stay="back" data-name-up="" aria-label={t("hand.back")} onClick={() => onTab(parentOf(tab))} className={DRILL_BACK}>
            <ChevronLeft size={14} className="shrink-0" aria-hidden />
          </button>
          {tabKey(top, top, folderIcon)}
          {subfolders(generics, top).map((f) => tabKey(f, folderName(f), folderIcon))}
        </>
      ) : (
        <>
          <button type="button" data-stay="back" data-name-back="" onClick={onBack} className={DRILL_BACK}>
            <ChevronLeft size={14} className="shrink-0" aria-hidden />
            <span>{t("hand.back")}</span>
          </button>
          {tabKey("", t("hand.random"), <Shuffle size={13} className="shrink-0" aria-hidden />)}
          {roots.map((f) => tabKey(f, f, folderIcon))}
          {roots.length > 0 && cardsIn(generics, "").length > 0 && tabKey(UNGROUPED, t("role.folderUngrouped"))}
          {!tab && onMore && (
            <button type="button" data-stay="more" data-name-more="" onClick={onMore} className={DRILL_CHIP}>
              <RefreshCw size={12} className="shrink-0" aria-hidden />
              <span>{t("hand.moreNames")}</span>
            </button>
          )}
        </>
      )}
    </div>
  );
}

/** Dynamic drill-down path bar placed right underneath the fan wheel (kumo, 2026-12-13):
 *  - Level 0 (recommended): server chips (local host + online linked nodes);
 *  - Level 1 (server): back chip to recommended + available agent kinds on that server;
 *  - Level 2 (agent): breadcrumb back to recommended / server + optional preset & start-key pills. */
function HandDrillBar({
  compact,
  drill,
  servers,
  activeServer,
  kindName,
  choices,
  preset,
  attach,
  lang,
  onRecommended,
  onServer,
  onAgent,
  onPrefetchAgent,
  onPreset,
  onAttach,
}: {
  compact?: boolean;
  drill: HandDrill;
  servers: readonly ServerChip[];
  activeServer?: ServerChip;
  kindName: (k: Agent) => string;
  choices?: AgentChoices;
  preset: string;
  attach: string;
  lang: string;
  onRecommended: () => void;
  onServer: (node: string) => void;
  onAgent: (node: string, agent: Agent) => void;
  onPrefetchAgent: (node: string, agent: Agent) => void;
  onPreset: (p: string) => void;
  onAttach: (a: string) => void;
}) {
  // The key pressed stays where it was (stayput.ts): a server's or a kind's key as the one that
  // stands for it on the next level.
  const row = useRef<HTMLDivElement>(null);
  const stay = useStayPut(row);
  useHorizontalWheel(row);
  const presets = choices?.presets?.presets ?? [];
  const activePreset = preset || choices?.presets?.default || presets[0]?.id || "";
  const start = startKeys(choices?.attached, "effort", lang, attach, activePreset, (id) => id);
  const { feat, featKey, featTag } = featKeys(start.keys, () => {
    const next = nextPick(start.keys);
    if (next !== undefined) onAttach(next);
  });

  // A server's kinds, a chip each: pressed, that kind's models there.
  const kindChips = (server: ServerChip) =>
    server.kinds.map((k) => (
      <button
        key={k}
        type="button"
        data-stay={"kind:" + k}
        data-drill-agent={k}
        onPointerEnter={() => onPrefetchAgent(server.id, k)}
        onPointerDown={() => onPrefetchAgent(server.id, k)}
        onClick={() => onAgent(server.id, k)}
        className={DRILL_CHIP}
      >
        <Logo agent={k} size={14} className="shrink-0" />
        <span className="truncate">{kindName(k)}</span>
      </button>
    ));
  // One server alone: its kinds straight away, no row of servers (none to choose among).
  const only = servers.length === 1 ? servers[0] : undefined;
  const visible = !(servers.length === 0 || (only && only.kinds.length === 0));
  useHorizontalWheel(row, visible);
  // Hide only if there are literally no servers or agents to browse.
  if (!visible) return null;

  return (
    <nav
      aria-label={t("hand.recommended")}
      data-hand-drill={drill.level}
      className={cn(
        "pointer-events-auto flex w-full shrink-0 items-center justify-center",
        compact ? "h-full" : "mt-1 h-11 px-3",
      )}
    >
      <div ref={row} onClickCapture={stay} className="no-bar flex max-w-full items-center gap-1.5 overflow-x-auto overscroll-x-contain px-1 py-1">
        {drill.level === "recommended" &&
          (only
            ? kindChips(only)
            : servers.map((s) => (
                <button
                  key={s.id || "local"}
                  type="button"
                  data-stay={"srv:" + s.id}
                  data-drill-server={s.id || "local"}
                  onClick={() => onServer(s.id)}
                  className={DRILL_CHIP}
                >
                  {s.id ? (
                    <PeerFace src={s.avatar} size={16} id={s.id} name={s.name} />
                  ) : (
                    <Server size={13} className="shrink-0 text-ink-3" aria-hidden />
                  )}
                  <span className="max-w-32 truncate">{s.name}</span>
                </button>
              )))}

        {drill.level === "server" && activeServer && (
          <>
            <button type="button" data-stay={"srv:" + activeServer.id} data-drill-back="recommended" onClick={onRecommended} className={DRILL_BACK}>
              <ChevronLeft size={14} className="shrink-0 text-ink-3" aria-hidden />
              {activeServer.id ? (
                <PeerFace src={activeServer.avatar} size={16} id={activeServer.id} name={activeServer.name} />
              ) : (
                <Server size={13} className="shrink-0 text-ink-3" aria-hidden />
              )}
              <span className="max-w-28 truncate">{activeServer.name}</span>
            </button>
            {activeServer.kinds.length > 0 && <span aria-hidden className="mx-0.5 h-4 w-px shrink-0 bg-edge" />}
            {kindChips(activeServer)}
          </>
        )}

        {drill.level === "agent" && (
          <>
            <button type="button" data-stay="rec" data-drill-back="recommended" onClick={onRecommended} className={DRILL_BACK}>
              <ChevronLeft size={14} className="shrink-0 text-ink-3" aria-hidden />
              <span>{t("hand.recommended")}</span>
            </button>
            {activeServer && !only && (
              <button type="button" data-stay={"srv:" + activeServer.id} data-drill-back="server" onClick={() => onServer(activeServer.id)} className={DRILL_BACK}>
                {activeServer.id ? (
                  <PeerFace src={activeServer.avatar} size={16} id={activeServer.id} name={activeServer.name} />
                ) : (
                  <Server size={13} className="shrink-0 text-ink-3" aria-hidden />
                )}
                <span className="max-w-24 truncate">{activeServer.name}</span>
              </button>
            )}
            <span data-stay={"kind:" + drill.agent} className="flex h-8 shrink-0 items-center gap-1.5 rounded-full border border-ink/15 bg-paper px-3 text-[12.5px] font-semibold text-ink pointer-coarse:h-9">
              <Logo agent={drill.agent} size={14} className="shrink-0" />
              <span className="truncate">{kindName(drill.agent)}</span>
            </span>
            {presets.length > 1 && (
              <>
                <span aria-hidden className="mx-0.5 h-4 w-px shrink-0 bg-edge" />
                {presets.map((pr) => {
                  const on = pr.id === activePreset;
                  return (
                    <button
                      key={pr.id}
                      type="button"
                      data-stay={"preset:" + pr.id}
                      aria-pressed={on}
                      onClick={() => {
                        const next = pr.id === choices?.presets?.default ? "" : pr.id;
                        onPreset(next);
                        if (attach && !startKeys(choices?.attached, "effort", lang, attach, pr.id, (id) => id).fits) onAttach("");
                      }}
                      className={on ? DRILL_ON : DRILL_CHIP}
                    >
                      {presetName(pr.id, pr)}
                    </button>
                  );
                })}
              </>
            )}
            {feat && featKey && (
              <span data-stay="feat" className="flex shrink-0 items-center gap-1 pl-0.5">
                {featKey}
                {featTag}
              </span>
            )}
          </>
        )}
      </div>
    </nav>
  );
}
