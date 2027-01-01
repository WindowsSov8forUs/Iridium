// Single continuous rainbow-arc hand: picked agents sit on the left, model/craft cards on the
// right, separated by an arc-aligned divider. Clicking a model card spawns an independent picked
// copy on the left while anchoring the clicked card in place and nudging cards to its right.
import { Popover } from "@base-ui/react/popover";
import { ColorDots } from "../../colors";
import { Menu } from "@base-ui/react/menu";
import { Choose } from "../../choose";
import { MenuItems } from "../../sidebar";
import { useQueryClient } from "@tanstack/react-query";
import { useQueries, useQuery } from "../../api/query";
import { Check, ChevronLeft, EyeOff, FileText, Folder, Layers, Palette, Pencil, Plus, RefreshCw, Server, X } from "lucide-react";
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
import { AGENTS, agentName, cn, Logo, fine, PeerFace, PopSurface, MenuPortal, useLongPress, useMenuAt, usePhone, usePointAnchor } from "../../ui";
import { Harnesses } from "../../harnesses";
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

/** Single unbroken rainbow-arc stage shared between picked cards (left) and source/craft cards
 *  (right), using the pre-redesign wheelArc curvature centered at area / 2.
 *  Picked cards hug the left side of the divider by divGap and candidate cards hug the right
 *  side by divGap so both sides read as one continuous unbroken fan. */
export function stageOf(leftCount: number, rightCount: number, area: number, cw: number, small = false, splitW?: number) {
  const narrow = area < 520 || small;
  const leftPad = narrow ? 10 : 20;
  const rightPad = narrow ? 10 : 20;
  const divGap = narrow ? 12 : 16;
  const pitch = Math.round(cw * (narrow ? 0.9 : 0.92));

  const leftSpan = leftCount > 0 ? (leftCount - 1) * pitch + cw : 0;
  const rightSpan = rightCount > 0 ? (rightCount - 1) * pitch + cw : 0;

  const minLeftW = area > 0 ? Math.min(Math.floor(area * 0.44), Math.max(cw + divGap + leftPad, narrow ? 132 : 196)) : 0;
  const minRightW = area > 0 ? Math.min(Math.floor(area * 0.48), cw + divGap + rightPad) : 0;
  const maxLeftW = Math.max(minLeftW, Math.min(Math.floor(area * 0.56), Math.max(minLeftW, area - minRightW)));

  // Balanced default split: center the combined fan when both sides fit; otherwise give picked
  // cards their natural unclipped width up to maxLeftW so desktop picks never clip at the divider.
  let defaultLeftW = 0;
  if (leftCount > 0) {
    const naturalLeft = leftSpan + divGap;
    const naturalRight = divGap + rightSpan;
    const totalFan = naturalLeft + naturalRight;
    if (totalFan + leftPad + rightPad <= area) {
      const fanLeft = Math.round((area - totalFan) / 2);
      defaultLeftW = Math.max(minLeftW, Math.min(maxLeftW, fanLeft + naturalLeft));
    } else {
      defaultLeftW = Math.min(maxLeftW, Math.max(minLeftW, leftPad + naturalLeft));
    }
  }
  const leftW = leftCount > 0 ? Math.max(minLeftW, Math.min(maxLeftW, Math.round(splitW ?? defaultLeftW))) : 0;
  const rightW = Math.max(0, area - leftW);

  // Right-align picked cards inside the left pane so the newest picked card hugs the divider cleanly.
  const leftStart = leftCount > 0 ? Math.max(leftPad, leftW - divGap - leftSpan) : leftPad;
  const leftOverflow = leftW > 0 && leftCount > 0 && leftSpan + leftPad + divGap > leftW;
  const leftTrack = Math.max(leftW, leftSpan + leftPad + divGap);

  const rightBaseX =
    leftCount > 0
      ? divGap
      : rightSpan + 2 * rightPad > area
        ? rightPad
        : Math.round((area - rightSpan) / 2);
  const rightOverflow = rightW > 0 && rightCount > 0 && rightBaseX + rightSpan + rightPad > rightW;
  const rightTrack = Math.max(rightW, rightBaseX + rightSpan + rightPad);

  // Exact same continuous arc geometry as fanOf/a5165963: one unbroken rainbow arc centered at area / 2.
  const radius = Math.max(narrow ? 1100 : 1800, narrow ? area * 2.8 : area * 2.4);
  const maxDeg = narrow ? 11 : 12;
  const arcCenter = area / 2;

  const leftSlot = (i: number, slL = 0) => {
    const x = leftStart + i * pitch;
    const screenCx = x - slL + cw / 2;
    const { r, y } = wheelArc(screenCx, arcCenter, radius, maxDeg);
    return { x, y, r };
  };
  const rightSlot = (j: number, slR = 0) => {
    const x = rightBaseX + j * pitch;
    const screenCx = leftW + (x - slR) + cw / 2;
    const { r, y } = wheelArc(screenCx, arcCenter, radius, maxDeg);
    return { x, y, r };
  };
  const dividerRot = leftCount > 0 ? wheelArc(leftW, arcCenter, radius, maxDeg).r : 0;

  return {
    leftW,
    rightW,
    minLeftW,
    maxLeftW,
    leftPad,
    rightPad,
    divGap,
    pitch,
    radius,
    maxDeg,
    arcCenter,
    leftStart,
    rightBaseX,
    leftSpan,
    rightSpan,
    leftTrack,
    rightTrack,
    leftOverflow,
    rightOverflow,
    leftSlot,
    rightSlot,
    dividerRot,
  };
}

/** Convert pure vertical mouse-wheel scrolling into horizontal strip scrolling while leaving
 *  native macOS/trackpad horizontal & diagonal two-finger swipes completely untouched so they
 *  never oscillate between dx and dy. */
function useHorizontalWheel(ref: RefObject<HTMLElement | null>, active = true, onMove?: () => void) {
  useEffect(() => {
    const el = ref.current;
    if (!el || !active) return;
    let lastHorizAt = 0;
    const onWheel = (e: WheelEvent) => {
      if (e.ctrlKey) return;
      const scale = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? Math.max(el.clientWidth, 1) : 1;
      const dx = e.deltaX * scale;
      const dy = e.deltaY * scale;
      // Trackpad horizontal/diagonal swipe: let native smooth horizontal scroll handle it directly.
      if (dx !== 0) {
        lastHorizAt = performance.now();
        return;
      }
      if (dy === 0 || performance.now() - lastHorizAt < 300) return;
      const max = el.scrollWidth - el.clientWidth;
      if (max <= 0) return;
      e.preventDefault();
      const next = Math.max(0, Math.min(max, el.scrollLeft + dy));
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
const FACE_RING = "relative grid shrink-0 place-items-center overflow-hidden rounded-face border-paper bg-paper text-ink shadow-[0_0_0_0.5px_var(--edge)]";
const WHEEL_SLOT = "pointer-events-auto will-change-transform [contain:layout_style]";

const chipStyle = (room: string, look: string) =>
  `g-press flex h-8 shrink-0 cursor-pointer items-center rounded-full border text-[12.5px] font-medium outline-none transition-[background-color,box-shadow,border-color,color] duration-(--dur-1) focus-visible:ring-2 focus-visible:ring-ink/25 pointer-coarse:h-9 ${room} ${look}`;
const CHIP_PAPER = "border-edge bg-paper/90 shadow-[0_1px_3px_rgba(0,0,0,0.05)] hover:g-picked hover:text-ink";
const DRILL_CHIP = chipStyle("gap-1.5 px-3", `${CHIP_PAPER} text-ink-2`);
const DRILL_ON = chipStyle("gap-1.5 px-3", "border-ink/15 bg-paper g-picked font-semibold text-ink");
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

/** Subtle arc-aligned vertical divider separating picked cards (left) from the deck (right). */
function StageDivider({
  dividerRef,
  leftW,
  minLeftW,
  maxLeftW,
  rot,
  onResize,
  onReset,
}: {
  dividerRef?: RefObject<HTMLDivElement | null>;
  leftW: number;
  minLeftW: number;
  maxLeftW: number;
  rot: number;
  onResize: (nextW: number, done: boolean) => void;
  onReset: () => void;
}) {
  const [dragging, setDragging] = useState(false);
  const from = useRef({ x: 0, w: 0 });
  const set = (nextW: number, done: boolean) => {
    onResize(Math.max(minLeftW, Math.min(maxLeftW, Math.round(nextW))), done);
  };
  return (
    <div
      ref={dividerRef}
      role="separator"
      aria-orientation="vertical"
      aria-label={t("hand.resize")}
      aria-valuemin={minLeftW}
      aria-valuemax={maxLeftW}
      aria-valuenow={leftW}
      tabIndex={0}
      data-stage-divider=""
      data-dragging={dragging ? "" : undefined}
      style={{
        left: leftW,
        transform: `translateX(-50%) rotate(${rot.toFixed(2)}deg)`,
        transformOrigin: "center 70%",
      }}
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
      onDoubleClick={onReset}
      onKeyDown={(e) => {
        if (e.key === "Home") {
          e.preventDefault();
          onReset();
          return;
        }
        const by = { ArrowLeft: -16, ArrowRight: 16 }[e.key];
        if (by) {
          e.preventDefault();
          set(leftW + by, true);
        }
      }}
      className={cn(
        "group pointer-events-auto absolute top-3 bottom-5 z-30 w-5 cursor-col-resize touch-none outline-none pointer-coarse:w-7",
        !dragging && "transition-[left,transform] duration-350 ease-(--ease-out)",
      )}
    >
      <span
        aria-hidden
        className={cn(
          "pointer-events-none absolute inset-y-0 left-1/2 -translate-x-1/2 transition-[background,width] duration-(--dur-1)",
          dragging
            ? "w-[1.5px] bg-[linear-gradient(to_bottom,transparent,var(--ink-3)_10%,var(--ink-3)_90%,transparent)]"
            : "w-px bg-[linear-gradient(to_bottom,transparent,var(--ink-4)_10%,var(--ink-4)_90%,transparent)] group-hover:bg-[linear-gradient(to_bottom,transparent,var(--ink-3)_10%,var(--ink-3)_90%,transparent)] group-focus-visible:bg-[linear-gradient(to_bottom,transparent,var(--ink-3)_10%,var(--ink-3)_90%,transparent)]",
        )}
      />
      <span
        aria-hidden
        className="pointer-events-none absolute top-1/2 left-1/2 flex h-6 w-1.5 -translate-x-1/2 -translate-y-1/2 items-center justify-center rounded-full bg-paper shadow-[0_0_0_0.5px_var(--edge),0_1px_3px_rgba(0,0,0,0.08)]"
      >
        <span className="h-2.5 w-[1.5px] rounded-full bg-ink-4" />
      </span>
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

type StageTransition = {
  prevLeftW: number;
  prevLeftPos: Map<string, { screenX: number; y: number; r: number }>;
  prevRightPos: Map<string, { screenX: number; y: number; r: number }>;
  deal?: {
    newKey: string;
    fromKey: string;
    fromX: number;
    fromY: number;
    fromR: number;
  };
};

const tinyBase = "g-press grid shrink-0 place-items-center rounded-full pointer-coarse:size-6";
const tiny = `${tinyBase} text-ink-3 hover:g-picked hover:text-ink`;
let serial = 0;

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
    position: "absolute",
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
  copy.style.transform = "translateY(20px) scale(0.94)";
  window.setTimeout(() => copy.remove(), 210);
}

/** Compact colour-tag picker sitting on the white card body beside the name (never clashing on the top band). */
function HandColor({ channel, card, cards, small }: { channel: string; card: Card; cards: readonly Card[]; small: boolean }) {
  const [open, setOpen] = useState(false);
  const color = handColor(card);
  return (
    <span
      className="inline-flex shrink-0"
      onPointerDown={(e) => e.stopPropagation()}
      onClick={(e) => e.stopPropagation()}
    >
      <Popover.Root open={open} onOpenChange={setOpen}>
        <Popover.Trigger
          type="button"
          className={cn(tiny, small ? "-ml-1 size-4.5" : "-ml-0.5 size-5")}
          aria-label={t("color.tags")}
          title={t("color.tags")}
        >
          <span
            className={cn("rounded-full shadow-[0_0_0_0.5px_var(--edge)]", small ? "size-2.5" : "size-3")}
            style={{ background: color ? colorVar(color) : cardTint(BRAND[card.agent] ?? 240) }}
          />
        </Popover.Trigger>
        <PopSurface side="top" align="start" sideOffset={6} className="w-[min(280px,calc(100vw-16px))] p-2">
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
    </span>
  );
}

export function LeadCard({ channel, card }: { channel: string; card: Card }) {
  const template = findCard(useChannelTemplates(channel, true), card.body.template, card.body.templateNode);
  const appearance = findCard(useChannelAppearances(channel, true), card.body.appearance, card.body.appearanceNode);
  const avatar = appearance?.avatar || template?.avatar || card.avatar;
  return (
    <div className="pointer-events-none absolute inset-x-3 bottom-full mb-1.5 flex items-center gap-1.5 text-xs text-ink-3">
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

function MoreCard({ phone, small, cardW, cardH, channel, rolesOnly = false }: { phone: boolean; small: boolean; cardW: number; cardH: number; channel: string; rolesOnly?: boolean }) {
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
      {!phone && (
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
      )}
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

  // Use app-wide phone media query (with <520 fallback for narrow test containers) so 900x800 & 1200x520 desktop windows keep Roles.
  const isPhone = usePhone();
  const phone = isPhone || w < 520;
  const compact = cardRoom < 342;
  const small = phone || w < 640 || cardRoom < 448;
  const medium = !small && cardRoom < 520;
  const width = compact ? 120 : small ? 132 : medium ? 150 : 164;
  const cardH = compact ? 156 : small ? 172 : medium ? 196 : 212;
  const bandH = compact ? 30 : small ? 36 : medium ? 44 : 52;
  const padClass = compact ? "p-2" : small ? "p-2.5" : medium ? "p-3" : "p-3.5";
  const faceClass = compact
    ? "mt-0.5 size-10 border-2"
    : small
      ? "mt-1 size-11 border-2"
      : medium
        ? "mt-1 size-14 border-2"
        : "mt-1.5 size-16 border-[2.5px]";
  const logoPx = compact ? 18 : small ? 22 : medium ? 26 : 30;
  const area = Math.max(260, w);

  const stageCanvas = useRef<HTMLDivElement>(null);
  const arcBox = useRef<HTMLDivElement>(null);
  const dividerRef = useRef<HTMLDivElement>(null);
  const leftPane = useRef<HTMLDivElement>(null);
  const rightPane = useRef<HTMLDivElement>(null);
  const drillRow = useRef<HTMLDivElement>(null);
  const leftSlots = useRef(new Map<string, HTMLDivElement>());
  const rightSlots = useRef(new Map<string, HTMLDivElement>());
  const stageTransRef = useRef<StageTransition | null>(null);
  const flyTimers = useRef<number[]>([]);
  const glideTimerL = useRef(0);
  const glideTimerR = useRef(0);

  const [node, setNode] = useState("*");
  const [hiddenHarnesses, setHiddenHarnesses] = useState<ReadonlySet<Agent>>(() => new Set());
  const [craftTab, setCraftTab] = useState<"template" | "appearance">("template");
  const [overrides, override] = useState<Record<string, Partial<NewMember>>>({});
  const [drag, move] = useState<Drag>();
  const held = useRef<Drag | undefined>(undefined);
  const swiped = useRef(false);
  const [editing, edit] = useState("");
  const [splitW, setSplitW] = useState<number | undefined>(undefined);

  // All available Harnesses across hosts (in canonical AGENTS order), for the far-left joint Harness filter.
  const allKinds = useMemo(() => {
    const present = new Set<Agent>();
    for (const h of hosts) for (const k of h.kinds) present.add(k);
    return AGENTS.filter((k) => present.has(k));
  }, [hosts]);

  const host = hosts.find((x) => x.id === node);
  const scopeKinds = useMemo(() => (host ? host.kinds : allKinds), [host, allKinds]);
  const scopeKindSet = useMemo(() => new Set<Agent>(scopeKinds), [scopeKinds]);

  // Every scope (all hosts or one host, any Harness filter) excludes hidden models (used < 0)
  // and applies the same recent-cards filter & cap; full model selection lives in the + menu.
  const hostSources = useMemo(
    () => sources.filter((c) => c.used >= 0 && (!host || (c.body.node ?? "") === node)),
    [sources, host, node],
  );
  const eligible = useMemo(
    () => (hiddenHarnesses.size === 0 ? hostSources : hostSources.filter((c) => !hiddenHarnesses.has(c.agent))),
    [hostSources, hiddenHarnesses],
  );
  const shown = eligible
    .filter((c, i) => c.used > 1 || eligible.findIndex((x) => x.agent === c.agent && x.body.node === c.body.node) === i)
    .slice(0, small ? 6 : 9);
  const display = shown.length ? shown : eligible.slice(0, small ? 6 : 9);

  const crafting = !!current;
  const currentTemplate = current ? findCard(templates, current.body.template, current.body.templateNode) : undefined;
  const currentAppearance = current ? findCard(appearances, current.body.appearance, current.body.appearanceNode) : undefined;
  const craft = useCardFilter(craftTab === "template" ? templates : appearances);
  const craftSlotKey = (item: ScopedCard<Template | Appearance>) => `craft:${craftTab}:${item.origin.source}:${item.id}`;

  const rightKeys = useMemo(
    () => (crafting ? [...craft.choices.map(craftSlotKey), "__roles__"] : [...display.map((c) => c.key), "__more__"]),
    [crafting, craft.choices, craftTab, display],
  );

  const slotOf = (i: number) => {
    if (drag?.mode !== "sort") return i;
    if (i === drag.origin) return drag.target;
    if (i > drag.origin && i <= drag.target) return i - 1;
    if (i < drag.origin && i >= drag.target) return i + 1;
    return i;
  };

  const hasCards = cards.length > 0;
  const stage = useMemo(
    () => stageOf(cards.length, Math.max(1, rightKeys.length), area, width, small, splitW),
    [cards.length, rightKeys.length, area, width, small, splitW],
  );

  // Exact arc vertical room so neither top crown nor outer tilted corners ever clip.
  const edgeArc = wheelArc(area, area / 2, stage.radius, stage.maxDeg);
  const arcLow = edgeArc.y + (width / 2) * Math.sin((Math.abs(edgeArc.r) * Math.PI) / 180);
  const foot = (small ? 10 : 14) + Math.min(Math.max(Math.ceil(arcLow), small ? 18 : 24), small ? 38 : 48);
  const stripH = cardH + foot + (small ? 14 : 20);
  const drillH = phone ? 44 : 46;
  const taglineH = compact ? 0 : small ? 36 : 48;
  const totalH = taglineH + stripH + drillH;

  // Reserve a constant 24px floor for the floating LeadCard so picking the 1st card shifts nothing vertically.
  const freeH = Math.max(0, h - 24 - totalH);
  const stageTop = freeH <= 0
    ? 0
    : phone
      ? Math.max(8, Math.min(freeH - Math.min(78, Math.round(h * 0.11)), Math.round(freeH * 0.68)))
      : Math.max(8, Math.round(freeH * 0.44));

  const clearLeftGlide = useCallback(() => {
    if (glideTimerL.current) {
      clearTimeout(glideTimerL.current);
      glideTimerL.current = 0;
    }
    for (const elNode of leftSlots.current.values()) {
      if (elNode.style.transition) elNode.style.transition = "";
    }
  }, []);

  const clearRightGlide = useCallback(() => {
    if (glideTimerR.current) {
      clearTimeout(glideTimerR.current);
      glideTimerR.current = 0;
    }
    for (const elNode of rightSlots.current.values()) {
      if (elNode.style.transition) elNode.style.transition = "";
    }
  }, []);

  const syncLeftWheel = useCallback(
    (animate = false, trans?: StageTransition) => {
      const s = leftPane.current;
      if (!s || !hasCards) return;
      const sl = s.scrollLeft;
      const max = Math.max(0, s.scrollWidth - s.clientWidth);
      if (animate || trans) clearLeftGlide();
      let moved = false;
      const flipItems: Array<{ el: HTMLDivElement; rest: string }> = [];
      for (let i = 0; i < cards.length; i++) {
        const c = cards[i]!;
        const slotEl = leftSlots.current.get(c.key);
        if (!slotEl || slotEl.dataset.flying) continue;
        const d = drag?.key === c.key ? drag : undefined;
        const slot = slotOf(i);
        const p = stage.leftSlot(slot, sl);
        const x = d?.mode === "sort" ? d.startBaseX + d.dx : p.x;
        const y = p.y + (d?.mode === "remove" ? d.dy : 0);
        const r = d?.mode === "sort" ? wheelArc(x - sl + width / 2, stage.arcCenter, stage.radius, stage.maxDeg).r : p.r;
        const next = `translate3d(${x.toFixed(1)}px, ${y.toFixed(1)}px, 0) rotate(${r.toFixed(2)}deg)`;
        if (trans && !d && !reduced() && c.key !== trans.deal?.newKey) {
          const old = trans.prevLeftPos.get(c.key);
          if (old) {
            const startX = old.screenX + sl;
            if (Math.abs(startX - x) > 0.5 || Math.abs(old.y - y) > 0.5 || Math.abs(old.r - r) > 0.15) {
              slotEl.style.transition = "none";
              slotEl.style.transform = `translate3d(${startX.toFixed(1)}px, ${old.y.toFixed(1)}px, 0) rotate(${old.r.toFixed(2)}deg)`;
              flipItems.push({ el: slotEl, rest: next });
              continue;
            }
          }
        }
        if (animate && !d && slotEl.style.transform && slotEl.style.transform !== next && !reduced()) {
          slotEl.style.transition = "transform 340ms cubic-bezier(0.22, 1, 0.36, 1)";
          moved = true;
        }
        slotEl.style.transform = next;
      }
      if (flipItems.length) {
        void s.offsetWidth;
        for (const item of flipItems) {
          item.el.style.transition = "transform 360ms cubic-bezier(0.22, 1, 0.36, 1)";
          item.el.style.transform = item.rest;
        }
        moved = true;
      }
      const fadeL = sl > 3;
      const fadeR = max - sl > 3;
      const mask =
        fadeL || fadeR
          ? `linear-gradient(to right, ${fadeL ? "transparent 0, #000 18px" : "#000 0"}, ${fadeR ? "#000 calc(100% - 14px), transparent 100%" : "#000 100%"})`
          : "";
      s.style.maskImage = mask;
      s.style.webkitMaskImage = mask;
      if (moved) glideTimerL.current = window.setTimeout(clearLeftGlide, 380);
    },
    [cards, drag, hasCards, stage, width, clearLeftGlide],
  );

  const syncRightWheel = useCallback(
    (animate = false, ignoreDrag = false, trans?: StageTransition) => {
      const s = rightPane.current;
      if (!s) return;
      const sl = s.scrollLeft;
      const max = Math.max(0, s.scrollWidth - s.clientWidth);
      if (animate || trans) clearRightGlide();
      let moved = false;
      const flipItems: Array<{ el: HTMLDivElement; rest: string }> = [];
      for (let j = 0; j < rightKeys.length; j++) {
        const k = rightKeys[j]!;
        const slotEl = rightSlots.current.get(k);
        if (!slotEl) continue;
        const p = stage.rightSlot(j, sl);
        const dy = !ignoreDrag && drag?.mode === "place" && drag.key === k ? drag.dy : 0;
        const rest = `translate3d(${p.x.toFixed(1)}px, ${(p.y + dy).toFixed(1)}px, 0) rotate(${p.r.toFixed(2)}deg)`;
        if (trans && !dy && !reduced()) {
          const old = trans.prevRightPos.get(k);
          if (old) {
            const rawStartX = old.screenX - stage.leftW + sl;
            const startX = Math.max(-width * 0.45, rawStartX);
            if (Math.abs(startX - p.x) > 0.5 || Math.abs(old.y - p.y) > 0.5 || Math.abs(old.r - p.r) > 0.15) {
              slotEl.style.transition = "none";
              slotEl.style.transform = `translate3d(${startX.toFixed(1)}px, ${old.y.toFixed(1)}px, 0) rotate(${old.r.toFixed(2)}deg)`;
              flipItems.push({ el: slotEl, rest });
              continue;
            }
          }
        }
        if (animate && !dy && slotEl.style.transform && slotEl.style.transform !== rest && !reduced()) {
          slotEl.style.transition = "transform 340ms cubic-bezier(0.22, 1, 0.36, 1)";
          moved = true;
        }
        slotEl.style.transform = rest;
      }
      if (flipItems.length) {
        void s.offsetWidth;
        for (const item of flipItems) {
          item.el.style.transition = "transform 360ms cubic-bezier(0.22, 1, 0.36, 1)";
          item.el.style.transform = item.rest;
        }
        moved = true;
      }
      const fadeL = sl > 3;
      const fadeR = max - sl > 3;
      const mask =
        fadeL || fadeR
          ? `linear-gradient(to right, ${fadeL ? "transparent 0, #000 16px" : "#000 0"}, ${fadeR ? "#000 calc(100% - 20px), transparent 100%" : "#000 100%"})`
          : "";
      s.style.maskImage = mask;
      s.style.webkitMaskImage = mask;
      if (moved) glideTimerR.current = window.setTimeout(clearRightGlide, 380);
    },
    [rightKeys, drag, stage, width, clearRightGlide],
  );

  // Sync arc transforms synchronously inside onScroll so 60Hz/120Hz trackpad scrolls never lag by a frame.
  const onLeftScroll = useCallback(() => {
    clearLeftGlide();
    syncLeftWheel(false);
  }, [syncLeftWheel, clearLeftGlide]);

  const onRightScroll = useCallback(() => {
    clearRightGlide();
    syncRightWheel(false);
  }, [syncRightWheel, clearRightGlide]);

  useHorizontalWheel(leftPane, hasCards, onLeftScroll);
  useHorizontalWheel(rightPane, !hidden, onRightScroll);
  useHorizontalWheel(drillRow, !hidden);

  useEffect(
    () => () => {
      clearLeftGlide();
      clearRightGlide();
      for (const id of flyTimers.current) clearTimeout(id);
      flyTimers.current = [];
    },
    [clearLeftGlide, clearRightGlide],
  );

  // Reset scroll when switching host / Harness filter or craft tab.
  const rightScope = crafting ? `craft:${craftTab}:${craft.node}:${craft.folder}` : `model:${node}:${[...hiddenHarnesses].sort().join(",")}`;
  useLayoutEffect(() => {
    if (rightPane.current?.scrollTo) rightPane.current.scrollTo(0, 0);
  }, [rightScope]);

  // Reset manual split width when all picked cards are cleared.
  useLayoutEffect(() => {
    if (!hasCards) {
      setSplitW(undefined);
    }
  }, [hasCards]);

  const rightSig = rightKeys.join("\0");
  const prevAreaRef = useRef(area);
  const prevSigRef = useRef(rightSig);

  // Synchronize left & right rainbow arcs and run smooth FLIP + parabolic arc flight on deal/remove.
  useLayoutEffect(() => {
    const trans = stageTransRef.current;
    if (trans) {
      stageTransRef.current = null;
      const lPane = leftPane.current;
      if (lPane) {
        const maxL = Math.max(0, stage.leftTrack - stage.leftW);
        lPane.scrollLeft = trans.deal ? maxL : Math.min(lPane.scrollLeft, maxL);
      }
      syncLeftWheel(false, trans);
      syncRightWheel(false, true, trans);

      // Gentle entrance for the divider when transitioning from 0 -> 1 picked card.
      if (trans.prevLeftW === 0 && stage.leftW > 0 && dividerRef.current && !reduced()) {
        const divEl = dividerRef.current;
        const rot = stage.dividerRot.toFixed(2);
        divEl.style.transition = "none";
        divEl.style.opacity = "0";
        divEl.style.transform = `translateX(-50%) rotate(${rot}deg) scaleY(0.55)`;
        void divEl.offsetWidth;
        divEl.style.transition = "opacity 260ms var(--ease-out), transform 280ms var(--ease-out)";
        divEl.style.opacity = "1";
        divEl.style.transform = `translateX(-50%) rotate(${rot}deg) scaleY(1)`;
        const dTimer = window.setTimeout(() => {
          divEl.style.transition = "";
          divEl.style.opacity = "";
          flyTimers.current = flyTimers.current.filter((x) => x !== dTimer);
        }, 300);
        flyTimers.current.push(dTimer);
      }

      if (trans.deal && !reduced()) {
        const { newKey, fromX, fromY, fromR } = trans.deal;
        // Fly an unclipped clone in a smooth parabolic arc over the divider into its new left slot.
        const newSlot = leftSlots.current.get(newKey);
        const container = arcBox.current;
        const newCardEl = newSlot?.firstElementChild as HTMLElement | null;
        const canFly = !!newSlot && !!newCardEl && !!container && !!lPane && newCardEl.getBoundingClientRect().width > 0;
        if (canFly) {
          const destIdx = cards.findIndex((c) => c.key === newKey);
          if (destIdx >= 0) {
            const dest = stage.leftSlot(destIdx, lPane.scrollLeft);
            const destX = dest.x - lPane.scrollLeft;
            const wrap = document.createElement("div");
            const clone = newCardEl.cloneNode(true) as HTMLElement;
            clone.inert = true;
            clone.setAttribute("aria-hidden", "true");
            delete clone.dataset.placedCard;
            clone.querySelector("[data-agent-pick]")?.removeAttribute("data-agent-pick");
            for (const child of clone.querySelectorAll("[id]")) child.removeAttribute("id");
            Object.assign(wrap.style, {
              position: "absolute",
              left: "0",
              bottom: `${foot}px`,
              zIndex: "45",
              pointerEvents: "none",
              willChange: "transform",
              transition: "none",
              transform: `translate3d(${fromX.toFixed(1)}px, ${fromY.toFixed(1)}px, 0) rotate(${fromR.toFixed(2)}deg)`,
            });
            Object.assign(clone.style, {
              willChange: "transform",
              transition: "transform 165ms cubic-bezier(0.22, 1, 0.36, 1)",
              transform: "translateY(0px) scale(1)",
            });
            wrap.append(clone);
            newSlot.style.opacity = "0";
            container.append(wrap);
            void wrap.offsetWidth;
            wrap.style.transition = "transform 370ms cubic-bezier(0.22, 1, 0.36, 1)";
            wrap.style.transform = `translate3d(${destX.toFixed(1)}px, ${dest.y.toFixed(1)}px, 0) rotate(${dest.r.toFixed(2)}deg)`;
            clone.style.transform = `translateY(${small ? -12 : -18}px) scale(1.032)`;
            const apexTimer = window.setTimeout(() => {
              clone.style.transition = "transform 205ms cubic-bezier(0.22, 1, 0.36, 1)";
              clone.style.transform = "translateY(0px) scale(1)";
              flyTimers.current = flyTimers.current.filter((x) => x !== apexTimer);
            }, 165);
            const endTimer = window.setTimeout(() => {
              wrap.remove();
              newSlot.style.opacity = "";
              flyTimers.current = flyTimers.current.filter((x) => x !== endTimer);
            }, 390);
            flyTimers.current.push(apexTimer, endTimer);
          }
        }
      }
      prevAreaRef.current = area;
      prevSigRef.current = rightSig;
      return;
    }

    const animate = prevAreaRef.current !== area || prevSigRef.current !== rightSig;
    prevAreaRef.current = area;
    prevSigRef.current = rightSig;
    syncLeftWheel(animate && !drag);
    syncRightWheel(animate && !drag);
  }, [area, rightSig, cards, stage, drag, foot, small, syncLeftWheel, syncRightWheel]);

  const setLeftSlotRef = (key: string, nodeEl: HTMLDivElement | null) => {
    if (nodeEl) leftSlots.current.set(key, nodeEl);
    else leftSlots.current.delete(key);
  };
  const setRightSlotRef = (key: string, nodeEl: HTMLDivElement | null) => {
    if (nodeEl) rightSlots.current.set(key, nodeEl);
    else rightSlots.current.delete(key);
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

  const captureStage = (deal?: StageTransition["deal"]): StageTransition => {
    const lScroll = leftPane.current?.scrollLeft ?? 0;
    const rScroll = rightPane.current?.scrollLeft ?? 0;
    const prevLeftPos = new Map<string, { screenX: number; y: number; r: number }>();
    for (let i = 0; i < cards.length; i++) {
      const p = stage.leftSlot(i, lScroll);
      prevLeftPos.set(cards[i]!.key, { screenX: p.x - lScroll, y: p.y, r: p.r });
    }
    const prevRightPos = new Map<string, { screenX: number; y: number; r: number }>();
    for (let j = 0; j < rightKeys.length; j++) {
      const p = stage.rightSlot(j, rScroll);
      prevRightPos.set(rightKeys[j]!, { screenX: stage.leftW + p.x - rScroll, y: p.y, r: p.r });
    }
    return { prevLeftW: stage.leftW, prevLeftPos, prevRightPos, deal };
  };

  const dismissPlaced = (card: Card) => {
    const slotNode = leftSlots.current.get(card.key);
    const cardNode = (slotNode?.firstElementChild as HTMLElement | null) ?? slotNode;
    if (cardNode && stageCanvas.current && !reduced()) fadeCard(cardNode, stageCanvas.current);
    stageTransRef.current = captureStage();
    removeCard(channel, card.key);
  };

  const place = (source: Source) => {
    const at = addingAt(channel);
    const cwd = dirs[source.key]?.place ?? (source.body.node && at?.node === source.body.node ? nodeArg(source.body.node, at.cwd) : undefined);
    const { choices: _, used: __, ...c } = source;
    const key = "placed-" + ++serial;

    const idx = display.findIndex((x) => x.key === source.key);
    if (idx >= 0) {
      const rScroll = rightPane.current?.scrollLeft ?? 0;
      const fromX = stage.leftW + (stage.rightBaseX + idx * stage.pitch - rScroll);
      const { r: fromR, y: fromY } = wheelArc(fromX + width / 2, stage.arcCenter, stage.radius, stage.maxDeg);
      stageTransRef.current = captureStage({ newKey: key, fromKey: source.key, fromX, fromY, fromR });
    } else {
      stageTransRef.current = captureStage();
    }

    placeCard(channel, { ...c, key, body: { ...source.body, ...(cwd ? { cwd } : {}) } });
    enqueueNamePreview(channel, key);
    enqueueColorPreview(channel, key);
    keysToComposer(channel);
  };

  // Drag interactions: placed cards sort horizontally or drag down to remove; source/craft cards drag up to apply.
  const down = (e: PointerEvent<HTMLElement>, key: string, origin: number) => {
    if (e.button !== 0) return;
    const sl = leftPane.current?.scrollLeft ?? 0;
    const startBaseX = origin >= 0 ? stage.leftSlot(origin, sl).x : 0;
    const d: Drag = { key, origin, x: e.clientX, y: e.clientY, dx: 0, dy: 0, startBaseX, startScroll: sl, mode: "pending", target: origin };
    held.current = d;
    if (origin >= 0) e.currentTarget.setPointerCapture?.(e.pointerId);
  };
  const dragTo = (e: PointerEvent<HTMLElement>) => {
    const d = held.current;
    if (!d) return;
    const dx = e.clientX - d.x,
      dy = e.clientY - d.y;
    if (d.mode === "pending") {
      if (Math.hypot(dx, dy) < 10) return;
      if (d.origin >= 0) {
        if (Math.abs(dx) > Math.abs(dy)) d.mode = e.pointerType === "touch" && stage.leftOverflow && selected !== d.key ? "pan" : "sort";
        else if (dy > 0) d.mode = "remove";
        else {
          held.current = undefined;
          return;
        }
      } else if (dy < 0 && Math.abs(dy) > Math.abs(dx)) {
        d.mode = "place";
        e.currentTarget.setPointerCapture?.(e.pointerId);
      } else {
        d.mode = "pan";
        return;
      }
      swiped.current = true;
    }
    if (d.mode === "pan") {
      if (d.origin >= 0 && leftPane.current) {
        leftPane.current.scrollLeft = d.startScroll - dx;
        syncLeftWheel(false);
      }
      return;
    }
    if (d.mode === "sort") {
      d.dx = dx;
      d.target = Math.max(0, Math.min(cards.length - 1, d.origin + Math.round(dx / Math.max(1, stage.pitch))));
    } else if (d.mode === "remove") {
      d.dy = Math.max(0, Math.min(96, dy));
    } else if (d.mode === "place") {
      d.dy = Math.max(-72, Math.min(0, dy));
    }
    move({ ...d });
  };
  const cancel = (snapRight = false) => {
    held.current = undefined;
    move(undefined);
    if (snapRight) syncRightWheel(true, true);
  };
  const up = (e: PointerEvent<HTMLElement>, source?: Source) => {
    dragTo(e);
    const d = held.current;
    if (d?.mode === "sort" && d.target !== d.origin) moveCard(channel, d.key, d.target);
    if (d?.mode === "remove" && d.dy > 42) {
      const target = cards[d.origin];
      if (target) dismissPlaced(target);
      else removeCard(channel, d.key);
    }
    const placedFromDrag = !!(source && d?.mode === "place" && d.dy < -28);
    if (placedFromDrag && source) place(source);
    cancel(d?.mode === "place");
  };

  const canHide = !isFar(channel) && canUseHost(me);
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

  const toggleHarness = (agent: Agent) => {
    setHiddenHarnesses((prev) => {
      const next = new Set(prev);
      if (next.has(agent)) {
        next.delete(agent);
      } else {
        next.add(agent);
        if (scopeKinds.every((k) => next.has(k))) next.clear();
      }
      return next;
    });
  };
  const onlyHarness = (agent: Agent) => {
    setHiddenHarnesses((prev) => {
      const active = scopeKinds.filter((k) => !prev.has(k));
      if (active.length === 1 && active[0] === agent) return new Set();
      return new Set(scopeKinds.filter((k) => k !== agent));
    });
  };

  // Count how many copies of each source card are currently picked on the left.
  const placedCounts = useMemo(() => {
    const m = new Map<string, number>();
    for (const c of cards) {
      const k = JSON.stringify([c.body.node ?? "", c.agent, c.body.model ?? ""]);
      m.set(k, (m.get(k) ?? 0) + 1);
    }
    return m;
  }, [cards]);

  if (hidden) return null;

  const lift = drag?.mode === "place" ? -drag.dy : 0;
  const dropPad = drag?.mode === "remove" ? drag.dy : 0;
  const dock = "calc(var(--phone-dock-bottom,0px) + var(--phone-dock-h,70px))";

  return (
    <div
      ref={el}
      data-hand-mode="compose"
      className="absolute inset-x-0 top-12 z-1 flex flex-col overflow-hidden text-ink"
      style={{ bottom: bottom ? `max(${bottom}px, ${dock})` : dock }}
    >
      <div
        ref={stageCanvas}
        onPointerDownCapture={() => {
          swiped.current = false;
        }}
        onClick={dismissBackground}
        className="relative flex min-h-0 w-full flex-1 flex-col items-center pb-6"
      >
        <div
          aria-hidden
          className="w-full shrink transition-[height] duration-300 ease-(--ease-out) motion-reduce:transition-none"
          style={{ height: stageTop }}
        />

        <div
          className={cn(
            "no-bar flex min-h-0 w-full flex-initial flex-col items-center",
            lift > 0 || dropPad > 0
              ? "overflow-visible"
              : freeH > 0
                ? "overflow-hidden"
                : "overflow-x-hidden overflow-y-auto overscroll-y-none",
          )}
        >
          {!compact && (
            <p
              className={cn(
                "m-0 shrink-0 px-4 text-center font-medium tracking-[0.01em] text-ink-4 select-none",
                small ? "mb-3 text-[19px]" : "mb-5 text-[24px]",
              )}
            >
              <b className="font-bold text-ink">I</b>nvite any harness, <b className="font-bold text-ink">r</b>un anywhere.
            </p>
          )}

          {/* Single unbroken continuous rainbow arc: Left picked pane | Arc-aligned StageDivider | Right deck pane */}
          <div
            ref={arcBox}
            data-lower-fan=""
            data-fan-mode={crafting ? craftTab : "model"}
            className="relative w-full shrink-0"
            style={{ height: stripH, width: area }}
          >
          {hasCards && (
            <>
              <div
                ref={leftPane}
                data-placed=""
                onClick={dismissBackground}
                onScroll={onLeftScroll}
                className={cn(
                  "no-bar absolute top-0 left-0 touch-pan-x overflow-x-auto overflow-y-hidden overscroll-none",
                  dropPad > 0 ? "z-30" : "z-10",
                )}
                style={{ width: stage.leftW, height: stripH + dropPad, marginBottom: -dropPad }}
              >
                <div onClick={dismissBackground} className="relative h-full" style={{ width: stage.leftTrack }}>
                  {cards.map((c, i) => {
                    const active = selected === c.key;
                    const d = drag?.key === c.key ? drag : undefined;
                    const slot = slotOf(i);
                    const template = findCard(templates, c.body.template, c.body.templateNode);
                    const pickedApp = findCard(appearances, c.body.appearance, c.body.appearanceNode);
                    const avatar = pickedApp?.avatar || template?.avatar;
                    const nick = c.body.nick || c.body.previewNick;
                    const color = handColor(c);
                    const tint = color ? colorVar(color) : cardTint(BRAND[c.agent] ?? 240);
                    const app = c.body.node ? apps?.apps.find((a) => a.id === c.body.node) : undefined;
                    return (
                      <div
                        ref={(nodeEl) => setLeftSlotRef(c.key, nodeEl)}
                        key={c.key}
                        style={{
                          position: "absolute",
                          left: 0,
                          bottom: foot + dropPad,
                          zIndex: d ? 40 : active ? 30 : slot + 10,
                          opacity: d?.mode === "remove" ? Math.max(0.18, 1 - d.dy / 88) : 1,
                        }}
                        className={WHEEL_SLOT}
                      >
                        <div
                          data-placed-card={c.key}
                          style={{ "--tint": tint, width, height: cardH } as CSSProperties}
                          className={cn(
                            "group/pc relative",
                            CARD_SURFACE,
                            padClass,
                          )}
                        >
                          {/* Top colour band (exact 50% avatar seam): deepens to solid tint when active; never tints or glows the card border (kumo, 2026-12-13, #213). */}
                          <span
                            aria-hidden
                            style={{ height: bandH }}
                            className={cn(
                              "pointer-events-none absolute inset-x-0 top-0 transition-[background-color] duration-(--dur-2) ease-(--ease-out)",
                              active
                                ? "bg-(--tint)"
                                : "bg-[color-mix(in_srgb,var(--tint)_28%,var(--paper))] group-hover/pc:bg-[color-mix(in_srgb,var(--tint)_42%,var(--paper))]",
                            )}
                          />

                          {/* Top-band action cluster: rename/reroll (hidden & unclickable until hover/active) beside the white check/× badge. */}
                          <div className={cn("absolute z-10 flex items-center", compact ? "top-1 right-1 gap-0" : "top-1.5 right-1.5 gap-0.5")}>
                            <span
                              className={cn(
                                "flex shrink-0 items-center transition-opacity duration-(--dur-1)",
                                active
                                  ? "pointer-events-auto opacity-100"
                                  : "pointer-events-none opacity-0 group-hover/pc:pointer-events-auto group-hover/pc:opacity-100",
                              )}
                            >
                              <button
                                data-tool=""
                                type="button"
                                onPointerDown={(e) => e.stopPropagation()}
                                className={cn(
                                  active ? `${tinyBase} text-[#fff]/85 hover:text-[#fff]` : `${tinyBase} text-ink-2 hover:text-ink`,
                                  "size-5",
                                )}
                                title={t("hand.rename")}
                                aria-label={t("hand.rename")}
                                onClick={(e) => {
                                  e.stopPropagation();
                                  edit(c.key);
                                }}
                              >
                                <Pencil size={small ? 11 : 11.5} />
                              </button>
                              <button
                                data-tool=""
                                type="button"
                                onPointerDown={(e) => e.stopPropagation()}
                                className={cn(
                                  active ? `${tinyBase} text-[#fff]/85 hover:text-[#fff]` : `${tinyBase} text-ink-2 hover:text-ink`,
                                  "size-5",
                                )}
                                title={t("hand.reroll")}
                                aria-label={t("hand.reroll")}
                                onClick={(e) => {
                                  e.stopPropagation();
                                  enqueueNamePreview(channel, c.key, true);
                                }}
                              >
                                <RefreshCw size={small ? 11 : 11.5} />
                              </button>
                            </span>
                            <button
                              data-tool=""
                              type="button"
                              onPointerDown={(e) => e.stopPropagation()}
                              onClick={(e) => {
                                e.stopPropagation();
                                dismissPlaced(c);
                              }}
                              aria-label={t("cards.remove")}
                              title={t("cards.remove")}
                              className={cn(
                                "g-press grid shrink-0 cursor-pointer place-items-center rounded-full focus-visible:ring-2 focus-visible:ring-ink/30 pointer-coarse:size-6",
                                small ? "size-5" : "size-5.5",
                              )}
                            >
                              <span
                                className={cn(
                                  "grid place-items-center rounded-full bg-[#fff] text-[#111] shadow-sm transition-transform duration-(--dur-1) hover:scale-105",
                                  small ? "size-4.5" : "size-5.5",
                                )}
                              >
                                <Check size={small ? 10 : 12} strokeWidth={3} className="group-hover/pc:hidden" />
                                <X size={small ? 10 : 12} strokeWidth={2.8} className="hidden group-hover/pc:block" />
                              </span>
                            </button>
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
                            className="relative flex w-full min-w-0 cursor-pointer touch-none flex-col items-start outline-none"
                          >
                            <span className="relative shrink-0">
                              {cardFace(c, faceClass, logoPx, avatar)}
                              {app && <NodeBadge node={app} size={small ? 12 : 14} />}
                            </span>

                            <div className={cn("relative flex w-full min-w-0 items-center", small ? "mt-1.5 gap-0.5" : "mt-2 gap-1")}>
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
                                  <HandColor channel={channel} card={c} cards={cards} small={small} />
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
                                      "min-w-0 flex-1 truncate rounded-md",
                                      active && "-mx-0.5 px-0.5 hover:g-picked",
                                      nick
                                        ? cn("font-semibold", small ? "text-[12.5px] leading-4.5" : "text-[14.5px] leading-5")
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

                          {/* Tight natural flow right under kind line — zero empty belly! */}
                          <div
                            onClick={() => focus(selected === c.key ? "" : c.key)}
                            className="relative mt-1 flex w-full min-w-0 shrink-0 cursor-pointer flex-col gap-0.5"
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
                      </div>
                    );
                  })}
                </div>
              </div>

              <StageDivider
                dividerRef={dividerRef}
                leftW={stage.leftW}
                minLeftW={stage.minLeftW}
                maxLeftW={stage.maxLeftW}
                rot={stage.dividerRot}
                onResize={(nextW) => setSplitW(nextW)}
                onReset={() => setSplitW(undefined)}
              />
            </>
          )}

          {/* Right candidate / craft pane continuing the EXACT same unbroken rainbow arc */}
          <div
            ref={rightPane}
            data-model-strip=""
            onScroll={onRightScroll}
            className="no-bar absolute inset-y-0 z-10 touch-pan-x overflow-x-auto overflow-y-hidden overscroll-none"
            style={{
              left: stage.leftW,
              width: stage.rightW,
              height: stripH + lift,
              paddingTop: lift,
              marginTop: -lift,
            }}
          >
            <div key={crafting ? `craft:${craftTab}` : "models"} onClick={dismissBackground} className="g-fade relative h-full" style={{ width: stage.rightTrack }}>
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
                        ref={(nodeEl) => setRightSlotRef(k, nodeEl)}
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
                            lifting && "shadow-[0_14px_30px_rgba(0,0,0,0.2),0_0_0_0.5px_var(--edge)]",
                          )}
                        >
                          <span
                            aria-hidden
                            style={{ height: bandH }}
                            className={cn(
                              "pointer-events-none absolute inset-x-0 top-0 transition-[background-color] duration-(--dur-2) ease-(--ease-out)",
                              on
                                ? "bg-(--tint)"
                                : "bg-[color-mix(in_srgb,var(--tint)_22%,var(--paper))] group-hover/mc:bg-[color-mix(in_srgb,var(--tint)_36%,var(--paper))]",
                            )}
                          />
                          <span
                            aria-hidden
                            className={cn(
                              "pointer-events-none absolute grid place-items-center rounded-full bg-[#fff] text-[#111] shadow-sm transition-[opacity,transform] duration-(--dur-2) ease-(--ease-out)",
                              small ? "top-2 right-2 size-4.5" : "top-2.5 right-2.5 size-5",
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
                              small ? "mt-1.5 text-[12.5px] leading-[1.2]" : "mt-2 text-[14.5px] leading-[1.22]",
                            )}
                          >
                            {item.name}
                          </span>

                          {details ? (
                            <small
                              dir="auto"
                              className={cn(
                                "relative mt-1 line-clamp-3 w-full text-ink-3",
                                small ? "text-[10px] leading-3.5" : "text-[11px] leading-4",
                              )}
                            >
                              {details}
                            </small>
                          ) : null}

                          {footMeta && (
                            <small className="relative mt-auto flex w-full min-w-0 items-center gap-1 pt-1 text-[10.5px] text-ink-3">
                              <Folder size={10} className="shrink-0 opacity-75" />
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
                    ref={(nodeEl) => setRightSlotRef("__roles__", nodeEl)}
                    style={{ position: "absolute", left: 0, bottom: foot, zIndex: craft.choices.length + 1 }}
                    className={WHEEL_SLOT}
                  >
                    <MoreCard phone={phone} small={small} cardW={width} cardH={cardH} channel={channel} rolesOnly />
                  </div>
                </>
              ) : (
                <>
                  {display.map((raw, i) => {
                    const patch = overrides[raw.key];
                    const c = patch ? { ...raw, body: { ...raw.body, ...patch } } : raw;
                    const set = (next: Partial<NewMember>) => override((all) => ({ ...all, [c.key]: { ...all[c.key], ...next } }));
                    const preset = c.body.preset || c.choices?.presets?.default || "";
                    const keysFor = (p: string) => startKeys(c.choices?.attached, "effort", lang, c.body.attach ?? "", p, (id) => id);
                    const { keys } = keysFor(preset);
                    const { featKey } = featKeys(keys, () => set({ attach: nextPick(keys) }));
                    const app = c.body.node ? apps?.apps.find((a) => a.id === c.body.node) : undefined;
                    const lifting = drag?.mode === "place" && drag.key === c.key && drag.dy < 0;
                    const tint = cardTint(BRAND[c.agent] ?? 220);
                    const count = placedCounts.get(c.key) ?? 0;
                    const farChannel = isFar(channel);
                    return (
                      <div
                        key={c.key}
                        ref={(nodeEl) => setRightSlotRef(c.key, nodeEl)}
                        style={{ position: "absolute", left: 0, bottom: foot, zIndex: lifting ? display.length + 10 : i + 1 }}
                        className={WHEEL_SLOT}
                      >
                        <div
                          data-model-source=""
                          {...(canHide ? press : {})}
                          onContextMenu={
                            canHide
                              ? (e) => {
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
                            "transition-[box-shadow,transform] duration-(--dur-2) ease-(--ease-out)",
                            lifting && "shadow-[0_14px_30px_rgba(0,0,0,0.2),0_0_0_0.5px_var(--edge)]",
                          )}
                        >
                          {/* Top coloured band bisecting the avatar at exact 50% */}
                          <span
                            aria-hidden
                            style={{ height: bandH }}
                            className="pointer-events-none absolute inset-x-0 top-0 bg-[color-mix(in_srgb,var(--tint)_22%,var(--paper))] transition-[background-color] duration-(--dur-2) ease-(--ease-out) group-hover/mc:bg-[color-mix(in_srgb,var(--tint)_34%,var(--paper))]"
                          />

                          <CardQuotaBars
                            agent={c.agent}
                            using={[c.body.model, c.model?.value, c.model?.resolved, c.model?.name]}
                            local={!farChannel}
                            node={c.body.node}
                            picked={false}
                            phone={small}
                          />

                          <button
                            type="button"
                            data-card-pick=""
                            aria-label={c.nodeName ? `${c.name} · ${c.nodeName}` : c.name}
                            {...gesture(c, -1, c)}
                            className="relative flex w-full min-w-0 cursor-pointer touch-pan-x flex-col items-start text-left outline-none select-none"
                          >
                            <span className="relative shrink-0">
                              {cardFace(c, faceClass, logoPx)}
                              {app && <NodeBadge node={app} size={small ? 12 : 14} />}
                            </span>
                            <span
                              title={c.name}
                              className={cn(
                                "relative line-clamp-2 w-full shrink-0 overflow-hidden font-semibold break-words text-ink",
                                small ? "mt-1.5 text-[12.5px] leading-[1.2]" : "mt-2 text-[15px] leading-[1.22]",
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
                              <span className="min-w-0 flex-1 truncate">{agentName(c.agent)}</span>
                              {count > 0 && (
                                <span
                                  data-picked-count={count}
                                  className="shrink-0 rounded-full bg-[color-mix(in_srgb,var(--tint)_16%,var(--paper))] px-1.5 text-[10px] font-semibold text-ink-2 tabular-nums"
                                >
                                  ×{count}
                                </span>
                              )}
                            </small>
                          </button>

                          {/* Tight natural flow right under kind line — zero empty belly! */}
                          <div className="relative mt-1 flex w-full min-w-0 shrink-0 flex-col gap-0.5">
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
                    ref={(nodeEl) => setRightSlotRef("__more__", nodeEl)}
                    style={{ position: "absolute", left: 0, bottom: foot, zIndex: display.length + 1 }}
                    className={WHEEL_SLOT}
                  >
                    <MoreCard phone={phone} small={small} cardW={width} cardH={cardH} channel={channel} />
                  </div>
                </>
              )}
            </div>
          </div>
        </div>
        </div>

        {/* Single bottom row (always pinned & clickable even when mobile keyboard shrinks height):
            [Bare usage.tsx Harnesses on far left] + [Machine pills] + [Desktop-only Roles icon] */}
        <nav
          aria-label={t("settings.roles")}
          className="relative z-20 mt-1 flex w-full shrink-0 items-center justify-center px-3"
          style={{ height: drillH }}
        >
          <div
            ref={drillRow}
            className="no-bar flex max-w-full items-center gap-1.5 overflow-x-auto overscroll-x-contain px-1 py-1"
          >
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
                {allKinds.length > 1 && (
                  <Harnesses
                    agents={allKinds}
                    available={(k) => scopeKindSet.has(k)}
                    on={(k) => !hiddenHarnesses.has(k)}
                    onToggle={toggleHarness}
                    onOnly={onlyHarness}
                    className="mr-0.5"
                  />
                )}
                {hosts.length > 1 &&
                  hosts.map((x) => {
                    const active = node === x.id;
                    return (
                      <button
                        type="button"
                        key={x.id || "local"}
                        data-host-chip={x.id || "local"}
                        aria-pressed={active}
                        className={active ? DRILL_ON : DRILL_CHIP}
                        onClick={() => {
                          setNode(active ? "*" : x.id);
                          setHiddenHarnesses(new Set());
                        }}
                      >
                        {x.id ? <PeerFace src={x.avatar} size={16} id={x.id} name={x.name} /> : <Server size={13} className="shrink-0 text-ink-3" />}
                        <span className="max-w-32 truncate">{x.name}</span>
                      </button>
                    );
                  })}
                {!phone && (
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
                )}
              </>
            )}
          </div>
        </nav>

        <div aria-hidden className="min-h-0 w-full flex-1" />
      </div>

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
