// The lower fan offers models or cards for the selected agent. The upper deck keeps the invitation order.
import { Popover } from "@base-ui/react/popover";
import { ColorDots } from "../../colors";
import { Menu } from "@base-ui/react/menu";
import { Choose } from "../../choose";
import { MenuItems } from "../../sidebar";
import { useQueryClient } from "@tanstack/react-query";
import { useQueries, useQuery } from "../../api/query";
import { Check, ChevronLeft, EyeOff, FileText, Folder, Layers, Minus, Palette, Pencil, Plus, RefreshCw, Server } from "lucide-react";
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type PointerEvent,
  type RefObject,
  type ReactNode,
} from "react";
import { api, queryClient } from "../../api/client";
import type { Agent, AgentChoices, Appearance, ChannelMembers, KindUse, Model, NewMember, Template } from "../../api/types.gen";
import { agentsAt, canUseHost, manages, useAppsAt, useMe } from "../../data";
import { isAgent } from "../../who";
import { isFar } from "../../node";
import { NodeBadge } from "../../nodebadge";
import { useCardFilter } from "./cardchoices";
import { enqueueColorPreview, handColor, handColors, setHandColor } from "../../agentcolor";
import { withHandNames, enqueueNamePreview, handName, setHandNick } from "../../namepreview";
import { Marked, colorVar } from "../../marked";
import { BRAND, cardTint } from "../../hues";
import { t, useLang } from "../../i18n";
import { useChannelTemplates, useChannelAppearances, findCard, recentKindsQ, rolesBoardAhead, type ScopedCard } from "../../libraries";
import { openRoles } from "../../rolesopen";
import { errText, toast } from "../../toast";
import { reduced } from "../../motion";
import { useCarried } from "../../store";
import { agentName, cn, Logo, fine, PeerFace, PopSurface, MenuPortal, useLongPress, useMenuAt, usePointAnchor } from "../../ui";
import { autoIntendChoices, choicesQ, draftDefault, draftEffort, knownModel, notePicked, pickedEffort, rememberedModel } from "../choices";
import { levelName } from "../effort";
import { CardEffortLine, CardQuotaBars, presetName, startKeys, nextPick, featKeys } from "../meters";
import { type PickedDir, addingAt, pressAdd } from "./adding";
import { availableAgents } from "../../agentkinds";
import { AgentLocationRow, farAt, wakeOn } from "./invite";
import { joining } from "./joining";
import { patchPick, setFocusPick, placeCard, removeCard, moveCard, undeal, useDealt, useFocusPick, usePicks } from "./picks";
import { validNick } from "./lib";
import { nodeArg, placePath } from "../../places";

export type Card = { key: string; name: string; agent: Agent; avatar?: string; nodeName?: string; model?: Model; levels: string[]; body: NewMember };
type Source = Card & { choices?: AgentChoices; used: number };
type HostItem = { id: string; name: string; avatar?: string; kinds: Agent[] };

const membersIn = (channel: string) => queryClient.getQueryData<ChannelMembers>(["members", channel]);
const hasAgent = (ms?: ChannelMembers) => ms?.members.some((m) => m.session || isAgent(m.member));

function firstWake(ms?: ChannelMembers) {
  if (hasAgent(ms)) return [];
  return ms?.me ? wakeOn("self", ms.me) : undefined;
}

// Send an explicit tag instead of its hidden preview, on both invitation paths.
function cardsForSend(cards: Card[]) {
  return withHandNames(cards).map((c) => {
    if (!c.body.color) return c;
    const { previewColor, ...body } = c.body;
    return { ...c, body };
  });
}

export function membersOf(channel: string, cards: Card[]): NewMember[] {
  const on = firstWake(membersIn(channel));
  return cardsForSend(cards).map((c, i) => ({ ...c.body, on: i === 0 ? on : [] }));
}

/** Queue every joining line immediately. Decide who wakes on plain speech only
 *  when each invitation starts, after the preceding one succeeded or failed. */
export async function inviteOnly(ch: string, cards: Card[]) {
  let joined = false;
  const refused: { name: string; reason: string }[] = [];
  let chain: Promise<unknown> = Promise.resolve();
  for (const c of cardsForSend(cards)) {
    const name = handName(c);
    const p = chain.then(async () => {
      const on = joined ? [] : firstWake(membersIn(ch));
      try {
        const ms = await api.addMember(ch, { ...c.body, on, greet: true });
        joined = true;
        queryClient.setQueryData(["members", ch], ms);
        void queryClient.invalidateQueries({ queryKey: ["modeluses"] });
        return "";
      } catch (e) {
        refused.push({ name, reason: errText(e) });
        return null;
      }
    });
    chain = p;
    joining(ch, name, p);
  }
  await chain;
  if (!refused.length) return;
  const empty = !joined && !hasAgent(membersIn(ch));
  if (empty) undeal(ch, cards);
  const names = refused.map((x) => x.name).join(t("channel.event.sep"));
  toast(t(empty ? "channel.inviteFailed" : "channel.reinvite", { names }), {
    error: true,
    description: [...new Set(refused.map((x) => x.reason))].join("\n"),
  });
}

/** Keep the joining lines until the send settles. The composer owns recovery. */
export async function sentWith<T>(ch: string, cards: Card[], sent: Promise<T>) {
  for (const c of cards)
    joining(
      ch,
      handName(c),
      sent.then(
        () => "",
        () => null,
      ),
    );
  const result = await sent;
  void queryClient.invalidateQueries({ queryKey: ["members", ch] });
  void queryClient.invalidateQueries({ queryKey: ["modeluses"] });
  return result;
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
 *  user scrolls horizontally. */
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

/** Overlap more as the available width shrinks, then scroll. Move the neighbours
 *  apart to keep the selected card clear of the next card in painting order. */
export function deckOf(count: number, area: number, width: number, small: boolean, activeSlot = -1) {
  const sidePad = small ? 16 : 24;
  const avail = Math.max(width + 16, area - sidePad * 2);
  const maxStep = Math.round(width * 0.85);
  const minStep = Math.max(small ? 58 : 74, Math.round(width * 0.45));
  let step = maxStep;
  if (count > 1) {
    const pressure = ((count - 1) * width) / avail;
    const progressive = minStep + (maxStep - minStep) / (1 + 0.42 * pressure);
    const fit = (avail - width) / (count - 1);
    step = Math.max(minStep, Math.min(progressive, fit));
  }
  const overlap = Math.max(0, width - step);
  const gap = small ? 10 : 14;
  const leftExtra = count > 1 && activeSlot > 0 ? Math.min(34, Math.round(overlap * 0.38) + 12) : 0;
  const rightExtra = count > 1 && activeSlot >= 0 && activeSlot < count - 1 ? overlap + gap : 0;
  const relX = (slot: number) =>
    slot * step + (activeSlot >= 0 && slot >= activeSlot ? leftExtra : 0) + (activeSlot >= 0 && slot > activeSlot ? rightExtra : 0);
  const span = count > 0 ? relX(count - 1) + width : 0;
  const overflow = span + sidePad * 2 > area;
  const offsetLeft = overflow ? sidePad : Math.round((area - span) / 2);
  const track = overflow ? span + sidePad * 2 : area;
  const slotX = (slot: number) => offsetLeft + relX(slot);
  return { step, overflow, track, slotX };
}

/** Direct horizontal scroll on vertical mouse wheel or horizontal trackpad swipe, without React state. */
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

/** Aggregate all launches (bare or with template/appearance) for one model: a bare hide
 *  tombstone suppresses uses at or before it, while any newer launch restores the model. */
export function modelRecentUse(saved: readonly KindUse[], model: Pick<Model, "value" | "resolved">) {
  const matches = saved.filter((x) => (x.model || "") === model.value || (!!model.resolved && x.model === model.resolved));
  let hiddenAt = 0;
  for (const x of matches) {
    if (x.hidden && !x.template && !x.appearance && x.used > hiddenAt) hiddenAt = x.used;
  }
  let latest: KindUse | undefined;
  for (const x of matches) {
    if (!x.hidden && x.used > hiddenAt && (!latest || x.used > latest.used)) latest = x;
  }
  return { use: latest, hidden: !latest && hiddenAt > 0 };
}

function useSources(channel: string) {
  const qc = useQueryClient();
  const via = isFar(channel) ? channel : undefined;
  const me = useMe().data;
  const { data: info } = useQuery(agentsAt(channel));
  const { data: apps } = useAppsAt(channel);
  const full = canUseHost(me);
  const { kinds, farNodes, noAgents } = availableAgents(info, apps, full, !!via);
  const ownApp = apps?.apps.find((a) => a.host);
  const hosts: HostItem[] = [
    { id: "", name: apps?.ownName || ownApp?.name || t("term.local"), avatar: ownApp?.avatar, kinds },
    ...farNodes.map(({ app, kinds }) => ({ id: app.id, name: app.name, avatar: app.avatar, kinds })),
  ].filter((h) => h.kinds.length);
  const catalog = hosts.flatMap((h) => h.kinds.map((agent) => ({ h, agent, at: h.id ? farAt(h.id, agent, via) : { channel } })));
  const lists = useQueries({ queries: catalog.map(({ agent, at }) => choicesQ(agent, at)) });
  const revision = useCarried<number>("modeluses") ?? 0;
  const { data: recent } = useQuery({ ...recentKindsQ(via, revision), enabled: via ? full : manages(me) });
  const sig = catalog.map(({ agent, h }) => h.id + ":" + agent).join("|");
  useEffect(() => {
    for (const { agent, at } of catalog) autoIntendChoices(qc, agent, at);
  }, [qc, channel, sig]);
  const sources: Source[] = [];
  for (const [i, { h, agent, at }] of catalog.entries()) {
    const choices = lists[i]?.data;
    const saved = (recent ?? []).filter((x) => (x.node ?? "") === h.id && x.agent === agent);
    const preferred = draftDefault(choices, rememberedModel(agent, at)).def;
    const models: Model[] = (choices?.models ?? []).filter((m) => knownModel(m.value));
    if (preferred && !knownModel(preferred.value) && knownModel(preferred.resolved) && !models.some((m) => m.value === preferred.resolved)) {
      models.unshift({ ...preferred, value: preferred.resolved || "" });
    }
    for (const x of saved)
      if (!x.hidden && x.model && !models.some((m) => m.value === x.model || m.resolved === x.model) && !choices?.models.length)
        models.push({ value: x.model, name: x.model });
    if (!models.length) models.push({ ...preferred, value: "", name: preferred?.name || agentName(agent) });
    for (const model of models) {
      const { use, hidden } = modelRecentUse(saved, model);
      const levels = model.noEffort ? [] : (model.efforts ?? choices?.efforts ?? []);
      const effort = pickedEffort(choices, model.value) || draftEffort(choices, model.value, use?.effort ?? "");
      const key = JSON.stringify([h.id, agent, model.value]);
      sources.push({
        key,
        agent,
        choices,
        model,
        levels,
        avatar: model.avatar || use?.avatar,
        nodeName: h.name,
        name: model.name || agentName(agent),
        used: hidden ? -1 : (use?.used ?? (model === preferred || model.value === preferred?.resolved || model.default ? 1 : 0)),
        body: {
          agent,
          ...(h.id ? { node: h.id } : {}),
          ...(model.value ? { model: model.value } : {}),
          ...(effort ? { effort } : {}),
          ...(use?.preset ? { preset: use.preset } : {}),
          ...(use?.attach ? { attach: use.attach } : {}),
        },
      });
    }
  }
  return { hosts, apps, noAgents, sources: sources.sort((a, b) => b.used - a.used) };
}

// Remember the touch layout across channels opened with the keyboard already up.
let lastRoom: { w: number; h: number } | undefined;

const typing = () => {
  const el = document.activeElement as HTMLElement | null;
  return (
    !!el &&
    (el.isContentEditable ||
      el.tagName === "TEXTAREA" ||
      (el.tagName === "INPUT" && !["button", "checkbox", "radio", "range", "submit"].includes((el as HTMLInputElement).type)))
  );
};

function useBox(hidden: boolean) {
  const el = useRef<HTMLDivElement>(null);
  const [size, set] = useState({ w: 860, h: 540, cardRoom: 540 });
  useLayoutEffect(() => {
    const node = el.current;
    if (hidden || !node) return;
    let closing = 0;
    const read = () => {
      const { clientWidth: w, clientHeight: h } = node;
      if (!w || !h) return;
      const hold = !fine() && (typing() || closing !== 0);
      const room = hold && lastRoom?.w === w && lastRoom.h > h ? lastRoom : { w, h };
      if (!hold) lastRoom = room;
      // Freeze card dimensions during typing only. The tray still ends at the visible composer.
      set((prev) => (prev.w === w && prev.h === h && prev.cardRoom === room.h ? prev : { w, h, cardRoom: room.h }));
    };
    const blur = () => {
      clearTimeout(closing);
      closing = window.setTimeout(() => {
        closing = 0;
        read();
      }, 1000);
    };
    const ro = new ResizeObserver(read);
    ro.observe(node);
    document.addEventListener("focusout", blur);
    read();
    return () => {
      ro.disconnect();
      document.removeEventListener("focusout", blur);
      clearTimeout(closing);
    };
  }, [hidden]);
  return { el, ...size };
}

const CARD_SURFACE =
  "flex shrink-0 flex-col overflow-hidden rounded-[16px] bg-paper text-left text-ink select-none shadow-[0_3px_10px_rgba(0,0,0,0.12),0_0_0_0.5px_var(--edge)]";
const CARD_BAND = "pointer-events-none absolute inset-x-0 top-0 h-[31%]";
const FACE_RING = "relative grid shrink-0 place-items-center overflow-hidden rounded-face border-paper bg-paper text-ink shadow-[0_0_0_0.5px_var(--edge)]";
const WHEEL_SLOT = "pointer-events-auto will-change-transform [contain:layout_style]";

const chipStyle = (room: string, look: string) =>
  `g-press flex h-8 shrink-0 cursor-pointer items-center rounded-full border text-[12.5px] font-medium outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ink/25 pointer-coarse:h-9 ${room} ${look}`;
const CHIP_PAPER = "border-edge bg-paper/90 shadow-[0_1px_4px_rgba(0,0,0,0.06)] hover:border-ink/20 hover:bg-paper hover:text-ink";
const DRILL_CHIP = chipStyle("gap-1.5 px-3", `${CHIP_PAPER} text-ink-2`);
const DRILL_ON = chipStyle("gap-1.5 px-3", "border-ink bg-ink text-paper shadow-[0_1px_5px_rgba(0,0,0,0.18)]");
const DRILL_BACK = chipStyle("gap-1 pr-3 pl-2.5", `${CHIP_PAPER} text-ink`);

function cardFace(card: Card, faceClass: string, logoSize: number, avatar?: string) {
  const url = avatar || card.avatar;
  return (
    <span className={cn(FACE_RING, faceClass)}>
      {url ? <img alt="" draggable={false} className="size-full object-cover" src={url} /> : <Logo agent={card.agent} size={logoSize} />}
    </span>
  );
}

function Strength({ card, set, small, extra }: { card: Card; set: (level: string) => void; small: boolean; extra?: ReactNode }) {
  const level = card.body.effort ?? "";
  if (!card.levels.length && !level && !extra) return null;
  return (
    <div className="flex w-full min-w-0 items-center justify-between gap-1" data-strength="">
      {card.levels.length || level ? (
        <CardEffortLine
          level={level}
          levels={card.levels}
          set={set}
          name={(v) => card.model?.effortNames?.[v] ?? levelName(v)}
          small={small}
          className={cn("min-w-0 flex-1 text-ink-3", small ? "text-[10px] leading-3.5" : "text-[11.5px] leading-4")}
        />
      ) : (
        <span />
      )}
      {extra}
    </div>
  );
}

type Drag = {
  key: string;
  origin: number;
  x: number;
  y: number;
  dx: number;
  dy: number;
  startBaseX: number;
  startScroll: number;
  mode: "place" | "remove" | "sort" | "pan" | "pending";
  target: number;
};
type Flight = { cx: number; cy: number; deg: number };
const tinyBase = "g-press grid shrink-0 place-items-center rounded-full pointer-coarse:size-6";
const tiny = `${tinyBase} text-ink-3 hover:g-picked hover:text-ink`;
let serial = 0;

// Snapshot the visible card before removing it from the hand. A copy can
// fade across both rows even when the last removal unmounts the upper deck.
function fadeCard(card: HTMLElement, stage: HTMLElement) {
  const r = card.getBoundingClientRect();
  const area = stage.getBoundingClientRect();
  const copy = card.cloneNode(true) as HTMLElement;
  copy.inert = true;
  copy.setAttribute("aria-hidden", "true");
  delete copy.dataset.placedCard;
  delete copy.dataset.flying;
  copy.querySelector("[data-agent-pick]")?.removeAttribute("data-agent-pick");
  for (const child of copy.querySelectorAll("[id]")) child.removeAttribute("id");
  Object.assign(copy.style, {
    left: `${r.left - area.left}px`,
    top: `${r.top - area.top}px`,
    transform: "translateY(0) scale(1)",
    transition: "none",
    pointerEvents: "none",
    opacity: getComputedStyle(card).opacity,
  });
  stage.append(copy);
  void copy.offsetHeight;
  copy.style.transition = "transform 190ms var(--ease-out), opacity 170ms var(--ease-out)";
  copy.style.opacity = "0";
  copy.style.transform = "translateY(22px) scale(0.96)";
  window.setTimeout(() => copy.remove(), 210);
}

function HandColor({ channel, card, cards, small, active = false }: { channel: string; card: Card; cards: readonly Card[]; small: boolean; active?: boolean }) {
  const [open, setOpen] = useState(false);
  const color = handColor(card);
  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Popover.Trigger
        type="button"
        onPointerDown={(e) => e.stopPropagation()}
        className={cn(active ? `${tinyBase} hover:bg-white/20` : tiny, small ? "size-5.5" : "size-6")}
        aria-label={t("color.tags")}
        title={t("color.tags")}
      >
        <span
          className={cn(
            "size-3 rounded-full",
            active ? "shadow-[0_0_0_1.5px_#fff,0_1px_2.5px_rgba(0,0,0,0.22)]" : "shadow-[0_0_0_1.5px_var(--paper),0_1px_2.5px_rgba(0,0,0,0.2)]",
          )}
          style={{ background: color ? colorVar(color) : cardTint(BRAND[card.agent] ?? 240) }}
        />
      </Popover.Trigger>
      <PopSurface side="top" align="end" sideOffset={6} className="w-[min(280px,calc(100vw-16px))] p-2">
        <ColorDots
          value={color}
          used={handColors(cards, card.key)}
          onChange={(next) => {
            setHandColor(channel, card, next);
            setOpen(false);
          }}
          reroll={() => {
            enqueueColorPreview(channel, card.key, true);
            setOpen(false);
          }}
        />
      </PopSurface>
    </Popover.Root>
  );
}

export function LeadCard({ channel, card }: { channel: string; card: Card }) {
  const template = findCard(useChannelTemplates(channel, true), card.body.template, card.body.templateNode);
  const appearance = findCard(useChannelAppearances(channel, true), card.body.appearance, card.body.appearanceNode);
  const avatar = appearance?.avatar || template?.avatar || card.avatar;
  return (
    <div className="mx-3 mb-1 flex items-center gap-1.5 text-xs text-ink-3">
      <span aria-hidden>→</span>
      {avatar ? <img alt="" src={avatar} className="size-4 rounded-face object-cover" /> : <Logo size={14} agent={card.agent} />}
      <Marked key={card.key} color={handColor(card)}>
        {handName(card)}
      </Marked>
    </div>
  );
}

export function Hand({ channel, show, bottom = 0 }: { channel: string; show: boolean; bottom?: number }) {
  const dealt = useDealt(channel);
  if (!show || dealt) return null;
  return <Table key={channel} channel={channel} bottom={bottom} />;
}

function MoreCard({ small, cardW, cardH, channel, rolesOnly = false }: { small: boolean; cardW: number; cardH: number; channel: string; rolesOnly?: boolean }) {
  return (
    <div
      style={{ width: cardW, height: cardH }}
      className={cn("relative", CARD_SURFACE, "transition-[background-color,box-shadow,color] duration-(--dur-2) ease-(--ease-out)")}
    >
      <button
        type="button"
        aria-label={t(rolesOnly ? "settings.roles" : "channel.invite")}
        onPointerEnter={rolesOnly ? rolesBoardAhead : undefined}
        onClick={() => (rolesOnly ? openRoles() : pressAdd(channel))}
        className="g-press grid flex-1 cursor-pointer place-items-center bg-[color-mix(in_srgb,var(--run)_16%,var(--paper))] text-[color-mix(in_srgb,var(--run)_80%,var(--ink))] outline-none transition-[background-color] duration-(--dur-2) hover:bg-[color-mix(in_srgb,var(--run)_26%,var(--paper))]"
      >
        <Plus size={small ? 34 : 52} strokeWidth={1.25} />
      </button>
      <button
        type="button"
        aria-label={t("settings.roles")}
        onPointerEnter={rolesBoardAhead}
        onPointerDown={rolesBoardAhead}
        onFocus={rolesBoardAhead}
        onClick={() => openRoles()}
        className={cn(
          "g-press relative flex shrink-0 cursor-pointer items-center justify-center gap-1.5 border-t border-edge px-2 text-ink-3 whitespace-nowrap outline-none hover:g-picked-in hover:text-ink",
          small ? "h-9 text-[10.5px]" : "h-11 text-[12px]",
        )}
      >
        <Layers size={small ? 12 : 13} className="shrink-0" />
        <span className="truncate">{t("settings.roles")}</span>
      </button>
    </div>
  );
}

function Table({ channel, bottom }: { channel: string; bottom: number }) {
  const qc = useQueryClient();
  const { hosts, apps, noAgents, sources } = useSources(channel);
  const me = useMe().data;
  const lang = useLang();
  const [dirs, setDirs] = useState<Record<string, PickedDir>>({});
  const [menuAt, setMenuAt] = useMenuAt();
  const anchor = usePointAnchor(menuAt);
  const [menuCard, setMenuCard] = useState<Source>();
  const hideModel = async (c: Source) => {
    try {
      await api.deleteKindUse({ channel: isFar(channel) ? channel : undefined, node: c.body.node, agent: c.agent, model: c.body.model });
      await qc.invalidateQueries({ queryKey: ["modeluses"] });
    } catch (e) {
      toast(errText(e), { error: true });
    }
  };
  const cards = usePicks(channel);
  const selected = useFocusPick(channel);
  const current = cards.find((c) => c.key === selected);
  const templates = useChannelTemplates(channel, true);
  const appearances = useChannelAppearances(channel, true);
  const hidden = noAgents && !cards.length;
  const { el, w, h, cardRoom } = useBox(hidden);
  const compact = cardRoom < 342;
  const small = w < 640 || cardRoom < 448;
  const medium = !small && cardRoom < 576;
  const width = compact ? 120 : small ? 132 : medium ? 150 : 164;
  const cardH = compact ? 156 : small ? 178 : medium ? 206 : 226;
  const padClass = compact ? "p-2" : small ? "p-2.5" : medium ? "p-3" : "p-3.5";
  const faceClass = compact
    ? "mt-0.5 size-8 border-2"
    : small
      ? "mt-0.5 size-10 border-2"
      : medium
        ? "mt-0.5 size-13 border-2"
        : "mt-0.5 size-14 border-[2.5px]";
  const logoPx = compact ? 18 : small ? 22 : medium ? 26 : 29;
  const area = Math.max(260, w);

  const stageCanvas = useRef<HTMLDivElement>(null);
  const stack = useRef<HTMLDivElement>(null);
  const strip = useRef<HTMLDivElement>(null);
  const drillRow = useRef<HTMLDivElement>(null);
  const slots = useRef(new Map<string, HTMLDivElement>());
  const placedNodes = useRef(new Map<string, HTMLDivElement>());
  const prevPlacedPos = useRef(new Map<string, { x: number; y: number }>());
  const prevStackScroll = useRef(0);
  const prevCountRef = useRef(0);
  const flights = useRef(new Map<string, Flight>());
  const flightTimers = useRef(new Map<string, number>());
  const [flyingCount, setFlyingCount] = useState(0);
  const [stackFade, setStackFade] = useState({ left: false, right: false });
  const wheelRaf = useRef(0);
  const glideTimer = useRef(0);

  const [node, setNode] = useState("*");
  const [kind, setKind] = useState<Agent>();
  const [craftTab, setCraftTab] = useState<"template" | "appearance">("template");
  const [overrides, override] = useState<Record<string, Partial<NewMember>>>({});
  const [drag, move] = useState<Drag>();
  const held = useRef<Drag | undefined>(undefined);
  const swiped = useRef(false);
  const [editing, edit] = useState("");

  const slotOf = (i: number) => {
    if (drag?.mode !== "sort") return i;
    if (i === drag.origin) return drag.target;
    if (i > drag.origin && i <= drag.target) return i - 1;
    if (i < drag.origin && i >= drag.target) return i + 1;
    return i;
  };
  const activeIndex = current ? cards.indexOf(current) : -1;
  const activeSlot = activeIndex >= 0 ? slotOf(activeIndex) : -1;
  const deck = useMemo(() => deckOf(cards.length, area, width, small, activeSlot), [cards.length, area, width, small, activeSlot]);
  const host = hosts.find((x) => x.id === node);
  const eligible = sources.filter((c) => (!host ? c.used >= 0 : (c.body.node ?? "") === node && (!kind || kind === c.agent)));
  const shown = host
    ? eligible
    : eligible.filter((c, i) => c.used > 1 || eligible.findIndex((x) => x.agent === c.agent && x.body.node === c.body.node) === i).slice(0, small ? 6 : 9);
  const display = shown.length ? shown : eligible.slice(0, 6);

  const crafting = !!current;
  const currentTemplate = current ? findCard(templates, current.body.template, current.body.templateNode) : undefined;
  const currentAppearance = current ? findCard(appearances, current.body.appearance, current.body.appearanceNode) : undefined;
  const craft = useCardFilter(craftTab === "template" ? templates : appearances);
  const craftSlotKey = (item: ScopedCard<Template | Appearance>) => `craft:${craftTab}:${item.origin.source}:${item.id}`;

  const orderedKeys = crafting ? [...craft.choices.map(craftSlotKey), "__roles__"] : [...display.map((c) => c.key), "__more__"];
  const fan = fanOf(Math.max(1, orderedKeys.length), area, width);

  // Compute exact vertical room for the wheel arc + outer tilted corners so neither top crown nor bottom corners clip.
  const edgeArc = wheelArc(area, area / 2, fan.radius, fan.maxDeg);
  const arcLow = edgeArc.y + (width / 2) * Math.sin((Math.abs(edgeArc.r) * Math.PI) / 180);
  const foot = (small ? 8 : 10) + Math.min(Math.max(Math.ceil(arcLow), small ? 16 : 20), small ? 36 : 44);
  const stripH = cardH + foot + 6;

  const hasCards = cards.length > 0;
  const baseTop = small ? 8 : medium ? 10 : 12;
  const placedH = cardH + baseTop + (small ? 10 : 12);
  const drillH = small ? 36 : 40;
  const taglineH = compact ? 0 : small ? 32 : 38;
  const total0 = taglineH + stripH + drillH;
  const total1 = placedH + stripH + drillH;
  const top0 = Math.max(small ? 2 : 6, Math.round((h - total0) / 2));
  const top1 = Math.max(small ? 2 : 4, Math.round((h - total1) / 2));
  const taglineY = hasCards ? Math.max(0, top1 - 12) : top0;
  const placedY = top1;
  const rawFanY = hasCards ? top1 + placedH : top0 + taglineH;
  const rawDrillY = rawFanY + stripH;
  const maxDrillY = Math.max(0, h - drillH - 2);
  const drillY = Math.min(rawDrillY, maxDrillY);
  // On very short screens leave enough of the upper row to select a card.
  // The rows may scroll vertically, but the category bar stays outside that scrollport.
  const minFanY = hasCards ? baseTop + Math.round(cardH * 0.42) : 0;
  const fanY = Math.max(minFanY, Math.min(rawFanY, drillY - stripH));
  const canvasH = Math.max(maxDrillY, fanY + stripH);

  const mountedRef = useRef(false);
  const prevSizeRef = useRef({ w, h });
  // A new lead line moves the rows smoothly. A resize tracks the viewport immediately.
  const sizeChanged = Math.abs(prevSizeRef.current.w - w) > 4 || Math.abs(prevSizeRef.current.h - h) > 80;
  const stageAnimate = mountedRef.current && !sizeChanged && !reduced();
  useLayoutEffect(() => {
    mountedRef.current = true;
    prevSizeRef.current = { w, h };
  }, [w, h]);

  const orderedSig = orderedKeys.join("\0");
  const prevAreaRef = useRef(area);
  const prevSigRef = useRef(orderedSig);

  const clearGlide = useCallback(() => {
    if (glideTimer.current) {
      clearTimeout(glideTimer.current);
      glideTimer.current = 0;
    }
    for (const node of slots.current.values()) {
      if (node.style.transition) node.style.transition = "";
    }
  }, []);

  const syncWheel = useCallback(
    (animate = false, ignoreDrag = false) => {
      const s = strip.current;
      if (!s) return;
      const sl = s.scrollLeft;
      const max = Math.max(0, s.scrollWidth - s.clientWidth);
      if (animate) clearGlide();
      let moved = false;
      for (let i = 0; i < orderedKeys.length; i++) {
        const k = orderedKeys[i]!;
        const node = slots.current.get(k);
        if (!node) continue;
        const p = fan.slot(i, sl);
        const dy = !ignoreDrag && drag?.mode === "place" && drag.key === k ? drag.dy : 0;
        const next = `translate3d(${p.x.toFixed(1)}px, ${(p.y + dy).toFixed(1)}px, 0) rotate(${p.r.toFixed(2)}deg)`;
        if (animate && !dy && node.style.transform && node.style.transform !== next && !reduced()) {
          node.style.transition = "transform 280ms cubic-bezier(0.2, 0.9, 0.3, 1)";
          moved = true;
        }
        node.style.transform = next;
      }
      // Fade the edge only when more cards lie beyond it.
      const fadeL = sl > 3;
      const fadeR = max - sl > 3;
      const mask =
        fadeL || fadeR
          ? `linear-gradient(to right, ${fadeL ? "transparent 0, #000 22px" : "#000 0"}, ${fadeR ? "#000 calc(100% - 22px), transparent 100%" : "#000 100%"})`
          : "";
      s.style.maskImage = mask;
      s.style.webkitMaskImage = mask;
      if (moved) glideTimer.current = window.setTimeout(clearGlide, 310);
    },
    [fan, orderedKeys, drag, clearGlide],
  );

  const onStripScroll = useCallback(() => {
    clearGlide();
    if (wheelRaf.current) return;
    wheelRaf.current = requestAnimationFrame(() => {
      wheelRaf.current = 0;
      syncWheel(false);
    });
  }, [syncWheel, clearGlide]);

  // Keep the upper scroller out of its own stacking context so only the active
  // card can sit above the lower fan. Edge fades are siblings of the scroller.
  const syncStackMask = useCallback(() => {
    const s = stack.current;
    if (!s) return;
    const sl = s.scrollLeft;
    const max = Math.max(0, s.scrollWidth - s.clientWidth);
    const left = sl > 3;
    const right = max - sl > 3;
    setStackFade((prev) => (prev.left === left && prev.right === right ? prev : { left, right }));
  }, []);

  useHorizontalWheel(stack, hasCards, () => {
    if (stack.current) prevStackScroll.current = stack.current.scrollLeft;
    syncStackMask();
  });
  useHorizontalWheel(strip, !hidden, onStripScroll);
  useHorizontalWheel(drillRow, !hidden);

  useEffect(
    () => () => {
      if (wheelRaf.current) cancelAnimationFrame(wheelRaf.current);
      clearGlide();
      for (const timer of flightTimers.current.values()) clearTimeout(timer);
      flightTimers.current.clear();
    },
    [clearGlide],
  );

  // Compensate for auto-scroll when animating the deal and neighbouring cards.
  useLayoutEffect(() => {
    const stackEl = stack.current;
    const maxScroll = Math.max(0, deck.track - area);
    let targetScroll = Math.min(maxScroll, stackEl?.scrollLeft ?? 0);
    if (activeIndex >= 0 && deck.overflow) {
      const xCard = deck.slotX(activeSlot);
      const peek = Math.min(72, Math.max(32, Math.round((area - width) / 2)));
      if (width + peek * 2 >= area) {
        targetScroll = Math.max(0, Math.min(maxScroll, Math.round(xCard + width / 2 - area / 2)));
      } else if (xCard - peek < targetScroll) {
        targetScroll = Math.max(0, Math.round(xCard - peek));
      } else if (xCard + width + peek > targetScroll + area) {
        targetScroll = Math.min(maxScroll, Math.round(xCard + width + peek - area));
      }
    } else if (cards.length > prevCountRef.current && deck.overflow) {
      targetScroll = maxScroll;
    }

    let newScroll = 0;
    if (stackEl) {
      if (Math.abs(stackEl.scrollLeft - targetScroll) > 0.5) stackEl.scrollLeft = targetScroll;
      newScroll = stackEl.scrollLeft;
    }
    const dScroll = newScroll - prevStackScroll.current;
    syncStackMask();

    const stageEl = stageCanvas.current;
    const sr = stageEl?.getBoundingClientRect();
    const staged: Array<{ node: HTMLDivElement; finalTransform: string }> = [];
    const nextPos = new Map<string, { x: number; y: number }>();

    for (let i = 0; i < cards.length; i++) {
      const c = cards[i]!;
      const d = drag?.key === c.key ? drag : undefined;
      const slot = slotOf(i);
      const baseX = d?.mode === "sort" ? d.startBaseX + d.dx : deck.slotX(slot);
      const baseY = baseTop + (d?.dy ?? 0);
      nextPos.set(c.key, { x: baseX, y: baseY });

      const node = placedNodes.current.get(c.key);
      const flight = flights.current.get(c.key);
      if (flight) {
        flights.current.delete(c.key);
        if (!node || !sr || reduced()) continue;
        const targetCx = sr.left + baseX - newScroll + width / 2;
        const targetCy = sr.top + placedY + baseY + cardH / 2;
        const dx = flight.cx - targetCx;
        const dy = flight.cy - targetCy;
        if (Math.abs(dx) < 1 && Math.abs(dy) < 1 && Math.abs(flight.deg) < 0.2) continue;

        setFlyingCount((n) => n + 1);
        node.style.transition = "none";
        node.dataset.flying = "";
        node.style.transform = `translate3d(${(baseX + dx).toFixed(1)}px, ${(baseY + dy).toFixed(1)}px, 0) rotate(${flight.deg.toFixed(2)}deg)`;
        staged.push({ node, finalTransform: `translate3d(${baseX.toFixed(1)}px, ${baseY.toFixed(1)}px, 0) rotate(0deg)` });

        const prevT = flightTimers.current.get(c.key);
        if (prevT) clearTimeout(prevT);
        const timer = window.setTimeout(() => {
          flightTimers.current.delete(c.key);
          const curNode = placedNodes.current.get(c.key);
          if (curNode) delete curNode.dataset.flying;
          setFlyingCount((n) => Math.max(0, n - 1));
        }, 320);
        flightTimers.current.set(c.key, timer);
        continue;
      }

      const prev = prevPlacedPos.current.get(c.key);
      if (node && prev && !drag && !reduced() && Math.abs(dScroll) > 0.5) {
        node.style.transition = "none";
        node.style.transform = `translate3d(${(prev.x + dScroll).toFixed(1)}px, ${prev.y.toFixed(1)}px, 0) rotate(0deg)`;
        staged.push({ node, finalTransform: `translate3d(${baseX.toFixed(1)}px, ${baseY.toFixed(1)}px, 0) rotate(0deg)` });
      }
    }

    if (staged.length && stageEl) {
      void stageEl.offsetHeight;
      for (const item of staged) {
        item.node.style.transition = "";
        item.node.style.transform = item.finalTransform;
      }
    }
    flights.current.clear();
    prevPlacedPos.current = nextPos;
    prevStackScroll.current = newScroll;
    prevCountRef.current = cards.length;
  }, [cards, selected, activeIndex, activeSlot, deck, drag, width, cardH, placedY, baseTop, area, syncStackMask]);

  const stripScope = crafting ? `craft:${craftTab}:${craft.node}:${craft.folder}` : `model:${node}:${kind ?? ""}`;
  useLayoutEffect(() => {
    if (strip.current?.scrollTo) strip.current.scrollTo(0, 0);
  }, [stripScope]);

  useLayoutEffect(() => {
    const animate = prevAreaRef.current !== area || prevSigRef.current !== orderedSig;
    prevAreaRef.current = area;
    prevSigRef.current = orderedSig;
    syncWheel(animate && !drag);
  }, [area, orderedSig, syncWheel, drag]);

  const setSlotRef = (key: string, el: HTMLDivElement | null) => {
    if (el) slots.current.set(key, el);
    else slots.current.delete(key);
  };
  const setPlacedRef = (key: string, el: HTMLDivElement | null) => {
    if (el) placedNodes.current.set(key, el);
    else placedNodes.current.delete(key);
  };

  const focus = (key: string) => {
    if (key && !selected) setCraftTab("template");
    setFocusPick(channel, key);
  };
  const update = (card: Card, body: Partial<NewMember>) => patchPick(channel, card.key, body);

  const applyCraft = (item: ScopedCard<Template | Appearance>, toggle: boolean) => {
    if (!current) return;
    if (craftTab === "template") {
      const on = current.body.template === item.id && (current.body.templateNode ?? "") === item.origin.source;
      update(current, toggle && on ? { template: undefined, templateNode: undefined } : { template: item.id, templateNode: item.origin.source || undefined });
    } else {
      const on = current.body.appearance === item.id && (current.body.appearanceNode ?? "") === item.origin.source;
      update(
        current,
        toggle && on ? { appearance: undefined, appearanceNode: undefined } : { appearance: item.id, appearanceNode: item.origin.source || undefined },
      );
    }
    keysToComposer(channel);
  };

  const dismissPlaced = (card: Card) => {
    const node = placedNodes.current.get(card.key);
    if (node && stageCanvas.current && !reduced()) fadeCard(node, stageCanvas.current);
    removeCard(channel, card.key);
  };

  const place = (source: Source) => {
    const at = addingAt(channel);
    const cwd = dirs[source.key]?.place ?? (source.body.node && at?.node === source.body.node ? nodeArg(source.body.node, at.cwd) : undefined);
    const { choices: _, used: __, ...c } = source;
    const key = "placed-" + ++serial;
    if (!reduced() && w > 0) {
      const slotNode = slots.current.get(source.key);
      const cardNode = slotNode?.firstElementChild as HTMLElement | null;
      const s = strip.current;
      const idx = display.findIndex((x) => x.key === source.key);
      if (cardNode && s && idx >= 0) {
        const r = cardNode.getBoundingClientRect();
        if (r.width > 0 && r.height > 0) {
          const p = fan.slot(idx, s.scrollLeft);
          flights.current.set(key, {
            cx: r.left + r.width / 2,
            cy: r.top + r.height / 2,
            deg: p.r,
          });
        }
      }
    }
    placeCard(channel, { ...c, key, body: { ...source.body, ...(cwd ? { cwd } : {}) } });
    enqueueNamePreview(channel, key);
    enqueueColorPreview(channel, key);
    focus("");
    keysToComposer(channel);
  };
  const down = (e: PointerEvent<HTMLElement>, key: string, index: number) => {
    if (e.button !== 0) return;
    e.currentTarget.setPointerCapture?.(e.pointerId);
    held.current = {
      key,
      origin: index,
      x: e.clientX,
      y: e.clientY,
      dx: 0,
      dy: 0,
      startBaseX: index >= 0 ? deck.slotX(index) : 0,
      startScroll: stack.current?.scrollLeft ?? 0,
      mode: "pending",
      target: index,
    };
  };
  const dragTo = (e: PointerEvent<HTMLElement>) => {
    const d = held.current;
    if (!d) return;
    const x = e.clientX - d.x,
      y = e.clientY - d.y;
    if (d.mode === "pending") {
      if (d.origin < 0 && y < -10 && -y > Math.abs(x)) d.mode = "place";
      if (d.origin >= 0 && y > 10 && y > Math.abs(x)) d.mode = "remove";
      if (d.origin >= 0 && Math.abs(x) > 8 && Math.abs(x) >= Math.abs(y)) {
        d.mode = deck.overflow && selected !== d.key ? "pan" : "sort";
      }
    }
    if (d.mode === "pending") return;
    swiped.current = true;
    if (d.mode === "pan") {
      if (stack.current) {
        stack.current.scrollLeft = d.startScroll - x;
        prevStackScroll.current = stack.current.scrollLeft;
        syncStackMask();
      }
      return;
    }
    d.dx = d.mode === "sort" ? x : 0;
    d.dy = d.mode === "remove" ? Math.max(0, y) : d.mode === "place" ? Math.min(0, y) : 0;
    if (d.mode === "sort") d.target = Math.max(0, Math.min(cards.length - 1, d.origin + Math.round(d.dx / deck.step)));
    move({ ...d });
  };
  const cancel = (glideBack = false) => {
    held.current = undefined;
    move(undefined);
    if (glideBack) syncWheel(true, true);
  };
  const up = (e: PointerEvent<HTMLElement>, source?: Source) => {
    dragTo(e);
    const d = held.current;
    if (d?.mode === "sort") moveCard(channel, d.key, d.target);
    if (d?.mode === "remove" && d.dy > 42) {
      const target = cards[d.origin];
      if (target) dismissPlaced(target);
      else removeCard(channel, d.key);
    }
    const placedFromDrag = !!(source && d?.mode === "place" && d.dy < -28);
    if (placedFromDrag && source) place(source);
    cancel(d?.mode === "place");
  };
  const canHide = !host && !isFar(channel) && canUseHost(me);
  const openMenu = (card: Source, point: { x: number; y: number }) => {
    cancel();
    setMenuCard(card);
    setMenuAt(point);
  };
  const press = useLongPress(
    (point) => {
      const source = display.find((x) => x.key === held.current?.key);
      if (source) openMenu(source, point);
    },
    { suppressTouchClick: true },
  );
  const gesture = (c: Card, index: number, source?: Source) => ({
    onPointerDown: (e: PointerEvent<HTMLElement>) => down(e, c.key, index),
    onPointerMove: dragTo,
    onPointerCancel: () => cancel(),
    onPointerUp: (e: PointerEvent<HTMLElement>) => up(e, source),
    onClick: (e: React.MouseEvent) => {
      if (e.detail && swiped.current) {
        swiped.current = false;
        return;
      }
      if (source) place(source);
      else focus(selected === c.key ? "" : c.key);
    },
  });
  const craftGesture = (item: ScopedCard<Template | Appearance>) => {
    const k = craftSlotKey(item);
    return {
      onPointerDown: (e: PointerEvent<HTMLElement>) => down(e, k, -1),
      onPointerMove: dragTo,
      onPointerCancel: () => cancel(true),
      onPointerUp: (e: PointerEvent<HTMLElement>) => {
        dragTo(e);
        const d = held.current;
        if (d?.mode === "place" && d.dy < -28) applyCraft(item, false);
        cancel(d?.mode === "place");
      },
      onClick: (e: React.MouseEvent) => {
        if (e.detail && swiped.current) {
          swiped.current = false;
          return;
        }
        applyCraft(item, true);
      },
    };
  };
  const dismissBackground = (e: React.MouseEvent) => {
    if (e.target !== e.currentTarget || !selected) return;
    if (swiped.current) {
      swiped.current = false;
      return;
    }
    focus("");
  };
  if (hidden) return null;

  const lift = drag?.mode === "place" ? -drag.dy : 0;
  const flyPad = flyingCount > 0 ? stripH + 24 : 0;
  const dock = "calc(var(--phone-dock-bottom,0px) + var(--phone-dock-h,70px))";
  const onlyHost = hosts.length === 1 ? hosts[0] : undefined;
  const stageTransition = stageAnimate ? "transform var(--dur-4) var(--ease-spring), opacity var(--dur-2) var(--ease-out)" : "none";

  return (
    <div
      ref={el}
      data-hand-mode="compose"
      className="absolute inset-x-0 top-12 z-1 flex overflow-hidden text-ink"
      style={{ bottom: bottom ? `max(${bottom}px, ${dock})` : dock }}
    >
      <div className="no-bar relative min-w-0 flex-1 overflow-x-hidden overflow-y-auto" style={{ height: maxDrillY }}>
        <div
          ref={stageCanvas}
          // Touch drags can end without a click. Never suppress a new press on empty space.
          onPointerDownCapture={() => {
            swiped.current = false;
          }}
          onClick={dismissBackground}
          className="relative w-full"
          style={{ height: canvasH }}
        >
          {!compact && (
            <div
              aria-hidden={hasCards || undefined}
              style={{
                transform: `translate3d(0, ${taglineY}px, 0)`,
                opacity: hasCards ? 0 : 1,
                transition: stageTransition,
              }}
              className={cn(
                "absolute inset-x-0 top-0 px-4 text-center text-xl font-medium tracking-[0.01em] text-ink-4 sm:text-2xl",
                hasCards && "pointer-events-none select-none",
              )}
            >
              <b className="font-semibold text-ink">I</b>nvite any harness, <b className="font-semibold text-ink">r</b>un anywhere.
            </div>
          )}

          {hasCards && (
            <>
              <div
                ref={stack}
                data-placed=""
                onClick={dismissBackground}
                onScroll={() => {
                  if (stack.current) prevStackScroll.current = stack.current.scrollLeft;
                  syncStackMask();
                }}
                className={cn(
                  "no-bar absolute left-0 isolation-auto touch-pan-x overflow-x-auto overflow-y-hidden overscroll-x-contain",
                  flyPad > 0 && "pointer-events-none",
                )}
                style={{
                  top: placedY,
                  width: area,
                  height: placedH + flyPad,
                }}
              >
                <div onClick={dismissBackground} className="relative h-full" style={{ width: deck.track }}>
                  {cards.map((c, i) => {
                    const active = selected === c.key,
                      d = drag?.key === c.key ? drag : undefined;
                    const slot = slotOf(i);
                    const template = findCard(templates, c.body.template, c.body.templateNode);
                    const pickedApp = findCard(appearances, c.body.appearance, c.body.appearanceNode);
                    const avatar = pickedApp?.avatar || template?.avatar;
                    const nick = c.body.nick || c.body.previewNick;
                    const color = handColor(c);
                    const tint = color ? colorVar(color) : cardTint(BRAND[c.agent] ?? 240);
                    const app = c.body.node ? apps?.apps.find((a) => a.id === c.body.node) : undefined;
                    const baseX = d?.mode === "sort" ? d.startBaseX + d.dx : deck.slotX(slot);
                    const baseY = baseTop + (d?.dy ?? 0);
                    return (
                      <div
                        ref={(node) => setPlacedRef(c.key, node)}
                        key={c.key}
                        data-placed-card={c.key}
                        style={
                          {
                            "--tint": tint,
                            width,
                            height: cardH,
                            left: 0,
                            top: 0,
                            transform: `translate3d(${baseX.toFixed(1)}px, ${baseY.toFixed(1)}px, 0) rotate(0deg)`,
                            zIndex: d ? (active || d.mode === "sort" ? 1260 : 960) : active ? 1200 : slot + 1,
                            opacity: d?.mode === "remove" ? Math.max(0.18, 1 - d.dy / 88) : 1,
                          } as CSSProperties
                        }
                        className={cn(
                          "group/pc pointer-events-auto absolute will-change-transform data-[flying]:z-[1350]!",
                          CARD_SURFACE,
                          padClass,
                          !d && "transition-[transform,box-shadow,opacity] duration-(--dur-4) ease-(--ease-spring) motion-reduce:transition-none",
                          active && "shadow-[0_10px_24px_-6px_rgba(0,0,0,0.16),0_0_0_0.5px_var(--edge)]",
                        )}
                      >
                        <span
                          aria-hidden
                          className={cn(
                            CARD_BAND,
                            "transition-[background-color] duration-(--dur-2) ease-(--ease-out)",
                            active
                              ? "bg-(--tint)"
                              : "bg-[color-mix(in_srgb,var(--tint)_22%,var(--paper))] group-hover/pc:bg-[color-mix(in_srgb,var(--tint)_36%,var(--paper))]",
                          )}
                        />
                        <div className={cn("absolute z-10 flex items-center gap-0.5", small ? "top-1.5 right-1.5" : "top-2 right-2")}>
                          <button
                            data-tool=""
                            type="button"
                            onPointerDown={(e) => e.stopPropagation()}
                            className={cn(
                              active ? `${tinyBase} text-[#fff] opacity-90 hover:bg-white/20` : `${tiny} opacity-70 group-hover/pc:opacity-100`,
                              small ? "size-5.5" : "size-6",
                            )}
                            aria-label={t("cards.remove")}
                            onClick={() => dismissPlaced(c)}
                          >
                            <Minus size={13} />
                          </button>
                          <HandColor channel={channel} card={c} cards={cards} small={small} active={active} />
                        </div>

                        <div
                          role="button"
                          tabIndex={0}
                          data-agent-pick=""
                          aria-label={handName(c)}
                          aria-pressed={active}
                          {...gesture(c, i)}
                          onKeyDown={(e) => {
                            if (e.target === e.currentTarget && (e.key === "Enter" || e.key === " ")) {
                              e.preventDefault();
                              focus(selected === c.key ? "" : c.key);
                            }
                          }}
                          className="relative flex min-h-0 w-full flex-1 cursor-pointer touch-none flex-col items-start outline-none"
                        >
                          {cardFace(c, faceClass, logoPx, avatar)}

                          <div className={cn("relative flex w-full min-w-0 items-center gap-0.5", small ? "mt-1.5" : "mt-2")}>
                            {editing === c.key ? (
                              <input
                                autoFocus
                                aria-label={t("local.name")}
                                placeholder={c.body.previewNick || t("cards.autoName")}
                                defaultValue={c.body.nick ?? ""}
                                onPointerDown={(e) => e.stopPropagation()}
                                onClick={(e) => e.stopPropagation()}
                                className={cn(
                                  "g-field min-w-0 flex-1 rounded-md px-1.5 py-0.5 font-semibold outline-none",
                                  small ? "text-[12px] leading-4" : "text-[13.5px] leading-5",
                                )}
                                onBlur={(e) => {
                                  const v = e.target.value.trim();
                                  if (!v || validNick(v)) setHandNick(channel, c.key, v);
                                  else toast(t("channel.nickBad"), { error: true });
                                  edit("");
                                }}
                                onKeyDown={(e) => {
                                  if (e.key === "Enter") e.currentTarget.blur();
                                  if (e.key === "Escape") {
                                    e.currentTarget.value = c.body.nick ?? "";
                                    e.currentTarget.blur();
                                  }
                                  e.stopPropagation();
                                }}
                              />
                            ) : (
                              <>
                                <span
                                  onPointerDown={active ? (e) => e.stopPropagation() : undefined}
                                  onClick={
                                    active
                                      ? (e) => {
                                          e.stopPropagation();
                                          edit(c.key);
                                        }
                                      : undefined
                                  }
                                  className={cn(
                                    "min-w-0 truncate rounded-md",
                                    active && "-mx-1 px-1 hover:g-picked",
                                    nick
                                      ? cn("font-semibold", small ? "text-[12px] leading-4.5" : "text-[14px] leading-5")
                                      : cn("text-ink-3", small ? "text-[11.5px] leading-4.5" : "text-[13px] leading-5"),
                                  )}
                                >
                                  {nick ? (
                                    <Marked color={color} inline>
                                      {nick}
                                    </Marked>
                                  ) : (
                                    t("cards.autoName")
                                  )}
                                </span>
                                <span className={cn("ml-auto flex shrink-0 items-center", compact && "-mr-1")}>
                                  <button
                                    type="button"
                                    onPointerDown={(e) => e.stopPropagation()}
                                    className={cn(tiny, "size-4.5 opacity-60 group-hover/pc:opacity-100")}
                                    title={t("hand.rename")}
                                    aria-label={t("hand.rename")}
                                    onClick={(e) => {
                                      e.stopPropagation();
                                      edit(c.key);
                                    }}
                                  >
                                    <Pencil size={10} />
                                  </button>
                                  <button
                                    type="button"
                                    onPointerDown={(e) => e.stopPropagation()}
                                    className={cn(tiny, "size-4.5 opacity-60 group-hover/pc:opacity-100")}
                                    title={t("hand.reroll")}
                                    aria-label={t("hand.reroll")}
                                    onClick={(e) => {
                                      e.stopPropagation();
                                      enqueueNamePreview(channel, c.key, true);
                                    }}
                                  >
                                    <RefreshCw size={10} />
                                  </button>
                                </span>
                              </>
                            )}
                          </div>

                          <small
                            title={c.name}
                            className={cn(
                              "relative mt-0.5 flex w-full min-w-0 items-center gap-1 text-ink-3",
                              small ? "text-[10px] leading-3.5" : "text-[11.5px] leading-4",
                            )}
                          >
                            <Logo agent={c.agent} size={small ? 10 : 11} className="shrink-0" />
                            <span className="min-w-0 truncate">{c.name}</span>
                          </small>
                        </div>

                        <div
                          onClick={() => focus(selected === c.key ? "" : c.key)}
                          className="relative mt-auto flex w-full min-w-0 shrink-0 cursor-pointer flex-col gap-0.5 pt-0.5"
                        >
                          {(template || pickedApp) && (
                            <small
                              className={cn(
                                "flex w-full min-w-0 items-center gap-1.5 font-medium text-ink",
                                small ? "text-[10px] leading-3.5" : "text-[11px] leading-4",
                              )}
                            >
                              {template && (
                                <span
                                  title={template.persona}
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    setCraftTab("template");
                                    setFocusPick(channel, c.key);
                                  }}
                                  className="flex min-w-0 items-center gap-0.5 truncate hover:underline"
                                >
                                  <FileText size={small ? 9.5 : 10.5} className="shrink-0 text-ink-3" />
                                  <b className="min-w-0 truncate font-semibold">{template.name}</b>
                                </span>
                              )}
                              {pickedApp && (
                                <span
                                  title={pickedApp.name}
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    setCraftTab("appearance");
                                    setFocusPick(channel, c.key);
                                  }}
                                  className="flex min-w-0 items-center gap-0.5 truncate text-ink-2 hover:underline"
                                >
                                  <Palette size={small ? 9.5 : 10.5} className="shrink-0 text-ink-3" />
                                  <span className="min-w-0 truncate">{pickedApp.name}</span>
                                </span>
                              )}
                            </small>
                          )}
                          <Strength card={c} set={(effort) => update(c, { effort })} small={small} />
                          {!compact && (
                            <AgentLocationRow
                              channel={channel}
                              app={app}
                              card={{
                                dir: c.body.cwd ? { display: placePath(c.body.cwd), place: c.body.cwd } : undefined,
                                set: (dir) => update(c, { cwd: dir.place }),
                              }}
                            />
                          )}
                        </div>
                      </div>
                    );
                  })}
                </div>
              </div>
              {stackFade.left && (
                <div
                  aria-hidden
                  className="pointer-events-none absolute left-0 bg-linear-to-r from-(--ground,var(--paper)) to-transparent"
                  style={{ top: placedY, width: 22, height: placedH, zIndex: 950 }}
                />
              )}
              {stackFade.right && (
                <div
                  aria-hidden
                  className="pointer-events-none absolute bg-linear-to-l from-(--ground,var(--paper)) to-transparent"
                  style={{ top: placedY, left: Math.max(0, area - 22), width: 22, height: placedH, zIndex: 950 }}
                />
              )}
            </>
          )}

          <div
            data-lower-fan=""
            data-fan-mode={crafting ? craftTab : "model"}
            className="pointer-events-none absolute inset-x-0 top-0 will-change-transform"
            style={{
              zIndex: lift ? 1400 : 1000,
              transform: `translate3d(0, ${fanY}px, 0)`,
              transition: stageTransition,
            }}
          >
            <div
              ref={strip}
              data-model-strip=""
              onScroll={onStripScroll}
              className={cn(
                "no-bar relative isolate min-h-0 shrink-0 touch-pan-x overflow-x-auto overflow-y-hidden overscroll-x-contain",
                fan.overflow ? "pointer-events-auto" : "pointer-events-none",
              )}
              style={{ width: area, height: stripH + lift, paddingTop: lift, marginTop: -lift }}
            >
              <div key={crafting ? `craft:${craftTab}` : "models"} onClick={dismissBackground} className="g-fade relative h-full" style={{ width: fan.track }}>
                {crafting ? (
                  <>
                    {craft.choices.map((item, i) => {
                      const k = craftSlotKey(item);
                      const isTpl = craftTab === "template";
                      const Icon = isTpl ? FileText : Palette;
                      const on = isTpl
                        ? current.body.template === item.id && (current.body.templateNode ?? "") === item.origin.source
                        : current.body.appearance === item.id && (current.body.appearanceNode ?? "") === item.origin.source;
                      const lifting = drag?.mode === "place" && drag.key === k && drag.dy < 0;
                      const tint = cardTint(isTpl ? 226 : 328);
                      const details = "persona" in item ? item.persona : undefined;
                      const footMeta = item.folder || (item.origin.source ? item.origin.name : "");
                      return (
                        <div
                          key={k}
                          ref={(node) => setSlotRef(k, node)}
                          style={{
                            position: "absolute",
                            left: 0,
                            bottom: foot,
                            zIndex: lifting ? craft.choices.length + 10 : on ? craft.choices.length + 3 : i + 1,
                          }}
                          className={WHEEL_SLOT}
                        >
                          <button
                            type="button"
                            data-card-option={item.id}
                            data-source={item.origin.source}
                            aria-pressed={on}
                            title={details ? `${item.name}\n${details}` : item.name}
                            {...craftGesture(item)}
                            style={{ "--tint": tint, width, height: cardH } as CSSProperties}
                            className={cn(
                              "group/mc relative cursor-pointer touch-pan-x outline-none focus-visible:ring-2 focus-visible:ring-ink/30",
                              CARD_SURFACE,
                              padClass,
                              "transition-[box-shadow] duration-(--dur-2) ease-(--ease-out)",
                              lifting && "shadow-[0_14px_30px_rgba(0,0,0,0.2),0_0_0_1px_var(--edge)]",
                            )}
                          >
                            <span
                              aria-hidden
                              className={cn(
                                CARD_BAND,
                                "transition-[background-color] duration-(--dur-2) ease-(--ease-out)",
                                on
                                  ? "bg-(--tint)"
                                  : "bg-[color-mix(in_srgb,var(--tint)_22%,var(--paper))] group-hover/mc:bg-[color-mix(in_srgb,var(--tint)_36%,var(--paper))]",
                              )}
                            />
                            <span
                              aria-hidden
                              className={cn(
                                "pointer-events-none absolute grid place-items-center rounded-full bg-[#fff] text-[#111] shadow-sm transition-[opacity,transform] duration-(--dur-2) ease-(--ease-out)",
                                small ? "top-1.5 right-1.5 size-4.5" : "top-2.5 right-2.5 size-5",
                                on ? "scale-100 opacity-100" : "scale-75 opacity-0",
                              )}
                            >
                              <Check size={small ? 10 : 12} strokeWidth={3} />
                            </span>

                            <span className="relative shrink-0 self-start">
                              <span className={cn(FACE_RING, faceClass)}>
                                {item.avatar ? (
                                  <img alt="" draggable={false} className="size-full object-cover" src={item.avatar} />
                                ) : (
                                  <Icon size={Math.round(logoPx * 0.82)} className="text-ink-3" />
                                )}
                              </span>
                              {item.origin.info && <NodeBadge node={item.origin.info} size={small ? 12 : 14} />}
                            </span>

                            <span
                              dir="auto"
                              className={cn(
                                "relative line-clamp-2 w-full shrink-0 overflow-hidden font-semibold break-words text-ink",
                                small ? "mt-1.5 text-[12px] leading-[1.2]" : medium ? "mt-1.5 text-[13px] leading-[1.2]" : "mt-2 text-[14.25px] leading-[1.22]",
                              )}
                            >
                              {item.name}
                            </span>

                            {details ? (
                              <span
                                dir="auto"
                                className={cn(
                                  "relative mt-1 w-full overflow-hidden break-words text-ink-3",
                                  compact
                                    ? "line-clamp-2 text-[9.5px] leading-3.25"
                                    : small
                                      ? "line-clamp-2 text-[10px] leading-3.5"
                                      : "line-clamp-3 text-[11px] leading-[1.36]",
                                )}
                              >
                                {details}
                              </span>
                            ) : (
                              <small
                                className={cn(
                                  "relative mt-0.5 flex w-full min-w-0 items-center gap-1 text-ink-3",
                                  small ? "text-[10px] leading-3.5" : "text-[11.5px] leading-4",
                                )}
                              >
                                <Icon size={small ? 10 : 11} className="shrink-0" />
                                <span className="min-w-0 truncate">{t(isTpl ? "role.roles" : "role.decors")}</span>
                              </small>
                            )}

                            {!compact && footMeta && (
                              <small
                                className={cn(
                                  "relative mt-auto flex w-full min-w-0 items-center gap-1 pt-0.5 text-ink-3",
                                  small ? "text-[10px] leading-3.5" : "text-[11px] leading-4",
                                )}
                              >
                                {item.folder ? <Folder size={small ? 10 : 11} className="shrink-0" /> : <Server size={small ? 10 : 11} className="shrink-0" />}
                                <span dir="auto" className="min-w-0 truncate">
                                  {footMeta}
                                </span>
                              </small>
                            )}
                          </button>
                        </div>
                      );
                    })}
                    <div
                      ref={(node) => setSlotRef("__roles__", node)}
                      style={{ position: "absolute", left: 0, bottom: foot, zIndex: craft.choices.length + 1 }}
                      className={WHEEL_SLOT}
                    >
                      <MoreCard small={small} cardW={width} cardH={cardH} channel={channel} rolesOnly />
                    </div>
                  </>
                ) : (
                  <>
                    {display.map((s, i) => {
                      const c = { ...s, body: { ...s.body, ...overrides[s.key] } };
                      const preset = c.body.preset || c.choices?.presets?.default || "";
                      const app = c.body.node ? apps?.apps.find((a) => a.id === c.body.node) : undefined;
                      const keysFor = (p: string) => startKeys(c.choices?.attached, "effort", lang, c.body.attach ?? "", p, (id) => id);
                      const { keys } = keysFor(preset);
                      const { featKey } = featKeys(keys, () => set({ attach: nextPick(keys) }));
                      const lifting = drag?.mode === "place" && drag.key === c.key && drag.dy < 0;
                      const set = (part: Partial<NewMember>) => override((prev) => ({ ...prev, [c.key]: { ...prev[c.key], ...part } }));
                      const tint = cardTint(BRAND[c.agent] ?? 220);
                      return (
                        <div
                          key={c.key}
                          ref={(node) => setSlotRef(c.key, node)}
                          style={{ position: "absolute", left: 0, bottom: foot, zIndex: lifting ? 40 : i + 1 }}
                          className={WHEEL_SLOT}
                        >
                          <div
                            data-model-source=""
                            {...(canHide ? press : {})}
                            onContextMenu={
                              canHide
                                ? (e) => {
                                    if (press.onContextMenu(e)) return;
                                    e.preventDefault();
                                    openMenu(c, { x: e.clientX, y: e.clientY });
                                  }
                                : undefined
                            }
                            style={{ "--tint": tint, width, height: cardH } as CSSProperties}
                            className={cn(
                              "group/mc relative",
                              CARD_SURFACE,
                              padClass,
                              "transition-[box-shadow] duration-(--dur-2) ease-(--ease-out)",
                              lifting && "shadow-[0_12px_28px_rgba(0,0,0,0.18),0_0_0_0.5px_var(--edge)]",
                            )}
                          >
                            <span
                              aria-hidden
                              className={cn(
                                CARD_BAND,
                                "bg-[color-mix(in_srgb,var(--tint)_22%,var(--paper))] transition-[background-color] duration-(--dur-2) ease-(--ease-out) group-hover/mc:bg-[color-mix(in_srgb,var(--tint)_36%,var(--paper))]",
                              )}
                            />
                            <CardQuotaBars
                              agent={c.agent}
                              using={[c.body.model, c.model?.resolved, c.model?.name]}
                              local={!isFar(channel)}
                              node={c.body.node}
                              picked={false}
                              phone={small}
                            />
                            <button
                              type="button"
                              aria-label={`${c.name} · ${c.nodeName}`}
                              data-card-pick=""
                              {...gesture(c, -1, c)}
                              className="relative flex min-h-0 w-full flex-1 cursor-pointer touch-pan-x flex-col items-start text-left outline-none select-none"
                            >
                              {cardFace(c, faceClass, logoPx)}
                              <span
                                title={c.name}
                                className={cn(
                                  "relative line-clamp-2 w-full shrink-0 overflow-hidden font-semibold break-words text-ink",
                                  small
                                    ? "mt-1.5 text-[12px] leading-[1.2]"
                                    : medium
                                      ? "mt-1.5 text-[13px] leading-[1.2]"
                                      : "mt-2 text-[14.25px] leading-[1.22]",
                                )}
                              >
                                {c.name}
                              </span>
                              <small
                                className={cn(
                                  "relative mt-0.5 flex w-full min-w-0 items-center gap-1 text-ink-3",
                                  small ? "text-[10px] leading-3.5" : "text-[11.5px] leading-4",
                                )}
                              >
                                <Logo agent={c.agent} size={small ? 10 : 11} className="shrink-0" />
                                <span className="min-w-0 truncate">{agentName(c.agent)}</span>
                              </small>
                            </button>

                            <div className="relative mt-auto flex w-full min-w-0 shrink-0 flex-col gap-0.5 pt-0.5">
                              {!compact && c.choices?.presets?.presets?.length && c.choices.presets.presets.length > 1 ? (
                                <Choose
                                  compact
                                  className="-mx-1 max-w-[calc(100%+0.5rem)]"
                                  label={t("composer.preset")}
                                  value={preset}
                                  onChange={(v) => set({ preset: v, ...(!keysFor(v).fits ? { attach: undefined } : {}) })}
                                  options={c.choices.presets.presets.map((x) => ({ value: x.id, label: presetName(x.id, x) }))}
                                />
                              ) : null}
                              <Strength
                                card={c}
                                small={small}
                                extra={featKey ? <span className="-my-1 -mr-1 origin-right scale-85">{featKey}</span> : undefined}
                                set={(effort) => {
                                  set({ effort });
                                  notePicked(qc, c.agent, c.model?.value ?? "", effort, c.choices);
                                }}
                              />
                              {!compact && (
                                <AgentLocationRow
                                  channel={channel}
                                  app={app}
                                  card={{ dir: dirs[c.key], set: (dir) => setDirs((prev) => ({ ...prev, [c.key]: dir })) }}
                                />
                              )}
                            </div>
                          </div>
                        </div>
                      );
                    })}
                    <div
                      ref={(node) => setSlotRef("__more__", node)}
                      style={{ position: "absolute", left: 0, bottom: foot, zIndex: display.length + 1 }}
                      className={WHEEL_SLOT}
                    >
                      <MoreCard small={small} cardW={width} cardH={cardH} channel={channel} />
                    </div>
                  </>
                )}
              </div>
            </div>
          </div>
        </div>
      </div>

      <nav
        aria-label={t("settings.roles")}
        className="absolute inset-x-0 top-0 z-[1500] flex items-center justify-center px-3 will-change-transform"
        style={{
          width: area,
          height: drillH,
          transform: `translate3d(0, ${drillY}px, 0)`,
          transition: stageTransition,
        }}
      >
        <div ref={drillRow} className="no-bar flex max-w-full items-center gap-1.5 overflow-x-auto overscroll-x-contain px-1 py-1">
          {crafting ? (
            <>
              <button type="button" data-craft-back="" aria-label={t("cards.back")} onClick={() => focus("")} className={DRILL_BACK}>
                <ChevronLeft size={14} className="shrink-0 text-ink-3" />
                <span className="truncate">{t("composer.model")}</span>
              </button>
              <button
                type="button"
                data-craft-tab="template"
                aria-pressed={craftTab === "template"}
                onClick={() => setCraftTab("template")}
                className={craftTab === "template" ? DRILL_ON : DRILL_CHIP}
              >
                {currentTemplate?.avatar ? (
                  <img alt="" src={currentTemplate.avatar} className="size-4 shrink-0 rounded-face object-cover" />
                ) : (
                  <FileText size={13.5} className="shrink-0" />
                )}
                <span className="truncate">{t("role.roles")}</span>
                {currentTemplate && <Check size={12} strokeWidth={2.6} className="shrink-0" />}
              </button>
              <button
                type="button"
                data-craft-tab="appearance"
                aria-pressed={craftTab === "appearance"}
                onClick={() => setCraftTab("appearance")}
                className={craftTab === "appearance" ? DRILL_ON : DRILL_CHIP}
              >
                {currentAppearance?.avatar ? (
                  <img alt="" src={currentAppearance.avatar} className="size-4 shrink-0 rounded-face object-cover" />
                ) : (
                  <Palette size={13.5} className="shrink-0" />
                )}
                <span className="truncate">{t("role.decors")}</span>
                {currentAppearance && <Check size={12} strokeWidth={2.6} className="shrink-0" />}
              </button>
              {craft.nodes.size > 1 && (
                <>
                  <span aria-hidden className="mx-0.5 h-4 w-px shrink-0 bg-edge" />
                  {Array.from(craft.nodes, ([src, label]) => (
                    <button
                      type="button"
                      key={src || "local"}
                      aria-pressed={craft.node === src}
                      onClick={() => craft.setNode(craft.node === src ? "*" : src)}
                      className={craft.node === src ? DRILL_ON : DRILL_CHIP}
                    >
                      <Server size={12.5} className="shrink-0 opacity-75" />
                      <span className="max-w-28 truncate">{label}</span>
                    </button>
                  ))}
                </>
              )}
              {craft.folders.length > 0 && (
                <>
                  <span aria-hidden className="mx-0.5 h-4 w-px shrink-0 bg-edge" />
                  {craft.folders.map((f) => (
                    <button
                      type="button"
                      key={f}
                      aria-pressed={craft.folder === f}
                      onClick={() => craft.setFolder(craft.folder === f ? "" : f)}
                      className={craft.folder === f ? DRILL_ON : DRILL_CHIP}
                    >
                      <Folder size={12.5} className="shrink-0 opacity-75" />
                      <span dir="auto" className="max-w-28 truncate">
                        {f}
                      </span>
                    </button>
                  ))}
                </>
              )}
            </>
          ) : (
            <>
              <button
                type="button"
                aria-label={t("settings.roles")}
                title={t("settings.roles")}
                onPointerEnter={rolesBoardAhead}
                onClick={() => openRoles()}
                className={cn(DRILL_CHIP, "px-2.5")}
              >
                <Layers size={14} className="shrink-0 text-ink-3" />
              </button>
              {host ? (
                <>
                  <button
                    type="button"
                    aria-label={t("cards.back")}
                    onClick={() => {
                      setNode("*");
                      setKind(undefined);
                    }}
                    className={DRILL_BACK}
                  >
                    <ChevronLeft size={14} className="shrink-0 text-ink-3" />
                    {host.id ? <PeerFace src={host.avatar} size={16} id={host.id} name={host.name} /> : <Server size={13} className="shrink-0 text-ink-3" />}
                    <span className="max-w-28 truncate">{host.name}</span>
                  </button>
                  {host.kinds.length > 0 && <span aria-hidden className="mx-0.5 h-4 w-px shrink-0 bg-edge" />}
                  {host.kinds.map((k) => (
                    <button
                      type="button"
                      key={k}
                      className={kind === k ? DRILL_ON : DRILL_CHIP}
                      aria-label={agentName(k)}
                      aria-pressed={kind === k}
                      onClick={() => setKind(kind === k ? undefined : k)}
                    >
                      <Logo agent={k} size={14} className="shrink-0" />
                      <span className="truncate">{agentName(k)}</span>
                    </button>
                  ))}
                </>
              ) : onlyHost ? (
                onlyHost.kinds.map((k) => (
                  <button
                    type="button"
                    key={k}
                    className={kind === k ? DRILL_ON : DRILL_CHIP}
                    aria-pressed={kind === k}
                    onClick={() => {
                      setNode(onlyHost.id);
                      setKind(kind === k ? undefined : k);
                    }}
                  >
                    <Logo agent={k} size={14} className="shrink-0" />
                    <span className="truncate">{agentName(k)}</span>
                  </button>
                ))
              ) : (
                hosts.map((x) => (
                  <button type="button" key={x.id || "local"} className={DRILL_CHIP} onClick={() => setNode(x.id)}>
                    {x.id ? <PeerFace src={x.avatar} size={16} id={x.id} name={x.name} /> : <Server size={13} className="shrink-0 text-ink-3" />}
                    <span className="max-w-32 truncate">{x.name}</span>
                  </button>
                ))
              )}
            </>
          )}
        </div>
      </nav>

      {menuCard && (
        <Menu.Root open={!!menuAt} onOpenChange={(open) => !open && setMenuAt(null)}>
          <MenuPortal>
            <Menu.Positioner anchor={anchor} side="bottom" align="start" sideOffset={4} collisionPadding={8} className="z-50">
              <MenuItems items={[{ icon: <EyeOff size={15} />, label: t("cards.hide"), run: () => void hideModel(menuCard) }]} label={menuCard.name} />
            </Menu.Positioner>
          </MenuPortal>
        </Menu.Root>
      )}
    </div>
  );
}

/** After a pointer's press on a card (computer): the keys the composer's of channel ch if they
 *  were nowhere, so Enter sends the cards picked. */
function keysToComposer(ch: string) {
  if (!fine() || (document.activeElement && document.activeElement !== document.body)) return;
  document.querySelector<HTMLElement>(`[data-keep="composer:${CSS.escape(ch)}"]`)?.focus({ preventScroll: true });
}
