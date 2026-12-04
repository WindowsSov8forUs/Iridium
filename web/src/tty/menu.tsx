// 终端 in a chat's ⋯ (docs/term.md "网页"; kumo, 2026-12-05): its next level lists the terminals
// still running that are this channel's (opened from here, or by its agents), each under the
// terminal's mark and by its name (a shell: Shell and its four hex digits; a command line: the
// line), not by who opened it (kumo, 2026-12-05): pressed, its window;
// then where a new shell may be opened by who looks: Iridium's own computer and the computers of
// their own login. An app has no terminals, so none is listed. The list is here before the menu
// is (tty/open.ts termAhead, as ⋯ is pointed at).
import { Menu } from "@base-ui/react/menu";
import { Plus, SquareTerminal } from "lucide-react";
import { Deeper, POPUP, SUB } from "../chat/channel/pages";
import { useMembers } from "../chat/channel/gate";
import { useApps, useMe } from "../data";
import { t, useLang } from "../i18n";
import { cn, MENU_ITEM } from "../ui";
import { mayShell, openShell, showTerm, termName, useTerms } from "./open";

/** id: the channel; cwd, machine: its folder and the computer that is at ("": Iridium's own); i:
 *  its place among the menu's items, for the stagger. Nothing where no terminal is its and none
 *  may be opened. */
export function TermMenu({ id, cwd, machine = "", i }: { id: string; cwd?: string; machine?: string; i: number }) {
  useLang();
  const me = useMe().data;
  const apps = useApps().data?.apps ?? [];
  const agents = (useMembers(id)?.members ?? []).map((m) => m.session).filter(Boolean);
  const here = useTerms().filter((x) => !x.ended && (x.channel === id || (!!x.session && agents.includes(x.session))));
  const places = apps.filter((a) => a.computer && mayShell(a, me));
  if (!here.length && !places.length) return null;
  return (
    <Deeper
      row={
        <>
          <span className="text-ink-2">
            <SquareTerminal size={15} />
          </span>
          <span className="min-w-0 flex-1 truncate">{t("tty.title")}</span>
        </>
      }
      title={t("tty.title")}
      i={i}
      popup={cn(POPUP, SUB)}
    >
      <div className="g-stagger flex flex-col">
        {here.map((x) => (
          <Menu.Item key={x.id} onClick={() => showTerm(x.id)} className={MENU_ITEM}>
            <span className="text-ink-2">
              <SquareTerminal size={15} />
            </span>
            <span className={cn("min-w-0 flex-1 truncate", x.line && "font-mono text-[13px]")}>{termName(x)}</span>
          </Menu.Item>
        ))}
        {places.map((a) => {
          const at = a.host ? "" : a.id;
          return (
            <Menu.Item key={a.id} onClick={() => void openShell(at, { channel: id, cwd: at === machine ? cwd : undefined })} className={MENU_ITEM}>
              <span className="text-ink-2">
                <Plus size={15} />
              </span>
              <span className="min-w-0 flex-1 truncate">{a.name}</span>
            </Menu.Item>
          );
        })}
      </div>
    </Deeper>
  );
}
