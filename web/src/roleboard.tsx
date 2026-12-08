// The roles' page (kumo, 2026-12-08: "单独做一个精妙合适的大页面处理角色卡"; docs/前端设计规范.md
// "角色页"): the role cards out of the settings, in a large window of their own (file-window.tsx),
// opened from the ⋯ menus' 角色 (under 用量), the empty channel's + card's foot
// (chat/channel/hand.tsx: at the card last pointed at) and openSettings("roles"). The cards as the
// hand draws them (face, a band of its colour, name, agent, model, effort, persona's first line),
// on a strip that scrolls sideways, never down (kumo, 2026-12-08): two rows, the kinds of agent
// taking them in turn (the first on top, the second under it, the third on top after the first,
// …), each kind a run of its cards in a line, its name over its start and a + card at its end
// making a new one of it (board). A card pressed: the page slides to it whole, the card large at the left (on a phone a
// small face beside its name over the rows), what it is at the right: its name typed in place, its model, its thinking effort, dsh's mode and the
// key it starts with (UltraCode), each the start picker's own part (chat/channel/pick.tsx useDraft;
// kumo, 2026-12-08: a role is a quick preset for starting an agent), its card's colour (a
// few soft ones, or its face's), its face (a picture or none), what it remembers, when this person
// last used it, its 设定 written whole with the hosts' to take; 删除角色 at the foot, pressed twice.
// Each saved as it is changed (PATCH /v1/internal/roles/{id}). A new one: the same, its name
// filled in ("Claude", "Claude-2"), the agent's default model ticked. Back: the key at the top
// left, Esc, the phone's band over the window. All it draws is asked for ahead (roles.tsx
// rolesBoardAhead).
import { Menu } from "@base-ui/react/menu";
import { useQueryClient } from "@tanstack/react-query";
import { ChevronDown, ChevronLeft, Plus } from "lucide-react";
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { api, ApiError } from "./api/client";
import { useQuery } from "./api/query";
import { PersonaMax, type Agent, type HostPersona, type Role, type RolePatch } from "./api/types.gen";
import { MainKey } from "./card";
import { PresetList, useDraft, type Draft } from "./chat/channel/pick";
import { validNick } from "./chat/channel/lib";
import { choicesQ, draftDefault, draftEffort, HERE, knownModel, pickedEffort } from "./chat/choices";
import { CardRunsLine, EffortBars, EffortFoot, ModelList, pickedKey, presetName } from "./chat/meters";
import { Choose } from "./choose";
import { agentsQ } from "./data";
import { asDataURL, FacePick } from "./facepick";
import { useWindowBack } from "./file-window";
import { BRAND, CARD_COLOURS, CARD_GAP, cardTint, useHueNumbers } from "./hues";
import { t, useLang } from "./i18n";
import { HostPersonas, PersonaEditor } from "./persona";
import { Crop } from "./profile";
import { effortName, useRoles } from "./roles";
import { showRole, useRoleShown } from "./rolesopen";
import { SureFoot, Unfold } from "./rows";
import { errText, toast } from "./toast";
import { agentName, AGENTS, ago, cn, fine, Logo, MenuPortal, PHONE, useMedia, useMinute } from "./ui";

const POPUP = "g-unfold glass thick float rounded-lg p-1.5 text-ink outline-none";
/** Where the strip was scrolled to as a card was opened: there again when it is come back to. */
let stripLeft = 0;

/** What a refused change says: a name taken or not one, else the server's words. */
const refused = (e: unknown) => (e instanceof ApiError && e.status === 409 ? t("channel.nickTaken") : e instanceof ApiError && e.status === 400 && /^name:/.test(e.message) ? t("channel.nickBad") : errText(e));

/** The page: the cards, or one of them whole (rolesopen.ts showRole), sliding from one to the other. */
export function RoleBoard() {
  useLang();
  useState(() => (stripLeft = 0));
  const at = useRoleShown();
  const roles = useRoles();
  const infos = useQuery(agentsQ).data ?? [];
  const role = roles.find((r) => r.id === at);
  const fresh = at.startsWith("new:") ? (at.slice(4) as Agent) : null;
  // A role gone meanwhile (deleted here or elsewhere): the cards.
  const view = role ? role.id : fresh ? at : "";
  // Back to the cards: from the right as it came; to a card: in from the right.
  // None as it opens: the window unfolding is its coming.
  const [was, setWas] = useState(view);
  const [dir, setDir] = useState<"" | "fwd" | "back">("");
  if (view !== was) {
    setDir(view === "" ? "back" : "fwd");
    setWas(view);
  }
  useWindowBack(view ? () => showRole("") : undefined);
  // The kinds: those this Iridium has, and any a role is of; in the agents' order.
  const kinds = AGENTS.filter((k) => infos.some((a) => a.agent === k && !a.missing) || roles.some((r) => r.agent === k));
  // Each its face's colour, a mark's its agent's, only nudged apart from one alike (the hand's).
  const hues = useHueNumbers(
    roles.map((r): [string, string | undefined, number | undefined] => [`role:${r.id}`, r.avatar, BRAND[r.agent]]),
    CARD_GAP,
  );
  const hueOf = (key: string) => hues.get(key) ?? 250;
  const kindName = (k: Agent) => infos.find((a) => a.agent === k)?.name || agentName(k);
  return (
    <div key={view} data-dir={dir === "back" ? "back" : undefined} className={cn("flex min-h-0 flex-1 flex-col", dir && "g-slide")}>
      {role ? (
        <Editor role={role} hue={hueOf(`role:${role.id}`)} />
      ) : fresh ? (
        <Maker first={fresh} roles={roles} kinds={kinds.filter((k) => infos.some((a) => a.agent === k && !a.missing))} kindName={kindName} />
      ) : (
        <Cards roles={roles} kinds={kinds} hueOf={hueOf} kindName={kindName} />
      )}
    </div>
  );
}

/** A card's size and the strip's measures (px): a computer's as the hand's cards, a phone's
 *  smaller, both rows within the window (kumo, 2026-12-08). over: how much of a card the next of
 *  its kind lies on (a loose hand, kumo, 2026-12-08: about a fifth; a phone's less, so a model's
 *  name as "deepseek-flash" is whole beside it); label: a kind's name over its
 *  run; apart: between two runs in a row; between: between the rows. */
const DESK = { w: 152, h: 208, over: 34, apart: 48, label: 34, between: 22, pad: 40 };
const PHONE_SIZE = { w: 112, h: 154, over: 14, apart: 28, label: 30, between: 16, pad: 20 };
type Measures = typeof DESK;

/** Where everything on the strip lies (counts: each kind's cards, its + card the last): the kinds
 *  take the two rows in turn, kind 0 on top, 1 under it, 2 on top after 0's run, 3 under after 1's
 *  (kumo, 2026-12-08: "上下两排" are kinds, each a line of its cards); a run its cards each a
 *  little over the one before (over).
 *  run(g): kind g's row, its left and width; card(g, i): its card i's place from the strip's top
 *  left. width, height: the strip's. Exported for its test. */
export function board(counts: number[], m: Measures) {
  const ends = [m.pad, m.pad];
  const runs = counts.map((n, g) => {
    const row = g % 2;
    const x = ends[row]!;
    const w = n * (m.w - m.over) + m.over;
    ends[row] = x + w + m.apart;
    return { row, x, w, y: row * (m.label + m.h + m.between) };
  });
  const width = Math.max(...ends.map((e) => e - m.apart + m.pad), 2 * m.pad);
  const height = 2 * (m.label + m.h) + m.between;
  const card = (g: number, i: number) => ({ x: runs[g]!.x + i * (m.w - m.over), y: runs[g]!.y + m.label });
  return { width, height, run: (g: number) => runs[g]!, card };
}

/** The strip of the cards (board), scrolled sideways (a wheel turned down too). */
function Cards({ roles, kinds, hueOf, kindName }: { roles: Role[]; kinds: Agent[]; hueOf: (key: string) => number; kindName: (k: Agent) => string }) {
  const phone = useMedia(PHONE);
  const m = phone ? PHONE_SIZE : DESK;
  const box = useRef<HTMLDivElement>(null);
  const mine = (k: Agent) => roles.filter((r) => r.agent === k);
  const lay = board(
    kinds.map((k) => mine(k).length + 1),
    m,
  );
  // Where it was as it is come back to (its own strip).
  useLayoutEffect(() => {
    if (box.current) box.current.scrollLeft = stripLeft;
  }, []);
  // A card come or gone: the rest glide to their places. Each lies over the one before it (the
  // later in the page above), none brought up over another as it is pointed at.
  const glide = "absolute top-0 left-0 transition-transform duration-(--dur-4) ease-(--ease-spring)";
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <h2 className={cn("m-0 flex shrink-0 items-baseline gap-3 leading-8 font-semibold tracking-[0.01em]", phone ? "px-5 pt-5 text-[22px]" : "px-10 pt-9 text-[24px]")}>
        {t("role.title")}
        <span className="text-[15px] font-normal text-ink-3 tabular-nums">{roles.length || ""}</span>
      </h2>
      {kinds.length === 0 && <p className={cn("m-0 text-[15px] text-ink-3", phone ? "px-5 pt-4" : "px-10 pt-6")}>{t("manage.none")}</p>}
      <div
        ref={box}
        onScroll={(e) => void (stripLeft = e.currentTarget.scrollLeft)}
        onWheel={(e) => Math.abs(e.deltaY) > Math.abs(e.deltaX) && (e.currentTarget.scrollLeft += e.deltaY)}
        className={cn("no-bar flex min-h-0 flex-1 overflow-x-auto overflow-y-hidden overscroll-x-contain", phone ? "items-start pt-6" : "items-center")}
      >
        <div className="relative shrink-0" style={{ width: lay.width, height: lay.height }}>
          {kinds.map((k, g) => {
            const cards = mine(k);
            const run = lay.run(g);
            return (
              <section key={k} aria-label={kindName(k)} className="contents">
                <h3 className={cn(glide, "m-0 flex h-7 items-center gap-2 text-[15px] font-medium")} style={{ width: Math.max(run.w, m.w), transform: `translate(${run.x}px,${run.y}px)` }}>
                  <Logo agent={k} size={16} className="shrink-0" />
                  <span className="min-w-0 truncate">{kindName(k)}</span>
                  <span className="font-normal text-ink-3 tabular-nums">{cards.length || ""}</span>
                </h3>
                {[...cards, null].map((r, i) => {
                  const c = lay.card(g, i);
                  return (
                    <div key={r?.id ?? "new"} className={glide} style={{ width: m.w, height: m.h, transform: `translate(${c.x}px,${c.y}px)` }}>
                      {r ? <RoleCardKey role={r} hue={hueOf(`role:${r.id}`)} small={phone} under={m.over} /> : <NewCard agent={k} small={phone} />}
                    </div>
                  );
                })}
              </section>
            );
          })}
        </div>
      </div>
    </div>
  );
}

/** What a card says of what runs it: its model by its kind's name (none set: the agent's
 *  default; none where not known), dsh's mode beside it where one is set; the effort a start of
 *  it is at (its own, else the level last picked for that model; none, the agent's own, not
 *  said), the key it starts with beside it (UltraCode), as the hand's cards say it. */
function useRuns({ agent, model = "", effort = "", preset = "", attach = "" }: { agent: Agent; model?: string; effort?: string; preset?: string; attach?: string }) {
  const lang = useLang();
  const asked = useQuery(choicesQ(agent, HERE)).data;
  const entry = model ? asked?.models.find((m) => m.value === model || m.resolved === model) : draftDefault(asked).def;
  const name = entry ? (knownModel(entry.value) ? entry.name : "") : knownModel(model) ? model : "";
  const level = draftEffort(asked, model, effort || pickedEffort(asked, model));
  const mode = preset ? presetName(preset, asked?.presets?.presets.find((p) => p.id === preset)) : "";
  const key = pickedKey(asked?.attached, lang, attach, preset || asked?.presets?.default || "");
  return { model: name, mode, effort: level ? effortName(level, entry) : "", level, levels: entry?.efforts ?? asked?.efforts, key };
}

/** A persona's first line, as a card shows it (a heading's # gone). */
const introOf = (persona?: string) => persona?.split("\n").find((l) => l.trim())?.replace(/^#+\s*/, "") ?? "";

/** A role's card as the empty channel's hand draws it (chat/channel/hand.tsx CardKey): a band of
 *  its colour over the paper, the face crossing its edge, the name, the agent, its model (dsh's
 *  mode after it), its effort (the mark of the key it starts with after it), its persona's first line, a line each, kept as tall when empty. big: the editor's, larger;
 *  face: its face a key (pressed, a picture chosen for it). */
function RoleCard({ name, faint, agent, avatar, tint, runs, intro, big, little, face }: { name: string; faint?: boolean; agent: Agent; avatar?: string; tint: string; runs: ReturnType<typeof useRuns>; intro: string; big?: boolean; little?: boolean; face?: { label: string; run: () => void } }) {
  const disc = cn("relative mb-auto grid shrink-0 place-items-center overflow-hidden rounded-full bg-paper text-ink shadow-[0_0_0_0.5px_var(--edge)]", big ? "size-20" : little ? "size-10" : "size-14");
  const pic = avatar ? <img src={avatar} alt="" draggable={false} className="size-full object-cover" /> : <Logo agent={agent} size={big ? 42 : little ? 22 : 30} />;
  const small = big ? "text-[13px] leading-5" : little ? "text-[11px] leading-4" : "text-[11.5px] leading-4";
  return (
    <>
      <span aria-hidden className={cn("absolute inset-x-0 top-0 transition-[background-color] duration-(--dur-3) ease-(--ease-out)", little ? "h-11" : "h-[42%]")} style={{ backgroundColor: `color-mix(in srgb, ${tint} 22%, var(--paper))` }} />
      {face ? (
        <button type="button" aria-label={face.label} title={face.label} onClick={face.run} className={cn(disc, "g-press cursor-pointer outline-none hover:shadow-[0_0_0_0.5px_var(--edge),0_4px_14px_rgba(0,0,0,0.14)] focus-visible:ring-2 focus-visible:ring-ink/30")}>
          {pic}
        </button>
      ) : (
        <span className={disc}>{pic}</span>
      )}
      <span className={cn("relative block shrink-0 truncate font-semibold", big ? "text-[20px] leading-7" : little ? "text-[13.5px] leading-5" : "text-[15px] leading-5", faint && "text-ink-4")}>{name}</span>
      <small className={cn("relative mt-0.5 flex min-w-0 items-center gap-1 text-ink-3", small)}>
        <Logo agent={agent} size={big ? 13 : 11} className="shrink-0" />
        <span className="truncate">{agentName(agent)}</span>
      </small>
      <CardRunsLine text={runs.model} more={runs.mode} className={cn("text-ink-3", small, big ? "min-h-5" : "min-h-4")} />
      <CardRunsLine text={runs.effort} lead={<EffortBars level={runs.level} levels={runs.levels} />} mark={runs.key} className={cn("text-ink-3", small, big ? "min-h-5" : "min-h-4")} />
      <small className={cn("relative mt-1 block truncate text-ink-4", big ? "min-h-5 text-[12.5px] leading-5" : little ? "min-h-4 text-[10.5px] leading-4" : "min-h-4 text-[11px] leading-4")}>{intro}</small>
    </>
  );
}

/** A card's paper: the hand's, its shadow. */
const SHEET = "relative flex aspect-[152/208] min-w-0 flex-col overflow-hidden rounded-[16px] bg-paper text-left text-ink";
const PAPER = `${SHEET} shadow-[0_3px_10px_rgba(0,0,0,0.12),0_0_0_0.5px_var(--edge)]`;
/** A card on the strip: a soft shade off its left edge onto the card it lies on; raised a little
 *  as it is pointed at or focused, in place (transform only, still under the card after it). */
const LIFT = `${SHEET} outline-none select-none transition-[transform,box-shadow] duration-(--dur-2) ease-(--ease-out) shadow-[-5px_0_12px_-4px_rgba(0,0,0,0.14),0_3px_10px_rgba(0,0,0,0.1),0_0_0_0.5px_var(--edge)] hover:-translate-y-1 hover:shadow-[-6px_0_14px_-4px_rgba(0,0,0,0.16),0_10px_24px_rgba(0,0,0,0.16),0_0_0_0.5px_var(--edge)] focus-visible:-translate-y-1 focus-visible:ring-2 focus-visible:ring-ink/30`;

/** A role's card on the strip, filling its place: pressed, the role whole (press: what else it
 *  does, the settings' 角色). small: a phone's. under: the strip at its right the next card lies
 *  on, its words kept out of it. more: its key's other handlers (its page's data asked for). */
function RoleCardKey({ role, hue, small, under, press, more }: { role: Role; hue: number; small?: boolean; under: number; press?: () => void; more?: Ahead }) {
  const runs = useRuns(role);
  return (
    <button type="button" onClick={press ?? (() => showRole(role.id))} {...more} className={cn(LIFT, "size-full", small ? "p-3" : "p-3.5")} style={{ paddingRight: under + (small ? 0 : 8) }}>
      <RoleCard name={role.name} agent={role.agent} avatar={role.avatar} tint={cardTint(hue, role.color)} runs={runs} intro={introOf(role.persona)} little={small} />
    </button>
  );
}

/** The + card of a kind, at the end of its run: most of it a large +, washed in the green of an
 *  agent at work, as the hand's last card; its foot 新建角色. */
function NewCard({ agent, small }: { agent: Agent; small?: boolean }) {
  return (
    <button type="button" onClick={() => showRole(`new:${agent}`)} className={cn(LIFT, "size-full text-ink-3")}>
      <span className="grid flex-1 place-items-center bg-[color-mix(in_srgb,var(--run)_12%,var(--paper))] text-[color-mix(in_srgb,var(--run)_80%,var(--ink))]">
        <Plus size={small ? 36 : 48} strokeWidth={1.2} />
      </span>
      <span className={cn("grid shrink-0 place-items-center border-t border-edge", small ? "h-9 text-[12px]" : "h-11 text-[13px]")}>{t("role.new")}</span>
    </button>
  );
}

/** The page of one role, or of one being made. A computer's: back at the top left, the large card
 *  at the left, what it is at its right, the name its first line. A phone's (kumo, 2026-12-08: the
 *  large card took half the screen, the name twice): head (a small face and the name as a title)
 *  over one column of the lines; the phone's band over the window is back. */
function Page({ card, head, children }: { card: ReactNode; head: ReactNode; children: ReactNode }) {
  const phone = useMedia(PHONE);
  if (phone)
    return (
      <div className="no-bar min-h-0 flex-1 overflow-x-hidden overflow-y-auto">
        <div className="flex flex-col px-5 pt-5 pb-8">
          {head}
          {children}
        </div>
      </div>
    );
  return (
    <div className="no-bar min-h-0 flex-1 overflow-x-hidden overflow-y-auto">
      <div className="sticky top-0 z-2 flex h-12 items-center px-4">
        <button type="button" onClick={() => showRole("")} className="g-press flex h-8 items-center gap-0.5 rounded-md pr-2.5 pl-1 text-[14px] text-ink-3 hover:g-picked hover:text-ink">
          <ChevronLeft size={17} />
          {t("role.title")}
        </button>
      </div>
      <div className="mx-auto flex max-w-[960px] items-start gap-12 px-12 pt-2 pb-10">
        <div className="sticky top-14 w-60 shrink-0">{card}</div>
        <div className="flex min-w-0 flex-1 flex-col">{children}</div>
      </div>
    </div>
  );
}

/** A phone's head of the page: the face on a square of the card's colour (face: a key that
 *  changes it), and beside it the name (a title, typed in place) over its agent. */
function Head({ tint, agent, avatar, face, children }: { tint: string; agent: Agent; avatar?: string; face?: { label: string; run: () => void }; children: ReactNode }) {
  const disc = "grid size-13 place-items-center overflow-hidden rounded-full bg-paper shadow-[0_0_0_0.5px_var(--edge)]";
  const pic = avatar ? <img src={avatar} alt="" draggable={false} className="size-full object-cover" /> : <Logo agent={agent} size={26} />;
  return (
    <div className="flex items-center gap-4 pb-3">
      <span className="grid size-18 shrink-0 place-items-center rounded-[18px] transition-[background-color] duration-(--dur-3)" style={{ backgroundColor: `color-mix(in srgb, ${tint} 22%, var(--paper))` }}>
        {face ? (
          <button type="button" aria-label={face.label} onClick={face.run} className={cn(disc, "g-press outline-none focus-visible:ring-2 focus-visible:ring-ink/30")}>
            {pic}
          </button>
        ) : (
          <span className={disc}>{pic}</span>
        )}
      </span>
      <div className="flex min-w-0 flex-1 flex-col">{children}</div>
    </div>
  );
}

/** A line of the page: its name at the left, its value or control at the right; one height. */
function Line({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex min-h-12 min-w-0 items-center gap-4">
      <span className="shrink-0 text-[15px]">{label}</span>
      <span className="flex min-w-0 flex-1 items-center justify-end gap-2 text-[15px] text-ink-2">{children}</span>
    </div>
  );
}

/** The name typed in place, no box (a line under it while it is typed in): saved as it is left or
 *  Enter is pressed, if changed; Esc puts back what it was. One refused goes back too. title: a
 *  phone's head's, large; else a line's value, at its right. */
function NameIn({ value, save, enter, autoFocus, placeholder, onChange, title }: { value: string; save?: (v: string) => Promise<boolean>; enter?: () => void; autoFocus?: boolean; placeholder?: string; onChange?: (v: string) => void; title?: boolean }) {
  const [v, setV] = useState(value);
  const [was, setWas] = useState(value);
  if (value !== was) {
    setWas(value);
    setV(value);
  }
  const bad = v.trim() !== "" && !validNick(v.trim());
  const commit = () => {
    const next = v.trim();
    if (!save) return;
    if (!next || next === value || bad) return setV(value);
    void save(next).then((ok) => ok || setV(value));
  };
  return (
    <input
      aria-label={t("profile.name")}
      value={v}
      maxLength={32}
      autoFocus={autoFocus}
      placeholder={placeholder}
      onChange={(e) => (setV(e.target.value), onChange?.(e.target.value))}
      onBlur={commit}
      onKeyDown={(e) => {
        if (e.nativeEvent.isComposing || e.keyCode === 229) return;
        if (e.key === "Enter") (enter ? enter() : e.currentTarget.blur());
        if (e.key === "Escape" && save && v !== value) (e.preventDefault(), e.stopPropagation(), setV(value), e.currentTarget.blur());
      }}
      className={cn(
        "no-ring w-full min-w-0 rounded-none bg-transparent outline-none placeholder:text-ink-4 focus:shadow-[inset_0_-1.5px_0_var(--edge)]",
        title ? "h-9 text-[22px] font-semibold tracking-[0.005em]" : "h-9 text-right text-[15px] text-ink-2 focus:text-ink",
        bad && "text-err",
      )}
    />
  );
}

/** The heading of a part of the page that is no line (设定): a line's height, its name alone. */
function Part({ children }: { children: ReactNode }) {
  return <div className="flex min-h-12 items-center gap-2 text-[15px]">{children}</div>;
}

/** What a role starts with, the start picker's parts (chat/channel/pick.tsx useDraft, as the +
 *  panel's and 邀请's menu has them) a line each: its model in a menu of its kind's models (none
 *  set: the agent's default ticked); under it the effort slider, the key it starts with at its
 *  right (UltraCode), where the model has levels or the agent a key; dsh's modes, where it has
 *  more than one. Each folds away (slides) where the agent or the model has none; their words as
 *  the page's rows'. set: as useDraft's. loose: effort is the level a start would run at, none set
 *  (EffortSlider's). */
function Picks({ agent, model, effort, loose, preset, attach, set }: { agent: Agent; model: string; effort: string; loose: boolean; preset: string; attach: string; set: (p: Draft) => void | Promise<boolean> }) {
  const d = useDraft({ agent, at: HERE, model, effort, preset, attach, set });
  return (
    <>
      <ModelPick d={d} />
      <Unfold open={d.v.levels.length > 1 || !!d.feat}>
        <div className="-mx-2.5">
          <EffortFoot page loose={loose} levels={d.v.levels} level={d.v.level} setEffort={d.setEffort} featKey={d.featKey} featTag={d.featTag} name={d.name} />
        </div>
      </Unfold>
      <Unfold open={d.presets.length > 1}>
        <PresetList page presets={d.presets} now={d.now} set={d.setPreset} className="-mx-2.5" />
      </Unfold>
    </>
  );
}

/** The model a role runs, in a menu of its kind's models (ModelList, the models alone). */
function ModelPick({ d }: { d: ReturnType<typeof useDraft> }) {
  // The menu opens to the side with more room.
  const key = useRef<HTMLButtonElement>(null);
  const [up, setUp] = useState(false);
  if (!d.v.models.length) return null;
  return (
    <Line label={t("composer.model")}>
      <Menu.Root
        onOpenChange={(o) => {
          const r = key.current?.getBoundingClientRect();
          if (o && r) setUp(r.top + r.height / 2 > window.innerHeight / 2);
        }}
      >
        <Menu.Trigger ref={key} aria-label={t("composer.model")} className="g-press -mr-1.5 flex h-9 min-w-0 cursor-default items-center gap-1 rounded-md px-2.5 text-[15px] text-ink-2 outline-none hover:g-picked data-popup-open:g-picked">
          <span className="min-w-0 truncate">{d.v.name || d.v.def?.name}</span>
          <ChevronDown size={15} className="shrink-0 text-ink-4" />
        </Menu.Trigger>
        <MenuPortal>
          <Menu.Positioner side={up ? "top" : "bottom"} align="end" sideOffset={6} collisionPadding={8} className="z-50">
            <Menu.Popup finalFocus={false} className={cn(POPUP, "flex max-h-[min(calc(560px*var(--s)),var(--available-height))] w-[min(calc(280px*var(--s)),calc(100vw-16px))] flex-col")}>
              <ModelList models={d.models} value={d.v.value} pickModel={d.pickModel} levels={[]} level="" setEffort={async () => false} />
            </Menu.Popup>
          </Menu.Positioner>
        </MenuPortal>
      </Menu.Root>
    </Line>
  );
}

/** A card's colour (kumo, 2026-12-08), one row of small swatches: the first 跟随头像 (none: its
 *  face's, auto, a dot of it with the paper in its middle), then a few soft ones (CARD_COLOURS);
 *  the one set ringed. */
function ColourPick({ value, auto, set }: { value: string; auto: string; set: (color: string) => void }) {
  const own = value.toLowerCase();
  const swatch = (on: boolean, label: string, bg: string, press: () => void, mid?: boolean) => (
    <button key={label} type="button" aria-label={label} title={label} aria-pressed={on} onClick={press} className="g-press grid size-[30px] shrink-0 place-items-center rounded-full outline-none focus-visible:ring-2 focus-visible:ring-ink/30">
      <span className={cn("grid size-5 place-items-center rounded-full transition-[box-shadow,background-color] duration-(--dur-2)", on ? "shadow-[0_0_0_2px_var(--paper),0_0_0_3.5px_var(--ink-3)]" : "shadow-[inset_0_0_0_0.5px_var(--edge)]")} style={{ background: bg }}>
        {mid && <span className="size-2 rounded-full bg-paper" />}
      </span>
    </button>
  );
  return (
    <Line label={t("role.colour")}>
      <span className="-mr-1 flex items-center">
        {swatch(!own, t("role.colourAuto"), auto, () => set(""), true)}
        {CARD_COLOURS.map((c) => swatch(own === c, c, c, () => set(c)))}
      </span>
    </Line>
  );
}

/** One role whole: each change saved as it is made. */
function Editor({ role, hue }: { role: Role; hue: number }) {
  const qc = useQueryClient();
  const phone = useMedia(PHONE);
  const now = useMinute();
  const runs = useRuns(role);
  // A picture chosen for the face, cropped round under its line as 编辑资料's is.
  const [picture, setPicture] = useState<string | null>(null);
  const file = useRef<HTMLInputElement>(null);
  const patch = async (p: RolePatch) => {
    try {
      const got = await api.patchRole(role.id, p);
      // Shown at once; the list is asked again as the change is carried (roles.tsx useRoles).
      qc.setQueriesData<Role[]>({ queryKey: ["roles"] }, (old) => old?.map((r) => (r.id === got.id ? got : r)));
      return true;
    } catch (e) {
      toast(t("err.action"), { error: true, description: refused(e) });
      return false;
    }
  };
  const remove = async () => {
    try {
      await api.deleteRole(role.id);
      showRole("");
      qc.setQueriesData<Role[]>({ queryKey: ["roles"] }, (old) => old?.filter((r) => r.id !== role.id));
    } catch (e) {
      toast(t("err.action"), { error: true, description: errText(e) });
    }
  };
  const asked = useQuery(choicesQ(role.agent, HERE)).data;
  // Another model: its effort let go of where that model has no such level.
  const pick = ({ model, ...p }: Draft) => patch(model === undefined ? p : { ...p, model, ...(role.effort && !draftEffort(asked, model, role.effort) ? { effort: "" } : {}) });
  const drop = () => setPicture((old) => (old && URL.revokeObjectURL(old), null));
  const upload = (f: File) => setPicture((old) => (old && URL.revokeObjectURL(old), URL.createObjectURL(f)));
  const face = { label: t("profile.upload"), run: () => file.current?.click() };
  const tint = cardTint(hue, role.color);
  return (
    <Page
      card={
        <div className={cn(PAPER, "p-4")}>
          <RoleCard big name={role.name} agent={role.agent} avatar={role.avatar} tint={tint} runs={runs} intro={introOf(role.persona)} face={face} />
        </div>
      }
      head={
        <Head tint={tint} agent={role.agent} avatar={role.avatar} face={face}>
          <NameIn title key={role.id} value={role.name} save={(name) => patch({ name })} />
          <span className="flex items-center gap-1.5 text-[13.5px] text-ink-3">
            <Logo agent={role.agent} size={13} className="shrink-0" />
            {agentName(role.agent)}
          </span>
        </Head>
      }
    >
      <input
        ref={file}
        type="file"
        accept="image/png,image/jpeg,image/webp"
        hidden
        onChange={(e) => {
          const f = e.target.files?.[0];
          e.target.value = "";
          if (f) upload(f);
        }}
      />
      {!phone && (
        <Line label={t("profile.name")}>
          <NameIn key={role.id} value={role.name} save={(name) => patch({ name })} />
        </Line>
      )}
      {/* Its effort as a start of it runs at (useRuns): its own, else the level last picked for its model. */}
      <Picks agent={role.agent} model={role.model ?? ""} effort={role.effort || pickedEffort(asked, role.model ?? "")} loose={!role.effort} preset={role.preset ?? ""} attach={role.attach ?? ""} set={pick} />
      <ColourPick value={role.color ?? ""} auto={cardTint(hue)} set={(color) => void patch({ color })} />
      <FacePick big label={t("profile.avatar")} preview={<span className="grid size-7 place-items-center overflow-hidden rounded-full bg-paper shadow-[0_0_0_0.5px_var(--edge)]">{role.avatar ? <img src={role.avatar} alt="" className="size-full object-cover" /> : <Logo agent={role.agent} size={16} />}</span>} set={(avatar) => patch({ avatar })} upload={upload} />
      <Unfold open={!!picture}>
        {picture && (
          <div className="flex justify-center py-2">
            <Crop
              src={picture}
              onCancel={drop}
              onDone={(b) =>
                void asDataURL(b)
                  .then((avatar) => patch({ avatar }))
                  .then((ok) => ok && drop())
              }
            />
          </div>
        )}
      </Unfold>
      <Part>{t("profile.persona")}</Part>
      <PersonaEditor value={role.persona} save={(p) => patch({ persona: p }).then((ok) => ok || Promise.reject(new Error(t("err.action"))))} />
      <div className="h-3" />
      <Line label={t("profile.memory")}>
        <span className="tabular-nums">{role.memories ?? 0}</span>
      </Line>
      <Line label={t("role.used")}>
        <span>{ago(role.used, now)}</span>
      </Line>
      <SureFoot label={t("role.delete")} sure={t("role.deleteSure")} run={() => void remove()} />
    </Page>
  );
}

/** A name for a new role of agent no role has (any case): its agent's name ("Claude"; spaces as
 *  -, else its id), then -2, -3… as the server names one kept from a session (freeRoleName).
 *  Exported for its test. */
export function freeName(agent: Agent, roles: Pick<Role, "name">[]): string {
  const named = agentName(agent).trim().replace(/\s+/g, "-");
  const base = validNick(named) ? named : agent;
  const taken = (n: string) => roles.some((r) => r.name.toLowerCase() === n.toLowerCase());
  let out = base;
  for (let k = 2; taken(out); k++) out = `${base}-${k}`;
  return out;
}

/** A new role of a kind: its name (filled in, freeName), its kind (one this Iridium has), its
 *  model (the agent's default ticked) and effort, its colour, its 设定 written or a host's taken
 *  (its name where none is changed); 创建 makes it and opens it whole. */
function Maker({ first, roles, kinds, kindName }: { first: Agent; roles: Role[]; kinds: Agent[]; kindName: (k: Agent) => string }) {
  const qc = useQueryClient();
  const phone = useMedia(PHONE);
  const [agent, setAgent] = useState<Agent>(kinds.includes(first) ? first : (kinds[0] ?? first));
  // The name filled in till one is typed: another kind's as the kind changes.
  const [typed, setTyped] = useState<string | null>(null);
  const name = typed ?? freeName(agent, roles);
  // What it starts with (useDraft's Draft): the agent's own till one is picked.
  const [draft, setDraft] = useState<Draft>({});
  const { model = "", effort = "", preset = "", attach = "" } = draft;
  const [color, setColor] = useState("");
  const [persona, setPersona] = useState("");
  const [busy, setBusy] = useState(false);
  const asked = useQuery(choicesQ(agent, HERE)).data;
  const runs = useRuns({ agent, model, effort, preset, attach });
  const bad = name.trim() !== "" && !validNick(name.trim());
  const ok = kinds.includes(agent) && name.trim() !== "" && !bad && !busy;
  const take = (p: HostPersona) => {
    setPersona(p.text.slice(0, PersonaMax));
    if (typed === null && validNick(p.name)) setTyped(p.name);
  };
  const create = async () => {
    if (!ok) return;
    setBusy(true);
    try {
      const level = draftEffort(asked, model, effort);
      const r = await api.newRole({ name: name.trim(), agent, ...(model && { model }), ...(level && { effort: level }), ...(preset && { preset }), ...(attach && { attach }), ...(color && { color }), ...(persona.trim() ? { persona: persona.trim() } : {}) });
      qc.setQueriesData<Role[]>({ queryKey: ["roles"] }, (old) => (old ? [...old.filter((x) => x.id !== r.id), r] : old));
      showRole(r.id);
    } catch (e) {
      toast(t("err.action"), { error: true, description: refused(e) });
      setBusy(false);
    }
  };
  // Its face is its agent's mark till one is given: its colour the mark's.
  const auto = cardTint(BRAND[agent] ?? 250);
  return (
    <Page
      card={
        <div className={cn(PAPER, "p-4")}>
          <RoleCard big name={name.trim() || t("role.new")} faint={!name.trim()} agent={agent} tint={color || auto} runs={runs} intro={introOf(persona)} />
        </div>
      }
      head={
        <Head tint={color || auto} agent={agent}>
          {/* Its agent the line under it chooses. */}
          <NameIn title value={name} onChange={setTyped} enter={() => void create()} placeholder={t("profile.name")} />
        </Head>
      }
    >
      {/* Typed into at once with a keyboard; a touch screen's keyboard not brought up (docs/前端设计规范.md "打开表单不弹输入法"). */}
      {!phone && (
        <Line label={t("profile.name")}>
          <NameIn value={name} onChange={setTyped} enter={() => void create()} autoFocus={fine()} placeholder={t("profile.name")} />
        </Line>
      )}
      <Line label={t("role.agent")}>
        <Choose label={t("role.agent")} value={agent} onChange={(a) => (setAgent(a as Agent), setDraft({}))} options={kinds.map((k) => ({ value: k, label: kindName(k) }))} className="h-9 max-w-64 text-[15px]" />
      </Line>
      {/* The effort shown as a start of it would run at: the one picked, else the level last picked for its model. */}
      <Picks agent={agent} model={model} effort={effort || pickedEffort(asked, model)} loose={!effort} preset={preset} attach={attach} set={(p) => setDraft((d) => ({ ...d, ...p, ...(p.model !== undefined ? { effort: draftEffort(asked, p.model, d.effort ?? "") } : {}) }))} />
      <ColourPick value={color} auto={auto} set={setColor} />
      <Part>
        {t("profile.persona")}
        <span className="min-w-0 flex-1 truncate text-xs text-ink-3">{t("profile.personaHint")}</span>
        <span className={cn("text-xs tabular-nums", [...persona].length > PersonaMax ? "text-err" : "text-ink-3")}>{`${[...persona].length}/${PersonaMax}`}</span>
      </Part>
      <textarea
        aria-label={t("profile.persona")}
        value={persona}
        maxLength={PersonaMax}
        onChange={(e) => setPersona(e.target.value)}
        className="no-ring no-bar h-56 w-full min-w-0 resize-none overflow-y-auto rounded-md g-field px-3 py-2.5 text-sm leading-6 placeholder:text-ink-3"
      />
      <HostPersonas take={take} />
      <div className="mt-auto flex justify-end pt-6">
        <MainKey busy={busy} disabled={!ok} onClick={() => void create()} className="h-9 px-4 text-[15px]">
          {t("role.create")}
        </MainKey>
      </div>
    </Page>
  );
}

/** The settings' 角色 (manage.tsx; kumo, 2026-12-08: "稍微弄小一点，然后也是叠放"): a section a kind of
 *  agent, its mark, name and count over a run of its roles' cards, a phone's size on any screen,
 *  each over the one before as on the strip (about a fifth), no + card. A run longer than the page
 *  scrolls sideways (a wheel turned down too, till its end: then the page). A card pressed: open
 *  (its id), the roles' page at it; more: the cards' other handlers (that page's data asked for). */
export function RolesPreview({ open, more }: { open: (id: string) => void; more?: Ahead }) {
  const roles = useRoles();
  const infos = useQuery(agentsQ).data ?? [];
  const kinds = AGENTS.filter((k) => roles.some((r) => r.agent === k));
  const hues = useHueNumbers(
    roles.map((r): [string, string | undefined, number | undefined] => [`role:${r.id}`, r.avatar, BRAND[r.agent]]),
    CARD_GAP,
  );
  const m = { ...PHONE_SIZE, over: 22 };
  return (
    <div className="flex flex-col gap-2 pt-1">
      {kinds.length === 0 && <p className="m-0 px-2 text-sm text-ink-3">{t("manage.none")}</p>}
      {kinds.map((k) => {
        const cards = roles.filter((r) => r.agent === k);
        return (
          <section key={k} aria-label={agentName(k)} className="flex flex-col">
            <h3 className="m-0 flex items-center gap-2 text-sm leading-6 font-medium">
              <Logo agent={k} size={16} className="shrink-0" />
              <span className="min-w-0 truncate">{infos.find((a) => a.agent === k)?.name || agentName(k)}</span>
              <span className="font-normal text-ink-3 tabular-nums">{cards.length}</span>
            </h3>
            <SideRun>
              {cards.map((r, i) => (
                <div key={r.id} className="ui-scope shrink-0" style={{ width: m.w, height: m.h, marginLeft: i ? -m.over : 0 }}>
                  <RoleCardKey role={r} hue={hues.get(`role:${r.id}`) ?? 250} small under={m.over} press={() => open(r.id)} more={more} />
                </div>
              ))}
            </SideRun>
          </section>
        );
      })}
    </div>
  );
}

/** A key's handlers that ask ahead for what it opens (prefetch.ts ahead). */
type Ahead = { onPointerEnter?: () => void; onPointerDown?: () => void; onFocus?: () => void };

/** A row scrolled sideways alone, to the page's edges, room over and under it for the cards'
 *  lift and shade; a wheel turned down moves it while it can move that way, then the page. */
function SideRun({ children }: { children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const wheel = (e: WheelEvent) => {
      if (Math.abs(e.deltaY) <= Math.abs(e.deltaX)) return;
      const end = el.scrollWidth - el.clientWidth;
      if (e.deltaY > 0 ? el.scrollLeft >= end - 1 : el.scrollLeft <= 0) return;
      e.preventDefault();
      el.scrollLeft += e.deltaY;
    };
    el.addEventListener("wheel", wheel, { passive: false });
    return () => el.removeEventListener("wheel", wheel);
  }, []);
  return (
    <div ref={box} className="no-bar -mx-4 flex overflow-x-auto overscroll-x-contain px-4 pt-2 pb-4">
      {children}
    </div>
  );
}
