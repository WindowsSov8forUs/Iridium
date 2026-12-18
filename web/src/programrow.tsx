import { useEffect, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { write } from "./api/client";
import { useQuery } from "./api/query";
import { t } from "./i18n";
import { programsPath, programsQ, type Action, type Program } from "./programs";
import { errText, toast } from "./toast";
import { Field, KEY } from "./rows";
import { cn, useSure } from "./ui";

export function usePrograms(enabled: boolean) {
  const qc = useQueryClient();
  const seen = useRef(new Map<string, number>());
  const { data } = useQuery({ ...programsQ, enabled, refetchInterval: (q) => q.state.data?.some((r) => r.running) ? 750 : 10000 });
  useEffect(() => {
    if (!enabled) return;
    for (const row of data ?? []) {
      if (!row.changed || row.running || seen.current.get(row.agent) === row.changed) continue;
      seen.current.set(row.agent, row.changed);
      for (const key of ["agents", "apps", "agent-choices"]) void qc.invalidateQueries({ queryKey: [key] });
    }
  }, [data, enabled, qc]);
  return enabled ? data : undefined;
}

const actionLabel = (action: Action) => t(action === "addon-install" ? "pkg.install" : `pkg.${action}`);

function Command({ action, row, run, disabled }: { action: Action; row: Program; run: () => void; disabled?: boolean }) {
  const idle = action === "addon-install" || action === "addon-remove" ? 0 : row.idle;
  const safe = action === "check" || action === "addon-install" || (!idle && (action === "install" || action === "upgrade"));
  const { armed, disarm, press } = useSure(run, safe, idle);
  const label = actionLabel(action);
  // Claude's native launcher: what is kept said as its removal is confirmed (not a line of its own).
  const sure = action === "uninstall" && row.agent === "claude" && row.source === "native" && !idle ? t("pkg.uninstallKeep") : t(idle ? "pkg.stop" : "pkg.confirm", { action: label, n: idle });
  return <button type="button" disabled={disabled} className={cn(KEY, armed || action === "uninstall" || action === "addon-remove" ? "text-err" : undefined, armed && "g-picked")}
    onClick={press} onBlur={disarm}>{armed ? sure : label}</button>;
}

const progress = {
  detect: "pkg.detect", check: "pkg.checking", install: "pkg.installing", upgrade: "pkg.upgrading",
  reinstall: "pkg.reinstalling", uninstall: "pkg.uninstalling",
  "addon-install": "pkg.installing", "addon-remove": "pkg.removing",
} as const;

/** Where a kind's program came from, in a word. */
export const programSource = (row: Program) => row.source === "native" ? t("pkg.native") : row.source === "manual" ? t("pkg.manual") :
  row.source === "brew" ? "Homebrew" : row.source;

/** A newer version than the one installed, where one is known. */
export const programNewer = (row: Program) => !!row.latest && !!row.version && row.version !== row.latest ? row.latest : "";

/** A kind's keys at the foot of its block (检查更新, 升级, 重装, 卸载), greyed while it runs or asks
 *  (all but 检查更新); while a job runs, its stage instead; a failure under them. */
export function ProgramRow({ row }: { row: Program }) {
  const [pending, setPending] = useState<Action>();
  const qc = useQueryClient();
  const run = async (action: Action, addon?: string) => {
    setPending(action);
    try {
      const options = addon ? { addon } : { stopIdle: action !== "check" && row.idle > 0 };
      const job = await write<Program>("POST", programsPath, { agent: row.agent, action, ...options });
      // An older poll must not overwrite the accepted job. Counts come from GET only.
      await qc.cancelQueries({ queryKey: programsQ.queryKey });
      qc.setQueryData<Program[]>(programsQ.queryKey, (rows) =>
        rows?.map((p) => p.agent === job.agent ? { ...job, idle: p.idle, busy: p.busy } : p));
      await qc.invalidateQueries({ queryKey: programsQ.queryKey });
    } catch (e) {
      toast(actionLabel(action), { error: true, description: errText(e) });
    } finally {
      setPending(undefined);
    }
  };
  const running = pending ?? row.running;
  const changingAddon = running === "addon-install" || running === "addon-remove";
  const stage = row.running && row.running === running ? row.log?.at(-1) : undefined;
  const current = !!row.version && row.version === row.latest;
  const actions = row.actions?.filter((a) => a !== "upgrade" || !current) ?? [];
  return <>
    {row.agent === "dsh" && <div className="px-2.5 pt-1 text-right text-xs leading-5 text-ink-3">{t("pkg.desktop")}</div>}
    {row.addons?.map((addon) => {
      const action = addon.installed ? "addon-remove" : "addon-install";
      const status = addon.other || (addon.installed ? t("home.installed") : t("home.notInstalled"));
      return (
        <Field key={addon.id} label={t("pkg.usageAddon")}>
          {changingAddon ? <span role="status">{t(progress[running])}</span> : <>
            <span className="min-w-0 truncate text-xs text-ink-3" title={addon.other || addon.package}>
              {status}
            </span>
            {addon.version && <span className="shrink-0 font-mono text-xs text-ink-3 tabular-nums">{addon.version}</span>}
            {!addon.other && <Command row={row} action={action} disabled={!!running} run={() => void run(action, addon.id)} />}
          </>}
        </Field>
      );
    })}
    <div className="no-bar flex min-h-10 items-center justify-end gap-1.5 overflow-x-auto px-2.5 py-1">
      {running && !changingAddon ? <span role="status" className="text-sm text-ink-2">
        {t(progress[running])}
        {(stage === "preflight" || stage === "verify") && <span className="ml-2 text-xs text-ink-3">{t(`pkg.${stage}`)}</span>}
      </span> : <>
        <Command row={row} action="check" run={() => void run("check")} disabled={changingAddon} />
        {actions.map((a) => <Command key={a} row={row} action={a} disabled={changingAddon || row.busy > 0} run={() => void run(a)} />)}
      </>}
    </div>
    {!running && row.error && <div role="alert" className="px-2.5 text-xs leading-5 select-text break-all text-err">{row.error}</div>}
  </>;
}
