// Shared rounded multi-tile module bar used by both Desktop App Settings (appwin/settings.tsx)
// and the web Account page's direct-connect device cards (manage.tsx). Kept free of main-app
// i18n/query imports so the standalone appwin bundle never leaks main-app code.
import type { ReactNode } from "react";
import { Switch, Tip, cn } from "./ui";

export type LampTone = "on" | "sleep" | "need" | "err" | "off";

const LAMP: Record<LampTone, string> = {
  on: "bg-(--run)",
  sleep: "bg-(--run) opacity-50",
  need: "bg-(--need)",
  err: "bg-err",
  off: "bg-ink-4 opacity-45",
};

export function Lamp({ tone }: { tone: LampTone }) {
  return <span aria-hidden className={cn("inline-block size-1.5 shrink-0 rounded-full", LAMP[tone])} />;
}

export function LinkTag({ label }: { label: string }) {
  return (
    <span className="ml-1.5 inline-block rounded-[6px] px-1.5 align-[1px] text-[11px] leading-[18px] font-normal text-ink-3 shadow-[inset_0_0_0_1px_var(--edge)]">
      {label}
    </span>
  );
}

export type ModBarItem = {
  key: string;
  label: string;
  ariaLabel?: string;
  badge?: ReactNode;
  icon: ReactNode;
  on: boolean;
  tone: LampTone;
  status: string;
  disabled?: boolean;
  tip?: string;
  onClick: () => void;
  onToggle: (on: boolean) => void;
};

export function ModBar({ items, cols = 4, className }: { items: ModBarItem[]; cols?: 3 | 4; className?: string }) {
  return (
    <section
      className={cn(
        "grid rounded-[18px] p-1.5 shadow-(--shadow-rest)",
        cols === 4 ? "grid-cols-4 @max-[600px]:grid-cols-2" : "grid-cols-3 @max-[560px]:grid-cols-1",
        className,
      )}
    >
      {items.map((m) => {
        const sw = <Switch label={m.label} on={m.on} disabled={m.disabled} onChange={m.onToggle} />;
        return (
          <div
            key={m.key}
            className={cn("relative flex min-w-0 flex-col rounded-[13px] px-3 py-2.5 transition-colors duration-(--dur-1)", m.on ? "text-ink" : "text-ink-3")}
          >
            <button
              type="button"
              aria-label={m.ariaLabel ?? m.label}
              onClick={m.onClick}
              className="g-press absolute inset-0 rounded-[13px] hover:g-picked"
            />
            <span className="pointer-events-none relative flex h-5 items-center justify-between *:data-key:pointer-events-auto">
              {m.icon}
              <span data-key="" className="inline-flex">
                {m.tip ? (
                  <Tip label={m.tip}>
                    <span className="relative inline-flex">{sw}</span>
                  </Tip>
                ) : (
                  <span className="relative inline-flex">{sw}</span>
                )}
              </span>
            </span>
            <span className="pointer-events-none relative mt-2 truncate text-[13.5px] leading-5 font-medium">
              {m.label}
              {m.badge}
            </span>
            <span className="pointer-events-none relative flex h-[18px] items-center gap-1.5 text-xs whitespace-nowrap text-ink-3 tabular-nums">
              <Lamp tone={m.tone} />
              <span className="truncate">{m.status}</span>
            </span>
          </div>
        );
      })}
    </section>
  );
}
