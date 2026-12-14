// Server-driven onboarding (kumo, 2026-12-07 & 2026-12-13): newly created logins (via local/LAN
// browser, desktop app, or public invite) walk through up to three clean pages over the window:
//  1. Passkey (only when public origin is on and this browser/app can bind one)
//  2. GitHub (when not yet bound)
//  3. Start using Iridium (always shown last: right white card「开始使用」, left plain text
//     「下载 Iridium（XX MB）」 on computer browsers with a known package, omitted inside the app).
// Pages slide in (g-page); StepLine at the foot marks progress. No explanatory prose under titles.
import { Check, KeyRound, LoaderCircle } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { api, queryClient } from "./api/client";
import { useQuery } from "./api/query";
import type { GitHubList, Me } from "./api/types.gen";
import { Choice, StepLine, type ChoiceKey } from "./choice";
import { useMe, useUpdate } from "./data";
import { githubQ, GitHubMark, useGitHubBind } from "./github";
import { t, useLang } from "./i18n";
import { install, useInstall } from "./install";
import { inApp } from "./irapp";
import { motion } from "./motion";
import { usePasskeyFlow } from "./passkeyflow";
import { cn, CopyKey, IrMark } from "./ui";

type Step = "passkey" | "github" | "start";

export type AppDownload = {
  url: string;
  os: string;
  asset: string;
  fallbackMB: number;
};

/** The desktop app's download for this computer, from the latest release; null: none fits. */
export function appDownload(ua = navigator.userAgent, touch = navigator.maxTouchPoints): AppDownload | null {
  const base = "https://github.com/kumoSleeping/Iridium/releases/latest/download/";
  const arm = /arm64|aarch64/i.test(ua);
  if (/Windows/.test(ua)) {
    const asset = `iridium-app-windows-${arm ? "arm64" : "amd64"}.exe`;
    return { url: base + asset, os: "Windows", asset, fallbackMB: arm ? 45 : 49 };
  }
  // A Mac's browser does not say its chip; Apple silicon is the one sold since 2020.
  if (/Macintosh/.test(ua) && touch <= 1) {
    const asset = "iridium-app-darwin-arm64.zip";
    return { url: base + asset, os: "macOS", asset, fallbackMB: 22 };
  }
  if (/Linux/.test(ua) && !/Android/.test(ua)) {
    const asset = `iridium-app-linux-${arm ? "arm64" : "amd64"}`;
    return { url: base + asset, os: "Linux", asset, fallbackMB: arm ? 45 : 48 };
  }
  return null;
}

/** Formats the package size synchronously so the button label never shifts asynchronously. */
export function formatAppSize(d: AppDownload, appSizes?: Record<string, number>): string {
  const bytes = appSizes?.[d.asset];
  const mb = bytes && bytes > 0 ? Math.max(1, Math.round(bytes / (1024 * 1024))) : d.fallbackMB;
  return `${mb} MB`;
}

/** A phone or a tablet, by what its browser says (an iPad's Safari says Macintosh, with touch); a
 *  computer's window however narrow is a computer's: the app's download, not the home screen. */
const phone = () => /Android|iPhone|iPad|iPod/.test(navigator.userAgent) || (/Macintosh/.test(navigator.userAgent) && navigator.maxTouchPoints > 1);

/** gone: it has faded out (the mount takes it away). */
export default function Welcome({ gone }: { gone: () => void }) {
  useLang();
  const me = useMe().data;
  const gh = useQuery<GitHubList>(githubQ);
  const updateQ = useUpdate();
  const needUpdate = !inApp() && !phone();

  // Steps and resolved desktop package size are locked once initial data is known so nothing shifts.
  const [ready, setReady] = useState<{ steps: Step[]; download: (AppDownload & { size: string }) | null } | null>(null);
  useEffect(() => {
    if (ready || !me || gh.isPending || (needUpdate && updateQ.isPending)) return;
    const s: Step[] = [];
    if (me.canBindPasskey && (inApp() || window.PublicKeyCredential)) s.push("passkey");
    if (!gh.data?.bindings.some((b) => b.member === me.id)) s.push("github");
    s.push("start");
    const d = needUpdate ? appDownload() : null;
    setReady({ steps: s, download: d ? { ...d, size: formatAppSize(d, updateQ.data?.appSizes) } : null });
  }, [ready, me, gh.isPending, gh.data, needUpdate, updateQ.isPending, updateQ.data?.appSizes]);

  const [at, setAt] = useState(0);
  const [leaving, setLeaving] = useState(false);

  const finish = () => {
    if (leaving) return;
    setLeaving(true);
    queryClient.setQueryData<Me | undefined>(["me"], (prev) => (prev ? { ...prev, welcome: false } : prev));
    void api.finishWelcome().catch(() => {});
    setTimeout(gone, motion.fade() + 50);
  };

  if (!me) return <div className="fixed inset-0 z-[60] bg-paper" />;
  const steps = ready?.steps;
  const next = () => (steps && at + 1 < steps.length ? setAt(at + 1) : finish());
  const step = steps?.[at];

  return (
    <div
      role="dialog"
      aria-modal
      aria-label={t("welcome.title")}
      className={cn("fixed inset-0 z-[60] flex flex-col bg-paper text-ink transition-opacity duration-(--dur-3)", leaving && "pointer-events-none opacity-0")}
    >
      <div className="no-bar flex min-h-0 flex-1 items-center justify-center overflow-y-auto px-6 py-10">
        {step && (
          <div key={step} className="g-page flex w-full max-w-96 flex-col items-center text-center">
            {step === "passkey" && <PasskeyPage login={me.login || me.id} next={next} />}
            {step === "github" && <GitHubPage next={next} />}
            {step === "start" && <StartPage download={ready?.download ?? null} finish={finish} />}
          </div>
        )}
      </div>
      {steps && steps.length > 1 && (
        <div className="flex shrink-0 justify-center pb-[max(2rem,env(safe-area-inset-bottom))]">
          <StepLine n={steps.length} at={at} />
        </div>
      )}
    </div>
  );
}

/** A page's head: its mark on a lifted card, its title, and an optional action hint (iOS menu path). */
function Head({ mark, title, line }: { mark: ReactNode; title: string; line?: string }) {
  return (
    <>
      <div className="g-picked mb-7 grid size-16 place-items-center rounded-2xl text-ink">{mark}</div>
      <h1 className="m-0 text-[20px] font-semibold tracking-tight">{title}</h1>
      {line && <p className="m-0 mt-2 text-md text-ink-3">{line}</p>}
    </>
  );
}

/** The keys at a page's foot: 跳过 and its action (or 继续 alone once it is done); `also`, a second
 *  way, in small words under them. */
function Keys({ go, also, next, done }: { go?: ChoiceKey; also?: ReactNode; next: () => void; done?: boolean }) {
  return (
    <div className="mt-5 flex w-full flex-col items-center gap-3">
      {done ? <Choice go={{ children: t("welcome.next"), onClick: next }} /> : <Choice no={{ children: t("welcome.skip"), onClick: next }} go={go} />}
      {!done && also}
    </div>
  );
}

/** What a page says under its keys: done, or what went wrong; its height kept either way. */
function Said({ ok, err, wait }: { ok?: string; err?: string; wait?: string }) {
  return (
    <p className={cn("m-0 mt-4 flex min-h-5 items-center justify-center gap-1.5 text-sm", err ? "text-err" : ok ? "text-ink-2" : "text-ink-3")}>
      {ok ? <Check size={15} className="text-run" /> : !err && wait && <LoaderCircle size={13} className="animate-spin" />}
      {ok || err || wait}
    </p>
  );
}

function PasskeyPage({ login, next }: { login: string; next: () => void }) {
  const [done, setDone] = useState(false);
  const flow = usePasskeyFlow(login, () => setDone(true));
  return (
    <>
      <Head mark={<KeyRound size={30} strokeWidth={1.6} />} title={t("welcome.passkey")} />
      <Said ok={done ? t("passkey.bound") : undefined} err={done ? "" : flow.error} wait={flow.waiting ? t("passkey.wait") : undefined} />
      <Keys
        next={next}
        done={done}
        go={{ children: t(flow.waiting ? "passkey.reopen" : "welcome.passkeyKey"), onClick: () => void flow.bind(), busy: flow.busy }}
      />
    </>
  );
}

function GitHubPage({ next }: { next: () => void }) {
  const [done, setDone] = useState(false);
  const [paste, setPaste] = useState(false);
  const [token, setToken] = useState("");
  const g = useGitHubBind(() => setDone(true));
  return (
    <>
      <Head mark={<GitHubMark size={30} />} title={t("welcome.github")} />
      {g.flow && !done ? (
        <div className="mt-6 flex items-center gap-2">
          <code className="font-mono text-2xl font-semibold tracking-widest select-all">{g.flow.code}</code>
          <CopyKey text={g.flow.code} />
        </div>
      ) : paste && !done ? (
        <form
          className="mt-6 w-full"
          onSubmit={(e) => {
            e.preventDefault();
            g.put(token);
          }}
        >
          <input
            type="password"
            autoComplete="off"
            value={token}
            placeholder={t("github.token")}
            aria-label={t("github.token")}
            onChange={(e) => setToken(e.target.value)}
            className="no-ring h-11 w-full rounded-xl g-field px-3.5 font-mono text-sm select-text"
          />
        </form>
      ) : null}
      <Said ok={done ? t("welcome.githubDone") : undefined} err={done ? "" : g.said} wait={g.flow ? t("github.waiting") : undefined} />
      <Keys
        next={next}
        done={done}
        go={
          g.flow
            ? { children: t("welcome.githubOpen"), href: g.flow.uri, external: true, onClick: () => void navigator.clipboard?.writeText(g.flow!.code).catch(() => {}) }
            : paste
              ? { children: t("github.bindKey"), onClick: () => g.put(token), disabled: !token.trim(), busy: g.busy }
              : { children: t("welcome.githubKey"), onClick: g.begin, busy: g.busy }
        }
        also={
          !g.flow &&
          !paste && (
            <button type="button" onClick={() => (setPaste(true), g.clear())} className="g-press rounded-md px-2 py-1 text-sm text-ink-3 hover:text-ink-2">
              {t("github.usePaste")}
            </button>
          )
        }
      />
    </>
  );
}

/** Final onboarding page: "开始使用 Iridium" with an emblem homologous to the home page's smooth
 *  hairline curve and IrMark on a lifted paper card, followed by Choice. */
function StartPage({ download, finish }: { download: (AppDownload & { size: string }) | null; finish: () => void }) {
  const [installed, setInstalled] = useState(false);
  const [downloaded, setDownloaded] = useState(false);
  const installs = useInstall();
  const onPhone = phone();

  const noKey: ChoiceKey | undefined = !inApp()
    ? onPhone
      ? installs === "key" && !installed
        ? { children: t("welcome.home"), onClick: () => void install().then(() => setInstalled(true)) }
        : undefined
      : download
        ? { children: t("welcome.appKey", { size: download.size }), href: download.url, onClick: () => setDownloaded(true) }
        : undefined
    : undefined;

  return (
    <>
      <div className="relative mb-7 flex h-28 w-full items-center justify-center">
        {/* Hairline monotone curve homologous to home/home.tsx, softly fading at both ends. */}
        <svg viewBox="0 0 320 96" aria-hidden className="pointer-events-none absolute inset-x-0 top-1/2 h-24 w-full -translate-y-1/2 overflow-visible">
          <defs>
            <linearGradient id="ir-welcome-line" x1="0%" y1="0%" x2="100%" y2="0%">
              <stop offset="0%" stopColor="currentColor" stopOpacity="0" />
              <stop offset="22%" stopColor="currentColor" stopOpacity="0.16" />
              <stop offset="50%" stopColor="currentColor" stopOpacity="0.28" />
              <stop offset="78%" stopColor="currentColor" stopOpacity="0.16" />
              <stop offset="100%" stopColor="currentColor" stopOpacity="0" />
            </linearGradient>
            <radialGradient id="ir-welcome-halo" cx="50%" cy="50%" r="48%">
              <stop offset="0%" stopColor="currentColor" stopOpacity="0.09" />
              <stop offset="100%" stopColor="currentColor" stopOpacity="0" />
            </radialGradient>
          </defs>
          <ellipse cx="160" cy="48" rx="92" ry="38" fill="url(#ir-welcome-halo)" className="text-ink" />
          <path
            d="M 8 68 C 58 68, 76 58, 112 52 C 136 48, 146 48, 160 48 C 174 48, 186 44, 212 36 C 244 26, 272 28, 312 24"
            fill="none"
            stroke="url(#ir-welcome-line)"
            strokeWidth="1.5"
            strokeLinecap="round"
            className="text-ink"
          />
          <circle cx="160" cy="48" r="2.5" className="fill-ink/30" />
        </svg>
        <div className="g-picked relative grid size-17 place-items-center rounded-2xl text-ink">
          <IrMark size={30} />
        </div>
      </div>
      <h1 className="m-0 text-[20px] font-semibold tracking-tight">{t("welcome.app")}</h1>
      {onPhone && !inApp() && installs === "ios" && <p className="m-0 mt-2 text-md text-ink-3">{t("welcome.homeIos")}</p>}
      <Said ok={installed ? t("welcome.homeDone") : downloaded ? t("app.downloaded") : undefined} />
      <div className="mt-5 flex w-full flex-col items-center gap-3">
        <Choice no={noKey} go={{ children: t("welcome.start"), onClick: finish }} />
      </div>
    </>
  );
}
