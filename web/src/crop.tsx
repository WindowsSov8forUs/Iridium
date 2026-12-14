// Round crop: drag to place, slide to zoom. Sent as a 256px JPEG/WebP; the gate stores 128px. The
// picture always covers the circle: it cannot be dragged, nor zoomed back, to leave a gap (the user,
// 2026-11-06). The preview is the picture whole, as drawn into the output blob.
import { Slider } from "@base-ui/react/slider";
import { useRef, useState } from "react";
import { cn } from "./ui";

export type CropLabels = { zoom: string; cancel: string; done: string };

export function Crop({
  src,
  onCancel,
  onDone,
  take,
  labels,
}: {
  src: string;
  onCancel: () => void;
  onDone: (b: Blob) => void;
  take?: { current: (() => Promise<Blob | null>) | null };
  labels: CropLabels;
}) {
  const [zoom, setZoom] = useState(1);
  const [pos, setPos] = useState({ x: 0, y: 0 });
  const [nat, setNat] = useState<{ w: number; h: number } | null>(null);
  const drag = useRef<{ x: number; y: number } | null>(null);
  const im = useRef<HTMLImageElement>(null);
  const W = 176;
  const H = 176;
  const OW = 256;
  const OH = 256;
  const base = nat ? Math.max(W / nat.w, H / nat.h) : 1;
  const w0 = nat ? nat.w * base : W;
  const h0 = nat ? nat.h * base : H;
  const clamp = (p: { x: number; y: number }, z = zoom) => {
    const mx = Math.max(0, (w0 * z - W) / 2);
    const my = Math.max(0, (h0 * z - H) / 2);
    return { x: Math.min(mx, Math.max(-mx, p.x)), y: Math.min(my, Math.max(-my, p.y)) };
  };
  const cropped = () =>
    new Promise<Blob | null>((res) => {
      const img = im.current;
      if (!img || !nat) return res(null);
      const c = document.createElement("canvas");
      c.width = OW;
      c.height = OH;
      const g = c.getContext("2d")!;
      const k = OW / W;
      const w = w0 * zoom;
      const h = h0 * zoom;
      g.drawImage(img, ((W - w) / 2 + pos.x) * k, ((H - h) / 2 + pos.y) * k, w * k, h * k);
      const opaque = g.getImageData(0, 0, OW, OH).data.every((x, i) => i % 4 !== 3 || x === 255);
      if (opaque) c.toBlob(res, "image/jpeg", 0.88);
      else c.toBlob(res, "image/webp", 0.9);
    });
  const done = () => void cropped().then((b) => b && onDone(b));
  if (take) take.current = cropped;
  return (
    <div className="flex flex-col items-center gap-3 p-3">
      <div
        className={cn("relative cursor-grab touch-none overflow-hidden g-disc active:cursor-grabbing", "rounded-face")}
        style={{ width: W, height: H }}
        onPointerDown={(e) => {
          (e.target as HTMLElement).setPointerCapture(e.pointerId);
          drag.current = { x: e.clientX - pos.x, y: e.clientY - pos.y };
        }}
        onPointerMove={(e) => drag.current && setPos(clamp({ x: e.clientX - drag.current.x, y: e.clientY - drag.current.y }))}
        onPointerUp={() => (drag.current = null)}
      >
        <img
          ref={im}
          src={src}
          alt=""
          draggable={false}
          onLoad={(e) => setNat({ w: e.currentTarget.naturalWidth, h: e.currentTarget.naturalHeight })}
          className="absolute top-1/2 left-1/2 max-w-none select-none"
          style={{ width: w0, height: h0, transform: `translate(-50%, -50%) translate(${pos.x}px, ${pos.y}px) scale(${zoom})` }}
        />
      </div>
      <Slider.Root value={zoom} min={1} max={3} step={0.01} onValueChange={(v) => (setZoom(v as number), setPos((p) => clamp(p, v as number)))} aria-label={labels.zoom} className="w-44">
        <Slider.Control className="flex h-6 items-center">
          <Slider.Track className="h-1 w-full rounded-full bg-fill-2">
            <Slider.Indicator className="rounded-full bg-ink-3" />
            <Slider.Thumb className="size-4 rounded-full bg-paper shadow-[0_0_0_0.5px_var(--edge),0_1px_3px_oklch(0_0_0/0.25)]" />
          </Slider.Track>
        </Slider.Control>
      </Slider.Root>
      <div className="flex w-full justify-end gap-2">
        <button type="button" onClick={onCancel} className="g-press h-8 rounded-md px-3 text-sm hover:g-picked">
          {labels.cancel}
        </button>
        <button type="button" onClick={done} className="g-press h-8 rounded-md bg-ink px-3 text-sm font-medium text-on-ink">
          {labels.done}
        </button>
      </div>
    </div>
  );
}
