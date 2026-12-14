import { useQueryClient } from "@tanstack/react-query";
import { Eye, EyeOff, Plus, Trash2 } from "lucide-react";
import { useMemo, useState, type FormEvent } from "react";
import { api } from "./api/client";
import { useQuery } from "./api/query";
import type { NamePoolEntry } from "./api/types.gen";
import { Marked } from "./colors";
import { t, useLang } from "./i18n";
import { namePoolQ } from "./namepoolopen";
import { openChat } from "./route";
import { errText, toast } from "./toast";
import { agentName, cn } from "./ui";

type Filter = "all" | "universal" | "model" | "claude" | "codex" | "agy" | "dsh" | "pi";

const AGENTS = ["claude", "codex", "agy", "dsh", "pi"] as const;

function matchesFilter(e: NamePoolEntry, f: Filter): boolean {
  const scopes = e.scopes ?? [];
  if (f === "all") return true;
  if (f === "universal") return scopes.length === 0;
  if (f === "model") return scopes.some((s) => s.includes("/"));
  return scopes.some((s) => s === f || s.startsWith(f + "/"));
}

function scopeLabel(scopes?: string[]): string {
  if (!scopes?.length) return "*";
  return scopes.join(", ");
}

export function NamePoolBoard({ close }: { close?: () => void }) {
  useLang();
  const qc = useQueryClient();
  const q = useQuery(namePoolQ);
  const data = q.data;
  const [reveal, setReveal] = useState(false);
  const [filter, setFilter] = useState<Filter>("all");
  const [adding, setAdding] = useState(false);
  const [namesText, setNamesText] = useState("");
  const [scopeText, setScopeText] = useState("");
  const [busy, setBusy] = useState(false);

  const entries = useMemo(() => {
    const list = (data?.entries ?? []).filter((e) => matchesFilter(e, filter));
    // Active first, then unlocked, then locked; alphabetical within each group.
    return [...list].sort((a, b) => {
      const rank = (x: NamePoolEntry) => (x.active ? 0 : x.usedEver ? 1 : 2);
      const d = rank(a) - rank(b);
      return d !== 0 ? d : a.name.localeCompare(b.name);
    });
  }, [data?.entries, filter]);

  const filterTabs = useMemo(() => {
    const all = data?.entries ?? [];
    const tabs: { id: Filter; label: string }[] = [
      { id: "all", label: t("names.all") },
      { id: "universal", label: t("names.universal") },
    ];
    for (const a of AGENTS) {
      if (all.some((e) => matchesFilter(e, a))) {
        tabs.push({ id: a, label: agentName(a) });
      }
    }
    if (all.some((e) => matchesFilter(e, "model"))) {
      tabs.push({ id: "model", label: t("names.model") });
    }
    return tabs;
  }, [data?.entries]);

  const onAdd = async (ev: FormEvent) => {
    ev.preventDefault();
    const names = namesText
      .replace(/[,，、\n\r\t]+/g, " ")
      .trim()
      .split(/\s+/)
      .filter(Boolean);
    if (!names.length || busy) return;
    const scopes = scopeText
      .split(",")
      .map((s) => s.trim())
      .filter(Boolean);
    setBusy(true);
    try {
      const res = await api.addNamePool({ names, ...(scopes.length ? { scopes } : {}) });
      toast(t("names.added", { added: res.added, updated: res.updated }));
      setNamesText("");
      setScopeText("");
      setAdding(false);
      await qc.invalidateQueries({ queryKey: namePoolQ.queryKey });
    } catch (e) {
      toast(errText(e));
    } finally {
      setBusy(false);
    }
  };

  const onRemove = async (name: string) => {
    if (busy) return;
    setBusy(true);
    try {
      await api.removeNamePool([name]);
      toast(t("names.removed", { name }));
      await qc.invalidateQueries({ queryKey: namePoolQ.queryKey });
    } catch (e) {
      toast(errText(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="text-xs text-ink-3 tabular-nums">
          {data ? t("names.stats", { total: data.total, active: data.active, free: data.free }) : t("msg.loading")}
        </span>
        <div className="flex items-center gap-1.5">
          <button
            type="button"
            onClick={() => setReveal((v) => !v)}
            className={cn(
              "g-press inline-flex h-8 items-center gap-1.5 rounded-lg border border-edge px-2.5 text-xs font-medium text-ink-2 hover:text-ink",
              reveal && "g-picked text-ink",
            )}
          >
            {reveal ? <Eye size={13} /> : <EyeOff size={13} />}
            {reveal ? t("names.manage") : t("names.dex")}
          </button>
          <button
            type="button"
            onClick={() => setAdding((v) => !v)}
            className={cn(
              "g-press inline-flex h-8 items-center gap-1 rounded-lg border border-edge px-2.5 text-xs font-medium text-ink-2 hover:text-ink",
              adding && "g-picked text-ink",
            )}
          >
            <Plus size={13} />
            {t("names.add")}
          </button>
        </div>
      </div>

      {adding && (
        <form onSubmit={(e) => void onAdd(e)} className="flex flex-col gap-2 rounded-xl border border-edge bg-paper p-3">
          <textarea
            rows={2}
            value={namesText}
            onChange={(e) => setNamesText(e.target.value)}
            placeholder={t("names.namesPlaceholder")}
            className="w-full resize-none rounded-lg border border-edge bg-transparent px-2.5 py-2 text-sm text-ink placeholder:text-ink-3 focus:outline-none"
          />
          <div className="flex items-center gap-2">
            <input
              type="text"
              value={scopeText}
              onChange={(e) => setScopeText(e.target.value)}
              placeholder={t("names.scopePlaceholder")}
              className="h-8 min-w-0 flex-1 rounded-lg border border-edge bg-transparent px-2.5 text-xs text-ink placeholder:text-ink-3 focus:outline-none"
            />
            <button
              type="submit"
              disabled={busy || !namesText.trim()}
              className="g-press h-8 shrink-0 rounded-lg bg-ink px-3 text-xs font-medium text-on-ink disabled:opacity-40"
            >
              {t("names.add")}
            </button>
          </div>
        </form>
      )}

      <div className="no-bar flex items-center gap-1.5 overflow-x-auto pb-0.5">
        {filterTabs.map((tab) => (
          <button
            key={tab.id}
            type="button"
            onClick={() => setFilter(tab.id)}
            className={cn(
              "g-press h-7 shrink-0 rounded-full px-2.5 text-xs font-medium text-ink-2 hover:text-ink",
              filter === tab.id ? "g-picked text-ink" : "border border-edge/70",
            )}
          >
            {tab.label}
          </button>
        ))}
      </div>

      {!entries.length ? (
        <p className="py-10 text-center text-sm text-ink-3">{t("names.empty")}</p>
      ) : (
        <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 md:grid-cols-4">
          {entries.map((e) => {
            const unlocked = !!(e.active || e.usedEver);
            const shown = reveal || unlocked;
            const scope = scopeLabel(e.scopes);
            const sub = e.active
              ? [e.agent ? agentName(e.agent) : "", e.model].filter(Boolean).join(" · ") || t("names.active")
              : unlocked
                ? t("names.used")
                : t("names.locked");
            return (
              <div
                key={e.name}
                onClick={() => {
                  if (e.active && e.session) {
                    openChat(e.session);
                    close?.();
                  }
                }}
                className={cn(
                  "group relative flex min-h-18 flex-col justify-between rounded-xl border px-3 py-2.5 transition-colors",
                  e.active
                    ? "cursor-pointer border-edge bg-paper hover:border-ink-3/50"
                    : unlocked
                      ? "border-edge/70 bg-paper/70"
                      : "border-dashed border-edge/60 bg-transparent",
                )}
              >
                <div className="flex items-start justify-between gap-1.5">
                  <div className="min-w-0 truncate text-sm font-medium">
                    {e.active ? (
                      <Marked color={e.color}>{e.name}</Marked>
                    ) : shown ? (
                      <span className={cn(unlocked ? "text-ink-2" : "text-ink-3")}>{e.name}</span>
                    ) : (
                      <span className="font-mono tracking-widest text-ink-3 select-none">???</span>
                    )}
                  </div>
                  {reveal && (
                    <button
                      type="button"
                      disabled={busy}
                      aria-label={t("names.removed", { name: e.name })}
                      onClick={(ev) => {
                        ev.stopPropagation();
                        void onRemove(e.name);
                      }}
                      className="g-press -mr-1 -mt-0.5 rounded p-1 text-ink-3 opacity-70 hover:text-err hover:opacity-100"
                    >
                      <Trash2 size={12} />
                    </button>
                  )}
                </div>
                <div className="mt-1.5 flex items-center justify-between gap-1 text-[11px] text-ink-3">
                  <span className="min-w-0 truncate">{sub}</span>
                  {scope !== "*" && <span className="max-w-20 shrink-0 truncate rounded bg-edge/50 px-1 py-0.5 font-mono text-[10px]">{scope}</span>}
                </div>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
