// The portrait layout's [Ir] in the top bar (a phone's, a narrow window's; docs/前端设计规范.md
// "主页"; kumo, 2026-12-08): in a channel it goes home, as ⋯'s 返回首页 does; on the home page it
// brings the sessions' sheet out, as a swipe up on the home's foot does, and puts it away pressed
// again. A computer's top bar has its own [Ir] (sidebar.tsx SideKey).
import type { ReactNode } from "react";
import { t } from "./i18n";
import { go } from "./route";
import { cn, IrMark } from "./ui";

export function PhoneIrKey({ home, listOut, onList, className, children }: { home: boolean; listOut?: boolean; onList?: () => void; className?: string; children?: ReactNode }) {
  return (
    <button
      type="button"
      aria-label={home ? t("nav.sidebar") : t("nav.home")}
      aria-expanded={home ? !!listOut : undefined}
      onClick={home ? onList : () => go({ name: "home" })}
      // Pressed as the bar's other keys are; on the home page lit while the sheet is out, as ⋯ is while its menu is.
      className={cn("g-press rounded-md hover:g-picked aria-expanded:g-picked", className)}
    >
      <IrMark size={18} className="text-ink" />
      {children}
    </button>
  );
}
