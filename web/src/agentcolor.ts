// Agent colours are assigned by the hosting node. Local rows take precedence
// over cached state. For a linked agent use the hosting node's state.
import { get } from "./api/client";
import { currentPicks, patchPick } from "./chat/channel/picks";
import { colorConflicts } from "./tagcolor";
import type { Card } from "./chat/channel/hand";
import { previewQuery, previewQueue } from "./chat/channel/preview";
import type { Color, ColorPreview, SessionState } from "./api/types.gen";
import { useCarriedPick, useRowField } from "./store";
import { isAgent, localSession, recordID, recordOf } from "./who";

export function useAgentColor(a: { session: string; member: string; node?: string; person?: boolean; via?: string } | undefined): Color | undefined {
  const here = a && !a.person ? localSession(a) : undefined;
  const color = useRowField(here, (row) => row && (row.color ?? ""));
  const id = a && !a.person ? (here ?? (a.member && isAgent(a.member) ? recordOf(a) : a.node && a.session ? recordID(a.session, a.node) : null)) : null;
  return useCarriedPick<SessionState, Color | undefined>(
    id ? "session:" + id : null,
    (st) => (color !== undefined && !st?.node ? color : st?.color) || undefined,
  );
}

export const handColor = (card: Card) => card.body.color || card.body.previewColor;
export const handColors = (cards: readonly Card[], except?: string) =>
  cards
    .filter((c) => c.key !== except)
    .map(handColor)
    .filter((color): color is Color => !!color);

async function preview(query: URLSearchParams, used: Color[], signal: AbortSignal) {
  if (used.length) query.set("used", used.join(","));
  const { color } = await get<ColorPreview>(`/v1/internal/color-preview${query.size ? "?" + query : ""}`, { signal });
  return color;
}
export function nextMemberColor(channel: string, node: string | undefined, used: Color[]) {
  return preview(previewQuery(channel, node), used, AbortSignal.timeout(1500));
}

export const enqueueColorPreview = previewQueue(async (channel, card, query, signal, clicked) => {
  if (!clicked && card.body.previewColor) return;
  const used = handColors(currentPicks(channel));
  const color = await preview(query, used, signal);
  if (!color || colorConflicts(color, used)) return;
  const latest = currentPicks(channel);
  if (clicked && latest.find((c) => c.key === card.key)?.body.color !== clicked.body.color) return;
  if (colorConflicts(color, handColors(latest, card.key))) {
    enqueueColorPreview(channel, card.key, !!clicked);
    return;
  }
  patchPick(channel, card.key, { previewColor: color, ...(clicked ? { color: undefined } : {}) });
});

export function setHandColor(channel: string, card: Card, color: Color) {
  const original = card.body.previewColor;
  if (!color && (!original || colorConflicts(original, handColors(currentPicks(channel), card.key)))) {
    patchPick(channel, card.key, { color: undefined, previewColor: undefined });
    enqueueColorPreview(channel, card.key);
  } else patchPick(channel, card.key, { color: color || undefined });
}
