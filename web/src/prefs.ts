// My settings for the page (kumo, 2026-11-30): the sidebar's view, nested (the default) or flat.
// Kept by the server under my login, so they follow me to every device (internal/server/prefs.go);
// the carried "prefs" moves as anyone's change, and the page asks again for its own. Kept on the
// device too: the list is drawn in my view from its first frame.
import { useEffect } from "react";
import { api, missing, queryClient } from "./api/client";
import type { Prefs, SidebarView } from "./api/types.gen";
import { useQuery } from "./api/query";
import { t } from "./i18n";
import { useCarried } from "./store";
import { errText, toast } from "./toast";
import { keep, kept } from "./ui";

const KEY = ["prefs"];
const STORED = "prefs";
const NONE: Prefs = { sidebar: "nested" };

const stored = (): Prefs | undefined => {
  try {
    const p = JSON.parse(kept(STORED) ?? "null") as Prefs | null;
    return p && typeof p.sidebar === "string" ? p : undefined;
  } catch {
    return undefined;
  }
};

const prefsQ = {
  queryKey: KEY,
  queryFn: () =>
    api.prefs().then(
      (p) => (keep(STORED, JSON.stringify(p)), p),
      (e) => (missing(e) ? NONE : Promise.reject(e)),
    ),
  initialData: stored,
  initialDataUpdatedAt: 0,
  staleTime: 30_000,
};

/** The carried count last asked again for. */
let seen: number | undefined;

/** My settings, as last known. */
export function usePrefs(): Prefs {
  const v = useCarried<number>("prefs");
  useEffect(() => {
    if (v === undefined || v === seen) return;
    const first = seen === undefined;
    seen = v;
    if (!first) void queryClient.invalidateQueries({ queryKey: KEY });
  }, [v]);
  return useQuery(prefsQ, queryClient).data ?? NONE;
}

/** How the sidebar draws its groups and folders: flat, or nested (anything else). */
export const useSidebarView = (): SidebarView => (usePrefs().sidebar === "flat" ? "flat" : "nested");

/** The sidebar drawn as v: so at once, then told the server; failed, as it was. */
export function setSidebarView(v: SidebarView) {
  const was = queryClient.getQueryData<Prefs>(KEY) ?? stored() ?? NONE;
  if (was.sidebar === v) return;
  void queryClient.cancelQueries({ queryKey: KEY });
  const shown = { ...was, sidebar: v };
  queryClient.setQueryData<Prefs>(KEY, shown);
  keep(STORED, JSON.stringify(shown));
  void api.patchPrefs({ sidebar: v }).then(
    (p) => (queryClient.setQueryData(KEY, p), keep(STORED, JSON.stringify(p))),
    (e: unknown) => {
      queryClient.setQueryData(KEY, was);
      keep(STORED, JSON.stringify(was));
      toast(t("err.action"), { error: true, description: errText(e) });
    },
  );
}
