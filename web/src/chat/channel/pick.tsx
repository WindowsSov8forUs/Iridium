// The model menu of an agent before it is started (invite.tsx): its kind's models and efforts,
// and dsh's presets. They pop at once (kumo, 2026-11-15: not looked up as the menu opens): asked
// for as the members' menu opens (prefetchChoices), kept in this browser for the next visit, and
// the server answers with what it kept (../choices.ts).
import { useQueryClient } from "@tanstack/react-query";
import { useQuery } from "../../api/query";
import { Check } from "lucide-react";
import type { Agent, Model, Preset } from "../../api/types.gen";
import { t, useLang } from "../../i18n";
import { cn } from "../../ui";
import { choicesQ, notePicked, type At } from "../choices";
import { featKeys, ModelList, modelView, nextPick, presetName, startKeys } from "../meters";

export { choicesQ, draftDefault, intendChoices, prefetchChoices } from "../choices";

/** models with def first; listed in groups (dsh's providers), its group first, def at its head. */
export function defaultFirst(models: Model[], def?: Model): Model[] {
  if (!def || !models.includes(def)) return models;
  const mates = models.filter((m) => m !== def && !!def.group && m.group === def.group);
  return [def, ...mates, ...models.filter((m) => m !== def && !mates.includes(m))];
}

/** What a draft's menu sets: its model, effort, preset, and the key it starts with pressed
 *  (attach: one button's id of AgentChoices.attached, "" none). */
export type Draft = { model?: string; effort?: string; preset?: string; attach?: string };

/** The start picker's parts for an agent not yet started, apart (kumo, 2026-12-08: a role's page
 *  puts each on a line of its own, DraftModels all in one menu): its kind's models where it would
 *  run, else those the page knows, the one it runs when given none first, ticked while model is ""
 *  (pickModel: set, the literal "default" alias as ""); the effort's levels and the level (v); dsh's
 *  presets and the one in use (now; setPreset: the default as "", a pick not for the new one let
 *  go); at the effort track's right the key it may start with (Claude's UltraCode, OMD's Ultra), as
 *  a session's: a press the next of its modes (attach). set may say whether a change was taken
 *  (a role's page saves each, roleboard.tsx): a level not taken, the slider goes back. */
export function useDraft({ agent, at, model, effort, preset, attach, set, preferred }: { agent: Agent; at: At; model: string; effort: string; preset?: string; attach: string; set: (p: Draft) => void | Promise<boolean>; preferred?: string }) {
  const lang = useLang();
  const qc = useQueryClient();
  const asked = useQuery(choicesQ(agent, at)).data;
  const known = asked?.models.length ? asked.models : undefined;
  const effective = model || preferred || "";
  const v = modelView({ agent, models: known, efforts: asked?.efforts, pick: effective, model: effective, effort, ran: asked?.ran });
  const lead = (preferred ? v.models.find((m) => m.value === preferred || m.resolved === preferred) : undefined) ?? v.def;
  const presets = asked?.presets?.presets ?? [];
  const now = preset || asked?.presets?.default || presets[0]?.id || "";
  // The key's buttons pressed by their ids: a key for some presets alone, off under another.
  const start = (p: string) => startKeys(asked?.attached, "effort", lang, attach, p, (id) => id);
  const { keys } = start(preset || asked?.presets?.default || "");
  const { feat, name, featKey, featTag } = featKeys(keys, () => {
    const next = nextPick(keys);
    if (next !== undefined) void set({ attach: next });
  });
  // A preset its pick is not for: the pick goes with it.
  const setPreset = (p: string) => void set({ preset: p === asked?.presets?.default ? "" : p, ...(attach && !start(p).fits ? { attach: "" } : {}) });
  return {
    asked,
    v,
    models: defaultFirst(v.models, lead),
    pickModel: (x: string) => void set({ model: x === "default" ? "" : x }),
    setEffort: async (e: string) => {
      if ((await set({ effort: e })) === false) return false;
      notePicked(qc, (at.login || agent) as Agent, v.value, e, asked);
      return true;
    },
    presets,
    now,
    setPreset,
    feat,
    name,
    featKey,
    featTag,
  };
}

/** dsh's presets, a row each, the one in use (now) ticked; picked in place (set). Under the
 *  models in DraftModels; a role's own block on its page (page: its words as that page's rows'). */
export function PresetList({ presets, now, set, page, className }: { presets: Preset[]; now: string; set: (id: string) => void; page?: boolean; className?: string }) {
  return (
    <div className={cn("flex shrink-0 flex-col", className)}>
      <div className={cn("truncate px-2.5 select-none", page ? "flex h-12 items-center text-[15px]" : "pb-0.5 text-xs text-ink-3")}>{t("composer.preset")}</div>
      {presets.map((p) => (
        <button key={p.id} type="button" aria-pressed={p.id === now} onClick={() => set(p.id)} className={cn("flex w-full cursor-default items-center gap-2.5 rounded-md px-2.5 text-left outline-none select-none hover:g-picked focus-visible:g-picked", page ? "h-9 text-[15px] text-ink-2 aria-pressed:text-ink pointer-coarse:h-10" : "h-8 text-base pointer-coarse:h-9")}>
          <span className="min-w-0 flex-1 truncate">{presetName(p.id, p)}</span>
          {p.id === now && <Check size={14} className="text-ink" />}
        </button>
      ))}
    </div>
  );
}

/** The model menu for an agent not yet started (invite.tsx): useDraft's parts in one menu, the
 *  models, dsh's presets, then the effort at their foot. */
export function DraftModels(props: { agent: Agent; at: At; model: string; effort: string; preset?: string; attach: string; set: (p: Draft) => void; preferred?: string }) {
  const d = useDraft(props);
  const presets = d.presets.length > 1 && <PresetList presets={d.presets} now={d.now} set={d.setPreset} />;
  if (!d.v.models.length && !presets) return null;
  return (
    <ModelList keepOpen bounded presets={presets} models={d.models} value={d.v.value} pickModel={d.pickModel} levels={d.v.levels} level={d.v.level} setEffort={d.setEffort} featKey={d.featKey} featTag={d.featTag} foot={!!d.feat} name={d.name} />
  );
}
