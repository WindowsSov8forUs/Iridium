// 公网访问: host-level public access configuration, shown and actionable only when accessing
// this machine directly (local loopback / own address, or private LAN before public origin is on).
// External logins arriving via public.origin never see or call it.
import { useQueryClient } from "@tanstack/react-query";
import { AlertCircle, Check, ChevronRight, Cloud, ExternalLink, Globe, KeyRound, LoaderCircle } from "lucide-react";
import { useState } from "react";
import { api } from "./api/client";
import { useQuery } from "./api/query";
import type { PublicState, PublicStep } from "./api/types.gen";
import { useMe } from "./data";
import { t, useLang } from "./i18n";
type TextKey = Parameters<typeof t>[0];
import { ask, inApp } from "./irapp";
import { usePasskeyFlow } from "./passkeyflow";
import { Field, SureFoot } from "./rows";
import { useCarried } from "./store";
import { errText } from "./toast";
import { cn, CopyKey } from "./ui";

export const publicQ = { queryKey: ["public"] as const, queryFn: api.publicState, staleTime: 60_000 };

/** The public address's state: direct local/LAN host admins only. */
export function usePublic(): PublicState | undefined {
  const me = useMe().data;
  const may = !!me?.local && !!me?.admin;
  const carried = useCarried<PublicState>(may ? "public" : null);
  const q = useQuery({ ...publicQ, enabled: may && carried === undefined });
  return may ? (carried ?? q.data ?? undefined) : undefined;
}

/** Compact status shown on the 公网访问 row in 设置 › Iridium (copy=false) and the home info panel. */
export function PublicLine({ copy = true }: { copy?: boolean }) {
  useLang();
  const st = usePublic();
  if (!st) return null;
  if (st.origin) {
    const up = st.method !== "cloudflare" || !!st.tunnel;
    return (
      <>
        <span className="truncate">{t(st.method === "cloudflare" ? "public.cloudflare" : "public.url")}</span>
        <span className="flex shrink-0 items-center gap-1.5 text-ink-3">
          <span className={cn("size-1.5 rounded-full", up ? "bg-run" : "bg-ink-4")} />
          {t(up ? "public.running" : "public.stopped")}
        </span>
        {copy && <CopyKey text={st.origin} />}
      </>
    );
  }
  const begun = !!st.flow?.running || !!st.flow?.steps.some((s) => s.state !== "wait");
  return <>{t(begun ? "public.starting" : "public.off")}</>;
}

const STEP_LABELS: Record<string, TextKey> = {
  cloudflared: "public.step.cloudflared",
  login: "public.step.login",
  host: "public.step.host",
  tunnel: "public.step.tunnel",
  check: "public.step.check",
};

const NOTE_LABELS: Record<string, TextKey> = {
  running: "public.note.running",
  download_failed: "public.note.download_failed",
  unauthorized: "public.note.unauthorized",
  no_domain: "public.note.no_domain",
  dns_taken: "public.note.dns_taken",
  bad_name: "public.note.bad_name",
  not_address: "public.note.not_address",
  not_https: "public.note.not_https",
  timeout: "public.note.timeout",
  not_this: "public.note.not_this",
  not_outside: "public.note.not_outside",
  forwarded_unmarked: "public.note.forwarded_unmarked",
  error: "public.note.error",
};

function stepNote(note?: string): string {
  if (!note) return "";
  if (note.startsWith("checking ")) return t("public.note.checking", { n: note.slice(9) });
  if (note.startsWith("unreachable ")) return t("public.note.unreachable", { n: note.slice(12) });
  const key = NOTE_LABELS[note];
  return key ? t(key) : note;
}

function StepRow({ step }: { step: PublicStep }) {
  const labelKey = STEP_LABELS[step.key];
  const note = stepNote(step.note);
  return (
    <div className="flex min-h-10 items-center gap-2.5 px-2 text-sm">
      <span className="grid size-4 shrink-0 place-items-center">
        {step.state === "done" ? (
          <Check size={14} className="text-run" />
        ) : step.state === "run" ? (
          <LoaderCircle size={14} className="animate-spin text-ink-2" />
        ) : step.state === "fail" ? (
          <AlertCircle size={14} className="text-err" />
        ) : (
          <span className={cn("size-1.5 rounded-full", step.state === "ask" ? "bg-ink" : "bg-ink-4")} />
        )}
      </span>
      <span className={cn("min-w-0 flex-1 truncate", step.state === "wait" ? "text-ink-3" : "text-ink")}>{labelKey ? t(labelKey) : step.key}</span>
      {note && <span className={cn("shrink-0 text-xs tabular-nums", step.state === "fail" ? "text-err" : "text-ink-3")}>{note}</span>}
    </div>
  );
}

const KEY = "g-press inline-flex h-8 shrink-0 items-center gap-1.5 rounded-md px-2.5 text-sm text-ink-2 hover:g-picked hover:text-ink disabled:opacity-50";
const PRIMARY_KEY = "g-press g-picked inline-flex h-9 shrink-0 items-center justify-center gap-1.5 rounded-lg px-3.5 text-sm font-medium text-ink disabled:opacity-50";

/** Interactive 公网访问 configuration view inside 设置 › Iridium › 公网访问. */
export function PublicAccessView() {
  useLang();
  const qc = useQueryClient();
  const me = useMe().data;
  const st = usePublic();
  const [custom, setCustom] = useState(false);
  const [url, setURL] = useState<string | undefined>();
  const [host, setHost] = useState("");
  const [working, setWorking] = useState(false);
  const [error, setError] = useState("");
  const [bound, setBound] = useState(false);

  const passkey = usePasskeyFlow(me?.login ?? "", () => {
    setBound(true);
    void qc.invalidateQueries({ queryKey: ["apps"] });
  }, { publicOrigin: st?.origin });

  const apply = async (fn: () => Promise<PublicState>) => {
    if (working) return;
    setWorking(true);
    setError("");
    try {
      const next = await fn();
      qc.setQueryData(publicQ.queryKey, next);
      void qc.invalidateQueries({ queryKey: ["me"] });
      if (!next.origin && !next.flow?.method) {
        setCustom(false);
        setURL("");
        setHost("");
        setBound(false);
      }
    } catch (e) {
      setError(errText(e));
    } finally {
      setWorking(false);
    }
  };

  if (!st) return null;
  const f = st.flow;
  const method = f?.method || "";
  const address = url ?? f?.url ?? "";

  const submitUrl = (e: React.FormEvent) => {
    e.preventDefault();
    const trimmed = address.trim();
    try {
      const u = new URL(trimmed.includes("://") ? trimmed : "https://" + trimmed);
      if (u.protocol !== "https:" || !u.hostname || u.username || u.password || u.pathname !== "/" || u.search || u.hash) throw new Error();
    } catch {
      setError(t("public.needHttps"));
      return;
    }
    const normalized = trimmed.includes("://") ? trimmed : "https://" + trimmed;
    void apply(() => (f?.method === "url" && normalized === f.url ? api.publicRetry() : api.publicStart({ method: "url", url: normalized })));
  };

  const localRow = f?.local ? (
    <Field label={t("public.local")}>
      <span className="min-w-0 truncate font-mono text-xs text-ink-2 select-text">{f.local}</span>
      <CopyKey text={f.local} />
    </Field>
  ) : null;

  const urlForm = (
    <form className="mt-1 flex items-center gap-2 px-2" onSubmit={submitUrl}>
      <input
        value={address}
        onChange={(e) => setURL(e.target.value)}
        placeholder="https://ir.example.com"
        aria-label={t("public.address")}
        required
        className="no-ring h-9 min-w-0 flex-1 rounded-lg g-field px-2.5 font-mono text-sm text-ink select-text placeholder:text-ink-3"
      />
      <button type="submit" disabled={working} className={PRIMARY_KEY}>
        {working && <LoaderCircle size={14} className="animate-spin" />}
        {t(f?.method === "url" ? "public.retry" : "public.check")}
      </button>
    </form>
  );

  if (st.origin) {
    return (
      <div className="flex flex-col pt-1">
        <Field label={t("public.address")}>
          <span className="min-w-0 truncate font-mono text-xs text-ink-2 select-text">{st.origin}</span>
          <CopyKey text={st.origin} />
        </Field>
        {me?.login && (
          <Field label={t("passkey.menu")}>
            {bound ? (
              <span className="flex items-center gap-1.5 text-xs text-ink-2">
                <Check size={14} className="text-run" />
                {t("passkey.bound")}
              </span>
            ) : (
              <div className="flex items-center gap-1">
                {passkey.link && <CopyKey text={passkey.link} />}
                <button type="button" disabled={passkey.busy} onClick={() => void passkey.bind()} className={KEY}>
                  {passkey.busy ? <LoaderCircle size={13} className="animate-spin" /> : <KeyRound size={14} />}
                  {t(passkey.waiting ? "passkey.reopen" : "public.bindInBrowser")}
                </button>
              </div>
            )}
          </Field>
        )}
        {passkey.waiting && !bound && (
          <div className="flex items-center gap-1.5 px-2.5 pt-1 text-xs text-ink-3" role="status">
            <LoaderCircle size={12} className="animate-spin" />
            {t("passkey.wait")}
          </div>
        )}
        {passkey.error && (
          <p role="alert" className="m-0 px-2.5 pt-1 text-xs text-err">
            {passkey.error}
          </p>
        )}
        {error && (
          <p role="alert" className="m-0 px-2.5 pt-1 text-xs text-err">
            {error}
          </p>
        )}
        <SureFoot label={t("public.turnOff")} sure={t("public.confirmOff")} run={() => void apply(api.publicOff)} />
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-2 pt-1">
      {!method ? (
        custom ? (
          <div className="flex flex-col gap-2">
            {localRow}
            {urlForm}
          </div>
        ) : (
          <div className="flex flex-col gap-1">
            <button
              type="button"
              disabled={working}
              onClick={() => void apply(() => api.publicStart({ method: "cloudflare" }))}
              className="g-press flex h-11 w-full items-center gap-2.5 rounded-lg px-2 text-left text-sm text-ink hover:g-picked disabled:opacity-50"
            >
              <Cloud size={16} className="shrink-0 text-ink-2" />
              <span className="min-w-0 flex-1 truncate">{t("public.cloudflare")}</span>
              <ChevronRight size={15} className="shrink-0 text-ink-4" />
            </button>
            <button
              type="button"
              disabled={working}
              onClick={() => (setCustom(true), setError(""))}
              className="g-press flex h-11 w-full items-center gap-2.5 rounded-lg px-2 text-left text-sm text-ink hover:g-picked disabled:opacity-50"
            >
              <Globe size={16} className="shrink-0 text-ink-2" />
              <span className="min-w-0 flex-1 truncate">{t("public.url")}</span>
              <ChevronRight size={15} className="shrink-0 text-ink-4" />
            </button>
          </div>
        )
      ) : (
        <div className="flex flex-col gap-2">
          <Field label={t("public.title")}>
            <span>{t(method === "cloudflare" ? "public.cloudflare" : "public.url")}</span>
          </Field>
          {method === "url" && localRow}
          <div className="flex flex-col">
            {f?.steps.map((step) => (
              <div key={step.key}>
                <StepRow step={step} />
                {step.key === "login" && f.link && (
                  <div className="flex items-center gap-1.5 px-2 pb-1">
                    {inApp() ? (
                      <button type="button" onClick={() => ask("open", f.link!)} className={PRIMARY_KEY}>
                        <ExternalLink size={14} />
                        {t("public.openBrowser")}
                      </button>
                    ) : (
                      <a href={f.link} target="_blank" rel="noreferrer" className={PRIMARY_KEY}>
                        <ExternalLink size={14} />
                        {t("public.openBrowser")}
                      </a>
                    )}
                    <CopyKey text={f.link} />
                  </div>
                )}
                {step.key === "host" && f.ask && (
                  <form
                    className="flex items-center gap-2 px-2 pb-1"
                    onSubmit={(e) => {
                      e.preventDefault();
                      void apply(() => api.publicAnswer({ host: host.trim() || f.ask! }));
                    }}
                  >
                    <input
                      value={host}
                      onChange={(e) => setHost(e.target.value)}
                      placeholder={f.ask}
                      aria-label={t("public.subdomain")}
                      className="no-ring h-9 min-w-0 flex-1 rounded-lg g-field px-2.5 font-mono text-sm text-ink select-text placeholder:text-ink-3"
                    />
                    {f.domain && <span className="shrink-0 font-mono text-xs text-ink-3">.{f.domain}</span>}
                    <button type="submit" disabled={working} className={PRIMARY_KEY}>
                      {t("welcome.next")}
                    </button>
                  </form>
                )}
              </div>
            ))}
          </div>
          {method === "url" && !f?.running && !f?.done && urlForm}
          {method !== "url" && !f?.running && !f?.done && (
            <div className="flex justify-end px-2 pt-1">
              <button type="button" disabled={working} onClick={() => void apply(api.publicRetry)} className={PRIMARY_KEY}>
                {t("public.retry")}
              </button>
            </div>
          )}
        </div>
      )}
      {error && (
        <p role="alert" className="m-0 px-2 text-xs text-err">
          {error}
        </p>
      )}
    </div>
  );
}
