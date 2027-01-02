// A server with no login here (docs/app.md "申请连接"; kumo, 2026-12-23): log in by the browser, or
// apply: a login there, this computer shared there, or both. Its application stands here till the
// other side answers it.
import { CircleCheck, CircleMinus } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { Choice } from "../choice";
import { PLANET_FIELD, PlanetHead, PlanetWords } from "../planet";
import { cn, Switch } from "../ui";
import { ask, clipboardKeys } from "./bridge";
import { Fold } from "./fold";
import type { Note } from "./login";
import { Face, type Server } from "./serverface";
import { w } from "./words";

/** An application as the app tells it (connectask.go); state "" waiting; given: a Member there. */
export type Applied = { name: string; way: Way; code: string; state: "" | "denied" | "allowed"; given: boolean };
type Way = "use" | "share" | "both";
const WAYS: Way[] = ["use", "share", "both"];
const WAY: Record<Way, string> = { use: "使用对方", share: "共享本机", both: "双向" };

export function ServerPage({ s, phone, me, note, busy, login, back }: {
  s: Server;
  /** The Android app: it has no Iridium of its own to share. */
  phone: boolean;
  /** The name to apply by at first. */
  me: string;
  note?: Note | null;
  busy: boolean;
  login: () => void;
  back: () => void;
}) {
  const [form, setForm] = useState(false);
  const name = s.title || s.host;
  const face = <Face s={s} size={56} />;
  const said = (
    <Fold state={note ? "in" : "out"}>
      <p className={cn("m-0 pt-2.5 text-xs", note?.error ? "text-err" : "text-ink-3")}>{note && w(note.text)}</p>
    </Fold>
  );
  const a = s.ask;
  if (note?.browser)
    return (
      <>
        <PlanetHead title={name} line={s.title ? s.host : undefined} face={face} />
        <p className="m-0 mb-5 text-md text-ink-3">{w(note.text)}</p>
        <Choice go={{ children: w("打开浏览器"), onClick: () => ask("ir:login-page") }} />
        <PlanetWords onClick={back}>{w("返回")}</PlanetWords>
      </>
    );
  if (form)
    return <Form s={s} phone={phone} first={a?.name ?? me} way={a?.way ?? "use"} face={face} title={w("申请连接 {name}", { name })} said={said} failed={!!note?.error} back={() => setForm(false)} sent={!!a && a.state === ""} />;
  if (!a)
    return (
      <>
        <PlanetHead title={name} line={s.title ? s.host : undefined} face={face} />
        <Choice go={{ children: w("登录"), onClick: login, busy }} />
        {said}
        <PlanetWords onClick={() => setForm(true)}>{w("申请连接")}</PlanetWords>
        <PlanetWords className="mt-0" onClick={back}>{w("返回")}</PlanetWords>
      </>
    );
  if (a.state === "denied")
    return (
      <>
        <PlanetHead title={w("已拒绝")} line={name} face={face} />
        <Choice go={{ children: w("重新申请"), onClick: () => setForm(true) }} />
        <PlanetWords onClick={() => ask("ir:withdraw:" + s.url)}>{w("返回")}</PlanetWords>
      </>
    );
  if (a.state === "allowed")
    return (
      <>
        <PlanetHead title={w("已连接")} line={name} face={face} />
        {a.way === "share" ? (
          <Choice go={{ children: w("设置权限"), onClick: () => ask("ir:people:" + s.url) }} />
        ) : (
          <>
            <Standing given={a.given} />
            <Choice go={{ children: w("打开 {name}", { name }), onClick: () => ask("ir:enter:" + s.url) }} />
          </>
        )}
        {said}
        <PlanetWords onClick={back}>{w("返回")}</PlanetWords>
      </>
    );
  return (
    <>
      <PlanetHead title={w("申请已发送")} line={name} face={face} />
      <p className="m-0 flex justify-between text-md text-ink-3">
        <span>{w(WAY[a.way])}</span>
        <span>
          {w("配对码")} <b className="font-semibold text-ink tabular-nums">{a.code}</b>
        </span>
      </p>
      <PlanetWords className="mt-3" onClick={() => ask("ir:withdraw:" + s.url)}>{w("撤回")}</PlanetWords>
      <PlanetWords className="mt-0" onClick={back}>{w("返回")}</PlanetWords>
    </>
  );
}

/** What the login was given there. */
function Standing({ given }: { given: boolean }) {
  const I = given ? CircleCheck : CircleMinus;
  return (
    <p className="m-0 mb-5 flex items-center gap-2 text-md font-semibold">
      <I size={18} className={given ? "text-plus" : "text-need"} aria-hidden />
      {w(given ? "管理权限" : "无权限")}
    </p>
  );
}

function Form({ s, phone, first, way: was, face, title, said, failed, sent, back }: { s: Server; phone: boolean; first: string; way: Way; face: ReactNode; title: string; said: ReactNode; failed: boolean; sent: boolean; back: () => void }) {
  const [name, setName] = useState(first);
  const [way, setWay] = useState<Way>(was);
  const [member, setMember] = useState(false);
  const [sending, setSending] = useState(false);
  const [had] = useState(s.ask?.code);
  // Sent: the page is the application's from here (its code is new).
  const over = sent && s.ask?.code !== had;
  useEffect(() => {
    if (over) back();
  }, [over]);
  const v = name.trim();
  const send = () => {
    if (!v) return;
    setSending(true);
    ask("ir:connect:" + JSON.stringify({ url: s.url, name: v, way, member }));
  };
  return (
    <form onSubmit={(e) => (e.preventDefault(), send())}>
      <PlanetHead title={title} face={face} />
      <input
        autoFocus={!v}
        value={name}
        maxLength={12}
        onChange={(e) => setName(e.target.value)}
        onKeyDown={(e) => clipboardKeys(e, setName)}
        placeholder={w("名字")}
        aria-label={w("名字")}
        autoComplete="off"
        spellCheck={false}
        className={PLANET_FIELD}
      />
      {!phone && <div role="radiogroup" aria-label={w("方向")} className="mt-2 grid grid-cols-3 gap-1">
        {WAYS.map((x) => (
          <button key={x} type="button" role="radio" aria-checked={way === x} onClick={() => setWay(x)} className={cn("g-press h-11 rounded-[13px] text-md whitespace-nowrap", way === x ? "g-picked font-semibold text-ink" : "text-ink-3 hover:text-ink-2")}>
            {w(WAY[x])}
          </button>
        ))}
      </div>}
      <Fold state={way === "use" ? "out" : "in"}>
        <div className="pt-5">
          <div className="flex items-center justify-between gap-3 pt-3.5 shadow-[inset_0_0.5px_0_var(--edge)]">
            <span className="flex min-w-0 flex-col text-md leading-[1.4]">
              {w("给予批准者管理权限")}
              <span className="text-ink-3">{w("文件、终端、成员")}</span>
            </span>
            <Switch label={w("给予批准者管理权限")} on={member} onChange={setMember} />
          </div>
        </div>
      </Fold>
      <Choice className="mt-5" no={{ children: w("返回"), onClick: back }} go={{ children: w("发送申请"), onClick: send, disabled: !v, busy: sending && !failed }} />
      {said}
    </form>
  );
}
