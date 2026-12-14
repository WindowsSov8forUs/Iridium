// Shared decoded picture cache across Face, Avatar, Hand and FolderMark: once an immutable
// content-addressed avatar (?v=<sha256 hex> or ?v=g<sha256 hex>) has loaded anywhere on the page,
// any component drawing that same picture (even at another endpoint such as role -> joined session,
// or at another pixel size) draws its ImageBitmap on frame 0 without flashing <Logo> or initials.
import { useLayoutEffect, useRef } from "react";

const came = new Set<string>();
const drawn = new Map<string, ImageBitmap>();
const DRAWN = 400;

const pxOf = (size: number) => Math.ceil(size * (typeof devicePixelRatio === "number" ? devicePixelRatio : 1));

/** Extracts an immutable content-hash token ("v:<hash>") when src carries a content-addressed ?v=. */
export function picToken(src: string): string {
  const m = /[?&]v=(g?[0-9a-f]{12,})(?:&|$)/.exec(src);
  return m ? `v:${m[1]}` : src;
}

export const hasPicCame = (src: string): boolean => !!src && (came.has(src) || came.has(picToken(src)));

export function notePicCame(src: string): void {
  if (!src) return;
  came.add(src);
  came.add(picToken(src));
}

export function keptPicExact(src: string, size: number): ImageBitmap | undefined {
  const px = pxOf(size);
  return drawn.get(`${src}@${px}`) ?? drawn.get(`${picToken(src)}@${px}`);
}

export function keptPicAny(src: string, size: number): ImageBitmap | undefined {
  const exact = keptPicExact(src, size);
  if (exact) return exact;
  for (const prefix of [`${src}@`, `${picToken(src)}@`]) {
    for (const [k, b] of drawn) {
      if (k.startsWith(prefix)) return b;
    }
  }
  return undefined;
}

export function keepPicBitmap(img: HTMLImageElement, src: string, size: number): void {
  notePicCame(src);
  const token = picToken(src);
  const key = `${token}@${pxOf(size)}`;
  if (drawn.has(key) || typeof createImageBitmap !== "function" || !img.naturalWidth || !img.naturalHeight) return;
  const s = Math.min(img.naturalWidth, img.naturalHeight);
  const px = pxOf(size);
  void createImageBitmap(img, (img.naturalWidth - s) / 2, (img.naturalHeight - s) / 2, s, s, { resizeWidth: px, resizeHeight: px, resizeQuality: "high" })
    .then((b) => {
      if (drawn.has(key)) return b.close();
      drawn.set(key, b);
      for (const [k, old] of drawn) {
        if (drawn.size <= DRAWN) break;
        drawn.delete(k);
        old.close();
      }
    })
    .catch(() => {});
}

/** A picture kept in memory, drawn synchronously before paint on frame 0. */
export function KeptBitmap({ b, className }: { b: ImageBitmap; className?: string }) {
  const ref = useRef<HTMLCanvasElement>(null);
  useLayoutEffect(() => {
    try {
      ref.current?.getContext("2d")?.drawImage(b, 0, 0);
    } catch {
      // Closed after eviction past DRAWN: the <img> draw takes over.
    }
  }, [b]);
  return <canvas ref={ref} width={b.width} height={b.height} aria-hidden className={["absolute inset-0 size-full rounded-face", className].filter(Boolean).join(" ")} />;
}
