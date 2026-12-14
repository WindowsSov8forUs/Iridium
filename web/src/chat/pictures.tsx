// The pictures a tool's result gave the model (Result.images: a Read of a picture, a screenshot),
// under the step's line: each the one the model was given, read from the agent's record, never
// the file as it is now; pressed, it opens whole over the page. Its place is kept as it loads by
// its size, which the server tells for all but a few (a Codex script still running); one the
// server cannot give is a faint box with why, pressed to ask again.
import { ImageOff } from "lucide-react";
import { useEffect, useState } from "react";
import { api } from "../api/client";
import type { Image as Picture } from "../api/types.gen";
import { t } from "../i18n";
import { cn, Tip } from "../ui";
import { pictureBox, Zoom } from "./files";
import { pictureName, type Step } from "./fold";
import { knownPicDims, rememberPicDims } from "./picdims";

/** The pictures of step s's result. */
export function Pictures({ session, s }: { session: string; s: Step }) {
  const r = s.result!;
  const images = r.images ?? [];
  return (
    <div className="mt-0.5 mb-1.5 ml-1.75 flex flex-col items-start gap-2 pl-3 shadow-[inset_1px_0_0_var(--edge)]">
      {images.map((p, n) => (
        <One key={n} url={api.imageURL(session, r.at, n)} p={p} name={(images.length > 1 ? `${n + 1}-` : "") + pictureName(s, p.mime)} />
      ))}
    </div>
  );
}

/** What became of a picture asked for: coming, here, or not given: its machine not connected
 *  (409), or not to be had (404, 410). One not in the record yet (425: a script still running) is
 *  asked again, a little later each time (at most every 16 s), `TRIES` times, about five minutes;
 *  if it is then not to be had, it is none, as a page put together now would not list it. */
type Fate = "coming" | "here" | "unreadable" | "offline" | "none";
const TRIES = 22;

/** The most a picture takes under its line, in CSS pixels. */
const MAX_W = 420;
const MAX_H = 300;

function One({ url, p, name }: { url: string; p: Picture; name: string }) {
  const [fate, setFate] = useState<Fate>("coming");
  const [tries, setTries] = useState(0);
  const [later, setLater] = useState(0); // asked again in this many ms; 0: not
  const [asked, setAsked] = useState(0); // asked again by a press: another address, not the cache's
  const [waited, setWaited] = useState(false); // it was not in the record yet once
  const [reloaded, setReloaded] = useState(false); // loaded again once, given as it failed
  useEffect(() => {
    if (!later) return;
    const id = setTimeout(() => (setLater(0), setTries((n) => n + 1)), later);
    return () => clearTimeout(id);
  }, [later]);
  // Not given: ask once more for why, as an <img> is not told. Given now: it came in between,
  // loaded again once (a picture the browser cannot show is given too).
  const lost = () =>
    void fetch(url, { cache: "no-store" }).then(
      (r) => {
        void r.body?.cancel();
        if (r.ok && !reloaded) return setReloaded(true), setTries((n) => n + 1);
        if (r.status === 425 && tries < TRIES) return setWaited(true), setLater(1000 * 2 ** Math.min(tries, 4));
        setFate(r.status === 409 ? "offline" : waited && (r.status === 404 || r.status === 410 || r.status === 422) ? "none" : "unreadable");
      },
      () => setFate("offline"),
    );
  // Its size on the page, where the record tells (or cached from an earlier load): at most MAX_W × MAX_H, clamping extreme strips.
  const [measured, setMeasured] = useState<{ w: number; h: number } | undefined>(() => (p.w && p.h ? undefined : knownPicDims(url)));
  const dims = p.w && p.h ? { w: p.w, h: p.h } : measured;
  const box = pictureBox(dims?.w, dims?.h, MAX_W, MAX_H, 120, 72);
  const sized = box ? { width: box.w, aspectRatio: `${box.w} / ${box.h}` } : undefined;
  const pos = box?.crop === "top" ? "object-top" : "object-center";
  if (fate === "none") return null;
  if (fate === "unreadable" || fate === "offline") {
    const why = fate === "offline" ? t("status.offline") : t("msg.unreadable");
    return (
      <Tip label={t("msg.retry")}>
        <button
          type="button"
          onClick={() => (setFate("coming"), setTries(0), setLater(0), setReloaded(false), setAsked(asked + 1))}
          aria-label={`${why} · ${t("msg.retry")}`}
          style={sized}
          className={cn("g-press flex max-w-full flex-col items-center justify-center gap-1.5 rounded-lg text-xs text-ink-4 shadow-[inset_0_0_0_0.5px_var(--edge)] hover:text-ink-3", !sized && "h-24 w-40")}
        >
          <ImageOff size={16} aria-hidden />
          {why}
        </button>
      </Tip>
    );
  }
  return (
    <figure className="grid max-w-full gap-1">
      <Zoom full={url} name={name}>
        <button type="button" aria-label={`${name} · ${t("msg.openImage")}`} style={sized} className={cn("g-press block max-w-full overflow-hidden rounded-lg shadow-[0_0_0_0.5px_var(--edge)]", !sized && fate === "coming" && "h-24 w-40")}>
          <img
            key={`${asked}.${tries}`}
            src={asked || tries ? `${url}&try=${asked}.${tries}` : url}
            alt={name}
            width={box?.w}
            height={box?.h}
            loading="lazy"
            onLoad={(e) => {
              const el = e.currentTarget;
              if ((!p.w || !p.h) && el.naturalWidth && el.naturalHeight) {
                rememberPicDims(url, el.naturalWidth, el.naturalHeight);
                setMeasured((prev) => (prev && prev.w === el.naturalWidth && prev.h === el.naturalHeight ? prev : { w: el.naturalWidth, h: el.naturalHeight }));
              }
              setFate("here");
            }}
            onError={lost}
            className={cn("block max-w-full object-cover transition-opacity duration-(--dur-2) ease-(--ease-out)", pos, sized ? "size-full" : "h-auto max-h-75 w-auto sm:max-w-105", fate === "here" ? (p.unsent ? "opacity-50" : "opacity-100") : "opacity-0")}
          />
        </button>
      </Zoom>
      {p.unsent && <figcaption className="text-xs text-ink-4">{t("msg.unsent")}</figcaption>}
    </figure>
  );
}
