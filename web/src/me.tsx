// This page's identity at the sidebar's bottom-left (plan "网页"): the one signed in, its avatar and
// name, a key to the small panel (settings.tsx), and at its right end a key to the settings window
// (manage.tsx; kumo, 2026-12-07). Also the bits the panel and the window share: the theme, the
// language, the segmented control, Iridium's own mark.
import { Monitor, Moon, Settings, Sun } from "lucide-react";
import { useEffect } from "react";
import { SEG_BOX, SEG_KEY, SEG_ON, Segmented } from "./segmented";
import type { Me } from "./api/types.gen";
import { api, queryClient } from "./api/client";
import { NO_ME, useMe, useSettings } from "./data";
import { setLang, t, useLang, type Lang } from "./i18n";
import { tellAppLang, tellTheme } from "./irapp";
import { useConfirms } from "./store";
import { Avatar, cn, IconKey, IrMark, keep, kept, Tip } from "./ui";

export type ThemePref = "light" | "dark" | "auto";

export function initialTheme(): ThemePref {
  const q = new URLSearchParams(location.search).get("theme");
  if (q === "light" || q === "dark" || q === "auto") return q;
  const s = kept("theme");
  return s === "light" || s === "dark" ? s : "auto";
}

/** Its avatar and name, the key to the small panel (data-settings-key: the panel rises from it,
 *  app.tsx); a dot on the avatar while a newer release is out; no version (the panel's 检查更新 says
 *  it, the user, 2026-11-12). code: the panel's code fetched, as a pointer comes near. settings: the
 *  settings window opened. */
export function MeKey({ open, onOpen, dot, code, settings }: { open: boolean; onOpen: () => void; dot?: boolean; code?: () => void; settings?: () => void }) {
  const me: Me = useMe().data ?? NO_ME;
  const name = me.name;
  // The dot: a request waiting (the settings' 请求, kumo 2026-11-27), else a newer release.
  const needs = useConfirms().length > 0;
  // The settings' key at the pill's right end, over it (kumo, 2026-11-27): a key of its own, not in
  // the button; shown as the pointer is over the pill or the key has the focus (a touch screen, always).
  return (
    <div className="group/me relative flex w-full min-w-0">
    <Tip label={dot ? `${name} · ${t(needs ? "nav.needsYou" : "settings.updateReady")}` : name} align="start">
      <button
        type="button"
        data-settings-key
        aria-pressed={open}
        onClick={onOpen}
        onPointerEnter={code}
        onFocus={code}
        className={cn("g-press flex h-11 w-full min-w-0 items-center gap-2.5 rounded-full pl-1.5 pointer-coarse:h-12 pointer-coarse:pl-2", settings ? "pr-11" : "pr-3", open ? "g-picked" : "hover:g-picked")}
      >
        {/* A grid, not inline: no line's descent under the face, which sits centred in the key. */}
        <span className="relative grid shrink-0">
          <Avatar src={me.avatar} name={name} size={32} pattern={me.id} />
          {dot && <span className="g-pop absolute -top-0.5 -right-0.5 size-2.5 rounded-full bg-err shadow-[0_0_0_1.5px_var(--paper)]" aria-hidden />}
        </span>
        <span className="min-w-0 truncate text-md text-ink">{name}</span>
      </button>
    </Tip>
    {settings && (
      <IconKey label={t("nav.me")} onClick={settings} onPointerEnter={code} onPointerDown={code} className="absolute top-1/2 right-1.5 size-8 -translate-y-1/2 text-ink-4 opacity-0 transition-[opacity,color] hover:text-ink-2 duration-(--dur-2) group-hover/me:opacity-100 focus-visible:opacity-100 pointer-coarse:size-9 pointer-coarse:opacity-100">
        <Settings size={16} />
      </IconKey>
    )}
    </div>
  );
}

/** Iridium's own mark in place of an avatar, for what Iridium itself says (docs/node.md "系统"; kumo,
 *  2026-11-16: one mark everywhere, the one the computers list has). */
export function SystemMark({ size, tint }: { size: number; tint?: string }) {
  return <IrMark size={size} ground={tint ?? "var(--ink)"} />;
}

export function LangSwitch({ lang }: { lang: Lang }) {
  return (
    <Segmented
      label={t("me.lang")}
      value={lang}
      onChange={(v) => (setLang(v as Lang), tellLang(v as Lang), tellAppLang(v as Lang))}
      items={[
        { v: "zh", label: "中文", icon: <span className="text-[length:calc(13px*var(--s))]">中</span> },
        { v: "en", label: "English", icon: <span className="text-[length:calc(12px*var(--s))] font-medium">EN</span> },
      ]}
    />
  );
}

/** Tells the daemon the user's language, which hosted agents are told from their next start
 *  (plan "会话标题"): the settings' 语言, once chosen; a page that finds none told yet tells its own. */
function tellLang(lang: Lang) {
  void api.putSettings({ lang }).then(
    (s) => queryClient.setQueryData(["settings"], s),
    () => {},
  );
}

export function useTellLang() {
  const told = useSettings().data?.lang;
  const lang = useLang();
  useEffect(() => {
    if (told === "") tellLang(lang);
  }, [told, lang]);
  // Chosen in the desktop app (its settings, another Iridium's page): this daemon told too.
  useEffect(() => {
    const h = (e: Event) => tellLang((e as CustomEvent<Lang>).detail);
    window.addEventListener("ir-app-lang", h);
    return () => window.removeEventListener("ir-app-lang", h);
  }, []);
}

export function applyTheme(v: ThemePref, systemDark: boolean) {
  const theme = v === "auto" ? (systemDark ? "dark" : "light") : v;
  document.documentElement.dataset.theme = theme;
  // The browser's bar (an installed app's title bar) in the page's paper (index.html, theme.js).
  for (const m of document.querySelectorAll<HTMLMetaElement>('meta[name="theme-color"]')) {
    m.removeAttribute("media");
    m.content = theme === "dark" ? "#121212" : "#fdfdfd";
  }
}
/** The theme kept on this page; keepTheme tells the app too. */
export const keepThemeHere = (v: ThemePref) => keep("theme", v === "auto" ? null : v);
export const keepTheme = (v: ThemePref) => (keepThemeHere(v), tellTheme(v));

export function ThemeSwitch({ theme, setTheme }: { theme: ThemePref; setTheme: (v: ThemePref) => void }) {
  return (
    <Segmented
      label={t("settings.theme")}
      value={theme}
      onChange={(v) => setTheme(v as ThemePref)}
      items={[
        { v: "light", label: t("me.light"), icon: <Sun size={15} /> },
        { v: "dark", label: t("me.dark"), icon: <Moon size={15} /> },
        { v: "auto", label: t("me.auto"), icon: <Monitor size={15} /> },
      ]}
    />
  );
}

export { SEG_BOX, SEG_KEY, SEG_ON, Segmented };
