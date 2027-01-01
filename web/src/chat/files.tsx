// The files a message gives ([文件] `path` lines, attachments): a picture as a thumbnail (about 1024px) that opens the
// original, a video or a sound to play in place, anything else a card to download. A text file
// (Markdown, a table, code, plain text) pressed shows over the page, its download key beside; a PDF
// opens in a tab of its own (2026-11-12, preview.tsx). Only paths the server says the conversation
// named, and that exist, show; it serves them by the session.
import { type FaultCode, faultIn, faultText } from "../faults";
import { Dialog } from "@base-ui/react/dialog";
import { Download, ExternalLink, FileCode2, FileText, FileX2, Film, Music, Play, X } from "lucide-react";
import { createContext, Suspense, useCallback, useContext, useState, type CSSProperties, type ReactElement, type ReactNode } from "react";
import { api } from "../api/client";
import { Copyable } from "./copyable";
import { InQuote } from "./inquote";
import type { FileRef } from "../api/types.gen";
import { FileWindow, useDockFold } from "../file-window";
import { t } from "../i18n";
import { cn, IconKey, MonitorCodeIcon, Spinner, Tip, useMedia } from "../ui";
import { openInlineWebPage, StageHost } from "./channel/stagestate";
import { LonePicture, spaceShuts, useGallery } from "./gallery";
import type { Shot } from "./gallery-lib";
import { wantDiagrams } from "./diagram";
import { ahead, lazyAhead } from "../prefetch";
import { Sound, Video } from "./player";
import { knownPicDims, pictureBox, rememberPicDims, thumbSide } from "./picdims";
import { previewKind, previewURL, type PreviewKind } from "./preview-lib";

const PreviewBody = lazyAhead(() => import("./preview").then((m) => m.default));

/** The kinds drawn from the file's text (preview.tsx TextPreview). */
const TEXTS = new Set<PreviewKind>(["markdown", "mermaid", "csv", "tsv", "code", "text"]);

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
  if (f.kind === "image") return <Bare session={session} f={f} />;
  return (
    <Copyable copy={f.path || undefined}>
      <Bare session={session} f={f} />
    </Copyable>
  );
}

/** What a picture shows as: its thumbnail, as large as it is drawn, but a GIF's own self, as the
 *  thumbnail keeps one frame (kumo, 2026-11-22: a GIF sent moves). */
export const shownAs = (session: string, f: FileRef, url: string) => (f.thumb && f.mime.split(";")[0] !== "image/gif" ? api.thumbURL(session, f.ref, thumbSide(f.w, f.h), f.mtime) : url);

function Bare({ session, f }: { session: string; f: FileRef }) {
  const url = api.fileURL(session, f.ref, false, f.mtime);
  const name = f.name;
  const [lost, onLost] = useLost(url);
  if (f.kind === "image") return <Picture src={shownAs(session, f, url)} full={url} name={name} w={f.w} h={f.h} />;
  if ((f.kind === "video" || f.kind === "audio") && lost) return <Missing name={name} why={lost} />;
  if (f.kind === "video") {
    const mediaSrc = api.fileURL(session, f.ref, false, f.mtime, "media");
    const href = api.fileURL(session, f.ref, true, f.mtime);
    const poster = f.thumb ? api.thumbURL(session, f.ref, 1024, f.mtime) : undefined;
    return (
      <div className="flex w-full max-w-120 flex-col overflow-hidden rounded-lg shadow-[0_0_0_0.5px_var(--edge)]">
        <Video url={mediaSrc} name={name} poster={poster} w={f.w} h={f.h} onLost={onLost} />
        <MediaFoot name={name} detail={size(f.size)} href={href} />
      </div>
    );
  }
  if (f.kind === "audio") {
    const mediaSrc = api.fileURL(session, f.ref, false, f.mtime, "media");
    const href = api.fileURL(session, f.ref, true, f.mtime);
    return <Sound url={mediaSrc} name={name} detail={size(f.size)} href={href} onLost={onLost} />;
  }
  return <FileCard name={name} detail={size(f.size)} href={api.fileURL(session, f.ref, true, f.mtime)} view={url} mime={f.mime} code={CODE.test(f.name)} />;
}

/** Why a file the server named does not come: its Iridium not connected (409), else not there
 *  (a file gone, a reference no longer known). */
/** away: this Iridium itself did not answer. */
export type Lost = "gone" | "unreadable" | "away" | FaultCode;

/** Why url did not come (r, its answer): its cause where the page has words for it, else that it
 *  is gone, or was not read. */
export const lostWhy = async (r: Response): Promise<Lost> => {
  const code = await faultIn(r);
  if (code ? GONE.has(code) : r.status === 404 || r.status === 410) return "gone";
  return faultText(code) ? code! : "unreadable";
};
const GONE: ReadonlySet<FaultCode> = new Set(["no_such_file", "no_such_path", "no_such_image", "not_found"]);
/** Its words. */
export const lostText = (why: Lost) => (why === "gone" ? t("msg.fileGone") : why === "away" ? t("status.offline") : (faultText(why) ?? t("msg.unreadable")));

/** What became of a file that did not load from url: asked once more for why, as an element is
 *  not told; given now (it came in between), loaded again once (again: its key, to load anew). */
export function useLost(url: string): [Lost | undefined, () => void, number] {
  const [lost, setLost] = useState<Lost>();
  const [again, setAgain] = useState(0);
  const onLost = useCallback(() => {
    if (url.startsWith("blob:")) return setLost("gone");
    void fetch(url, { cache: "no-store" }).then(
      (r) => {
        if (r.ok) void r.body?.cancel();
        if (r.ok && !again) return setAgain(1);
        if (r.ok) return setLost("gone");
        void lostWhy(r).then(setLost);
      },
      () => setLost("away"),
    );
  }, [url, again]);
  return [lost, onLost, again];
}

/** A file that is not there in its place: its name, why, as small as a file's card, no empty box
 *  the size it would have had. */
export function Missing({ name, why }: { name: string; why: Lost }) {
  return (
    <span role="img" aria-label={`${name} · ${lostText(why)}`} className="flex h-11 w-44 max-w-full items-center gap-2 rounded-lg px-2.5 text-left shadow-[0_0_0_0.5px_var(--edge)]">
      <FileX2 size={16} aria-hidden className="shrink-0 text-ink-4" />
      <span className="min-w-0">
        <span className="block truncate text-sm text-ink-3">{name}</span>
        <span className="block truncate text-xs text-ink-4">{lostText(why)}</span>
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
      {!ready && <Spinner className="absolute inset-0" />}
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
      <button type="button" data-picture="" aria-label={`${name} · ${t("msg.openImage")}`} style={boxStyle} className={cn("g-press relative block max-w-full overflow-hidden rounded-lg shadow-[0_0_0_0.5px_var(--edge)]", !box && "w-fit")}>
        <Shown key={`${src}:${again}`} src={src} under={under} alt={name} width={box?.w} height={box?.h} onDims={onDims} onError={onLost} className={cn("block max-w-full object-cover", pos, box ? "size-full" : "max-h-105 max-w-85 min-h-14 min-w-20 h-auto w-auto")} />
      </button>
    </Zoom>
  );
}

/** children (a button) opens full over the page, fit to the window, to look closer (zoom.tsx), shut
 *  by a press beside it, Esc, Space or its key, or download. One of a conversation's pictures opens
 *  in its viewer, among the others (gallery.tsx); any other alone. copy=false lets an enclosing
 *  menu own the thumbnail's right click and long press (e.g. composer attachments). */
export function Zoom({ full, name, copy = true, shown, children }: { full: string; name: string; copy?: boolean; shown?: Pick<Shot, "under" | "w" | "h">; children: ReactElement }) {
  const [open, setOpen] = useState(false);
  const gallery = useGallery();
  const change = (o: boolean) => {
    if (o && gallery?.open(full)) return;
    setOpen(o);
  };
  const trigger = <Dialog.Trigger render={children} />;
  return (
    <LonePicture open={open} setOpen={change} full={full} name={name} shown={shown}>
      {copy ? (
        <Copyable copy={{ image: full }} className="contents">
          {trigger}
        </Copyable>
      ) : (
        trigger
      )}
    </LonePicture>
  );
}

const DockAway = () => (useDockFold("away"), null);

/** A file's preview key (previewKind): children inside, pressed it shows the file over the page,
 *  its download key beside; on touch/coarse devices a PDF opens in a tab of its own. view: the
 *  file served inline, href: to download. */
export function Preview({ kind, name, view, href, className, label, tip, children }: { kind: PreviewKind; name: string; view: string; href: string; className?: string; label?: string; tip?: string; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const coarse = useMedia("(pointer: coarse)");
  const tipped = (key: ReactElement) => (tip ? <Tip label={tip}>{key}</Tip> : key);
  if (kind === "pdf" && coarse)
    return tipped(
      <a href={view} target="_blank" rel="noopener noreferrer" aria-label={label} className={className}>
        {children}
      </a>,
    );
  // What it draws, fetched as its key is pointed at or pressed.
  const want = () => {
    PreviewBody.ahead();
    if (kind === "mermaid") wantDiagrams();
    if (TEXTS.has(kind)) void import("./preview-text").then((m) => m.getText(view));
  };
  return (
    <Dialog.Root open={open} onOpenChange={setOpen}>
      {tipped(
        <Dialog.Trigger aria-label={label} className={className} {...ahead(want)}>
          {children}
        </Dialog.Trigger>,
      )}
      {/* One size from its first frame, whatever the file's length: fit to its content, the window
          jumped from the spinner's height to the screen's as the text came (kumo, 2026-12-22). A
          video or a sound has its height at once. */}
      <FileWindow size={kind === "video" || kind === "audio" ? "fit" : "m"} onKeyDown={spaceShuts(() => setOpen(false))}>
        <div className="flex h-12 shrink-0 items-center gap-2 border-b border-edge pr-12 pl-4 pointer-coarse:h-13 pointer-coarse:pr-13">
          <Dialog.Title className="min-w-0 flex-1 truncate text-sm font-medium">{name}</Dialog.Title>
          {kind === "pdf" && (
            <Tip label={t("msg.openTab")}>
              <a href={view} target="_blank" rel="noopener noreferrer" aria-label={t("msg.openTab")} className="g-press grid size-8 place-items-center rounded-full text-ink-2 hover:g-picked hover:text-ink">
                <ExternalLink size={15} />
              </a>
            </Tip>
          )}
          <Tip label={t("msg.download")}>
            <a href={href} download={name} aria-label={t("msg.download")} className="g-press grid size-8 place-items-center rounded-full text-ink-2 hover:g-picked hover:text-ink">
              <Download size={15} />
            </a>
          </Tip>
        </div>
        {kind !== "video" && kind !== "audio" && <DockAway />}
        <div className={cn("no-bar min-h-0 flex-1", kind === "pdf" ? "win-reach overflow-hidden" : "overflow-auto overscroll-contain", kind !== "pdf" && kind !== "video" && kind !== "audio" && "win-reach win-foot")}>
          <Suspense fallback={<Spinner className="h-full min-h-40" />}>
            <PreviewBody url={previewURL(view, kind)} name={name} kind={kind} />
          </Suspense>
        </div>
      </FileWindow>
    </Dialog.Root>
  );
}

/** A video as a picture is: a frame of it in its own shape (poster, the server's; else one this
 *  browser draws of src), a play mark over it; pressed, it plays in its window. onLost: this browser
 *  draws none. */
export function Clip({ name, view, href, poster, src, w, h, small, onLost }: { name: string; view: string; href: string; poster?: string; src?: string; w?: number; h?: number; small?: boolean; onLost?: () => void }) {
  const box = small ? undefined : pictureBox(w, h);
  const shape = small ? "h-14 w-auto max-w-40 min-w-10 object-cover" : box ? "size-full object-cover" : "h-auto max-h-105 min-h-14 w-auto max-w-85 min-w-20 object-cover";
  return (
    <Preview kind="video" name={name} view={view} href={href} label={`${name} · ${t("msg.preview")}`} className={cn("g-press relative block max-w-full overflow-hidden", !small && "rounded-lg shadow-[0_0_0_0.5px_var(--edge)]")}>
      <span data-clip="" className="block" style={box && { width: box.w, maxWidth: "100%", aspectRatio: `${box.w} / ${box.h}` }}>
        {src ? (
          // The time asked for: without one, an iPhone draws no frame till it plays.
          <video src={`${src}#t=0.001`} muted playsInline preload="metadata" tabIndex={-1} aria-hidden onError={onLost} onLoadedMetadata={(e) => !e.currentTarget.videoWidth && onLost?.()} className={cn("pointer-events-none block", shape)} />
        ) : (
          <img src={poster} alt="" decoding="async" onError={onLost} className={cn("block", shape)} />
        )}
      </span>
      <span aria-hidden className="pointer-events-none absolute inset-0 grid place-items-center">
        <span className={cn("glass thick grid place-items-center rounded-full text-ink", small ? "size-6" : "size-11")}>
          <Play size={small ? 12 : 20} fill="currentColor" className="translate-x-[6%]" />
        </span>
      </span>
    </Preview>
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

/** Download action shared by file cards, videos and audio (always original bytes). */
function DownloadKey({ href, name }: { href: string; name: string }) {
  return (
    <Tip label={t("msg.download")}>
      <a href={href} download={name} aria-label={t("msg.download")} className="g-press relative grid size-8 shrink-0 place-items-center rounded-md text-ink-2 hover:g-picked hover:text-ink pointer-coarse:size-10">
        <Download size={16} />
      </a>
    </Tip>
  );
}

/** Name, size and original-file download key below a video. */
function MediaFoot({ name, detail, href }: { name: string; detail: string; href: string }) {
  return (
    <div data-nopick="" className="flex items-center gap-2 py-1 pr-1.5 pl-3">
      <span className="min-w-0 flex-1 truncate text-xs text-ink-3">{name}</span>
      <span className="shrink-0 text-xs text-ink-3 tabular-nums">{detail}</span>
      <DownloadKey href={href} name={name} />
    </div>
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
      {href && <DownloadKey href={href} name={name} />}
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
  const inQuote = useContext(InQuote);
  const stageHost = useContext(StageHost);
  const f = it?.files.get(id);
  if (inQuote) return <span>{label || f?.name || id}</span>;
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
    const stageSrc = (() => {
      const u = new URL(view, window.location.origin);
      u.searchParams.set("preview", "html");
      return u.pathname + u.search;
    })();
    const title = label || f.name;
    const cardCls =
      "g-press my-1 flex w-full max-w-85 min-w-0 items-center gap-3 rounded-lg bg-paper py-2 pr-3 pl-3 text-left shadow-[0_0_0_0.5px_var(--edge)] transition-[background-color,box-shadow] hover:g-picked";
    const cardBody = (
      <>
        <MonitorCodeIcon size={18} className="shrink-0 text-ink-2" />
        <span className="min-w-0 flex-1">
          <span className="block truncate text-sm font-medium text-ink">{title}</span>
          {title !== f.name && <span className="block truncate text-xs text-ink-3">{f.name}</span>}
        </span>
        <span className="shrink-0 text-xs font-medium text-ink-3">{t("stage.open")}</span>
      </>
    );
    if (stageHost) {
      return (
        <button
          type="button"
          data-stage-trigger=""
          onClick={() => openInlineWebPage(stageHost, { id: f.ref, title, url: stageSrc })}
          className={cardCls}
        >
          {cardBody}
        </button>
      );
    }
    return (
      <Preview
        kind="html"
        name={f.name}
        view={view}
        href={api.fileURL(it.session, f.ref, true, f.mtime)}
        label={`${title} · ${t("stage.open")}`}
        className={cardCls}
      >
        {cardBody}
      </Preview>
    );
  }
  if (inline) {
    const href = api.fileURL(it.session, f.ref, true, f.mtime);
    const kind = previewKind(f.name, f.mime);
    const link = "inline-flex items-baseline gap-1 rounded-sm text-ink underline decoration-ink-4 underline-offset-2 hover:decoration-ink-2";
    if (kind) {
      const Icon = kind === "video" ? Film : kind === "audio" ? Music : FileText;
      return (
        <Preview kind={kind} name={f.name} view={api.fileURL(it.session, f.ref, false, f.mtime)} href={href} tip={`${f.name} · ${size(f.size)}`} className={cn(link, "cursor-pointer text-left")}>
          <Icon size={13} className="shrink-0 self-center text-ink-3" />
          {label || f.name}
        </Preview>
      );
    }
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
