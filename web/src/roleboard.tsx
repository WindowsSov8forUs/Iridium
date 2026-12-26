// The role cards' page: the cards (a bound card runs an agent; a generic one, none, is put on a
// kind's card as it starts), filtered by 全部 / 通用 / a kind, in rows across the page and on down,
// kept in folders two deep (rolefolders.ts): a folder's subfolders first, then its cards.
// The page keeps its scroll offset while a card is open, and a linked node has its own list and
// permission checks.
import { faultOf } from "./faults";
import { Menu } from "@base-ui/react/menu";
import { useQueryClient } from "@tanstack/react-query";
import { Check, ChevronDown, ChevronLeft, ChevronRight, Folder, Palette, Pencil, Trash2, UsersRound } from "lucide-react";
import { createContext, useContext, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { useApi } from "./api/useapi";
import { useQuery } from "./api/query";
import { PersonaMax, type Agent, type HostPersona, type Role, type RolePatch } from "./api/types.gen";
import { MainKey } from "./card";
import { PresetList, useDraft, type Draft } from "./chat/channel/pick";
import { validLabel, validNick } from "./chat/channel/lib";
import { choicesQ, draftDefault, draftEffort, HERE, knownModel, notePicked, pickedEffort, type At } from "./chat/choices";
import { CardEffortLine, CardRunsLine, EffortFoot, ModelList, pickedKey, presetName } from "./chat/meters";
import { Choose } from "./choose";
import { ColorDots } from "./colors";
import { agentsQ } from "./data";
import { BRAND, CARD_GAP, cardTint, useHueNumbers } from "./hues";
import { t, useLang } from "./i18n";
import { useMoves } from "./motion";
import { LIFT, LIFT_KEY, LIFT_UNDER, Line, NewCard, Page, PAPER, DeckHeading, usePortrait } from "./roledeck";
import { allFolders, cardsIn, folderName, normFolder, parentOf, subfolders, within } from "./rolefolders";
import { HostPersonas, PersonaEditor } from "./persona";
import { effortName, isDecor, isRoleCard, KindLine, roleCalled, roleListsFor, RoleFace, roleTitle, useRoles } from "./roles";
import { showRole, useRoleShown } from "./rolesopen";
import { SureFoot, Unfold } from "./rows";
import { errText, toast } from "./toast";
import { MenuItems, type MenuItem } from "./sidebar";
import { agentName, AGENTS, ago, CardAvatar, cn, fine, Logo, MENU_ITEM, MenuPortal, PHONE, useLongPress, useMedia, useMenuAt, useMinute, usePointAnchor } from "./ui";

const POPUP = "g-unfold glass thick float rounded-lg p-1.5 text-ink outline-none";
/** What a refused change says: a name taken or not one, else the server's words. */
const refused = (e: unknown) =>
  faultOf(e) === "bad_request" && /^name:/.test((e as Error).message) ? t("role.labelBad") : errText(e);
/** A reserved name another card has reserved (409 agent_name_taken): said under its field. */
const reservedElsewhere = (e: unknown) => faultOf(e) === "agent_name_taken";
/** The filter of the generic role cards (no agent). */
const GENERIC = "-";
/** A generic card's agent: none. */
const NO_AGENT = "" as Agent;
/** A card's agent as it is said: its kind's name, a generic card's 通用. */
const kindLabel = (agent: Agent) => (agent ? agentName(agent) : t("role.generic"));
/** A card as it is named in a line: its title, its label after it. */
const cardName = (r: Role) => roleCalled(r, kindLabel);

/** How a card on the page is opened whole: showRole, and first, in the settings' stacked page
 *  (flat), which node's it is. */
const OpenRole = createContext<(id: string) => void>(showRole);

/** The page: the cards, or one of them whole (rolesopen.ts showRole), sliding from one to the other.
 *  flat: one node's block of the settings' 角色 (kumo: "能平铺就平铺"):
 *  its title in its heading, its cards in the page's own scroll, a card opened through onOpen
 *  (which shows the board of that node whole); create: its + card (this Iridium's alone). */
export function RoleBoard({
  header,
  node,
  readOnly,
  offeredAgents,
  flat,
  active = true,
}: {
  header?: (count: number) => ReactNode;
  node?: string;
  readOnly?: boolean;
  offeredAgents?: Agent[];
  flat?: { title: ReactNode; onOpen: () => void; create: boolean };
  active?: boolean;
} = {}) {
  useLang();
  // The settings' page (manage.tsx) scrolls the cards: how far it was as one of them was opened.
  const root = useRef<HTMLDivElement>(null);
  const leftAt = useRef<number | null>(null);
  const page = () => root.current?.closest<HTMLElement>(".overflow-y-auto");
  const grid = useRef<HTMLDivElement>(null);
  const decorGrid = useRef<HTMLDivElement>(null);
  // "": all role cards; GENERIC: generic role cards; else a kind's role cards.
  const [kind, setKind] = useState("");
  // The folder browsed for role cards ("" the root) and the way it was reached (back: up).
  const [folder, setFolder] = useState("");
  const [went, setWent] = useState<"" | "in" | "up">("");
  const shownPath = useRef(folder);
  if (folder) shownPath.current = folder;
  // Independent folder browsing for the stacked 装饰卡 section below (kumo #135).
  const [decorFolder, setDecorFolder] = useState("");
  const [decorWent, setDecorWent] = useState<"" | "in" | "up">("");
  const shownDecorPath = useRef(decorFolder);
  if (decorFolder) shownDecorPath.current = decorFolder;
  const small = useMedia(PHONE);
  const short = useMedia("(max-height: 700px)");
  const little = small || short;
  const shown = useRoleShown();
  const at = flat ? "" : shown;
  const roles = useRoles(node);
  const infos = useQuery(agentsQ).data ?? [];
  const role = roles.find((r) => r.id === at);
  // "new:decor" a decor card's, "new:" a generic role card's, "new:<kind>" a bound role card's.
  const freshDecor = !readOnly && at === "new:decor";
  const fresh = !readOnly && !freshDecor && at.startsWith("new:") ? (at.slice(4) as Agent) : null;
  // A role gone meanwhile (deleted here or elsewhere): the cards.
  const view = role ? role.id : freshDecor || fresh !== null ? at : "";
  // Back to the cards: from the right as it came; to a card: in from the right.
  // None as it opens: the window unfolding is its coming.
  const [was, setWas] = useState(view);
  const [dir, setDir] = useState<"" | "fwd" | "back">("");
  if (view !== was) {
    setDir(view === "" ? "back" : "fwd");
    setWas(view);
  }
  const roleCards = roles.filter(isRoleCard);
  const decorCards = roles.filter(isDecor);
  const kinds = AGENTS.filter((k) =>
    node ? offeredAgents?.includes(k) || roleCards.some((r) => r.agent === k) : infos.some((a) => a.agent === k && !a.missing) || roleCards.some((r) => r.agent === k),
  );
  const creatable = node ? (offeredAgents ?? kinds) : kinds.filter((k) => infos.some((a) => a.agent === k && !a.missing));
  // Each its face's colour, a mark's its agent's, only nudged apart from one alike (the hand's).
  const hues = useHueNumbers(
    roles.map((r): [string, string | undefined, number | undefined] => [`role:${r.id}`, r.avatar, BRAND[r.agent]]),
    CARD_GAP,
  );
  const hueOf = (key: string) => hues.get(key) ?? 250;
  const visible = kind === GENERIC ? roleCards.filter((r) => !r.agent) : kind ? roleCards.filter((r) => r.agent === kind) : roleCards;
  // A new role card: generic under 通用, else of the kind filtered.
  const first = kind === GENERIC ? NO_AGENT : (creatable.find((k) => k === kind) ?? creatable[0] ?? NO_AGENT);
  const open = (id: string) => {
    leftAt.current = page()?.scrollTop ?? null;
    flat?.onOpen();
    showRole(id);
  };
  const make = readOnly || (flat && !flat.create) ? undefined : () => open("new:" + first);
  const makeDecor = readOnly || (flat && !flat.create) ? undefined : () => open("new:decor");
  const kindName = (k: Agent) => (!node && infos.find((a) => a.agent === k)?.name) || agentName(k);
  // Role card folders & cards at current role folder.
  const folders = subfolders(visible, folder);
  const here = cardsIn(visible, folder);
  // Decor card folders & cards at current decor folder (stacked directly below role cards).
  const showDecors = !node || decorCards.length > 0;
  const decorFolders = subfolders(decorCards, decorFolder);
  const decorHere = cardsIn(decorCards, decorFolder);
  const enter = (path: string) => {
    setWent(within(path, folder) ? "in" : "up");
    setFolder(path);
  };
  const enterDecor = (path: string) => {
    setDecorWent(within(path, decorFolder) ? "in" : "up");
    setDecorFolder(path);
  };
  // Cards come, go or are filtered: the others glide to their new places (motion.ts useMoves).
  useMoves(grid, true)([...folders.map((f) => "f:" + f), ...here.map((r) => r.id)].join(","), folder);
  useMoves(decorGrid, true)([...decorFolders.map((f) => "f:" + f), ...decorHere.map((r) => r.id)].join(","), decorFolder);
  // Back from a card: the page as it was scrolled (not when another machine is opened or this one closes).
  useLayoutEffect(() => {
    if (!active) {
      leftAt.current = null;
      return;
    }
    const el = page();
    if (view || !el || leftAt.current === null) return;
    el.scrollTop = leftAt.current;
    leftAt.current = null;
  }, [active, view]);
  return (
    <div ref={root} key={`${node ?? ""}:${view}`} data-dir={dir === "back" ? "back" : undefined} className={cn("flex min-h-0 flex-1 flex-col", dir && "g-slide")}>
      {role ? (
        <Editor role={role} hue={hueOf(`role:${role.id}`)} node={node} readOnly={readOnly} kinds={kinds} kindName={kindName} folders={allFolders(isDecor(role) ? decorCards : roleCards)} />
      ) : freshDecor ? (
        <Maker decor first={NO_AGENT} kinds={creatable} kindName={kindName} node={node} folder={decorFolder} folders={allFolders(decorCards)} />
      ) : fresh !== null ? (
        <Maker first={fresh} kinds={creatable} kindName={kindName} node={node} folder={folder} folders={allFolders(roleCards)} />
      ) : (
        <>
          {flat ? null : header ? header(roles.length) : <h2 className="m-0 shrink-0 px-4 pt-4 text-xl font-semibold @[520px]:px-6">{t("role.title")}</h2>}
          <div className={cn("role-decks flex flex-col pt-2", !flat && "min-h-0 flex-1", little ? "[--card-w:112px] [--card-h:146px]" : "[--card-w:152px] [--card-h:208px]")}>
            <div className={cn(!flat && "min-h-0 flex-1")}>
              <OpenRole.Provider value={open}>
                <DeckHeading
                  label={t("role.roles")}
                  title={flat?.title}
                  count={visible.length}
                  value={kind}
                  onChange={setKind}
                  filters={[
                    { key: "", label: t("role.filterAll") },
                    { key: GENERIC, label: t("role.generic"), icon: <UsersRound size={13} /> },
                    ...kinds.map((k) => ({ key: k, label: kindName(k), icon: <Logo agent={k} size={13} /> })),
                  ]}
                />
                <Unfold open={!!folder}>
                  <FolderPath folder={shownPath.current} go={enter} />
                </Unfold>
                <div
                  key={folder}
                  ref={grid}
                  role="region"
                  aria-label={folder ? folderName(folder) : t("role.roles")}
                  data-folder={folder}
                  data-dir={went === "up" ? "back" : undefined}
                  className={cn("role-grid flex flex-wrap content-start gap-3 px-4 pt-2 pb-4 @[520px]:px-6", went && "g-slide")}
                >
                  {folders.map((f) => (
                    <div data-flip={"f:" + f} className="h-(--card-h) w-(--card-w) shrink-0" key={"f:" + f}>
                      <FolderTile path={f} cards={visible} hueOf={hueOf} small={little} open={() => enter(f)} />
                    </div>
                  ))}
                  {here.map((r) => (
                    <div data-flip={r.id} className="h-(--card-h) w-(--card-w) shrink-0" key={r.id}>
                      <RoleCardKey role={r} hue={hueOf(`role:${r.id}`)} small={little} node={node} readOnly={readOnly} />
                    </div>
                  ))}
                  {(!flat || flat.create) && (
                    <div data-flip="+" className="shrink-0">
                      <NewCard small={little} label={readOnly ? t("role.locked") : t("role.new")} onClick={make} />
                    </div>
                  )}
                </div>
                {showDecors && (
                  <div data-decor-section="" className="pt-2">
                    <DeckHeading
                      label={t("role.decors")}
                      title={
                        <span className="flex items-center gap-1.5">
                          <Palette size={15} className="shrink-0 text-ink-2" aria-hidden />
                          <span>{t("role.decors")}</span>
                        </span>
                      }
                      count={decorCards.length}
                      value=""
                      onChange={() => {}}
                      filters={[]}
                    />
                    <Unfold open={!!decorFolder}>
                      <FolderPath folder={shownDecorPath.current} go={enterDecor} />
                    </Unfold>
                    <div
                      key={decorFolder}
                      ref={decorGrid}
                      role="region"
                      aria-label={decorFolder ? folderName(decorFolder) : t("role.decors")}
                      data-decor-grid=""
                      data-folder={decorFolder}
                      data-dir={decorWent === "up" ? "back" : undefined}
                      className={cn("role-grid flex flex-wrap content-start gap-3 px-4 pt-2 pb-5 @[520px]:px-6", decorWent && "g-slide")}
                    >
                      {decorFolders.map((f) => (
                        <div data-flip={"f:" + f} className="h-(--card-h) w-(--card-w) shrink-0" key={"f:" + f}>
                          <FolderTile path={f} cards={decorCards} hueOf={hueOf} small={little} open={() => enterDecor(f)} />
                        </div>
                      ))}
                      {decorHere.map((r) => (
                        <div data-flip={r.id} className="h-(--card-h) w-(--card-w) shrink-0" key={r.id}>
                          <RoleCardKey role={r} hue={hueOf(`role:${r.id}`)} small={little} node={node} readOnly={readOnly} />
                        </div>
                      ))}
                      {(!flat || flat.create) && (
                        <div data-flip="+" className="shrink-0">
                          <NewCard small={little} label={readOnly ? t("role.locked") : t("role.decorNew")} onClick={makeDecor} />
                        </div>
                      )}
                    </div>
                  </div>
                )}
              </OpenRole.Provider>
            </div>
          </div>
        </>
      )}
    </div>
  );
}

/** The most faces a folder's tile shows in its row (the rest: +N). */
const ROW_FACES = 3;

/** The faces a folder's tile shows (of cards, the cards on the page), in one row: a folder with
 *  subfolders the first card of each, else its own cards; at most ROW_FACES, and how many more
 *  (subfolders, or cards) (kumo, 2026-12-15 #287 #289). */
function folderPreview(cards: readonly Role[], path: string): { faces: Role[]; more: number } {
  const subs = subfolders(cards, path);
  const all = subs.length ? subs.map((f) => cards.find((r) => within(r.folder ?? "", f))!) : cardsIn(cards, path);
  return { faces: all.slice(0, ROW_FACES), more: Math.max(0, all.length - ROW_FACES) };
}

/** A folder among the cards (kumo, 2026-12-15 #279–#282): a card's size, two plain sheets behind it
 *  (a small stack); in front a band of its first face's colour, faint, its faces in a row
 *  (folderPreview: three and +N), its name where a card's title is, a
 *  folder before it, and how many folders and cards are in it (its subfolders' too). Pressed,
 *  opened. */
function FolderTile({ path, cards, hueOf, small, open }: { path: string; cards: readonly Role[]; hueOf: (key: string) => number; small?: boolean; open: () => void }) {
  const count = cards.filter((r) => within(r.folder ?? "", path)).length;
  const subs = subfolders(cards, path).length;
  const { faces, more } = folderPreview(cards, path);
  const first = faces[0];
  const line = small ? "text-[11px] leading-4" : "text-[11.5px] leading-4";
  const sheet = "absolute inset-0 origin-bottom-left rounded-[16px] bg-paper shadow-[0_3px_10px_rgba(0,0,0,0.1),0_0_0_0.5px_var(--edge)]";
  const face = small ? 30 : 40;
  return (
    <div className="relative size-full">
      <span aria-hidden className={cn(sheet, "rotate-3")} />
      <span aria-hidden className={cn(sheet, "rotate-[1.5deg]")} />
      <button
        type="button"
        data-folder-tile={path}
        aria-label={`${folderName(path)} · ${count}`}
        onClick={open}
        className={cn(LIFT, LIFT_KEY, "size-full", small ? "p-2.5" : "p-3.5")}
      >
        {first && (
          <span
            aria-hidden
            className={cn("absolute inset-x-0 top-0", small ? "h-[35%]" : "h-[42%]")}
            style={{ backgroundColor: `color-mix(in srgb, ${cardTint(hueOf(`role:${first.id}`), first.color)} 22%, var(--paper))` }}
          />
        )}
        <span data-folder-faces="row" className="relative mb-auto flex">
          {faces.map((r, i) => (
            <RoleFace key={r.id} role={r} size={face} className={cn("border-[2.5px] border-paper bg-paper shadow-[0_1px_3px_rgba(0,0,0,0.12)]", i > 0 && (small ? "-ml-2.5" : "-ml-3.5"))} />
          ))}
          {more > 0 && (
            <span
              data-folder-more=""
              style={{ width: face, height: face }}
              className={cn("relative grid shrink-0 place-items-center rounded-face border-[2.5px] border-paper bg-paper font-semibold text-ink-2 tabular-nums shadow-[0_1px_3px_rgba(0,0,0,0.12)]", small ? "-ml-2.5 text-[10.5px]" : "-ml-3.5 text-[11.5px]")}
            >
              +{more}
            </span>
          )}
        </span>
        <span className={cn("relative flex min-w-0 shrink-0 items-center gap-1.5 font-semibold", small ? "text-[13.5px] leading-5" : "text-[15px] leading-5")}>
          <Folder size={small ? 12 : 14} strokeWidth={2.2} className="shrink-0 text-ink-3" aria-hidden />
          <span dir="auto" className="min-w-0 truncate">{folderName(path)}</span>
        </span>
        <span data-folder-count="" className={cn("relative mt-0.5 truncate text-ink-3 tabular-nums", line)}>
          {subs ? `${t("role.nFolders", { n: subs })} · ${t("role.nCards", { n: count })}` : t("role.nCards", { n: count })}
        </span>
        {/* A card's two lines more, kept empty: the name where a card's title is. */}
        <span className={cn("min-h-4", line)} />
        <span className={cn("min-h-4", line)} />
      </button>
    </div>
  );
}

/** Where the cards browsed are: back (up one), then 角色 / a folder / its subfolder, each a key to
 *  it, the last the one shown. */
function FolderPath({ folder, go }: { folder: string; go: (path: string) => void }) {
  const segs = folder ? folder.split("/") : [];
  const crumb = "g-press flex h-7 min-w-0 shrink items-center rounded-md px-1.5 text-[13px] outline-none hover:g-picked focus-visible:ring-2 focus-visible:ring-ink/25";
  return (
    <nav data-folder-path="" aria-label={t("role.folder")} className="flex min-h-9 min-w-0 items-center gap-0.5 px-4 pt-1 @[520px]:px-6">
      <button type="button" data-folder-up="" aria-label={t("hand.back")} onClick={() => go(parentOf(folder))} className={cn(crumb, "shrink-0 px-1 text-ink-3 hover:text-ink")}>
        <ChevronLeft size={16} />
      </button>
      <button type="button" onClick={() => go("")} className={cn(crumb, "shrink-0 text-ink-3 hover:text-ink")}>
        {t("role.title")}
      </button>
      {segs.map((seg, i) => {
        const path = segs.slice(0, i + 1).join("/");
        const last = i === segs.length - 1;
        return (
          <span key={path} className="flex min-w-0 items-center gap-0.5">
            <ChevronRight size={13} className="shrink-0 text-ink-4" aria-hidden />
            <button type="button" aria-current={last ? "location" : undefined} onClick={() => go(path)} className={cn(crumb, last ? "font-medium text-ink" : "text-ink-3 hover:text-ink")}>
              <span dir="auto" className="truncate">{seg}</span>
            </button>
          </span>
        );
      })}
    </nav>
  );
}

/** What a card says of what runs it: its model by its kind's name (none set: the agent's
 *  default; none where not known), dsh's mode beside it where one is set; the effort a start of
 *  it is at (its own, else the level last picked for that model; none, the agent's own, not
 *  said), the key it starts with beside it (UltraCode), as the hand's cards say it. A generic
 *  card's: none. */
function useRuns({
  agent,
  model = "",
  effort = "",
  preset = "",
  attach = "",
  node,
}: {
  agent: Agent;
  model?: string;
  effort?: string;
  preset?: string;
  attach?: string;
  node?: string;
}) {
  const lang = useLang();
  const at: At = node ? { node } : HERE;
  // A generic card runs nothing: none asked.
  const asked = useQuery({ ...choicesQ(agent, at), enabled: !!agent }).data;
  const entry = model ? asked?.models.find((m) => m.value === model || m.resolved === model) : draftDefault(asked).def;
  const name = entry ? (knownModel(entry.value) ? entry.name : "") : knownModel(model) ? model : "";
  // Its own effort, else the level last picked for its model.
  const level = draftEffort(asked, model, effort || pickedEffort(asked, model));
  const mode = preset
    ? presetName(
        preset,
        asked?.presets?.presets.find((p) => p.id === preset),
      )
    : "";
  const key = pickedKey(asked?.attached, lang, attach, preset || asked?.presets?.default || "");
  const levels = entry?.efforts ?? asked?.efforts;
  // None set nor picked before: the agent's own default, not known (Claude does not say it): 默认.
  return { asked, model: name, mode, level, levels, name: (l: string) => effortName(l, entry), key };
}

/** A persona's first line, as a card shows it (a heading's # gone). */
const introOf = (persona?: string) =>
  persona
    ?.split("\n")
    .find((l) => l.trim())
    ?.replace(/^#+\s*/, "") ?? "";

/** A role's card as the empty channel's hand draws it (chat/channel/hand.tsx CardKey): a band of
 *  its colour over the paper, the face crossing its edge, its title (its reserved name, else its
 *  kind's; roles.tsx roleTitle), its label and kind (KindLine), its model (dsh's
 *  mode after it), its effort (the mark of the key it starts with after it), its persona's first line, a line each, kept as tall when empty. big: the editor's, larger;
 *  face: its face a key (pressed, a picture chosen for it). */
/** setEffort: its effort's chip a slider, a level let go of on it saved as the role's. */
function RoleCard({
  role,
  agent,
  avatar,
  tint,
  runs,
  big,
  little,
  face,
  setEffort,
  decor,
}: {
  /** Its reserved name and label. */
  role: { agentName?: string; name: string };
  agent: Agent;
  avatar?: string;
  tint: string;
  runs: ReturnType<typeof useRuns>;
  intro?: string;
  big?: boolean;
  little?: boolean;
  face?: { label: string; run: () => void };
  setEffort?: (level: string) => void;
  decor?: boolean;
}) {
  const disc = cn(
    "role-face relative mb-auto grid shrink-0 place-items-center overflow-hidden rounded-face bg-paper text-ink shadow-[0_0_0_0.5px_var(--edge)]",
    big ? "size-20" : little ? "size-10" : "size-14",
  );
  const pic = avatar ? (
    <img src={avatar} alt="" draggable={false} className="size-full object-cover" />
  ) : decor ? (
    <Palette size={big ? 34 : little ? 18 : 24} className="text-ink-3" />
  ) : (
    <Logo agent={agent} size={big ? 42 : little ? 22 : 30} />
  );
  const small = big ? "text-[13px] leading-5" : little ? "text-[11px] leading-4" : "text-[11.5px] leading-4";
  return (
    <>
      <span
        aria-hidden
        className={cn("absolute inset-x-0 top-0 transition-[background-color] duration-(--dur-3) ease-(--ease-out)", little ? "h-[35%]" : "h-[42%]")}
        style={{ backgroundColor: `color-mix(in srgb, ${tint} 22%, var(--paper))` }}
      />
      {face ? (
        <CardAvatar
          aria-label={face.label}
          title={face.label}
          onClick={face.run}
          className={cn(
            disc,
            "g-press cursor-pointer outline-none hover:shadow-[0_0_0_0.5px_var(--edge),0_4px_14px_rgba(0,0,0,0.14)] focus-visible:ring-2 focus-visible:ring-ink/30",
          )}
        >
          {pic}
        </CardAvatar>
      ) : (
        <span className={disc}>{pic}</span>
      )}
      <span
        data-card-title=""
        dir="auto"
        className={cn("relative block shrink-0 truncate font-semibold", big ? "text-[20px] leading-7" : little ? "text-[13.5px] leading-5" : "text-[15px] leading-5")}
      >
        {roleTitle({ agentName: role.agentName, agent, kind: decor ? "decor" : undefined }, kindLabel)}
      </span>
      {decor ? (
        <small data-card-kind="" className={cn("relative mt-0.5 flex min-w-0 items-center gap-1 text-ink-3", small)}>
          <Palette size={big ? 13 : 11} className="shrink-0" aria-hidden />
          <span className="truncate">{t("role.decor")}</span>
        </small>
      ) : (
        <KindLine agent={agent} kind={kindLabel(agent)} label={role.name.trim()} titled={!!role.agentName?.trim()} logo={big ? 13 : 11} className={cn("mt-0.5 text-ink-3", small)} />
      )}
      {/* A generic/decor card's lines kept, empty: every card as tall. */}
      <CardRunsLine text={decor ? "" : runs.model} more={decor ? "" : runs.mode} className={cn("text-ink-3", small, big ? "min-h-5" : "min-h-4")} />
      {!decor && agent ? (
        <CardEffortLine
          level={runs.level}
          levels={runs.levels}
          name={runs.name}
          set={setEffort}
          mark={runs.key}
          small={little}
          className={cn("text-ink-3", small, big ? "min-h-5" : "min-h-4")}
        />
      ) : (
        <CardRunsLine text="" className={cn(small, big ? "min-h-5" : "min-h-4")} />
      )}
    </>
  );
}

/** A role's card on the page, filling its place: pressed, the role whole. small: a phone's. */
/** Its effort's chip dragged: the role's effort saved (as its page's slider saves it), shown at
 *  once, put back if it was not taken. Its press is a key over the whole card, under its words, so
 *  the chip, a slider of its own, is not inside a button. */
function RoleCardKey({ role, hue, small, node, readOnly }: { role: Role; hue: number; small?: boolean; node?: string; readOnly?: boolean }) {
  const api = useApi();
  const qc = useQueryClient();
  const runs = useRuns({ ...role, node });
  const [menuAt, setMenuAt] = useMenuAt();
  const anchor = usePointAnchor(menuAt);
  const lists = roleListsFor(node);
  const put = (p: Partial<Role> | Role) => qc.setQueriesData<Role[]>(lists, (old) => old?.map((r) => (r.id === role.id ? { ...r, ...p } : r)));
  const setEffort = async (effort: string) => {
    const was = role.effort ?? "";
    put({ effort });
    try {
      put(await (node ? api.patchRole(role.id, { effort }, node) : api.patchRole(role.id, { effort })));
      notePicked(qc, role.agent, role.model ?? "", effort, runs.asked);
    } catch (e) {
      put({ effort: was });
      toast(t("err.action"), { error: true, description: refused(e) });
    }
  };
  const remove = async () => {
    try {
      await (node ? api.deleteRole(role.id, node) : api.deleteRole(role.id));
      qc.setQueriesData<Role[]>(lists, (old) => old?.filter((r) => r.id !== role.id));
    } catch (e) {
      toast(t("err.action"), { error: true, description: errText(e) });
    }
  };
  const open = useContext(OpenRole);
  const decor = isDecor(role);
  const menuItems: MenuItem[] = [
    { icon: <Pencil size={15} />, label: decor ? t("hand.editDecor") : t("hand.edit"), run: () => open(role.id) },
    { icon: <Trash2 size={15} />, label: decor ? t("role.decorDelete") : t("role.delete"), sure: t("role.deleteSure"), run: () => void remove() },
  ];
  const lp = useLongPress(setMenuAt, { suppressTouchClick: true });
  return (
    <>
      <div
        {...(readOnly ? {} : lp)}
        onContextMenu={
          readOnly
            ? undefined
            : (e) => {
                if (lp.onContextMenu(e)) return;
                e.preventDefault();
                setMenuAt({ x: e.clientX, y: e.clientY });
              }
        }
        className={cn(LIFT, LIFT_UNDER, "role-card size-full", small ? "p-2.5" : "p-3.5")}
      >
        <button type="button" aria-label={cardName(role)} onClick={() => open(role.id)} className="absolute inset-0 rounded-[16px] outline-none" />
        <RoleCard
          role={role}
          agent={role.agent}
          avatar={role.avatar}
          tint={cardTint(hue, role.color)}
          runs={runs}
          intro={introOf(role.persona)}
          little={small}
          decor={decor}
          setEffort={readOnly || decor ? undefined : (l) => void setEffort(l)}
        />
      </div>
      {!readOnly && (
        <Menu.Root open={!!menuAt} onOpenChange={(open) => !open && setMenuAt(null)}>
          <MenuPortal>
            <Menu.Positioner anchor={anchor} side="bottom" align="start" sideOffset={4} collisionPadding={8} className="z-50">
              <MenuItems items={menuItems} label={cardName(role)} />
            </Menu.Positioner>
          </MenuPortal>
        </Menu.Root>
      )}
    </>
  );
}

/** A phone's head of the page: the face on a square of the card's colour (face: a key that
 *  changes it), and beside it the name (a title, typed in place) over its agent. */
function Head({ tint, agent, avatar, face, decor, children }: { tint: string; agent: Agent; avatar?: string; face?: { label: string; run: () => void }; decor?: boolean; children: ReactNode }) {
  const disc = "grid size-13 place-items-center overflow-hidden rounded-face bg-paper shadow-[0_0_0_0.5px_var(--edge)]";
  const pic = avatar ? <img src={avatar} alt="" draggable={false} className="size-full object-cover" /> : decor ? <Palette size={22} className="text-ink-3" /> : <Logo agent={agent} size={26} />;
  return (
    <div className="flex items-center gap-4 pb-3">
      <span
        className="grid size-18 shrink-0 place-items-center rounded-[18px] transition-[background-color] duration-(--dur-3)"
        style={{ backgroundColor: `color-mix(in srgb, ${tint} 22%, var(--paper))` }}
      >
        {face ? (
          <CardAvatar aria-label={face.label} onClick={face.run} className={cn(disc, "relative g-press outline-none focus-visible:ring-2 focus-visible:ring-ink/30")}>
            {pic}
          </CardAvatar>
        ) : (
          <span className={disc}>{pic}</span>
        )}
      </span>
      <div className="flex min-w-0 flex-1 flex-col">{children}</div>
    </div>
  );
}

/** A phone's head's words: the card's title (its reserved name, else its kind's), its label and
 *  kind under it (KindLine). */
function HeadTitle({ role, agent, decor }: { role: { agentName?: string; name: string }; agent: Agent; decor?: boolean }) {
  return (
    <>
      <span dir="auto" className="truncate text-[22px] leading-9 font-semibold tracking-[0.005em]">
        {roleTitle({ agentName: role.agentName, agent, kind: decor ? "decor" : undefined }, kindLabel)}
      </span>
      {decor ? (
        <small data-card-kind="" className="flex items-center gap-1 text-[13.5px] text-ink-3">
          <Palette size={13} aria-hidden />
          <span>{t("role.decor")}</span>
        </small>
      ) : (
        <KindLine agent={agent} kind={kindLabel(agent)} label={role.name.trim()} titled={!!role.agentName?.trim()} logo={13} className="text-[13.5px] text-ink-3" />
      )}
    </>
  );
}

/** A name typed in place, a line's value at its right, no box (a line under it while it is typed
 *  in): saved as it is left or Enter is pressed, if changed; Esc puts back what it was. One
 *  refused goes back too. reserved: the reserved name (a nick); else the label (职位, free text,
 *  one line; validLabel). Either may be emptied. */
function NameIn({
  value,
  save,
  enter,
  autoFocus,
  placeholder,
  onChange,
  reserved,
  focus,
}: {
  value: string;
  reserved?: boolean;
  /** Told as it is focused (true) and left (false). */
  focus?: (on: boolean) => void;
  save?: (v: string) => Promise<boolean>;
  enter?: () => void;
  autoFocus?: boolean;
  placeholder?: string;
  onChange?: (v: string) => void;
}) {
  const [v, setV] = useState(value);
  const [was, setWas] = useState(value);
  if (value !== was) {
    setWas(value);
    setV(value);
  }
  const bad = reserved ? v.trim() !== "" && !validNick(v.trim()) : !validLabel(v.trim());
  const commit = (current: string) => {
    const next = current.trim();
    if (!save) return;
    if (next === value || bad) return setV(value);
    void save(next).then((ok) => ok || setV(value));
  };
  return (
    <input
      aria-label={reserved ? t("role.agentName") : t("role.name")}
      aria-invalid={bad}
      value={v}
      maxLength={32}
      autoFocus={autoFocus}
      placeholder={placeholder}
      onChange={(e) => (setV(e.target.value), onChange?.(e.target.value))}
      onFocus={() => focus?.(true)}
      onBlur={(e) => (focus?.(false), commit(e.currentTarget.value))}
      onKeyDown={(e) => {
        if (e.nativeEvent.isComposing || e.keyCode === 229) return;
        if (e.key === "Enter") enter ? enter() : e.currentTarget.blur();
        if (e.key === "Escape" && save && v !== value) {
          e.preventDefault();
          e.stopPropagation();
          e.currentTarget.value = value;
          setV(value);
          e.currentTarget.blur();
        }
      }}
      className={cn(
        // Room for the caret after its last letter, its text where the other values end.
        "no-ring -mr-1 h-9 w-full min-w-0 rounded-none bg-transparent pr-1 text-right text-[15px] text-ink-2 outline-none placeholder:text-ink-4 focus:text-ink focus:shadow-[inset_0_-1.5px_0_var(--edge)]",
        bad && "text-err",
      )}
    />
  );
}

/** The reserved name's line (预定名), a hint under it while it is empty or typed in: empty, a name
 *  drawn at each start; one written, this card's alone. error: another card has it reserved. */
function ReservedName({ value, save, onChange, enter, error, autoFocus }: { value: string; save?: (v: string) => Promise<boolean>; onChange?: (v: string) => void; enter?: () => void; error?: string; autoFocus?: boolean }) {
  const [text, setText] = useState(value);
  const [was, setWas] = useState(value);
  if (value !== was) {
    setWas(value);
    setText(value);
  }
  const [focused, setFocused] = useState(false);
  const hint = error || (!text.trim() ? t("role.agentNameEmpty") : focused ? t("role.agentNameOnly") : "");
  // The words kept as it folds away.
  const last = useRef(hint);
  if (hint) last.current = hint;
  return (
    <>
      <Line label={t("role.agentName")}>
        <NameIn reserved autoFocus={autoFocus} value={value} save={save} enter={enter} focus={setFocused} onChange={(v) => (setText(v), onChange?.(v))} />
      </Line>
      <Unfold open={!!hint}>
        <p role={error ? "alert" : undefined} className={cn("m-0 text-right text-xs", error ? "text-err" : "text-ink-3")}>
          {last.current}
        </p>
      </Unfold>
    </>
  );
}

/** The heading of a part of the page that is no line (设定): a line's height, its name alone. */
function Part({ children }: { children: ReactNode }) {
  return <div className="flex min-h-12 items-center gap-2 text-[15px]">{children}</div>;
}

/** What steers how its agent works, apart from how the card looks (kumo, 2026-12-15): the label
 *  (职位) and the persona (设定), the agent's <role> in its system prompt together. The label's
 *  line only once there is a persona (unfolding, faded); children, the persona. */
function Behaviour({ persona, label, children }: { persona: boolean; label: ReactNode; children: ReactNode }) {
  return (
    <section data-role-behaviour="" className="mt-3 flex flex-col">
      <Part>{t("profile.persona")}</Part>
      <p className="m-0 -mt-2 pb-2 text-xs text-ink-3">{t("role.behaviourHint")}</p>
      <Unfold open={persona}>{label}</Unfold>
      {children}
    </section>
  );
}

/** What a role starts with, the start picker's parts (chat/channel/pick.tsx useDraft, as the +
 *  panel's and 邀请's menu has them) a line each: its model in a menu of its kind's models (none
 *  set: the agent's default ticked); under it the effort slider, the key it starts with at its
 *  right (UltraCode), where the model has levels or the agent a key; dsh's modes, where it has
 *  more than one. Each folds away (slides) where the agent or the model has none; their words as
 *  the page's rows'. set: as useDraft's. loose: effort is the level a start would run at, none set
 *  (EffortSlider's). */
function Picks({
  agent,
  model,
  effort,
  loose,
  preset,
  attach,
  node,
  set,
}: {
  agent: Agent;
  model: string;
  effort: string;
  loose: boolean;
  preset: string;
  attach: string;
  node?: string;
  set: (p: Draft) => void | Promise<boolean>;
}) {
  const at: At = node ? { node } : HERE;
  const d = useDraft({ agent, at, model, effort, preset, attach, set });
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
  if (!d.v.models.length) return <Line label={t("composer.model")}>{t("manage.default")}</Line>;
  return (
    <Line label={t("composer.model")}>
      <Menu.Root
        onOpenChange={(o) => {
          const r = key.current?.getBoundingClientRect();
          if (o && r) setUp(r.top + r.height / 2 > window.innerHeight / 2);
        }}
      >
        <Menu.Trigger
          ref={key}
          aria-label={t("composer.model")}
          className="g-press -mr-1.5 flex h-9 min-w-0 cursor-default items-center gap-1 rounded-md px-2.5 text-[15px] text-ink-2 outline-none hover:g-picked data-popup-open:g-picked"
        >
          <span className="min-w-0 truncate">{d.v.name || d.v.def?.name}</span>
          <ChevronDown size={15} className="shrink-0 text-ink-4" />
        </Menu.Trigger>
        <MenuPortal>
          <Menu.Positioner side={up ? "top" : "bottom"} align="end" sideOffset={6} collisionPadding={8} className="z-50">
            <Menu.Popup
              finalFocus={false}
              className={cn(POPUP, "flex max-h-[min(calc(560px*var(--s)),var(--available-height))] w-[min(calc(280px*var(--s)),calc(100vw-16px))] flex-col")}
            >
              <ModelList models={d.models} value={d.v.value} pickModel={d.pickModel} levels={[]} level="" setEffort={async () => false} />
            </Menu.Popup>
          </Menu.Positioner>
        </MenuPortal>
      </Menu.Root>
    </Line>
  );
}

/** A card's folder (文件夹): typed in place (a path, "a/b", two levels at most; rolefolders.ts
 *  normFolder), or one the cards have chosen from the menu at its right; "" none. Saved as it is
 *  left, Enter pressed or one chosen (save), or told as it changes (onChange, a card being made). */
function FolderLine({ value, folders, save, onChange }: { value: string; folders: string[]; save?: (v: string) => Promise<boolean>; onChange?: (v: string | null) => void }) {
  const [v, setV] = useState(value);
  const [was, setWas] = useState(value);
  if (value !== was) {
    setWas(value);
    setV(value);
  }
  const bad = normFolder(v) === null;
  const commit = (typed: string) => {
    const next = normFolder(typed);
    if (next === null) return save && setV(value);
    setV(next);
    onChange?.(next);
    if (!save || next === value) return;
    void save(next).then((ok) => ok || setV(value));
  };
  return (
    <Line label={t("role.folder")}>
      <input
        aria-label={t("role.folder")}
        aria-invalid={bad}
        data-role-folder=""
        value={v}
        maxLength={80}
        placeholder={t("role.folderNone")}
        onChange={(e) => (setV(e.target.value), onChange?.(normFolder(e.target.value)))}
        onBlur={(e) => commit(e.currentTarget.value)}
        onKeyDown={(e) => {
          if (e.nativeEvent.isComposing || e.keyCode === 229) return;
          if (e.key === "Enter") e.currentTarget.blur();
          if (e.key === "Escape" && v !== value) {
            e.preventDefault();
            e.stopPropagation();
            setV(value);
          }
        }}
        className={cn(
          "no-ring -mr-1 h-9 w-full min-w-0 rounded-none bg-transparent pr-1 text-right text-[15px] text-ink-2 outline-none placeholder:text-ink-4 focus:text-ink focus:shadow-[inset_0_-1.5px_0_var(--edge)]",
          bad && "text-err",
        )}
      />
      {folders.length > 0 && (
        <Menu.Root>
          <Menu.Trigger aria-label={t("role.folderPick")} className="g-press -mr-1.5 grid size-8 shrink-0 cursor-default place-items-center rounded-md text-ink-3 outline-none hover:g-picked data-popup-open:g-picked">
            <ChevronDown size={15} />
          </Menu.Trigger>
          <MenuPortal>
            <Menu.Positioner side="bottom" align="end" sideOffset={6} collisionPadding={8} className="z-50">
              <Menu.Popup finalFocus={false} className={cn(POPUP, "no-bar max-h-(--available-height) min-w-44 overflow-y-auto")}>
                {["", ...folders].map((f) => (
                  <Menu.Item key={f || "-"} data-folder-choice={f} className={MENU_ITEM} onClick={() => commit(f)}>
                    <span dir="auto" className={cn("min-w-0 flex-1 truncate", f.includes("/") && "pl-4", !f && "text-ink-3")}>
                      {f ? folderName(f) : t("role.folderNone")}
                    </span>
                    {f === normFolder(v) && <Check size={14} className="shrink-0 text-ink-2" />}
                  </Menu.Item>
                ))}
              </Menu.Popup>
            </Menu.Positioner>
          </MenuPortal>
        </Menu.Root>
      )}
    </Line>
  );
}

function ColourPick({ value, set }: { value: string; set: (color: string) => void }) {
  return (
    <Line label={t("role.colour")}>
      <ColorDots value={value} onChange={set} />
    </Line>
  );
}

/** One role whole: each change saved as it is made, or static read-only when viewing a peer without
 *  admin. Its agent: one of the kinds, or none (不绑定: a generic card, no model nor effort). */
function Editor({ role, hue, node, readOnly, kinds, kindName, folders }: { role: Role; kinds: Agent[]; kindName: (k: Agent) => string; hue: number; node?: string; readOnly?: boolean; folders: string[] }) {
  const api = useApi();
  const qc = useQueryClient();
  const now = useMinute();
  const runs = useRuns({ ...role, node });
  const at: At = node ? { node } : HERE;
  const lists = roleListsFor(node);
  const [nameErr, setNameErr] = useState("");
  /** p saved; refused, told (own: what says it under its field instead, true if it did). */
  const patch = async (p: RolePatch, own?: (e: unknown) => boolean) => {
    try {
      const got = await (node ? api.patchRole(role.id, p, node) : api.patchRole(role.id, p));
      // Shown at once; the list is asked again as the change is carried (roles.tsx useRoles).
      qc.setQueriesData<Role[]>(lists, (old) => old?.map((r) => (r.id === got.id ? got : r)));
      return true;
    } catch (e) {
      if (!own?.(e)) toast(t("err.action"), { error: true, description: refused(e) });
      return false;
    }
  };
  const saveAgentName = async (agentName: string) => {
    const ok = await patch({ agentName }, (e) => reservedElsewhere(e) && (setNameErr(t("role.agentNameTaken")), true));
    if (ok) setNameErr("");
    return ok;
  };
  const remove = async () => {
    try {
      await (node ? api.deleteRole(role.id, node) : api.deleteRole(role.id));
      qc.setQueriesData<Role[]>(lists, (old) => old?.filter((r) => r.id !== role.id));
      showRole("");
    } catch (e) {
      toast(t("err.action"), { error: true, description: errText(e) });
    }
  };
  const decor = isDecor(role);
  const asked = useQuery({ ...choicesQ(role.agent, at), enabled: !decor && !!role.agent }).data;
  // Another model: its effort let go of where that model has no such level.
  const pick = ({ model, ...p }: Draft) => patch(model === undefined ? p : { ...p, model, ...(role.effort && !draftEffort(asked, model, role.effort) ? { effort: "" } : {}) });
  const portrait = usePortrait(role.avatar, decor ? <Palette size={16} className="text-ink-3" /> : <Logo agent={role.agent} size={16} />, (avatar) => patch({ avatar }));
  const face = readOnly ? undefined : portrait.face;
  const tint = cardTint(hue, role.color);
  return (
    <Page
      tail={readOnly ? <span className="ml-auto text-xs text-ink-3">{t("role.readOnly")}</span> : undefined}
      card={
        <div className={cn(PAPER, "p-4")}>
          <RoleCard big decor={decor} role={role} agent={role.agent} avatar={role.avatar} tint={tint} runs={runs} intro={introOf(role.persona)} face={face} />
        </div>
      }
      head={
        <Head tint={tint} agent={role.agent} avatar={role.avatar} face={face} decor={decor}>
          <HeadTitle role={role} agent={role.agent} decor={decor} />
        </Head>
      }
    >
      {readOnly ? (
        <>
          <Line label={t("role.agentName")}>
            <span className="truncate">{role.agentName || t("role.drawName")}</span>
          </Line>
          {!decor && (
            <Line label={t("role.agent")}>
              <span className="truncate">{role.agent ? kindName(role.agent) : t("role.unbound")}</span>
            </Line>
          )}
          {role.folder && (
            <Line label={t("role.folder")}>
              <span className="truncate">{role.folder}</span>
            </Line>
          )}
          {!decor && role.agent && (
            <Line label={t("composer.model")}>
              <span className="truncate">{runs.model || t("manage.default")}</span>
            </Line>
          )}
          {!decor && runs.level && (
            <Line label={t("composer.effort")}>
              <span>{runs.name(runs.level)}</span>
            </Line>
          )}
          {!decor && runs.mode && (
            <Line label={t("composer.mode")}>
              <span>{runs.mode}</span>
            </Line>
          )}
          {!decor && (
            <Behaviour
              persona={!!role.name.trim()}
              label={
                <Line label={t("role.name")}>
                  <span className="truncate">{role.name}</span>
                </Line>
              }
            >
              <div className="whitespace-pre-wrap text-sm leading-6 text-ink-2">{role.persona || t("manage.none")}</div>
            </Behaviour>
          )}
          {!decor && !!role.used && (
            <>
              <div className="h-3" />
              <Line label={t("role.used")}>
                <span>{ago(role.used, now)}</span>
              </Line>
            </>
          )}
        </>
      ) : decor ? (
        <>
          <ReservedName value={role.agentName ?? ""} save={saveAgentName} onChange={() => setNameErr("")} error={nameErr} />
          <ColourPick value={role.color ?? ""} set={(color) => void patch({ color })} />
          <FolderLine value={role.folder ?? ""} folders={folders} save={(folder) => patch({ folder })} />
          {portrait.editor}
          <SureFoot label={t("role.decorDelete")} sure={t("role.deleteSure")} run={() => void remove()} />
        </>
      ) : (
        <>
          <ReservedName value={role.agentName ?? ""} save={saveAgentName} onChange={() => setNameErr("")} error={nameErr} />
          <AgentPick agent={role.agent} kinds={kinds} kindName={kindName} set={(agent) => void patch({ agent })} />
          {role.agent && (
            <Picks
              agent={role.agent}
              model={role.model ?? ""}
              effort={role.effort || pickedEffort(asked, role.model ?? "")}
              loose={!role.effort}
              preset={role.preset ?? ""}
              attach={role.attach ?? ""}
              node={node}
              set={pick}
            />
          )}
          <ColourPick value={role.color ?? ""} set={(color) => void patch({ color })} />
          <FolderLine value={role.folder ?? ""} folders={folders} save={(folder) => patch({ folder })} />
          {portrait.editor}
          {/* A label kept from before a persona was asked for it shown too, to be cleared. */}
          <Behaviour
            persona={!!role.persona?.trim() || !!role.name.trim()}
            label={
              <Line label={t("role.name")}>
                <NameIn key={role.id} value={role.name} save={(name) => patch({ name })} placeholder={t("role.labelNone")} />
              </Line>
            }
          >
            <PersonaEditor value={role.persona} save={(p) => patch({ persona: p }).then((ok) => ok || Promise.reject(new Error(t("err.action"))))} />
          </Behaviour>
          <div className="h-3" />
          <Line label={t("role.used")}>
            <span>{ago(role.used, now)}</span>
          </Line>
          <SureFoot label={t("role.delete")} sure={t("role.deleteSure")} run={() => void remove()} />
        </>
      )}
    </Page>
  );
}

/** What a card runs: 不绑定 (a generic card), or one of the kinds. */
function AgentPick({ agent, kinds, kindName, set }: { agent: Agent; kinds: Agent[]; kindName: (k: Agent) => string; set: (agent: Agent) => void }) {
  return (
    <Line label={t("role.agent")}>
      <Choose
        label={t("role.agent")}
        value={agent}
        options={[{ value: "", label: t("role.unbound") }, ...kinds.map((k) => ({ value: k, label: kindName(k) }))]}
        onChange={(a) => a !== agent && set(a as Agent)}
        className="h-9 max-w-64 text-[15px]"
      />
    </Line>
  );
}

/** A new card: its reserved name, its agent (none: generic; else one this Iridium has) with its
 *  model (the agent's default ticked) and effort, its colour, its face; then its 设定, written or a
 *  host's taken (its name the label where none is typed), and its label (职位) once there is one;
 *  创建 makes it and opens it whole. */
function Maker({ decor, first, kinds, kindName, node, folder: inFolder, folders }: { decor?: boolean; first: Agent; kinds: Agent[]; kindName: (k: Agent) => string; node?: string; folder: string; folders: string[] }) {
  const api = useApi();
  const qc = useQueryClient();
  const at: At = node ? { node } : HERE;
  const lists = roleListsFor(node);
  const [agent, setAgent] = useState<Agent>(decor ? NO_AGENT : !first || kinds.includes(first) ? first : (kinds[0] ?? NO_AGENT));
  const [typed, setTyped] = useState("");
  // What it starts with (useDraft's Draft): the agent's own till one is picked.
  const [draft, setDraft] = useState<Draft>({});
  const { model = "", effort = "", preset = "", attach = "" } = draft;
  const [color, setColor] = useState("");
  // Made inside a folder: in it. null: one typed that is no folder.
  const [folder, setFolder] = useState<string | null>(inFolder);
  const [preferred, setPreferred] = useState("");
  const [nameErr, setNameErr] = useState("");
  const [avatar, setAvatar] = useState("");
  const portrait = usePortrait(avatar, decor ? <Palette size={16} className="text-ink-3" /> : <Logo agent={agent} size={16} />, setAvatar);
  const [persona, setPersona] = useState("");
  const [busy, setBusy] = useState(false);
  const asked = useQuery({ ...choicesQ(agent, at), enabled: !decor && !!agent }).data;
  const runs = useRuns({ agent: decor ? NO_AGENT : agent, model, effort, preset, attach, node });
  // A label only with a persona (the two the agent's <role>).
  const withPersona = !decor && !!persona.trim();
  const name = withPersona ? typed.trim() : "";
  const ok =
    (decor || !agent || kinds.includes(agent)) &&
    folder !== null &&
    validLabel(name) &&
    (!preferred.trim() || validNick(preferred.trim())) &&
    !busy &&
    !portrait.pending;
  const take = (p: HostPersona) => {
    setPersona(p.text.slice(0, PersonaMax));
    if (!typed.trim() && validLabel(p.name.trim())) setTyped(p.name.trim());
  };
  const create = async () => {
    if (!ok) return;
    setBusy(true);
    try {
      const level = !decor && agent ? draftEffort(asked, model, effort) : "";
      const body = decor
        ? {
            kind: "decor" as const,
            name: "",
            agent: NO_AGENT,
            ...(avatar && { avatar }),
            ...(preferred.trim() && { agentName: preferred.trim() }),
            ...(color && { color }),
            ...(folder && { folder }),
          }
        : {
            name,
            agent,
            ...(avatar && { avatar }),
            ...(preferred.trim() && { agentName: preferred.trim() }),
            ...(agent && model && { model }),
            ...(level && { effort: level }),
            ...(agent && preset && { preset }),
            ...(agent && attach && { attach }),
            ...(color && { color }),
            ...(folder && { folder }),
            ...(persona.trim() ? { persona: persona.trim() } : {}),
          };
      const r = await (node ? api.newRole(body, node) : api.newRole(body));
      qc.setQueriesData<Role[]>(lists, (old) => (old ? [...old.filter((x) => x.id !== r.id), r] : old));
      showRole(r.id);
    } catch (e) {
      if (reservedElsewhere(e)) setNameErr(t("role.agentNameTaken"));
      else toast(t("err.action"), { error: true, description: refused(e) });
      setBusy(false);
    }
  };
  // Its face is its agent's mark till one is given: its colour the mark's.
  const tint = cardTint(BRAND[agent] ?? 250, color);
  return (
    <Page
      card={
        <div className={cn(PAPER, "p-4")}>
          <RoleCard
            big
            decor={decor}
            role={{ agentName: validNick(preferred.trim()) ? preferred.trim() : "", name }}
            agent={agent}
            avatar={avatar}
            face={portrait.face}
            tint={tint}
            runs={runs}
            intro={introOf(persona)}
          />
        </div>
      }
      head={
        <Head tint={tint} agent={agent} avatar={avatar} face={portrait.face} decor={decor}>
          <HeadTitle role={{ agentName: validNick(preferred.trim()) ? preferred.trim() : "", name }} agent={agent} decor={decor} />
        </Head>
      }
    >
      {/* Typed into at once with a keyboard; a touch screen's keyboard not brought up (docs/前端设计规范.md "打开表单不弹输入法"). */}
      <ReservedName value="" autoFocus={fine()} onChange={(v) => (setPreferred(v), setNameErr(""))} enter={() => void create()} error={nameErr} />
      {!decor && <AgentPick agent={agent} kinds={kinds} kindName={kindName} set={(a) => (setAgent(a), setDraft({}))} />}
      {/* The effort shown as a start of it would run at: the one picked, else the level last picked for its model. */}
      {!decor && agent && (
        <Picks
          agent={agent}
          model={model}
          effort={effort || pickedEffort(asked, model)}
          loose={!effort}
          preset={preset}
          attach={attach}
          node={node}
          set={(p) => setDraft((d) => ({ ...d, ...p, ...(p.model !== undefined ? { effort: pickedEffort(asked, p.model) } : {}) }))}
        />
      )}
      <ColourPick value={color} set={setColor} />
      <FolderLine value={inFolder} folders={folders} onChange={setFolder} />
      {portrait.editor}
      {!decor && (
        <Behaviour
          persona={withPersona}
          label={
            <Line label={t("role.name")}>
              <NameIn value={typed} onChange={setTyped} enter={() => void create()} placeholder={t("role.labelNone")} />
            </Line>
          }
        >
          <div className="flex items-baseline gap-2 pb-1.5">
            <span className="min-w-0 flex-1 truncate text-xs text-ink-3">{t("profile.personaHint")}</span>
            <span className={cn("text-xs tabular-nums", [...persona].length > PersonaMax ? "text-err" : "text-ink-3")}>{`${[...persona].length}/${PersonaMax}`}</span>
          </div>
          <textarea
            aria-label={t("profile.persona")}
            value={persona}
            maxLength={PersonaMax}
            onChange={(e) => setPersona(e.target.value)}
            className="no-ring no-bar h-56 w-full min-w-0 resize-none overflow-y-auto rounded-md g-field px-3 py-2.5 text-sm leading-6 placeholder:text-ink-3"
          />
          {!node && <HostPersonas take={take} />}
        </Behaviour>
      )}
      <div className="mt-auto flex justify-end pt-6">
        <MainKey busy={busy} disabled={!ok} onClick={() => void create()} className="h-9 px-4 text-[15px]">
          {t("role.create")}
        </MainKey>
      </div>
    </Page>
  );
}
