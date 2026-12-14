import { Camera, Folder } from "lucide-react";
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type CSSProperties, type FormEvent } from "react";
import { api } from "./api/client";
import type { Color } from "./api/types.gen";
import { Frame } from "./chat/channel/edit";
import { wheelArc } from "./chat/channel/hand";
import { COLORS, colorVar } from "./colors";
import { DirectoryRow } from "./directory";
import type { CardGroup } from "./groupcard";
import { createGroup, groupWhy, refreshGroup } from "./guilds";
import { t } from "./i18n";
import { Crop } from "./profile";
import { toast } from "./toast";
import { cn, fine, Tip } from "./ui";

const randomColor = (): Color => COLORS[Math.floor(Math.random() * COLORS.length)]!;

/** Translucent, swipeable (touch) and clickable (desktop) fan deck of coloured folders, modelled on
 *  the empty-channel card wheel: starts on a randomly chosen colour for new groups, scrolls with
 *  native scroll-snap and rAF arc geometry, and keeps a camera trigger at the centre corner for
 *  uploading a custom picture. */
function ColorFolderDeck({
  value,
  onChange,
  onUpload,
  mobile,
}: {
  value: Color;
  onChange: (next: Color) => void;
  onUpload: () => void;
  mobile: boolean;
}) {
  const scroller = useRef<HTMLDivElement>(null);
  const items = useRef<(HTMLDivElement | null)[]>([]);
  const raf = useRef(0);
  const settleTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const onChangeRef = useRef(onChange);
  onChangeRef.current = onChange;
  const valueRef = useRef(value);
  valueRef.current = value;

  const tile = mobile ? 66 : 52;
  const gap = mobile ? 10 : 8;
  const pitch = tile + gap;
  const radius = mobile ? 520 : 620;
  const maxDeg = mobile ? 13 : 10;

  const syncArc = useCallback(() => {
    const el = scroller.current;
    if (!el) return;
    const vx = el.scrollLeft + el.clientWidth / 2;
    for (let i = 0; i < COLORS.length; i++) {
      const node = items.current[i];
      if (!node) continue;
      const cx = node.offsetLeft + node.offsetWidth / 2;
      const dx = cx - vx;
      const { r, y } = wheelArc(cx, vx, radius, maxDeg);
      const dist = Math.min(1.5, Math.abs(dx) / pitch);
      const scale = 1 - Math.min(1, dist) * 0.16;
      const opacity = 1 - Math.min(1, dist) * 0.34;
      node.style.transform = `translate3d(0, ${y.toFixed(2)}px, 0) rotate(${r.toFixed(2)}deg) scale(${scale.toFixed(3)})`;
      node.style.opacity = opacity.toFixed(3);
    }
  }, [maxDeg, pitch, radius]);

  const scrollToColor = useCallback(
    (c: Color, behavior: ScrollBehavior) => {
      const el = scroller.current;
      const idx = COLORS.indexOf(c);
      const node = idx >= 0 ? items.current[idx] : null;
      if (!el || !node) return;
      const left = node.offsetLeft + node.offsetWidth / 2 - el.clientWidth / 2;
      if (typeof el.scrollTo === "function") el.scrollTo({ left: Math.max(0, left), behavior });
      else el.scrollLeft = Math.max(0, left);
    },
    [],
  );

  // Start centred on the initial (random for new groups) colour without flashing from index 0.
  useLayoutEffect(() => {
    scrollToColor(valueRef.current, "auto");
    syncArc();
    const el = scroller.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(() => {
      scrollToColor(valueRef.current, "auto");
      syncArc();
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, [scrollToColor, syncArc]);

  // Sync active colour when scroll snap settles: native scrollsnapchange where supported,
  // with nearest-centre scroll settle fallback for browsers without Scroll Snap Events.
  useEffect(() => {
    const el = scroller.current;
    if (!el) return;
    const pickNearest = () => {
      const vx = el.scrollLeft + el.clientWidth / 2;
      let best: Color | null = null;
      let bestDist = Infinity;
      for (let i = 0; i < COLORS.length; i++) {
        const node = items.current[i];
        if (!node) continue;
        const d = Math.abs(node.offsetLeft + node.offsetWidth / 2 - vx);
        if (d < bestDist) {
          bestDist = d;
          best = COLORS[i]!;
        }
      }
      if (best && best !== valueRef.current) onChangeRef.current(best);
    };

    const hasSnapEvent = typeof HTMLElement !== "undefined" && "onscrollsnapchange" in HTMLElement.prototype;
    const onSnapChange = (e: Event) => {
      const target = (e as Event & { snapTargetInline?: HTMLElement | null }).snapTargetInline;
      const c = target?.dataset.folderColor as Color | undefined;
      if (c && COLORS.includes(c) && c !== valueRef.current) onChangeRef.current(c);
    };
    const onScroll = () => {
      if (!raf.current) {
        raf.current = requestAnimationFrame(() => {
          raf.current = 0;
          syncArc();
        });
      }
      if (!hasSnapEvent) {
        clearTimeout(settleTimer.current);
        settleTimer.current = setTimeout(pickNearest, 90);
      }
    };
    el.addEventListener("scroll", onScroll, { passive: true });
    if (hasSnapEvent) el.addEventListener("scrollsnapchange", onSnapChange);
    return () => {
      el.removeEventListener("scroll", onScroll);
      if (hasSnapEvent) el.removeEventListener("scrollsnapchange", onSnapChange);
      if (raf.current) cancelAnimationFrame(raf.current);
      clearTimeout(settleTimer.current);
    };
  }, [syncArc]);

  const choose = (c: Color) => {
    onChange(c);
    scrollToColor(c, "smooth");
  };

  const step = (delta: number) => {
    const idx = COLORS.indexOf(value);
    const next = COLORS[(idx + delta + COLORS.length) % COLORS.length]!;
    choose(next);
  };

  return (
    <div
      role="region"
      aria-roledescription="carousel"
      aria-label={t("color.tags")}
      data-color-deck=""
      className="relative flex w-full flex-col items-center select-none"
    >
      <span className="sr-only" aria-live="polite">
        {t(`color.${value}`)}
      </span>
      <div className="relative w-full">
        {/* Soft horizontal edge fade so neighbouring folders dissolve into the paper cleanly. */}
        <div
          ref={scroller}
          tabIndex={0}
          aria-label={t("color.tags")}
          onKeyDown={(e) => {
            if (e.key === "ArrowLeft") {
              e.preventDefault();
              step(-1);
            } else if (e.key === "ArrowRight") {
              e.preventDefault();
              step(1);
            }
          }}
          onWheel={(e) => {
            const el = scroller.current;
            if (!el || Math.abs(e.deltaY) <= Math.abs(e.deltaX)) return;
            e.preventDefault();
            el.scrollLeft += e.deltaY;
          }}
          style={{
            paddingInline: `calc(50% - ${tile / 2}px)`,
            maskImage: "linear-gradient(to right, transparent, #000 14%, #000 86%, transparent)",
            WebkitMaskImage: "linear-gradient(to right, transparent, #000 14%, #000 86%, transparent)",
          }}
          className={cn(
            "no-bar flex w-full snap-x snap-mandatory items-center overflow-x-auto overflow-y-hidden touch-pan-x overscroll-x-contain outline-none focus-visible:ring-2 focus-visible:ring-ink/20",
            mobile ? "gap-2.5 py-4" : "gap-2 py-3",
          )}
        >
          {COLORS.map((c, i) => {
            const active = c === value;
            const tint = colorVar(c);
            return (
              <div
                key={c}
                ref={(el) => {
                  items.current[i] = el;
                }}
                role="group"
                aria-roledescription="slide"
                aria-label={`${i + 1} / ${COLORS.length}`}
                data-folder-color={c}
                className="shrink-0 snap-center will-change-transform"
              >
                <button
                  type="button"
                  aria-label={t(`color.${c}`)}
                  aria-pressed={active}
                  data-group-face={active ? "folder" : undefined}
                  data-color-option={c}
                  onClick={() => choose(c)}
                  style={
                    {
                      width: tile,
                      height: tile,
                      color: tint,
                      background: active
                        ? `color-mix(in oklch, ${tint} 11%, var(--paper))`
                        : `color-mix(in oklch, ${tint} 5%, transparent)`,
                      boxShadow: active ? "var(--picked-shadow)" : "inset 0 0 0 0.5px var(--edge)",
                    } as CSSProperties
                  }
                  className={cn(
                    "g-press relative grid cursor-pointer place-items-center rounded-face outline-none transition-[background-color,box-shadow] duration-(--dur-2) focus-visible:ring-2 focus-visible:ring-ink/25",
                  )}
                >
                  <Folder
                    size={mobile ? 30 : 24}
                    strokeWidth={1.65}
                    aria-hidden="true"
                    className="[fill:color-mix(in_oklch,currentColor_24%,transparent)]"
                  />
                </button>
              </div>
            );
          })}
        </div>

        {/* Translucent camera trigger anchored cleanly to the centre folder's lower-right edge. */}
        <Tip label={t("profile.avatarChange")}>
          <button
            type="button"
            aria-label={t("profile.avatarChange")}
            onClick={onUpload}
            style={{
              left: `calc(50% + ${Math.round(tile / 2) - 10}px)`,
              bottom: mobile ? 12 : 8,
            }}
            className="g-press g-disc absolute z-10 grid size-7 cursor-pointer place-items-center rounded-full text-ink-2 outline-none transition-colors duration-(--dur-1) hover:g-picked hover:text-ink focus-visible:ring-2 focus-visible:ring-ink/25"
          >
            <Camera size={13} strokeWidth={1.9} aria-hidden="true" />
          </button>
        </Tip>
      </div>
    </div>
  );
}

/** Custom image preview shown once the person uploads and crops a picture; translucent paper disc
 *  with hairline (never a grey fill) and camera badge to change it. */
function CustomFacePreview({
  src,
  size,
  onUpload,
  onRemove,
}: {
  src: string;
  size: number;
  onUpload: () => void;
  onRemove: () => void;
}) {
  return (
    <div className="flex flex-col items-center gap-2 py-2">
      <button
        type="button"
        aria-label={t("profile.avatarChange")}
        onClick={onUpload}
        data-group-face="image"
        style={{ width: size, height: size }}
        className="g-press g-disc relative grid shrink-0 cursor-pointer place-items-center rounded-face outline-none focus-visible:ring-2 focus-visible:ring-ink/25"
      >
        <img src={src} alt="" className="size-full rounded-face object-cover" />
        <span
          aria-hidden="true"
          className="g-disc absolute -right-1 -bottom-1 grid size-7 place-items-center rounded-full text-ink-2"
        >
          <Camera size={13} strokeWidth={1.9} />
        </span>
      </button>
      <button
        type="button"
        onClick={onRemove}
        className="g-press cursor-pointer rounded-full px-3 py-1 text-xs text-ink-3 hover:g-picked hover:text-ink"
      >
        {t("group.removeFace")}
      </button>
    </div>
  );
}

/** A new group and a card being edited share a draft, including the cropped picture and folder colour. */
export function GroupEdit({
  group,
  done,
  back,
  mobile = false,
}: {
  group?: CardGroup;
  done: () => void;
  back?: () => void;
  mobile?: boolean;
}) {
  const [name, setName] = useState(group?.name ?? "");
  const [dir, setDir] = useState(group?.root ?? "");
  const [color, setColor] = useState<Color | undefined>(() => (group ? group.color : randomColor()));
  const [image, setImage] = useState<Blob | null>();
  const [preview, setPreview] = useState<string>();
  const [picture, setPicture] = useState<string>();
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const file = useRef<HTMLInputElement>(null);
  const field = useRef<HTMLInputElement>(null);
  useEffect(
    () => () => {
      if (picture) URL.revokeObjectURL(picture);
    },
    [picture],
  );
  useEffect(() => {
    const url = image && URL.createObjectURL(image);
    setPreview(url || undefined);
    return () => {
      if (url) URL.revokeObjectURL(url);
    };
  }, [image]);
  const src = image === undefined ? group?.avatar : preview;
  const activeColor: Color = color ?? COLORS[0]!;

  const save = async (e: FormEvent) => {
    e.preventDefault();
    if (saving) return;
    const title = name.trim();
    if (!title) {
      setError(t("group.required"));
      field.current?.focus();
      return;
    }
    setSaving(true);
    setError("");
    try {
      const path = dir === group?.root ? undefined : dir ? await api.place(undefined, dir) : "";
      const colorChanged = group ? color !== group.color : false;
      const g = group ?? (await createGroup({ name: title, ...(path ? { path } : {}), ...(color ? { color } : {}) }));
      if (group && (title !== group.name || path !== undefined || colorChanged)) {
        await api.patchGuild(g.id, {
          ...(title !== group.name ? { name: title } : {}),
          ...(path !== undefined ? { path } : {}),
          ...(colorChanged ? { color: color ?? ("" as Color) } : {}),
        });
      }
      if (image !== undefined && (image || group?.avatar)) {
        try {
          await api.guildAvatar(g.id, image);
        } catch (err) {
          if (group) throw err;
          toast(t("group.pictureFailed"), { error: true, description: groupWhy(err) });
        }
      }
      done();
      if (group || image) void refreshGroup(g.id).catch((err) => toast(t("err.action"), { error: true, description: groupWhy(err) }));
    } catch (err) {
      setError(groupWhy(err));
      setSaving(false);
    }
  };

  if (picture) {
    return (
      <div className={cn("g-slide face-c", mobile && "flex min-h-0 flex-1 flex-col justify-center px-4 py-3")}>
        <Crop
          src={picture}
          onCancel={() => setPicture(undefined)}
          onDone={(blob) => {
            setImage(blob);
            setPicture(undefined);
          }}
        />
      </div>
    );
  }

  const fileInput = (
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
  );

  if (mobile) {
    return (
      <form onSubmit={save} data-group-mobile="" className="face-c flex min-h-0 flex-1 flex-col">
        {fileInput}
        <header className="flex shrink-0 items-center px-4 pt-1 pb-2 pr-12">
          <h2 className="m-0 text-md font-semibold text-ink">{t(group ? "group.edit" : "group.new")}</h2>
        </header>
        <div className="no-bar flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-4 pt-1 pb-4">
          {src ? (
            <CustomFacePreview src={src} size={68} onUpload={() => file.current?.click()} onRemove={() => setImage(null)} />
          ) : (
            <ColorFolderDeck value={activeColor} onChange={setColor} onUpload={() => file.current?.click()} mobile />
          )}

          <label className="flex w-full flex-col gap-1.5 text-xs text-ink-3">
            <span className="px-0.5">{t("group.name")}</span>
            <input
              ref={field}
              required
              maxLength={80}
              placeholder={t("group.name")}
              className="no-ring g-field h-11 w-full rounded-xl px-3.5 text-md text-ink placeholder:text-ink-4"
              value={name}
              onChange={(e) => {
                setName(e.target.value);
                setError("");
              }}
            />
          </label>

          {!group?.m && (
            <DirectoryRow
              card
              path={dir}
              save={async (next) => setDir(next)}
              unbind={() => setDir("")}
            />
          )}

          {error && (
            <p className="m-0 px-1 text-xs text-err [overflow-wrap:anywhere]" role="alert">
              {error}
            </p>
          )}
        </div>

        <div className="shrink-0 px-4 pt-2 pb-3">
          <button
            disabled={saving}
            type="submit"
            className={cn(
              "g-press min-h-11 w-full cursor-pointer rounded-xl bg-ink px-4 text-base font-medium text-on-ink",
              saving && "opacity-50",
            )}
          >
            {t(group ? "group.save" : "group.create")}
          </button>
        </div>
      </form>
    );
  }

  return (
    <Frame title={t(group ? "group.edit" : "group.new")} back={back}>
      <form onSubmit={save} className="face-c flex min-w-0 flex-col gap-2.5 pt-1">
        {fileInput}
        {src ? (
          <CustomFacePreview src={src} size={56} onUpload={() => file.current?.click()} onRemove={() => setImage(null)} />
        ) : (
          <ColorFolderDeck value={activeColor} onChange={setColor} onUpload={() => file.current?.click()} mobile={false} />
        )}
        <label className="flex min-w-0 flex-col gap-1 text-xs text-ink-3">
          <span>{t("group.name")}</span>
          <input
            ref={field}
            autoFocus={!group && fine()}
            required
            maxLength={80}
            placeholder={t("group.name")}
            className="no-ring g-field h-9 w-full rounded-lg px-2.5 text-base text-ink placeholder:text-ink-4 pointer-coarse:h-11 pointer-coarse:text-md"
            value={name}
            onChange={(e) => {
              setName(e.target.value);
              setError("");
            }}
          />
        </label>
        {!group?.m && <DirectoryRow path={dir} save={async (path) => setDir(path)} unbind={() => setDir("")} />}
        {error && (
          <p className="m-0 text-xs text-err [overflow-wrap:anywhere]" role="alert">
            {error}
          </p>
        )}
        <button
          disabled={saving}
          type="submit"
          className={cn("g-press min-h-9 cursor-pointer self-end rounded-lg bg-ink px-4 text-sm font-medium text-on-ink pointer-coarse:min-h-11", saving && "opacity-50")}
        >
          {t(group ? "group.save" : "group.create")}
        </button>
      </form>
    </Frame>
  );
}
