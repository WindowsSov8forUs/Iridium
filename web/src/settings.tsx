// The small panel rising from the me key at the sidebar's foot (kumo, 2026-12-07; drawn as a
// person's card and with its pages at hand, 2026-12-23): one's face and name, changed there; the
// settings' pages one goes to often, each with how many (模板与外观, 成员, 轻量 Bash 连接, 凭据,
// 已绑定的账号, 导览), 全部已读; then what is set in place: 主题, 风味装饰, 语言, 正文 and 对话 (the
// window's order), 缓存 (its size; pressed, the window at 缓存's page), for one who manages the
// update (it looks once each time the panel opens; a newer one found, the row is the update);
// 退出登录. No 设置 row: the me key's own gear opens the window (kumo, 2026-12-23). Nothing unfolds
// in it: its height is the same from its first frame to its last (kumo, 2026-12-08); a line with a
// page in the window opens the window there. A computer's alone: a phone's me key opens the window
// itself. A line a setting, no line explaining it; changed is saved at once.
import { useQueryClient } from "@tanstack/react-query";
import { CheckCheck, ChevronRight, CircleArrowUp, Compass, Database, Download, KeyRound, Languages, Link2, Monitor, MonitorSmartphone, Sparkles, SunMoon, Users, VenetianMask } from "lucide-react";
import type { ReactNode } from "react";
import { appDownload, RELEASES_URL } from "./appdownload";
import { EditCard, editsSelf, ProfileCard, selfNameError, useSaveMe } from "./chat/channel/profilecard";
import { CacheTotal } from "./device/total";
import { ahead as cacheAhead } from "./device/state";
import { GitHubMark } from "./github";
import { inApp, tellFun } from "./irapp";
import { SizeRows } from "./looks";
import { joinCodeAhead } from "./apps";
import { NO_ME, phonesAhead, useApps, useMe } from "./data";
import { isDesktopAppComputer } from "./machines";
import { t, useLang } from "./i18n";
import { LangSwitch, ThemeSwitch, type ThemePref } from "./me";
import { membersAhead } from "./machineroster";
import { peerMembersAhead } from "./peermembers";
import { NODE_TYPE } from "./node";
import { NodeChip, useNodeByID } from "./nodebadge";
import { openRoles } from "./rolesopen";
import { openSettings, type SettingsTab } from "./route";
import { useSettingsSight } from "./settingssight";
import { allReadItem } from "./sidebar";
import { Avatar, cn, Switch, Tip, useSure } from "./ui";
import { useBinds } from "./who";
import { setFun, useFun } from "./fun";
import { SignOut, UpdateItem } from "./system";
import { Item, LINE_KEY, LineMark } from "./rows";

/** done: the panel put away (a page of the window opened in its place). */
export function SettingsPanel({ theme, setTheme, done }: { theme: ThemePref; setTheme: (v: ThemePref) => void; done: () => void }) {
  const lang = useLang();
  const qc = useQueryClient();
  const got = useMe().data;
  const me = got ?? NO_ME;
  const fun = useFun();
  const saveMe = useSaveMe();
  const sight = useSettingsSight();
  const peerNodes = useApps().data?.apps?.filter((a) => a.type === NODE_TYPE) ?? [];
  const linked = peerNodes.length > 0;
  const liteComputers = sight.remoteComputers.filter((a) => !isDesktopAppComputer(a));
  const binds = useBinds().filter((b) => b.here === me.id && b.state === "bound");
  const nodeOf = useNodeByID();
  const showDownload = !inApp();
  const direct = showDownload ? appDownload() : null;
  const to = (tab: SettingsTab) => () => (done(), openSettings(tab));
  const count = (n?: number) => (n ? String(n) : undefined);
  const more = (
    <div className="flex flex-col">
      <Rule />
      {sight.seesRoles && <Go icon={<VenetianMask size={16} />} label={t("settings.roles")} value={count(sight.roles.length)} go={() => (done(), openRoles())} />}
      {sight.manages && <Go icon={<Users size={16} />} label={t("settings.members")} value={count(sight.logins.length)} go={to("members")} ahead={() => { membersAhead(qc); peerMembersAhead(qc); }} />}
      {(peerNodes.length > 0 || sight.manages) && <Go icon={<Link2 size={16} />} label="Link" value={count(peerNodes.length)} go={to("links")} />}
      {got && <Go icon={<Monitor size={16} />} label={t("manage.computers")} value={count(liteComputers.length)} go={to("computers")} ahead={() => (joinCodeAhead(qc), phonesAhead(qc))} />}
      {sight.seesSecrets && <Go icon={<KeyRound size={16} />} label={t("manage.secrets")} value={count(sight.secrets?.length)} go={to("secrets")} />}
      {linked && (me.web || binds.length > 0) && (
        <Go
          icon={<Link2 size={16} />}
          label={t("members.boundAccounts")}
          value={binds.length ? binds.map((b) => <NodeChip key={b.there} node={nodeOf(b.peer)} />) : t("bind.unbound")}
          go={to("me")}
        />
      )}
      <Go icon={<Compass size={16} />} label={t("guide.title")} go={to("guide")} />
      <AllRead />
      <Rule />
      <Item icon={<SunMoon size={16} />} label={t("settings.theme")}>
        <ThemeSwitch theme={theme} setTheme={setTheme} />
      </Item>
      <Item
        icon={<Sparkles size={16} />}
        label={
          <button type="button" className="g-press flex items-center gap-1" onClick={to("fun")}>
            {t("me.fun")}
            <ChevronRight size={14} className="text-ink-4" />
          </button>
        }
      >
        <Switch on={fun} onChange={(v) => (setFun(v), tellFun(v))} label={t("me.fun")} />
      </Item>
      <Item icon={<Languages size={16} />} label={t("me.lang")}>
        <LangSwitch lang={lang} />
      </Item>
      <SizeRows Row={Item} marks />
      <Go icon={<Database size={16} />} label={t("cache.title")} value={<CacheTotal />} go={to("cache")} ahead={cacheAhead} />
      {/* One who manages alone: a row there from the first frame, its words changing, not its
          height (another's would come only with a newer release). */}
      {sight.bash && <UpdateItem manages shown icon={<CircleArrowUp size={16} />} />}
      {showDownload && (
        <Item
          icon={<MonitorSmartphone size={16} />}
          label={
            <button type="button" className="g-press flex items-center gap-1" onClick={to("app")}>
              {t("settings.downloadApp")}
              <ChevronRight size={14} className="text-ink-4" />
            </button>
          }
        >
          <span className="flex items-center gap-1">
            <Tip label={t("app.githubReleases")}>
              <a href={RELEASES_URL} target="_blank" rel="noreferrer" className="g-press inline-flex h-7 items-center gap-1 rounded-md px-2 text-xs font-medium text-ink-2 hover:g-picked hover:text-ink pointer-coarse:h-9">
                <GitHubMark size={13} />
                <span>{t("app.githubKey")}</span>
              </a>
            </Tip>
            {direct && (
              <Tip label={t("app.downloadOs", { os: direct.os })}>
                <a href={direct.url} className="g-press g-picked inline-flex h-7 items-center gap-1 rounded-md px-2 text-xs font-medium text-ink pointer-coarse:h-9">
                  <Download size={13} aria-hidden />
                  <span>{t("app.downloadKey")}</span>
                </a>
              </Tip>
            )}
          </span>
        </Item>
      )}
      {got && editsSelf(got) && (
        <div className="flex flex-col pr-1.5">
          <SignOut local={got.local} />
        </div>
      )}
    </div>
  );
  const card = { who: me.id, face: <Avatar src={me.avatar} name={me.name} size={56} pattern={me.id} />, name: me.name, more, keys: [] };
  return (
    // The scroller inside a box as tall as the dialog: the dialog is as tall as what it holds
    // (app.tsx useFit).
    <div className="flex h-full flex-col">
      <div className="no-bar min-h-0 flex-1 overflow-y-auto">{editsSelf(got) ? <EditCard {...card} max={12} save={saveMe} explain={selfNameError} /> : <ProfileCard {...card} />}</div>
    </div>
  );
}

const Rule = () => <div className="mx-2 my-1.5 h-px shrink-0 bg-edge first:mt-2.5" />;

/** A line to a page of the window: what it has at its right, pressed, there. */
function Go({ icon, label, value, go, ahead }: { icon: ReactNode; label: string; value?: ReactNode; go: () => void; ahead?: () => void }) {
  return (
    <button type="button" onClick={go} onPointerEnter={ahead} onFocus={ahead} className={LINE_KEY}>
      <LineMark>{icon}</LineMark>
      <span className="shrink-0">{label}</span>
      <span className="flex min-w-0 flex-1 items-center justify-end gap-1.5 overflow-hidden text-xs text-ink-3 tabular-nums">{value}</span>
      <ChevronRight size={14} className="-ml-1 shrink-0 text-ink-4" />
    </button>
  );
}

/** 全部已读, pressed twice (sidebar.tsx allReadItem). */
function AllRead() {
  const item = allReadItem();
  const { armed, disarm, press } = useSure(() => item.run?.());
  return (
    <button type="button" onClick={press} onBlur={disarm} className={cn(LINE_KEY, armed && "text-err")}>
      {armed ? <CheckCheck size={16} className="shrink-0" /> : <LineMark><CheckCheck size={16} /></LineMark>}
      <span key={String(armed)} className="g-fade min-w-0 truncate">{armed ? item.sure : item.label}</span>
    </button>
  );
}
