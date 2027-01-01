import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { api, queryClient } from "./api/client";
import type { App, Apps, Me, Template, Appearance } from "./api/types.gen";
import { useQueries, useQuery } from "./api/query";
import { getCarried, useCarried } from "./store";
import { keptQuery, agentsAt, appsAt, canUseAll, useMe, useApps } from "./data";
import { farNode, nodeIn, type NodeInfo } from "./node";
import { hostPersonasQ } from "./persona";
import { t } from "./i18n";
import { toast, errText } from "./toast";
import { lately } from "./prefetch";
import { openRoles } from "./rolesopen";

type Library = "templates" | "appearances";
const version = (k: Library) => getCarried<number>(k) ?? 0;

export const templatesQ = (node?: string, channel?: string, rev = version("templates")) => ({
  queryKey: ["templates", rev, node ?? "", channel ?? ""],
  staleTime: 30_000,
  ...keptQuery(["templates", node, channel].join(":"), (client) => client.templates(node, channel)),
});

export function useTemplates(node?: string, channel?: string) {
  const v = useCarried<number>("templates") ?? 0;
  const me = useMe().data;
  const enabled = !!node || canUseAll(me) || !!me?.guilds?.length;
  const result = useQuery({ ...templatesQ(node, channel, v), enabled });
  return enabled ? (result.data ?? []) : [];
}

export const appearancesQ = (node?: string, channel?: string, rev = version("appearances")) => ({
  queryKey: ["appearances", rev, node ?? "", channel ?? ""],
  staleTime: 30_000,
  ...keptQuery(["appearances", node, channel].join(":"), (client) => client.appearances(node, channel)),
});

export function useAppearances(node?: string, channel?: string) {
  const v = useCarried<number>("appearances") ?? 0;
  const me = useMe().data;
  const enabled = !!node || canUseAll(me) || !!me?.guilds?.length;
  const result = useQuery({ ...appearancesQ(node, channel, v), enabled });
  return enabled ? (result.data ?? []) : [];
}

export const rolePeers = (apps: readonly App[]) =>
  apps.filter(
    (a) =>
      a.type === "iridium" &&
      a.online &&
      !a.inOnly &&
      !a.old &&
      (!!a.far || !!a.shares?.length || !!a.linkGrant?.admin || !!a.linkGrant?.all || !!a.linkGrant?.bash || !!a.linkGrant?.guilds?.length),
  );

// A peer's ID is stable across links, even when the display names differ.
// Prefer direct links and use the channel host for the remaining peers.
type Source = { source: string; name: string; info?: NodeInfo; node?: string; channel?: string };
export type ScopedCard<T> = T & { origin: Source };
function cardSources(channel: string, me?: Me | null, local?: Apps | null, remote?: Apps | null) {
  const host = farNode(channel);
  const out: Source[] = [];
  const seen = new Set([me?.node, host]);
  if (host) {
    const info = nodeIn(host, local?.apps);
    out.push({ source: host, name: info.name, info, channel });
  }
  if (canUseAll(me) || me?.guilds?.length) out.push({ source: "", name: local?.ownName || t("term.local") });
  const add = (apps?: Apps | null, via?: string) => {
    for (const app of rolePeers(apps?.apps ?? [])) {
      if (seen.has(app.id)) continue;
      seen.add(app.id);
      const source = via ? via + "/" + app.id : app.id;
      out.push({ source, name: app.name, info: { ...nodeIn(app.id, apps?.apps), id: source }, node: app.id, channel: via ? channel : undefined });
    }
  };
  add(local);
  if (host) add(remote, host);
  return out;
}

function useCardSources(channel: string) {
  const me = useMe().data;
  const local = useApps().data;
  const remote = useQuery({ ...appsAt(channel), enabled: !!farNode(channel), retry: false });
  return cardSources(channel, me, local, remote.data);
}

function scoped<T>(sources: Source[], results: readonly { data?: T[]; isError: boolean }[]): ScopedCard<T>[] {
  return results.flatMap((result, i) => (result.isError ? [] : (result.data ?? []).map((item) => ({ ...item, origin: sources[i]! }))));
}
// An empty hand mounts with the page. Opening a picker explicitly uses its
// regular query freshness, like pointing at the invite button.
function libraryQuery<T extends { queryKey: readonly unknown[] }>(qc: QueryClient, q: T, idle: boolean) {
  const fetch = !idle || !lately(qc, q.queryKey);
  return { ...q, retry: false, refetchOnMount: fetch, retryOnMount: fetch };
}

export function useChannelTemplates(channel: string, idle = false) {
  const qc = useQueryClient();
  const sources = useCardSources(channel);
  const rev = useCarried<number>("templates") ?? 0;
  const queries = sources.map((s) => libraryQuery(qc, templatesQ(s.node, s.channel, rev), idle));
  return scoped<Template>(sources, useQueries({ queries }));
}
export function useChannelAppearances(channel: string, idle = false) {
  const qc = useQueryClient();
  const sources = useCardSources(channel);
  const rev = useCarried<number>("appearances") ?? 0;
  const queries = sources.map((s) => libraryQuery(qc, appearancesQ(s.node, s.channel, rev), idle));
  return scoped<Appearance>(sources, useQueries({ queries }));
}
export function findCard<T extends { id: string }>(items: ScopedCard<T>[], id?: string, source = "") {
  return items.find((item) => item.id === id && item.origin.source === source);
}

export function prefetchChannelCards(channel: string, qc = queryClient, idle = true) {
  const local = qc.getQueryData<Apps>(["apps"]);
  const remote = farNode(channel) ? qc.getQueryData<Apps>(appsAt(channel).queryKey) : undefined;
  for (const src of cardSources(channel, qc.getQueryData<Me>(["me"]), local, remote)) {
    const templates = templatesQ(src.node, src.channel);
    const appearances = appearancesQ(src.node, src.channel);
    if (!idle || !lately(qc, templates.queryKey)) void qc.prefetchQuery({ ...templates, retry: false });
    if (!idle || !lately(qc, appearances.queryKey)) void qc.prefetchQuery({ ...appearances, retry: false });
  }
}

export function prefetchRoles(node?: string, channel?: string, qc = queryClient) {
  void qc.prefetchQuery(templatesQ(node, channel));
  void qc.prefetchQuery(appearancesQ(node, channel));
}
export function rolesAheadAt(qc: QueryClient) {
  prefetchRoles(undefined, undefined, qc);
  void qc.prefetchQuery(hostPersonasQ);
  for (const a of rolePeers(qc.getQueryData<{ apps: App[] }>(["apps"])?.apps ?? [])) prefetchRoles(a.id, undefined, qc);
}
export function rolesBoardAhead() {
  void import("./manage").catch(() => {});
  rolesAheadAt(queryClient);
}
export function prefetchLinkedHand(channel: string) {
  prefetchChannelCards(channel);
  void queryClient.prefetchQuery(appsAt(channel)).then(() => prefetchChannelCards(channel));
  void queryClient.prefetchQuery(agentsAt(channel));
  void queryClient.prefetchQuery(recentKindsQ(channel));
}

async function saveCard(kind: Library, session: string, over?: string) {
  try {
    const input = { session, over };
    const saved = kind === "templates" ? await api.newTemplate(input) : await api.newAppearance(input);
    // The toast can open the editor before the list or its next revision arrives.
    const key = kind === "templates" ? templatesQ().queryKey : appearancesQ().queryKey;
    queryClient.setQueryData<(typeof saved)[]>(key, (old) => [...(old ?? []).filter((x) => x.id !== saved.id), saved]);
    void queryClient.invalidateQueries({ queryKey: [kind] });
    toast(t(kind === "templates" ? "profile.roleSaved" : "profile.decorSaved"), { description: saved.name, open: () => openRoles(kind + ":" + saved.id) });
    return saved;
  } catch (e) {
    toast(t("err.action"), { error: true, description: errText(e) });
  }
}
export const saveAsTemplate = (session: string, over?: string) => saveCard("templates", session, over);
export const saveAsAppearance = (session: string, over?: string) => saveCard("appearances", session, over);

export const recentKindsQ = (channel?: string, v = getCarried<number>("modeluses") ?? 0, scope: "me" | "all" = "me") => ({
  queryKey: scope === "all" ? ["modeluses", v, channel ?? "", "all"] : ["modeluses", v, channel ?? ""],
  staleTime: 30_000,
  ...keptQuery(scope === "all" ? `modeluses:${channel ?? ""}:all` : "modeluses:" + (channel ?? ""), (client) => client.recentKindsUsed(channel, scope)),
});
