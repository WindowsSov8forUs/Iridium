// A confirmation an agent's ir asked a panel for (docs/api.md "确认"): a new panel's invite, which
// must not reach the agent. Its card sits above the asking session's
// composer and on the settings' 终端 page, and the sidebar lists it under 需要你. Allowed, the
// secret goes to this panel alone, in a card where this one was (secret.tsx); the agent only learns how it went.
// A credential's (plan "凭据"): secret-set has a password box, whose value goes to the daemon and
// nowhere else; secret-use is allow, this session, or deny.
import { Link2, LockKeyhole, ShieldQuestion, Terminal as TermIcon } from "lucide-react";
import { ConfirmIcon, confirmName, confirmTitle, isPair } from "./confirmname";
import { useRef, useState, type ReactNode } from "react";
import { useOffers } from "./offers";
import { api } from "./api/client";
import type { Need } from "./api/types.gen";
import { CardDetails, CardFrame, CardHead, Facts, MainKey, SecondKey } from "./card";
import { useWhoList } from "./data";
import { Unfold } from "./rows";
import { ChannelPicker, sendable } from "./guest";
import { t, useLang } from "./i18n";
import { openChat } from "./route";
import { showSecret } from "./secrets";
import { useList } from "./store";
import { errText, toast } from "./toast";
import { useMe } from "./data";
import { Switch, titleOf } from "./ui";

export { confirmTitle, confirmName, ConfirmIcon };

/** at: where it is drawn (the asking session's id, or "terminals"): the secret shows there. */
export function ConfirmCard({ c, at: here }: { c: Need; at: string }) {
  if (c.kind === "ask") return <AskNeedCard c={c} />;
  if (c.kind === "secret_set") return <SecretSetCard c={c} />;
  if (c.kind === "secret_use") return <SecretUseCard c={c} />;
  if (c.kind === "app_make" || c.kind === "app_token") return <AppTokenCard c={c} />;
  if (c.kind === "computer_grant") return <ComputerGrantCard c={c} />;
  if (c.kind === "computer_join" || c.kind === "computer_leave") return <JoinedNeedCard c={c} />;
  if (isPair(c)) return <PairCard c={c} />;
  if (c.kind === "login_join") return <AppNeedCard c={c} />;
  if (c.kind === "invite") return <InviteNeedCard c={c} at={here} />;
  return null;
}

/** An agent's ir invite (docs/api.md "身份"): the one allowing it says whether the login it makes
 *  is in 访客模式, on at first with the channel the agent was called in (Need.channels). The link
 *  goes to this page alone, where it was allowed. */
function InviteNeedCard({ c, at: here }: { c: Need; at: string }) {
  const { who, facts } = useAsked(c);
  const me = useMe().data;
  const [bash, setBash] = useState(false);
  const [channels, setChannels] = useState<string[]>(() => c.channels ?? []);
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState<"allow" | "deny" | null>(null);
  const [leaving, setLeaving] = useState(false);
  const ok = sendable(!bash, { guilds: [], channels });
  const answer = async (allow: boolean) => {
    setBusy(allow ? "allow" : "deny");
    try {
      const r = await api.answerConfirm(c.id, allow, allow ? { bash, ...(!bash ? { channels } : {}) } : undefined);
      setLeaving(true);
      if (r.invite) showSecret({ invite: r.invite, at: here });
      else if (r.state === "failed") toast(t("err.confirm"), { error: true, description: r.error });
      else toast(allow ? t("toast.allowed") : t("toast.denied"));
    } catch (e) {
      toast(t("err.confirm"), { error: true, description: errText(e) });
    } finally {
      setBusy(null);
    }
  };
  return (
    <CardFrame label={confirmTitle(c)} leaving={leaving}>
      <CardHead
        icon={<Link2 size={16} />}
        title={confirmTitle(c)}
        tag={c.name}
        summary={t("confirm.asked", { who })}
        open={open}
        setOpen={setOpen}
        keys={
          <>
            <SecondKey disabled={!!busy} onClick={() => void answer(false)}>
              {t("ask.deny")}
            </SecondKey>
            <MainKey busy={busy === "allow"} disabled={!!busy || !ok} onClick={() => void answer(true)}>
              {t("confirm.allow")}
            </MainKey>
          </>
        }
        extra={
          <div className="flex flex-col">
            {me?.bash && <div className="flex min-h-8 items-center gap-2">
                <span className="min-w-0 flex-1 text-sm">{t("access.bash")}</span>
                <Switch label={t("access.bash")} on={bash} onChange={setBash} />
              </div>}
            <Unfold open={!bash} bleed>
              <ChannelPicker picked={channels} set={setChannels} />
            </Unfold>
          </div>
        }
      />
      {open && (
        <CardDetails>
          <Facts rows={facts} />
          <p className="m-0 text-xs break-words text-ink-3">{t("confirm.inviteHint")}</p>
        </CardDetails>
      )}
    </CardFrame>
  );
}

/** Who asked, and the card's time: the asking session's title (or the terminal), and until when. */
function useAsked(c: Need) {
  const lang = useLang();
  const list = useList();
  const from = list?.find((s) => s.id === c.session);
  const who = from ? titleOf(from) : c.asker;
  const until = new Date(c.expiresAt).toLocaleTimeString(lang === "zh" ? "zh-CN" : "en", { hour: "2-digit", minute: "2-digit" });
  const facts: [string, ReactNode][] = [
    [t("confirm.asker"), c.asker],
    ...(from ? ([[t("confirm.session"), <button type="button" onClick={() => openChat(from.id)} className="text-left text-ink underline decoration-ink-4 underline-offset-2">{titleOf(from)}</button>]] as [string, ReactNode][]) : []),
    [t("confirm.until"), until],
  ];
  return { who, facts };
}

/** An agent's ir secret set: the value is typed here, goes to the daemon, and is never shown again;
 *  the agent learns only that it is stored. Enter stores it. */
function SecretSetCard({ c }: { c: Need }) {
  const { facts } = useAsked(c);
  const [value, setValue] = useState("");
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState<"allow" | "deny" | null>(null);
  const [leaving, setLeaving] = useState(false);
  const box = useRef<HTMLInputElement>(null);
  const answer = async (allow: boolean) => {
    if (allow && !value) return box.current?.focus();
    setBusy(allow ? "allow" : "deny");
    try {
      const r = await api.answerConfirm(c.id, allow, allow ? { value } : undefined);
      setValue("");
      setLeaving(true);
      if (r.state === "failed") toast(t("err.confirm"), { error: true, description: r.error });
      else toast(allow ? t("secrets.stored", { name: c.name ?? "" }) : t("toast.denied"));
    } catch (e) {
      toast(t("err.confirm"), { error: true, description: errText(e) });
    } finally {
      setBusy(null);
    }
  };
  return (
    <CardFrame label={confirmTitle(c)} leaving={leaving}>
      <CardHead
        icon={<LockKeyhole size={16} />}
        title={c.replace ? t("secrets.replaceTitle") : confirmTitle(c)}
        tag={c.name}
        // What it is for, alone: who asked is in the details (the user, 2026-11-06).
        summary={c.note}
        open={open}
        setOpen={setOpen}
        keys={
          <>
            <SecondKey disabled={!!busy} onClick={() => void answer(false)}>
              {t("ask.deny")}
            </SecondKey>
            <MainKey busy={busy === "allow"} disabled={!!busy || !value} onClick={() => void answer(true)}>
              {t("secrets.store")}
            </MainKey>
          </>
        }
      />
      <form
        className="mt-2.5 pl-6.5"
        onSubmit={(e) => {
          e.preventDefault();
          void answer(true);
        }}
      >
        <input
          ref={box}
          type="password"
          value={value}
          onChange={(e) => setValue(e.target.value)}
          autoComplete="new-password"
          spellCheck={false}
          name={`secret-${c.name}`}
          placeholder={t("secrets.valueOf", { name: c.name ?? "" })}
          aria-label={t("secrets.valueOf", { name: c.name ?? "" })}
          className="h-9 w-full rounded-md g-field px-2.5 font-mono text-sm outline-none placeholder:font-sans placeholder:text-ink-3 pointer-coarse:h-11"
        />
      </form>
      {open && (
        <CardDetails>
          <Facts rows={facts} />
          <p className="m-0 text-xs text-ink-3">{t("secrets.setHint")}</p>
        </CardDetails>
      )}
    </CardFrame>
  );
}

/** A computer turned down an agent's request (docs/exec.md "放开"): command lines off there, or a
 *  folder it does not serve. 放开 asks the computer, which asks the person at its terminal (y); the
 *  card waits for that answer, saying where it is given. */
/** An agent asks that this computer join another Iridium as a computer there, or leave it
 *  (POST, DELETE /v1/internal/joined): that Iridium's host, who asked. Allowed, the join pairs
 *  there by a card of its own (管理 › Iridium › 已接入 says its code). */
function JoinedNeedCard({ c }: { c: Need }) {
  const { who, facts } = useAsked(c);
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState<"allow" | "deny" | null>(null);
  const [leaving, setLeaving] = useState(false);
  const answer = async (allow: boolean) => {
    setBusy(allow ? "allow" : "deny");
    try {
      const r = await api.answerConfirm(c.id, allow);
      setLeaving(true);
      if (r.state === "failed") toast(t("err.confirm"), { error: true, description: r.error });
      else toast(allow ? t("toast.allowed") : t("toast.denied"));
    } catch (e) {
      toast(t("err.confirm"), { error: true, description: errText(e) });
    } finally {
      setBusy(null);
    }
  };
  return (
    <CardFrame label={confirmTitle(c)} leaving={leaving}>
      <CardHead
        icon={<ConfirmIcon c={c} size={16} />}
        title={confirmTitle(c)}
        tag={confirmName(c)}
        summary={t("confirm.asked", { who })}
        open={open}
        setOpen={setOpen}
        keys={
          <>
            <SecondKey disabled={!!busy} onClick={() => void answer(false)}>
              {t("ask.deny")}
            </SecondKey>
            <MainKey busy={busy === "allow"} disabled={!!busy} onClick={() => void answer(true)}>
              {t("confirm.allow")}
            </MainKey>
          </>
        }
      />
      {open && (
        <CardDetails>
          <Facts rows={[[t("manage.endpoint"), <span className="font-mono text-xs break-all">{c.name}</span>], ...facts]} />
        </CardDetails>
      )}
    </CardFrame>
  );
}

function ComputerGrantCard({ c }: { c: Need }) {
  const { who, facts } = useAsked(c);
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState<"allow" | "deny" | null>(null);
  const [leaving, setLeaving] = useState(false);
  const name = c.name ?? "";
  const answer = async (allow: boolean) => {
    setBusy(allow ? "allow" : "deny");
    try {
      const r = await api.answerConfirm(c.id, allow);
      setLeaving(true);
      if (r.state === "failed") toast(t("err.confirm"), { error: true, description: r.error });
      else if (!allow) toast(t("toast.denied"));
      else if (r.state === "allowed") toast(t("grant.done"));
      else toast(t("grant.declined", { name }), { error: true });
    } catch (e) {
      toast(t("err.confirm"), { error: true, description: errText(e) });
    } finally {
      setBusy(null);
    }
  };
  const waiting = busy === "allow";
  return (
    <CardFrame label={confirmTitle(c)} leaving={leaving}>
      <CardHead
        icon={<ConfirmIcon c={c} size={16} />}
        title={confirmTitle(c)}
        summary={waiting ? t("grant.waiting", { name }) : c.shell ? t("confirm.asked", { who }) : c.path}
        mono={!waiting && !c.shell}
        open={open}
        setOpen={setOpen}
        keys={
          <>
            <SecondKey disabled={!!busy} onClick={() => void answer(false)}>
              {t("ask.deny")}
            </SecondKey>
            <MainKey busy={waiting} disabled={!!busy} onClick={() => void answer(true)}>
              {t("grant.allow")}
            </MainKey>
          </>
        }
      />
      {open && (
        <CardDetails>
          <Facts rows={[[t("grant.computer"), name], ...(c.path ? ([[t("grant.folder"), <span className="font-mono text-xs break-all">{c.path}</span>]] as [string, ReactNode][]) : []), ...facts]} />
          <p className="m-0 text-xs text-ink-3">{t("grant.hint")}</p>
        </CardDetails>
      )}
    </CardFrame>
  );
}

/** ir run in a session whose opener is gone (or of a secret confirmed every time): allow it once,
 *  for the rest of the session, or not. */
function SecretUseCard({ c }: { c: Need }) {
  const { who, facts } = useAsked(c);
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState<"allow" | "session" | "deny" | null>(null);
  const [leaving, setLeaving] = useState(false);
  const answer = async (allow: boolean, forSession = false) => {
    setBusy(!allow ? "deny" : forSession ? "session" : "allow");
    try {
      const r = await api.answerConfirm(c.id, allow, forSession ? { forSession } : undefined);
      setLeaving(true);
      if (r.state === "failed") toast(t("err.confirm"), { error: true, description: r.error });
      else toast(allow ? t("toast.allowed") : t("toast.denied"));
    } catch (e) {
      toast(t("err.confirm"), { error: true, description: errText(e) });
    } finally {
      setBusy(null);
    }
  };
  const names = confirmName(c);
  return (
    <CardFrame label={confirmTitle(c)} leaving={leaving}>
      <CardHead
        icon={<TermIcon size={16} />}
        title={confirmTitle(c)}
        tag={names}
        mono
        summary={c.command || t("confirm.asked", { who })}
        open={open}
        setOpen={setOpen}
        keys={
          <>
            <SecondKey disabled={!!busy} onClick={() => void answer(false)}>
              {t("ask.deny")}
            </SecondKey>
            {!c.always && (
              <SecondKey disabled={!!busy} onClick={() => void answer(true, true)}>
                {t("secrets.forSession")}
              </SecondKey>
            )}
            <MainKey busy={busy === "allow"} disabled={!!busy} onClick={() => void answer(true)}>
              {t("secrets.allowOnce")}
            </MainKey>
          </>
        }
      />
      {open && (
        <CardDetails>
          <Facts rows={[[t("secrets.names"), names], ...(c.command ? ([[t("secrets.command"), <code className="font-mono text-xs">{c.command}</code>]] as [string, ReactNode][]) : []), ...facts]} />
          <p className="m-0 text-xs text-ink-3">{c.always ? t("secrets.alwaysHint") : t("secrets.useHint")}</p>
        </CardDetails>
      )}
    </CardFrame>
  );
}

/** An agent's app made by hand, or its new TOKEN (kumo, 2026-12-02): allowed, the TOKEN is stored
 *  as the credential it names, never shown to the agent. */
function AppTokenCard({ c }: { c: Need }) {
  const { who, facts } = useAsked(c);
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState<"allow" | "deny" | null>(null);
  const [leaving, setLeaving] = useState(false);
  const answer = async (allow: boolean) => {
    setBusy(allow ? "allow" : "deny");
    try {
      const r = await api.answerConfirm(c.id, allow);
      setLeaving(true);
      if (r.state === "failed") toast(t("err.confirm"), { error: true, description: r.error });
      else toast(allow ? t("toast.allowed") : t("toast.denied"));
    } catch (e) {
      toast(t("err.confirm"), { error: true, description: errText(e) });
    } finally {
      setBusy(null);
    }
  };
  const names = confirmName(c);
  return (
    <CardFrame label={confirmTitle(c)} leaving={leaving}>
      <CardHead
        icon={<ConfirmIcon c={c} size={16} />}
        title={confirmTitle(c)}
        tag={names}
        mono
        summary={t("confirm.asked", { who })}
        open={open}
        setOpen={setOpen}
        keys={
          <>
            <SecondKey disabled={!!busy} onClick={() => void answer(false)}>
              {t("ask.deny")}
            </SecondKey>
            <MainKey busy={busy === "allow"} disabled={!!busy} onClick={() => void answer(true)}>
              {t("confirm.allow")}
            </MainKey>
          </>
        }
      />
      {open && (
        <CardDetails>
          <Facts rows={[[t("need.appSecret"), names], ...facts]} />
        </CardDetails>
      )}
    </CardFrame>
  );
}

const systems: Record<string, string> = { windows: "Windows", darwin: "macOS", linux: "Linux" };

/** Whether command lines would run at a machine that asks to join, as it says (docs/exec.md "握手"):
 *  none, or a person's on the page and agents' (ir sh). */
const shellOf = (c: Need) => (c.pair?.shell ? "agents" : "none");

/** The machine a pairing card is for: its system and commands, e.g. "Windows · 可执行命令". */
export const machineLine = (c: Need) =>
  [
    systems[c.pair?.os ?? ""],
    t(`confirm.shell.${shellOf(c)}`),
  ]
    .filter(Boolean)
    .join(" · ");

/** An app asks to pair (draft 二「接入」): allowed when its code matches the one shown there; the
 *  TOKEN goes to it, never to this page. The name is the one it asked by (a name taken there is
 *  refused before any card, kumo 2026-12-06). */
function PairCard({ c }: { c: Need }) {
  const computer = !!c.pair?.os;
  const { facts } = useAsked(c);
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState<"allow" | "deny" | null>(null);
  const [leaving, setLeaving] = useState(false);
  // Another Iridium that said where it is: allowed, this one links back to it, offering what is
  // chosen here (docs/link.md "双向"); nothing chosen, linked all the same.
  const back = !!c.returnLink || (c.pair?.type === "iridium" && !!c.pair.back);
  const { chosen, groups, rows: offerRows, picker } = useOffers(c.returnScope);
 const [all,setAll] = useState(!!c.returnScope?.all);
  const answer = async (allow: boolean) => {
    setBusy(allow ? "allow" : "deny");
    try {
      const r = await api.answerConfirm(c.id, allow, allow && back ? { offered: chosen, ...(all ? { all: true, groups: [] } : { groups }) } : undefined);
      setLeaving(true);
      if (r.state === "failed") toast(t("err.confirm"), { error: true, description: r.error });
      else toast(allow ? t("confirm.pairDone", { name: r.name ?? c.name ?? "" }) : t("toast.denied"));
    } catch (e) {
      toast(t("err.confirm"), { error: true, description: errText(e) });
    } finally {
      setBusy(null);
    }
  };
  const m = c.pair;
  return (
    <CardFrame label={confirmTitle(c)} leaving={leaving}>
      <CardHead
        icon={<ConfirmIcon c={c} size={16} />}
        title={confirmTitle(c)}
        tag={computer ? machineLine(c) : m?.program || m?.type || t("term.channel")}
        summary={c.returnLink ? `${t("link.back")} · ${c.returnWho}` : t("confirm.pairCode", { code: c.code ?? "" })}
        open={open}
        setOpen={setOpen}
        keys={
          <>
            <SecondKey disabled={!!busy} onClick={() => void answer(false)}>
              {t("ask.deny")}
            </SecondKey>
            <MainKey busy={busy === "allow"} disabled={!!busy} onClick={() => void answer(true)}>
              {t("confirm.allow")}
            </MainKey>
          </>
        }
        extra={
          <>
            {m?.login && <p className="m-0 text-xs text-ink-3">{t("confirm.pairLogin", { login: m.login.name || m.login.id })}</p>}
            {back && (
              <>
                <span className="text-[length:calc(11px*var(--s))] leading-4 text-ink-4">{t("manage.shared")}</span>
                {offerRows}
                {c.returnLink && <label className="flex min-h-12 items-center justify-between">{t("link.all")}<Switch label={t("link.all")} on={all} onChange={setAll} /></label>}
 {!all && <div className="-mx-2">{picker}</div>}
              </>
            )}
          </>
        }
      />
      {open && (
        <CardDetails>
          <Facts
            rows={[
              ...(computer ? ([[t("confirm.system"), [systems[m?.os ?? ""], m?.arch].filter(Boolean).join(" ") || "—"]] as [string, ReactNode][]) : []),
              ...(computer ? ([[t("confirm.commands"), t(`confirm.commands.${shellOf(c)}`)]] as [string, ReactNode][]) : []),
              ...(m?.program ? ([[t("confirm.program"), m.program]] as [string, ReactNode][]) : []),
              ...facts.slice(-1),
            ]}
          />
          <p className="m-0 text-xs text-ink-3">{computer ? t("confirm.pairHint") : t("confirm.pairBotHint")}</p>
        </CardDetails>
      )}
    </CardFrame>
  );
}

/** A login of an app spoke the first time (login_join): allow or deny. */
function AppNeedCard({ c }: { c: Need }) {
  const { facts } = useAsked(c);
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState<"allow" | "deny" | null>(null);
  const [leaving, setLeaving] = useState(false);
  const answer = async (allow: boolean) => {
    setBusy(allow ? "allow" : "deny");
    try {
      const r = await api.answerConfirm(c.id, allow);
      setLeaving(true);
      if (r.state === "failed") toast(t("err.confirm"), { error: true, description: r.error });
      else toast(allow ? t("toast.allowed") : t("toast.denied"));
    } catch (e) {
      toast(t("err.confirm"), { error: true, description: errText(e) });
    } finally {
      setBusy(null);
    }
  };
  return (
    <CardFrame label={confirmTitle(c)} leaving={leaving}>
      <CardHead
        icon={<ConfirmIcon c={c} size={16} />}
        title={confirmTitle(c)}
        tag={c.app?.name}
        summary={t("confirm.loginHint")}
        open={open}
        setOpen={setOpen}
        keys={
          <>
            <SecondKey disabled={!!busy} onClick={() => void answer(false)}>
              {t("ask.deny")}
            </SecondKey>
            <MainKey busy={busy === "allow"} disabled={!!busy} onClick={() => void answer(true)}>
              {t("confirm.allow")}
            </MainKey>
          </>
        }
      />
      {open && (
        <CardDetails>
          <Facts rows={facts.slice(-1)} />
        </CardDetails>
      )}
    </CardFrame>
  );
}

/** A session's ask in the needs list (k_glossary "需要"): one choice answers it here, through its
 *  card as the session's own panel does, when its keys fit a row (two, short); one of more choices
 *  (several questions, many or long options) opens the session. */
function AskNeedCard({ c }: { c: Need }) {
  const list = useList();
  const who = useWhoName(c.origin);
  const card = c.card;
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState<string | null>(null);
  const [leaving, setLeaving] = useState(false);
  const from = list?.find((s) => s.id === c.session);
  const fits = !!card && card.options.length <= 2 && card.options.every((o) => [...o.text].length <= 8);
  const simple = !!card && fits && (card.kind !== "question" || (card.summary.length <= 1 && !card.multi?.length));
  const answer = async (option: string) => {
    if (!card || !c.session) return;
    setBusy(option);
    try {
      await api.answer(c.session, { card: card.id, option });
      setLeaving(true);
    } catch (e) {
      toast(t("err.answer"), { error: true, description: errText(e) });
    } finally {
      setBusy(null);
    }
  };
  const go = () => c.session && openChat(c.session);
  return (
    <CardFrame label={confirmTitle(c)} leaving={leaving}>
      <CardHead
        icon={<ShieldQuestion size={16} />}
        title={confirmTitle(c)}
        tag={from ? titleOf(from) : c.name}
        summary={card?.summary[0] ?? card?.title}
        open={open}
        setOpen={setOpen}
        keys={
          simple && card ? (
            card.options.map((o) =>
              o.primary ? (
                <MainKey key={o.id} busy={busy === o.id} disabled={!!busy} onClick={() => void answer(o.id)}>
                  {o.text}
                </MainKey>
              ) : (
                <SecondKey key={o.id} disabled={!!busy} onClick={() => void answer(o.id)}>
                  {o.text}
                </SecondKey>
              ),
            )
          ) : (
            <MainKey onClick={go}>{t("need.openSession")}</MainKey>
          )
        }
      />
      {open && (
        <CardDetails>
          <Facts
            rows={[
              ...(card ? ([[card.title, card.summary.join("\n")]] as [string, ReactNode][]) : []),
              ...(who ? ([[t("need.origin"), who]] as [string, ReactNode][]) : []),
              [t("confirm.session"), <button type="button" onClick={go} className="text-left text-ink underline decoration-ink-4 underline-offset-2">{from ? titleOf(from) : c.name}</button>],
            ]}
          />
        </CardDetails>
      )}
    </CardFrame>
  );
}

/** The name of an app or login by its ID, as the list of who is there has it. */
function useWhoName(id?: string) {
  const who = useWhoList();
  if (!id) return undefined;
  return who.find((w) => w.id === id)?.name ?? id;
}

