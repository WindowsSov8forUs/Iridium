// Faces (docs/channels.md "头像"; the user, 2026-11-13): a session's agent's, under the session's
// id; a channel's as a channel (channel), under the channel's id. One with none of its own has the one last given to a session of its model; with
// neither, the harness's logo.
import { useLayoutEffect, useRef, useState, useSyncExternalStore, type ReactNode, type SyntheticEvent } from "react";
import type { Agent } from "../../api/types.gen";
import { useApps } from "../../data";
import { useCarried } from "../../store";
import { opened } from "../../stream";
import { WithNode } from "../../nodebadge";
import { appPrefix, loginID, who } from "../../who";
import { Avatar, cn, Logo } from "../../ui";

// The pictures that have come to this page: a face drawn anew (a
// row of the sidebar as a folder is opened or shut) is its picture at once, not the logo for a
// moment and then the picture (kumo, 2026-11-23: every face in the sidebar blinked so at each
// fold).
const came = new Set<string>();
// And as drawn, at the size they were shown at (px across): a picture element made anew is asked
// of the server again and decoded again, a frame or more with nothing in it, however lately the
// same picture was on the page; what is kept here is drawn in the frame the face is (kumo,
// 2026-11-23: the faces still blinked, the picture known but not yet there). An address is one
// picture (its version in it): the oldest kept are let go past DRAWN.
const drawn = new Map<string, ImageBitmap>();
const DRAWN = 400;
// Last picture URL that loaded for each face ("<id>" or "c:<id>"): kept when a newer version
// fails during a peer restart so remounted faces keep their real picture instead of <Logo>.
const lastShown = new Map<string, string>();
function remember(faceKey: string, src: string) {
  lastShown.delete(faceKey);
  lastShown.set(faceKey, src);
  for (const k of lastShown.keys()) {
    if (lastShown.size <= DRAWN) break;
    lastShown.delete(k);
  }
}
const pxOf = (size: number) => Math.ceil(size * (typeof devicePixelRatio === "number" ? devicePixelRatio : 1));
function keptAny(src: string, size: number): ImageBitmap | undefined {
  const exact = drawn.get(`${src}@${pxOf(size)}`);
  if (exact) return exact;
  const prefix = `${src}@`;
  for (const [k, b] of drawn) {
    if (k.startsWith(prefix)) return b;
  }
  return undefined;
}
function keep(img: HTMLImageElement, src: string, size: number) {
  const key = `${src}@${pxOf(size)}`;
  if (drawn.has(key) || typeof createImageBitmap !== "function" || !img.naturalWidth || !img.naturalHeight) return;
  // The middle of it, as object-cover shows it.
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

// A face whose picture did not come though the server has one (its version from the state
// "faces"): a link that dropped, a request turned away as the stream opened again (otae-c,
// 2026-12-06: the agents' faces stayed their logos till the page was loaded anew). Asked for
// again as the stream opens again, and a while after each failure (2 s, 10 s, a minute); one
// under no version of its own (a session Iridium does not host, which may have none) is not.
let again = 0;
const againSubs = new Set<() => void>();
let retryTimer: ReturnType<typeof setTimeout> | null = null;
let retryDue = Infinity;
function askAgain() {
  if (retryTimer !== null) {
    clearTimeout(retryTimer);
    retryTimer = null;
    retryDue = Infinity;
  }
  again++;
  againSubs.forEach((f) => f());
}
opened.add(askAgain);
const AGAIN_AFTER = [2_000, 10_000, 60_000];
const tries = new Map<string, number>();
function failed(src: string) {
  const n = (tries.get(src) ?? 0) + 1;
  tries.set(src, n);
  const after = AGAIN_AFTER[n - 1];
  if (after === undefined) return;
  const now = Date.now();
  const due = now + after;
  if (retryTimer !== null && retryDue > now && due >= retryDue) return;
  if (retryTimer !== null) clearTimeout(retryTimer);
  retryDue = due;
  retryTimer = setTimeout(askAgain, after);
}
/** Whether a failed picture at src is asked for again: one of its own version. */
export const askedAgain = (src: string) => !/[?&]v=n\d+$/.test(src);
const useAgain = () =>
  useSyncExternalStore(
    (f) => (againSubs.add(f), () => void againSubs.delete(f)),
    () => again,
  );

/** Where the face of session or channel id is fetched (channel: as a channel): under its own
 *  version (the carried state "faces"; internal/server/faces.go), an answer kept for good; one the
 *  state does not have (a session Iridium does not host), under the count of faces changed
 *  ("avatars"), asked again each time. "" for one the state says has none. */
export function useFaceSrc(id: string, channel?: boolean): string {
  return faceSrc(id, useCarried<Record<string, string>>("faces"), useCarried<number>("avatars") ?? 0, channel);
}
/** useFaceSrc's address, of the carried faces and avatars' count given: "" for none. */
export function faceSrc(id: string, faces: Record<string, string> | undefined, count: number, channel?: boolean): string {
  const own = faces?.[channel ? `c:${id}` : id];
  if (own === "") return "";
  return `/v1/internal/channels/${encodeURIComponent(id)}/avatar?${channel ? "of=channel&" : ""}v=${own ?? `n${count}`}`;
}
/** A picture kept, drawn before the frame it is first in. */
function Kept({ b }: { b: ImageBitmap }) {
  const ref = useRef<HTMLCanvasElement>(null);
  useLayoutEffect(() => {
    try {
      ref.current?.getContext("2d")?.drawImage(b, 0, 0);
    } catch {
      // Let go meanwhile (past DRAWN): the next draw has the picture itself.
    }
  }, [b]);
  return <canvas ref={ref} width={b.width} height={b.height} aria-hidden className="absolute inset-0 size-full rounded-face" />;
}

/** The face of session id's agent, or with channel of channel id as a channel; size across, its
 *  shape as chosen in 外观 (rounded-face: a person's, or within .face-c a channel's, as where it is
 *  drawn says); none given: the agent's logo, as large as logo, or what else stands for it. src:
 *  where its picture is, where it is known otherwise ("" none: an agent of another Iridium's, as
 *  that one gave it). */
export function Face({ id, agent, size, logo, className, none: instead, low, channel, src: given }: { id: string; agent: Agent; size: number; logo?: number; className?: string; none?: ReactNode; low?: boolean; channel?: boolean; src?: string }) {
  const own = useFaceSrc(id, channel);
  const src = given ?? own;
  const faceKey = channel ? `c:${id}` : id;
  const at = useAgain();
  // The picture that did not come, and at which asking: given up on till it is asked again.
  const [none, setNone] = useState<{ src: string; at: number } | null>(null);
  const gaveUp = none?.src === src && (none.at === at || !askedAgain(src));
  // Something else standing for it (wider than the face): shown until the picture has come.
  const [got, setGot] = useState<string | null>(() => (src && came.has(src) ? src : null));
  // The picture shown: the last that came for this face, kept while the next one loads or fails,
  // so a face asked for again or failing during a node restart does not flash back to <Logo>.
  const [shown, setShown] = useState<{ key: string; src: string } | null>(() => {
    if (src && came.has(src)) return { key: faceKey, src };
    const prev = lastShown.get(faceKey);
    return prev ? { key: faceKey, src: prev } : null;
  });
  if (!src) {
    if (given === undefined && own === "") lastShown.delete(faceKey);
    return instead ? <span className={cn("grid", className)}>{instead}</span> : <Logo agent={agent} size={logo ?? size} className={className} />;
  }
  const kept = (of: string) => drawn.get(`${of}@${pxOf(size)}`);
  // Kept at this size: drawn at once, nothing asked for.
  const mine = kept(src);
  if (mine)
    return (
      <span className={cn("relative grid shrink-0 place-items-center", className)} style={{ width: size, height: size }}>
        <Kept b={mine} />
      </span>
    );
  const prevSrc = shown?.key === faceKey ? shown.src : (lastShown.get(faceKey) ?? null);
  const fallbackBitmap = prevSrc ? keptAny(prevSrc, size) : undefined;
  const canKeepPrev = !!prevSrc && (prevSrc !== src || !!fallbackBitmap);
  const was = canKeepPrev ? (fallbackBitmap ? <Kept key={prevSrc} b={fallbackBitmap} /> : <img key={prevSrc} src={prevSrc} alt="" draggable={false} className="absolute inset-0 size-full rounded-face object-cover" />) : null;
  if (gaveUp && !was) return instead ? <span className={cn("grid", className)}>{instead}</span> : <Logo agent={agent} size={logo ?? size} className={className} />;
  const here = (e: SyntheticEvent<HTMLImageElement>) => (
    came.add(src),
    remember(faceKey, src),
    tries.delete(src),
    keep(e.currentTarget, src, size),
    setNone((n) => (n?.src === src ? null : n)),
    setGot(src),
    setShown({ key: faceKey, src })
  );
  // Keep next invisible until loaded when a previous face is shown or src is retrying/unloaded,
  // so slow or failing retries never flash blank or broken over was / <Logo>.
  const hideNext = canKeepPrev || none?.src === src || (!came.has(src) && got !== src);
  // low: one of many (the sidebar's rows), fetched after what the open page asks for.
  const next = (
    <img
      key={none?.src === src ? `${src}#${at}` : src}
      src={src}
      alt=""
      draggable={false}
      fetchPriority={low ? "low" : undefined}
      onLoad={here}
      onError={() => (setNone({ src, at }), askedAgain(src) && failed(src))}
      className={cn("absolute inset-0 size-full rounded-face object-cover", hideNext && "opacity-0")}
    />
  );
  if (instead && !was && hideNext)
    return (
      <span className={cn("relative grid", className)}>
        {instead}
        <span className="invisible absolute size-0 overflow-hidden">{next}</span>
      </span>
    );
  return (
    <span className={cn("relative grid shrink-0 place-items-center", className)} style={{ width: size, height: size }}>
      {!instead && !was && hideNext && <Logo agent={agent} size={logo ?? size} />}
      {was}
      {!gaveUp && next}
    </span>
  );
}

/** A member's own face, small (a read mark, one who is looking, the work key's, a member named in
 *  words): who it is (who.ts) as its face says it; one of another Iridium with its node's badge
 *  (nodebadge.tsx). node, avatar, agent: as its row says them (a node's channel's members). */
export function MemberFace({ size, ...m }: MemberOf & { size: number }) {
  return (
    <WithNode of={{ member: m.member, node: m.node }} size={size}>
      <MemberPic {...m} size={size} />
    </WithNode>
  );
}

type MemberOf = { member: string; name?: string; agent?: Agent; node?: string; avatar?: string };

/** MemberFace with no badge, by its ID (who.ts): an agent's (this Iridium's, its Face; another
 *  Iridium's, its face as that one gave it, AgentPic), a login's avatar ("<node>/<login>",
 *  "<node>/<app>/<login>"), an app's for one that names no login (its all, "<prefix>/*"). */
export function MemberPic({ member, name, agent, avatar, size }: MemberOf & { size: number }) {
  const d = useApps().data;
  const w = who(member);
  if (w.kind === "agent" && w.node)
    return (
      <span className="g-disc grid shrink-0 place-items-center rounded-face" style={{ width: size, height: size }}>
        <AgentPic member={w.id} avatar={avatar} agent={agent} size={size} logo={Math.round(size * 0.64)} />
      </span>
    );
  if (w.kind === "agent" && agent)
    return (
      <span className="g-disc grid shrink-0 place-items-center rounded-face" style={{ width: size, height: size }}>
        <Face id={w.session!} agent={agent} size={size} logo={Math.round(size * 0.64)} />
      </span>
    );
  const login = d?.logins.find((l) => loginID(l, d.apps) === member);
  const of = member.slice(0, Math.max(0, member.lastIndexOf("/")));
  const app = d?.apps.find((a) => appPrefix(a) === member) ?? d?.apps.find((a) => appPrefix(a) === of);
  return <Avatar src={avatar ?? (login ? login.avatar : app?.avatar)} name={name || login?.name || app?.name || member} size={size} host={!!app?.host} />;
}

/** The face of an agent of another Iridium's (who.ts), member its id here: as that Iridium gave
 *  it (avatar, the user's; else its login's here, a node's app's login), none: its kind's logo
 *  (agent; not said, an Iridium's mark). Nothing of it is asked of this Iridium's own faces. */
export function AgentPic({ member, avatar, agent, size, logo }: { member: string; avatar?: string; agent?: Agent; size: number; logo?: number }) {
  const d = useApps().data;
  const src = avatar ?? d?.logins.find((l) => loginID(l, d.apps) === member)?.avatar ?? "";
  return <Face id={member} agent={agent ?? ("link" as Agent)} size={size} logo={logo} src={src} />;
}

/** A channel's agent as FaceStack draws it: its session, its harness, and where its face is when
 *  known otherwise (Face's src: one another Iridium runs, a node's channel's, as its row gives it). */
export type StackMember = { id: string; agent: Agent; src?: string };

/** A channel of several agents with no face of its own (kumo's channels: the user, 2026-11-16):
 *  its first two agents' own faces (their models'), one at the top left, one at the bottom right
 *  over it, in a box size across; one alone, its face. */
export function FaceStack({ members, size }: { members: StackMember[]; size: number }) {
  const [a, b] = members;
  if (!a) return null;
  if (!b) return <Face id={a.id} agent={a.agent} src={a.src} size={size} logo={Math.round(size * 0.57)} />;
  const each = Math.round(size * 0.66);
  const disc = (m: typeof a, at: string) => (
    <span className={cn("absolute grid place-items-center rounded-face bg-disc", at)} style={{ width: each, height: each, boxShadow: "inset 0 0 0 0.5px var(--disc-edge), 0 0 0 1.5px var(--row-bg, var(--paper))" }}>
      <Face id={m.id} agent={m.agent} src={m.src} size={each} logo={Math.round(each * 0.62)} />
    </span>
  );
  return (
    <span className="relative block shrink-0" style={{ width: size, height: size }}>
      {disc(a, "top-0 left-0")}
      {disc(b, "right-0 bottom-0")}
    </span>
  );
}
