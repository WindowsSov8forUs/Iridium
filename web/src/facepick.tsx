// A face, chosen (docs/channels.md "资料"): a picture uploaded, or none (kumo, 2026-12-08: no
// emoji, no colour). One row: what it is, what it looks like now, a key for each way.
// And a line of a card that is typed (Field: what it is called by, its intro).
// Used by 编辑资料 (chat/channel/edit.tsx) and this panel's own profile (profile.tsx).
import { ImagePlus, LoaderCircle, Trash2 } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import { t } from "./i18n";
import { errText, toast } from "./toast";
import { cn, IconKey } from "./ui";

/** A picture made small enough to send (kumo, 2026-11-16: the page shrinks it, never the user):
 *  within fit across and down (a background is kept at 720×270, a face at 128), then as WebP,
 *  lower in quality till it is under SEND (a data: URL in a JSON body the daemon reads up to
 *  1 MiB; base64 a third more). One already small enough goes as it is. */
const SEND = 700 << 10;
export async function shrink(f: Blob, fit = 1440): Promise<Blob> {
  const bmp = await createImageBitmap(f);
  const k = Math.min(1, fit / Math.max(bmp.width, bmp.height));
  if (k === 1 && f.size <= SEND) return (bmp.close(), f);
  const c = document.createElement("canvas");
  c.width = Math.max(1, Math.round(bmp.width * k));
  c.height = Math.max(1, Math.round(bmp.height * k));
  c.getContext("2d")!.drawImage(bmp, 0, 0, c.width, c.height);
  bmp.close();
  for (const q of [0.9, 0.8, 0.65, 0.5, 0.35]) {
    const b = await new Promise<Blob | null>((done) => c.toBlob(done, "image/webp", q));
    if (b && b.size <= SEND) return b;
  }
  throw new Error(t("profile.tooBig"));
}

export const asDataURL = (f: Blob) =>
  new Promise<string>((done, fail) => {
    const r = new FileReader();
    r.onload = () => done(String(r.result));
    r.onerror = () => fail(r.error);
    r.readAsDataURL(f);
  });

/** label: what it is (头像); preview: how it looks now; set: the value given, as the daemon takes
 *  it (a data: URL, "" for none), saved at once. upload: a picture chosen goes there instead (a
 *  face: cropped first, as the face itself does). big: its line as a large page's (roleboard.tsx),
 *  its words larger. A picture or none (kumo, 2026-12-08: no emoji, no colour; one kept from
 *  before is drawn as it is). */
export function FacePick({ label, preview, set, disabled, upload, big, fileRef }: { fileRef?: RefObject<HTMLInputElement|null>; label: string; preview: ReactNode; set: (v: string) => Promise<unknown>; disabled?: boolean; upload?: (f: File) => void; big?: boolean }) {
  const [busy, setBusy] = useState(false);
  const localFile = useRef<HTMLInputElement>(null);
  const file = fileRef ?? localFile;
  const give = async (v: string) => {
    if (busy) return;
    setBusy(true);
    try {
      await set(v);
    } catch (e) {
      toast(t("err.action"), { error: true, description: errText(e) });
    } finally {
      setBusy(false);
    }
  };
  const off = disabled || busy;
  return (
    <div className={cn("flex items-center gap-2 py-1", big ? "min-h-12" : "min-h-10")}>
      <span className={cn("min-w-0 flex-1 truncate", big ? "text-[15px]" : "text-sm")}>{label}</span>
      <span className="relative mr-1 grid shrink-0 place-items-center">
        {preview}
        {busy && (
          <span className="g-fade absolute inset-0 grid place-items-center rounded-[inherit] bg-paper/70">
            <LoaderCircle size={14} className="animate-spin text-ink-2" />
          </span>
        )}
      </span>
      <input
        ref={file}
        type="file"
        accept="image/png,image/jpeg,image/webp"
        hidden
        onChange={(e) => {
          const f = e.target.files?.[0];
          e.target.value = "";
          if (!f) return;
          if (upload) return upload(f);
          void shrink(f)
            .then(asDataURL).then(give, (err) => toast(t("err.action"), { error: true, description: errText(err) }));
        }}
      />
      <span className="flex shrink-0 items-center gap-0.5">
        <IconKey label={t("profile.upload")} disabled={off} onClick={() => file.current?.click()} className="size-7">
          <ImagePlus size={15} />
        </IconKey>
        <IconKey label={t("profile.remove")} disabled={off} onClick={() => void give("")} className="size-7">
          <Trash2 size={15} />
        </IconKey>
      </span>
    </div>
  );
}

const INPUT = "no-ring w-full min-w-0 rounded-md g-field px-2.5 text-base placeholder:text-ink-3";

/** A line of the card, typed: saved as it is left (Enter leaves it), Esc puts back what it was.
 *  bad: why what is typed cannot be saved ("": it can; blank: it cannot, and nothing is said);
 *  count: how many of max are used; explain: a refusal in the page's words. */
export function Field({ label, value, placeholder, max, multi, count, bad, save, explain = errText }: { label: string; value: string; placeholder?: string; max: number; multi?: boolean; count?: boolean; bad?: (v: string) => string; save: (v: string) => Promise<unknown>; explain?: (e: unknown) => string }) {
  const [draft, setDraft] = useState(value);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const focused = useRef(false);
  // What the daemon has now, unless it is being typed over.
  useEffect(() => {
    if (!focused.current) setDraft(value);
  }, [value]);
  const why = bad?.(draft).trim() ?? "";
  const leave = async () => {
    focused.current = false;
    if (draft === value || busy) return;
    if (bad?.(draft)) return why ? undefined : setDraft(value);
    setBusy(true);
    try {
      await save(draft);
      setError("");
    } catch (e) {
      setError(explain(e));
    } finally {
      setBusy(false);
    }
  };
  const keys = (e: React.KeyboardEvent<HTMLElement>) => {
    if (e.nativeEvent.isComposing || e.keyCode === 229) return;
    if (e.key === "Enter") (e.preventDefault(), (e.currentTarget as HTMLElement).blur());
    // Its own Esc: the card or the settings it is in stays open.
    if (e.key === "Escape") (e.preventDefault(), e.stopPropagation(), setDraft(value), setError(""), requestAnimationFrame(() => (e.target as HTMLElement).blur()));
  };
  const common = {
    "aria-label": label,
    value: draft,
    placeholder,
    maxLength: max,
    onFocus: () => void (focused.current = true),
    onBlur: () => void leave(),
    onKeyDown: keys,
  };
  const n = [...draft].length;
  return (
    <div className="flex flex-col gap-1.5 py-1.5">
      <div className="flex items-baseline gap-2">
        <span className="min-w-0 flex-1 truncate text-sm">{label}</span>
        {busy && <LoaderCircle size={12} className="animate-spin self-center text-ink-3" />}
        {count && <span className={cn("text-xs tabular-nums", n > max ? "text-err" : "text-ink-3")}>{`${n}/${max}`}</span>}
      </div>
      {multi ? (
        <textarea {...common} rows={2} onChange={(e) => (setDraft(e.target.value.replace(/\n/g, " ")), setError(""))} className={cn(INPUT, "field-sizing-content max-h-40 min-h-[3.25rem] resize-none py-1.5 leading-5")} />
      ) : (
        <input {...common} onChange={(e) => (setDraft(e.target.value), setError(""))} className={cn(INPUT, "h-8 pointer-coarse:h-10")} />
      )}
      {(why || error) && <p className="m-0 px-0.5 text-xs text-err">{why || error}</p>}
    </div>
  );
}
