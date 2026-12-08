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
import { useQuery } from "../../api/query";
import { Check, Pencil, Plus } from "lucide-react";
import { useLayoutEffect, useRef, useState, useSyncExternalStore, type CSSProperties } from "react";
import { api } from "../../api/client";
import type { Agent, AgentChoices, ChannelMembers, Model, NewMember, Role, Session } from "../../api/types.gen";
import { queryClient } from "../../api/client";
import { agentsQ, useMe } from "../../data";
import { BRAND, CARD_GAP, cardTint, useHueNumbers } from "../../hues";
import { t, useLang } from "../../i18n";
import { effortName, roleModel, rolesBoardAhead, useRoles } from "../../roles";
import { openRoles } from "../../rolesopen";
import { errText, toast } from "../../toast";
import { useList } from "../../store";
import { agentName, AGENTS, cn, fine, Logo, PHONE, useMedia } from "../../ui";
import { choicesQ, draftDefault, draftEffort, HERE, knownModel, pickedEffort } from "../choices";
import { CardRunsLine, EffortBars, pickedKey, presetName } from "../meters";
import { addingAt, pressAdd } from "./adding";
import { wakeOn } from "./invite";
import { joining } from "./joining";
import { memberError } from "./key";

/** A card: what it shows, and who it brings in (a role, or a kind with its default model or, model
 *  set, with that one: its name). */
export type Card = { key: string; name: string; agent: Agent; avatar?: string; role?: Role; model?: string; body: NewMember };

// The cards picked, a channel's each; what the composer's send takes.
const picks = new Map<string, Card[]>();
const subs = new Set<() => void>();
const tell = () => subs.forEach((f) => f());
const NONE: Card[] = [];
const sub = (f: () => void) => (subs.add(f), () => void subs.delete(f));

/** The cards picked in channel ch. */
export const usePicks = (ch: string) => useSyncExternalStore(sub, () => picks.get(ch) ?? NONE);

function toggle(ch: string, c: Card) {
  const now = picks.get(ch) ?? [];
  picks.set(ch, now.some((x) => x.key === c.key) ? now.filter((x) => x.key !== c.key) : [...now, c]);
  tell();
}

// The channels whose cards were just played: the hand goes at once (not when the first agent is
// in); played in vain (refused), it comes back.
const dealt = new Set<string>();
const useDealt = (ch: string) => useSyncExternalStore(sub, () => dealt.has(ch));
const undeal = (ch: string) => void (dealt.delete(ch) && tell());

/** The cards picked in ch, taken as the composer sends: none picked after, the hand going. */
export function takePicks(ch: string): Card[] {
  const out = picks.get(ch) ?? [];
  if (out.length) {
    picks.delete(ch);
    dealt.add(ch);
    tell();
  }
  return out;
}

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
        (ms) => (queryClient.setQueryData<ChannelMembers>(["members", ch], ms), ""),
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
  sent.catch(() => undeal(ch));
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
export function handOf(roles: Role[], kinds: Agent[], asked: (k: Agent) => AgentChoices | undefined, name: (k: Agent) => string, most = MOST): Card[] {
  const recent = [...roles].sort((a, b) => (b.used ?? 0) - (a.used ?? 0));
  const out: Card[] = recent.map((r) => ({ key: `role:${r.id}`, name: r.name, agent: r.agent, avatar: r.avatar, role: r, body: { role: r.id } }));
  for (const k of kinds) out.push({ key: `kind:${k}`, name: name(k), agent: k, body: { agent: k } });
  const more = kinds.map((k) => othersOf(asked(k), new Set(roles.filter((r) => r.agent === k && r.model).map((r) => r.model!))));
  for (let i = 0; out.length < LEAST && more.some((m) => i < m.length); i++)
    kinds.forEach((k, n) => {
      const m = more[n]![i];
      if (m && out.length < LEAST) out.push({ key: `kind:${k}:${m.value}`, name: name(k), agent: k, model: m.name, body: { agent: k, model: m.value } });
    });
  return out.slice(0, most);
}

/** The cards (handOf), fewer on a phone: the kinds' choices asked for only while they may be wanted. */
function useCards(phone: boolean): Card[] {
  const roles = useRoles();
  const info = useQuery(agentsQ).data;
  // The kinds detected, the one this person started last first.
  const used = kindsUsed(useList(), useMe().data?.id);
  const kinds = AGENTS.filter((k) => (info ?? []).some((a) => a.agent === k && !a.missing)).sort((a, b) => (used.get(b) ?? 0) - (used.get(a) ?? 0));
  const few = roles.length + kinds.length < LEAST;
  // One query a kind, the kinds a fixed list: as many hooks at each draw.
  const asked = AGENTS.map((k) => useQuery({ ...choicesQ(k, HERE), enabled: few && kinds.includes(k) }).data);
  return handOf(roles, kinds, (k) => (few ? asked[AGENTS.indexOf(k)] : undefined), (k) => (info ?? []).find((a) => a.agent === k)?.name || agentName(k), phone ? MOST_PHONE : MOST);
}

/** The fan of all cards (the + card the last), cw wide each, on a strip at least w wide (kumo,
 *  2026-12-08: the phone's as the computer's): as far apart as fits, a card less its edge at most
 *  and 45% of one at least (more: a strip wider than the pane, scrolled); each turned and dropped
 *  by how far it is from the middle. track, the strip's width; rest, where it is scrolled to at
 *  rest, the fan centred; slot(i): x its left, r its turn, y its drop. Exported for its test. */
export function fanOf(all: number, w: number, cw: number) {
  const pad = 24;
  const n = Math.max(1, all - 1);
  const pitch = all > 1 ? Math.min(cw - 16, Math.max(cw * 0.45, (w - 2 * pad - cw) / n)) : 0;
  const turn = Math.min(5, 36 / n);
  const span = pitch * (all - 1) + cw;
  const track = Math.max(w, span + 2 * pad);
  const x0 = (track - span) / 2;
  const mid = (all - 1) / 2;
  const slot = (i: number) => ({ x: x0 + i * pitch, r: (i - mid) * turn, y: (i - mid) ** 2 * turn * 0.8 });
  return { track, rest: (track - w) / 2, slot };
}

/** The hand, over the composer (bottom: its height), while show; it fades as it goes. */
export function Hand({ channel, show: blank, bottom }: { channel: string; show: boolean; bottom: number }) {
  useLang();
  const phone = useMedia(PHONE);
  const cards = useCards(phone);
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
  const near = picked.length ? picked[picked.length - 1]! : pointed;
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
  const cw = phone ? 120 : 152;
  const ch = phone ? 168 : 208;
  const fan = fanOf(cards.length + 1, w, cw);
  // At first and as the width changes: the fan centred, at once.
  const strip = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const el = strip.current;
    if (el && w) el.scrollTo({ left: fan.rest, behavior: "instant" });
  }, [fan.rest, w, there]);
  /** Card i pressed on a strip that scrolls: it toward the middle, smoothly. */
  const toward = (i: number) => strip.current?.scrollTo({ left: Math.max(0, Math.min(fan.track - w, fan.slot(i).x + cw / 2 - w / 2)), behavior: "smooth" });
  if (!there) return null;
  const n = cards.length; // the + card is the n-th
  // How far the ends hang below the middle (their drop and their turned corner): room kept
  // under them.
  const low = Math.max(0, ...Array.from({ length: n + 1 }, (_, i) => fan.slot(i)).map((p) => p.y + (cw / 2) * Math.sin((Math.abs(p.r) * Math.PI) / 180)));
  const foot = (phone ? 12 : 20) + low;
  // Each in its place and its order, always (a picked one pulled up out of it: CardKey).
  const at = (i: number): CSSProperties => {
    const p = fan.slot(i);
    return { position: "absolute", left: 0, bottom: foot, zIndex: i + 1, "--x": `${p.x}px`, "--r": `${p.r}deg`, "--y": `${p.y}px` } as CSSProperties;
  };
  return (
    <div
      ref={box}
      onTransitionEnd={(e) => e.target === e.currentTarget && !show && setThere(false)}
      className={cn("pointer-events-none absolute inset-x-0 top-0 z-1 flex flex-col items-center justify-center transition-opacity duration-(--dur-3) ease-(--ease-out)", phone ? "pt-[30vh]" : "pt-[2vh]", !show && "opacity-0")}
      style={{ bottom }}
    >
      {/* Only the I and the r in the page's ink (kumo, 2026-12-07: in every language as written). */}
      <p className={cn("m-0 px-4 text-center tracking-[0.01em] text-ink-4", phone ? "mb-2 text-[calc(19px*var(--s))]" : "mb-10 text-[calc(26px*var(--s))]")}>
        <b className="font-bold text-ink">I</b>nvite any harness, <b className="font-bold text-ink">r</b>un anywhere.
      </p>
      {/* A strip that scrolls sideways where the fan does not fit (a finger's momentum, a mouse's
          wheel); a phone's fan sways slowly (motion.css g-drift). */}
      <div
        ref={strip}
        className="no-bar pointer-events-auto w-full overflow-x-auto overflow-y-hidden overscroll-x-contain"
        // On a computer the room a pulled card needs over the 60px the hand had is taken from the
        // gap under the line, the hand where it was (kumo, 2026-12-08).
        style={{ height: ch + foot + pull(phone) + 20, marginTop: phone ? 0 : 60 - (pull(phone) + 20) }}
        onWheel={(e) => fan.track > w && Math.abs(e.deltaY) > Math.abs(e.deltaX) && e.currentTarget.scrollBy({ left: e.deltaY })}
      >
        <div className={cn("relative h-full", phone && "g-drift")} style={{ width: fan.track, "--drift-amp": "6px" } as CSSProperties}>
          {cards.map((c, i) => (
            <CardKey key={c.key} c={c} hue={hues.get(c.key) ?? 250} on={picked.some((x) => x.key === c.key)} style={at(i)} phone={phone} near={() => setNear(c)} press={(as, pointer) => show && (setNear(c), toggle(channel, as), toward(i), pointer && keysToComposer(channel))} />
          ))}
          <MoreCard style={at(n)} phone={phone} channel={channel} near={near && cards.some((c) => c.key === near.key) ? near : null} hue={near ? (hues.get(near.key) ?? 250) : 250} />
        </div>
      </div>
    </div>
  );
}

/** After a pointer's press on a card (computer): the keys the composer's of channel ch if they
 *  were nowhere, so Enter sends the cards picked. */
function keysToComposer(ch: string) {
  if (!fine() || (document.activeElement && document.activeElement !== document.body)) return;
  document.querySelector<HTMLElement>(`[data-keep="composer:${CSS.escape(ch)}"]`)?.focus({ preventScroll: true });
}

/** A card's place along the fan, its turn, its drop, raised (and a picked one a little larger) as
 *  it is pointed at or picked, in one ease. */
const FANNED = "[transform:translateX(var(--x,0px))_rotate(var(--r,0deg))_translateY(calc(var(--y,0px)-var(--lift,0px)))]";
/** How far a picked card is pulled up out of the hand, along its tilt: a third of a card, a little
 *  less on a phone. */
const pull = (phone: boolean) => (phone ? 46 : 68);

/** Its moves in one ease. */
const MOVE = "transition-[transform,box-shadow,color] duration-(--dur-3) ease-(--ease-out)";


/** A role's card (or a kind's): face, name, what runs it, its persona's first line, on the paper
 *  under a band of its colour. Picked: the band deepens (its colour whole, gone over to it as an
 *  animation, no gradient once there), raised a little, ticked; the rest as it was (kumo,
 *  2026-12-07). */
function CardKey({ c, hue, on, style, phone, near, press }: { c: Card; hue: number; on: boolean; style: CSSProperties; phone: boolean; near: () => void; press: (as: Card, pointer: boolean) => void }) {
  const lang = useLang();
  const models = useQuery(choicesQ(c.agent, HERE)).data;
  // What runs it, a line each: the agent, its model, its effort; no "·" between (kumo,
  // 2026-12-07). A model not known (pi's "unknown/unknown"): none said.
  const def = draftDefault(models).def;
  const value = c.role?.model ?? c.body.model ?? "";
  const model = c.role ? roleModel(c.role, models?.models) : (c.model ?? (def && knownModel(def.value) ? def.name : ""));
  // The effort it starts at: a role's own (kumo, 2026-12-08), else as the + panel's, the level
  // last picked for its model; none, the agent's own, not said.
  const effort = draftEffort(models, value, c.role?.effort || pickedEffort(models, value));
  const entry = value ? models?.models.find((m) => m.value === value || m.resolved === value) : def;
  // A role's dsh mode and the key it starts with (UltraCode), beside its model and its effort.
  const preset = c.role?.preset ?? "";
  const mode = preset ? presetName(preset, models?.presets?.presets.find((p) => p.id === preset)) : "";
  const key = pickedKey(models?.attached, lang, c.role?.attach ?? "", preset || models?.presets?.default || "");
  const intro = c.role?.persona?.split("\n").find((l) => l.trim())?.replace(/^#+\s*/, "") ?? "";
  // Its own colour (Role.color), else its hue's. Mixed in sRGB: in OKLCH the paper's hue (0)
  // would pull the wash toward red.
  const tint = cardTint(hue, c.role?.color);
  return (
    <button
      type="button"
      aria-pressed={on}
      onPointerEnter={near}
      onFocus={near}
      // A pointer's press leaves the keys where they were (the composer: Enter sends the cards),
      // and gives them to the composer if they were nowhere; a key's (Space, Enter) picks.
      onMouseDown={(e) => fine() && e.preventDefault()}
      onClick={(e) => press(effort ? { ...c, body: { ...c.body, effort } } : c, e.detail > 0)}
      style={on ? { ...style, "--lift": `${pull(phone)}px` } as CSSProperties : style}
      className={cn(
        "relative flex shrink-0 flex-col overflow-hidden rounded-[16px] bg-paper p-3.5 text-left text-ink outline-none select-none focus-visible:ring-2 focus-visible:ring-ink/30",
        phone ? "h-42 w-30" : "h-52 w-38",
        FANNED,
        // Picked: pulled straight up out of the hand along its tilt (pull), in its place and its
        // order, its shadow a little deeper; let go, back down the same way (kumo, 2026-12-08).
        MOVE,
        on ? "shadow-[0_8px_20px_rgba(0,0,0,0.18),0_0_0_0.5px_var(--edge)]" : "shadow-[0_3px_10px_rgba(0,0,0,0.12),0_0_0_0.5px_var(--edge)] [--lift:0px] hover:[--lift:8px]",
      )}
    >
      {/* The band ends above the name: the face may cross its edge, the words never (kumo, 2026-12-08). */}
      <span aria-hidden className={cn("absolute inset-x-0 top-0 transition-[background-color] duration-(--dur-3) ease-(--ease-out)", phone ? "h-13.5" : "h-[42%]")} style={{ backgroundColor: on ? tint : `color-mix(in srgb, ${tint} 22%, var(--paper))` }} />
      <span className={cn("absolute top-3 right-3 grid size-5 place-items-center rounded-full bg-[#fff] text-[#111] transition-opacity duration-(--dur-2)", on ? "opacity-100" : "opacity-0")}>
        <Check size={12} strokeWidth={3} />
      </span>
      <span className={cn("relative mb-auto grid place-items-center overflow-hidden rounded-full bg-paper text-ink shadow-[0_0_0_0.5px_var(--edge)]", phone ? "size-12" : "size-14")}>
        {c.avatar ? <img src={c.avatar} alt="" draggable={false} className="size-full object-cover" /> : <Logo agent={c.agent} size={phone ? 26 : 30} />}
      </span>
      <span className="relative block shrink-0 truncate text-[15px] leading-5 font-semibold">{c.name}</span>
      <small className="relative mt-0.5 flex min-w-0 items-center gap-1 text-[11.5px] leading-4 text-ink-3">
        <Logo agent={c.agent} size={11} className="shrink-0" />
        <span className="truncate">{agentName(c.agent)}</span>
      </small>
      <CardRunsLine text={model && knownModel(model) ? model : ""} more={mode} className="min-h-4 text-[11.5px] leading-4 text-ink-3" />
      <CardRunsLine text={effort ? effortName(effort, entry) : ""} lead={<EffortBars level={effort} levels={entry?.efforts ?? models?.efforts} />} mark={key} className="min-h-4 text-[11.5px] leading-4 text-ink-3" />
      <small className="relative mt-1 block min-h-4 truncate text-[11px] leading-4 text-ink-4">{intro}</small>
    </button>
  );
}

/** The last card: most of it the + panel's key (as the bar's +), washed in the green of an agent
 *  at work; its foot the roles' page: 编辑角色卡, or, once a card was pointed at or pressed, that
 *  card small (its face and name in its colour), to edit (kumo, 2026-12-07). */
function MoreCard({ style, phone, channel, near, hue }: { style: CSSProperties; phone: boolean; channel: string; near: Card | null; hue: number }) {
  return (
    <div style={style} className={cn("relative flex shrink-0 flex-col overflow-hidden rounded-[16px] bg-paper text-ink-3 shadow-[0_3px_10px_rgba(0,0,0,0.12),0_0_0_0.5px_var(--edge)]", phone ? "h-42 w-30" : "h-52 w-38", FANNED, MOVE)}>
      <button type="button" aria-label={t("hand.add")} onClick={() => pressAdd(channel)} className="g-press grid flex-1 place-items-center bg-[color-mix(in_srgb,var(--run)_16%,var(--paper))] text-[color-mix(in_srgb,var(--run)_80%,var(--ink))] outline-none transition-[background-color] duration-(--dur-2) hover:bg-[color-mix(in_srgb,var(--run)_26%,var(--paper))]">
        <Plus size={phone ? 44 : 56} strokeWidth={1.2} />
      </button>
      <button type="button" aria-label={t("hand.edit")} onPointerEnter={rolesBoardAhead} onPointerDown={rolesBoardAhead} onFocus={rolesBoardAhead} onClick={() => openRoles(near?.role?.id)} className="g-press relative h-11 shrink-0 border-t border-edge text-[12px] whitespace-nowrap outline-none hover:text-ink">
        <span className={cn("absolute inset-0 grid place-items-center transition-opacity duration-(--dur-2)", near ? "opacity-0" : "opacity-100")}>{t("hand.edit")}</span>
        <span className={cn("absolute inset-1.5 flex items-center gap-1.5 overflow-hidden rounded-[9px] px-1.5 text-ink transition-[opacity,background-color] duration-(--dur-2)", near ? "opacity-100" : "opacity-0")} style={{ backgroundColor: `color-mix(in srgb, ${cardTint(hue, near?.role?.color)} 22%, var(--paper))` }}>
          {near && (
            <>
              <span className="grid size-5 shrink-0 place-items-center overflow-hidden rounded-full bg-paper shadow-[0_0_0_0.5px_var(--edge)]">
                {near.avatar ? <img src={near.avatar} alt="" draggable={false} className="size-full object-cover" /> : <Logo agent={near.agent} size={11} />}
              </span>
              <span className="min-w-0 flex-1 truncate text-left text-[11.5px] font-semibold">{near.name}</span>
              <Pencil size={11} className="shrink-0 text-ink-3" />
            </>
          )}
        </span>
      </button>
    </div>
  );
}
