// Desktop App-exclusive Settings pages, injected into the unified Web Settings window (manage.tsx)
// only when running inside the desktop app (useApp() !== null). Reuses the latest Settings design
// primitives (Head, Block, Field, Segmented, Switch, ItemRow, SureFoot) and the unified ir-app
// bridge (web/src/irapp.ts).
import { FolderPlus, LoaderCircle, Minus, Plus, Trash2 } from "lucide-react";
import { type ComponentType, type ReactNode, useEffect, useRef, useState } from "react";
import { t, useLang } from "./i18n";
import { ask, onShortcutError, type AppServer, type AppShortcuts, type AppState } from "./irapp";
import { ItemRow } from "./itemrow";
import { Field, SureFoot } from "./rows";
import { Segmented } from "./segmented";
import { cn, IconKey, SureKey, Switch, Tip } from "./ui";

export type SettingsHeadProps = { name: ReactNode; figures?: ReactNode; keys?: ReactNode; avatar?: ReactNode };
export type SettingsBlockProps = { title?: string; children: ReactNode };

const DOT = {
  on: "var(--plus)",
  slow: "var(--need)",
  away: "var(--err)",
  none: "var(--ink-4)",
};

function FieldLabel({ title, sub }: { title: ReactNode; sub?: ReactNode }) {
  if (!sub) return <>{title}</>;
  return (
    <span className="flex min-w-0 flex-col">
      <span className="truncate">{title}</span>
      <span className="truncate text-xs text-ink-3">{sub}</span>
    </span>
  );
}

function Lamp({ color }: { color: string }) {
  return <span className="mr-1.5 inline-block size-1.5 rounded-full align-middle" style={{ background: color }} />;
}

function nameRefused(s: AppServer) {
  return (s.joined && /^名字(已被占用|不能用)/.exec(s.said ?? "")?.[1]) || "";
}

function linkOf(s: AppServer): { dot: string; text: string } {
  if (!s.joined) return { dot: DOT.none, text: t("app.notGranted") };
  const refused = nameRefused(s);
  if (refused && !s.link?.up) {
    return { dot: DOT.away, text: refused === "已被占用" ? t("app.nameTaken") : t("app.nameBad") };
  }
  const l = s.link;
  if (l?.up) {
    return { dot: DOT.on, text: l.rtt ? t("app.connectedMs", { n: l.rtt }) : t("app.connected") };
  }
  const since = l ? Date.parse(l.since) : NaN;
  const mins = since > 0 ? Math.floor((Date.now() - since) / 60000) : 0;
  if (mins < 1) return { dot: DOT.slow, text: t("app.connecting") };
  return {
    dot: DOT.away,
    text: mins < 60 ? t("app.disconnectedMin", { n: mins }) : t("app.disconnectedHour", { n: Math.floor(mins / 60) }),
  };
}

function AppServerFace({ s, size = 32 }: { s: AppServer; size?: number }) {
  if (!s.face) {
    return (
      <span
        className="grid shrink-0 place-items-center rounded-full g-disc font-semibold text-ink-2"
        style={{ width: size, height: size, fontSize: Math.round(size * 0.4) }}
      >
        {[...(s.title || s.host)][0]?.toUpperCase()}
      </span>
    );
  }
  return <img src={s.face} alt="" draggable={false} className="shrink-0 rounded-full object-cover" style={{ width: size, height: size }} />;
}

function WordKey({ label, sure, run, danger }: { label: string; sure?: string; run: () => void; danger?: boolean }) {
  const [armed, setArmed] = useState(false);
  useEffect(() => {
    if (!armed) return;
    const timer = setTimeout(() => setArmed(false), 4000);
    return () => clearTimeout(timer);
  }, [armed]);
  return (
    <button
      type="button"
      onClick={() => (sure && !armed ? setArmed(true) : (setArmed(false), run()))}
      onBlur={() => setArmed(false)}
      className={cn(
        "g-press h-7 rounded-md px-2.5 text-sm",
        danger || armed ? "text-err hover:g-picked" : "text-ink-2 hover:g-picked hover:text-ink",
      )}
    >
      {armed ? sure : label}
    </button>
  );
}

function chordLabel(chord: string, mac: boolean) {
  const keys: Record<string, string> = {
    Up: "↑",
    Down: "↓",
    Left: "←",
    Right: "→",
    Plus: "+",
    ...(mac ? { Ctrl: "⌃", Alt: "⌥", Shift: "⇧", Cmd: "⌘" } : { Cmd: "Super" }),
  };
  return chord
    .split("+")
    .map((k) => keys[k] ?? k)
    .join(mac ? "" : "+");
}

function KeySettings({ keys, mac }: { keys: AppShortcuts; mac: boolean }) {
  useLang();
  const [record, setRecord] = useState("");
  const [error, setError] = useState(false);
  const ref = useRef<HTMLDivElement>(null);

  const save = (key: string, value: string) => {
    setError(false);
    ask("shortcuts", JSON.stringify({ key, value }));
  };

  useEffect(() => onShortcutError(() => setError(true)), []);

  useEffect(() => {
    const node = ref.current;
    if (!node || !record) return;
    const hit = (e: Event) => {
      const chord = (e as CustomEvent<string>).detail;
      if (chord === "Escape") {
        setRecord("");
        return;
      }
      if (record === "global" && (chord === "Backspace" || chord === "Delete")) {
        save("global", "");
        setRecord("");
        return;
      }
      if (!chord.includes("+") && !/^F\d{1,2}$/.test(chord)) return;
      save(record, chord);
      setRecord("");
    };
    node.addEventListener("ir-key-record", hit);
    return () => node.removeEventListener("ir-key-record", hit);
  }, [record]);

  const row = (name: "global" | "previous" | "next", label: string) => (
    <Field label={label}>
      <span className="flex shrink-0 items-center gap-1.5">
        <button
          type="button"
          aria-label={label}
          data-key-record={record === name ? "" : undefined}
          className={
            "g-press inline-flex h-7 items-center rounded-md px-2.5 font-mono text-xs transition-colors " +
            (record === name
              ? "g-picked font-sans text-ink ring-1 ring-ink"
              : keys[name]
                ? "g-tag text-ink hover:g-picked"
                : "g-tag font-sans text-ink-3 hover:g-picked hover:text-ink")
          }
          onClick={() => {
            setError(false);
            setRecord(name);
          }}
          onBlur={() => setRecord("")}
        >
          {record === name ? t("app.keyPress") : keys[name] ? chordLabel(keys[name]!, mac) : t("app.keyUnset")}
        </button>
        {name === "global" && keys.global && (
          <button
            type="button"
            onClick={() => {
              save("global", "");
              setRecord("");
            }}
            className="g-press rounded-md px-1.5 py-1 text-xs text-ink-3 hover:text-ink-2"
          >
            {t("app.keyClear")}
          </button>
        )}
      </span>
    </Field>
  );

  const digits = [
    { v: "primary", label: mac ? "⌘ 1–9" : "Ctrl+1–9" },
    { v: "alt", label: mac ? "⌥ 1–9" : "Alt+1–9" },
    { v: "off", label: t("app.keyOff") },
  ];

  return (
    <div ref={ref} className="flex flex-col">
      {row("global", t("app.keyGlobal"))}
      {row("previous", t("app.keyPrev"))}
      {row("next", t("app.keyNext"))}
      <Field label={t("app.keyDigits")}>
        <Segmented
          label={t("app.keyDigits")}
          value={keys.digits}
          onChange={(v) => save("digits", v)}
          items={digits.map((it) => ({ ...it, icon: <span className="text-xs font-medium">{it.label}</span> }))}
        />
      </Field>
      {error && (
        <p role="alert" className="m-0 px-2 pb-1.5 text-xs text-err">
          {t("app.keyConflict")}
        </p>
      )}
    </div>
  );
}

/** Main injected Desktop App settings page inside the unified Settings window. */
export function AppSettingsPage({
  app,
  openServer,
  Head,
  Block,
}: {
  app: AppState;
  openServer: (url: string) => void;
  Head: ComponentType<SettingsHeadProps>;
  Block: ComponentType<SettingsBlockProps>;
}) {
  useLang();
  const local = app.servers.find((s) => s.local);
  const localOn = !!local && app.server !== false;
  const localStatusRaw = localOn ? (local?.status ?? "运行中") : "已停止";
  const localStatus =
    localStatusRaw === "运行中" ? t("app.running") : localStatusRaw === "启动中" ? t("app.starting") : localStatusRaw === "已停止" ? t("app.stopped") : localStatusRaw;
  const shortcuts: AppShortcuts = app.shortcuts ?? { previous: "Ctrl+Shift+Tab", next: "Ctrl+Tab", digits: "primary" };
  const [looking, setLooking] = useState(false);
  useEffect(() => setLooking(false), [app]);
  const remoteServers = app.servers.filter((s) => !s.local && s.loggedIn !== false);

  return (
    <div className="flex flex-col">
      <Head name={t("app.settings")} figures={app.hostName ? <span>{app.hostName}</span> : undefined} />
      <Block>
        <Field label={t("app.zoom")}>
          <span className="flex items-center gap-1">
            <IconKey label={t("app.zoomOut")} onClick={() => ask("zoom", "out")}>
              <Minus size={15} />
            </IconKey>
            <button
              type="button"
              aria-label={t("app.zoomReset")}
              onClick={() => ask("zoom", "reset")}
              className="g-press w-11 rounded-md text-center text-sm text-ink-2 tabular-nums hover:text-ink"
            >
              {Math.round((app.zoom ?? 1) * 100)}%
            </button>
            <IconKey label={t("app.zoomIn")} onClick={() => ask("zoom", "in")}>
              <Plus size={15} />
            </IconKey>
          </span>
        </Field>
        <Field label={t("app.dnd")}>
          <Switch label={t("app.dnd")} on={!!app.dnd} onChange={(v) => ask("dnd", v ? "on" : "off")} />
        </Field>
        {app.os === "darwin" && (
          <Field label={t("app.hideDock")}>
            <Switch label={t("app.hideDock")} on={!!app.hideDock} onChange={(v) => ask("hidedock", v ? "on" : "off")} />
          </Field>
        )}
        <Field label={t("app.localServer")}>
          <span className="flex items-center gap-2">
            <span className="text-sm text-ink-2">
              <Lamp color={!localOn ? DOT.none : localStatusRaw === "运行中" ? DOT.on : DOT.slow} />
              {localStatus}
            </span>
            {localOn ? (
              <WordKey label={t("app.stop")} sure={t("app.stopSure")} run={() => ask("server", "off")} />
            ) : (
              <WordKey label={t("app.start")} run={() => ask("server", "on")} />
            )}
          </span>
        </Field>
        {(local || app.hasLocal) && (
          <Field label={t("app.showLocalInRail")}>
            <Switch label={t("app.showLocalInRail")} on={!app.hideLocal} onChange={(v) => ask("hidelocal", v ? "off" : "on")} />
          </Field>
        )}
        <Field label={<FieldLabel title={t("app.update")} sub={app.version ? <span className="tabular-nums">Iridium App {app.version}</span> : undefined} />}>
          {app.updating ? (
            <span className="flex items-center gap-1.5 text-sm text-ink-3 tabular-nums">
              <LoaderCircle size={14} aria-hidden className="animate-spin" />
              {typeof app.updatePct === "number" ? t("app.updatingPct", { n: app.updatePct }) : t("app.updating")}
            </span>
          ) : app.update ? (
            <WordKey label={t("app.restartTo", { v: app.update })} run={() => ask("update", "restart")} />
          ) : typeof app.updatePct === "number" ? (
            <span className="text-sm text-ink-3 tabular-nums">{t("app.downloadingPct", { n: app.updatePct })}</span>
          ) : app.updateError ? (
            <Tip label={app.updateError}>
              <button type="button" className="g-press text-sm text-err" onClick={() => ask("update")}>
                {t("app.updateFailed")}
              </button>
            </Tip>
          ) : looking ? (
            <span className="flex items-center gap-1.5 text-sm text-ink-3">
              <LoaderCircle size={14} aria-hidden className="animate-spin" />
              {t("app.checking")}
            </span>
          ) : app.notice === "已是最新" ? (
            <span className="text-sm text-ink-3">{t("app.upToDate")}</span>
          ) : (
            <WordKey label={t("app.check")} run={() => (setLooking(true), ask("update"))} />
          )}
        </Field>
      </Block>

      <Block title={t("app.shortcuts")}>
        <KeySettings keys={shortcuts} mac={app.os === "darwin"} />
      </Block>

      {remoteServers.length > 0 && (
        <Block title={t("app.grants")}>
          {remoteServers.map((s) => {
            const l = linkOf(s);
            return (
              <ItemRow
                key={s.url}
                id={`app-srv:${s.url}`}
                face={<AppServerFace s={s} size={32} />}
                name={s.title || s.host}
                line={
                  <span>
                    <Lamp color={l.dot} />
                    {l.text}
                  </span>
                }
                onClick={() => openServer(s.url)}
              />
            );
          })}
        </Block>
      )}
    </div>
  );
}

function AppServerTitle({ s }: { s: AppServer }) {
  const [editing, setEditing] = useState(false);
  const [text, setText] = useState(s.title ?? "");
  useEffect(() => setText(s.title ?? ""), [s.title]);
  const save = () => {
    setEditing(false);
    const v = text.trim();
    if (v !== (s.title ?? "")) ask("title", JSON.stringify({ url: s.url, title: v }));
  };
  if (editing) {
    return (
      <input
        autoFocus
        value={text}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter") save();
          else if (e.key === "Escape") (setText(s.title ?? ""), setEditing(false));
        }}
        onBlur={save}
        placeholder={s.host}
        maxLength={40}
        className="no-ring h-7 w-full min-w-0 rounded-sm g-field px-1.5 text-base font-semibold"
      />
    );
  }
  return (
    <button
      type="button"
      aria-label={t("app.editName")}
      onClick={() => setEditing(true)}
      className="-mx-1 max-w-full truncate rounded-sm px-1 text-left hover:g-picked"
    >
      {s.title || s.host}
    </button>
  );
}

function ComputerNameField({ s, host }: { s: AppServer; host?: string }) {
  const current = s.computer || host || "";
  const [editing, setEditing] = useState(false);
  const [text, setText] = useState(current);
  useEffect(() => setText(current), [current]);
  const save = () => {
    setEditing(false);
    const v = text.trim();
    if (v !== current) ask("computer", JSON.stringify({ url: s.url, name: v }));
  };
  if (editing) {
    return (
      <input
        autoFocus
        value={text}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter") save();
          else if (e.key === "Escape") (setText(current), setEditing(false));
        }}
        onBlur={save}
        placeholder={host || ""}
        maxLength={40}
        className="no-ring h-7 w-40 rounded-sm g-field px-2 text-right text-sm"
      />
    );
  }
  return (
    <button
      type="button"
      onClick={() => setEditing(true)}
      className="g-press max-w-44 truncate rounded-md px-2 py-1 text-sm text-ink-2 hover:g-picked hover:text-ink"
    >
      {current || host || "—"}
    </button>
  );
}

/** Detail subpage for one remote server's desktop reminders, authorized actions, and removal. */
export function AppServerDetail({
  app,
  s,
  gone,
  Head,
  Block,
}: {
  app: AppState;
  s: AppServer;
  gone: () => void;
  Head: ComponentType<SettingsHeadProps>;
  Block: ComponentType<SettingsBlockProps>;
}) {
  useLang();
  const terms = (patch: object) => ask("set", JSON.stringify({ url: s.url, ...patch }));
  const roots = s.roots ?? [];
  const l = linkOf(s);
  const refused = nameRefused(s);
  const nameErr =
    s.nameNote ||
    (refused === "已被占用" ? t("app.nameTaken") : refused === "不能用" ? t("app.nameBad") : "");

  return (
    <div className="flex flex-1 flex-col">
      <Head
        avatar={<AppServerFace s={s} size={40} />}
        name={<AppServerTitle s={s} />}
        figures={
          <span>
            <Lamp color={l.dot} />
            {s.host} · {l.text}
          </span>
        }
      />

      {s.loggedIn && s.name && (
        <Block>
          <Field label={t("app.signedInAs")}>
            <span className="flex max-w-48 items-center gap-1.5 text-sm text-ink-2">
              {s.avatar && <img src={s.avatar} alt="" draggable={false} className="size-4 shrink-0 rounded-full object-cover" />}
              <span className="truncate">{s.name}</span>
            </span>
          </Field>
        </Block>
      )}

      <Block title={t("app.reminders")}>
        <Field label={t("app.approvalReminder")}>
          <Segmented
            label={t("app.approvalReminder")}
            value={s.approvalReminder || "popup"}
            onChange={(v) => ask("reminders", JSON.stringify({ url: s.url, kind: "approval", value: v }))}
            items={[
              { v: "popup", label: t("app.remPopup"), icon: <span className="text-xs">{t("app.remPopup")}</span> },
              { v: "badge", label: t("app.remBadge"), icon: <span className="text-xs">{t("app.remBadge")}</span> },
              { v: "silent", label: t("app.remSilent"), icon: <span className="text-xs">{t("app.remSilent")}</span> },
            ]}
          />
        </Field>
        <Field label={t("app.mentionReminder")}>
          <Segmented
            label={t("app.mentionReminder")}
            value={s.mentionReminder || "notification"}
            onChange={(v) => ask("reminders", JSON.stringify({ url: s.url, kind: "mention", value: v }))}
            items={[
              { v: "notification", label: t("app.remNotify"), icon: <span className="text-xs">{t("app.remNotify")}</span> },
              { v: "badge", label: t("app.remBadge"), icon: <span className="text-xs">{t("app.remBadge")}</span> },
              { v: "silent", label: t("app.remSilent"), icon: <span className="text-xs">{t("app.remSilent")}</span> },
            ]}
          />
        </Field>
      </Block>

      <Block title={t("app.grants")}>
        <Field label={<FieldLabel title={t("app.grants")} sub={t("app.grantsSub")} />}>
          <Switch label={t("app.grants")} on={!!s.joined} onChange={(v) => terms({ joined: v })} />
        </Field>
        {s.joined && (
          <>
            <Field
              label={
                <FieldLabel
                  title={t("term.name")}
                  sub={nameErr ? <span className="text-err">{nameErr}</span> : t("app.nameThere")}
                />
              }
            >
              <ComputerNameField s={s} host={app.hostName} />
            </Field>
            <Field label={<FieldLabel title={t("app.shell")} sub={t("app.shellSub")} />}>
              <Switch label={t("app.shell")} on={!!s.shell} onChange={(v) => terms({ shell: v })} />
            </Field>
            <Field label={<FieldLabel title={t("app.alwaysAllow")} sub={t("app.alwaysAllowSub")} />}>
              <Switch label={t("app.alwaysAllow")} on={!!s.alwaysAllow} onChange={(v) => terms({ alwaysAllow: v })} />
            </Field>
          </>
        )}
      </Block>

      {s.joined && (
        <Block title={t("app.foldersHeading")}>
          {roots.length === 0 && (
            <Field label={<span className="text-ink-2">{t("app.allFoldersLabel")}</span>}>{null}</Field>
          )}
          {roots.map((r) => (
            <Field key={r} label={<span className="font-mono text-xs text-ink-2">{r}</span>}>
              <SureKey
                label={t("app.remove")}
                sure={t("app.removeSure")}
                run={() => (roots.length > 1 ? terms({ roots: roots.filter((x) => x !== r) }) : terms({ all: true }))}
                className="size-7"
              >
                <Trash2 size={14} />
              </SureKey>
            </Field>
          ))}
          <button
            type="button"
            onClick={() => ask("pickroot", s.url)}
            className="g-press flex min-h-10 items-center gap-1.5 self-start rounded-md px-2 text-sm text-ink-2 hover:text-ink"
          >
            <FolderPlus size={15} />
            {t("app.addFolder")}
          </button>
        </Block>
      )}

      <SureFoot label={t("app.removeServer")} sure={t("app.removeSure")} run={() => (ask("remove", s.url), gone())} />
    </div>
  );
}
