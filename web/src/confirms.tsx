// A confirmation an agent's ir asked a panel for (docs/api.md "确认"): a new panel's invite, which
// must not reach the agent. Its card sits above the asking session's
// composer and on the settings' 终端 page, and the sidebar lists it under 需要你. Allowed, the
// secret goes to this panel alone, in a card where this one was (secret.tsx); the agent only learns how it went.
// A credential's (plan "凭据"): secret-set has a password box, whose value goes to the daemon and
// nowhere else; secret-use is allow, this session, or deny.
import { Link2, LockKeyhole, ShieldQuestion } from "lucide-react";
import { ConfirmIcon, confirmName, confirmTitle, isPair } from "./confirmname";
import { useRef, useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useOffers } from "./offers";
import { api } from "./api/client";
import type { Need } from "./api/types.gen";
import { CardDetails, CardFrame, CardHead, Facts, MainKey, SecondKey } from "./card";
import { secretsQ, useWhoList } from "./data";
import { PartLabel, Unfold } from "./rows";
import { ChannelPicker, LinkGroupPicker, sendable, useShownGroups } from "./guest";
import { t, useLang } from "./i18n";
import { openChat } from "./route";
import { showSecret } from "./secrets";
import { useList } from "./store";
import { errText, nameError, toast } from "./toast";
import { isMaster, useMe } from "./data";
import { Avatar, Switch, TerminalIcon, titleOf } from "./ui";

export { confirmTitle, confirmName, ConfirmIcon };

/** at: where it is drawn (the asking session's id, or "terminals"): the secret shows there. */
export function ConfirmCard({ c, at: here }: { c: Need; at: string }) {
  if (c.kind === "ask") return <AskNeedCard c={c} />;
  if (c.kind === "secret_set") return <SecretSetCard c={c} />;
  if (c.kind === "secret_use") return <SecretUseCard c={c} />;
  if (c.kind === "app_make" || c.kind === "app_token") return <AppTokenCard c={c} />;
  if (c.kind === "computer_grant") return <ComputerGrantCard c={c} />;
  if (c.kind === "computer_join" || c.kind === "computer_leave") return <JoinedNeedCard c={c} />;
  if (isPair(c) || c.kind === "link_confirm") return <PairCard c={c} />;
  if (c.kind === "login_join") return <AppNeedCard c={c} />;
  if (c.kind === "invite") return <InviteNeedCard c={c} at={here} />;
  if (c.kind === "link_bind") return <BindNeedCard c={c} />;
  return null;
}

/** A tier as the server names it (access.Tier), as the page writes it. */
const tierWord = (tier: string) =>
  tier === "master" ? t("access.owner") : tier === "admin_bash" || tier === "admin" ? t("access.admin") : tier === "user" || tier === "guilds" ? t("access.user") : t("access.none");

/** A login of a linked node asks to be bound to this one (docs/link.md "账号绑定"): the two faces,
 *  each its node and tier; a line for each machine whose tier changes; 拒绝, 确认. */
function BindNeedCard({ c }: { c: Need }) {
  const b = c.bind;
  const [busy, setBusy] = useState<"allow" | "deny" | null>(null);
  const [leaving, setLeaving] = useState(false);
  if (!b) return null;
  const answer = async (allow: boolean) => {
    setBusy(allow ? "allow" : "deny");
    try {
      const r = await api.answerConfirm(c.id, allow);
      setLeaving(true);
      if (r.state === "failed") toast(t("err.confirm"), { error: true, description: r.error });
      else toast(allow ? t("toast.allowed") : t("toast.denied"));
    } catch (e) {
      toast(t("err.confirm"), { error: true, description: nameError(e) });
    } finally {
      setBusy(null);
    }
  };
  const title = t("bind.title", { node: b.node, name: b.name });
  const side = (name: string, line: string, id: string, avatar?: string) => (
    <div className="flex min-w-0 flex-col items-center gap-1 py-1 text-center">
      <Avatar src={avatar} name={name} size={40} pattern={id} />
      <span className="max-w-full truncate text-sm font-medium">{name}</span>
      <span className="max-w-full truncate text-xs text-ink-3">{line}</span>
    </div>
  );
  return (
    <CardFrame label={title} leaving={leaving}>
      <CardHead
        icon={<ConfirmIcon c={c} size={16} />}
        title={title}
        keys={
          <>
            <SecondKey disabled={!!busy} onClick={() => void answer(false)}>
              {t("ask.deny")}
            </SecondKey>
            <MainKey busy={busy === "allow"} disabled={!!busy} onClick={() => void answer(true)}>
              {t("bind.confirm")}
            </MainKey>
          </>
        }
        extra={
          <>
            <div className="grid max-w-80 grid-cols-2 gap-1">
              {side(b.name, `${b.node} · ${tierWord(b.tier)}`, b.there, b.avatar)}
              {side(b.hereName, `${t("bind.here")} · ${tierWord(b.hereTier)}`, b.here, b.hereAvatar)}
            </div>
            {b.changes.map((x, i) => (
              <p key={i} className="m-0 text-xs text-ink-2">
                {t("bind.at", { node: x.node, who: x.who })} <span className="font-medium text-ink">{tierWord(x.from)}</span> → <span className="font-medium text-ink">{tierWord(x.to)}</span>
              </p>
            ))}
          </>
        }
      />
    </CardFrame>
  );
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
      toast(t("err.confirm"), { error: true, description: nameError(e) });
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
            {(isMaster(me) || !!me?.admin) && <div className="flex min-h-8 items-center gap-2">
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
  const qc = useQueryClient();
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
      else if (allow) {
        void qc.invalidateQueries({ queryKey: secretsQ.queryKey });
        toast(t("secrets.stored", { name: c.name ?? "" }));
      } else toast(t("toast.denied"));
    } catch (e) {
      toast(t("err.confirm"), { error: true, description: nameError(e) });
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
      toast(t("err.confirm"), { error: true, description: nameError(e) });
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
      toast(t("err.confirm"), { error: true, description: nameError(e) });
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
      toast(t("err.confirm"), { error: true, description: nameError(e) });
    } finally {
      setBusy(null);
    }
  };
  const names = confirmName(c);
  return (
    <CardFrame label={confirmTitle(c)} leaving={leaving}>
      <CardHead
        icon={<TerminalIcon size={16} />}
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
      toast(t("err.confirm"), { error: true, description: nameError(e) });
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
  const incoming = c.kind === "link_confirm";
  const back = incoming ? !!c.returnScope : !!c.returnLink || (c.pair?.type === "iridium" && !!c.pair.back);
  const { chosen, rows: offerRows, count: offerCount, of: offerOf } = useOffers(incoming ? undefined : c.returnScope);
  const [groups, setGroups] = useState<number[]>(() => (!incoming && c.returnScope?.groups ? [...c.returnScope.groups] : []));
  const [all, setAll] = useState(!incoming && !!c.returnScope?.all);
  const [shareBack, setShareBack] = useState(true);
  const groupCount = useShownGroups().length;
  const answer = async (allow: boolean) => {
    setBusy(allow ? "allow" : "deny");
    try {
      const sendBack = allow && back && (!incoming || shareBack);
      const r = await api.answerConfirm(c.id, allow, sendBack ? { offered: chosen, ...(all ? { all: true, groups: [] } : { groups }) } : undefined);
      setLeaving(true);
      if (r.state === "failed") toast(t("err.confirm"), { error: true, description: r.error });
      else toast(allow ? t("confirm.pairDone", { name: r.name ?? c.name ?? "" }) : t("toast.denied"));
    } catch (e) {
      toast(t("err.confirm"), { error: true, description: nameError(e) });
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
        tag={incoming ? t(back ? "link.twoWay" : "link.oneWay") : computer ? machineLine(c) : m?.program || m?.type || t("term.channel")}
        summary={
          incoming ? (
            m?.login?.name ? (
              <>
                <span>{m.login.name}</span>{" "}
                <span className="font-mono text-[11.5px] text-ink-4">{c.asker}</span>
              </>
            ) : (
              c.asker
            )
          ) : c.returnLink ? (
            `${t("link.back")} · ${c.returnWho}`
          ) : (
            t("confirm.pairCode", { code: c.code ?? "" })
          )
        }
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
            {!incoming && m?.login && <p className="m-0 text-xs text-ink-3">{t("confirm.pairLogin", { login: m.login.name || m.login.id })}</p>}
            {back && (
              <div className="-mx-2.5 mt-2 flex flex-col pt-2 shadow-[inset_0_1px_0_var(--edge)]">
                {incoming ? (
                  <>
                    <div className="flex min-h-9 items-center justify-between gap-3 px-2.5">
                      <div className="min-w-0">
                        <div className="truncate text-sm font-medium text-ink">{t("link.shareBackTo", { name: c.name ?? "" })}</div>
                        <div className="text-xs text-ink-3">{shareBack ? t("link.shareBackInboxOn", { name: c.name ?? "" }) : t("link.shareBackOff")}</div>
                      </div>
                      <Switch label={t("link.shareBackTo", { name: c.name ?? "" })} on={shareBack} onChange={setShareBack} />
                    </div>
                    <Unfold open={shareBack}>
                      <div className="flex flex-col pt-1">
                        <PartLabel label={t("link.localAgents")} note={`${offerCount} / ${offerOf}`} />
                        {offerRows}
                        <PartLabel label={t("link.localGroups")} note={all ? t("link.groupsAll") : `${groups.length} / ${groupCount}`} />
                        <LinkGroupPicker
                          all={all}
                          picked={groups}
                          onChange={(next) => {
                            setAll(next.all);
                            setGroups(next.groups);
                          }}
                        />
                      </div>
                    </Unfold>
                  </>
                ) : (
                  <>
                    <div className="flex items-center gap-1.5 px-2.5 pb-1 text-xs font-semibold text-ink-2">
                      <span className="truncate">{t("link.dirOut", { name: c.name ?? "" })}</span>
                      <span className="shrink-0 font-normal text-ink-4">{t("link.shareOutTag")}</span>
                    </div>
                    <PartLabel label={t("link.localAgents")} note={`${offerCount} / ${offerOf}`} />
                    {offerRows}
                    <PartLabel label={t("link.localGroups")} note={all ? t("link.groupsAll") : `${groups.length} / ${groupCount}`} />
                    <LinkGroupPicker
                      all={all}
                      picked={groups}
                      onChange={(next) => {
                        setAll(next.all);
                        setGroups(next.groups);
                      }}
                    />
                  </>
                )}
              </div>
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
          <p className="m-0 text-xs text-ink-3">{incoming ? m?.back : computer ? t("confirm.pairHint") : t("confirm.pairBotHint")}</p>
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
      toast(t("err.confirm"), { error: true, description: nameError(e) });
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

