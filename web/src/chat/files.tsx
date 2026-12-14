// The files a message gives (plan "网页": [文件] `path` lines, attachments): a picture as a thumbnail (about 1024px) that opens the
// original, a video or a sound to play in place, anything else a card to download. A text file
// (Markdown, a table, code, plain text) pressed shows over the page, its download key beside; a PDF
// opens in a tab of its own (2026-11-12, preview.tsx). Only paths the server says the conversation
// named, and that exist, show; it serves them by the session.
import { Dialog } from "@base-ui/react/dialog";
import { Download, FileCode2, FileText, FileX2, LoaderCircle, Maximize2, X } from "lucide-react";
import { createContext, lazy, Suspense, useCallback, useContext, useState, type CSSProperties, type ReactElement, type ReactNode } from "react";
import { api } from "../api/client";
import { Copyable } from "./copyable";
import type { FileRef } from "../api/types.gen";
import { FileWindow } from "../file-window";
import { t } from "../i18n";
import { cn, IconKey, Tip } from "../ui";
import { LonePicture, spaceShuts, useGallery } from "./gallery";
import { HTMLPreview } from "./html-preview";
import { wantDiagrams } from "./diagram";
import { ahead } from "../prefetch";
import { knownPicDims, rememberPicDims } from "./picdims";
import { previewKind, type PreviewKind } from "./preview-lib";

const PreviewBody = lazy(() => import("./preview"));

export const size = (n: number) => (n < 1024 ? `${n} B` : n < 1 << 20 ? `${(n / 1024).toFixed(1)} KB` : n < 1 << 30 ? `${(n / (1 << 20)).toFixed(1)} MB` : `${(n / (1 << 30)).toFixed(2)} GB`);

/** The files a message names, as the server found them (Block.files): only those that exist. */
export function Files({ session, files }: { session: string; files: FileRef[] }) {
  if (!files.length) return null;
  return (
    <div className="flex w-full flex-col items-start gap-2">
      {files.map((f) => (
        <One key={f.ref} session={session} f={f} />
      ))}
    </div>
  );
}

export const CODE = /\.(tsx?|jsx?|go|rs|py|css|json|ya?ml|toml|sh|md)$/i;

function One({ session, f }: { session: string; f: FileRef }) {
  return (
    <Copyable copy={f.path || undefined}>
      <Bare session={session} f={f} />
    </Copyable>
  );
}

/** What a picture shows as: its thumbnail, but a GIF's own self, as the thumbnail keeps one frame
 *  (kumo, 2026-11-22: a GIF sent moves). */
export const shownAs = (session: string, f: FileRef, url: string) => (f.thumb && f.mime.split(";")[0] !== "image/gif" ? api.thumbURL(session, f.ref, 1024, f.mtime) : url);

function Bare({ session, f }: { session: string; f: FileRef }) {
  const url = api.fileURL(session, f.ref, false, f.mtime);
  const name = f.name;
  const [lost, onLost] = useLost(url);
  if (f.kind === "image") return <Picture src={shownAs(session, f, url)} full={url} name={name} w={f.w} h={f.h} />;
  if ((f.kind === "video" || f.kind === "audio") && lost) return <Missing name={name} why={lost} />;
  if (f.kind === "video") return <video controls preload="metadata" src={url} onError={onLost} style={{ aspectRatio: f.w && f.h ? `${f.w} / ${f.h}` : "16 / 9" }} className="block w-full max-w-120 rounded-lg shadow-[0_0_0_0.5px_var(--edge)]" aria-label={name} />;
  if (f.kind === "audio") return <audio controls preload="metadata" src={url} onError={onLost} className="w-full max-w-85" aria-label={name} />;
  return <FileCard name={name} detail={size(f.size)} href={api.fileURL(session, f.ref, true, f.mtime)} view={url} mime={f.mime} code={CODE.test(f.name)} />;
}

/** Why a file the server named does not come: its Iridium not connected (409), else not there
 *  (a file gone, a reference no longer known). */
export type Lost = "offline" | "gone";

/** What became of a file that did not load from url: asked once more for why, as an element is
 *  not told; given now (it came in between), loaded again once (again: its key, to load anew). */
export function useLost(url: string): [Lost | undefined, () => void, number] {
  const [lost, setLost] = useState<Lost>();
  const [again, setAgain] = useState(0);
  const onLost = useCallback(() => {
    if (url.startsWith("blob:")) return setLost("gone");
    void fetch(url, { cache: "no-store" }).then(
      (r) => {
        void r.body?.cancel();
        if (r.ok && !again) return setAgain(1);
        setLost(r.status === 409 ? "offline" : "gone");
      },
      () => setLost("offline"),
    );
  }, [url, again]);
  return [lost, onLost, again];
}

/** A file that is not there in its place: its name, why, as small as a file's card, no empty box
 *  the size it would have had. */
export function Missing({ name, why }: { name: string; why: Lost }) {
  return (
    <span role="img" aria-label={`${name} · ${t(why === "offline" ? "status.offline" : "msg.fileGone")}`} className="flex h-11 w-44 max-w-full items-center gap-2 rounded-lg px-2.5 text-left shadow-[0_0_0_0.5px_var(--edge)]">
      <FileX2 size={16} aria-hidden className="shrink-0 text-ink-4" />
      <span className="min-w-0">
        <span className="block truncate text-sm text-ink-3">{name}</span>
        <span className="block truncate text-xs text-ink-4">{t(why === "offline" ? "status.offline" : "msg.fileGone")}</span>
      </span>
    </span>
  );
}

/** The pictures sent from this page, by the path they were uploaded to: what the copy on this device
 *  shows (a blob URL) until the server's thumbnail has come, so a sent picture does not blink out. */
export const previews = new Map<string, string>();

/** An image that fades in once it has loaded (at once if it already has), over under if given.
 *  style: its aspect ratio, when known, so its place is kept before it loads. */
function Shown({ src, under, alt, width, height, className, style, onReady, onDims, onError }: { src: string; under?: string; alt: string; width?: number; height?: number; className: string; style?: CSSProperties; onReady?: () => void; onDims?: (w: number, h: number) => void; onError?: () => void }) {
  const [ready, setOne] = useState(false);
  const setReady = useCallback((v: boolean) => (setOne(v), v && onReady?.()), [onReady]);
  const note = useCallback(
    (el: HTMLImageElement | null) => {
      if (el?.complete && el.naturalWidth && el.naturalHeight) {
        onDims?.(el.naturalWidth, el.naturalHeight);
        setReady(true);
      }
    },
    [onDims, setReady],
  );
  return (
    <>
      {under && <img src={under} alt="" aria-hidden className={cn(className, "absolute inset-0 size-full")} />}
      <img
        ref={note}
        src={src}
        alt={alt}
        width={width}
        height={height}
        decoding="async"
        onLoad={(e) => {
          const el = e.currentTarget;
          if (el.naturalWidth && el.naturalHeight) onDims?.(el.naturalWidth, el.naturalHeight);
          setReady(true);
        }}
        onError={onError}
        style={style}
        className={cn(className, "relative transition-opacity duration-(--dur-2) ease-(--ease-out)", ready ? "opacity-100" : "opacity-0")}
      />
    </>
  );
}

/** Display dimensions and crop mode for an inline image preview. Normal aspect ratios keep their
 *  exact proportion up to maxW × maxH without upscaling; extreme tall/wide strips clamp to a
 *  readable box and crop the extreme ends (top for tall strips, centered for wide strips). */
export function pictureBox(w?: number, h?: number, maxW = 340, maxH = 420, minW = 140, minH = 84): { w: number; h: number; crop: "none" | "top" | "center" } | undefined {
  if (!w || !h || w <= 0 || h <= 0) return undefined;
  const k = Math.min(1, maxW / w, maxH / h);
  const fitW = Math.max(1, Math.round(w * k));
  const fitH = Math.max(1, Math.round(h * k));
  if (h / w > 2.8) {
    return { w: Math.min(maxW, Math.max(minW, fitW)), h: Math.min(maxH, Math.max(fitH, Math.min(h, maxH))), crop: "top" };
  }
  if (w / h > 3.2) {
    return { w: Math.min(maxW, Math.max(fitW, Math.min(w, maxW))), h: Math.min(maxH, Math.max(minH, fitH)), crop: "center" };
  }
  return { w: fitW, h: fitH, crop: "none" };
}

/** A picture: its thumbnail, opening the original over the page; small, in a row of files, as high
 *  as the composer's and its own shape, as it was there. under: what shows till it has come.
 *  w, h: its size as the server read it: its place is kept as it loads, the conversation does not
 *  move (a chat opened the first time, its pictures not yet in the cache). */
export function Picture({ src, full, name, under, w, h }: { src: string; full: string; name: string; under?: string; w?: number; h?: number }) {
  const [measured, setMeasured] = useState<{ w: number; h: number } | undefined>(() => (w && h ? undefined : knownPicDims(src)));
  const dims = w && h ? { w, h } : measured;
  const box = pictureBox(dims?.w, dims?.h);
  const boxStyle: CSSProperties | undefined = box ? { width: box.w, aspectRatio: `${box.w} / ${box.h}` } : undefined;
  const pos = box?.crop === "top" ? "object-top" : "object-center";
  const onDims = useCallback(
    (nw: number, nh: number) => {
      if (w && h) return;
      rememberPicDims(src, nw, nh);
      setMeasured((prev) => (prev && prev.w === nw && prev.h === nh ? prev : { w: nw, h: nh }));
    },
    [src, w, h],
  );
  // Not there (gone, or its reference no longer known): said so, not an empty box its size.
  const [lost, onLost, again] = useLost(src);
  if (lost) return <Missing name={name} why={lost} />;
  return (
    <Zoom full={full} name={name}>
      <button type="button" aria-label={`${name} · ${t("msg.openImage")}`} style={boxStyle} className={cn("g-press relative block max-w-full overflow-hidden rounded-lg shadow-[0_0_0_0.5px_var(--edge)]", !box && "w-fit")}>
        <Shown key={again} src={src} under={under} alt={name} width={box?.w} height={box?.h} onDims={onDims} onError={onLost} className={cn("block max-w-full object-cover", pos, box ? "size-full" : "max-h-105 max-w-85 min-h-14 min-w-20 h-auto w-auto")} />
      </button>
    </Zoom>
  );
}

/** children (a button) opens full over the page, fit to the window, to look closer (zoom.tsx), shut
 *  by a press beside it, Esc, Space or its key, or download. One of a conversation's pictures opens
 *  in its viewer, among the others (gallery.tsx); any other alone. */
export function Zoom({ full, name, children }: { full: string; name: string; children: ReactElement }) {
  const [open, setOpen] = useState(false);
  const gallery = useGallery();
  const change = (o: boolean) => {
    if (o && gallery?.open(full)) return;
    setOpen(o);
  };
  return (
    <LonePicture open={open} setOpen={change} full={full} name={name}>
      <Tip label={t("msg.openImage")}>
        <Dialog.Trigger render={children} />
      </Tip>
    </LonePicture>
  );
}

/** A file's preview key (previewKind): children inside, pressed it shows the file over the page,
 *  its download key beside; a PDF opens in a tab of its own. view: the file served inline, href:
 *  to download. */
export function Preview({ kind, name, view, href, className, label, tip, children }: { kind: PreviewKind; name: string; view: string; href: string; className?: string; label?: string; tip?: string; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const tipped = (key: ReactElement) => (tip ? <Tip label={tip}>{key}</Tip> : key);
  if (kind === "pdf")
    return tipped(
      <a href={view} target="_blank" rel="noopener noreferrer" aria-label={label} className={className}>
        {children}
      </a>,
    );
  return (
    <Dialog.Root open={open} onOpenChange={setOpen}>
      {tipped(
        <Dialog.Trigger aria-label={label} className={className} {...(kind === "mermaid" ? ahead(wantDiagrams) : {})}>
          {children}
        </Dialog.Trigger>,
      )}
      <FileWindow size="fit" onKeyDown={spaceShuts(() => setOpen(false))}>
        <div className="flex h-12 shrink-0 items-center gap-2 border-b border-edge pr-12 pl-4 pointer-coarse:h-13 pointer-coarse:pr-13">
          <Dialog.Title className="min-w-0 flex-1 truncate text-sm font-medium">{name}</Dialog.Title>
          <Tip label={t("msg.download")}>
            <a href={href} download={name} aria-label={t("msg.download")} className="g-press grid size-8 place-items-center rounded-full text-ink-2 hover:g-picked hover:text-ink">
              <Download size={15} />
            </a>
          </Tip>
        </div>
        <div className="no-bar min-h-0 flex-1 overflow-auto overscroll-contain">
          <Suspense
            fallback={
              <div className="grid min-h-40 place-items-center text-ink-3">
                <LoaderCircle size={18} className="animate-spin" />
              </div>
            }
          >
            <PreviewBody url={view} name={name} kind={kind} />
          </Suspense>
        </div>
      </FileWindow>
    </Dialog.Root>
  );
}

/** A file sent with your words, as its card was in the composer (as high as a session's beside it,
 *  mention.tsx MentionCard): its icon, its name, its size; pressed, its preview (view: served
 *  inline), or it downloads. No href: not yet landed. */
export function SentFile({ name, bytes, href, view, mime }: { name: string; bytes?: number; href?: string; view?: string; mime?: string }) {
  const Icon = CODE.test(name) ? FileCode2 : FileText;
  const body = (
    <>
      <Icon size={16} className="shrink-0 text-ink-3" />
      <span className="min-w-0">
        <span className="block truncate text-sm text-ink">{name}</span>
        {bytes !== undefined && <span className="block truncate text-xs text-ink-3 tabular-nums">{size(bytes)}</span>}
      </span>
    </>
  );
  const box = "flex h-11 w-44 max-w-full items-center gap-2 rounded-lg bg-paper/70 px-2.5 text-left shadow-[0_0_0_0.5px_var(--edge)]";
  if (!href) return <span className={box}>{body}</span>;
  const kind = view ? previewKind(name, mime) : undefined;
  if (kind && view)
    return (
      <Preview kind={kind} name={name} view={view} href={href} tip={t(kind === "pdf" ? "msg.openTab" : "msg.preview")} className={cn("g-press hover:bg-paper", box)}>
        {body}
      </Preview>
    );
  return (
    <Tip label={t("msg.download")}>
      <a href={href} download={name} className={cn("g-press hover:bg-paper", box)}>
        {body}
      </a>
    </Tip>
  );
}

/** A file to download: its name, its size, the download key. Spans, as it may stand in a paragraph
 *  (a reply's file link). view: the file served inline; one that previews (previewKind) shows
 *  pressed anywhere but its download key. */
export function FileCard({ name, detail, href, view, mime, code, onRemove, progress }: { name: string; detail: string; href?: string; view?: string; mime?: string; code?: boolean; onRemove?: () => void; progress?: number }) {
  const Icon = code ? FileCode2 : FileText;
  const kind = view && href ? previewKind(name, mime) : undefined;
  return (
    <span className={cn("relative my-1 flex w-full max-w-85 items-center gap-3 overflow-hidden rounded-lg py-2 pr-1.5 pl-3 shadow-[0_0_0_0.5px_var(--edge),0_0_0_1px_var(--edge)]", kind && "has-[>.peek:hover]:g-picked")}>
      {kind && view && href && (
        <Preview kind={kind} name={name} view={view} href={href} label={`${name} · ${t(kind === "pdf" ? "msg.openTab" : "msg.preview")}`} className="peek absolute inset-0 rounded-lg">
          {null}
        </Preview>
      )}
      <Icon size={20} className="shrink-0 text-ink-3" />
      <span className="block min-w-0 flex-1">
        <span className="block truncate text-sm">{name}</span>
        <span className="block text-xs text-ink-3 tabular-nums">{detail}</span>
      </span>
      {href && (
        <Tip label={t("msg.download")}>
          <a href={href} download={name} aria-label={t("msg.download")} className="g-press relative grid size-8 shrink-0 place-items-center rounded-md text-ink-2 hover:g-picked hover:text-ink pointer-coarse:size-10">
            <Download size={16} />
          </a>
        </Tip>
      )}
      {onRemove && (
        <IconKey label={t("composer.remove")} onClick={onRemove}>
          <X size={15} />
        </IconKey>
      )}
      {progress !== undefined && progress < 1 && <span className={cn("absolute bottom-0 left-0 h-0.5 origin-left bg-ink-3 transition-transform")} style={{ width: "100%", transform: `scaleX(${progress})` }} />}
    </span>
  );
}

/** The files a reply's links may name (docs/api.md "文件链接"), by id: its Block.files with a path
 *  ir:<id>. None while the reply is still being written (a draft). */
const Linkable = createContext<{ session: string; files: Map<string, FileRef> } | null>(null);

/** Gives the Markdown inside the files its links name. */
export function LinkFiles({ session, files, children }: { session: string; files: FileRef[]; children: ReactNode }) {
  const links = new Map(files.filter((f) => isLink(f)).map((f) => [f.ref, f]));
  return <Linkable.Provider value={{ session, files: links }}>{children}</Linkable.Provider>;
}

/** f is a file link's (ir:<id>), shown where the reply puts it, not under it. */
export const isLink = (f: FileRef) => f.path.startsWith("ir:");

/** A file link where the reply puts it: ![caption](ir:id) a picture, a video or a sound in place (any
 *  other file a card); [text](ir:id) a file in the line, to preview (previewKind) or download. Unknown: struck, its words
 *  kept; in a draft (no files yet) its words only. */
export function Linked({ id, label, inline }: { id: string; label: string; inline: boolean }) {
  const it = useContext(Linkable);
  const f = it?.files.get(id);
  if (!it) return <span className="text-ink-3">{label}</span>;
  if (!f)
    return (
      <Tip label={t("msg.fileGone")}>
        <span className="inline-flex items-baseline gap-1 text-ink-3 line-through decoration-ink-4">
          <FileX2 size={13} className="shrink-0 self-center" />
          {label || id}
        </span>
      </Tip>
    );
  if (!inline && previewKind(f.name, f.mime) === "html") {
    const view = api.fileURL(it.session, f.ref, false, f.mtime);
    return (
      <span className="my-1 block w-full min-w-0 overflow-hidden rounded-lg border border-edge">
        <span className="flex min-w-0 items-center justify-between gap-2 border-b border-edge px-3 py-1">
          <span className="truncate text-sm">{label || f.name}</span>
          <Preview
            kind="html"
            name={f.name}
            view={view}
            href={api.fileURL(it.session, f.ref, true, f.mtime)}
            label={`${label || f.name} · ${t("msg.preview")}`}
            tip={t("msg.preview")}
            className="g-press grid size-8 shrink-0 place-items-center rounded-md text-ink-3 hover:g-picked"
          >
            <Maximize2 size={14} />
          </Preview>
        </span>
        <HTMLPreview url={view} name={label || f.name} embed />
      </span>
    );
  }
  if (inline) {
    const href = api.fileURL(it.session, f.ref, true, f.mtime);
    const kind = previewKind(f.name, f.mime);
    const link = "inline-flex items-baseline gap-1 rounded-sm text-ink underline decoration-ink-4 underline-offset-2 hover:decoration-ink-2";
    if (kind)
      return (
        <Preview kind={kind} name={f.name} view={api.fileURL(it.session, f.ref, false, f.mtime)} href={href} tip={`${f.name} · ${size(f.size)}`} className={cn(link, "cursor-pointer text-left")}>
          <FileText size={13} className="shrink-0 self-center text-ink-3" />
          {label || f.name}
        </Preview>
      );
    return (
      <Tip label={`${f.name} · ${size(f.size)}`}>
        <a href={href} download={f.name} className={link}>
          <Download size={13} className="shrink-0 self-center text-ink-3" />
          {label || f.name}
        </a>
      </Tip>
    );
  }
  return (
    <span className="my-1 block">
      <One session={it.session} f={f} />
    </span>
  );
}
