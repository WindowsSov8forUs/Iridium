// Who 聊天记录 (chatlogpanel.tsx) may be narrowed by: a row going sideways under the kinds, and, for
// many, all of them at once on the panel's next page (kumo, 2027-01-02: both). One pressed is picked
// at once in either.
import { Check, ChevronLeft, Search, UsersRound, X } from "lucide-react";
import { memo, useEffect, useRef, useState } from "react";
import type { Agent } from "../../api/types.gen";
import { t } from "../../i18n";
import { PagedRow } from "../../pagedrow";
import { agentName, cn, Logo, usePhone } from "../../ui";
import { isAgent } from "../../who";
import { bareModel } from "../choices";
import { flip, narrow, type Who } from "./chatlog";
import { MemberFace } from "./face";

/** model: an agent's, in short; runs: what it runs as in full, which it may be looked for by too. */
export type Person = Who & { model?: string; runs?: string };
export const runsOf = (m: { agent?: Agent; name?: string; model?: string; effort?: string }) => ({ model: bareModel(m.name || m.model || "", agentName(m.agent!), m.effort), runs: [m.name, m.model].filter(Boolean).join(" ") });

/** One no longer of the channel: its face by its session, its kind not told (said.tsx Face, the same). */
export const WhoFace = ({ w, size }: { w: Who; size: number }) => <MemberFace member={w.id} name={w.name} agent={w.agent ?? (isAgent(w.id) ? "claude" : undefined)} node={w.node} avatar={w.avatar} size={size} />;

/** A key that picks: picked, ink with paper's words on it, told at a glance from those that are
 *  not (kumo, 2027-01-02: the white card was not seen on the panel's white). */
export const PICK = "group g-press flex items-center rounded-md outline-none select-none not-aria-pressed:hover:g-picked not-aria-pressed:focus-visible:g-picked aria-pressed:bg-ink aria-pressed:text-on-ink aria-pressed:focus-visible:opacity-85";
const PRESS = cn(PICK, "text-left");
/** An agent's mark on such a key: one drawn in ink turns with it. */
const MARK = "group-aria-pressed:text-on-ink";
const TWO = cn(PRESS, "h-9 max-w-[calc(136px*var(--s))] shrink-0 gap-1.5 pr-2 pl-1.5 pointer-coarse:h-10");
const Lines = ({ name, under }: { name: string; under?: string }) => (
  <span className="block min-w-0 flex-1 leading-tight">
    <span className="block truncate text-sm text-ink group-aria-pressed:text-on-ink">{name}</span>
    {under && <span className="block truncate text-xs text-ink-3 group-aria-pressed:text-on-ink/65">{under}</span>}
  </span>
);

/** Those of people the words typed name, by themselves or what they run as; the models so named,
 *  each with all who run it. No words: nothing is looked for. */
function look(people: Person[], typed: string) {
  const words = typed.trim().toLowerCase().split(/\s+/).filter(Boolean);
  const named = (s: string) => words.length > 0 && words.every((w) => s.toLowerCase().includes(w));
  return { looked: words.length > 0, hits: people.filter((p) => named(`${p.name} ${p.runs ?? ""}`)), models: modelsOf(people.filter((p) => named(p.runs ?? ""))) };
}
function modelsOf(people: Person[]) {
  const models = new Map<string, Person[]>();
  for (const p of people) if (p.model) models.set(p.model, [...(models.get(p.model) ?? []), p]);
  return [...models];
}

/** All who run a model, picked together or let go. */
const allOn = (by: string[], of: Person[]) => of.every((p) => by.includes(p.id));
const flipAll = (by: string[], of: Person[]) => (allOn(by, of) ? by.filter((id) => !of.some((p) => p.id === id)) : [...new Set([...by, ...of.map((p) => p.id)])]);

/** Each a face with a name over its model, those of lead first. While words are typed that name some
 *  of them or a model, those alone, models first (kumo, 2027-01-02): one pressed is picked, the
 *  words, used up, go (done). Those picked stay to be let go. More than are seen at once: at its
 *  end a key to all of them (all, with the words looking for them). */
export const People = memo(function People({ people, by, lead, typed, done, all }: { people: Person[]; by: string[]; lead: string[]; typed: string; done: () => void; all: (typed: string) => void }) {
  const phone = usePhone();
  const { hits, models } = look(people, typed);
  const found = hits.length > 0;
  const shown = found ? [...hits, ...people.filter((p) => by.includes(p.id) && !hits.includes(p))] : [...people.filter((p) => lead.includes(p.id)), ...people.filter((p) => !lead.includes(p.id))];
  return (
    <div className="mx-1 flex min-w-0 shrink-0 items-center">
      <PagedRow key={found ? "found" : lead.join()} tall className="min-w-0 flex-1" row="gap-1 px-1.5 py-1" labels={{ back: t("row.back"), on: t("row.on") }}>
        {found && models.map(([model, of]) => (
          <button key={`model ${model}`} type="button" aria-pressed={allOn(by, of)} onClick={() => (narrow({ by: flipAll(by, of) }), done())} className={TWO}>
            <span className="grid size-5.5 shrink-0 place-items-center"><Logo agent={of[0]!.agent!} size={18} className={MARK} /></span>
            <Lines name={model} under={t("log.agents", { n: of.length })} />
          </button>
        ))}
        {shown.map((p) => (
          <button key={p.id} type="button" aria-pressed={by.includes(p.id)} onClick={() => (narrow({ by: flip(by, p.id) }), found && hits.includes(p) && done())} className={TWO}>
            <WhoFace w={p} size={22} />
            <Lines name={p.name} under={p.model} />
          </button>
        ))}
      </PagedRow>
      {people.length > (phone ? 3 : 5) && (
        <button type="button" data-log-people="" aria-label={`${t("log.who")} · ${people.length}`} title={t("log.who")} onClick={() => all(found ? typed : "")} className={cn(PRESS, "mr-1 h-9 w-9 shrink-0 flex-col justify-center gap-0.5 text-ink-2 hover:text-ink pointer-coarse:h-10 pointer-coarse:w-10")}>
          <UsersRound size={15} aria-hidden />
          <span className="text-xs leading-none tabular-nums">{people.length}</span>
        </button>
      )}
    </div>
  );
});

/** All of them, on the panel's next page: looked for by name or model; each model, which picks all
 *  who run it; under those everyone, by model, people last. first: the words it opens with. */
export function PeoplePage({ people, by, count, first, out, back }: { people: Person[]; by: string[]; count?: number; first: string; out: boolean; back: () => void }) {
  const phone = usePhone();
  const [typed, setTyped] = useState(first);
  const field = useRef<HTMLInputElement>(null);
  // It comes in from the side: never scrolled to.
  useEffect(() => void (!phone && field.current?.focus({ preventScroll: true })), []);
  const { looked, hits } = look(people, typed);
  const shown = looked ? hits : people;
  const models = modelsOf(shown).sort((a, b) => b[1].length - a[1].length);
  const rows = [...models.flatMap(([, of]) => of), ...shown.filter((p) => !p.model)];
  return (
    <div
      data-page={out ? "gone" : "top"}
      inert={out || undefined}
      onKeyDown={(e) => e.key === "Escape" && !e.nativeEvent.isComposing && (e.stopPropagation(), back())}
      className="g-page absolute inset-0 flex flex-col"
    >
      <div className="flex shrink-0 items-center gap-1 px-2 pt-2">
        <button type="button" onClick={back} className="g-press flex h-8 items-center gap-1 rounded-md pr-2.5 pl-1.5 text-sm text-ink-2 outline-none hover:g-picked hover:text-ink focus-visible:g-picked pointer-coarse:h-9">
          <ChevronLeft size={15} aria-hidden />
          {t("nav.back")}
        </button>
        <span className="min-w-0 flex-1 truncate pr-1 text-right text-xs text-ink-3 tabular-nums">{[by.length > 0 && t("log.picked", { n: by.length }), count !== undefined && t("log.count", { n: count })].filter(Boolean).join(" · ")}</span>
        {by.length > 0 && (
          <button type="button" onClick={() => narrow({ by: [] })} className="g-press h-8 shrink-0 rounded-md px-2 text-sm text-ink-2 outline-none hover:g-picked hover:text-ink focus-visible:g-picked pointer-coarse:h-9">
            {t("log.clear")}
          </button>
        )}
      </div>
      <label className="g-field mx-2 my-1 flex h-8 shrink-0 items-center gap-2 rounded-md px-2.5 text-ink-3 pointer-coarse:h-9">
        <Search size={15} aria-hidden className="shrink-0" />
        <input ref={field} type="text" value={typed} onChange={(e) => setTyped(e.target.value)} placeholder={t("log.whoSearch")} aria-label={t("log.whoSearch")} autoCapitalize="none" autoCorrect="off" spellCheck={false} className="no-ring min-w-0 flex-1 bg-transparent text-base text-ink outline-none placeholder:text-ink-3" />
        {typed && (
          <button type="button" aria-label={t("log.clear")} onClick={() => (setTyped(""), field.current?.focus())} className="g-press -mr-1 grid size-6 shrink-0 place-items-center rounded-sm hover:text-ink">
            <X size={14} />
          </button>
        )}
      </label>
      <div className="no-bar min-h-0 flex-1 overflow-y-auto overscroll-contain px-2.5 pt-1 pb-2">
        {!shown.length && <p className="g-fade m-0 py-20 text-center text-sm text-ink-3">{t("log.noWho")}</p>}
        {models.length > 0 && (
          <div className="mb-2 flex flex-wrap gap-1">
            {models.map(([model, of]) => (
              <button key={model} type="button" aria-pressed={allOn(by, of)} title={t("log.agents", { n: of.length })} onClick={() => narrow({ by: flipAll(by, of) })} className={cn(PRESS, "h-7 max-w-full gap-1.5 px-2 text-sm not-aria-pressed:text-ink-2 pointer-coarse:h-8.5")}>
                <Logo agent={of[0]!.agent!} size={14} className={MARK} />
                <span className="truncate">{model}</span>
                <span className="text-xs text-ink-3 tabular-nums group-aria-pressed:text-on-ink/65">{of.length}</span>
              </button>
            ))}
          </div>
        )}
        <div className="grid grid-cols-3 gap-1 phone:grid-cols-2">
          {rows.map((p) => {
            const on = by.includes(p.id);
            return (
              <button key={p.id} type="button" aria-pressed={on} onClick={() => narrow({ by: flip(by, p.id) })} className={cn(PRESS, "h-10 min-w-0 gap-2 px-2 pointer-coarse:h-11")}>
                <WhoFace w={p} size={24} />
                <Lines name={p.name} under={p.model} />
                {on && <Check size={14} aria-hidden className="shrink-0" />}
              </button>
            );
          })}
        </div>
      </div>
    </div>
  );
}
