// The phone's sheet has a coloured top (kumo #55, #59). In the phone app an arrow on it opens a row of
// the Iridiums over the list: folded at first, it stays as it was left on this device. The row is what
// the rail is on a computer (internal/desktop/rail.go): the app's Iridiums (irapp.ts AppState.servers),
// one pressed shown by the app in this page's place, swiped or paged through where they are many; at
// the right the rail's own keys in one menu. Anywhere else no other Iridium is switched to from here:
// the grip's line alone, no arrow and no row (StarFreedomX, 2026-12-24).
import { Menu } from "@base-ui/react/menu";
import { ArrowUp, ChevronDown, Ellipsis, Inbox, Plus, SlidersHorizontal } from "lucide-react";
import { deviceSetting } from "./devicesetting";
import { t } from "./i18n";
import { ask, useApp, useChrome, type AppServer, type AppState } from "./irapp";
import { PagedRow } from "./pagedrow";
import { MenuItems } from "./sidebar";
import { cn, MenuPortal, PeerFace, ServerFace } from "./ui";

/** The row's height, px: the sheet's head is as much taller while it is out (app.tsx). */
export const SERVERS_H = 48;
const out = deviceSetting<"" | "out">("servers", (v) => (v === "out" ? v : ""), "");
/** The phone app, the one place with the row; null anywhere else, and while its own rail stands beside the page (unfolded). */
const usePhoneApp = () => {
  const app = useApp();
  const beside = useChrome()?.rail;
  return app?.os === "android" && !beside ? app : null;
};
export const useServersOut = () => {
  const left = out.use() === "out";
  return !!usePhoneApp() && left;
};

const label = (s: AppServer) => s.title || s.host;
const Asks = ({ n, className }: { n: number | string; className?: string }) => <span className={cn("grid h-4 min-w-4 place-items-center rounded-full bg-need px-1 text-[10px] leading-none font-semibold text-[#fff] tabular-nums", className)}>{n}</span>;
/** The one shown, as the computer's rail has it: no name (kumo, 2026-12-23), its face square on a tilted plate. */
const HERE = "grid size-9 rotate-6 place-items-center rounded-[7px] bg-paper [box-shadow:0_0_0_0.5px_rgb(0_0_0/0.1),0_1px_2px_rgb(0_0_0/0.06)] [&_:is(img,canvas,span)]:rounded-[5px]! [&_rect]:[rx:10px]";

/** An Iridium in the app's list. */
function Server({ s }: { s: AppServer }) {
  const size = s.current ? 32 : 36;
  const face = !s.face && s.current ? <ServerFace size={size} badge={false} /> : <PeerFace src={s.face} id={s.url} name={label(s)} size={size} />;
  return (
    <button type="button" aria-label={label(s)} aria-pressed={s.current} aria-current={s.current || undefined} onClick={() => ask("switch", s.url)} className="g-press relative grid h-10 shrink-0 place-items-center rounded-full outline-none">
      <span className={cn("grid", s.current ? HERE : "rounded-full", s.loggedIn === false && "opacity-50 grayscale")}>{face}</span>
      {s.current ? null : s.asks ? <Asks n={s.asks} className="absolute right-0 bottom-0 ring-2 ring-(--wave-deep)" /> : s.running && <span className="absolute right-0 bottom-0.5 size-2 rounded-full bg-run ring-2 ring-(--wave-deep)" />}
    </button>
  );
}

/** The rail's own keys in one menu, its icons as there, the servers left the row (kumo, 2026-12-23): 添加,
 *  the app's update once there is one, 收件箱与收藏 with what waits, 应用设置. On the key: what waits, a dot for an update. */
function RailKeys({ app }: { app: AppState }) {
  const todo = !!app.todo && (app.todo > 9 ? "9+" : app.todo);
  return (
    <Menu.Root>
      <Menu.Trigger aria-label={t("rail.more")} className="g-press relative -mr-1 grid size-10 shrink-0 place-items-center rounded-full outline-none">
        <Ellipsis size={20} />
        {todo ? <Asks n={todo} className="absolute right-0 bottom-0 ring-2 ring-(--wave-deep)" /> : app.update && <span className="absolute top-1.5 right-1.5 size-2 rounded-full bg-current" />}
      </Menu.Trigger>
      <MenuPortal>
        <Menu.Positioner side="bottom" align="end" sideOffset={4} collisionPadding={8} className="z-50">
          <MenuItems
            label={t("rail.more")}
            items={[
              { icon: <Plus size={15} />, label: t("rail.add"), run: () => ask("add") },
              ...(app.update ? [{ icon: <ArrowUp size={15} />, label: t("rail.update", { v: app.update }), run: () => ask("update", "restart") }] : []),
              { icon: <Inbox size={15} />, label: t("rail.hub"), detail: todo && <Asks n={todo} className="ml-auto self-center" />, run: () => ask("hub") },
              { icon: <SlidersHorizontal size={15} />, label: t("rail.settings"), run: () => ask("console") },
            ]}
          />
        </Menu.Positioner>
      </MenuPortal>
    </Menu.Root>
  );
}

export function ServerHead() {
  const open = useServersOut();
  const app = usePhoneApp();
  if (!app) return null;
  const asks = app.servers.reduce((n, s) => n + (s.current ? 0 : (s.asks ?? 0)), 0);
  return (
    <div className="text-(--wave-on,#fff)">
      <button type="button" aria-label={t(open ? "menu.fold" : "menu.unfold")} aria-expanded={open} data-servers-fold="" onClick={() => out.set(open ? "" : "out")} className="g-press absolute top-0 right-0 flex h-7 min-w-14 items-center justify-end gap-1.5 pr-4 outline-none">
        {!open && asks > 0 && <Asks n={asks} />}
        <ChevronDown size={16} className={cn("transition-transform duration-(--dur-2) ease-(--ease-out)", open && "rotate-z-180")} />
      </button>
      <div inert={!open} className={cn("overflow-hidden transition-[height,opacity] duration-(--dur-2) ease-(--ease-out)", !open && "opacity-0")} style={{ height: open ? SERVERS_H : 0 }}>
        <nav aria-label="Iridium" data-server-rail="" className="flex items-center gap-1.5 px-3 pb-2" style={{ height: SERVERS_H }}>
          <PagedRow whole className="-my-1 -ml-1 min-w-0 flex-1 [&>button]:top-1/2 [&>button]:-translate-y-1/2 [&>button]:text-current" row="items-center gap-2 overscroll-contain py-1 pl-1" picked={app.servers.find((s) => s.current)?.url} labels={{ back: t("rail.prev"), on: t("rail.next") }}>
            {app.servers.map((s) => (
              <Server key={s.url} s={s} />
            ))}
          </PagedRow>
          <RailKeys app={app} />
        </nav>
      </div>
    </div>
  );
}
