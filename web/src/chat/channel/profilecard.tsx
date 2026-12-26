// The card a face or an @name opens (docs/channels.md "资料"; the user, 2026-11-16): one
// for people, agents and apps. A banner (its face, large and out of focus: no background of its
// own, kumo 2026-11-25), the face on
// the banner's lower edge, then what it is called, what it runs as and its state, its intro (a
// person's signature), its keys.
import { Camera, ChevronLeft, PencilLine } from "lucide-react";
import { FaceGlow } from "../../glow";
import { api, ApiError } from "../../api/client";
import type { Color, Me } from "../../api/types.gen";
import { faultOf } from "../../faults";
import { useQueryClient } from "@tanstack/react-query";
import { useQuery } from "../../api/query";
import { useEffect, useRef, useState, type ComponentProps, type ReactNode } from "react";
import { t } from "../../i18n";
import { ahead, useAhead } from "../../prefetch";
import { Crop } from "../../profile";
import type { NodeInfo } from "../../node";
import { NodeChip, oldText } from "../../nodebadge";
import { useCarried } from "../../store";
import { errText, toast } from "../../toast";
import { CardAvatar, cn, IconKey, Tip } from "../../ui";
import { cardQ } from "./gate";

/** The popover a card is in: no padding of its own (the banner goes edge to edge). */
export const CARD_POP = "w-[min(calc(320px*var(--s)),calc(100vw-16px))] overflow-hidden p-0";

/** A member's card as the daemon has it (GET members/{who}): asked again as any card changes
 *  (the carried "cards"). who: its ID (who.ts). */
export function useCard(who: string) {
  // Again as any card changes (its name, face): "cards", not only "avatars".
  const seq = useCarried<number>("cards");
  const qc = useQueryClient();
  const q = useQuery(cardQ(who));
  const first = useRef(true);
  useEffect(() => {
    if (first.current) return void (first.current = false);
    void qc.invalidateQueries({ queryKey: cardQ(who).queryKey });
  }, [seq, who, qc]);
  return q.data;
}

/** A key of the card. tone: its colour (a removal asked again, red). ahead: what the page it turns
 *  the card into draws, fetched as the card opens and as the key is pointed at (prefetch.ts). */
export type CardKey = { icon: ReactNode; label: string; content?: ReactNode; ariaLabel?: string; run: () => void; disabled?: boolean; tone?: string; key?: string; ahead?: () => void; solid?: boolean };

/** Inline face editor on a card: clicking the foreground face changes it while keeping FaceGlow static. */
export type FaceEdit = { label: string; onClick: () => void; extra?: ReactNode; camera?: boolean };

/** Inline name editor shared across GroupCard, AgentCard, ChannelCard, and self PersonCard:
 *  renders the display label with a subtle pencil trigger; clicking opens an inline input
 *  (Enter/blur saves, Escape cancels). */
export function InlineName({
  value,
  display,
  label,
  max,
  placeholder,
  validate,
  save,
  explain = errText,
  allowEmpty = false,
}: {
  value: string;
  display?: ReactNode;
  label: string;
  max: number;
  placeholder?: string;
  validate?: (v: string) => string;
  save: (next: string) => Promise<unknown>;
  explain?: (e: unknown) => string;
  allowEmpty?: boolean;
}) {
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(value);
  const [saving, setSaving] = useState(false);
  const guard = useRef<"idle" | "saving" | "cancelled">("idle");

  const commit = async () => {
    if (guard.current !== "idle") return;
    const next = draft.trim();
    if ((!allowEmpty && !next) || next === value) {
      setEditing(false);
      return;
    }
    const why = validate?.(next) ?? "";
    if (why) {
      toast(t("err.rename"), { error: true, description: why });
      return;
    }
    guard.current = "saving";
    setSaving(true);
    try {
      await save(next);
      setEditing(false);
    } catch (e) {
      toast(t("err.rename"), { error: true, description: explain(e) });
      guard.current = "idle";
    } finally {
      setSaving(false);
    }
  };

  if (editing) {
    return (
      <input
        autoFocus
        aria-label={label}
        value={draft}
        placeholder={placeholder}
        maxLength={max}
        disabled={saving}
        onFocus={(e) => e.currentTarget.select()}
        onChange={(e) => setDraft(e.target.value)}
        onBlur={() => void commit()}
        onKeyDown={(e) => {
          if (e.nativeEvent.isComposing || e.keyCode === 229) return;
          if (e.key === "Enter") {
            e.preventDefault();
            void commit();
          } else if (e.key === "Escape") {
            e.preventDefault();
            e.stopPropagation();
            guard.current = "cancelled";
            setEditing(false);
          }
        }}
        className="no-ring g-field h-7 w-full min-w-0 rounded-md px-1.5 text-md font-semibold text-ink placeholder:font-normal placeholder:text-ink-4"
      />
    );
  }

  return (
    <button
      type="button"
      aria-label={t("menu.rename")}
      onClick={() => {
        guard.current = "idle";
        setDraft(value);
        setEditing(true);
      }}
      className="group g-press -mx-1.5 flex max-w-full min-w-0 cursor-pointer items-center gap-1.5 rounded-md px-1.5 text-left outline-none hover:g-picked focus-visible:g-picked"
    >
      <span className="min-w-0 [overflow-wrap:anywhere]">{display ?? value}</span>
      <PencilLine
        size={13}
        aria-hidden
        className="shrink-0 text-ink-3 opacity-55 transition-opacity duration-(--dur-1) group-hover:opacity-100 group-focus-visible:opacity-100 pointer-coarse:opacity-100"
      />
    </button>
  );
}

/** who: whose card it is (a person's or an agent's ID), its packs drawn on it. channel: a channel's card, its face and ring the channels' shape (faceshape.ts). face: 56
 *  across, round; faceEdit: a press on the face opens the picker, with an optional action
 *  beside it; glow: the banner in its main
 *  colour (false: a face of none, as a command's: its name's, FaceGlow). title: the name
 *  as drawn, where it is more than its words (an agent's under its colour's stroke); color: its
 *  colour tag, the banner's colour (FaceGlow). sub: the line under the name (what an agent runs as, a person's
 *  app); state: the line after it (an agent's lamp and state). node: the Iridium it is of, where not this one:
 *  its chip after the name (kumo, 2026-12-22), and under it whether its version is refused. more: what else it shows, before
 *  its keys; after: under that (a script's runs, script.tsx); its keys always last, at the bottom (kumo, 2026-12-08). */
export function ProfileCard({ who, node, channel, face, faceEdit, glow = true, name, title, color, sub, state, note, keys, more, after, back }: { who?: string; node?: NodeInfo; channel?: boolean; face: ReactNode; faceEdit?: FaceEdit; glow?: boolean; name: string; title?: ReactNode; color?: Color; sub?: ReactNode; state?: ReactNode; note?: string; keys: CardKey[]; more?: ReactNode; after?: ReactNode; back?: () => void }) {
  const aheads = keys.flatMap((k) => (k.ahead ? [k.ahead] : []));
  useAhead(aheads.length ? () => aheads.forEach((f) => f()) : undefined, [aheads.length]);
  return (
    <div data-glow="" className={cn("flex flex-col", channel && "face-c")}>
      <div className="relative h-19 shrink-0 overflow-hidden border-b border-edge">
        <FaceGlow seed={name} color={color} who={who} />
        {back && (
          <IconKey label={t("nav.back")} onClick={back} tipSide="bottom" className="absolute top-2 left-2 z-10 size-7 pointer-coarse:size-9">
            <ChevronLeft size={16} />
          </IconKey>
        )}
      </div>
      <div className="flex flex-col px-3.5 pb-3.5">
        {/* On the banner's lower edge, ringed in the card's ground. The words under it set in as far as the rows below (ROW's px-2; kumo, 2026-12-08). */}
        {faceEdit ? (
          <div className="relative -mt-8 flex items-end justify-between gap-2">
            <Tip label={faceEdit.label}>
              <CardAvatar
                aria-label={faceEdit.label}
                onClick={faceEdit.onClick}
                className="g-press relative grid size-15.5 shrink-0 cursor-pointer place-items-center rounded-face bg-paper shadow-[0_1px_3px_var(--edge)] outline-none focus-visible:ring-2 focus-visible:ring-ink/25"
              >
                <span data-glow-face={glow ? "" : undefined} className="relative grid size-14 place-items-center rounded-face">
                  {face}
                </span>
                {faceEdit.camera !== false && (
                  <span
                    aria-hidden
                    className="g-disc pointer-events-none absolute -right-0.5 -bottom-0.5 hidden size-5 place-items-center rounded-full text-ink-2 pointer-coarse:grid"
                  >
                    <Camera size={11} strokeWidth={2} />
                  </span>
                )}
              </CardAvatar>
            </Tip>
            {faceEdit.extra}
          </div>
        ) : (
          <span data-glow-face={glow ? "" : undefined} className="relative -mt-8 grid size-15.5 shrink-0 place-items-center rounded-face bg-paper shadow-[0_1px_3px_var(--edge)]">{face}</span>
        )}
        <span className="mt-2 flex min-w-0 items-center gap-2.5 px-2 text-md leading-6 font-semibold">
          {title ?? <span className="min-w-0 [overflow-wrap:anywhere]">{name}</span>}
          <NodeChip node={node} />
        </span>
        {(sub || state || node?.old) && (
          <span className="flex min-w-0 flex-wrap items-center gap-x-2 px-2 text-xs leading-5 text-ink-3">
            {sub && <span className="min-w-0 truncate">{sub}</span>}
            {state && <span className="flex shrink-0 items-center gap-1.5">{state}</span>}
            {node?.old && <span className="text-err">{oldText(node.old)}</span>}
          </span>
        )}
        {/* What comes after the card is shown (a person's signature) slides open, pushing nothing at once. */}
        <div className="g-reveal" data-open={note ? "" : undefined}>
          <div className="min-h-0 overflow-hidden">
            <p className="m-0 px-2 pt-2 text-sm leading-5 whitespace-pre-wrap text-ink-2 [overflow-wrap:anywhere]">{note}</p>
          </div>
        </div>
        {more}
        {after}
        {keys.length > 0 && <Keys keys={keys} />}
      </div>
    </div>
  );
}

/** The card with its name and face changed in place (one's own, a bot's; the small panel,
 *  settings.tsx): the face pressed picks a picture, cropped in the card's place. save: what
 *  changed, explain: why it was refused. */
export function EditCard({ save, max, explain, ...card }: Omit<ComponentProps<typeof ProfileCard>, "faceEdit" | "title"> & { save: (p: { name?: string; avatar?: Blob }) => Promise<unknown>; max: number; explain?: (e: unknown) => string }) {
  const [picture, setPicture] = useState<string>();
  const file = useRef<HTMLInputElement>(null);
  useEffect(
    () => () => {
      if (picture) URL.revokeObjectURL(picture);
    },
    [picture],
  );
  if (picture)
    return (
      <div className="g-slide p-3.5">
        <Crop
          src={picture}
          onCancel={() => setPicture(undefined)}
          onDone={(avatar) =>
            void save({ avatar }).then(
              () => setPicture(undefined),
              (e) => toast(t("me.avatar"), { error: true, description: (explain ?? errText)(e) }),
            )
          }
        />
      </div>
    );
  return (
    <>
      <input
        hidden
        ref={file}
        type="file"
        accept="image/png,image/jpeg,image/webp"
        onChange={(e) => {
          const f = e.target.files?.[0];
          e.target.value = "";
          if (f) setPicture(URL.createObjectURL(f));
        }}
      />
      <ProfileCard
        {...card}
        faceEdit={{ label: t("profile.avatarChange"), onClick: () => file.current?.click() }}
        title={<InlineName value={card.name} label={t("profile.name")} max={max} save={(name) => save({ name })} explain={explain} />}
      />
    </>
  );
}

/** One's own name and face written (PATCH internal/profile), told to the page. */
export function useSaveMe() {
  const qc = useQueryClient();
  return async (p: { name?: string; avatar?: Blob }) => {
    const next = await api.profile(p);
    qc.setQueryData<Me>(["me"], (me) => me && { ...me, name: next.name, avatar: next.avatar });
    void qc.invalidateQueries({ queryKey: ["apps"] });
    void qc.invalidateQueries({ queryKey: ["card"] });
  };
}

/** Why one's own name or face was not taken. */
export const selfNameError = (e: unknown) => {
  if (e instanceof ApiError) {
    const code = (e.body as { nameError?: string } | undefined)?.nameError;
    if (code) return code === "taken" ? t("me.nameTaken") : t("me.nameBad");
    if (faultOf(e) === "built_in") return t("me.localOnly");
  }
  return errText(e);
};

/** One's own name and face may be changed: not this machine's own way in as no one. */
export const editsSelf = (me?: Me | null) => !!me && (!me.local || !!me.login);

/** A card's keys: the width of the card's column, sharing it equally; the main one solid, ink on
 *  paper turned round (kumo, 2026-12-22), the others at rest no ground and no line between (kumo,
 *  2026-12-08), pointed at, lit (g-picked). One row, however many (kumo, 2026-12-05); more than
 *  three, their marks alone, named to a reader. */
function Keys({ keys }: { keys: CardKey[] }) {
  return (
    <div className="mt-3.5 flex gap-1">
      {keys.map((k) => (
        <button
          key={k.key ?? k.label}
          type="button"
          aria-label={k.ariaLabel}
          disabled={k.disabled}
          onClick={k.run}
          {...(k.ahead ? ahead(k.ahead) : {})}
          className={cn(
            "g-press group/key flex h-9 min-w-0 flex-1 items-center justify-center gap-1.5 rounded-lg px-2 text-sm outline-none transition-[background-color,box-shadow] duration-(--dur-2) disabled:opacity-50 pointer-coarse:h-11",
            k.solid ? "bg-ink text-paper hover:bg-ink/85" : cn(k.tone ?? "text-ink-2", "hover:g-picked hover:text-ink focus-visible:g-picked focus-visible:text-ink"),
          )}
        >
          <span className={cn("shrink-0", k.solid ? "text-paper" : (k.tone ?? "text-ink-3 group-hover/key:text-ink-2"))}>{k.icon}</span>
          <span className={cn("truncate", keys.length > 3 && "sr-only")}>{k.content ?? k.label}</span>
        </button>
      ))}
    </div>
  );
}
