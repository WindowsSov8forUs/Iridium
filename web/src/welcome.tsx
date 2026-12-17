// First login: offer a passkey, then local installation or Link if no agent is available.
// WindowsSov8 #625 and #673: remove GitHub from onboarding and add a short subtitle to each page.
import { Bot, Check, ChevronRight, Download, KeyRound, Link2, LoaderCircle } from "lucide-react";
import { useState, type ReactNode } from "react";
import { Choice, StepLine, type ChoiceKey } from "./choice";
import { t, useLang } from "./i18n";
import { usePasskeyFlow } from "./passkeyflow";
import { openSettings } from "./route";
import { cn } from "./ui";

export type WelcomeStep = "passkey" | "harness";

export default function Welcome({ steps, login, finish }: { steps: WelcomeStep[]; login: string; finish: () => void }) {
  useLang();
  const [at, setAt] = useState(0);
  const [leaving, setLeaving] = useState(false);
  const step = steps[at];
  const next = () => {
    if (at + 1 < steps.length) {
      setAt(at + 1);
    } else {
      setLeaving(true);
      finish();
    }
  };

  return (
    <div
      role="dialog"
      aria-modal
      aria-label={t("welcome.title")}
      className={cn("fixed inset-0 z-[60] flex flex-col bg-paper text-ink transition-opacity duration-(--dur-3)", leaving && "pointer-events-none opacity-0")}
    >
      <div className="no-bar flex min-h-0 flex-1 items-center justify-center overflow-y-auto px-6 py-10">
        <div key={step} className="g-page flex w-full max-w-96 flex-col items-center text-center">
          {step === "passkey" ? <PasskeyPage login={login} next={next} /> : <HarnessPage next={next} />}
        </div>
      </div>
      {steps.length > 1 && (
        <div className="flex shrink-0 justify-center pb-[max(2rem,env(safe-area-inset-bottom))]">
          <StepLine n={steps.length} at={at} />
        </div>
      )}
    </div>
  );
}

function Head({ mark, title, line }: { mark: ReactNode; title: string; line: string }) {
  return (
    <>
      <div className="g-picked mb-7 grid size-16 place-items-center rounded-2xl text-ink">{mark}</div>
      <h1 className="m-0 text-[20px] font-semibold tracking-tight text-ink">{title}</h1>
      <p className="m-0 mt-2 text-balance text-md text-ink-3">{line}</p>
    </>
  );
}

function Keys({ go, next, done }: { go: ChoiceKey; next: () => void; done?: boolean }) {
  return (
    <div className="mt-5 flex w-full">
      {done ? <Choice go={{ children: t("welcome.next"), onClick: next }} /> : <Choice no={{ children: t("welcome.skip"), onClick: next }} go={go} />}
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
      <Head mark={<KeyRound size={30} strokeWidth={1.6} />} title={t("welcome.passkey")} line={t("welcome.passkeyHint")} />
      <Said ok={done ? t("passkey.bound") : undefined} err={done ? "" : flow.error} wait={flow.waiting ? t("passkey.wait") : undefined} />
      <Keys
        next={next}
        done={done}
        go={{ children: t(flow.waiting ? "passkey.reopen" : "welcome.passkeyKey"), onClick: () => void flow.bind(), busy: flow.busy }}
      />
    </>
  );
}

function HarnessPage({ next }: { next: () => void }) {
  const open = (tab: "agents" | "links") => {
    next();
    openSettings(tab);
  };
  const choices = [
    { tab: "agents", icon: Download, title: t("welcome.install") },
    { tab: "links", icon: Link2, title: t("welcome.link") },
  ] as const;
  return (
    <>
      <Head mark={<Bot size={30} strokeWidth={1.6} />} title={t("welcome.harness")} line={t("welcome.harnessHint")} />
      <div className="mt-6 flex w-full flex-col gap-3">
        {choices.map(({ tab, icon: Icon, title }) => (
          <button key={tab} type="button" onClick={() => open(tab)} className="g-press g-picked flex w-full items-center gap-3 rounded-2xl px-4 py-3.5 text-left">
            <Icon size={21} strokeWidth={1.7} className="shrink-0 text-ink-2" aria-hidden />
            <span className="min-w-0 flex-1 text-md font-semibold">{title}</span>
            <ChevronRight size={16} className="shrink-0 text-ink-3" aria-hidden />
          </button>
        ))}
      </div>
      <div className="mt-6 w-full">
        <Choice go={{ children: t("welcome.enter"), onClick: next }} />
      </div>
    </>
  );
}
