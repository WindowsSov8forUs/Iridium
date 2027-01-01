// The head of 计算节点: what this computer's own processes use (procmon), all of them or one.
import { useState } from "react";
import { cn } from "../ui";
import { memText, type ConsoleState, type ProcSample } from "./state";
import { w } from "./words";

type MetricKey = "cpu" | "mem" | "read" | "write";

const ZERO: ProcSample = { at: 0, cpuPercent: 0, memBytes: 0, readBps: 0, writeBps: 0, procs: 0 };

import { Lamp, type LampTone } from "../modbar";
export { Lamp, type LampTone };

function metricValue(s: ProcSample, m: MetricKey): number {
  switch (m) {
    case "cpu":
      return s.cpuPercent || 0;
    case "mem":
      return (s.memBytes || 0) / (1024 * 1024);
    case "read":
      return (s.readBps || 0) / 1024;
    case "write":
      return (s.writeBps || 0) / 1024;
  }
}

function formatMetric(metric: MetricKey, val: number): { num: string; unit: string } {
  const v = Number.isFinite(val) && val > 0 ? val : 0;
  if (metric === "cpu") return { num: v.toFixed(v >= 10 ? 1 : 2), unit: "%" };
  if (metric === "mem") {
    if (v >= 1024) return { num: (v / 1024).toFixed(2), unit: "GB" };
    return { num: v.toFixed(v >= 100 ? 0 : 1), unit: "MB" };
  }
  if (v >= 1024) return { num: (v / 1024).toFixed(1), unit: "MB/s" };
  return { num: String(Math.round(v)), unit: "KB/s" };
}

function TelemetryChart({
  series,
  metric,
  hoverIdx,
  onHover,
}: {
  series: ProcSample[];
  metric: MetricKey;
  hoverIdx: number | null;
  onHover: (idx: number | null) => void;
}) {
  const W = 684;
  const H = 64;
  const padY = 8;

  const points = series.length >= 2 ? series : [series[0] ?? ZERO, series[0] ?? ZERO];
  const vals = points.map((s) => metricValue(s, metric));
  const floorMax = metric === "cpu" ? 8 : metric === "mem" ? 60 : 40;
  const maxV = Math.max(floorMax, ...vals) * 1.15;
  const step = W / Math.max(1, vals.length - 1);
  const coords: [number, number][] = vals.map((v, i) => [
    i * step,
    H - padY - (Math.max(0, v) / maxV) * (H - padY * 2),
  ]);

  let d = `M ${coords[0][0].toFixed(1)} ${coords[0][1].toFixed(1)}`;
  for (let i = 0; i < coords.length - 1; i++) {
    const [x1, y1] = coords[i];
    const [x2, y2] = coords[i + 1];
    const cx = ((x1 + x2) / 2).toFixed(1);
    d += ` C ${cx} ${y1.toFixed(1)}, ${cx} ${y2.toFixed(1)}, ${x2.toFixed(1)} ${y2.toFixed(1)}`;
  }

  const last = coords[coords.length - 1];
  const hi = hoverIdx !== null ? Math.max(0, Math.min(coords.length - 1, hoverIdx)) : null;
  const hPt = hi !== null ? coords[hi] : null;
  const hFmt = hi !== null ? formatMetric(metric, vals[hi]) : null;
  const latestAt = points[points.length - 1]?.at || 0;
  const hoverAt = hi !== null ? points[hi]?.at || 0 : 0;
  const secAgo =
    hi !== null
      ? latestAt > 0 && hoverAt > 0
        ? Math.max(0, Math.round((latestAt - hoverAt) / 1000))
        : (vals.length - 1 - hi) * 2
      : 0;

  return (
    <div
      className="relative h-[68px] w-full cursor-crosshair"
      onMouseMove={(ev) => {
        const r = ev.currentTarget.getBoundingClientRect();
        if (r.width <= 0) return;
        const ratio = Math.max(0, Math.min(1, (ev.clientX - r.left) / r.width));
        const idx = Math.round(ratio * (points.length - 1));
        if (hoverIdx !== idx) onHover(idx);
      }}
      onMouseLeave={() => onHover(null)}
    >
      <svg className="h-full w-full overflow-visible" viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none">
        <defs>
          <linearGradient id="irLine" x1="0" y1="0" x2="1" y2="0">
            <stop offset="0%" stopColor="var(--ink)" stopOpacity="0" />
            <stop offset="12%" stopColor="var(--ink)" stopOpacity="0.35" />
            <stop offset="92%" stopColor="var(--ink)" stopOpacity="0.7" />
            <stop offset="100%" stopColor="var(--ink)" stopOpacity="0.9" />
          </linearGradient>
          <linearGradient id="irFill" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor="var(--ink)" stopOpacity="0.065" />
            <stop offset="100%" stopColor="var(--ink)" stopOpacity="0" />
          </linearGradient>
        </defs>
        <line x1="0" y1={H - padY} x2={W} y2={H - padY} stroke="var(--edge)" strokeWidth="1" />
        <path d={`${d} L ${W} ${H - padY} L 0 ${H - padY} Z`} fill="url(#irFill)" />
        <path d={d} fill="none" stroke="url(#irLine)" strokeWidth="1.75" strokeLinecap="round" vectorEffect="non-scaling-stroke" />
      </svg>
      {/* Round at any width: the drawing is stretched, these are not. */}
      <span aria-hidden className="pointer-events-none absolute left-full size-2 -translate-x-1/2 -translate-y-1/2 rounded-full bg-paper shadow-[inset_0_0_0_2px_var(--ink)]" style={{ top: `${(last[1] / H) * 100}%` }} />
      {hPt && hFmt && (
        <>
          <span aria-hidden className="pointer-events-none absolute top-1 bottom-2 w-px bg-ink/18" style={{ left: `${(hPt[0] / W) * 100}%` }} />
          <span aria-hidden className="pointer-events-none absolute size-1.5 -translate-x-1/2 -translate-y-1/2 rounded-full bg-ink" style={{ left: `${(hPt[0] / W) * 100}%`, top: `${(hPt[1] / H) * 100}%` }} />
          <span className="pointer-events-none absolute -top-1 -translate-x-1/2 text-[11px] font-medium whitespace-nowrap text-ink-2 tabular-nums" style={{ left: `clamp(48px, ${(hPt[0] / W) * 100}%, calc(100% - 48px))` }}>
            {secAgo === 0 ? w("此刻") : w("{n}s 前", { n: secAgo })} {hFmt.num} {hFmt.unit}
          </span>
        </>
      )}
    </div>
  );
}

const METRICS: [MetricKey, string][] = [["cpu", "CPU"], ["mem", "内存"], ["read", "读盘"], ["write", "写盘"]];

export function Telemetry({ st }: { st: ConsoleState }) {
  const [metric, setMetric] = useState<MetricKey>("cpu");
  const [target, setTarget] = useState("all");
  const [hover, setHover] = useState<number | null>(null);
  const targets = st.proc?.targets ?? [];
  const at = (id: string) => targets.find((x) => x.id === id);
  const picked = target === "all" ? undefined : at(target);
  const series = (picked ? picked.history : st.proc?.history) ?? [];
  const now = (picked ? picked.latest : st.proc?.total) ?? series.at(-1) ?? ZERO;
  const hero = formatMetric(metric, metricValue(now, metric));

  const mem = (id: string) => at(id)?.latest.memBytes ?? 0;
  const icu = at("ir:icu")?.state;
  const strip: { id: string; name: string; tone?: LampTone; text?: string }[] = [
    { id: "all", name: w("全部进程") },
    { id: "ir:runtime", name: w("监测底座"), tone: mem("ir:runtime") > 0 ? "on" : "off", text: memText(mem("ir:runtime")) },
    { id: "ir:icu", name: "Computer Use", tone: icu === "running" ? "on" : st.mod.icu.on ? "sleep" : "off", text: mem("ir:icu") > 0 ? memText(mem("ir:icu")) : st.mod.icu.on ? w("休眠") : w("已关闭") },
    { id: "ir:agents", name: "Link", tone: mem("ir:agents") > 0 ? "on" : st.mod.agent.on ? "sleep" : "off", text: mem("ir:agents") > 0 ? memText(mem("ir:agents")) : st.mod.agent.on ? w("待命") : w("已关闭") },
    { id: "ir:server", name: w("网页服务"), tone: mem("ir:server") > 0 ? "on" : "off", text: mem("ir:server") > 0 ? memText(mem("ir:server")) : w("未启动") },
    ...targets.filter((x) => x.kind === "service").map((x) => ({ id: x.id, name: x.name, tone: (x.state === "running" ? "on" : "off") as LampTone, text: x.latest.memBytes > 0 ? memText(x.latest.memBytes) : w("已停止") })),
  ];

  return (
    <section className="flex flex-col gap-2 px-2.5">
      <div className="flex flex-wrap items-end justify-between gap-x-4 gap-y-2">
        <div className="text-[44px] leading-none font-light tracking-[-0.035em] text-ink tabular-nums @max-[600px]:text-[36px]">
          {hero.num}
          <span className="ml-[3px] text-[18px] tracking-normal text-ink-3">{hero.unit}</span>
        </div>
        <div className="flex items-center gap-4">
          {METRICS.map(([id, name]) => {
            const f = formatMetric(id, metricValue(now, id));
            const on = metric === id;
            return (
              <button key={id} type="button" aria-pressed={on} onClick={() => setMetric(id)} className={cn("flex flex-col items-end transition-colors duration-(--dur-1)", on ? "text-ink" : "text-ink-3 hover:text-ink-2")}>
                <span className="text-[11.5px] leading-4">{w(name)}</span>
                <span className={cn("text-[13px] leading-5 whitespace-nowrap tabular-nums", on ? "font-semibold" : "font-medium")}>
                  {f.num} {f.unit}
                </span>
              </button>
            );
          })}
        </div>
      </div>
      <TelemetryChart series={series} metric={metric} hoverIdx={hover} onHover={setHover} />
      <div className="no-bar flex items-center gap-4 overflow-x-auto text-xs">
        {strip.map((x) => (
          <button
            key={x.id}
            type="button"
            aria-pressed={target === x.id}
            onClick={() => setTarget(x.id)}
            className={cn("inline-flex h-7 shrink-0 items-center gap-1.5 border-b-[1.5px] whitespace-nowrap transition-colors duration-(--dur-1)", target === x.id ? "border-ink font-medium text-ink" : "border-transparent text-ink-3 hover:text-ink-2")}
          >
            {x.tone && <Lamp tone={x.tone} />}
            <span>{x.name}</span>
            {x.text && <span className="font-normal text-ink-3 tabular-nums">{x.text}</span>}
          </button>
        ))}
      </div>
    </section>
  );
}
