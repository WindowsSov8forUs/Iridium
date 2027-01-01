// Faces (docs/channels.md "头像"; the user, 2026-11-13): a session's agent's, under the session's
// id; a channel's as a channel (channel), under the channel's id. One with none of its own has the one last given to a session of its model; with
// neither, the harness's logo.
import { useState, useSyncExternalStore, type ReactNode, type SyntheticEvent } from "react";
import type { Agent, ChannelAgent, Session } from "../../api/types.gen";
import { useApps } from "../../data";
import { stackShadow, stackSlots, type StackSlot } from "../../facestack";
import { farNode } from "../../node";
import { hasPicCame, keepPicBitmap, keptPicAny, KeptBitmap, notePicCame, picToken } from "../../piccache";
import { useCarried } from "../../store";
import { AGAIN_AFTER, opened } from "../../stream";
import { PackFrame } from "../../packs";
import { agentOfRecord, appPrefix, localSession, loginID, personPattern, recordID, who } from "../../who";
import type { AgentRow } from "./lib";
import { Avatar, cn, Logo } from "../../ui";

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

// A face whose picture did not come though the server has one (its version from the state
// "faces"): a link that dropped, a request turned away as the stream opened again (otae-c,
// 2026-12-06: the agents' faces stayed their logos till the page was loaded anew). Asked for
// again as the stream opens again or a linked node is back online, and a while after each failure
// since (2 s, 10 s, a minute); one under no version of its own (a session Iridium does not host,
// which may have none) is not.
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
const tries = new Map<string, number>();
opened.add(() => {
  tries.clear();
  askAgain();
});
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
  const [got, setGot] = useState<string | null>(() => (src && hasPicCame(src) ? src : null));
  // Whether this mounted <img> has loaded the current src: once loaded, show native <img> directly
  // and unmount any frame-0 <KeptBitmap> so mobile browsers never blank persistent avatar canvases.
  const [imgReady, setImgReady] = useState<string | null>(null);
  const [brokenBmp, setBrokenBmp] = useState<ImageBitmap | null>(null);
  // The picture shown: the last that came for this face, kept while the next one loads or fails,
  // so a face asked for again or failing during a node restart does not flash back to <Logo>.
  const [shown, setShown] = useState<{ key: string; src: string } | null>(() => {
    if (src && hasPicCame(src)) return { key: faceKey, src };
    const prev = lastShown.get(faceKey);
    return prev ? { key: faceKey, src: prev } : null;
  });
  const frame = channel ? null : <PackFrame who={agentOfRecord(id)} size={size} />;
  const bare = () =>
    instead ? (
      <span className={cn("grid", className)}>{instead}</span>
    ) : (
      <span className={cn("relative grid place-items-center", className)}>
        <Logo agent={agent} size={logo ?? size} />
        {frame && <span className="absolute" style={{ width: size, height: size }}>{frame}</span>}
      </span>
    );
  if (!src) {
    if (imgReady !== null) setImgReady(null);
    if (given === undefined && own === "") lastShown.delete(faceKey);
    return bare();
  }
  const ready = imgReady === src && none?.src !== src;
  const prevSrc = shown?.key === faceKey ? shown.src : (lastShown.get(faceKey) ?? null);
  const rawBitmap = ready ? undefined : (keptPicAny(src, size) ?? (prevSrc ? keptPicAny(prevSrc, size) : undefined));
  const fallbackBitmap = rawBitmap && rawBitmap !== brokenBmp ? rawBitmap : undefined;
  const canKeepPrev = !ready && (!!fallbackBitmap || (!!prevSrc && prevSrc !== src));
  const was = canKeepPrev
    ? fallbackBitmap
      ? <KeptBitmap key={`kept:${prevSrc ?? src}`} b={fallbackBitmap} onBroken={() => setBrokenBmp(fallbackBitmap)} />
      : <img key={`prev:${prevSrc!}`} src={prevSrc!} alt="" draggable={false} className="absolute inset-0 size-full rounded-face object-cover" />
    : null;
  if (gaveUp && !was) return bare();
  const here = (e: SyntheticEvent<HTMLImageElement>) => (
    notePicCame(src),
    remember(faceKey, src),
    tries.delete(src),
    keepPicBitmap(e.currentTarget, src, size),
    setNone((n) => (n?.src === src ? null : n)),
    setGot(src),
    setShown({ key: faceKey, src }),
    setImgReady(src)
  );
  // Keep next invisible until loaded when a previous face is shown or src is retrying/unloaded,
  // so slow or failing retries never flash blank or broken over was / <Logo>.
  const hideNext = !ready && (canKeepPrev || none?.src === src || (!hasPicCame(src) && got !== src));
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
    <span className={cn("face-box relative grid shrink-0 place-items-center", className)} style={{ width: size, height: size }}>
      {!instead && !was && hideNext && <Logo agent={agent} size={logo ?? size} />}
      {was}
      {!gaveUp && next}
      {frame}
    </span>
  );
}

/** A member's inline face in an @mention (messages and composer alike). */
export function NickFace({ m, size = 14 }: { m: AgentRow; size?: number }) {
  return localSession(m) === undefined ? <MemberPic member={m.member} name={m.nick} avatar={m.avatar} agent={m.agent || undefined} node={m.node} size={size} /> : <Face id={m.session} agent={m.agent} src={m.avatar} size={size} />;
}

/** A member's own face, small (a read mark, one who is looking, the work key's, a member named in
 *  words): who it is (who.ts) as its face says it; one of another Iridium with its node's badge
 *  (nodebadge.tsx). node, avatar, agent: as its row says them (a node's channel's members). */
export function MemberFace({ size, ...m }: MemberOf & { size: number }) {
  return <MemberPic {...m} size={size} />;
}

type MemberOf = { member: string; name?: string; agent?: Agent; node?: string; avatar?: string };

type AppsSnap = ReturnType<typeof useApps>["data"];

/** MemberFace with no badge, using pre-fetched apps data so virtualized lists do not create a
 *  React Query observer per avatar cell. */
export function MemberPicView({ member, name, agent, avatar, size, apps }: MemberOf & { size: number; apps?: AppsSnap }) {
  const w = who(member);
  if (w.kind === "agent" && w.node)
    return (
      <span className="g-disc grid shrink-0 place-items-center rounded-face" style={{ width: size, height: size }}>
        <AgentPicView member={w.id} avatar={avatar} agent={agent} size={size} logo={Math.round(size * 0.64)} apps={apps} />
      </span>
    );
  if (w.kind === "agent" && agent)
    return (
      <span className="g-disc grid shrink-0 place-items-center rounded-face" style={{ width: size, height: size }}>
        <Face id={w.session!} agent={agent} src={avatar} size={size} logo={Math.round(size * 0.64)} />
      </span>
    );
  const login = apps?.logins.find((l) => loginID(l) === member);
  const of = member.slice(0, Math.max(0, member.lastIndexOf("/")));
  const app = apps?.apps.find((a) => appPrefix(a) === member) ?? apps?.apps.find((a) => appPrefix(a) === of);
  return <Avatar src={avatar ?? (login ? login.avatar : app?.avatar)} name={name || login?.name || app?.name || member} size={size} host={!!app?.host} pattern={personPattern(member)} />;
}

/** MemberFace with no badge, by its ID (who.ts): an agent's (this Iridium's, its Face; another
 *  Iridium's, its face as that one gave it, AgentPic), a login's avatar ("<node>/<login>",
 *  "<node>/bot:<id>"), an app's for one that names no login (its all, "<prefix>/*"). */
export function MemberPic(props: MemberOf & { size: number }) {
  return <MemberPicView {...props} apps={useApps().data} />;
}

function AgentPicView({ member, avatar, agent, size, logo, apps }: { member: string; avatar?: string; agent?: Agent; size: number; logo?: number; apps?: AppsSnap }) {
  const src = avatar ?? apps?.logins.find((l) => loginID(l) === member)?.avatar ?? "";
  return <Face id={member} agent={agent ?? ("link" as Agent)} size={size} logo={logo} src={src} />;
}

/** The face of an agent of another Iridium's (who.ts), member its id here: as that Iridium gave
 *  it (avatar, the user's; else its login's here, a node's app's login), none: its kind's logo
 *  (agent; not said, an Iridium's mark). Nothing of it is asked of this Iridium's own faces. */
export function AgentPic(props: { member: string; avatar?: string; agent?: Agent; size: number; logo?: number }) {
  return <AgentPicView {...props} apps={useApps().data} />;
}

/** A channel's agent as FaceStack draws it: its session, its harness, and where its face is when
 *  known otherwise (Face's src: one another Iridium runs, a node's channel's, as its row gives it). */
export type StackMember = { id: string; agent: Agent; src?: string };

/** Sidebar rows and links use the same face cache. A linked channel supplies
 *  its own agents' pictures and kinds, including for sessions also hosted here. */
export function channelFaces(s: Session, local: (id: string, index: number) => Agent | undefined): { one?: StackMember; group?: StackMember[] } {
  if (!s.agents?.length) return {};
  const node = farNode(s.id);
  const faceOf = (a: ChannelAgent, i: number): StackMember => ({
    id: recordID(a.session, node),
    agent: (node ? undefined : local(a.session, i)) ?? a.agent ?? s.agent,
    ...(node || a.avatar ? { src: a.avatar ?? "" } : {}),
  });
  if (s.agents.length > 1) return { group: s.agents.map(faceOf) };
  return s.channel ? { one: faceOf(s.agents[0]!, 0) } : {};
}

/** Identity key of a stack member's effective face, used to deduplicate identical avatars
 *  (same content-addressed image/glyph version, same explicit URL, or same fallback agent logo). */
export function stackFaceKey(m: StackMember, faces?: Record<string, string>): string {
  if (m.src !== undefined) {
    return m.src ? picToken(m.src) : `logo:${m.agent}`;
  }
  const own = faces?.[m.id];
  if (own === "") return `logo:${m.agent}`;
  if (own !== undefined) return `v:${own}`;
  return `id:${m.id}`;
}

/** First up to `limit` members with distinct effective faces, preserving order. */
export function stackDistinct(members: StackMember[], faces?: Record<string, string>, limit = 4): StackMember[] {
  const seen = new Set<string>();
  const out: StackMember[] = [];
  for (const m of members) {
    const k = stackFaceKey(m, faces);
    if (seen.has(k)) continue;
    seen.add(k);
    out.push(m);
    if (out.length >= limit) break;
  }
  return out;
}

export { stackShadow, stackSlots, type StackSlot };

/** A channel of several agents with no face of its own (kumo's channels: the user, 2026-11-16):
 *  up to four agents with distinct faces (1 full, 2 diagonal, 3–4 tilted organic cluster) in a box
 *  size across. */
export function FaceStack({ members, size }: { members: StackMember[]; size: number }) {
  const faces = useCarried<Record<string, string>>("faces");
  const shown = stackDistinct(members, faces, 4);
  if (!shown.length) return null;
  if (shown.length === 1) {
    const a = shown[0]!;
    return (
      <span className="g-disc grid shrink-0 place-items-center rounded-face" style={{ width: size, height: size }}>
        <Face id={a.id} agent={a.agent} src={a.src} size={size} logo={Math.round(size * 0.57)} />
      </span>
    );
  }
  const slots = stackSlots(shown.length, size);
  const shadow = stackShadow(size);
  return (
    <span className="relative block shrink-0" style={{ width: size, height: size }}>
      {shown.map((m, i) => {
        const slot = slots[i]!;
        return (
          <span
            key={`${m.id}:${i}`}
            className="absolute grid place-items-center rounded-face bg-disc"
            style={{ left: slot.left, top: slot.top, width: slot.size, height: slot.size, boxShadow: shadow }}
          >
            <Face id={m.id} agent={m.agent} src={m.src} size={slot.size} logo={Math.round(slot.size * 0.62)} />
          </span>
        );
      })}
    </span>
  );
}
