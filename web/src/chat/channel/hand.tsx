// The empty channel's hand of cards (kumo, 2026-12-07; docs/前端设计规范.md "空频道"): with no
// agent in it and nothing said, one line over a hand of this Iridium's roles (roles.tsx), fanned
// out (fanOf), on a strip that scrolls sideways where it does not fit (a phone's, a narrow pane's;
// a phone's sways slowly at rest). A card pressed is picked: pulled straight up out of the hand
// along its own tilt, in its place and its order (nothing ever stacked anew: kumo, 2026-12-08),
// its top whole above its neighbours, drawn in its full colour, ticked; several may be; let go, it
// slides back down the same way. On a strip, the one pressed is scrolled toward the middle. The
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
import { Menu } from "@base-ui/react/menu";
import { keepPicBitmap } from "../../piccache";
import { keepPreviousData, useQueryClient } from "@tanstack/react-query";
import { useQueries, useQuery } from "../../api/query";
import { Check, ChevronLeft, Folder, Pencil, Plus, Server, Trash2 } from "lucide-react";
import { useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type RefObject } from "react";
import { api } from "../../api/client";
import type { Agent, AgentChoices, ChannelMembers, KindUse, Model, NewMember, Role, Session } from "../../api/types.gen";
import { queryClient } from "../../api/client";
import { agentsAt, manages, useApps, useHostAccess, useMe } from "../../data";
import { FileBrowserHandle } from "../../filebrowser-trigger";
import { farNode, isFar, nodeIn } from "../../node";
import { nodeArg } from "../../places";
import { BRAND, CARD_GAP, cardTint, useHueNumbers } from "../../hues";
import { t, useLang } from "../../i18n";
import { effortName, localRoleLists, farKindsUsedQ, farRolesQ, recentKindsQ, roleModel, rolesBoardAhead, useRoles } from "../../roles";
import { openRoles } from "../../rolesopen";
import { errText, toast } from "../../toast";
import { useCarried, useList, useListRow, useSession } from "../../store";
import { MenuItems, type MenuItem } from "../../sidebar";
import { agentName, AGENTS, cn, fine, Logo, MenuPortal, PeerFace, PHONE, tilde, useLongPress, useMedia, useMenuAt, usePointAnchor } from "../../ui";
import { type At, choicesQ, draftDefault, draftEffort, HERE, knownModel, notePicked, pickedEffort } from "../choices";
import { CardEffortLine, CardRunsLine, featKeys, nextPick, pickedKey, presetName, startKeys } from "../meters";
import { addingAt, pressAdd } from "./adding";
import { farAt, farKind, farShared, wakeOn } from "./invite";
import { defaultFirst } from "./pick";
import { joining } from "./joining";
import { repick, toggle, undeal, useDealt, usePicks } from "./picks";
import { memberError } from "./key";

/** A card: what it shows, and who it brings in (a role, or a kind with its default model or, model
 *  set, with that one: its name). */
export type Card = { key: string; name: string; agent: Agent; avatar?: string; role?: Role; model?: string; sub?: string; node?: { id: string; name: string }; body: NewMember };

/** Online linked node's roles and shared kinds offered to a local empty channel's hand. */
export type FarNodeHand = { id: string; name: string; roles: readonly Role[]; kinds: readonly Agent[] };

/** Extra recency and linked-node inputs for handOf. */
export type HandMore = {
  used?: ReadonlyMap<Agent, number>;
  far?: readonly FarNodeHand[];
  farKindsUsed?: Readonly<Record<string, number>>;
  recent?: readonly KindUse[];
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
  const entries: Entry[] = [];
  let order = 0;
  for (const r of roles) {
    entries.push({
      card: { key: `role:${r.id}`, name: r.name, agent: r.agent, avatar: r.avatar, role: r, body: { role: r.id } },
      used: r.used ?? 0,
      isRole: true,
      isFar: false,
      order: order++,
    });
  }
  // Restore exact recent non-role launch configs (model, effort, preset, start key, avatar) per
  // (node, agent, model) instead of collapsing them into a bare default-model agent card.
  const localKindSet = new Set(kinds);
  const farById = new Map((extra?.far ?? []).map((f) => [f.id, { node: f, shared: new Set(f.kinds) }]));
  const seenKeys = new Set<string>();
  const recentScoped = new Set<string>();
  for (const u of extra?.recent ?? []) {
    const isFar = !!u.node;
    let nodeInfo: { id: string; name: string } | undefined;
    if (isFar) {
      const f = farById.get(u.node!);
      if (!f || !f.shared.has(u.agent)) continue;
      nodeInfo = { id: f.node.id, name: f.node.name };
    } else if (!localKindSet.has(u.agent)) {
      continue;
    }
    const model = u.model && knownModel(u.model) ? u.model : "";
    const key = isFar
      ? model
        ? `far:${u.node}:kind:${u.agent}:${model}`
        : `far:${u.node}:kind:${u.agent}`
      : model
        ? `kind:${u.agent}:${model}`
        : `kind:${u.agent}`;
    if (seenKeys.has(key)) continue;
    seenKeys.add(key);
    recentScoped.add(`${u.node ?? ""}/${u.agent}`);
    entries.push({
      card: {
        key,
        name: model || name(u.agent),
        agent: u.agent,
        avatar: u.avatar || undefined,
        model: model || undefined,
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
      used: u.used ?? 0,
      isRole: false,
      isFar,
      order: order++,
    });
  }
  for (const k of kinds) {
    const key = `kind:${k}`;
    if (seenKeys.has(key)) continue;
    entries.push({
      card: { key, name: name(k), agent: k, body: { agent: k } },
      // If a specific recent model config was restored for this kind, keep the bare default card
      // at the unused tail so it does not compete with the restored model card.
      used: recentScoped.has(`/${k}`) ? 0 : (extra?.used?.get(k) ?? 0),
      isRole: false,
      isFar: false,
      order: order++,
    });
  }
  for (const n of extra?.far ?? []) {
    const shared = new Set(n.kinds);
    for (const r of n.roles) {
      if (!shared.has(r.agent)) continue;
      entries.push({
        card: {
          key: `far:${n.id}:role:${r.id}`,
          name: r.name,
          agent: r.agent,
          avatar: r.avatar,
          role: r,
          node: { id: n.id, name: n.name },
          body: { node: n.id, agent: r.agent, role: r.id },
        },
        used: r.used ?? 0,
        isRole: true,
        isFar: true,
        order: order++,
      });
    }
    for (const k of n.kinds) {
      const key = `far:${n.id}:kind:${k}`;
      if (seenKeys.has(key)) continue;
      entries.push({
        card: {
          key,
          name: name(k),
          agent: k,
          node: { id: n.id, name: n.name },
          body: { node: n.id, agent: k },
        },
        used: recentScoped.has(`${n.id}/${k}`) ? 0 : (extra?.farKindsUsed?.[`${n.id}/${k}`] ?? 0),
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
  const more = kinds.map((k) => othersOf(asked(k), new Set(roles.filter((r) => r.agent === k && r.model).map((r) => r.model!))));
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
    .filter((r) => !isNode || shared.has(r.agent))
    .sort((a, b) => (b.used ?? 0) - (a.used ?? 0));
  if (roles.length > 0) {
    return roles.map((r) => ({
      key: isNode ? `far:${server.id}:role:${r.id}` : `role:${r.id}`,
      name: r.name,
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

/** The cards and drill-down server/agent metadata for the empty channel's hand. */
function useHandData(phone: boolean, channel: string, at: At, drill: HandDrill, preset: string, attach: string) {
  const far = isFar(channel);
  const me = useMe().data;
  const full = manages(me);
  const rolesVer = useCarried<number>("roles") ?? 0;
  // A node's channel: that node's roles and kinds (one-hop boundary; docs/link.md "对方 agent 的操作").
  const roles = useRoles(farNode(channel));
  const info = useQuery(agentsAt(channel)).data;
  // The kinds detected, the one this person started last first.
  const used = kindsUsed(useList(), me?.id);
  const kinds = AGENTS.filter((k) => (info ?? []).some((a) => a.agent === k && !a.missing)).sort((a, b) => (used.get(b) ?? 0) - (used.get(a) ?? 0));
  const kindName = (k: Agent) => (info ?? []).find((a) => a.agent === k)?.name || agentName(k);
  // Local channel for managers: also mix in online linked Iridiums' offered roles and shared kinds.
  const appsData = useApps().data;
  const localHost = appsData?.ownName || appsData?.apps?.find((a) => a.host)?.name || t("group.here");
  const farNodes = !far && full ? (appsData?.apps ?? []).filter((a) => a.type === "iridium" && a.online && a.far) : [];
  const farRoleResults = useQueries({
    queries: farNodes.map((a) => ({ ...farRolesQ(a.id, undefined, rolesVer), placeholderData: keepPreviousData })),
  });
  const farKindsUsed = useQuery({ ...farKindsUsedQ(rolesVer), placeholderData: keepPreviousData, enabled: farNodes.length > 0 }).data;
  const recent = useQuery({ ...recentKindsQ(rolesVer), placeholderData: keepPreviousData, enabled: !far && full }).data;
  const logins = appsData?.logins ?? [];
  const farHand: FarNodeHand[] = farNodes.map((a, i) => ({
    id: a.id,
    name: a.name,
    roles: farRoleResults[i]?.data ?? [],
    kinds: farShared(a, logins).map(farKind).filter((k): k is Agent => !!k),
  }));
  const servers: ServerChip[] = [];
  if (!far && (roles.length > 0 || kinds.length > 0)) {
    servers.push({ id: "", name: localHost, kinds, roles });
  }
  for (let i = 0; i < farNodes.length; i++) {
    const a = farNodes[i]!;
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
  const few = roles.length + kinds.length + farCount < LEAST;
  // One query a kind, the kinds a fixed list: as many hooks at each draw.
  const asked = AGENTS.map((k) => useQuery({ ...choicesQ(k, at), enabled: few && kinds.includes(k) }).data);
  const drillAt: At = drill.level === "agent" && drill.node ? farAt(drill.node, drill.agent) : at;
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
    far ? undefined : { used, far: farHand, farKindsUsed, recent },
  );

  let cards: Card[] = recommended;
  const activeServer = drill.level === "recommended" ? undefined : servers.find((s) => s.id === drill.node);
  if (drill.level === "server" && activeServer) {
    cards = serverRoleCards(activeServer, kindName);
  } else if (drill.level === "agent") {
    const nodeInfo = drill.node && activeServer ? { id: activeServer.id, name: activeServer.name } : undefined;
    cards = agentModelCards(drill.agent, drillChoices, kindName, nodeInfo, { preset, attach });
  }

  return { cards, servers, kinds, kindName, activeServer, drillChoices, far };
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

/** The hand, anchored over the resting composer height, while show; it fades as it goes. */
export function Hand({ channel, show: blank }: { channel: string; show: boolean }) {
  const lang = useLang();
  const qc = useQueryClient();
  const phone = useMedia(PHONE);
  const far = isFar(channel);
  const where: At = far ? { channel } : HERE;
  const [drill, setDrill] = useState<HandDrill>({ level: "recommended" });
  const [drillPreset, setDrillPreset] = useState("");
  const [drillAttach, setDrillAttach] = useState("");
  const { cards, servers, kinds: localKinds, kindName, activeServer, drillChoices } = useHandData(phone, channel, where, drill, drillPreset, drillAttach);
  // If a previously selected server goes offline/disappears, gracefully return to recommended.
  if (drill.level !== "recommended" && !far && !activeServer) {
    setDrill({ level: "recommended" });
  }
  const drillKey = drill.level === "recommended" ? "rec" : drill.level === "server" ? `srv:${drill.node}` : `agt:${drill.node}:${drill.agent}`;
  const enterServer = (node: string) => {
    setDrillPreset("");
    setDrillAttach("");
    setDrill({ level: "server", node });
  };
  const enterAgent = (node: string, agent: Agent) => {
    setDrillPreset("");
    setDrillAttach("");
    setDrill({ level: "agent", node, agent });
  };
  const backToRecommended = () => {
    setDrillPreset("");
    setDrillAttach("");
    setDrill({ level: "recommended" });
  };
  const picked = usePicks(channel);
  const dealtHere = useDealt(channel);
  // None in a channel made at another Iridium's folder (addingAt): its agents are that node's,
  // added through the + on its tab, not this one's roles (2026-12-08).
  const show = blank && !dealtHere && !addingAt(channel);
  const [there, setThere] = useState(show);
  if (show && !there) setThere(true);
  // Each card its face's colour, a mark's its agent's (BRAND), only nudged apart from one alike.
  const hues = useHueNumbers(cards.map((c) => [c.key, c.avatar, BRAND[c.agent]]), CARD_GAP);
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
  const cw = phone ? 140 : 164;
  const ch = phone ? 180 : 212;
  const n = cards.length;
  const showMore = drill.level !== "agent";
  const totalSlots = showMore ? n + 1 : n;
  const fan = useMemo(() => fanOf(totalSlots, w, cw), [totalSlots, w, cw]);
  const strip = useRef<HTMLDivElement>(null);
  const slots = useRef<(HTMLDivElement | null)[]>([]);
  const wheelRaf = useRef(0);
  const scrollingUntil = useRef(0);
  // Apply each card's live GPU transform directly to its slot element (never via React inline
  // style) so re-renders never overwrite or fight live wheel rotation during momentum scrolls.
  const syncWheel = useCallback(() => {
    const el = strip.current;
    if (!el || !w) return;
    const sl = el.scrollLeft;
    for (let i = 0; i < totalSlots; i++) {
      const node = slots.current[i];
      if (!node) continue;
      const p = fan.slot(i, sl);
      node.style.transform = `translate3d(${p.x.toFixed(1)}px, ${p.y.toFixed(1)}px, 0) rotate(${p.r.toFixed(2)}deg)`;
    }
  }, [fan, totalSlots, w]);
  const onStripScroll = useCallback(() => {
    scrollingUntil.current = performance.now() + 140;
    if (wheelRaf.current) return;
    wheelRaf.current = requestAnimationFrame(() => {
      wheelRaf.current = 0;
      syncWheel();
    });
  }, [syncWheel]);
  useEffect(() => () => {
    if (wheelRaf.current) cancelAnimationFrame(wheelRaf.current);
  }, []);
  // Non-passive wheel listener: lets macOS trackpad horizontal swipes (deltaX) run natively at
  // 120Hz with full momentum, while cleanly turning pure vertical mouse/trackpad scroll into
  // horizontal wheel rotation without vertical overscroll bounce.
  useEffect(() => {
    const el = strip.current;
    if (!el || !there) return;
    const onWheel = (e: WheelEvent) => {
      if (fan.track <= w) return;
      const scale = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? w : 1;
      const dx = e.deltaX * scale;
      const dy = e.deltaY * scale;
      // Native horizontal scroll (Mac trackpad two-finger swipe, tilt wheel, diagonal swipe).
      if (Math.abs(dx) > 0 && Math.abs(dy) <= Math.abs(dx) * 2.5) return;
      if (dy === 0) return;
      const max = el.scrollWidth - el.clientWidth;
      if (max <= 0) return;
      if ((dy < 0 && el.scrollLeft <= 0) || (dy > 0 && el.scrollLeft >= max - 1)) return;
      e.preventDefault();
      el.scrollLeft += dy;
    };
    el.addEventListener("wheel", onWheel, { passive: false });
    return () => el.removeEventListener("wheel", onWheel);
  }, [fan.track, w, there]);
  // Reset scroll position ONLY on initial mount, viewport width change, or explicit drill-down
  // transition — never on hover/pick re-renders (which would otherwise slam scrollLeft back to 0).
  useLayoutEffect(() => {
    const el = strip.current;
    if (!el || !w) return;
    el.scrollTo({ left: fan.rest, behavior: "instant" });
  }, [fan.rest, w, there, drillKey]);
  // Keep wheel angles aligned synchronously after layout/card-count/drill updates without touching scrollLeft.
  useLayoutEffect(() => {
    syncWheel();
  }, [syncWheel, there, drillKey]);
  /** Card i pressed on a strip that scrolls: spin it smoothly toward the center of the wheel. */
  const toward = (i: number) => strip.current?.scrollTo({ left: Math.max(0, Math.min(fan.track - w, fan.slot(i).x + cw / 2 - w / 2)), behavior: "smooth" });
  if (!there) return null;
  // Keep enough vertical room under the wheel arc so cards curving into view at viewport edges
  // never clip their lower corners.
  const edge = wheelArc(w, w / 2, fan.radius, fan.maxDeg);
  const low = Math.max(
    edge.y + (cw / 2) * Math.sin((Math.abs(edge.r) * Math.PI) / 180),
    ...Array.from({ length: totalSlots }, (_, i) => fan.slot(i)).map((p) => p.y + (cw / 2) * Math.sin((Math.abs(p.r) * Math.PI) / 180)),
  );
  const foot = (phone ? 10 : 18) + Math.min(low, phone ? 36 : 48);
  // React owns only static positioning on the slot; transform is updated exclusively by syncWheel.
  const slotBox = (i: number): CSSProperties => ({ position: "absolute", left: 0, bottom: foot, zIndex: i + 1 });
  const hoverCard = (c: Card) => {
    if (performance.now() < scrollingUntil.current) return;
    setNear((prev) => (c.node ? (prev === null ? prev : null) : prev?.key === c.key ? prev : c));
  };
  return (
    <>
    {/* The room over the resting composer, measured (its child: what 30vh is now). */}
    <div ref={roomRef} aria-hidden className="pointer-events-none invisible absolute inset-x-0 top-0" style={{ bottom: HAND_BOTTOM }}>
      <i className="absolute block h-[30vh] w-0" />
    </div>
    <div
      ref={box}
      onTransitionEnd={(e) => e.target === e.currentTarget && !show && setThere(false)}
      className={cn("pointer-events-none absolute inset-x-0 z-1 flex flex-col items-center justify-center transition-opacity duration-(--dur-3) ease-(--ease-out)", !room && "top-0", phone ? (room ? "" : "pt-[20vh]") : "pt-[2vh]", !show && "opacity-0")}
      style={room ? { bottom: HAND_BOTTOM, height: room.h, paddingTop: phone ? Math.round(room.top * 0.65) : undefined } : { bottom: HAND_BOTTOM }}
    >
      {/* Only the I and the r in the page's ink (kumo, 2026-12-07: in every language as written). */}
      <p className={cn("m-0 px-4 text-center tracking-[0.01em] text-ink-4", phone ? "mb-2 text-[calc(19px*var(--s))]" : "mb-8 text-[calc(26px*var(--s))]")}>
        <b className="font-bold text-ink">I</b>nvite any harness, <b className="font-bold text-ink">r</b>un anywhere.
      </p>
      {/* A large fan-shaped wheel strip that scrolls sideways where the fan does not fit (native
          Mac horizontal trackpad, vertical mouse wheel, touch swipe); cards curve smoothly along
          the wheel arc without mutating scrollWidth. */}
      <div
        ref={strip}
        onScroll={onStripScroll}
        className="no-bar pointer-events-auto w-full shrink-0 touch-pan-x overflow-x-auto overflow-y-hidden overscroll-x-contain"
        style={{ height: ch + foot + (phone ? 18 : 26), marginTop: phone ? 0 : 8 }}
      >
        <div key={drillKey} className={cn("g-fade relative h-full overflow-hidden", phone && !fan.overflow && "g-drift")} style={{ width: fan.track, "--drift-amp": "6px" } as CSSProperties}>
          {cards.map((c, i) => (
            <div key={c.key} ref={(el) => { slots.current[i] = el; }} style={slotBox(i)} className={cn("group", WHEEL_SLOT)}>
              <CardKey c={c} channel={channel} at={where} hue={hues.get(c.key) ?? 250} on={picked.some((x) => x.key === c.key)} phone={phone} near={() => hoverCard(c)} press={(as, pointer) => show && (setNear(c.node ? null : c), toggle(channel, as), toward(i), pointer && keysToComposer(channel))} retune={(as) => repick(channel, as)} />
            </div>
          ))}
          {showMore && (
            <div ref={(el) => { slots.current[n] = el; }} style={slotBox(n)} className={WHEEL_SLOT}>
              <MoreCard phone={phone} channel={channel} near={near && !near.node && cards.some((c) => c.key === near.key) ? near : null} hue={near ? (hues.get(near.key) ?? 250) : 250} />
            </div>
          )}
        </div>
      </div>
      <HandDrillBar
        drill={drill}
        far={far}
        servers={servers}
        localKinds={localKinds}
        activeServer={activeServer}
        kindName={kindName}
        choices={drillChoices}
        preset={drillPreset}
        attach={drillAttach}
        lang={lang}
        onRecommended={backToRecommended}
        onServer={enterServer}
        onAgent={enterAgent}
        onPrefetchAgent={(node, agent) => void qc.prefetchQuery(choicesQ(agent, node ? farAt(node, agent) : where))}
        onPreset={setDrillPreset}
        onAttach={setDrillAttach}
      />
    </div>
    </>
  );
}

/** After a pointer's press on a card (computer): the keys the composer's of channel ch if they
 *  were nowhere, so Enter sends the cards picked. */
function keysToComposer(ch: string) {
  if (!fine() || (document.activeElement && document.activeElement !== document.body)) return;
  document.querySelector<HTMLElement>(`[data-keep="composer:${CSS.escape(ch)}"]`)?.focus({ preventScroll: true });
}

/** A card's live GPU-composited slot on the fan wheel (transform written via rAF in syncWheel). */
const WHEEL_SLOT = "will-change-transform";
/** Smooth visual feedback transitions (color, shadow, ring) without vertical movement. */
const CARD_TRANS = "transition-[background-color,box-shadow,color] duration-(--dur-2) ease-(--ease-out)";


/** A role's card (or a kind's): face, name, what runs it, its working host/folder (clickable to
 *  open the file browser and change where this card starts), and its persona's first line, on the
 *  paper under a band of its colour. Picked: the band deepens (its colour whole, gone over to it
 *  as an animation, no gradient once there), raised a little, ticked; the rest as it was (kumo,
 *  2026-12-07). Exported for its test. */
export function CardKey({ c, channel, at, hue, on, phone, near, press, retune }: { c: Card; channel: string; at: At; hue: number; on: boolean; phone: boolean; near: () => void; press: (as: Card, pointer: boolean) => void; retune: (as: Card) => void }) {
  const lang = useLang();
  const qc = useQueryClient();
  const appsData = useApps().data;
  const full = useHostAccess();
  const filesHandle = useContext(FileBrowserHandle);
  const channelRow = useListRow(channel);
  const channelState = useSession(channel);
  const channelSession = channelRow ?? channelState;
  // The level set on its chip (kumo, 2026-12-08: the chip dragged): what this card starts at.
  const [over, setOver] = useState("");
  // Per-card working directory picked from the file browser (kumo, 2026-12-13).
  const [pickedDir, setPickedDir] = useState<{ display: string; place: string } | null>(null);
  const cardAt = c.node ? farAt(c.node.id, c.agent) : at;
  const models = useQuery(choicesQ(c.agent, cardAt)).data;
  // What runs it, a line each: the agent, its model, its effort; no "·" between (kumo,
  // 2026-12-07). A model not known (pi's "unknown/unknown"): none said.
  const def = draftDefault(models).def;
  const value = c.role?.model ?? c.body.model ?? "";
  const entry = value ? models?.models.find((m) => m.value === value || m.resolved === value || m.name === value) : def;
  const model = c.role
    ? roleModel(c.role, models?.models)
    : entry && knownModel(entry.value)
      ? entry.name
      : (c.model ?? (def && knownModel(def.value) ? def.name : ""));
  const title = !c.role && c.body.model && entry && knownModel(entry.value) ? entry.name : c.name;
  const avatar = c.avatar || entry?.avatar;
  // The effort it starts at: a role's own (kumo, 2026-12-08), a restored recent launch's exact
  // effort (c.body.effort), else the level last picked for its model.
  const effort = draftEffort(models, value, over || c.role?.effort || c.body.effort || pickedEffort(models, value));
  const withState = (level: string, cwdPlace?: string): Card => {
    const pickedModel = !c.role && entry && knownModel(entry.value) ? entry.value : c.body.model;
    const body: NewMember = { ...c.body, ...(pickedModel ? { model: pickedModel } : {}), ...(level ? { effort: level } : {}), ...(cwdPlace ? { cwd: cwdPlace } : {}) };
    return { ...c, name: title, avatar, body };
  };
  // A level set on its chip: the start of this card only (a role is not saved); a kind's, also the
  // level last picked for its model, as the + panel keeps it. Picked already: picked as it is now.
  const setEffort = (level: string) => {
    setOver(level);
    if (!c.role && !c.node) notePicked(qc, c.agent, value, level);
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
    full &&
    !!filesHandle &&
    (c.node ? !!nodeApp && nodeApp.online && (!nodeApp.linkGrant || nodeApp.linkGrant.bash) : !farChannel);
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
    try {
      await api.deleteRole(roleId);
      if (on) toggle(channel, c);
      qc.setQueriesData<Role[]>(localRoleLists, (old) => old?.filter((r) => r.id !== roleId));
    } catch (e) {
      toast(t("err.action"), { error: true, description: errText(e) });
    }
  };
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
  ];
  const lp = useLongPress((pt) => { if (menuItems.length > 0) setMenuAt(pt); }, { suppressTouchClick: true });
  // A role's (or model card's) dsh mode and start key (UltraCode), beside its model and effort.
  const preset = c.role?.preset ?? c.body.preset ?? "";
  const mode = preset ? presetName(preset, models?.presets?.presets.find((p) => p.id === preset)) : "";
  const key = pickedKey(models?.attached, lang, c.role?.attach ?? c.body.attach ?? "", preset || models?.presets?.default || "");
  const runsText =
    c.sub !== undefined
      ? c.sub
      : !c.role && c.body.model && title === model
        ? (entry?.group ?? "")
        : model && knownModel(model)
          ? model
          : "";
  // Its own colour (Role.color), else its hue's. Mixed in sRGB: in OKLCH the paper's hue (0)
  // would pull the wash toward red.
  const tint = cardTint(hue, c.role?.color);
  return (
    // The card's press is a key over the whole of it, under its words (which let a pointer through
    // to it), so the effort's chip and the working-directory button sit cleanly above it.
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
        phone ? "h-45 w-35 p-3" : "h-53 w-41 p-3.5",
        CARD_TRANS,
        on
          ? "shadow-[0_6px_16px_rgba(0,0,0,0.16),0_0_0_0.5px_var(--edge)]"
          : "shadow-[0_3px_10px_rgba(0,0,0,0.12),0_0_0_0.5px_var(--edge)] group-hover:shadow-[0_6px_16px_rgba(0,0,0,0.14),0_0_0_0.5px_var(--edge)]",
      )}
    >
      <button
        type="button"
        data-card-pick=""
        aria-pressed={on}
        aria-label={title}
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
          "absolute inset-x-0 top-0 transition-[background-color] duration-(--dur-2) ease-(--ease-out)",
          phone ? "h-12.5" : "h-[34%]",
          on ? "bg-(--tint)" : "bg-[color-mix(in_srgb,var(--tint)_22%,var(--paper))] group-hover:bg-[color-mix(in_srgb,var(--tint)_36%,var(--paper))]",
        )}
      />
      <span
        className={cn(
          "absolute top-3 right-3 grid size-5.5 place-items-center rounded-full bg-[#fff] text-[#111] shadow-sm transition-[opacity,transform] duration-(--dur-2) ease-(--ease-out)",
          on ? "scale-100 opacity-100" : "scale-75 opacity-0",
        )}
      >
        <Check size={13} strokeWidth={3} />
      </span>
      <span className={cn("relative mb-auto grid place-items-center overflow-hidden rounded-face bg-paper text-ink shadow-[0_0_0_0.5px_var(--edge)]", phone ? "size-11" : "size-13")}>
        {avatar ? <img src={avatar} alt="" draggable={false} onLoad={(e) => keepPicBitmap(e.currentTarget, avatar, phone ? 44 : 52)} className="size-full object-cover" /> : <Logo agent={c.agent} size={phone ? 24 : 28} />}
      </span>
      <span className={cn("relative block shrink-0 truncate font-semibold", phone ? "text-[14px] leading-4.5" : "text-[15px] leading-5")}>{title}</span>
      <small className="relative mt-0.5 flex min-w-0 items-center gap-1 text-[11.5px] leading-4 text-ink-3">
        <Logo agent={c.agent} size={11} className="shrink-0" />
        <span className="truncate">{agentName(c.agent)}</span>
      </small>
      <CardRunsLine text={runsText} more={mode} className="min-h-4 text-[11.5px] leading-4 text-ink-3" />
      <CardEffortLine level={effort} levels={entry?.efforts ?? models?.efforts} name={(l) => effortName(l, entry)} set={setEffort} mark={key} small={phone} className="min-h-4 text-[11.5px] leading-4 text-ink-3" />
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
          className="g-press relative mt-0.5 -mx-1 flex max-w-[calc(100%+0.5rem)] min-w-0 cursor-pointer items-center gap-1 rounded-md px-1 py-0.5 text-left text-[11px] leading-4 text-ink-3 outline-none hover:g-picked hover:text-ink focus-visible:ring-1 focus-visible:ring-ink/30"
        >
          <Folder size={11} className="shrink-0" aria-hidden />
          <span dir="auto" className="min-w-0 truncate">{locationText}</span>
        </button>
      ) : (
        <small
          data-card-dir=""
          title={fullLocation}
          className="relative mt-0.5 flex min-w-0 items-center gap-1 py-0.5 text-[11px] leading-4 text-ink-3"
        >
          <Folder size={11} className="shrink-0" aria-hidden />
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
    </>
  );
}

/** The last card: most of it the + panel's key (as the bar's +), washed in the green of an agent
 *  at work; its foot the roles' page: 编辑角色卡, or, once a card was pointed at or pressed, that
 *  card small (its face and name in its colour), to edit (kumo, 2026-12-07). */
function MoreCard({ phone, channel, near, hue }: { phone: boolean; channel: string; near: Card | null; hue: number }) {
  return (
    <div className={cn("relative flex shrink-0 flex-col overflow-hidden rounded-[16px] bg-paper text-ink-3 shadow-[0_3px_10px_rgba(0,0,0,0.12),0_0_0_0.5px_var(--edge)]", phone ? "h-45 w-35" : "h-53 w-41", CARD_TRANS)}>
      <button type="button" aria-label={t("hand.add")} onClick={() => pressAdd(channel)} className="g-press grid flex-1 place-items-center bg-[color-mix(in_srgb,var(--run)_16%,var(--paper))] text-[color-mix(in_srgb,var(--run)_80%,var(--ink))] outline-none transition-[background-color] duration-(--dur-2) hover:bg-[color-mix(in_srgb,var(--run)_26%,var(--paper))]">
        <Plus size={phone ? 44 : 56} strokeWidth={1.2} />
      </button>
      {/* A node's roles are its own, not edited here. */}
      {!isFar(channel) && <button type="button" aria-label={t("hand.edit")} onPointerEnter={rolesBoardAhead} onPointerDown={rolesBoardAhead} onFocus={rolesBoardAhead} onClick={() => openRoles(near?.role?.id)} className="g-press relative h-11 shrink-0 border-t border-edge text-[12px] whitespace-nowrap outline-none hover:text-ink">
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

const DRILL_CHIP = "g-press flex h-8 shrink-0 cursor-pointer items-center gap-1.5 rounded-full border border-edge bg-paper/90 px-3 text-[12.5px] font-medium text-ink-2 shadow-[0_1px_4px_rgba(0,0,0,0.06)] outline-none transition-colors hover:border-ink/20 hover:bg-paper hover:text-ink focus-visible:ring-2 focus-visible:ring-ink/25 pointer-coarse:h-9";
const DRILL_BACK = "g-press flex h-8 shrink-0 cursor-pointer items-center gap-1 rounded-full bg-fill-2 px-2.5 text-[12.5px] font-medium text-ink outline-none transition-colors hover:bg-fill-3 focus-visible:ring-2 focus-visible:ring-ink/25 pointer-coarse:h-9";

/** Dynamic drill-down path bar placed right underneath the fan wheel (kumo, 2026-12-13):
 *  - Level 0 (recommended): server chips (local host + online linked nodes);
 *  - Level 1 (server): back chip to recommended + available agent kinds on that server;
 *  - Level 2 (agent): breadcrumb back to recommended / server + optional preset & start-key pills. */
function HandDrillBar({
  drill,
  far,
  servers,
  localKinds,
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
  drill: HandDrill;
  far: boolean;
  servers: readonly ServerChip[];
  localKinds: readonly Agent[];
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
  const presets = choices?.presets?.presets ?? [];
  const activePreset = preset || choices?.presets?.default || presets[0]?.id || "";
  const start = startKeys(choices?.attached, "effort", lang, attach, activePreset, (id) => id);
  const { feat, featKey, featTag } = featKeys(start.keys, () => {
    const next = nextPick(start.keys);
    if (next !== undefined) onAttach(next);
  });

  // Hide only if there are literally no servers or agents to browse.
  if (!far && servers.length === 0) return null;
  if (far && localKinds.length === 0) return null;

  return (
    <nav
      aria-label={t("hand.recommended")}
      data-hand-drill={drill.level}
      className="pointer-events-auto mt-1 flex h-11 w-full shrink-0 items-center justify-center px-3"
    >
      <div className="no-bar flex max-w-full items-center gap-1.5 overflow-x-auto overscroll-x-contain px-1 py-1">
        {drill.level === "recommended" &&
          (!far
            ? servers.map((s) => (
                <button
                  key={s.id || "local"}
                  type="button"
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
              ))
            : localKinds.map((k) => (
                <button
                  key={k}
                  type="button"
                  data-drill-agent={k}
                  onPointerEnter={() => onPrefetchAgent("", k)}
                  onPointerDown={() => onPrefetchAgent("", k)}
                  onClick={() => onAgent("", k)}
                  className={DRILL_CHIP}
                >
                  <Logo agent={k} size={14} className="shrink-0" />
                  <span className="truncate">{kindName(k)}</span>
                </button>
              )))}

        {drill.level === "server" && activeServer && (
          <>
            <button type="button" data-drill-back="recommended" onClick={onRecommended} className={DRILL_BACK}>
              <ChevronLeft size={14} className="shrink-0 text-ink-3" aria-hidden />
              {activeServer.id ? (
                <PeerFace src={activeServer.avatar} size={16} id={activeServer.id} name={activeServer.name} />
              ) : (
                <Server size={13} className="shrink-0 text-ink-3" aria-hidden />
              )}
              <span className="max-w-28 truncate">{activeServer.name}</span>
            </button>
            {activeServer.kinds.length > 0 && <span aria-hidden className="mx-0.5 h-4 w-px shrink-0 bg-edge" />}
            {activeServer.kinds.map((k) => (
              <button
                key={k}
                type="button"
                data-drill-agent={k}
                onPointerEnter={() => onPrefetchAgent(activeServer.id, k)}
                onPointerDown={() => onPrefetchAgent(activeServer.id, k)}
                onClick={() => onAgent(activeServer.id, k)}
                className={DRILL_CHIP}
              >
                <Logo agent={k} size={14} className="shrink-0" />
                <span className="truncate">{kindName(k)}</span>
              </button>
            ))}
          </>
        )}

        {drill.level === "agent" && (
          <>
            <button type="button" data-drill-back="recommended" onClick={onRecommended} className={DRILL_BACK}>
              <ChevronLeft size={14} className="shrink-0 text-ink-3" aria-hidden />
              <span>{t("hand.recommended")}</span>
            </button>
            {!far && activeServer && (
              <button type="button" data-drill-back="server" onClick={() => onServer(activeServer.id)} className={DRILL_BACK}>
                {activeServer.id ? (
                  <PeerFace src={activeServer.avatar} size={16} id={activeServer.id} name={activeServer.name} />
                ) : (
                  <Server size={13} className="shrink-0 text-ink-3" aria-hidden />
                )}
                <span className="max-w-24 truncate">{activeServer.name}</span>
              </button>
            )}
            <span className="flex h-8 shrink-0 items-center gap-1.5 rounded-full border border-ink/15 bg-paper px-3 text-[12.5px] font-semibold text-ink pointer-coarse:h-9">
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
                      aria-pressed={on}
                      onClick={() => {
                        const next = pr.id === choices?.presets?.default ? "" : pr.id;
                        onPreset(next);
                        if (attach && !startKeys(choices?.attached, "effort", lang, attach, pr.id, (id) => id).fits) onAttach("");
                      }}
                      className={cn(DRILL_CHIP, on && "border-ink/25 bg-fill-2 text-ink")}
                    >
                      {presetName(pr.id, pr)}
                    </button>
                  );
                })}
              </>
            )}
            {feat && featKey && (
              <span className="flex shrink-0 items-center gap-1 pl-0.5">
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
